package enginefacade

import (
	"os"
	"path/filepath"
	"testing"
)

// S2b2 遗留项（s2b2-retry-publish-20261222.md）：task.action retrigger_publish
// 三分支（成功 / 发布再失败 / 非法状态）+ task.get publishRetryable 资格面。

func addPausedMagnetHostTask(t *testing.T, e *Engine, fh *fakeHost) (string, *hostTaskState) {
	t.Helper()
	e.SetHostOps(fh)
	mustStart(t, e)
	add, ferr := callV2Result[TaskAddResult](t, e, "task.add", map[string]any{
		"urls": []map[string]any{{
			"url":  "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567",
			"kind": "magnet",
		}},
		"options": map[string]any{
			"targetRef":   "mediastore:downloads",
			"relDir":      "btdir",
			"startPaused": true,
		},
	})
	if ferr != nil || len(add.Tasks) != 1 {
		t.Fatalf("task.add bt host: %+v %v", add, ferr)
	}
	id := add.Tasks[0].ID
	e.mu.Lock()
	ht := e.hostTasks[id]
	e.mu.Unlock()
	if ht == nil || !ht.dirPublish {
		t.Fatalf("dirPublish host task missing for %s", id)
	}
	return id, ht
}

// markFailedPublish 把 dirPublish 任务摆进「发布失败收口」终态（S2b2 语义）。
func markFailedPublish(t *testing.T, ht *hostTaskState) {
	t.Helper()
	ht.phase = hostPhaseDone
	ht.closeErr = NewError(ErrStorageCommit, "host publish: open_write: denied by MediaStore")
}

func TestRetriggerPublishSuccess(t *testing.T) {
	e, _ := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
	staging := stageDirWithFiles(t, map[string]string{"t/a.bin": "alpha"})
	id, ht := addPausedMagnetHostTask(t, e, fh)
	ht.stagingPath = staging
	markFailedPublish(t, ht)

	// 资格面：task.get publishRetryable=true。
	detail, gerr := callV2Result[TaskDetail](t, e, "task.get", map[string]any{"id": id})
	if gerr != nil || detail.PublishRetryable == nil || !*detail.PublishRetryable {
		t.Fatalf("task.get publishRetryable: %+v %v", detail.PublishRetryable, gerr)
	}

	res, ferr := callV2Result[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{id}, "action": "retrigger_publish"})
	if ferr != nil || len(res.Results) != 1 || !res.Results[0].OK {
		t.Fatalf("retrigger_publish: %+v %v", res, ferr)
	}
	e.hostWG.Wait()

	if _, files, ok := e.HostTaskPublishedFiles(id); !ok || len(files) != 1 ||
		files[0] != "btdir/download.bt/t/a.bin" {
		t.Fatalf("published files: ok=%v files=%v", ok, files)
	}
	if _, _, committed, _, closeErr, _ := e.HostTaskInfo(id); !committed || closeErr != nil {
		t.Fatalf("after retrigger: committed=%v closeErr=%v", committed, closeErr)
	}
	// 发布成功后资格面回落（publishRetryable 缺席）。
	detail2, gerr := callV2Result[TaskDetail](t, e, "task.get", map[string]any{"id": id})
	if gerr != nil || detail2.PublishRetryable != nil {
		t.Fatalf("post-retry publishRetryable: %+v %v", detail2.PublishRetryable, gerr)
	}
}

func TestRetriggerPublishFailureAgainKeepsStaging(t *testing.T) {
	e, _ := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
	staging := stageDirWithFiles(t, map[string]string{
		"t/a.bin": "alpha",
		"t/b.bin": "bravo",
	})
	id, ht := addPausedMagnetHostTask(t, e, fh)
	ht.stagingPath = staging
	markFailedPublish(t, ht)
	// 宿主仍拒绝 → 二次发布失败：E_STORAGE_COMMIT 收口、staging 保留、资格面保持。
	fh.openErr["*"] = NewError(ErrStoragePermission, "denied by MediaStore")

	res, ferr := callV2Result[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{id}, "action": "retrigger_publish"})
	if ferr != nil || len(res.Results) != 1 || !res.Results[0].OK {
		t.Fatalf("retrigger_publish accepted: %+v %v", res, ferr)
	}
	e.hostWG.Wait()

	if _, _, committed, _, closeErr, _ := e.HostTaskInfo(id); committed || closeErr == nil ||
		closeErr.Code != ErrStorageCommit {
		t.Fatalf("second publish failure: committed=%v closeErr=%+v", committed, closeErr)
	}
	for rel, want := range map[string]string{"t/a.bin": "alpha", "t/b.bin": "bravo"} {
		b, rerr := os.ReadFile(filepath.Join(staging, filepath.FromSlash(rel)))
		if rerr != nil || string(b) != want {
			t.Fatalf("staging kept: %s -> %q %v", rel, b, rerr)
		}
	}
	detail, gerr := callV2Result[TaskDetail](t, e, "task.get", map[string]any{"id": id})
	if gerr != nil || detail.PublishRetryable == nil || !*detail.PublishRetryable {
		t.Fatalf("still retryable after failed retrigger: %+v %v", detail.PublishRetryable, gerr)
	}
}

func TestRetriggerPublishInvalidStates(t *testing.T) {
	e, _ := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
	id, ht := addPausedMagnetHostTask(t, e, fh)

	action := func(ids string) *Error {
		res, ferr := callV2Result[TaskActionResult](t, e, "task.action", map[string]any{
			"ids": []string{ids}, "action": "retrigger_publish"})
		if ferr != nil {
			return ferr
		}
		if len(res.Results) != 1 {
			t.Fatalf("one item expected: %+v", res)
		}
		return res.Results[0].Error
	}

	// ① 非目录发布（未知 id → E_NOT_FOUND）。
	if err := action("no-such-task"); err == nil || err.Code != ErrNotFound {
		t.Fatalf("unknown id: %+v", err)
	}
	// ② dirPublish 但未处于发布失败终态 → E_STATE。
	ht.phase = hostPhaseDone
	ht.closeErr = nil
	if err := action(id); err == nil || err.Code != ErrState {
		t.Fatalf("not failed publish: %+v", err)
	}
	// ③ 失败终态但 staging 目录缺失 → E_NOT_FOUND。
	markFailedPublish(t, ht)
	ht.stagingPath = filepath.Join(t.TempDir(), "gone")
	if err := action(id); err == nil || err.Code != ErrNotFound {
		t.Fatalf("staging missing: %+v", err)
	}
	// ④ 发布进行中（publishing）→ E_STATE。
	ht.stagingPath = stageDirWithFiles(t, map[string]string{"t/a.bin": "alpha"})
	ht.phase = hostPhasePublishing
	if err := action(id); err == nil || err.Code != ErrState {
		t.Fatalf("publishing phase: %+v", err)
	}
	// ⑤ v1 envelope：v2-only action 拒绝（E_INVALID，v1 零差异）。
	if _, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{id}, "action": "retrigger_publish"}); ferr == nil || ferr.Code != ErrInvalid {
		t.Fatalf("v1 must reject retrigger_publish: %+v", ferr)
	}
}
