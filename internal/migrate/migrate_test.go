package migrate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func requireCode(t *testing.T, err error, want string) *Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %s, got nil", want)
	}
	var me *Error
	if !errors.As(err, &me) {
		t.Fatalf("expected *Error code %s, got %T: %v", want, err, err)
	}
	if me.Code != want {
		t.Fatalf("error code=%s want=%s detail=%s", me.Code, want, me.Detail)
	}
	return me
}

func fixedNow() time.Time {
	return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	b = append(b, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func baseExport(tasks []any) map[string]any {
	return map[string]any{
		"schema":     ExportSchema,
		"exportedAt": 1766200000,
		"appVersion": "1.4.20",
		"platform":   "android",
		"mode":       "local",
		"settings":   map[string]any{"downloadDir": "downloads", "maxConcurrent": 5},
		"tasks":      tasks,
	}
}

func baseTask(kind, name string, urls []string, extra map[string]any) map[string]any {
	m := map[string]any{
		"kind":           kind,
		"urls":           urls,
		"name":           name,
		"status":         "paused",
		"totalBytes":     0,
		"completedBytes": 0,
		"createdAt":      1766000000,
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func setupDirs(t *testing.T) (root, exportDir, dataDir string) {
	t.Helper()
	root = t.TempDir()
	exportDir = filepath.Join(root, "export")
	dataDir = filepath.Join(root, "data")
	if err := os.MkdirAll(exportDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return root, exportDir, dataDir
}

func runOpts(exportDir, dataDir string, now time.Time) Options {
	return Options{
		ExportPath: filepath.Join(exportDir, "tasks.json"),
		ExportDir:  exportDir,
		DataDir:    dataDir,
		Now:        func() time.Time { return now },
	}
}

func makeExistingRow(id, kind, rawURL, name, out string) map[string]any {
	uris, _ := json.Marshal([]string{rawURL})
	rowType := ""
	if kind == "hls" {
		rowType = "hls"
	}
	return map[string]any{
		"id":            id,
		"uris":          string(uris),
		"state":         "paused",
		"dir":           "/old-work",
		"out":           out,
		"total":         10,
		"done":          0,
		"etag":          "",
		"last_modified": "",
		"created_at":    1,
		"updated_at":    2,
		"type":          rowType,
		"_testName":     name,
	}
}

func writeBaselineStore(t *testing.T, dataDir string, rows []map[string]any) string {
	t.Helper()
	rawRows := make([]json.RawMessage, 0, len(rows))
	for _, r := range rows {
		// _testName is test metadata only and is stripped before writing.
		cp := map[string]any{}
		for k, v := range r {
			if k != "_testName" {
				cp[k] = v
			}
		}
		b, err := json.Marshal(cp)
		if err != nil {
			t.Fatal(err)
		}
		rawRows = append(rawRows, b)
	}
	env := storeEnvelope{SchemaVersion: StoreSchemaVersion, Rows: rawRows}
	body, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	body = append(body, '\n')
	path := filepath.Join(dataDir, "db", "tasks.json")
	if err := writeFileAtomic(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return sha256Hex(body)
}

func activeStoreSHA(t *testing.T, dataDir string) string {
	t.Helper()
	sum, err := fileSHA256(filepath.Join(dataDir, "db", "tasks.json"))
	if err != nil {
		t.Fatalf("hash active store: %v", err)
	}
	return sum
}

func readStoreRows(t *testing.T, dataDir string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dataDir, "db", "tasks.json"))
	if err != nil {
		t.Fatalf("read active store: %v", err)
	}
	var env struct {
		SchemaVersion int              `json:"schemaVersion"`
		Rows          []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		t.Fatalf("parse active store: %v", err)
	}
	if env.SchemaVersion != StoreSchemaVersion {
		t.Fatalf("store schemaVersion=%d want %d", env.SchemaVersion, StoreSchemaVersion)
	}
	return env.Rows
}

func treeDigest(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return rerr
		}
		sum, herr := fileSHA256(path)
		if herr != nil {
			return herr
		}
		out[filepath.ToSlash(rel)] = sum
		return nil
	})
	if err != nil {
		t.Fatalf("tree digest %s: %v", root, err)
	}
	return out
}

func backupDirNames(t *testing.T, migrationDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(migrationDir, "backups"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

func failAt(stage Stage, point string) func(Stage, string) *Error {
	return func(s Stage, p string) *Error {
		if s == stage && p == point {
			return &Error{Code: CodeIO, Stage: s, Detail: "synthetic injected failure"}
		}
		return nil
	}
}

func entryStatuses(entries []EntryResult) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Status
	}
	return out
}

func TestA_NormalSampleImport(t *testing.T) {
	root, exportDir, dataDir := setupDirs(t)
	_ = root
	fixture, err := os.ReadFile(filepath.Join("..", "..", "mobile", "docs", "p4", "fixtures", "legacy-export-sample.TEST-ONLY.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	exportPath := filepath.Join(exportDir, "tasks.json")
	if err := os.WriteFile(exportPath, fixture, 0o644); err != nil {
		t.Fatal(err)
	}
	beforeTree := treeDigest(t, exportDir)
	now := fixedNow()
	res, rerr := Run(runOpts(exportDir, dataDir, now))
	if rerr != nil {
		t.Fatalf("Run: %v", rerr)
	}
	if res.Status != "migrated" || res.MigrationID == "" {
		t.Fatalf("status=%s id=%q", res.Status, res.MigrationID)
	}
	if res.Counts.Total != 4 || res.Counts.Added != 4 || res.Counts.Skipped != 0 || res.Counts.Failed != 0 || res.Counts.Conflicts != 0 {
		t.Fatalf("unexpected counts: %+v", res.Counts)
	}
	if got := entryStatuses(res.Entries); !reflect.DeepEqual(got, []string{EntryAdd, EntryAdd, EntryAdd, EntryAdd}) {
		t.Fatalf("entry statuses=%v", got)
	}
	if len(res.Entries[0].Issues) == 0 || !strings.Contains(strings.Join(res.Entries[0].Issues, ","), "completed-file-missing") {
		t.Fatalf("completed task should be downgraded with issue, got %v", res.Entries[0].Issues)
	}

	migrationDir := filepath.Join(dataDir, "migration")
	marker, merr := ReadState(migrationDir)
	if merr != nil {
		t.Fatalf("ReadState: %v", merr)
	}
	if marker.Phase != PhaseMigrated || marker.Version != MigrationVersion || marker.MigrationID != res.MigrationID {
		t.Fatalf("bad marker: %+v", marker)
	}
	if marker.SourceSha256 != sha256Hex(fixture) {
		t.Fatalf("source hash mismatch")
	}
	if marker.BackupManifestSha256 != res.BackupManifestSha256 || marker.NewStoreSha256 != res.NewStoreSha256 {
		t.Fatalf("marker hashes do not match result")
	}
	if marker.PreviousStoreExisted || marker.Restored || marker.Counts.Added != 4 {
		t.Fatalf("unexpected marker flags/counts: %+v", marker)
	}

	backupRoot := filepath.Join(migrationDir, "backups", res.MigrationID)
	manifest, manifestSha, verr := verifyBackup(backupRoot)
	if verr != nil {
		t.Fatalf("verifyBackup: %v", verr)
	}
	if manifestSha != res.BackupManifestSha256 || len(manifest.Files) != 1 || manifest.Files[0].Path != "tasks.json" {
		t.Fatalf("unexpected manifest: sha=%s files=%+v", manifestSha, manifest.Files)
	}
	if manifest.Files[0].Size != int64(len(fixture)) || manifest.Files[0].SHA256 != sha256Hex(fixture) {
		t.Fatalf("manifest entry mismatch")
	}

	activeSHA := activeStoreSHA(t, dataDir)
	if activeSHA != res.NewStoreSha256 || activeSHA != marker.NewStoreSha256 {
		t.Fatalf("active store hash mismatch: active=%s res=%s marker=%s", activeSHA, res.NewStoreSha256, marker.NewStoreSha256)
	}
	rows := readStoreRows(t, dataDir)
	if len(rows) != 4 {
		t.Fatalf("rows=%d want 4", len(rows))
	}
	wantDir, _ := filepath.Abs(filepath.Join(dataDir, "work"))
	for i, row := range rows {
		if row["state"] != "paused" {
			t.Fatalf("row %d state=%v want paused", i, row["state"])
		}
		if row["dir"] != wantDir {
			t.Fatalf("row %d dir=%v want %s", i, row["dir"], wantDir)
		}
		if row["id"] == "" || row["id"] == "mig-" {
			t.Fatalf("row %d missing id", i)
		}
	}
	if rows[0]["out"] != "TEST-ONLY-a.iso" || rows[2]["type"] != "hls" {
		t.Fatalf("unexpected row mapping: out0=%v type2=%v", rows[0]["out"], rows[2]["type"])
	}
	if rows[1]["type"] != nil && rows[1]["type"] != "" {
		t.Fatalf("http row should have empty type, got %v", rows[1]["type"])
	}
	for _, row := range rows {
		var urls []string
		if err := json.Unmarshal([]byte(row["uris"].(string)), &urls); err != nil || len(urls) == 0 {
			t.Fatalf("row uris invalid: %v err=%v", row["uris"], err)
		}
	}
	activeBytes, _ := os.ReadFile(filepath.Join(dataDir, "db", "tasks.json"))
	var generic any
	if err := json.Unmarshal(activeBytes, &generic); err != nil {
		t.Fatal(err)
	}
	if hits := scanSensitive(generic, "$"); len(hits) > 0 {
		t.Fatalf("active store contains sensitive keys: %v", hits)
	}

	var preview Preview
	previewBytes, perr := os.ReadFile(filepath.Join(migrationDir, "preview.json"))
	if perr != nil {
		t.Fatalf("preview missing: %v", perr)
	}
	if err := json.Unmarshal(previewBytes, &preview); err != nil || preview.Schema != PreviewSchema || preview.MigrationID != res.MigrationID || len(preview.Entries) != 4 {
		t.Fatalf("bad preview: err=%v %+v", err, preview)
	}

	if afterTree := treeDigest(t, exportDir); !reflect.DeepEqual(beforeTree, afterTree) {
		t.Fatalf("export directory changed: before=%v after=%v", beforeTree, afterTree)
	}
	if res.Retention == nil || !contains(res.Retention.Kept, res.MigrationID) || len(res.Retention.Removed) != 0 {
		t.Fatalf("unexpected retention: %+v", res.Retention)
	}

	// A second run without AllowRerun is skipped and leaves the store alone.
	res2, err2 := Run(runOpts(exportDir, dataDir, now))
	requireCode(t, err2, CodeAlreadyMigrated)
	if res2.Status != "already-migrated" || activeStoreSHA(t, dataDir) != activeSHA {
		t.Fatalf("already-migrated path altered state: %+v", res2)
	}

	t.Run("completed-file-linked", func(t *testing.T) {
		_, exportDir2, dataDir2 := setupDirs(t)
		content := []byte("XDownload synthetic completed file\n")
		if err := os.MkdirAll(filepath.Join(exportDir2, "files"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(exportDir2, "files", "TEST-ONLY-d.bin"), content, 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256Hex(content)
		task := baseTask("https", "TEST-ONLY-d.bin", []string{"https://example.invalid/files/TEST-ONLY-d.bin"}, map[string]any{
			"status":         "completed",
			"totalBytes":     len(content),
			"completedBytes": len(content),
			"savePathHint":   "files/TEST-ONLY-d.bin",
			"sha256":         sum,
		})
		writeJSON(t, filepath.Join(exportDir2, "tasks.json"), baseExport([]any{task}))
		before := treeDigest(t, exportDir2)
		res, err := Run(runOpts(exportDir2, dataDir2, fixedNow()))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(res.Entries) != 1 || !res.Entries[0].CompletedFileVerified {
			t.Fatalf("expected verified completed file link, got %+v", res.Entries)
		}
		if strings.Contains(strings.Join(res.Entries[0].Issues, ","), "completed-downgraded-paused") {
			t.Fatalf("verified completed task was downgraded: %v", res.Entries[0].Issues)
		}
		rows := readStoreRows(t, dataDir2)
		if len(rows) != 1 || rows[0]["state"] != "paused" {
			t.Fatalf("completed link row must still import paused: %+v", rows)
		}
		if after := treeDigest(t, exportDir2); !reflect.DeepEqual(before, after) {
			t.Fatalf("export directory changed after completed link")
		}
		backupRoot := filepath.Join(dataDir2, "migration", "backups", res.MigrationID)
		manifest, _, verr := verifyBackup(backupRoot)
		if verr != nil || len(manifest.Files) != 2 {
			t.Fatalf("expected backup with tasks.json and files/: %v %+v", verr, manifest)
		}
	})
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestB_DamagedInvalidAndSensitive(t *testing.T) {
	t.Run("corrupt-json", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		if err := os.WriteFile(filepath.Join(exportDir, "tasks.json"), []byte("{not-json"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Run(runOpts(exportDir, dataDir, fixedNow()))
		requireCode(t, err, CodeFormat)
		if _, serr := os.Stat(filepath.Join(dataDir, "db", "tasks.json")); !errors.Is(serr, os.ErrNotExist) {
			t.Fatalf("active store unexpectedly written")
		}
		if _, serr := os.Stat(filepath.Join(dataDir, "migration", "state.json")); !errors.Is(serr, os.ErrNotExist) {
			t.Fatalf("state unexpectedly written")
		}
	})

	t.Run("unsupported-schema", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		exp := baseExport([]any{baseTask("http", "a.bin", []string{"https://example.invalid/a.bin"}, nil)})
		exp["schema"] = "xdownload-legacy-export@2"
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), exp)
		_, err := Run(runOpts(exportDir, dataDir, fixedNow()))
		requireCode(t, err, CodeSchema)
	})

	t.Run("missing-tasks-field", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		exp := baseExport(nil)
		delete(exp, "tasks")
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), exp)
		_, err := Run(runOpts(exportDir, dataDir, fixedNow()))
		requireCode(t, err, CodeSchema)
	})

	t.Run("missing-task-field-is-per-entry", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		bad := baseTask("http", "bad.bin", []string{"https://example.invalid/bad.bin"}, nil)
		delete(bad, "name")
		good := baseTask("http", "good.bin", []string{"https://example.invalid/good.bin"}, nil)
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{bad, good}))
		res, err := Run(runOpts(exportDir, dataDir, fixedNow()))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.Counts.Failed != 1 || res.Counts.Added != 1 {
			t.Fatalf("counts=%+v", res.Counts)
		}
		if res.Entries[0].Status != EntryFail || !strings.Contains(res.Entries[0].Reason, "name required") {
			t.Fatalf("bad entry=%+v", res.Entries[0])
		}
		if rows := readStoreRows(t, dataDir); len(rows) != 1 || rows[0]["out"] != "good.bin" {
			t.Fatalf("unexpected rows: %+v", rows)
		}
	})

	sensitiveKeys := []string{"headers", "Cookie", "proxy", "token", "authorization", "gateway_token"}
	for _, key := range sensitiveKeys {
		key := key
		t.Run("sensitive-key-"+key, func(t *testing.T) {
			_, exportDir, dataDir := setupDirs(t)
			baseline := writeBaselineStore(t, dataDir, []map[string]any{
				makeExistingRow("base-1", "https", "https://example.invalid/old.bin", "old.bin", "old.bin"),
			})
			good := baseTask("http", "good.bin", []string{"https://example.invalid/good.bin"}, nil)
			bad := baseTask("http", "bad.bin", []string{"https://example.invalid/bad.bin"}, map[string]any{key: "REDACTED-TEST-ONLY-VALUE"})
			writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{good, bad}))
			before := treeDigest(t, exportDir)
			_, err := Run(runOpts(exportDir, dataDir, fixedNow()))
			requireCode(t, err, CodeSensitive)
			if got := activeStoreSHA(t, dataDir); got != baseline {
				t.Fatalf("active store changed on sensitive rejection")
			}
			if _, serr := os.Stat(filepath.Join(dataDir, "migration", "state.json")); !errors.Is(serr, os.ErrNotExist) {
				t.Fatalf("state unexpectedly written")
			}
			if dirs := backupDirNames(t, filepath.Join(dataDir, "migration")); len(dirs) != 0 {
				t.Fatalf("backup unexpectedly created: %v", dirs)
			}
			if after := treeDigest(t, exportDir); !reflect.DeepEqual(before, after) {
				t.Fatalf("export directory changed")
			}
		})
	}

	t.Run("sensitive-settings-key", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		exp := baseExport([]any{baseTask("http", "a.bin", []string{"https://example.invalid/a.bin"}, nil)})
		exp["settings"] = map[string]any{"downloadDir": "downloads", "proxy": "http://REDACTED-TEST-ONLY@127.0.0.1:1"}
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), exp)
		_, err := Run(runOpts(exportDir, dataDir, fixedNow()))
		requireCode(t, err, CodeSensitive)
	})

	t.Run("sensitive-url-rejected-per-entry", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		good := baseTask("http", "good.bin", []string{"https://example.invalid/good.bin"}, nil)
		userinfo := baseTask("http", "userinfo.bin", []string{"https://user:REDACTED-TEST-ONLY@example.invalid/u.bin"}, nil)
		query := baseTask("http", "query.bin", []string{"https://example.invalid/q.bin?token=REDACTED-TEST-ONLY"}, nil)
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{good, userinfo, query}))
		res, err := Run(runOpts(exportDir, dataDir, fixedNow()))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.Counts.Added != 1 || res.Counts.Failed != 2 {
			t.Fatalf("counts=%+v", res.Counts)
		}
		if res.Entries[1].Status != EntryFail || !strings.Contains(res.Entries[1].Reason, "embedded credentials") {
			t.Fatalf("userinfo entry=%+v", res.Entries[1])
		}
		if res.Entries[2].Status != EntryFail || !strings.Contains(res.Entries[2].Reason, "sensitive query") {
			t.Fatalf("query entry=%+v", res.Entries[2])
		}
		activeBytes, _ := os.ReadFile(filepath.Join(dataDir, "db", "tasks.json"))
		if strings.Contains(string(activeBytes), "REDACTED-TEST-ONLY") {
			t.Fatalf("active store leaked rejected credential text")
		}
	})
}

