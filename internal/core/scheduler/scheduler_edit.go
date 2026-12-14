package scheduler

// scheduler_edit.go —— R-20261205-017「任务下载途中编辑链接/请求头/代理，
// 进度不丢失」的调度器侧实现。
//
// 能力分两块：
//
//  1. UpdateTask：把一次编辑拆成"校验 → 暂停并等待落地 → 整体替换字段 →
//     落盘 → 恢复"。进度不丢的根因不在本文件，而在既有 resume 链路：
//     segmenter 的分片位图（Task.Segments）持久化在任务行里，重启运行只是
//     拿同一份位图继续——本文件要做的是保证"替换字段时运行 goroutine 已经
//     退出"，否则旧 goroutine 会拿旧 URIs/Header 继续写同一批分片，并与新
//     goroutine 争同一段偏移（重复写 + 位图回退）。
//
//  2. clientFor：任务级代理。无代理时直接返回现役全局 client（指针相等，
//     与引入前零行为差异）；有代理时按"全局 net 配置副本 + Proxy"构建并
//     缓存（最多 maxProxyClients 个，超出按插入序淘汰最旧）。

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"

	"github.com/xdownload/xdownload/internal/config"
	"github.com/xdownload/xdownload/internal/core/multiuri"
	"github.com/xdownload/xdownload/internal/core/segmenter"
	"github.com/xdownload/xdownload/internal/core/tlsfp"
	"golang.org/x/net/http/httpguts"
)

const (
	// editPauseTimeout 是"暂停必须落地"的等待上限。取 2s：segmenter 的
	// Download 在 ctx 取消后立即关闭在途请求并返回，实测（本地/回环）都是
	// 毫秒级；2s 只兜住极端情况（大量连接同时收尾），绝不长阻塞 RPC。
	editPauseTimeout = 2 * time.Second
	// editPauseGrace 是超时后的宽限：再等一小段确认 goroutine 是否已退。
	// 已退 → 回滚并重新拉起原状态；仍未退 → 保持 paused（唯一安全态），
	// 避免"回滚成 running 但没人跑"或"两个 goroutine 抢同一文件"。
	editPauseGrace = 500 * time.Millisecond

	// maxProxyClients 任务级代理 client 缓存上限（超出按插入序淘汰）。
	maxProxyClients = 8
)

// 编辑态错误（可被上层用 errors.Is 判定，消息本身也带诊断信息）。
var (
	// ErrEditDone 终态任务不可编辑。
	ErrEditDone = errors.New("已完成任务不可编辑")
	// ErrEditBT BT/磁力任务不支持运行期编辑（元数据/分片模型与 HTTP 引擎不同）。
	ErrEditBT = errors.New("BT/磁力任务不支持编辑（仅 HTTP/HLS 任务可改链接、请求头与代理）")
)

// EditPatch 一次任务编辑的补丁（R-20261205-017）。零值字段 = 不改：
//
//	URIs   nil/空 = 不改链接（"只改头/代理"是合法用法，不视为清空——任务
//	       不可能没有链接）；非空 = 整体替换源集合。
//	Header nil = 不改；非 nil = 以现有头为基底合并，值为空串的键表示删除该头；
//	       非 nil 且为空 map = 清空全部任务头。
//	Proxy  空串 = 清除任务级代理（回落到全局 net.proxy）；非空 = 整体替换。
//	       若调用方想"只改链接/头、保留现有代理"，需显式传回当前代理值
//	       （RPC 层用 Scheduler.ProxyOf 取值填充，见 internal/rpc）。
//	out（文件名）不在补丁范围内：改名会与已写文件/位图错位。
type EditPatch struct {
	URIs   []string
	Header map[string]string
	Proxy  string
}

// editableSchemes 允许的 URI scheme（BT 之外的下载协议）。
var editableSchemes = map[string]bool{
	"http": true, "https": true, "ftp": true, "file": true,
}

// proxySchemes 允许的代理 scheme（http.ProxyURL 支持；socks5 由
// net/http 的 Transport 内建支持走上游拨号）。
var proxySchemes = map[string]bool{
	"http": true, "https": true, "socks5": true, "socks5h": true,
}

