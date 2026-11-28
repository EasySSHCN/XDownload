package segmenter

import (
	"testing"
	"time"
)

func TestNewSegments(t *testing.T) {
	segs := NewSegments(100<<20, 4)
	if len(segs) != 4 {
		t.Fatalf("want 4 segs, got %d", len(segs))
	}
	if segs[0].Start != 0 || segs[3].End != (100<<20)-1 {
		t.Fatal("bounds wrong")
	}
	covered := int64(0)
	for _, s := range segs {
		if s.End < s.Start {
			t.Fatal("inverted segment")
		}
		covered += s.End - s.Start + 1
	}
	if covered != 100<<20 {
		t.Fatalf("coverage %d != %d", covered, 100<<20)
	}
}

func TestNewSegmentsSmallFileNoSplit(t *testing.T) {
	segs := NewSegments(1<<20, 4)
	if len(segs) != 1 {
		t.Fatalf("small file must be single segment, got %d", len(segs))
	}
}

func TestSplitSegment(t *testing.T) {
	segs := NewSegments(64<<20, 1)
	segs[0].Done = 8 << 20 // consumed 8MB
	ok := SplitSegment(&segs, 0)
	if !ok {
		t.Fatal("should split")
	}
	if len(segs) != 2 {
		t.Fatalf("want 2 segs, got %d", len(segs))
	}
	if segs[1].Start < segs[0].End {
		t.Fatal("tail must start after head end")
	}
	// tail too small to split again
	segs[1].Done = 0
	tailLen := segs[1].End - segs[1].Start + 1
	if tailLen < 2*MinSplitSize && SplitSegment(&segs, 1) {
		t.Fatal("tiny tail must not split")
	}
}

func TestAdaptiveMaxConns(t *testing.T) {
	if AdaptiveMaxConns(0) != InitialSegs {
		t.Fatal("unknown bandwidth → initial 4")
	}
	if AdaptiveMaxConns(10<<20) != MaxConns { // 10MB/s = 80Mbps → cap
		t.Fatalf("want %d", MaxConns)
	}
	if AdaptiveMaxConns(1<<20) != 5 { // 8.39Mbps → ceil(4.19)=5
		t.Fatalf("8Mbps should map to 5 conns, got %d", AdaptiveMaxConns(1<<20))
	}
}

func TestBackoff(t *testing.T) {
	if Backoff(0) != 2*time.Second {
		t.Fatal("first backoff 2s")
	}
	if Backoff(30) != BackoffMax {
		t.Fatal("cap at 300s")
	}
}

func TestValidateResumeEtagChange(t *testing.T) {
	segs := NewSegments(16<<20, 4)
	probe := &ProbeResult{TotalSize: 16 << 20, ETag: `"new-etag"`}
	if ValidateResume(probe, Bitmap{Segments: segs}, `"old-etag"`, "") {
		t.Fatal("etag change must refuse resume")
	}
	if !ValidateResume(probe, Bitmap{Segments: segs}, `"new-etag"`, "") {
		t.Fatal("same etag must accept resume")
	}
	bad := []Segment{{ID: 0, Start: 0, End: 99 << 20, Done: 0}}
	if ValidateResume(probe, Bitmap{Segments: bad}, `"new-etag"`, "") {
		t.Fatal("out-of-range bitmap must refuse")
	}
}

func TestSplitSlowest(t *testing.T) {
	segs := NewSegments(64<<20, 2)
	// make seg 1 fully idle-larger remaining
	n := len(segs)
	SplitSlowest(&segs)
	if len(segs) != n+1 {
		t.Fatalf("split should add one segment: %d → %d", n, len(segs))
	}
}
