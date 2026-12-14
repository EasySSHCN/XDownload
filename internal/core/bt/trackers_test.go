// trackers_test.go —— H-52/H-53 的离线单测（全程不联网、不碰真机）。
//
// 覆盖：合并去重保序 / 规范化（大小写·尾斜杠·空白）/ 非法 scheme 过滤 /
// 超限截断（ErrTrackerLimit + 数量=6144）/ 注释与空行 / 缓存文件接入 /
// 健康度 3 连败移除 / 成功后清零 / score 衰减方向 / 持久化往返 /
// 损坏文件回退且留档 .corrupt-* / 原子写无 .tmp-* 残留 / 零行为差异。
package bt

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// legacyPublicTrackersH52 是 H-52 改动前 addIn 里硬编码的公共 tracker 列表
// （原样抄自改动前的 bt.go，用于"零行为差异"断言——不是生产代码）。
func legacyPublicTrackersH52() []string {
	return []string{
		"udp://tracker.opentrackr.org:1337/announce",
		"udp://tracker.openbittorrent.com:6969/announce",
		"udp://exodus.desync.com:6969/announce",
		"udp://tracker.torrent.eu.org:451/announce",
		"https://tracker.tamersunion.net:443/announce",
		"https://tracker.gbitt.info:443/announce",
		"http://tracker.gbitt.info:80/announce",
	}
}

// legacyWithPublicTrackersH52 是改动前 addIn 内联块的逐行复制，
// 用来与新实现 withPublicTrackers 做逐字节比较。
func legacyWithPublicTrackersH52(uri string, extra []string) string {
	if strings.Contains(uri, "tr=") {
		return uri
	}
	sep := "?"
	if strings.Contains(uri, "?") {
		sep = "&"
	}
	trs := make([]string, len(extra))
	for i, tr := range extra {
		trs[i] = "tr=" + url.QueryEscape(tr)
	}
	return uri + sep + strings.Join(trs, "&")
}

// newTestManagerH52 造一个只有 defaultDir 的 Manager（不建 torrent 客户端，
// 因此可在离线环境跑；publicTrackers 只做目录/文件工作）。
func newTestManagerH52(t *testing.T, dataDir string) *Manager {
	t.Helper()
	return &Manager{defaultDir: dataDir}
}

func eqStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestMergeTrackerSourcesDedupesPreservingOrder H-52 用例 1：跨源去重、保序
// （规范化后相同的大小写/尾斜杠写法算同一条）。
func TestMergeTrackerSourcesDedupesPreservingOrder(t *testing.T) {
	srcs := [][]string{
		{"udp://a.example.com:1337/announce", "udp://b.example.com:6969/announce"},
		{"UDP://A.example.com:1337/announce/", "udp://c.example.com:451/announce"},
		{"udp://b.example.com:6969/announce", "udp://d.example.com:1337/announce"},
	}
	got, err := MergeTrackerSources(srcs, TrackerLimitDefault)
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	want := []string{
		"udp://a.example.com:1337/announce",
		"udp://b.example.com:6969/announce",
		"udp://c.example.com:451/announce",
		"udp://d.example.com:1337/announce",
	}
	if !eqStrings(got, want) {
		t.Fatalf("去重保序不符:\n got %v\nwant %v", got, want)
	}
}

// TestMergeTrackerSourcesNormalizes H-52 用例 2：首尾空白、scheme/host 大小写、
// 路径尾斜杠都被规范化；query（passkey）一个字节都不能动。
func TestMergeTrackerSourcesNormalizes(t *testing.T) {
	srcs := [][]string{
		{
			"   UDP://Tracker.Example.COM:6969/announce/  \r",
			"\thttps://A.Example.com:443/announce?passkey=AbC%2Fde\t",
		},
	}
	got, err := MergeTrackerSources(srcs, 0) // limit<=0 → 默认上限
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	want := []string{
		"udp://tracker.example.com:6969/announce",
		"https://a.example.com:443/announce?passkey=AbC%2Fde",
	}
	if !eqStrings(got, want) {
		t.Fatalf("规范化不符:\n got %v\nwant %v", got, want)
	}
}

