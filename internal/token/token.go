// Package token makes bearer secrets and the hashes stored in their place.
package token

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"strings"
)

// Prefixes tell the kinds apart when one turns up in a log or a secret scanner.
const (
	Agent      = "flagent_"
	Enrollment = "flenroll_"
	Session    = "flsession_"
	Device     = "fldevice_"
)

// New returns prefix followed by 256 random bits.
func New(prefix string) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	return prefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}

// Hash is what the database keeps instead of a token. The tokens carry 256
// random bits, so a fast hash is enough.
func Hash(t string) []byte {
	sum := sha256.Sum256([]byte(t))
	return sum[:]
}
