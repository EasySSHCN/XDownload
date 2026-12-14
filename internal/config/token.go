package config

// R-20261212-006 token 单源化（-32600 真因：portable 与非 portable 两份不同 token）。
//
// 事实：portable 形态数据目录 = <exe>\config，非 portable = %APPDATA%\xdownload，
// 两者各写一份 rpc.token；"带 -rpc-token 起过一次"或"两种形态各起一次"后两份值不同，
// 用 A 的 token 调 B 的实例即 -32600 unauthorized，且日志里看不出是哪份文件在生效。
//
// 规则（本文件为唯一实现点，入口与 CLI 共用）：
//  1. 显式 --rpc-token 最高优先，并把该值同时写入 primary 与 mirror（后续不带 flag 启动仍一致）；
//  2. 其次读 primary（<dataDir>\rpc.token）；primary 不存在则采纳 mirror（%APPDATA% 那份）；
//  3. 都没有则生成 32 hex 新 token，写入两份；
//  4. 两份不一致 → 以 primary 为准收敛 mirror，并打印 TOKEN-MISMATCH（双方路径 + 前 4 位）；
//  5. 每次解析都产出 source（flag / file:<abs> / created:<abs> / file:<abs>(adopted-from-mirror)），
//     供启动日志 token-source= 与 RPC 401 响应体/日志引用。

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

const tokenFileName = "rpc.token"

// TokenInfo 描述本次生效的 token 及其来源，便于日志与 401 诊断引用。
type TokenInfo struct {
	Token  string
	Source string
	File   string
}

// TokenFile 返回主 token 文件（数据目录内，随形态变化）。
func TokenFile(dataDir string) string {
	return filepath.Join(dataDir, tokenFileName)
}

// TokenMirrorFile 返回另一形态的 token 文件（%APPDATA%\xdownload\rpc.token）；
// 与 primary 为同一路径（非 portable 形态）时返回 ok=false，避免自复制。
func TokenMirrorFile(dataDir string) (string, bool) {
	appdata := os.Getenv("APPDATA")
	if appdata == "" {
		return "", false
	}
	m := filepath.Join(appdata, "xdownload", tokenFileName)
	if samePath(m, TokenFile(dataDir)) {
		return "", false
	}
	return m, true
}

func samePath(a, b string) bool {
	ca, err := filepath.Abs(a)
	if err != nil {
		ca = a
	}
	cb, err := filepath.Abs(b)
	if err != nil {
		cb = b
	}
	return strings.EqualFold(filepath.Clean(ca), filepath.Clean(cb))
}

// readTokenFile 读取并校验 token 文件；过短（<16）视为无效并返回空串。
func readTokenFile(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(b))
	if len(s) < 16 {
		return ""
	}
	return s
}

func writeTokenFile(p, token string) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(token), 0o600)
}

// tokenPrefix4 返回 token 前 4 位，用于日志定位（不泄露完整 token）。
func tokenPrefix4(s string) string {
	if len(s) <= 4 {
		return s
	}
	return s[:4]
}

// LoadOrCreateToken 解析 RPC token（flag > primary 文件 > mirror 文件 > 新建），
// 并把结果收敛到 primary + mirror 两份文件，返回来源信息。
func LoadOrCreateToken(dataDir, flagToken string, logf func(string, ...any)) TokenInfo {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	primary := TokenFile(dataDir)
	mirror, hasMirror := TokenMirrorFile(dataDir)

	// 1) 显式注入优先：两份都写，保证下次不带 flag 启动仍是同一 token。
	if flagToken != "" {
		if err := writeTokenFile(primary, flagToken); err != nil {
			logf("token-persist=FAIL path=%s err=%v", primary, err)
		}
		if hasMirror {
			if err := writeTokenFile(mirror, flagToken); err != nil {
				logf("token-mirror=sync-failed path=%s err=%v", mirror, err)
			} else {
				logf("token-mirror=synced path=%s", mirror)
			}
		}
		logf("token-source=flag token-file=%s token-prefix=%s...", primary, tokenPrefix4(flagToken))
		return TokenInfo{Token: flagToken, Source: "flag", File: primary}
	}

	primaryTok := readTokenFile(primary)
	mirrorTok := ""
	if hasMirror {
		mirrorTok = readTokenFile(mirror)
	}

	// 2) primary 为准；mirror 不同则收敛（并留 TOKEN-MISMATCH 供排查）。
	if primaryTok != "" {
		if hasMirror && mirrorTok != primaryTok {
			logf("TOKEN-MISMATCH primary=%s(first4=%s) mirror=%s(first4=%s) action=converge-to-primary",
				primary, tokenPrefix4(primaryTok), mirror, tokenPrefix4(mirrorTok))
			if err := writeTokenFile(mirror, primaryTok); err != nil {
				logf("token-mirror=sync-failed path=%s err=%v", mirror, err)
			} else {
				logf("token-mirror=synced path=%s", mirror)
			}
		} else if hasMirror && mirrorTok == "" {
			if err := writeTokenFile(mirror, primaryTok); err == nil {
				logf("token-mirror=synced path=%s", mirror)
			}
		}
		logf("token-source=file:%s token-file=%s token-prefix=%s...", primary, primary, tokenPrefix4(primaryTok))
		return TokenInfo{Token: primaryTok, Source: "file:" + primary, File: primary}
	}

	// 3) primary 缺失但 mirror 有 → 采纳 mirror 并回填 primary（两形态共用同一 token）。
	if hasMirror && mirrorTok != "" {
		if err := writeTokenFile(primary, mirrorTok); err != nil {
			logf("token-persist=FAIL path=%s err=%v", primary, err)
		}
		logf("token-source=file:%s(adopted-from-mirror=%s) token-prefix=%s...",
			primary, mirror, tokenPrefix4(mirrorTok))
		return TokenInfo{Token: mirrorTok, Source: "file:" + primary + "(adopted-from-mirror)", File: primary}
	}

	// 4) 都没有 → 生成新 token，两份都写。
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		logf("token-generate=FAIL err=%v", err)
	}
	tok := hex.EncodeToString(buf)
	if err := writeTokenFile(primary, tok); err != nil {
		logf("token-persist=FAIL path=%s err=%v", primary, err)
	}
	if hasMirror {
		if err := writeTokenFile(mirror, tok); err != nil {
			logf("token-mirror=sync-failed path=%s err=%v", mirror, err)
		} else {
			logf("token-mirror=synced path=%s", mirror)
		}
	}
	logf("token-source=created:%s token-file=%s token-prefix=%s...", primary, primary, tokenPrefix4(tok))
	return TokenInfo{Token: tok, Source: "created:" + primary, File: primary}
}
