// Package sealer encrypts small secrets at rest with AES-256-GCM and rotatable keys. The first key seals, every key
// opens; the sealed form names the key, so a key can be replaced without touching the data until it is resealed. The
// additional data (the owner of the secret) is bound to the ciphertext: a blob copied to another row does not open.
package sealer

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Sealer encrypts the secrets at rest with AES-256-GCM. The first key seals; every key opens.
type Sealer struct {
	keys []sealKey
}

type sealKey struct {
	id   string
	aead cipher.AEAD
}

// New parses "id:base64key" entries (key = 32 bytes, standard or URL base64).
func New(entries []string) (*Sealer, error) {
	s := &Sealer{}
	for _, e := range entries {
		id, raw, ok := strings.Cut(strings.TrimSpace(e), ":")
		if !ok || id == "" || strings.ContainsAny(id, ":") {
			return nil, errors.New("sealer: key must look like id:base64")
		}
		key, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			if key, err = base64.RawURLEncoding.DecodeString(raw); err != nil {
				return nil, fmt.Errorf("sealer: key %s: %w", id, err)
			}
		}
		if len(key) != 32 {
			return nil, fmt.Errorf("sealer: key %s must be 32 bytes, got %d", id, len(key))
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		s.keys = append(s.keys, sealKey{id: id, aead: aead})
	}
	if len(s.keys) == 0 {
		return nil, errors.New("sealer: no key")
	}
	return s, nil
}

// KeyID is the id of the key that seals.
func (s *Sealer) KeyID() string { return s.keys[0].id }

// Seal returns id | 0x00 | nonce | ciphertext, with aad bound as additional data.
func (s *Sealer) Seal(secret []byte, aad string) ([]byte, error) {
	k := s.keys[0]
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte(k.id), 0)
	out = append(out, nonce...)
	return k.aead.Seal(out, nonce, secret, []byte(aad)), nil
}

// Open reverses Seal with the key named in the data; a wrong aad fails.
func (s *Sealer) Open(sealed []byte, aad string) ([]byte, error) {
	i := 0
	for i < len(sealed) && sealed[i] != 0 {
		i++
	}
	if i == len(sealed) {
		return nil, errors.New("sealer: malformed sealed secret")
	}
	id, rest := string(sealed[:i]), sealed[i+1:]
	for _, k := range s.keys {
		if k.id != id {
			continue
		}
		n := k.aead.NonceSize()
		if len(rest) < n {
			return nil, errors.New("sealer: malformed sealed secret")
		}
		return k.aead.Open(nil, rest[:n], rest[n:], []byte(aad))
	}
	return nil, fmt.Errorf("sealer: unknown key %q", id)
}

// NeedsReseal reports that the data was sealed with a key that is not the current one.
func (s *Sealer) NeedsReseal(sealed []byte) bool {
	return !strings.HasPrefix(string(sealed), s.keys[0].id+"\x00")
}
