package access

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

// redacted is what every secret-like type prints, whatever the verb.
const redacted = "[redacted]"

// Token layout: "opk_" + the 26 characters of the credential id + "_" + 43 characters of
// unpadded base64url (32 random bytes). The fixed, distinctive prefix lets secret scanners and
// log filters recognise a leaked credential; the id part is public, the secret part is not.
const (
	tokenPrefix    = "opk_"
	idBodyLen      = 26
	secretBytes    = 32
	secretLen      = 43 // base64.RawURLEncoding.EncodedLen(secretBytes)
	tokenLen       = len(tokenPrefix) + idBodyLen + 1 + secretLen
	credentialKind = "crd_"
)

// Token is a presented or newly issued credential. It prints as a placeholder with every
// formatting verb, logs as a placeholder, and refuses to be marshalled to JSON or text, so it
// leaves a process only through Reveal, which is called in exactly two places: the operator tool
// that shows a new credential once, and nowhere else.
type Token struct{ s string }

// String returns a placeholder, never the credential.
func (Token) String() string { return redacted }

// GoString makes %#v print a placeholder too.
func (Token) GoString() string { return redacted }

// LogValue makes slog print a placeholder.
func (Token) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalJSON refuses: a credential is never part of a document.
func (Token) MarshalJSON() ([]byte, error) {
	return nil, errors.New("access: a token is not marshalled")
}

// MarshalText refuses, for the same reason.
func (Token) MarshalText() ([]byte, error) {
	return nil, errors.New("access: a token is not marshalled")
}

// Reveal returns the credential. Call it only to show a new credential to its owner, once.
func (t Token) Reveal() string { return t.s }

// IsZero reports whether t is the zero Token.
func (t Token) IsZero() bool { return t.s == "" }

// ParseToken checks the shape of a presented credential and returns it. The error never
// contains the input. It is strict: exactly the layout above, and a canonical encoding, so a
// credential has one spelling.
func ParseToken(s string) (Token, error) {
	t := Token{s}
	if _, _, err := t.parts(); err != nil {
		return Token{}, ErrInvalidCredential
	}
	return t, nil
}

// parts splits a well-formed token into its credential id and its secret part.
func (t Token) parts() (id kernel.ID, secret string, err error) {
	s := t.s
	if len(s) != tokenLen || s[:len(tokenPrefix)] != tokenPrefix || s[len(tokenPrefix)+idBodyLen] != '_' {
		return kernel.ID{}, "", ErrInvalidCredential
	}
	id, err = kernel.ParseID(kernel.PrefixCredential, credentialKind+s[len(tokenPrefix):len(tokenPrefix)+idBodyLen])
	if err != nil {
		return kernel.ID{}, "", ErrInvalidCredential
	}
	secret = s[len(s)-secretLen:]
	raw, derr := base64.RawURLEncoding.Strict().DecodeString(secret)
	if derr != nil || len(raw) != secretBytes {
		return kernel.ID{}, "", ErrInvalidCredential
	}
	return id, secret, nil
}

// newToken assembles a token from a credential id and the random bytes of its secret.
func newToken(id kernel.ID, secret []byte) Token {
	body := id.String()[len(credentialKind):]
	return Token{tokenPrefix + body + "_" + base64.RawURLEncoding.EncodeToString(secret)}
}

// Pepper is the key of the keyed hash. It lives outside the database (an environment file or
// the platform's secret mechanism), so a copy of the credentials table cannot be checked against
// guesses. Rotating it invalidates every credential: they are reissued.
type Pepper struct{ key []byte }

// minPepper is the shortest accepted key, in bytes: the size of the SHA-256 output.
const minPepper = 32

// NewPepper copies key. It must be at least 32 bytes of random data; a short or all-zero key
// is refused so a placeholder cannot reach production by accident.
func NewPepper(key []byte) (Pepper, error) {
	if len(key) < minPepper {
		return Pepper{}, errors.New("access: the credential key must be at least 32 bytes")
	}
	allZero := true
	for _, b := range key {
		if b != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		return Pepper{}, errors.New("access: the credential key must not be all zeros")
	}
	return Pepper{key: append([]byte(nil), key...)}, nil
}

// ParsePepper decodes a key written as hex (at least 64 characters, so 32 bytes), the form the
// operator generates with `openssl rand -hex 32`. The error never contains the input.
func ParsePepper(hexKey string) (Pepper, error) {
	key, err := hex.DecodeString(strings.TrimSpace(hexKey))
	if err != nil {
		return Pepper{}, errors.New("access: the credential key is not hexadecimal")
	}
	return NewPepper(key)
}

// IsZero reports whether p is the zero Pepper, which hashes nothing.
func (p Pepper) IsZero() bool { return len(p.key) == 0 }

// String returns a placeholder.
func (Pepper) String() string { return redacted }

// GoString makes %#v print a placeholder too.
func (Pepper) GoString() string { return redacted }

// LogValue makes slog print a placeholder.
func (Pepper) LogValue() slog.Value { return slog.StringValue(redacted) }

// VerifierHash is the lower-case hex HMAC-SHA256 of a credential's secret part.
type VerifierHash struct{ hex string }

// ParseVerifierHash checks the shape a store holds: 64 lower-case hex characters.
func ParseVerifierHash(s string) (VerifierHash, error) {
	h := VerifierHash{s}
	if !h.IsValid() {
		return VerifierHash{}, errors.New("access: a verifier hash is 64 lower-case hex characters")
	}
	return h, nil
}

// IsValid reports whether h has the shape a store may keep.
func (h VerifierHash) IsValid() bool {
	if len(h.hex) != 64 {
		return false
	}
	for i := 0; i < len(h.hex); i++ {
		if c := h.hex[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Hex returns the hash for a store to keep.
func (h VerifierHash) Hex() string { return h.hex }

// String returns a placeholder: the hash is not a credential, but nothing needs to print it.
func (VerifierHash) String() string { return redacted }

// GoString makes %#v print a placeholder too.
func (VerifierHash) GoString() string { return redacted }

// LogValue makes slog print a placeholder.
func (VerifierHash) LogValue() slog.Value { return slog.StringValue(redacted) }

// hashVersion is the first line of every hashed secret: a change of format changes it.
const hashVersion = "orbitpay.credential.v1"

// verifier is HMAC-SHA256(pepper, version "\n" credential id "\n" secret), in lower-case hex.
// Binding the id means a stolen row cannot be re-attached to another credential id.
func (p Pepper) verifier(id kernel.ID, secret string) VerifierHash {
	mac := hmac.New(sha256.New, p.key)
	mac.Write([]byte(hashVersion + "\n" + id.String() + "\n" + secret))
	return VerifierHash{hex.EncodeToString(mac.Sum(nil))}
}
