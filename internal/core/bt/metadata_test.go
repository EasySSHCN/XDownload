// metadata_test.go —— H-54 磁力元数据落盘的离线单测。
//
// 为什么全部不联网：元数据落盘/读回/损坏判定都是纯文件 + bencode 工作，构造
// 一个合法的 metainfo.MetaInfo（单个 4 字节文件的 info 字典）即可覆盖全部
// 分支；不需要 torrent 客户端、不需要 DHT/tracker，符合"不依赖真实网络"的
// 验收前提。addFromMetaInfo 需要真实 *torrent.Client，故不在本文件断言。
package bt

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// testMetaInfoH54 造一份合法的元数据：单文件 4 字节、piece 长度 16384、
// 一个 piece 哈希（全零，内容无需真实存在——这里只验证 bencode 往返）。
func testMetaInfoH54(t *testing.T) *metainfo.MetaInfo {
	t.Helper()
	info := metainfo.Info{
		Name:        "h54.bin",
		PieceLength: 16384,
		Length:      4,
		Pieces:      make([]byte, 20),
	}
	var buf bytes.Buffer
	if err := bencode.NewEncoder(&buf).Encode(info); err != nil {
		t.Fatalf("构造 info 字典失败: %v", err)
	}
	return &metainfo.MetaInfo{
		InfoBytes: buf.Bytes(),
		Announce:  "udp://tracker.example.invalid:1337/announce",
	}
}

// tempPtr 让 *MetaInfo 在测试里不必重复取地址（可读性）。
func saveMeta(t *testing.T, dir string, mi *metainfo.MetaInfo) (string, string) {
	t.Helper()
	hashHex := hashHex(mi.HashInfoBytes())
	path, err := saveMetadata(dir, hashHex, mi)
	if err != nil {
		t.Fatalf("saveMetadata 失败: %v", err)
	}
	return path, hashHex
}

// TestMetadataRoundTrip H-54 用例 1：保存 → 读回，断言文件存在、内容可解析、
// infohash 与文件名一致。
func TestMetadataRoundTrip(t *testing.T) {
	dataDir := t.TempDir()
	mi := testMetaInfoH54(t)
	wantHash := mi.HashInfoBytes()
	wantHex := hashHex(wantHash)

	path, hashHexName := saveMeta(t, filepath.Join(dataDir, metadataDirName), mi)
	t.Cleanup(func() { _ = os.RemoveAll(dataDir) })

	if hashHexName != wantHex {
		t.Fatalf("文件名哈希不一致: got %s want %s", hashHexName, wantHex)
	}
	wantPath := filepath.Join(dataDir, metadataDirName, wantHex+metadataExt)
	if path != wantPath {
		t.Fatalf("落盘路径不符约定: got %s want %s", path, wantPath)
	}
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("元数据文件不存在: path=%s err=%v", path, err)
	}

	// 读回并逐项校验：可解析 / infohash 一致 / info 字典原样。
	back, err := loadMetadata(path, wantHash)
	if err != nil {
		t.Fatalf("loadMetadata 失败: %v", err)
	}
	if got := back.HashInfoBytes(); got != wantHash {
		t.Fatalf("读回 infohash 不一致: got %s want %s", hashHex(got), wantHex)
	}
	if !bytes.Equal(back.InfoBytes, mi.InfoBytes) {
		t.Fatalf("读回 info 字典与写入不一致")
	}
	if back.Announce != mi.Announce {
		t.Fatalf("读回 announce 不一致: got %q want %q", back.Announce, mi.Announce)
	}

	// Manager.MetadataPath 只读查询：命中且路径一致。
	m := &Manager{defaultDir: dataDir}
	gotPath, ok := m.MetadataPath(strings.ToUpper(wantHex)) // 大写也应归一化命中
	if !ok || gotPath != wantPath {
		t.Fatalf("MetadataPath 命中失败: ok=%v path=%s want %s", ok, gotPath, wantPath)
	}

	// takeLocalMetadata 命中分支：返回可用 MetaInfo（addIn 用它建任务）。
	hitMI, hitPath, st := m.takeLocalMetadata(wantHash)
	if st != metadataHit || hitMI == nil || hitPath != wantPath {
		t.Fatalf("takeLocalMetadata 未命中: st=%v path=%s", st, hitPath)
	}
}

