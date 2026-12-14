// 签名/密钥子命令 JSON 契约测试（R-20261207-006）：json 模式 stdout 必须
// 仅一行 {"status":"completed",...}（回归防线——text 打印只允许发生在
// format == formatText 分支）；text 模式输出保持历史原样（零行为差异）。
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// captureStdout 捕获 fn 期间进程级 os.Stdout 输出（text 打印发生在 run* 内部，
// 不经 emitResult 注入，测试须重定向捕获）。
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	fn()
	_ = w.Close()
	os.Stdout = old
	out := <-done
	_ = r.Close()
	return out
}

// chdirTemp 切换到临时目录（keygen/sign 会向 cwd 落文件）：t.Chdir 是 Go 1.24+
// 标准库能力，测试结束自动还原并把用例标记为不可并行（替换手写 Getwd/Chdir/Cleanup）。
func chdirTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	return dir
}

// TestKeygenJSONShape keygen json 形状 + 产物落盘。
func TestKeygenJSONShape(t *testing.T) {
	ensureFlags(t)
	chdirTemp(t)
	fields, err := runKeygen(formatJSON)
	if err != nil {
		t.Fatalf("runKeygen: %v", err)
	}
	m, code := runSub(t, fields, err)
	out := requireCompleted(t, m, code)
	if out["privateKeyPath"] != "private.key" || out["publicKeyPath"] != "public.key" {
		t.Fatalf("业务字段不符: %v", out)
	}
	if _, serr := os.Stat("private.key"); serr != nil {
		t.Fatal("private.key 未落盘")
	}
	if _, serr := os.Stat("public.key"); serr != nil {
		t.Fatal("public.key 未落盘")
	}
}

// TestSignAndVerifyJSONShapes sign/verify/sha256 json 形状与签名闭环。
func TestSignAndVerifyJSONShapes(t *testing.T) {
	ensureFlags(t)
	chdirTemp(t)
	// 生成密钥对（直接落 cwd，复用 keygen 产物约定）
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	if err := os.WriteFile("private.key", []byte(hex.EncodeToString(priv)), 0o600); err != nil {
		t.Fatalf("写 private.key: %v", err)
	}
	if err := os.WriteFile("public.key", []byte(hex.EncodeToString(pub)), 0o644); err != nil {
		t.Fatalf("写 public.key: %v", err)
	}
	dataFile := filepath.Join(t.TempDir(), "payload.bin")
	if err := os.WriteFile(dataFile, []byte("payload-bytes"), 0o644); err != nil {
		t.Fatalf("写 payload: %v", err)
	}

	fields, err := runSign(formatJSON, []string{dataFile, "private.key"})
	if err != nil {
		t.Fatalf("runSign: %v", err)
	}
	m, code := runSub(t, fields, err)
	out := requireCompleted(t, m, code)
	sigPath := out["signature"].(string)
	if !strings.HasSuffix(sigPath, ".sig") {
		t.Fatalf("signature = %v", sigPath)
	}
	sum := out["sha256"].(string)
	if len(sum) != 64 {
		t.Fatalf("sha256 长度 = %d", len(sum))
	}
	sigBytes, rerr := os.ReadFile(sigPath) // verify 子命令吃 hex 字面量，读 .sig 文件内容
	if rerr != nil {
		t.Fatalf("读签名文件: %v", rerr)
	}
	sigHex := strings.TrimSpace(string(sigBytes))

	fields, err = runVerify(formatJSON, []string{dataFile, sigHex, "public.key"})
	if err != nil {
		t.Fatalf("runVerify: %v", err)
	}
	m, code = runSub(t, fields, err)
	out = requireCompleted(t, m, code)
	if out["verified"] != true {
		t.Fatalf("verified = %v, 期望 true", out["verified"])
	}

	fields, err = runSHA256(formatJSON, []string{dataFile})
	if err != nil {
		t.Fatalf("runSHA256: %v", err)
	}
	m, code = runSub(t, fields, err)
	out = requireCompleted(t, m, code)
	if out["sha256"] != sum {
		t.Fatalf("sha256 不一致: %v vs %v", out["sha256"], sum)
	}
}

