package migrate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// exportEnvelope is the frozen top-level xdownload-legacy-export@1 shape.
// Unknown fields are rejected by the strict decoder.
type exportEnvelope struct {
	Schema     string                     `json:"schema"`
	ExportedAt int64                      `json:"exportedAt"`
	AppVersion string                     `json:"appVersion"`
	Platform   string                     `json:"platform"`
	Mode       string                     `json:"mode"`
	Settings   map[string]json.RawMessage `json:"settings"`
	Tasks      []json.RawMessage          `json:"tasks"`
}

type exportTask struct {
	Kind           string   `json:"kind"`
	URLs           []string `json:"urls"`
	Name           string   `json:"name"`
	Status         string   `json:"status"`
	TotalBytes     int64    `json:"totalBytes"`
	CompletedBytes int64    `json:"completedBytes"`
	SavePathHint   string   `json:"savePathHint"`
	SHA256         string   `json:"sha256"`
	ETag           string   `json:"etag"`
	LastModified   string   `json:"lastModified"`
	CreatedAt      int64    `json:"createdAt"`
	UpdatedAt      int64    `json:"updatedAt"`
	FinishedAt     int64    `json:"finishedAt"`
}

type parsedExport struct {
	Path     string
	Dir      string
	SHA256   string
	Tasks    []*Task // aligned with Entries by source index; nil for failed entries
	Entries  []EntryResult
	Settings Settings
}

// parseExport reads and strictly validates the export JSON. Any sensitive key
// anywhere in the document fails the whole batch before backup or writes.
func parseExport(exportPath, exportDir string, nowUnix int64) (*parsedExport, *Error) {
	data, err := os.ReadFile(exportPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errf(CodeIO, StagePreflight, "export file not found: %s", exportPath)
		}
		return nil, errf(CodeIO, StagePreflight, "read export: %v", err)
	}
	if !utf8.Valid(data) {
		return nil, errf(CodeFormat, StagePreflight, "export is not valid UTF-8")
	}
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		return nil, errf(CodeFormat, StagePreflight, "export must be UTF-8 without BOM")
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errf(CodeFormat, StagePreflight, "export is empty")
	}

	var raw any
	rawDec := json.NewDecoder(bytes.NewReader(trimmed))
	rawDec.UseNumber()
	if err := rawDec.Decode(&raw); err != nil {
		return nil, errf(CodeFormat, StagePreflight, "invalid JSON: %v", err)
	}
	var extra any
	if err := rawDec.Decode(&extra); err != io.EOF {
		return nil, errf(CodeFormat, StagePreflight, "trailing data after JSON value")
	}

	hits := scanSensitive(raw, "$")
	if len(hits) > 0 {
		return nil, errf(CodeSensitive, StagePreflight, "sensitive keys present: %s", strings.Join(limitStrings(hits, 8), ", "))
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return nil, errf(CodeFormat, StagePreflight, "top-level JSON object required: %v", err)
	}
	if _, ok := root["tasks"]; !ok {
		return nil, errf(CodeSchema, StagePreflight, "missing required field: tasks")
	}
	if strings.TrimSpace(string(root["tasks"])) == "null" {
		return nil, errf(CodeSchema, StagePreflight, "tasks must be an array")
	}

	var env exportEnvelope
	if err := decodeStrict(trimmed, &env); err != nil {
		return nil, errf(CodeSchema, StagePreflight, "schema mismatch: %v", err)
	}
	if env.Schema != ExportSchema {
		return nil, errf(CodeSchema, StagePreflight, "unsupported schema %q; want %q", env.Schema, ExportSchema)
	}

	settings, settingsIssues, serr := parseSettings(env.Settings)
	if serr != nil {
		return nil, serr
	}

	parsed := &parsedExport{
		Path:     exportPath,
		Dir:      exportDir,
		SHA256:   sha256Hex(data),
		Settings: settings,
	}
	if len(settingsIssues) > 0 && len(parsed.Settings.Issues) == 0 {
		parsed.Settings.Issues = settingsIssues
	}
	parsed.Entries = make([]EntryResult, len(env.Tasks))
	parsed.Tasks = make([]*Task, len(env.Tasks))
	for i, rawTask := range env.Tasks {
		entry := EntryResult{Index: i, Status: EntryFail}
		var t exportTask
		if err := decodeStrict(rawTask, &t); err != nil {
			entry.Reason = "invalid-task"
			entry.Issues = append(entry.Issues, err.Error())
			parsed.Entries[i] = entry
			continue
		}
		task, issues, nerr := normalizeTask(t, i, exportDir, nowUnix)
		if nerr != nil {
			entry.Reason = nerr.Detail
			entry.Issues = append(entry.Issues, issues...)
			parsed.Entries[i] = entry
			continue
		}
		entry.Identity = task.Identity
		entry.Kind = task.Kind
		entry.Name = task.Name
		entry.Status = EntryAdd
		entry.Issues = append(entry.Issues, issues...)
		entry.CompletedFileVerified = task.CompletedFileLinked
		parsed.Entries[i] = entry
		parsed.Tasks[i] = task
	}
	return parsed, nil
}

