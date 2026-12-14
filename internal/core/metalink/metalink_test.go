package metalink

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// H-04 验收：RFC 5854 完整样例（3 URL 不同 priority + sha-256 + metaurl）。
const rfc5854Doc = `<?xml version="1.0" encoding="UTF-8"?>
<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="example.iso" size="10485760">
    <hash type="sha-256">0123456789ABCDEF0123456789abcdef0123456789abcdef0123456789abcDEF</hash>
    <url priority="3">https://mirror-c.example.com/example.iso</url>
    <url priority="1">https://mirror-a.example.com/example.iso</url>
    <url priority="2">https://mirror-b.example.com/example.iso</url>
    <metaurl mediatype="torrent" priority="1">https://mirror-a.example.com/example.iso.torrent</metaurl>
  </file>
</metalink>`

// H-04 验收：Metalink 3（.metalink，<resources><url> + <verification><hash>）。
const metalink3Doc = `<?xml version="1.0" encoding="UTF-8"?>
<metalink version="3.0" xmlns="http://www.metalinker.org/">
  <files>
    <file name="debian.iso">
      <size>734003200</size>
      <verification>
        <hash type="sha256">abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789</hash>
        <hash type="sha1">0123456789abcdef0123456789abcdef01234567</hash>
      </verification>
      <resources>
        <url type="http" preference="100">http://mirror1.example.org/debian.iso</url>
        <url type="http" preference="90">http://mirror2.example.org/debian.iso</url>
        <url type="ftp" preference="50">ftp://ftp.example.org/debian.iso</url>
      </resources>
    </file>
  </files>
</metalink>`

