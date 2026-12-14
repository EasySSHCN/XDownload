// scheduler_bt_select.go —— BTFRAGSEL-20261211：BT/磁力任务的文件选择下载
// （手机版方案 §6.3「BT 组 · 文件列表（勾选下载）」的调度层实现）。
//
// 时序（两条路径，均以"任务零改动"为前提做失败前置校验）：
//
//	A. 会话已在（任务本轮回合已拿到元数据，t.bt != nil）：
//	   校验 → s.bt.SelectFiles（引擎立即重排片优先级）→ 落盘 SelectedFiles → Flush。
//	   下载不中断：anacrolix 的取消只是撤掉片请求，已下载的数据保留。
//
//	B. 会话不在（还在找元数据 / paused / 重启后未 Start）：
//	   校验 → 只落盘 SelectedFiles → Flush。
//	   真正的应用发生在 runBTTask 的"元数据就绪"处（唯一的应用点），
//	   因此"先勾选、后拿到元数据""勾选后暂停再继续""重启后恢复"三条链路
//	   走的是同一段代码，不会出现口径分叉。
//
// 与 UpdateTask（scheduler_edit.go）的边界：UpdateTask 对 BT 任务一律拒绝
// （ErrEditBT，链接/头/代理对 BT 无意义）；本文件是反过来的——只服务 BT
// 任务的文件集合，非 BT 任务返回 ErrSelectNotBT。
package scheduler

import (
	"errors"
	"fmt"
	"sort"
)

// ErrSelectNotBT 非 BT/磁力任务不支持文件选择（与 ErrEditBT 同款语义：
// 可用 errors.Is 判定，消息本身带诊断信息）。
var ErrSelectNotBT = errors.New("仅 BT/磁力任务支持文件选择（HTTP/HLS 任务没有文件列表）")

// ErrSelectEmpty 空选择集合：语义上等于"一个文件都不下"，引擎允许但无意义。
// 调度层拒绝写入（详情面板至少要留一个勾选项，否则用户看到的是永不完成的任务）。
var ErrSelectEmpty = errors.New("文件选择不能为空：至少要保留一个文件（全部取消会让任务永远无法完成）")

// ErrSelectFinished 终态任务（done/error）的文件选择请求（REVIEW-P2-20261211）。
//
// 为什么必须报错而不是静默落盘：终态任务的 runBTTask 已经退出，"元数据就绪
// 处应用选择"这个唯一应用点不会再执行，落盘只会在磁盘上留下一个永不生效的
// 集合——用户看到勾选变了、进度却不变，是典型的"假装成功"。
// 需要改选择时先 Start（点「继续」）让任务重新进入运行态，再勾选。
var ErrSelectFinished = errors.New("任务已结束（done/error），不能再修改文件选择：请先点「继续」重新开始任务")

// SelectBTFiles 设置 BT/磁力任务的文件选择集合（BTFRAGSEL-20261211）。
//
// indices 语义：文件索引集合（0 起，对应 bt.FileInfo.Index / 详情面板
// bt.files[i].index）。重复索引自动去重，无序自动升序。
// nil / 空集合一律拒绝（ErrSelectEmpty）——那是"全部取消"的等价形态，而
// "全选"在任务模型里对应 SelectedFiles == nil，只由"从未选择过"产生，
// 不由本 API 写入：避免前端一次误点把任务变成"永不完成"。
//
// 校验顺序（任一失败 → 任务零改动，不落盘不动引擎）：
//  1. 任务存在；
//  2. 是 BT/磁力任务（isBTTask，与 runBTTask/Start/Remove 同一判定口径）；
//  3. 非终态（done/error → ErrSelectFinished，见该哨兵的注释）；
//  4. 集合非空；
//  5. 索引非负（上界只有在任务运行中、会话已就绪、文件表可枚举时才能校验——
//     元数据未就绪时无从得知文件数，越界留给"应用期"兜底：运行中由
//     bt.Torrent.SelectFiles 直接返回带有效范围的错误；未运行时下一次 Start
//     在 runBTTask 里应用到引擎，失败则记日志并保持全选）。
func (s *Scheduler) SelectBTFiles(gid string, indices []int) error {
	s.mu.Lock()
	t := s.tasks[gid]
	s.mu.Unlock()
	if t == nil {
		return fmt.Errorf("任务 %s 不存在", gid)
	}
	if !isBTTask(t) {
		return ErrSelectNotBT
	}
	// REVIEW-P2-20261211：终态任务明确报错，不再静默落盘（落盘永不生效）。
	// paused 不在此列——暂停任务的 runDone 已关闭，下一次 Start 会重新走到
	// runBTTask 的"元数据就绪"应用点，落盘是有效的。
	if t.State == StateDone || t.State == StateError {
		return fmt.Errorf("%w（gid=%s, status=%s）", ErrSelectFinished, gid, t.State)
	}
	if len(indices) == 0 {
		return ErrSelectEmpty
	}

	// 校验：非负 + 去重 + 升序（与 bt.normalizeSelection 同口径，但不依赖
	// 文件表，故此处只做"能离线判定"的部分）。
	sel := make([]int, 0, len(indices))
	seen := make(map[int]struct{}, len(indices))
	for _, idx := range indices {
		if idx < 0 {
			return fmt.Errorf("文件索引 %d 非法：索引不能为负数（0 起）", idx)
		}
		if _, dup := seen[idx]; dup {
			continue
		}
		seen[idx] = struct{}{}
		sel = append(sel, idx)
	}
	sort.Ints(sel) // 升序：落盘/回显顺序确定，前端 diff 不掉项

	// 会话已就绪**且任务确实在跑** → 立即应用到引擎（先于落盘：引擎拒绝时
	// 任务零改动）。
	//
	// 为什么用状态门而不是"会话存在"门：BT 完成后 runBTTask 只是 return，
	// t.cancel 不会被清（既有行为，Start 的 "already running" 判定即依赖它），
	// 而"完成即停"分支已经 Drop 过该 torrent——对它再调
	// CancelPieces/SetPriority 会触碰已关闭的存储。done/error 已在上面以
	// ErrSelectFinished 拒绝；paused 只落盘，等下一次 Start 在 runBTTask 的
	// "元数据就绪"处统一应用。
	//
	// 读 t.bt 与运行 goroutine 的写入是既有约定（RPC 侧一路只读，与
	// taskDetail 读 BTSession() 同款）；nil = 本回合还没有会话。
	if t.State == StateRunning || t.State == StateProbing {
		if session := t.BTSession(); session != nil {
			if err := session.SelectFiles(sel); err != nil {
				return err // 越界等引擎侧拒绝：不透传落盘，任务保持原样
			}
		}
	}

	t.SetSelectedFiles(sel)
	s.persist(t)
	s.store.Flush() // 与 Pause/Remove 同款：用户显式操作立即落盘，不等 5s 节拍
	return nil
}

// SelectedFilesOf 返回任务当前的文件选择集合副本（RPC 详情面板/测试用）。
// nil = 全选；非 BT 任务同样返回 nil（没有"文件选择"这个概念）。
func (s *Scheduler) SelectedFilesOf(gid string) []int {
	s.mu.Lock()
	t := s.tasks[gid]
	s.mu.Unlock()
	if t == nil {
		return nil
	}
	return t.SelectedFilesSnapshot()
}