// TestMergeTrackerSourcesFiltersInvalidScheme H-52 用例 3：非 udp/http(s)/wss
// 一律丢弃（含缺 scheme、缺 host、不可解析）。
func TestMergeTrackerSourcesFiltersInvalidScheme(t *testing.T) {
	srcs := [][]string{
		{
			"ftp://x.example.com/announce",
			"ws://x.example.com/announce",
			"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567",
			"javascript:alert(1)",
			"//nohost.example.com/announce",
			"not a url",
			"udp:///announce",
			"wss://ok.example.com:443/announce",
		},
	}
	got, err := MergeTrackerSources(srcs, TrackerLimitDefault)
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	want := []string{"wss://ok.example.com:443/announce"}
	if !eqStrings(got, want) {
		t.Fatalf("非法 scheme 过滤不符:\n got %v\nwant %v", got, want)
	}
}

// TestMergeTrackerSourcesSkipsCommentsAndBlankLines H-52 用例 4：空行/仅空白行/
// '#' 注释行不产生条目。
func TestMergeTrackerSourcesSkipsCommentsAndBlankLines(t *testing.T) {
	srcs := [][]string{
		{"# CDN-A 源", "", "   ", "\t", "\r", "udp://ok.example.com:1337/announce", "  # 行内注释也跳过"},
	}
	got, err := MergeTrackerSources(srcs, TrackerLimitDefault)
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if len(got) != 1 || got[0] != "udp://ok.example.com:1337/announce" {
		t.Fatalf("注释/空行未被跳过: %v", got)
	}
}

// TestMergeTrackerSourcesTruncatesAtLimit H-52 用例 5：超限截断——结果数量=6144，
// err 非 nil 且 errors.Is(err, ErrTrackerLimit)，err 文案说明被截断的条数。
func TestMergeTrackerSourcesTruncatesAtLimit(t *testing.T) {
	if TrackerLimitDefault != 6144 {
		t.Fatalf("默认上限应为 6144，实际 %d", TrackerLimitDefault)
	}
	const total = 6200
	lines := make([]string, 0, total)
	for i := 0; i < total; i++ {
		lines = append(lines, fmt.Sprintf("udp://t%05d.example.com:6969/announce", i))
	}
	got, err := MergeTrackerSources([][]string{lines}, 0)
	if !errors.Is(err, ErrTrackerLimit) {
		t.Fatalf("应返回 ErrTrackerLimit，实际 %v", err)
	}
	if len(got) != TrackerLimitDefault {
		t.Fatalf("截断后数量应为 %d，实际 %d", TrackerLimitDefault, len(got))
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("%d", total-TrackerLimitDefault)) {
		t.Fatalf("err 应写明被截断条数 %d，实际: %v", total-TrackerLimitDefault, err)
	}
	// 截断保留的是"先出现"的部分（保序），首尾各抽查一条。
	if got[0] != "udp://t00000.example.com:6969/announce" {
		t.Fatalf("截断应保留前 limit 条，首条实际 %q", got[0])
	}
	if got[len(got)-1] != fmt.Sprintf("udp://t%05d.example.com:6969/announce", TrackerLimitDefault-1) {
		t.Fatalf("截断应保留前 limit 条，末条实际 %q", got[len(got)-1])
	}
	// 显式小上限同样生效。
	small, serr := MergeTrackerSources([][]string{lines[:5]}, 3)
	if !errors.Is(serr, ErrTrackerLimit) || len(small) != 3 {
		t.Fatalf("显式上限 3 未生效: len=%d err=%v", len(small), serr)
	}
}

// TestMergeTrackerSourcesBuiltinUnchanged H-52 用例 6：内置列表本身经合并后
// **一条不变**（顺序与取值都不动）——这是"无缓存文件时零行为差异"的基础。
func TestMergeTrackerSourcesBuiltinUnchanged(t *testing.T) {
	legacy := legacyPublicTrackersH52()
	got, err := MergeTrackerSources([][]string{builtinTrackerList()}, TrackerLimitDefault)
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if !eqStrings(got, legacy) {
		t.Fatalf("内置列表发生变化（零行为差异被破坏）:\n got %v\nwant %v", got, legacy)
	}
}

