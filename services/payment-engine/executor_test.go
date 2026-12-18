package paymentengine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain/mockchain"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
	"github.com/Astreus-J/orbitpay/services/payment-engine/signer"
)

var errCrash = errors.New("the process was killed")

// chaos kills the process at one chosen call to a dependency: the call number `at` (1-based, over
// every dependency together) either never happens (before) or happens and its answer is lost
// (after). at 0 only counts.
type chaos struct {
	mu    sync.Mutex
	n     int
	at    int
	after bool
	fired bool
}

func guard[T any](c *chaos, fn func() (T, error)) (T, error) {
	var zero T
	c.mu.Lock()
	c.n++
	hit := c.at != 0 && c.n == c.at
	if hit {
		c.fired = true
	}
	c.mu.Unlock()
	if hit && !c.after {
		return zero, errCrash
	}
	v, err := fn()
	if hit && c.after {
		return zero, errCrash
	}
	return v, err
}

func (c *chaos) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// --- dependencies, as test doubles ---

type scriptedPolicy struct {
	mu    sync.Mutex
	out   Outcome
	err   error
	calls int
}

func (p *scriptedPolicy) Decide(context.Context, Intent) (Decision, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return Decision{Outcome: p.out, Reason: "test"}, p.err
}

// mockSigner signs what the mock chain checks. It is the test's signer, not a real one.
type mockSigner struct {
	mu      sync.Mutex
	calls   int
	err     error
	account *chain.Account // answers as this account instead of the one asked for
	empty   bool           // answers with a signature that has no data
	onSign  func()
}

func (s *mockSigner) sign(req signer.Request) (chain.Signature, error) {
	s.mu.Lock()
	s.calls++
	err, account, hook := s.err, s.account, s.onSign
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err != nil {
		return chain.Signature{}, err
	}
	sum := sha256.Sum256(req.Payload)
	sig := mockchain.Sign(chain.Prepared{Hash: chain.TxHash(hex.EncodeToString(sum[:]))}, req.Account)
	if account != nil {
		sig.Account = *account
	}
	if s.empty {
		sig.Data = nil
	}
	return sig, nil
}

func (s *mockSigner) SignTransaction(_ context.Context, r signer.Request) (chain.Signature, error) {
	return s.sign(r)
}

func (s *mockSigner) SignAuthEntry(_ context.Context, r signer.Request) (chain.Signature, error) {
	return s.sign(r)
}

func (s *mockSigner) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

type memEvidence struct {
	mu   sync.Mutex
	subs map[kernel.ID]Submission
	obs  []Observation
	// failSub and failObs make the recorder fail.
	failSub, failObs error
}

func newMemEvidence() *memEvidence { return &memEvidence{subs: map[kernel.ID]Submission{}} }

func (m *memEvidence) RecordSubmission(_ context.Context, s Submission) (Submission, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failSub != nil {
		return Submission{}, m.failSub
	}
	if have, ok := m.subs[s.Intent]; ok {
		return have, nil
	}
	m.subs[s.Intent] = s
	return s, nil
}

func (m *memEvidence) Submission(_ context.Context, id kernel.ID) (Submission, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.subs[id]
	return s, ok, nil
}

func (m *memEvidence) RecordObservation(_ context.Context, o Observation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failObs != nil {
		return m.failObs
	}
	for _, have := range m.obs {
		if have.Intent == o.Intent && have.Kind == o.Kind && have.Hash == o.Hash {
			return nil
		}
	}
	m.obs = append(m.obs, o)
	return nil
}

func (m *memEvidence) kinds(id kernel.ID) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, o := range m.obs {
		if o.Intent == id {
			out = append(out, o.Kind)
		}
	}
	return out
}

// Wrappers that put every dependency call under the chaos.

type cPolicy struct {
	c *chaos
	PolicyDecider
}

func (p cPolicy) Decide(ctx context.Context, i Intent) (Decision, error) {
	return guard(p.c, func() (Decision, error) { return p.PolicyDecider.Decide(ctx, i) })
}

type cSigner struct {
	c *chaos
	signer.Signer
}

func (s cSigner) SignTransaction(ctx context.Context, r signer.Request) (chain.Signature, error) {
	return guard(s.c, func() (chain.Signature, error) { return s.Signer.SignTransaction(ctx, r) })
}

func (s cSigner) SignAuthEntry(ctx context.Context, r signer.Request) (chain.Signature, error) {
	return guard(s.c, func() (chain.Signature, error) { return s.Signer.SignAuthEntry(ctx, r) })
}

type cChain struct {
	c *chaos
	chain.Client
	// submitErr, when set, is what Submit answers instead of calling the chain.
	submitErr error
	// submitHash, when set, is the hash Submit answers with.
	submitHash chain.TxHash
	// prepareErr, when set, is what Prepare answers instead of calling the chain.
	prepareErr error
	// rejectAfterSend, when set, is what Submit answers after the chain took the transaction.
	rejectAfterSend error
	// afterSubmit, when set, runs once after a Submit reached the chain.
	afterSubmit func()
}

func (x *cChain) Prepare(ctx context.Context, r chain.PrepareRequest) (chain.Prepared, error) {
	return guard(x.c, func() (chain.Prepared, error) {
		if x.prepareErr != nil {
			return chain.Prepared{}, x.prepareErr
		}
		return x.Client.Prepare(ctx, r)
	})
}

func (x *cChain) Submit(ctx context.Context, s chain.Signed) (chain.TxHash, error) {
	return guard(x.c, func() (chain.TxHash, error) {
		if x.submitErr != nil {
			return "", x.submitErr
		}
		h, err := x.Client.Submit(ctx, s)
		if x.submitHash != "" {
			h = x.submitHash
		}
		if hook := x.afterSubmit; hook != nil {
			x.afterSubmit = nil
			hook()
		}
		if x.rejectAfterSend != nil {
			return "", x.rejectAfterSend
		}
		return h, err
	})
}

func (x *cChain) Get(ctx context.Context, h chain.TxHash) (chain.TxResult, error) {
	return guard(x.c, func() (chain.TxResult, error) { return x.Client.Get(ctx, h) })
}

func (x *cChain) Finality(ctx context.Context, h chain.TxHash) (chain.FinalityResult, error) {
	return guard(x.c, func() (chain.FinalityResult, error) { return x.Client.Finality(ctx, h) })
}

type cEvidence struct {
	c *chaos
	EvidenceRecorder
}

func (e cEvidence) RecordSubmission(ctx context.Context, s Submission) (Submission, error) {
	return guard(e.c, func() (Submission, error) { return e.EvidenceRecorder.RecordSubmission(ctx, s) })
}

func (e cEvidence) Submission(ctx context.Context, id kernel.ID) (Submission, bool, error) {
	type r struct {
		s  Submission
		ok bool
	}
	v, err := guard(e.c, func() (r, error) {
		s, ok, err := e.EvidenceRecorder.Submission(ctx, id)
		return r{s, ok}, err
	})
	return v.s, v.ok, err
}