func TestC_StageAndVerifyFailureRollback(t *testing.T) {
	cases := []struct {
		stage Stage
		point string
		code  string
	}{
		{StageStaging, "before-write", CodeStage},
		{StageStaging, "after-validate", CodeStage},
		{StageSwitch, "after-rename", CodeSwitch},
		{StageVerify, "after-check", CodeVerify},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(string(tc.stage)+"/"+tc.point, func(t *testing.T) {
			_, exportDir, dataDir := setupDirs(t)
			baseline := writeBaselineStore(t, dataDir, []map[string]any{
				makeExistingRow("base-1", "https", "https://example.invalid/old.bin", "old.bin", "old.bin"),
			})
			writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{
				baseTask("http", "x.bin", []string{"https://example.invalid/x.bin"}, nil),
				baseTask("http", "y.bin", []string{"https://example.invalid/y.bin"}, nil),
			}))
			beforeTree := treeDigest(t, exportDir)
			opts := runOpts(exportDir, dataDir, fixedNow())
			opts.Conflict = ConflictSkip
			opts.failAt = failAt(tc.stage, tc.point)
			res, err := Run(opts)
			requireCode(t, err, tc.code)
			if res.Status != "failed" {
				t.Fatalf("result status=%s", res.Status)
			}
			if got := activeStoreSHA(t, dataDir); got != baseline {
				t.Fatalf("active store was not restored: got=%s want=%s", got, baseline)
			}
			migrationDir := filepath.Join(dataDir, "migration")
			state, serr := ReadState(migrationDir)
			if serr != nil {
				t.Fatalf("ReadState after failure: %v", serr)
			}
			if state.Phase != PhaseFailed || state.Stage != tc.stage || state.ErrorCode != tc.code || !state.Restored {
				t.Fatalf("bad failed state: %+v", state)
			}
			if state.MigrationID == "" || state.SourceSha256 == "" || state.BackupManifestSha256 == "" || state.NewStoreSha256 == "" {
				t.Fatalf("failed state missing evidence hashes: %+v", state)
			}
			dirs := backupDirNames(t, migrationDir)
			if len(dirs) != 1 || dirs[0] != state.MigrationID {
				t.Fatalf("backup not retained: %v state id=%s", dirs, state.MigrationID)
			}
			if _, _, verr := verifyBackup(filepath.Join(migrationDir, "backups", dirs[0])); verr != nil {
				t.Fatalf("backup verify after failure: %v", verr)
			}
			activeBackup := filepath.Join(migrationDir, "backups", dirs[0], "active", "tasks.json")
			if sum, herr := fileSHA256(activeBackup); herr != nil || sum != baseline {
				t.Fatalf("active backup hash mismatch: %v %s", herr, sum)
			}
			if after := treeDigest(t, exportDir); !reflect.DeepEqual(beforeTree, after) {
				t.Fatalf("export directory changed")
			}

			// Retry after failure succeeds and produces a migrated marker.
			optsRetry := runOpts(exportDir, dataDir, fixedNow())
			optsRetry.Conflict = ConflictSkip
			res2, err2 := Run(optsRetry)
			if err2 != nil {
				t.Fatalf("retry Run: %v", err2)
			}
			if res2.Status != "migrated" || len(readStoreRows(t, dataDir)) != 3 {
				t.Fatalf("retry result=%+v rows=%d", res2, len(readStoreRows(t, dataDir)))
			}
			state2, serr2 := ReadState(migrationDir)
			if serr2 != nil || state2.Phase != PhaseMigrated {
				t.Fatalf("retry marker: %v %+v", serr2, state2)
			}
		})
	}
}

