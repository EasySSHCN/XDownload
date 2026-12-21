package enginefacade

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Storage target refs.  `private` and `mediastore:downloads` are built-in
// targets; SAF tree URIs use `saf:content://<authority>/tree/<encoded id>`.
// Non-private refs need the host storage callbacks (xd_host_ops, open_write/...).
const (
	PrivateStorageRef      = "private"
	MediaStoreDownloadsRef = "mediastore:downloads"
	safTargetPrefix        = "saf:"
)

// validDefaultTargetRef reports whether s is a supported default target ref:
// private, mediastore:downloads, or a SAF tree URI of the form
// saf:content://<authority>/tree/<percent-encoded tree document id>.
// It mirrors the structural rules of the Android SafTarget parser; the host
// remains the authority for fine-grained parsing and persisted permissions.
func validDefaultTargetRef(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return false
		}
	}
	if s == PrivateStorageRef || s == MediaStoreDownloadsRef {
		return true
	}
	if !strings.HasPrefix(s, safTargetPrefix) {
		return false
	}
	raw := strings.TrimPrefix(s, safTargetPrefix)
	if !strings.HasPrefix(raw, "content://") {
		return false
	}
	if strings.ContainsAny(raw, "?#") {
		return false
	}
	rest := strings.TrimPrefix(raw, "content://")
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 {
		return false
	}
	authority := rest[:slash]
	if !validSafAuthority(authority) {
		return false
	}
	path := rest[slash:]
	if !strings.HasPrefix(path, "/tree/") {
		return false
	}
	after := strings.TrimPrefix(path, "/tree/")
	if after == "" || strings.Contains(after, "/") {
		return false
	}
	for i := 0; i < len(after); i++ {
		if after[i] > 0x7e {
			return false
		}
	}
	decoded, err := url.PathUnescape(after)
	if err != nil || decoded == "" {
		return false
	}
	for i := 0; i < len(decoded); i++ {
		if decoded[i] < 0x20 || decoded[i] == 0x7f {
			return false
		}
	}
	return true
}

func validSafAuthority(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

type settingsFile struct {
	SchemaVersion int            `json:"schemaVersion"`
	Rev           int            `json:"rev"`
	Values        SettingsValues `json:"values"`
}

func defaultSettings() SettingsValues {
	return SettingsValues{
		DefaultTargetRef:   PrivateStorageRef,
		DefaultRelDir:      "",
		Conflict:           "rename",
		MaxConcurrent:      5,
		ConnectionsPerTask: 32,
		GlobalLimitBps:     0,
	}
}

// settingsPath keeps settings under <dataDir>/db next to the scheduler
// persistence files (tasks.json).  All paths derive from Options.DataDir.
func settingsPath(dataDir string) string {
	return filepath.Join(dataDir, "db", "settings.json")
}

func loadSettings(dataDir string) (SettingsValues, int, error) {
	sv := defaultSettings()
	if strings.TrimSpace(dataDir) == "" {
		return sv, 0, nil
	}
	b, err := os.ReadFile(settingsPath(dataDir))
	if err != nil {
		if os.IsNotExist(err) {
			return sv, 0, nil
		}
		return sv, 0, err
	}
	var f settingsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return sv, 0, err
	}
	if f.Rev < 0 {
		return sv, 0, errInternal("settings rev < 0")
	}
	// Fill defaults for keys absent in an older file, then validate bounds.
	if f.Values.MaxConcurrent == 0 {
		f.Values.MaxConcurrent = sv.MaxConcurrent
	}
	if f.Values.ConnectionsPerTask == 0 {
		f.Values.ConnectionsPerTask = sv.ConnectionsPerTask
	}
	if f.Values.Conflict == "" {
		f.Values.Conflict = sv.Conflict
	}
	if f.Values.DefaultTargetRef == "" {
		f.Values.DefaultTargetRef = sv.DefaultTargetRef
	}
	if !validDefaultTargetRef(f.Values.DefaultTargetRef) {
		return sv, 0, errInvalid("settings defaultTargetRef unsupported")
	}
	cleanRel, relOK := cleanRelDir(f.Values.DefaultRelDir)
	if !relOK {
		return sv, 0, errInvalid("settings defaultRelDir invalid")
	}
	f.Values.DefaultRelDir = cleanRel
	if f.Values.MaxConcurrent < 1 || f.Values.MaxConcurrent > 16 {
		return sv, 0, errInvalid("settings maxConcurrent out of range")
	}
	if f.Values.ConnectionsPerTask < 1 || f.Values.ConnectionsPerTask > 64 {
		return sv, 0, errInvalid("settings connectionsPerTask out of range")
	}
	if !validSet(f.Values.Conflict, "ask", "overwrite", "rename", "skip") {
		return sv, 0, errInvalid("settings conflict invalid")
	}
	if f.Values.GlobalLimitBps < 0 {
		return sv, 0, errInvalid("settings globalLimitBps < 0")
	}
	return f.Values, f.Rev, nil
}

