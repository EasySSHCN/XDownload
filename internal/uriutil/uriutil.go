// Package uriutil 收敛 cmd/XDownload 与 cmd/xd-tools 两份逐字拷贝的
// normalizeAddURI（R-20261207-011 加固⑦：单一实现，两 cmd 调用）。
//
// 拷贝漂移史：cmd/xd-tools 版本曾先修复（R-20261207-006 ⑤ file:/// 三斜杠），
// cmd/XDownload 版本由 R-20261207-008 ① 追平——同源缺陷已在两份拷贝上各
// 炸过一次，故收敛到 internal 单一来源。
//
// 行为契约（与既有两份实现逐字一致，回归线见 uriutil_test.go 与两 cmd
// 既有测试改指向本包后的全部用例）：
//   - 已是 URL（含 ://）/磁力链接/非 .torrent/.m3u8 后缀/不存在或为目录的
//     本地路径 → 原样返回（服务端负责报错）；
//   - 存在的本地 .torrent/.m3u8 文件 → RFC 8089 三斜杠形态 file:///C:/x
//     （host 为空、path 带前导 /，String() 做 percent-escape）。
package uriutil

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// NormalizeAddURI 单个 add 参数规范化：存在的本地 .torrent/.m3u8 文件路径
// → file:// URI；其余输入原样返回。
func NormalizeAddURI(raw string) string {
	p := strings.Trim(raw, `"`)
	if p == "" || strings.Contains(p, "://") || strings.HasPrefix(strings.ToLower(p), "magnet:") {
		return raw // URL/磁力直传
	}
	ext := strings.ToLower(filepath.Ext(p))
	if ext != ".torrent" && ext != ".m3u8" {
		return raw
	}
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return raw // 不存在/是目录 → 原样交给服务端报错
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return raw
	}
	// 必须生成 RFC 8089 三斜杠形态 file:///C:/x（host 为空、path 带前导 /）。
	// url.URL{Path:"C:/x"} 会拼出 file://C:/x：服务端 url.Parse 回读时盘符变成
	// host、路径丢失盘符，hls.fetchBytes 只认 u.Path → 读不到文件（两 cmd 曾
	// 各炸一次的同源缺陷）。含空格/中文路径由 String() 做 percent-escape。
	slash := filepath.ToSlash(abs)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return (&url.URL{Scheme: "file", Path: slash}).String()
}
