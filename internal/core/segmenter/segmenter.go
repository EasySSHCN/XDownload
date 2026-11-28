// Package segmenter implements the adaptive multi-connection download
// engine: PROBE → SPLIT → TAIL with exponential-backoff retries and
// per-segment resume bitmaps (design §3.1).
package segmenter

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	MinSplitSize   int64 = 4 << 20 // 4 MB, design §7
	MinFileToSplit int64 = 8 << 20 // 8 MB
	MaxConns             = 32
	InitialSegs          = 4
	SplitTick            = 5 * time.Second
	MaxTries             = 20
	BackoffBase          = 2 * time.Second
	BackoffMax           = 300 * time.Second
	PersistEvery         = 5 * time.Second
)

// Segment is one ranged piece of the target file.
type Segment struct {
	ID    int64 `json:"id"`
	Start int64 `json:"start"`
	End   int64 `json:"end"` // inclusive
	Done  int64 `json:"done"`
	Conn  int   `json:"conn"` // carrier connection index, -1 = idle
}

// ProbeResult carries server capability facts from the single-connection probe.
type ProbeResult struct {
	TotalSize     int64
	AcceptRanges  bool
	ETag          string
	LastModified  string
	SpeedSample   float64 // bytes/sec observed during probe
}

// Probe performs a HEAD (fallback ranged GET) and reports capabilities.
func Probe(ctx context.Context, uri string, client *http.Client) (*ProbeResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, uri, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err == nil && resp.StatusCode == http.StatusOK {
		defer resp.Body.Close()
		return &ProbeResult{
			TotalSize:    resp.ContentLength,
			AcceptRanges: resp.Header.Get("Accept-Ranges") == "bytes",
			ETag:         resp.Header.Get("ETag"),
			LastModified: resp.Header.Get("Last-Modified"),
		}, nil
	}
	// HEAD blocked or failed → ranged GET probe.
	if resp != nil {
		resp.Body.Close()
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Range", "bytes=0-0")
	resp, err = client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4))
	pr := &ProbeResult{
		AcceptRanges: resp.StatusCode == http.StatusPartialContent,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
	}
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		var s, e, total int64
		if _, err := fmt.Sscanf(cr, "bytes %d-%d/%d", &s, &e, &total); err == nil {
			pr.TotalSize = total
		}
	} else if resp.StatusCode == http.StatusOK {
		pr.TotalSize = resp.ContentLength
	}
	return pr, nil
}

// NewSegments creates the initial segment split over [0,size).
func NewSegments(size int64, n int) []Segment {
	segs := make([]Segment, 0, n)
	chunk := size / int64(n)
	if chunk < MinSplitSize {
		return []Segment{{ID: 0, Start: 0, End: size - 1, Conn: -1}}
	}
	var start int64
	for i := 0; i < n; i++ {
		end := start + chunk - 1
		if i == n-1 {
			end = size - 1
		}
		segs = append(segs, Segment{ID: int64(i), Start: start, End: end, Conn: -1})
		start = end + 1
	}
	return segs
}

// SplitSegment bisects the segment at slowIdx in-place; new tail is appended
// through the slice pointer so the caller's slice header stays authoritative.
func SplitSegment(segsPtr *[]Segment, slowIdx int) bool {
	segs := *segsPtr
	s := segs[slowIdx]
	length := s.End - s.Start + 1
	left := s.Done
	right := length - left
	if right < 2*MinSplitSize {
		return false
	}
	half := s.Start + left + right/2
	tail := Segment{ID: int64(len(segs)), Start: half, End: s.End, Conn: -1}
	segs[slowIdx] = Segment{ID: s.ID, Start: s.Start, End: half - 1, Done: s.Done, Conn: s.Conn}
	*segsPtr = append(segs, tail)
	return true
}

// AdaptiveMaxConns caps concurrency by estimated bandwidth (2Mbps each).
func AdaptiveMaxConns(estBytesPerSec float64) int {
	if estBytesPerSec <= 0 {
		return InitialSegs
	}
	n := int(math.Ceil(estBytesPerSec / (2_000_000 / 8)))
	if n < InitialSegs {
		n = InitialSegs
	}
	if n > MaxConns {
		n = MaxConns
	}
	return n
}

// Backoff returns the delay for attempt n (0-based), capped.
func Backoff(n int) time.Duration {
	d := BackoffBase * time.Duration(1<<uint(n))
	if d > BackoffMax || d <= 0 {
		return BackoffMax
	}
	return d
}

// Bitmap is the resume state serialised to disk every PersistEvery.
type Bitmap struct {
	Segments []Segment `json:"segments"`
}

