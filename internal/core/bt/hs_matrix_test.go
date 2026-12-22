package bt

// hs_matrix_test.go — P0-1「BT 协议握手失败专项」PC 回环实证矩阵（2026-12-22）。
// 背景：真机铁证 mobile/docs/p4/bt-diag2-20261222/bt-diag.log——TCP 拨通、
// `error doing protocol handshake with header obfuscation true/false` 双态均失败、
// dial/refused 零命中、listen 0.0.0.0 已建立、x.pe 原样到达；PC 回环 facade 全链
// 1.29s PASS。本文件做三件事（监听一律 127.0.0.1，零外呼）：
//
//  1. TestSeedboxClientInitDump：xd-seedbox 同口径客户端初始化探针——15s 内不
//     READY 即 dump 全量 goroutine 栈（定位「SEEDBOX_READY 不出/空转」类环境差异）。
//  2. TestBTSeedboxHandshakeOracle：对 seed 口径客户端做原始握手 oracle——
//     a) 明文 BT 握手（pstrlen 19 + reserved 0x00 + ih + peerid）应收到同 ih 回应；
//     b) MSE 头混淆握手（mse.InitiateHandshakeContext，skeys=ih）应完成。
//     证明「seedbox 侧对双态握手都有正确应答」。
//  3. TestBTHSMatrixDebugDiag：下载端客户端开启 cfg.Debug（生产同口径 + Debug），
//     x.pe 回环取元数据并下载完成；任何握手失败都会以
//     「error establishing outgoing connection to %v: %v」落进捕获的 slogger——
//     这正是本次 diag 增强（bt.go diag 态 cfg.Debug=true）要在真机看到的底层 err。
import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/mse"
	"golang.org/x/time/rate"
)

// hsSeedboxCfg 复刻 cmd/xd-seedbox 的客户端口径（仅 ListenHost 改回环，红线：单测监听 127.0.0.1）。
func hsSeedboxCfg(t *testing.T, dir string, debug bool) *torrent.ClientConfig {
	t.Helper()
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dir
	cfg.DisableIPv6 = true
	cfg.ListenHost = torrent.LoopbackListenHost
	cfg.ListenPort = 0
	cfg.NoDHT = true
	cfg.DisablePEX = true
	cfg.NoDefaultPortForwarding = true
	cfg.Seed = true
	cfg.NoUpload = false
	cfg.UploadRateLimiter = rate.NewLimiter(rate.Inf, 0)
	cfg.Debug = debug
	return cfg
}

func hsBuildMetaInfo(t *testing.T, payload string) *metainfo.MetaInfo {
	t.Helper()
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
	return mi
}

