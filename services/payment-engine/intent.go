package paymentengine

import (
	"errors"
	"fmt"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
)

// ProtocolKind says what asked for the payment.
type ProtocolKind string

const (
	// ProtocolDirect is a payment requested directly through the OrbitPay API.
	ProtocolDirect ProtocolKind = "direct"
	// ProtocolX402 is a payment that answers an x402 payment requirement.
	ProtocolX402 ProtocolKind = "x402"
)

// timePrecision is the precision of every instant of an intent: the microsecond of the
// database, so what was stored reads back equal.
const timePrecision = time.Microsecond

const (
	// maxProtocolReference bounds the opaque protocol reference.
	maxProtocolReference = 256
	// maxAccountField bounds an account's network and address, before any catalog sees them.
	maxAccountField = 256
)

// ProtocolContext links an intent to the protocol exchange it answers. Reference is an
// opaque pointer chosen by the protocol adapter, for example a digest of the payment
// requirement; the engine does not interpret it. An MPP kind does not exist: that
// integration has not passed its feasibility gate (docs/integrations/mpp.md).
type ProtocolContext struct {
	Kind      ProtocolKind
	Reference string
}

// AccountRef is a payer or payee: an address on a network. OrbitPay stores addresses only,
// never keys.
type AccountRef struct {
	Network kernel.Network
	Address string
}

// Terms are the core terms of a payment, as requested. They become the immutable terms
// of an Intent once validated.
type Terms struct {
	// AgentID is the calling agent, an id with the agent prefix.
	AgentID kernel.ID
	// Payer pays from the network of Amount's asset.
	Payer AccountRef
	// Payee receives on the network of Destination.
	Payee AccountRef
	// Amount is what the payer sends, in the source asset's smallest unit. It must be positive.
	Amount kernel.Money
	// Destination is the asset the payee receives. It equals Amount's asset for a
	// single-chain payment and is an asset on another network for a cross-chain one.
	// The destination amount of a cross-chain payment is decided later, by the route.
	Destination kernel.Asset
	// Protocol says what requested the payment.
	Protocol ProtocolContext
	// ExpiresAt is when the intent stops being payable. It is required.
	ExpiresAt time.Time
}

// Rules are the deployment's constraints on new intents.
type Rules struct {
	// Catalog says which assets, routes and address formats are accepted.
	Catalog Catalog
	// MaxExpiry is the furthest an expiry may lie in the future. It must be positive.
	MaxExpiry time.Duration
}

// Intent is the PaymentIntent aggregate root. Its terms are immutable: there are no
// setters, and every accessor returns a copy. Only an Intent obtained from NewIntent (or
// the Service) is valid; the zero Intent reports IsZero.
type Intent struct {
	id        kernel.ID
	terms     Terms
	route     lifecycle.Route
	state     lifecycle.State
	createdAt time.Time
	updatedAt time.Time
}

// Validate checks the terms against the rules at time now and returns a
// *ValidationError listing every problem, or nil. It never panics, whatever the input.
func (t Terms) Validate(now time.Time, r Rules) error {
	_, err := t.normalize(now, r)
	return err
}

