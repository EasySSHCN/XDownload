package hls

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 引擎级复现：直打内测靶场真实 fixture（node 加密，整块 PKCS7 填充 16×0x10）。
// 与 decryptCBC 直调测试（strip_repro_test.go）形成对照——若引擎路径产物含填充，
// 则问题在引擎数据流而非 stripPKCS7 本身。靶场 127.0.0.1:18990 未起时跳过。
func TestEngineLiveFixtureStripsFullBlockPad(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "live.ts")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	err := Download(ctx, "http://127.0.0.1:18990/enc.m3u8", dst, Options{})
	if err != nil {
		t.Skipf("靶场未就绪: %v", err)
	}
	fi, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("产物长度=%d（期望 4194304=8×524288；4194432=含每分片填充）", fi.Size())
	if fi.Size() != 4194304 {
		t.Fatalf("引擎产物 %d 字节，整块 PKCS7 填充未剥", fi.Size())
	}
}
