// Package migrate implements the first incremental Go migrator for the
// frozen xdownload-legacy-export@1 import format (W-14, increment 1).
//
// It performs strict parsing, sensitive-key screening, normalization, dedupe
// and conflict planning, byte-for-byte backup with a per-file SHA-256
// manifest, staging, same-filesystem atomic switch, verification, a
// migrated marker, post-success backup retention and rollback.
//
// The package performs no network access and never writes sensitive fields
// into the new task store or marker files.
package migrate

import (
	"fmt"
	"strings"
	"time"
)

const (
	// ExportSchema is the frozen user-facing import schema.
	ExportSchema = "xdownload-legacy-export@1"
	// StateSchema identifies state.json written by this package.
	StateSchema = "xdownload-migrate-state@1"
	// BackupManifestSchema identifies backup-manifest.json.
	BackupManifestSchema = "xdownload-backup-manifest@1"
	// PreviewSchema identifies preview.json.
	PreviewSchema = "xdownload-migrate-preview@1"
	// MigrationVersion is recorded in state.json.
	MigrationVersion = "w14-inc1"
	// StoreSchemaVersion is the existing engine tasks.json envelope version.
	// This package emits that unchanged version; it adds no new engine schema.
	StoreSchemaVersion = 2
	// DefaultRetentionCount is the minimum number of newest backups kept.
	DefaultRetentionCount = 2
	// DefaultRetentionDays is the minimum age-in-days window for backups.
	DefaultRetentionDays = 30
	// DefaultMaxConcurrent is the fallback settings value.
	DefaultMaxConcurrent = 5
)

// Stage names the migration phase that failed.
type Stage string

const (
	StagePreflight Stage = "preflight"
	StageBackup    Stage = "backup"
	StageNormalize Stage = "normalize"
	StagePreview   Stage = "preview"
	StageStaging   Stage = "staging"
	StageSwitch    Stage = "switch"
	StageVerify    Stage = "verify"
	StageMarker    Stage = "marker"
	StagePrune     Stage = "prune"
)

// Error codes returned through *Error.
const (
	CodeFormat           = "E_FORMAT"
	CodeSchema           = "E_SCHEMA"
	CodeSensitive        = "E_SENSITIVE"
	CodeBackup           = "E_BACKUP"
	CodeStage            = "E_STAGE"
	CodeSwitch           = "E_SWITCH"
	CodeVerify           = "E_VERIFY"
	CodeMarker           = "E_MARKER"
	CodeConflict         = "E_CONFLICT"
	CodeState            = "E_STATE"
	CodeIO               = "E_IO"
	CodeNoTasks          = "E_NO_TASKS"
	CodeAlreadyMigrated  = "E_ALREADY_MIGRATED"
	CodeRetention        = "E_RETENTION"
	CodeRollback         = "E_ROLLBACK"
	CodeConflictWithNew  = "E_CONFLICT_WITH_NEW_STORE"
	CodeUnsupportedState = "E_UNSUPPORTED_STATE"
)

// Error is a structured migration error. Detail never contains sensitive
// values: only key paths, stages and hashes are recorded.
type Error struct {
	Code   string `json:"code"`
	Stage  Stage  `json:"stage"`
	Entry  int    `json:"entry,omitempty"`
	Detail string `json:"detail,omitempty"`
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Entry > 0 {
		return fmt.Sprintf("%s (%s, entry %d): %s", e.Code, e.Stage, e.Entry, e.Detail)
	}
	return fmt.Sprintf("%s (%s): %s", e.Code, e.Stage, e.Detail)
}

func errf(code string, stage Stage, format string, args ...any) *Error {
	return &Error{Code: code, Stage: stage, Detail: fmt.Sprintf(format, args...)}
}

// ConflictPolicy controls how a task whose identity already exists in the
// active new-engine store is handled. Ask is the default and prevents any
// automatic overwrite.
type ConflictPolicy string

const (
	ConflictAsk    ConflictPolicy = "ask"
	ConflictSkip   ConflictPolicy = "skip"
	ConflictRename ConflictPolicy = "rename"
)

// SensitivePolicy controls detection of credential-bearing keys.
// Increment 1 implements strict rejection: any sensitive key aborts the
// batch before backup or writes.
type SensitivePolicy string

const (
	SensitiveReject SensitivePolicy = "reject"
)