func TestD_ConflictPoliciesAndExistingTarget(t *testing.T) {
	conflictURL := "https://example.invalid/files/c.bin"
	newTask := func() map[string]any {
		return baseTask("http", "new.bin", []string{"https://example.invalid/files/new.bin"}, nil)
	}
	conflictTask := func() map[string]any {
		return baseTask("https", "TEST-ONLY-c.bin", []string{conflictURL}, nil)
	}
	baselineRows := func() []map[string]any {
		return []map[string]any{makeExistingRow("existing-1", "https", conflictURL, "TEST-ONLY-c.bin", "TEST-ONLY-c.bin")}
	}

	t.Run("ask-does-not-overwrite", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		baseline := writeBaselineStore(t, dataDir, baselineRows())
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{conflictTask(), newTask()}))
		res, err := Run(runOpts(exportDir, dataDir, fixedNow()))
		requireCode(t, err, CodeConflict)
		if res.Status != "needs-decision" || res.Counts.Conflicts != 1 {
			t.Fatalf("result=%+v counts=%+v", res.Status, res.Counts)
		}
		if res.Entries[0].Status != EntryConflict || res.Entries[0].Reason != "conflict-ask" {
			t.Fatalf("conflict entry=%+v", res.Entries[0])
		}
		if got := activeStoreSHA(t, dataDir); got != baseline {
			t.Fatalf("active store changed under ask policy")
		}
		migrationDir := filepath.Join(dataDir, "migration")
		if _, serr := os.Stat(filepath.Join(migrationDir, "state.json")); !errors.Is(serr, os.ErrNotExist) {
			t.Fatalf("state unexpectedly written under ask")
		}
		if dirs := backupDirNames(t, migrationDir); len(dirs) != 0 {
			t.Fatalf("backup unexpectedly created under ask: %v", dirs)
		}
	})

	t.Run("skip-keeps-existing-and-adds-new", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		baseline := writeBaselineStore(t, dataDir, baselineRows())
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{conflictTask(), newTask()}))
		opts := runOpts(exportDir, dataDir, fixedNow())
		opts.Conflict = ConflictSkip
		res, err := Run(opts)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.Counts.Skipped != 1 || res.Counts.Added != 1 || res.Entries[0].Status != EntrySkipExisting {
			t.Fatalf("result=%+v entries=%+v", res.Counts, res.Entries)
		}
		rows := readStoreRows(t, dataDir)
		if len(rows) != 2 {
			t.Fatalf("rows=%d want 2", len(rows))
		}
		var foundExisting bool
		for _, r := range rows {
			if r["id"] == "existing-1" {
				foundExisting = true
				if r["total"].(float64) != 10 || r["out"] != "TEST-ONLY-c.bin" {
					t.Fatalf("existing row modified: %+v", r)
				}
			}
		}
		if !foundExisting {
			t.Fatalf("existing row missing")
		}
		backupRoot := filepath.Join(dataDir, "migration", "backups", res.MigrationID)
		sum, herr := fileSHA256(filepath.Join(backupRoot, "active", "tasks.json"))
		if herr != nil || sum != baseline {
			t.Fatalf("pre-switch active store backup mismatch: %v %s", herr, sum)
		}
		if _, _, verr := verifyBackup(backupRoot); verr != nil {
			t.Fatalf("verifyBackup: %v", verr)
		}
	})

	t.Run("rename-adds-new-name-without-overwrite", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		baseline := writeBaselineStore(t, dataDir, baselineRows())
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{conflictTask(), newTask()}))
		opts := runOpts(exportDir, dataDir, fixedNow())
		opts.Conflict = ConflictRename
		res, err := Run(opts)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.Counts.Renamed != 1 || res.Counts.Added != 1 {
			t.Fatalf("counts=%+v", res.Counts)
		}
		if res.Entries[0].Status != EntryRenamed || res.Entries[0].Name != "TEST-ONLY-c.bin (2)" {
			t.Fatalf("renamed entry=%+v", res.Entries[0])
		}
		rows := readStoreRows(t, dataDir)
		if len(rows) != 3 {
			t.Fatalf("rows=%d want 3", len(rows))
		}
		var sawOld, sawRenamed bool
		for _, r := range rows {
			if r["id"] == "existing-1" {
				sawOld = true
				if r["out"] != "TEST-ONLY-c.bin" || r["total"].(float64) != 10 {
					t.Fatalf("existing row modified: %+v", r)
				}
			}
			if r["out"] == "TEST-ONLY-c (2).bin" {
				sawRenamed = true
				if r["state"] != "paused" {
					t.Fatalf("renamed row not paused")
				}
			}
		}
		if !sawOld || !sawRenamed {
			t.Fatalf("missing expected rows: old=%v renamed=%v", sawOld, sawRenamed)
		}
		if after := activeStoreSHA(t, dataDir); after == baseline {
			t.Fatalf("store should differ after rename import")
		}
	})
}

