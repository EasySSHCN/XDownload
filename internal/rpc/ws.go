package rpc

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"time"

	"github.com/gorilla/websocket"
)

// ServeWS 挂载 /ws：WebSocket 实时推送任务快照（500ms 节流）。
// 鉴权：?token=xxx（aria2 兼容）。
func (s *Server) ServeWS(mux *http.ServeMux) {
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != s.token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		up := websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true }, // 仅本机
		}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				snap := s.snapshotJSON()
				conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if err := conn.WriteMessage(websocket.TextMessage, snap); err != nil {
					return
				}
			}
		}
	})
}

// snapshotJSON 汇总所有任务为一次推送的 JSON 快照。
func (s *Server) snapshotJSON() []byte {
	all := s.sched.List(nil)
	tasks := make([]map[string]any, 0, len(all))
	for _, t := range all {
		tasks = append(tasks, map[string]any{
			"gid": t.ID,
			// R-20261207-014：WS 快照与 aria2 RPC 同词表透出（done→complete、
			// probing/running/merging→active），WebUI 状态字面量已同步。
			"status":          ariaStatus(t.State),
			"totalLength":     fmt2s(t.Total),
			"completedLength": fmt2s(t.Done),
			"downloadSpeed":   fmt2s(t.Speed),
			"created":         fmt2s(t.Created().Unix()),
			"elapsed":         fmt2s(t.ElapsedSec()),
			// BTERR/BTPHASE-20261202：失败原因与 BT 发现阶段提示随 WS 快照下发
			"errorMessage": t.ErrMsg,
			"statusText":   t.StatusText,
			"files": []map[string]any{{
				"path":     t.Out,
				"fullPath": filepath.ToSlash(filepath.Join(t.Dir, t.Out)),
			}},
		})
	}
	b, _ := json.Marshal(map[string]any{"t": time.Now().UnixMilli(), "tasks": tasks})
	return b
}

func fmt2s(n int64) string {
	bs, _ := json.Marshal(n)
	return string(bs)
}