// TestMetadataCorruptFallback H-54 用例 2：半截字节 → 加载报错、文件被删除、
// 回落路径被标记（日志 bt-metadata-corrupt= + status=metadataCorrupt）。
func TestMetadataCorruptFallback(t *testing.T) {
	dataDir := t.TempDir()
	mi := testMetaInfoH54(t)
	wantHash := mi.HashInfoBytes()
	wantHex := hashHex(wantHash)

	// 造"写了一半"的文件：真有内容的元数据被截断到 10 字节。
	full := filepath.Join(dataDir, metadataDirName, wantHex+metadataExt)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if buf.Len() <= 10 {
		t.Fatalf("样本过短，无法构造截断用例: %d", buf.Len())
	}
	if err := os.WriteFile(full, buf.Bytes()[:10], 0o644); err != nil {
		t.Fatalf("写损坏文件失败: %v", err)
	}

	// 加载必须报 ErrMetadataCorrupt。
	if _, err := loadMetadata(full, wantHash); !errors.Is(err, ErrMetadataCorrupt) {
		t.Fatalf("损坏文件未返回 ErrMetadataCorrupt: %v", err)
	}

	// 截获标准日志，断言标记串（排障口径 bt-metadata-corrupt=前8位）。
	var logBuf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(old) })

	m := &Manager{defaultDir: dataDir}
	gotMI, gotPath, st := m.takeLocalMetadata(wantHash)
	if st != metadataCorrupt || gotMI != nil {
		t.Fatalf("损坏文件未走 corrupt 分支: st=%v mi=%v", st, gotMI)
	}
	if gotPath != full {
		t.Fatalf("corrupt 路径不符: got %s want %s", gotPath, full)
	}
	if _, err := os.Stat(full); !os.IsNotExist(err) {
		t.Fatalf("损坏文件未被删除: err=%v", err)
	}
	if !strings.Contains(logBuf.String(), "bt-metadata-corrupt="+wantHex[:8]) {
		t.Fatalf("日志缺少 bt-metadata-corrupt 标记: %q", logBuf.String())
	}

	// 删除后回落：再查一次必须是 miss（不是反复 corrupt），与"无文件"等价。
	if _, _, st2 := m.takeLocalMetadata(wantHash); st2 != metadataMiss {
		t.Fatalf("损坏文件删除后应为 miss，实得 %v", st2)
	}
	// MetadataPath 也应为未命中。
	if p, ok := m.MetadataPath(wantHex); ok {
		t.Fatalf("删除后 MetadataPath 仍报命中: %s", p)
	}
}

// TestMetadataNoFileMiss H-54：无文件时（绝大多数首次添加磁力）必须静默 miss，
// 不产生任何日志、不创建目录——即"默认零行为差异"。
func TestMetadataNoFileMiss(t *testing.T) {
	dataDir := t.TempDir()
	mi := testMetaInfoH54(t)
	wantHash := mi.HashInfoBytes()

	var logBuf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(old) })

	m := &Manager{defaultDir: dataDir}
	if gotMI, _, st := m.takeLocalMetadata(wantHash); st != metadataMiss || gotMI != nil {
		t.Fatalf("无文件时应为 miss，实得 %v", st)
	}
	if logBuf.Len() != 0 {
		t.Fatalf("无文件时不应有任何日志: %q", logBuf.String())
	}
	if _, err := os.Stat(filepath.Join(dataDir, metadataDirName)); !os.IsNotExist(err) {
		t.Fatalf("miss 不应创建 metadata 目录: %v", err)
	}
	if p, ok := m.MetadataPath(hashHex(wantHash)); ok || p == "" {
		t.Fatalf("无文件时 MetadataPath 应 ok=false 且给出候选路径: ok=%v path=%s", ok, p)
	}
}