func TestE_MarkerFailureRollbackAndRetry(t *testing.T) {
	for _, point := range []string{"before-write", "after-write"} {
		point := point
		t.Run(point, func(t *testing.T) {
			_, exportDir, dataDir := setupDirs(t)
			baseline := writeBaselineStore(t, dataDir, []map[string]any{
				makeExistingRow("base-1", "https", "https://example.invalid/old.bin", "old.bin", "old.bin"),
			})
			writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{
				baseTask("http", "new.bin", []string{"https://example.invalid/new.bin"}, nil),
			}))
			opts := runOpts(exportDir, dataDir, fixedNow())
			opts.Conflict = ConflictSkip
			opts.failAt = failAt(StageMarker, point)
			res, err := Run(opts)
			requireCode(t, err, CodeMarker)
			if res.Status != "failed" {
				t.Fatalf("result status=%s", res.Status)
			}
			if got := activeStoreSHA(t, dataDir); got != baseline {
				t.Fatalf("active store not restored after marker failure")
			}
			migrationDir := filepath.Join(dataDir, "migration")
			state, serr := ReadState(migrationDir)
			if serr != nil {
				t.Fatalf("ReadState: %v", serr)
			}
			if state.Phase != PhaseFailed || state.Stage != StageMarker || state.ErrorCode != CodeMarker || !state.Restored {
				t.Fatalf("state=%+v", state)
			}
			if state.Phase == PhaseMigrated {
				t.Fatalf("migrated marker survived marker failure")
			}
			rows := readStoreRows(t, dataDir)
			if len(rows) != 1 || rows[0]["id"] != "base-1" {
				t.Fatalf("active store rows not restored: %+v", rows)
			}
			dirs := backupDirNames(t, migrationDir)
			if len(dirs) != 1 {
				t.Fatalf("backups=%v", dirs)
			}
			if _, _, verr := verifyBackup(filepath.Join(migrationDir, "backups", dirs[0])); verr != nil {
				t.Fatalf("backup verify: %v", verr)
			}

			retry := runOpts(exportDir, dataDir, fixedNow())
			retry.Conflict = ConflictSkip
			res2, err2 := Run(retry)
			if err2 != nil {
				t.Fatalf("retry Run: %v", err2)
			}
			if res2.Status != "migrated" || len(readStoreRows(t, dataDir)) != 2 {
				t.Fatalf("retry result=%+v", res2)
			}
			state2, serr2 := ReadState(migrationDir)
			if serr2 != nil || state2.Phase != PhaseMigrated || state2.NewStoreSha256 != res2.NewStoreSha256 {
				t.Fatalf("retry marker: %v %+v", serr2, state2)
			}
		})
	}
}

