package enginefacade

// bt_dial_e2e_test.go —— P0-1「引擎 BT 零拨号」PC 回环实证（2026-12-22）：
// 真机证据 bt-final-ch-a-20261222/confirm.md：magnet(x.pe) 任务 downloading 后
// 180s 元数据超时、设备 netstat 全程零外发 TCP socket。本测试在 PC 上用与真机
// 完全一致的调用链（facade engine.start 注入 BT 管理器 → task.add v2 magnet
// kind=magnet → scheduler.runBTTask → bt.Manager.AddMagnetIn）做 127.0.0.1
// 回环下载：若 PC 回环可完整下载，则引擎 Go 代码链路无碍，真机零拨号为
// so/Android 运行环境差异（复验归真机窗）。
//
// 离线约束：种子端与下载端均为 127.0.0.1 回环监听（种子客户端显式
// LoopbackListenHost + NoDHT；facade 测试态 btLoopbackDefault=true 同口径），
// 磁力固定 x.pe 直连 + tr=udp://127.0.0.1:1/announce 死 tracker 短路公共
// tracker 合并——零外网、零 0.0.0.0 监听。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"golang.org/x/time/rate"
)

// btdialSeedClient 回环做种客户端（对齐 cmd/xd-seedbox 配置：DisableIPv6、
// NoDHT、LoopbackListenHost、Seed=true），返回监听地址与 payload 路径。
func btdialSeedClient(t *testing.T, dir string) (*torrent.Client, string, string) {
	t.Helper()
	payload := filepath.Join(dir, "btdemo.bin")
	buf := make([]byte, 1<<20)
	for i := range buf {
		buf[i] = byte(i * 7)
	}
	if err := os.WriteFile(payload, buf, 0o644); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(payload); err != nil {
		t.Fatalf("build info: %v", err)
	}
	if info.Name == "" {
		info.Name = filepath.Base(payload)
	}
	mi := &metainfo.MetaInfo{}
	ib, err := bencode.Marshal(info)
	if err != nil {
		t.Fatalf("marshal info: %v", err)
	}
	mi.InfoBytes = ib

	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dir
	cfg.DisableIPv6 = true
	cfg.ListenHost = torrent.LoopbackListenHost
	cfg.ListenPort = 0
	cfg.NoDHT = true
	cfg.DisablePEX = true
	cfg.NoDefaultPortForwarding = true
	cfg.Seed = true
	cfg.UploadRateLimiter = rate.NewLimiter(rate.Inf, 0)
	cli, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatalf("seed client: %v", err)
	}
	t.Cleanup(func() { cli.Close() })
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		t.Fatalf("seed spec: %v", err)
	}
	st, _, err := cli.AddTorrentSpec(spec)
	if err != nil {
		t.Fatalf("seed add: %v", err)
	}
	if err := st.VerifyData(); err != nil {
		t.Fatalf("seed verify: %v", err)
	}
	<-st.GotInfo()
	var listen string
	for _, a := range cli.ListenAddrs() {
		listen = a.String()
		break
	}
	if listen == "" {
		t.Fatal("seed listen addr empty")
	}
	hash := mi.HashInfoBytes()
	magnet := "magnet:?xt=urn:btih:" + hash.HexString() + "&dn=btdemo&x.pe=" + listen +
		"&tr=udp%3A%2F%2F127.0.0.1%3A1%2Fannounce"
	return cli, payload, magnet
}

// TestBTDialLoopbackViaFacade P0-1 回归：facade 全链（engine.start→task.add
// magnet(x.pe)→runBTTask→AddMagnetIn）127.0.0.1 回环必须完整下载。
func TestBTDialLoopbackViaFacade(t *testing.T) {
	seedCli, payload, magnet := btdialSeedClient(t, t.TempDir())
	_ = seedCli

	e, _ := newTestEngine(t)
	mustStart(t, e)

	add, ferr := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{{"url": magnet, "kind": "magnet"}},
	})
	if ferr != nil {
		t.Fatalf("task.add magnet(x.pe): %v", ferr)
	}
	if len(add.Tasks) != 1 {
		t.Fatalf("task.add tasks=%d", len(add.Tasks))
	}
	id := add.Tasks[0].ID

	// 回环下载应在秒级完成；窗口取 60s（远小于 BT 元数据 180s 超时）。
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		sum, gferr := callV2Result[TaskDetail](t, e, "task.get", map[string]any{"id": id})
		if gferr != nil {
			t.Fatalf("task.get: %v", gferr)
		}
		switch sum.State {
		case TaskCompleted:
			data, rerr := os.ReadFile(filepath.Join(e.opts.WorkDir, "btdemo.bin"))
			if rerr != nil {
				t.Fatalf("downloaded file missing: %v", rerr)
			}
			want, _ := os.ReadFile(payload)
			if string(data) != string(want) {
				t.Fatal("downloaded payload mismatch")
			}
			return // PC 回环实证 PASS：引擎链路可完整拨号下载
		case TaskFailed:
			t.Fatalf("loopback magnet task failed: %+v", sum)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("loopback magnet download not completed within 60s (engine dial path broken?)")
}
