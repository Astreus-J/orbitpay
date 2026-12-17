//go:build integration

package postgres

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackc/pgx/v5"

	"github.com/Astreus-J/orbitpay/services/kernel"
	paymentengine "github.com/Astreus-J/orbitpay/services/payment-engine"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
)

var evmTestnet = kernel.Network("eip155:11155111")

type env0 struct {
	t      *testing.T
	db     *testDB
	store  *Store
	clock  *kernel.FakeClock
	rules  paymentengine.Rules
	agent  kernel.ID
	usdc   kernel.Asset
	evm    kernel.Asset
	system paymentengine.Actor
}

func newEnv(t *testing.T) *env0 {
	t.Helper()
	asset := func(n kernel.Network, id string, d uint8) kernel.Asset {
		a, err := kernel.NewAsset(n, id, d)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	e := &env0{
		t:     t,
		db:    newTestDB(t),
		clock: kernel.NewFakeClock(time.Date(2026, 12, 17, 12, 0, 0, 123456789, time.UTC)),
		usdc:  asset(kernel.StellarTestnet, "USDC", 7),
		evm:   asset(evmTestnet, "USDC", 6),
	}
	canon := func(a string) (string, error) { return strings.ToUpper(a), nil }
	cat, err := paymentengine.NewStaticCatalog(
		[]kernel.Asset{e.usdc, e.evm},
		[]paymentengine.RoutePair{{Source: e.usdc, Destination: e.evm}},
		map[kernel.Network]paymentengine.AddressCanonicalizer{kernel.StellarTestnet: canon, evmTestnet: canon},
	)
	if err != nil {
		t.Fatal(err)
	}
	e.rules = paymentengine.Rules{Catalog: cat, MaxExpiry: 24 * time.Hour}
	e.agent, err = kernel.RandomIDs{}.NewID(kernel.PrefixAgent)
	if err != nil {
		t.Fatal(err)
	}
	e.system, err = paymentengine.SystemActor("test")
	if err != nil {
		t.Fatal(err)
	}
	e.store, err = NewStore(e.db.api, e.clock)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env0) money(a kernel.Asset, n int64) kernel.Money {
	m, err := kernel.NewMoney(a, n)
	if err != nil {
		panic(err)
	}
	return m
}

func (e *env0) terms() paymentengine.Terms {
	return paymentengine.Terms{
		AgentID:     e.agent,
		Payer:       paymentengine.AccountRef{Network: kernel.StellarTestnet, Address: "GPAYER"},
		Payee:       paymentengine.AccountRef{Network: kernel.StellarTestnet, Address: "GPAYEE"},
		Amount:      e.money(e.usdc, 123456789),
		Destination: e.usdc,
		Protocol:    paymentengine.ProtocolContext{Kind: paymentengine.ProtocolDirect},
		ExpiresAt:   e.clock.Now().Add(time.Hour),
	}
}

func (e *env0) crossTerms() paymentengine.Terms {
	t := e.terms()
	t.Payee = paymentengine.AccountRef{Network: evmTestnet, Address: "0XPAYEE"}
	t.Destination = e.evm
	t.Protocol = paymentengine.ProtocolContext{Kind: paymentengine.ProtocolX402, Reference: "req-1"}
	return t
}

// created builds and stores an intent.
// create stores i under a fresh idempotency key (and an arbitrary digest: the store keeps what
// the engine computed and does not look at it), so tests that are not about keys never collide.
func (e *env0) create(i paymentengine.Intent) error {
	key, err := paymentengine.ParseIdempotencyKey("k-" + randomHex(e.t, 8))
	if err != nil {
		e.t.Fatal(err)
	}
	return e.store.CreateWithKey(context.Background(), key, e.terms().Digest(), i)
}

func (e *env0) created(t *testing.T, terms paymentengine.Terms) paymentengine.Intent {
	t.Helper()
	id, err := kernel.RandomIDs{}.NewID(kernel.PrefixPaymentIntent)
	if err != nil {
		t.Fatal(err)
	}
	i, err := paymentengine.NewIntent(id, terms, e.clock.Now(), e.rules)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.create(i); err != nil {
		t.Fatalf("CreateWithKey: %v", err)
	}
	return i
}

type auditRow struct {
	Seq                     int64
	Type, Actor, Prev, Hash string
	From, To, Reason        *string
	At                      time.Time
}

func (e *env0) audit(t *testing.T, id kernel.ID) []auditRow {
	t.Helper()
	rows, err := e.db.admin.Query(context.Background(), `
		SELECT seq, event_type, actor, from_state, to_state, reason_code, prev_hash, hash, occurred_at
		FROM core_audit_events WHERE intent_id = $1 ORDER BY seq`, id.String())
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var r auditRow
		if err := rows.Scan(&r.Seq, &r.Type, &r.Actor, &r.From, &r.To, &r.Reason, &r.Prev, &r.Hash, &r.At); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// requireChain checks that the events form one hash chain from the genesis, and that each
// hash can be recomputed from what was stored (so the times survive the database).
func (e *env0) requireChain(t *testing.T, id kernel.ID, rows []auditRow) {
	t.Helper()
	prev := paymentengine.GenesisHash
	for n, r := range rows {
		if r.Prev != prev {
			t.Errorf("event %d: prev_hash = %s; want %s", n, r.Prev, prev)
		}
		var actor paymentengine.Actor
		var err error
		if agent, ok := strings.CutPrefix(r.Actor, "agent:"); ok {
			var aid kernel.ID
			if aid, err = kernel.ParseID(kernel.PrefixAgent, agent); err == nil {
				actor, err = paymentengine.AgentActor(aid)
			}
		} else {
			actor, err = paymentengine.SystemActor(strings.TrimPrefix(r.Actor, "system:"))
		}
		if err != nil {
			t.Fatal(err)
		}
		ev := paymentengine.AuditEvent{IntentID: id, Type: r.Type, Actor: actor,
			From: lifecycle.State(str(r.From)), To: lifecycle.State(str(r.To)), Reason: str(r.Reason), OccurredAt: r.At}
		if got := ev.Hash(r.Prev); got != r.Hash {
			t.Errorf("event %d: stored hash %s, recomputed %s", n, r.Hash, got)
		}
		prev = r.Hash
	}
}

func (e *env0) mustGet(t *testing.T, id kernel.ID) paymentengine.Intent {
	t.Helper()
	i, err := e.store.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return i
}

func same(t *testing.T, got, want paymentengine.Intent) {
	t.Helper()
	if got.ID() != want.ID() || got.AgentID() != want.AgentID() || got.State() != want.State() || got.Route() != want.Route() ||
		got.Payer() != want.Payer() || got.Payee() != want.Payee() || got.Amount() != want.Amount() ||
		got.Destination() != want.Destination() || got.Protocol() != want.Protocol() ||
		!got.CreatedAt().Equal(want.CreatedAt()) || !got.UpdatedAt().Equal(want.UpdatedAt()) || !got.ExpiresAt().Equal(want.ExpiresAt()) {
		t.Errorf("intent differs\n got  %+v\n want %+v", got, want)
	}
}

func TestCreateAndGetRoundTrip(t *testing.T) {
	e := newEnv(t)
	for name, terms := range map[string]paymentengine.Terms{"single-chain direct": e.terms(), "cross-chain x402": e.crossTerms()} {
		t.Run(name, func(t *testing.T) {
			want := e.created(t, terms)
			same(t, e.mustGet(t, want.ID()), want)
		})
	}
}

func TestCreateWritesTheCreationEvent(t *testing.T) {
	e := newEnv(t)
	i := e.created(t, e.terms())
	rows := e.audit(t, i.ID())
	if len(rows) != 1 {
		t.Fatalf("%d events; want 1", len(rows))
	}
	r := rows[0]
	if r.Type != paymentengine.EventIntentCreated || r.From != nil || str(r.To) != "REQUESTED" || r.Actor != "agent:"+e.agent.String() || r.Prev != paymentengine.GenesisHash {
		t.Errorf("event = %+v", r)
	}
	e.requireChain(t, i.ID(), rows)
}

func TestCreateTwiceIsRefusedAndWritesNothing(t *testing.T) {
	e := newEnv(t)
	i := e.created(t, e.terms())
	if err := e.create(i); !errors.Is(err, paymentengine.ErrIntentExists) {
		t.Fatalf("second Create: err = %v; want ErrIntentExists", err)
	}
	if n := len(e.audit(t, i.ID())); n != 1 {
		t.Errorf("%d events after a refused Create; want 1", n)
	}
}

func TestGetUnknownIntent(t *testing.T) {
	e := newEnv(t)
	id, _ := kernel.RandomIDs{}.NewID(kernel.PrefixPaymentIntent)
	if _, err := e.store.Get(context.Background(), id); !errors.Is(err, paymentengine.ErrIntentNotFound) {
		t.Errorf("err = %v; want ErrIntentNotFound", err)
	}
}

// Both routes, every step: each move is stored, chained and recomputable.
func TestTransitionsWalkTheLifecycleAndChainTheAudit(t *testing.T) {
	e := newEnv(t)
	walks := map[string][]lifecycle.State{
		"single": {lifecycle.Authorized, lifecycle.Submitted, lifecycle.SourceChainConfirmed, lifecycle.Verified},
		"cross":  {lifecycle.Authorized, lifecycle.Submitted, lifecycle.SourceChainConfirmed, lifecycle.MessageDelivered, lifecycle.DestinationChainSettled, lifecycle.Verified},
	}
	for name, walk := range walks {
		t.Run(name, func(t *testing.T) {
			terms := e.terms()
			if name == "cross" {
				terms = e.crossTerms()
			}
			cur := e.created(t, terms)
			for _, to := range walk {
				e.clock.Advance(time.Second + 7*time.Nanosecond)
				next, err := e.store.Transition(context.Background(), cur, to, e.system, "step.done")
				if err != nil {
					t.Fatalf("-> %s: %v", to, err)
				}
				same(t, e.mustGet(t, cur.ID()), next)
				cur = next
			}
			rows := e.audit(t, cur.ID())
			if len(rows) != len(walk)+1 {
				t.Fatalf("%d events; want %d", len(rows), len(walk)+1)
			}
			e.requireChain(t, cur.ID(), rows)
			if last := rows[len(rows)-1]; last.Type != paymentengine.EventStateChanged || str(last.To) != "VERIFIED" || str(last.Reason) != "step.done" || last.Actor != "system:test" {
				t.Errorf("last event = %+v", last)
			}
		})
	}
}

func TestAnyNonTerminalIntentCanFail(t *testing.T) {
	e := newEnv(t)
	cur := e.created(t, e.terms())
	next, err := e.store.Transition(context.Background(), cur, lifecycle.Failed, e.system, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Transition(context.Background(), next, lifecycle.Requested, e.system, ""); !errors.Is(err, lifecycle.ErrIllegalTransition) {
		t.Errorf("leaving FAILED: err = %v", err)
	}
}

// An illegal move never reaches the database: with the pool closed, a legal move fails on
// the connection and an illegal one fails on the lifecycle table.
func TestIllegalTransitionIsRefusedBeforeTheDatabase(t *testing.T) {
	e := newEnv(t)
	i := e.created(t, e.terms())

	p, err := pgxpool.NewWithConfig(context.Background(), e.db.api.Config())
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	closed, err := NewStore(p, e.clock)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := closed.Transition(context.Background(), i, lifecycle.Verified, e.system, ""); !errors.Is(err, lifecycle.ErrIllegalTransition) {
		t.Errorf("illegal move on a closed pool: err = %v; want lifecycle.ErrIllegalTransition (so the pool was never used)", err)
	}
	if _, err := closed.Transition(context.Background(), i, lifecycle.Authorized, e.system, ""); err == nil || errors.Is(err, lifecycle.ErrIllegalTransition) {
		t.Errorf("legal move on a closed pool: err = %v; want a connection error (so the check is not just always failing)", err)
	}
	if got := e.mustGet(t, i.ID()); got.State() != lifecycle.Requested || len(e.audit(t, i.ID())) != 1 {
		t.Errorf("state %s, %d events: nothing may have been written", got.State(), len(e.audit(t, i.ID())))
	}
}

func TestStaleMoveIsAConflictAndWritesNothing(t *testing.T) {
	e := newEnv(t)
	stale := e.created(t, e.terms())
	if _, err := e.store.Transition(context.Background(), stale, lifecycle.Authorized, e.system, ""); err != nil {
		t.Fatal(err)
	}
	_, err := e.store.Transition(context.Background(), stale, lifecycle.Authorized, e.system, "")
	if !errors.Is(err, paymentengine.ErrStateConflict) {
		t.Fatalf("err = %v; want ErrStateConflict", err)
	}
	if !strings.Contains(err.Error(), "AUTHORIZED") {
		t.Errorf("the conflict should say what the store holds: %v", err)
	}
	if n := len(e.audit(t, stale.ID())); n != 2 {
		t.Errorf("%d events; want 2 (creation and the one move)", n)
	}
}

func TestTransitionOfAnUnknownIntent(t *testing.T) {
	e := newEnv(t)
	id, _ := kernel.RandomIDs{}.NewID(kernel.PrefixPaymentIntent)
	ghost, err := paymentengine.NewIntent(id, e.terms(), e.clock.Now(), e.rules) // never stored
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Transition(context.Background(), ghost, lifecycle.Authorized, e.system, ""); !errors.Is(err, paymentengine.ErrIntentNotFound) {
		t.Errorf("err = %v; want ErrIntentNotFound", err)
	}
}

func TestTransitionRefusesAFreeTextReasonBeforeTheDatabase(t *testing.T) {
	e := newEnv(t)
	i := e.created(t, e.terms())
	if _, err := e.store.Transition(context.Background(), i, lifecycle.Authorized, e.system, "seed words: abandon abandon"); !errors.Is(err, paymentengine.ErrInvalidReason) {
		t.Errorf("err = %v; want ErrInvalidReason", err)
	}
	if got := e.mustGet(t, i.ID()); got.State() != lifecycle.Requested {
		t.Errorf("state = %s", got.State())
	}
}

// Many callers race to make the same move: exactly one wins, the others see a conflict, and
// the chain has exactly one new event.
func TestConcurrentMovesFromTheSameStateExactlyOneWins(t *testing.T) {
	e := newEnv(t)
	const callers = 24
	i := e.created(t, e.terms())

	var wins, conflicts, other atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for n := 0; n < callers; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := e.store.Transition(context.Background(), i, lifecycle.Authorized, e.system, "race")
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, paymentengine.ErrStateConflict):
				conflicts.Add(1)
			default:
				other.Add(1)
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if wins.Load() != 1 || conflicts.Load() != callers-1 || other.Load() != 0 {
		t.Fatalf("wins=%d conflicts=%d other=%d; want 1, %d, 0", wins.Load(), conflicts.Load(), other.Load(), callers-1)
	}
	rows := e.audit(t, i.ID())
	if len(rows) != 2 {
		t.Fatalf("%d events; want 2", len(rows))
	}
	e.requireChain(t, i.ID(), rows)
	if got := e.mustGet(t, i.ID()); got.State() != lifecycle.Authorized {
		t.Errorf("state = %s", got.State())
	}
}

// Different moves out of one state race too: SUBMITTED may go to SOURCE_CHAIN_CONFIRMED or to
// FAILED, never both.
func TestConcurrentDifferentMovesExactlyOneWins(t *testing.T) {
	e := newEnv(t)
	cur := e.created(t, e.terms())
	for _, to := range []lifecycle.State{lifecycle.Authorized, lifecycle.Submitted} {
		var err error
		if cur, err = e.store.Transition(context.Background(), cur, to, e.system, ""); err != nil {
			t.Fatal(err)
		}
	}
	targets := []lifecycle.State{lifecycle.SourceChainConfirmed, lifecycle.Failed}
	results := make([]error, 2*10)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for n := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, results[n] = e.store.Transition(context.Background(), cur, targets[n%2], e.system, "")
		}()
	}
	close(start)
	wg.Wait()
	wins := 0
	for _, err := range results {
		if err == nil {
			wins++
		} else if !errors.Is(err, paymentengine.ErrStateConflict) {
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d winners; want 1", wins)
	}
	rows := e.audit(t, cur.ID())
	if len(rows) != 4 { // created, authorized, submitted, and the winner
		t.Fatalf("%d events; want 4", len(rows))
	}
	e.requireChain(t, cur.ID(), rows)
	if final := e.mustGet(t, cur.ID()).State(); str(rows[3].To) != string(final) {
		t.Errorf("stored state %s but the last event says %s", final, str(rows[3].To))
	}
}

// installFault makes every INSERT into core_audit_events with the given target state fail, so
// a state change succeeds and its audit write fails: the failure between the two writes.
func (e *env0) installFault(t *testing.T, toState string) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.db.admin.Exec(ctx, `
		CREATE FUNCTION it_fail_audit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'injected failure' USING ERRCODE = 'XX000'; END $$;
		CREATE TRIGGER it_fail_audit BEFORE INSERT ON core_audit_events
			FOR EACH ROW WHEN (NEW.to_state = '`+toState+`') EXECUTE FUNCTION it_fail_audit();`); err != nil {
		t.Fatal(err)
	}
}

