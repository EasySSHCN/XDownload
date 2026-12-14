package metalink

// H-04b 一期未决 3 条的解析侧验收（纯离线，零网络）：
//   - 多 `<file>` 展开（ParseAll 每个 file 一份，Parse 仍取首个）；
//   - metaurl 的 mediatype=torrent 子集（TorrentMetaURLs）；
//   - 文档内本地路径 / 相对路径被拒绝并进 Refused（绝不读取）；
//   - 用户显式给出的本地文档路径识别（LocalPathOf）。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// H-04b 验收①：一个文档两个 <file>，各 2 个 URL → 两份清单，字段互不串味。
func TestParseAllMultipleFiles(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="one.bin" size="11">
    <hash type="sha-256">0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef</hash>
    <url priority="2">https://m2.example.com/one.bin</url>
    <url priority="1">https://m1.example.com/one.bin</url>
  </file>
  <file name="two.bin" size="22">
    <hash type="md5">0123456789abcdef0123456789abcdef</hash>
    <url priority="1">https://m1.example.com/two.bin</url>
    <url priority="1">https://m2.example.com/two.bin</url>
  </file>
</metalink>`
	docs, err := ParseAll(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("ParseAll: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("docs = %d, want 2（每个 <file> 一份）", len(docs))
	}
	if docs[0].Name != "one.bin" || docs[0].Size != 11 {
		t.Fatalf("docs[0] name/size = %q/%d", docs[0].Name, docs[0].Size)
	}
	if docs[1].Name != "two.bin" || docs[1].Size != 22 {
		t.Fatalf("docs[1] name/size = %q/%d", docs[1].Name, docs[1].Size)
	}
	// 每个文件的 URL 只属于自己（per-file 去重/排序状态不串味）。
	if len(docs[0].URLs) != 2 || docs[0].URLs[0] != "https://m1.example.com/one.bin" {
		t.Fatalf("docs[0].URLs = %v（priority 升序）", docs[0].URLs)
	}
	if len(docs[1].URLs) != 2 || docs[1].URLs[0] != "https://m1.example.com/two.bin" {
		t.Fatalf("docs[1].URLs = %v", docs[1].URLs)
	}
	for _, u := range docs[1].URLs {
		if strings.Contains(u, "one.bin") {
			t.Fatalf("文件间 URL 串味: %v", docs[1].URLs)
		}
	}
	// hash 也按文件独立（docs[1] 不该带 sha-256）。
	if _, ok := docs[1].Hashes["sha-256"]; ok {
		t.Fatalf("docs[1].Hashes = %v，不该含 docs[0] 的 sha-256", docs[1].Hashes)
	}
	// Parse 兼容：仍返回首个 <file>。
	first, err := Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if first.Name != "one.bin" {
		t.Fatalf("Parse 应返回首个 <file>，got %q", first.Name)
	}
}

// H-04b：<file> 数量上限（防一个文档建上万任务），尾部丢弃并留 warning。
func TestParseAllFileCapTruncates(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<metalink xmlns="urn:ietf:params:xml:ns:metalink">`)
	const total = MaxFiles + 3
	for i := 0; i < total; i++ {
		b.WriteString(`<file name="f`)
		b.WriteString(itoa(i))
		b.WriteString(`.bin"><url priority="1">https://m.example.com/f`)
		b.WriteString(itoa(i))
		b.WriteString(`.bin</url></file>`)
	}
	b.WriteString(`</metalink>`)

	docs, err := ParseAll(strings.NewReader(b.String()))
	if err != nil {
		t.Fatalf("ParseAll: %v", err)
	}
	if len(docs) != MaxFiles {
		t.Fatalf("docs = %d, want 截断到 %d", len(docs), MaxFiles)
	}
	if !hasWarning(docs[0].Warnings, "上限") {
		t.Fatalf("截断必须留 warning: %v", docs[0].Warnings)
	}
}

// H-04b 验收：文档内 file:// / 相对路径必须被拒并进 Refused（不读取、不建任务）。
func TestParseAllRefusesLocalAndRelativePaths(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="mix.bin">
    <url priority="1">file:///etc/passwd</url>
    <url priority="2">../../etc/passwd</url>
    <url priority="3">//evil.example.com/x.bin</url>
    <url priority="4">https://ok.example.com/mix.bin</url>
  </file>
</metalink>`
	docs, err := ParseAll(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("ParseAll: %v", err)
	}
	if len(docs) != 1 {
		t.Fatalf("docs = %d, want 1", len(docs))
	}
	if len(docs[0].URLs) != 1 || docs[0].URLs[0] != "https://ok.example.com/mix.bin" {
		t.Fatalf("URLs = %v，本地/相对地址必须被拒", docs[0].URLs)
	}
	if len(docs[0].Refused) != 3 {
		t.Fatalf("Refused = %v，want 3 条（file:// / 相对 / 协议相对）", docs[0].Refused)
	}
	joined := strings.Join(docs[0].Refused, " ")
	for _, want := range []string{"file:///etc/passwd", "../../etc/passwd", "//evil.example.com/x.bin"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Refused 缺 %q: %v", want, docs[0].Refused)
		}
	}
}

// H-04b：整个文档只有本地地址 → ErrEmptyDocument，且错误文本带被拒样本
// （调度层据此把「拒绝了什么」落进日志）。
func TestParseAllAllRefusedIsEmptyDocument(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="bad.bin"><url priority="1">file:///etc/passwd</url></file>
</metalink>`
	_, err := ParseAll(strings.NewReader(doc))
	if !errors.Is(err, ErrEmptyDocument) {
		t.Fatalf("err = %v, want ErrEmptyDocument", err)
	}
	if !strings.Contains(err.Error(), "file:///etc/passwd") {
		t.Fatalf("错误文本必须带被拒地址样本（供落日志）: %v", err)
	}
}

