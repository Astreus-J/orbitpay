package paymentengine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
)

// Audit event types. An event type is a closed code, never free text.
const (
	// EventIntentCreated records that an intent came into existence in REQUESTED.
	EventIntentCreated = "intent.created"
	// EventStateChanged records a move along the lifecycle.
	EventStateChanged = "intent.state_changed"
)

// GenesisHash is the previous hash of the first event of an intent: 64 zeros.
const GenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

// Actor says who caused an event: an agent ("agent:agt_...") or a component of OrbitPay
// ("system:<component>"). The zero Actor is invalid.
type Actor struct{ s string }

// AgentActor is the actor for an agent's own request. id must be an agent id.
func AgentActor(id kernel.ID) (Actor, error) {
	if id.IsZero() || id.Prefix() != kernel.PrefixAgent {
		return Actor{}, errors.New("paymentengine: an agent actor needs an agent id")
	}
	return Actor{"agent:" + id.String()}, nil
}

// SystemActor is the actor for a component of OrbitPay, such as "settlement-verifier". The
// component is 1 to 64 characters of letters, digits, '_', '.' and '-'.
func SystemActor(component string) (Actor, error) {
	if n := len(component); n < 1 || n > 64 || !onlyBytes(component, func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-'
	}) {
		return Actor{}, fmt.Errorf("paymentengine: invalid system component %q", clip(component))
	}
	return Actor{"system:" + component}, nil
}

// String returns "agent:<id>" or "system:<component>".
func (a Actor) String() string { return a.s }

// IsZero reports whether a is the zero Actor.
func (a Actor) IsZero() bool { return a.s == "" }

// ErrInvalidReason: a reason code is not 1 to 64 characters of a-z, 0-9, '_' and '.'.
var ErrInvalidReason = errors.New("paymentengine: invalid reason code")

// validateReason accepts an empty reason (none) or a short code. It is never free text, so
// an audit event cannot carry a secret or personal data.
func validateReason(r string) error {
	if r == "" {
		return nil
	}
	if len(r) > 64 || !onlyBytes(r, func(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '.' }) {
		return fmt.Errorf("%w: %q", ErrInvalidReason, clip(r))
	}
	return nil
}

func onlyBytes(s string, ok func(byte) bool) bool {
	for i := 0; i < len(s); i++ {
		if !ok(s[i]) {
			return false
		}
	}
	return true
}

// AuditEvent is one entry of an intent's append-only history.
type AuditEvent struct {
	IntentID kernel.ID
	// Type is EventIntentCreated or EventStateChanged.
	Type  string
	Actor Actor
	// From is empty for a creation.
	From lifecycle.State
	To   lifecycle.State
	// Reason is empty, or a short code.
	Reason string
	// OccurredAt is in UTC with microsecond precision, the precision of the database, so
	// the hash can be recomputed from a stored event.
	OccurredAt time.Time
}

// CreationEvent is the first event of a new intent. Its actor is the requesting agent.
func CreationEvent(i Intent) (AuditEvent, error) {
	actor, err := AgentActor(i.AgentID())
	if err != nil {
		return AuditEvent{}, err
	}
	return AuditEvent{IntentID: i.ID(), Type: EventIntentCreated, Actor: actor, To: i.State(), OccurredAt: i.CreatedAt()}, nil
}

// TransitionEvent is the event for the move from prev to next, caused by by. next must be
// the result of prev.Transition.
func TransitionEvent(prev, next Intent, by Actor, reason string) (AuditEvent, error) {
	if by.IsZero() {
		return AuditEvent{}, errors.New("paymentengine: an audit event needs an actor")
	}
	if err := validateReason(reason); err != nil {
		return AuditEvent{}, err
	}
	return AuditEvent{
		IntentID: next.ID(), Type: EventStateChanged, Actor: by,
		From: prev.State(), To: next.State(), Reason: reason, OccurredAt: next.UpdatedAt(),
	}, nil
}

// hashVersion is the first line of every hashed record: a change of format changes it.
const hashVersion = "orbitpay.audit.v1"

// Hash returns the hash of the event given the hash of the event before it in the same
// intent's chain (GenesisHash for the first): the lower-case hex SHA-256 of these lines
// joined by "\n", with an absent value as an empty line:
//
//	orbitpay.audit.v1, previous hash, intent id, type, actor, from, to, reason, time
//
// where the time is truncated to the microsecond and written as RFC 3339 in UTC with the
// trailing zeros of the fraction removed ("2026-12-17T12:00:00Z", "2026-12-17T12:00:00.5Z",
// "2026-12-17T12:00:00.123456Z"; Go's time.RFC3339Nano). No field
// can contain a newline (each is a closed code or an id), so the encoding is unambiguous.
// Changing an event, or removing one from the middle, changes every hash after it.
func (e AuditEvent) Hash(prev string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		hashVersion, prev, e.IntentID.String(), e.Type, e.Actor.String(),
		string(e.From), string(e.To), e.Reason, e.OccurredAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano),
	}, "\n")))
	return hex.EncodeToString(sum[:])
}