// TestPublicTrackersZeroDiffWithoutCache H-52 用例 7：**无 list.txt、无
// health.json 时**，Manager 的公共 tracker 列表与拼进磁力的 tr= 串都与改动前
// 逐字节一致（addIn 的唯一并入点已改为消费该结果）。
func TestPublicTrackersZeroDiffWithoutCache(t *testing.T) {
	dir := t.TempDir()
	m := newTestManagerH52(t, dir)
	legacy := legacyPublicTrackersH52()

	if got := m.Trackers(); !eqStrings(got, legacy) {
		t.Fatalf("无缓存时列表应与改动前一致:\n got %v\nwant %v", got, legacy)
	}
	for _, uri := range []string{
		"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567",
		"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=ubuntu.iso",
		"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&tr=udp%3A%2F%2Fx%3A1%2Fannounce",
	} {
		got := m.withPublicTrackers(uri)
		want := legacyWithPublicTrackersH52(uri, legacy)
		if got != want {
			t.Fatalf("tr= 拼接与改动前不一致:\n uri %s\n got %s\nwant %s", uri, got, want)
		}
	}
	// 目录里不应被"顺手创建"出任何新文件（懒初始化只读不写）。
	entries, err := os.ReadDir(filepath.Join(dir, trackerDirName))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("读目录失败: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("无缓存场景不应写盘，实际目录内有 %d 项", len(entries))
	}
}

