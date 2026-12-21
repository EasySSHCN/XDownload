package scheduler

// scheduler_checksum_skip_test.go —— W-13 v2 S2b：checksum skipped 自动判定
// 接线语义（Q2）。生命周期钩子已在 runBTTask（多文件 BT）与 HLS live 分支
// （scheduler_hls.go）调用 MarkTaskChecksumSkipped；本文件固化钩子的判定门
// （仅直播 HLS / 多文件 BT、reason 必填、skipped 永不携带 actual）。

import (
	"strings"
	"testing"
)

func TestChecksumSkippedGateMultiFileBT(t *testing.T) {
	tk := &Task{
		ChecksumAlgo:     "sha256",
		ChecksumExpected: strings.Repeat("ab", 32),
		URIs:             []string{"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"},
	}
	if err := MarkTaskChecksumSkipped(tk, false, 3, "multi-file BT target has no single output artifact"); err != nil {
		t.Fatalf("multi-file BT skip must be allowed: %v", err)
	}
	if tk.ChecksumStatus != ChecksumSkipped || tk.ChecksumReason == "" {
		t.Fatalf("skipped state wrong: %+v", tk)
	}
	if tk.ChecksumActual != "" {
		t.Fatalf("skipped must not carry an actual digest")
	}
}

func TestChecksumSkippedGateLiveHLS(t *testing.T) {
	tk := &Task{ChecksumAlgo: "md5", ChecksumExpected: strings.Repeat("01", 16)}
	if err := MarkTaskChecksumSkipped(tk, true, 0, "live HLS has no finite output artifact"); err != nil {
		t.Fatalf("live HLS skip must be allowed: %v", err)
	}
	if tk.ChecksumStatus != ChecksumSkipped || tk.ChecksumReason == "" {
		t.Fatalf("skipped state wrong: %+v", tk)
	}
}

func TestChecksumSkippedGateRejections(t *testing.T) {
	// 单文件 BT / 普通 HTTP：不允许 skipped（须实算 verified/mismatch）。
	single := &Task{ChecksumAlgo: "md5", ChecksumExpected: strings.Repeat("01", 16),
		URIs: []string{"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"}}
	if err := MarkTaskChecksumSkipped(single, false, 1, "x"); err == nil {
		t.Fatal("single-file BT skip must be rejected")
	}
	httpTask := &Task{ChecksumAlgo: "md5", ChecksumExpected: strings.Repeat("01", 16),
		URIs: []string{"http://example.invalid/f.bin"}}
	if err := MarkTaskChecksumSkipped(httpTask, false, 9, "x"); err != ErrChecksumSkipNotAllowed {
		t.Fatalf("http skip want ErrChecksumSkipNotAllowed, got %v", err)
	}
	// reason 必填。
	live := &Task{ChecksumAlgo: "md5", ChecksumExpected: strings.Repeat("01", 16)}
	if err := MarkTaskChecksumSkipped(live, true, 0, "   "); err == nil {
		t.Fatal("empty reason must be rejected")
	}
	// 无期望校验的任务直接放行（no-op）。
	clean := &Task{}
	if err := MarkTaskChecksumSkipped(clean, true, 0, "any"); err != nil || clean.ChecksumStatus != "" {
		t.Fatalf("no-expectation task must no-op: %v status=%q", err, clean.ChecksumStatus)
	}
}
