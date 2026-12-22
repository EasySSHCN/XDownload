// Command xd-seedbox —— 本地回环/LAN BT 种子源 fixture（LEAD 2026-12-22 批准）。
//
// 用途：为 BT 复验/收尾真机窗提供「有源磁力」实测源：对 payload（文件或目录）
// 构建 metainfo，做种，输出可用的 magnet URI（含 x.pe 直连对端，无需 tracker）
// 与 .torrent 文件后常驻做种，直到 Ctrl+C。
//
// 监听口径（LB 2026-12-22 零容忍）：默认只绑 127.0.0.1（-host 显式指定才放开；
// 真机窗由操作员显式传 PC 的 LAN IP，本工具不默认对外监听）。
// 口径区分（LEAD 2026-12-22 确认）：测试 mock/单测 = 127.0.0.1 强制；
// seedbox 真机窗 = LAN 监听属设计内（需 LB 防火墙允许专用网络一次）。
// DHT/PEX/UPnP 全关，纯 x.pe 直连，零 tracker、零外呼。
//
// 用法：
//
//	go run ./cmd/xd-seedbox -payload <文件或目录> [-name <种子名>] [-size 2MB]
//	    [-host 127.0.0.1] [-port 0] [-dataDir <做种数据目录>]
//	    [-magnet-out <magnet.txt>] [-torrent-out <x.torrent>]
//
// 输出（stdout）：
//
//	SEEDBOX_INFOHASH=<40hex>
//	SEEDBOX_MAGNET=magnet:?xt=urn:btih:<40hex>&dn=<name>&x.pe=<ip>:<port>
//	SEEDBOX_LISTEN=<ip>:<port>
//	SEEDBOX_READY
package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"golang.org/x/time/rate"
)

