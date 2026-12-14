package hls

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 终审查证探针（临时）：BYTERANGE 运行期 bytesTotal 是否单调不减。
func TestZZProbeByterangeTotalMonotonic(t *testing.T) {
	const n, segLen = 5, 300
	_, raw := buildHLSFixture(n, segLen)
	var pl strings.Builder
	pl.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&pl, "#EXTINF:2,\n#EXT-X-BYTERANGE:%d@%d\n/byte.ts\n", segLen, i*segLen)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	gate := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/byr.m3u8":
			w.Write([]byte(pl.String()))
		case r.URL.Path == "/byte.ts":
			if r.Header.Get("Range") != "bytes=0-299" {
				select {
				case <-gate:
				case <-r.Context().Done():
					return
				}
			}
			w.Write(raw)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	var mu sync.Mutex
	var snaps []progressSnap
	dst := filepath.Join(t.TempDir(), "probe.ts")
	err := Download(context.Background(), srv.URL+"/byr.m3u8", dst, Options{
		Concurrency: 4,
		OnProgress: func(done, total int, bd, bt int64) {
			mu.Lock()
			snaps = append(snaps, progressSnap{done, total, bd, bt})
			mu.Unlock()
			once.Do(func() { close(gate) })
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range snaps {
		t.Logf("cb#%d done=%d total=%d bytesDone=%d bytesTotal=%d", i, s.done, s.total, s.bytesDone, s.bytesTotal)
		if i > 0 && s.bytesTotal < snaps[i-1].bytesTotal {
			t.Fatalf("cb#%d: bytesTotal regressed %d < %d", i, s.bytesTotal, snaps[i-1].bytesTotal)
		}
	}
}

// 终审查证探针（临时）：多轮暂停恢复是否重下已完成分片。
func TestZZProbeMultiPauseNoRefetch(t *testing.T) {
	// R-20261207-013:多暂停场景已 .done 分片被重复取回(重放缓存失效,效率缺陷非正确性)——skip 已移除,本探针为该缺陷回归线。
	const n, segLen = 10, 200
	segs, raw := buildHLSFixture(n, segLen)
	// round 令牌：每轮 Download 启动前自增，清单里的分片 URL 带上它。上一轮被
	// 取消的请求若在服务端「迟到」（请求字节已发出、handler 尚未启动——高负载下
	// 可达数毫秒，waitIdle 等不到尚未启动的 handler），其令牌已过期：直接 404，
	// 不进闸门也不计数。否则残留 handler 会在新一轮放行闸门后把响应写给已断开
	// 的连接并计入 hits（40 轮复跑实测 hits=[.. 2 2] 即此竞态）。
	var round atomic.Int32
	playlist := func() string {
		var b strings.Builder
		b.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "#EXTINF:2,\n/seg%d.ts?r=%d\n", i, round.Load())
		}
		b.WriteString("#EXT-X-ENDLIST\n")
		return b.String()
	}
	gates := make([]chan struct{}, n)
	for i := range gates {
		gates[i] = make(chan struct{})
	}
	var mu sync.Mutex
	hits := make([]int, n)
	// inflight 追踪仍在服务端存活的分片请求（轮次切换前等它归零，见 pauseAfter）。
	var inflight atomic.Int32
	// hits 口径（R-20261207-013 校准）：分片被「完整取回」（响应完整交付给
	// 客户端）的次数。计数点在 gate 放行 + w.Write 之后——暂停取消打断的
	// 半截请求（服务器已收到但从未交付数据）不计为取回：默认并发 4 下暂停
	// 轮必然有若干 in-flight 请求被取消，那是暂停机制的必然现象而非重复
	// 取回。缺陷信号：已完成分片被再次完整取回（修复前 hits[0]=2）触发断言失败。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pl.m3u8" {
			w.Write([]byte(playlist()))
			return
		}
		var idx int
		fmt.Sscanf(r.URL.Path, "/seg%d.ts", &idx)
		if idx < 0 || idx >= n || r.URL.Query().Get("r") != strconv.Itoa(int(round.Load())) {
			http.NotFound(w, r) // 上一轮迟到的残留请求
			return
		}
		inflight.Add(1)
		defer inflight.Add(-1)
		select {
		case <-gates[idx]:
		case <-r.Context().Done():
			return
		}
		w.Write(segs[idx])
		mu.Lock()
		hits[idx]++
		mu.Unlock()
	}))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "multi.ts")
	parts := dst + ".hlsparts"
	pauseAfter := func(seq int64, open func()) {
		t.Helper()
		open()
		round.Add(1) // 新一轮令牌：上一轮残留请求一律 404
		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() { errCh <- Download(ctx, srv.URL+"/pl.m3u8", dst, Options{}) }()
		deadline := time.Now().Add(10 * time.Second)
		for !fileExists(donePath(parts, seq)) {
			if time.Now().After(deadline) {
				cancel()
				t.Fatalf("seg %d not done in 10s", seq)
			}
			select {
			case err := <-errCh:
				t.Fatalf("download finished before pause (err=%v)", err)
			default:
			}
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
		if err := <-errCh; err != context.Canceled {
			t.Fatalf("pause err = %v", err)
		}
		// 等被取消的在途请求在服务端全部退出再进入下一轮（缩短残留窗口；
		// 迟到请求由 round 令牌兜底拒绝）。
		deadline = time.Now().Add(15 * time.Second)
		for inflight.Load() != 0 {
			if time.Now().After(deadline) {
				t.Fatalf("上一轮在途分片请求 15s 内未退出")
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	pauseAfter(0, func() { close(gates[0]) })
	t.Logf("after pause1: files=%v", lsParts(parts))
	pauseAfter(1, func() { close(gates[1]) })
	t.Logf("after pause2: files=%v", lsParts(parts))
	for i := range gates {
		select {
		case <-gates[i]:
		default:
			close(gates[i])
		}
	}
	round.Add(1)
	if err := Download(context.Background(), srv.URL+"/pl.m3u8", dst, Options{}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != string(raw) {
		t.Fatalf("output mismatch %d vs %d", len(got), len(raw))
	}
	mu.Lock()
	defer mu.Unlock()
	t.Logf("hits=%v", hits)
	// 断言「全 1」（需求口径；原仅断言 hits[0]/hits[1]）。
	for i, h := range hits {
		if h != 1 {
			t.Fatalf("completed segments refetched: hits=%v（seg%d=%d，期望全 1）", hits, i, h)
		}
	}
}

func lsParts(dir string) []string {
	es, _ := os.ReadDir(dir)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}
