package paymentengine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
)

func (f *fixture) newIntent(terms Terms) Intent {
	f.t.Helper()
	id, err := (&kernel.SequentialIDs{}).NewID(kernel.PrefixPaymentIntent)
	if err != nil {
		f.t.Fatal(err)
	}
	i, err := NewIntent(id, terms, f.clock.Now(), f.rules)
	if err != nil {
		f.t.Fatal(err)
	}
	return i
}

func TestIntentTransitionFollowsTheLifecycleTable(t *testing.T) {
	f := newFixture(t)
	later := f.clock.Now().Add(time.Minute)

	i := f.newIntent(f.terms())
	if !i.UpdatedAt().Equal(i.CreatedAt()) {
		t.Fatalf("a new intent was updated at %v, created at %v", i.UpdatedAt(), i.CreatedAt())
	}
	next, err := i.Transition(lifecycle.Authorized, later)
	if err != nil {
		t.Fatal(err)
	}
	if next.State() != lifecycle.Authorized || !next.UpdatedAt().Equal(later) {
		t.Fatalf("next = %v at %v", next.State(), next.UpdatedAt())
	}
	if i.State() != lifecycle.Requested || !i.UpdatedAt().Equal(i.CreatedAt()) {
		t.Fatal("Transition changed the receiver: an intent is immutable")
	}

	// Skipping, going back and leaving a terminal state are all refused, with the sentinel.
	cross := f.newIntent(f.crossTerms())
	for _, c := range []struct {
		name string
		from Intent
		to   lifecycle.State
	}{
		{"skip authorization", i, lifecycle.Submitted},
		{"jump to verified", i, lifecycle.Verified},
		{"go back", next, lifecycle.Requested},
		{"single-chain through a message", next, lifecycle.MessageDelivered},
		{"cross-chain straight to verified", cross, lifecycle.Verified},
		{"unknown state", i, lifecycle.State("BOGUS")},
	} {
		if _, err := c.from.Transition(c.to, later); !errors.Is(err, lifecycle.ErrIllegalTransition) {
			t.Errorf("%s: err = %v; want lifecycle.ErrIllegalTransition", c.name, err)
		}
	}
	failed, err := i.Transition(lifecycle.Failed, later)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := failed.Transition(lifecycle.Requested, later); !errors.Is(err, lifecycle.ErrIllegalTransition) {
		t.Errorf("leaving FAILED: err = %v", err)
	}
	if _, err := (Intent{}).Transition(lifecycle.Authorized, later); err == nil {
		t.Error("the zero intent must not transition")
	}
}

func TestIntentTimesAreMicroseconds(t *testing.T) {
	f := newFixture(t)
	odd := time.Date(2026, 12, 17, 12, 0, 0, 123456789, time.UTC)
	terms := f.terms()
	terms.ExpiresAt = odd.Add(time.Hour)
	id, _ := (&kernel.SequentialIDs{}).NewID(kernel.PrefixPaymentIntent)
	i, err := NewIntent(id, terms, odd, f.rules)
	if err != nil {
		t.Fatal(err)
	}
	if i.CreatedAt().Nanosecond() != 123456000 || i.ExpiresAt().Nanosecond() != 123456000 {
		t.Errorf("created %v, expires %v: want microsecond precision, the database's", i.CreatedAt(), i.ExpiresAt())
	}
	// The update time never goes back, even if the clock does.
	next, err := i.Transition(lifecycle.Authorized, odd.Add(-time.Hour))
	if err != nil || !next.UpdatedAt().Equal(i.CreatedAt()) {
		t.Errorf("updated at %v, err %v; want the creation time", next.UpdatedAt(), err)
	}
}

// An expiry that is later than now only by less than a microsecond would be stored equal to the
// creation time, which the database refuses and RestoreIntent calls corrupt: it is refused up
// front, and the next representable expiry is accepted and survives a restore.
func TestSubMicrosecondExpiryIsRefusedAndTheNextOneRestores(t *testing.T) {
	f := newFixture(t)
	now := time.Date(2026, 12, 17, 12, 0, 0, 500, time.UTC) // .0000005
	id, _ := (&kernel.SequentialIDs{}).NewID(kernel.PrefixPaymentIntent)

	terms := f.terms()
	terms.ExpiresAt = now.Add(300 * time.Nanosecond) // .0000008: both read .000000
	if _, err := NewIntent(id, terms, now, f.rules); !errors.Is(err, ErrInvalidExpiry) {
		t.Fatalf("err = %v; want ErrInvalidExpiry", err)
	}
	terms.ExpiresAt = now.Add(1500 * time.Nanosecond) // .000002
	i, err := NewIntent(id, terms, now, f.rules)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreIntent(StoredIntent{ID: i.ID(), Terms: Terms{AgentID: i.AgentID(), Payer: i.Payer(), Payee: i.Payee(), Amount: i.Amount(),
		Destination: i.Destination(), Protocol: i.Protocol(), ExpiresAt: i.ExpiresAt()}, State: i.State(), CreatedAt: i.CreatedAt(), UpdatedAt: i.UpdatedAt()}); err != nil {
		t.Errorf("an accepted intent must restore: %v", err)
	}
}

