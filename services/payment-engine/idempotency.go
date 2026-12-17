package paymentengine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

// IdempotencyKey is what a caller sends (the Idempotency-Key header) to make a creation safe
// to repeat: the same key from the same agent with the same terms is the same intent. It is
// 1 to 255 printable ASCII characters without spaces, the bound the database enforces too.
type IdempotencyKey struct{ s string }

// Sentinel errors of idempotency. They are not violations of the terms.
var (
	// ErrInvalidIdempotencyKey: the key is empty, too long, or has a character outside '!'..'~'.
	ErrInvalidIdempotencyKey = errors.New("paymentengine: invalid idempotency key")
	// ErrIdempotencyConflict: the agent already used this key for different terms. Nothing was
	// created. The caller sent two different requests under one key, which is a bug in the
	// caller, never something to retry; the message does not repeat the other terms.
	ErrIdempotencyConflict = errors.New("paymentengine: idempotency key already used with different terms")
	// ErrIdempotencyKeyNotFound is returned by IntentStore.FindByKey when the agent never used
	// the key.
	ErrIdempotencyKeyNotFound = errors.New("paymentengine: idempotency key not found")
	// ErrIdempotencyKeyTaken is returned by IntentStore.CreateWithKey when another creation
	// stored the key first. Nothing was written. The caller looks the key up again.
	ErrIdempotencyKeyTaken = errors.New("paymentengine: idempotency key already taken")
)

// maxIdempotencyKey is the longest key, in bytes.
const maxIdempotencyKey = 255

// ParseIdempotencyKey validates a key.
func ParseIdempotencyKey(s string) (IdempotencyKey, error) {
	if n := len(s); n < 1 || n > maxIdempotencyKey {
		return IdempotencyKey{}, fmt.Errorf("%w: length %d, want 1 to %d", ErrInvalidIdempotencyKey, n, maxIdempotencyKey)
	}
	if !onlyBytes(s, func(c byte) bool { return c >= '!' && c <= '~' }) {
		return IdempotencyKey{}, fmt.Errorf("%w: only printable ASCII without spaces", ErrInvalidIdempotencyKey)
	}
	return IdempotencyKey{s}, nil
}

// String returns the key. A key is a secret-free client token, but it is still the caller's
// data: log it only with the agent it belongs to.
func (k IdempotencyKey) String() string { return k.s }

// IsZero reports whether k is the zero key, which is not valid.
func (k IdempotencyKey) IsZero() bool { return k.s == "" }

// RequestDigest identifies the terms of a request: 64 lower-case hex characters.
type RequestDigest string

// IsValid reports whether d has the shape Terms.Digest produces: 64 lower-case hex characters,
// which is also what the database requires.
func (d RequestDigest) IsValid() bool {
	return len(d) == 64 && onlyBytes(string(d), func(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' })
}

// digestVersion is the first line of every digested request: a change of format changes it.
const digestVersion = "orbitpay.request.v1"

// Digest returns the digest of the terms exactly as the caller sent them: SHA-256 of one
// line per field, `name=<Go-quoted value>`, joined by "\n", after the version line:
//
//	agent_id, payer.network, payer.address, payee.network, payee.address, amount.network,
//	amount.asset, amount.decimals, amount.value, destination.network, destination.asset,
//	destination.decimals, protocol.kind, protocol.reference, expires_at
//
// where amount.value is the integer in the smallest unit and expires_at is RFC 3339 in UTC,
// truncated to the microsecond, with trailing zeros of the fraction removed. Quoting makes
// the encoding unambiguous whatever a value contains.
//
// It runs before validation and never consults the catalog, so a replay is recognised even
// if the catalog changed or the expiry has passed since. The price: two spellings of one
// address (such as different letter case on a network that ignores it) are two different
// requests, and reusing a key with the other spelling is a conflict, not a replay. That is
// the safe side: the caller sent something different.
func (t Terms) Digest() RequestDigest {
	asset := t.Amount.Asset()
	field := func(name, value string) string { return name + "=" + strconv.Quote(value) }
	lines := []string{
		digestVersion,
		field("agent_id", t.AgentID.String()),
		field("payer.network", string(t.Payer.Network)),
		field("payer.address", t.Payer.Address),
		field("payee.network", string(t.Payee.Network)),
		field("payee.address", t.Payee.Address),
		field("amount.network", string(asset.Network())),
		field("amount.asset", asset.ID()),
		field("amount.decimals", strconv.Itoa(int(asset.Decimals()))),
		field("amount.value", strconv.FormatInt(t.Amount.Amount(), 10)),
		field("destination.network", string(t.Destination.Network())),
		field("destination.asset", t.Destination.ID()),
		field("destination.decimals", strconv.Itoa(int(t.Destination.Decimals()))),
		field("protocol.kind", string(t.Protocol.Kind)),
		field("protocol.reference", t.Protocol.Reference),
		field("expires_at", t.ExpiresAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)),
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return RequestDigest(hex.EncodeToString(sum[:]))
}

// KeyedIntent is an intent found by its idempotency key, with the digest of the request that
// created it.
type KeyedIntent struct {
	// Intent is the intent as it is now, not as it was when created: it may have moved on.
	Intent Intent
	Digest RequestDigest
}

// withinBounds reports whether every free-form string of the terms is no longer than the
// bound validation applies to it (maxAccountField for networks, addresses and the protocol
// kind, maxProtocolReference for the reference). The other fields are built by constructors
// that bound them. Digest reads all of them, so it must not run on terms that fail this.
func (t Terms) withinBounds() bool {
	for _, v := range []string{string(t.Payer.Network), t.Payer.Address, string(t.Payee.Network), t.Payee.Address, string(t.Protocol.Kind)} {
		if len(v) > maxAccountField {
			return false
		}
	}
	return len(t.Protocol.Reference) <= maxProtocolReference
}

// hasAgent reports whether the terms carry something that can be an agent id, which an
// idempotency lookup needs. Anything else is reported by validation.
func (t Terms) hasAgent() bool {
	return !t.AgentID.IsZero() && t.AgentID.Prefix() == kernel.PrefixAgent
}
