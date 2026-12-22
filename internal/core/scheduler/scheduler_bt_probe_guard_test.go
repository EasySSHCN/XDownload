package scheduler

// scheduler_bt_probe_guard_test.go —— BT-PROBE-FIX-20261222 调度层防御回归：
// 无 BT 管理器时 magnet 任务 Start 不得进入 HTTP 探查分支
// （真机 bt-e2e-r2-20261222：probe failed on all 1 uri(s): unsupported
// protocol scheme "magnet"）。S0 裁定（探查仅 http/hls/ftp，BT magnet-only）：
// 此形态直接给出明确错误终态，不触网。

import (
	"strings"
	"testing"
	"time"
)

func TestMagnetTaskWithoutBTManagerNeverHTTPProbes(t *testing.T) {
	s, err := New(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	if s.BT != nil {
		t.Fatal("New() must not inject a BT manager (desktop main.go does that)")
	}

	tk, err := s.AddURI([]string{testMagnet}, "", "")
	if err != nil {
		t.Fatalf("AddURI(magnet) err = %v", err)
	}
	if err := s.Start(tk.ID); err != nil {
		t.Fatalf("Start(magnet) err = %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got := s.Get(tk.ID)
		if got == nil {
			t.Fatal("task disappeared")
		}
		if got.State == StateError {
			if !strings.Contains(got.ErrMsg, "BT subsystem unavailable") {
				t.Fatalf("ErrMsg = %q, want explicit BT-subsystem-unavailable message", got.ErrMsg)
			}
			if strings.Contains(got.ErrMsg, "probe failed") ||
				strings.Contains(got.ErrMsg, "unsupported protocol scheme") {
				t.Fatalf("ErrMsg must never carry a fake HTTP probe failure: %q", got.ErrMsg)
			}
			return
		}
		// 注：beginRunLocked 统一置 StateProbing（含 BT 分支），此状态本身
		// 不是 HTTP 探查证据；证据只看最终 ErrMsg 文案。
		if got.State == StateRunning {
			t.Fatalf("magnet task entered HTTP download run — guard not effective")
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task state = %s, want explicit BT-subsystem error within window", s.Get(tk.ID).State)
}
