// select.go —— BTFRAGSEL-20261211：BT/磁力任务的文件选择（勾选下载）。
//
// 手机版方案 §6.3「BT 组 · 文件列表（勾选下载）」的引擎侧实现：把 anacrolix
// 的「文件优先级」暴露成"选中/未选中"两态，并保证三件事：
//
//  1. 记录层只讲语义（Selected bool），不把 torrent.PiecePriority 泄漏给上层；
//  2. 全量取消后按 indices 选中的顺序是**幂等**的——重复调用同一集合结果一致；
//  3. 元数据未就绪（t.T.Info()==nil）时明确返回 ErrNoMetadata，绝不在
//     nil 文件表上 panic（anacrolix 的 Torrent.Files() 会解引用未初始化的
//     *[]*File，见 t.go:250 与 initFiles）。
//
// 关键引擎细节（读 v1.63.0 源码得出，不是猜的）：
//
//   - File.SetPriority 只改文件级优先级，然后对**该文件的片范围**重算
//     updatePiecePriorities；片级优先级 pieceState.priority 是一个独立字段
//     （t.go 的 downloadPiecesLocked / cancelPiecesLocked 直接读写它，
//     piece.purePriority() 会把它的值 Raise 进最终优先级）。而 AddMagnetIn
//     内部已经调过 t.T.DownloadAll() → downloadPiecesLocked 把所有片优先级
//     抬到 Normal，且**只会被 CancelPieces 降低**。
//     所以"只把文件设 None"并不能真正停掉这些片——必须配合
//     Torrent.CancelPieces(0, NumPieces) 把片级优先级清零，
//     再对选中文件 SetPriority(Normal) 让它们按文件优先级重新入队。
//     applySelection 的 resetPieces 回调就是这个 CancelPieces 的挂点。
package bt

import (
	"errors"
	"fmt"
	"sort"

	"github.com/anacrolix/torrent"
)

// ErrNoMetadata 元数据（info）尚未就绪：此时无法枚举文件，选择操作无从校验。
// 调度层在"拿到元数据之前"不会调用选择，只在恢复路径兜底判空。
var ErrNoMetadata = errors.New("BT 元数据尚未就绪，无法枚举/选择文件")

// FileInfo 种子内单个文件的只读快照 + 当前选择态（详情面板/前端勾选用）。
// JSON 键名即 RPC 契约（见 rpc.taskDetail 的 bt.files），改动需同步前端。
type FileInfo struct {
	// Index 文件在种子内的下标（0 起，与 Torrent.Files() 顺序一致）。
	// 前端勾选后回传索引集合，索引即任务级 SelectedFiles 的唯一标识。
	Index int `json:"index"`
	// Path 种子内相对路径（多文件种子带目录前缀，'/' 分隔；单文件种子为种子名）。
	Path string `json:"path"`
	// Length 文件字节数。
	Length int64 `json:"length"`
	// Completed 已完成字节（按文件字节范围统计，可能因共享边界片略早于片完成）。
	Completed int64 `json:"completed"`
	// Selected true = 当前下载该文件（文件优先级 > None）。
	Selected bool `json:"selected"`
}

// selectableFile 是 *torrent.File 的最小抽象面：选择映射逻辑只依赖这四个
// 动作，因此可以离线用 fake 断言（不构造真实 Torrent/DHT）。
//
//	SetPriority / Priority  文件优先级读写（Selected 语义的载体）
//	Length / BytesCompleted 进度口径（选择后总量统计用）
//	Path                    仅用于可诊断的错误信息
type selectableFile interface {
	SetPriority(torrent.PiecePriority)
	Priority() torrent.PiecePriority
	Length() int64
	BytesCompleted() int64
	Path() string
}

// 编译期断言：*torrent.File 满足抽象面（v1.63.0 file.go 的公开方法）。
var _ selectableFile = (*torrent.File)(nil)

// fileInfos 纯函数：文件句柄 → FileInfo 列表，按 Index 升序稳定输出。
// 顺序即索引，故显式排序一次，避免上游切片顺序变化时前端索引错位。
func fileInfos(files []selectableFile) []FileInfo {
	out := make([]FileInfo, 0, len(files))
	for i, f := range files {
		out = append(out, FileInfo{
			Index:     i,
			Path:      f.Path(),
			Length:    f.Length(),
			Completed: f.BytesCompleted(),
			Selected:  f.Priority() != torrent.PiecePriorityNone,
		})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Index < out[b].Index })
	return out
}