// TestMetadataAtomicNoResidue H-54 用例 3：保存后目录无残留 .tmp-*，
// 且重复保存（覆盖）同样不留残留、内容始终可解析。
func TestMetadataAtomicNoResidue(t *testing.T) {
	dataDir := t.TempDir()
	mi := testMetaInfoH54(t)
	metaDir := filepath.Join(dataDir, metadataDirName)

	path, hashHexName := saveMeta(t, metaDir, mi)
	// 覆盖写一次（模拟重启后再拿到同一 infohash 的元数据）。
	if _, err := saveMetadata(metaDir, hashHexName, mi); err != nil {
		t.Fatalf("覆盖保存失败: %v", err)
	}

	entries, err := os.ReadDir(metaDir)
	if err != nil {
		t.Fatalf("读目录失败: %v", err)
	}
	if len(entries) != 1 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("目录只应有 1 个 .torrent，实得 %d: %v", len(entries), names)
	}
	for _, pat := range []string{"*tmp*", "*.tmp-*"} {
		if left, _ := filepath.Glob(filepath.Join(metaDir, pat)); len(left) != 0 {
			t.Fatalf("残留临时文件 %s: %v", pat, left)
		}
	}
	if entries[0].Name() != hashHexName+metadataExt {
		t.Fatalf("目录内容不是预期元数据文件: %s", entries[0].Name())
	}
	if _, err := loadMetadata(path, mi.HashInfoBytes()); err != nil {
		t.Fatalf("覆盖后文件不可解析: %v", err)
	}
}

// TestMetadataHashMismatchArchived H-54 + RV-20261213（复审 F9②）：
// 文件名对但内容不是该 infohash（错文件/串号）必须判 corrupt——绝不能拿别的
// 种子的元数据建任务；并且**不再静默删除**，改为改名留档
// <hash>.torrent.mismatch-<ts> + 日志 bt-metadata-mismatch=<前8位>。
func TestMetadataHashMismatchArchived(t *testing.T) {
	dataDir := t.TempDir()
	mi := testMetaInfoH54(t)
	other := testMetaInfoH54(t)
	other.InfoBytes = append([]byte(nil), mi.InfoBytes...)
	// 改内层 info（不同 Length → 不同 infohash）。
	info := metainfo.Info{Name: "h54.bin", PieceLength: 16384, Length: 8, Pieces: make([]byte, 20)}
	var buf bytes.Buffer
	if err := bencode.NewEncoder(&buf).Encode(info); err != nil {
		t.Fatalf("构造第二个 info 失败: %v", err)
	}
	other.InfoBytes = buf.Bytes()
	if other.HashInfoBytes() == mi.HashInfoBytes() {
		t.Fatalf("样本构造失败：两个 infohash 不应相同")
	}

	// 用 other 的内容写到 mi 的文件名下。
	wantHex := hashHex(mi.HashInfoBytes())
	path := filepath.Join(dataDir, metadataDirName, wantHex+metadataExt)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if _, err := saveMetadata(filepath.Dir(path), hashHex(other.HashInfoBytes()), other); err != nil {
		t.Fatalf("写 other 失败: %v", err)
	}
	src := filepath.Join(filepath.Dir(path), hashHex(other.HashInfoBytes())+metadataExt)
	body, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("读 other 失败: %v", err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatalf("写串号文件失败: %v", err)
	}

	var logBuf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(old) })

	m := &Manager{defaultDir: dataDir}
	if _, _, st := m.takeLocalMetadata(mi.HashInfoBytes()); st != metadataCorrupt {
		t.Fatalf("infohash 不匹配应判 corrupt，实得 %v", st)
	}
	// 原文件名必须消失（不能继续被当成命中）。
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("串号文件应改名而非留在原位: err=%v", err)
	}
	// 必须留下且只留一个 .mismatch-<ts> 归档，内容逐字节保留。
	archived, err := filepath.Glob(path + mismatchSuffix + "*")
	if err != nil {
		t.Fatalf("glob 归档失败: %v", err)
	}
	if len(archived) != 1 {
		t.Fatalf("应恰好 1 个 mismatch 归档，实得 %d: %v", len(archived), archived)
	}
	got, rerr := os.ReadFile(archived[0])
	if rerr != nil {
		t.Fatalf("归档不可读: %v", rerr)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("归档内容与串号原文不一致（改名不得改内容）")
	}
	if !strings.Contains(logBuf.String(), "bt-metadata-mismatch="+wantHex[:8]) {
		t.Fatalf("日志缺少 bt-metadata-mismatch 标记: %q", logBuf.String())
	}
	// 再查一次：原位已无文件 → miss（不会反复归档、也不会反复告警）。
	if _, _, st2 := m.takeLocalMetadata(mi.HashInfoBytes()); st2 != metadataMiss {
		t.Fatalf("归档后再次查询应为 miss，实得 %v", st2)
	}
}