// UpdateTask 在下载途中替换任务的链接/请求头/任务级代理，并保持已完成分片
// 不重下（R-20261205-017）。
//
// 时序（每步都以"任务零改动"为前提做失败回退）：
//
//	① 状态门：只允许 running/probing/paused/error；done → ErrEditDone。
//	② 校验：URIs（逐条 url.Parse + scheme 白名单 + 拒绝 magnet）、Header
//	   （httpguts 头名/头值口径 + canonical 化）、Proxy（scheme 白名单）。
//	   校验全部在暂停之前完成——非法输入绝不打断正在跑的任务。
//	③ 活跃态（running/probing）：Pause（既有实现：cancel + State=paused +
//	   立即落盘），然后等本次运行的 runDone 关闭（≤ editPauseTimeout）。
//	   超时 → 回滚：宽限 editPauseGrace 后确认 goroutine 已退则恢复原状态并
//	   重新拉起；仍未退则保持 paused 并返回错误（唯一安全的中间态）。
//	④ 应用：URIs/Proxy/Header 整体替换；URIs 变了就重建源池（旧源仍在
//	   新集合里时保留 indexhub 发现的 suggested 镜像，源集合整体换了则丢弃
//	   ——旧镜像对应的是旧文件，混进来会写错字节）。
//	⑤ persist + Flush（位图/新链接/新头/新代理一次落盘，崩溃窗口不留半态）。
//	⑥ 恢复：原 running/probing → Start（原地续跑位图）；原 error → 清掉
//	   失败原因后 Start（"改完自动重试"语义）；原 paused → 保持 paused，
//	   不自动启动（用户点继续才算数）。
func (s *Scheduler) UpdateTask(gid string, p EditPatch) error {
	s.mu.Lock()
	t := s.tasks[gid]
	s.mu.Unlock()
	if t == nil {
		return fmt.Errorf("任务 %s 不存在", gid)
	}

	// ① 状态门
	switch t.State {
	case StateDone:
		return ErrEditDone
	case StateRunning, StateProbing, StatePaused, StateError:
		// 可编辑（前两态走"暂停等待落地"，后两态无运行实例）
	default:
		return fmt.Errorf("任务 %s 当前状态 %s 不可编辑（仅 running/paused/error）", gid, t.State)
	}
	if isBTTask(t) {
		return ErrEditBT
	}

	// ② 校验（全部先于任何状态改动；任一项失败 → 任务零改动）
	newURIs, err := validateEditURIs(p.URIs)
	if err != nil {
		return err
	}
	newHeader, err := normalizeEditHeader(p.Header)
	if err != nil {
		return err
	}
	headerSet := p.Header != nil
	proxy, err := normalizeEditProxy(p.Proxy)
	if err != nil {
		return err
	}

	orig := t.State

	// ③ 活跃态：先暂停并等运行 goroutine 落地
	if orig == StateRunning || orig == StateProbing {
		s.mu.Lock()
		runDone := t.runDone
		s.mu.Unlock()
		if err := s.Pause(gid); err != nil {
			return fmt.Errorf("暂停任务失败: %w", err)
		}
		if !waitRunDone(runDone, editPauseTimeout) {
			return s.rollbackEdit(t, orig, runDone)
		}
		// 竞态兜底：暂停与"刚好下载完成"撞车时，运行 goroutine 可能已把任务
		// 写成 done（Pause 的 State=paused 也可能反过来覆盖它）。等待落地后
		// 再看一眼——已成终态就按终态规则拒绝，不给"已完成任务改链接"开口子。
		if t.State == StateDone {
			return ErrEditDone
		}
	}

	// ④ 应用（此时无运行 goroutine，字段写入不与其他 goroutine 并发）
	if len(newURIs) > 0 && !sameURISet(t.URIs, newURIs) {
		keepSuggested := sharesURI(t.URIs, newURIs)
		var suggested []string
		if keepSuggested && t.pool != nil {
			suggested = t.pool.PickSuggested()
		}
		// NewPool（非 NewPoolStatic）：与创建入口同一路径，GitHub/HF 族仍
		// 自动做镜像加速；非命中域零行为。
		t.pool = multiuri.NewPool(newURIs)
		if len(suggested) > 0 {
			t.pool.AddSuggested(suggested)
		}
		t.URIs = newURIs
	}
	if headerSet {
		if len(p.Header) == 0 {
			t.Header = nil // 显式空 map = 清空全部任务头
		} else {
			t.Header = mergeEditHeader(t.Header, newHeader)
		}
	}
	t.Proxy = proxy

	// ⑤ 落盘（位图 + 新配置同一次写）
	s.persist(t)
	s.store.Flush()

	// ⑥ 恢复运行
	switch orig {
	case StateRunning, StateProbing:
		t.ErrMsg = ""
		t.StatusText = ""
		// RV-20261213（复审 F2）：Start 现在对"运行槽已被占用"返回
		// ErrAlreadyStarting。本路径刚 Pause + waitRunDone 过，正常情况下槽是
		// 空的；若并发 RPC Start 抢先拿到槽，任务其实已在跑——正是本步骤要的
		// 终态，按成功处理，不让并发把编辑判成失败。
		if err := s.Start(gid); err != nil && !errors.Is(err, ErrAlreadyStarting) {
			return fmt.Errorf("编辑已生效但恢复运行失败: %w", err)
		}
	case StateError:
		// 错误任务：本次编辑即为"修正配置后重试"，清掉上次失败原因。
		// REVIEW-FIX-20261211：旧实现在自然结束后 t.cancel 仍非 nil（全仓只有
		// Pause 清零），直接 Start 会被 "already running" 门短路 → 假成功。
		// RV-20261213：槽清空已下移到运行 goroutine 退出处（endRun），自然结束
		// 的任务不再占槽；这里保留 Pause→Start 两步（幂等、顺带落盘 paused），
		// 与 RPC 既有"重试 = Pause→Start"口径一致。
		t.ErrMsg = ""
		t.StatusText = ""
		if err := s.Pause(gid); err != nil {
			return fmt.Errorf("编辑已生效但重试前复位失败: %w", err)
		}
		if err := s.Start(gid); err != nil && !errors.Is(err, ErrAlreadyStarting) {
			return fmt.Errorf("编辑已生效但重试启动失败: %w", err)
		}
	case StatePaused:
		// 保持 paused：不自动启动。
	}
	return nil
}

