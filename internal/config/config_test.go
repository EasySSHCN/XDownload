package config

import (
	"os"
	"path/filepath"
	"testing"
)

// beta-1 内测回归：带 UTF-8 BOM 的 config.json 此前 json.Unmarshal 失败 →
// 静默回退全默认（用户配置无感丢失）。Load 必须剥 BOM 并正确解析。
func TestLoadToleratesBOM(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte("\xEF\xBB\xBF{\"download\":{\"conflict_policy\":\"ask\",\"max_concurrent\":9}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("BOM config must parse: %v", err)
	}
	if cfg.Download.ConflictPolicy != "ask" {
		t.Fatalf("conflict_policy = %q, want ask", cfg.Download.ConflictPolicy)
	}
	if cfg.Download.MaxConcurrent != 9 {
		t.Fatalf("max_concurrent = %d, want 9", cfg.Download.MaxConcurrent)
	}
	if !cfg.Download.VerifySHA256 {
		t.Fatal("unspecified fields must keep defaults")
	}
}
