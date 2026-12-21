package migrate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// activeStore is a read-only view of the existing new-engine tasks.json.
type activeStore struct {
	Path       string
	Exists     bool
	Raw        []byte
	SHA256     string
	Rows       []json.RawMessage
	IDs        map[string]bool
	Identities map[string]int
}

type existingRow struct {
	ID   string `json:"id"`
	URIs string `json:"uris"`
	Out  string `json:"out"`
	Type string `json:"type"`
}

type storeEnvelope struct {
	SchemaVersion int               `json:"schemaVersion"`
	Rows          []json.RawMessage `json:"rows"`
}

// readActiveStore parses the existing engine store without modifying it. It
// accepts the v2 envelope and the legacy v1 bare array.
func readActiveStore(path string) (*activeStore, *Error) {
	s := &activeStore{
		Path:       path,
		IDs:        map[string]bool{},
		Identities: map[string]int{},
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, errf(CodeIO, StagePreflight, "read active store: %v", err)
	}
	s.Exists = true
	s.Raw = data
	s.SHA256 = sha256Hex(data)
	parse := data
	if len(parse) >= 3 && parse[0] == 0xEF && parse[1] == 0xBB && parse[2] == 0xBF {
		parse = parse[3:]
	}
	trimmed := bytes.TrimSpace(parse)
	if len(trimmed) == 0 {
		return nil, errf(CodeSchema, StagePreflight, "active store is empty")
	}
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &s.Rows); err != nil {
			return nil, errf(CodeSchema, StagePreflight, "parse active store v1: %v", err)
		}
	} else {
		var env storeEnvelope
		if err := json.Unmarshal(trimmed, &env); err != nil {
			return nil, errf(CodeSchema, StagePreflight, "parse active store: %v", err)
		}
		if env.SchemaVersion <= 0 {
			return nil, errf(CodeSchema, StagePreflight, "active store missing schemaVersion")
		}
		if env.SchemaVersion > StoreSchemaVersion {
			return nil, errf(CodeSchema, StagePreflight, "active store schemaVersion %d is newer than %d", env.SchemaVersion, StoreSchemaVersion)
		}
		if env.Rows == nil {
			return nil, errf(CodeSchema, StagePreflight, "active store rows missing")
		}
		s.Rows = env.Rows
	}
	for i, raw := range s.Rows {
		var row existingRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, errf(CodeSchema, StagePreflight, "parse active row %d: %v", i, err)
		}
		if strings.TrimSpace(row.ID) == "" {
			return nil, errf(CodeSchema, StagePreflight, "active row %d has empty id", i)
		}
		if s.IDs[row.ID] {
			return nil, errf(CodeSchema, StagePreflight, "active store has duplicate id %q", row.ID)
		}
		s.IDs[row.ID] = true
		var urls []string
		if strings.TrimSpace(row.URIs) != "" {
			if err := json.Unmarshal([]byte(row.URIs), &urls); err != nil {
				return nil, errf(CodeSchema, StagePreflight, "active row %s has invalid uris", row.ID)
			}
		}
		kind := deriveKind(row.Type, urls)
		id := Identity(kind, urls, row.Out)
		if _, exists := s.Identities[id]; !exists {
			s.Identities[id] = i
		}
	}
	return s, nil
}

func deriveKind(typeField string, urls []string) string {
	if strings.EqualFold(strings.TrimSpace(typeField), "hls") {
		return "hls"
	}
	if len(urls) > 0 {
		if u, err := url.Parse(urls[0]); err == nil && u.Scheme != "" {
			return strings.ToLower(u.Scheme)
		}
	}
	return "http"
}

