// Package ext implements a gopeed-style JavaScript extension system for
// XDownload. Extensions are self-contained directories holding a
// manifest.json (metadata + hook matching rules) and an index.js (hook
// handlers executed by an embedded goja runtime). This package is an
// original PoC implementation and ports no third-party code.
package ext

import (
	"encoding/json"
	"fmt"
	"regexp"
)

// Hook event names recognized by the engine.
const (
	EventOnResolve = "onResolve"
	EventOnDone    = "onDone"
)

// supportedSettingsTypes is the closed set of setting types accepted in a
// manifest. Keeping it closed makes host-side rendering and coercion
// unambiguous.
var supportedSettingsTypes = map[string]bool{
	"string": true,
	"bool":   true,
	"int":    true,
	"number": true,
}

// MatchRule binds a hook event to a Go-regexp URL (or task name) pattern.
// A hook fires only when at least one rule for its event matches.
type MatchRule struct {
	Event   string `json:"event"`
	Pattern string `json:"pattern"`
}

// Setting declares one user-configurable option surfaced by the host UI.
// Default carries the JS-side JSON value as-is; type governs rendering.
type Setting struct {
	Name    string      `json:"name"`
	Type    string      `json:"type"`
	Label   string      `json:"label"`
	Default interface{} `json:"default,omitempty"`
}

// Manifest is the parsed form of an extension's manifest.json.
type Manifest struct {
	Name     string      `json:"name"`
	Author   string      `json:"author"`
	Version  string      `json:"version"`
	Match    []MatchRule `json:"match,omitempty"`
	Settings []Setting   `json:"settings,omitempty"`
}

// ValidateManifest checks required fields and every declared regexp.
func ValidateManifest(m *Manifest) error {
	if m == nil {
		return fmt.Errorf("ext: manifest is nil")
	}
	if m.Name == "" {
		return fmt.Errorf("ext: manifest.name is required")
	}
	if m.Author == "" {
		return fmt.Errorf("ext: manifest.author is required")
	}
	if m.Version == "" {
		return fmt.Errorf("ext: manifest.version is required")
	}
	for i, r := range m.Match {
		if r.Event != EventOnResolve && r.Event != EventOnDone {
			return fmt.Errorf("ext: manifest.match[%d]: unknown event %q (want onResolve|onDone)", i, r.Event)
		}
		if _, err := regexp.Compile(r.Pattern); err != nil {
			return fmt.Errorf("ext: manifest.match[%d]: invalid pattern %q: %w", i, r.Pattern, err)
		}
	}
	for i, s := range m.Settings {
		if s.Name == "" {
			return fmt.Errorf("ext: manifest.settings[%d]: name is required", i)
		}
		if s.Label == "" {
			return fmt.Errorf("ext: manifest.settings[%d]: label is required", i)
		}
		if !supportedSettingsTypes[s.Type] {
			return fmt.Errorf("ext: manifest.settings[%d]: unknown type %q (want string|bool|int|number)", i, s.Type)
		}
	}
	return nil
}

// ParseManifest decodes and validates manifest.json bytes.
func ParseManifest(data []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("ext: parse manifest.json: %w", err)
	}
	if err := ValidateManifest(&m); err != nil {
		return nil, err
	}
	return &m, nil
}

// compileMatchRules 按事件预编译 manifest 的全部 match 正则，供 Extension
// 在钩子调用时直接匹配（一次编译、零重编译）。模式已在 ValidateManifest
// 校验通过，这里出错只可能是 manifest 在解析后被改动。
func compileMatchRules(m *Manifest) (map[string][]*regexp.Regexp, error) {
	out := make(map[string][]*regexp.Regexp)
	for _, r := range m.Match {
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("ext: compile pattern %q: %w", r.Pattern, err)
		}
		out[r.Event] = append(out[r.Event], re)
	}
	return out, nil
}