func (e *env0) removeFault(t *testing.T) {
	t.Helper()
	if _, err := e.db.admin.Exec(context.Background(), `DROP TRIGGER it_fail_audit ON core_audit_events; DROP FUNCTION it_fail_audit();`); err != nil {
		t.Fatal(err)
	}
}

// The state change and its audit event commit together or not at all: when the second write
// fails, the first is rolled back, and a retry after the fault is gone succeeds.
func TestFailureBetweenTheStateChangeAndTheAuditEventRollsBothBack(t *testing.T) {
	e := newEnv(t)
	i := e.created(t, e.terms())
	e.installFault(t, "AUTHORIZED")

	_, err := e.store.Transition(context.Background(), i, lifecycle.Authorized, e.system, "")
	if err == nil || !strings.Contains(err.Error(), "injected failure") {
		t.Fatalf("err = %v; want the injected failure", err)
	}
	got := e.mustGet(t, i.ID())
	if got.State() != lifecycle.Requested || !got.UpdatedAt().Equal(i.UpdatedAt()) {
		t.Errorf("state %s, updated %v: the state change must have been rolled back with the failed audit write", got.State(), got.UpdatedAt())
	}
	if n := len(e.audit(t, i.ID())); n != 1 {
		t.Errorf("%d events; want only the creation event", n)
	}

	e.removeFault(t)
	if _, err := e.store.Transition(context.Background(), i, lifecycle.Authorized, e.system, ""); err != nil {
		t.Fatalf("retry after the fault: %v", err)
	}
	rows := e.audit(t, i.ID())
	if len(rows) != 2 {
		t.Fatalf("%d events; want 2", len(rows))
	}
	e.requireChain(t, i.ID(), rows)
}

