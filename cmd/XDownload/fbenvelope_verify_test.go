package main

// 临时验证测试（R-FBK-SYSINFO-20261203）：验证反馈信封携带 systemInfo。
// 解密流程与 admin-migrate/api/feedback/common.php fb_decrypt_envelope 一致：
// enc/mac = HMAC-SHA256(masterRaw, "enc"/"mac")；明文 = GCM.Open(nonce, ct||tag)。
// 验证完成后可删除本文件。

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func decryptEnvelope(t *testing.T, envStr string) map[string]any {
	t.Helper()
	var env struct {
		Nonce string `json:"nonce"`
		Ct    string `json:"ct"`
		Tag   string `json:"tag"`
	}
	if err := json.Unmarshal([]byte(envStr), &env); err != nil {
		t.Fatalf("信封 JSON 解析失败: %v", err)
	}
	masterRaw, err := base64.StdEncoding.DecodeString(fbMasterB64)
	if err != nil || len(masterRaw) != 32 {
		t.Fatalf("master key 无效: %v", err)
	}
	encKey, _ := fbDerive(masterRaw)
	nonce, _ := base64.StdEncoding.DecodeString(env.Nonce)
	ct, _ := base64.StdEncoding.DecodeString(env.Ct)
	tag, _ := base64.StdEncoding.DecodeString(env.Tag)
	block, _ := aes.NewCipher(encKey)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, append(ct, tag...), nil)
	if err != nil {
		t.Fatalf("GCM 解密失败: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(plain, &out); err != nil {
		t.Fatalf("明文 JSON 解析失败: %v", err)
	}
	return out
}

func TestFeedbackEnvelopeCarriesSystemInfo(t *testing.T) {
	// 与 main.go SendFeedback 构造完全一致的 plain
	plain := map[string]any{
		"type":       "功能建议",
		"contact":    "",
		"content":    "【v1.3.1 systemInfo 上报验证】",
		"appVersion": version,
		"systemInfo": sysInfoFields(version),
	}
	envStr, err := fbSeal(plain)
	if err != nil {
		t.Fatalf("fbSeal 失败: %v", err)
	}
	dec := decryptEnvelope(t, envStr)

	// 服务端 submit.php 视角：is_array($data['systemInfo']) 必须成立
	si, ok := dec["systemInfo"].(map[string]any)
	if !ok {
		t.Fatalf("信封明文缺少 systemInfo 对象，服务端将存空数组: %v", dec)
	}
	if len(si) == 0 {
		t.Fatal("systemInfo 为空对象")
	}
	if len(si) > 24 {
		t.Fatalf("systemInfo 项数 %d 超出服务端 24 项上限", len(si))
	}
	for _, must := range []string{"软件版本", "操作系统", "系统架构", "系统语言代码", "客户端类型"} {
		v, ok := si[must].(string)
		if !ok || v == "" {
			t.Errorf("基础字段 %q 缺失或为空", must)
		}
	}
	// RV-20261213：F8 把默认版本从硬编码 "v1.3.1" 改为 buildinfo/dev，本断言不应再写死
	// 某个版本号（否则 `go test` 不带 -ldflags 就必然红）。改为与包级 version 同源比较：
	// 信封侧是 strings.TrimPrefix(version, "v")（sysinfo.go:84）。
	wantVer := strings.TrimPrefix(version, "v")
	if got := si["软件版本"]; got != wantVer {
		t.Errorf("软件版本 = %v, 期望 %v（来自包级 version=%q）", got, wantVer, version)
	}
	t.Logf("systemInfo (%d 项):", len(si))
	for k, v := range si {
		t.Logf("  %s = %v", k, v)
	}
}