func (e cEvidence) RecordObservation(ctx context.Context, o Observation) error {
	_, err := guard(e.c, func() (struct{}, error) { return struct{}{}, e.EvidenceRecorder.RecordObservation(ctx, o) })
	return err
}

// cStore also keeps the log of the moves that were made.
type cStore struct {
	c *chaos
	*memStore
	// beforeMove, when set, runs once before the next move: another run getting there first.
	beforeMove func()
	mu         sync.Mutex
	log        []lifecycle.State
	why        []string
}

func (s *cStore) Get(ctx context.Context, id kernel.ID) (Intent, error) {
	return guard(s.c, func() (Intent, error) { return s.memStore.Get(ctx, id) })
}

func (s *cStore) Transition(ctx context.Context, prev Intent, to lifecycle.State, by Actor, reason string) (Intent, error) {
	return guard(s.c, func() (Intent, error) {
		s.mu.Lock()
		hook := s.beforeMove
		s.beforeMove = nil
		s.mu.Unlock()
		if hook != nil {
			hook()
		}
		got, err := s.memStore.Transition(ctx, prev, to, by, reason)
		if err == nil {
			s.mu.Lock()
			s.log = append(s.log, to)
			s.why = append(s.why, reason)
			s.mu.Unlock()
		}
		return got, err
	})
}

func (s *cStore) moves() []lifecycle.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.log)
}

func (s *cStore) reasons() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.why)
}

// --- the rig ---

type rig struct {
	t      *testing.T
	f      *fixture
	chaos  *chaos
	mem    *memStore
	store  *cStore
	mock   *mockchain.Chain
	chain  *cChain
	ev     *memEvidence
	policy *scriptedPolicy
	sign   *mockSigner
	svc    *Service
	extra  []ProtocolAdapter
}

func newRig(t *testing.T, opts ...mockchain.Option) *rig {
	t.Helper()
	f := newFixture(t)
	ch := &chaos{}
	mem := newMemStore()
	mock, err := mockchain.New(kernel.StellarTestnet, []kernel.Asset{f.usdc}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if err := mock.Fund(chain.Account{Network: kernel.StellarTestnet, Address: alice}, f.money(f.usdc, "100")); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(mem, f.clock, &kernel.SequentialIDs{}, f.rules)
	if err != nil {
		t.Fatal(err)
	}
	return &rig{t: t, f: f, chaos: ch, mem: mem, store: &cStore{c: ch, memStore: mem}, mock: mock,
		chain: &cChain{c: ch, Client: mock}, ev: newMemEvidence(), policy: &scriptedPolicy{out: Approve},
		sign: &mockSigner{}, svc: svc}
}

// executor builds a fresh Executor, as a restarted process would.
func (r *rig) executor() *Executor {
	r.t.Helper()
	e, err := NewExecutor(Deps{
		Store: r.store, Policy: cPolicy{r.chaos, r.policy}, Signer: cSigner{r.chaos, r.sign},
		Chains:    map[kernel.Network]chain.Client{kernel.StellarTestnet: r.chain},
		Protocols: r.extra, Evidence: cEvidence{r.chaos, r.ev}, Clock: r.f.clock,
	})
	if err != nil {
		r.t.Fatal(err)
	}
	return e
}

func (r *rig) newIntent() Intent {
	r.t.Helper()
	return r.intentFor(r.f.terms())
}

func (r *rig) intentFor(t Terms) Intent {
	r.t.Helper()
	i, _, err := r.svc.CreateIntent(bg, newKey(), t)
	if err != nil {
		r.t.Fatal(err)
	}
	return i
}

// advanceTo closes ledgers until the chain is at the ledger.
func (r *rig) advanceTo(ledger uint64) {
	r.t.Helper()
	if now := r.mock.Ledger(); ledger > now {
		r.mock.Advance(int(ledger - now)) //nolint:gosec // a few ledgers in a test
	}
}

func (r *rig) run(id kernel.ID) (RunResult, error) { return r.executor().Run(bg, id) }

func (r *rig) mustRun(id kernel.ID) RunResult {
	r.t.Helper()
	res, err := r.run(id)
	if err != nil {
		r.t.Fatalf("Run: %v", err)
	}
	return res
}

func (r *rig) balance(addr string) int64 {
	r.t.Helper()
	m, err := r.mock.Balance(bg, chain.Account{Network: kernel.StellarTestnet, Address: addr}, r.f.usdc)
	if errors.Is(err, chain.ErrAccountNotFound) {
		return 0 // nobody has paid it yet
	}
	if err != nil {
		r.t.Fatal(err)
	}
	return m.Amount()
}

func (r *rig) state(id kernel.ID) lifecycle.State {
	r.t.Helper()
	i, err := r.mem.Get(bg, id)
	if err != nil {
		r.t.Fatal(err)
	}
	return i.State()
}

var bg = context.Background()

// ten is the payment of the fixture's terms, in the asset's smallest unit.
const ten = 100_000_000

func sameMoves(t *testing.T, got []lifecycle.State, want ...lifecycle.State) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("moves = %v; want %v", got, want)
	}
}

// --- the happy path ---

func TestAFullRunEndsInTheExpectedStateSequence(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()

	res := r.mustRun(in.ID())
	if res.Wait != WaitChain || res.Intent.State() != lifecycle.Submitted {
		t.Fatalf("first run: %v, wait %q; want SUBMITTED waiting for the chain", res.Intent.State(), res.Wait)
	}
	if r.balance(bob) != 0 {
		t.Error("the payee was paid before a ledger closed")
	}
	r.mock.Close()
	res = r.mustRun(in.ID())
	if res.Wait != WaitNone || res.Intent.State() != lifecycle.SourceChainConfirmed {
		t.Fatalf("second run: %v, wait %q", res.Intent.State(), res.Wait)
	}
	sameMoves(t, r.store.moves(), lifecycle.Authorized, lifecycle.Submitted, lifecycle.SourceChainConfirmed)
	if got := r.store.reasons(); !slices.Equal(got, []string{ReasonPolicyApproved, ReasonSubmitted, ReasonChainConfirmed}) {
		t.Errorf("reasons = %v", got)
	}
	if r.balance(bob) != ten || r.balance(alice) != 100_000_000_0-ten {
		t.Errorf("balances: payee %d, payer %d", r.balance(bob), r.balance(alice))
	}
	if got := r.ev.kinds(in.ID()); !slices.Equal(got, []string{ObservationChainResult}) {
		t.Errorf("evidence = %v", got)
	}
	if r.sign.count() != 1 || r.policy.calls != 1 {
		t.Errorf("signed %d times, asked the policy %d times", r.sign.count(), r.policy.calls)
	}

	// The executor stops where settlement takes over; it never verifies.
	again := r.mustRun(in.ID())
	if again.Intent.State() != lifecycle.SourceChainConfirmed || len(r.store.moves()) != 3 {
		t.Errorf("a run after the end moved the intent: %v", r.store.moves())
	}
}