// Creating an intent is the same: a failing creation event leaves no intent behind.
func TestFailureOfTheCreationEventLeavesNoIntent(t *testing.T) {
	e := newEnv(t)
	e.installFault(t, "REQUESTED")
	id, _ := kernel.RandomIDs{}.NewID(kernel.PrefixPaymentIntent)
	i, err := paymentengine.NewIntent(id, e.terms(), e.clock.Now(), e.rules)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.create(i); err == nil || !strings.Contains(err.Error(), "injected failure") {
		t.Fatalf("err = %v; want the injected failure", err)
	}
	if _, err := e.store.Get(context.Background(), id); !errors.Is(err, paymentengine.ErrIntentNotFound) {
		t.Errorf("the intent exists after a failed Create: err = %v", err)
	}
}

func TestCancelledContextWritesNothing(t *testing.T) {
	e := newEnv(t)
	i := e.created(t, e.terms())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.store.Transition(ctx, i, lifecycle.Authorized, e.system, ""); err == nil {
		t.Fatal("a cancelled context must fail")
	}
	if got := e.mustGet(t, i.ID()); got.State() != lifecycle.Requested || len(e.audit(t, i.ID())) != 1 {
		t.Error("something was written under a cancelled context")
	}
}

// The store runs as orbitpay_api: it cannot do more than the schema grants, whatever the code does.
func TestTheStoreRunsWithTheAPIRolePrivilegesOnly(t *testing.T) {
	e := newEnv(t)
	i := e.created(t, e.terms())
	ctx := context.Background()
	for name, stmt := range map[string]string{
		"change the amount": `UPDATE core_payment_intents SET amount = 1`,
		"delete an intent":  `DELETE FROM core_payment_intents`,
		"rewrite the audit": `UPDATE core_audit_events SET actor = 'system:x'`,
		"delete the audit":  `DELETE FROM core_audit_events`,
		"skip to verified":  `UPDATE core_payment_intents SET state = 'VERIFIED'`,
	} {
		if _, err := e.db.api.Exec(ctx, stmt); err == nil {
			t.Errorf("the API role could %s", name)
		}
	}
	if got := e.mustGet(t, i.ID()); got.State() != lifecycle.Requested {
		t.Errorf("state = %s", got.State())
	}
}

