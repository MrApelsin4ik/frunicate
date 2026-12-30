package chat

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
)

// CloudCipher encrypts/decrypts "cloud" chat messages at rest with a key
// the server itself holds (see cmd/server/main.go for where that key comes
// from). This is deliberately NOT end-to-end: the point of a cloud chat is
// that any of the account's devices can read history right after logging
// in, which requires the server to be able to decrypt it. A "secret chat"
// (chats.type = direct_secret) is the E2E alternative -- see e2e.ts on the
// frontend and the ciphertext/nonce columns on messages, which hold the
// same shape either way, just encrypted by a different party.
type CloudCipher struct {
	gcm cipher.AEAD
}

func NewCloudCipher(key []byte) (*CloudCipher, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("cloud cipher key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return &CloudCipher{gcm: gcm}, nil
}

func (c *CloudCipher) Encrypt(plaintext string) (ciphertextB64, nonceB64 string, err error) {
	nonce := make([]byte, c.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", "", fmt.Errorf("generate nonce: %w", err)
	}
	ct := c.gcm.Seal(nil, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ct), base64.StdEncoding.EncodeToString(nonce), nil
}

func (c *CloudCipher) Decrypt(ciphertextB64, nonceB64 string) (string, error) {
	ct, err := base64.StdEncoding.DecodeString(ciphertextB64)
	if err != nil {
		return "", fmt.Errorf("decode ciphertext: %w", err)
	}
	nonce, err := base64.StdEncoding.DecodeString(nonceB64)
	if err != nil {
		return "", fmt.Errorf("decode nonce: %w", err)
	}
	// cipher.AEAD.Open panics (doesn't error) on a wrong-length nonce -- a
	// malformed/legacy row must not be able to 500 an entire chat's message
	// list just because one message in it can't be decrypted.
	if len(nonce) != c.gcm.NonceSize() {
		return "", fmt.Errorf("decrypt: invalid nonce length %d, want %d", len(nonce), c.gcm.NonceSize())
	}
	pt, err := c.gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt: %w", err)
	}
	return string(pt), nil
}

// EncryptBytes/DecryptBytes are the binary counterparts used for cloud-chat
// attachments -- same key and AEAD as Encrypt/Decrypt, just no base64
// round-trip and the nonce is prefixed onto the returned blob (via Seal's
// dst-accumulation) instead of carried alongside, since there's no separate
// JSON field to put it in for a file body.
func (c *CloudCipher) EncryptBytes(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, c.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	return c.gcm.Seal(nonce, nonce, plaintext, nil), nil
}

func (c *CloudCipher) DecryptBytes(blob []byte) ([]byte, error) {
	nonceSize := c.gcm.NonceSize()
	if len(blob) < nonceSize {
		return nil, fmt.Errorf("ciphertext too short")
	}
	nonce, ct := blob[:nonceSize], blob[nonceSize:]
	pt, err := c.gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}
	return pt, nil
}
