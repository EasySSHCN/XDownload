package scheduler

// H-04（核实表 C 类：Metalink 多源竞速缺失）：把 Metalink 清单（Metalink 4
// RFC 5854 / Metalink 3）展开成「同一文件的多个镜像 URI」，交给既有
// multiuri.Pool 做多源竞速——本文件只补「取清单 + 解析 + 展开成任务」这一段，
// 竞速/择优/失败降级全部沿用既有能力（多 URI 即建池）。
//
// 触发条件（唯一判定点，见 metalinkDocuments 前三段）：
//   - URI 路径以 .meta4 / .metalink 结尾（metalink.IsMetaLinkURI，纯字符串判定）；
//   - 或调用方已在 TaskOpts.MetaLinkContentType 给出 metalink MIME
//     （rpc 层 m3u8 识别探测的同一响应头，不额外发请求）；
//   - 或 URI 是**用户显式给出的本地文档**（`file://` / 裸路径，见 LocalPathOf）。
//
// 非 metalink 输入零行为差异：既不取清单也不探测，uris/out/header 原样透传，
// 任务字段与引入前逐字相同（tasks 长度为 1）。
//
// H-04b（一期 5 条未决中的 3 条）：
//   - 多 `<file>` → 多个独立任务（每个 file 一个 Task），共享 MetaLinkGroup，
//     日志 `metalink-files=n first=<name>`；aria2.addUri 侧仍只回首个 gid；
//   - `<file>` 带 mediatype=torrent 的 http/https metaurl → 先取 .torrent、
//     折算成磁力后走既有 BT 入口建任务；失败记
//     `metalink-metaurl-fallback=<reason>` 并回落到 `<url>` 列表；
//   - 本地 `.metalink`/`.meta4` 路径 → 读文件解析展开；**只读用户显式给出的
//     路径**，文档内部引用的本地路径由 metalink.acceptURL 拒绝并记
//     `metalink-reject=`（不读取、不建任务）。

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/anacrolix/torrent/metainfo"
	"github.com/xdownload/xdownload/internal/core/metalink"
)

const (
	// metalinkUA 与 HLS 引擎同款 UA（XDownload/1.4 家族）；任务级 Header 里
	// 显式给了 User-Agent 时不覆盖。
	metalinkUA = "XDownload/1.4 (+https://xdownload.cn)"
	// metalinkFetchTimeout 清单文档下载上限：清单是 KB 级小文件，超时即
	// 判定失败（不阻塞任务创建体验；也不进任务 goroutine）。
	metalinkFetchTimeout = 20 * time.Second
	// metalinkTorrentMaxBytes H-04b：metaurl 指向的 .torrent 字节上限
	// （多文件大种子约数百 KB～数 MB，8 MiB 足够，且防超大响应打爆内存）。
	metalinkTorrentMaxBytes = 8 << 20
)

// AddURIMulti H-04b：建任务主入口，返回本次创建的全部任务。
//
// 语义：
//   - 非 metalink 输入 → 恰好 1 个任务，走 addURIPlain（与 AddURIOpts 引入前
//     逐行一致，零行为差异）；
//   - metalink 文档（http(s) 直链 / Content-Type 命中 / 本地文件）→ 每个
//     `<file>` 一个任务；`addUri` 只回首个 gid 的协议语义由调用方取 tasks[0]。
func (s *Scheduler) AddURIMulti(uris []string, dir, out string, opts TaskOpts) ([]*Task, error) {
	if len(uris) == 0 {
		return nil, fmt.Errorf("no uri")
	}
	docs, err := s.metalinkDocuments(uris, opts)
	if err != nil {
		return nil, err
	}
	if docs == nil {
		// 非 metalink：零请求、零 goroutine、零字段变化（H-04 位置保证）。
		t, terr := s.addURIPlain(uris, dir, out, opts, nil)
		if terr != nil {
			return nil, terr
		}
		return []*Task{t}, nil
	}
	group := metalinkGroupID()
	tasks := make([]*Task, 0, len(docs))
	var firstErr error
	for _, d := range docs {
		t, aerr := s.addMetaLinkFile(group, d, dir, out, opts)
		if aerr != nil {
			if firstErr == nil {
				firstErr = aerr
			}
			editLogf("[metalink] H-04b metalink-file-skip=%q err=%v", d.Name, aerr)
			continue
		}
		tasks = append(tasks, t)
	}
	editLogf("[metalink] H-04b metalink-tasks=%d group=%s", len(tasks), group)
	if len(tasks) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, fmt.Errorf("metalink: 文档内没有可展开的 <file>")
	}
	return tasks, nil
}

