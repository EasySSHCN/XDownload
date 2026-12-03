package update

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// R-20261204-002：断点续传下载器测试。
// 模式化内容 + 中途掐断服务器，验证：断连后自动重试、Range 续传、字节精确。

func pattern133(pos int64) byte { return byte((pos*11 + 7) % 253) }

// severedServer 前 N 次请求在发送 cutAfter 字节后强制断连，之后正常完整响应（206）。
func severedServer(t *testing.T, size int64, cutAfter int64, severReqs int32) (*httptest.Server, *int32) {
	t.Helper()
	var served int32
	var rangedReq int32
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var start int64
		rng := r.Header.Get("Range")
		if rng != "" {
			fmt.Sscanf(rng, "bytes=%d-", &start)
			atomic.AddInt32(&rangedReq, 1)
		}
		end := size - 1
		w.Header().Set("Accept-Ranges", "bytes")
		if rng != "" {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
			w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", fmt.Sprint(size))
			w.WriteHeader(http.StatusOK)
		}
		const step = 32 << 10
		if atomic.AddInt32(&served, 1) <= severReqs {
			// 恶意轮：发 cutAfter 字节后裸断（不写 Content-Length 已声明量的剩余部分）
			w.Header().Del("Content-Length")
			buf := make([]byte, step)
			var pos int64 = start
			sent := int64(0)
			for pos <= end && sent < cutAfter {
				n := int64(step)
				if remain := end - pos + 1; remain < n {
					n = remain
				}
				if cutAfter-sent < n {
					n = cutAfter - sent
				}
				for i := int64(0); i < n; i++ {
					buf[i] = pattern133(pos + i)
				}
				w.Write(buf[:n])
				pos += n
				sent += n
			}
			panic(http.ErrAbortHandler) // 裸断连接
		}
		buf := make([]byte, step)
		for pos := start; pos <= end; {
			n := int64(step)
			if remain := end - pos + 1; remain < n {
				n = remain
			}
			for i := int64(0); i < n; i++ {
				buf[i] = pattern133(pos + i)
			}
			w.Write(buf[:n])
			pos += n
		}
	})), &rangedReq
}

func TestDownloadResumableInterruptedResume(t *testing.T) {
	size := int64(2 << 20) // 2MB
	srv, ranged := severedServer(t, size, 256<<10, 2) // 前两次请求各发 256KB 后断连
	defer srv.Close()

	dir := t.TempDir()
	dst := filepath.Join(dir, "upgrade.exe")
	if err := DownloadResumable(srv.URL, dst); err != nil {
		t.Fatalf("DownloadResumable: %v", err)
	}
	if *ranged == 0 {
		t.Fatal("未发生 Range 续传（.part 断点未生效）")
	}
	fi, err := os.Stat(dst)
	if err != nil || fi.Size() != size {
		t.Fatalf("size=%v want %d", fi, size)
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.New()
	for pos := int64(0); pos < size; pos += 64 << 10 {
		n := int64(64 << 10)
		if size-pos < n {
			n = size - pos
		}
		buf := make([]byte, n)
		for i := int64(0); i < n; i++ {
			buf[i] = pattern133(pos + i)
		}
		want.Write(buf)
	}
	if !bytes.Equal(want.Sum(nil), hashBytes(data)) {
		t.Fatal("字节内容不匹配：续传路径存在错位/丢失")
	}
}

func hashBytes(b []byte) []byte {
	h := sha256.Sum256(b)
	return h[:]
}

// TestDownloadResumableSlowButActive：慢速但持续活跃的传输不被中途掐断
// （旧实现 60s 总超时的回归测试——慢速传输总时长超过 2s 也不允许失败）。
func TestDownloadResumableSlowButActive(t *testing.T) {
	size := int64(256 << 10) // 256KB，每 16KB 停 150ms → 总时长 ~2.4s（旧 60s 总超时测不出，此处验证新实现无总超时架构 + 断流判定正确）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(size))
		w.WriteHeader(http.StatusOK)
		const step = 16 << 10
		buf := make([]byte, step)
		for pos := int64(0); pos < size; pos += step {
			time.Sleep(150 * time.Millisecond)
			n := int64(step)
			if remain := size - pos; remain < n {
				n = remain
			}
			for i := int64(0); i < n; i++ {
				buf[i] = pattern133(pos + i)
			}
			w.Write(buf[:n])
		}
	}))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "slow.bin")
	if err := DownloadResumable(srv.URL, dst); err != nil {
		t.Fatalf("slow-but-active download must succeed: %v", err)
	}
	fi, _ := os.Stat(dst)
	if fi.Size() != size {
		t.Fatalf("size=%d want %d", fi.Size(), size)
	}
}