func main() {
	payload := flag.String("payload", "", "seed payload: file or dir path; empty = synthetic random file")
	name := flag.String("name", "xd-seedbox", "name within torrent (dn)")
	size := flag.Int64("size", 2<<20, "synthetic payload size (bytes), only when -payload empty")
	host := flag.String("host", "127.0.0.1", "listen address (default loopback; device window passes PC LAN IP explicitly)")
	port := flag.Int("port", 0, "listen port (0=random)")
	dataDir := flag.String("dataDir", "", "seed data/client dir (default temp dir)")
	magnetOut := flag.String("magnet-out", "", "write magnet URI to file (optional)")
	torrentOut := flag.String("torrent-out", "", "write .torrent file path (optional)")
	// HS-ADAPTER-20261222 DEBUG-ONLY：握手期读/写错误透出到 stderr（含
	// 「while reading: EOF」同型），仅回环复现窗口使用；生产口径不受影响。
	debugHS := flag.Bool("debug-handshake", false, "DEBUG-ONLY: log anacrolix handshake/dial errors to stderr")
	flag.Parse()

	// BT-REGRESS-20261222 根因修复：payload 给出时 dataDir 默认取 payload
	// 所在目录。原实现默认临时目录 ⇒ VerifyData 读 <temp>/<base(payload)>
	// 不存在 ⇒ 全部 piece correct=false ⇒ 种子端自身数据不完整、accept 后
	// 立即 "rejecting accepted conn: don't want conns right now" 拒连——
	// 真机 bt-v/bt-diag3 两窗「零入站握手/EOF」与 PC 复跑「零下载」的共同
	// 根因（引擎拨号路径全程健康，PC seedbox err 日志 14 次拒连实证）。
	root := *dataDir
	if root == "" {
		if *payload != "" {
			abs, err := filepath.Abs(*payload)
			if err != nil {
				fail("payload abs: %v", err)
			}
			root = filepath.Dir(abs)
		} else {
			var err error
			root, err = os.MkdirTemp("", "xd-seedbox-*")
			if err != nil {
				fail("temp dir: %v", err)
			}
		}
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		fail("dataDir: %v", err)
	}

	src := *payload
	if src == "" {
		buf := make([]byte, 1<<20)
		if _, err := rand.Read(buf[:]); err != nil {
			fail("rand: %v", err)
		}
		// HS-ADAPTER-20261222 FIX：原 `*size/1<<20` 因运算符优先级实际是
		// (*size/1)<<20（2MB 默认值 ⇒ ≈2.2e12 次 1MB rand.Read）⇒ seedbox
		// 默认参数下永远卡在 SEEDBOX_READY 之前（矩阵腿起不来的直接原因）。
		// 改为显式 MB 段数：ceil(size/1MiB)-1 次补读。
		mb := (*size + (1 << 20) - 1) / (1 << 20)
		for i := int64(1); i < mb; i++ {
			if _, err := rand.Read(buf[:]); err != nil {
				fail("rand: %v", err)
			}
		}
		src = filepath.Join(root, *name+".bin")
		if err := os.WriteFile(src, buf[:min64(*size, int64(len(buf)))], 0o644); err != nil {
			fail("write payload: %v", err)
		}
	}

	// 构建 metainfo（与 e2e_local_test 同口径：info.BuildFromFilePath）。
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(src); err != nil {
		fail("build info: %v", err)
	}
	if info.Name == "" {
		info.Name = filepath.Base(src)
	}
	mi := &metainfo.MetaInfo{}
	b, err := bencode.Marshal(info)
	if err != nil {
		fail("bencode info: %v", err)
	}
	mi.InfoBytes = b
	hash := mi.HashInfoBytes()

	if *torrentOut != "" {
		tb, err := bencode.Marshal(mi)
		if err != nil {
			fail("bencode torrent: %v", err)
		}
		if err := os.WriteFile(*torrentOut, tb, 0o644); err != nil {
			fail("write torrent: %v", err)
		}
	}

	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = root
	cfg.DisableIPv6 = true
	cfg.ListenHost = func(string) string { return *host }
	cfg.ListenPort = *port
	cfg.NoDHT = true
	cfg.DisablePEX = true
	cfg.NoDefaultPortForwarding = true
	cfg.Seed = true
	cfg.NoUpload = false
	cfg.UploadRateLimiter = rate.NewLimiter(rate.Inf, 0)
	if *debugHS { // DEBUG-ONLY（HS-ADAPTER-20261222）：底层握手 err 透出 stderr
		cfg.Slogger = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
		cfg.Debug = true
	}
	cli, err := torrent.NewClient(cfg)
	if err != nil {
		fail("client: %v", err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		fail("spec: %v", err)
	}
	t, _, err := cli.AddTorrentSpec(spec)
	if err != nil {
		fail("add: %v", err)
	}
	if err := t.VerifyData(); err != nil {
		fail("verify: %v", err)
	}
	<-t.GotInfo()
	// BT-REGRESS-20261222：SEEDBOX_READY 之前必须等 VerifyData 全部 piece
	// 校验完成——READY 不再只是「info 到手」，而是「数据可服务」；校验不过
	// 直接 fail（宁可起不来，不做假源）。
	deadline := time.Now().Add(120 * time.Second)
	for {
		if t.Stats().PiecesComplete >= t.NumPieces() {
			break
		}
		if time.Now().After(deadline) {
			fail("verify data not complete within 120s (pieces=%d/%d)",
				t.Stats().PiecesComplete, t.NumPieces())
		}
		time.Sleep(100 * time.Millisecond)
	}
	var listen string
	for _, a := range cli.ListenAddrs() {
		listen = a.String()
		break
	}
	magnet := fmt.Sprintf("magnet:?xt=urn:btih:%s&dn=%s&x.pe=%s", hex.EncodeToString(hash[:]), *name, listen)
	fmt.Printf("SEEDBOX_INFOHASH=%s\n", hash.HexString())
	fmt.Printf("SEEDBOX_MAGNET=%s\n", magnet)
	fmt.Printf("SEEDBOX_LISTEN=%s\n", listen)
	if *magnetOut != "" {
		if err := os.WriteFile(*magnetOut, []byte(magnet+"\n"), 0o644); err != nil {
			fail("write magnet: %v", err)
		}
	}
	fmt.Println("SEEDBOX_READY")

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	_ = cli.Close()
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func fail(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "xd-seedbox: "+f+"\n", a...)
	os.Exit(1)
}
