package secrets

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

var (
	testKey  = strings.Repeat("ab", KeyLen)
	otherKey = strings.Repeat("cd", KeyLen)
)

func newTestCipher(t *testing.T, hexKey string) *Cipher {
	t.Helper()
	c, err := New(hexKey)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return c
}

func TestNew(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		wantErr string
	}{
		{"empty", "", "got 0"},
		{"too short", strings.Repeat("ab", KeyLen-1), "got 62"},
		{"too long", strings.Repeat("ab", KeyLen+1), "got 66"},
		{"trailing newline", testKey + "\n", "got 65"},
		{"not hex", strings.Repeat("zz", KeyLen), "isn't hex"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(tt.key)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("want an error mentioning %q, got %v", tt.wantErr, err)
			}
			if tt.key != "" && strings.Contains(err.Error(), tt.key) {
				t.Errorf("want the key left out of the error, got %q", err)
			}
		})
	}
}

func TestEncryptDecrypt(t *testing.T) {
	tests := map[string][]byte{
		"env file": []byte("DB_PASS=hunter2\nAPI_KEY='a $b c'\n"),
		"empty":    {},
		"large":    bytes.Repeat([]byte("x"), 1<<20),
	}
	c := newTestCipher(t, testKey)
	for name, plaintext := range tests {
		t.Run(name, func(t *testing.T) {
			data := c.Encrypt(plaintext, "global")
			if len(plaintext) > 0 && bytes.Contains(data, plaintext) {
				t.Error("want the plaintext to be unreadable in the encrypted data")
			}
			got, err := c.Decrypt(data, "global")
			if err != nil {
				t.Fatalf("Decrypt() error = %v", err)
			}
			if !bytes.Equal(got, plaintext) {
				t.Errorf("want %d bytes back unchanged, got %d bytes", len(plaintext), len(got))
			}
		})
	}
}

func TestEncrypt(t *testing.T) {
	c := newTestCipher(t, testKey)
	plaintext := []byte("A=1")
	if bytes.Equal(c.Encrypt(plaintext, "global"), c.Encrypt(plaintext, "global")) {
		t.Error("want the same plaintext to encrypt differently each time")
	}
}

func TestDecrypt(t *testing.T) {
	c := newTestCipher(t, testKey)
	data := c.Encrypt([]byte("A=1"), "stack:web")

	changed := slices.Clone(data)
	changed[len(changed)-1] ^= 1

	tests := []struct {
		name  string
		c     *Cipher
		data  []byte
		owner string
	}{
		{"another key", newTestCipher(t, otherKey), data, "stack:web"},
		{"another owner", c, data, "stack:db"},
		{"changed data", c, changed, "stack:web"},
		{"truncated data", c, data[:8], "stack:web"},
		{"no data", c, nil, "stack:web"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.c.Decrypt(tt.data, tt.owner); err == nil {
				t.Error("Decrypt() want an error, got nil")
			}
		})
	}
}