// TestSignManifestTextUnchanged text 模式 sign-manifest stdout 仅 hex 签名
// （发布脚本捕获约定，零行为差异回归线）。
func TestSignManifestTextUnchanged(t *testing.T) {
	ensureFlags(t)
	dir := chdirTemp(t)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	if err := os.WriteFile("manifest-ed25519.private.key", []byte(hex.EncodeToString(priv)), 0o600); err != nil {
		t.Fatalf("写密钥: %v", err)
	}
	manifest := filepath.Join(dir, "latest.json")
	if err := os.WriteFile(manifest, []byte(`{"version":"1.3.10","full":{"url":"https://example.com/a.zip"},"sha256":"aabb","size":123}`), 0o644); err != nil {
		t.Fatalf("写清单: %v", err)
	}
	var so, se bytes.Buffer
	var fields map[string]any
	var err error
	code := 0
	stdout := captureStdout(t, func() { // text 打印在 run* 内部走进程 os.Stdout，构造须一并捕获
		fields, err = runSignManifest(formatText, []string{manifest, "manifest-ed25519.private.key"})
		if err != nil {
			t.Fatalf("runSignManifest: %v", err)
		}
		code = emitResult(&so, &se, fields, err, formatText)
	})
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	sigHexOut := strings.TrimSpace(stdout)
	if len(sigHexOut) != 128 { // 64B ed25519 签名 hex
		t.Fatalf("text stdout = %q, 期望纯 hex 签名", stdout)
	}
	if _, err := hex.DecodeString(sigHexOut); err != nil {
		t.Fatalf("非 hex: %v", err)
	}
}

// TestTextModePrintsStillWork text 模式签名类子命令保持历史输出行
// （zero-diff 回归线：sha256 stdout 仍为纯 hex 一行）。
func TestTextModePrintsStillWork(t *testing.T) {
	ensureFlags(t)
	chdirTemp(t)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_ = os.WriteFile("private.key", []byte(hex.EncodeToString(priv)), 0o600)
	_ = os.WriteFile("public.key", []byte(hex.EncodeToString(pub)), 0o644)
	dataFile := filepath.Join(t.TempDir(), "p.bin")
	_ = os.WriteFile(dataFile, []byte("x"), 0o644)

	// text 模式 hex 行由 run* 内部打到进程 os.Stdout（不经 emit），捕获校验
	stdout := captureStdout(t, func() {
		_, _ = runSHA256(formatText, []string{dataFile})
	})
	if strings.TrimSpace(stdout) != "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881" { // sha256("x") 全文
		t.Fatalf("text sha256 输出漂移: %q", stdout)
	}
}

// TestJSONFailFromRunError run* 返回错误 → json failed 形状（签名类路径同样生效）。
func TestJSONFailFromRunError(t *testing.T) {
	ensureFlags(t)
	chdirTemp(t)
	missing := filepath.Join(t.TempDir(), "missing.bin")
	fields, err := runSHA256(formatJSON, []string{missing})
	m, code := runSub(t, fields, err)
	if code != 1 {
		t.Fatalf("exit = %d, 期望 1", code)
	}
	if m["status"] != "failed" {
		t.Fatalf("status = %v, 期望 failed", m["status"])
	}
	// 断言错误里带出出错文件名即可：系统错误文案随 OS/语言变化
	// （Windows "The system cannot find the file specified" / Unix "no such file
	// or directory"），不得绑定某一种本地化文案。
	if e, _ := m["error"].(string); !strings.Contains(e, "missing.bin") {
		t.Fatalf("error = %v, 期望含出错文件名 %q", e, missing)
	}
}
