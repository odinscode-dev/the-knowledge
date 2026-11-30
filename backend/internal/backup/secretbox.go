package backup

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

// SecretBox seals the off-site target's credentials for storage in the
// database. AES-256-GCM with a key from the deployment's .env
// (KS_SECRETS_KEY, 32 random bytes, base64): the database alone — a dump, a
// stolen backup — reveals nothing about the storage account.
type SecretBox struct {
	aead cipher.AEAD
	name string // the variable the key came from, for messages
}

// ErrNoSecretsKey means KS_SECRETS_KEY is not set, so credentials can be
// neither stored nor read.
var ErrNoSecretsKey = errors.New("KS_SECRETS_KEY is not set")

// NewSecretBox builds a box from the base64 key. An empty key yields
// ErrNoSecretsKey.
func NewSecretBox(keyBase64 string) (*SecretBox, error) {
	if keyBase64 == "" {
		return nil, ErrNoSecretsKey
	}
	return newBox("KS_SECRETS_KEY", keyBase64)
}

// ErrNoSealKey means KS_BACKUP_KEY is not set, so the secrets of a set can be
// neither sealed nor opened.
var ErrNoSealKey = errors.New("KS_BACKUP_KEY is not set")

// NewSealBox builds the box that seals what a backup set holds in secret: the
// deployment's .env and the database's key archive. Its key, KS_BACKUP_KEY, is
// kept apart from the sets (in the operator's password manager) — a set on its
// own, copied or stolen, reveals none of those secrets.
func NewSealBox(keyBase64 string) (*SecretBox, error) {
	if keyBase64 == "" {
		return nil, ErrNoSealKey
	}
	return newBox("KS_BACKUP_KEY", keyBase64)
}

func newBox(name, keyBase64 string) (*SecretBox, error) {
	key, err := base64.StdEncoding.DecodeString(keyBase64)
	if err != nil {
		return nil, fmt.Errorf("%s is not valid base64: %w", name, err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("%s must be 32 bytes (base64 of 32 random bytes, `openssl rand -base64 32`), got %d", name, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &SecretBox{aead: aead, name: name}, nil
}

// Seal returns nonce || ciphertext.
func (s *SecretBox) Seal(plain []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nonce, nonce, plain, nil), nil
}

// Open reverses Seal. A wrong key or a modified blob fails.
func (s *SecretBox) Open(sealed []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n+s.aead.Overhead() {
		return nil, errors.New("sealed value is too short")
	}
	plain, err := s.aead.Open(nil, sealed[:n], sealed[n:], nil)
	if err != nil {
		return nil, fmt.Errorf("cannot open the sealed value (wrong %s?)", s.name)
	}
	return plain, nil
}
