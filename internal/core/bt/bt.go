// Package bt 封装 BT/磁力下载子系统（anacrolix/torrent）。
// 设计见开发手册 §3.3：DHT/LPD/PEX 默认可用，元数据落盘，进度经 Stats 轮询。
package bt

import (
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
	"golang.org/x/time/rate"

	"github.com/xdownload/xdownload/internal/core/limit"
	"github.com/xdownload/xdownload/internal/core/natp"
	"github.com/xdownload/xdownload/internal/core/segmenter"
)

// Torrent 一次 BT/磁力下载会话。
type Torrent struct {
	T    *torrent.Torrent
	Name string
	// Dir 数据实际落盘目录（客户端 DataDir；BTDEL-20261128 删除任务时连同数据一起删）
	Dir string
	// S2b2 tracker 聚合观测面（announce.go）：并入集 + 会话级错误（非 per-tracker
	// 真值；上游无 per-tracker announce API，见 announce.go 文件头）。
	announceMu  sync.Mutex
	trackerURLs []string
	announceErr string
	// mgr 反向引用（TrackerFace 查 H-53 健康度；构造期注入，只读使用）
	mgr *Manager
	// CONNS-20261202：peer 首见/最近活跃记录（连接时长与闲置时长面板展示用）
	peerMu      sync.Mutex
	peerFirst   map[string]time.Time
	peerLastAct map[string]time.Time
}

// Manager 管理全局 torrent 客户端（单进程单客户端，多任务并发）。
type Manager struct {
	mu         sync.Mutex
	client     *torrent.Client
	defaultDir string
	// BTDIR-20261128：默认客户端 DataDir 固定（dataDir\bt），BT 文件全部落在
	// 程序数据目录，用户在"保存目录"里看不到文件。改为按保存目录缓存独立
	// 客户端（DataDir=任务目录），文件直接写入用户选择的目录。同目录复用
	// 同一客户端，恢复任务/续传数据无缝衔接。
	dirClients map[string]*torrent.Client
	// SEEDCTL-20261205：共享上行令牌桶（单实例 + SetLimit/SetBurst 热切换）。
	// 全部客户端（默认 + 按目录）共用同一 *rate.Limiter 指针，值变化即时生效：
	//   upLimitKB   常规 BT 上行限速（KB/s，0=不限）
	//   seedLimitKB 做种期 BT 上行总带宽（KB/s，0=不限）
	//   seedRefs    做种会话引用计数（>0 时令牌桶切到 seedLimitKB）
	// LIMIT-20261129-009 的"重建新 limiter、旧客户端不生效"问题由此消除。
	uploadLimit *rate.Limiter
	upLimitKB   int64
	seedLimitKB int64
	seedRefs    int
	// natMu/natRes P6 NATP（R-20261129-013）：UPnP 映射与 NAT 探测快照，
	// 后台异步写入，NATStatus 并发读取。
	natMu  sync.Mutex
	natRes natp.Result
	// H-52/H-53 tracker 源合并与健康度（懒初始化一次，见 trackers.go）：
	//   trackerOnce   首次取列表时完成"读缓存 + 合并去重 + 健康度过滤"
	//   trackers      合并后的公共 tracker 列表（<=6144，去重保序）
	//   trackerHealth 健康度状态机（无 health.json 时为空集，列表不受影响）
	trackerOnce   sync.Once
	trackers      []string
	trackerHealth *TrackerHealth
}

// NewManager 创建客户端；listenPort 0 = 随机端口。
func NewManager(dataDir string, listenPort int) (*Manager, error) {
	return NewManagerWithUpload(dataDir, listenPort, 0, true)
}

// NewManagerWithUpload 带上行限速创建（LIMIT-20261129-009）。
// uploadKBPerSec KB/s，0 = 不限速；upnp=true 时后台为监听端口做 UPnP 映射
// （P6 NATP R-20261129-013：纯增强，映射失败静默降级不影响 BT）。
func NewManagerWithUpload(dataDir string, listenPort int, uploadKBPerSec int64, upnp bool) (*Manager, error) {
	m := &Manager{
		defaultDir:  dataDir,
		dirClients:  map[string]*torrent.Client{},
		uploadLimit: rate.NewLimiter(rate.Inf, 0), // SEEDCTL-20261205：单例令牌桶，Inf=不限速
	}
	m.upLimitKB = uploadKBPerSec
	m.applyUploadLimit()
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dataDir
	cfg.NoUpload = false
	cfg.NoDHT = false
	cfg.ListenPort = listenPort
	m.applyUpload(cfg)
	client, err := torrent.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	m.client = client
	go m.natEnhance(listenPort, upnp) // P6 NATP：后台增强，不阻塞建客户端
	return m, nil
}

