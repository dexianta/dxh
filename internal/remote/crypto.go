package remote

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
)

const (
	relayAuthHMACLabel = "dxh-relay-auth-v1"
	e2eKeyHMACLabel    = "dxh-e2e-aes256-v1"
)

// DeriveRelayAuthToken derives the authentication token presented to the relay from the
// phone-link client secret using HMAC-SHA256. Because this is one-way, a relay server never
// learns the raw client secret needed to derive the E2E encryption key.
func DeriveRelayAuthToken(clientSecret string) string {
	mac := hmac.New(sha256.New, []byte(clientSecret))
	_, _ = mac.Write([]byte(relayAuthHMACLabel))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// relaySecretMatches reports whether a phone's token proves the same client secret the relay
// holds for a tunnel. Either side may use the raw secret or its DeriveRelayAuthToken form:
// a host registers the derived form only when its probe says the relay supports it, and a
// phone app sends the derived form from v0.2.80 on. So token and stored can each be raw or
// derived, and all four pairings of one secret must match.
func relaySecretMatches(stored, token string) bool {
	if stored == "" || token == "" {
		return false
	}
	eq := func(a, b string) bool {
		return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
	}
	return eq(token, stored) || // same form
		eq(DeriveRelayAuthToken(token), stored) || // raw token, derived stored
		eq(token, DeriveRelayAuthToken(stored)) // derived token, raw stored
}

// sameRelaySecret reports whether two secrets a host registered are one secret, raw or
// derived, so a host re-registering in the other form isn't mistaken for a rotation.
func sameRelaySecret(a, b string) bool {
	return relaySecretMatches(a, b) || relaySecretMatches(b, a)
}

// DeriveE2EKey derives a 256-bit AES-GCM key from the phone-link client secret.
func DeriveE2EKey(clientSecret string) [32]byte {
	mac := hmac.New(sha256.New, []byte(clientSecret))
	_, _ = mac.Write([]byte(e2eKeyHMACLabel))
	var key [32]byte
	copy(key[:], mac.Sum(nil))
	return key
}

// EncryptE2E encrypts plaintext with AES-256-GCM using a fresh 12-byte random nonce.
func EncryptE2E(key [32]byte, plaintext []byte) (ivB64, ctB64 string, err error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", "", err
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		return "", "", err
	}
	ct := gcm.Seal(nil, iv, plaintext, nil)
	return base64.StdEncoding.EncodeToString(iv), base64.StdEncoding.EncodeToString(ct), nil
}

// DecryptE2E decrypts an AES-256-GCM frame produced by EncryptE2E (or Web Crypto SubtleCrypto).
func DecryptE2E(key [32]byte, ivB64, ctB64 string) ([]byte, error) {
	iv, err := base64.StdEncoding.DecodeString(ivB64)
	if err != nil {
		return nil, errors.New("invalid e2e iv")
	}
	ct, err := base64.StdEncoding.DecodeString(ctB64)
	if err != nil {
		return nil, errors.New("invalid e2e ciphertext")
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(iv) != gcm.NonceSize() {
		return nil, errors.New("invalid e2e nonce length")
	}
	plain, err := gcm.Open(nil, iv, ct, nil)
	if err != nil {
		return nil, errors.New("e2e decryption failed")
	}
	return plain, nil
}
