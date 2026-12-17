package paymentengine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
)

func newService(t *testing.T, f *fixture, store IntentStore, ids kernel.IDGenerator) *Service {
	t.Helper()
	s, err := NewService(store, f.clock, ids, f.rules)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCreateIntentStoresARequestedIntent(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	s := newService(t, f, store, &kernel.SequentialIDs{})

	got, _, err := s.CreateIntent(context.Background(), newKey(), f.terms())
	if err != nil {
		t.Fatal(err)
	}
	if got.State() != lifecycle.Requested || got.ExpiresAt().IsZero() || got.ID().Prefix() != kernel.PrefixPaymentIntent {
		t.Errorf("created intent wrong: state %s, expiry %v, id %s", got.State(), got.ExpiresAt(), got.ID())
	}
	if !got.CreatedAt().Equal(f.clock.Now()) {
		t.Errorf("createdAt = %v; want the clock's time", got.CreatedAt())
	}
	if stored, ok := store.intents[got.ID()]; !ok || stored != got {
		t.Errorf("the returned intent is not what was stored")
	}
	if _, err := kernel.ParseID(kernel.PrefixPaymentIntent, got.ID().String()); err != nil {
		t.Errorf("intent id does not parse: %v", err)
	}
}

func TestCreateIntentIsDeterministicWithFakes(t *testing.T) {
	f1, f2 := newFixture(t), newFixture(t)
	a, _, err1 := newService(t, f1, newMemStore(), &kernel.SequentialIDs{}).CreateIntent(context.Background(), newKey(), f1.terms())
	b, _, err2 := newService(t, f2, newMemStore(), &kernel.SequentialIDs{}).CreateIntent(context.Background(), newKey(), f2.terms())
	if err1 != nil || err2 != nil || a != b {
		t.Errorf("same inputs and fakes gave different intents: %v / %v, %v / %v", a, b, err1, err2)
	}
}

func TestCreateIntentUsesTheClockForExpiryChecks(t *testing.T) {
	f := newFixture(t)
	s := newService(t, f, newMemStore(), &kernel.SequentialIDs{})
	terms := f.terms()
	if _, _, err := s.CreateIntent(context.Background(), newKey(), terms); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(2 * time.Hour) // the same terms are now expired
	if _, _, err := s.CreateIntent(context.Background(), newKey(), terms); !errors.Is(err, ErrInvalidExpiry) {
		t.Errorf("after the expiry: err = %v; want ErrInvalidExpiry", err)
	}
}

func TestInvalidTermsTouchNeitherTheStoreNorTheIDSource(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	ids := &kernel.SequentialIDs{}
	s := newService(t, f, store, ids)
	terms := f.terms()
	terms.Amount = f.money(f.usdc, "0")

	_, _, err := s.CreateIntent(context.Background(), newKey(), terms)
	var ve *ValidationError
	if !errors.As(err, &ve) || !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("err = %v; want a *ValidationError with ErrInvalidAmount", err)
	}
	if store.calls != 0 || len(store.intents) != 0 {
		t.Errorf("the store was called %d times for invalid terms", store.calls)
	}
	// No id was consumed: the next valid intent gets the first id of the sequence.
	got, _, err := s.CreateIntent(context.Background(), newKey(), f.terms())
	first, _ := (&kernel.SequentialIDs{}).NewID(kernel.PrefixPaymentIntent)
	if err != nil || got.ID() != first {
		t.Errorf("first valid intent id = %v, %v; want %v", got.ID(), err, first)
	}
}

func TestDependencyFailuresAreNotValidationErrors(t *testing.T) {
	f := newFixture(t)
	boom := errors.New("boom")

	store := newMemStore()
	store.fail = boom
	_, _, err := newService(t, f, store, &kernel.SequentialIDs{}).CreateIntent(context.Background(), newKey(), f.terms())
	var ve *ValidationError
	if !errors.Is(err, boom) || errors.As(err, &ve) {
		t.Errorf("store failure: err = %v; want boom, not a validation error", err)
	}

	_, _, err = newService(t, f, newMemStore(), failingIDs{err: boom}).CreateIntent(context.Background(), newKey(), f.terms())
	if !errors.Is(err, boom) || errors.As(err, &ve) {
		t.Errorf("id failure: err = %v; want boom, not a validation error", err)
	}
}

func TestStoreReportsAnExistingIntent(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	// Two services with their own sequences produce the same first id: the second collides.
	if _, _, err := newService(t, f, store, &kernel.SequentialIDs{}).CreateIntent(context.Background(), newKey(), f.terms()); err != nil {
		t.Fatal(err)
	}
	_, _, err := newService(t, f, store, &kernel.SequentialIDs{}).CreateIntent(context.Background(), newKey(), f.terms())
	if !errors.Is(err, ErrIntentExists) {
		t.Errorf("err = %v; want ErrIntentExists", err)
	}
	if len(store.intents) != 1 {
		t.Errorf("store holds %d intents; want 1", len(store.intents))
	}
}

func TestCreateIntentHonoursACancelledContext(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := newService(t, f, store, &kernel.SequentialIDs{}).CreateIntent(ctx, newKey(), f.terms()); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v; want context.Canceled", err)
	}
	if store.calls != 0 {
		t.Error("the store was called with a cancelled context")
	}
}

func TestCreateIntentIsSafeForConcurrentUse(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	s := newService(t, f, store, &kernel.SequentialIDs{})
	var wg sync.WaitGroup
	errs := make(chan error, 50)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := s.CreateIntent(context.Background(), newKey(), f.terms())
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	if len(store.intents) != 50 {
		t.Errorf("stored %d intents; want 50 distinct ones", len(store.intents))
	}
}