// TestPublicTrackersUsesCacheFile H-52 用例 8：<btDataDir>/trackers/list.txt
// 存在时参与合并——注释/空行/非法 scheme 被跳过，与内置列表重复的条目被去重，
// 新条目追加在内置列表之后（保序）。
func TestPublicTrackersUsesCacheFile(t *testing.T) {
	dir := t.TempDir()
	trackersDir := filepath.Join(dir, trackerDirName)
	if err := os.MkdirAll(trackersDir, 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	body := strings.Join([]string{
		"# CDN-A",
		"",
		"udp://a.example.com:1337/announce",
		"UDP://a.example.com:1337/announce/", // 规范化后是上一条的重复
		"ftp://bad.example.com/announce",     // 非法 scheme
		"udp://tracker.opentrackr.org:1337/announce", // 与内置重复
		"wss://b.example.com:443/announce",
	}, "\n")
	if err := os.WriteFile(filepath.Join(trackersDir, trackerListFileName), []byte(body), 0o644); err != nil {
		t.Fatalf("写 list.txt 失败: %v", err)
	}

	m := newTestManagerH52(t, dir)
	got := m.Trackers()
	want := append(append([]string{}, legacyPublicTrackersH52()...),
		"udp://a.example.com:1337/announce",
		"wss://b.example.com:443/announce",
	)
	if !eqStrings(got, want) {
		t.Fatalf("缓存合并结果不符:\n got %v\nwant %v", got, want)
	}
	// 拼进磁力的 tr= 数量应与合并结果一致。
	uri := m.withPublicTrackers("magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567")
	if n := strings.Count(uri, "tr="); n != len(want) {
		t.Fatalf("tr= 数量应为 %d，实际 %d", len(want), n)
	}
}

// TestTrackerHealthRemovesAfterThreeFailures H-53 用例 9：连续 3 次失败触发移除
// （第 3 次返回 true，之后不再重复触发），Active 不再包含它。
func TestTrackerHealthRemovesAfterThreeFailures(t *testing.T) {
	h := NewTrackerHealth(t.TempDir())
	now := time.Now()
	// 用大小写 + 尾斜杠的写法，顺带验证事件入口也做规范化。
	tr := "UDP://Tracker.Example.com:6969/announce/"
	norm := "udp://tracker.example.com:6969/announce"

	if h.RecordFailure(tr, now) {
		t.Fatal("第 1 次失败不应移除")
	}
	if h.RecordFailure(tr, now.Add(time.Minute)) {
		t.Fatal("第 2 次失败不应移除")
	}
	if !h.RecordFailure(tr, now.Add(2*time.Minute)) {
		t.Fatal("第 3 次连续失败应触发移除")
	}
	if !h.Removed(norm) {
		t.Fatal("移除后 Removed 应为 true")
	}
	for _, a := range h.Active(now) {
		if a == norm {
			t.Fatal("已移除的 tracker 不应出现在活跃集")
		}
	}
	if h.RecordFailure(tr, now.Add(3*time.Minute)) {
		t.Fatal("已被移除后继续失败不应重复返回 true（触发点只算活跃→移除那一跳）")
	}
}

// TestTrackerHealthSuccessResetsFailures H-53 用例 10：成功一次即把连续失败清零
// （2 败 + 1 成 + 2 败 = 未移除），且成功会给评分加分。
func TestTrackerHealthSuccessResetsFailures(t *testing.T) {
	h := NewTrackerHealth(t.TempDir())
	now := time.Now()
	tr := "udp://reset.example.com:1337/announce"

	h.RecordFailure(tr, now)
	h.RecordFailure(tr, now.Add(time.Minute))
	h.RecordSuccess(tr, now.Add(2*time.Minute))
	if h.Removed(tr) {
		t.Fatal("成功后不应处于移除态")
	}
	if h.RecordFailure(tr, now.Add(3*time.Minute)) {
		t.Fatal("成功后失败计数应已清零：第 1 次失败不应移除")
	}
	if h.RecordFailure(tr, now.Add(4*time.Minute)) {
		t.Fatal("成功后失败计数应已清零：第 2 次失败不应移除")
	}
	if h.Removed(tr) {
		t.Fatal("重置后累计 2 次失败不应移除")
	}
	// 成功 1 次（+1）叠加 2 次失败（−1，−1）→ 评分应为负。
	if s := h.Score(tr); s >= 0 {
		t.Fatalf("2 败 1 成的评分应为负，实际 %v", s)
	}
	// 评分算术要点：成功 +1 / 失败 −1（7 天内的衰减项可忽略）。
	// 至今共 4 败 2 成 → −2；失败计数清零不影响评分，两者是独立维度。
	h.RecordSuccess(tr, now.Add(5*time.Minute))
	if s := h.Score(tr); math.Abs(s-(-2)) > 0.01 {
		t.Fatalf("4 败 2 成的评分应约 −2，实际 %v", s)
	}
	// 对照：单次成功的新 tracker 评分必为正（衰减方向正确）。
	fresh := "udp://fresh-reset.example.com:1337/announce"
	h.RecordSuccess(fresh, now)
	if s := h.Score(fresh); s <= 0 {
		t.Fatalf("单次成功的新 tracker 评分应为正，实际 %v", s)
	}
}

// TestTrackerHealthScoreDecayDirection H-53 用例 11：评分按 7 天半衰期衰减——
// 同样一次成功，7 天前记的分数约 0.5、刚记的约 1.0；重复取值稳定（无随机）。
func TestTrackerHealthScoreDecayDirection(t *testing.T) {
	h := NewTrackerHealth(t.TempDir())
	now := time.Now()
	fresh := "udp://fresh.example.com:1337/announce"
	old := "udp://old.example.com:1337/announce"
	bad := "udp://bad.example.com:1337/announce"

	h.RecordSuccess(fresh, now)
	h.RecordSuccess(old, now.Add(-trackerScoreHalfLife)) // 7 天前
	h.RecordFailure(bad, now)

	sf := h.Score(fresh)
	so := h.Score(old)
	sb := h.Score(bad)

	if math.Abs(sf-1.0) > 0.01 {
		t.Fatalf("刚成功的评分应约 1.0，实际 %v", sf)
	}
	if math.Abs(so-0.5) > 0.01 {
		t.Fatalf("7 天前的成功衰减后应约 0.5，实际 %v", so)
	}
	if !(sf > so) {
		t.Fatalf("衰减方向错误：新成功 %v 应大于 7 天前成功 %v", sf, so)
	}
	if !(sb < 0) {
		t.Fatalf("失败的评分应为负，实际 %v", sb)
	}
	if h.Score(fresh) != sf || h.Score(old) != so {
		t.Fatal("同一时刻重复取分应稳定（不得引入随机）")
	}
}

// TestTrackerHealthPersistenceRoundTrip H-53 用例 12：Save → 新实例 Load 后
// 失败计数/移除态/评分一致（health.json 带 schemaVersion）。
func TestTrackerHealthPersistenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	ok := "udp://keep.example.com:1337/announce"
	gone := "udp://gone.example.com:6969/announce"

	h := NewTrackerHealth(dir)
	if err := h.Load(); err != nil {
		t.Fatalf("无文件时 Load 应返回 nil: %v", err)
	}
	if len(h.Active(now)) != 0 {
		t.Fatal("无文件时活跃集应为空")
	}
	h.RecordSuccess(ok, now)
	h.RecordFailure(ok, now.Add(time.Minute))
	h.RecordFailure(gone, now)
	h.RecordFailure(gone, now.Add(time.Minute))
	h.RecordFailure(gone, now.Add(2*time.Minute))
	wantOK, wantGone := h.Score(ok), h.Score(gone)
	if err := h.Save(); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	h2 := NewTrackerHealth(dir)
	if err := h2.Load(); err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if h2.Removed(ok) {
		t.Fatal("ok 不应是移除态")
	}
	if !h2.Removed(gone) {
		t.Fatal("gone 应保持移除态")
	}
	if got := h2.Score(ok); math.Abs(got-wantOK) > 1e-6 {
		t.Fatalf("ok 评分往返不一致: got %v want %v", got, wantOK)
	}
	if got := h2.Score(gone); math.Abs(got-wantGone) > 1e-6 {
		t.Fatalf("gone 评分往返不一致: got %v want %v", got, wantGone)
	}
	active := h2.Active(now)
	if len(active) != 1 || active[0] != ok {
		t.Fatalf("活跃集往返不一致: %v", active)
	}
	// 落盘形态必须带 schemaVersion（迁移/拒绝的判据）。
	raw, err := os.ReadFile(filepath.Join(dir, trackerHealthFileName))
	if err != nil {
		t.Fatalf("读 health.json 失败: %v", err)
	}
	var env struct {
		SchemaVersion int                        `json:"schemaVersion"`
		Entries       map[string]json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("health.json 不是合法 JSON: %v", err)
	}
	if env.SchemaVersion != TrackerHealthSchemaVersion {
		t.Fatalf("schemaVersion 应为 %d，实际 %d", TrackerHealthSchemaVersion, env.SchemaVersion)
	}
	if len(env.Entries) != 2 {
		t.Fatalf("entries 应有 2 条，实际 %d", len(env.Entries))
	}
}

