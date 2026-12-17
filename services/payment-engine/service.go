package paymentengine

import (
	"context"
	"errors"
	"fmt"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
)

// IntentStore persists intents. The engine declares it; a database adapter implements it.
// Implementations must be safe for concurrent use.
//
// A store writes an audit event (CreationEvent, TransitionEvent) in the same transaction as
// every change it makes: the change and its event commit together or not at all.
type IntentStore interface {
	// CreateWithKey stores a new intent, its creation event and the idempotency key of the
	// request that made it, all in one transaction. It returns ErrIntentExists if the id is
	// taken and ErrIdempotencyKeyTaken if the same agent already stored the key (nothing is
	// written then, and of several concurrent calls with one key exactly one succeeds).
	// There is no way to create an intent without a key.
	CreateWithKey(ctx context.Context, key IdempotencyKey, digest RequestDigest, intent Intent) error
	// FindByKey returns the intent the agent created with the key, as it is now, and the
	// digest it was created with, or ErrIdempotencyKeyNotFound. Keys are scoped per agent: the
	// same key of another agent is another key.
	FindByKey(ctx context.Context, agent kernel.ID, key IdempotencyKey) (KeyedIntent, error)
	// Get returns the intent with the id, or ErrIntentNotFound.
	Get(ctx context.Context, id kernel.ID) (Intent, error)
	// Transition moves prev to state to, by actor by, and returns the stored result. It is
	// the only way a stored state changes, and it is a compare-and-set: it checks the move
	// against the lifecycle table (an error matching lifecycle.ErrIllegalTransition, before
	// the store is touched), then changes the state only if the stored state is still
	// prev.State() (otherwise ErrStateConflict, nothing written). Of several concurrent
	// moves from the same state exactly one wins. reason is empty or a short code.
	Transition(ctx context.Context, prev Intent, to lifecycle.State, by Actor, reason string) (Intent, error)
}

// Service is the payment engine's use-case layer. It depends only on ports and the
// kernel, so it is deterministic under test doubles.
type Service struct {
	store IntentStore
	clock kernel.Clock
	ids   kernel.IDGenerator
	rules Rules
}

// NewService wires the use cases. Every dependency is required.
func NewService(store IntentStore, clock kernel.Clock, ids kernel.IDGenerator, rules Rules) (*Service, error) {
	switch {
	case store == nil:
		return nil, errors.New("paymentengine: nil IntentStore")
	case clock == nil:
		return nil, errors.New("paymentengine: nil Clock")
	case ids == nil:
		return nil, errors.New("paymentengine: nil IDGenerator")
	case rules.Catalog == nil:
		return nil, errors.New("paymentengine: nil Catalog")
	case rules.MaxExpiry <= 0:
		return nil, errors.New("paymentengine: MaxExpiry must be positive")
	}
	return &Service{store: store, clock: clock, ids: ids, rules: rules}, nil
}

