package migrate

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type runPaths struct {
	ExportPath   string
	ExportDir    string
	DataDir      string
	MigrationDir string
	StorePath    string
	StatePath    string
	WorkDir      string
}

func prepareOptions(opts *Options, now time.Time) (*runPaths, *Error) {
	if opts == nil {
		return nil, errf(CodeFormat, StagePreflight, "options required")
	}
	if strings.TrimSpace(opts.ExportPath) == "" {
		return nil, errf(CodeFormat, StagePreflight, "ExportPath required")
	}
	if strings.TrimSpace(opts.DataDir) == "" {
		return nil, errf(CodeFormat, StagePreflight, "DataDir required")
	}
	abs := func(p string) (string, *Error) {
		a, err := filepath.Abs(p)
		if err != nil {
			return "", errf(CodeIO, StagePreflight, "resolve path %q: %v", p, err)
		}
		return filepath.Clean(a), nil
	}
	var e *Error
	rp := &runPaths{}
	if rp.ExportPath, e = abs(opts.ExportPath); e != nil {
		return nil, e
	}
	if rp.DataDir, e = abs(opts.DataDir); e != nil {
		return nil, e
	}
	if strings.TrimSpace(opts.ExportDir) == "" {
		rp.ExportDir = filepath.Dir(rp.ExportPath)
	} else if rp.ExportDir, e = abs(opts.ExportDir); e != nil {
		return nil, e
	}
	if info, err := os.Stat(rp.ExportDir); err != nil || !info.IsDir() {
		return nil, errf(CodeFormat, StagePreflight, "export directory unavailable: %s", rp.ExportDir)
	}
	if strings.TrimSpace(opts.MigrationDir) == "" {
		rp.MigrationDir = filepath.Join(rp.DataDir, "migration")
	} else if rp.MigrationDir, e = abs(opts.MigrationDir); e != nil {
		return nil, e
	}
	if strings.TrimSpace(opts.WorkDir) == "" {
		rp.WorkDir = filepath.Join(rp.DataDir, "work")
	} else if rp.WorkDir, e = abs(opts.WorkDir); e != nil {
		return nil, e
	}
	rp.StorePath = filepath.Join(rp.DataDir, "db", "tasks.json")
	rp.StatePath = filepath.Join(rp.MigrationDir, "state.json")
	if within(rp.MigrationDir, rp.ExportDir) || within(rp.ExportDir, rp.MigrationDir) {
		return nil, errf(CodeSchema, StagePreflight, "migration directory and export directory must be disjoint")
	}
	if within(rp.ExportDir, rp.DataDir) {
		return nil, errf(CodeSchema, StagePreflight, "export directory must be outside the new engine data directory")
	}
	if mv, dv := filepath.VolumeName(rp.MigrationDir), filepath.VolumeName(rp.DataDir); mv != "" && dv != "" && mv != dv {
		return nil, errf(CodeStage, StageStaging, "migration directory and data directory must share a filesystem")
	}
	if opts.Conflict == "" {
		opts.Conflict = ConflictAsk
	}
	switch opts.Conflict {
	case ConflictAsk, ConflictSkip, ConflictRename:
	default:
		return nil, errf(CodeFormat, StageNormalize, "unsupported conflict policy %q", opts.Conflict)
	}
	if opts.Sensitive == "" {
		opts.Sensitive = SensitiveReject
	}
	if opts.Sensitive != SensitiveReject {
		return nil, errf(CodeFormat, StageNormalize, "unsupported sensitive policy %q", opts.Sensitive)
	}
	if opts.RetentionCount <= 0 {
		opts.RetentionCount = DefaultRetentionCount
	}
	if opts.RetentionDays <= 0 {
		opts.RetentionDays = DefaultRetentionDays
	}
	return rp, nil
}