// natEnhance P6 NATP 后台增强：UPnP 映射（可关）+ NAT 类型探测。
// 任何失败只写日志，绝不触碰 BT 主链路（R-20261129-013 静默降级要求）。
func (m *Manager) natEnhance(wantPort int, upnpOn bool) {
	port := wantPort
	if port <= 0 {
		// 随机端口模式：从客户端实际监听地址解析端口再映射
		for _, a := range m.client.ListenAddrs() {
			if _, ps, err := net.SplitHostPort(a.String()); err == nil {
				if v, e := strconv.Atoi(ps); e == nil && v > 0 {
					port = v
					break
				}
			}
		}
	}
	res := natp.Enhance(port, upnpOn)
	m.natMu.Lock()
	m.natRes = res
	m.natMu.Unlock()
}

// NATStatus 返回最近一次 NAT/映射探测快照（未完成或未启用时 NAT=unknown）。
func (m *Manager) NATStatus() natp.Result {
	m.natMu.Lock()
	defer m.natMu.Unlock()
	if m.natRes.NAT == "" {
		return natp.Result{NAT: natp.StatusUnknown}
	}
	return m.natRes
}

// applyUploadLimit 按当前状态（常规/做种域）把限速值写入共享令牌桶。
// 调用方必须持有 m.mu（或处于单线程构造期）。
func (m *Manager) applyUploadLimit() {
	kb := m.upLimitKB
	if m.seedRefs > 0 {
		kb = m.seedLimitKB // SEEDCTL-20261205：任一做种会话活跃即切做种总带宽
	}
	if kb <= 0 {
		m.uploadLimit.SetLimit(rate.Inf)
		return
	}
	burst := kb * 1024
	if burst > limit.MaxBurst {
		burst = limit.MaxBurst
	}
	m.uploadLimit.SetLimit(rate.Limit(kb * 1024))
	m.uploadLimit.SetBurst(int(burst))
}

// applyUpload 把共享上行令牌桶写入客户端配置（所有客户端同指针，热切换全局生效）。
func (m *Manager) applyUpload(cfg *torrent.ClientConfig) {
	cfg.UploadRateLimiter = m.uploadLimit
}

// SetUploadRate 热更新常规 BT 上行限速（KB/s，0=不限速）。
// 共享令牌桶即时生效，含已存在的全部客户端（SEEDCTL-20261205 重构）。
func (m *Manager) SetUploadRate(kb int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.upLimitKB = kb
	m.applyUploadLimit()
}

// SetSeedRateLimit 热更新做种期 BT 上行总带宽（KB/s，0=不限速）。
// 对当前处于做种域的任务即时生效。
func (m *Manager) SetSeedRateLimit(kb int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seedLimitKB = kb
	m.applyUploadLimit()
}

// BeginSeed 进入做种限速域：BT 上行令牌桶切换到 seed_rate_limit
// （0=不限速；未设置时保持 up_limit 原值）。返回退出函数，做种结束必须调用，
// 引用计数归零后恢复常规 up_limit。多任务并发做种时按计数叠加。
func (m *Manager) BeginSeed() func() {
	m.mu.Lock()
	m.seedRefs++
	m.applyUploadLimit()
	m.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			if m.seedRefs > 0 {
				m.seedRefs--
			}
			m.applyUploadLimit()
			m.mu.Unlock()
		})
	}
}

// AddMagnet 添加磁力链接（保存到默认 DataDir，兼容旧调用）。
func (m *Manager) AddMagnet(uri string) (*Torrent, error) {
	t, err := m.addIn(m.client, uri, nil)
	if err == nil {
		t.Dir = m.defaultDir
	}
	return t, err
}