type candidateRow struct {
	ID        string `json:"id"`
	URIs      string `json:"uris"`
	State     string `json:"state"`
	Dir       string `json:"dir"`
	Out       string `json:"out"`
	Total     int64  `json:"total"`
	Done      int64  `json:"done"`
	ETag      string `json:"etag"`
	LastMod   string `json:"last_modified"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
	Type      string `json:"type,omitempty"`
}

// buildCandidate combines untouched existing rows with new paused rows. It
// emits the existing v2 envelope and adds no sensitive fields.
func buildCandidate(existing []json.RawMessage, tasks []Task, workDir string, now int64) ([]byte, []string, *Error) {
	rows := make([]json.RawMessage, 0, len(existing)+len(tasks))
	rows = append(rows, existing...)
	newIDs := make([]string, 0, len(tasks))
	for _, t := range tasks {
		urlsJSON, err := json.Marshal(t.URLs)
		if err != nil {
			return nil, nil, errf(CodeStage, StageStaging, "marshal urls: %v", err)
		}
		rowType := ""
		if t.Kind == "hls" {
			rowType = "hls"
		}
		row := candidateRow{
			ID:        t.ID,
			URIs:      string(urlsJSON),
			State:     "paused",
			Dir:       workDir,
			Out:       t.Out,
			Total:     t.TotalBytes,
			Done:      t.CompletedBytes,
			ETag:      t.ETag,
			LastMod:   t.LastModified,
			CreatedAt: t.CreatedAt,
			UpdatedAt: now,
			Type:      rowType,
		}
		raw, err := json.Marshal(row)
		if err != nil {
			return nil, nil, errf(CodeStage, StageStaging, "marshal row: %v", err)
		}
		rows = append(rows, raw)
		newIDs = append(newIDs, t.ID)
	}
	env := storeEnvelope{SchemaVersion: StoreSchemaVersion, Rows: rows}
	out, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return nil, nil, errf(CodeStage, StageStaging, "marshal candidate: %v", err)
	}
	out = append(out, '\n')
	return out, newIDs, nil
}

// validateCandidate verifies the candidate/active store after staging or
// switching: v2 envelope, expected row count, unique IDs, every new row
// present and paused, and no sensitive keys in any new row.
func validateCandidate(data []byte, expectedRows int, newIDs []string) *Error {
	var env storeEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return errf(CodeVerify, StageVerify, "parse candidate: %v", err)
	}
	if env.SchemaVersion != StoreSchemaVersion {
		return errf(CodeVerify, StageVerify, "candidate schemaVersion=%d, want %d", env.SchemaVersion, StoreSchemaVersion)
	}
	if len(env.Rows) != expectedRows {
		return errf(CodeVerify, StageVerify, "candidate row count=%d, want %d", len(env.Rows), expectedRows)
	}
	seen := map[string]bool{}
	newSet := map[string]bool{}
	for _, id := range newIDs {
		newSet[id] = true
	}
	foundNew := map[string]bool{}
	for i, raw := range env.Rows {
		var row candidateRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return errf(CodeVerify, StageVerify, "parse row %d: %v", i, err)
		}
		if row.ID == "" {
			return errf(CodeVerify, StageVerify, "row %d has empty id", i)
		}
		if seen[row.ID] {
			return errf(CodeVerify, StageVerify, "duplicate row id %q", row.ID)
		}
		seen[row.ID] = true
		if newSet[row.ID] {
			foundNew[row.ID] = true
			if row.State != "paused" {
				return errf(CodeVerify, StageVerify, "new row %s state=%q, want paused", row.ID, row.State)
			}
			var generic any
			if err := json.Unmarshal(raw, &generic); err != nil {
				return errf(CodeVerify, StageVerify, "decode new row %s: %v", row.ID, err)
			}
			if hits := scanSensitive(generic, "$"); len(hits) > 0 {
				return errf(CodeVerify, StageVerify, "new row %s contains sensitive keys", row.ID)
			}
		}
	}
	for id := range newSet {
		if !foundNew[id] {
			return errf(CodeVerify, StageVerify, "new row %s missing from candidate", id)
		}
	}
	return nil
}

// assignIDs gives each added task a deterministic ID derived from its
// identity, avoiding collisions with existing and previously assigned IDs.
func assignIDs(tasks []Task, taken map[string]bool) []string {
	ids := make([]string, 0, len(tasks))
	used := map[string]bool{}
	for k := range taken {
		used[k] = true
	}
	for _, t := range tasks {
		base := "mig-" + t.Identity[:16]
		id := base
		for n := 2; used[id]; n++ {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		used[id] = true
		ids = append(ids, id)
	}
	return ids
}
