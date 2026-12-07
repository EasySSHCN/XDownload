package ext

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Storage is a simple JSON-backed key/value store handed to extensions for
// persisting small state (tokens, counters, last-seen ids). Values are
// strings; extensions convert richer types on the JS side. Every mutation
// is persisted immediately so a crash cannot lose the last write.
type Storage struct {
	mu   sync.Mutex
	path string
	data map[string]string
}

// NewStorage creates an empty in-memory store bound to path. Call Load to
// hydrate from disk.
func NewStorage(path string) *Storage {
	return &Storage{path: path, data: make(map[string]string)}
}

// Load reads the backing file into memory. A missing file is not an error:
// the store simply starts empty.
func (s *Storage) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			s.data = make(map[string]string)
			return nil
		}
		return fmt.Errorf("ext: storage load %s: %w", s.path, err)
	}
	var data map[string]string
	if err := json.Unmarshal(raw, &data); err != nil {
		return fmt.Errorf("ext: storage load %s: %w", s.path, err)
	}
	if data == nil {
		data = make(map[string]string)
	}
	s.data = data
	return nil
}

// Save serializes the in-memory map to the backing file (sorted keys for
// stable diffs). The parent directory is created on demand.
func (s *Storage) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

func (s *Storage) saveLocked() error {
	if dir := filepath.Dir(s.path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("ext: storage mkdir %s: %w", dir, err)
		}
	}
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return fmt.Errorf("ext: storage marshal: %w", err)
	}
	// 原子落盘（与 config.Save / persist 同款）：先写 .tmp 再 rename。直接
	// WriteFile 目标文件是"先截断后写"，崩溃/断电落在中间会留下半个 JSON，
	// 下次 Load 整表报错——与"崩溃零丢失"的设计承诺相悖（R-20261207 终审修正）。
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		_ = os.Remove(tmp) // 半截临时文件不残留
		return fmt.Errorf("ext: storage save %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("ext: storage save %s: %w", s.path, err)
	}
	return nil
}

// Get returns the value stored under key.
func (s *Storage) Get(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data[key]
	return v, ok
}

// Set stores value under key and persists synchronously.
func (s *Storage) Set(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[key] = value
	return s.saveLocked()
}

// Delete removes key and persists synchronously. Deleting an absent key is
// a no-op.
func (s *Storage) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data[key]; !ok {
		return nil
	}
	delete(s.data, key)
	return s.saveLocked()
}

// Keys returns all stored keys in sorted order.
func (s *Storage) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(s.data))
	for k := range s.data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
