package persist

import (
	"path/filepath"
	"testing"
)

// R-20261205-007：TaskRow.Type 字段（任务类型标记）落盘/恢复往返，
// 旧行（无 type 字段）反序列化为空串语义不变。
func TestTaskRowTypeRoundtrip(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	st.Upsert(&TaskRow{ID: "hls1", URIs: `["http://x/a.m3u8"]`, State: "paused", Out: "a.ts", Type: "hls"})
	st.Upsert(&TaskRow{ID: "http1", URIs: `["http://x/a.bin"]`, State: "paused", Out: "a.bin"})
	st.Flush()

	st2, err := Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	rows := st2.All()
	byID := map[string]*TaskRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	if got := byID["hls1"]; got == nil || got.Type != "hls" {
		t.Fatalf("hls row type = %+v", got)
	}
	if got := byID["http1"]; got == nil || got.Type != "" {
		t.Fatalf("legacy row type = %+v (want empty)", got)
	}
}
