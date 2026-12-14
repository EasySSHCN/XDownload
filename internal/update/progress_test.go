package update

// UPDPROG-20261209 升级进度快照单测：
//  1. DownloadAndVerify 阶段回调（下载完成后恰一次 verifying）与字节回调透传；
//  2. 验签失败路径（payload 篡改 → sha256 mismatch → dst 清理）；
//  3. Manager 进度快照形状（idle 默认 / setProgress 保留 StartedAt / failed 携原因）。

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeDownloader 假下载器：按 size/steps 均匀产出 payload 并回调进度。
type fakeDownloader struct {
	size  int64
	steps int
	fail  error
	calls int
}

func (f *fakeDownloader) DownloadToFile(url, dst string, onProgress func(down, total int64)) error {
	f.calls++
	if f.fail != nil {
		return f.fail
	}
	payload := make([]byte, f.size)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	if err := os.WriteFile(dst, payload, 0o644); err != nil {
		return err
	}
	if onProgress != nil {
		step := f.size / int64(f.steps)
		if step <= 0 {
			step = 1
		}
		var down int64
		for down < f.size {
			down += step
			if down > f.size {
				down = f.size
			}
			onProgress(down, f.size)
		}
	}
	return nil
}

// progressSignedManifest 用测试钥构造一份可通过 Verify 的清单（文件级 Ed25519 签名
// 覆盖 sha256 hex 串，与生产 Verify 口径一致）。返回清单与测试公钥。
// 命名避让 update_test.go 的既有 signedManifest。
func progressSignedManifest(t *testing.T, payload []byte) (*Manifest, ed25519.PublicKey) {
	t.Helper()
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	sig := ed25519.Sign(priv, []byte(wantSHA))
	return &Manifest{
		Version: "1.4.99",
		Full: Asset{
			URL:       "http://unit-test/bin",
			SHA256:    wantSHA,
			Size:      int64(len(payload)),
			Signature: hex.EncodeToString(sig),
		},
	}, pub
}

func TestDownloadAndVerifyStagesAndProgress(t *testing.T) {
	payload := make([]byte, 4096)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	mf, pub := progressSignedManifest(t, payload)

	origKeys := PubKeysHex
	PubKeysHex = hex.EncodeToString(pub)
	defer func() { PubKeysHex = origKeys }()
	origImpl := DownloaderImpl
	fd := &fakeDownloader{size: 4096, steps: 8}
	DownloaderImpl = fd
	defer func() { DownloaderImpl = origImpl }()

	var stages []string
	var lastDown, lastTotal int64
	dst, err := DownloadAndVerify(mf, t.TempDir(), "1.4.8",
		func(down, total int64) { lastDown, lastTotal = down, total },
		func(stage string) { stages = append(stages, stage) })
	if err != nil {
		t.Fatalf("DownloadAndVerify: %v", err)
	}
	if dst == "" {
		t.Fatal("dst 为空")
	}
	if len(stages) != 1 || stages[0] != "verifying" {
		t.Fatalf("阶段回调=%v want [verifying]（恰一次，且在验签前）", stages)
	}
	if lastDown != 4096 || lastTotal != 4096 {
		t.Fatalf("进度回调末值=(%d,%d) want (4096,4096)", lastDown, lastTotal)
	}
	if fd.calls != 1 {
		t.Fatalf("Downloader 调用次数=%d want 1", fd.calls)
	}
}

func TestDownloadAndVerifyTamperedFailsClean(t *testing.T) {
	payload := make([]byte, 1024)
	mf, pub := progressSignedManifest(t, payload)

	origKeys := PubKeysHex
	PubKeysHex = hex.EncodeToString(pub)
	defer func() { PubKeysHex = origKeys }()
	origImpl := DownloaderImpl
	// 下载器写入的内容与清单 sha256 不一致（模拟传输损坏）
	DownloaderImpl = downloaderFunc(func(url, dst string, onProgress func(down, total int64)) error {
		bad := make([]byte, len(payload))
		copy(bad, payload)
		bad[0] ^= 0xFF
		if err := os.WriteFile(dst, bad, 0o644); err != nil {
			return err
		}
		return nil
	})
	defer func() { DownloaderImpl = origImpl }()

	dir := t.TempDir()
	_, err := DownloadAndVerify(mf, dir, "1.4.8", nil, nil)
	if err == nil {
		t.Fatal("篡改 payload 必须验签失败")
	}
	// dst（.part 已改名前失败于 Verify；失败路径 os.Remove(dst) 清理）
	leftover := filepath.Join(dir, "xdownload-update-1.4.99-1.4.8.exe")
	if _, stErr := os.Stat(leftover); !os.IsNotExist(stErr) {
		t.Fatalf("验签失败后升级包未清理: %v", stErr)
	}
}

// downloaderFunc 函数形态的 Downloader 适配器（测试用）。
type downloaderFunc func(url, dst string, onProgress func(down, total int64)) error

func (f downloaderFunc) DownloadToFile(url, dst string, onProgress func(down, total int64)) error {
	return f(url, dst, onProgress)
}

func TestProgressSnapshotShape(t *testing.T) {
	m := NewManager("1.4.8", "", "stable", t.TempDir())
	if p := m.ProgressSnapshot(); p.Stage != "idle" {
		t.Fatalf("初始快照 stage=%s want idle", p.Stage)
	}
	m.lastVersion = "1.4.99"
	m.setProgress("downloading", "", 100, 4096)
	p1 := m.ProgressSnapshot()
	if p1.Stage != "downloading" || p1.Downloaded != 100 || p1.Total != 4096 || p1.Version != "1.4.99" {
		t.Fatalf("快照① %+v", p1)
	}
	if p1.StartedAt <= 0 || p1.UpdatedAt < p1.StartedAt {
		t.Fatalf("快照① 时间戳异常: %+v", p1)
	}
	time.Sleep(3 * time.Millisecond)
	m.setProgress("failed", "boom", 100, 4096)
	p2 := m.ProgressSnapshot()
	if p2.Stage != "failed" || p2.Message != "boom" {
		t.Fatalf("快照② %+v", p2)
	}
	if p2.StartedAt != p1.StartedAt {
		t.Fatalf("StartedAt 未保留: %d → %d", p1.StartedAt, p2.StartedAt)
	}
	if p2.UpdatedAt <= p1.UpdatedAt {
		t.Fatalf("UpdatedAt 未推进: %d → %d", p1.UpdatedAt, p2.UpdatedAt)
	}
}
