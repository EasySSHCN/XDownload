// Package multiuri ranks parallel URIs of one task by EWMA speed score
// and promotes demotes sources accordingly (design §6 多源).
package multiuri

import (
	"math"
	"sync"
	"time"
)

const Alpha = 0.3 // EWMA smoothing

// URI is one candidate source with its EWMA speed score.
type URI struct {
	URL         string        `json:"url"`
	EWMA        float64       `json:"ewma_bps"` // bytes/sec
	FailCount   int           `json:"fail_count"`
	LastUsed    time.Time     `json:"last_used"`
	LastSuccess time.Time     `json:"last_success"`
	mu          sync.Mutex    `json:"-"`
}

// Pool manages scored URIs of one task.
type Pool struct {
	mu   sync.Mutex
	uris []*URI
}

// NewPool builds a pool from raw URLs.
func NewPool(urls []string) *Pool {
	p := &Pool{}
	for _, u := range urls {
		p.uris = append(p.uris, &URI{URL: u})
	}
	return p
}

// Report records one transfer sample (bytes over d).
func (p *Pool) Report(url string, bytes int64, d time.Duration, failed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, u := range p.uris {
		if u.URL != url {
			continue
		}
		u.mu.Lock()
		if failed {
			u.FailCount++
		} else {
			u.FailCount = 0
			if d > 0 {
				sample := float64(bytes) / d.Seconds()
				u.EWMA = Alpha*sample + (1-Alpha)*u.EWMA
			}
			u.LastSuccess = time.Now()
		}
		u.LastUsed = time.Now()
		u.mu.Unlock()
	}
}

// Pick returns URIs ordered best-first: EWMA desc, then fail count asc.
func (p *Pool) Pick() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	sorted := make([]*URI, len(p.uris))
	copy(sorted, p.uris)
	for i := range sorted {
		for j := i + 1; j < len(sorted); j++ {
			a, b := sorted[i], sorted[j]
			if b.score() > a.score() {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	out := make([]string, 0, len(sorted))
	for _, u := range sorted {
		out = append(out, u.URL)
	}
	return out
}

func (u *URI) score() float64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	penalty := math.Pow(2, float64(u.FailCount))
	if u.EWMA <= 0 {
		return 1 / penalty // unprobed source: neutral rank
	}
	return u.EWMA / penalty
}

// Demote increments fail count so a dead source falls behind.
func (p *Pool) Demote(url string) { p.Report(url, 0, 0, true) }

var _ = time.Now
