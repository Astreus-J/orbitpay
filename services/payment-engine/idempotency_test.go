package paymentengine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
)

func TestParseIdempotencyKey(t *testing.T) {
	for _, ok := range []string{"a", "k-1", "550e8400-e29b-41d4-a716-446655440000", `!"#$%&'()*+,-./:;<=>?@[\]^_{|}~`, strings.Repeat("x", 255)} {
		if k, err := ParseIdempotencyKey(ok); err != nil || k.String() != ok {
			t.Errorf("ParseIdempotencyKey(%q) = %v, %v", ok, k, err)
		}
	}
	for _, bad := range []string{"", " ", "has space", "tab\t", "new\nline", "café", "\x00", strings.Repeat("x", 256)} {
		if _, err := ParseIdempotencyKey(bad); !errors.Is(err, ErrInvalidIdempotencyKey) {
			t.Errorf("ParseIdempotencyKey(%q): err = %v; want ErrInvalidIdempotencyKey", bad, err)
		}
	}
	if !(IdempotencyKey{}).IsZero() {
		t.Error("the zero key must report IsZero")
	}
}

// The digest is a contract (stored keys are compared against it for as long as keys live):
// this vector was computed independently of the Go code and must never change silently.
func TestDigestVector(t *testing.T) {
	f := newFixture(t)
	agent, err := kernel.ParseID(kernel.PrefixAgent, "agt_"+strings.Repeat("a", 26))
	if err != nil {
		t.Fatal(err)
	}
	terms := f.terms()
	terms.AgentID = agent
	terms.Amount = f.money(f.usdc, "10") // 10.0000000 = 100000000
	terms.ExpiresAt = time.Date(2026, 12, 17, 13, 0, 0, 123456789, time.UTC)
	const want = "221bb7a542b5bba380b6865692ed41307fc32014e6a2169607c9b9c742939dfa"
	if got := terms.Digest(); got != RequestDigest(want) {
		t.Errorf("digest = %s; want %s", got, want)
	}
}

// Values that need quoting: a quote, a backslash, a newline, a printable multi-byte character
// and a byte that is not UTF-8. The expected hash was computed outside the Go code, with the
// quoting rules of strconv.Quote written out by hand (a printable rune stays as it is).
func TestDigestVectorWithValuesThatNeedQuoting(t *testing.T) {
	f := newFixture(t)
	agent := mustParseID(t, kernel.PrefixAgent, "agt_"+strings.Repeat("a", 26))
	terms := f.terms()
	terms.AgentID = agent
	terms.Amount = f.money(f.usdc, "10")
	terms.Payee.Address = "x\"y\\z\n\u00e9\xff"
	terms.ExpiresAt = time.Date(2026, 12, 17, 13, 0, 0, 123456789, time.UTC)
	const want = "73a6651bf2670e2a1844cfbba171eaad705edf698eaac2469c9e05216975886e"
	if got := terms.Digest(); got != RequestDigest(want) {
		t.Errorf("digest = %s; want %s", got, want)
	}
}

func TestRequestDigestShape(t *testing.T) {
	f := newFixture(t)
	if d := f.terms().Digest(); !d.IsValid() {
		t.Errorf("a computed digest must be valid: %q", d)
	}
	for _, bad := range []RequestDigest{"", "abc", RequestDigest(strings.Repeat("A", 64)), RequestDigest(strings.Repeat("g", 64)),
		RequestDigest(strings.Repeat("a", 63)), RequestDigest(strings.Repeat("a", 65)), RequestDigest(strings.Repeat("a", 63) + "\n")} {
		if bad.IsValid() {
			t.Errorf("%q must not be a valid digest", bad)
		}
	}
}

