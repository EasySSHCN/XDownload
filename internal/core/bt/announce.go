// announce.go —— W-13 v2 S2b2：tracker 实时 announce 观测面（聚合口径）。
//
// 上游约束（S2b 文档实证）：本仓库 anacrolix/torrent 版本的 torrent.Torrent
// 没有 per-tracker announce 状态 API（go doc 仅有 AddTrackers/ModifyTrackers/
// AnnounceToDht）。本文件不伪造 per-tracker 数据：对外输出的是**任务级聚合
// 观测**映射到 tracker 列表每个条目，状态语义如下（与 v2 TrackerState 闭集
// idle|working|error|disabled 一一对应）：
//
//	idle     任务会话存在、tracker 已并入，但尚无可观测的数据通道活动；
//	working  torrent 已有已连接做种/节点（Stats 聚合 >0）——代表"发现链路
//	         （tracker 并入集 + DHT/LPD/PEX）整体在产出"，**不代表**该条目
//	         自身的 announce 成功；
//	error    会话级 announce 错误（如元数据超时前的错误记录）——文本为
//	         任务级诊断，映射到每个条目（lastError）；
//	disabled 该 tracker 已被 H-53 健康度状态机移出活跃集（连续失败 ≥3），
//	         引擎不再把流量并入它——这是唯一真正 per-tracker 的判定。
//
// 真正的 per-tracker announce 结果（成功/失败时间、nextRetry）需要升级上游
// 依赖或接管 announce 调用（S5 后续）；本面在该升级前如实保持聚合口径。
package bt

import (
	"net/url"
	"strings"
)

// AnnounceEntry 单个 tracker 的聚合观测条目（enginefacade 映射为 v2 TrackerEntry）。
type AnnounceEntry struct {
	URL       string
	State     string // idle|working|error|disabled（v2 TrackerState 闭集）
	LastError string // 仅 error 态携带；任务级诊断文本
}

// announceTrackerCap 单任务 tracker 观测条目上限（与 facade detailMaxTrackers
// 同量级再收紧一层，防止异常构造的超大磁力撑爆快照）。
const announceTrackerCap = 256

// trackerURLsFromMagnet 从（可能已并入公共 tracker 的）磁力 URI 提取 tracker 列表。
// 规范化走 H-52 的 normalizeTrackerURL（scheme/host 小写、去路径尾斜杠、
// query/passkey 原样保留），去重保序，上限 announceTrackerCap。
func trackerURLsFromMagnet(magnet string) []string {
	u, err := url.Parse(strings.TrimSpace(magnet))
	if err != nil || !strings.EqualFold(u.Scheme, "magnet") {
		return nil
	}
	out := make([]string, 0, len(u.Query()["tr"]))
	seen := make(map[string]struct{}, len(out))
	for _, tr := range u.Query()["tr"] {
		key, ok := normalizeTrackerURL(tr)
		if !ok {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
		if len(out) >= announceTrackerCap {
			break
		}
	}
	return out
}

// announceEntries 纯函数状态机：输入 tracker 列表、健康度移除判定、聚合活动
// 与会话错误，输出观测面。URLs 已规范化去重（trackerURLsFromMagnet 产物）。
// isRemoved 按规范化后的 key 查询（nil = 无健康度，全部活跃）。
func announceEntries(urls []string, isRemoved func(key string) bool,
	seeds, peers int, sessionErr string, max int) []AnnounceEntry {
	if len(urls) == 0 {
		return nil
	}
	if max <= 0 || max > len(urls) {
		max = len(urls)
	}
	out := make([]AnnounceEntry, 0, max)
	for _, key := range urls {
		if len(out) >= max {
			break
		}
		entry := AnnounceEntry{URL: key}
		switch {
		case isRemoved != nil && isRemoved(key):
			entry.State = "disabled"
		case sessionErr != "":
			entry.State = "error"
			entry.LastError = sessionErr
		case seeds > 0 || peers > 0:
			entry.State = "working"
		default:
			entry.State = "idle"
		}
		out = append(out, entry)
	}
	return out
}

// setTrackers 记录本会话并入的 tracker 列表（addIn 在并入公共 tracker 后调用）。
func (t *Torrent) setTrackers(urls []string) {
	t.announceMu.Lock()
	t.trackerURLs = urls
	t.announceMu.Unlock()
}

// setAnnounceError 记录会话级 announce/发现错误文本（task 失败前的诊断）。
func (t *Torrent) setAnnounceError(msg string) {
	t.announceMu.Lock()
	t.announceErr = strings.TrimSpace(msg)
	t.announceMu.Unlock()
}

// TrackerFace 返回当前聚合观测面快照。health 由 Manager 提供（nil 安全）；
// nil 接收者返回 nil。调用方（facade task.get include=trackers）拿到的状态
// 是任务级聚合映射，不是 per-tracker announce 真值（见文件头）。
func (t *Torrent) TrackerFace(max int) []AnnounceEntry {
	if t == nil {
		return nil
	}
	t.announceMu.Lock()
	urls := append([]string(nil), t.trackerURLs...)
	serr := t.announceErr
	t.announceMu.Unlock()
	if len(urls) == 0 {
		return nil
	}
	var seeds, peers int
	if t.T != nil {
		st := t.T.Stats()
		seeds, peers = st.ConnectedSeeders, st.ActivePeers
	}
	var isRemoved func(key string) bool
	if t.mgr != nil && t.mgr.trackerHealth != nil {
		h := t.mgr.trackerHealth
		isRemoved = func(key string) bool { return h.Removed(key) }
	}
	return announceEntries(urls, isRemoved, seeds, peers, serr, max)
}
