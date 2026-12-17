package paymentengine

import (
	"context"
	"errors"
	"fmt"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

// IntentStore persists intents. The engine declares it; a database adapter implements it.
// Implementations must be safe for concurrent use.
type IntentStore interface {
	// Create stores a new intent. It returns ErrIntentExists if the id is taken.
	Create(ctx context.Context, intent Intent) error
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

// CreateIntent validates the terms and stores a new intent in the REQUESTED state.
//
// Invalid terms return a *ValidationError before any id is generated or anything is
// stored. Failures of the store or the id source are returned wrapped, never as a
// ValidationError, so a caller can tell a bad request from a broken dependency.
func (s *Service) CreateIntent(ctx context.Context, t Terms) (Intent, error) {
	if err := ctx.Err(); err != nil {
		return Intent{}, err
	}
	now := s.clock.Now()
	t, err := t.normalize(now, s.rules)
	if err != nil {
		return Intent{}, err
	}
	id, err := s.ids.NewID(kernel.PrefixPaymentIntent)
	if err != nil {
		return Intent{}, fmt.Errorf("paymentengine: generating intent id: %w", err)
	}
	intent, err := newValidated(id, t, now)
	if err != nil {
		return Intent{}, err
	}
	if err := s.store.Create(ctx, intent); err != nil {
		return Intent{}, fmt.Errorf("paymentengine: storing intent %s: %w", id, err)
	}
	return intent, nil
}
