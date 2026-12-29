// Package digest protects short-lived email verification codes at rest.
package digest

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

var ErrKey = errors.New("email verification HMAC key must be an independent base64-encoded 32-byte secret")

func Key(encoded string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(key) != 32 {
		return nil, ErrKey
	}
	return key, nil
}

func signature(key []byte, scope, salt, code string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("email-code-v1\x00" + scope + "\x00" + salt + "\x00" + strings.TrimSpace(code)))
	return mac.Sum(nil)
}

func Seal(key []byte, scope, code string) (string, error) {
	if len(key) != 32 {
		return "", ErrKey
	}
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	salt := base64.RawURLEncoding.EncodeToString(buf[:])
	return "h1." + salt + "." + base64.RawURLEncoding.EncodeToString(signature(key, scope, salt, code)), nil
}

func Matches(key []byte, scope, stored, candidate string) bool {
	parts := strings.Split(stored, ".")
	if len(key) != 32 || len(parts) != 3 || parts[0] != "h1" || len(parts[1]) != 22 {
		return false
	}
	mac, err := base64.RawURLEncoding.DecodeString(parts[2])
	return err == nil && hmac.Equal(mac, signature(key, scope, parts[1], candidate))
}