// rollbackEdit 暂停未在 editPauseTimeout 内落地时的回滚（R-20261205-017）。
//
// 首选"恢复原状态并继续运行"（契约要求）；但只有在确认运行 goroutine 已经
// 退出（runDone 关闭）时才敢重新 Start——否则会与旧 goroutine 并发写同一
// 文件、位图互相覆盖。确认不了就保持 paused：进度已落盘、用户点继续即可，
// 比"两个下载器抢同一文件"安全得多。
func (s *Scheduler) rollbackEdit(t *Task, orig TaskState, runDone chan struct{}) error {
	if !waitRunDone(runDone, editPauseGrace) {
		return fmt.Errorf("任务 %s 暂停未在 %s 内落地（在途请求仍在收尾），已保持暂停状态，请稍后重试编辑",
			t.ID, editPauseTimeout)
	}
	t.State = orig
	t.resume() // 恢复计时（Pause 冻结了 finished）
	s.persist(t)
	s.store.Flush()
	if err := s.Start(t.ID); err != nil && !errors.Is(err, ErrAlreadyStarting) {
		return fmt.Errorf("任务 %s 暂停未落地且回滚启动失败: %w（任务已置为 paused）", t.ID, err)
	}
	return fmt.Errorf("任务 %s 暂停未在 %s 内落地，已回滚并继续以原配置运行（本次未修改任何字段）",
		t.ID, editPauseTimeout)
}

// ProxyOf 返回任务当前的任务级代理（空 = 全局）。RPC 层在"未提供 proxy 字段"
// 时用它回填，从而区分"不改代理"与"清除代理（显式传空串）"。
func (s *Scheduler) ProxyOf(gid string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.tasks[gid]; t != nil {
		return t.Proxy
	}
	return ""
}

// ---- 校验与规范化 ----

// validateEditURIs 校验并返回新的源集合；nil/空输入表示"不改链接"（返回 nil）。
func validateEditURIs(uris []string) ([]string, error) {
	if len(uris) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(uris))
	seen := make(map[string]bool, len(uris))
	for i, raw := range uris {
		u := strings.TrimSpace(raw)
		if u == "" {
			return nil, fmt.Errorf("第 %d 条链接为空", i+1)
		}
		if strings.HasPrefix(strings.ToLower(u), "magnet:") {
			return nil, fmt.Errorf("第 %d 条链接是磁力链接：不支持编辑为磁力/BT 任务（仅 http/https/ftp/file）", i+1)
		}
		parsed, err := url.Parse(u)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条链接无法解析（%s）: %v", i+1, u, err)
		}
		if !editableSchemes[strings.ToLower(parsed.Scheme)] {
			return nil, fmt.Errorf("第 %d 条链接的协议 %q 不受支持（仅 http/https/ftp/file）: %s",
				i+1, parsed.Scheme, u)
		}
		// file:// 只需 scheme 合法；http(s)/ftp 必须有主机。
		if parsed.Scheme != "file" && parsed.Host == "" {
			return nil, fmt.Errorf("第 %d 条链接缺少主机名: %s", i+1, u)
		}
		if seen[u] {
			continue // 去重（同一链接重复出现无意义，且会让源池出现同键两条）
		}
		seen[u] = true
		out = append(out, u)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("链接列表为空")
	}
	return out, nil
}

