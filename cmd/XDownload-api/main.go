// XDownload 官网 API 服务（v1.0）：
//   /v1/update/check                升级清单（读 versions.json）
//   /v1/update/download/{ver}/{f}   分发包下载（releases 目录）
//   /v1/trackers                    tracker 兜底列表
//   /v1/telemetry                   匿名计数（内存）
// 部署：任意 VPS；亦可移植 Cloudflare Workers。
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	addr      = flag.String("addr", ":8200", "监听地址")
	relDir    = flag.String("releases", "./releases", "分发包目录")
	verFile   = flag.String("versions", "./versions.json", "版本清单文件")
	dataDir   = flag.String("data", ".", "数据目录（feedback.json 等）")
	// R-20261209-001 OTA-BRIDGE 换钥平稳过渡分流（默认关闭，仅线上 unit 显式开启）：
	// ver ∈ [legacy-ver-min, legacy-ver-max] 的客户端改发 -legacy-manifest 清单。
	// 背景：2026-12-08 泄漏换钥收敛（R-20261208-001）后，K1 信任客户端
	// （v1.3.2~v1.4.5 内嵌 3b7bc753，见各版本 exe 内嵌串实证）无法验证新钥
	// （7bcfa9d8）签名的 v1.4.7 包 → OTA「ed25519 signature mismatch」断代。
	// 桥接语义：分流带内发 v1.4.6 清单（K1 签名，已验签 PASS）；v1.4.6 客户端
	// 信任集含新钥（双钥注入），其 ver=1.4.6 已出带 → 下一轮 check 吃 v1.4.7
	// 新钥包 → 两跳自动收敛到最新。关闭过渡 = 删除 legacy 清单文件或移除 unit
	// 参数并重启；文件缺失时本分流静默回退主清单（自然失效，零风险）。
	legacyFile = flag.String("legacy-manifest", "", "OTA 换钥过渡分流清单文件绝对路径（空=关闭分流；文件缺失自动回退主清单）")
	legacyMin  = flag.String("legacy-ver-min", "1.3.2", "OTA 过渡分流客户端版本下限（含；K1 信任最早版本 v1.3.2）")
	legacyMax  = flag.String("legacy-ver-max", "1.4.5", "OTA 过渡分流客户端版本上限（含；v1.4.6 起双钥信任可直接吃新钥包）")
	teleMu    sync.Mutex
	teleCount = map[string]int{}
	fbMu      sync.Mutex
)

func readFeedback() []map[string]any {
	b, err := os.ReadFile(filepath.Join(*dataDir, "feedback.json"))
	if err != nil {
		return []map[string]any{}
	}
	var list []map[string]any
	if json.Unmarshal(b, &list) == nil {
		return list
	}
	return []map[string]any{}
}

func loadManifest(version string) (map[string]any, bool) {
	name := filepath.Join(*relDir, "versions", version+".json")
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, false
	}
	var m map[string]any
	if json.Unmarshal(b, &m) == nil {
		return m, true
	}
	return nil, false
}

// loadManifestFile 读取显式路径清单（R-20261209-001 过渡分流用，区别于
// loadManifest 的 releases/versions/<ver>.json 约定）。
func loadManifestFile(path string) map[string]any {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) == nil {
		return m
	}
	return nil
}

// parseVer3 解析客户端版本号为三段整数。客户端经 -ldflags 注入 main.version
// 带 v 前缀（如 v1.3.10），check URL ver 参数随之带前缀——必须容忍；
// 非法输入（空/非数字/超三段/段过长）返回 false → 不入带（回主清单，
// 工具链冒烟 ver=0.0.1、空 ver 等一律不受分流影响）。
func parseVer3(s string) ([3]int, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, p := range parts {
		if p == "" || len(p) > 9 {
			return [3]int{}, false
		}
		n := 0
		for _, c := range p {
			if c < '0' || c > '9' {
				return [3]int{}, false
			}
			n = n*10 + int(c-'0')
		}
		out[i] = n
	}
	return out, true
}

// verLE 三段版本号 a <= b。
func verLE(a, b [3]int) bool {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return true
}

func main() {
	flag.Parse()
	mux := http.NewServeMux()

	mux.HandleFunc("/v1/update/check", func(w http.ResponseWriter, r *http.Request) {
		ver := r.URL.Query().Get("ver")
		latest, _ := loadManifest("latest")
		if latest == nil {
			latest, _ = loadManifest(ver)
		}
		// R-20261209-001：过渡分流（见 flags 注释）。ver 解析失败/出带/分流
		// 文件缺失 → served 维持主清单，行为与历史完全一致。
		served := latest
		if *legacyFile != "" {
			if cv, ok := parseVer3(ver); ok {
				if minV, okMin := parseVer3(*legacyMin); okMin {
					if maxV, okMax := parseVer3(*legacyMax); okMax {
						if verLE(minV, cv) && verLE(cv, maxV) {
							if lm := loadManifestFile(*legacyFile); lm != nil {
								served = lm
								log.Printf("[ota-bridge] ver=%s -> legacy %v", ver, lm["version"])
							}
						}
					}
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "max-age=60")
		if served == nil {
			w.Write([]byte(`{}`))
			return
		}
		if v, _ := served["version"].(string); v == ver {
			w.Write([]byte(`{}`)) // 已是最新
			return
		}
		json.NewEncoder(w).Encode(served)
	})

	mux.HandleFunc("/v1/update/download/", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/update/download/"), "/")
		if len(parts) != 2 || strings.Contains(parts[0]+parts[1], "..") {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(*relDir, parts[0], parts[1]))
	})

	mux.HandleFunc("/v1/trackers", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`["udp://tracker.opentrackr.org:1337/announce","udp://open.demonii.com:1337/announce","https://tracker.torrent.eu.org:443/announce"]`))
	})

	mux.HandleFunc("/v1/telemetry", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Ver string `json:"ver"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		teleMu.Lock()
		teleCount[body.Ver]++
		teleMu.Unlock()
		w.Write([]byte("ok"))
	})

	// 使用反馈：写入 feedback.json（后台管理页可见）
	mux.HandleFunc("/v1/feedback", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Contact string `json:"contact"`
			Type    string `json:"type"`
			Body    string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		fbMu.Lock()
		list := readFeedback()
		list = append(list, map[string]any{
			"t": time.Now().Format(time.RFC3339), "contact": body.Contact,
			"type": body.Type, "body": body.Body, "st": "待回复",
		})
		b, _ := json.MarshalIndent(list, "", "  ")
		os.WriteFile(filepath.Join(*dataDir, "feedback.json"), b, 0o644)
		fbMu.Unlock()
		w.Write([]byte("ok"))
	})

	log.Printf("XDownload API listening on %s (releases=%s)", *addr, *relDir)
	log.Fatal(http.ListenAndServe(*addr, mux))
}
