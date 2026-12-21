package persist

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// E-04：TaskRow 新增 started_at / completed_at（可空 epoch 秒）与 connections。
// 落盘键、回读值、旧档缺键为 null 的语义在此锁定（scheduler 侧语义测试见
// scheduler_e04_test.go）。
func TestE04RowTimesAndConnectionsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	started, completed := int64(1700000100), int64(1700000200)
	s.Upsert(&TaskRow{
		ID: "e04-row", URIs: `["http://example.invalid/a.bin"]`, State: "done",
		StartedAt: &started, CompletedAt: &completed, Connections: 7,
	})
	s.Flush()
	if err := s.LastError(); err != nil {
		t.Fatalf("flush lastErr: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "tasks.json"))
	if err != nil {
		t.Fatalf("read tasks.json: %v", err)
	}
	text := string(raw)
	for _, key := range []string{
		`"started_at": 1700000100`,
		`"completed_at": 1700000200`,
		`"connections": 7`,
	} {
		if !strings.Contains(text, key) {
			t.Fatalf("tasks.json missing %s:\n%s", key, text)
		}
	}

	s2, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	rows := s2.All()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	got := rows[0]
	if got.StartedAt == nil || *got.StartedAt != started {
		t.Fatalf("StartedAt = %v, want %d", got.StartedAt, started)
	}
	if got.CompletedAt == nil || *got.CompletedAt != completed {
		t.Fatalf("CompletedAt = %v, want %d", got.CompletedAt, completed)
	}
	if got.Connections != 7 {
		t.Fatalf("Connections = %d, want 7", got.Connections)
	}
}

// E-04：旧 tasks.json 行缺 started_at/completed_at/connections 键 → 反序列化为
// nil/0；下次 flush 显式补出 null 键（connections 0 省略键，语义 = 跟随默认）。
func TestE04LegacyRowMissingKeysAreNull(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"schemaVersion":2,"rows":[` +
		`{"id":"legacy-e04","uris":"[\"http://127.0.0.1:9/x.bin\"]","state":"paused",` +
		`"dir":"D:\\d","out":"x.bin","total":10,"done":4,"etag":"","last_modified":"",` +
		`"created_at":1700000000,"updated_at":1700000000}]}`
	if err := os.WriteFile(filepath.Join(dir, "tasks.json"), []byte(legacy), 0o644); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	rows := s.All()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].StartedAt != nil || rows[0].CompletedAt != nil {
		t.Fatalf("legacy row times must be nil, got %v / %v", rows[0].StartedAt, rows[0].CompletedAt)
	}
	if rows[0].Connections != 0 {
		t.Fatalf("legacy row Connections = %d, want 0", rows[0].Connections)
	}

	// 重新 Upsert 同一行（值保持 nil/0）并 flush：新键显式落 null。
	s.Upsert(rows[0])
	s.Flush()
	raw, err := os.ReadFile(filepath.Join(dir, "tasks.json"))
	if err != nil {
		t.Fatalf("read after flush: %v", err)
	}
	text := string(raw)
	for _, key := range []string{`"started_at": null`, `"completed_at": null`} {
		if !strings.Contains(text, key) {
			t.Fatalf("flushed tasks.json missing %s:\n%s", key, text)
		}
	}
	if strings.Contains(text, `"connections"`) {
		t.Fatalf("connections=0 must stay omitted:\n%s", text)
	}

	var env snapshotFile
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal flushed snapshot: %v", err)
	}
	if len(env.Rows) != 1 || env.Rows[0].StartedAt != nil || env.Rows[0].CompletedAt != nil {
		t.Fatalf("flushed row times = %+v", env.Rows)
	}
}
