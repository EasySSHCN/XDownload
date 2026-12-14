package update

// R-20261128-017：升级检测 Notes 兼容性回归。
// 服务器 latest.json 历史版本 notes 为字符串 URL，旧客户端 map[string]string
// 解码失败 → CheckNow 静默"无更新"。本测试覆盖 string / object / 缺失三种清单
// 及解码异常上抛行为。
//
// R-20261203-002（X-01）：清单级 Ed25519 规范串验签落地后，无签名清单一律拒绝。
// 存量用例改用测试密钥对现场签名（语义不变：notes 三形态/版本比较/缓存），
// 并新增：规范串固定顺序回归、坏签名/缺签名拒绝、篡改版本字段不可降级、
// 开发豁免路径、Asset 双签名字段取值。

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// serveManifest 起一个只回 /v1/update/check 的临时升级服务器。
func serveManifest(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/v1/update/check") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// withTestKeys 现场生成测试密钥对并注入 ManifestPubKeyHex（用后还原），
// 同时强制清空开发豁免环境变量，保证走严格验签路径。
func withTestKeys(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	t.Setenv(allowUnsignedEnv, "")
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	old := ManifestPubKeyHex
	ManifestPubKeyHex = hex.EncodeToString(pub)
	t.Cleanup(func() { ManifestPubKeyHex = old })
	return priv
}

// signedManifest 构造带有效 Ed25519 签名的清单体（签 BuildManifestCanonical 规范串）。
func signedManifest(t *testing.T, priv ed25519.PrivateKey, m Manifest) string {
	t.Helper()
	sig := ed25519.Sign(priv, []byte(BuildManifestCanonical(&m)))
	m.Sig = hex.EncodeToString(sig)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	return string(b)
}

func sampleManifest(version string, notes json.RawMessage) Manifest {
	return Manifest{
		Version:     version,
		ReleaseDate: "2026-12-03",
		Notes:       notes,
		Full: Asset{
			URL:    "http://example.com/xdownload-" + version + ".exe",
			SHA256: "abc",
			Size:   1,
		},
	}
}

// notes 为字符串（老服务器格式）：必须成功解码且判定 available。
func TestCheckNowNotesString(t *testing.T) {
	priv := withTestKeys(t)
	body := signedManifest(t, priv, sampleManifest("1.1.9", json.RawMessage(`"https://xdownload.cn/release/1.1.9"`)))
	srv := serveManifest(t, body)
	m := NewManager("1.1.8", srv.URL, "stable", t.TempDir())
	mf, has, err := m.CheckNow()
	if err != nil || !has {
		t.Fatalf("CheckNow: has=%v err=%v", has, err)
	}
	if mf.Version != "1.1.9" {
		t.Fatalf("version = %q", mf.Version)
	}
	if got := mf.NotesText(); got != "https://xdownload.cn/release/1.1.9" {
		t.Fatalf("NotesText (string) = %q", got)
	}
}

// notes 为对象（新结构化格式）：同样必须成功解码。
func TestCheckNowNotesObject(t *testing.T) {
	priv := withTestKeys(t)
	body := signedManifest(t, priv, sampleManifest("1.1.9", json.RawMessage(`{"zh-CN":"修复若干问题","en":"Bug fixes"}`)))
	srv := serveManifest(t, body)
	m := NewManager("1.1.8", srv.URL, "stable", t.TempDir())
	mf, has, err := m.CheckNow()
	if err != nil || !has {
		t.Fatalf("CheckNow: has=%v err=%v", has, err)
	}
	got := mf.NotesText()
	if !strings.Contains(got, "修复若干问题") {
		t.Fatalf("NotesText (object) = %q", got)
	}
	var obj map[string]string
	if err := json.Unmarshal(mf.Notes, &obj); err != nil {
		t.Fatalf("Notes raw not an object: %v", err)
	}
}

// notes 缺失（服务器应急下线该字段后的线上形态）：必须成功解码。
func TestCheckNowNotesMissing(t *testing.T) {
	priv := withTestKeys(t)
	body := signedManifest(t, priv, sampleManifest("1.1.9", nil))
	srv := serveManifest(t, body)
	m := NewManager("1.1.8", srv.URL, "stable", t.TempDir())
	mf, has, err := m.CheckNow()
	if err != nil || !has {
		t.Fatalf("CheckNow: has=%v err=%v", has, err)
	}
	if got := mf.NotesText(); got != "" {
		t.Fatalf("NotesText (missing) = %q, want empty", got)
	}
}

// 清单本身损坏：解码必须失败并上抛错误（不再静默吞错）。
func TestCheckNowDecodeErrorPropagates(t *testing.T) {
	withTestKeys(t)
	srv := serveManifest(t, `{"version":123,"full":"not-an-object"`)
	m := NewManager("1.1.8", srv.URL, "stable", t.TempDir())
	_, has, err := m.CheckNow()
	if err == nil {
		t.Fatal("decode error should propagate, got nil")
	}
	if has {
		t.Fatal("has should be false on decode error")
	}
}

// 同版本：判定无更新。
func TestCheckNowSameVersion(t *testing.T) {
	priv := withTestKeys(t)
	body := signedManifest(t, priv, sampleManifest("1.1.8", json.RawMessage(`"https://xdownload.cn/release/1.1.8"`)))
	srv := serveManifest(t, body)
	m := NewManager("1.1.8", srv.URL, "stable", t.TempDir())
	_, has, err := m.CheckNow()
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if has {
		t.Fatal("same version should not be available")
	}
}

// NotesText 纯解码层：null 与空白视为缺失。
func TestNotesTextNullAndEmpty(t *testing.T) {
	for _, raw := range []string{"null", "   ", ""} {
		mf := Manifest{Notes: json.RawMessage(raw)}
		if got := mf.NotesText(); got != "" {
			t.Fatalf("NotesText(%q) = %q, want empty", raw, got)
		}
	}
	mf := Manifest{Notes: json.RawMessage(`"https://example.com" `)}
	if got := mf.NotesText(); got != "https://example.com" {
		t.Fatalf("NotesText(quoted-with-space) = %q, want unchanged", got)
	}
}

// ---- R-20261129-006：compareVersion 语义化版本比较回归 ----

func TestCompareVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.1.9", "1.1.10", -1},    // 核心回归：字符串序会误判 1.1.10 < 1.1.9
		{"1.1.10", "1.1.9", 1},     //
		{"1.1.9", "1.1.9", 0},      // 相等
		{"1.2.0", "1.1.99", 1},     // 段内数值比较：2 > 1
		{"v1.1.9", "1.1.9", 0},     // v 前缀
		{"V1.2.0", "1.2.0", 0},     // V 前缀
		{"v1.1.10", "1.1.9", 1},    // v 前缀 + 进位
		{"1.2", "1.2.0", 0},        // 段数不等，缺失段按 0 补齐
		{"1.2", "1.2.1", -1},       // 段数不等且更小
		{"1.2.1", "1.2", 1},        //
		{"1.1.9-beta", "1.1.9", 0}, // 非数字段截断取前缀数字
		{"1.1.9", "1.1.9-beta", 0}, //
		{"", "1.0.0", -1},          // 非法版本回退为全 0
		{"abc", "1.0.0", -1},       //
		{"abc", "def", 0},          // 双非法视为相等
		{"10.0.0", "9.99.99", 1},   // 多位段
	}
	for _, c := range cases {
		if got := compareVersion(c.a, c.b); got != c.want {
			t.Errorf("compareVersion(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestOlderThan(t *testing.T) {
	if !olderThan("1.1.9", "1.1.10") {
		t.Error("1.1.9 should be older than 1.1.10")
	}
	if olderThan("1.1.10", "1.1.9") {
		t.Error("1.1.10 should not be older than 1.1.9")
	}
}

// 清单为 v1.1.10（带 v 前缀、字符串序更大）：客户端 1.1.9 必须判定可升级。
func TestCheckNowNewerVersionWithVPrefix(t *testing.T) {
	priv := withTestKeys(t)
	body := signedManifest(t, priv, sampleManifest("v1.1.10", json.RawMessage(`"https://xdownload.cn/release/1.1.10"`)))
	srv := serveManifest(t, body)
	m := NewManager("1.1.9", srv.URL, "stable", t.TempDir())
	mf, has, err := m.CheckNow()
	if err != nil || !has {
		t.Fatalf("CheckNow: has=%v err=%v", has, err)
	}
	if mf.Version != "v1.1.10" {
		t.Fatalf("version = %q", mf.Version)
	}
}

// 清单为 1.1.10：客户端 1.1.9 必须判定可升级（核心 bug 场景）。
func TestCheckNowNewerVersionNumericCarry(t *testing.T) {
	priv := withTestKeys(t)
	body := signedManifest(t, priv, sampleManifest("1.1.10", nil))
	srv := serveManifest(t, body)
	m := NewManager("1.1.9", srv.URL, "stable", t.TempDir())
	_, has, err := m.CheckNow()
	if err != nil || !has {
		t.Fatalf("CheckNow: has=%v err=%v (1.1.10 must be newer than 1.1.9)", has, err)
	}
}

// 清单版本比客户端更老：必须判定无更新（不再仅靠 ==）。
func TestCheckNowOlderManifestVersion(t *testing.T) {
	priv := withTestKeys(t)
	body := signedManifest(t, priv, sampleManifest("1.1.8", nil))
	srv := serveManifest(t, body)
	m := NewManager("1.1.9", srv.URL, "stable", t.TempDir())
	_, has, err := m.CheckNow()
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if has {
		t.Fatal("older manifest version should not be available")
	}
}

// CACHEFIX-20261129：缓存命中（10 分钟内第二次调用）必须返回非 nil 清单。
// 回归场景：v1.1.9~v1.2.0 首检成功后，10 分钟内再次 checkUpdate → RPC 层 nil 解引用 panic。
func TestCheckNowCacheReturnsManifest(t *testing.T) {
	priv := withTestKeys(t)
	body := signedManifest(t, priv, sampleManifest("9.9.9", nil))
	srv := serveManifest(t, body)
	m := NewManager("1.2.0", srv.URL, "stable", t.TempDir())
	m1, has1, err := m.CheckNow()
	if err != nil || !has1 || m1 == nil {
		t.Fatalf("first CheckNow: has=%v m=%v err=%v", has1, m1, err)
	}
	m2, has2, err := m.CheckNow() // 缓存命中
	if err != nil || !has2 {
		t.Fatalf("cached CheckNow: has=%v err=%v", has2, err)
	}
	if m2 == nil {
		t.Fatal("cached CheckNow returned nil manifest with has=true (panic regression)")
	}
	if m2.Version != m1.Version {
		t.Fatalf("cached version mismatch: %s vs %s", m2.Version, m1.Version)
	}
}

// ---- R-20261203-002：清单级 Ed25519 规范串验签 ----

// 规范串重建顺序固定性：必须以约定顺序手工拼接（version→url→sha256→size），
// 禁止被 JSON Marshal 字母序打乱（R-20261117-008 同款坑）。
func TestBuildManifestCanonicalFieldOrder(t *testing.T) {
	m := &Manifest{
		Version: "v1.2.8",
		Full: Asset{
			URL:    "https://api.xdownload.cn/v1/update/download/v1.2.8/XDownload-1.2.8-portable.exe",
			SHA256: "ab12",
			Size:   23032832,
		},
	}
	got := BuildManifestCanonical(m)
	want := `{"version":"v1.2.8","url":"https://api.xdownload.cn/v1/update/download/v1.2.8/XDownload-1.2.8-portable.exe","sha256":"ab12","size":23032832}`
	if got != want {
		t.Fatalf("canonical =\n%s\nwant\n%s", got, want)
	}
	if !strings.HasPrefix(got, `{"version":`) {
		t.Fatalf("canonical must start with version field (letter-order regression): %s", got)
	}
	if strings.Contains(got, ": ") || strings.Contains(got, ", ") {
		t.Fatalf("canonical must be compact (no spaces): %s", got)
	}
	if again := BuildManifestCanonical(m); again != got {
		t.Fatalf("canonical not deterministic")
	}
}

// 规范串转义语义：JSON 字符串字面量合法转义（" \ 控制字符），且不做 HTML 转义
// （< > & 原样保留）——encoding/json 默认行为会破坏与服务端一致的签名输入。
func TestBuildManifestCanonicalEscaping(t *testing.T) {
	m := &Manifest{
		Version: `a"b\c`,
		Full: Asset{
			URL:    "https://xdownload.cn/f<1>&2>3.exe\u2028",
			SHA256: "e" + "\n" + "f",
			Size:   0,
		},
	}
	got := BuildManifestCanonical(m)
	// want 显式拼接：U+2028 由 Go 编译期转义生成；jsonEscapeStr 原样保留它（区别于 encoding/json）
	want := `{"version":"a\"b\\c","url":"https://xdownload.cn/f<1>&2>3.exe` + "\u2028" + `","sha256":"e\nf","size":0}`
	if got != want {
		t.Fatalf("canonical escaping =\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(got, `\u003c`) || strings.Contains(got, `\u0026`) || strings.Contains(got, `\u003e`) {
		t.Fatalf("HTML escaping must not happen: %s", got)
	}
	if !strings.Contains(got, "\u2028") {
		t.Fatalf("U+2028 must stay literal (encoding/json would escape it): %s", got)
	}
	// 控制字符 U+0001 → 六字符小写十六进制转义（serde_json 语义）
	m2 := &Manifest{Version: "\x01", Full: Asset{Size: 7}}
	wantCtrl := `{"version":"\u0001","url":"","sha256":"","size":7}`
	if g := BuildManifestCanonical(m2); g != wantCtrl {
		t.Fatalf("control char escape = %s, want %s", g, wantCtrl)
	}
}

// 缺签名清单（旧版线上形态）：拒绝更新并提示手动下载，不再静默"无更新"。
func TestCheckNowMissingSigRefused(t *testing.T) {
	withTestKeys(t)
	m := sampleManifest("1.1.9", nil) // 不注入 Sig
	b, _ := json.Marshal(m)
	srv := serveManifest(t, string(b))
	mg := NewManager("1.1.8", srv.URL, "stable", t.TempDir())
	mf, has, err := mg.CheckNow()
	if err == nil {
		t.Fatal("missing sig must be refused with error, got nil")
	}
	if has || mf != nil {
		t.Fatalf("has=%v mf=%v, want refused", has, mf)
	}
	if !strings.Contains(err.Error(), "手动下载") || !strings.Contains(err.Error(), "缺少") {
		t.Fatalf("refusal message must mention missing sig + manual download: %v", err)
	}
	// 10 分钟缓存窗内二次检查：拒绝状态保持（不因缓存误放行）
	_, has2, err2 := mg.CheckNow()
	if has2 || err2 != nil {
		t.Fatalf("cached refusal: has=%v err=%v", has2, err2)
	}
}

// 坏签名清单（对已签内容做任一字节篡改）：验签拒绝。
func TestCheckNowBadSigRefused(t *testing.T) {
	priv := withTestKeys(t)
	body := signedManifest(t, priv, sampleManifest("1.1.9", nil))
	// 篡改 url（签名覆盖的字段）：签名不再匹配
	tampered := strings.Replace(body, "http://example.com/xdownload-1.1.9.exe", "http://evil.example/payload.exe", 1)
	if tampered == body {
		t.Fatal("tamper replace did not apply")
	}
	srv := serveManifest(t, tampered)
	m := NewManager("1.1.8", srv.URL, "stable", t.TempDir())
	_, has, err := m.CheckNow()
	if err == nil || has {
		t.Fatalf("tampered manifest must be refused: has=%v err=%v", has, err)
	}
	if !strings.Contains(err.Error(), "篡改") {
		t.Fatalf("refusal must mention tampering: %v", err)
	}
}

// 篡改版本字段（把 1.1.9 改成 1.1.8，签名不变）：必须显式验签拒绝，
// 绝不能落入"同版本无更新"静默路径（验签先于版本比较）。
func TestCheckNowTamperedVersionStillRefused(t *testing.T) {
	priv := withTestKeys(t)
	body := signedManifest(t, priv, sampleManifest("1.1.9", nil))
	tampered := strings.Replace(body, `"version":"1.1.9"`, `"version":"1.1.8"`, 1)
	if tampered == body {
		t.Fatal("tamper replace did not apply")
	}
	srv := serveManifest(t, tampered)
	m := NewManager("1.1.8", srv.URL, "stable", t.TempDir())
	_, has, err := m.CheckNow()
	if err == nil {
		t.Fatal("tampered version must be refused with signature error, not silently no-update")
	}
	if has {
		t.Fatal("tampered version must not be available")
	}
}

// 签名格式非法（非 hex / 长度不对）：拒绝。
func TestCheckNowMalformedSigRefused(t *testing.T) {
	withTestKeys(t)
	m := sampleManifest("1.1.9", nil)
	m.Sig = "zzzz-not-hex"
	b, _ := json.Marshal(m)
	srv := serveManifest(t, string(b))
	mg := NewManager("1.1.8", srv.URL, "stable", t.TempDir())
	if _, _, err := mg.CheckNow(); err == nil {
		t.Fatal("malformed sig must be refused")
	}
	m2 := sampleManifest("1.1.9", nil)
	m2.Sig = hex.EncodeToString(make([]byte, 8)) // 长度不足 64 字节
	b2, _ := json.Marshal(m2)
	srv2 := serveManifest(t, string(b2))
	mg2 := NewManager("1.1.8", srv2.URL, "stable", t.TempDir())
	if _, _, err := mg2.CheckNow(); err == nil {
		t.Fatal("short sig must be refused")
	}
}

// 客户端公钥被置空（异常构建）：fail-closed 拒绝一切清单。
func TestVerifyManifestSignatureEmptyPubKeyRejected(t *testing.T) {
	withTestKeys(t)
	old := ManifestPubKeyHex
	ManifestPubKeyHex = ""
	defer func() { ManifestPubKeyHex = old }()
	m := sampleManifest("1.1.9", nil)
	m.Sig = "abcd"
	if err := VerifyManifestSignature(&m); err == nil {
		t.Fatal("empty pubkey must fail closed")
	}
}

// 开发豁免（XDOWNLOAD_ALLOW_UNSIGNED_UPDATE=1）：无签名清单放行（与升级包签名同一开关）。
func TestCheckNowDevExemptionAllowsUnsigned(t *testing.T) {
	withTestKeys(t) // 注入合法公钥，隔离"公钥为空"的拒绝路径
	t.Setenv(allowUnsignedEnv, "1")
	m := sampleManifest("1.1.9", nil)
	b, _ := json.Marshal(m)
	srv := serveManifest(t, string(b))
	mg := NewManager("1.1.8", srv.URL, "stable", t.TempDir())
	mf, has, err := mg.CheckNow()
	if err != nil || !has || mf == nil {
		t.Fatalf("dev exemption should allow unsigned manifest: has=%v err=%v", has, err)
	}
}

// 有效签名清单：验签通过（端到端：同规则签名 → 客户端重建规范串验签）。
func TestCheckNowGoodSigAccepted(t *testing.T) {
	priv := withTestKeys(t)
	body := signedManifest(t, priv, sampleManifest("2.0.0", json.RawMessage(`"https://xdownload.cn/release/2.0.0"`)))
	srv := serveManifest(t, body)
	m := NewManager("1.3.1", srv.URL, "stable", t.TempDir())
	mf, has, err := m.CheckNow()
	if err != nil || !has || mf == nil {
		t.Fatalf("good signature must be accepted: has=%v err=%v", has, err)
	}
	if mf.Version != "2.0.0" {
		t.Fatalf("version = %q", mf.Version)
	}
}

// Asset 双签名字段取值：signature（regen-ota v2+ 实际字段名）优先，sign（旧）回落。
func TestAssetSigHexPrecedence(t *testing.T) {
	a := Asset{Sign: "aa", Signature: "bb"}
	if a.SigHex() != "bb" {
		t.Fatalf("signature must take precedence, got %q", a.SigHex())
	}
	b := Asset{Sign: "aa"}
	if b.SigHex() != "aa" {
		t.Fatalf("legacy sign fallback broken, got %q", b.SigHex())
	}
	// JSON 解码层：网关清单（signature 字段）必须能取到文件签名
	var got Asset
	if err := json.Unmarshal([]byte(`{"url":"u","sha256":"s","size":1,"signature":"cc"}`), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.SigHex() != "cc" {
		t.Fatalf("gateway signature field not decoded: %q", got.SigHex())
	}
}