// addMetaLinkFile 把一个已解析的 `<file>` 建成一个任务。
//
// H-04b metaurl 优先：`<file>` 同时给出 mediatype=torrent 的 http/https
// metaurl 时，先取 .torrent 折算成磁力链接，走既有 BT 入口（magnet: 分支 →
// runBTTask → bt.Manager.AddMagnetIn）；任何一步失败都记
// `metalink-metaurl-fallback=<reason>` 并回落到 `<url>` 列表。
func (s *Scheduler) addMetaLinkFile(group string, d *metalink.MetaLink, dir, out string, opts TaskOpts) (*Task, error) {
	outName := out
	if outName == "" {
		outName = d.Name // 清单声明的文件名优先（空则回落到首镜像推导）
	}
	// SEC-20261213（SSRF 守卫）：清单里的两类地址分别处理——
	//   - `URLs` 是**要真去下载**的目标列表 → 私网/回环地址直接剔除并记账
	//     （只打标不剔除的话，下载层仍会去连，等于没防）；
	//   - `Metaurl`（torrent 二次清单）是**获取地址** → 私网/回环一律硬拒绝，
	//     且不回落去「连一下试试」。
	var stats ssrfStats
	urls := filterDownloadURLs(d.URLs, &stats)
	mu := firstTorrentMetaURL(d, &stats)
	if stats.total() > 0 {
		// 验收口径：一行日志给出「剔除数量 + 原因分类计数」。
		editLogf("[metalink] SEC-20261213 metalink-url-blocked=%d %s file=%q",
			stats.total(), stats.String(), d.Name)
	}
	if mu != "" {
		magnet, err := s.metalinkMetaURLMagnet(mu)
		if err != nil {
			editLogf("[metalink] H-04b metalink-metaurl-fallback=%s file=%q url=%s",
				metalinkFallbackReason(err), d.Name, mu)
		} else if t, terr := s.addURIPlain([]string{magnet}, dir, outName, opts, nil); terr != nil {
			editLogf("[metalink] H-04b metalink-metaurl-fallback=bt-task-failed file=%q url=%s err=%v",
				d.Name, mu, terr)
		} else {
			t.MetaLinkGroup = group
			if len(d.Hashes) > 0 {
				t.MetaLinkHashes = d.Hashes // H-04：期望校验值仍记录在任务行
			}
			editLogf("[metalink] H-04b metalink-metaurl=bt file=%q url=%s magnet=%s group=%s",
				d.Name, mu, magnet, group)
			return t, nil
		}
	}
	if len(urls) == 0 {
		if stats.total() > 0 {
			// SEC-20261213：全部镜像/metaurl 都被守卫剔除 → 不建任务
			// （不留「0 源」空任务，也不回落去连被拒的地址）。
			return nil, fmt.Errorf("metalink: <file> %q 的地址全部被 SSRF 守卫剔除（%s）",
				d.Name, stats.String())
		}
		return nil, fmt.Errorf("metalink: <file> %q 没有可下载的 http/https 镜像", d.Name)
	}
	var hashes map[string]string
	if len(d.Hashes) > 0 {
		hashes = d.Hashes // 空 map 不注入：任务行保持 nil（与 H-04 口径一致）
	}
	t, err := s.addURIPlain(urls, dir, outName, opts, hashes)
	if err != nil {
		return nil, err
	}
	t.MetaLinkGroup = group
	return t, nil
}

