// Package i18n provides the four-language runtime (zh-CN/zh-TW/en/ko)
// with compile-time embedded JSON plus runtime merge of external
// locale packs in locales/ (design §1).
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed locales/*.json
var embedded embed.FS

var (
	mu      sync.RWMutex
	langs   = map[string]map[string]string{}
	current = "zh-CN"
)

func init() {
	for _, l := range []string{"zh-CN", "zh-TW", "en", "ko"} {
		b, err := embedded.ReadFile("locales/" + l + ".json")
		if err != nil {
			continue
		}
		m := map[string]string{}
		json.Unmarshal(b, &m)
		langs[l] = m
	}
}

// Supported lists built-in language ids.
func Supported() []string { return []string{"zh-CN", "zh-TW", "en", "ko"} }

// Set switches the active language (falls back zh-CN → en).
func Set(lang string) error {
	mu.Lock()
	defer mu.Unlock()
	if _, ok := langs[lang]; !ok {
		return fmt.Errorf("unsupported language %q", lang)
	}
	current = lang
	return nil
}

// Current returns active language id.
func Current() string {
	mu.RLock()
	defer mu.RUnlock()
	return current
}

// Detect picks the best language for a system locale string.
func Detect(locale string) string {
	locale = strings.ToLower(locale)
	switch {
	case strings.Contains(locale, "zh-tw"), strings.Contains(locale, "zh-hk"), strings.Contains(locale, "zh-hant"):
		return "zh-TW"
	case strings.Contains(locale, "zh"):
		return "zh-CN"
	case strings.Contains(locale, "ko"):
		return "ko"
	default:
		return "en"
	}
}

// LoadExternal merges *.json packs from dir over built-ins (community packs).
func LoadExternal(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		m := map[string]string{}
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		base := langs[id]
		if base == nil {
			base = map[string]string{}
			langs[id] = base
		}
		for k, v := range m {
			base[k] = v
		}
	}
}

// T translates a dotted key; missing keys fall back zh-CN → en → key itself.
func T(key string, args ...any) string {
	mu.RLock()
	defer mu.RUnlock()
	chain := []string{current, "zh-CN", "en"}
	for _, l := range chain {
		if m := langs[l]; m != nil {
			if v, ok := m[key]; ok {
				if len(args) > 0 {
					return fmt.Sprintf(v, args...)
				}
				return v
			}
		}
	}
	return key
}