// normalizeSelection 校验并规范化索引集合：范围检查 + 去重 + 升序。
// 返回的集合不含重复项，便于调用方直接落盘/回显（前端重复勾选不放大状态）。
func normalizeSelection(fileCount int, indices []int) ([]int, error) {
	seen := make(map[int]struct{}, len(indices))
	out := make([]int, 0, len(indices))
	for _, idx := range indices {
		if idx < 0 || idx >= fileCount {
			if fileCount == 0 {
				return nil, fmt.Errorf("文件索引 %d 越界：该种子当前没有可选择的文件（%w）", idx, ErrNoMetadata)
			}
			return nil, fmt.Errorf("文件索引 %d 越界：有效范围 0-%d（该种子共 %d 个文件）", idx, fileCount-1, fileCount)
		}
		if _, dup := seen[idx]; dup {
			continue // 去重：重复索引不产生额外状态变化
		}
		seen[idx] = struct{}{}
		out = append(out, idx)
	}
	sort.Ints(out)
	return out, nil
}

// applySelection 纯函数：把文件优先级整体切到 indices 指定的集合。
//
// 语义（与 anacrolix 的片/文件两级优先级对齐）：
//
//	① 先校验（越界即返回错误，任务零改动——不留下"改了一半"的选择态）；
//	② 全部文件 SetPriority(None)（幂等；引擎内部 prio 未变时自己跳过重算）；
//	③ resetPieces()：清零片级优先级（Torrent.CancelPieces），否则
//	   DownloadAll 留下的 Normal 会把取消掉的文件继续下（见文件头注释）；
//	④ 选中文件 SetPriority(Normal)，其片范围据此重新入队。
//
// indices 为空 = 全部取消（引擎允许，但"一个都不下"没有意义，
// 调度层会先拒绝；此处保持语义明确，返回 nil + 全 None）。
// index 重复只生效一次。resetPieces 可为 nil（纯映射单测）。
func applySelection(files []selectableFile, indices []int, resetPieces func()) error {
	sel, err := normalizeSelection(len(files), indices)
	if err != nil {
		return err
	}
	want := make(map[int]struct{}, len(sel))
	for _, idx := range sel {
		want[idx] = struct{}{}
	}
	for _, f := range files {
		f.SetPriority(torrent.PiecePriorityNone)
	}
	if resetPieces != nil {
		resetPieces()
	}
	for i, f := range files {
		if _, ok := want[i]; ok {
			f.SetPriority(torrent.PiecePriorityNormal)
		}
	}
	return nil
}

// Files 返回种子内文件列表（稳定按索引升序）+ 当前选择态。
//
// 元数据未就绪（磁力还在找 info）时返回 nil——不 panic、不伪造列表：
// 调用方（RPC 详情）据此显示"元数据未就绪"，前端的待选集合另走
// taskDetail.selectedFiles（任务级持久化字段）。
func (t *Torrent) Files() []FileInfo {
	if t == nil || t.T == nil || t.T.Info() == nil {
		return nil
	}
	raw := t.T.Files()
	files := make([]selectableFile, len(raw))
	for i, f := range raw {
		files[i] = f
	}
	return fileInfos(files)
}

// SelectFiles 按索引集合切换下载范围：先全量取消，再把 indices 设为选中。
//
// 校验（全部先于任何状态改动）：
//   - 会话/metadata 缺失 → ErrNoMetadata；
//   - 索引越界（含负数）→ 带有效范围的可诊断错误；
//   - 重复索引 → 去重（不报错，语义为集合）；
//   - 空集合 → 允许但等于全部取消（调度层已拒绝，引擎层如实执行）。
//
// 返回错误时文件/片优先级保持调用前状态（校验先于变更）。
func (t *Torrent) SelectFiles(indices []int) error {
	if t == nil || t.T == nil {
		return ErrNoMetadata
	}
	if t.T.Info() == nil {
		return ErrNoMetadata
	}
	raw := t.T.Files()
	files := make([]selectableFile, len(raw))
	for i, f := range raw {
		files[i] = f
	}
	return applySelection(files, indices, func() {
		// 片级优先级清零：DownloadAll 留下的 Normal 只能被 CancelPieces 降下来。
		if n := t.T.NumPieces(); n > 0 {
			t.T.CancelPieces(0, n)
		}
	})
}

// SelectedTotals 按"当前选中的文件"统计总量/已完成字节。
//
// 用途（BTFRAGSEL-20261211 配套修正）：调度器的完成判定是 done >= total，
// 而 Torrent.Length()/BytesCompleted() 是全种子口径——部分选择时 done 永远
// 追不上 total，任务会一直"下载中"、做种/终态回调永不触发。选中集合已知
// 时改用本函数的口径（全部文件都选中时与 Stats() 等价）。
//
// 口径说明：File.BytesCompleted 只统计文件字节范围内的完成量（anacrolix
// fileBytesCompleted = length - bytesLeft，bytesLeft 按文件偏移裁剪），
// 因此逐文件求和不会重复计数，done <= total 恒成立。
func (t *Torrent) SelectedTotals() (total, done int64) {
	if t == nil || t.T == nil || t.T.Info() == nil {
		return 0, 0
	}
	for _, f := range t.T.Files() {
		if f.Priority() == torrent.PiecePriorityNone {
			continue
		}
		total += f.Length()
		done += f.BytesCompleted()
	}
	return total, done
}