func saveSettings(dataDir string, rev int, values SettingsValues) error {
	path := settingsPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(settingsFile{SchemaVersion: 1, Rev: rev, Values: values}, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// bpsToKB converts the contract's bytes/second limit to the scheduler's KB/s
// limit.  The scheduler only accepts KB/s integers, so non-zero values are
// rounded UP (never above the requested allowance by >=1KB/s).  Documented in
// mobile/docs/p1/w06-increment1.md.
func bpsToKB(bps int64) int64 {
	if bps <= 0 {
		return 0
	}
	kb := bps / 1024
	if bps%1024 != 0 {
		kb++
	}
	return kb
}

// cleanRelDir validates a relative directory (no absolute path / traversal).
func cleanRelDir(rel string) (string, bool) {
	if rel == "" {
		return "", true
	}
	if strings.ContainsRune(rel, '\x00') {
		return "", false
	}
	norm := strings.ReplaceAll(rel, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", false
		}
	}
	clean := filepath.Clean(filepath.FromSlash(norm))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", false
	}
	if clean == "." {
		return "", true
	}
	// Normalize to forward slashes so the stored value is stable across hosts.
	return filepath.ToSlash(clean), true
}

// validFileName rejects path separators and traversal in options.fileName.
func validFileName(name string) bool {
	if name == "" {
		return true
	}
	if strings.ContainsAny(name, "/\\\x00") || name == "." || name == ".." {
		return false
	}
	return true
}

// --- settings.* handlers -------------------------------------------------

type settingsGetParams struct {
	Group *string `json:"group"`
}

type settingsPatchParams struct {
	Rev   *int                       `json:"rev"`
	Patch map[string]json.RawMessage `json:"patch"`
}

func (e *Engine) handleSettingsGet(raw json.RawMessage) (any, *Error) {
	return e.handleSettingsGetMode(raw, false)
}

func (e *Engine) handleSettingsGetV2(raw json.RawMessage) (any, *Error) {
	return e.handleSettingsGetMode(raw, true)
}

