// Package bt 封装 BT/磁力下载子系统（anacrolix/torrent）。
// 设计见开发手册 §3.3：DHT/LPD/PEX 默认可用，元数据落盘，进度经 Stats 轮询。
package bt

import (
	"fmt"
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
}

// Manager 管理全局 torrent 客户端（单进程单客户端，多任务并发）。
type Manager struct {
	mu     sync.Mutex
	client *torrent.Client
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
	return &Manager{client: client}, nil
}

// AddMagnet 添加磁力链接（自动并入公共 tracker 加速 peer/元数据发现），
// 等待元数据（最长 180s），开始下载全部文件。
func (m *Manager) AddMagnet(uri string) (*Torrent, error) {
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
	t, err := m.client.AddMagnet(uri)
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
