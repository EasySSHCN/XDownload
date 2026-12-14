package main

import (
	"github.com/xdownload/xdownload/internal/update"
)

// httpDownloader 升级包下载器（R-20261204-002）：实现下沉到
// internal/update.DownloadResumable——无总超时 + Range 断点续传 + 退避重试，
// 修复官网直链慢速时 60s 超时导致升级失败；完整性仍由升级器 SHA-256 兜底。
// UPDPROG-20261209：onProgress(down,total) 透传 DownloadResumable——
// 升级横幅实时进度条数据源（nil 安全）。
type httpDownloader struct{}

func (httpDownloader) DownloadToFile(url, dst string, onProgress func(down, total int64)) error {
	return update.DownloadResumable(url, dst, onProgress)
}