// normalize validates the terms and returns them with the payer and payee addresses in
// their canonical form. The intent stores only the canonical form.
func (t Terms) normalize(now time.Time, r Rules) (Terms, error) {
	if r.Catalog == nil || r.MaxExpiry <= 0 {
		return Terms{}, errors.New("paymentengine: rules need a catalog and a positive MaxExpiry")
	}
	var v []Violation
	add := func(field string, err error) { v = append(v, Violation{Field: field, Err: err}) }

	if t.AgentID.IsZero() || t.AgentID.Prefix() != kernel.PrefixAgent {
		add("agent_id", fmt.Errorf("%w: must be an agent id", ErrInvalidAgent))
	}

	src := t.Amount.Asset()
	switch {
	case !t.Amount.IsValid():
		add("amount", fmt.Errorf("%w: missing", ErrInvalidAmount))
	case t.Amount.IsZero():
		add("amount", fmt.Errorf("%w: must be positive", ErrInvalidAmount))
	}

	srcKnown := t.Amount.IsValid() && r.Catalog.SupportsAsset(src)
	if t.Amount.IsValid() && !srcKnown {
		add("amount.asset", fmt.Errorf("%w: %s", ErrUnsupportedAsset, assetLabel(src)))
	}
	dstKnown := !t.Destination.IsZero() && r.Catalog.SupportsAsset(t.Destination)
	if !dstKnown {
		add("destination", fmt.Errorf("%w: %s", ErrUnsupportedAsset, assetLabel(t.Destination)))
	}
	if srcKnown && dstKnown {
		switch {
		case src.Network() == t.Destination.Network() && src != t.Destination:
			add("destination", fmt.Errorf("%w: converting between assets on one network is not supported", ErrUnsupportedRoute))
		case !r.Catalog.SupportsRoute(src, t.Destination):
			add("destination", fmt.Errorf("%w: %s to %s is not enabled", ErrUnsupportedRoute, assetLabel(src), assetLabel(t.Destination)))
		}
	}

	payer, payerOK := validateAccount("payer", t.Payer, src.Network(), t.Amount.IsValid(), r.Catalog, add)
	payee, payeeOK := validateAccount("payee", t.Payee, t.Destination.Network(), !t.Destination.IsZero(), r.Catalog, add)
	// Compared in canonical form, so two spellings of one account are the same account.
	if payerOK && payeeOK && payer == payee {
		add("payee.address", ErrSamePayerAndPayee)
	}

	switch {
	case t.ExpiresAt.IsZero():
		add("expires_at", fmt.Errorf("%w: required", ErrInvalidExpiry))
	// Compared at the precision the intent is stored with: an expiry that is later than now
	// only by less than a microsecond would read back as equal to the creation time.
	case !t.ExpiresAt.Truncate(timePrecision).After(now.Truncate(timePrecision)):
		add("expires_at", fmt.Errorf("%w: must be in the future", ErrInvalidExpiry))
	case t.ExpiresAt.After(now.Add(r.MaxExpiry)):
		add("expires_at", fmt.Errorf("%w: more than %s ahead", ErrInvalidExpiry, r.MaxExpiry))
	}

	if err := t.Protocol.validate(); err != nil {
		add("protocol", err)
	}

	if len(v) > 0 {
		return Terms{}, &ValidationError{Violations: v}
	}
	t.Payer, t.Payee = payer, payee
	return t, nil
}

// validateAccount checks one account and returns it with the address in canonical form.
// ok is false if the account is invalid; every problem is reported on field+".network" or
// field+".address".
func validateAccount(field string, a AccountRef, want kernel.Network, haveAsset bool, c Catalog, add func(string, error)) (canonical AccountRef, ok bool) {
	if a.Network == "" {
		add(field+".network", fmt.Errorf("%w: network is missing", ErrInvalidAddress))
	}
	if a.Address == "" {
		add(field+".address", fmt.Errorf("%w: address is missing", ErrInvalidAddress))
	}
	if a.Network == "" || a.Address == "" {
		return a, false
	}
	// Bound untrusted text before any catalog or error message sees it.
	if len(a.Network) > maxAccountField {
		add(field+".network", fmt.Errorf("%w: longer than %d bytes", ErrInvalidAddress, maxAccountField))
		return a, false
	}
	if len(a.Address) > maxAccountField {
		add(field+".address", fmt.Errorf("%w: longer than %d bytes", ErrInvalidAddress, maxAccountField))
		return a, false
	}
	if haveAsset && a.Network != want {
		add(field+".network", fmt.Errorf("%w: %q, but the asset is on %q", ErrNetworkMismatch, a.Network, want))
		return a, false
	}
	addr, err := c.CanonicalAddress(a.Network, a.Address)
	if err != nil {
		add(field+".address", fmt.Errorf("%w: %w", ErrInvalidAddress, err))
		return a, false
	}
	return AccountRef{Network: a.Network, Address: addr}, true
}

func (p ProtocolContext) validate() error {
	switch p.Kind {
	case ProtocolDirect:
		if p.Reference != "" {
			return fmt.Errorf("%w: a direct payment has no reference", ErrInvalidProtocolContext)
		}
	case ProtocolX402:
		if p.Reference == "" {
			return fmt.Errorf("%w: an x402 payment needs the reference of the requirement it answers", ErrInvalidProtocolContext)
		}
		if len(p.Reference) > maxProtocolReference {
			return fmt.Errorf("%w: reference longer than %d bytes", ErrInvalidProtocolContext, maxProtocolReference)
		}
		for i := 0; i < len(p.Reference); i++ {
			if c := p.Reference[i]; c <= 0x20 || c >= 0x7f {
				return fmt.Errorf("%w: reference must be printable ASCII without spaces", ErrInvalidProtocolContext)
			}
		}
	default:
		return fmt.Errorf("%w: unknown kind %q", ErrInvalidProtocolContext, clip(string(p.Kind)))
	}
	return nil
}