func TestARunWaitsForFinalityBeforeConfirming(t *testing.T) {
	r := newRig(t, mockchain.WithConfirmations(3))
	in := r.newIntent()
	r.mustRun(in.ID())
	r.mock.Close()
	if res := r.mustRun(in.ID()); res.Wait != WaitChain || res.Intent.State() != lifecycle.Submitted {
		t.Fatalf("included but not final: %v, wait %q", res.Intent.State(), res.Wait)
	}
	r.mock.Advance(3)
	if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.SourceChainConfirmed {
		t.Fatalf("final: %v", res.Intent.State())
	}
}

// --- authorization ---

func TestAPolicyBlockEndsInFailedWithoutAskingForASignature(t *testing.T) {
	r := newRig(t)
	r.policy.out = Block
	in := r.newIntent()
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Failed || res.Wait != WaitNone {
		t.Fatalf("state %v, wait %q", res.Intent.State(), res.Wait)
	}
	if r.sign.count() != 0 || r.mock.Calls(mockchain.OpPrepare) != 0 || r.mock.Calls(mockchain.OpSubmit) != 0 {
		t.Errorf("a blocked payment reached the signer (%d) or the chain (prepare %d, submit %d)", r.sign.count(), r.mock.Calls(mockchain.OpPrepare), r.mock.Calls(mockchain.OpSubmit))
	}
	if _, ok, _ := r.ev.Submission(bg, in.ID()); ok {
		t.Error("a submission was recorded")
	}
	if got := r.store.reasons(); !slices.Equal(got, []string{ReasonPolicyBlocked}) {
		t.Errorf("reasons = %v", got)
	}
}

func TestAPolicyReviewHoldsTheIntentWhereItIs(t *testing.T) {
	r := newRig(t)
	r.policy.out = Review
	in := r.newIntent()
	res := r.mustRun(in.ID())
	if res.Wait != WaitReview || res.Intent.State() != lifecycle.Requested || len(r.store.moves()) != 0 || r.sign.count() != 0 {
		t.Errorf("state %v, wait %q, moves %v, signed %d", res.Intent.State(), res.Wait, r.store.moves(), r.sign.count())
	}
}

func TestAPolicyThatCannotAnswerNeverApproves(t *testing.T) {
	for name, c := range map[string]struct {
		out  Outcome
		err  error
		want error
	}{
		"an error":                  {Approve, errors.New("policy engine down"), nil},
		"an outcome nobody defined": {Outcome("maybe"), nil, ErrInvalidDecision},
		"no outcome":                {Outcome(""), nil, ErrInvalidDecision},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.policy.out, r.policy.err = c.out, c.err
			in := r.newIntent()
			_, err := r.run(in.ID())
			if err == nil || c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("err = %v", err)
			}
			if r.state(in.ID()) != lifecycle.Requested || r.sign.count() != 0 {
				t.Errorf("state %v, signed %d", r.state(in.ID()), r.sign.count())
			}
		})
	}
}

func TestAnExpiredIntentFailsBeforeTheCostOfAskingAnyone(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	r.f.clock.Advance(2 * time.Hour)
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Failed || r.policy.calls != 0 || r.sign.count() != 0 {
		t.Errorf("state %v, policy asked %d times, signed %d", res.Intent.State(), r.policy.calls, r.sign.count())
	}
	if got := r.store.reasons(); !slices.Equal(got, []string{ReasonExpired}) {
		t.Errorf("reasons = %v", got)
	}
}

func TestAnIntentThatExpiresBeforeItWasSignedFailsAndNothingIsSent(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	// Authorized, then the process dies before anything is built.
	r.chaos.at, r.chaos.after = 4, false // read, policy, move, then the read of the submission
	if _, err := r.run(in.ID()); !errors.Is(err, errCrash) {
		t.Fatalf("err = %v", err)
	}
	r.chaos.at = 0
	if r.state(in.ID()) != lifecycle.Authorized {
		t.Fatalf("state = %v; the crash was meant to come after the authorization", r.state(in.ID()))
	}
	r.f.clock.Advance(2 * time.Hour)
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Failed || r.sign.count() != 0 || r.mock.Calls(mockchain.OpSubmit) != 0 {
		t.Errorf("state %v, signed %d, submitted %d", res.Intent.State(), r.sign.count(), r.mock.Calls(mockchain.OpSubmit))
	}
}

// --- protocols ---

type refusingProtocol struct {
	kind ProtocolKind
	err  error
}

func (p refusingProtocol) Kind() ProtocolKind                  { return p.kind }
func (p refusingProtocol) Check(context.Context, Intent) error { return p.err }

func x402Terms(f *fixture) Terms {
	t := f.terms()
	t.Protocol = ProtocolContext{Kind: ProtocolX402, Reference: "requirement-digest"}
	return t
}

func TestAProtocolThatRefusesStopsThePaymentBeforeASignature(t *testing.T) {
	r := newRig(t)
	r.extra = []ProtocolAdapter{refusingProtocol{ProtocolX402, ErrProtocolRefused}}
	in := r.intentFor(x402Terms(r.f))
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Failed || r.sign.count() != 0 || r.mock.Calls(mockchain.OpPrepare) != 0 {
		t.Errorf("state %v, signed %d", res.Intent.State(), r.sign.count())
	}
	if got := r.store.reasons(); !slices.Equal(got, []string{ReasonPolicyApproved, ReasonProtocolRefused}) {
		t.Errorf("reasons = %v", got)
	}
}

func TestAProtocolThatCannotAnswerLeavesTheIntentAlone(t *testing.T) {
	r := newRig(t)
	r.extra = []ProtocolAdapter{refusingProtocol{ProtocolX402, errors.New("facilitator unreachable")}}
	in := r.intentFor(x402Terms(r.f))
	if _, err := r.run(in.ID()); err == nil || errors.Is(err, ErrProtocolRefused) {
		t.Fatalf("err = %v", err)
	}
	if r.state(in.ID()) != lifecycle.Authorized || r.sign.count() != 0 {
		t.Errorf("state %v, signed %d", r.state(in.ID()), r.sign.count())
	}
}

func TestAnIntentWhoseProtocolHasNoAdapterIsLeftAlone(t *testing.T) {
	r := newRig(t)
	in := r.intentFor(x402Terms(r.f))
	if _, err := r.run(in.ID()); !errors.Is(err, ErrNoProtocolAdapter) {
		t.Fatalf("err = %v", err)
	}
	if r.state(in.ID()) != lifecycle.Authorized || r.sign.count() != 0 {
		t.Errorf("state %v, signed %d", r.state(in.ID()), r.sign.count())
	}
}

// --- preparing and signing ---