// Every field of the terms is part of the digest, and so is the time zone only through the
// instant: the same instant in another zone is the same request.
func TestDigestCoversEveryField(t *testing.T) {
	f := newFixture(t)
	base := f.crossTerms()
	base.Protocol = ProtocolContext{Kind: ProtocolX402, Reference: "req-1"}
	want := base.Digest()
	if len(want) != 64 {
		t.Fatalf("digest length %d", len(want))
	}
	otherAgent2 := mustParseID(t, kernel.PrefixAgent, "agt_"+strings.Repeat("b", 25)+"a")
	for name, mutate := range map[string]func(*Terms){
		"agent":                 func(t *Terms) { t.AgentID = otherAgent2 },
		"payer network":         func(t *Terms) { t.Payer.Network = evmTestnet },
		"payer address":         func(t *Terms) { t.Payer.Address = bob },
		"payee network":         func(t *Terms) { t.Payee.Network = kernel.StellarTestnet },
		"payee address":         func(t *Terms) { t.Payee.Address = "0x00000000" },
		"amount value":          func(t *Terms) { t.Amount = f.money(f.usdc, "10.0000001") },
		"amount asset":          func(t *Terms) { t.Amount = f.money(f.eurc, "10") },
		"destination asset":     func(t *Terms) { t.Destination = f.eurc },
		"destination decimals":  func(t *Terms) { d, _ := kernel.NewAsset(evmTestnet, "USDC", 7); t.Destination = d },
		"protocol kind":         func(t *Terms) { t.Protocol.Kind = ProtocolDirect },
		"protocol reference":    func(t *Terms) { t.Protocol.Reference = "req-2" },
		"expiry by a microsec.": func(t *Terms) { t.ExpiresAt = t.ExpiresAt.Add(time.Microsecond) },
	} {
		m := base
		mutate(&m)
		if m.Digest() == want {
			t.Errorf("changing the %s did not change the digest", name)
		}
	}
	same := base
	same.ExpiresAt = base.ExpiresAt.In(time.FixedZone("UTC+3", 3*3600)).Add(500 * time.Nanosecond) // same instant, finer than stored
	if same.Digest() != want {
		t.Error("the same instant in another zone, with nanoseconds below the stored precision, must be the same request")
	}
	// Quoting keeps field boundaries: moving a character across two fields is not the same request.
	a, b := base, base
	a.Payer.Address, a.Payee.Address = "ab", "c"
	b.Payer.Address, b.Payee.Address = "a", "bc"
	if a.Digest() == b.Digest() {
		t.Error("two different splits of the same characters gave the same digest")
	}
}