// normalizeEditHeader 校验并规范化请求头补丁（R-20261205-017）。
//
// 校验口径与 RPC 的 buildTaskOpts 一致（httpguts：RFC 9110 token / 可见字节），
// 区别是**严格**：addUri 对非法头宽容丢弃（AriaNg 兼容），而编辑是用户显式
// 提交的一次变更，非法头必须报错——否则"编辑成功但头没生效"无从排查，更
// 危险的是换行值会在 net/http 传输层把每个请求打成非法请求（头注入面）。
//
// 返回规范化（canonical 键名）后的补丁；值为空串的键表示"删除该头"。
// 入参 nil 不在本函数职责内（nil = 不改，调用方先判）。
func normalizeEditHeader(in map[string]string) (map[string]string, error) {
	if len(in) == 0 {
		return nil, nil // 显式空 map = 清空（调用方语义）
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		name := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		if name == "" {
			return nil, fmt.Errorf("请求头名为空")
		}
		if !httpguts.ValidHeaderFieldName(name) {
			return nil, fmt.Errorf("非法请求头名 %q", k)
		}
		if !httpguts.ValidHeaderFieldValue(val) {
			return nil, fmt.Errorf("请求头 %s 的值非法（含控制字符/换行）", name)
		}
		canonical := textproto.CanonicalMIMEHeaderKey(name)
		if canonical == "" {
			return nil, fmt.Errorf("非法请求头名 %q", k)
		}
		out[canonical] = val
	}
	return out, nil
}

// mergeEditHeader 以现有任务头为基底合并补丁：值为空串的键删除，其余覆盖。
// 合并后为空 → 返回 nil（与"无任务头"同语义，探测/分片零注入）。
func mergeEditHeader(current, patch map[string]string) map[string]string {
	merged := make(map[string]string, len(current)+len(patch))
	for k, v := range current {
		merged[k] = v
	}
	for k, v := range patch {
		if v == "" {
			delete(merged, k)
			continue
		}
		merged[k] = v
	}
	if len(merged) == 0 {
		return nil
	}
	return merged
}

// normalizeEditProxy 校验任务级代理地址；空串 = 清除（回落全局）。
func normalizeEditProxy(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	u, err := url.Parse(p)
	if err != nil {
		return "", fmt.Errorf("代理地址无法解析（%s）: %v", p, err)
	}
	if !proxySchemes[strings.ToLower(u.Scheme)] {
		return "", fmt.Errorf("代理协议 %q 不受支持（仅 http/https/socks5/socks5h）: %s", u.Scheme, p)
	}
	if u.Host == "" {
		return "", fmt.Errorf("代理地址缺少 host:port: %s", p)
	}
	return p, nil
}

// ---- 小工具 ----

// isBTTask 判定任务是否 BT/磁力（编辑一律拒绝）。
func isBTTask(t *Task) bool {
	if len(t.URIs) == 0 {
		return false
	}
	return strings.HasPrefix(strings.ToLower(t.URIs[0]), "magnet:")
}

// sameURISet 判定两个源集合是否等价（顺序无关、逐条精确匹配）。
func sameURISet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	count := make(map[string]int, len(a))
	for _, u := range a {
		count[u]++
	}
	for _, u := range b {
		if count[u] == 0 {
			return false
		}
		count[u]--
	}
	return true
}

// sharesURI 判定两个源集合是否有交集（决定重建源池时是否保留旧 suggested
// 镜像：有交集说明还是同一个下载目标，镜像大概率可用）。
func sharesURI(a, b []string) bool {
	set := make(map[string]bool, len(a))
	for _, u := range a {
		set[u] = true
	}
	for _, u := range b {
		if set[u] {
			return true
		}
	}
	return false
}

// waitRunDone 等待一次运行的 goroutine 退出（runDone 关闭）。ch 为 nil
// （从无运行实例：paused/done/error/重启恢复的任务）时立即返回 true。
func waitRunDone(ch chan struct{}, d time.Duration) bool {
	if ch == nil {
		return true
	}
	select {
	case <-ch:
		return true
	default:
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ch:
		return true
	case <-timer.C:
		return false
	}
}

// ---- 任务级传输客户端 ----

