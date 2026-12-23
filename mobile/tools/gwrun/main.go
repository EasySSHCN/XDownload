package main

// gwrun2：XDownload 网关 runner（持久版，源 tmp/gwrun2 迁入 mobile/tools/gwrun）。
// -gateway 127.0.0.1:22345  v2 网关（/gw/pair /gw/rpc /gw/events，token 门）
// -legacy :22447            legacy R1 网关（无 /gw/pair，token 门 rpc+events 同引擎）
// -fixture :22446           静态 http 文件服务器（http://host:22446/f.bin）
// -webui <dir>              根路径挂 WebUI（缺省 = 内嵌 internal/webui/dist 单文件；
//                           显式目录 = H-102 外挂调试口，须含 index.html）
// GWRUN2-UI-20261223：v2 网关默认挂 WebUI 静态面（/ → dist index.html）与
// legacy /jsonrpc 兼容路由（壳 EngineWatch aria2.* 轮询），并开每请求访问日志
// （REQ 行，query 不落盘）供 E2E 双侧对账。
// 窗三用法：gwrun2.exe -gateway 127.0.0.1:22345 -token <TOKEN> -datadir <DATA_DIR>
// （22345 对外监听属 LB 已批规则；本工具默认回环绑定，BT 子系统监听口径由
// enginefacade/internal/gateway 按 AGENTS 第 15 条 127.0.0.1 承接，本文件无独立 BT 绑定面。）
import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/xdownload/xdownload/internal/enginefacade"
	"github.com/xdownload/xdownload/internal/gateway"
	"github.com/xdownload/xdownload/internal/webui"
)

func main() {
	gw := flag.String("gateway", "127.0.0.1:22345", "v2 gateway bind")
	legacy := flag.String("legacy", "", "legacy R1 gateway bind (no /gw/pair)")
	fixture := flag.String("fixture", "", "fixture file server bind")
	fixturePath := flag.String("fixturefile", "", "file to serve at /f.bin")
	token := flag.String("token", "", "rpc token")
	dataDir := flag.String("datadir", "", "engine data dir")
	webuiDir := flag.String("webui", "", "serve WebUI from this dir (empty = embedded internal/webui/dist)")
	btLoopback := flag.Bool("bt-loopback", false, "DEBUG-ONLY: bind BT listeners to loopback")
	btNoDHT := flag.Bool("bt-nodht", false, "DEBUG-ONLY: disable DHT for loopback rehearsals")
	btDebug := flag.Bool("bt-debug", false, "DEBUG-ONLY: log BT handshake diagnostics")
	btNoPublicTrackers := flag.Bool("bt-no-public-trackers", false, "DEBUG-ONLY: skip built-in public tracker injection")
	flag.Parse()
	if *token == "" || *dataDir == "" {
		log.Fatal("token and datadir required")
	}
	// GW-DATADIR-FIX-20261223：-datadir 未预建时 enginefacade 内 BT manager 创建
	// 失败会被静默忽略（task.add 才报 E_INTERNAL "BT subsystem unavailable"）。
	// 装配面启动即建数据根与 bt 子目录并验证可写，失败明确退出，不静默半初始化。
	btDir := filepath.Join(*dataDir, "bt")
	for _, d := range []string{*dataDir, btDir} {
		if merr := os.MkdirAll(d, 0o755); merr != nil {
			log.Fatalf("datadir: mkdir %s: %v", d, merr)
		}
	}
	probe := filepath.Join(btDir, ".gwrun2-write-probe")
	if perr := os.WriteFile(probe, []byte("ok"), 0o600); perr != nil {
		log.Fatalf("datadir: bt dir not writable %s: %v", btDir, perr)
	}
	_ = os.Remove(probe)
	log.Printf("DATADIR_READY=%s bt=%s", *dataDir, btDir)
	if *webuiDir != "" {
		// H-102 外挂 WebUI 调试口：显式指定时静态页从该目录读（改 UI 免重编）；
		// 校验失败直接中止，不静默回落内嵌页。
		if uerr := webui.SetExternalDir(*webuiDir); uerr != nil {
			log.Fatalf("webui dir: %v", uerr)
		}
	}
	// WebUI 静态面 token 门禁与桌面 /ui/ 口径一致：?token= 首访发 xd_token 会话
	// cookie，子资源免重复携带；401 文案不带 token 内容。
	webui.SetAuthToken(*token)
	// GW3-FIX-20261223 缺口①：SPA fallback —— GET /gw 与任意相对资源回落
	// index.html（壳 gwBase=/gw/ 形态 ArkWeb 根加载 <gwBase> 命中本面）。
	webui.SetSPAFallback(true)
	eng, err := enginefacade.New(enginefacade.Options{
		DataDir: *dataDir, Version: "2.0.0",
		BTLoopbackListen: *btLoopback, BTNoDHT: *btNoDHT, BTDebug: *btDebug,
		BTNoPublicTrackers: *btNoPublicTrackers,
	})
	if err != nil {
		log.Fatalf("enginefacade.New: %v", err)
	}
	if _, ferr := eng.Start(nil); ferr != nil {
		log.Fatalf("engine.start: %v", ferr)
	}
	if st := eng.State(); st != enginefacade.StateRunning {
		log.Fatalf("engine.start: state=%q want %q", st, enginefacade.StateRunning)
	}
	log.Printf("ENGINE_STARTED state=%s", enginefacade.StateRunning)
	srv, err := gateway.New(eng, *token)
	if err != nil {
		log.Fatalf("gateway.New: %v", err)
	}
	srv.SetWebUI(webui.Handler())
	srv.EnableLegacyJSONRPC()
	srv.SetAccessLog(log.Printf)
	addr, err := srv.Start(*gw)
	if err != nil {
		log.Fatalf("gateway start: %v", err)
	}
	log.Printf("GATEWAY_LISTEN=%s webui=%s jsonrpc=on", addr, webui.ExternalDir())
	if *legacy != "" {
		lsrv, lerr := gateway.New(eng, *token)
		if lerr != nil {
			log.Fatalf("legacy gateway.New: %v", lerr)
		}
		// legacy R1 网关同样暴露 /jsonrpc + WebUI（桌面引擎 legacy 口径根路径本就有这两面）。
		lsrv.SetWebUI(webui.Handler())
		lsrv.EnableLegacyJSONRPC()
		lsrv.SetAccessLog(log.Printf)
		laddr, lerr := lsrv.Start(*legacy)
		if lerr != nil {
			log.Fatalf("legacy gateway start: %v", lerr)
		}
		log.Printf("LEGACY_LISTEN=%s", laddr)
	}
	if *fixture != "" && *fixturePath != "" {
		mux := http.NewServeMux()
		mux.HandleFunc("/f.bin", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeFile(w, r, *fixturePath)
		})
		go func() {
			if e2 := http.ListenAndServe(*fixture, mux); e2 != nil {
				log.Printf("FIXTURE_ERR=%v", e2)
			}
		}()
		log.Printf("FIXTURE_LISTEN=%s file=%s", *fixture, *fixturePath)
	}
	// 心跳打点：每 5s 打一次 engine state，供收尾日志对账
	go func() {
		for {
			time.Sleep(5 * time.Second)
			b, _ := json.Marshal(map[string]string{"state": eng.State()})
			log.Printf("TICK %s", b)
		}
	}()
	fmt.Fprintln(os.Stderr, "GWRUN2_READY")
	select {}
}
