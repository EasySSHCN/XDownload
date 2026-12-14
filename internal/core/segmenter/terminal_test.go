package segmenter

import (
	"errors"
	"io/fs"
	"testing"
)

// P0-CLASSIFY-20261203：终局错误哨兵判定测试。
// 判据必须走结构化 errors.Is，绝不依赖错误文案。
func TestTerminalSentinel(t *testing.T) {
	inner := fs.ErrNotExist // 模拟任意底层 I/O 错误
	wrapped := TerminalErr("写盘", 12345, inner)

	if !IsTerminal(wrapped) {
		t.Fatalf("TerminalErr must satisfy IsTerminal, got false")
	}
	if !errors.Is(wrapped, ErrTerminal) {
		t.Fatalf("errors.Is(wrapped, ErrTerminal) = false, want true")
	}
	if !errors.Is(wrapped, inner) {
		t.Fatalf("wrapped must unwrap to inner error (cause preserved)")
	}
	// 文案必须携带操作上下文与底层原因（给用户的错误面板看）
	want := "写盘失败 offset=12345: "
	if got := wrapped.Error(); len(got) < len(want) || got[:len(want)] != want {
		t.Fatalf("Error() = %q, want prefix %q", got, want)
	}

	// 网络类错误绝不误判为终局
	if IsTerminal(errors.New("connection reset by peer")) {
		t.Fatalf("plain network error must NOT be terminal")
	}
	if IsTerminal(nil) {
		t.Fatalf("nil must not be terminal")
	}
	if TerminalErr("写盘", 0, nil) != nil {
		t.Fatalf("TerminalErr with nil inner must return nil")
	}
}
