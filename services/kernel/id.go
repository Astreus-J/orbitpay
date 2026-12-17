package kernel

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
)

// ErrInvalidID is returned for a string that is not a well-formed prefixed ID.
var ErrInvalidID = errors.New("kernel: invalid id")

// Prefix names the kind of entity an ID belongs to, so an agent ID can never be
// mistaken for a payment intent ID. Prefixes are 2 to 5 lowercase letters.
type Prefix string

// Prefixes of the entities in docs/architecture/domain-model.md that exist so far.
// Add a prefix in the same change that adds its entity.
const (
	PrefixAgent         Prefix = "agt"
	PrefixPaymentIntent Prefix = "pi"
)

// valid reports whether p is 2 to 5 lowercase ASCII letters.
func (p Prefix) valid() bool {
	return len(p) >= 2 && len(p) <= 5 && onlyBytes(string(p), func(c byte) bool { return c >= 'a' && c <= 'z' })
}

// ID is an opaque, prefixed identifier: "<prefix>_<26 lowercase base32 characters>",
// for example "pi_mfrggzdfmz2gk4tfonuxg5dpna". The 26 characters carry 128 bits.
type ID string

// idEncoding is lowercase RFC 4648 base32 without padding: 16 bytes make 26 characters.
var idEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

const idBodyLen = 26

// Prefix returns the prefix of the ID, or "" if the ID has none.
func (id ID) Prefix() Prefix {
	for i := 0; i < len(id); i++ {
		if id[i] == '_' {
			return Prefix(id[:i])
		}
	}
	return ""
}

// String returns the ID as text.
func (id ID) String() string { return string(id) }

// ParseID validates s as an ID of the wanted kind. A well-formed ID of another kind is
// refused, so handlers cannot be fed the wrong entity's ID by accident.
func ParseID(want Prefix, s string) (ID, error) {
	if !want.valid() {
		return "", fmt.Errorf("%w: invalid prefix %q", ErrInvalidID, want)
	}
	if len(s) != len(want)+1+idBodyLen || s[:len(want)] != string(want) || s[len(want)] != '_' {
		return "", fmt.Errorf("%w: %q is not a %s id", ErrInvalidID, s, want)
	}
	body := s[len(want)+1:]
	raw, err := idEncoding.DecodeString(body)
	// Re-encoding must give the same text: that rejects non-canonical trailing bits, so
	// one identifier has exactly one spelling.
	if err != nil || !onlyBytes(body, isBase32Byte) || idEncoding.EncodeToString(raw) != body {
		return "", fmt.Errorf("%w: %q has a malformed body", ErrInvalidID, s)
	}
	return ID(s), nil
}

func isBase32Byte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '2' && c <= '7')
}

func formatID(p Prefix, raw [16]byte) ID {
	return ID(string(p) + "_" + idEncoding.EncodeToString(raw[:]))
}

// IDGenerator creates new IDs. Domain code receives one instead of calling a random
// source, so tests can be deterministic.
type IDGenerator interface {
	NewID(Prefix) (ID, error)
}

// RandomIDs is the production generator: 128 random bits from crypto/rand.
type RandomIDs struct{}

// NewID returns a new random ID with the given prefix.
func (RandomIDs) NewID(p Prefix) (ID, error) {
	if !p.valid() {
		return "", fmt.Errorf("%w: invalid prefix %q", ErrInvalidID, p)
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("kernel: random source failed: %w", err)
	}
	return formatID(p, raw), nil
}

// SequentialIDs is a deterministic generator for tests: it yields 1, 2, 3, ... in the
// body of each ID, so the Nth ID of any prefix is the same on every run. It is safe
// for concurrent use.
type SequentialIDs struct {
	mu sync.Mutex
	n  uint64
}

// NewID returns the next ID in sequence.
func (g *SequentialIDs) NewID(p Prefix) (ID, error) {
	if !p.valid() {
		return "", fmt.Errorf("%w: invalid prefix %q", ErrInvalidID, p)
	}
	g.mu.Lock()
	g.n++
	n := g.n
	g.mu.Unlock()
	var raw [16]byte
	binary.BigEndian.PutUint64(raw[8:], n)
	return formatID(p, raw), nil
}