// H-04b 验收：只有 metaurl（mediatype=torrent）的 <file> 保留，不进 URLs。
func TestParseAllMetaURLTorrentOnlyFile(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="only-torrent.iso">
    <metaurl mediatype="torrent" priority="1">https://m.example.com/only-torrent.iso.torrent</metaurl>
  </file>
</metalink>`
	docs, err := ParseAll(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("ParseAll: %v", err)
	}
	if len(docs) != 1 {
		t.Fatalf("docs = %d, want 1（metaurl-only 文件必须保留）", len(docs))
	}
	if len(docs[0].URLs) != 0 {
		t.Fatalf("URLs = %v, want 空", docs[0].URLs)
	}
	want := "https://m.example.com/only-torrent.iso.torrent"
	if len(docs[0].TorrentMetaURLs) != 1 || docs[0].TorrentMetaURLs[0] != want {
		t.Fatalf("TorrentMetaURLs = %v, want [%s]", docs[0].TorrentMetaURLs, want)
	}
	if len(docs[0].MetaURLs) != 1 {
		t.Fatalf("MetaURLs = %v，语义不变：全部 metaurl 仍收录", docs[0].MetaURLs)
	}
}

// H-04b：只有 mediatype=torrent 的 metaurl 进 TorrentMetaURLs（防把二级
// metalink 或未知类型误当种子）。
func TestParseAllMetaURLMediaTypeFilter(t *testing.T) {
	doc := `<metalink xmlns="urn:ietf:params:xml:ns:metalink">
  <file name="x.bin">
    <metaurl mediatype="metalink">https://m.example.com/x.meta4</metaurl>
    <metaurl>https://m.example.com/x.unknown</metaurl>
    <metaurl mediatype="torrent">https://m.example.com/x.torrent</metaurl>
    <url priority="1">https://m.example.com/x.bin</url>
  </file>
</metalink>`
	docs, err := ParseAll(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("ParseAll: %v", err)
	}
	if len(docs) != 1 {
		t.Fatalf("docs = %d, want 1", len(docs))
	}
	if len(docs[0].MetaURLs) != 3 {
		t.Fatalf("MetaURLs = %v, want 全部 3 条", docs[0].MetaURLs)
	}
	if len(docs[0].TorrentMetaURLs) != 1 ||
		docs[0].TorrentMetaURLs[0] != "https://m.example.com/x.torrent" {
		t.Fatalf("TorrentMetaURLs = %v, want 只含 mediatype=torrent", docs[0].TorrentMetaURLs)
	}
}

// H-04b 验收：LocalPathOf 只认 .meta4/.metalink 的本地地址，其余一律不动。
func TestLocalPathOf(t *testing.T) {
	dir := t.TempDir()
	win := filepath.Join(dir, "x.meta4")
	if err := os.WriteFile(win, []byte("<metalink/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	slash := filepath.ToSlash(win)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	cases := []struct {
		in   string
		ok   bool
		want string // ok 时的期望路径；空 = 不校验具体值
	}{
		{"file://" + slash, true, win},                 // RFC 8089 三斜杠
		{"file://localhost" + slash, true, win},        // host=localhost
		{win, true, win},                               // 裸路径
		{"  " + win + "  ", true, win},                 // 前后空白容忍
		{"https://example.com/a.meta4", false, ""},     // 远程 → 不是本地路径
		{"magnet:?xt=urn:btih:abcdef", false, ""},      // 磁力
		{"file:///etc/passwd", false, ""},              // 非 .meta4 后缀
		{"file:///etc/x.meta4", true, ""},              // 后缀命中即认（存在性由打开阶段判）
		{"file://other-host/share/x.meta4", false, ""}, // UNC 形态不在支持范围
		{"file:///C:/tmp/x.metalink", true, ""},        // .metalink 后缀
		{"", false, ""},
	}
	for _, c := range cases {
		got, ok := LocalPathOf(c.in)
		if ok != c.ok {
			t.Errorf("LocalPathOf(%q) ok = %v, want %v", c.in, ok, c.ok)
			continue
		}
		if c.ok && c.want != "" && got != c.want {
			t.Errorf("LocalPathOf(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
