package segmenter

// P0-CLASSIFY-20261203 终局错误分类（对照 GeZi RetryPolicy 的分类思想，Go 化实现）：
// 磁盘/权限类本地错误重试纯浪费——换连接、换时机都不可能好转，必须立即终止
// 整个任务并把真实原因呈现给用户。判据用结构化哨兵 + errors.Is，
// 绝不做错误文案字符串匹配（GeZi 踩过中英文文案变体导致判据全失效的坑）。

import (
	"errors"
	"fmt"
)

// ErrTerminal 是所有"重试不可能好转"错误的分类哨兵。
// 判定：errors.Is(err, ErrTerminal)。
var ErrTerminal = errors.New("terminal")

// Terminal 包装一个终局错误。网络错误不属于终局——网络抖动换条连接
// /换个时机就可能好，走正常退避重试；只有本地 I/O 类失败才是终局。
type Terminal struct{ Err error }

func (e *Terminal) Error() string { return e.Err.Error() }

func (e *Terminal) Unwrap() error { return e.Err }

// Is 使 errors.Is(Terminal{...}, ErrTerminal) 成立。
func (e *Terminal) Is(target error) bool { return target == ErrTerminal }

// TerminalErr 把本地写盘失败包装为终局错误，附操作上下文（操作/偏移）。
// 调用点：runSeg 的 WriteAt 失败分支。典型诱因：磁盘空间不足、权限拒绝、
// 目标文件被其他进程独占锁定、目标卷被拔出。
func TerminalErr(op string, offset int64, err error) error {
	if err == nil {
		return nil
	}
	return &Terminal{Err: fmt.Errorf("%s失败 offset=%d: %w", op, offset, err)}
}

// IsTerminal 报告 err 是否为终局错误（含解包链）。
func IsTerminal(err error) bool {
	return errors.Is(err, ErrTerminal)
}