func TestPreparationThatTheChainWillNotDoEndsInFailed(t *testing.T) {
	r := newRig(t)
	t1 := r.f.terms()
	t1.Payer = AccountRef{Network: kernel.StellarTestnet, Address: "GCCCCCCCCCCC"} // no such account
	in := r.intentFor(t1)
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Failed || r.sign.count() != 0 {
		t.Errorf("state %v, signed %d", res.Intent.State(), r.sign.count())
	}
	if got := r.store.reasons(); !slices.Equal(got, []string{ReasonPolicyApproved, ReasonPrepareFailed}) {
		t.Errorf("reasons = %v", got)
	}
}

func TestAChainThatIsDownDuringPreparationIsRetriedNotFailed(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	r.mock.Inject(mockchain.OpPrepare, mockchain.Fault{Kind: mockchain.Drop})
	if _, err := r.run(in.ID()); !errors.Is(err, chain.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if r.state(in.ID()) != lifecycle.Authorized || r.sign.count() != 0 {
		t.Fatalf("state %v, signed %d", r.state(in.ID()), r.sign.count())
	}
	if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.Submitted {
		t.Errorf("the retry ended in %v", res.Intent.State())
	}
}

func TestASignerThatRefusesEndsInFailedAndNothingIsRecorded(t *testing.T) {
	for name, err := range map[string]error{"refused": signer.ErrRefused, "unknown account": signer.ErrUnknownAccount} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.sign.err = err
			in := r.newIntent()
			res := r.mustRun(in.ID())
			if res.Intent.State() != lifecycle.Failed {
				t.Fatalf("state %v", res.Intent.State())
			}
			if _, ok, _ := r.ev.Submission(bg, in.ID()); ok || r.mock.Calls(mockchain.OpSubmit) != 0 {
				t.Error("something was recorded or sent")
			}
			if got := r.store.reasons(); got[len(got)-1] != ReasonSignerRefused {
				t.Errorf("reasons = %v", got)
			}
		})
	}
}

func TestASignerThatCannotBeReachedIsRetriedNotFailed(t *testing.T) {
	r := newRig(t)
	r.sign.err = signer.ErrUnavailable
	in := r.newIntent()
	if _, err := r.run(in.ID()); !errors.Is(err, signer.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if r.state(in.ID()) != lifecycle.Authorized {
		t.Fatalf("state %v", r.state(in.ID()))
	}
	r.sign.err = nil
	if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.Submitted {
		t.Errorf("state %v", res.Intent.State())
	}
}

func TestASignatureFromAnotherAccountIsNotAcceptedAsTheRequiredOne(t *testing.T) {
	r := newRig(t)
	other := chain.Account{Network: kernel.StellarTestnet, Address: bob}
	r.sign.account = &other
	in := r.newIntent()
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Failed || r.mock.Calls(mockchain.OpSubmit) != 0 {
		t.Errorf("state %v, submitted %d", res.Intent.State(), r.mock.Calls(mockchain.OpSubmit))
	}
}

// --- submitting ---

func TestARejectedSubmissionEndsInFailed(t *testing.T) {
	r := newRig(t, mockchain.WithValidity(1))
	// The window closes while the signer is thinking.
	r.sign.onSign = func() { r.mock.Advance(3) }
	in := r.newIntent()
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Failed {
		t.Fatalf("state %v", res.Intent.State())
	}
	if got := r.store.reasons(); got[len(got)-1] != ReasonSubmitRejected {
		t.Errorf("reasons = %v", got)
	}
	if r.balance(bob) != 0 {
		t.Error("the payee was paid")
	}
}

func TestAnAmbiguousSubmissionIsSubmittedNotFailedAndIsResolvedByReadingTheHash(t *testing.T) {
	t.Run("it landed", func(t *testing.T) {
		r := newRig(t)
		r.mock.Inject(mockchain.OpSubmit, mockchain.Fault{Kind: mockchain.LoseResponse})
		in := r.newIntent()
		res := r.mustRun(in.ID())
		if res.Intent.State() != lifecycle.Submitted || res.Wait != WaitChain {
			t.Fatalf("state %v, wait %q", res.Intent.State(), res.Wait)
		}
		if got := r.ev.kinds(in.ID()); !slices.Equal(got, []string{ObservationSubmitAmbiguous}) {
			t.Errorf("evidence = %v", got)
		}
		r.mock.Close()
		if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.SourceChainConfirmed {
			t.Fatalf("state %v", res.Intent.State())
		}
		if r.balance(bob) != ten || r.mock.Calls(mockchain.OpPrepare) != 1 {
			t.Errorf("payee %d, prepared %d times", r.balance(bob), r.mock.Calls(mockchain.OpPrepare))
		}
		sameMoves(t, r.store.moves(), lifecycle.Authorized, lifecycle.Submitted, lifecycle.SourceChainConfirmed)
	})
	t.Run("it never reached the chain, and the window closes", func(t *testing.T) {
		r := newRig(t)
		r.mock.Inject(mockchain.OpSubmit, mockchain.Fault{Kind: mockchain.Drop})
		in := r.newIntent()
		if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.Submitted {
			t.Fatalf("state %v", res.Intent.State())
		}
		// While the window is open, not found is not proof of anything.
		r.mock.Close()
		if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.Submitted || res.Wait != WaitChain {
			t.Fatalf("inside the window: %v, wait %q", res.Intent.State(), res.Wait)
		}
		r.mock.Advance(20)
		res := r.mustRun(in.ID())
		if res.Intent.State() != lifecycle.Failed {
			t.Fatalf("after the window: %v", res.Intent.State())
		}
		if got := r.ev.kinds(in.ID()); !slices.Equal(got, []string{ObservationSubmitAmbiguous, ObservationNotIncluded}) {
			t.Errorf("evidence = %v", got)
		}
		if r.balance(bob) != 0 {
			t.Error("the payee was paid")
		}
	})
}

func TestADuplicatedSubmissionIsStillOnePayment(t *testing.T) {
	r := newRig(t)
	r.mock.Inject(mockchain.OpSubmit, mockchain.Fault{Kind: mockchain.Duplicate})
	in := r.newIntent()
	r.mustRun(in.ID())
	r.mock.Close()
	r.mustRun(in.ID())
	if r.balance(bob) != ten {
		t.Errorf("payee %d", r.balance(bob))
	}
}

func TestASubmissionThatWasRecordedIsSentAsItIsAndNothingIsRebuilt(t *testing.T) {
	// Kill the process at each call in turn until it dies with the submission recorded and not yet
	// sent: the one point where a restart must send what was recorded.
	for at := 1; at < 40; at++ {
		r := newRig(t)
		in := r.newIntent()
		r.chaos.at, r.chaos.after = at, true
		if _, err := r.run(in.ID()); !errors.Is(err, errCrash) {
			t.Fatalf("no crash at call %d: %v", at, err)
		}
		recorded, ok, _ := r.ev.Submission(bg, in.ID())
		if !ok || r.mock.Calls(mockchain.OpSubmit) != 0 {
			continue
		}
		r.chaos.at = 0
		preps, signs := r.mock.Calls(mockchain.OpPrepare), r.sign.count()
		if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.Submitted {
			t.Fatalf("state %v", res.Intent.State())
		}
		if r.mock.Calls(mockchain.OpPrepare) != preps || r.sign.count() != signs {
			t.Error("the transaction was built or signed again")
		}
		r.mock.Close()
		if got, err := r.mock.Get(bg, recorded.Hash); err != nil || got.Status != chain.StatusSucceeded {
			t.Errorf("the recorded transaction is not the one on the chain: %+v, %v", got, err)
		}
		return
	}
	t.Fatal("never saw a submission recorded and not sent")
}

func TestASubmitAnswerForAnotherTransactionIsNotTrusted(t *testing.T) {
	r := newRig(t)
	r.chain.submitHash = "0000"
	in := r.newIntent()
	if _, err := r.run(in.ID()); !errors.Is(err, ErrInconsistent) {
		t.Fatalf("err = %v", err)
	}
	if r.state(in.ID()) != lifecycle.Authorized {
		t.Errorf("state %v", r.state(in.ID()))
	}
}

func TestASubmittedIntentWithNoRecordedSubmissionIsReportedNotGuessed(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	if _, err := r.mem.Transition(bg, in, lifecycle.Authorized, r.executor().actor, ""); err != nil {
		t.Fatal(err)
	}
	cur, _ := r.mem.Get(bg, in.ID())
	if _, err := r.mem.Transition(bg, cur, lifecycle.Submitted, r.executor().actor, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.run(in.ID()); !errors.Is(err, ErrInconsistent) {
		t.Fatalf("err = %v", err)
	}
}

// --- tracking ---

func TestAPaymentThatFailedOnTheChainEndsInFailed(t *testing.T) {
	r := newRig(t)
	// Two payments of 10 from an account that has 15: both prepare, only one can be applied.
	if err := r.mock.Fund(chain.Account{Network: kernel.StellarTestnet, Address: "GDDDDDDDDDDD"}, r.f.money(r.f.usdc, "15")); err != nil {
		t.Fatal(err)
	}
	tt := r.f.terms()
	tt.Payer = AccountRef{Network: kernel.StellarTestnet, Address: "GDDDDDDDDDDD"}
	a, b := r.intentFor(tt), r.intentFor(tt)
	r.mustRun(a.ID())
	r.mustRun(b.ID())
	r.mock.Close()
	ra, rb := r.mustRun(a.ID()), r.mustRun(b.ID())
	states := []lifecycle.State{ra.Intent.State(), rb.Intent.State()}
	slices.Sort(states)
	if !slices.Equal(states, []lifecycle.State{lifecycle.Failed, lifecycle.SourceChainConfirmed}) {
		t.Fatalf("states = %v", states)
	}
	failed := a.ID()
	if ra.Intent.State() != lifecycle.Failed {
		failed = b.ID()
	}
	if got := r.ev.kinds(failed); !slices.Contains(got, ObservationChainFailed) {
		t.Errorf("evidence = %v", got)
	}
}

func TestASuccessThatIsNotThePaymentAskedForIsNotBelieved(t *testing.T) {
	lies := map[string]func(chain.TxResult) chain.TxResult{
		"another payee":  func(r chain.TxResult) chain.TxResult { r.Payee.Address = "GCCCCCCCCCCC"; return r },
		"another payer":  func(r chain.TxResult) chain.TxResult { r.Source.Address = "GCCCCCCCCCCC"; return r },
		"another amount": func(r chain.TxResult) chain.TxResult { r.Amount = mustMoney(t, r.Amount.Asset(), 1); return r },
		"a reference":    func(r chain.TxResult) chain.TxResult { r.Reference = "x"; return r },
		"no facts": func(r chain.TxResult) chain.TxResult {
			r.Payee, r.Source, r.Amount = chain.Account{}, chain.Account{}, kernel.Money{}
			return r
		},
	}
	for name, lie := range lies {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.mock.Inject(mockchain.OpGet, mockchain.Fault{Kind: mockchain.WrongResult, Times: -1, LieTx: lie})
			in := r.newIntent()
			r.mustRun(in.ID())
			r.mock.Close()
			res := r.mustRun(in.ID())
			if res.Intent.State() != lifecycle.Failed {
				t.Fatalf("state %v", res.Intent.State())
			}
			if got := r.ev.kinds(in.ID()); !slices.Contains(got, ObservationResultMismatch) {
				t.Errorf("evidence = %v", got)
			}
			if got := r.store.reasons(); got[len(got)-1] != ReasonResultMismatch {
				t.Errorf("reasons = %v", got)
			}
		})
	}
}