// CreateIntent creates the intent for the terms under the idempotency key, or returns the one
// the same agent already created with that key. replayed says which: false for a new intent,
// true for the original.
//
//   - The same agent, key and terms (by Terms.Digest) always give the same intent, however
//     many times and however concurrently they are sent: of 50 parallel calls one creates it
//     and the rest get it back. A replay returns the intent as it is now (its state may have
//     moved on), and is recognised even after the expiry has passed or the catalog changed:
//     the key is looked up before the terms are validated.
//   - The same agent and key with different terms returns ErrIdempotencyConflict.
//   - Another agent's key is a different key.
//   - Invalid terms return a *ValidationError before an id is generated or anything is
//     stored, and do not use up the key.
//
// Failures of the store or the id source are returned wrapped, never as a ValidationError,
// so a caller can tell a bad request from a broken dependency.
func (s *Service) CreateIntent(ctx context.Context, key IdempotencyKey, t Terms) (intent Intent, replayed bool, err error) {
	if err := ctx.Err(); err != nil {
		return Intent{}, false, err
	}
	if key.IsZero() {
		return Intent{}, false, fmt.Errorf("%w: missing", ErrInvalidIdempotencyKey)
	}

	// The digest reads every caller-supplied string, so it is computed only for terms whose
	// strings are within the bounds validation enforces: an oversized field is refused by
	// validation below, as cheaply as it always was, before anything hashes it. Without a
	// usable agent there is no key to look up either: validation reports that too.
	var digest RequestDigest
	if t.withinBounds() {
		digest = t.Digest()
		if t.hasAgent() {
			if found, ok, err := s.replay(ctx, key, digest, t.AgentID); err != nil || ok {
				return found, ok, err
			}
		}
	}

	now := s.clock.Now()
	t, err = t.normalize(now, s.rules)
	if err != nil {
		return Intent{}, false, err
	}
	if digest == "" {
		// Unreachable while normalize refuses everything withinBounds refuses; kept so a
		// future gap between the two cannot store an intent without its digest.
		return Intent{}, false, errors.New("paymentengine: terms passed validation but exceed the digest bounds")
	}
	id, err := s.ids.NewID(kernel.PrefixPaymentIntent)
	if err != nil {
		return Intent{}, false, fmt.Errorf("paymentengine: generating intent id: %w", err)
	}
	created, err := newValidated(id, t, now)
	if err != nil {
		return Intent{}, false, err
	}
	err = s.store.CreateWithKey(ctx, key, digest, created)
	switch {
	case err == nil:
		return created, false, nil
	case errors.Is(err, ErrIdempotencyKeyTaken):
		// Another call with this key won the race between our lookup and our insert: its
		// intent is the answer, if it was made from the same terms.
		found, ok, lerr := s.replay(ctx, key, digest, t.AgentID)
		if lerr != nil {
			return Intent{}, false, lerr
		}
		if !ok {
			return Intent{}, false, fmt.Errorf("paymentengine: key reported taken but not found: %w", err)
		}
		return found, true, nil
	default:
		return Intent{}, false, fmt.Errorf("paymentengine: storing intent %s: %w", id, err)
	}
}

// replay looks the key up. ok is true when the agent already used it with the same digest (the
// original intent is returned); a different digest is ErrIdempotencyConflict; an unused key is
// ok false with no error.
func (s *Service) replay(ctx context.Context, key IdempotencyKey, digest RequestDigest, agent kernel.ID) (Intent, bool, error) {
	found, err := s.store.FindByKey(ctx, agent, key)
	switch {
	case errors.Is(err, ErrIdempotencyKeyNotFound):
		return Intent{}, false, nil
	case err != nil:
		return Intent{}, false, fmt.Errorf("paymentengine: looking up idempotency key: %w", err)
	case found.Digest != digest:
		return Intent{}, false, ErrIdempotencyConflict
	}
	return found.Intent, true, nil
}

// GetIntent returns the intent with the id if it belongs to the agent. An intent of another
// agent is reported exactly as one that does not exist (ErrIntentNotFound): a caller cannot
// learn which ids are in use, and an agent can never read another agent's payment.
//
// A store failure is returned wrapped and is never ErrIntentNotFound.
func (s *Service) GetIntent(ctx context.Context, agent, id kernel.ID) (Intent, error) {
	if err := ctx.Err(); err != nil {
		return Intent{}, err
	}
	if agent.IsZero() || agent.Prefix() != kernel.PrefixAgent || id.IsZero() || id.Prefix() != kernel.PrefixPaymentIntent {
		return Intent{}, ErrIntentNotFound
	}
	found, err := s.store.Get(ctx, id)
	switch {
	case errors.Is(err, ErrIntentNotFound):
		return Intent{}, ErrIntentNotFound
	case err != nil:
		return Intent{}, fmt.Errorf("paymentengine: reading intent %s: %w", id, err)
	case found.AgentID() != agent:
		return Intent{}, ErrIntentNotFound
	}
	return found, nil
}