func TestNewStoreNeedsItsDependencies(t *testing.T) {
	if _, err := NewStore(nil, kernel.SystemClock{}); err == nil {
		t.Error("nil pool must fail")
	}
	e := newEnv(t)
	if _, err := NewStore(e.db.api, nil); err == nil {
		t.Error("nil clock must fail")
	}
}

// Several callers create the same intent at once: one stores it, the others see ErrIntentExists
// (not a raw duplicate-key error), and there is one intent and one creation event.
func TestConcurrentCreateOfTheSameIntentExactlyOneWins(t *testing.T) {
	e := newEnv(t)
	id, _ := kernel.RandomIDs{}.NewID(kernel.PrefixPaymentIntent)
	i, err := paymentengine.NewIntent(id, e.terms(), e.clock.Now(), e.rules)
	if err != nil {
		t.Fatal(err)
	}
	const callers = 16
	errs := make([]error, callers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for n := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[n] = e.create(i)
		}()
	}
	close(start)
	wg.Wait()
	wins := 0
	for _, err := range errs {
		switch {
		case err == nil:
			wins++
		case !errors.Is(err, paymentengine.ErrIntentExists):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d creators won; want 1", wins)
	}
	rows := e.audit(t, id)
	if len(rows) != 1 {
		t.Fatalf("%d events; want 1", len(rows))
	}
	e.requireChain(t, id, rows)
}