func mustMoney(t *testing.T, a kernel.Asset, v int64) kernel.Money {
	t.Helper()
	m, err := kernel.NewMoney(a, v)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAChainThatIsDownWhileTrackingLeavesTheIntentSubmitted(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	r.mustRun(in.ID())
	r.mock.Close()
	r.mock.Inject(mockchain.OpGet, mockchain.Fault{Kind: mockchain.Drop})
	if _, err := r.run(in.ID()); !errors.Is(err, chain.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if r.state(in.ID()) != lifecycle.Submitted {
		t.Fatalf("state %v", r.state(in.ID()))
	}
	if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.SourceChainConfirmed {
		t.Errorf("state %v", res.Intent.State())
	}
}

func TestTheExecutorNeverMovesAnIntentPastTheSourceChain(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	r.mustRun(in.ID())
	r.mock.Close()
	r.mustRun(in.ID())
	for _, s := range r.store.moves() {
		if s == lifecycle.Verified {
			t.Error("the executor verified a payment")
		}
	}
}

// --- other intents and wiring ---

func TestAnIntentThatIsAlreadyEndedIsNotTouched(t *testing.T) {
	r := newRig(t)
	r.policy.out = Block
	in := r.newIntent()
	r.mustRun(in.ID())
	before := r.chaos.calls()
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Failed || len(r.store.moves()) != 1 {
		t.Errorf("state %v, moves %v", res.Intent.State(), r.store.moves())
	}
	if r.chaos.calls() != before+1 { // the read of the intent
		t.Errorf("a finished intent caused %d dependency calls", r.chaos.calls()-before)
	}
}

func TestACrossChainIntentIsNotDriven(t *testing.T) {
	r := newRig(t)
	in := r.intentFor(r.f.crossTerms())
	if _, err := r.run(in.ID()); !errors.Is(err, ErrCrossChainNotDriven) {
		t.Fatalf("err = %v", err)
	}
	if r.state(in.ID()) != lifecycle.Requested || r.policy.calls != 0 {
		t.Errorf("state %v, policy asked %d times", r.state(in.ID()), r.policy.calls)
	}
}

func TestAnUnknownIntentIsNotFound(t *testing.T) {
	r := newRig(t)
	id, _ := (&kernel.SequentialIDs{}).NewID(kernel.PrefixPaymentIntent)
	if _, err := r.run(id); !errors.Is(err, ErrIntentNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestAnIntentOnANetworkWithNoChainClientIsLeftAlone(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	e, err := NewExecutor(Deps{Store: r.store, Policy: r.policy, Signer: r.sign, Evidence: r.ev, Clock: r.f.clock,
		Chains: map[kernel.Network]chain.Client{evmTestnet: r.chain}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Run(bg, in.ID()); !errors.Is(err, ErrNoChain) {
		t.Fatalf("err = %v", err)
	}
	if r.state(in.ID()) != lifecycle.Authorized || r.sign.count() != 0 {
		t.Errorf("state %v", r.state(in.ID()))
	}
}

func TestACancelledContextStopsTheRun(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := r.executor().Run(ctx, in.ID()); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if r.state(in.ID()) != lifecycle.Requested {
		t.Errorf("state %v", r.state(in.ID()))
	}
}

func TestNewExecutorChecksItsDependencies(t *testing.T) {
	r := newRig(t)
	good := Deps{Store: r.store, Policy: r.policy, Signer: r.sign, Evidence: r.ev, Clock: r.f.clock,
		Chains: map[kernel.Network]chain.Client{kernel.StellarTestnet: r.chain}}
	if _, err := NewExecutor(good); err != nil {
		t.Fatal(err)
	}
	for name, mod := range map[string]func(*Deps){
		"no store":           func(d *Deps) { d.Store = nil },
		"no policy":          func(d *Deps) { d.Policy = nil },
		"no signer":          func(d *Deps) { d.Signer = nil },
		"no evidence":        func(d *Deps) { d.Evidence = nil },
		"no clock":           func(d *Deps) { d.Clock = nil },
		"no chains":          func(d *Deps) { d.Chains = nil },
		"a nil chain":        func(d *Deps) { d.Chains = map[kernel.Network]chain.Client{kernel.StellarTestnet: nil} },
		"an invalid network": func(d *Deps) { d.Chains = map[kernel.Network]chain.Client{"": r.chain} },
		"a nil adapter":      func(d *Deps) { d.Protocols = []ProtocolAdapter{nil} },
		"two for one kind":   func(d *Deps) { d.Protocols = []ProtocolAdapter{DirectProtocol{}, DirectProtocol{}} },
	} {
		d := good
		mod(&d)
		if _, err := NewExecutor(d); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// --- concurrency and crashes ---

func TestRunsThatRaceForOneIntentPayOnce(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.run(in.ID()); err != nil {
				t.Errorf("Run: %v", err)
			}
		}()
	}
	wg.Wait()
	r.mock.Close()
	r.mustRun(in.ID())
	if r.balance(bob) != ten {
		t.Errorf("payee %d: the payment was made %d times", r.balance(bob), r.balance(bob)/ten)
	}
	if len(r.ev.subs) != 1 {
		t.Errorf("%d submissions recorded", len(r.ev.subs))
	}
	sameMoves(t, r.store.moves(), lifecycle.Authorized, lifecycle.Submitted, lifecycle.SourceChainConfirmed)
}

// drive runs the intent the way a supervisor would: a fresh executor each time (a restarted
// process), closing a ledger whenever the chain is what it waits for.
func (r *rig) drive(id kernel.ID) Intent {
	r.t.Helper()
	for range 40 {
		res, err := r.run(id)
		switch {
		case err != nil && errors.Is(err, errCrash):
			continue
		case err != nil:
			r.t.Fatalf("Run: %v", err)
		case res.Wait == WaitChain:
			r.mock.Close()
		default:
			return res.Intent
		}
	}
	r.t.Fatal("the intent never settled")
	return Intent{}
}

func TestKillingTheProcessAtAnyPointNeverDuplicatesOrLosesThePayment(t *testing.T) {
	// How many dependency calls does a clean run make?
	clean := newRig(t)
	clean.drive(clean.newIntent().ID())
	total := clean.chaos.calls()
	if total < 10 {
		t.Fatalf("a clean run made only %d calls", total)
	}
	killed := 0
	for at := 1; at <= total; at++ {
		for _, after := range []bool{false, true} {
			r := newRig(t)
			in := r.newIntent()
			r.chaos.at, r.chaos.after = at, after
			got := r.drive(in.ID())
			if r.chaos.fired {
				killed++
			}
			if got.State() != lifecycle.SourceChainConfirmed {
				t.Fatalf("killed at call %d (after=%v): ended in %v", at, after, got.State())
			}
			if r.balance(bob) != ten || r.balance(alice) != 1_000_000_000-ten {
				t.Fatalf("killed at call %d (after=%v): payee %d, payer %d", at, after, r.balance(bob), r.balance(alice))
			}
			if len(r.ev.subs) != 1 {
				t.Fatalf("killed at call %d (after=%v): %d submissions recorded", at, after, len(r.ev.subs))
			}
			if !slices.Equal(r.store.moves(), []lifecycle.State{lifecycle.Authorized, lifecycle.Submitted, lifecycle.SourceChainConfirmed}) {
				t.Fatalf("killed at call %d (after=%v): moves %v", at, after, r.store.moves())
			}
		}
	}
	if killed != 2*total {
		t.Errorf("only %d of %d kill points were reached", killed, 2*total)
	}
}

func TestARunThatLosesTheRaceCarriesOnFromTheWinnersState(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	// Another run authorizes the intent between this run's read and its move.
	r.store.beforeMove = func() {
		if _, err := r.mem.Transition(bg, in, lifecycle.Authorized, r.executor().actor, ReasonPolicyApproved); err != nil {
			t.Error(err)
		}
	}
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Submitted {
		t.Fatalf("state %v", res.Intent.State())
	}
	// The loser did not move it a second time.
	sameMoves(t, r.store.moves(), lifecycle.Submitted)
}

func TestARecordedSubmissionThatIsNotThisIntentsIsNotSent(t *testing.T) {
	good := func(in Intent) Submission {
		return Submission{Intent: in.ID(), Network: kernel.StellarTestnet, Hash: "abc", ValidUntil: 5, Signed: chain.Signed{Payload: []byte("x")}}
	}
	ids := &kernel.SequentialIDs{}
	_, _ = ids.NewID(kernel.PrefixPaymentIntent) // the rig's first intent has this one
	other, _ := ids.NewID(kernel.PrefixPaymentIntent)
	for name, mod := range map[string]func(*Submission){
		"another intent":  func(s *Submission) { s.Intent = other },
		"no hash":         func(s *Submission) { s.Hash = "" },
		"no payload":      func(s *Submission) { s.Signed.Payload = nil },
		"another network": func(s *Submission) { s.Network = evmTestnet },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			in := r.newIntent()
			s := good(in)
			mod(&s)
			r.ev.subs[in.ID()] = s
			if _, err := r.run(in.ID()); !errors.Is(err, ErrInconsistent) {
				t.Fatalf("err = %v", err)
			}
			if r.mock.Calls(mockchain.OpSubmit) != 0 {
				t.Error("it was sent")
			}
		})
	}
}

func TestEvidenceThatCannotBeKeptStopsTheStepBeforeItActs(t *testing.T) {
	t.Run("the submission", func(t *testing.T) {
		r := newRig(t)
		r.ev.failSub = errors.New("disk full")
		in := r.newIntent()
		if _, err := r.run(in.ID()); err == nil {
			t.Fatal("no error")
		}
		if r.mock.Calls(mockchain.OpSubmit) != 0 || r.state(in.ID()) != lifecycle.Authorized {
			t.Errorf("submitted %d times, state %v: a transaction must be recorded before it is sent", r.mock.Calls(mockchain.OpSubmit), r.state(in.ID()))
		}
	})
	t.Run("an observation", func(t *testing.T) {
		r := newRig(t)
		in := r.newIntent()
		r.mustRun(in.ID())
		r.mock.Close()
		r.ev.failObs = errors.New("disk full")
		if _, err := r.run(in.ID()); err == nil {
			t.Fatal("no error")
		}
		if r.state(in.ID()) != lifecycle.Submitted {
			t.Errorf("state %v: the intent moved without its evidence", r.state(in.ID()))
		}
	})
	t.Run("an observation of a failure", func(t *testing.T) {
		r := newRig(t)
		r.mock.Inject(mockchain.OpGet, mockchain.Fault{Kind: mockchain.WrongResult, Times: -1,
			LieTx: func(x chain.TxResult) chain.TxResult { x.Payee.Address = "GCCCCCCCCCCC"; return x }})
		in := r.newIntent()
		r.mustRun(in.ID())
		r.mock.Close()
		r.ev.failObs = errors.New("disk full")
		if _, err := r.run(in.ID()); err == nil || r.state(in.ID()) != lifecycle.Submitted {
			t.Errorf("err = %v, state %v", err, r.state(in.ID()))
		}
	})
}

func TestAChainThatAnswersForAnotherTransactionOrInventsAStatusIsNotTrusted(t *testing.T) {
	for name, lie := range map[string]func(chain.TxResult) chain.TxResult{
		"another hash":    func(x chain.TxResult) chain.TxResult { x.Hash = "other"; return x },
		"a made-up state": func(x chain.TxResult) chain.TxResult { x.Status = "settled"; return x },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			in := r.newIntent()
			r.mustRun(in.ID())
			r.mock.Close()
			r.mock.Inject(mockchain.OpGet, mockchain.Fault{Kind: mockchain.WrongResult, Times: -1, LieTx: lie})
			if _, err := r.run(in.ID()); !errors.Is(err, ErrInconsistent) {
				t.Fatalf("err = %v", err)
			}
			if r.state(in.ID()) != lifecycle.Submitted {
				t.Errorf("state %v", r.state(in.ID()))
			}
		})
	}
}

func TestEveryWayAChainRefusesToPrepareEndsInFailedExceptBeingDown(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		failed bool
	}{
		"simulation failed": {chain.ErrSimulationFailed, true},
		"invalid request":   {chain.ErrInvalidRequest, true},
		"unsupported asset": {chain.ErrUnsupportedAsset, true},
		"account not found": {chain.ErrAccountNotFound, true},
		"unavailable":       {chain.ErrUnavailable, false},
		"something else":    {errors.New("boom"), false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.chain.prepareErr = c.err
			in := r.newIntent()
			res, err := r.run(in.ID())
			if c.failed && (err != nil || res.Intent.State() != lifecycle.Failed) || !c.failed && (err == nil || r.state(in.ID()) != lifecycle.Authorized) {
				t.Errorf("state %v, err %v", r.state(in.ID()), err)
			}
		})
	}
}

