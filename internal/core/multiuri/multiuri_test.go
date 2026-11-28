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
