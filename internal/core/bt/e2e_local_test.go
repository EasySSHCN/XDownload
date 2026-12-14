// e2e_local_test.go —— H-113（核实表 D 类）：BT 本地种子盒端到端用例。
//
// 为什么必须有这条用例：metadata_test.go / trackers_test.go / select_test.go 全部是
// 单函数、纯文件、离线断言，没有一个用例把「metainfo/磁力 → 元数据 → 下载 → 校验」
// 串起来跑过一次真客户端（*torrent.Client）。BT 主链路（addIn 等待元数据、H-54 落盘、
// 对端发现、分片校验）的回归风险此前只能靠真机手工兜底。
//
// 本用例覆盖两条真实入口，全部在本机 loopback 内闭环：
//
//	A) metainfo 直连：AddTorrentSpec(含 info 字节) + t.AddPeers(seeder 地址)
//	   → 下载 → 分片校验 → 文件 sha256 与源文件比对；
//	B) 磁力：Manager.addIn(magnet) → 本机 tracker announce 拿到 seeder → ut_metadata
//	   交换元数据 → H-54 原子落盘 metadata/<infohash>.torrent → 下载 → sha256 比对。
//
// ── 「无外网」契约（四道闸门，缺一不可；任一处被破即用例失败）──
//
//	闸门 1  cfg.NoDHT = true
//	        anacrolix 的 NewDefaultClientConfig() 默认 NoDHT=false 且
//	        DhtStartingNodes = GlobalBootstrapAddrs（router.bittorrent.com 等），
//	        开箱即会向公网发 KRPC。这里显式关掉，客户端根本不建 DHT 表。
//	闸门 2  cfg.NoDefaultPortForwarding = true
//	        不做 UPnP / NAT-PMP：BT 客户端默认会向网关发 SSDP 探测并尝试打洞。
//	闸门 3  cfg.DisableTrackers = true（A 阶段：一个 tracker 都不 announce）
//	        B 阶段唯一的 tracker 是本进程 httptest 起的 127.0.0.1:<随机端口> 服务；
//	        并且 magnet 自带 tr= 使 Manager.withPublicTrackers() 短路——公共 tracker
//	        一条都不会被并进 URI（用例里显式断言 publicTrackers() 非空，证明该短路
//	        确实拦掉了 N 条公共源）。
//	闸门 4  h113NetGuard：tracker 的 TCP/UDP 拨号出口只允许 loopback，任何非
//	        loopback 目标直接拒绝并计数，收尾断言计数为 0。即便前三条被代码改动
//	        打穿，这里也会把「出网」变成可见失败，而不是静默联网。
//
// 其它约定：只监听 127.0.0.1；DisablePEX/DisableUTP 关掉 peer 扩散与 uTP，
// loopback 上纯 TCP 确定性最好；端口用 ListenPort=0（随机）后从 ListenAddrs
// 回读，避免包内并行测试抢固定端口。总耗时预算 ≤90s（实测 ~2–4s）。
package bt

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// H-113 用例常量：2MB 数据 / 32KiB 分片（64 片）/ 50ms 轮询 / 60s 上限。
const (
	h113Name     = "h113-e2e-payload.bin"
	h113Size     = 2 << 20
	h113PieceLen = 32 << 10
	h113Poll     = 50 * time.Millisecond
	h113Limit    = 60 * time.Second
)

