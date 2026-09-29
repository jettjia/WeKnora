package ontology

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
)

// 数据连接凭据的密钥安全链路（§5.2 设计契约）：AES-GCM 加密存储，仅后端可解密
// 并在请求时代理注入——不写入结构快照、不进引擎、不进日志、界面不回显。
// 密钥来自 ONTOLOGY_SECRET_KEY（SHA-256 派生 32 字节）。

var errCrypto = errors.New("ontology: credential crypto unavailable (set ONTOLOGY_SECRET_KEY)")

func deriveKey(secret string) []byte {
	h := sha256.Sum256([]byte(secret))
	return h[:]
}

// encryptSecret seals a plaintext credential into a base64 AES-GCM blob.
func encryptSecret(secret, plaintext string) (string, error) {
	if secret == "" {
		return "", errCrypto
	}
	block, err := aes.NewCipher(deriveKey(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// decryptSecret opens a stored credential blob.
func decryptSecret(secret, blob string) (string, error) {
	if secret == "" {
		return "", errCrypto
	}
	data, err := base64.StdEncoding.DecodeString(blob)
	if err != nil {
		return "", fmt.Errorf("credential blob: %w", err)
	}
	block, err := aes.NewCipher(deriveKey(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("credential blob too short")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
	if err != nil {
		return "", errors.New("credential decrypt failed")
	}
	return string(plain), nil
}