func TestCreateRefusesAnIntentThatIsNotNew(t *testing.T) {
	e := newEnv(t)
	id, _ := kernel.RandomIDs{}.NewID(kernel.PrefixPaymentIntent)
	i, err := paymentengine.NewIntent(id, e.terms(), e.clock.Now(), e.rules)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := i.Transition(lifecycle.Authorized, e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.create(moved); err == nil {
		t.Error("Create of an AUTHORIZED intent must fail: an intent is created in REQUESTED")
	}
	if err := e.create(paymentengine.Intent{}); err == nil {
		t.Error("Create of the zero intent must fail")
	}
	if _, err := e.store.Get(context.Background(), id); !errors.Is(err, paymentengine.ErrIntentNotFound) {
		t.Errorf("the refused intent was stored: err = %v", err)
	}
}

// A row this code could never have written (here: the database's expiry check dropped, then an
// expiry equal to the creation time) is reported as corrupt, not returned as an intent.
func TestGetOfAnUnreadableRowIsReportedCorrupt(t *testing.T) {
	e := newEnv(t)
	i := e.created(t, e.terms())
	ctx := context.Background()
	if _, err := e.db.admin.Exec(ctx, `ALTER TABLE core_payment_intents DROP CONSTRAINT core_payment_intents_expires_after_creation`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.admin.Exec(ctx, `UPDATE core_payment_intents SET expires_at = created_at WHERE id = $1`, i.ID().String()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Get(ctx, i.ID()); !errors.Is(err, paymentengine.ErrCorruptIntent) {
		t.Errorf("err = %v; want ErrCorruptIntent", err)
	}
}

// The route the caller holds decides the Go check; if it differs from the stored one, the
// database's state guard refuses and the store reports an illegal transition, not a raw error.
func TestMoveWithTheWrongRouteIsRefusedAsIllegal(t *testing.T) {
	e := newEnv(t)
	cur := e.created(t, e.crossTerms())
	for _, to := range []lifecycle.State{lifecycle.Authorized, lifecycle.Submitted, lifecycle.SourceChainConfirmed} {
		var err error
		if cur, err = e.store.Transition(context.Background(), cur, to, e.system, ""); err != nil {
			t.Fatal(err)
		}
	}
	// The same intent as a single-chain one: SOURCE_CHAIN_CONFIRMED -> VERIFIED is legal there.
	single := e.terms()
	forged, err := paymentengine.RestoreIntent(paymentengine.StoredIntent{ID: cur.ID(), Terms: single,
		State: cur.State(), CreatedAt: cur.CreatedAt(), UpdatedAt: cur.UpdatedAt()})
	if err != nil {
		t.Fatal(err)
	}
	if forged.Route() != lifecycle.SingleChain {
		t.Fatalf("the forged intent has route %s", forged.Route())
	}
	_, err = e.store.Transition(context.Background(), forged, lifecycle.Verified, e.system, "")
	if !errors.Is(err, lifecycle.ErrIllegalTransition) {
		t.Fatalf("err = %v; want lifecycle.ErrIllegalTransition", err)
	}
	if got := e.mustGet(t, cur.ID()); got.State() != lifecycle.SourceChainConfirmed || len(e.audit(t, cur.ID())) != 4 {
		t.Errorf("state %s, %d events: nothing may have been written", got.State(), len(e.audit(t, cur.ID())))
	}
}

// A panic inside a transaction rolls it back (the panic continues): the transaction's lock is
// released and nothing it wrote survives, rather than the connection going back to the pool
// still inside the transaction.
func TestPanicInATransactionRollsItBack(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const lockKey = 4710
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		_ = e.store.inTx(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockKey); err != nil {
				return err
			}
			panic("boom")
		})
	}()
	var got bool
	e.db.queryOne(t, `SELECT pg_try_advisory_lock($1)`, []any{lockKey}, &got)
	if !got {
		t.Error("the transaction that panicked still holds its lock: it was not rolled back")
	}
}
