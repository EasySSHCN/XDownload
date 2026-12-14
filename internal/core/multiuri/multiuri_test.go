package multiuri

import (
	"testing"
	"time"
)

func TestPoolPickOrdering(t *testing.T) {
	p := NewPool([]string{"http://fast", "http://slow", "http://dead"})
	p.Report("http://fast", 10_000_000, time.Second, false)
	p.Report("http://slow", 1_000_000, time.Second, false)
	p.Demote("http://dead")
	got := p.Pick()
	if got[0] != "http://fast" {
		t.Fatalf("fast first, got %v", got)
	}
	if got[1] != "http://slow" {
		t.Fatalf("slow second, got %v", got)
	}
	if got[2] != "http://dead" {
		t.Fatalf("dead last, got %v", got)
	}
}

func TestPoolFailCountDemotes(t *testing.T) {
	p := NewPool([]string{"http://a", "http://b"})
	p.Report("http://a", 5_000_000, time.Second, false)
	p.Demote("http://a") // one failure halves rank
	p.Report("http://b", 5_000_000, time.Second, false)
	if p.Pick()[0] != "http://b" {
		t.Fatal("failing source must fall behind equal-speed peer")
	}
}

func TestPoolUnprobedNeutral(t *testing.T) {
	p := NewPool([]string{"http://x", "http://y"})
	if len(p.Pick()) != 2 {
		t.Fatal("unprobed pool returns all")
	}
}

// ---- R-20261129-014 P8: trust levels -----------------------------------

func TestAddSuggestedTrustAndDedup(t *testing.T) {
	p := NewPool([]string{"http://user", "http://dup"})
	added := p.AddSuggested([]string{"http://idx1", "http://dup", "http://user", "http://idx2", ""})
	if added != 2 {
		t.Fatalf("dedupe must skip existing/empty, added=%d", added)
	}
	if p.Trust("http://user") != TrustTrusted {
		t.Fatal("user-entered source must be trusted")
	}
	if p.Trust("http://idx1") != TrustSuggested || p.Trust("http://idx2") != TrustSuggested {
		t.Fatal("indexhub sources must be suggested")
	}
	// suggested sources join parallel scheduling (Pick)
	all := p.Pick()
	found := 0
	for _, u := range all {
		if u == "http://idx1" || u == "http://idx2" {
			found++
		}
	}
	if found != 2 {
		t.Fatal("suggested sources must participate in scheduling")
	}
	// PickTrusted excludes suggested; PickSuggested contains only suggested
	tr := p.PickTrusted()
	if len(tr) != 2 {
		t.Fatalf("trusted-only pick wrong: %v", tr)
	}
	sg := p.PickSuggested()
	if len(sg) != 2 {
		t.Fatalf("suggested-only pick wrong: %v", sg)
	}
}

// slowSource builds a pool where "slow" sits below the 20% mean threshold.
func slowSource(t *testing.T) *Pool {
	t.Helper()
	p := NewPool([]string{"http://fast", "http://slow"})
	p.Report("http://fast", 20_000_000, time.Second, false) // EWMA ≈ 6MB/s after alpha
	p.Report("http://slow", 200_000, time.Second, false)    // EWMA ≈ 60KB/s « 20% mean
	return p
}

func TestCooldownOnSlowSource(t *testing.T) {
	p := slowSource(t)
	slow := p.find("http://slow")
	slow.mu.Lock()
	cooling := slow.CooldownUntil.After(time.Now())
	slow.mu.Unlock()
	if !cooling {
		t.Fatal("EWMA < 20%% of pool mean must trigger cooldown")
	}
	// cooling source is not parallel-eligible while fast is available
	if got := p.PickURL(); got != "http://fast" {
		t.Fatalf("want fast, got %q", got)
	}
	p.Done("http://fast")
	slow.mu.Lock()
	cooling = slow.CooldownUntil.After(time.Now())
	slow.mu.Unlock()
	if !cooling {
		t.Fatal("slow must still be cooling")
	}
	// expire the cooldown ⇒ trial admission (InFlight==0 only);
	// first put the healthy fast source into cooldown so slow is the only candidate
	p.mu.Lock()
	fast := p.find("http://fast")
	fast.mu.Lock()
	fast.CooldownUntil = time.Now().Add(time.Minute)
	fast.mu.Unlock()
	p.mu.Unlock()
	slow.mu.Lock()
	slow.CooldownUntil = time.Now().Add(-time.Second)
	slow.mu.Unlock()
	if got := p.PickURL(); got != "http://slow" {
		t.Fatalf("expired cooldown must be trial-admitted, got %q", got)
	}
	if got := p.PickURL(); got == "http://slow" {
		t.Fatal("trial source must stay single-flight")
	}
	p.Done("http://slow")
	// a healthy follow-up sample must not extend the cooldown
	p.Report("http://slow", 20_000_000, time.Second, false)
	slow.mu.Lock()
	extended := slow.CooldownUntil.After(time.Now())
	slow.mu.Unlock()
	if extended {
		t.Fatal("recovered trial must clear cooldown")
	}
}

func TestFailCooldownAfterThreeFailures(t *testing.T) {
	p := NewPool([]string{"http://a"})
	for i := 0; i < 3; i++ {
		p.Demote("http://a")
	}
	a := p.find("http://a")
	a.mu.Lock()
	cooling := a.CooldownUntil.After(time.Now())
	cd := a.CooldownUntil.Sub(time.Now())
	a.mu.Unlock()
	if !cooling {
		t.Fatal("3 consecutive failures must trigger cooldown")
	}
	if cd <= 0 || cd > CooldownMax {
		t.Fatalf("cooldown %v out of range", cd)
	}
}

func TestBackupFailover(t *testing.T) {
	p := NewPool([]string{"http://primary", "http://mismatch"})
	p.Report("http://primary", 10_000_000, time.Second, false)
	p.MarkBackup("http://mismatch") // ③ ETag mismatch
	if !p.BackupOnly("http://mismatch") {
		t.Fatal("MarkBackup must set the flag")
	}
	if got := p.PickURL(); got != "http://primary" {
		t.Fatalf("backup must not be parallel-eligible, got %q", got)
	}
	p.Done("http://primary")
	// cool the primary ⇒ nothing parallel-eligible
	p.mu.Lock()
	u := p.find("http://primary")
	u.mu.Lock()
	u.CooldownUntil = time.Now().Add(time.Minute)
	u.mu.Unlock()
	p.mu.Unlock()
	if got := p.PickURL(); got != "" {
		t.Fatalf("no parallel-eligible source expected, got %q", got)
	}
	// failover: backup served even though everything parallel is out
	if got := p.FallbackURL(); got != "http://mismatch" {
		t.Fatalf("failover must reach the backup, got %q", got)
	}
	p.Done("http://mismatch")
	// dead-anchor fallback: cooling primary returned only as last resort
	if got := p.PickURL(); got != "" {
		t.Fatalf("primary cooling ⇒ no pick, got %q", got)
	}
	if got := p.FallbackURL(); got != "http://mismatch" {
		t.Fatalf("failover must prefer the live backup, got %q", got)
	}
	p.Done("http://mismatch")
}