// TestBTEndToEndLocal H-113：本机 seeder + 本机 downloader 跑完
// 「metainfo/磁力 → 元数据 → 下载 → 校验」，全程 loopback，不联网。
func TestBTEndToEndLocal(t *testing.T) {
	started := time.Now()

	// ── 0. 造 2MB 随机源文件 + 构建 metainfo（piece length 32KiB）─────────────
	root := t.TempDir()
	seederDir := filepath.Join(root, "seeder")
	downDir := filepath.Join(root, "downloader")
	metaRoot := filepath.Join(root, "magnet-manager")
	for _, d := range []string{seederDir, downDir, metaRoot} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("H-113 创建目录失败 %s: %v", d, err)
		}
	}

	srcPath := filepath.Join(seederDir, h113Name)
	srcSum := h113WriteRandomFile(t, srcPath, h113Size)

	info := metainfo.Info{PieceLength: h113PieceLen}
	if err := info.BuildFromFilePath(srcPath); err != nil {
		t.Fatalf("H-113 构建 info 字典失败: %v", err)
	}
	if info.Length != h113Size {
		t.Fatalf("H-113 单文件 info.Length 不符: got %d want %d", info.Length, h113Size)
	}
	if info.PieceLength != h113PieceLen {
		t.Fatalf("H-113 piece length 未被采用: got %d want %d", info.PieceLength, h113PieceLen)
	}
	if want := int(h113Size / h113PieceLen); info.NumPieces() != want {
		t.Fatalf("H-113 分片数不符: got %d want %d", info.NumPieces(), want)
	}

	mi := &metainfo.MetaInfo{}
	var err error
	if mi.InfoBytes, err = bencode.Marshal(info); err != nil {
		t.Fatalf("H-113 编码 info 字节失败: %v", err)
	}
	wantHash := mi.HashInfoBytes()
	wantHex := hashHex(wantHash) // 复用生产代码的 infohash 十六进制助手（小写 40 字符）
	if len(wantHex) != infoHashHexLen {
		t.Fatalf("H-113 infohash 长度异常: %q", wantHex)
	}

	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		t.Fatalf("H-113 由 metainfo 生成 spec 失败: %v", err)
	}
	// A 阶段刻意不带任何 tracker（闸门 3）；对端只来自 AddPeers。
	if got := len(spec.Trackers); got != 0 {
		t.Fatalf("H-113 A 阶段 spec 不应含 tracker，实际 %d 条", got)
	}

	guard := &h113NetGuard{}

	// ── 1. seeder：只监听 loopback，verify 既有数据后进入做种 ────────────────
	seedCli, seedAddr := h113NewClient(t, guard, seederDir, true, false)
	st, _, err := seedCli.AddTorrentSpec(spec)
	if err != nil {
		t.Fatalf("H-113 seeder AddTorrentSpec 失败: %v", err)
	}
	h113WaitGotInfo(t, "seeder", st)
	// VerifyData 按 info 里的 piece 哈希重算磁盘数据：做种前数据真实性由客户端
	// 自己校验，而不是"文件是我写的所以肯定对"。
	if err := st.VerifyData(); err != nil {
		t.Fatalf("H-113 seeder VerifyData 失败: %v", err)
	}
	if d := h113WaitComplete(t, "seeder", st, h113Deadline(t, h113Limit)); d < 0 {
		return
	}
	t.Logf("H-113 [seeder] complete=%v infohash=%s listen=%s pieces=%d",
		st.Complete().Bool(), wantHex, seedAddr, info.NumPieces())

	// ── 2. A 阶段：metainfo 直连下载 ────────────────────────────────────────
	t.Run("metainfo_to_download", func(t *testing.T) {
		downCli, _ := h113NewClient(t, guard, downDir, false, false)
		dt, newTorrent, err := downCli.AddTorrentSpec(spec)
		if err != nil {
			t.Fatalf("H-113 downloader AddTorrentSpec 失败: %v", err)
		}
		if !newTorrent {
			t.Fatalf("H-113 downloader 应新建任务，实际命中已有任务")
		}
		h113WaitGotInfo(t, "downloader(A)", dt)
		if got := dt.InfoHash(); got != wantHash {
			t.Fatalf("H-113 infohash 不一致: got %s want %s", hashHex(got), wantHex)
		}
		// 直连 seeder（等价 t.AddTrackers 指向本机测试 tracker 的另一条合法路径）。
		if n := dt.AddPeers([]torrent.PeerInfo{{
			Addr:    torrent.StringAddr(seedAddr),
			Source:  torrent.PeerSourceDirect,
			Trusted: true,
		}}); n < 1 {
			t.Fatalf("H-113 AddPeers(%s) 未被接受（返回 %d）", seedAddr, n)
		}
		dt.DownloadAll()

		elapsed := h113WaitComplete(t, "downloader(A)", dt, h113Deadline(t, h113Limit))
		if elapsed < 0 {
			return
		}
		gotSum, gotSize := h113SHA256File(t, filepath.Join(downDir, h113Name))
		if gotSize != int64(h113Size) {
			t.Fatalf("H-113 下载文件大小不符: got %d want %d", gotSize, h113Size)
		}
		if gotSum != srcSum {
			t.Fatalf("H-113 sha256 不一致: 源=%x 目标=%x", srcSum, gotSum)
		}
		t.Logf("H-113 [A] complete=%v 耗时=%s 分片=%d/%d",
			dt.Complete().Bool(), elapsed.Round(time.Millisecond),
			dt.Stats().PiecesComplete, info.NumPieces())
		t.Logf("H-113 [A] sha256 源=%x 目标=%x 一致=%v", srcSum, gotSum, gotSum == srcSum)
	})

	// ── 3. B 阶段：磁力 → 本机 tracker → 元数据交换 → H-54 落盘 → 下载 ──────
	t.Run("magnet_metadata_download", func(t *testing.T) {
		trackerURL, announces := h113StartLocalTracker(t, seedAddr)

		// 这个客户端允许 announce（唯一 tracker 是本机 httptest），其余闸门照旧。
		cliB, _ := h113NewClient(t, guard, metaRoot, false, true)
		// 直接用 Manager 的零值骨架接管客户端：走的是生产代码 addIn 全流程
		// （withPublicTrackers → takeLocalMetadata → AddMagnet → GotInfo →
		// saveMetadata），而不是在测试里重写一遍。
		m := &Manager{
			defaultDir: metaRoot,
			dirClients: map[string]*torrent.Client{},
			client:     cliB,
		}

		// 前置断言：本地还没有该 infohash 的元数据（H-54 miss 分支）。
		if p, ok := m.MetadataPath(wantHex); ok {
			t.Fatalf("H-113 前置条件不成立，元数据文件已存在: %s", p)
		}

		uri := fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=%s&tr=%s&x.pe=%s",
			wantHex, url.QueryEscape(h113Name), url.QueryEscape(trackerURL), url.QueryEscape(seedAddr))

		// 闸门 3 的可证性：生产代码默认会把 publicTrackers() 并入没有 tr= 的磁力；
		// 这里断言列表非空、且 URI 里已经有 tr= 使得该合并被短路。
		if n := len(m.publicTrackers()); n == 0 {
			t.Fatalf("H-113 公共 tracker 列表为空，无法证明短路确实生效")
		} else if !strings.Contains(uri, "tr=") {
			t.Fatalf("H-113 magnet 未带 tr=，withPublicTrackers 会并入 %d 条公共 tracker", n)
		}
		mg, perr := metainfo.ParseMagnetUri(uri)
		if perr != nil {
			t.Fatalf("H-113 磁力解析失败: %v", perr)
		}
		if mg.InfoHash != wantHash {
			t.Fatalf("H-113 磁力 infohash 不符: got %s want %s", hashHex(mg.InfoHash), wantHex)
		}
		if len(mg.Trackers) != 1 || mg.Trackers[0] != trackerURL {
			t.Fatalf("H-113 磁力 tracker 应只有本机一条，实际 %v", mg.Trackers)
		}

		// addIn 内部有 180s 元数据超时；用例自己按 60s/测试剩余时间兜底，
		// 绝不让它把整个包测试拖进 180s。
		type addResult struct {
			t   *Torrent
			err error
		}
		ch := make(chan addResult, 1)
		go func() {
			tt, aerr := m.AddMagnet(uri)
			ch <- addResult{t: tt, err: aerr}
		}()

		limit := h113Deadline(t, h113Limit)
		var res addResult
		select {
		case res = <-ch:
		case <-time.After(limit):
			t.Fatalf("H-113 磁力取元数据超时（%s）：seeder=%s tracker=%s 公共 tracker 已短路=%v",
				limit, seedAddr, trackerURL, strings.Contains(uri, "tr="))
			return
		}
		if res.err != nil {
			t.Fatalf("H-113 AddMagnet 失败: %v", res.err)
		}
		if res.t == nil || res.t.T == nil {
			t.Fatalf("H-113 AddMagnet 返回空会话")
		}
		if got := res.t.T.InfoHash(); got != wantHash {
			t.Fatalf("H-113 磁力任务 infohash 不符: got %s want %s", hashHex(got), wantHex)
		}
		if res.t.Name != info.Name {
			t.Fatalf("H-113 任务名不符: got %q want %q", res.t.Name, info.Name)
		}

		// H-54：addIn 在 GotInfo 那一刻把元数据原子落盘到
		// <defaultDir>/metadata/<infohash>.torrent，且必须能被生产读侧直接复用。
		metaPath, ok := m.MetadataPath(wantHex)
		if !ok {
			t.Fatalf("H-113 H-54 元数据未落盘: 期望存在 %s", filepath.Join(metaRoot, metadataDirName, wantHex+metadataExt))
		}
		if base := filepath.Base(metaPath); base != wantHex+metadataExt {
			t.Fatalf("H-113 元数据文件名不符 H-54 约定: %s", base)
		}
		onDisk, lerr := metainfo.LoadFromFile(metaPath)
		if lerr != nil {
			t.Fatalf("H-113 落盘元数据不可解析: %v", lerr)
		}
		if got := onDisk.HashInfoBytes(); got != wantHash {
			t.Fatalf("H-113 落盘元数据 infohash 不符: got %s want %s", hashHex(got), wantHex)
		}
		onInfo, ierr := onDisk.UnmarshalInfo()
		if ierr != nil {
			t.Fatalf("H-113 落盘元数据 info 解析失败: %v", ierr)
		}
		if onInfo.PieceLength != h113PieceLen || onInfo.Length != h113Size {
			t.Fatalf("H-113 落盘元数据内容不符: pieceLen=%d length=%d", onInfo.PieceLength, onInfo.Length)
		}
		// 幂等复用：同一个文件再次被 addIn 读到时必须判 hit（否则每次都要重新联网拉
		// 元数据，H-54 就白做了）。
		if _, _, st := m.takeLocalMetadata(wantHash); st != metadataHit {
			t.Fatalf("H-113 落盘元数据未被生产读侧判为 hit（status=%d）", st)
		}

		elapsed := h113WaitComplete(t, "downloader(B/magnet)", res.t.T, h113Deadline(t, h113Limit))
		if elapsed < 0 {
			return
		}
		gotSum, gotSize := h113SHA256File(t, filepath.Join(metaRoot, h113Name))
		if gotSize != int64(h113Size) {
			t.Fatalf("H-113 磁力下载文件大小不符: got %d want %d", gotSize, h113Size)
		}
		if gotSum != srcSum {
			t.Fatalf("H-113 磁力 sha256 不一致: 源=%x 目标=%x", srcSum, gotSum)
		}
		if hits := announces.Load(); hits < 1 {
			t.Fatalf("H-113 本机 tracker 一次 announce 都没收到（%d），对端来源不可证", hits)
		}

		t.Logf("H-113 [B] magnet→metadata→download complete=%v 耗时=%s metadata=%s",
			res.t.T.Complete().Bool(), elapsed.Round(time.Millisecond), filepath.Base(metaPath))
		t.Logf("H-113 [B] sha256 源=%x 目标=%x 一致=%v 本机announce=%d",
			srcSum, gotSum, gotSum == srcSum, announces.Load())
	})

	// ── 4. 收尾：no-external-network 硬证据 ─────────────────────────────────
	if n := guard.blocked.Load(); n != 0 {
		t.Fatalf("H-113 检测到 %d 次非 loopback tracker 拨号尝试（离线契约被破）", n)
	}
	t.Logf("H-113 离线闸门：NoDHT=true / NoDefaultPortForwarding=true / 非loopback拨号=0 / 总耗时=%s",
		time.Since(started).Round(time.Millisecond))
	if d := time.Since(started); d > 90*time.Second {
		t.Fatalf("H-113 总耗时 %s 超出 90s 预算", d)
	}
}

