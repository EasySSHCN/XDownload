package main

// extload_test.go —— R-20261207-008 ③ ext 启动加载回归线：
// author/name 白名单（防路径穿越/Windows 保留名）+ 扫描装载行为
// （合法装载计数、非法/损坏跳过不阻断）。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidExtID(t *testing.T) {
	for _, ok := range []string{"alice", "Alice-Dev_2", "my.ext", "v1.0"} {
		if !validExtID(ok) {
			t.Errorf("validExtID(%q) = false，应允许", ok)
		}
	}
	for _, bad := range []string{
		"", ".", "..",
		`../evil`,        // 穿越分量
		"a/b",            // 路径分隔符
		`a\b`,            // Windows 分隔符
		"C:",             // 盘符
		"CON", "con.txt", // Windows 保留设备名（含带扩展名形态）
		"NUL", "lpt1.bar", // 同上
		"name.",                                  // 末尾点（Win32 剥离语义静默改写）
		"name ",                                  // 末尾空格（同上）
		"a<b", `a>b`, `a"b`, "a|b", "a?b", "a*b", // Win32 非法字符
		"a b", // 空格不在白名单字符集
	} {
		if validExtID(bad) {
			t.Errorf("validExtID(%q) = true，应拒绝", bad)
		}
	}
}

// writeExtDir 写一个最小可装载扩展目录（manifest name/author/version 必填 + index.js）。
func writeExtDir(t *testing.T, root, dirname, author, name string) string {
	t.Helper()
	dir := filepath.Join(root, "extensions", dirname)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"` + name + `","author":"` + author + `","version":"1.0.0"}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte("1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLoadExtensionsScanAndValidate(t *testing.T) {
	dataDir := t.TempDir()
	var logs []string
	log := func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }

	// 合法扩展：装载成功，存储子目录落在 dataDir/ext/<author@name>/
	writeExtDir(t, dataDir, "good-ext", "alice", "good")
	// 非法 author（穿越载荷）：前置校验拒绝，不进路径推导、不装载
	writeExtDir(t, dataDir, "evil-ext", "../evil", "boom")
	// 损坏 manifest：读失败跳过
	bad := filepath.Join(dataDir, "extensions", "broken")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, "manifest.json"), []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 文件条目（非目录）：忽略
	if err := os.WriteFile(filepath.Join(dataDir, "extensions", "loose.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	extEngine = nil // 测试进程内重置进程级引擎
	n := loadExtensions(dataDir, log)
	if n != 1 {
		t.Fatalf("应恰好装载 1 个合法扩展，得到 %d（日志 %v）", n, logs)
	}
	// 装载成功即证明 author/name 通过白名单、LoadExtensionWithStorage 全量
	// 校验通过（存储子目录 dataDir/ext/<author@name> 由首次 cookie 落盘时
	// MkdirAll，装载本身不建目录，故此处以日志断言放行结果）。
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, `author="alice" name="good"`) {
		t.Fatalf("合法扩展应有装载日志: %s", joined)
	}
	if !strings.Contains(joined, "../evil") {
		t.Fatalf("非法 author 跳过应有日志留痕: %s", joined)
	}

	// 同一 author@name 重复装载（幂等扫描）不阻断、计数继续累计
	n2 := loadExtensions(dataDir, log)
	if n2 != 1 {
		t.Fatalf("重复扫描应继续装载 1 个，得到 %d（日志 %v）", n2, logs)
	}
}

func TestLoadExtensionsNoDir(t *testing.T) {
	extEngine = nil
	if n := loadExtensions(filepath.Join(t.TempDir(), "nope"), func(string, ...any) {}); n != 0 {
		t.Fatalf("无 extensions/ 目录应静默返回 0，得到 %d", n)
	}
}

// TestLoadExtensionsSkipsInvalidManifest manifest 用权威 ext.ParseManifest 校验
// （终审收敛：不再用只认 name/author 的私有结构体）：结构不过即跳过并留
// 日志，不进装载。
func TestLoadExtensionsSkipsInvalidManifest(t *testing.T) {
	dataDir := t.TempDir()
	dir := filepath.Join(dataDir, "extensions", "noversion")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"name":"nv","author":"al"}`), 0o644); err != nil { // 缺 version
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte("1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var logs []string
	log := func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	extEngine = nil
	if n := loadExtensions(dataDir, log); n != 0 {
		t.Fatalf("缺 version 的 manifest 不应装载，得到 %d（日志 %v）", n, logs)
	}
	if joined := strings.Join(logs, "\n"); !strings.Contains(joined, "manifest 校验失败") || !strings.Contains(joined, "version") {
		t.Fatalf("应记录权威 schema 的校验失败原因: %s", joined)
	}
}

// TestLoadExtensionsRoutesConsoleLogToHostLog 扩展脚本顶层 console.log 经主程序
// 日志落点（logf → xdownload.log）——与接线日志同一个落点；写 os.Stdout 时
// 桌面模式下无人可见，扩展自带的诊断信息直接丢失（终审收敛）。
func TestLoadExtensionsRoutesConsoleLogToHostLog(t *testing.T) {
	dataDir := t.TempDir()
	dir := writeExtDir(t, dataDir, "chatty", "bob", "chatty")
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(`console.log("hello from ext");`), 0o644); err != nil {
		t.Fatal(err)
	}
	var logs []string
	log := func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	extEngine = nil
	if n := loadExtensions(dataDir, log); n != 1 {
		t.Fatalf("应装载 1 个扩展，得到 %d（日志 %v）", n, logs)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "ext: [bob@chatty] hello from ext") {
		t.Fatalf("扩展 console.log 应经主程序日志落点输出: %s", joined)
	}
}
