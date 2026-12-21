package bt

import (
	"testing"
	"time"
)

// S2b2：tracker 聚合观测面单测（聚合口径，非 per-tracker 真值——见 announce.go 头）。

func TestTrackerURLsFromMagnet(t *testing.T) {
	m := "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567" +
		"&tr=udp%3A%2F%2Ftracker.opentrackr.org%3A1337%2Fannounce" +
		"&tr=udp%3A%2F%2Ftracker.opentrackr.org%3A1337%2Fannounce" + // 重复
		"&tr=ftp%3A%2F%2Fnope" + // 非法 scheme 丢弃
		"&tr=https%3A%2F%2Ftracker.gbitt.info%3A443%2Fannounce%2F" // 尾斜杠规范化
	got := trackerURLsFromMagnet(m)
	if len(got) != 2 {
		t.Fatalf("want 2 normalized trackers, got %v", got)
	}
	if got[0] != "udp://tracker.opentrackr.org:1337/announce" {
		t.Fatalf("first: %q", got[0])
	}
	if got[1] != "https://tracker.gbitt.info:443/announce" {
		t.Fatalf("second (trailing slash trimmed): %q", got[1])
	}
	if trackerURLsFromMagnet("http://not-a-magnet") != nil {
		t.Fatal("non-magnet must yield nil")
	}
}

func TestAnnounceEntriesStates(t *testing.T) {
	urls := []string{"udp://a", "udp://b", "udp://c"}
	removed := map[string]bool{"udp://b": true}
	isRemoved := func(key string) bool { return removed[key] }

	// 无活动、无会话错误 → idle；被健康度移除 → disabled。
	got := announceEntries(urls, isRemoved, 0, 0, "", 0)
	if len(got) != 3 {
		t.Fatalf("len=%d", len(got))
	}
	if got[0].State != "idle" || got[1].State != "disabled" || got[2].State != "idle" {
		t.Fatalf("states: %+v", got)
	}
	// 聚合活动（seeds/peers>0）→ working（除 disabled）。
	got = announceEntries(urls, isRemoved, 2, 0, "", 0)
	if got[0].State != "working" || got[1].State != "disabled" || got[2].State != "working" {
		t.Fatalf("working states: %+v", got)
	}
	// 会话错误 → error + lastError（disabled 优先级最高，如实区分）。
	got = announceEntries(urls, isRemoved, 0, 0, "获取磁力元数据超时", 0)
	if got[0].State != "error" || got[0].LastError == "" || got[1].State != "disabled" {
		t.Fatalf("error states: %+v", got)
	}
	// max 截断。
	if got := announceEntries(urls, nil, 0, 0, "", 2); len(got) != 2 {
		t.Fatalf("max cap: %+v", got)
	}
	// 空列表。
	if announceEntries(nil, nil, 5, 5, "", 0) != nil {
		t.Fatal("empty urls must yield nil")
	}
}

func TestTorrentTrackerFaceWithHealthRemoval(t *testing.T) {
	// 不创建真实 torrent 客户端（零网络约束）：TrackerFace 只消费 mgr.trackerHealth。
	m := &Manager{defaultDir: t.TempDir()}
	m.trackerHealth = NewTrackerHealth(m.trackersRoot())
	h := m.trackerHealth
	key := "udp://tracker.opentrackr.org:1337/announce"
	at := time.Now()
	for i := 0; i < 3; i++ {
		h.RecordFailure(key, at) // 连续 3 次 → 移出活跃集
	}
	tr := &Torrent{mgr: m, trackerURLs: []string{key, "udp://other:1/announce"}}
	face := tr.TrackerFace(0)
	if len(face) != 2 {
		t.Fatalf("face=%+v", face)
	}
	if face[0].State != "disabled" {
		t.Fatalf("health-removed tracker must be disabled: %+v", face[0])
	}
	if face[1].State != "idle" {
		t.Fatalf("active tracker idle without activity: %+v", face[1])
	}
	// nil 接收者安全。
	var nilT *Torrent
	if nilT.TrackerFace(0) != nil {
		t.Fatal("nil Torrent must yield nil face")
	}
}