func (e *Engine) handleSettingsGetMode(raw json.RawMessage, v2 bool) (any, *Error) {
	var p settingsGetParams
	if err := unmarshalParams(raw, &p); err != nil {
		return nil, err
	}
	if p.Group != nil {
		if v2 {
			switch *p.Group {
			case "all":
			case "":
				return nil, errInvalid("group must be all or omitted/null")
			default:
				return nil, errUnsupported("settings group not supported in v2: " + *p.Group)
			}
		} else if *p.Group != "" && *p.Group != "all" {
			return nil, errUnsupported("settings groups not wired in increment 1")
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return SettingsResult{Rev: e.settingsRev, Values: e.settings}, nil
}

func (e *Engine) handleSettingsPatch(raw json.RawMessage) (any, *Error) {
	var p settingsPatchParams
	if err := unmarshalParams(raw, &p); err != nil {
		return nil, err
	}
	if p.Rev == nil {
		return nil, errInvalid("missing rev")
	}
	if len(p.Patch) == 0 {
		return nil, errInvalid("empty patch")
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if *p.Rev != e.settingsRev {
		return nil, errConflict("settings rev mismatch")
	}
	cand := e.settings
	changed := make([]string, 0, len(p.Patch))
	for key, val := range p.Patch {
		switch key {
		case "defaultTargetRef":
			var s string
			if err := json.Unmarshal(val, &s); err != nil || strings.TrimSpace(s) == "" {
				return nil, errInvalid("defaultTargetRef must be a non-empty string")
			}
			s = strings.TrimSpace(s)
			if !validDefaultTargetRef(s) {
				return nil, errUnsupported("unsupported defaultTargetRef: use private, mediastore:downloads or saf:content://<authority>/tree/<id>")
			}
			if s != PrivateStorageRef && e.hostOps == nil {
				return nil, errUnsupported("non-private storage target requires host storage callbacks (xd_host_ops)")
			}
			cand.DefaultTargetRef = s
		case "defaultRelDir":
			var s string
			if err := json.Unmarshal(val, &s); err != nil {
				return nil, errInvalid("defaultRelDir must be a string")
			}
			clean, ok := cleanRelDir(s)
			if !ok {
				return nil, errInvalid("defaultRelDir must be a relative path without ..")
			}
			cand.DefaultRelDir = clean
		case "conflict":
			var s string
			if err := json.Unmarshal(val, &s); err != nil || !validSet(s, "ask", "overwrite", "rename", "skip") {
				return nil, errInvalid("conflict must be ask|overwrite|rename|skip")
			}
			cand.Conflict = s
		case "maxConcurrent":
			var n int
			if err := json.Unmarshal(val, &n); err != nil || n < 1 || n > 16 {
				return nil, errInvalid("maxConcurrent must be 1..16")
			}
			cand.MaxConcurrent = n
		case "connectionsPerTask":
			var n int
			if err := json.Unmarshal(val, &n); err != nil || n < 1 || n > 64 {
				return nil, errInvalid("connectionsPerTask must be 1..64")
			}
			cand.ConnectionsPerTask = n
		case "globalLimitBps":
			var n int64
			if err := json.Unmarshal(val, &n); err != nil || n < 0 {
				return nil, errInvalid("globalLimitBps must be >= 0")
			}
			cand.GlobalLimitBps = n
		default:
			return nil, errInvalid("unknown setting: " + key)
		}
		changed = append(changed, key)
	}
	sort.Strings(changed)

	dataDir := e.dataDir
	if dataDir == "" {
		dataDir = e.opts.DataDir
	}
	if strings.TrimSpace(dataDir) == "" {
		return nil, errState("dataDir not configured")
	}
	newRev := e.settingsRev + 1
	if err := saveSettings(dataDir, newRev, cand); err != nil {
		return nil, errInternal("save settings: " + err.Error())
	}
	e.settings = cand
	e.settingsRev = newRev
	if e.sched != nil {
		// E-04: limits, the concurrency gate and the default per-task
		// connection cap are hot-applied to the running scheduler.  Running
		// tasks keep their connection workers; later tasks and resumed/queued
		// work use the new values.
		e.sched.ApplyGlobalLimitBps(cand.GlobalLimitBps)
		e.sched.SetMaxConcurrent(cand.MaxConcurrent)
		e.sched.SetDefaultConnections(cand.ConnectionsPerTask)
	}
	if e.state == StateRunning {
		e.emitLocked("settings.changed", settingsChangedEventData{Rev: newRev, Changed: changed}, false)
	}
	return SettingsResult{Rev: newRev, Values: cand}, nil
}
