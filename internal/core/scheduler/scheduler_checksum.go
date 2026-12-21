package scheduler

// scheduler_checksum.go —— W-13 期望成品校验（ChecksumSpec，契约 v1 冻结字段）。
//
// 任务创建时可带期望校验值（algo ∈ md5/sha1/sha256/sha512，expected 为 hex）。
// 在 HTTP 与 HLS 生命周期把成品文件判为终态 done 之前，这里对成品实算摘要并
// 与期望比对：
//   - 一致   → 继续既有 done 路径（进度/通知/异步指纹校验均不变）；
//   - 不一致 → 任务置 error，ErrMsg 含 algo/expected/actual，通知走失败终态；
//   - 未设置 → 立即返回 nil，既有行为零差异。
// 期望值随 TaskRow 落盘（checksum_algo/checksum_expected），重启/续传后仍生效。
// v2 追加状态/实算值/原因（pending/verifying/verified/mismatch/skipped）并随
// tasks.json 增量键落盘；skipped 仅限直播 HLS 与多文件 BT 目标且必须带 reason。

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrChecksumSkipNotAllowed marks attempts to mark a task checksum skipped for
// a task that is not one of the two allowed v2 cases.
var ErrChecksumSkipNotAllowed = errors.New("checksum skipped is only allowed for live HLS or multi-file BT targets")

// Checksum status values (contract v2 ChecksumStatusKind).
const (
	ChecksumPending   = "pending"
	ChecksumVerifying = "verifying"
	ChecksumVerified  = "verified"
	ChecksumMismatch  = "mismatch"
	ChecksumSkipped   = "skipped"
)

// VerifyTaskChecksum checks dst against t.ChecksumAlgo/t.ChecksumExpected.
// A task without an expected checksum always passes. On mismatch the returned
// error names the algorithm, the expected digest and the actual digest so the
// failure is diagnosable from TaskSummary.error.detail. The v2 status/actual
// fields are updated in place for the summary/event surface.
func VerifyTaskChecksum(t *Task, dst string) error {
	algo := strings.ToLower(strings.TrimSpace(t.ChecksumAlgo))
	want := strings.ToLower(strings.TrimSpace(t.ChecksumExpected))
	if algo == "" || want == "" {
		return nil
	}
	t.ChecksumStatus = ChecksumVerifying
	var h hash.Hash
	switch algo {
	case "md5":
		h = md5.New()
	case "sha1":
		h = sha1.New()
	case "sha256":
		h = sha256.New()
	case "sha512":
		h = sha512.New()
	default:
		return fmt.Errorf("checksum unsupported algo %q", t.ChecksumAlgo)
	}
	f, err := os.Open(dst)
	if err != nil {
		return fmt.Errorf("checksum read %s: %v", filepath.Base(dst), err)
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("checksum read %s: %v", filepath.Base(dst), err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	t.ChecksumActual = got
	if got != want {
		t.ChecksumStatus = ChecksumMismatch
		t.ChecksumReason = ""
		return fmt.Errorf("checksum mismatch (%s): expected %s got %s", algo, want, got)
	}
	t.ChecksumStatus = ChecksumVerified
	t.ChecksumReason = ""
	return nil
}

// MarkTaskChecksumSkipped records an explicit non-verified skip. The only
// allowed cases are a live HLS task with no finite output, or a multi-file BT
// target with no single output artifact; a non-empty reason is mandatory.
func MarkTaskChecksumSkipped(t *Task, liveHLS bool, btFileCount int, reason string) error {
	if t == nil {
		return fmt.Errorf("checksum skip: nil task")
	}
	if t.ChecksumAlgo == "" || t.ChecksumExpected == "" {
		return nil
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return fmt.Errorf("checksum skip: reason required")
	}
	if !liveHLS && !(isBTTask(t) && btFileCount > 1) {
		return ErrChecksumSkipNotAllowed
	}
	t.ChecksumStatus = ChecksumSkipped
	t.ChecksumActual = ""
	t.ChecksumReason = reason
	return nil
}