func TestMemStoreTransitionIsACompareAndSet(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	i := f.newIntent(f.terms())
	if err := store.CreateWithKey(context.Background(), newKey(), i.terms.Digest(), i); err != nil {
		t.Fatal(err)
	}
	system, _ := SystemActor("test")
	if _, err := store.Transition(context.Background(), i, lifecycle.Authorized, system, ""); err != nil {
		t.Fatal(err)
	}
	// i is stale now: the store holds AUTHORIZED.
	if _, err := store.Transition(context.Background(), i, lifecycle.Authorized, system, ""); !errors.Is(err, ErrStateConflict) {
		t.Errorf("a stale move: err = %v; want ErrStateConflict", err)
	}
	if _, err := store.Transition(context.Background(), i, lifecycle.Verified, system, ""); !errors.Is(err, lifecycle.ErrIllegalTransition) {
		t.Errorf("an illegal move: err = %v", err)
	}
	if _, err := store.Get(context.Background(), f.agent); !errors.Is(err, ErrIntentNotFound) {
		t.Errorf("Get of an unknown id: err = %v", err)
	}
}

func TestRestoreIntent(t *testing.T) {
	f := newFixture(t)
	orig := f.newIntent(f.crossTerms())
	moved, _ := orig.Transition(lifecycle.Authorized, f.clock.Now().Add(time.Minute))
	stored := func(i Intent) StoredIntent {
		return StoredIntent{ID: i.ID(), Terms: Terms{AgentID: i.AgentID(), Payer: i.Payer(), Payee: i.Payee(), Amount: i.Amount(),
			Destination: i.Destination(), Protocol: i.Protocol(), ExpiresAt: i.ExpiresAt()}, State: i.State(), CreatedAt: i.CreatedAt(), UpdatedAt: i.UpdatedAt()}
	}

	got, err := RestoreIntent(stored(moved))
	if err != nil {
		t.Fatal(err)
	}
	if got != moved {
		t.Errorf("restored %+v; want %+v", got, moved)
	}
	if got.Route() != lifecycle.CrossChain {
		t.Errorf("route = %v; it is derived from the assets", got.Route())
	}

	for name, mutate := range map[string]func(*StoredIntent){
		"intent id of another kind": func(s *StoredIntent) { s.ID = f.agent },
		"no agent":                  func(s *StoredIntent) { s.Terms.AgentID = kernel.ID{} },
		"zero amount":               func(s *StoredIntent) { s.Terms.Amount, _ = kernel.NewMoney(f.usdc, 0) },
		"no destination":            func(s *StoredIntent) { s.Terms.Destination = kernel.Asset{} },
		"payer on another network":  func(s *StoredIntent) { s.Terms.Payer.Network = evmTestnet },
		"unknown state":             func(s *StoredIntent) { s.State = "settled" },
		"updated before created":    func(s *StoredIntent) { s.UpdatedAt = s.CreatedAt.Add(-time.Second) },
		"expires before created":    func(s *StoredIntent) { s.Terms.ExpiresAt = s.CreatedAt },
		"x402 without a reference":  func(s *StoredIntent) { s.Terms.Protocol = ProtocolContext{Kind: ProtocolX402} },
	} {
		s := stored(moved)
		mutate(&s)
		if _, err := RestoreIntent(s); !errors.Is(err, ErrCorruptIntent) {
			t.Errorf("%s: err = %v; want ErrCorruptIntent", name, err)
		}
	}
}

