// Package integrity implements R-20261129-012 (P5 INTEGRITY):
//   - whole-file SHA-256 verification with strong-ETag short-circuit ①
//   - 4MB block-hash tracking on the download write path (BCID-style) ②
//   - block verification against on-disk data and corrupted-span detection
//   - local fingerprints (path,size,sha256,mtime) for instant-upload prep ③
//   - async verification helpers with mtime invalidation ④
//   - a pooled 64KB chunk buffer shared with the segmenter write path ④
package integrity

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
	"regexp"
	"sync"
)

// BlockSize is the BCID-style block boundary (design §3.1.2).
const BlockSize = 4 << 20 // 4 MB

// maxPending caps the out-of-order reorder buffer; exceeding it marks the
// tracker degraded (block hashes unavailable) instead of growing memory.
const maxPending = 32 << 20 // 32 MB

// ---- ④ pooled write-path chunk buffers -------------------------------

var bufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 64<<10)
		return &b
	},
}

// GetBuf returns a pooled 64KB chunk buffer (pointer-wrapped for pooling).
func GetBuf() *[]byte { return bufPool.Get().(*[]byte) }

// PutBuf returns a chunk buffer to the pool.
func PutBuf(b *[]byte) { bufPool.Put(b) }

// ---- ① strong ETag reuse ----------------------------------------------

var hexQuoted = regexp.MustCompile(`^"([0-9a-fA-F]{32}|[0-9a-fA-F]{64})"$`)

// StrongETagHex returns the unquoted hex digest when the ETag is a strong
// 32/64-hex-character quoted ETag (commonly the file's SHA-1/SHA-256),
// enabling whole-file verification without re-reading the file. Otherwise "".
func StrongETagHex(etag string) string {
	m := hexQuoted.FindStringSubmatch(etag)
	if m == nil {
		return ""
	}
	return m[1]
}

// ---- streaming whole-file hash -----------------------------------------

// SHA256File computes the hex SHA-256 of a file with pooled buffers.
func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	bp := GetBuf()
	defer PutBuf(bp)
	if _, err := io.CopyBuffer(h, f, *bp); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---- ③ local fingerprint -----------------------------------------------

// Fingerprint is the local fingerprint record for instant-upload/resume
// preparation (persist.TaskRow.Fingerprint).
type Fingerprint struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	MTime  int64  `json:"mtime_ns"` // file modification time, unix nanoseconds
}

// StatFingerprint captures size+mtime of a file without hashing.
func StatFingerprint(path string) (size int64, mtimeNs int64, err error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, 0, err
	}
	return fi.Size(), fi.ModTime().UnixNano(), nil
}

// FingerprintValid reports whether a stored fingerprint still matches the
// file on disk (④ mtime invalidation: any size/mtime change invalidates).
func FingerprintValid(fp *Fingerprint, path string) bool {
	if fp == nil || fp.SHA256 == "" {
		return false
	}
	size, mtime, err := StatFingerprint(path)
	if err != nil {
		return false
	}
	return fp.Size == size && fp.MTime == mtime
}

// ---- ② download-path block hash tracker --------------------------------

// Tracker accumulates 4MB-block SHA-256 hashes from the (possibly
// out-of-order) download write path. Feed is safe for concurrent use.
// A final Feed/Close at total size finalises the trailing partial block.
type Tracker struct {
	mu       sync.Mutex
	size     int64
	next     int64 // file offset of the next contiguous byte
	blockHS  hash.Hash
	blocks   []string
	pending  map[int64][]byte
	pendB    int
	degraded bool
}

// NewTracker builds a tracker for a file of the given total size.
func NewTracker(size int64) *Tracker {
	t := &Tracker{
		size:    size,
		pending: make(map[int64][]byte),
	}
	t.newBlockHash()
	return t
}

func (t *Tracker) newBlockHash() { t.blockHS = sha256.New() }

// Feed records downloaded bytes at file offset off (out-of-order safe).
func (t *Tracker) Feed(off int64, p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.degraded || off < t.next {
		return // already covered (repair double-writes are ignored)
	}
	if off != t.next {
		// out of order: stash (copy) for later drain
		if t.pendB+len(p) > maxPending {
			t.degraded = true
			t.pending = nil
			return
		}
		cp := make([]byte, len(p))
		copy(cp, p)
		t.pending[off] = cp
		t.pendB += len(p)
		return
	}
	t.next = t.consume(t.next, p)
	// drain now-contiguous pending chunks
	for {
		cp, ok := t.pending[t.next]
		if !ok {
			return
		}
		delete(t.pending, t.next)
		t.pendB -= len(cp)
		t.next = t.consume(t.next, cp)
		if t.degraded {
			return
		}
	}
}

// consume feeds p into the running block hash starting at off, finalising
// 4MB block hashes at boundaries. Returns off+len(p).
func (t *Tracker) consume(off int64, p []byte) int64 {
	for len(p) > 0 {
		blockEnd := (off/BlockSize + 1) * BlockSize
		n := int64(len(p))
		if off+n > blockEnd {
			n = blockEnd - off
		}
		t.blockHS.Write(p[:n])
		off += n
		p = p[n:]
		if off%BlockSize == 0 || off == t.size {
			// boundary (or final partial block) → finalise
			sum := t.blockHS.Sum(nil)
			t.blocks = append(t.blocks, hex.EncodeToString(sum))
			if off < t.size {
				t.newBlockHash()
			}
		}
	}
	return off
}

// Blocks returns the finalised block hashes in order; partial coverage or a
// degraded tracker yields fewer hashes than size/BlockSize (caller decides).
func (t *Tracker) Blocks() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]string, len(t.blocks))
	copy(out, t.blocks)
	return out
}

// Complete reports whether every byte of the file was seen contiguously and
// the expected number of block hashes was produced.
func (t *Tracker) Complete() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	want := (t.size + BlockSize - 1) / BlockSize
	return !t.degraded && t.next >= t.size && int64(len(t.blocks)) == want
}

// ---- disk-side block verification ---------------------------------------

// Span is a half-open byte range [Start, End) of the file.
type Span struct {
	Start int64
	End   int64 // exclusive
}

// VerifyBlocks hashes every 4MB block on disk and returns the spans whose
// on-disk hash differs from the expected download-time hashes.
func VerifyBlocks(path string, size int64, expected []string) ([]Span, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	want := (size + BlockSize - 1) / BlockSize
	if int64(len(expected)) != want {
		return nil, fmt.Errorf("block hash count %d != expected %d", len(expected), want)
	}
	bp := GetBuf()
	defer PutBuf(bp)
	buf := *bp
	var bad []Span
	h := sha256.New()
	for i := int64(0); i < want; i++ {
		start := i * BlockSize
		end := start + BlockSize
		if end > size {
			end = size
		}
		h.Reset()
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return nil, err
		}
		if _, err := io.CopyBuffer(h, io.LimitReader(f, end-start), buf); err != nil {
			return nil, err
		}
		if hex.EncodeToString(h.Sum(nil)) != expected[i] {
			bad = append(bad, Span{Start: start, End: end})
		}
	}
	return bad, nil
}