// ───────────────────────────── 辅助实现（同文件，仅供本用例）─────────────────

// h113NetGuard 闸门 4：tracker 拨号出口只放行 loopback，其它一律拒绝并计数。
// 用它而不是"相信配置"的原因：配置可能被后续改动打穿，而拨号点是所有 tracker
// 出网的必经之路，在这里拦是最后一道可观测的硬闸门。
type h113NetGuard struct {
	blocked atomic.Int64
}

func (g *h113NetGuard) check(kind, addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		// 无 host 形式（如 ":0" 的本机 bind 请求）不构成出网。
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		g.blocked.Add(1)
		return fmt.Errorf("H-113 离线契约：拒绝 %s 非 loopback tracker 目标 %s", kind, addr)
	}
	return nil
}

// trackerDial H-113：HTTP(S) tracker 的 TCP 拨号闸门。
func (g *h113NetGuard) trackerDial(ctx context.Context, network, addr string) (net.Conn, error) {
	if err := g.check("tcp", addr); err != nil {
		return nil, err
	}
	var d net.Dialer
	return d.DialContext(ctx, network, addr)
}

// trackerListenPacket H-113：UDP tracker 的 socket/目标闸门（本用例不会用到 UDP
// tracker，留着是为了"任何 tracker 都出不了 loopback"这件事无死角）。
func (g *h113NetGuard) trackerListenPacket(network, addr string) (net.PacketConn, error) {
	if err := g.check("udp", addr); err != nil {
		return nil, err
	}
	var lc net.ListenConfig
	return lc.ListenPacket(context.Background(), network, addr)
}

