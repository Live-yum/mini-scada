// Package secret provides authenticated encryption for small stored secrets.
// Callers must manage the key outside the database and must not log plaintext.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
)

const maxSecretSize = 64 << 10
const version byte = 1

// Box holds an AES-256-GCM key. Its key must be independently generated,
// protected, and retained across restarts; losing it makes data unrecoverable.
type Box struct{ aead cipher.AEAD }

func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, errors.New("secret key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts plaintext, binding it to a stable, non-secret record and field
// identifier. The returned bytes are suitable for storage, never the key.
func (b *Box) Seal(context string, plaintext []byte) ([]byte, error) {
	if !validContext(context) || len(plaintext) > maxSecretSize {
		return nil, errors.New("invalid secret context or size")
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	out := append([]byte{version}, nonce...)
	return b.aead.Seal(out, nonce, plaintext, []byte(context)), nil
}

// Open rejects modified data, an incorrect key, and a different context.
func (b *Box) Open(context string, data []byte) ([]byte, error) {
	n := b.aead.NonceSize()
	if !validContext(context) || len(data) < 1+n+b.aead.Overhead() || len(data) > 1+n+b.aead.Overhead()+maxSecretSize || data[0] != version {
		return nil, errors.New("invalid encrypted secret")
	}
	plaintext, err := b.aead.Open(nil, data[1:1+n], data[1+n:], []byte(context))
	if err != nil {
		return nil, errors.New("cannot authenticate encrypted secret")
	}
	return plaintext, nil
}

func validContext(context string) bool { return len(context) > 0 && len(context) <= 1024 }