func decodeStrict(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

// scanSensitive walks decoded JSON and returns key paths of sensitive keys.
// Values are never included in the returned strings.
func scanSensitive(v any, path string) []string {
	var hits []string
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			childPath := path + "." + k
			if isSensitiveKey(k) {
				hits = append(hits, childPath)
			}
			hits = append(hits, scanSensitive(child, childPath)...)
		}
	case []any:
		for i, child := range x {
			hits = append(hits, scanSensitive(child, fmt.Sprintf("%s[%d]", path, i))...)
		}
	}
	return hits
}

func normalizedKey(k string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(k) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isSensitiveKey(k string) bool {
	n := normalizedKey(k)
	if n == "" {
		return false
	}
	switch n {
	case "header", "headers", "cookie", "cookies", "proxy", "proxyauth",
		"proxyuser", "proxypass", "proxypassword", "authorization", "auth",
		"token", "password", "passwd", "secret", "clientsecret", "apikey",
		"credential", "credentials", "headersref", "proxyref",
		"gatewaytoken", "rpctoken", "enginetoken", "setcookie":
		return true
	}
	for _, marker := range []string{"password", "passwd", "secret", "cookie", "authorization", "credential"} {
		if strings.Contains(n, marker) {
			return true
		}
	}
	if strings.HasSuffix(n, "token") || strings.HasSuffix(n, "headers") {
		return true
	}
	if strings.HasPrefix(n, "proxy") {
		return true
	}
	return false
}

func limitStrings(in []string, n int) []string {
	if len(in) <= n {
		return in
	}
	return in[:n]
}

func parseSettings(raw map[string]json.RawMessage) (Settings, []string, *Error) {
	var s Settings
	var issues []string
	if raw == nil {
		return s, nil, nil
	}
	if v, ok := raw["downloadDir"]; ok {
		var dir string
		if err := json.Unmarshal(v, &dir); err != nil {
			issues = append(issues, "settings.downloadDir invalid type; ignored")
		} else if safeRelHint(dir) {
			s.DownloadDir = filepath.ToSlash(strings.TrimSpace(dir))
		} else {
			issues = append(issues, "settings.downloadDir unsafe path hint; ignored")
		}
	}
	if v, ok := raw["maxConcurrent"]; ok {
		var n int
		if err := json.Unmarshal(v, &n); err != nil {
			issues = append(issues, "settings.maxConcurrent invalid type; default used")
			s.MaxConcurrent = DefaultMaxConcurrent
		} else if n < 1 || n > 64 {
			issues = append(issues, "settings.maxConcurrent out of range; default used")
			s.MaxConcurrent = DefaultMaxConcurrent
		} else {
			s.MaxConcurrent = n
		}
	}
	return s, issues, nil
}

func safeRelHint(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	if strings.ContainsRune(p, 0) {
		return false
	}
	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") {
		return false
	}
	cleaned := filepath.ToSlash(filepath.Clean(p))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return false
	}
	return true
}

func normalizeTask(t exportTask, index int, exportDir string, nowUnix int64) (*Task, []string, *Error) {
	var issues []string
	kind, ok := normalizeKind(t.Kind)
	if !ok {
		return nil, nil, errf(CodeSchema, StageNormalize, "unsupported kind %q", trimDetail(t.Kind, 32))
	}
	name := strings.TrimSpace(t.Name)
	if name == "" || strings.ContainsRune(name, 0) {
		return nil, nil, errf(CodeSchema, StageNormalize, "name required and must be printable")
	}
	if len(t.URLs) == 0 {
		return nil, nil, errf(CodeSchema, StageNormalize, "urls required")
	}
	urls := make([]string, 0, len(t.URLs))
	for _, rawURL := range t.URLs {
		u := strings.TrimSpace(rawURL)
		if u == "" {
			return nil, nil, errf(CodeSchema, StageNormalize, "urls contains an empty value")
		}
		if reason := checkURL(kind, u); reason != "" {
			return nil, nil, errf(CodeSchema, StageNormalize, "%s", reason)
		}
		urls = append(urls, u)
	}
	status := strings.ToLower(strings.TrimSpace(t.Status))
	if status == "" {
		status = "paused"
	}
	switch status {
	case "completed", "downloading", "paused", "error":
	default:
		return nil, nil, errf(CodeSchema, StageNormalize, "unsupported status %q", trimDetail(status, 32))
	}
	if t.TotalBytes < 0 || t.CompletedBytes < 0 {
		return nil, nil, errf(CodeSchema, StageNormalize, "byte counters must be non-negative")
	}
	if t.TotalBytes > 0 && t.CompletedBytes > t.TotalBytes {
		return nil, nil, errf(CodeSchema, StageNormalize, "completedBytes exceeds totalBytes")
	}
	sha := strings.ToLower(strings.TrimSpace(t.SHA256))
	if sha != "" && !isHex64(sha) {
		return nil, nil, errf(CodeSchema, StageNormalize, "sha256 must be 64 hex characters")
	}
	createdAt := t.CreatedAt
	if createdAt < 0 {
		createdAt = 0
	}
	if createdAt == 0 && nowUnix > 0 {
		createdAt = nowUnix
	}
	updatedAt := t.UpdatedAt
	if updatedAt < 0 {
		updatedAt = 0
	}
	finishedAt := t.FinishedAt
	if finishedAt < 0 {
		finishedAt = 0
	}

	task := &Task{
		Kind:           kind,
		URLs:           urls,
		Name:           name,
		Out:            safeOut(t.SavePathHint, name, index),
		Status:         "paused",
		SourceStatus:   status,
		TotalBytes:     t.TotalBytes,
		CompletedBytes: t.CompletedBytes,
		ETag:           strings.TrimSpace(t.ETag),
		LastModified:   strings.TrimSpace(t.LastModified),
		SavePathHint:   strings.TrimSpace(t.SavePathHint),
		SHA256:         sha,
		CreatedAt:      createdAt,
		UpdatedAt:      updatedAt,
		FinishedAt:     finishedAt,
	}
	task.Identity = Identity(kind, urls, name)

	if status == "completed" {
		linked, rel, verifyIssue := verifyCompletedFile(exportDir, task)
		if linked {
			task.CompletedFileLinked = true
			task.CompletedFile = rel
		} else {
			issues = append(issues, verifyIssue)
			// Completed source tasks are imported as paused unless the file is
			// verifiably present. This increment records the link check only;
			// copying into workDir is left to the next increment.
			issues = append(issues, "completed-downgraded-paused")
		}
	}
	return task, issues, nil
}