// AddMagnetIn 添加磁力链接并保存到指定目录（BTDIR-20261128）。
// 同一目录复用同一客户端，重启后继续任务时已下载数据自动识别。
// onWaiting BTPHASE-20261202：元数据等待期间每秒回调已连接 做种数/节点数
// （nil = 不回调；调度层用它更新任务 statusText 供 UI 显示发现进度）。
func (m *Manager) AddMagnetIn(dir, uri string, onWaiting func(seeds, peers int)) (*Torrent, error) {
	os.MkdirAll(dir, 0o755)
	c, err := m.clientForDir(dir)
	if err != nil {
		return nil, err
	}
	t, err := m.addIn(c, uri, onWaiting)
	if err == nil {
		t.Dir = dir
	}
	return t, err
}

// clientForDir 返回（必要时创建）指定目录专属的 torrent 客户端。
func (m *Manager) clientForDir(dir string) (*torrent.Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.dirClients[dir]; ok {
		return c, nil
	}
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dir
	cfg.NoUpload = false
	cfg.NoDHT = false
	cfg.ListenPort = 0 // 随机端口，避免与默认客户端冲突
	m.applyUpload(cfg) // LIMIT-20261129-009: 上行限速
	c, err := torrent.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	m.dirClients[dir] = c
	return c, nil
}

// addIn 在指定客户端上添加磁力（自动并入公共 tracker 加速 peer/元数据发现），
// 等待元数据（最长 180s），开始下载全部文件。
// onWaiting BTPHASE-20261202：等待期间每秒回报已连接 做种数/节点数（可为 nil）；
// 超时错误文案区分"完全没连上节点"与"连上了但无元数据"，便于用户判断死种。
// H-54（磁力元数据落盘）：命中本地 metadata/<infohash>.torrent 时直接建任务、
// 不进入等待循环；否则与改动前完全一致，并在 GotInfo 时把元数据原子落盘。
func (m *Manager) addIn(c *torrent.Client, uri string, onWaiting func(seeds, peers int)) (*Torrent, error) {
	// 并入公共 tracker（DHT 之外的多通道发现，显著缩短磁力元数据获取时间）
	// H-52：来源改为 publicTrackers() 的合并结果（内置列表 + 可选
	// <btDataDir>/trackers/list.txt，去重保序、上限 6144），并叠加 H-53 健康度
	// 过滤（连续 3 次失败已移除的 tracker 不再并入）。无缓存文件、无
	// health.json 时该列表与改动前硬编码的 7 条逐条一致，拼接结果逐字节相同。
	uri = m.withPublicTrackers(uri)
	// S2b2：记录并入后的 tracker 全集（magnet tr= + 公共列表），供 TrackerFace
	// 聚合观测面输出（announce.go；只记录 URL，不伪造 per-tracker announce 状态）。
	trackerList := trackerURLsFromMagnet(uri)
	// H-54 磁力元数据落盘：本地已有该 infohash 的 .torrent 就直接用它建任务
	// （等价于加 .torrent），不再依赖 tracker/DHT 现场拉 metadata。文件不存在
	// 或损坏时静默/删文件后回落下面的磁力流程——无文件即与改动前逐字节一致，
	// addIn 的返回语义（*Torrent, error）不变。
	magnetHash, hasHash := magnetInfoHash(uri)
	if hasHash {
		if mi, metaPath, st := m.takeLocalMetadata(magnetHash); st == metadataHit {
			if mt, merr := addFromMetaInfo(c, uri, mi); merr == nil {
				log.Printf("[bt] bt-metadata-hit=%s path=%s", hashHex(magnetHash)[:8], metaPath)
				mt.DownloadAll()
				return &Torrent{T: mt, Name: mt.Name(), trackerURLs: trackerList, mgr: m}, nil
			} else {
				// 能解析但客户端拒绝（如 v2-only / info 与客户端不兼容）：删掉坏
				// 文件并回落磁力流程，避免每次都撞同一条死路。
				log.Printf("[bt] bt-metadata-corrupt=%s add-failed path=%s err=%v",
					hashHex(magnetHash)[:8], metaPath, merr)
				_ = os.Remove(metaPath)
			}
		}
	}
	t, err := c.AddMagnet(uri)
	if err != nil {
		return nil, err
	}
	// BTPHASE-20261202：每秒统计已连接节点/做种并回报；超时文案带最终观测值。
	var lastSeeds, lastPeers int = -1, -1
	timeout := time.After(180 * time.Second)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-t.GotInfo():
			// H-54：元数据到手即落盘（原子写）。写失败只记日志——元数据已在
			// 内存，本次会话照常下载，绝不因为落盘失败影响任务。
			mi := t.Metainfo()
			if _, serr := saveMetadata(m.metadataRoot(), hashHex(t.InfoHash()), &mi); serr != nil {
				log.Printf("[bt] bt-metadata-save-fail=%s err=%v", hashHex(t.InfoHash())[:8], serr)
			}
			t.DownloadAll()
			return &Torrent{T: t, Name: t.Name(), trackerURLs: trackerList, mgr: m}, nil
		case <-timeout:
			if lastSeeds < 0 || (lastPeers <= 0 && lastSeeds <= 0) {
				return nil, fmt.Errorf("获取磁力元数据超时：180 秒内未连接到任何节点/做种（该磁力可能已无源，或本机 BT 网络受限）")
			}
			return nil, fmt.Errorf("获取磁力元数据超时：已连接 %d 节点 / %d 做种，但均未提供元数据（该磁力可能已无源）", lastPeers, lastSeeds)
		case <-tick.C:
			st := t.Stats()
			lastSeeds, lastPeers = st.ConnectedSeeders, st.ActivePeers
			if onWaiting != nil {
				onWaiting(lastSeeds, lastPeers)
			}
		}
	}
}

