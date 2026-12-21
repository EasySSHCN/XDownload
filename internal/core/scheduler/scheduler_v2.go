package scheduler

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/xdownload/xdownload/internal/core/bt"
)

// v2 scheduler helpers: waiting-queue reorder, task field updates, BT safety
// validators. All mutations keep the existing persist/flush discipline.

var (
	// ErrReorderNotWaiting is returned when task.reorder targets a task that
	// is not currently queued in StateWaiting.
	ErrReorderNotWaiting = errors.New("task is not waiting in the queue")
	// ErrReorderOutOfRange is returned when toIndex is outside the queue.
	ErrReorderOutOfRange = errors.New("toIndex out of range")
)

// TaskConnectionsCap returns the task's configured connection cap (v2
// semantics for TaskSummary.connections: the limit, not the active count;
// LEAD 裁定③ 2026-12-20). 0 task override follows the scheduler default via
// the lock-free atomic snapshot — callers may hold the facade lock, so this
// MUST NOT acquire s.mu (deadlock e.mu→s.mu 实证 2026-12-20).
func (s *Scheduler) TaskConnectionsCap(t *Task) int {
	conns := 0
	if t != nil {
		conns = t.Connections
	}
	if conns <= 0 {
		conns = int(s.defaultConnsSnap.Load())
		if conns <= 0 {
			conns = defaultTaskConnections
		}
	}
	return normalizeTaskConnections(conns)
}

// SetBTManager injects (or clears) the BT subsystem used by magnet tasks.
func (s *Scheduler) SetBTManager(m *bt.Manager) {
	s.mu.Lock()
	s.BT = m
	s.mu.Unlock()
}

// SetTaskConnections hot-updates the per-task connection cap (1..64).
// Running HTTP tasks keep their already-started segmenter workers; the new
// value is used by the next start/resume (documented S2 limitation).
func (s *Scheduler) SetTaskConnections(id string, n int) error {
	if n < 1 || n > maxTaskConnections {
		return fmt.Errorf("connections must be 1..%d", maxTaskConnections)
	}
	s.mu.Lock()
	t := s.tasks[id]
	if t == nil {
		s.mu.Unlock()
		return fmt.Errorf("task not found")
	}
	t.Connections = n
	s.mu.Unlock()
	s.persist(t)
	s.store.Flush()
	return nil
}

// SetTaskChecksum replaces or clears the expected checksum. Passing empty
// algo/expected clears it. A non-empty expectation resets status to pending.
func (s *Scheduler) SetTaskChecksum(id, algo, expected string) error {
	s.mu.Lock()
	t := s.tasks[id]
	if t == nil {
		s.mu.Unlock()
		return fmt.Errorf("task not found")
	}
	t.ChecksumAlgo = strings.ToLower(strings.TrimSpace(algo))
	t.ChecksumExpected = strings.ToLower(strings.TrimSpace(expected))
	t.ChecksumActual = ""
	t.ChecksumReason = ""
	if t.ChecksumAlgo != "" && t.ChecksumExpected != "" {
		t.ChecksumStatus = ChecksumPending
	} else {
		t.ChecksumAlgo, t.ChecksumExpected, t.ChecksumStatus = "", "", ""
	}
	s.mu.Unlock()
	s.persist(t)
	s.store.Flush()
	return nil
}

// SetTaskFileName renames a task only before any bytes were written/segmented.
func (s *Scheduler) SetTaskFileName(id, name string) error {
	s.mu.Lock()
	t := s.tasks[id]
	if t == nil {
		s.mu.Unlock()
		return fmt.Errorf("task not found")
	}
	if t.Done > 0 || t.Total > 0 || len(t.Segments) > 0 || t.State == StateDone || t.State == StateError {
		s.mu.Unlock()
		return fmt.Errorf("task already has written bytes")
	}
	t.Out = name
	s.mu.Unlock()
	s.persist(t)
	s.store.Flush()
	return nil
}

