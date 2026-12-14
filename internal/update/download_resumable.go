package update

// R-20261204-002 升级包断点续传下载器。
//
// 旧实现（cmd/XDownload downloader.go）：http.Client{Timeout: 60s} 一次性拉全包——
// 官网直链慢速时 23MB 需要 5min+，60s 必超时，慢网用户升级失败且无断点
// （v1.3.2 过渡发布验收实测，2026-12-04）。
//
// 三件修复：
//  1. 无客户端总超时——单请求由 10 分钟 context 闸兜底（防连接僵死），
//     慢速但活跃的传输不被中途掐断；
//  2. Range 断点续传——.part 文件已收字节跳过，服务端 206 才续传，
//     200（不支持 Range）回退整包重下；
//  3. 指数退避重试 6 次（2s→30s）——网络抖动/半途断连自动恢复，
//     .part 保留（完整性最终由升级器 SHA-256 校验兜底，口径不变）。

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"
)

// DownloadResumable 断点续传下载 url 到 dst（原子改名交付）。
// UPDPROG-20261209：onProgress(down, total) 每写一块（128KB）回调一次——
// 升级横幅实时进度条数据源；total<=0 = 服务器未给 Content-Length（前端退化为
// 不确定态）；206 续传时 down 含已收断点字节；onProgress nil 安全。
func DownloadResumable(url, dst string, onProgress func(down, total int64)) error {
	client := &http.Client{} // 无总超时：慢速但活跃的传输不被掐断
	const maxAttempts = 6
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			d := time.Duration(1<<uint(attempt-1)) * 2 * time.Second // 2,4,8,16,32s
			if d > 30*time.Second {
				d = 30 * time.Second
			}
			time.Sleep(d)
		}
		done, err := downloadAttempt(client, url, dst, 10*time.Minute, onProgress)
		if err != nil {
			lastErr = err
			continue // .part 保留，下一轮从已收字节续传
		}
		if done {
			return nil
		}
		lastErr = fmt.Errorf("传输未完成（服务器提前断开）")
	}
	return fmt.Errorf("升级包下载重试 %d 次仍失败: %w", maxAttempts, lastErr)
}

// downloadAttempt 单次尝试；返回 (done, err)。err 非 nil 时 .part 保留续传点。
func downloadAttempt(client *http.Client, url, dst string, reqTimeout time.Duration, onProgress func(down, total int64)) (bool, error) {
	partPath := dst + ".part"
	have := int64(0)
	if st, err := os.Stat(partPath); err == nil {
		have = st.Size()
	}

	ctx, cancel := context.WithTimeout(context.Background(), reqTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, err
	}
	resume := have > 0
	if resume {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	switch {
	case resume && resp.StatusCode == http.StatusPartialContent:
		// 206：从 have 续传，服务器会带 Content-Range；总长从 CL+have 推得
	case resp.StatusCode == http.StatusOK:
		resume = false // 服务器不支持 Range/无视 Range：整包重下
		have = 0
	default:
		return false, fmt.Errorf("download: status %d", resp.StatusCode)
	}

	flag := os.O_CREATE | os.O_WRONLY
	if resume {
		flag |= os.O_APPEND
	} else {
		flag |= os.O_TRUNC
	}
	f, err := os.OpenFile(partPath, flag, 0o644)
	if err != nil {
		return false, err
	}

	expect := resp.ContentLength // 206 时为剩余长度；200 时为全长；未知(-1)走 EOF 判定
	written := int64(0)
	// UPDPROG-20261209：进度回调基量与总量——206 续传时 down 含断点字节（have）
	// 且 total = have + 剩余长度；200 整包时 base=0、total = 全长；未知长度 total=0。
	base := int64(0)
	if resume {
		base = have
	}
	total := int64(0)
	if expect >= 0 {
		total = base + expect
	}
	report := func() {
		if onProgress != nil {
			onProgress(base+written, total)
		}
	}
	if have > 0 || total > 0 {
		report() // 续传起点/长度已知即先报一次，前端立刻脱离 0%
	}
	buf := make([]byte, 128<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return false, werr // .part 保留（已写部分有效，续传从新长度继续）
			}
			written += int64(n)
			report()
		}
		// 本请求份额收满 → 正常完成（必须先于 rerr 判定：收满那一刻
		// Read 常返回 io.EOF，它是正常结束不是错误）
		if expect >= 0 && written >= expect {
			break
		}
		if rerr != nil {
			f.Close()
			return false, rerr // 未满即断流：.part 保留
		}
	}
	if err := f.Close(); err != nil {
		return false, err
	}
	if expect < 0 {
		return false, fmt.Errorf("download: 未知长度传输（无 Content-Length），保守重试")
	}
	// 原子交付：.part → dst
	if err := os.Rename(partPath, dst); err != nil {
		return false, err
	}
	return true, nil
}
