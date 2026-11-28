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

func main() {
	flag.Parse()
	mux := http.NewServeMux()

	mux.HandleFunc("/v1/update/check", func(w http.ResponseWriter, r *http.Request) {
		ver := r.URL.Query().Get("ver")
		latest, _ := loadManifest("latest")
		if latest == nil {
			latest, _ = loadManifest(ver)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "max-age=60")
		if latest == nil {
			w.Write([]byte(`{}`))
			return
		}
		if v, _ := latest["version"].(string); v == ver {
			w.Write([]byte(`{}`)) // 已是最新
			return
		}
		json.NewEncoder(w).Encode(latest)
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
