// XDownload 签名/密钥 + 实例控制工具：
//
//	xd-tools keygen                       生成 Ed25519 密钥对（私钥离线保管！）
//	xd-tools sign <file> [key]            对文件签名，输出 <file>.sig
//	xd-tools verify <file> <sigHex> [pubkey]
//	xd-tools sha256 <file>                输出 SHA-256
//	xd-tools sign-manifest <latest.json> [key]    对升级清单规范串签名（R-20261203-002）
//	xd-tools verify-manifest <latest.json> [pubkey|pubHex]  验证清单 sig 字段
//
// 实例控制子命令族（R-20261207-006，经 internal/rpc/client 控制已运行的 XDownload，
// CLI 不启动第二个 GUI 进程；token 默认读数据目录 rpc.token，--rpc-token 覆盖）：
//
//	xd-tools add <URL|本地.torrent|.m3u8> [更多URL] [--dir <目录>] [--out <文件名>]
//	xd-tools tasks                        列出全部任务
//	xd-tools task <gid>                   单任务详情
//	xd-tools pause <gid> [gid...]         暂停任务（批量）
//	xd-tools start <gid> [gid...]         恢复任务（批量）
//	xd-tools remove <gid> [gid...]        删除任务（批量）
//	xd-tools wait <gid>                   等待完成（完成 0 / 失败 1）
//	xd-tools probe <URL>                  探测 URL（预览文件名/大小/可续传，不建任务）
//
// 机器输出契约（R-20261207-006）：全局 flag --format json|text，默认 text 零行为差异。
// json 模式 stdout 仅输出一行 {"status":"completed",...业务字段} 或
// {"status":"failed","error":"..."}（后者 exit 1）；日志/进度一律 stderr。
// 业务字段名与既有 text 输出键语义一致（稳定英文键）。
//
// sign-manifest/verify-manifest 与客户端共用 internal/update.BuildManifestCanonical
// 规范串实现（唯一实现点）：固定 4 字段 version→url→sha256→size、紧凑无空格、
// serde_json 语义转义——PS 侧零重实现，杜绝跨语言转义漂移。
// 私钥约定路径 secrets/keys/manifest-ed25519.private.key（gitignored；随 X-03
// secrets-vault 归档发布凭据库），公钥内嵌客户端 internal/update.ManifestPubKeyHex。
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/xdownload/xdownload/internal/update"
)

// 全局 flag（R-20261207-006）：--format 全子命令生效；RPC 族共用连接参数。
var (
	flagFormat      string
	flagRPCEndpoint string
	flagRPCPort     int
	flagRPCToken    string
	flagConfigPath  string
	flagSaveDir     string
	flagSaveOut     string
)

// registerGlobalFlags 注册全局 flag。子命令后的尾随选项（add URL --dir D:\x）
// 由 extractInlineFlags 自提（Go flag 遇首个位置参数即停止解析）。
func registerGlobalFlags() {
	flag.StringVar(&flagFormat, "format", formatText, "输出格式: text|json（json 模式 stdout 仅一行机器契约 JSON）")
	flag.StringVar(&flagRPCEndpoint, "rpc-endpoint", "", "RPC 端点直连覆盖（默认 http://127.0.0.1:16800/jsonrpc 起自动探测 +0..+9）")
	flag.IntVar(&flagRPCPort, "rpc-port", 0, "RPC 端口覆盖（默认读配置）")
	flag.StringVar(&flagRPCToken, "rpc-token", "", "RPC token 覆盖（默认读数据目录 rpc.token）")
	flag.StringVar(&flagConfigPath, "config", "", "配置文件路径覆盖")
	flag.StringVar(&flagSaveDir, "dir", "", "add 指定保存目录")
	flag.StringVar(&flagSaveOut, "out", "", "add 指定保存文件名")
}

func main() {
	registerGlobalFlags()
	flag.Parse()
	format, args, err := resolveCLI(flag.Args())
	if err != nil {
		die(err)
	}
	if len(args) < 1 {
		usageExit(format, "缺少子命令")
	}
	sub := args[0]

	// 实例控制子命令族（cli.go 独立成文件，R-20261207-006）。
	if isRPCSubcommand(sub) {
		os.Exit(runRPCSubcommand(format, sub, args[1:]))
	}

	// ---- 签名/密钥子命令（既有功能，json 契约接入）----
	var out map[string]any
	switch sub {
	case "keygen":
		out, err = runKeygen(format)
	case "sign":
		out, err = runSign(format, args[1:])
	case "verify":
		out, err = runVerify(format, args[1:])
	case "sha256":
		out, err = runSHA256(format, args[1:])
	case "sign-manifest":
		out, err = runSignManifest(format, args[1:])
	case "verify-manifest":
		out, err = runVerifyManifest(format, args[1:])
	default:
		usageExit(format, "未知子命令: "+sub)
	}
	os.Exit(emitResult(os.Stdout, os.Stderr, out, err, format))
}

