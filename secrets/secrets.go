package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
)

// Cipher encrypts and decrypts with one key, safe for concurrent use.
type Cipher struct {
	aead cipher.AEAD
}

const KeyLen = 32

func New(hexKey string) (*Cipher, error) {
	if len(hexKey) != 2*KeyLen {
		return nil, fmt.Errorf("key must be %d hex characters, got %d", 2*KeyLen, len(hexKey))
	}
	key, err := hex.DecodeString(hexKey)
	if err != nil {
		// err isn't wrapped, because it quotes a character of the key, and this ends up in the logs
		return nil, errors.New("key has a character that isn't hex")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return &Cipher{aead: aead}, nil
}

// Encrypt returns the random nonce followed by the encrypted plaintext.
// Owner says what the value belongs to and isn't stored. Decrypt needs the same owner.
func (c *Cipher) Encrypt(plaintext []byte, owner string) []byte {
	nonce := make([]byte, c.aead.NonceSize())
	// No error check, as Read never returns one. If the OS can't supply random bytes it crashes
	// the program, which is safer than going on with a nonce that could repeat and break GCM.
	rand.Read(nonce)
	return c.aead.Seal(nonce, nonce, plaintext, []byte(owner))
}

// Decrypt reverses Encrypt. It fails if the key or owner differ, or the data was changed.
func (c *Cipher) Decrypt(data []byte, owner string) ([]byte, error) {
	size := c.aead.NonceSize()
	if len(data) < size {
		return nil, errors.New("failed to decrypt: data is too short")
	}
	plaintext, err := c.aead.Open(nil, data[:size], data[size:], []byte(owner))
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt: %w", err)
	}
	return plaintext, nil
}