// TestMetadataCleanupStaleTmp RV-20261213（复审 F9①）：崩溃残留
// .<hash>.torrent.tmp-* 必须被清理（>1h），未超期的与正常文件一律不动；
// 另验证"首次使用元数据目录时清一次"这条接线（拿掉调用 → 本用例红）。
func TestMetadataCleanupStaleTmp(t *testing.T) {
	dataDir := t.TempDir()
	metaDir := filepath.Join(dataDir, metadataDirName)
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	hashName := strings.Repeat("c3", 20) + metadataExt

	stale := filepath.Join(metaDir, "."+hashName+".tmp-123456")
	fresh := filepath.Join(metaDir, "."+hashName+".tmp-abcdef")
	keepTorrent := filepath.Join(metaDir, hashName)
	keepMismatch := filepath.Join(metaDir, hashName+".mismatch-20260101-000000")
	for _, p := range []string{stale, fresh, keepTorrent, keepMismatch} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatalf("写样本 %s 失败: %v", p, err)
		}
	}
	now := time.Now()
	// stale：2h 前；fresh：就在刚才；正常文件也做旧（证明只按名字 + 时间同时判）。
	if err := os.Chtimes(stale, now.Add(-2*time.Hour), now.Add(-2*time.Hour)); err != nil {
		t.Fatalf("改 stale mtime 失败: %v", err)
	}
	if err := os.Chtimes(keepTorrent, now.Add(-48*time.Hour), now.Add(-48*time.Hour)); err != nil {
		t.Fatalf("改 torrent mtime 失败: %v", err)
	}
	if err := os.Chtimes(keepMismatch, now.Add(-48*time.Hour), now.Add(-48*time.Hour)); err != nil {
		t.Fatalf("改 mismatch mtime 失败: %v", err)
	}

	if n := cleanupStaleMetadataTmp(metaDir, now, staleTmpTTL); n != 1 {
		t.Fatalf("应清理 1 个超期 tmp，实得 %d", n)
	}
	for _, p := range []string{stale} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("超期 tmp 未被清理: %s err=%v", p, err)
		}
	}
	for _, p := range []string{fresh, keepTorrent, keepMismatch} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("不应动的文件被删: %s err=%v", p, err)
		}
	}
	// 目录不存在时静默 0（不创建目录）。
	if n := cleanupStaleMetadataTmp(filepath.Join(dataDir, "nope"), now, staleTmpTTL); n != 0 {
		t.Fatalf("目录不存在时应返回 0，实得 %d", n)
	}

	// 接线：首次 takeLocalMetadata 触发一次清理并记 bt-metadata-tmp-cleanup=<n>。
	dataDir2 := t.TempDir()
	metaDir2 := filepath.Join(dataDir2, metadataDirName)
	if err := os.MkdirAll(metaDir2, 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	stale2 := filepath.Join(metaDir2, "."+hashName+".tmp-oldone")
	if err := os.WriteFile(stale2, []byte("x"), 0o644); err != nil {
		t.Fatalf("写样本失败: %v", err)
	}
	old := time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(stale2, old, old); err != nil {
		t.Fatalf("改 mtime 失败: %v", err)
	}
	var logBuf bytes.Buffer
	oldW := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(oldW) })

	m2 := &Manager{defaultDir: dataDir2}
	if _, _, st := m2.takeLocalMetadata(testMetaInfoH54(t).HashInfoBytes()); st != metadataMiss {
		t.Fatalf("无 .torrent 时应为 miss，实得 %v", st)
	}
	if _, err := os.Stat(stale2); !os.IsNotExist(err) {
		t.Fatalf("首次使用时未清理超期 tmp: err=%v", err)
	}
	if !strings.Contains(logBuf.String(), "bt-metadata-tmp-cleanup=1") {
		t.Fatalf("日志缺少 bt-metadata-tmp-cleanup=1: %q", logBuf.String())
	}
}