func TestAPreparedTransactionThatCannotBeSignedOrSentEndsInFailed(t *testing.T) {
	for name, lie := range map[string]func(chain.Prepared) chain.Prepared{
		"no hash":         func(p chain.Prepared) chain.Prepared { p.Hash = ""; return p },
		"no payload":      func(p chain.Prepared) chain.Prepared { p.Payload = nil; return p },
		"no window":       func(p chain.Prepared) chain.Prepared { p.ValidUntil = 0; return p },
		"nobody to sign":  func(p chain.Prepared) chain.Prepared { p.Requirements = nil; return p },
		"an unknown kind": func(p chain.Prepared) chain.Prepared { p.Requirements[0].Kind = "telepathy"; return p },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.mock.Inject(mockchain.OpPrepare, mockchain.Fault{Kind: mockchain.WrongResult, LiePrepared: lie})
			in := r.newIntent()
			res := r.mustRun(in.ID())
			if res.Intent.State() != lifecycle.Failed || r.sign.count() != 0 || r.mock.Calls(mockchain.OpSubmit) != 0 {
				t.Errorf("state %v, signed %d, submitted %d", res.Intent.State(), r.sign.count(), r.mock.Calls(mockchain.OpSubmit))
			}
		})
	}
}

func TestASignatureWithNoDataIsNotASignature(t *testing.T) {
	r := newRig(t)
	r.sign.empty = true
	in := r.newIntent()
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Failed || r.mock.Calls(mockchain.OpSubmit) != 0 {
		t.Errorf("state %v, submitted %d", res.Intent.State(), r.mock.Calls(mockchain.OpSubmit))
	}
}

