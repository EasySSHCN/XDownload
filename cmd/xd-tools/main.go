// XDownload 签名/密钥工具：
//
//	xd-tools keygen                       生成 Ed25519 密钥对（私钥离线保管！）
//	xd-tools sign <file> [key]            对文件签名，输出 <file>.sig
//	xd-tools verify <file> <sigHex> [pubkey]
//	xd-tools sha256 <file>                输出 SHA-256
//	xd-tools sign-manifest <latest.json> [key]    对升级清单规范串签名（R-20261203-002）
//	xd-tools verify-manifest <latest.json> [pubkey|pubHex]  验证清单 sig 字段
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
	"fmt"
	"os"
	"strings"

	"github.com/xdownload/xdownload/internal/update"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "keygen":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			die(err)
		}
		os.WriteFile("private.key", []byte(hex.EncodeToString(priv)), 0o600)
		os.WriteFile("public.key", []byte(hex.EncodeToString(pub)), 0o644)
		fmt.Println("generated private.key (keep offline) / public.key (inject via -X update.PubKeyHex)")
	case "sign":
		if len(os.Args) < 3 {
			die(fmt.Errorf("usage: sign <file> [private.key]"))
		}
		keyPath := "private.key"
		if len(os.Args) > 3 {
			keyPath = os.Args[3]
		}
		privHex, err := os.ReadFile(keyPath)
		if err != nil {
			die(err)
		}
		priv, err := hex.DecodeString(string(privHex))
		if err != nil {
			die(err)
		}
		data, err := os.ReadFile(os.Args[2])
		if err != nil {
			die(err)
		}
		sum := sha256.Sum256(data)
		sig := ed25519.Sign(ed25519.PrivateKey(priv), []byte(hex.EncodeToString(sum[:])))
		sigPath := os.Args[2] + ".sig"
		os.WriteFile(sigPath, []byte(hex.EncodeToString(sig)), 0o644)
		fmt.Println("signed:", sigPath, "file-sha256:", hex.EncodeToString(sum[:]))
	case "verify":
		if len(os.Args) < 4 {
			die(fmt.Errorf("usage: verify <file> <sigHex> [public.key]"))
		}
		pubPath := "public.key"
		if len(os.Args) > 4 {
			pubPath = os.Args[4]
		}
		pubHex, err := os.ReadFile(pubPath)
		if err != nil {
			die(err)
		}
		pub, err := hex.DecodeString(string(pubHex))
		if err != nil {
			die(err)
		}
		data, err := os.ReadFile(os.Args[2])
		if err != nil {
			die(err)
		}
		sum := sha256.Sum256(data)
		sig, err := hex.DecodeString(os.Args[3])
		if err != nil {
			die(err)
		}
		if ed25519.Verify(ed25519.PublicKey(pub), []byte(hex.EncodeToString(sum[:])), sig) {
			fmt.Println("verify OK")
		} else {
			die(fmt.Errorf("verify FAILED"))
		}
	case "sha256":
		data, err := os.ReadFile(os.Args[2])
		if err != nil {
			die(err)
		}
		sum := sha256.Sum256(data)
		fmt.Println(hex.EncodeToString(sum[:]))
	case "sign-manifest":
		// R-20261203-002：对升级清单规范串签名。stdout 仅输出 hex 签名（供脚本捕获），
		// 诊断走 stderr。密钥文件 = hex(64B ed25519.PrivateKey)，与 keygen 格式一致。
		if len(os.Args) < 3 {
			die(fmt.Errorf("usage: sign-manifest <manifest.json> [private.key]"))
		}
		keyPath := "manifest-ed25519.private.key"
		if len(os.Args) > 3 {
			keyPath = os.Args[3]
		}
		priv, err := loadPrivateKey(keyPath)
		if err != nil {
			die(err)
		}
		m, err := loadManifestFile(os.Args[2])
		if err != nil {
			die(err)
		}
		canonical := update.BuildManifestCanonical(m)
		sig := ed25519.Sign(priv, []byte(canonical))
		// WMERGE-FIX-20261204：canonical 调试串原打 stderr——PS 5.1 发布脚本
		// （$ErrorActionPreference=Stop + 2>$null）会因 native stderr 直接终止，
		// 签名输出拿不到；规范串由调用方按需打印，此处保持 stdout 纯净。
		fmt.Println(hex.EncodeToString(sig))
	case "verify-manifest":
		// 验证清单 sig 字段：默认用客户端内嵌公钥（update.ManifestPubKeyHex，
		// 保证"发布机私钥 ↔ 客户端公钥"配对一致），也可显式给 public.key 或 hex。
		if len(os.Args) < 3 {
			die(fmt.Errorf("usage: verify-manifest <manifest.json> [public.key|pubHex]"))
		}
		pubHex := update.ManifestPubKeyHex
		if len(os.Args) > 3 {
			pubHex = os.Args[3]
			if !isHex64(pubHex) {
				b, err := os.ReadFile(pubHex)
				if err != nil {
					die(err)
				}
				pubHex = strings.TrimSpace(string(b))
			}
		}
		pub, err := hex.DecodeString(pubHex)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			die(fmt.Errorf("public key invalid (need 32-byte hex)"))
		}
		m, err := loadManifestFile(os.Args[2])
		if err != nil {
			die(err)
		}
		if strings.TrimSpace(m.Sig) == "" {
			die(fmt.Errorf("manifest has no sig field"))
		}
		sig, err := hex.DecodeString(strings.TrimSpace(m.Sig))
		if err != nil || len(sig) != ed25519.SignatureSize {
			die(fmt.Errorf("sig invalid (need 64-byte hex)"))
		}
		if !ed25519.Verify(ed25519.PublicKey(pub), []byte(update.BuildManifestCanonical(m)), sig) {
			die(fmt.Errorf("manifest verify FAILED"))
		}
		fmt.Println("manifest verify OK")
	default:
		usage()
	}
}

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

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func usage() {
	fmt.Println(`usage:
  xd-tools keygen
  xd-tools sign <file> [private.key]
  xd-tools verify <file> <sigHex> [public.key]
  xd-tools sha256 <file>
  xd-tools sign-manifest <manifest.json> [private.key]
  xd-tools verify-manifest <manifest.json> [public.key|pubHex]`)
	os.Exit(1)
}

func die(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
