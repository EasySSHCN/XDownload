package integrity

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStrongETagHex(t *testing.T) {
	sha := make([]byte, 32)
	for i := range sha {
		sha[i] = byte(i)
	}
	hexSha := hex.EncodeToString(sha)
	if got := StrongETagHex(`"` + hexSha + `"`); got != hexSha {
		t.Fatalf("strong 64-hex etag must reuse, got %q", got)
	}
	md5ish := "0123456789abcdef0123456789abcdef"
	if got := StrongETagHex(`"` + md5ish + `"`); got != md5ish {
		t.Fatalf("strong 32-hex etag must reuse, got %q", got)
	}
	for _, bad := range []string{`"abc"`, "0123456789abcdef0123456789abcdef", `"ZZZZ..."`, `W/"0123456789abcdef0123456789abcdef"`, ""} {
		if got := StrongETagHex(bad); got != "" {
			t.Fatalf("weak/invalid etag %q must yield empty, got %q", bad, got)
		}
	}
}

func TestTrackerOutOfOrderFeeds(t *testing.T) {
	// 2 full blocks + 1000 trailing bytes
	content := make([]byte, 2*BlockSize+1000)
	for i := range content {
		content[i] = byte(i * 7)
	}
	tr := NewTracker(int64(len(content)))
	// feed: block1 first half, block0, block2 (partial tail), block1 second half
	mid := BlockSize / 2
	tr.Feed(int64(BlockSize+mid), content[BlockSize+mid:2*BlockSize])
	tr.Feed(0, content[:BlockSize])
	tr.Feed(int64(2*BlockSize), content[2*BlockSize:])
	tr.Feed(int64(BlockSize), content[BlockSize:BlockSize+mid])
	if !tr.Complete() {
		t.Fatal("tracker must be complete after all bytes fed")
	}
	blocks := tr.Blocks()
	if len(blocks) != 3 {
		t.Fatalf("want 3 block hashes, got %d", len(blocks))
	}
	// independent reference
	for i := int64(0); i < 3; i++ {
		start := i * BlockSize
		end := start + BlockSize
		if end > int64(len(content)) {
			end = int64(len(content))
		}
		sum := sha256.Sum256(content[start:end])
		if blocks[i] != hex.EncodeToString(sum[:]) {
			t.Fatalf("block %d hash mismatch", i)
		}
	}
}

func TestTrackerDegradedOnHugeGap(t *testing.T) {
	tr := NewTracker(int64(64) * BlockSize)
	// >32MB of out-of-order bytes ⇒ pending overflow ⇒ degrade (memory cap)
	for i := 9; i < 18; i++ {
		tr.Feed(int64(i)*BlockSize, make([]byte, BlockSize))
	}
	tr.mu.Lock()
	deg := tr.degraded
	tr.mu.Unlock()
	if !deg {
		t.Fatal("pending overflow must degrade the tracker instead of growing memory")
	}
}

func TestSHA256FileAndFingerprintInvalidation(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.bin")
	content := []byte("hello integrity")
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	want := hex.EncodeToString(sum[:])
	got, err := SHA256File(p)
	if err != nil || got != want {
		t.Fatalf("sha mismatch: %v %q != %q", err, got, want)
	}
	size, mtime, _ := StatFingerprint(p)
	fp := &Fingerprint{Path: p, Size: size, SHA256: got, MTime: mtime}
	if !FingerprintValid(fp, p) {
		t.Fatal("fresh fingerprint must be valid")
	}
	// mtime invalidation ④
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(p, []byte("tampered!!"), 0o644); err != nil {
		t.Fatal(err)
	}
	if FingerprintValid(fp, p) {
		t.Fatal("changed content/mtime must invalidate the fingerprint")
	}
}

func TestVerifyBlocksDetectsCorruption(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "b.bin")
	content := make([]byte, 2*BlockSize+777)
	for i := range content {
		content[i] = byte(i * 13)
	}
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
	tr := NewTracker(int64(len(content)))
	for off := 0; off < len(content); off += 64 << 10 {
		end := off + 64<<10
		if end > len(content) {
			end = len(content)
		}
		tr.Feed(int64(off), content[off:end])
	}
	bad, err := VerifyBlocks(p, int64(len(content)), tr.Blocks())
	if err != nil || len(bad) != 0 {
		t.Fatalf("clean file must verify: %v %v", bad, err)
	}
	// corrupt inside block 1
	content[BlockSize+42] ^= 0xFF
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
	bad, err = VerifyBlocks(p, int64(len(content)), tr.Blocks())
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) != 1 || bad[0].Start != BlockSize || bad[0].End != 2*BlockSize {
		t.Fatalf("exactly block 1 must be flagged, got %v", bad)
	}
}
