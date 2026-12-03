// Package multiuri ranks parallel URIs of one task by EWMA speed score
// and promotes/demotes sources accordingly (design §6 多源).
//
// R-20261129-011 (P4 MULTI-SRC) additions:
//   - source quality loop: EWMA samples reported by the segmenter dispatcher;
//     a source with ≥3 consecutive failures or EWMA < 20% of the pool mean
//     enters exponential cooldown (60s base, doubling, capped); when the
//     cooldown expires the source is re-admitted for a single low-traffic
//     trial and re-cooled with a doubled exponent if it stays bad;
//   - consistency anchor: probe facts (ETag+Size) recorded per source; a
//     source whose ETag/Size disagrees with the anchor is demoted to
//     backup-only (failover, never parallel-mixed);
//   - PickURL for the dispatcher (parallel-eligible best source),
//     FallbackURL for failover (backups included).
package multiuri

import (
	"math"
	"sort"
	"sync"
	"time"
)

const (
	Alpha = 0.3 // EWMA smoothing

	// Source trust levels (R-20261129-014 P8): user-entered sources are
	// trusted; indexhub-discovered mirrors are suggested — they join P4
	// parallel scheduling but never anchor the consistency check.
	TrustTrusted   = "trusted"
	TrustSuggested = "suggested"

	// Cooldown policy (R-20261129-011 ②)
	CooldownBase          = 60 * time.Second // first cooldown duration
	CooldownEWMAFactor    = 0.2              // EWMA < factor × pool mean ⇒ bad source
	FailCooldownThreshold = 3                // consecutive failures ⇒ cooldown
	CooldownMax           = 30 * time.Minute // doubling cap
)