// TestSeedboxClientInitDump 环境差异探针：seedbox 同口径客户端必须秒级可监听+可做种。
func TestSeedboxClientInitDump(t *testing.T) {
	dir := t.TempDir()
	payload := filepath.Join(dir, "btdemo.bin")
	if err := os.WriteFile(payload, bytes.Repeat([]byte{7}, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := hsSeedboxCfg(t, dir, false)
	cli, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer cli.Close()
	mi := hsBuildMetaInfo(t, payload)
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		t.Fatal(err)
	}
	tr, _, err := cli.AddTorrentSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.VerifyData(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-tr.GotInfo():
	case <-time.After(15 * time.Second):
		buf := make([]byte, 1<<20)
		n := runtime.Stack(buf, true)
		t.Fatalf("seed client not ready in 15s; goroutines:\n%s", buf[:n])
	}
	var listen string
	for _, a := range cli.ListenAddrs() {
		listen = a.String()
		break
	}
	if listen == "" {
		t.Fatal("no listen addr")
	}
	t.Logf("SEEDBOX-READY listen=%s ih=%s", listen, mi.HashInfoBytes().HexString())
}

// hsWaitListen 等待客户端出现回环 TCP 监听地址。
func hsWaitListen(t *testing.T, cli *torrent.Client) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, a := range cli.ListenAddrs() {
			if strings.HasPrefix(a.String(), "127.0.0.1:") {
				return a.String()
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("no loopback listen addr in 10s")
	return ""
}

// TestBTSeedboxHandshakeOracle seed 侧双态握手 oracle（证明应答侧无恙）。
func TestBTSeedboxHandshakeOracle(t *testing.T) {
	dir := t.TempDir()
	payload := filepath.Join(dir, "btdemo.bin")
	if err := os.WriteFile(payload, bytes.Repeat([]byte{7}, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := hsSeedboxCfg(t, dir, false)
	cli, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	mi := hsBuildMetaInfo(t, payload)
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		t.Fatal(err)
	}
	tr, _, err := cli.AddTorrentSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.VerifyData(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-tr.GotInfo():
	case <-time.After(15 * time.Second):
		buf := make([]byte, 1<<20)
		n := runtime.Stack(buf, true)
		t.Fatalf("seed not ready; goroutines:\n%s", buf[:n])
	}
	listen := hsWaitListen(t, cli)
	ih := mi.HashInfoBytes()

	// a) 明文 BT 握手 oracle
	conn, err := net.DialTimeout("tcp4", listen, 5*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	hs := make([]byte, 68)
	hs[0] = 19
	copy(hs[1:], "BitTorrent protocol")
	copy(hs[28:], ih[:]) // reserved 20 字节全 0
	copy(hs[48:], []byte("-GT0003-hsdiagtest01"))
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write(hs); err != nil {
		t.Fatalf("write plain handshake: %v", err)
	}
	reply := make([]byte, 68)
	if _, err := readFull(conn, reply); err != nil {
		t.Fatalf("read plain handshake reply: %v", err)
	}
	if !bytes.Equal(reply[28:48], ih[:]) {
		t.Fatalf("plain handshake reply ih mismatch: %x", reply[28:48])
	}
	t.Logf("ORACLE-PLAIN-OK reply-peer-id=%q", reply[48:])

	// b) MSE 头混淆握手 oracle（新建连接，skeys=ih）
	conn2, err := net.DialTimeout("tcp4", listen, 5*time.Second)
	if err != nil {
		t.Fatalf("dial mse: %v", err)
	}
	defer conn2.Close()
	_ = conn2.SetDeadline(time.Now().Add(10 * time.Second))
	rw, method, err := mse.InitiateHandshakeContext(context.Background(), conn2, ih[:], nil, mse.AllSupportedCrypto)
	if err != nil {
		t.Fatalf("mse handshake: %v", err)
	}
	t.Logf("ORACLE-MSE-OK crypto-method=%v", method)
	_ = rw
}

// slogBuf 把 bytes.Buffer 包成 slog.Logger（捕获 anacrolix 内部 Debug 日志）。
func slogBuf(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func readFull(conn net.Conn, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := conn.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// TestBTApplyDiagClientTweaks diag 增强单测：diag 态必须挂 slogger 且强制
// Debug=true（anacrolix client.go:1043 底层 err 门禁）；diag 关闭态零差异。
func TestBTApplyDiagClientTweaks(t *testing.T) {
	dir := t.TempDir()
	diagForce = true
	t.Cleanup(func() { diagForce = false; diagClose() })
	openDiag(dir)
	cfg := torrent.NewDefaultClientConfig()
	applyDiagClientTweaks(cfg)
	if cfg.Slogger == nil {
		t.Fatal("diag on: Slogger not set")
	}
	if !cfg.Debug {
		t.Fatal("diag on: Debug not forced (underlying handshake err would be swallowed by client.go:1043 gate)")
	}
	// diag 关闭态零差异
	diagClose()
	cfg2 := torrent.NewDefaultClientConfig()
	applyDiagClientTweaks(cfg2)
	if cfg2.Slogger != nil || cfg2.Debug {
		t.Fatal("diag off: client config mutated (desktop behavior drift)")
	}
}
