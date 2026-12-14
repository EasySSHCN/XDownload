package persist

// C3-20261213 状态文件硬化（LEAD 裁定：保持 JSON 快照，加四条硬化）。
// 1) 原子写：tmp → fsync(file) → rename → fsync(dir)；禁止直接覆盖写。
// 2) schemaVersion：低版本读入即迁移（下次 flush 落新格式），高版本拒绝启动。
// 3) 有界备份：保留最近 backupKeep 份可用快照，主文件损坏时自动回退。
// 4) 决策点写入手册 §3.2：多实例共享状态或任务数 >10^4 时再评估 SQLite。
//
// 事实依据（2026-12-13 核实）：原实现仅 tmp+rename、无 fsync、无版本号、
// 无备份，且 load() 解析失败时静默当成"无任务"——断电得到半个 JSON 时
// 表现为任务全部消失。本文件是唯一的写盘/读盘实现点。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// SnapshotSchemaVersion 当前快照格式版本。v1 = 旧的无版本数组（仍在读取侧兼容）。
	SnapshotSchemaVersion = 2
	// backupKeep 保留的可用备份份数（bak1 最新）。
	backupKeep = 3
)

// snapshotFile 是 v2 之后的落盘形态：带版本号的 envelope，便于迁移与拒绝。
type snapshotFile struct {
	SchemaVersion int        `json:"schemaVersion"`
	Rows          []*TaskRow `json:"rows"`
}

// ErrSchemaTooNew 表示状态文件由更高版本程序写入，必须拒绝启动以免写坏数据。
var ErrSchemaTooNew = errors.New("snapshot schema too new")

// decodeSnapshot 解析快照，兼容 v1（裸数组）与 v2（envelope）。
// 返回 rows 与检测到的版本号；不修改磁盘。
func decodeSnapshot(b []byte) ([]*TaskRow, int, error) {
	// 外部工具（PowerShell Set-Content、记事本）常写入 UTF-8 BOM；不剥会解析失败，
	// 表现为"状态文件存在但任务全部消失"（config.Load 早已按同口径处理 BOM）。
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 {
		return nil, 0, errors.New("empty snapshot")
	}
	if trimmed[0] == '[' {
		var rows []*TaskRow
		if err := json.Unmarshal(trimmed, &rows); err != nil {
			return nil, 0, err
		}
		return rows, 1, nil
	}
	var sf snapshotFile
	if err := json.Unmarshal(trimmed, &sf); err != nil {
		return nil, 0, err
	}
	if sf.SchemaVersion <= 0 {
		return nil, 0, errors.New("snapshot missing schemaVersion")
	}
	return sf.Rows, sf.SchemaVersion, nil
}

// atomicWriteFile 原子落盘：同目录 tmp → fsync → rename → fsync(dir)。
// Windows 上 os.Open(dir) 通常失败（目录不能以文件句柄打开），此时跳过
// 目录 fsync——rename 本身已是原子替换，文件内容已 fsync。
func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if perm != 0 {
		_ = os.Chmod(tmp, perm)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// readSnapshotChain 依次尝试主文件与备份（bak1..bakN），返回首个可解析结果。
// 主文件损坏时回退到最近一份可用备份；全部不可用则视为全新安装（rows 为空）。
//
// RV-20261213 F5：区分两种"读不到"——
//   - 文件全都不存在（全新安装）：正常，不算降级；
//   - 文件存在却全部解析失败：置 loadDegraded（LoadDegraded() 可读），上层打
//     警告并保留现场，避免"任务集体消失"被静默当成"空集"。
func (s *Store) readSnapshotChain() (rows []*TaskRow, version int, from string, err error) {
	candidates := []string{s.file()}
	for i := 1; i <= backupKeep; i++ {
		candidates = append(candidates, s.backupFile(i))
	}
	var firstErr error
	// RV-20261213 F5：第一个"读到了字节却不可用"的错误（解析失败或非"不存在"的
	// 读取错误）。它与 firstErr 分开记，避免"主文件根本不存在 + 备份损坏"时
	// firstErr=ErrNotExist 把真实损坏原因掩盖掉。
	var unreadableErr error
	for _, p := range candidates {
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			if firstErr == nil {
				firstErr = rerr
			}
			if !os.IsNotExist(rerr) && unreadableErr == nil {
				unreadableErr = rerr
			}
			continue
		}
		rs, ver, derr := decodeSnapshot(b)
		if derr != nil {
			if unreadableErr == nil {
				unreadableErr = derr
			}
			if firstErr == nil {
				firstErr = derr
			}
			continue
		}
		if ver > SnapshotSchemaVersion {
			// RV-20261213 F5：升级后才可读——本程序不写、不迁移、不覆盖该文件
			// （拒绝启动而不是写坏数据，复审确认此语义正确，保持不变）。
			// 降级用户的逃生口：`--config <新目录>\config.json`（main.go:160 已注册该
			// flag），且该 config.json 里把 download.cache_dir 指向新目录——只给
			// --config 而不改 cache_dir 时状态库仍在 <dataDir>\db，逃生无效
			// （scheduler.NewWithCfg 以 cacheDir 优先，见 cmd/XDownload/main.go:256/264）。
			return nil, ver, p, fmt.Errorf("%w: 状态文件 %s 版本 %d 高于本程序支持的 %d，请升级 XDownload 后再启动（拒绝启动以免写坏数据）",
				ErrSchemaTooNew, p, ver, SnapshotSchemaVersion)
		}
		return rs, ver, p, nil
	}
	if unreadableErr != nil {
		// RV-20261213 F5：全链不可解析——记错误原因 + 置降级标记（rows 为空 ≠ 无任务）。
		s.lastErr = unreadableErr
		s.loadDegraded = true
	} else if firstErr != nil && !os.IsNotExist(firstErr) {
		s.lastErr = firstErr
	}
	return nil, SnapshotSchemaVersion, "", nil
}

// backupFile 返回第 i 份备份路径（i=1 为最新）。
func (s *Store) backupFile(i int) string {
	return filepath.Join(s.dir, fmt.Sprintf("tasks.json.bak%d", i))
}

// rotateBackups 在覆盖主文件前，把当前**可解析**的主文件推进到 bak1，
// 旧备份顺延；损坏的主文件不进入备份链（避免把坏数据当"上一版"）。
func (s *Store) rotateBackups() {
	b, err := os.ReadFile(s.file())
	if err != nil {
		return
	}
	if _, _, derr := decodeSnapshot(b); derr != nil {
		return
	}
	for i := backupKeep; i > 1; i-- {
		_ = os.Rename(s.backupFile(i-1), s.backupFile(i))
	}
	_ = atomicWriteFile(s.backupFile(1), b, 0o644)
}