// Entry status values in preview/result records.
const (
	EntryAdd           = "add"
	EntryRenamed       = "renamed"
	EntrySkipDuplicate = "skip-duplicate"
	EntrySkipExisting  = "skip-existing"
	EntryConflict      = "conflict"
	EntryFail          = "fail"
)

// Phase values in state.json.
const (
	PhaseMigrated   = "migrated"
	PhaseFailed     = "failed"
	PhaseRolledBack = "rolled-back"
)

// Counts summarizes a migration plan/result.
type Counts struct {
	Total     int `json:"total"`
	Added     int `json:"added"`
	Renamed   int `json:"renamed"`
	Skipped   int `json:"skipped"`
	Conflicts int `json:"conflicts"`
	Failed    int `json:"failed"`
}

// Settings is the whitelist-only settings projection produced by this
// increment. It is reported in preview/result and is not written into the
// engine store by this package.
type Settings struct {
	DownloadDir   string   `json:"downloadDir,omitempty"`
	MaxConcurrent int      `json:"maxConcurrent,omitempty"`
	Issues        []string `json:"issues,omitempty"`
}

// Task is the normalized internal task model. Imported tasks always carry
// Status "paused" regardless of the source status.
type Task struct {
	ID                  string   `json:"id"`
	Kind                string   `json:"kind"`
	URLs                []string `json:"urls"`
	Name                string   `json:"name"`
	Out                 string   `json:"out"`
	Status              string   `json:"status"`
	SourceStatus        string   `json:"sourceStatus,omitempty"`
	TotalBytes          int64    `json:"totalBytes"`
	CompletedBytes      int64    `json:"completedBytes"`
	ETag                string   `json:"etag,omitempty"`
	LastModified        string   `json:"lastModified,omitempty"`
	SavePathHint        string   `json:"savePathHint,omitempty"`
	SHA256              string   `json:"sha256,omitempty"`
	CreatedAt           int64    `json:"createdAt,omitempty"`
	UpdatedAt           int64    `json:"updatedAt,omitempty"`
	FinishedAt          int64    `json:"finishedAt,omitempty"`
	Identity            string   `json:"identity"`
	CompletedFileLinked bool     `json:"completedFileLinked,omitempty"`
	CompletedFile       string   `json:"completedFile,omitempty"`
}

// EntryResult is the per-entry preview/result record.
type EntryResult struct {
	Index                 int      `json:"index"`
	Identity              string   `json:"identity,omitempty"`
	Kind                  string   `json:"kind,omitempty"`
	Name                  string   `json:"name,omitempty"`
	Status                string   `json:"status"`
	Reason                string   `json:"reason,omitempty"`
	Issues                []string `json:"issues,omitempty"`
	CompletedFileVerified bool     `json:"completedFileVerified,omitempty"`
}

// Preview is written to <migrationDir>/preview.json before staging.
type Preview struct {
	Schema        string        `json:"schema"`
	MigrationID   string        `json:"migrationId"`
	CreatedAt     string        `json:"createdAt"`
	Settings      Settings      `json:"settings"`
	Entries       []EntryResult `json:"entries"`
	Counts        Counts        `json:"counts"`
	NeedsDecision bool          `json:"needsDecision,omitempty"`
}

// BackupFile is one entry in backup-manifest.json.
type BackupFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	MTime  string `json:"mtime"`
}

// BackupManifest records every regular file copied from the export source
// directory, with paths relative to that source directory.
type BackupManifest struct {
	Schema      string       `json:"schema"`
	MigrationID string       `json:"migrationId"`
	SourceDir   string       `json:"sourceDir"`
	CreatedAt   string       `json:"createdAt"`
	Files       []BackupFile `json:"files"`
}

// State is the marker persisted as <migrationDir>/state.json. Migrated is
// written only after the switched store has been verified.
type State struct {
	Schema               string `json:"schema"`
	Phase                string `json:"phase"`
	MigrationID          string `json:"migrationId"`
	Version              string `json:"version"`
	At                   string `json:"at"`
	AtUnix               int64  `json:"atUnix"`
	Source               string `json:"source"`
	SourceDir            string `json:"sourceDir"`
	SourceSha256         string `json:"sourceSha256"`
	BackupDir            string `json:"backupDir,omitempty"`
	BackupManifestSha256 string `json:"backupManifestSha256,omitempty"`
	PreviousStoreExisted bool   `json:"previousStoreExisted"`
	PreviousStoreSha256  string `json:"previousStoreSha256,omitempty"`
	NewStoreSha256       string `json:"newStoreSha256,omitempty"`
	StoreSwitched        bool   `json:"storeSwitched,omitempty"`
	WorkDir              string `json:"workDir,omitempty"`
	Counts               Counts `json:"counts"`
	Stage                Stage  `json:"stage,omitempty"`
	ErrorCode            string `json:"errorCode,omitempty"`
	ErrorDetail          string `json:"errorDetail,omitempty"`
	Restored             bool   `json:"restored,omitempty"`
}

