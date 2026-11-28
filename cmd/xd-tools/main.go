// XDownload 签名/密钥工具：
//   xd-tools keygen                 生成 Ed25519 密钥对（私钥离线保管！）
//   xd-tools sign <file> [key]      对文件签名，输出 <file>.sig
//   xd-tools verify <file> <sigHex> [pubkey]
//   xd-tools sha256 <file>          输出 SHA-256
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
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
	default:
		usage()
	}
}

func usage() {
	fmt.Println(`usage:
  xd-tools keygen
  xd-tools sign <file> [private.key]
  xd-tools verify <file> <sigHex> [public.key]
  xd-tools sha256 <file>`)
	os.Exit(1)
}

func die(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