// URI is one candidate source with its EWMA speed score.
type URI struct {
	URL         string    `json:"url"`
	EWMA        float64   `json:"ewma_bps"` // bytes/sec
	FailCount   int       `json:"fail_count"`
	LastUsed    time.Time `json:"last_used"`
	LastSuccess time.Time `json:"last_success"`

	// P4 MULTI-SRC state
	ETag         string    `json:"etag,omitempty"`          // probe anchor facts ③
	Size         int64     `json:"size,omitempty"`          // probe Content-Length ③
	Trust        string    `json:"trust,omitempty"`         // ""=trusted; suggested = indexhub-discovered (P8)
	BackupOnly   bool      `json:"backup_only,omitempty"`   // ETag/Size mismatch ⇒ failover-only ③
	CooldownUntil time.Time `json:"cooldown_until,omitempty"` // exponential cooldown ②
	CDGeneration int       `json:"cd_gen,omitempty"`        // cooldown doubling exponent
	TrialActive  bool      `json:"trial_active,omitempty"`  // post-cooldown probe in progress
	InFlight     int       `json:"-"`                       // segments currently bound (load spread)

	mu sync.Mutex `json:"-"`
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

// find returns the URI record for url (nil if unknown).
func (p *Pool) find(url string) *URI {
	for _, u := range p.uris {
		if u.URL == url {
			return u
		}
	}
	return nil
}

// trustedLocked reports whether the source is user-entered (anchor-eligible).
func trustedLocked(u *URI) bool { return u.Trust == "" || u.Trust == TrustTrusted }

// AddSuggested merges indexhub-discovered mirrors into the pool with
// TrustSuggested (P8); duplicates (against every existing source) are
// skipped. Returns the number of added sources.
func (p *Pool) AddSuggested(urls []string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	known := map[string]bool{}
	for _, u := range p.uris {
		known[u.URL] = true
	}
	added := 0
	for _, url := range urls {
		if url == "" || known[url] {
			continue
		}
		known[url] = true
		p.uris = append(p.uris, &URI{URL: url, Trust: TrustSuggested})
		added++
	}
	return added
}

// Trust reports the trust level of url ("" when unknown, treated as trusted).
func (p *Pool) Trust(url string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	u := p.find(url)
	if u == nil {
		return ""
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if trustedLocked(u) {
		return TrustTrusted
	}
	return TrustSuggested
}

// PickTrusted returns URLs ordered best-first among trusted (user-entered)
// sources only — anchor-probe candidates (P8: suggested sources never anchor).
func (p *Pool) PickTrusted() []string {
	all := p.Pick()
	out := make([]string, 0, len(all))
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, url := range all {
		u := p.find(url)
		if u == nil {
			continue
		}
		u.mu.Lock()
		tr := trustedLocked(u)
		u.mu.Unlock()
		if tr {
			out = append(out, url)
		}
	}
	return out
}

// PickSuggested returns suggested (indexhub-discovered) URLs, best-first.
func (p *Pool) PickSuggested() []string {
	all := p.Pick()
	out := make([]string, 0, len(all))
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, url := range all {
		u := p.find(url)
		if u == nil {
			continue
		}
		u.mu.Lock()
		tr := trustedLocked(u)
		u.mu.Unlock()
		if !tr {
			out = append(out, url)
		}
	}
	return out
}

// Report records one transfer sample (bytes over d).
func (p *Pool) Report(url string, bytes int64, d time.Duration, failed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	u := p.find(url)
	if u == nil {
		return
	}
	u.mu.Lock()
	u.TrialActive = false // any fresh sample ends the trial window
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
	p.maybeCooldownLocked(u)
	u.mu.Unlock()
}

// Demote increments fail count so a dead source falls behind.
func (p *Pool) Demote(url string) { p.Report(url, 0, 0, true) }

// SetProbe records anchor probe facts for one source (③).
func (p *Pool) SetProbe(url, etag string, size int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if u := p.find(url); u != nil {
		u.mu.Lock()
		u.ETag, u.Size = etag, size
		u.mu.Unlock()
	}
}

// MarkBackup demotes url to failover-only (③ ETag/Size mismatch).
func (p *Pool) MarkBackup(url string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if u := p.find(url); u != nil {
		u.mu.Lock()
		u.BackupOnly = true
		u.mu.Unlock()
	}
}

// BackupOnly reports whether url was demoted to failover-only.
func (p *Pool) BackupOnly(url string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	u := p.find(url)
	if u == nil {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.BackupOnly
}

// meanLocked averages EWMA over sources with positive samples, skipping
// the excluded URL (its mu is already held by the caller).
func (p *Pool) meanLocked(exclude string) float64 {
	var sum float64
	var n int
	for _, u := range p.uris {
		if u.URL == exclude {
			if u.EWMA > 0 {
				sum += u.EWMA
				n++
			}
			continue
		}
		u.mu.Lock()
		if u.EWMA > 0 {
			sum += u.EWMA
			n++
		}
		u.mu.Unlock()
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// maybeCooldownLocked applies the quality loop to a just-updated source.
// Caller holds p.mu and u.mu.
func (p *Pool) maybeCooldownLocked(u *URI) {
	now := time.Now()
	if u.CooldownUntil.After(now) {
		return // already cooling
	}
	mean := p.meanLocked(u.URL)
	bad := u.FailCount >= FailCooldownThreshold
	if !bad && mean > 0 && u.EWMA > 0 && u.EWMA < CooldownEWMAFactor*mean {
		bad = true
	}
	if !bad {
		return
	}
	u.CDGeneration++
	shift := uint(u.CDGeneration - 1)
	if shift > 8 {
		shift = 8
	}
	cd := CooldownBase * time.Duration(1<<shift)
	if cd > CooldownMax {
		cd = CooldownMax
	}
	u.CooldownUntil = now.Add(cd)
}

// coolingLocked reports whether the source is currently in cooldown.
// Caller holds u.mu.
func coolingLocked(u *URI, now time.Time) bool {
	return u.CooldownUntil.After(now)
}

// PickURL returns the best parallel-eligible source URL and binds one
// in-flight slot to it ("" when nothing is eligible). Backup-only sources
// (③) and cooling sources (②) are excluded; a just-expired cooldown source
// is admitted for exactly one low-traffic trial (InFlight==0).
func (p *Pool) PickURL() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	var best *URI
	for _, u := range p.uris {
		u.mu.Lock()
		eligible := !u.BackupOnly
		if eligible && coolingLocked(u, now) {
			eligible = false
		}
		// trial in progress (just-expired cooldown) stays single-flight ②
		if eligible && u.TrialActive && u.InFlight > 0 {
			eligible = false
		}
		// cooldown just expired ⇒ admit as a low-traffic trial
		if eligible && !u.CooldownUntil.IsZero() && u.CooldownUntil.Before(now) &&
			u.CDGeneration > 0 && !u.TrialActive {
			u.TrialActive = true
		}
		if eligible {
			if best == nil || p.betterLocked(u, best) {
				best = u
			}
		}
		u.mu.Unlock()
	}
	if best == nil {
		return ""
	}
	best.InFlight++
	best.LastUsed = now
	return best.URL
}

// betterLocked compares two candidate sources (higher score first, then
// fewer in-flight segments for load spreading). Caller holds all mu.
func (p *Pool) betterLocked(a, b *URI) bool {
	sa, sb := scoreLocked(a), scoreLocked(b)
	if sa != sb {
		return sa > sb
	}
	return a.InFlight < b.InFlight
}

// FallbackURL returns the best source for failover (③): backups included,
// preferring non-cooling sources; when everything is cooling it still
// returns the best overall so a dying task can finish on a maybe-revived
// mirror rather than fail outright.
func (p *Pool) FallbackURL() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	var bestLive, bestAny *URI
	for _, u := range p.uris {
		u.mu.Lock()
		if bestAny == nil || scoreLocked(u) > scoreLocked(bestAny) {
			bestAny = u
		}
		if !coolingLocked(u, now) {
			if bestLive == nil || scoreLocked(u) > scoreLocked(bestLive) {
				bestLive = u
			}
		}
		u.mu.Unlock()
	}
	best := bestLive
	if best == nil {
		best = bestAny
	}
	if best == nil {
		return ""
	}
	best.mu.Lock()
	best.InFlight++
	best.LastUsed = now
	best.mu.Unlock()
	return best.URL
}

// Done releases one in-flight slot previously bound by PickURL/FallbackURL.
func (p *Pool) Done(url string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if u := p.find(url); u != nil {
		u.mu.Lock()
		if u.InFlight > 0 {
			u.InFlight--
		}
		u.mu.Unlock()
	}
}

func scoreLocked(u *URI) float64 {
	penalty := math.Pow(2, float64(u.FailCount))
	if u.EWMA <= 0 {
		return 1 / penalty // unprobed source: neutral rank
	}
	return u.EWMA / penalty
}

// Pick returns URLs ordered best-first: score desc (EWMA/failures).
// Diagnostic API; the dispatcher uses PickURL/FallbackURL.
func (p *Pool) Pick() []string {
	p.mu.Lock()
	sorted := make([]*URI, len(p.uris))
	copy(sorted, p.uris)
	for _, u := range sorted {
		u.mu.Lock()
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		return scoreLocked(sorted[i]) > scoreLocked(sorted[j])
	})
	out := make([]string, 0, len(sorted))
	for _, u := range sorted {
		out = append(out, u.URL)
		u.mu.Unlock()
	}
	p.mu.Unlock()
	return out
}