// withPublicTrackers H-52：磁力 URI 里没有 tr= 时把公共 tracker 并入。
// 逻辑与原 addIn 内联块逐行一致（sep 选择、url.QueryEscape、& 连接），只是把
// 来源换成 publicTrackers() 的合并结果；搬成独立方法是为了让"无缓存时与改动前
// 逐字节一致"可以被离线单测直接断言（不需要真实 torrent 客户端）。
func (m *Manager) withPublicTrackers(uri string) string {
	if strings.Contains(uri, "tr=") {
		return uri
	}
	sep := "?"
	if strings.Contains(uri, "?") {
		sep = "&"
	}
	extra := m.publicTrackers()
	trs := make([]string, len(extra))
	for i, tr := range extra {
		trs[i] = "tr=" + url.QueryEscape(tr)
	}
	return uri + sep + strings.Join(trs, "&")
}

// AddTorrentFile 添加 .torrent 文件。
func (m *Manager) AddTorrentFile(path string) (*Torrent, error) {
	// RV-20261213 F9 收尾：.torrent 直加入口与磁力入口（takeLocalMetadata）同为
	// "首次使用元数据目录"，两处都触发每进程每目录一次的 tmp 崩溃残留清理。
	m.cleanupMetadataTmpOnce()
	t, err := m.client.AddTorrentFromFile(path)
	if err != nil {
		return nil, err
	}
	select {
	case <-t.GotInfo():
	case <-time.After(60 * time.Second):
		return nil, fmt.Errorf("读取种子元数据失败")
	}
	t.DownloadAll()
	return &Torrent{T: t, Name: t.Name(), mgr: m}, nil
}

// Stats 返回进度：总字节/已完成字节/本次会话读取字节（速度由调用方差分）。
// BTSTOTAL-20261128：多文件种子 Info().Length 恒为 0（仅单文件有值），
// 导致 UI 进度恒 0%；改用 info.SumBytes()/t.T.Length() 覆盖单/多文件两种形态。
func (t *Torrent) Stats() (total, done, readData int64) {
	total = t.T.Length()
	st := t.T.Stats()
	done = t.T.BytesCompleted()
	readData = st.BytesReadData.Int64()
	return
}

// PeerStats 连接统计（UI 展示用）。
func (t *Torrent) PeerStats() (seeds, peers int) {
	st := t.T.Stats()
	return st.ConnectedSeeders, st.ActivePeers
}

// Uploaded 返回本会话累计上行数据字节（SEEDCTL-20261205 做种分享率计算：
// 上行字节/种子总量，替代旧实现误用的下载进度 BytesCompleted）。
func (t *Torrent) Uploaded() int64 {
	st := t.T.Stats()
	return st.BytesWrittenData.Int64()
}