// firstTorrentMetaURL 取首个 http(s) 的 torrent 二次清单地址（无则空串）。
//
// SEC-20261213：metaurl 的**取回动作**本身就是 SSRF 面（清单可以指向
// 169.254.169.254 或内网管理口），因此私网/回环/非 http(s) 的 metaurl 一律
// 剔除并计入 stats——绝不「连一下试试」。
func firstTorrentMetaURL(d *metalink.MetaLink, stats *ssrfStats) string {
	for _, u := range d.TorrentMetaURLs {
		if metalink.IsMetaLinkURI(u) {
			continue // 二级 metalink 不走 torrent 分支（防互相递归展开）
		}
		if err := metalink.CheckURL(u); err != nil {
			stats.add(err)
			editLogf("[metalink] SEC-20261213 metalink-ssrf-reject=metaurl url=%s err=%v",
				truncateURL(u), err)
			continue
		}
		return u
	}
	return ""
}

// filterDownloadURLs 剔除清单里指向私网/回环/带 userinfo 的下载目标（SEC-20261213）。
//
// 只剔除不中断：剩下的公网镜像照常建池竞速；一个不剩时由调用方判定为「无源」，
// 不建空任务。ftp 在这里是允许的（与 H-02 下载语义一致，见 metalink.CheckDownloadURL）。
func filterDownloadURLs(urls []string, stats *ssrfStats) []string {
	out := make([]string, 0, len(urls))
	for _, u := range urls {
		if err := metalink.CheckDownloadURL(u); err != nil {
			stats.add(err)
			continue
		}
		out = append(out, u)
	}
	return out
}

// ssrfStats 汇总一次 `<file>` 展开里被 SSRF 守卫剔除的地址（SEC-20261213）。
// 分类计数写进一行日志，便于 grep 定位「清单到底在引用哪类地址」。
type ssrfStats struct {
	private, loopback, linkLocal, unspecified int
	scheme, userinfo, host, ftpAsManifest     int
}

// add 按 metalink.BlockedError.Reason 分类计数。
func (st *ssrfStats) add(err error) {
	var be *metalink.BlockedError
	if !errors.As(err, &be) {
		st.scheme++ // 未知类目归到 scheme（保守：仍计入总数）
		return
	}
	switch be.Reason {
	case metalink.ReasonPrivate:
		st.private++
	case metalink.ReasonLoopback:
		st.loopback++
	case metalink.ReasonLinkLocal:
		st.linkLocal++
	case metalink.ReasonUnspecified:
		st.unspecified++
	case metalink.ReasonUserinfo:
		st.userinfo++
	case metalink.ReasonHost:
		st.host++
	case metalink.ReasonFTPManifest:
		st.ftpAsManifest++
	default:
		st.scheme++
	}
}

// total 被剔除地址总数（= 日志里的 metalink-url-blocked=n）。
func (st *ssrfStats) total() int {
	return st.private + st.loopback + st.linkLocal + st.unspecified +
		st.scheme + st.userinfo + st.host + st.ftpAsManifest
}