func TestParseRFC5854Complete(t *testing.T) {
	ml, err := Parse(strings.NewReader(rfc5854Doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ml.Name != "example.iso" {
		t.Errorf("Name = %q, want example.iso", ml.Name)
	}
	if ml.Size != 10485760 {
		t.Errorf("Size = %d, want 10485760", ml.Size)
	}
	want := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if got := ml.Hashes["sha-256"]; got != want {
		t.Errorf("sha-256 = %q, want 小写归一化 %q", got, want)
	}
	wantURLs := []string{
		"https://mirror-a.example.com/example.iso",
		"https://mirror-b.example.com/example.iso",
		"https://mirror-c.example.com/example.iso",
	}
	if len(ml.URLs) != len(wantURLs) {
		t.Fatalf("URLs = %v, want %v", ml.URLs, wantURLs)
	}
	for i := range wantURLs {
		if ml.URLs[i] != wantURLs[i] {
			t.Fatalf("URLs[%d] = %q, want %q（priority 升序）", i, ml.URLs[i], wantURLs[i])
		}
	}
	if n := len(ml.Warnings); n != 0 {
		t.Errorf("正常文档不该有 warning: %v", ml.Warnings)
	}
}

func TestParseMetalink3Resources(t *testing.T) {
	ml, err := Parse(strings.NewReader(metalink3Doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ml.Version != 3 {
		t.Errorf("Version = %d, want 3", ml.Version)
	}
	if ml.Name != "debian.iso" {
		t.Errorf("Name = %q", ml.Name)
	}
	if ml.Size != 734003200 {
		t.Errorf("Size = %d, want <size> 元素值", ml.Size)
	}
	if got := ml.Hashes["sha-256"]; got != "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789" {
		t.Errorf("sha-256 = %q（type=sha256 应归一化为 sha-256）", got)
	}
	if got := ml.Hashes["sha-1"]; got != "0123456789abcdef0123456789abcdef01234567" {
		t.Errorf("sha-1 = %q（type=sha1 应归一化为 sha-1）", got)
	}
	// preference 100 → priority 1，90 → 11，50 → 51：保持文档给出的大小关系。
	if len(ml.URLs) != 3 {
		t.Fatalf("URLs = %v", ml.URLs)
	}
	if ml.URLs[0] != "http://mirror1.example.org/debian.iso" ||
		ml.URLs[1] != "http://mirror2.example.org/debian.iso" ||
		ml.URLs[2] != "ftp://ftp.example.org/debian.iso" {
		t.Fatalf("preference 排序错误: %v", ml.URLs)
	}
	// H-02：ftp 仅解析保留，必须留一条 warning 说明不承诺可下。
	if !hasWarning(ml.Warnings, "H-02") {
		t.Errorf("缺 ftp/FTP 告警: %v", ml.Warnings)
	}
}

func TestParseMissingHash(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="nohash.bin">
    <url priority="1">http://a.example.com/nohash.bin</url>
  </file>
</metalink>`
	ml, err := Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("缺 hash 的文档应正常解析: %v", err)
	}
	if len(ml.Hashes) != 0 {
		t.Errorf("Hashes = %v, want 空", ml.Hashes)
	}
	if len(ml.URLs) != 1 {
		t.Errorf("URLs = %v", ml.URLs)
	}
}

func TestParseInvalidHashLength(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="bad.bin" size="1">
    <hash type="sha-256">0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcde</hash>
    <hash type="md5">not-hex-at-all-not-hex-at-all-0000</hash>
    <url priority="1">http://a.example.com/bad.bin</url>
  </file>
</metalink>`
	ml, err := Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, ok := ml.Hashes["sha-256"]; ok {
		t.Errorf("63 位 sha-256 必须被拒: %v", ml.Hashes)
	}
	if _, ok := ml.Hashes["md5"]; ok {
		t.Errorf("非 hex md5 必须被拒: %v", ml.Hashes)
	}
	if len(ml.Hashes) != 0 {
		t.Errorf("Hashes = %v, want 空", ml.Hashes)
	}
	if !hasWarning(ml.Warnings, "sha-256") || !hasWarning(ml.Warnings, "md5") {
		t.Errorf("非法 hash 必须留 warning: %v", ml.Warnings)
	}
}

func TestParseRejectsFileScheme(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="x.bin">
    <url priority="1">file:///C:/Windows/System32/drivers/etc/hosts</url>
    <url priority="2">data:text/plain;base64,SGVsbG8=</url>
    <url priority="3">javascript:alert(1)</url>
    <url priority="4">http://ok.example.com/x.bin</url>
  </file>
</metalink>`
	ml, err := Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(ml.URLs) != 1 || ml.URLs[0] != "http://ok.example.com/x.bin" {
		t.Fatalf("file://、data:、javascript: 必须被拒，实际 URLs = %v", ml.URLs)
	}
	if !hasWarning(ml.Warnings, "file") {
		t.Errorf("缺 file:// 拒绝告警: %v", ml.Warnings)
	}
}

func TestParseRejectsUserinfo(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="y.bin">
    <url priority="1">http://user:pass@evil.example.com/y.bin</url>
    <url priority="2">https://ok.example.com/y.bin</url>
  </file>
</metalink>`
	ml, err := Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(ml.URLs) != 1 || ml.URLs[0] != "https://ok.example.com/y.bin" {
		t.Fatalf("含 userinfo 的 URL 必须被拒，实际 URLs = %v", ml.URLs)
	}
	if !hasWarning(ml.Warnings, "userinfo") {
		t.Errorf("缺 userinfo 拒绝告警: %v", ml.Warnings)
	}
}

func TestParseMetaURLs(t *testing.T) {
	ml, err := Parse(strings.NewReader(rfc5854Doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := "https://mirror-a.example.com/example.iso.torrent"
	if len(ml.MetaURLs) != 1 || ml.MetaURLs[0] != want {
		t.Fatalf("MetaURLs = %v, want [%s]", ml.MetaURLs, want)
	}
	// metaurl 是二次清单，不得混入镜像列表。
	for _, u := range ml.URLs {
		if strings.HasSuffix(u, ".torrent") {
			t.Fatalf("metaurl 混入了 URLs: %v", ml.URLs)
		}
	}
}

func TestParsePriorityOrderingStable(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="s.bin">
    <url priority="2">http://p2-first.example.com/s.bin</url>
    <url priority="1">http://p1-first.example.com/s.bin</url>
    <url priority="2">http://p2-second.example.com/s.bin</url>
    <url priority="1">http://p1-second.example.com/s.bin</url>
    <url>http://no-priority.example.com/s.bin</url>
  </file>
</metalink>`
	ml, err := Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []string{
		"http://p1-first.example.com/s.bin",
		"http://p1-second.example.com/s.bin",
		"http://p2-first.example.com/s.bin",
		"http://p2-second.example.com/s.bin",
		"http://no-priority.example.com/s.bin", // 缺省 priority = 999999 排最后
	}
	if len(ml.URLs) != len(want) {
		t.Fatalf("URLs = %v, want %v", ml.URLs, want)
	}
	for i := range want {
		if ml.URLs[i] != want[i] {
			t.Fatalf("稳定排序失败 @%d: got %q want %q（全量 %v）", i, ml.URLs[i], want[i], ml.URLs)
		}
	}
}

func TestParseTruncatesURLsAboveLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<metalink xmlns="urn:ietf:params:xml:ns:metalink"><file name="many.bin">`)
	const total = 300 // > MaxURLs(256)，同时节点数仍在上限内
	for i := 0; i < total; i++ {
		fmt.Fprintf(&b, `<url priority="%d">http://m%d.example.com/many.bin</url>`, i+1, i)
	}
	b.WriteString(`</file></metalink>`)

	ml, err := Parse(strings.NewReader(b.String()))
	if err != nil {
		t.Fatalf("超量 URL 文档应截断而不是报错: %v", err)
	}
	if len(ml.URLs) != MaxURLs {
		t.Fatalf("URLs = %d, want 截断到 %d", len(ml.URLs), MaxURLs)
	}
	if !hasWarning(ml.Warnings, "上限") {
		t.Fatalf("截断必须留 warning: %v", ml.Warnings)
	}
	// 截断保留的是按 priority 最优的那批（priority 1..256）。
	if ml.URLs[0] != "http://m0.example.com/many.bin" {
		t.Errorf("truncate 保留顺序错误: %q", ml.URLs[0])
	}
}

func TestParseDepthLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<metalink xmlns="urn:ietf:params:xml:ns:metalink"><file name="d.bin">`)
	for i := 0; i < MaxDepth+5; i++ {
		b.WriteString("<a>")
	}
	b.WriteString("<url priority=\"1\">http://x.example.com/d.bin</url>")
	b.WriteString(`</file></metalink>`)

	_, err := Parse(strings.NewReader(b.String()))
	if !errors.Is(err, ErrTooDeep) {
		t.Fatalf("err = %v, want ErrTooDeep", err)
	}
}

func TestParseNodeLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<metalink xmlns="urn:ietf:params:xml:ns:metalink"><file name="n.bin">`)
	for i := 0; i < MaxNodes+50; i++ {
		fmt.Fprintf(&b, `<url priority="1">http://n%d.example.com/n.bin</url>`, i)
	}
	b.WriteString(`</file></metalink>`)

	_, err := Parse(strings.NewReader(b.String()))
	if !errors.Is(err, ErrTooManyNodes) {
		t.Fatalf("err = %v, want ErrTooManyNodes", err)
	}
}

func TestParseRejectsEntityDirective(t *testing.T) {
	// billion laughs 形态：标准库本就不展开自定义实体，这里再显式拒绝。
	doc := `<?xml version="1.0"?>
<!DOCTYPE lolz [<!ENTITY lol "lol">]>
<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="bomb.bin"><url priority="1">&lol;</url></file>
</metalink>`
	_, err := Parse(strings.NewReader(doc))
	if !errors.Is(err, ErrUnsafeEntity) {
		t.Fatalf("err = %v, want ErrUnsafeEntity", err)
	}
}

func TestParseDocumentSizeLimit(t *testing.T) {
	// 超过 MaxDocBytes 的文档必须报 ErrTooLarge（不做部分解析）。
	pad := strings.Repeat(" ", MaxDocBytes+16)
	_, err := Parse(strings.NewReader(pad))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func TestParseEmptyDocument(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="empty.bin"><hash type="sha-256">` +
		strings.Repeat("a", 64) + `</hash></file>
</metalink>`
	if _, err := Parse(strings.NewReader(doc)); !errors.Is(err, ErrEmptyDocument) {
		t.Fatalf("err = %v, want ErrEmptyDocument", err)
	}
}

func TestParseSanitizesName(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="../../etc/pa:sswd"><url priority="1">http://a.example.com/z</url></file>
</metalink>`
	ml, err := Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ml.Name != "pa_sswd" {
		t.Fatalf("Name = %q, want 剥离路径并替换保留字符后的 pa_sswd", ml.Name)
	}
}

func TestPickAllFailAggregates(t *testing.T) {
	urls := []string{"http://a.example.com/1", "http://b.example.com/1"}
	_, err := Pick(context.Background(), urls, func(u string) (int64, error) {
		return 0, errors.New("dial fail")
	})
	if err == nil {
		t.Fatal("全部失败必须返回错误")
	}
	var pe *PickError
	if !errors.As(err, &pe) {
		t.Fatalf("err 类型 = %T, want *PickError", err)
	}
	if len(pe.Failures) != len(urls) {
		t.Fatalf("failures = %d, want %d", len(pe.Failures), len(urls))
	}
	for _, u := range urls {
		if !strings.Contains(err.Error(), u) {
			t.Errorf("聚合错误缺少 %q: %v", u, err)
		}
	}
}

func TestPickSecondSucceeds(t *testing.T) {
	urls := []string{"http://dead.example.com/1", "http://live.example.com/1", "http://unused.example.com/1"}
	var calls []string
	got, err := Pick(context.Background(), urls, func(u string) (int64, error) {
		calls = append(calls, u)
		if u == urls[0] {
			return 0, errors.New("404")
		}
		return 1234, nil
	})
	if err != nil {
		t.Fatalf("Pick: %v", err)
	}
	if got != urls[1] {
		t.Fatalf("Pick = %q, want 第二个（首个失败后即返回）", got)
	}
	if len(calls) != 2 {
		t.Fatalf("probe 调用 = %v, want 只探测前两个（命中即停）", calls)
	}
}

func TestPickEmptyAndCancel(t *testing.T) {
	if _, err := Pick(context.Background(), nil, func(string) (int64, error) { return 0, nil }); !errors.Is(err, ErrNoURL) {
		t.Fatalf("空列表 err = %v, want ErrNoURL", err)
	}
	if _, err := Pick(context.Background(), []string{"http://a/1"}, nil); err == nil {
		t.Fatal("未注入 probe 必须报错（本包不发网络）")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Pick(ctx, []string{"http://a/1"}, func(string) (int64, error) {
		t.Fatal("ctx 已取消时不得再探测")
		return 0, nil
	}); err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("取消 err = %v, want context.Canceled", err)
	}
}

func TestIsMetaLinkURI(t *testing.T) {
	cases := map[string]bool{
		"https://example.com/a.meta4":          true,
		"https://example.com/a.META4?x=1#frag": true,
		"http://example.com/dir/b.metalink":    true,
		"https://example.com/b.metalink?v=2":   true,
		"https://example.com/a.meta4x":         false,
		"https://example.com/a.iso":            false,
		"magnet:?xt=urn:btih:abcdef":           false,
		"file:///C:/a.meta4":                   false,
		"  https://example.com/a.meta4  ":      true,
		"https://example.com/a.m3u8":           false,
	}
	for in, want := range cases {
		if got := IsMetaLinkURI(in); got != want {
			t.Errorf("IsMetaLinkURI(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestIsMetaLinkContentType(t *testing.T) {
	cases := map[string]bool{
		"application/metalink4+xml":                true,
		"Application/Metalink4+XML; charset=utf-8": true,
		"application/metalink+xml":                 true,
		"application/xml":                          false,
		"text/html":                                false,
		"application/vnd.apple.mpegurl":            false,
		"":                                         false,
	}
	for in, want := range cases {
		if got := IsMetaLinkContentType(in); got != want {
			t.Errorf("IsMetaLinkContentType(%q) = %v, want %v", in, got, want)
		}
	}
}

func hasWarning(warnings []string, substr string) bool {
	for _, w := range warnings {
		if strings.Contains(w, substr) {
			return true
		}
	}
	return false
}