// mustParseID parses an id the test wrote by hand. The last character of a 26-character body
// must have its two low bits clear, or the id has a second spelling and is refused.
func mustParseID(t *testing.T, p kernel.Prefix, s string) kernel.ID {
	t.Helper()
	id, err := kernel.ParseID(p, s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func idemService(t *testing.T, f *fixture, store IntentStore) *Service {
	t.Helper()
	return newService(t, f, store, &kernel.SequentialIDs{})
}

func TestReplayReturnsTheOriginalIntent(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	s := idemService(t, f, store)
	key := newKey()
	ctx := context.Background()

	first, replayed, err := s.CreateIntent(ctx, key, f.terms())
	if err != nil || replayed {
		t.Fatalf("first call: replayed %v, err %v", replayed, err)
	}
	for n := 0; n < 3; n++ {
		again, replayed, err := s.CreateIntent(ctx, key, f.terms())
		if err != nil || !replayed || again.ID() != first.ID() {
			t.Fatalf("replay %d: id %v replayed %v err %v; want the original %v", n, again.ID(), replayed, err, first.ID())
		}
	}
	if len(store.intents) != 1 {
		t.Errorf("%d intents stored; want 1", len(store.intents))
	}
}

// A replay is answered from the key, before validation: it still works when the terms have
// expired since, and it shows the intent as it is now.
func TestReplayAfterTheExpiryAndAfterTheIntentMovedOn(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	s := idemService(t, f, store)
	key := newKey()
	ctx := context.Background()
	terms := f.terms() // the body the client sends again, with its absolute expiry
	first, _, err := s.CreateIntent(ctx, key, terms)
	if err != nil {
		t.Fatal(err)
	}
	system, _ := SystemActor("test")
	if _, err := store.Transition(ctx, first, lifecycle.Authorized, system, ""); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(2 * time.Hour) // the terms are expired now: a new intent would be refused

	again, replayed, err := s.CreateIntent(ctx, key, terms)
	if err != nil || !replayed || again.ID() != first.ID() {
		t.Fatalf("replay: id %v replayed %v err %v", again.ID(), replayed, err)
	}
	if again.State() != lifecycle.Authorized {
		t.Errorf("state = %s; the replay shows the intent as it is now, AUTHORIZED", again.State())
	}
	if _, _, err := s.CreateIntent(ctx, newKey(), terms); !errors.Is(err, ErrInvalidExpiry) {
		t.Errorf("a new key with the expired terms: err = %v; want ErrInvalidExpiry", err)
	}
}

func TestSameKeyWithDifferentTermsConflicts(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	s := idemService(t, f, store)
	key := newKey()
	ctx := context.Background()
	first, _, err := s.CreateIntent(ctx, key, f.terms())
	if err != nil {
		t.Fatal(err)
	}
	other := f.terms()
	other.Amount = f.money(f.usdc, "11")
	got, replayed, err := s.CreateIntent(ctx, key, other)
	if !errors.Is(err, ErrIdempotencyConflict) || replayed || !got.IsZero() {
		t.Fatalf("got %v replayed %v err %v; want ErrIdempotencyConflict and no intent", got.ID(), replayed, err)
	}
	if strings.Contains(err.Error(), alice) || strings.Contains(err.Error(), "11") || strings.Contains(err.Error(), first.ID().String()) {
		t.Errorf("the conflict message repeats data of a request: %v", err)
	}
	var ve *ValidationError
	if errors.As(err, &ve) {
		t.Error("a conflict is not a validation error")
	}
	if len(store.intents) != 1 {
		t.Errorf("%d intents stored; want 1", len(store.intents))
	}
	// A conflict wins over validation: different and invalid terms are still a conflict.
	invalid := f.terms()
	invalid.Amount = f.money(f.usdc, "0")
	if _, _, err := s.CreateIntent(ctx, key, invalid); !errors.Is(err, ErrIdempotencyConflict) {
		t.Errorf("different and invalid terms under a used key: err = %v; want ErrIdempotencyConflict", err)
	}
}

func TestKeysAreScopedPerAgent(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	s := idemService(t, f, store)
	key := newKey()
	ctx := context.Background()
	a, _, err := s.CreateIntent(ctx, key, f.terms())
	if err != nil {
		t.Fatal(err)
	}
	otherAgent := mustParseID(t, kernel.PrefixAgent, "agt_"+strings.Repeat("b", 25)+"a")
	terms := f.terms()
	terms.AgentID = otherAgent
	b, replayed, err := s.CreateIntent(ctx, key, terms)
	if err != nil || replayed || b.ID() == a.ID() || b.AgentID() != otherAgent {
		t.Fatalf("other agent, same key: id %v replayed %v err %v; want its own intent", b.ID(), replayed, err)
	}
	// And the same terms under another key are another intent: the key, not the body, is the identity.
	c, replayed, err := s.CreateIntent(ctx, newKey(), f.terms())
	if err != nil || replayed || c.ID() == a.ID() {
		t.Fatalf("same terms, other key: id %v replayed %v err %v", c.ID(), replayed, err)
	}
	if len(store.intents) != 3 {
		t.Errorf("%d intents; want 3", len(store.intents))
	}
}

func TestInvalidTermsDoNotUseUpTheKey(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	s := idemService(t, f, store)
	key := newKey()
	bad := f.terms()
	bad.Amount = f.money(f.usdc, "0")
	var ve *ValidationError
	if _, _, err := s.CreateIntent(context.Background(), key, bad); !errors.As(err, &ve) {
		t.Fatalf("err = %v; want a *ValidationError", err)
	}
	if store.calls != 0 || len(store.keys) != 0 {
		t.Errorf("the store was written for invalid terms: calls %d, keys %d", store.calls, len(store.keys))
	}
	if _, replayed, err := s.CreateIntent(context.Background(), key, f.terms()); err != nil || replayed {
		t.Errorf("the corrected request under the same key: replayed %v err %v", replayed, err)
	}
}

func TestMissingKeyAndMissingAgent(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	s := idemService(t, f, store)
	if _, _, err := s.CreateIntent(context.Background(), IdempotencyKey{}, f.terms()); !errors.Is(err, ErrInvalidIdempotencyKey) {
		t.Errorf("zero key: err = %v; want ErrInvalidIdempotencyKey", err)
	}
	noAgent := f.terms()
	noAgent.AgentID = kernel.ID{}
	var ve *ValidationError
	if _, _, err := s.CreateIntent(context.Background(), newKey(), noAgent); !errors.As(err, &ve) || !errors.Is(err, ErrInvalidAgent) {
		t.Errorf("no agent: err = %v; want a validation error with ErrInvalidAgent", err)
	}
	if store.calls != 0 {
		t.Error("the store was called")
	}
}

// racingStore lets another creation with the same key win between the service's lookup and its
// insert, which is what two parallel requests look like to the loser.
type racingStore struct {
	*memStore
	once    sync.Once
	rival   Intent
	rivalD  RequestDigest
	rivalK  IdempotencyKey
	vanish  bool // the key is reported taken but cannot be found afterwards
	rivalOK bool
}

func (r *racingStore) CreateWithKey(ctx context.Context, key IdempotencyKey, digest RequestDigest, i Intent) error {
	r.once.Do(func() {
		if !r.vanish {
			r.rivalOK = r.memStore.CreateWithKey(ctx, r.rivalK, r.rivalD, r.rival) == nil
		}
	})
	if r.vanish {
		return ErrIdempotencyKeyTaken
	}
	return r.memStore.CreateWithKey(ctx, key, digest, i)
}

func TestLosingTheRaceReturnsTheWinner(t *testing.T) {
	f := newFixture(t)
	key := newKey()
	winner, err := NewIntent(mustParseID(t, kernel.PrefixPaymentIntent, "pi_"+strings.Repeat("c", 25)+"a"), f.terms(), f.clock.Now(), f.rules)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(winnerTerms Terms) *racingStore {
		return &racingStore{memStore: newMemStore(), rival: winner, rivalD: winnerTerms.Digest(), rivalK: key}
	}

	// The winner made the same request: the loser gets its intent, as a replay.
	r := mk(f.terms())
	got, replayed, err := idemService(t, f, r).CreateIntent(context.Background(), key, f.terms())
	if err != nil || !replayed || got.ID() != winner.ID() || !r.rivalOK {
		t.Fatalf("got %v replayed %v err %v; want the winner %v", got.ID(), replayed, err, winner.ID())
	}
	if len(r.intents) != 1 {
		t.Errorf("%d intents; want 1", len(r.intents))
	}

	// The winner made a different request under the same key: the loser conflicts.
	different := f.terms()
	different.Amount = f.money(f.usdc, "99")
	r = mk(different)
	if _, _, err := idemService(t, f, r).CreateIntent(context.Background(), key, f.terms()); !errors.Is(err, ErrIdempotencyConflict) {
		t.Errorf("err = %v; want ErrIdempotencyConflict", err)
	}

	// A store that says "taken" for a key it then cannot find is broken: that is an error, not a replay.
	r = mk(f.terms())
	r.vanish = true
	if got, replayed, err := idemService(t, f, r).CreateIntent(context.Background(), key, f.terms()); err == nil || replayed || !got.IsZero() {
		t.Errorf("a vanished key: got %v replayed %v err %v; want an error", got.ID(), replayed, err)
	}
}

func TestParallelCreatesWithOneKeyMakeOneIntent(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	s := idemService(t, f, store)
	key := newKey()
	const callers = 50
	type result struct {
		id       kernel.ID
		replayed bool
		err      error
	}
	results := make([]result, callers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for n := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			i, replayed, err := s.CreateIntent(context.Background(), key, f.terms())
			results[n] = result{i.ID(), replayed, err}
		}()
	}
	close(start)
	wg.Wait()
	created := 0
	for _, r := range results {
		if r.err != nil {
			t.Fatalf("unexpected error: %v", r.err)
		}
		if r.id != results[0].id {
			t.Errorf("two different intents came back: %v and %v", r.id, results[0].id)
		}
		if !r.replayed {
			created++
		}
	}
	if created != 1 || len(store.intents) != 1 {
		t.Errorf("%d creators, %d intents stored; want 1 and 1", created, len(store.intents))
	}
}

// lookupSpy counts the store's key lookups.
type lookupSpy struct {
	*memStore
	mu      sync.Mutex
	lookups int
}

func (l *lookupSpy) FindByKey(ctx context.Context, agent kernel.ID, key IdempotencyKey) (KeyedIntent, error) {
	l.mu.Lock()
	l.lookups++
	l.mu.Unlock()
	return l.memStore.FindByKey(ctx, agent, key)
}

// The digest reads every free-form string of the terms, so it must never run on a string that
// validation would refuse as too long: an oversized field is refused before it is hashed, and
// before the key is looked up (the lookup needs the digest).
func TestOversizedFieldsAreRefusedBeforeTheDigest(t *testing.T) {
	f := newFixture(t)
	huge := strings.Repeat("A", 1<<20)
	for name, mutate := range map[string]func(*Terms){
		"payer network":      func(t *Terms) { t.Payer.Network = kernel.Network(huge) },
		"payer address":      func(t *Terms) { t.Payer.Address = huge },
		"payee network":      func(t *Terms) { t.Payee.Network = kernel.Network(huge) },
		"payee address":      func(t *Terms) { t.Payee.Address = huge },
		"protocol kind":      func(t *Terms) { t.Protocol.Kind = ProtocolKind(huge) },
		"protocol reference": func(t *Terms) { t.Protocol = ProtocolContext{Kind: ProtocolX402, Reference: huge} },
	} {
		spy := &lookupSpy{memStore: newMemStore()}
		terms := f.terms()
		mutate(&terms)
		var ve *ValidationError
		if _, _, err := idemService(t, f, spy).CreateIntent(context.Background(), newKey(), terms); !errors.As(err, &ve) {
			t.Errorf("%s: err = %v; want a *ValidationError", name, err)
		}
		if spy.lookups != 0 || spy.calls != 0 {
			t.Errorf("%s: %d lookups, %d writes; an oversized field must be refused before both", name, spy.lookups, spy.calls)
		}
	}
	// At the bound, the terms are still digested and looked up.
	spy := &lookupSpy{memStore: newMemStore()}
	terms := f.terms()
	terms.Payer.Address = strings.Repeat("A", maxAccountField)
	_, _, _ = idemService(t, f, spy).CreateIntent(context.Background(), newKey(), terms)
	if spy.lookups != 1 {
		t.Errorf("a field exactly at the bound: %d lookups; want 1", spy.lookups)
	}
}

func TestWithinBoundsMatchesValidation(t *testing.T) {
	f := newFixture(t)
	at := f.terms()
	at.Payer.Address = strings.Repeat("A", maxAccountField)
	at.Protocol = ProtocolContext{Kind: ProtocolX402, Reference: strings.Repeat("r", maxProtocolReference)}
	if !at.withinBounds() {
		t.Error("terms at the bounds must be within them")
	}
	over := at
	over.Protocol.Reference += "r"
	if over.withinBounds() {
		t.Error("a reference one byte over must not be within the bounds")
	}
}
