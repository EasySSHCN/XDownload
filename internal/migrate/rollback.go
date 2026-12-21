package migrate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Rollback restores the active new-engine store to its pre-migration state
// using the backup captured by the migrated run, archives the old migrated
// marker and writes a rolled-back state. Backups and the export directory are
// left untouched.
func Rollback(opts RollbackOptions) (*RollbackResult, error) {
	if strings.TrimSpace(opts.DataDir) == "" {
		return nil, errf(CodeFormat, StagePreflight, "DataDir required")
	}
	dataDir, err := filepath.Abs(opts.DataDir)
	if err != nil {
		return nil, errf(CodeIO, StagePreflight, "resolve data dir: %v", err)
	}
	dataDir = filepath.Clean(dataDir)
	migrationDir := strings.TrimSpace(opts.MigrationDir)
	if migrationDir == "" {
		migrationDir = filepath.Join(dataDir, "migration")
	}
	absMig, err := filepath.Abs(migrationDir)
	if err != nil {
		return nil, errf(CodeIO, StagePreflight, "resolve migration dir: %v", err)
	}
	migrationDir = filepath.Clean(absMig)
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn().UTC()

	statePath := filepath.Join(migrationDir, "state.json")
	stateRaw, err := os.ReadFile(statePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errf(CodeState, StagePreflight, "no migration state found")
		}
		return nil, errf(CodeState, StagePreflight, "read migration state: %v", err)
	}
	var st State
	if err := json.Unmarshal(stateRaw, &st); err != nil {
		return nil, errf(CodeState, StagePreflight, "parse migration state: %v", err)
	}
	if st.Schema != StateSchema || (st.Phase != PhaseMigrated && st.Phase != PhaseFailed) {
		return nil, errf(CodeState, StagePreflight, "rollback requires phase=migrated or phase=failed, got schema=%q phase=%q", st.Schema, st.Phase)
	}
	originalPhase := st.Phase

	backupRel := st.BackupDir
	if backupRel == "" {
		backupRel = filepath.ToSlash(filepath.Join("backups", st.MigrationID))
	}
	if filepath.IsAbs(backupRel) || strings.Contains(filepath.ToSlash(backupRel), "..") {
		return nil, errf(CodeRollback, StageVerify, "unsafe backup directory in state")
	}
	backupRoot := filepath.Join(migrationDir, filepath.FromSlash(backupRel))
	storePath := filepath.Join(dataDir, "db", "tasks.json")

	res := &RollbackResult{MigrationID: st.MigrationID}
	if st.PreviousStoreExisted {
		prevPath := filepath.Join(backupRoot, "active", "tasks.json")
		prevBytes, rerr := os.ReadFile(prevPath)
		if rerr != nil {
			return nil, errf(CodeRollback, StageVerify, "previous store backup missing: %v", rerr)
		}
		if got := sha256Hex(prevBytes); got != st.PreviousStoreSha256 {
			return nil, errf(CodeRollback, StageVerify, "previous store backup hash mismatch")
		}
		if werr := writeFileAtomic(storePath, prevBytes, 0o644); werr != nil {
			return nil, errf(CodeRollback, StageVerify, "restore previous store: %v", werr)
		}
		got, herr := fileSHA256(storePath)
		if herr != nil || got != st.PreviousStoreSha256 {
			return nil, errf(CodeRollback, StageVerify, "restored active store hash mismatch")
		}
		// The old pre-migration backup chain belongs to the restored store.
		res.RestoredSha256 = got
	} else if st.StoreSwitched || st.Phase == PhaseMigrated {
		if _, serr := os.Stat(storePath); serr == nil {
			got, herr := fileSHA256(storePath)
			if herr != nil {
				return nil, errf(CodeRollback, StageVerify, "hash active store: %v", herr)
			}
			if st.NewStoreSha256 != "" && got != st.NewStoreSha256 {
				return nil, errf(CodeConflictWithNew, StageVerify, "active store changed after migration; rollback left it untouched")
			}
			if rerr := os.Remove(storePath); rerr != nil {
				return nil, errf(CodeRollback, StageVerify, "remove migrated store: %v", rerr)
			}
			if _, err := os.Stat(storePath); err == nil {
				return nil, errf(CodeRollback, StageVerify, "migrated store still present after rollback")
			}
			res.RemovedStore = true
		} else if !errors.Is(serr, os.ErrNotExist) {
			return nil, errf(CodeRollback, StageVerify, "stat active store: %v", serr)
		}
	}

	// Archive the previous marker, then replace it with the rolled-back state.
	historyDir := filepath.Join(migrationDir, "history")
	historyPath := filepath.Join(historyDir, fmt.Sprintf("state-%s-%s.json", originalPhase, st.MigrationID))
	if werr := writeFileAtomic(historyPath, stateRaw, 0o644); werr != nil {
		return nil, errf(CodeRollback, StageMarker, "archive migrated marker: %v", werr)
	}
	st.Phase = PhaseRolledBack
	st.Restored = true
	st.At = now.Format(time.RFC3339Nano)
	st.AtUnix = now.Unix()
	st.Stage = ""
	st.ErrorCode = ""
	st.ErrorDetail = ""
	body, merr := json.MarshalIndent(&st, "", "  ")
	if merr != nil {
		return nil, errf(CodeRollback, StageMarker, "marshal rolled-back state: %v", merr)
	}
	if werr := writeFileAtomic(statePath, append(body, '\n'), 0o644); werr != nil {
		return nil, errf(CodeRollback, StageMarker, "write rolled-back state: %v", werr)
	}
	gotState, rerr := ReadState(migrationDir)
	if rerr != nil || gotState.Phase != PhaseRolledBack || gotState.MigrationID != st.MigrationID {
		return nil, errf(CodeRollback, StageMarker, "rolled-back state readback mismatch")
	}
	res.Status = "rolled-back"
	res.State = gotState
	return res, nil
}