func TestAWindowIsClosedOnlyOnceTheChainIsPastItsLastLedger(t *testing.T) {
	r := newRig(t) // a transaction is valid for 10 ledgers after the one it was prepared in
	r.mock.Inject(mockchain.OpSubmit, mockchain.Fault{Kind: mockchain.Drop})
	in := r.newIntent()
	r.mustRun(in.ID())
	sub, _, _ := r.ev.Submission(bg, in.ID())
	r.advanceTo(sub.ValidUntil) // now on the last ledger of the window
	if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.Submitted {
		t.Fatalf("on the last ledger of the window: %v; it may still be taken", res.Intent.State())
	}
	r.mock.Advance(1)
	if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.Failed {
		t.Fatalf("past the window: %v", res.Intent.State())
	}
}

func TestATransactionTheChainSaysIsPendingIsNotFailedForANeverLanding(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	r.mustRun(in.ID())
	sub, _, _ := r.ev.Submission(bg, in.ID())
	r.advanceTo(sub.ValidUntil + 5)
	r.mock.Inject(mockchain.OpGet, mockchain.Fault{Kind: mockchain.WrongResult, Times: -1,
		LieTx: func(x chain.TxResult) chain.TxResult { x.Status = chain.StatusPending; return x }})
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Submitted || res.Wait != WaitChain {
		t.Errorf("state %v, wait %q: only a transaction the chain does not know can be written off", res.Intent.State(), res.Wait)
	}
}

