package persist

import (
	"path/filepath"
	"testing"

	"github.com/xdownload/xdownload/internal/core/segmenter"
)

func TestStoreRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Upsert(&TaskRow{ID: "t1", State: "running", Dir: "d", Out: "f.bin", Total: 10, Done: 4,
		CreatedAt: 1, Segments: []segmenter.Segment{{ID: 0, Start: 0, End: 9, Done: 4}}})

	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows := s2.All()
	if len(rows) != 1 || rows[0].ID != "t1" || rows[0].Done != 4 {
		t.Fatalf("round trip mismatch: %+v", rows)
	}
	if len(rows[0].Segments) != 1 || rows[0].Segments[0].Done != 4 {
		t.Fatal("segments must survive reload")
	}
}

func TestRemove(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	s, _ := Open(dir)
	s.Upsert(&TaskRow{ID: "t1", CreatedAt: 1})
	s.Remove("t1")
	if len(s.All()) != 0 {
		t.Fatal("row not removed")
	}
}

func TestExportSidecar(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	s, _ := Open(dir)
	s.Upsert(&TaskRow{ID: "t1", CreatedAt: 1})
	sc := filepath.Join(t.TempDir(), "task.xd")
	if err := s.ExportSidecar("t1", sc); err != nil {
		t.Fatal(err)
	}
	if err := s.ExportSidecar("missing", sc); err == nil {
		t.Fatal("missing task must error")
	}
}