func TestNewServiceRequiresEveryDependency(t *testing.T) {
	f := newFixture(t)
	store, ids := newMemStore(), &kernel.SequentialIDs{}
	cases := map[string]func() (*Service, error){
		"store":      func() (*Service, error) { return NewService(nil, f.clock, ids, f.rules) },
		"clock":      func() (*Service, error) { return NewService(store, nil, ids, f.rules) },
		"ids":        func() (*Service, error) { return NewService(store, f.clock, nil, f.rules) },
		"catalog":    func() (*Service, error) { return NewService(store, f.clock, ids, Rules{MaxExpiry: time.Hour}) },
		"max expiry": func() (*Service, error) { return NewService(store, f.clock, ids, Rules{Catalog: f.catalog}) },
		"negative max": func() (*Service, error) {
			return NewService(store, f.clock, ids, Rules{Catalog: f.catalog, MaxExpiry: -1})
		},
	}
	for name, build := range cases {
		if s, err := build(); err == nil || s != nil {
			t.Errorf("missing %s: accepted", name)
		}
	}
}

func TestGetIntentIsScopedToTheOwner(t *testing.T) {
	f := newFixture(t)
	store := newMemStore()
	svc, err := NewService(store, f.clock, &kernel.SequentialIDs{}, f.rules)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	created, _, err := svc.CreateIntent(ctx, newKey(), f.terms())
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.GetIntent(ctx, f.agent, created.ID())
	if err != nil || got.ID() != created.ID() || got.AgentID() != f.agent {
		t.Fatalf("owner read = %v, %v", got.ID(), err)
	}

	other, err := (&kernel.SequentialIDs{}).NewID(kernel.PrefixAgent)
	if err != nil {
		t.Fatal(err)
	}
	if other == f.agent {
		other = mustParseID(t, kernel.PrefixAgent, "agt_ccccccccccccccccccccccccca")
	}
	missing := mustParseID(t, kernel.PrefixPaymentIntent, "pi_ddddddddddddddddddddddddda")
	notAnAgent := created.ID()
	for name, c := range map[string]struct{ agent, id kernel.ID }{
		"another agent's intent": {other, created.ID()},
		"an unknown id":          {f.agent, missing},
		"the zero agent":         {kernel.ID{}, created.ID()},
		"an intent id as agent":  {notAnAgent, created.ID()},
		"the zero id":            {f.agent, kernel.ID{}},
		"an agent id as id":      {f.agent, f.agent},
	} {
		got, err := svc.GetIntent(ctx, c.agent, c.id)
		if !errors.Is(err, ErrIntentNotFound) || !got.IsZero() {
			t.Errorf("%s: got %v, %v; want ErrIntentNotFound", name, got.ID(), err)
		}
	}
	// Another agent's intent and an unknown one are the very same error.
	_, e1 := svc.GetIntent(ctx, other, created.ID())
	_, e2 := svc.GetIntent(ctx, other, missing)
	if !errors.Is(e1, ErrIntentNotFound) || e1.Error() != e2.Error() || !errors.Is(e2, ErrIntentNotFound) {
		t.Errorf("another agent's intent (%v) and an unknown one (%v) must be indistinguishable", e1, e2)
	}
}

func TestGetIntentStoreFailureIsNotANotFound(t *testing.T) {
	f := newFixture(t)
	boom := errors.New("boom")
	svc, _ := NewService(&failingGetStore{memStore: newMemStore(), err: boom}, f.clock, &kernel.SequentialIDs{}, f.rules)
	id := mustParseID(t, kernel.PrefixPaymentIntent, "pi_ddddddddddddddddddddddddda")
	_, err := svc.GetIntent(context.Background(), f.agent, id)
	if !errors.Is(err, boom) || errors.Is(err, ErrIntentNotFound) {
		t.Errorf("err = %v; want the store error, not ErrIntentNotFound", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.GetIntent(ctx, f.agent, id); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: err = %v", err)
	}
}

type failingGetStore struct {
	*memStore
	err error
}

func (s *failingGetStore) Get(context.Context, kernel.ID) (Intent, error) { return Intent{}, s.err }

// An agent or an id that cannot be real never reaches the store: it is a not-found without a
// lookup, so a failing store cannot turn it into an error that tells it apart.
func TestGetIntentWithAnImpossibleIdentityDoesNotAskTheStore(t *testing.T) {
	f := newFixture(t)
	svc, _ := NewService(&failingGetStore{memStore: newMemStore(), err: errors.New("boom")}, f.clock, &kernel.SequentialIDs{}, f.rules)
	id := mustParseID(t, kernel.PrefixPaymentIntent, "pi_ddddddddddddddddddddddddda")
	notAnAgent := mustParseID(t, kernel.PrefixPaymentIntent, "pi_eeeeeeeeeeeeeeeeeeeeeeeeea")
	for name, c := range map[string]struct{ agent, id kernel.ID }{
		"zero agent":          {kernel.ID{}, id},
		"agent with a pi_ id": {notAnAgent, id},
		"zero intent id":      {f.agent, kernel.ID{}},
		"intent id with agt_": {f.agent, f.agent},
	} {
		if _, err := svc.GetIntent(context.Background(), c.agent, c.id); !errors.Is(err, ErrIntentNotFound) {
			t.Errorf("%s: err = %v; want ErrIntentNotFound without a lookup", name, err)
		}
	}
}