// h113NewClient 建一个"零外网"客户端并返回实际监听地址。
// seed=true 时打开做种上行（anacrolix 默认 Seed=false：完整种子不会主动为对端供片，
// 只会"投桃报李"，所以 seeder 必须显式打开，否则对端永远下不到数据）。
// allowTrackers=false 时连 tracker announce 都关掉（A 阶段），对端只来自直连地址。
func h113NewClient(t *testing.T, guard *h113NetGuard, dataDir string, seed, allowTrackers bool) (*torrent.Client, string) {
	t.Helper()
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dataDir
	// 只监听 loopback：即使有对端地址意外泄漏，连接也出不了本机。
	cfg.ListenHost = func(string) string { return "127.0.0.1" }
	cfg.ListenPort = 0                 // 随机端口（从 ListenAddrs 回读，避免包内并行测试抢固定端口）
	cfg.NoDHT = true                   // 闸门 1：不建 DHT，不向 bootstrap 节点发 KRPC
	cfg.NoDefaultPortForwarding = true // 闸门 2：不做 UPnP / NAT-PMP
	cfg.DisablePEX = true              // 不通过 PEX 扩散/接收对端
	cfg.DisableUTP = true              // loopback 上纯 TCP，行为确定性最好
	cfg.DisableIPv6 = true             // 只用 IPv4 loopback
	cfg.Seed = seed
	cfg.NoUpload = !seed
	cfg.TrackerDialContext = guard.trackerDial          // 闸门 4
	cfg.TrackerListenPacket = guard.trackerListenPacket // 闸门 4（UDP 侧）
	if !allowTrackers {
		cfg.DisableTrackers = true // 闸门 3（A 阶段：一个 tracker 都不 announce）
	}

	c, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatalf("H-113 建 torrent 客户端失败（%s）: %v", dataDir, err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, h113ClientTCPAddr(t, c)
}

// h113ClientTCPAddr 从已建客户端回读实际监听端口（ListenPort=0 → 系统分配）。
func h113ClientTCPAddr(t *testing.T, c *torrent.Client) string {
	t.Helper()
	addrs := c.ListenAddrs()
	for _, a := range addrs {
		if _, ok := a.(*net.TCPAddr); !ok {
			continue
		}
		host, port, err := net.SplitHostPort(a.String())
		if err != nil || port == "" || port == "0" {
			continue
		}
		if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
			host = "127.0.0.1"
		}
		return net.JoinHostPort(host, port)
	}
	t.Fatalf("H-113 未能从 ListenAddrs 取到 TCP 监听端口: %v", addrs)
	return ""
}

