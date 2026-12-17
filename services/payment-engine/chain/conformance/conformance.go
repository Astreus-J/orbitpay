// Package conformance is the suite every chain.Client must pass: the mock chain, the Stellar
// adapter against recorded fixtures, and any network added later. It checks what the engine relies
// on (the port's contract), not how a network does it.
//
// A real network is run through it behind the harness: NewAccount funds an account from a faucet
// and Settle waits for ledgers to close. The suite never assumes more than the contract promises.
package conformance

import (
	"context"
	"errors"
	"testing"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

// Harness is what the suite needs besides the client.
type Harness struct {
	Client chain.Client
	// NewAccount returns a new account on the network holding amount of the asset (zero is allowed),
	// funded from a faucet on a test network. It never sees or returns a key.
	NewAccount func(t *testing.T, asset kernel.Asset, amount int64) chain.Account
	// UnknownAccount returns a well-formed address that has never existed on the network: valid for
	// its format (a checksummed address still checksums) but with no account behind it.
	UnknownAccount func(t *testing.T) chain.Account
	// Sign returns the signatures the prepared transaction needs, from a test signer.
	Sign func(t *testing.T, p chain.Prepared) chain.Signed
	// Settle returns once everything submitted so far is in a closed ledger and final.
	Settle func(t *testing.T)
}

// Run runs the suite. newHarness is called for every case, so a case may leave the network as it
// likes.
func Run(t *testing.T, newHarness func(t *testing.T) Harness) {
	t.Helper()
	// A harness that cannot do what the suite needs is a mistake in the harness, said once.
	if h := newHarness(t); h.Client == nil || h.NewAccount == nil || h.UnknownAccount == nil || h.Sign == nil || h.Settle == nil {
		t.Fatal("conformance: the harness needs a Client, NewAccount, UnknownAccount, Sign and Settle")
	}
	cases := []struct {
		name string
		run  func(t *testing.T, h Harness)
	}{
		{"Describe", describe},
		{"Balance", balance},
		{"PrepareRefusesInvalidRequests", prepareInvalid},
		{"PrepareRefusesAnAssetTheNetworkDoesNotCarry", prepareUnsupportedAsset},
		{"PrepareFailsSimulationWhenTheBalanceIsShort", prepareShort},
		{"PreparedTransactionIsUnsignedAndNamesItsSigners", prepareShape},
		{"SubmitRejectsATransactionWithoutItsSignature", submitUnsigned},
		{"SubmitRejectsGarbage", submitGarbage},
		{"APaymentGoesThroughAndIsReportedBack", roundTrip},
		{"SubmittingTwiceIsOneTransaction", submitTwice},
		{"AnUnknownHashIsNotFoundAndNotFinal", unknownHash},
		{"EveryOperationHonoursItsContext", cancelled},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, newHarness(t)) })
	}
}

func ctx() context.Context { return context.Background() }

func firstAsset(t *testing.T, h Harness) kernel.Asset {
	t.Helper()
	d, err := h.Client.Describe(ctx())
	if err != nil || len(d.Assets) == 0 {
		t.Fatalf("Describe: %+v, %v", d, err)
	}
	return d.Assets[0]
}

