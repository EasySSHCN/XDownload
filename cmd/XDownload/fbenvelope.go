package main

// XDownload 客户端加密信封（对齐 EasySSH fb 协议：A256GCM-HS256）
// 信封 = { v:1, alg:"A256GCM-HS256", ts, nonce(b64), ct(b64), tag(b64), mac(b64) }
// enc/mac = HMAC-SHA256(key=masterRaw, msg="enc"/"mac")；mac = HMAC(macKey, "ts.nonce.ct.tag")

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const fbMasterB64 = "ButeFKeBLoi5On7JOVQV9HmhdKmWhdv4+Y/TeEeRb6A="
const fbSiteBase = "https://xdownload.cn"

func fbDerive(masterRaw []byte) (encKey, macKey []byte) {
	h := hmac.New(sha256.New, masterRaw)
	h.Write([]byte("enc"))
	encKey = h.Sum(nil)
	h2 := hmac.New(sha256.New, masterRaw)
	h2.Write([]byte("mac"))
	macKey = h2.Sum(nil)
	return
}

// fbSeal 构造加密信封 JSON 字符串
func fbSeal(plaintext map[string]any) (string, error) {
	masterRaw, err := base64.StdEncoding.DecodeString(fbMasterB64)
	if err != nil || len(masterRaw) != 32 {
		return "", errors.New("fb master key invalid")
	}
	encKey, macKey := fbDerive(masterRaw)
	plain, err := json.Marshal(plaintext)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, nonce, plain, nil)
	ct, tag := sealed[:len(sealed)-16], sealed[len(sealed)-16:]
	nonceB64 := base64.StdEncoding.EncodeToString(nonce)
	ctB64 := base64.StdEncoding.EncodeToString(ct)
	tagB64 := base64.StdEncoding.EncodeToString(tag)
	ts := fmt.Sprint(time.Now().UnixMilli())
	macInput := ts + "." + nonceB64 + "." + ctB64 + "." + tagB64
	mac := hmac.New(sha256.New, macKey)
	mac.Write([]byte(macInput))
	env := map[string]any{
		"v":     1,
		"alg":   "A256GCM-HS256",
		"ts":    ts,
		"nonce": nonceB64,
		"ct":    ctB64,
		"tag":   tagB64,
		"mac":   base64.StdEncoding.EncodeToString(mac.Sum(nil)),
	}
	b, err := json.Marshal(env)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// fbPost 发送加密信封到官网 PHP 端点
func fbPost(endpoint string, plaintext map[string]any) error {
	env, err := fbSeal(plaintext)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Post(fbSiteBase+endpoint, "application/json", bytes.NewReader([]byte(env)))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var out struct {
		Ok      bool   `json:"ok"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &out)
	if resp.StatusCode != http.StatusOK || !out.Ok {
		if out.Message != "" {
			return errors.New(out.Message)
		}
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	return nil
}
