package persist

// C3-20261213 状态文件四条硬化的回归：
// ①原子写（tmp+fsync+rename，写后无残留 tmp、内容可解析）
// ②schemaVersion（低版本迁移、高版本拒绝启动）
// ③有界备份（保留 3 份，主文件损坏自动回退）
// ④决策点（手册条款，不在单测范围内）

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustOpen(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open(%s): %v", dir, err)
	}
	return s
}

// 新写入的落盘形态必须是 v2 envelope，且没有残留 .tmp 文件。
func TestFlushWritesVersionedEnvelopeAtomically(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir)
	s.Upsert(&TaskRow{ID: "t1", URIs: `["http://example.com/a"]`, State: "active"})
	s.Flush()

	b, err := os.ReadFile(filepath.Join(dir, "tasks.json"))
	if err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	var sf snapshotFile
	if err := json.Unmarshal(b, &sf); err != nil {
		t.Fatalf("snapshot 不是 v2 envelope: %v\n%s", err, b)
	}
	if sf.SchemaVersion != SnapshotSchemaVersion {
		t.Fatalf("schemaVersion=%d want %d", sf.SchemaVersion, SnapshotSchemaVersion)
	}
	if len(sf.Rows) != 1 || sf.Rows[0].ID != "t1" {
		t.Fatalf("rows=%+v", sf.Rows)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") || strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("残留临时文件: %s", e.Name())
		}
	}
}

// v1（裸数组）可读，标记迁移并在下次 flush 落成 v2。
func TestLegacyArrayMigratesToVersioned(t *testing.T) {
	dir := t.TempDir()
	legacy := `[{"id":"old1","uris":"[\"http://example.com/x\"]","state":"paused"}]`
	if err := os.WriteFile(filepath.Join(dir, "tasks.json"), []byte(legacy), 0o644); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	s := mustOpen(t, dir)
	if got := len(s.All()); got != 1 {
		t.Fatalf("legacy rows=%d want 1", got)
	}
	if !s.migrated {
		t.Fatalf("应标记 migrated=true")
	}
	s.Flush()
	b, _ := os.ReadFile(filepath.Join(dir, "tasks.json"))
	var sf snapshotFile
	if err := json.Unmarshal(b, &sf); err != nil {
		t.Fatalf("迁移后不是 v2: %v", err)
	}
	if sf.SchemaVersion != SnapshotSchemaVersion || len(sf.Rows) != 1 || sf.Rows[0].ID != "old1" {
		t.Fatalf("迁移结果异常: %+v", sf)
	}
}

// 版本高于本程序：拒绝启动并给出可操作提示。
func TestSchemaTooNewRefusesOpen(t *testing.T) {
	dir := t.TempDir()
	future := `{"schemaVersion":99,"rows":[]}`
	if err := os.WriteFile(filepath.Join(dir, "tasks.json"), []byte(future), 0o644); err != nil {
		t.Fatalf("write future: %v", err)
	}
	_, err := Open(dir)
	if err == nil {
		t.Fatalf("更高版本应拒绝启动")
	}
	if !strings.Contains(err.Error(), "版本 99") || !strings.Contains(err.Error(), "升级") {
		t.Fatalf("错误信息应含版本号与升级提示: %v", err)
	}
}

// 主文件损坏：自动回退到最近一份可用备份，不丢任务。
func TestCorruptPrimaryFallsBackToBackup(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir)
	s.Upsert(&TaskRow{ID: "keep", URIs: `["http://example.com/k"]`, State: "active"})
	s.Flush() // #1 写主文件（此时无备份可轮换）
	s.Upsert(&TaskRow{ID: "keep2", URIs: `["http://example.com/k2"]`, State: "active"})
	s.Flush() // #2 轮换出 bak1（含 keep），主文件含 keep+keep2

	if err := os.WriteFile(filepath.Join(dir, "tasks.json"), []byte(`{"schemaVersion":2,"rows":[{"id":`), 0o644); err != nil {
		t.Fatalf("corrupt primary: %v", err)
	}
	s2 := mustOpen(t, dir)
	rows := s2.All()
	if len(rows) != 1 || rows[0].ID != "keep" {
		t.Fatalf("应回退到 bak1（仅 keep），实际 %+v", rows)
	}
}

// 备份数量有界：连续 flush 多次只保留 3 份。
func TestBackupsBounded(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir)
	for i := 0; i < 8; i++ {
		s.Upsert(&TaskRow{ID: "t", URIs: `["http://example.com/x"]`, State: "active"})
		s.Flush()
	}
	for i := 1; i <= backupKeep; i++ {
		if _, err := os.Stat(filepath.Join(dir, "tasks.json.bak"+string(rune('0'+i)))); err != nil {
			t.Fatalf("缺少 bak%d: %v", i, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "tasks.json.bak4")); err == nil {
		t.Fatalf("备份超过了 %d 份", backupKeep)
	}
}

// 带 UTF-8 BOM 的快照（外部编辑器/PowerShell 常见）必须能读，不能被当成"无任务"。
func TestSnapshotWithBOMStillLoads(t *testing.T) {
	dir := t.TempDir()
	body := `{"schemaVersion":2,"rows":[{"id":"bom1","uris":"[\"http://example.com/b\"]","state":"active"}]}`
	if err := os.WriteFile(filepath.Join(dir, "tasks.json"), append([]byte{0xEF, 0xBB, 0xBF}, []byte(body)...), 0o644); err != nil {
		t.Fatalf("write bom snapshot: %v", err)
	}
	s := mustOpen(t, dir)
	rows := s.All()
	if len(rows) != 1 || rows[0].ID != "bom1" {
		t.Fatalf("BOM 快照未读入: %+v", rows)
	}
}