// Client builds a hardened HTTP client (TLS verify on, design §5.4).
func NewHTTPClient(verifyTLS bool) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: !verifyTLS}, //nolint:gosec // task-level opt-out
			Proxy:             http.ProxyFromEnvironment,
			ForceAttemptHTTP2: true,
		},
	}
}

// Download drives one URI download job, persisting bitmap via onTick.
func Download(
	ctx context.Context,
	uri string,
	dst string,
	probe *ProbeResult,
	segs []Segment,
	etag, lastMod string,
	client *http.Client,
	onTick func(bm Bitmap),
) error {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(probe.TotalSize); err != nil {
		return err
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	stop := make(chan struct{})
	tickDone := make(chan struct{})

	// persist ticker
	go func() {
		defer close(tickDone)
		t := time.NewTicker(PersistEvery)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				mu.Lock()
				snap := make([]Segment, len(segs))
				copy(snap, segs)
				mu.Unlock()
				onTick(Bitmap{Segments: snap})
			case <-stop:
				mu.Lock()
				snap := make([]Segment, len(segs))
				copy(snap, segs)
				mu.Unlock()
				onTick(Bitmap{Segments: snap})
				return
			}
		}
	}()

	for i := range segs {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			for attempt := 0; attempt < MaxTries; attempt++ {
				if attempt > 0 {
					select {
					case <-ctx.Done():
						return
					case <-time.After(Backoff(attempt - 1)):
					}
				}
				mu.Lock()
				seg := segs[idx]
				mu.Unlock()
				if seg.Done > seg.End-seg.Start {
					return
				}
				start := seg.Start + seg.Done
				if start > seg.End {
					return
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
				if err != nil {
					return
				}
				req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, seg.End))
				if etag != "" {
					req.Header.Set("If-Range", etag)
				}
				resp, err := client.Do(req)
				if err != nil {
					continue
				}
				if resp.StatusCode != http.StatusPartialContent && !(resp.StatusCode == http.StatusOK && seg.Start == 0) {
					resp.Body.Close()
					continue
				}
				buf := make([]byte, 64<<10)
				for {
					n, rerr := resp.Body.Read(buf)
					if n > 0 {
						mu.Lock()
						f.WriteAt(buf[:n], start)
						start += int64(n)
						segs[idx].Done += int64(n)
						mu.Unlock()
					}
					if rerr != nil {
						break
					}
					select {
					case <-ctx.Done():
						resp.Body.Close()
						return
					default:
					}
				}
				resp.Body.Close()
				mu.Lock()
				finished := segs[idx].Done >= segs[idx].End-segs[idx].Start+1
				mu.Unlock()
				if finished {
					return
				}
			}
		}()
	}

	// splitter loop: every tick, bisect the slowest splittable idle segment
	go func() {
		t := time.NewTicker(SplitTick)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				mu.Lock()
				SplitSlowest(&segs)
				mu.Unlock()
			case <-stop:
				return
			}
		}
	}()

	wg.Wait()
	close(stop)
	<-tickDone
	mu.Lock()
	defer mu.Unlock()
	for _, s := range segs {
		if s.Done < s.End-s.Start+1 {
			return fmt.Errorf("segment %d incomplete: %d/%d", s.ID, s.Done, s.End-s.Start+1)
		}
	}
	return nil
}

// SplitSlowest bisects the slowest splittable segment once per tick.
func SplitSlowest(segsPtr *[]Segment) {
	segs := *segsPtr
	copied := make([]Segment, len(segs))
	copy(copied, segs)
	sort.SliceStable(copied, func(i, j int) bool {
		return (copied[i].End-copied[i].Start+1-copied[i].Done) > (copied[j].End-copied[j].Start+1-copied[j].Done)
	})
	for _, s := range copied {
		for i := range segs {
			if segs[i].ID == s.ID {
				if SplitSegment(segsPtr, i) {
					return
				}
			}
		}
	}
}

// Resume validates a stored bitmap against a fresh probe.
func ValidateResume(probe *ProbeResult, stored Bitmap, etag, lastMod string) bool {
	if probe.ETag != "" && etag != "" && probe.ETag != etag {
		return false // source changed → refuse resume (design §3.2)
	}
	if probe.LastModified != "" && lastMod != "" && probe.LastModified != lastMod {
		return false
	}
	var covered int64
	for _, s := range stored.Segments {
		if s.Start < 0 || s.End >= probe.TotalSize {
			return false
		}
		covered += s.End - s.Start + 1
	}
	return covered == probe.TotalSize
}

var _ = filepath.Join // keep import for future .xd helpers
