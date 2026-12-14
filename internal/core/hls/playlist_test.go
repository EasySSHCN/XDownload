package hls

import (
	"bytes"
	"encoding/hex"
	"net/url"
	"strings"
	"testing"
)

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// 显式 IV 解析 + AES-128 KEY 属性。
func TestParseKeyExplicitIV(t *testing.T) {
	_, m, err := Parse(mustURL(t, "http://srv/v/index.m3u8"), []byte(
		"#EXTM3U\n"+
			"#EXT-X-TARGETDURATION:10\n"+
			"#EXT-X-MEDIA-SEQUENCE:0\n"+
			"#EXT-X-KEY:METHOD=AES-128,URI=\"key.key\",IV=0x9c7db8778570d05c3177c341fd9e6a2b\n"+
			"#EXTINF:9.009,\nseg001.ts\n"+
			"#EXT-X-ENDLIST\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Segments) != 1 {
		t.Fatalf("segments = %d", len(m.Segments))
	}
	k := m.Segments[0].Key
	if k == nil || k.Method != "AES-128" {
		t.Fatalf("key = %+v", k)
	}
	if k.URI != "http://srv/v/key.key" {
		t.Fatalf("key uri = %s", k.URI)
	}
	want, _ := hex.DecodeString("9c7db8778570d05c3177c341fd9e6a2b")
	if !bytes.Equal(k.IV, want) {
		t.Fatalf("iv = %x", k.IV)
	}
	if m.Live {
		t.Fatal("ENDLIST parsed but Live=true")
	}
}

// 无 IV：Key.IV 留空，引擎按序列号派生（seqIV）。
func TestParseKeyNoIVAndSeqIV(t *testing.T) {
	_, m, err := Parse(mustURL(t, "http://srv/p.m3u8"), []byte(
		"#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:7\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n"+
			"#EXTINF:4,\na.ts\n#EXTINF:4,\nb.ts\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Segments[0].Key.IV != nil {
		t.Fatal("IV should be nil (seq-derived)")
	}
	if m.Segments[1].SeqNo != 8 {
		t.Fatalf("seq = %d, want 8", m.Segments[1].SeqNo)
	}
	iv := seqIV(1) // 规格验收样例：序列号 1 → 16 字节大端
	want := make([]byte, 16)
	want[15] = 1
	if !bytes.Equal(iv, want) {
		t.Fatalf("seqIV(1) = %x", iv)
	}
}

// master playlist：BANDWIDTH 选最高变体。
func TestParseMasterAndPickVariant(t *testing.T) {
	m, _, err := Parse(mustURL(t, "http://srv/master.m3u8"), []byte(
		"#EXTM3U\n"+
			"#EXT-X-STREAM-INF:BANDWIDTH=1280000,RESOLUTION=640x360\nv/low.m3u8\n"+
			"#EXT-X-STREAM-INF:BANDWIDTH=4128000,RESOLUTION=1920x1080\nv/hi.m3u8\n"+
			"#EXT-X-STREAM-INF:AVERAGE-BANDWIDTH=999000\nv/mid.m3u8\n"))
	if err != nil {
		t.Fatal(err)
	}
	v := PickVariant(m)
	if v.URI != "http://srv/v/hi.m3u8" {
		t.Fatalf("picked %s", v.URI)
	}
}

// 相对 URI 基于 playlist URL 解析（含 ../、query 保留）。
func TestParseRelativeResolution(t *testing.T) {
	_, m, err := Parse(mustURL(t, "http://srv/live/2026/index.m3u8?token=abc"), []byte(
		"#EXTM3U\n#EXTINF:2,\nseg/001.ts\n#EXTINF:2,\n../root.ts\n#EXTINF:2,\n/abs.ts\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"http://srv/live/2026/seg/001.ts",
		"http://srv/live/root.ts",
		"http://srv/abs.ts",
	}
	for i, w := range want {
		if m.Segments[i].URI != w {
			t.Fatalf("seg%d uri = %s, want %s", i, m.Segments[i].URI, w)
		}
	}
}

// EXT-X-MAP / BYTERANGE / DISCONTINUITY 容错。
func TestParseMapByteRangeDiscontinuity(t *testing.T) {
	_, m, err := Parse(mustURL(t, "http://srv/f.mp4.m3u8"), []byte(
		"#EXTM3U\n"+
			"#EXT-X-MAP:URI=\"init.mp4\",BYTERANGE=\"1200@0\"\n"+
			"#EXTINF:2,\nf1.mp4\n"+
			"#EXT-X-BYTERANGE:1000@1200\n"+
			"f2.mp4\n"+
			"#EXT-X-BYTERANGE:800\n"+ // offset 缺省接前段末尾
			"f3.mp4\n"+
			"#EXT-X-DISCONTINUITY\n"+
			"#EXTINF:2,\nf4.mp4\n"+
			"#EXT-X-UNKNOWN-TAG:1\n"+ // 未知标签容错忽略
			"# just a comment\n"))
	if err != nil {
		t.Fatal(err)
	}
	s0 := m.Segments[0]
	if s0.Map == nil || s0.Map.URI != "http://srv/init.mp4" || s0.Map.Range.Length != 1200 {
		t.Fatalf("map = %+v", s0.Map)
	}
	if m.Segments[1].Range == nil || m.Segments[1].Range.Offset != 1200 || m.Segments[1].Range.Length != 1000 {
		t.Fatalf("seg1 range = %+v", m.Segments[1].Range)
	}
	if m.Segments[2].Range == nil || m.Segments[2].Range.Offset != 2200 || m.Segments[2].Range.Length != 800 {
		t.Fatalf("seg2 range = %+v (offset should continue)", m.Segments[2].Range)
	}
	if !m.Segments[3].Discontinuity {
		t.Fatal("seg3 should carry discontinuity flag")
	}
	if !m.Live {
		t.Fatal("no ENDLIST → live")
	}
}

// SAMPLE-AES 明确不支持。
func TestParseSampleAESError(t *testing.T) {
	_, _, err := Parse(mustURL(t, "http://srv/x.m3u8"), []byte(
		"#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"sk\"\n#EXTINF:2,\na.ts\n"))
	if err == nil || !strings.Contains(err.Error(), "SAMPLE-AES 暂不支持") {
		t.Fatalf("err = %v", err)
	}
}

// 非法清单：缺 #EXTM3U 头 / 无段无变体（仅未知标签）。
func TestParseInvalid(t *testing.T) {
	if _, _, err := Parse(mustURL(t, "http://srv/a"), []byte("<html>404</html>")); err == nil ||
		!strings.Contains(err.Error(), "#EXTM3U") {
		t.Fatalf("missing-header err = %v", err)
	}
	// 仅头 + 未知标签：media 从未创建 → no variants or segments
	if _, _, err := Parse(mustURL(t, "http://srv/a"), []byte("#EXTM3U\n#EXT-X-UNKNOWN:1\n")); err == nil ||
		!strings.Contains(err.Error(), "no variants or segments") {
		t.Fatalf("empty playlist err = %v", err)
	}
	// 空 VOD（ENDLIST 无分片）：解析层合法（容错），引擎层报 no segments
	if _, m, err := Parse(mustURL(t, "http://srv/a"), []byte("#EXTM3U\n#EXT-X-ENDLIST\n")); err != nil || m.Live {
		t.Fatalf("empty VOD parse: err=%v live=%v", err, m.Live)
	}
}

// METHOD=NONE 关闭加密；未知加密方式报错。
func TestParseKeyNoneAndUnknown(t *testing.T) {
	_, m, err := Parse(mustURL(t, "http://srv/a.m3u8"), []byte(
		"#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n#EXTINF:2,\na.ts\n"+
			"#EXT-X-KEY:METHOD=NONE\n#EXTINF:2,\nb.ts\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Segments[0].Key == nil || m.Segments[1].Key != nil {
		t.Fatalf("keys = %v / %v", m.Segments[0].Key, m.Segments[1].Key)
	}
	if _, _, err := Parse(mustURL(t, "http://srv/a.m3u8"), []byte(
		"#EXTM3U\n#EXT-X-KEY:METHOD=AES-256,URI=\"k\"\n#EXTINF:2,\na.ts\n")); err == nil {
		t.Fatal("AES-256 should be rejected")
	}
}

// 探测/命名辅助：IsM3U8URI 与 OutputName。
func TestIsM3U8URIAndOutputName(t *testing.T) {
	cases := []struct {
		uri string
		is  bool
	}{
		{"http://x/v/index.m3u8", true},
		{"https://x/v/index.M3U8?token=1", true},
		{"http://x/v/index.m3u8?token=1", true},
		{"file:///C:/pl/index.m3u8", true},
		{"magnet:?xt=urn:bt:xyz", false},
		{"http://x/v/movie.bin", false},
		{"ftp://x/a.m3u8", false},
	}
	for _, c := range cases {
		if got := IsM3U8URI(c.uri); got != c.is {
			t.Fatalf("IsM3U8URI(%q) = %v, want %v", c.uri, got, c.is)
		}
	}
	if n := OutputName("http://x/live/index.m3u8?tok=1", ""); n != "index.ts" {
		t.Fatalf("OutputName = %q", n)
	}
	if n := OutputName("http://x/live/playlist", ""); n != "playlist.ts" {
		t.Fatalf("OutputName no-ext = %q", n)
	}
	if n := OutputName("http://x/live/index.m3u8", "movie.mkv"); n != "movie.mkv" {
		t.Fatalf("explicit out must be kept, got %q", n)
	}
	if n := OutputName("http://x/", ""); n != "stream.ts" {
		t.Fatalf("root fallback = %q", n)
	}
}

// mustURL 的 nil 容错仅在 Example 中使用（URL 解析失败会 panic）。
func init() {}
