package multiuri_test

// R-20261205-008（GD-04）multiuri 侧验收：
//   - InjectMirror：头插 + TrustSuggested + 去重 + scheme 合法性校验；
//   - 生产默认（未接线 accel.Apply 时）对非命中域零注入零 goroutine。

import (
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/core/accel"
	"github.com/xdownload/xdownload/internal/core/multiuri"
)

func TestInjectMirrorHeadTrustDedup(t *testing.T) {
	p := multiuri.NewPoolStatic([]string{"http://origin/file.bin"})
	if !p.InjectMirror("https://mirror.example/file.bin") {
		t.Fatal("合法镜像必须插入成功")
	}
	got := p.Pick()
	if len(got) != 2 || got[0] != "https://mirror.example/file.bin" {
		t.Fatalf("镜像必须插在列表头部，got %v", got)
	}
	if p.Trust("https://mirror.example/file.bin") != multiuri.TrustSuggested {
		t.Fatal("注入镜像必须为 suggested（不作一致性锚点）")
	}
	if p.Trust("http://origin/file.bin") != multiuri.TrustTrusted {
		t.Fatal("原 URL 必须保持 trusted")
	}
	// 去重：与现有源相同 → 跳过
	if p.InjectMirror("https://mirror.example/file.bin") {
		t.Fatal("重复镜像必须被去重跳过")
	}
	if p.InjectMirror("http://origin/file.bin") {
		t.Fatal("与原 URL 相同必须被去重跳过")
	}
	// scheme 合法性：仅 http/https
	for _, bad := range []string{"ftp://m/x", "file:///x", "", "://bad"} {
		if p.InjectMirror(bad) {
			t.Fatalf("非法 URI %q 必须被拒绝", bad)
		}
	}
	if len(p.Pick()) != 2 {
		t.Fatalf("非法注入后池不得变化，got %v", p.Pick())
	}
}

// 生产默认惰性回归：未接线 accel.Apply 时，非命中域任务零注入零 goroutine。
func TestNewPoolAccelInertByDefault(t *testing.T) {
	started0, injected0 := accel.ProbeStats()
	p := multiuri.NewPool([]string{"http://example.com/not-acceleratable.bin"})
	time.Sleep(150 * time.Millisecond)
	if len(p.Pick()) != 1 {
		t.Fatalf("默认惰性被破坏，池=%v", p.Pick())
	}
	if s, i := accel.ProbeStats(); s-started0 != 0 || i-injected0 != 0 {
		t.Fatalf("非命中域不得启动探测：startedΔ=%d injectedΔ=%d", s-started0, i-injected0)
	}
}