func writeBackupManifest(t *testing.T, migrationDir, name string, at time.Time) {
	t.Helper()
	dir := filepath.Join(migrationDir, "backups", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	m := BackupManifest{
		Schema:      BackupManifestSchema,
		MigrationID: name,
		SourceDir:   "/synthetic/source",
		CreatedAt:   at.UTC().Format(time.RFC3339Nano),
		Files:       []BackupFile{},
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "backup-manifest.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestF_BackupRetention(t *testing.T) {
	now := fixedNow()
	day := 24 * time.Hour
	t.Run("keep-newest-two-or-within-30-days", func(t *testing.T) {
		dir := t.TempDir()
		writeBackupManifest(t, dir, "b1-old90", now.Add(-90*day))
		writeBackupManifest(t, dir, "b2-old60", now.Add(-60*day))
		writeBackupManifest(t, dir, "b3-old40", now.Add(-40*day))
		writeBackupManifest(t, dir, "b4-recent10", now.Add(-10*day))
		res, err := PruneBackups(dir, RetentionOptions{Now: func() time.Time { return now }})
		if err != nil {
			t.Fatalf("PruneBackups: %v", err)
		}
		if !contains(res.Kept, "b4-recent10") || !contains(res.Kept, "b3-old40") {
			t.Fatalf("newest two not kept: %+v", res)
		}
		if !contains(res.Removed, "b1-old90") || !contains(res.Removed, "b2-old60") {
			t.Fatalf("old backups not removed: %+v", res)
		}
	})

	t.Run("fewer-than-two-backups-kept", func(t *testing.T) {
		dir := t.TempDir()
		writeBackupManifest(t, dir, "c1-old100", now.Add(-100*day))
		writeBackupManifest(t, dir, "c2-recent20", now.Add(-20*day))
		res, err := PruneBackups(dir, RetentionOptions{Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Removed) != 0 || len(res.Kept) != 2 {
			t.Fatalf("both backups should be kept by min-keep: %+v", res)
		}
	})

	t.Run("second-newest-old-kept-oldest-removed", func(t *testing.T) {
		dir := t.TempDir()
		writeBackupManifest(t, dir, "d1-old100", now.Add(-100*day))
		writeBackupManifest(t, dir, "d2-old80", now.Add(-80*day))
		writeBackupManifest(t, dir, "d3-recent5", now.Add(-5*day))
		res, err := PruneBackups(dir, RetentionOptions{Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}
		if !contains(res.Kept, "d3-recent5") || !contains(res.Kept, "d2-old80") || !contains(res.Removed, "d1-old100") {
			t.Fatalf("unexpected retention: %+v", res)
		}
	})

	t.Run("protected-and-unreadable-kept", func(t *testing.T) {
		dir := t.TempDir()
		writeBackupManifest(t, dir, "p1-protected-old", now.Add(-100*day))
		writeBackupManifest(t, dir, "p2-old80", now.Add(-80*day))
		writeBackupManifest(t, dir, "p3-old70", now.Add(-70*day))
		writeBackupManifest(t, dir, "p4-old60", now.Add(-60*day))
		if err := os.MkdirAll(filepath.Join(dir, "backups", "bad-no-manifest"), 0o755); err != nil {
			t.Fatal(err)
		}
		res, err := PruneBackups(dir, RetentionOptions{Now: func() time.Time { return now }, ProtectedID: "p1-protected-old"})
		if err != nil {
			t.Fatal(err)
		}
		for _, keep := range []string{"p1-protected-old", "p3-old70", "p4-old60", "bad-no-manifest"} {
			if !contains(res.Kept, keep) {
				t.Fatalf("expected %s kept: %+v", keep, res)
			}
		}
		if !contains(res.Removed, "p2-old80") {
			t.Fatalf("expected p2 removed: %+v", res)
		}
	})

	t.Run("successful-run-prunes-older-backups", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		migrationDir := filepath.Join(dataDir, "migration")
		writeBackupManifest(t, migrationDir, "old-90", now.Add(-90*day))
		writeBackupManifest(t, migrationDir, "old-60", now.Add(-60*day))
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{
			baseTask("http", "a.bin", []string{"https://example.invalid/a.bin"}, nil),
		}))
		res, err := Run(runOpts(exportDir, dataDir, now))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		dirs := backupDirNames(t, migrationDir)
		if len(dirs) != 2 || !contains(dirs, res.MigrationID) || !contains(dirs, "old-60") {
			t.Fatalf("unexpected backups after prune: %v", dirs)
		}
		if _, err := os.Stat(filepath.Join(migrationDir, "backups", "old-90")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("old-90 should be pruned")
		}
		if res.Retention == nil || !contains(res.Retention.Removed, "old-90") {
			t.Fatalf("retention result=%+v", res.Retention)
		}
	})
}

func TestG_PostSuccessRollback(t *testing.T) {
	t.Run("restores-previous-store-and-state", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		baseline := writeBaselineStore(t, dataDir, []map[string]any{
			makeExistingRow("base-1", "https", "https://example.invalid/old.bin", "old.bin", "old.bin"),
		})
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{
			baseTask("http", "x.bin", []string{"https://example.invalid/x.bin"}, nil),
			baseTask("http", "y.bin", []string{"https://example.invalid/y.bin"}, nil),
		}))
		beforeTree := treeDigest(t, exportDir)
		opts := runOpts(exportDir, dataDir, fixedNow())
		opts.Conflict = ConflictSkip
		res, err := Run(opts)
		if err != nil || res.Status != "migrated" {
			t.Fatalf("Run: %v %+v", err, res)
		}
		if len(readStoreRows(t, dataDir)) != 3 {
			t.Fatalf("expected 3 rows after migration")
		}
		migrationDir := filepath.Join(dataDir, "migration")
		rb, rerr := Rollback(RollbackOptions{DataDir: dataDir, MigrationDir: migrationDir, Now: func() time.Time { return fixedNow().Add(time.Hour) }})
		if rerr != nil {
			t.Fatalf("Rollback: %v", rerr)
		}
		if rb.Status != "rolled-back" || rb.RestoredSha256 != baseline || rb.RemovedStore {
			t.Fatalf("rollback result=%+v", rb)
		}
		if got := activeStoreSHA(t, dataDir); got != baseline {
			t.Fatalf("active store not restored: %s != %s", got, baseline)
		}
		rows := readStoreRows(t, dataDir)
		if len(rows) != 1 || rows[0]["id"] != "base-1" {
			t.Fatalf("unexpected restored rows: %+v", rows)
		}
		state, serr := ReadState(migrationDir)
		if serr != nil || state.Phase != PhaseRolledBack || state.MigrationID != res.MigrationID || !state.Restored {
			t.Fatalf("state after rollback: %v %+v", serr, state)
		}
		history := filepath.Join(migrationDir, "history", "state-migrated-"+res.MigrationID+".json")
		histBytes, herr := os.ReadFile(history)
		if herr != nil || !strings.Contains(string(histBytes), `"phase": "migrated"`) {
			t.Fatalf("migrated marker archive missing: %v", herr)
		}
		if _, _, verr := verifyBackup(filepath.Join(migrationDir, "backups", res.MigrationID)); verr != nil {
			t.Fatalf("backup changed by rollback: %v", verr)
		}
		if after := treeDigest(t, exportDir); !reflect.DeepEqual(beforeTree, after) {
			t.Fatalf("export directory changed by rollback")
		}
		if _, err := Rollback(RollbackOptions{DataDir: dataDir, MigrationDir: migrationDir}); err == nil {
			t.Fatalf("second rollback should fail after phase=rolled-back")
		} else {
			requireCode(t, err, CodeState)
		}
		// A rolled-back state allows a fresh import without AllowRerun.
		optsRetry := runOpts(exportDir, dataDir, fixedNow())
		optsRetry.Conflict = ConflictSkip
		res2, err2 := Run(optsRetry)
		if err2 != nil || res2.Status != "migrated" || len(readStoreRows(t, dataDir)) != 3 {
			t.Fatalf("rerun after rollback: %v %+v", err2, res2)
		}
	})

	t.Run("removes-store-when-none-existed-before", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{
			baseTask("http", "a.bin", []string{"https://example.invalid/a.bin"}, nil),
		}))
		res, err := Run(runOpts(exportDir, dataDir, fixedNow()))
		if err != nil || res.Status != "migrated" {
			t.Fatalf("Run: %v %+v", err, res)
		}
		rb, rerr := Rollback(RollbackOptions{DataDir: dataDir})
		if rerr != nil {
			t.Fatalf("Rollback: %v", rerr)
		}
		if !rb.RemovedStore || rb.RestoredSha256 != "" {
			t.Fatalf("rollback result=%+v", rb)
		}
		if _, serr := os.Stat(filepath.Join(dataDir, "db", "tasks.json")); !errors.Is(serr, os.ErrNotExist) {
			t.Fatalf("active store should be removed")
		}
		state, _ := ReadState(filepath.Join(dataDir, "migration"))
		if state.Phase != PhaseRolledBack {
			t.Fatalf("state=%+v", state)
		}
	})

	t.Run("keeps-store-changed-after-migration", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{
			baseTask("http", "a.bin", []string{"https://example.invalid/a.bin"}, nil),
		}))
		res, err := Run(runOpts(exportDir, dataDir, fixedNow()))
		if err != nil || res.Status != "migrated" {
			t.Fatalf("Run: %v %+v", err, res)
		}
		storePath := filepath.Join(dataDir, "db", "tasks.json")
		changed := append([]byte(" "), mustRead(t, storePath)...)
		if err := os.WriteFile(storePath, changed, 0o644); err != nil {
			t.Fatal(err)
		}
		changedSha := sha256Hex(changed)
		_, rerr := Rollback(RollbackOptions{DataDir: dataDir})
		requireCode(t, rerr, CodeConflictWithNew)
		if got := activeStoreSHA(t, dataDir); got != changedSha {
			t.Fatalf("rollback modified changed active store")
		}
		state, _ := ReadState(filepath.Join(dataDir, "migration"))
		if state.Phase != PhaseMigrated {
			t.Fatalf("state should remain migrated, got %s", state.Phase)
		}
	})

	t.Run("rollback-accepts-failed-state", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		baseline := writeBaselineStore(t, dataDir, []map[string]any{
			makeExistingRow("base-1", "https", "https://example.invalid/old.bin", "old.bin", "old.bin"),
		})
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{
			baseTask("http", "a.bin", []string{"https://example.invalid/a.bin"}, nil),
		}))
		opts := runOpts(exportDir, dataDir, fixedNow())
		opts.Conflict = ConflictSkip
		opts.failAt = failAt(StageVerify, "after-check")
		if _, err := Run(opts); err == nil {
			t.Fatalf("expected injected verify failure")
		} else {
			requireCode(t, err, CodeVerify)
		}
		migrationDir := filepath.Join(dataDir, "migration")
		failed, serr := ReadState(migrationDir)
		if serr != nil || failed.Phase != PhaseFailed || !failed.StoreSwitched {
			t.Fatalf("expected failed+switched state: %v %+v", serr, failed)
		}
		rb, rerr := Rollback(RollbackOptions{DataDir: dataDir})
		if rerr != nil {
			t.Fatalf("Rollback on failed state: %v", rerr)
		}
		if rb.Status != "rolled-back" || activeStoreSHA(t, dataDir) != baseline {
			t.Fatalf("failed-state rollback result=%+v", rb)
		}
		if _, herr := os.Stat(filepath.Join(migrationDir, "history", "state-failed-"+failed.MigrationID+".json")); herr != nil {
			t.Fatalf("failed state archive missing: %v", herr)
		}
	})

	t.Run("rollback-failed-before-switch-is-safe", func(t *testing.T) {
		_, exportDir, dataDir := setupDirs(t)
		writeJSON(t, filepath.Join(exportDir, "tasks.json"), baseExport([]any{
			baseTask("http", "a.bin", []string{"https://example.invalid/a.bin"}, nil),
		}))
		opts := runOpts(exportDir, dataDir, fixedNow())
		opts.failAt = failAt(StageStaging, "before-write")
		if _, err := Run(opts); err == nil {
			t.Fatalf("expected injected staging failure")
		} else {
			requireCode(t, err, CodeStage)
		}
		failed, _ := ReadState(filepath.Join(dataDir, "migration"))
		if failed.StoreSwitched {
			t.Fatalf("state should record storeSwitched=false")
		}
		rb, rerr := Rollback(RollbackOptions{DataDir: dataDir})
		if rerr != nil {
			t.Fatalf("Rollback: %v", rerr)
		}
		if rb.RemovedStore || rb.Status != "rolled-back" {
			t.Fatalf("rollback result=%+v", rb)
		}
		if _, serr := os.Stat(filepath.Join(dataDir, "db", "tasks.json")); !errors.Is(serr, os.ErrNotExist) {
			t.Fatalf("active store should still be absent")
		}
	})
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestH_BatchDedupeAndSanitize(t *testing.T) {
	_, exportDir, dataDir := setupDirs(t)
	content := []byte("hello completed\n")
	sum := sha256Hex(content)
	if err := os.MkdirAll(filepath.Join(exportDir, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exportDir, "files", "comp.bin"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	dup1 := baseTask("http", "dup", []string{"https://example.invalid/a", "https://example.invalid/b"}, nil)
	dup2 := baseTask("http", "dup", []string{"https://example.invalid/b", "https://example.invalid/a"}, nil)
	trav := baseTask("https", "trav", []string{"https://example.invalid/trav"}, map[string]any{
		"savePathHint": "../../etc/evil.sh",
	})
	comp := baseTask("https", "comp.bin", []string{"https://example.invalid/comp.bin"}, map[string]any{
		"status":         "completed",
		"totalBytes":     len(content),
		"completedBytes": len(content),
		"savePathHint":   "files/comp.bin",
		"sha256":         sum,
	})
	exp := baseExport([]any{dup1, dup2, trav, comp})
	exp["settings"] = map[string]any{"downloadDir": "../bad", "maxConcurrent": 999}
	writeJSON(t, filepath.Join(exportDir, "tasks.json"), exp)

	res, err := Run(runOpts(exportDir, dataDir, fixedNow()))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Counts.Total != 4 || res.Counts.Added != 3 || res.Counts.Skipped != 1 || res.Counts.Failed != 0 {
		t.Fatalf("counts=%+v", res.Counts)
	}
	if res.Entries[1].Status != EntrySkipDuplicate || !strings.Contains(res.Entries[1].Reason, "duplicate-in-batch:0") {
		t.Fatalf("duplicate entry=%+v", res.Entries[1])
	}
	if !res.Entries[3].CompletedFileVerified {
		t.Fatalf("completed link not verified: %+v", res.Entries[3])
	}
	if res.Settings.DownloadDir != "" || res.Settings.MaxConcurrent != DefaultMaxConcurrent || len(res.Settings.Issues) != 2 {
		t.Fatalf("settings=%+v", res.Settings)
	}
	rows := readStoreRows(t, dataDir)
	if len(rows) != 3 {
		t.Fatalf("rows=%d want 3", len(rows))
	}
	outs := map[string]bool{}
	for _, r := range rows {
		outs[r["out"].(string)] = true
		if r["state"] != "paused" {
			t.Fatalf("row not paused: %+v", r)
		}
	}
	if !outs["evil.sh"] || !outs["comp.bin"] || !outs["dup"] {
		t.Fatalf("unexpected outs: %v", outs)
	}
	if !fileExists(filepath.Join(exportDir, "files", "comp.bin")) {
		t.Fatalf("export completed file was removed")
	}
	// Identity ignores URL order and hashes kind|sorted urls|name.
	if Identity("http", []string{"b", "a"}, "dup") != Identity("http", []string{"a", "b"}, "dup") {
		t.Fatalf("identity is not URL-order independent")
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
