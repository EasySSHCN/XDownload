package config

// R-20261212-006 token 单源化回归：两形态共用同一 token、401 可自证来源。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func withAppData(t *testing.T, dir string) {
	t.Helper()
	old, had := os.LookupEnv("APPDATA")
	if err := os.Setenv("APPDATA", dir); err != nil {
		t.Fatalf("setenv APPLDATA: %v", err)
	}
	t.Cleanup(func() {
		if had {
			os.Setenv("APPDATA", old)
		} else {
			os.Unsetenv("APPDATA")
		}
	})
}

func readFileStr(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return strings.TrimSpace(string(b))
}

func writeFileStr(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(p), err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func collector() (func(string, ...any), *[]string) {
	var lines []string
	return func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	}, &lines
}

// 首次启动：生成新 token，两份文件都存在且一致，来源为 created:<primary>。
func TestLoadOrCreateTokenCreatesBothFiles(t *testing.T) {
	appdata := t.TempDir()
	withAppData(t, appdata)
	dataDir := filepath.Join(t.TempDir(), "portable", "config")

	logf, lines := collector()
	ti := LoadOrCreateToken(dataDir, "", logf)

	if len(ti.Token) != 32 {
		t.Fatalf("token len=%d want 32 (%q)", len(ti.Token), ti.Token)
	}
	if !strings.HasPrefix(ti.Source, "created:") {
		t.Fatalf("source=%q want created:<path>", ti.Source)
	}
	if got := readFileStr(t, filepath.Join(dataDir, "rpc.token")); got != ti.Token {
		t.Fatalf("primary=%q want %q", got, ti.Token)
	}
	mirror := filepath.Join(appdata, "xdownload", "rpc.token")
	if got := readFileStr(t, mirror); got != ti.Token {
		t.Fatalf("mirror=%q want %q（两形态必须同一 token）", got, ti.Token)
	}
	joined := strings.Join(*lines, "\n")
	if !strings.Contains(joined, "token-source=created:") {
		t.Fatalf("log 缺少 token-source=created:：%s", joined)
	}
	if !strings.Contains(joined, "token-mirror=synced") {
		t.Fatalf("log 缺少 token-mirror=synced：%s", joined)
	}
}

// 两份不一致：以 primary 为准，mirror 被收敛，并留 TOKEN-MISMATCH 证据。
func TestLoadOrCreateTokenConvergesMismatchedMirror(t *testing.T) {
	appdata := t.TempDir()
	withAppData(t, appdata)
	dataDir := filepath.Join(t.TempDir(), "portable", "config")
	primaryTok := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mirrorTok := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	writeFileStr(t, filepath.Join(dataDir, "rpc.token"), primaryTok)
	writeFileStr(t, filepath.Join(appdata, "xdownload", "rpc.token"), mirrorTok)

	logf, lines := collector()
	ti := LoadOrCreateToken(dataDir, "", logf)

	if ti.Token != primaryTok {
		t.Fatalf("token=%q want primary=%q", ti.Token, primaryTok)
	}
	if ti.Source != "file:"+filepath.Join(dataDir, "rpc.token") {
		t.Fatalf("source=%q", ti.Source)
	}
	if got := readFileStr(t, filepath.Join(appdata, "xdownload", "rpc.token")); got != primaryTok {
		t.Fatalf("mirror 未收敛：%q want %q", got, primaryTok)
	}
	joined := strings.Join(*lines, "\n")
	if !strings.Contains(joined, "TOKEN-MISMATCH") {
		t.Fatalf("缺少 TOKEN-MISMATCH 留痕：%s", joined)
	}
	if !strings.Contains(joined, "first4=aaaa") || !strings.Contains(joined, "first4=bbbb") {
		t.Fatalf("TOKEN-MISMATCH 未打印双方前 4 位：%s", joined)
	}
}

// 只有 mirror 有 token（先跑过非 portable 形态）：采纳并回填 primary。
func TestLoadOrCreateTokenAdoptsMirror(t *testing.T) {
	appdata := t.TempDir()
	withAppData(t, appdata)
	dataDir := filepath.Join(t.TempDir(), "portable", "config")
	mirrorTok := "cccccccccccccccccccccccccccccccc"
	writeFileStr(t, filepath.Join(appdata, "xdownload", "rpc.token"), mirrorTok)

	logf, lines := collector()
	ti := LoadOrCreateToken(dataDir, "", logf)

	if ti.Token != mirrorTok {
		t.Fatalf("token=%q want mirror=%q", ti.Token, mirrorTok)
	}
	if got := readFileStr(t, filepath.Join(dataDir, "rpc.token")); got != mirrorTok {
		t.Fatalf("primary 未回填：%q", got)
	}
	if !strings.Contains(strings.Join(*lines, "\n"), "adopted-from-mirror") {
		t.Fatalf("缺少 adopted-from-mirror 来源标记：%s", strings.Join(*lines, "\n"))
	}
}

// 显式 --rpc-token：最高优先，且回写两份（下次不带 flag 仍一致）。
func TestLoadOrCreateTokenFlagWinsAndPersists(t *testing.T) {
	appdata := t.TempDir()
	withAppData(t, appdata)
	dataDir := filepath.Join(t.TempDir(), "portable", "config")
	writeFileStr(t, filepath.Join(dataDir, "rpc.token"), "dddddddddddddddddddddddddddddddd")

	flagTok := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	logf, lines := collector()
	ti := LoadOrCreateToken(dataDir, flagTok, logf)

	if ti.Token != flagTok || ti.Source != "flag" {
		t.Fatalf("token=%q source=%q want flag=%q", ti.Token, ti.Source, flagTok)
	}
	if got := readFileStr(t, filepath.Join(dataDir, "rpc.token")); got != flagTok {
		t.Fatalf("primary 未回写 flag token：%q", got)
	}
	if got := readFileStr(t, filepath.Join(appdata, "xdownload", "rpc.token")); got != flagTok {
		t.Fatalf("mirror 未回写 flag token：%q", got)
	}
	if !strings.Contains(strings.Join(*lines, "\n"), "token-source=flag") {
		t.Fatalf("缺少 token-source=flag：%s", strings.Join(*lines, "\n"))
	}
}

// 非 portable 形态（dataDir 就是 %APPDATA%\xdownload）不能自己复制自己。
func TestTokenMirrorFileSkipsSamePath(t *testing.T) {
	appdata := t.TempDir()
	withAppData(t, appdata)
	dataDir := filepath.Join(appdata, "xdownload")
	if m, ok := TokenMirrorFile(dataDir); ok {
		t.Fatalf("同一路径不应产生 mirror：%q", m)
	}

	logf, _ := collector()
	ti := LoadOrCreateToken(dataDir, "", logf)
	if got := readFileStr(t, filepath.Join(dataDir, "rpc.token")); got != ti.Token {
		t.Fatalf("primary=%q want %q", got, ti.Token)
	}
}

// 过短的旧文件视为无效（<16 字节），不得沿用。
func TestLoadOrCreateTokenRejectsShortFile(t *testing.T) {
	appdata := t.TempDir()
	withAppData(t, appdata)
	dataDir := filepath.Join(t.TempDir(), "portable", "config")
	writeFileStr(t, filepath.Join(dataDir, "rpc.token"), "short")

	logf, _ := collector()
	ti := LoadOrCreateToken(dataDir, "", logf)
	if ti.Token == "short" || len(ti.Token) != 32 {
		t.Fatalf("短文件未被拒绝：token=%q", ti.Token)
	}
}