// resolveCLI 先自提子命令后的尾随选项、再解析输出格式。顺序不可颠倒：
// `xd-tools sha256 f.bin --format json` 的 --format 位于首个位置参数之后，
// flag.Parse 不消费，须由 extractInlineFlags 写回后 normalizeFormat 才读得到
// （R-20261207 终审修复：此前先解析 format 再自提，尾随 --format json 被静默
// 忽略、仍按 text 输出）。
func resolveCLI(args []string) (format string, rest []string, err error) {
	rest = extractInlineFlags(args)
	format, err = normalizeFormat(flagFormat)
	return format, rest, err
}

// ---- 签名/密钥子命令：拆成 run*（返回业务字段 map）+ text 打印薄壳 ----
// text 打印一律以 format == formatText 为前提（json 模式 stdout 仅落契约 JSON）。

// runKeygen 生成 Ed25519 密钥对并落盘 private.key/public.key。
// text 模式输出与历史完全一致；json 模式业务字段 privateKeyPath/publicKeyPath。
func runKeygen(format string) (map[string]any, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile("private.key", []byte(hex.EncodeToString(priv)), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile("public.key", []byte(hex.EncodeToString(pub)), 0o644); err != nil {
		return nil, err
	}
	if format == formatText {
		fmt.Println("generated private.key (keep offline) / public.key (inject via -X update.PubKeyHex)")
	}
	return map[string]any{
		"privateKeyPath": "private.key",
		"publicKeyPath":  "public.key",
	}, nil
}

// runSign 对文件签名并落盘 <file>.sig。text 键：signed:/file-sha256:。
func runSign(format string, args []string) (map[string]any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("usage: sign <file> [private.key]")
	}
	keyPath := "private.key"
	if len(args) > 1 {
		keyPath = args[1]
	}
	priv, err := loadPrivateKeyRaw(keyPath)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	sig := ed25519.Sign(ed25519.PrivateKey(priv), []byte(hex.EncodeToString(sum[:])))
	sigPath := args[0] + ".sig"
	if err := os.WriteFile(sigPath, []byte(hex.EncodeToString(sig)), 0o644); err != nil {
		return nil, err
	}
	if format == formatText {
		fmt.Println("signed:", sigPath, "file-sha256:", hex.EncodeToString(sum[:]))
	}
	return map[string]any{
		"file":      args[0],
		"signature": sigPath,
		"sha256":    hex.EncodeToString(sum[:]),
	}, nil
}

// runVerify 验证文件签名。text 键：verify OK / verify FAILED。
func runVerify(format string, args []string) (map[string]any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("usage: verify <file> <sigHex> [public.key]")
	}
	pubPath := "public.key"
	if len(args) > 2 {
		pubPath = args[2]
	}
	pubHexBytes, err := os.ReadFile(pubPath)
	if err != nil {
		return nil, err
	}
	pub, err := hex.DecodeString(string(pubHexBytes))
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	sig, err := hex.DecodeString(args[1])
	if err != nil {
		return nil, err
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), []byte(hex.EncodeToString(sum[:])), sig) {
		return nil, fmt.Errorf("verify FAILED")
	}
	if format == formatText {
		fmt.Println("verify OK")
	}
	return map[string]any{"file": args[0], "verified": true}, nil
}

// runSHA256 输出文件 SHA-256（text 模式 stdout 仅 hex，脚本可直接捕获）。
func runSHA256(format string, args []string) (map[string]any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("usage: sha256 <file>")
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if format == formatText {
		fmt.Println(hex.EncodeToString(sum[:]))
	}
	return map[string]any{"file": args[0], "sha256": hex.EncodeToString(sum[:])}, nil
}

// runSignManifest 对升级清单规范串签名（stdout 仅 hex 签名，诊断走 stderr）。
func runSignManifest(format string, args []string) (map[string]any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("usage: sign-manifest <manifest.json> [private.key]")
	}
	keyPath := "manifest-ed25519.private.key"
	if len(args) > 1 {
		keyPath = args[1]
	}
	priv, err := loadPrivateKey(keyPath)
	if err != nil {
		return nil, err
	}
	m, err := loadManifestFile(args[0])
	if err != nil {
		return nil, err
	}
	sig := ed25519.Sign(priv, []byte(update.BuildManifestCanonical(m)))
	// WMERGE-FIX-20261204：canonical 调试串原打 stderr——PS 5.1 发布脚本
	// （$ErrorActionPreference=Stop + 2>$null）会因 native stderr 直接终止，
	// 签名输出拿不到；规范串由调用方按需打印，此处保持 stdout 纯净。
	sigHex := hex.EncodeToString(sig)
	if format == formatText {
		fmt.Println(sigHex)
	}
	return map[string]any{"file": args[0], "signature": sigHex}, nil
}