// TestMetadataCleanupOnAddTorrentFile RV-20261213 F9 收尾：AddTorrentFile
// 入口同样触发每进程每目录一次的 tmp 崩溃残留清理（与磁力入口 takeLocalMetadata
// 等价的"首次使用元数据目录"时机）。不联网：AddTorrentFromFile 的元数据来自
// 本地文件，客户端不与任何对端/tracker 通信。
func TestMetadataCleanupOnAddTorrentFile(t *testing.T) {
	dataDir := t.TempDir()
	metaDir := filepath.Join(dataDir, metadataDirName)
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	// 预置一个超期 tmp 残留。
	hashName := strings.Repeat("ab", 20) + metadataExt
	stale := filepath.Join(metaDir, "."+hashName+".tmp-stale")
	if err := os.WriteFile(stale, []byte("x"), 0o644); err != nil {
		t.Fatalf("写样本失败: %v", err)
	}
	old := time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatalf("改 mtime 失败: %v", err)
	}
	// 本地 .torrent 样本。
	torrentPath := filepath.Join(dataDir, "sample.torrent")
	mi := testMetaInfoH54(t)
	var tb bytes.Buffer
	if err := bencode.NewEncoder(&tb).Encode(mi); err != nil {
		t.Fatalf("编码 .torrent 失败: %v", err)
	}
	if err := os.WriteFile(torrentPath, tb.Bytes(), 0o644); err != nil {
		t.Fatalf("写 .torrent 失败: %v", err)
	}
	// 离线客户端：全部闸门关死，只解析本地文件。
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dataDir
	cfg.ListenHost = func(string) string { return "127.0.0.1" }
	cfg.ListenPort = 0
	cfg.NoDHT = true
	cfg.NoDefaultPortForwarding = true
	cfg.DisablePEX = true
	cfg.DisableUTP = true
	cfg.DisableIPv6 = true
	cfg.DisableTrackers = true
	c, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatalf("建客户端失败: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	m := &Manager{defaultDir: dataDir, client: c}
	tt, err := m.AddTorrentFile(torrentPath)
	if err != nil {
		t.Fatalf("AddTorrentFile 失败: %v", err)
	}
	if tt == nil || tt.Name == "" {
		t.Fatalf("应返回已建任务")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("AddTorrentFile 入口未清理超期 tmp: err=%v", err)
	}
}

// TestNormalizeHashHex H-54：文件名只接受 40 位十六进制，其余一律拒绝
// （杜绝用户输入被拼进路径）。
func TestNormalizeHashHex(t *testing.T) {
	good := strings.Repeat("a1", 20)
	cases := []struct{ in, want string }{
		{good, good},
		{strings.ToUpper(good), good}, // 大写归一化为小写（文件名恒小写）
		{"  " + good + "\t", good},
		{"", ""},
		{"zz" + good[2:], ""},         // 非十六进制
		{good[:38], ""},               // 太短
		{good + "00", ""},             // 太长
		{"../../etc/passwd", ""},      // 路径穿越样式
		{strings.Repeat("g", 40), ""}, // 位数对但非十六进制
	}
	for _, c := range cases {
		if got := normalizeHashHex(c.in); got != c.want {
			t.Fatalf("normalizeHashHex(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestMagnetInfoHashH54：磁力 URI 解析 infohash（含大写与 xt 形式），
// 解析失败必须返回 false 而不是零哈希（避免把 "" 当成命中）。
func TestMagnetInfoHashH54(t *testing.T) {
	hexName := strings.Repeat("b2", 20)
	okURI := "magnet:?xt=urn:btih:" + hexName + "&dn=h54&tr=udp%3A%2F%2Ftracker.example.invalid%3A1337"
	h, ok := magnetInfoHash(okURI)
	if !ok || hashHex(h) != hexName {
		t.Fatalf("磁力解析失败: ok=%v hash=%s want %s", ok, hashHex(h), hexName)
	}
	if h2, ok2 := magnetInfoHash(strings.ToUpper(okURI)); !ok2 || h2 != h {
		t.Fatalf("大写磁力解析失败: ok=%v", ok2)
	}
	for _, bad := range []string{"", "http://example.invalid/x", "magnet:?dn=onlyname"} {
		if _, ok := magnetInfoHash(bad); ok {
			t.Fatalf("非法磁力不应解析成功: %q", bad)
		}
	}
}
