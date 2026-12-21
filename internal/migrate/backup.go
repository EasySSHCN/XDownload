package migrate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// writeFileAtomic writes data through a temp file in the same directory,
// fsyncs it and renames it over path.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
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
	if err := os.Chmod(tmp, perm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// createBackup copies every regular file under sourceDir into
// backupRoot/source, writes backup-manifest.json and verifies the copy by
// recomputing each size and SHA-256. It returns the manifest file SHA-256.
func createBackup(sourceDir, backupRoot, migrationID string, now time.Time) (string, *Error) {
	info, err := os.Stat(sourceDir)
	if err != nil || !info.IsDir() {
		return "", errf(CodeBackup, StageBackup, "source directory unavailable: %s", sourceDir)
	}
	if _, err := os.Stat(backupRoot); err == nil {
		return "", errf(CodeBackup, StageBackup, "backup directory already exists: %s", backupRoot)
	}
	srcCopy := filepath.Join(backupRoot, "source")
	if err := os.MkdirAll(srcCopy, 0o755); err != nil {
		return "", errf(CodeBackup, StageBackup, "create backup directory: %v", err)
	}
	manifest := BackupManifest{
		Schema:      BackupManifestSchema,
		MigrationID: migrationID,
		SourceDir:   sourceDir,
		CreatedAt:   now.UTC().Format(time.RFC3339Nano),
		Files:       []BackupFile{},
	}
	walkErr := filepath.WalkDir(sourceDir, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		rel, rerr := filepath.Rel(sourceDir, path)
		if rerr != nil {
			return rerr
		}
		if rel == "." {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("symlink not allowed in export source: " + relSlash)
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(srcCopy, filepath.FromSlash(rel)), 0o755)
		}
		if !d.Type().IsRegular() {
			return errors.New("non-regular file in export source: " + relSlash)
		}
		fi, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		sum, cerr := copyFileWithSHA(path, filepath.Join(srcCopy, filepath.FromSlash(rel)))
		if cerr != nil {
			return cerr
		}
		_ = os.Chtimes(filepath.Join(srcCopy, filepath.FromSlash(rel)), fi.ModTime(), fi.ModTime())
		manifest.Files = append(manifest.Files, BackupFile{
			Path:   relSlash,
			Size:   fi.Size(),
			SHA256: sum,
			MTime:  fi.ModTime().UTC().Format(time.RFC3339Nano),
		})
		return nil
	})
	if walkErr != nil {
		return "", errf(CodeBackup, StageBackup, "backup source: %v", walkErr)
	}
	sort.Slice(manifest.Files, func(i, j int) bool { return manifest.Files[i].Path < manifest.Files[j].Path })
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", errf(CodeBackup, StageBackup, "marshal backup manifest: %v", err)
	}
	data = append(data, '\n')
	manifestPath := filepath.Join(backupRoot, "backup-manifest.json")
	if err := writeFileAtomic(manifestPath, data, 0o644); err != nil {
		return "", errf(CodeBackup, StageBackup, "write backup manifest: %v", err)
	}
	verifiedManifest, manifestSha, verr := verifyBackup(backupRoot)
	if verr != nil {
		return "", verr
	}
	if verifiedManifest.MigrationID != migrationID || len(verifiedManifest.Files) != len(manifest.Files) {
		return "", errf(CodeBackup, StageBackup, "backup manifest readback mismatch")
	}
	return manifestSha, nil
}

func copyFileWithSHA(src, dst string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), in); err != nil {
		_ = out.Close()
		return "", err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// verifyBackup recomputes size and SHA-256 for every manifest entry. It also
// returns the SHA-256 of the manifest bytes read from disk.
func verifyBackup(backupRoot string) (*BackupManifest, string, *Error) {
	manifestPath := filepath.Join(backupRoot, "backup-manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, "", errf(CodeBackup, StageBackup, "read backup manifest: %v", err)
	}
	var m BackupManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, "", errf(CodeBackup, StageBackup, "parse backup manifest: %v", err)
	}
	if m.Schema != BackupManifestSchema {
		return nil, "", errf(CodeBackup, StageBackup, "backup manifest schema mismatch")
	}
	srcCopy := filepath.Join(backupRoot, "source")
	for _, f := range m.Files {
		if f.Path == "" || strings.HasPrefix(f.Path, "/") || strings.Contains(f.Path, "..") {
			return nil, "", errf(CodeBackup, StageBackup, "unsafe manifest path %q", f.Path)
		}
		full := filepath.Join(srcCopy, filepath.FromSlash(f.Path))
		info, err := os.Lstat(full)
		if err != nil {
			return nil, "", errf(CodeBackup, StageBackup, "backup file missing: %s", f.Path)
		}
		if !info.Mode().IsRegular() || info.Size() != f.Size {
			return nil, "", errf(CodeBackup, StageBackup, "backup file size mismatch: %s", f.Path)
		}
		sum, err := fileSHA256(full)
		if err != nil {
			return nil, "", errf(CodeBackup, StageBackup, "hash backup file %s: %v", f.Path, err)
		}
		if sum != f.SHA256 {
			return nil, "", errf(CodeBackup, StageBackup, "backup file hash mismatch: %s", f.Path)
		}
	}
	return &m, sha256Hex(data), nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// PruneBackups removes backups that are neither among the newest MinKeep
// backups nor younger than Days days. A backup is kept when either condition
// holds; the backup named ProtectedID is always kept.
func PruneBackups(migrationDir string, opts RetentionOptions) (*RetentionResult, *Error) {
	minKeep := opts.MinKeep
	if minKeep <= 0 {
		minKeep = DefaultRetentionCount
	}
	days := opts.Days
	if days <= 0 {
		days = DefaultRetentionDays
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn().UTC()
	res := &RetentionResult{Kept: []string{}, Removed: []string{}}
	backupsDir := filepath.Join(migrationDir, "backups")
	entries, err := os.ReadDir(backupsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return res, nil
		}
		return res, errf(CodeRetention, StagePrune, "list backups: %v", err)
	}
	type backupInfo struct {
		name string
		at   time.Time
	}
	var list []backupInfo
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		manifestPath := filepath.Join(backupsDir, e.Name(), "backup-manifest.json")
		data, rerr := os.ReadFile(manifestPath)
		if rerr != nil {
			// Unknown/unreadable backup contents are kept conservatively.
			res.Kept = append(res.Kept, e.Name())
			continue
		}
		var m BackupManifest
		if jerr := json.Unmarshal(data, &m); jerr != nil {
			res.Kept = append(res.Kept, e.Name())
			continue
		}
		at, terr := time.Parse(time.RFC3339Nano, m.CreatedAt)
		if terr != nil {
			res.Kept = append(res.Kept, e.Name())
			continue
		}
		list = append(list, backupInfo{name: e.Name(), at: at.UTC()})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].at.Equal(list[j].at) {
			return list[i].name > list[j].name
		}
		return list[i].at.After(list[j].at)
	})
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	for i, b := range list {
		keep := i < minKeep || !b.at.Before(cutoff) || b.name == opts.ProtectedID
		if keep {
			res.Kept = append(res.Kept, b.name)
			continue
		}
		if rerr := os.RemoveAll(filepath.Join(backupsDir, b.name)); rerr != nil {
			res.Errors = append(res.Errors, b.name+": "+rerr.Error())
			res.Kept = append(res.Kept, b.name)
			continue
		}
		res.Removed = append(res.Removed, b.name)
	}
	return res, nil
}