func normalizeKind(k string) (string, bool) {
	k = strings.ToLower(strings.TrimSpace(k))
	switch k {
	case "http", "https", "hls", "magnet":
		return k, true
	case "bt", "bittorrent":
		return "bittorrent", true
	}
	return "", false
}

func checkURL(kind, raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return "url is not an absolute URI"
	}
	if u.User != nil {
		return "url contains embedded credentials"
	}
	for key := range u.Query() {
		if isSensitiveKey(key) {
			return "url contains a sensitive query parameter"
		}
	}
	scheme := strings.ToLower(u.Scheme)
	switch kind {
	case "magnet":
		if scheme != "magnet" {
			return "magnet task requires a magnet: url"
		}
	case "bittorrent":
		if scheme != "magnet" && scheme != "http" && scheme != "https" {
			return "bittorrent task requires magnet/http/https url"
		}
	default:
		if scheme != "http" && scheme != "https" {
			return "http/https/hls task requires an http(s) url"
		}
		if u.Host == "" {
			return "url is missing a host"
		}
	}
	return ""
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// safeOut takes only the final path segment of savePathHint (falling back to
// the display name), removing traversal and separators.
func safeOut(hint, name string, index int) string {
	clean := func(s string) string {
		s = strings.ReplaceAll(s, "\\", "/")
		s = strings.TrimSpace(s)
		s = strings.TrimRight(s, "/")
		if i := strings.LastIndex(s, "/"); i >= 0 {
			s = s[i+1:]
		}
		s = strings.TrimSpace(s)
		if s == "" || s == "." || s == ".." {
			return ""
		}
		var b strings.Builder
		for _, r := range s {
			if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"|?*`, r) || r == '/' || r == '\\' {
				b.WriteRune('_')
				continue
			}
			b.WriteRune(r)
		}
		out := strings.Trim(b.String(), ". ")
		return out
	}
	for _, candidate := range []string{hint, name} {
		if out := clean(candidate); out != "" {
			return out
		}
	}
	return fmt.Sprintf("task-%d.bin", index+1)
}

func verifyCompletedFile(exportDir string, task *Task) (bool, string, string) {
	if exportDir == "" {
		return false, "", "completed-file-missing"
	}
	if task.SHA256 == "" {
		return false, "", "completed-sha-missing"
	}
	rel := "files/" + task.Out
	full := filepath.Join(exportDir, filepath.FromSlash(rel))
	info, err := os.Lstat(full)
	if err != nil {
		return false, "", "completed-file-missing"
	}
	if !info.Mode().IsRegular() {
		return false, "", "completed-file-not-regular"
	}
	if task.TotalBytes > 0 && info.Size() != task.TotalBytes {
		return false, "", "completed-size-mismatch"
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return false, "", "completed-file-unreadable"
	}
	if sha256Hex(b) != task.SHA256 {
		return false, "", "completed-sha-mismatch"
	}
	return true, rel, ""
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Identity implements the frozen dedupe key: sha256(kind|sorted urls|name).
func Identity(kind string, urls []string, name string) string {
	sorted := append([]string(nil), urls...)
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j] < sorted[i] {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	h := sha256.New()
	h.Write([]byte(strings.ToLower(strings.TrimSpace(kind))))
	h.Write([]byte("|"))
	h.Write([]byte(strings.Join(sorted, "\n")))
	h.Write([]byte("|"))
	h.Write([]byte(name))
	return hex.EncodeToString(h.Sum(nil))
}