func within(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

type importPlan struct {
	entries       []EntryResult
	added         []Task
	counts        Counts
	needsDecision bool
}

func buildPlan(pe *parsedExport, store *activeStore, policy ConflictPolicy) *importPlan {
	entries := make([]EntryResult, len(pe.Entries))
	copy(entries, pe.Entries)
	// Deep-copy issue slices to avoid sharing preview slices.
	for i := range entries {
		entries[i].Issues = append([]string(nil), pe.Entries[i].Issues...)
	}
	plan := &importPlan{entries: entries, added: []Task{}}
	seenBatch := map[string]int{}
	for i := range entries {
		e := &entries[i]
		if e.Status != EntryAdd {
			continue
		}
		task := pe.Tasks[i]
		if task == nil {
			e.Status = EntryFail
			e.Reason = "task missing after normalize"
			continue
		}
		if prev, dup := seenBatch[task.Identity]; dup {
			e.Status = EntrySkipDuplicate
			e.Reason = fmt.Sprintf("duplicate-in-batch:%d", prev)
			continue
		}
		seenBatch[task.Identity] = i
		if _, exists := store.Identities[task.Identity]; exists {
			switch policy {
			case ConflictAsk:
				e.Status = EntryConflict
				e.Reason = "conflict-ask"
				plan.needsDecision = true
				continue
			case ConflictSkip:
				e.Status = EntrySkipExisting
				e.Reason = "existing-task"
				continue
			case ConflictRename:
				renamed, ok := renameConflict(task, store.Identities, seenBatch)
				if !ok {
					e.Status = EntryFail
					e.Reason = "rename-conflict-exhausted"
					continue
				}
				oldName := task.Name
				task = renamed
				e.Status = EntryRenamed
				e.Name = task.Name
				e.Identity = task.Identity
				e.Reason = "renamed-from:" + oldName
				seenBatch[task.Identity] = i
			}
		}
		plan.added = append(plan.added, *task)
	}
	plan.counts = countEntries(entries)
	return plan
}

func renameConflict(task *Task, existing map[string]int, batch map[string]int) (*Task, bool) {
	for n := 2; n < 10000; n++ {
		candName := fmt.Sprintf("%s (%d)", task.Name, n)
		id := Identity(task.Kind, task.URLs, candName)
		if _, ok := existing[id]; ok {
			continue
		}
		if _, ok := batch[id]; ok {
			continue
		}
		ext := filepath.Ext(task.Out)
		stem := strings.TrimSuffix(task.Out, ext)
		t := *task
		t.Name = candName
		t.Out = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		t.Identity = id
		return &t, true
	}
	return nil, false
}

func newMigrationID(now time.Time) string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s-%d", now.UTC().Format("20060102T150405.000000000Z"), now.UnixNano()&0xffff)
	}
	return fmt.Sprintf("%s-%s", now.UTC().Format("20060102T150405.000000000Z"), hex.EncodeToString(b[:]))
}