// String 生成一行分类计数（只列非零项，保持日志可读）。
func (st *ssrfStats) String() string {
	pairs := []struct {
		name string
		n    int
	}{
		{"private", st.private},
		{"loopback", st.loopback},
		{"link-local", st.linkLocal},
		{"unspecified", st.unspecified},
		{"scheme", st.scheme},
		{"userinfo", st.userinfo},
		{"host", st.host},
		{"ftp-as-manifest", st.ftpAsManifest},
	}
	var b strings.Builder
	for _, p := range pairs {
		if p.n == 0 {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%s=%d", p.name, p.n)
	}
	if b.Len() == 0 {
		return "none"
	}
	return b.String()
}

// truncateURL 把地址截断到 n 字节（日志用；避免超长 URL 刷爆一行）。
func truncateURL(s string) string {
	const n = 96
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// metalinkMetaURLMagnet 取回 metaurl 指向的 .torrent 并折算成磁力链接
// （`magnet:?xt=urn:btih:<infohash>`）。返回的错误文本即 fallback= 的 reason。
//
// 只发一次 GET（现役全局传输客户端 + metalink UA），不落盘、不执行任何
// torrent 代码：解析只用 anacrolix metainfo 的纯解码路径。
func (s *Scheduler) metalinkMetaURLMagnet(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("bad-url")
	}
	if sch := strings.ToLower(u.Scheme); sch != "http" && sch != "https" {
		return "", errors.New("non-http")
	}
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	fctx, cancel := context.WithTimeout(ctx, metalinkFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(fctx, http.MethodGet, raw, nil)
	if err != nil {
		return "", errors.New("bad-url")
	}
	req.Header.Set("User-Agent", metalinkUA)
	client := s.metalinkClient()
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("fetch-failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("http-%d", resp.StatusCode)
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, metalinkTorrentMaxBytes+1))
	if rerr != nil {
		return "", errors.New("fetch-failed")
	}
	if len(body) > metalinkTorrentMaxBytes {
		return "", errors.New("torrent-too-large")
	}
	mi, merr := metainfo.Load(bytes.NewReader(body))
	if merr != nil {
		return "", errors.New("torrent-parse-failed")
	}
	if len(mi.InfoBytes) == 0 {
		return "", errors.New("torrent-no-info")
	}
	h := mi.HashInfoBytes()
	if h.IsZero() {
		return "", errors.New("torrent-no-infohash")
	}
	return "magnet:?xt=urn:btih:" + hex.EncodeToString(h[:]), nil
}

// metalinkFallbackReason 把内部错误收敛成日志用的短 token（可 grep）。
func metalinkFallbackReason(err error) string {
	if err == nil {
		return "unknown"
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return "unknown"
	}
	if i := strings.IndexAny(msg, " \t\n"); i > 0 {
		return msg[:i]
	}
	return msg
}

// metalinkDocuments 按需取回并解析 Metalink 文档，返回文档内**每个 `<file>`**
// 一份解析结果（H-04b）。返回 (nil, nil) 表示「本次请求与 metalink 无关」，
// 调用方必须原样走既有路径——这是「非 metalink 输入零差异」的位置保证。
func (s *Scheduler) metalinkDocuments(uris []string, opts TaskOpts) ([]*metalink.MetaLink, error) {
	// 只处理单 URI 入口：多 URI 入参本就是「用户已给多源」，不再二次展开
	// （也避免把第 2..n 个 URI 的语义悄悄改写）。
	if len(uris) != 1 {
		return nil, nil
	}
	raw := strings.TrimSpace(uris[0])
	low := strings.ToLower(raw)
	if strings.HasPrefix(low, "magnet:") || strings.HasPrefix(low, "bitcoin:") {
		return nil, nil // BT/磁力：不是 metalink，零差异跳过
	}
	// H-04b：用户显式给出的本地文档（file:// 或裸路径）→ 读文件解析。
	// 只有后缀为 .meta4/.metalink 的本地地址会命中，其余原样透传。
	if p, ok := metalink.LocalPathOf(raw); ok {
		return s.metalinkParseLocal(p)
	}
	if !metalink.IsMetaLinkURI(raw) && !metalink.IsMetaLinkContentType(opts.MetaLinkContentType) {
		return nil, nil
	}
	// SEC-20261213：清单**自身地址**是 SSRF 面（`.meta4` 可以指向内网/回环），
	// 一律硬失败——不建任务、不回落下载路径、不发出请求。
	if err := metalink.CheckURL(raw); err != nil {
		editLogf("[metalink] SEC-20261213 metalink-ssrf-reject=manifest url=%s err=%v",
			truncateURL(raw), err)
		return nil, fmt.Errorf("metalink 清单地址被 SSRF 守卫拒绝: %w", err)
	}
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	fctx, cancel := context.WithTimeout(ctx, metalinkFetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(fctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, fmt.Errorf("metalink 清单地址非法: %w", err)
	}
	for k, v := range opts.Header {
		if strings.TrimSpace(v) != "" {
			req.Header.Set(k, v)
		}
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", metalinkUA)
	}
	client := s.metalinkClient()
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("metalink 清单获取失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("metalink 清单获取失败: HTTP %d", resp.StatusCode)
	}
	docs, perr := metalink.ParseAll(io.LimitReader(resp.Body, metalink.MaxDocBytes+1))
	if perr != nil {
		// 被拒地址（file://、相对路径）在错误文本里带样本 → 一并落日志。
		editLogf("[metalink] H-04b metalink-parse-fail src=%s err=%v", raw, perr)
		return nil, fmt.Errorf("metalink 清单解析失败: %w", perr)
	}
	s.metalinkLogDocs(raw, docs)
	return docs, nil
}

// metalinkParseLocal H-04b：读取**用户显式给出**的本地文档并解析。
//
// 安全边界：不拼接、不解析文档内部引用的任何路径；file:// 只来自 LocalPathOf
// 对入参的判定，文档内 file:// 已在解析期被拒绝（metalink.Refused）。
func (s *Scheduler) metalinkParseLocal(path string) ([]*metalink.MetaLink, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("metalink 本地文档打开失败: %w", err)
	}
	defer f.Close()
	if st, serr := f.Stat(); serr == nil && st.IsDir() {
		return nil, fmt.Errorf("metalink 本地文档是目录: %s", path)
	}
	docs, perr := metalink.ParseAll(f)
	if perr != nil {
		editLogf("[metalink] H-04b metalink-parse-fail src=file:%s err=%v", path, perr)
		return nil, fmt.Errorf("metalink 本地文档解析失败: %w", perr)
	}
	s.metalinkLogDocs("file:"+path, docs)
	return docs, nil
}

// metalinkLogDocs 展开日志（验收口径：`metalink-files=n first=<name>`，
// 另有 `metalink-reject=` 记录文档内被拒的本地/非网络地址）。
func (s *Scheduler) metalinkLogDocs(src string, docs []*metalink.MetaLink) {
	first := ""
	if len(docs) > 0 {
		first = docs[0].Name
	}
	editLogf("[metalink] H-04b metalink-files=%d first=%s src=%s", len(docs), first, src)
	for _, d := range docs {
		if len(d.Refused) > 0 {
			editLogf("[metalink] H-04b metalink-reject=%d first=%s file=%q src=%s",
				len(d.Refused), d.Refused[0], d.Name, src)
		}
		editLogf("[metalink] H-04b 展开 file=%q 镜像=%d metaurl=%d torrent-metaurl=%d size=%d sha256=%s warnings=%v",
			d.Name, len(d.URLs), len(d.MetaURLs), len(d.TorrentMetaURLs), d.Size, d.Hashes["sha-256"], d.Warnings)
	}
}

// metalinkGroupID 生成一个文档级组标记（`ml-<16hex>`）：同一文档展开出的任务
// 共享它，供「只回首个 gid」的调用方反查同组其余任务。
func metalinkGroupID() string {
	return "ml-" + newGID()
}

// metalinkClient 返回「取清单 / 取 metaurl」专用的 HTTP 客户端（SEC-20261213）。
//
// 在现役全局 client 的拨号层再挂一次私网判定（metalink.DialGuard）：
//   - 静态 CheckURL 只能判「地址字面量」，域名留给解析器；
//   - 拨号层判定把「解析结果」也管住，且直接拨到已判定的 IP——这就是
//     DNS rebinding（TTL=0 域名：先解公网再解 127.0.0.1）的封堵点。
//
// 只用于清单/metaurl 这两条「我们自己发起的取回」；任务下载本身仍用原 client，
// 因此「从局域网 NAS 下文件」这类正常用法零影响。
func (s *Scheduler) metalinkClient() *http.Client {
	base := s.globalClient()
	if base == nil {
		base = http.DefaultClient
	}
	return metalink.GuardClient(base, &metalink.DialGuard{
		Logf: func(line string) { editLogf("[metalink] SEC-20261213 %s", line) },
	})
}