// runVerifyManifest 验证清单 sig 字段（默认用客户端内嵌公钥）。
func runVerifyManifest(format string, args []string) (map[string]any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("usage: verify-manifest <manifest.json> [public.key|pubHex]")
	}
	pubHex := update.ManifestPubKeyHex
	if len(args) > 1 {
		pubHex = args[1]
		if !isHex64(pubHex) {
			b, err := os.ReadFile(pubHex)
			if err != nil {
				return nil, err
			}
			pubHex = strings.TrimSpace(string(b))
		}
	}
	pub, err := hex.DecodeString(pubHex)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("public key invalid (need 32-byte hex)")
	}
	m, err := loadManifestFile(args[0])
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(m.Sig) == "" {
		return nil, fmt.Errorf("manifest has no sig field")
	}
	sig, err := hex.DecodeString(strings.TrimSpace(m.Sig))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("sig invalid (need 64-byte hex)")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), []byte(update.BuildManifestCanonical(m)), sig) {
		return nil, fmt.Errorf("manifest verify FAILED")
	}
	if format == formatText {
		fmt.Println("manifest verify OK")
	}
	return map[string]any{"file": args[0], "verified": true}, nil
}

// ---- 辅助（与历史行为逐字一致）----

// loadManifestFile 读清单文件并解出签名覆盖的字段（version/full.url/sha256/size）。
func loadManifestFile(path string) (*update.Manifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m update.Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("manifest json invalid: %w", err)
	}
	return &m, nil
}

// loadPrivateKey 读 hex(64B ed25519.PrivateKey) 密钥文件（keygen 落盘格式）。
func loadPrivateKey(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("private key: %w", err)
	}
	raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, fmt.Errorf("private key not hex: %w", err)
	}
	if len(raw) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("private key size %d != %d", len(raw), ed25519.PrivateKeySize)
	}
	return ed25519.PrivateKey(raw), nil
}

// loadPrivateKeyRaw sign 子命令历史形态：读文件直接 hex 解码（无 trim/长度校验，
// 保持历史行为——格式错误时由 ed25519.Sign 侧表现为签名失败）。
func loadPrivateKeyRaw(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return hex.DecodeString(string(b))
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// usage 用法打印到 stdout 并 exit 1（text 模式历史行为）。
func usage() {
	printUsage(os.Stdout)
	os.Exit(1)
}

// usageExit 缺少/未知子命令：text 模式保持历史行为（用法到 stdout、exit 1）；
// json 模式用法走 stderr、stdout 只落一行 failed 契约 JSON 且 exit 1——
// 保证 json 模式 stdout 恒为单行机器契约（R-20261207 终审修正：此前两种模式
// 都把整段用法打到 stdout，破坏 json 单行契约）。
func usageExit(format, msg string) {
	if format != formatJSON {
		usage()
	}
	printUsage(os.Stderr)
	os.Exit(emitResult(os.Stdout, os.Stderr, nil, errors.New(msg), formatJSON))
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `usage:
  xd-tools [options] <subcommand> [args]

签名/密钥:
  xd-tools keygen
  xd-tools sign <file> [private.key]
  xd-tools verify <file> <sigHex> [public.key]
  xd-tools sha256 <file>
  xd-tools sign-manifest <manifest.json> [private.key]
  xd-tools verify-manifest <manifest.json> [public.key|pubHex]

实例控制（需已运行的 XDownload 实例）:
  xd-tools add <URL|本地.torrent|.m3u8> [更多URL] [--dir <目录>] [--out <文件名>]
  xd-tools tasks
  xd-tools task <gid>
  xd-tools pause <gid> [gid...]
  xd-tools start <gid> [gid...]
  xd-tools remove <gid> [gid...]
  xd-tools wait <gid>
  xd-tools probe <URL>

选项:
  --format text|json      输出格式（默认 text；json 模式 stdout 仅一行机器契约 JSON，
                          失败 {"status":"failed","error":"..."} 且 exit 1；日志/进度走 stderr；
                          可置于子命令之后，如 xd-tools sha256 <file> --format json）
  --rpc-endpoint <URL>    RPC 端点直连覆盖
  --rpc-port <N>          RPC 端口覆盖（默认读配置，16800 起自动尝试 +0..+9）
  --rpc-token <TOKEN>     token 覆盖（默认读数据目录 rpc.token）
  --config <PATH>         配置文件路径覆盖
  --dir <目录>            add 保存目录
  --out <文件名>          add 保存文件名`)
}

func die(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