// clientFor 返回任务应使用的 HTTP 客户端（R-20261205-017）。
//
//   - 无任务级代理（t 为 nil 或 t.Proxy 为空）→ 直接返回现役全局 client。
//     两者同一指针，行为/连接池/指纹与引入前逐字段相同（零差异）。
//   - 有任务级代理 → 按"全局 net 配置副本 + 该代理"构建并缓存；同代理复用
//     同一 client（连接池共享），缓存最多 maxProxyClients 个，按插入序淘汰。
//
// 构建点说明（重要）：全局 net.proxy 目前并未进入传输层——segmenter
// .NewHTTPClientWithNet 只把 NetCfg 交给 tlsfp.Build，而 tlsfp 只认
// Options.Proxy（cfg.Proxy 字段未被消费）。因此任务级代理必须走
// tlsfp.Build(cfg, Options{Proxy: ...})，否则"看起来设置了代理、实际直连"。
// 这里与 segmenter.NewHTTPClientWithNet 用同一个构建函数与同一份 NetCfg
// 副本，仅补上 Options.Proxy。
func (s *Scheduler) clientFor(t *Task) *http.Client {
	if t == nil || strings.TrimSpace(t.Proxy) == "" {
		return s.globalClient()
	}
	proxy := strings.TrimSpace(t.Proxy)
	if c := s.cachedProxyClient(proxy); c != nil {
		return c
	}
	c, err := s.buildTaskClient(proxy)
	if err != nil {
		// 代理非法（RPC 侧已校验，此处只兜直接调用方）：退回全局 client，
		// 让任务以"代理连通性/配置错误"以外的真实原因继续，并留可诊断日志。
		editLogf("任务代理 %q 构建失败，退回全局传输客户端: %v", proxy, err)
		return s.globalClient()
	}
	s.storeProxyClient(proxy, c)
	return c
}

// globalClient 读现役全局 client（与 SetNetClient 的写入加同一把锁）。
func (s *Scheduler) globalClient() *http.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

// cachedProxyClient 查缓存（key = netGen|proxy，全局传输配置变更后自然失效）。
func (s *Scheduler) cachedProxyClient(proxy string) *http.Client {
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	if s.proxyClients == nil {
		return nil
	}
	return s.proxyClients[fmt.Sprintf("%d|%s", s.netGen, proxy)]
}

// storeProxyClient 写入缓存并按插入序淘汰最旧（上限 maxProxyClients）。
func (s *Scheduler) storeProxyClient(proxy string, c *http.Client) {
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	if s.proxyClients == nil {
		s.proxyClients = make(map[string]*http.Client, maxProxyClients)
	}
	key := fmt.Sprintf("%d|%s", s.netGen, proxy)
	if _, ok := s.proxyClients[key]; ok {
		return
	}
	for len(s.proxyOrder) >= maxProxyClients {
		old := s.proxyOrder[0]
		s.proxyOrder = s.proxyOrder[1:]
		delete(s.proxyClients, old)
	}
	s.proxyClients[key] = c
	s.proxyOrder = append(s.proxyOrder, key)
}

// buildTaskClient 以全局 net 配置副本 + 指定代理构建客户端。
// 指纹非法时回落原生 go 栈（与 tlsfp.NewClientCompat 同兜底口径），
// 保证"代理改坏了不至于让任务连传输层都起不来"。
//
// 已知边界：segmenter.NewHTTPClientWithNet 里挂的 HTTP/3（h3.Wrap，
// R-20261205-016 GD-13）在本路径不生效——h3 包装在 segmenter 侧，而代理
// 必须经 tlsfp.Options.Proxy 注入；QUIC/HTTP3 本身也没有 CONNECT 隧道语义，
// 代理任务走 H1/H2 是正确取舍（未设代理的任务仍走全局 client，HTTP3 照旧）。
func (s *Scheduler) buildTaskClient(proxy string) (*http.Client, error) {
	u, err := url.Parse(proxy)
	if err != nil {
		return nil, err
	}
	if u.Host == "" {
		return nil, fmt.Errorf("代理缺少 host:port")
	}
	var cfg config.NetCfg
	if n := segmenter.NetConfig(); n != nil {
		cfg = *n
	} else {
		cfg = config.NetCfg{VerifyTLS: true} // 未注入进程级配置：沿用默认校验语义
	}
	cfg.Proxy = proxy // 记录语义（构建实际走 Options.Proxy，见方法注释）
	opt := tlsfp.Options{Proxy: http.ProxyURL(u)}
	rt, err := tlsfp.Build(cfg, opt)
	if err != nil {
		cfg.TLSFingerprint = tlsfp.Go
		if rt2, err2 := tlsfp.Build(cfg, opt); err2 == nil {
			rt = rt2
		} else {
			return nil, err
		}
	}
	return &http.Client{Transport: rt}, nil
}

// editLogf 日志挂点（默认 log.Printf；测试可替换以避免噪音）。
var editLogf = log.Printf