func TestActorsAndReasons(t *testing.T) {
	f := newFixture(t)
	if a, err := AgentActor(f.agent); err != nil || !strings.HasPrefix(a.String(), "agent:agt_") {
		t.Errorf("AgentActor = %v, %v", a, err)
	}
	pi, _ := (&kernel.SequentialIDs{}).NewID(kernel.PrefixPaymentIntent)
	for _, id := range []kernel.ID{pi, {}} {
		if _, err := AgentActor(id); err == nil {
			t.Errorf("AgentActor(%q) must fail", id)
		}
	}
	for _, ok := range []string{"settlement-verifier", "api", "a.b_c-D9"} {
		if _, err := SystemActor(ok); err != nil {
			t.Errorf("SystemActor(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"", "has space", "new\nline", "a:b", strings.Repeat("x", 65)} {
		if _, err := SystemActor(bad); err == nil {
			t.Errorf("SystemActor(%q) must fail", bad)
		}
	}
	i := f.newIntent(f.terms())
	next, _ := i.Transition(lifecycle.Authorized, f.clock.Now())
	sys, _ := SystemActor("policy")
	for _, bad := range []string{"Free text", "has space", "x\ny", strings.Repeat("r", 65)} {
		if _, err := TransitionEvent(i, next, sys, bad); !errors.Is(err, ErrInvalidReason) {
			t.Errorf("reason %q: err = %v; want ErrInvalidReason", bad, err)
		}
	}
	if _, err := TransitionEvent(i, next, Actor{}, ""); err == nil {
		t.Error("an event needs an actor")
	}
	if _, err := TransitionEvent(i, next, sys, "policy.approved"); err != nil {
		t.Errorf("a code is a valid reason: %v", err)
	}
}

// The hash format is a contract with the verifier (E10-05): these vectors were computed
// independently (sha256 of the lines joined by "\n") and must never change silently.
func TestAuditHashVectors(t *testing.T) {
	intent, err := kernel.ParseID(kernel.PrefixPaymentIntent, "pi_"+strings.Repeat("a", 26))
	if err != nil {
		t.Fatal(err)
	}
	agent, err := kernel.ParseID(kernel.PrefixAgent, "agt_"+strings.Repeat("a", 26))
	if err != nil {
		t.Fatal(err)
	}
	verifier, _ := SystemActor("settlement-verifier")
	agentActor, _ := AgentActor(agent)

	moved := AuditEvent{IntentID: intent, Type: EventStateChanged, Actor: verifier,
		From: lifecycle.SourceChainConfirmed, To: lifecycle.Verified, Reason: "evidence.matched",
		OccurredAt: time.Date(2026, 12, 17, 13, 0, 0, 123456000, time.UTC)}
	if got, want := moved.Hash(GenesisHash), "0b6bdb7426670c331bb1035f4e6b8425e467d517c485f1e3a9bfc55be460aa99"; got != want {
		t.Errorf("state change hash = %s; want %s", got, want)
	}
	created := AuditEvent{IntentID: intent, Type: EventIntentCreated, Actor: agentActor, To: lifecycle.Requested,
		OccurredAt: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
	if got, want := created.Hash(GenesisHash), "5db8dee8f3b10868f6efe949f263ad3d4a3c62f379473f2261d3997b6e0cbcbc"; got != want {
		t.Errorf("creation hash = %s; want %s", got, want)
	}

	// The chain: another predecessor, another field, another instant: another hash.
	base := moved.Hash(GenesisHash)
	other := moved
	other.To = lifecycle.Failed
	later := moved
	later.OccurredAt = moved.OccurredAt.Add(time.Microsecond)
	for name, h := range map[string]string{"previous hash": moved.Hash(created.Hash(GenesisHash)), "state": other.Hash(GenesisHash), "time": later.Hash(GenesisHash)} {
		if h == base {
			t.Errorf("changing the %s did not change the hash", name)
		}
	}
	// The hash sees the microsecond the database keeps, not the nanoseconds a caller may hold,
	// and the time is written without trailing zeros.
	nanos := moved
	nanos.OccurredAt = moved.OccurredAt.Add(789 * time.Nanosecond)
	if nanos.Hash(GenesisHash) != base {
		t.Error("nanoseconds below the microsecond changed the hash")
	}
	if len(base) != 64 {
		t.Errorf("hash length = %d", len(base))
	}
}

func TestCreationEvent(t *testing.T) {
	f := newFixture(t)
	i := f.newIntent(f.terms())
	e, err := CreationEvent(i)
	if err != nil {
		t.Fatal(err)
	}
	if e.Type != EventIntentCreated || e.To != lifecycle.Requested || e.From != "" || !e.OccurredAt.Equal(i.CreatedAt()) ||
		!strings.HasPrefix(e.Actor.String(), "agent:") || e.IntentID != i.ID() {
		t.Errorf("event = %+v", e)
	}
}
