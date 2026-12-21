package enginefacade

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// S2b2：host target 多文件 BT 发布 + 私有目录回退降级分支单测。
// 不需要真实 BT 会话：publishHostDir 只消费暂存目录与 fakeHost。

func stageDirWithFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func newDirPublishTask(e *Engine, fh *fakeHost, staging string) *hostTaskState {
	ht := &hostTaskState{
		ops:         fh,
		targetRef:   "mediastore:downloads",
		relPath:     "dl/sub/download.bt",
		stagingPath: staging,
		phase:       hostPhaseOpen,
		dirPublish:  true,
	}
	e.mu.Lock()
	e.hostTasks["bt-pub-1"] = ht
	e.mu.Unlock()
	return ht
}

func TestBTMultiFileHostPublishPerFile(t *testing.T) {
	e, _ := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
	staging := stageDirWithFiles(t, map[string]string{
		"big/b.bin": "bravo",
		"big/a.bin": "alpha",
	})
	ht := newDirPublishTask(e, fh, staging)

	e.publishHostDir(ht, true)

	opens := fh.openCalls()
	// 有序发布（相对路径字典序）：big/a.bin 先于 big/b.bin，容器目录 relPath 前缀。
	if len(opens) != 2 {
		t.Fatalf("open_write calls want 2, got %+v", opens)
	}
	if opens[0].relPath != "dl/sub/download.bt/big/a.bin" || opens[1].relPath != "dl/sub/download.bt/big/b.bin" {
		t.Fatalf("per-file relPath order wrong: %+v", opens)
	}
	if opens[0].sizeHint != 5 || opens[1].sizeHint != 5 {
		t.Fatalf("sizeHint want 5: %+v", opens)
	}
	closes := fh.closeCalls()
	if len(closes) != 2 {
		t.Fatalf("close_file calls want 2, got %+v", closes)
	}
	for _, c := range closes {
		if !c.commit || c.finalSize != 5 {
			t.Fatalf("close_file not committed with size 5: %+v", c)
		}
	}
	got, err := fh.hostedContent("dl/sub/download.bt/big/a.bin")
	if err != nil || string(got) != "alpha" {
		t.Fatalf("hosted a.bin: %q %v", got, err)
	}
	if _, files, ok := e.HostTaskPublishedFiles("bt-pub-1"); !ok || len(files) != 2 ||
		files[0] != "dl/sub/download.bt/big/a.bin" {
		t.Fatalf("published files: ok=%v files=%v", ok, files)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if ht.phase != hostPhaseDone || ht.closeErr != nil {
		t.Fatalf("task state: phase=%s closeErr=%v", ht.phase, ht.closeErr)
	}
}

func TestBTMultiFileHostPublishFailureKeepsStaging(t *testing.T) {
	e, _ := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
	// 降级分支：宿主 open_write 被拒（E_STORAGE_PERMISSION 语义）→ 停止发布、
	// 私有 staging 完整保留（私有目录回退），E_STORAGE_COMMIT 走 engine.warning。
	fh.openErr["*"] = NewError(ErrStoragePermission, "denied by MediaStore")
	staging := stageDirWithFiles(t, map[string]string{
		"t/a.bin": "alpha",
		"t/b.bin": "bravo",
	})
	ht := newDirPublishTask(e, fh, staging)

	e.publishHostDir(ht, true)

	opens := fh.openCalls()
	if len(opens) != 1 || opens[0].relPath != "dl/sub/download.bt/t/a.bin" {
		t.Fatalf("publish should stop at first open failure: %+v", opens)
	}
	e.mu.Lock()
	closeErr := ht.closeErr
	phase := ht.phase
	e.mu.Unlock()
	if phase != hostPhaseDone || closeErr == nil || closeErr.Code != ErrStorageCommit {
		t.Fatalf("degraded publish: phase=%s closeErr=%+v", phase, closeErr)
	}
	// 私有目录回退：暂存文件必须原样保留（不重下、可重试发布）。
	for rel, want := range map[string]string{"t/a.bin": "alpha", "t/b.bin": "bravo"} {
		b, rerr := os.ReadFile(filepath.Join(staging, filepath.FromSlash(rel)))
		if rerr != nil || string(b) != want {
			t.Fatalf("staging kept: %s -> %q %v", rel, b, rerr)
		}
	}
	if _, files, ok := e.HostTaskPublishedFiles("bt-pub-1"); !ok || len(files) != 0 {
		t.Fatalf("no files should be published: %v", files)
	}
}

func TestBTMultiFileHostPublishCopyFailureAbortsEntry(t *testing.T) {
	e, _ := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
	staging := stageDirWithFiles(t, map[string]string{
		"t/only.bin": "content",
	})
	ht := newDirPublishTask(e, fh, staging)
	// open 成功但 close_file(commit=true) 失败 → E_STORAGE_COMMIT。
	fh.closeErr = NewError(ErrStoragePermission, "commit denied")

	e.publishHostDir(ht, true)

	closes := fh.closeCalls()
	if len(closes) != 1 || !closes[0].commit {
		t.Fatalf("close_file calls: %+v", closes)
	}
	e.mu.Lock()
	closeErr := ht.closeErr
	e.mu.Unlock()
	if closeErr == nil || closeErr.Code != ErrStorageCommit {
		t.Fatalf("close failure must map E_STORAGE_COMMIT: %+v", closeErr)
	}
}

func TestBTMultiFileHostPublishFailedTaskPublishesNothing(t *testing.T) {
	e, _ := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
	staging := stageDirWithFiles(t, map[string]string{"t/a.bin": "alpha"})
	ht := newDirPublishTask(e, fh, staging)

	e.publishHostDir(ht, false) // 任务失败终态：不发布，只收口

	if opens := fh.openCalls(); len(opens) != 0 {
		t.Fatalf("failed task must not open host entries: %+v", opens)
	}
	if closes := fh.closeCalls(); len(closes) != 0 {
		t.Fatalf("failed task must not close host entries: %+v", closes)
	}
	e.mu.Lock()
	phase := ht.phase
	e.mu.Unlock()
	if phase != hostPhaseDone {
		t.Fatalf("phase=%s want done", phase)
	}
}

// task.add 路径：BT/magnet + 宿主目标不再在添加期开单 fd，注册 dirPublish 任务。
func TestBTMagnetHostAddSkipsOpenWriteRegistersDirPublish(t *testing.T) {
	e, _ := newTestEngine(t)
	fh := newFakeHost(t.TempDir())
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
	if opens := fh.openCalls(); len(opens) != 0 {
		t.Fatalf("bt host add must not open_write at add time: %+v", opens)
	}
	id := add.Tasks[0].ID
	e.mu.Lock()
	ht := e.hostTasks[id]
	var dirPublish, phaseOpen bool
	var relPath string
	if ht != nil {
		dirPublish, phaseOpen, relPath = ht.dirPublish, ht.phase == hostPhaseOpen, ht.relPath
	}
	e.mu.Unlock()
	if ht == nil || !dirPublish || !phaseOpen {
		t.Fatalf("host task must be registered as dirPublish/open: %+v", ht)
	}
	if !strings.HasPrefix(relPath, "btdir/") {
		t.Fatalf("relPath want btdir/<name>, got %q", relPath)
	}
	t.Logf("step: add done id=%s relPath=%s", id, relPath)
	// abort 语义：dirPublish 任务无 fd、无宿主回调，直接落 aborted。
	e.mu.Lock()
	htLive := e.hostTasks[id]
	e.abortOpenHostLocked(htLive)
	phase := htLive.phase
	e.mu.Unlock()
	if phase != hostPhaseAborted {
		t.Fatalf("abort phase=%q want aborted", phase)
	}
	// remove：dirPublish 任务先 abort（已 aborted 则幂等跳过）再删记录。
	if _, ferr := callResult[TaskActionResult](t, e, "task.action", map[string]any{
		"ids": []string{id}, "action": "remove"}); ferr != nil {
		t.Fatalf("remove: %v", ferr)
	}
	t.Logf("step: remove done")
}
