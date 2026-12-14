package hls

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"testing"
)

// 复现内测靶场 fixture：明文 = 512KB 0x00 + 整块 PKCS7 填充 16×0x10。
func TestStripPKCS7FullBlockPad(t *testing.T) {
	key := make([]byte, 16)
	iv := make([]byte, 16)
	_, _ = rand.Read(key)
	plain := make([]byte, 512*1024)
	padded := append(append([]byte{}, plain...), bytes.Repeat([]byte{16}, 16)...)
	block, _ := aes.NewCipher(key)
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, padded)

	got, err := decryptCBC(ct, key, iv)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("in=%d out=%d", len(ct), len(got))
	if len(got) != len(plain) {
		t.Fatalf("decryptCBC len=%d, want %d（整块 PKCS7 填充未剥）", len(got), len(plain))
	}
	if !bytes.Equal(got, plain) {
		t.Fatal("mismatch")
	}
}

// 对照：非整块填充（padLen=13）
func TestStripPKCS7PartialPad(t *testing.T) {
	key := make([]byte, 16)
	iv := make([]byte, 16)
	_, _ = rand.Read(key)
	plain := make([]byte, 512*1024-13)
	padded := append(append([]byte{}, plain...), bytes.Repeat([]byte{13}, 13)...)
	block, _ := aes.NewCipher(key)
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, padded)

	got, err := decryptCBC(ct, key, iv)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("in=%d out=%d", len(ct), len(got))
	if len(got) != len(plain) {
		t.Fatalf("decryptCBC len=%d, want %d", len(got), len(plain))
	}
}