// Run executes the full incremental migration pipeline:
// validate -> plan/dedupe/conflict -> backup+manifest -> preview -> stage ->
// atomic switch -> verify -> migrated marker -> retention pruning.
func Run(opts Options) (*Result, error) {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn().UTC()
	rp, oerr := prepareOptions(&opts, now)
	if oerr != nil {
		return &Result{Status: "failed"}, oerr
	}

	pe, xerr := parseExport(rp.ExportPath, rp.ExportDir, now.Unix())
	if xerr != nil {
		return &Result{Status: "failed"}, xerr
	}

	if st, serr := ReadState(rp.MigrationDir); serr == nil {
		if st.Phase == PhaseMigrated && !opts.AllowRerun {
			return &Result{MigrationID: st.MigrationID, Status: "already-migrated"}, errf(CodeAlreadyMigrated, StagePreflight, "state.json is already migrated; set AllowRerun to repeat")
		}
	} else if !errors.Is(serr, os.ErrNotExist) {
		return &Result{Status: "failed"}, errf(CodeState, StagePreflight, "read state: %v", serr)
	}

	store, aerr := readActiveStore(rp.StorePath)
	if aerr != nil {
		return &Result{Status: "failed"}, aerr
	}

	plan := buildPlan(pe, store, opts.Conflict)
	result := &Result{
		Entries:  plan.entries,
		Counts:   plan.counts,
		Settings: pe.Settings,
	}
	if plan.needsDecision {
		result.Status = "needs-decision"
		return result, errf(CodeConflict, StageNormalize, "%d task(s) conflict with the active store; choose skip or rename", plan.counts.Conflicts)
	}
	if len(store.Rows) == 0 && len(plan.added) == 0 {
		result.Status = "failed"
		return result, errf(CodeNoTasks, StageNormalize, "no importable tasks")
	}

	migrationID := newMigrationID(now)
	result.MigrationID = migrationID
	backupRoot := filepath.Join(rp.MigrationDir, "backups", migrationID)
	manifestSha, berr := createBackup(rp.ExportDir, backupRoot, migrationID, now)
	if berr != nil {
		result.Status = "failed"
		return result, berr
	}
	result.BackupManifestSha256 = manifestSha

	state := &State{
		Schema:               StateSchema,
		Phase:                PhaseFailed,
		MigrationID:          migrationID,
		Version:              MigrationVersion,
		At:                   now.Format(time.RFC3339Nano),
		AtUnix:               now.Unix(),
		Source:               rp.ExportPath,
		SourceDir:            rp.ExportDir,
		SourceSha256:         pe.SHA256,
		BackupDir:            filepath.ToSlash(filepath.Join("backups", migrationID)),
		BackupManifestSha256: manifestSha,
		PreviousStoreExisted: store.Exists,
		PreviousStoreSha256:  store.SHA256,
		WorkDir:              rp.WorkDir,
		Counts:               plan.counts,
	}
	candidateSha := ""
	switched := false

	fail := func(stage Stage, cause *Error) (*Result, error) {
		if switched {
			if rerr := restorePreviousStore(rp.StorePath, store); rerr != nil {
				cause.Detail = trimDetail(cause.Detail+"; rollback also failed: "+rerr.Detail, 600)
				state.Restored = false
			} else {
				state.Restored = true
			}
		} else {
			state.Restored = true
		}
		state.Phase = PhaseFailed
		state.Stage = stage
		state.ErrorCode = cause.Code
		state.ErrorDetail = cause.Detail
		state.At = nowFn().UTC().Format(time.RFC3339Nano)
		state.AtUnix = nowFn().UTC().Unix()
		if candidateSha != "" {
			state.NewStoreSha256 = candidateSha
		}
		body, _ := json.MarshalIndent(state, "", "  ")
		body = append(body, '\n')
		if werr := writeFileAtomic(rp.StatePath, body, 0o644); werr != nil {
			cause.Detail = trimDetail(cause.Detail+"; failed-state write error: "+werr.Error(), 600)
		}
		result.Status = "failed"
		result.Marker = nil
		return result, cause
	}

	// Back up the existing active store bytes inside this migration's backup.
	if store.Exists {
		activeBackup := filepath.Join(backupRoot, "active", "tasks.json")
		if err := writeFileAtomic(activeBackup, store.Raw, 0o644); err != nil {
			return fail(StageBackup, errf(CodeBackup, StageBackup, "backup active store: %v", err))
		}
		sum, err := fileSHA256(activeBackup)
		if err != nil || sum != store.SHA256 {
			return fail(StageBackup, errf(CodeBackup, StageBackup, "active store backup verification failed"))
		}
	}
	if ferr := opts.inject(StageBackup, "after-verify"); ferr != nil {
		return fail(StageBackup, ferr)
	}

	// Preview is written before any staging/switch work.
	preview := Preview{
		Schema:        PreviewSchema,
		MigrationID:   migrationID,
		CreatedAt:     now.Format(time.RFC3339Nano),
		Settings:      pe.Settings,
		Entries:       plan.entries,
		Counts:        plan.counts,
		NeedsDecision: false,
	}
	previewBody, err := json.MarshalIndent(preview, "", "  ")
	if err != nil {
		return fail(StagePreview, errf(CodeStage, StagePreview, "marshal preview: %v", err))
	}
	if err := writeFileAtomic(filepath.Join(rp.MigrationDir, "preview.json"), append(previewBody, '\n'), 0o644); err != nil {
		return fail(StagePreview, errf(CodeStage, StagePreview, "write preview: %v", err))
	}
	if ferr := opts.inject(StagePreview, "after-write"); ferr != nil {
		return fail(StagePreview, ferr)
	}

	// Assign deterministic new IDs, build and write the staged candidate.
	taken := map[string]bool{}
	for id := range store.IDs {
		taken[id] = true
	}
	ids := assignIDs(plan.added, taken)
	for i := range plan.added {
		plan.added[i].ID = ids[i]
	}
	candidate, newIDs, cerr := buildCandidate(store.Rows, plan.added, rp.WorkDir, now.Unix())
	if cerr != nil {
		return fail(StageStaging, cerr)
	}
	if candidate == nil {
		return fail(StageStaging, errf(CodeStage, StageStaging, "candidate is empty"))
	}
	candidateSha = sha256Hex(candidate)
	result.NewStoreSha256 = candidateSha
	state.NewStoreSha256 = candidateSha
	expectedRows := len(store.Rows) + len(plan.added)
	stagingDir := filepath.Join(rp.MigrationDir, "staging", migrationID)
	stagingPath := filepath.Join(stagingDir, "tasks.json")
	if ferr := opts.inject(StageStaging, "before-write"); ferr != nil {
		return fail(StageStaging, ferr)
	}
	if err := writeFileAtomic(stagingPath, candidate, 0o644); err != nil {
		return fail(StageStaging, errf(CodeStage, StageStaging, "write staged store: %v", err))
	}
	if verr := validateCandidate(candidate, expectedRows, newIDs); verr != nil {
		return fail(StageStaging, verr)
	}
	if ferr := opts.inject(StageStaging, "after-validate"); ferr != nil {
		return fail(StageStaging, ferr)
	}

	// Atomic switch: rename within the same filesystem replaces the active
	// store. On failure the active store is untouched.
	if err := os.MkdirAll(filepath.Dir(rp.StorePath), 0o755); err != nil {
		return fail(StageSwitch, errf(CodeSwitch, StageSwitch, "create store directory: %v", err))
	}
	if err := os.Rename(stagingPath, rp.StorePath); err != nil {
		return fail(StageSwitch, errf(CodeSwitch, StageSwitch, "atomic rename failed: %v", err))
	}
	switched = true
	state.StoreSwitched = true
	if ferr := opts.inject(StageSwitch, "after-rename"); ferr != nil {
		return fail(StageSwitch, ferr)
	}

	// Verify the active store by re-reading it and comparing hashes and shape.
	activeBytes, err := os.ReadFile(rp.StorePath)
	if err != nil {
		return fail(StageVerify, errf(CodeVerify, StageVerify, "read switched store: %v", err))
	}
	if got := sha256Hex(activeBytes); got != candidateSha {
		return fail(StageVerify, errf(CodeVerify, StageVerify, "switched store hash %s != staged hash %s", got, candidateSha))
	}
	if verr := validateCandidate(activeBytes, expectedRows, newIDs); verr != nil {
		return fail(StageVerify, verr)
	}
	if ferr := opts.inject(StageVerify, "after-check"); ferr != nil {
		return fail(StageVerify, ferr)
	}

	// Migrated marker: written and read back only after verification passes.
	if ferr := opts.inject(StageMarker, "before-write"); ferr != nil {
		return fail(StageMarker, ferr)
	}
	state.Phase = PhaseMigrated
	state.Stage = ""
	state.ErrorCode = ""
	state.ErrorDetail = ""
	state.Restored = false
	state.At = now.Format(time.RFC3339Nano)
	state.AtUnix = now.Unix()
	markerBody, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fail(StageMarker, errf(CodeMarker, StageMarker, "marshal state: %v", err))
	}
	if err := writeFileAtomic(rp.StatePath, append(markerBody, '\n'), 0o644); err != nil {
		return fail(StageMarker, errf(CodeMarker, StageMarker, "write migrated marker: %v", err))
	}
	gotState, rerr := ReadState(rp.MigrationDir)
	if rerr != nil || gotState.Phase != PhaseMigrated || gotState.MigrationID != migrationID ||
		gotState.NewStoreSha256 != candidateSha || gotState.BackupManifestSha256 != manifestSha {
		return fail(StageMarker, errf(CodeMarker, StageMarker, "migrated marker readback mismatch"))
	}
	if ferr := opts.inject(StageMarker, "after-write"); ferr != nil {
		return fail(StageMarker, ferr)
	}

	result.Status = "migrated"
	result.Marker = gotState
	// Retention pruning runs only after the migrated marker is durable.
	ret, _ := PruneBackups(rp.MigrationDir, RetentionOptions{
		MinKeep:     opts.RetentionCount,
		Days:        opts.RetentionDays,
		ProtectedID: migrationID,
		Now:         nowFn,
	})
	result.Retention = ret
	_ = os.RemoveAll(stagingDir)
	return result, nil
}

// restorePreviousStore restores the active store to its pre-migration bytes.
func restorePreviousStore(storePath string, store *activeStore) *Error {
	if store == nil {
		return errf(CodeRollback, StageVerify, "store snapshot unavailable")
	}
	if store.Exists {
		if err := writeFileAtomic(storePath, store.Raw, 0o644); err != nil {
			return errf(CodeRollback, StageVerify, "restore previous store: %v", err)
		}
		got, err := fileSHA256(storePath)
		if err != nil || got != store.SHA256 {
			return errf(CodeRollback, StageVerify, "restored store hash mismatch")
		}
		return nil
	}
	if err := os.Remove(storePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errf(CodeRollback, StageVerify, "remove new store: %v", err)
	}
	if _, err := os.Stat(storePath); err == nil {
		return errf(CodeRollback, StageVerify, "new store still present after rollback")
	}
	return nil
}

// ReadState loads state.json. It returns os.ErrNotExist when no marker exists.
func ReadState(migrationDir string) (*State, error) {
	path := filepath.Join(migrationDir, "state.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse state: %w", err)
	}
	if st.Schema != StateSchema {
		return nil, fmt.Errorf("state schema mismatch: %q", st.Schema)
	}
	return &st, nil
}