// SetTaskRefs updates the persisted non-secret refs (headersRef/proxyRef).
// Runtime secret values remain injected separately via ApplyRuntimeSecrets.
func (s *Scheduler) SetTaskRefs(id, headersRef, proxyRef string) error {
	s.mu.Lock()
	t := s.tasks[id]
	if t == nil {
		s.mu.Unlock()
		return fmt.Errorf("task not found")
	}
	t.HeadersRef = strings.TrimSpace(headersRef)
	t.ProxyRef = strings.TrimSpace(proxyRef)
	s.mu.Unlock()
	s.persist(t)
	s.store.Flush()
	return nil
}

// Reorder moves a waiting task to toIndex within the FIFO waiting queue.
func (s *Scheduler) Reorder(id string, toIndex int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tasks[id]
	if t == nil {
		return fmt.Errorf("task not found")
	}
	if !t.queued || t.State != StateWaiting {
		return ErrReorderNotWaiting
	}
	from := -1
	for i, qid := range s.queue {
		if qid == id {
			from = i
			break
		}
	}
	if from < 0 {
		return ErrReorderNotWaiting
	}
	if toIndex < 0 || toIndex >= len(s.queue) {
		return ErrReorderOutOfRange
	}
	if from == toIndex {
		return nil
	}
	s.queue = append(s.queue[:from], s.queue[from+1:]...)
	// Insert after removal: toIndex is the desired final index.
	if toIndex > len(s.queue) {
		toIndex = len(s.queue)
	}
	s.queue = append(s.queue, "")
	copy(s.queue[toIndex+1:], s.queue[toIndex:])
	s.queue[toIndex] = id
	return nil
}

// MaxBTMetadataBytes is the v2 inbound torrent metadata limit (8 MiB). The BT
// subsystem's metadata cache loader enforces the same bound where available.
const MaxBTMetadataBytes = 8 << 20

// ValidBTMetadataSize reports whether a metadata payload is within v2 limits.
func ValidBTMetadataSize(n int64) bool {
	return n > 0 && n <= MaxBTMetadataBytes
}

// ValidBTMetadataSizeOrZero is used by callers that do not know the size yet.
func ValidBTMetadataSizeOrZero(n int64) bool {
	return n == 0 || ValidBTMetadataSize(n)
}

// ValidTrackerURL accepts only udp/http/https tracker URLs with a host.
// Other schemes (file, wss, javascript, ...) are rejected by the v2 contract.
func ValidTrackerURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "udp", "http", "https":
		return true
	default:
		return false
	}
}

// FilterTrackers returns valid tracker URLs capped to max entries.
func FilterTrackers(in []string, max int) []string {
	out := make([]string, 0, len(in))
	for _, raw := range in {
		if ValidTrackerURL(raw) {
			out = append(out, raw)
			if max > 0 && len(out) >= max {
				break
			}
		}
	}
	return out
}

// btSafeJoin joins a torrent-relative path under base after rejecting absolute
// paths, traversal, backslashes, drive prefixes and NUL bytes.
func btSafeJoin(base, rel string) (string, bool) {
	clean, ok := SanitizeBTRelPath(rel)
	if !ok {
		return "", false
	}
	root := filepath.Clean(base)
	dst := filepath.Join(root, filepath.FromSlash(clean))
	if dst != root && !strings.HasPrefix(dst, root+string(filepath.Separator)) {
		return "", false
	}
	return dst, true
}

// SanitizeBTRelPath validates and normalizes a torrent-internal relative path
// for FileEntry / staging use. Absolute paths, "..", backslashes and NUL are
// rejected; the returned path uses forward slashes.
func SanitizeBTRelPath(rel string) (string, bool) {
	rel = strings.TrimSpace(rel)
	if rel == "" || strings.ContainsRune(rel, '\x00') || strings.Contains(rel, "\\") {
		return "", false
	}
	if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "~") {
		return "", false
	}
	if len(rel) >= 2 && rel[1] == ':' {
		return "", false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	clean := path.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", false
	}
	return clean, true
}