// PeerSnapshot 连接级 peer 快照（CONNS-20261202 任务详情连接面板 BT 侧数据源）。
// 每行统一映射为 segmenter.ConnInfo（前端单表渲染），健康度评估在 snapshot
// 构建侧完成（scoreAll）。首见时间跨轮询持久（连接时长真实），Drop 后清零。
func (t *Torrent) PeerSnapshot() []segmenter.ConnInfo {
	t.peerMu.Lock()
	if t.peerFirst == nil {
		t.peerFirst = map[string]time.Time{}
	}
	if t.peerLastAct == nil {
		t.peerLastAct = map[string]time.Time{}
	}
	t.peerMu.Unlock()

	now := time.Now()
	pcs := t.T.PeerConns()
	nPieces := t.T.NumPieces()
	out := make([]segmenter.ConnInfo, 0, len(pcs))
	for _, pc := range pcs {
		addr := ""
		if pc.RemoteAddr != nil {
			addr = pc.RemoteAddr.String()
		}
		st := pc.Stats()
		downBPS := st.DownloadRate
		upBPS := st.LastWriteUploadRate
		id := pc.PeerID.String()
		if len(id) > 16 {
			id = id[:16]
		}

		t.peerMu.Lock()
		first, ok := t.peerFirst[addr]
		if !ok {
			first = now
			t.peerFirst[addr] = first
		}
		var idle float64
		if downBPS > 0 || upBPS > 0 {
			t.peerLastAct[addr] = now
			idle = 0
		} else if last, ok2 := t.peerLastAct[addr]; ok2 {
			idle = now.Sub(last).Seconds()
		} else {
			idle = now.Sub(first).Seconds()
		}
		t.peerMu.Unlock()

		ci := segmenter.ConnInfo{
			Kind:      "bt",
			Index:     -1,
			State:     segmenter.StateConnected,
			Addr:      addr,
			Host:      id,
			DownBPS:   segmenter.SanitizeFloat(downBPS),
			UpBPS:     segmenter.SanitizeFloat(upBPS),
			BytesDown: st.BytesReadUsefulData.Int64(),
			BytesUp:   st.BytesWrittenData.Int64(),
			AgeSec:    now.Sub(first).Seconds(),
			IdleSec:   idle,
		}
		if ci.DownBPS > 0 {
			ci.State = segmenter.StateTransferring
		} else if ci.BytesDown == 0 && ci.IdleSec > 30 {
			ci.State = segmenter.StateStalled
		}
		if nPieces > 0 {
			ci.Progress = segmenter.SanitizeFloat(float64(st.RemotePieceCount) / float64(nPieces))
			if ci.Progress > 1 {
				ci.Progress = 1
			}
		}
		out = append(out, ci)
	}
	segmenter.ScoreAll(out)
	return out
}

// Drop 从客户端移除任务（保留数据）。
func (m *Manager) Drop(t *Torrent) { t.T.Drop() }

// Delete 从客户端移除任务并删除其数据目录（BTDEL-20261128）：
// 任务记录删除时连同未完成/已下载数据一起清理，不留孤儿文件。
func (m *Manager) Delete(t *Torrent) {
	t.T.Drop()
	m.RemoveData(t.Name)
}

// RemoveData 按任务名在所有已知数据目录中删除残留（含重启后无会话句柄的
// 历史任务：默认目录 + 各按目录客户端的 DataDir）。
// H-54：metadata 目录与数据同根，任务名恰好叫 "metadata" 时直接跳过——
// 宁可少删一个同名数据目录，也不能把全部已落盘元数据一起清掉。
// H-52/H-53：同理保护 trackers 目录（手工投放的列表缓存与 health.json）。
func (m *Manager) RemoveData(name string) {
	if name == "" || name == metadataDirName || name == trackerDirName {
		return
	}
	m.mu.Lock()
	dirs := make([]string, 0, len(m.dirClients)+1)
	if m.defaultDir != "" {
		dirs = append(dirs, m.defaultDir)
	}
	for d := range m.dirClients {
		dirs = append(dirs, d)
	}
	m.mu.Unlock()
	for _, d := range dirs {
		os.RemoveAll(filepath.Join(d, name))
	}
}