func money(t *testing.T, a kernel.Asset, n int64) kernel.Money {
	t.Helper()
	m, err := kernel.NewMoney(a, n)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func balanceOf(t *testing.T, h Harness, acct chain.Account, a kernel.Asset) int64 {
	t.Helper()
	m, err := h.Client.Balance(ctx(), acct, a)
	if err != nil {
		t.Fatalf("Balance(%v): %v", acct, err)
	}
	return m.Amount()
}

func describe(t *testing.T, h Harness) {
	d, err := h.Client.Describe(ctx())
	if err != nil {
		t.Fatal(err)
	}
	if !d.Network.Valid() {
		t.Errorf("network %q is not a CAIP-2 id", d.Network)
	}
	if len(d.Assets) == 0 {
		t.Fatal("a network that carries no asset cannot be paid on")
	}
	for _, a := range d.Assets {
		if a.IsZero() || a.Network() != d.Network {
			t.Errorf("asset %v is not on %s", a, d.Network)
		}
	}
}

func balance(t *testing.T, h Harness) {
	a := firstAsset(t, h)
	acct := h.NewAccount(t, a, 1234)
	if got := balanceOf(t, h, acct, a); got != 1234 {
		t.Errorf("balance = %d; want 1234", got)
	}
	m, _ := h.Client.Balance(ctx(), acct, a)
	if m.Asset() != a {
		t.Errorf("balance asset = %v; want %v", m.Asset(), a)
	}
	if _, err := h.Client.Balance(ctx(), h.UnknownAccount(t), a); !errors.Is(err, chain.ErrAccountNotFound) {
		t.Errorf("unknown account: err = %v; want ErrAccountNotFound", err)
	}
	other, err := kernel.NewAsset(a.Network(), "NOTCARRIED", a.Decimals())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Client.Balance(ctx(), acct, other); !errors.Is(err, chain.ErrUnsupportedAsset) {
		t.Errorf("asset not carried: err = %v; want ErrUnsupportedAsset", err)
	}
}

func prepareInvalid(t *testing.T, h Harness) {
	a := firstAsset(t, h)
	src, dst := h.NewAccount(t, a, 100), h.NewAccount(t, a, 0)
	elsewhere := chain.Account{Network: "eip155:1", Address: "0xabc"}
	long := make([]byte, chain.MaxReferenceLen+1)
	for i := range long {
		long[i] = 'x'
	}
	for name, req := range map[string]chain.PrepareRequest{
		"zero amount":          {Source: src, Payee: dst, Amount: money(t, a, 0)},
		"same account":         {Source: src, Payee: src, Amount: money(t, a, 1)},
		"no payee":             {Source: src, Amount: money(t, a, 1)},
		"no source":            {Payee: dst, Amount: money(t, a, 1)},
		"payee on another net": {Source: src, Payee: elsewhere, Amount: money(t, a, 1)},
		"reference too long":   {Source: src, Payee: dst, Amount: money(t, a, 1), Reference: string(long)},
		"reference with space": {Source: src, Payee: dst, Amount: money(t, a, 1), Reference: "a b"},
		"no amount at all":     {Source: src, Payee: dst},
	} {
		if _, err := h.Client.Prepare(ctx(), req); !errors.Is(err, chain.ErrInvalidRequest) {
			t.Errorf("%s: err = %v; want ErrInvalidRequest", name, err)
		}
	}
}

func prepareUnsupportedAsset(t *testing.T, h Harness) {
	a := firstAsset(t, h)
	src, dst := h.NewAccount(t, a, 100), h.NewAccount(t, a, 0)
	other, err := kernel.NewAsset(a.Network(), "NOTCARRIED", a.Decimals())
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.Client.Prepare(ctx(), chain.PrepareRequest{Source: src, Payee: dst, Amount: money(t, other, 1)})
	if !errors.Is(err, chain.ErrUnsupportedAsset) {
		t.Errorf("err = %v; want ErrUnsupportedAsset", err)
	}
}

func prepareShort(t *testing.T, h Harness) {
	a := firstAsset(t, h)
	src, dst := h.NewAccount(t, a, 99), h.NewAccount(t, a, 0)
	_, err := h.Client.Prepare(ctx(), chain.PrepareRequest{Source: src, Payee: dst, Amount: money(t, a, 100)})
	if !errors.Is(err, chain.ErrSimulationFailed) {
		t.Errorf("err = %v; want ErrSimulationFailed", err)
	}
}

func prepare(t *testing.T, h Harness, ref string) (chain.Prepared, chain.Account, chain.Account, kernel.Asset) {
	t.Helper()
	a := firstAsset(t, h)
	src, dst := h.NewAccount(t, a, 1000), h.NewAccount(t, a, 0)
	p, err := h.Client.Prepare(ctx(), chain.PrepareRequest{Source: src, Payee: dst, Amount: money(t, a, 250), Reference: ref})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	return p, src, dst, a
}

func prepareShape(t *testing.T, h Harness) {
	p, src, _, a := prepare(t, h, "intent-1")
	if _, err := chain.ParseTxHash(p.Hash.String()); err != nil {
		t.Errorf("hash %q: %v", p.Hash, err)
	}
	if len(p.Payload) == 0 {
		t.Error("no payload to sign")
	}
	found := false
	for _, r := range p.Requirements {
		if r.Account == src {
			found = true
		}
		if r.Kind != chain.SignTransaction && r.Kind != chain.SignAuthEntry {
			t.Errorf("requirement kind %q", r.Kind)
		}
	}
	if !found {
		t.Errorf("the source is not among the signers: %+v", p.Requirements)
	}
	if p.ValidUntil == 0 {
		t.Error("no validity bound")
	}
	// Preparing moves nothing.
	if got := balanceOf(t, h, src, a); got != 1000 {
		t.Errorf("source balance after Prepare = %d; want 1000", got)
	}
}

func submitUnsigned(t *testing.T, h Harness) {
	p, src, dst, a := prepare(t, h, "")
	if _, err := h.Client.Submit(ctx(), chain.Signed{Payload: p.Payload}); !errors.Is(err, chain.ErrRejected) {
		t.Errorf("no signatures: err = %v; want ErrRejected", err)
	}
	wrong := chain.Signed{Payload: p.Payload, Signatures: []chain.Signature{{Account: src, Data: []byte("not a signature")}}}
	if _, err := h.Client.Submit(ctx(), wrong); !errors.Is(err, chain.ErrRejected) {
		t.Errorf("wrong signature: err = %v; want ErrRejected", err)
	}
	h.Settle(t)
	if r, err := h.Client.Get(ctx(), p.Hash); err != nil || r.Status != chain.StatusNotFound {
		t.Errorf("Get after a rejection: %+v, %v; want not found", r, err)
	}
	if balanceOf(t, h, src, a) != 1000 || balanceOf(t, h, dst, a) != 0 {
		t.Error("a rejected transaction moved money")
	}
}

func submitGarbage(t *testing.T, h Harness) {
	if _, err := h.Client.Submit(ctx(), chain.Signed{Payload: []byte("not a transaction")}); !errors.Is(err, chain.ErrRejected) {
		t.Errorf("err = %v; want ErrRejected", err)
	}
	if _, err := h.Client.Submit(ctx(), chain.Signed{}); !errors.Is(err, chain.ErrRejected) {
		t.Errorf("empty: err = %v; want ErrRejected", err)
	}
}

func roundTrip(t *testing.T, h Harness) {
	p, src, dst, a := prepare(t, h, "intent-7")
	hash, err := h.Client.Submit(ctx(), h.Sign(t, p))
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if hash != p.Hash {
		t.Errorf("Submit returned %q; Prepare said %q", hash, p.Hash)
	}
	if r, err := h.Client.Get(ctx(), hash); err != nil || (r.Status != chain.StatusPending && r.Status != chain.StatusSucceeded) {
		t.Errorf("Get right after Submit: %+v, %v; want pending or succeeded", r, err)
	}
	// Not final until it is in a ledger: a pending transaction is never reported final.
	if r, _ := h.Client.Get(ctx(), hash); r.Status == chain.StatusPending {
		if f, err := h.Client.Finality(ctx(), hash); err != nil || f.Final {
			t.Errorf("Finality of a pending transaction = %+v, %v; want not final", f, err)
		}
	}
	h.Settle(t)

	r, err := h.Client.Get(ctx(), hash)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != chain.StatusSucceeded || r.Hash != hash || r.Ledger == 0 {
		t.Fatalf("result = %+v; want succeeded with a ledger", r)
	}
	if r.Source != src || r.Payee != dst || r.Amount != money(t, a, 250) || r.Reference != "intent-7" {
		t.Errorf("the chain's account of the payment does not match what was prepared: %+v", r)
	}
	if len(r.Raw) == 0 {
		t.Error("no raw result kept as evidence")
	}
	f, err := h.Client.Finality(ctx(), hash)
	if err != nil || !f.Final || f.Ledger != r.Ledger || f.Latest < f.Ledger {
		t.Errorf("finality = %+v, %v; want final at ledger %d", f, err, r.Ledger)
	}
	if got := balanceOf(t, h, src, a); got != 750 {
		t.Errorf("payer balance = %d; want 750", got)
	}
	if got := balanceOf(t, h, dst, a); got != 250 {
		t.Errorf("payee balance = %d; want 250", got)
	}
}

func submitTwice(t *testing.T, h Harness) {
	p, _, dst, a := prepare(t, h, "")
	signed := h.Sign(t, p)
	first, err := h.Client.Submit(ctx(), signed)
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.Client.Submit(ctx(), signed)
	if err != nil || second != first {
		t.Errorf("second Submit = %q, %v; want the same hash and no error", second, err)
	}
	h.Settle(t)
	if got := balanceOf(t, h, dst, a); got != 250 {
		t.Errorf("payee balance = %d; want 250: one transaction, paid once", got)
	}
}

func unknownHash(t *testing.T, h Harness) {
	hash, err := chain.ParseTxHash("0000000000000000000000000000000000000000000000000000000000000000")
	if err != nil {
		t.Fatal(err)
	}
	r, err := h.Client.Get(ctx(), hash)
	if err != nil || r.Status != chain.StatusNotFound {
		t.Errorf("Get = %+v, %v; want not found without an error", r, err)
	}
	f, err := h.Client.Finality(ctx(), hash)
	if err != nil || f.Final {
		t.Errorf("Finality = %+v, %v; want not final without an error", f, err)
	}
}

func cancelled(t *testing.T, h Harness) {
	a := firstAsset(t, h)
	src, dst := h.NewAccount(t, a, 100), h.NewAccount(t, a, 0)
	p, err := h.Client.Prepare(ctx(), chain.PrepareRequest{Source: src, Payee: dst, Amount: money(t, a, 1)})
	if err != nil {
		t.Fatal(err)
	}
	signed := h.Sign(t, p)
	c, cancel := context.WithCancel(ctx())
	cancel()
	calls := map[string]error{}
	_, calls["Describe"] = h.Client.Describe(c)
	_, calls["Prepare"] = h.Client.Prepare(c, chain.PrepareRequest{Source: src, Payee: dst, Amount: money(t, a, 1)})
	_, calls["Submit"] = h.Client.Submit(c, signed)
	_, calls["Get"] = h.Client.Get(c, p.Hash)
	_, calls["Finality"] = h.Client.Finality(c, p.Hash)
	_, calls["Balance"] = h.Client.Balance(c, src, a)
	for name, err := range calls {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s with a cancelled context: err = %v; want context.Canceled", name, err)
		}
	}
	// And a call that was cancelled before it started did nothing.
	h.Settle(t)
	if r, err := h.Client.Get(ctx(), p.Hash); err != nil || r.Status != chain.StatusNotFound {
		t.Errorf("a cancelled Submit reached the chain: %+v, %v", r, err)
	}
}
