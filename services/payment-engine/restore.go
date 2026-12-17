package paymentengine

import (
	"errors"
	"fmt"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
)

// StoredIntent is an intent as a store holds it. A store builds one from a row and calls
// RestoreIntent; nothing else should, because it skips the creation rules (the catalog may
// have changed since the intent was accepted, and that must not make it unreadable).
type StoredIntent struct {
	ID    kernel.ID
	Terms Terms
	// State is the stored lifecycle state.
	State     lifecycle.State
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ErrCorruptIntent: a stored intent is not a possible intent. It means the store holds a row
// this version of the code could never have written.
var ErrCorruptIntent = errors.New("paymentengine: stored intent is corrupt")

// RestoreIntent rebuilds an intent from what a store holds. It checks the shape (ids, a
// positive amount, a known state, times in order) but not the catalog or the expiry. The
// route is derived from the terms, as when the intent was created.
func RestoreIntent(s StoredIntent) (Intent, error) {
	bad := func(format string, args ...any) (Intent, error) {
		return Intent{}, fmt.Errorf("%w: %s", ErrCorruptIntent, fmt.Sprintf(format, args...))
	}
	t := s.Terms
	switch {
	case s.ID.IsZero() || s.ID.Prefix() != kernel.PrefixPaymentIntent:
		return bad("id %q is not a payment intent id", s.ID)
	case t.AgentID.IsZero() || t.AgentID.Prefix() != kernel.PrefixAgent:
		return bad("agent id %q is not an agent id", t.AgentID)
	case !t.Amount.IsValid() || t.Amount.Amount() <= 0:
		return bad("the amount is missing or not positive")
	case t.Destination.IsZero():
		return bad("the destination asset is missing")
	case t.Payer.Address == "" || t.Payee.Address == "":
		return bad("a payer or payee address is missing")
	case t.Payer.Network != t.Amount.Asset().Network() || t.Payee.Network != t.Destination.Network():
		return bad("an account is not on the network of its asset")
	case t.Protocol.validate() != nil:
		return bad("the protocol context is invalid")
	case s.CreatedAt.IsZero() || s.UpdatedAt.Before(s.CreatedAt) || !t.ExpiresAt.After(s.CreatedAt):
		return bad("the times are not in order")
	}
	if _, err := lifecycle.ParseState(string(s.State)); err != nil {
		return bad("state %q is unknown", string(s.State))
	}
	route := lifecycle.SingleChain
	if t.Amount.Asset().Network() != t.Destination.Network() {
		route = lifecycle.CrossChain
	}
	t.ExpiresAt = t.ExpiresAt.UTC()
	return Intent{id: s.ID, terms: t, route: route, state: s.State, createdAt: s.CreatedAt.UTC(), updatedAt: s.UpdatedAt.UTC()}, nil
}