// assetLabel names an asset for a message. Decimals are part of an asset's identity, so
// they are shown: USDC with 6 decimals is not the enabled USDC with 7.
func assetLabel(a kernel.Asset) string {
	if a.IsZero() {
		return "missing"
	}
	return fmt.Sprintf("%s (%d decimals)", a, a.Decimals())
}

// NewIntent validates terms and returns a new intent in the REQUESTED state. id must be
// a payment intent id; now is the creation time.
func NewIntent(id kernel.ID, t Terms, now time.Time, r Rules) (Intent, error) {
	t, err := t.normalize(now, r)
	if err != nil {
		return Intent{}, err
	}
	return newValidated(id, t, now)
}

// newValidated builds the intent from terms that already passed normalize.
func newValidated(id kernel.ID, t Terms, now time.Time) (Intent, error) {
	if id.IsZero() || id.Prefix() != kernel.PrefixPaymentIntent {
		return Intent{}, fmt.Errorf("paymentengine: id %q is not a payment intent id", id)
	}
	route := lifecycle.SingleChain
	if t.Amount.Asset().Network() != t.Destination.Network() {
		route = lifecycle.CrossChain
	}
	t.ExpiresAt = t.ExpiresAt.UTC().Truncate(timePrecision)
	created := now.UTC().Truncate(timePrecision)
	return Intent{id: id, terms: t, route: route, state: lifecycle.Requested, createdAt: created, updatedAt: created}, nil
}

// IsZero reports whether i is the zero Intent, which is not a valid intent.
func (i Intent) IsZero() bool { return i.id.IsZero() }

// ID returns the intent id.
func (i Intent) ID() kernel.ID { return i.id }

// AgentID returns the agent that requested the payment.
func (i Intent) AgentID() kernel.ID { return i.terms.AgentID }

// Payer returns the paying account.
func (i Intent) Payer() AccountRef { return i.terms.Payer }

// Payee returns the receiving account.
func (i Intent) Payee() AccountRef { return i.terms.Payee }

// Amount returns the amount sent, in the source asset.
func (i Intent) Amount() kernel.Money { return i.terms.Amount }

// Destination returns the asset the payee receives.
func (i Intent) Destination() kernel.Asset { return i.terms.Destination }

// Protocol returns what requested the payment.
func (i Intent) Protocol() ProtocolContext { return i.terms.Protocol }

// Route says whether the payment crosses networks. It is derived from the terms.
func (i Intent) Route() lifecycle.Route { return i.route }

// State returns the lifecycle state. A new intent is REQUESTED.
func (i Intent) State() lifecycle.State { return i.state }

// UpdatedAt returns the time of the last state change in UTC; the creation time for a new intent.
func (i Intent) UpdatedAt() time.Time { return i.updatedAt }

// CreatedAt returns the creation time in UTC.
func (i Intent) CreatedAt() time.Time { return i.createdAt }

// ExpiresAt returns the expiry in UTC.
func (i Intent) ExpiresAt() time.Time { return i.terms.ExpiresAt }

// Transition returns the intent moved to state to at time now, or an error that matches
// lifecycle.ErrIllegalTransition if the lifecycle table of its route does not allow the move.
// It does not change i, and it touches no store: persisting the move is the store's
// compare-and-set (IntentStore.Transition). The update time never goes back, even if now does.
func (i Intent) Transition(to lifecycle.State, now time.Time) (Intent, error) {
	if i.IsZero() {
		return Intent{}, errors.New("paymentengine: transition of the zero intent")
	}
	if _, err := lifecycle.Transition(i.route, i.state, to); err != nil {
		return Intent{}, err
	}
	at := now.UTC().Truncate(timePrecision)
	if at.Before(i.updatedAt) {
		at = i.updatedAt
	}
	next := i
	next.state = to
	next.updatedAt = at
	return next, nil
}

// IsExpiredAt reports whether the intent can no longer be paid at time now.
func (i Intent) IsExpiredAt(now time.Time) bool { return !now.Before(i.terms.ExpiresAt) }
