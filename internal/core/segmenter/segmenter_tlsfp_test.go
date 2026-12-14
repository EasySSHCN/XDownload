package segmenter

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/xdownload/xdownload/internal/config"
)

// TestNewHTTPClientGoModeUnchanged（R-20261205-006 回归）：未注入 NetConfig 时
// NewHTTPClient 仍是原生 *http.Transport，字段与改造前逐项一致。
func TestNewHTTPClientGoModeUnchanged(t *testing.T) {
	for _, verify := range []bool{true, false} {
		c := NewHTTPClient(verify)
		tr, ok := c.Transport.(*http.Transport)
		if !ok {
			t.Fatalf("verify=%v：应为原生 *http.Transport，得到 %T", verify, c.Transport)
		}
		if tr.TLSClientConfig == nil || tr.TLSClientConfig.InsecureSkipVerify != !verify {
			t.Errorf("verify=%v：TLSClientConfig 不一致 %+v", verify, tr.TLSClientConfig)
		}
		if !tr.ForceAttemptHTTP2 || tr.Proxy == nil {
			t.Errorf("verify=%v：ForceAttemptHTTP2/Proxy 与历史不一致 %+v", verify, tr)
		}
	}
	// 注入后按配置构建；空指纹 = go。
	SetNetConfig(config.NetCfg{VerifyTLS: true, TLSFingerprint: "chrome"})
	t.Cleanup(func() { netDefaults.Store(nil) }) // 复位进程级默认值
	if _, ok := NewHTTPClient(true).Transport.(*http.Transport); ok {
		t.Error("注入 chrome 指纹后不应再是原生 Transport")
	}
	SetNetConfig(config.NetCfg{VerifyTLS: false, TLSFingerprint: ""})
	tr, ok := NewHTTPClient(true).Transport.(*http.Transport)
	if !ok || tr.TLSClientConfig.InsecureSkipVerify != true {
		t.Error("SetNetConfig 的配置（verify_tls=false，空指纹=go）应生效")
	}
}

// patternRangeServer 按 Range 返回 patternByte 内容（支持 HTTP/1.1 与 h2）。
func patternRangeServer(size int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		start, end := int64(0), size-1
		if cr := r.Header.Get("Range"); cr != "" {
			fmt.Sscanf(cr, "bytes=%d-%d", &start, &end)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
			w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		}
		buf := make([]byte, 64<<10)
		for pos := start; pos <= end; {
			n := int64(len(buf))
			if remain := end - pos + 1; remain < n {
				n = remain
			}
			for i := int64(0); i < n; i++ {
				buf[i] = patternByte(pos + i)
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return
			}
			pos += n
		}
	})
}

// TestDownloadOverBrowserFingerprint：探测 + 多连接分段下载经浏览器指纹传输层
// （HTTP/1.1 与 HTTP/2 服务端各一），内容逐字节一致；go 模式对照通过。
func TestDownloadOverBrowserFingerprint(t *testing.T) {
	tuneFastTest(t)
	size := int64(3 << 20)
	for _, h2 := range []bool{false, true} {
		srv := httptest.NewUnstartedServer(patternRangeServer(size))
		if h2 {
			srv.EnableHTTP2 = true
		}
		srv.StartTLS()
		for _, fp := range []string{"chrome", "firefox", "random", "go"} {
			t.Run(fmt.Sprintf("%s/h2=%v", fp, h2), func(t *testing.T) {
				client := NewHTTPClientWithNet(config.NetCfg{VerifyTLS: false, TLSFingerprint: fp})
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				probe, err := Probe(ctx, srv.URL, client)
				if err != nil {
					t.Fatalf("probe: %v", err)
				}
				if probe.TotalSize != size || !probe.AcceptRanges {
					t.Fatalf("probe 结果异常: %+v", probe)
				}
				dst := filepath.Join(t.TempDir(), "out.bin")
				segs := NewSegments(size, InitialSegs)
				if err := Download(ctx, srv.URL, dst, probe, segs, "", "", client, func(Bitmap) {}, WithConnCeiling(InitialSegs)); err != nil {
					t.Fatalf("download: %v", err)
				}
				data, err := os.ReadFile(dst)
				if err != nil || int64(len(data)) != size {
					t.Fatalf("输出文件异常: %v len=%d", err, len(data))
				}
				for i := int64(0); i < size; i += 4096 {
					if data[i] != patternByte(i) {
						t.Fatalf("字节不一致 @%d", i)
					}
				}
				if !bytes.Equal(data[size-1:], []byte{patternByte(size - 1)}) {
					t.Fatal("尾字节不一致")
				}
			})
		}
		srv.Close()
	}
}