// TestTrackerHealthCorruptFileFallback H-53 用例 13：health.json 损坏 → Load
// 返回 nil（不阻塞启动）、状态回退空集、坏文件留档 .corrupt-<ts> 且不被删除。
func TestTrackerHealthCorruptFileFallback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, trackerHealthFileName)
	if err := os.WriteFile(path, []byte("{ this is not json"), 0o644); err != nil {
		t.Fatalf("写坏文件失败: %v", err)
	}
	h := NewTrackerHealth(dir)
	if err := h.Load(); err != nil {
		t.Fatalf("损坏文件应回退空集（返回 nil），实际 %v", err)
	}
	now := time.Now()
	if len(h.Active(now)) != 0 {
		t.Fatal("损坏回退后活跃集应为空")
	}
	if h.Removed("udp://x.example.com:1337/announce") {
		t.Fatal("损坏回退后不应有任何移除态")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("坏文件应已改名为留档（原路径应不存在），err=%v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读目录失败: %v", err)
	}
	archived := 0
	for _, e := range entries {
		if strings.Contains(e.Name(), trackerHealthFileName+trackerCorruptSuffix) {
			archived++
			if fi, ferr := e.Info(); ferr != nil || fi.Size() == 0 {
				t.Fatalf("留档文件不应为空: %s", e.Name())
			}
		}
	}
	if archived != 1 {
		t.Fatalf("应恰好留档 1 份 .corrupt-*，实际 %d（目录: %v）", archived, entries)
	}
	// 留档后仍可正常写入新状态（不因为一次损坏永久失效）。
	h.RecordSuccess("udp://y.example.com:1337/announce", now)
	if err := h.Save(); err != nil {
		t.Fatalf("损坏回退后 Save 失败: %v", err)
	}
	// schemaVersion 过高按不可读处理：留档而非覆盖写。
	tooNew := filepath.Join(dir, trackerHealthFileName)
	if err := os.WriteFile(tooNew, []byte(`{"schemaVersion":999,"entries":{}}`), 0o644); err != nil {
		t.Fatalf("写高版本文件失败: %v", err)
	}
	h3 := NewTrackerHealth(dir)
	if err := h3.Load(); err != nil {
		t.Fatalf("高版本文件应按回退处理，实际 %v", err)
	}
	if len(h3.Active(time.Now())) != 0 {
		t.Fatal("高版本回退后活跃集应为空")
	}
}

