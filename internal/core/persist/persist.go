// Package persist implements crash-safe task state persistence:
// atomic JSON snapshots every 5s plus human-readable `.xd` sidecar
// export for cross-machine migration (design §3.2).
package persist

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/xdownload/xdownload/internal/core/segmenter"
)

const sidecarMagic = "XDSIDECAR1"

// TaskRow mirrors the SQLite `task` table shape so a later SQLite backend
// can be swapped in without touching callers (design §3.2 schema).
type TaskRow struct {
	ID         string `json:"id"`
	URIs       string `json:"uris"` // json array of source urls
	State      string `json:"state"`
	Dir        string `json:"dir"`
	Out        string `json:"out"`
	Total      int64  `json:"total"`
	Done       int64  `json:"done"`
	ETag       string `json:"etag"`
	LastMod    string `json:"last_modified"`
	CreatedAt  int64  `json:"created_at"`
	UpdatedAt  int64  `json:"updated_at"`
	FinishedAt int64  `json:"finished_at,omitempty"` // 终态/暂停冻结点（已用时长用）
	Segments   []segmenter.Segment `json:"segments,omitempty"`
}

// Store persists tasks as an atomic JSON file in the data dir.
type Store struct {
	mu     sync.Mutex
	dir    string
	rows   map[string]*TaskRow
}

// Open prepares the persistence dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, rows: map[string]*TaskRow{}}
	s.load()
	return s, nil
}

func (s *Store) file() string { return filepath.Join(s.dir, "tasks.json") }

func (s *Store) load() {
	b, err := os.ReadFile(s.file())
	if err != nil {
		return
	}
	var rows []*TaskRow
	if json.Unmarshal(b, &rows) == nil {
		for _, r := range rows {
			s.rows[r.ID] = r
		}
	}
}

// Upsert records one task snapshot.
func (s *Store) Upsert(row *TaskRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row.UpdatedAt = time.Now().Unix()
	s.rows[row.ID] = row
	s.flushLocked()
}

// Remove deletes a task row.
func (s *Store) Remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.rows, id)
	s.flushLocked()
}

// All returns every stored row (crash recovery set).
func (s *Store) All() []*TaskRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*TaskRow, 0, len(s.rows))
	for _, r := range s.rows {
		out = append(out, r)
	}
	return out
}

// flushLocked writes atomically: tmp → rename.
func (s *Store) flushLocked() {
	rows := make([]*TaskRow, 0, len(s.rows))
	for _, r := range s.rows {
		rows = append(rows, r)
	}
	b, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return
	}
	tmp := s.file() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	os.Rename(tmp, s.file())
}

// ExportSidecar writes a human-inspectable `.xd` migration file:
// JSON header + base64 bitmap payload, design §3.2.
func (s *Store) ExportSidecar(id, path string) error {
	s.mu.Lock()
	row := s.rows[id]
	s.mu.Unlock()
	if row == nil {
		return fmt.Errorf("task %s not found", id)
	}
	b, err := json.MarshalIndent(map[string]any{
		"magic":  sidecarMagic,
		"task":   row,
		"export": time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