func TestAPaymentThatLandedInTheLastLedgerOfTheWindowIsNotWrittenOff(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	r.mustRun(in.ID())
	sub, _, _ := r.ev.Submission(bg, in.ID())
	r.mock.Close() // it lands
	r.advanceTo(sub.ValidUntil + 2)
	// The first read was made before the chain had ingested the ledger it landed in: it says not
	// found, and by the time finality is read the window is past.
	r.mock.Inject(mockchain.OpGet, mockchain.Fault{Kind: mockchain.WrongResult, Times: 1,
		LieTx: func(x chain.TxResult) chain.TxResult {
			return chain.TxResult{Hash: x.Hash, Status: chain.StatusNotFound}
		}})
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Submitted || res.Wait != WaitChain {
		t.Fatalf("state %v, wait %q: a payment that landed was written off", res.Intent.State(), res.Wait)
	}
	if got := r.ev.kinds(in.ID()); slices.Contains(got, ObservationNotIncluded) {
		t.Errorf("evidence = %v", got)
	}
	if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.SourceChainConfirmed || r.balance(bob) != ten {
		t.Errorf("state %v, payee %d", res.Intent.State(), r.balance(bob))
	}
}

func TestARejectionIsOnlyAFailureIfTheChainDoesNotHoldTheTransaction(t *testing.T) {
	for _, rejection := range []error{chain.ErrRejected, chain.ErrInvalidRequest} {
		t.Run(rejection.Error()+" and the chain holds it", func(t *testing.T) {
			r := newRig(t)
			r.chain.rejectAfterSend = rejection
			in := r.newIntent()
			res := r.mustRun(in.ID())
			if res.Intent.State() != lifecycle.Submitted {
				t.Fatalf("state %v: the chain has the payment", res.Intent.State())
			}
			if got := r.ev.kinds(in.ID()); !slices.Contains(got, ObservationRejectedButHeld) {
				t.Errorf("evidence = %v", got)
			}
			r.chain.rejectAfterSend = nil
			r.mock.Close()
			if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.SourceChainConfirmed || r.balance(bob) != ten {
				t.Errorf("state %v, payee %d", res.Intent.State(), r.balance(bob))
			}
		})
		t.Run(rejection.Error()+" and the chain does not", func(t *testing.T) {
			r := newRig(t)
			r.chain.submitErr = rejection
			in := r.newIntent()
			res := r.mustRun(in.ID())
			if res.Intent.State() != lifecycle.Failed {
				t.Fatalf("state %v", res.Intent.State())
			}
			if got := r.store.reasons(); got[len(got)-1] != ReasonSubmitRejected {
				t.Errorf("reasons = %v", got)
			}
		})
	}
	t.Run("the hash cannot be read", func(t *testing.T) {
		r := newRig(t)
		r.chain.submitErr = chain.ErrRejected
		r.mock.Inject(mockchain.OpGet, mockchain.Fault{Kind: mockchain.Drop})
		in := r.newIntent()
		if _, err := r.run(in.ID()); !errors.Is(err, chain.ErrUnavailable) {
			t.Fatalf("err = %v", err)
		}
		if r.state(in.ID()) != lifecycle.Authorized {
			t.Errorf("state %v: not knowing is not a failure", r.state(in.ID()))
		}
	})
	t.Run("the chain answers for another transaction", func(t *testing.T) {
		r := newRig(t)
		r.chain.submitErr = chain.ErrRejected
		r.mock.Inject(mockchain.OpGet, mockchain.Fault{Kind: mockchain.WrongResult, Times: -1,
			LieTx: func(x chain.TxResult) chain.TxResult { x.Hash = "other"; return x }})
		in := r.newIntent()
		if _, err := r.run(in.ID()); !errors.Is(err, ErrInconsistent) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestAPaymentAnotherRunRecordedIsNotFailedFromUnderIt(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	// While this run's signer is refusing, another run records and is about to send its own
	// submission.
	r.sign.err = signer.ErrRefused
	r.sign.onSign = func() {
		p, err := r.mock.Prepare(bg, chain.PrepareRequest{
			Source: chain.Account{Network: kernel.StellarTestnet, Address: alice},
			Payee:  chain.Account{Network: kernel.StellarTestnet, Address: bob}, Amount: in.Amount()})
		if err != nil {
			t.Error(err)
			return
		}
		s := mockchain.SignAll(p)
		_, _ = r.ev.RecordSubmission(bg, Submission{Intent: in.ID(), Network: kernel.StellarTestnet, Hash: p.Hash, ValidUntil: p.ValidUntil, Signed: s})
	}
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Submitted {
		t.Fatalf("state %v: the intent was failed although a submission exists", res.Intent.State())
	}
	r.mock.Close()
	if res := r.mustRun(in.ID()); res.Intent.State() != lifecycle.SourceChainConfirmed || r.balance(bob) != ten {
		t.Errorf("state %v, payee %d", res.Intent.State(), r.balance(bob))
	}
}

func TestATransactionSentForAnIntentAnotherRunFailedIsFlagged(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	// After the send, another run fails the intent before this run's move.
	r.chain.afterSubmit = func() {
		cur, err := r.mem.Get(bg, in.ID())
		if err != nil {
			t.Error(err)
			return
		}
		r.store.mu.Lock()
		r.store.beforeMove = func() {
			if _, err := r.mem.Transition(bg, cur, lifecycle.Failed, r.executor().actor, ReasonSignerRefused); err != nil {
				t.Error(err)
			}
		}
		r.store.mu.Unlock()
	}
	res := r.mustRun(in.ID())
	if res.Intent.State() != lifecycle.Failed {
		t.Fatalf("state %v", res.Intent.State())
	}
	if got := r.ev.kinds(in.ID()); !slices.Contains(got, ObservationSentAfterFailure) {
		t.Errorf("evidence = %v: a payment may land for a failed intent and nothing says so", got)
	}
}

func TestTheSecondReadOfAWindowThatClosedIsHeldToTheSameStandard(t *testing.T) {
	r := newRig(t)
	in := r.newIntent()
	r.mustRun(in.ID())
	sub, _, _ := r.ev.Submission(bg, in.ID())
	r.advanceTo(sub.ValidUntil + 2)
	r.mock.Inject(mockchain.OpGet, mockchain.Fault{Kind: mockchain.WrongResult, Times: 1,
		LieTx: func(x chain.TxResult) chain.TxResult {
			return chain.TxResult{Hash: x.Hash, Status: chain.StatusNotFound}
		}})
	r.mock.Inject(mockchain.OpGet, mockchain.Fault{Kind: mockchain.WrongResult, Times: 1,
		LieTx: func(x chain.TxResult) chain.TxResult { x.Hash = "other"; return x }})
	if _, err := r.run(in.ID()); !errors.Is(err, ErrInconsistent) {
		t.Fatalf("err = %v", err)
	}
	if r.state(in.ID()) != lifecycle.Submitted {
		t.Errorf("state %v", r.state(in.ID()))
	}
}