// Options configures Run.
type Options struct {
	// ExportPath is the xdownload-legacy-export@1 JSON file.
	ExportPath string
	// ExportDir is the export root containing tasks.json and optional files/.
	// It defaults to the directory of ExportPath and is backed up read-only.
	ExportDir string
	// DataDir is the new engine data directory (filesDir/engine). The active
	// store is DataDir/db/tasks.json.
	DataDir string
	// MigrationDir defaults to DataDir/migration.
	MigrationDir string
	// WorkDir is written into new task rows as their download directory. It
	// defaults to DataDir/work, matching enginefacade's default.
	WorkDir string
	// Conflict defaults to ConflictAsk.
	Conflict ConflictPolicy
	// Sensitive defaults to SensitiveReject.
	Sensitive SensitivePolicy
	// AllowRerun permits a run when state.json already says migrated.
	AllowRerun bool
	// RetentionCount/RetentionDays default to 2/30.
	RetentionCount int
	RetentionDays  int
	// Now is injectable for tests.
	Now func() time.Time
	// failAt is a test-only hook; it is never set by production callers.
	failAt func(stage Stage, point string) *Error
}

// Result reports the outcome of Run. It is returned for both success and
// failure where a plan was produced.
type Result struct {
	MigrationID          string           `json:"migrationId"`
	Status               string           `json:"status"`
	Counts               Counts           `json:"counts"`
	Entries              []EntryResult    `json:"entries,omitempty"`
	Settings             Settings         `json:"settings"`
	BackupManifestSha256 string           `json:"backupManifestSha256,omitempty"`
	NewStoreSha256       string           `json:"newStoreSha256,omitempty"`
	Marker               *State           `json:"marker,omitempty"`
	Retention            *RetentionResult `json:"retention,omitempty"`
}

// RetentionOptions configures PruneBackups.
type RetentionOptions struct {
	MinKeep     int
	Days        int
	ProtectedID string
	Now         func() time.Time
}

// RetentionResult lists backups kept and removed by PruneBackups.
type RetentionResult struct {
	Kept    []string `json:"kept"`
	Removed []string `json:"removed"`
	Errors  []string `json:"errors,omitempty"`
}

// RollbackOptions configures Rollback.
type RollbackOptions struct {
	DataDir      string
	MigrationDir string
	Now          func() time.Time
}

// RollbackResult reports a completed rollback.
type RollbackResult struct {
	MigrationID    string `json:"migrationId"`
	Status         string `json:"status"`
	RestoredSha256 string `json:"restoredSha256,omitempty"`
	RemovedStore   bool   `json:"removedStore,omitempty"`
	State          *State `json:"state"`
}

func stageErrorCode(stage Stage) string {
	switch stage {
	case StageBackup:
		return CodeBackup
	case StageStaging, StagePreview:
		return CodeStage
	case StageSwitch:
		return CodeSwitch
	case StageVerify:
		return CodeVerify
	case StageMarker:
		return CodeMarker
	default:
		return CodeIO
	}
}

// inject runs the test-only failpoint hook and wraps its error with the
// stage-specific code.
func (o *Options) inject(stage Stage, point string) *Error {
	if o == nil || o.failAt == nil {
		return nil
	}
	if err := o.failAt(stage, point); err != nil {
		return &Error{
			Code:   stageErrorCode(stage),
			Stage:  stage,
			Detail: fmt.Sprintf("injected failure at %s/%s: %v", stage, point, err),
		}
	}
	return nil
}

// countEntries summarizes entry statuses. Added counts pure adds; Renamed is
// reported separately and both are written to the candidate store.
func countEntries(entries []EntryResult) Counts {
	var c Counts
	c.Total = len(entries)
	for _, e := range entries {
		switch e.Status {
		case EntryAdd:
			c.Added++
		case EntryRenamed:
			c.Renamed++
		case EntrySkipDuplicate, EntrySkipExisting:
			c.Skipped++
		case EntryConflict:
			c.Conflicts++
		case EntryFail:
			c.Failed++
		}
	}
	return c
}

func trimDetail(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
