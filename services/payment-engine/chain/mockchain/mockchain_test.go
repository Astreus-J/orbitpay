package mockchain

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain/conformance"
)

var bg = context.Background()

func usdc(t testing.TB) kernel.Asset {
	t.Helper()
	a, err := kernel.NewAsset(kernel.StellarTestnet, "USDC", 7)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func newChain(t testing.TB, opts ...Option) *Chain {
	t.Helper()
	c, err := New(kernel.StellarTestnet, []kernel.Asset{usdc(t)}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var accountSeq atomic.Int64

func account() chain.Account {
	return chain.Account{Network: kernel.StellarTestnet, Address: fmt.Sprintf("GTEST%06d", accountSeq.Add(1))}
}

func money(t testing.TB, n int64) kernel.Money {
	t.Helper()
	m, err := kernel.NewMoney(usdc(t), n)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func fund(t testing.TB, c *Chain, n int64) chain.Account {
	t.Helper()
	a := account()
	if err := c.Fund(a, money(t, n)); err != nil {
		t.Fatal(err)
	}
	return a
}

// payment prepares and signs a payment of 10 from a payer funded with 100 to a fresh payee.
func payment(t testing.TB, c *Chain) (chain.Prepared, chain.Signed, chain.Account, chain.Account) {
	t.Helper()
	src, dst := fund(t, c, 100), fund(t, c, 0)
	p, err := c.Prepare(bg, chain.PrepareRequest{Source: src, Payee: dst, Amount: money(t, 10), Reference: "ref"})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	return p, SignAll(p), src, dst
}

func bal(t testing.TB, c *Chain, a chain.Account) int64 {
	t.Helper()
	m, err := c.Balance(bg, a, usdc(t))
	if err != nil {
		t.Fatal(err)
	}
	return m.Amount()
}

// --- the mock passes the suite every chain.Client must pass ---

func TestMockPassesTheConformanceSuite(t *testing.T) {
	var unknownAsked atomic.Int64
	defer func() {
		// The suite must ask the harness for an address that never existed, not invent one: an
		// invented string is not a valid address on a network that checksums them.
		if unknownAsked.Load() == 0 {
			t.Error("the suite never used the harness's UnknownAccount")
		}
	}()
	conformance.Run(t, func(t *testing.T) conformance.Harness {
		c := newChain(t)
		return conformance.Harness{
			Client: c,
			NewAccount: func(t *testing.T, asset kernel.Asset, amount int64) chain.Account {
				a := account()
				m, err := kernel.NewMoney(asset, amount)
				if err != nil {
					t.Fatal(err)
				}
				if err := c.Fund(a, m); err != nil {
					t.Fatal(err)
				}
				return a
			},
			UnknownAccount: func(*testing.T) chain.Account { unknownAsked.Add(1); return account() },
			Sign:           func(_ *testing.T, p chain.Prepared) chain.Signed { return SignAll(p) },
			Settle:         func(*testing.T) { c.Close() },
		}
	})
}

func TestMockWithConfirmationsPassesTheSuiteToo(t *testing.T) {
	conformance.Run(t, func(t *testing.T) conformance.Harness {
		c := newChain(t, WithConfirmations(2))
		return conformance.Harness{
			Client: c,
			NewAccount: func(t *testing.T, asset kernel.Asset, amount int64) chain.Account {
				a := account()
				m, _ := kernel.NewMoney(asset, amount)
				if err := c.Fund(a, m); err != nil {
					t.Fatal(err)
				}
				return a
			},
			UnknownAccount: func(*testing.T) chain.Account { return account() },
			Sign:           func(_ *testing.T, p chain.Prepared) chain.Signed { return SignAll(p) },
			Settle:         func(*testing.T) { c.Advance(3) },
		}
	})
}

// --- the chain itself ---

func TestNewRefusesWhatCannotBeAChain(t *testing.T) {
	a := usdc(t)
	other, _ := kernel.NewAsset("eip155:1", "USDC", 6)
	for name, c := range map[string]struct {
		net    kernel.Network
		assets []kernel.Asset
	}{
		"invalid network":    {"nope", []kernel.Asset{a}},
		"no assets":          {kernel.StellarTestnet, nil},
		"asset on a network": {kernel.StellarTestnet, []kernel.Asset{other}},
		"zero asset":         {kernel.StellarTestnet, []kernel.Asset{{}}},
	} {
		if _, err := New(c.net, c.assets); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAChainWhoseTransactionsCannotBeSubmittedIsRefused(t *testing.T) {
	if _, err := New(kernel.StellarTestnet, []kernel.Asset{usdc(t)}, WithValidity(0)); err == nil {
		t.Error("WithValidity(0) accepted")
	}
	c := newChain(t, WithValidity(1))
	_, signed, _, _ := payment(t, c)
	if _, err := c.Submit(bg, signed); err != nil {
		t.Errorf("a transaction valid for one ledger, submitted at once: %v", err)
	}
}

func TestFundRefusesWhatTheChainCannotHold(t *testing.T) {
	c := newChain(t)
	other, _ := kernel.NewAsset(kernel.StellarTestnet, "EURC", 7)
	om, _ := kernel.NewMoney(other, 1)
	if err := c.Fund(account(), om); err == nil {
		t.Error("funded an asset the chain does not carry")
	}
	if err := c.Fund(chain.Account{Network: "eip155:1", Address: "0x1"}, money(t, 1)); err == nil {
		t.Error("funded an account on another network")
	}
	if err := c.Fund(chain.Account{Network: kernel.StellarTestnet}, money(t, 1)); err == nil {
		t.Error("funded an account without an address")
	}
}

func TestAPaymentThatCannotBeCoveredFailsOnTheChainAndMovesNothing(t *testing.T) {
	c := newChain(t)
	src, dst := fund(t, c, 1000), fund(t, c, 0)
	prep := func(n int64) (chain.Prepared, chain.Signed) {
		p, err := c.Prepare(bg, chain.PrepareRequest{Source: src, Payee: dst, Amount: money(t, n)})
		if err != nil {
			t.Fatal(err)
		}
		return p, SignAll(p)
	}
	// Both look affordable when prepared; only one can be paid.
	p1, s1 := prep(600)
	p2, s2 := prep(600)
	for _, s := range []chain.Signed{s1, s2} {
		if _, err := c.Submit(bg, s); err != nil {
			t.Fatal(err)
		}
	}
	c.Close()
	r1, _ := c.Get(bg, p1.Hash)
	r2, _ := c.Get(bg, p2.Hash)
	if r1.Status != chain.StatusSucceeded || r2.Status != chain.StatusFailed || r2.Reason != "insufficient_balance" {
		t.Errorf("results = %s / %s (%q); want succeeded then failed", r1.Status, r2.Status, r2.Reason)
	}
	if bal(t, c, src) != 400 || bal(t, c, dst) != 600 {
		t.Errorf("balances %d/%d; want 400/600", bal(t, c, src), bal(t, c, dst))
	}
	if f, _ := c.Finality(bg, p2.Hash); !f.Final {
		t.Error("a failed transaction is in a closed ledger and final as well")
	}
}

func TestAPreparedTransactionExpires(t *testing.T) {
	c := newChain(t, WithValidity(2))
	p, signed, _, dst := payment(t, c)
	c.Advance(2) // the ledger that could still include it has passed
	if _, err := c.Submit(bg, signed); !errors.Is(err, chain.ErrRejected) {
		t.Errorf("err = %v; want ErrRejected (expired)", err)
	}
	c.Close()
	if r, _ := c.Get(bg, p.Hash); r.Status != chain.StatusNotFound || bal(t, c, dst) != 0 {
		t.Errorf("an expired transaction landed: %+v", r)
	}
}

func TestOnlyTheSourcesSignatureAuthorizes(t *testing.T) {
	c := newChain(t)
	p, _, _, dst := payment(t, c)
	byPayee := chain.Signed{Payload: p.Payload, Signatures: []chain.Signature{Sign(p, dst)}}
	if _, err := c.Submit(bg, byPayee); !errors.Is(err, chain.ErrRejected) {
		t.Errorf("signed by the payee: err = %v; want ErrRejected", err)
	}
	// A signature made for another transaction does not carry over.
	other, _, _, _ := payment(t, c)
	src := p.Requirements[0].Account
	cross := chain.Signed{Payload: p.Payload, Signatures: []chain.Signature{Sign(other, src)}}
	if _, err := c.Submit(bg, cross); !errors.Is(err, chain.ErrRejected) {
		t.Errorf("a signature of another transaction: err = %v; want ErrRejected", err)
	}
}

func TestFinalityWaitsForConfirmations(t *testing.T) {
	c := newChain(t, WithConfirmations(2))
	d, _ := c.Describe(bg)
	if d.Finality.Confirmations != 2 {
		t.Errorf("Describe says %d confirmations", d.Finality.Confirmations)
	}
	p, signed, _, _ := payment(t, c)
	if _, err := c.Submit(bg, signed); err != nil {
		t.Fatal(err)
	}
	if f, _ := c.Finality(bg, p.Hash); f.Final || f.Ledger != 0 {
		t.Errorf("pending: %+v", f)
	}
	c.Close() // included
	for i := 0; i < 2; i++ {
		f, _ := c.Finality(bg, p.Hash)
		if f.Final {
			t.Errorf("final after %d confirmations, want 2: %+v", i, f)
		}
		c.Close()
	}
	if f, _ := c.Finality(bg, p.Hash); !f.Final {
		t.Errorf("not final after 2 confirmations: %+v", f)
	}
}

func TestPreparingOrReadingMovesNothing(t *testing.T) {
	c := newChain(t)
	p, _, src, dst := payment(t, c)
	_, _ = c.Get(bg, p.Hash)
	_, _ = c.Finality(bg, p.Hash)
	c.Close()
	if bal(t, c, src) != 100 || bal(t, c, dst) != 0 || c.Pending() != 0 {
		t.Error("a payment that was only prepared changed the ledger")
	}
}

func TestConcurrentUseIsSafe(t *testing.T) {
	c := newChain(t, WithValidity(1000)) // ledgers close from many goroutines at once
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			src, dst := fund(t, c, 100), fund(t, c, 0)
			p, err := c.Prepare(bg, chain.PrepareRequest{Source: src, Payee: dst, Amount: money(t, 5)})
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := c.Submit(bg, SignAll(p)); err != nil {
				t.Error(err)
			}
			_, _ = c.Get(bg, p.Hash)
			c.Close()
		}()
	}
	wg.Wait()
	c.Close()
	if c.Pending() != 0 {
		t.Errorf("%d transactions never landed", c.Pending())
	}
}

// --- every fault mode is reachable ---

// notOnlyAmbiguous checks that an ambiguous submission is nothing else: not "unavailable" and not
// "rejected", which tell a caller what happened and would let it rebuild a payment that landed.
func notOnlyAmbiguous(t *testing.T, err error) {
	t.Helper()
	if errors.Is(err, chain.ErrUnavailable) || errors.Is(err, chain.ErrRejected) || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("an ambiguous submission also matches another error: %v", err)
	}
}

func TestDelayWaitsAndThenAnswersNormally(t *testing.T) {
	var waited []time.Duration
	c := newChain(t, WithSleeper(func(ctx context.Context, d time.Duration) error {
		waited = append(waited, d)
		return ctx.Err()
	}))
	c.Inject(OpDescribe, Fault{Kind: Delay, Delay: 3 * time.Second, Times: 2})
	for i := 0; i < 3; i++ {
		if d, err := c.Describe(bg); err != nil || d.Network != kernel.StellarTestnet {
			t.Fatalf("call %d: %+v, %v", i, d, err)
		}
	}
	if len(waited) != 2 || waited[0] != 3*time.Second {
		t.Errorf("waited %v; want two waits of 3s and a third call without one", waited)
	}
}

func TestDelayEndsWithTheCallersContext(t *testing.T) {
	c := newChain(t)
	c.Inject(OpGet, Fault{Kind: Delay, Delay: time.Hour})
	ctx, cancel := context.WithTimeout(bg, 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.Get(ctx, "abc")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Errorf("err = %v after %v; want the deadline", err, time.Since(start))
	}
	if c.Handled(OpGet) != 0 {
		t.Error("a call that timed out while delayed was handled")
	}
}

func TestDroppedRequestsNeverReachTheChain(t *testing.T) {
	c := newChain(t)
	a := fund(t, c, 5)
	c.Inject(OpBalance, Fault{Kind: Drop})
	if _, err := c.Balance(bg, a, usdc(t)); !errors.Is(err, chain.ErrUnavailable) {
		t.Errorf("err = %v; want ErrUnavailable", err)
	}
	if c.Calls(OpBalance) != 1 || c.Handled(OpBalance) != 0 {
		t.Errorf("calls %d handled %d; want 1 and 0", c.Calls(OpBalance), c.Handled(OpBalance))
	}
	if got := bal(t, c, a); got != 5 { // the fault was for one call
		t.Errorf("next call: %d", got)
	}
}

// A dropped submission looks, to the caller, exactly like a lost answer: ambiguous. Reading by
// hash is what tells them apart.
func TestADroppedSubmissionIsAmbiguousAndNeverLanded(t *testing.T) {
	c := newChain(t)
	p, signed, _, dst := payment(t, c)
	c.Inject(OpSubmit, Fault{Kind: Drop})
	_, err := c.Submit(bg, signed)
	var amb *chain.AmbiguousError
	if !errors.Is(err, chain.ErrAmbiguous) || !errors.As(err, &amb) || amb.Hash != p.Hash {
		t.Fatalf("err = %v; want ambiguous with the transaction's hash", err)
	}
	notOnlyAmbiguous(t, err)
	c.Close()
	if r, _ := c.Get(bg, p.Hash); r.Status != chain.StatusNotFound || bal(t, c, dst) != 0 {
		t.Errorf("a dropped submission landed: %+v", r)
	}
	// It never landed, and it is still valid: submitting again is the one way to pay.
	if _, err := c.Submit(bg, signed); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if bal(t, c, dst) != 10 {
		t.Errorf("payee has %d; want 10", bal(t, c, dst))
	}
}

// The dangerous one: the transaction is on the chain and the caller is told nothing.
func TestAnAmbiguousSubmissionLandedAndResubmittingPaysOnce(t *testing.T) {
	c := newChain(t)
	p, signed, src, dst := payment(t, c)
	c.Inject(OpSubmit, Fault{Kind: LoseResponse})
	_, err := c.Submit(bg, signed)
	var amb *chain.AmbiguousError
	if !errors.Is(err, chain.ErrAmbiguous) || !errors.As(err, &amb) || amb.Hash != p.Hash {
		t.Fatalf("err = %v; want ambiguous with the transaction's hash", err)
	}
	notOnlyAmbiguous(t, err)
	if r, _ := c.Get(bg, amb.Hash); r.Status != chain.StatusPending {
		t.Errorf("reading by hash: %s; want pending (it is on the chain)", r.Status)
	}
	// A blind retry is harmless here only because it is the same transaction.
	if h, err := c.Submit(bg, signed); err != nil || h != p.Hash {
		t.Fatalf("retry: %q, %v", h, err)
	}
	c.Close()
	if bal(t, c, dst) != 10 || bal(t, c, src) != 90 {
		t.Errorf("balances %d/%d; want 90/10: paid once", bal(t, c, src), bal(t, c, dst))
	}
}

func TestADuplicatedSubmissionIsOneTransaction(t *testing.T) {
	c := newChain(t)
	p, signed, _, dst := payment(t, c)
	c.Inject(OpSubmit, Fault{Kind: Duplicate})
	h, err := c.Submit(bg, signed)
	if err != nil || h != p.Hash {
		t.Fatalf("%q, %v", h, err)
	}
	if c.Handled(OpSubmit) != 2 {
		t.Errorf("handled %d times; want 2 (delivered twice)", c.Handled(OpSubmit))
	}
	if c.Pending() != 1 {
		t.Errorf("%d pending; want 1", c.Pending())
	}
	c.Close()
	if bal(t, c, dst) != 10 {
		t.Errorf("payee has %d; want 10", bal(t, c, dst))
	}
}

func TestADuplicatedPrepareChangesNoBalance(t *testing.T) {
	c := newChain(t)
	src, dst := fund(t, c, 100), fund(t, c, 0)
	c.Inject(OpPrepare, Fault{Kind: Duplicate})
	if _, err := c.Prepare(bg, chain.PrepareRequest{Source: src, Payee: dst, Amount: money(t, 1)}); err != nil {
		t.Fatal(err)
	}
	if c.Handled(OpPrepare) != 2 || bal(t, c, src) != 100 {
		t.Errorf("handled %d, source %d", c.Handled(OpPrepare), bal(t, c, src))
	}
}

func TestWrongResultsReachTheCallerAndLeaveTheChainAlone(t *testing.T) {
	c := newChain(t)
	p, signed, src, dst := payment(t, c)
	if _, err := c.Submit(bg, signed); err != nil {
		t.Fatal(err)
	}
	c.Close()
	thief := account()

	t.Run("a transaction that paid someone else, for more", func(t *testing.T) {
		c.Inject(OpGet, Fault{Kind: WrongResult, LieTx: func(r chain.TxResult) chain.TxResult {
			r.Payee, r.Amount = thief, money(t, 99)
			return r
		}})
		r, err := c.Get(bg, p.Hash)
		if err != nil || r.Payee != thief || r.Amount.Amount() != 99 || r.Status != chain.StatusSucceeded {
			t.Errorf("the lie did not arrive: %+v, %v", r, err)
		}
		r, _ = c.Get(bg, p.Hash)
		if r.Payee != dst || r.Amount.Amount() != 10 {
			t.Errorf("the lie was kept: %+v", r)
		}
	})
	t.Run("success for a transaction that never existed", func(t *testing.T) {
		ghost := chain.TxHash("ghost")
		c.Inject(OpGet, Fault{Kind: WrongResult, LieTx: func(r chain.TxResult) chain.TxResult {
			r.Status = chain.StatusSucceeded
			return r
		}})
		if r, _ := c.Get(bg, ghost); r.Status != chain.StatusSucceeded {
			t.Errorf("%+v", r)
		}
		if r, _ := c.Get(bg, ghost); r.Status != chain.StatusNotFound {
			t.Errorf("%+v", r)
		}
	})
	t.Run("final before it is", func(t *testing.T) {
		c.Inject(OpFinality, Fault{Kind: WrongResult, LieFinality: func(f chain.FinalityResult) chain.FinalityResult {
			f.Final = true
			return f
		}})
		if f, _ := c.Finality(bg, "nothing"); !f.Final {
			t.Error("the lie did not arrive")
		}
	})
	t.Run("a balance that is not the balance", func(t *testing.T) {
		c.Inject(OpBalance, Fault{Kind: WrongResult, LieBalance: func(kernel.Money) kernel.Money { return money(t, 1_000_000) }})
		if bal(t, c, src) != 1_000_000 || bal(t, c, src) != 90 {
			t.Error("the lie did not arrive once, or was kept")
		}
	})
	t.Run("a prepared transaction that is not what was asked", func(t *testing.T) {
		c.Inject(OpPrepare, Fault{Kind: WrongResult, LiePrepared: func(p chain.Prepared) chain.Prepared {
			p.Requirements = nil
			return p
		}})
		got, err := c.Prepare(bg, chain.PrepareRequest{Source: src, Payee: dst, Amount: money(t, 1)})
		if err != nil || len(got.Requirements) != 0 {
			t.Errorf("%+v, %v", got, err)
		}
	})
}

func TestFaultsApplyInOrderForTheirTimes(t *testing.T) {
	c := newChain(t)
	a := fund(t, c, 5)
	c.Inject(OpBalance, Fault{Kind: Drop, Times: 2})
	c.Inject(OpBalance, Fault{Kind: WrongResult, LieBalance: func(kernel.Money) kernel.Money { return money(t, 7) }})
	var got []string
	for range 4 {
		m, err := c.Balance(bg, a, usdc(t))
		switch {
		case err != nil:
			got = append(got, "dropped")
		default:
			got = append(got, fmt.Sprint(m.Amount()))
		}
	}
	want := []string{"dropped", "dropped", "7", "5"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("calls answered %v; want %v", got, want)
		}
	}
}

func TestAFaultForEveryCallLastsUntilCleared(t *testing.T) {
	c := newChain(t)
	c.Inject(OpDescribe, Fault{Kind: Drop, Times: -1})
	for range 5 {
		if _, err := c.Describe(bg); !errors.Is(err, chain.ErrUnavailable) {
			t.Fatalf("err = %v", err)
		}
	}
	c.ClearFaults()
	if _, err := c.Describe(bg); err != nil {
		t.Errorf("after ClearFaults: %v", err)
	}
}

func TestAFaultOnOneOperationLeavesTheOthersAlone(t *testing.T) {
	c := newChain(t)
	c.Inject(OpGet, Fault{Kind: Drop, Times: -1})
	if _, err := c.Describe(bg); err != nil {
		t.Errorf("Describe: %v", err)
	}
	if _, err := c.Get(bg, "x"); !errors.Is(err, chain.ErrUnavailable) {
		t.Errorf("Get: %v", err)
	}
}

func TestACancelledContextBeatsEveryFault(t *testing.T) {
	c := newChain(t)
	c.Inject(OpGet, Fault{Kind: Drop})
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := c.Get(ctx, "x"); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v; want context.Canceled", err)
	}
	// The fault was not used up by a call that never started.
	if _, err := c.Get(bg, "x"); !errors.Is(err, chain.ErrUnavailable) {
		t.Errorf("the fault was lost: %v", err)
	}
	// The call that never started was still a call, and never reached the chain.
	if c.Calls(OpGet) != 2 || c.Handled(OpGet) != 0 {
		t.Errorf("calls %d handled %d; want 2 and 0", c.Calls(OpGet), c.Handled(OpGet))
	}
}
