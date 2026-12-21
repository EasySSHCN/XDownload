package enginefacade

import (
	"testing"

	"github.com/xdownload/xdownload/internal/core/bt"
	"github.com/xdownload/xdownload/internal/core/scheduler"
)

// S2b2：tracker 实时面映射（聚合口径）+ magnet tr= 兜底单测。

func TestTrackerEntriesFromFaceMapping(t *testing.T) {
	face := []bt.AnnounceEntry{
		{URL: "udp://a/announce", State: "working"},
		{URL: "udp://b/announce", State: "disabled"},
		{URL: "udp://c/announce", State: "error", LastError: "获取磁力元数据超时"},
		{URL: "udp://d/announce", State: "idle"},
	}
	out := trackerEntriesFromFace(face)
	if len(out) != 4 {
		t.Fatalf("len=%d", len(out))
	}
	states := map[string]string{}
	for _, e := range out {
		states[e.URL] = e.State
		if e.Peers != nil || e.Seeds != nil {
			t.Fatalf("aggregate face must not fabricate per-tracker peers/seeds: %+v", e)
		}
	}
	want := map[string]string{
		"udp://a/announce": "working",
		"udp://b/announce": "disabled",
		"udp://c/announce": "error",
		"udp://d/announce": "idle",
	}
	for url, st := range want {
		if states[url] != st {
			t.Fatalf("%s state=%q want %q", url, states[url], st)
		}
	}
	// v2 TrackerState 闭集校验（enum: idle|working|error|disabled）。
	for _, e := range out {
		switch e.State {
		case "idle", "working", "error", "disabled":
		default:
			t.Fatalf("state %q outside v2 enum", e.State)
		}
	}
	if out[2].LastError == "" {
		t.Fatal("error entry must carry lastError")
	}
}

func TestTrackerDetailEntriesFallbackWithoutBTSession(t *testing.T) {
	task := &scheduler.Task{URIs: []string{
		"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567" +
			"&tr=udp%3A%2F%2Ftracker.opentrackr.org%3A1337%2Fannounce",
	}}
	out := trackerDetailEntries(task, detailMaxTrackers)
	if len(out) != 1 || out[0].URL != "udp://tracker.opentrackr.org:1337/announce" {
		t.Fatalf("fallback entries: %+v", out)
	}
	if out[0].State != "announcing" {
		t.Fatalf("fallback static state: %+v", out[0])
	}
}
