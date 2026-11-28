// Package bt 封装 BT/磁力下载子系统（anacrolix/torrent）。
// 设计见开发手册 §3.3：DHT/LPD/PEX 默认可用，元数据落盘，进度经 Stats 轮询。
package bt

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
	"net/url"
	"strings"

	"github.com/anacrolix/torrent"
)

// Torrent 一次 BT/磁力下载会话。
type Torrent struct {
	T    *torrent.Torrent
	Name string
	// Dir 数据实际落盘目录（客户端 DataDir；BTDEL-20261128 删除任务时连同数据一起删）
	Dir string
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
}

// NewManager 创建客户端；listenPort 0 = 随机端口。
func NewManager(dataDir string, listenPort int) (*Manager, error) {
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dataDir
	cfg.NoUpload = false
	cfg.NoDHT = false
	cfg.ListenPort = listenPort
	client, err := torrent.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	return &Manager{client: client, defaultDir: dataDir, dirClients: map[string]*torrent.Client{}}, nil
}

// AddMagnet 添加磁力链接（保存到默认 DataDir，兼容旧调用）。
func (m *Manager) AddMagnet(uri string) (*Torrent, error) {
	t, err := m.addIn(m.client, uri)
	if err == nil {
		t.Dir = m.defaultDir
	}
	return t, err
}

// AddMagnetIn 添加磁力链接并保存到指定目录（BTDIR-20261128）。
// 同一目录复用同一客户端，重启后继续任务时已下载数据自动识别。
func (m *Manager) AddMagnetIn(dir, uri string) (*Torrent, error) {
	os.MkdirAll(dir, 0o755)
	c, err := m.clientForDir(dir)
	if err != nil {
		return nil, err
	}
	t, err := m.addIn(c, uri)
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
	c, err := torrent.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	m.dirClients[dir] = c
	return c, nil
}

// addIn 在指定客户端上添加磁力（自动并入公共 tracker 加速 peer/元数据发现），
// 等待元数据（最长 180s），开始下载全部文件。
func (m *Manager) addIn(c *torrent.Client, uri string) (*Torrent, error) {
	// 并入公共 tracker（DHT 之外的多通道发现，显著缩短磁力元数据获取时间）
	if !strings.Contains(uri, "tr=") {
		sep := "?"
		if strings.Contains(uri, "?") {
			sep = "&"
		}
		extra := []string{
			"udp://tracker.opentrackr.org:1337/announce",
			"udp://tracker.openbittorrent.com:6969/announce",
			"udp://exodus.desync.com:6969/announce",
			"udp://tracker.torrent.eu.org:451/announce",
			"udp://open.demonii.com:1337/announce",
			"https://tracker.tamersunion.net:443/announce",
			"https://tracker.gbitt.info:443/announce",
			"http://tracker.gbitt.info:80/announce",
		}
		trs := make([]string, len(extra))
		for i, tr := range extra {
			trs[i] = "tr=" + url.QueryEscape(tr)
		}
		uri = uri + sep + strings.Join(trs, "&")
	}
	t, err := c.AddMagnet(uri)
	if err != nil {
		return nil, err
	}
	select {
	case <-t.GotInfo():
	case <-time.After(180 * time.Second):
		return nil, fmt.Errorf("获取磁力元数据超时（无可用节点/做种）")
	}
	t.DownloadAll()
	return &Torrent{T: t, Name: t.Name()}, nil
}

// AddTorrentFile 添加 .torrent 文件。
func (m *Manager) AddTorrentFile(path string) (*Torrent, error) {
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
	return &Torrent{T: t, Name: t.Name()}, nil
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
func (m *Manager) RemoveData(name string) {
	if name == "" {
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