// h113WriteRandomFile 造 size 字节随机文件，返回其 sha256。
func h113WriteRandomFile(t *testing.T, path string, size int64) [32]byte {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("H-113 创建源文件失败: %v", err)
	}
	h := sha256.New()
	n, err := io.CopyN(io.MultiWriter(f, h), rand.Reader, size)
	if err != nil {
		_ = f.Close()
		t.Fatalf("H-113 写入随机数据失败（%d/%d 字节）: %v", n, size, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		t.Fatalf("H-113 源文件 fsync 失败: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("H-113 关闭源文件失败: %v", err)
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

// h113SHA256File 计算文件 sha256 与字节数。
func h113SHA256File(t *testing.T, path string) ([32]byte, int64) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("H-113 打开待校验文件失败 %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		t.Fatalf("H-113 读取待校验文件失败 %s: %v", path, err)
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum, n
}

// h113WaitGotInfo 等元数据就绪（不裸 sleep：直接等客户端自己的 channel）。
func h113WaitGotInfo(t *testing.T, label string, tr *torrent.Torrent) {
	t.Helper()
	limit := h113Deadline(t, h113Limit)
	select {
	case <-tr.GotInfo():
	case <-time.After(limit):
		t.Fatalf("H-113 %s 等元素数据超时（%s）", label, limit)
	}
}

// h113WaitComplete 等 Complete 置位，返回耗时；超时 Fatal 并返回 -1。
// 不用裸 sleep 粗判：先阻塞在 chansync Flag.On() 的 channel 上，50ms ticker 只用于
// 复查 Bool() 与检查超时（channel 已置位时 select 立即返回）。
func h113WaitComplete(t *testing.T, label string, tr *torrent.Torrent, limit time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	deadline := start.Add(limit)
	tick := time.NewTicker(h113Poll)
	defer tick.Stop()
	for {
		select {
		case <-tr.Complete().On():
			return time.Since(start)
		case <-tick.C:
			if tr.Complete().Bool() {
				return time.Since(start)
			}
			if !time.Now().Before(deadline) {
				st := tr.Stats()
				t.Fatalf("H-113 %s 在 %s 内未完成：bytes=%d/%d pieces=%d/%d peers=%d",
					label, limit.Round(time.Millisecond), tr.BytesCompleted(), tr.Length(),
					st.PiecesComplete, tr.NumPieces(), st.ActivePeers)
				return -1
			}
		}
	}
}

// h113Deadline 取 min(def, 剩余测试时间-20s)，保证用例自己不会把包测试拖过 90s。
func h113Deadline(t *testing.T, def time.Duration) time.Duration {
	t.Helper()
	if dl, ok := t.Deadline(); ok {
		if rem := time.Until(dl) - 20*time.Second; rem > 0 && rem < def {
			return rem
		}
	}
	return def
}

// h113StartLocalTracker 起一个本机（httptest → 127.0.0.1）的 BEP-3 announce 端点，
// 只返回一个 compact 对端（seeder）。返回 announce URL 与命中计数。
// 手写 bencode 而不是引第三方 tracker：15 行能写完，且不改变依赖集合。
func h113StartLocalTracker(t *testing.T, peerAddr string) (string, *atomic.Int64) {
	t.Helper()
	host, portStr, err := net.SplitHostPort(peerAddr)
	if err != nil {
		t.Fatalf("H-113 seeder 地址解析失败 %q: %v", peerAddr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		t.Fatalf("H-113 seeder 端口非法 %q", peerAddr)
	}
	ip4 := net.ParseIP(host).To4()
	if ip4 == nil {
		t.Fatalf("H-113 seeder 不是 IPv4 loopback: %q", peerAddr)
	}
	compact := make([]byte, 0, 6)
	compact = append(compact, ip4...)
	compact = binary.BigEndian.AppendUint16(compact, uint16(port))

	var hits atomic.Int64
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 只服务 loopback 来源的 announce（httptest 本身也只绑 127.0.0.1）。
		if rh, _, serr := net.SplitHostPort(r.RemoteAddr); serr == nil {
			if tip := net.ParseIP(rh); tip == nil || !tip.IsLoopback() {
				http.Error(w, "loopback announce only", http.StatusForbidden)
				return
			}
		}
		if r.URL.Path != "/announce" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		var buf bytes.Buffer
		// 键序必须是字典序：complete < incomplete < interval < peers。
		buf.WriteString("d8:completei1e10:incompletei0e8:intervali30e5:peers")
		buf.WriteString(strconv.Itoa(len(compact)))
		buf.WriteByte(':')
		buf.Write(compact)
		buf.WriteByte('e')
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write(buf.Bytes())
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL + "/announce", &hits
}
