package update

// R-20261208-001（LB 2026-12-08 批复双验过渡）包签名多公钥验签回归：
// 旧包签名私钥随历史 src tar 公开泄漏（16/20 包），换钥过渡窗口内客户端需同时
// 接受旧钥/新钥签名包、拒绝第三方伪签包（fail-closed）。本文件三分支核心场景：
//   - 旧签包 PASS（PubKeysHex 双钥注入）
//   - 新签包 PASS（PubKeysHex 双钥注入）
//   - 伪签包（第三方自生成 key 签名）拒绝
// 以及兼容分支：PubKeysHex 为空回退 PubKeyHex 单验（存量构建零破坏）、
// 非法公钥跳过不 panic、全无效拒绝、无钥 fail-closed。
// 纪律：全部密钥对测试内现场生成，不读不写真实 key 文件（secrets/keys、scripts/keys）。

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// genTestKeyPair 现场生成测试 ed25519 密钥对。
func genTestKeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	return pub, priv
}

// withVerifyKeys 注入包级验签公钥全局变量（用后还原），并强制清空开发豁免
// 环境变量，保证走严格验签路径（与清单验签测试同一口径）。
func withVerifyKeys(t *testing.T, pubKeysHex, pubKeyHex string) {
	t.Helper()
	t.Setenv(allowUnsignedEnv, "")
	oldMulti, oldSingle := PubKeysHex, PubKeyHex
	PubKeysHex, PubKeyHex = pubKeysHex, pubKeyHex
	t.Cleanup(func() { PubKeysHex, PubKeyHex = oldMulti, oldSingle })
}

// writeTestArtifact 写入临时待验文件；签名对象 = SHA-256 摘要的 hex 串
// （Verify 内部对 hex.EncodeToString(sha256) 验签，须与发布侧 xd-tools sign 对齐）。
func writeTestArtifact(t *testing.T, priv ed25519.PrivateKey, content []byte) (path, shaHex, sigHex string) {
	t.Helper()
	sum := sha256.Sum256(content)
	shaHex = hex.EncodeToString(sum[:])
	sigHex = hex.EncodeToString(ed25519.Sign(priv, []byte(shaHex)))
	path = filepath.Join(t.TempDir(), "xdownload-update-test.exe")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write artifact: %v", err)
	}
	return path, shaHex, sigHex
}

// ---- 核心三分支 ----

// 旧钥签名包：双公钥注入下必须 PASS（过渡窗口里存量已签名包仍可升级）。
func TestVerifyMultiKeyOldSignatureAccepted(t *testing.T) {
	oldPub, oldPriv := genTestKeyPair(t)
	newPub, _ := genTestKeyPair(t)
	withVerifyKeys(t, hex.EncodeToString(oldPub)+";"+hex.EncodeToString(newPub), "")
	path, sha, sig := writeTestArtifact(t, oldPriv, []byte("payload signed with OLD key"))
	if err := Verify(path, sha, sig); err != nil {
		t.Fatalf("old-key signature must pass under dual-key injection: %v", err)
	}
}

// 新钥签名包：双公钥注入下必须 PASS（换钥后新发布链即时生效）。
func TestVerifyMultiKeyNewSignatureAccepted(t *testing.T) {
	oldPub, _ := genTestKeyPair(t)
	newPub, newPriv := genTestKeyPair(t)
	withVerifyKeys(t, hex.EncodeToString(oldPub)+";"+hex.EncodeToString(newPub), "")
	path, sha, sig := writeTestArtifact(t, newPriv, []byte("payload signed with NEW key"))
	if err := Verify(path, sha, sig); err != nil {
		t.Fatalf("new-key signature must pass under dual-key injection: %v", err)
	}
}

// 伪签包（第三方自生成 key 签名）：双钥注入下必须 fail-closed 拒绝。
func TestVerifyMultiKeyForgedSignatureRejected(t *testing.T) {
	oldPub, _ := genTestKeyPair(t)
	newPub, _ := genTestKeyPair(t)
	_, evilPriv := genTestKeyPair(t)
	withVerifyKeys(t, hex.EncodeToString(oldPub)+";"+hex.EncodeToString(newPub), "")
	path, sha, sig := writeTestArtifact(t, evilPriv, []byte("payload forged by third party"))
	if err := Verify(path, sha, sig); err == nil {
		t.Fatal("third-party signature must be rejected (fail-closed)")
	}
}

// ---- 兼容与边界分支 ----