// TestTrackerHealthAtomicWriteNoTmpResidue H-53 用例 14：原子写不留 .tmp-* 残留，
// 且重复保存后目录里只有一份 health.json（内容为新旧之一，不会是半截）。
func TestTrackerHealthAtomicWriteNoTmpResidue(t *testing.T) {
	dir := t.TempDir()
	h := NewTrackerHealth(dir)
	now := time.Now()
	for i := 0; i < 5; i++ {
		tr := fmt.Sprintf("udp://atomic%02d.example.com:1337/announce", i)
		h.RecordSuccess(tr, now)
		if err := h.Save(); err != nil {
			t.Fatalf("第 %d 次 Save 失败: %v", i, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读目录失败: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("原子写残留临时文件: %s（目录: %v）", e.Name(), names)
		}
	}
	if len(entries) != 1 || entries[0].Name() != trackerHealthFileName {
		t.Fatalf("目录应只有 health.json，实际 %v", names)
	}
	raw, err := os.ReadFile(filepath.Join(dir, trackerHealthFileName))
	if err != nil {
		t.Fatalf("读 health.json 失败: %v", err)
	}
	var f trackerHealthFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("health.json 应为完整合法 JSON（无半截写）: %v", err)
	}
	if len(f.Entries) != 5 {
		t.Fatalf("entries 应有 5 条，实际 %d", len(f.Entries))
	}
}

// TestTrackerHealthFilterActivePreservesOrder H-53 用例 15：FilterActive 只剔除
// 已移除项，其余保序原样返回；无任何状态时列表逐条不变（零行为差异落点）。
func TestTrackerHealthFilterActivePreservesOrder(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	list := legacyPublicTrackersH52()

	// 空状态：原样返回。
	h := NewTrackerHealth(dir)
	got := h.FilterActive(list, now)
	if !eqStrings(got, list) {
		t.Fatalf("空健康度不应改变列表:\n got %v\nwant %v", got, list)
	}

	// 移除中间一条：其余保序。
	victim := list[2]
	for i := 0; i < 3; i++ {
		h.RecordFailure(victim, now.Add(time.Duration(i)*time.Minute))
	}
	got = h.FilterActive(list, now)
	want := append(append([]string{}, list[:2]...), list[3:]...)
	if !eqStrings(got, want) {
		t.Fatalf("移除项未正确剔除或顺序被改:\n got %v\nwant %v", got, want)
	}
	// Manager 侧同样生效（health.json 存在时的接入路径）。
	// 注意构造入参是 trackers 目录（<btDataDir>/trackers），与 Manager 的约定一致。
	trackersDir := filepath.Join(dir, trackerDirName)
	if err := os.MkdirAll(trackersDir, 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	hp := NewTrackerHealth(trackersDir)
	for i := 0; i < 3; i++ {
		hp.RecordFailure(victim, now.Add(time.Duration(i)*time.Minute))
	}
	if err := hp.Save(); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}
	m := newTestManagerH52(t, dir)
	if got := m.Trackers(); !eqStrings(got, want) {
		t.Fatalf("Manager 列表未应用健康度过滤:\n got %v\nwant %v", got, want)
	}
	if m.Health() == nil {
		t.Fatal("Manager.Health 不应为 nil")
	}
}
