//go:build integration

package postgres

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
	paymentengine "github.com/Astreus-J/orbitpay/services/payment-engine"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
)

// service returns the engine's service over the real store: what the API will call.
func (e *env0) service(t *testing.T) *paymentengine.Service {
	t.Helper()
	s, err := paymentengine.NewService(e.store, e.clock, kernel.RandomIDs{}, e.rules)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func key(t testing.TB, s string) paymentengine.IdempotencyKey {
	t.Helper()
	k, err := paymentengine.ParseIdempotencyKey(s)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// count runs a SELECT count(*) on the admin pool.
func (e *env0) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	e.db.queryOne(t, query, args, &n)
	return n
}

func TestSameKeyAndTermsReturnTheOriginalIntent(t *testing.T) {
	e := newEnv(t)
	s := e.service(t)
	ctx := context.Background()
	terms := e.terms()
	k := key(t, "order-1001")

	first, replayed, err := s.CreateIntent(ctx, k, terms)
	if err != nil || replayed {
		t.Fatalf("first: replayed %v err %v", replayed, err)
	}
	for n := 0; n < 3; n++ {
		again, replayed, err := s.CreateIntent(ctx, k, terms)
		if err != nil || !replayed {
			t.Fatalf("replay %d: replayed %v err %v", n, replayed, err)
		}
		same(t, again, first)
	}
	if n := e.count(t, `SELECT count(*) FROM core_payment_intents WHERE agent_id = $1`, e.agent.String()); n != 1 {
		t.Errorf("%d intents; want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM core_idempotency_keys`); n != 1 {
		t.Errorf("%d keys; want 1", n)
	}
	rows := e.audit(t, first.ID())
	if len(rows) != 1 {
		t.Errorf("%d events; want 1: a replay writes nothing", len(rows))
	}
}

// The stored digest is the digest the engine computes, and the replay shows the intent as it is
// now, even after the expiry has passed.
func TestReplayShowsTheCurrentStateAfterTheExpiry(t *testing.T) {
	e := newEnv(t)
	s := e.service(t)
	ctx := context.Background()
	terms := e.terms()
	k := key(t, "order-1002")
	first, _, err := s.CreateIntent(ctx, k, terms)
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	e.db.queryOne(t, `SELECT request_digest FROM core_idempotency_keys WHERE agent_id = $1 AND idempotency_key = $2`, []any{e.agent.String(), k.String()}, &stored)
	if stored != string(terms.Digest()) {
		t.Errorf("stored digest %s; the engine computes %s", stored, terms.Digest())
	}

	moved, err := e.store.Transition(ctx, first, lifecycle.Authorized, e.system, "")
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(3 * time.Hour) // past the expiry: a new intent with these terms would be refused
	again, replayed, err := s.CreateIntent(ctx, k, terms)
	if err != nil || !replayed {
		t.Fatalf("replayed %v err %v", replayed, err)
	}
	same(t, again, moved)
	if _, _, err := s.CreateIntent(ctx, key(t, "order-1003"), terms); !errors.Is(err, paymentengine.ErrInvalidExpiry) {
		t.Errorf("new key, expired terms: err = %v; want ErrInvalidExpiry", err)
	}
}

func TestSameKeyWithDifferentTermsConflictsAndWritesNothing(t *testing.T) {
	e := newEnv(t)
	s := e.service(t)
	ctx := context.Background()
	k := key(t, "order-2001")
	first, _, err := s.CreateIntent(ctx, k, e.terms())
	if err != nil {
		t.Fatal(err)
	}
	other := e.terms()
	other.Amount = e.money(e.usdc, 1)
	got, replayed, err := s.CreateIntent(ctx, k, other)
	if !errors.Is(err, paymentengine.ErrIdempotencyConflict) || replayed || !got.IsZero() {
		t.Fatalf("got %v replayed %v err %v; want ErrIdempotencyConflict", got.ID(), replayed, err)
	}
	if n := e.count(t, `SELECT count(*) FROM core_payment_intents`); n != 1 {
		t.Errorf("%d intents; want 1", n)
	}
	if n := len(e.audit(t, first.ID())); n != 1 {
		t.Errorf("%d events; want 1", n)
	}
}

func TestKeysAreScopedPerAgentInTheDatabase(t *testing.T) {
	e := newEnv(t)
	s := e.service(t)
	ctx := context.Background()
	k := key(t, "shared-key")
	a, _, err := s.CreateIntent(ctx, k, e.terms())
	if err != nil {
		t.Fatal(err)
	}
	other, err := kernel.RandomIDs{}.NewID(kernel.PrefixAgent)
	if err != nil {
		t.Fatal(err)
	}
	terms := e.terms()
	terms.AgentID = other
	b, replayed, err := s.CreateIntent(ctx, k, terms)
	if err != nil || replayed || b.ID() == a.ID() || b.AgentID() != other {
		t.Fatalf("other agent: id %v replayed %v err %v", b.ID(), replayed, err)
	}
	if got, err := e.store.FindByKey(ctx, other, k); err != nil || got.Intent.ID() != b.ID() {
		t.Errorf("FindByKey for the other agent = %v, %v; want its own intent", got.Intent.ID(), err)
	}
	// The agent that never used a key cannot see another's.
	third, _ := kernel.RandomIDs{}.NewID(kernel.PrefixAgent)
	if _, err := e.store.FindByKey(ctx, third, k); !errors.Is(err, paymentengine.ErrIdempotencyKeyNotFound) {
		t.Errorf("FindByKey of a third agent: err = %v; want ErrIdempotencyKeyNotFound", err)
	}
}

// The acceptance test: 50 parallel creates with one key produce one row.
func TestFiftyParallelCreatesWithOneKeyProduceOneIntent(t *testing.T) {
	e := newEnv(t)
	s := e.service(t)
	terms := e.terms()
	k := key(t, "parallel-1")
	const callers = 50
	type result struct {
		intent   paymentengine.Intent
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
			i, replayed, err := s.CreateIntent(context.Background(), k, terms)
			results[n] = result{i, replayed, err}
		}()
	}
	close(start)
	wg.Wait()

	created := 0
	for n, r := range results {
		if r.err != nil {
			t.Fatalf("call %d: %v", n, r.err)
		}
		if r.intent.ID() != results[0].intent.ID() {
			t.Errorf("call %d got %v, call 0 got %v", n, r.intent.ID(), results[0].intent.ID())
		}
		if !r.replayed {
			created++
		}
	}
	if created != 1 {
		t.Errorf("%d calls reported creating the intent; want 1", created)
	}
	if n := e.count(t, `SELECT count(*) FROM core_payment_intents`); n != 1 {
		t.Errorf("%d intents; want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM core_idempotency_keys`); n != 1 {
		t.Errorf("%d keys; want 1", n)
	}
	// The losers' intents and events were rolled back with their keys.
	if n := e.count(t, `SELECT count(*) FROM core_audit_events`); n != 1 {
		t.Errorf("%d audit events; want 1", n)
	}
	rows := e.audit(t, results[0].intent.ID())
	e.requireChain(t, results[0].intent.ID(), rows)
}

// Parallel calls that disagree about the terms: exactly one request wins the key, and every
// call either gets that intent (same terms) or a conflict (other terms).
func TestParallelCreatesWithOneKeyAndTwoBodiesHaveOneWinner(t *testing.T) {
	e := newEnv(t)
	s := e.service(t)
	a, b := e.terms(), e.terms()
	b.Amount = e.money(e.usdc, 42)
	k := key(t, "parallel-2")
	const callers = 50
	type result struct {
		id       kernel.ID
		body     int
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
			body, terms := n%2, a
			if body == 1 {
				terms = b
			}
			i, replayed, err := s.CreateIntent(context.Background(), k, terms)
			results[n] = result{i.ID(), body, replayed, err}
		}()
	}
	close(start)
	wg.Wait()

	var winnerID kernel.ID
	winnerBody, created := -1, 0
	for _, r := range results {
		if r.err == nil && !r.replayed {
			created++
			winnerID, winnerBody = r.id, r.body
		}
	}
	if created != 1 {
		t.Fatalf("%d calls created an intent; want 1", created)
	}
	for n, r := range results {
		switch {
		case r.body == winnerBody && (r.err != nil || r.id != winnerID):
			t.Errorf("call %d (the winning body): id %v err %v; want the winner %v", n, r.id, r.err, winnerID)
		case r.body != winnerBody && !errors.Is(r.err, paymentengine.ErrIdempotencyConflict):
			t.Errorf("call %d (the other body): err %v; want ErrIdempotencyConflict", n, r.err)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM core_payment_intents`); n != 1 {
		t.Errorf("%d intents; want 1", n)
	}
}

// Distinct keys are distinct intents, in parallel too, and the table keeps them apart.
func TestParallelCreatesWithDistinctKeysAllSucceed(t *testing.T) {
	e := newEnv(t)
	s := e.service(t)
	const callers = 30
	ids := make([]kernel.ID, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for n := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			i, replayed, err := s.CreateIntent(context.Background(), key(t, "distinct-"+strings.Repeat("x", n)), e.terms())
			if replayed {
				errs[n] = errors.New("replayed")
			} else {
				errs[n] = err
			}
			ids[n] = i.ID()
		}()
	}
	wg.Wait()
	for n, err := range errs {
		if err != nil {
			t.Errorf("call %d: %v", n, err)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM core_payment_intents`); n != callers {
		t.Errorf("%d intents; want %d", n, callers)
	}
}

// Invalid terms never reach the store, so they do not use up the key.
func TestInvalidTermsDoNotUseUpTheKeyInTheDatabase(t *testing.T) {
	e := newEnv(t)
	s := e.service(t)
	ctx := context.Background()
	k := key(t, "order-3001")
	bad := e.terms()
	bad.Amount = e.money(e.usdc, 0)
	_, _, err := s.CreateIntent(ctx, k, bad)
	var ve *paymentengine.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v; want a *ValidationError", err)
	}
	if n := e.count(t, `SELECT count(*) FROM core_idempotency_keys`); n != 0 {
		t.Errorf("%d keys stored for invalid terms", n)
	}
	if _, replayed, err := s.CreateIntent(ctx, k, e.terms()); err != nil || replayed {
		t.Errorf("the corrected request under the same key: replayed %v err %v", replayed, err)
	}
}

// If the key cannot be written, the intent and its event are rolled back with it: there is
// never an intent that no key can find, and never a key without its intent.
func TestFailureWritingTheKeyRollsBackTheIntentAndItsEvent(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.db.admin.Exec(ctx, `
		CREATE FUNCTION it_fail_key() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'injected failure' USING ERRCODE = 'XX000'; END $$;
		CREATE TRIGGER it_fail_key BEFORE INSERT ON core_idempotency_keys
			FOR EACH ROW EXECUTE FUNCTION it_fail_key();`); err != nil {
		t.Fatal(err)
	}
	_, _, err := e.service(t).CreateIntent(ctx, key(t, "order-4001"), e.terms())
	if err == nil || !strings.Contains(err.Error(), "injected failure") {
		t.Fatalf("err = %v; want the injected failure", err)
	}
	for _, table := range []string{"core_payment_intents", "core_audit_events", "core_idempotency_keys"} {
		if n := e.count(t, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("%s holds %d rows after a failed creation; want 0", table, n)
		}
	}
}

func TestFindByKeyOfAnUnknownKey(t *testing.T) {
	e := newEnv(t)
	if _, err := e.store.FindByKey(context.Background(), e.agent, key(t, "never-used")); !errors.Is(err, paymentengine.ErrIdempotencyKeyNotFound) {
		t.Errorf("err = %v; want ErrIdempotencyKeyNotFound", err)
	}
	if _, err := e.store.FindByKey(context.Background(), kernel.ID{}, key(t, "x")); !errors.Is(err, paymentengine.ErrIdempotencyKeyNotFound) {
		t.Errorf("zero agent: err = %v", err)
	}
}

// The API role can read and add keys, never change or remove one.
func TestAPIRoleCannotChangeOrRemoveAKey(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, _, err := e.service(t).CreateIntent(ctx, key(t, "order-5001"), e.terms()); err != nil {
		t.Fatal(err)
	}
	for name, stmt := range map[string]string{
		"change the digest": `UPDATE core_idempotency_keys SET request_digest = repeat('0', 64)`,
		"repoint the key":   `UPDATE core_idempotency_keys SET intent_id = intent_id`,
		"delete the key":    `DELETE FROM core_idempotency_keys`,
	} {
		if _, err := e.db.api.Exec(ctx, stmt); err == nil {
			t.Errorf("the API role could %s", name)
		}
	}
}