// PubKeysHex 为空：回退 PubKeyHex 单钥逻辑（存量构建零破坏）——
// 单钥匹配的签名 PASS，非匹配签名拒绝。
func TestVerifyFallbackToSingleKeyWhenListEmpty(t *testing.T) {
	pub, priv := genTestKeyPair(t)
	_, otherPriv := genTestKeyPair(t)
	withVerifyKeys(t, "", hex.EncodeToString(pub))
	path, sha, sig := writeTestArtifact(t, priv, []byte("single-key path still works"))
	if err := Verify(path, sha, sig); err != nil {
		t.Fatalf("fallback to PubKeyHex single verify must pass matched signature: %v", err)
	}
	path2, sha2, sig2 := writeTestArtifact(t, otherPriv, []byte("wrong signer on single-key path"))
	if err := Verify(path2, sha2, sig2); err == nil {
		t.Fatal("single-key path must reject non-matching signature")
	}
}

// 非法公钥（非 hex / 长度≠32B）混入列表：跳过该钥不 panic，好钥验签仍通过。
func TestVerifyMultiKeyInvalidKeysSkipped(t *testing.T) {
	goodPub, goodPriv := genTestKeyPair(t)
	badNotHex := "zz-not-hex-at-all"
	shortHex := hex.EncodeToString(goodPub)[:30] // 解码后仅 15 字节
	list := strings.Join([]string{"", badNotHex, shortHex, hex.EncodeToString(goodPub), ""}, ";")
	withVerifyKeys(t, list, "")
	path, sha, sig := writeTestArtifact(t, goodPriv, []byte("good key among invalid entries"))
	if err := Verify(path, sha, sig); err != nil {
		t.Fatalf("invalid keys must be skipped without panic, good key still verifies: %v", err)
	}
}

// 列表全部无效（含解码失败与长度非法）：拒绝，且不回退 PubKeyHex 单钥
// （列表非空语义优先，防止静默降级掩盖注入错误）。
func TestVerifyMultiKeyAllInvalidRejected(t *testing.T) {
	pub, priv := genTestKeyPair(t)
	badList := "zz-not-hex;" + hex.EncodeToString(make([]byte, 16)) // 非 hex + 长度 16B
	withVerifyKeys(t, badList, hex.EncodeToString(pub))
	path, sha, sig := writeTestArtifact(t, priv, []byte("valid sig but no valid key in list"))
	if err := Verify(path, sha, sig); err == nil {
		t.Fatal("all-invalid key list must be rejected even when PubKeyHex is set")
	}
}

// 双钥注入但两把钥都不匹配签名：拒绝（任一通过才 PASS，不是无条件放行）。
func TestVerifyMultiKeyBothMismatchRejected(t *testing.T) {
	aPub, _ := genTestKeyPair(t)
	bPub, _ := genTestKeyPair(t)
	withVerifyKeys(t, hex.EncodeToString(aPub)+";"+hex.EncodeToString(bPub), "")
	_, otherPriv := genTestKeyPair(t)
	path, sha, sig := writeTestArtifact(t, otherPriv, []byte("signed by nobody-known"))
	if err := Verify(path, sha, sig); err == nil {
		t.Fatal("both-mismatch must be rejected under dual-key injection")
	}
}

// 无任何公钥注入（PubKeysHex/PubKeyHex 均空）且无开发豁免：fail-closed 拒绝。
func TestVerifyNoKeysFailClosed(t *testing.T) {
	withVerifyKeys(t, "", "")
	_, unsignedSigner := genTestKeyPair(t)
	path, sha, sig := writeTestArtifact(t, unsignedSigner, []byte("unsigned build"))
	if err := Verify(path, sha, sig); err == nil {
		t.Fatal("no-key build must fail closed")
	}
}

// 公钥已注入但包未携带签名：拒绝（P0-SEC-20261203 回归，多钥路径同样生效）。
func TestVerifyMissingSigRejectedUnderMultiKey(t *testing.T) {
	oldPub, _ := genTestKeyPair(t)
	newPub, _ := genTestKeyPair(t)
	withVerifyKeys(t, hex.EncodeToString(oldPub)+";"+hex.EncodeToString(newPub), "")
	_, anySigner := genTestKeyPair(t)
	path, sha, _ := writeTestArtifact(t, anySigner, []byte("unsigned artifact"))
	if err := Verify(path, sha, ""); err == nil {
		t.Fatal("missing signature must be rejected when keys are injected")
	}
}

// ---- splitPubKeysHex 拆分器回归 ----

func TestSplitPubKeysHex(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"   ", nil},
		{";;;", nil},
		{"a", []string{"a"}},
		{" a ; b ", []string{"a", "b"}},
		{"a;;b;", []string{"a", "b"}},
		{"\ta ;\n b ;", []string{"a", "b"}},
	}
	for _, c := range cases {
		got := splitPubKeysHex(c.in)
		if len(got) != len(c.want) {
			t.Fatalf("splitPubKeysHex(%q) = %v, want %v", c.in, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("splitPubKeysHex(%q)[%d] = %q, want %q", c.in, i, got[i], c.want[i])
			}
		}
	}
}
