//go:build record

package stellar

// Records the Submit fixtures against the real Stellar testnet, like record_test.go does for
// Prepare: throwaway accounts funded by friendbot, whose keys exist only in this process. Each
// fixture keeps the signed transaction that was sent (public data) and the RPC's answers in order.
//
//	ORBITPAY_RECORD=1 go test -tags record -run TestRecordSubmitFixtures -count=1 ./adapters/stellar

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

// sequencer keeps every answer of the methods a submission uses, in order, trimmed to what the
// adapter reads.
type sequencer struct {
	next http.RoundTripper
	mu   sync.Mutex
	seq  map[string][]json.RawMessage
	one  map[string]json.RawMessage
	// keep, when set, replaces the fields kept for a method.
	keep map[string][]string
}

func (s *sequencer) RoundTrip(r *http.Request) (*http.Response, error) {
	var req struct {
		Method string `json:"method"`
	}
	if r.Body != nil {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &req)
		r.Body = io.NopCloser(bytes.NewReader(b))
	}
	resp, err := s.next.RoundTrip(r)
	if err != nil {
		return resp, err
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(b))
	var env struct {
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(b, &env) != nil || env.Result == nil {
		return resp, nil
	}
	keep := map[string][]string{
		"sendTransaction": {"status", "hash", "latestLedger", "errorResultXdr"},
		"getTransaction":  {"status", "txHash", "ledger", "latestLedger"},
	}
	for m, f := range s.keep {
		keep[m] = f
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch fields, ok := keep[req.Method]; {
	case ok:
		var all map[string]json.RawMessage
		if json.Unmarshal(env.Result, &all) == nil {
			slim := map[string]json.RawMessage{}
			for _, f := range fields {
				if v, ok := all[f]; ok {
					slim[f] = v
				}
			}
			raw, _ := json.Marshal(slim)
			s.seq[req.Method] = append(s.seq[req.Method], raw)
		}
	case req.Method == "getNetwork":
		var all map[string]json.RawMessage
		if json.Unmarshal(env.Result, &all) == nil {
			slim := map[string]json.RawMessage{"passphrase": all["passphrase"], "protocolVersion": all["protocolVersion"]}
			s.one[req.Method], _ = json.Marshal(slim)
		}
	}
	return resp, nil
}

func TestRecordSubmitFixtures(t *testing.T) {
	if os.Getenv("ORBITPAY_RECORD") != "1" {
		t.Skip("set ORBITPAY_RECORD=1 to record against the Stellar testnet")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	payer, payee := keypair.MustRandom(), keypair.MustRandom()
	fundAccount(t, payer.Address())
	fundAccount(t, payee.Address())
	acct := func(a string) chain.Account { return chain.Account{Network: kernel.StellarTestnet, Address: a} }
	amount, err := kernel.NewMoney(TestnetAssets()[0], 50_000_000)
	if err != nil {
		t.Fatal(err)
	}
	req := chain.PrepareRequest{Source: acct(payer.Address()), Payee: acct(payee.Address()), Amount: amount}

	newClient := func(rec *sequencer, validity uint32) *Client {
		c, err := New(ctx, Config{RPCURL: "https://soroban-testnet.stellar.org", Passphrase: network.TestNetworkPassphrase,
			ValidityLedgers: validity, HTTPClient: &http.Client{Transport: rec, Timeout: 30 * time.Second}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	sign := func(p chain.Prepared) chain.Signed {
		hash, err := hex.DecodeString(p.Hash.String())
		if err != nil {
			t.Fatal(err)
		}
		data, err := payer.Sign(hash)
		if err != nil {
			t.Fatal(err)
		}
		return chain.Signed{Payload: p.Payload, Signatures: []chain.Signature{{Account: req.Source, Data: data}}}
	}
	save := func(name string, signed chain.Signed, hash chain.TxHash, rec *sequencer, outcome error, extra map[string]any) {
		sigs := []map[string]string{}
		for _, s := range signed.Signatures {
			sigs = append(sigs, map[string]string{"account": s.Account.Address, "data": base64.StdEncoding.EncodeToString(s.Data)})
		}
		f := map[string]any{
			"scenario": name, "recorded": time.Now().UTC().Format(time.RFC3339), "hash": hash,
			"source": req.Source.Address, "payee": req.Payee.Address, "amount": req.Amount.Amount(), "asset": NativeID,
			"outcome": errString(outcome), "payload": base64.StdEncoding.EncodeToString(signed.Payload), "signatures": sigs,
			"calls": rec.one, "sequences": rec.seq,
		}
		for k, v := range extra {
			f[k] = v
		}
		b, err := json.MarshalIndent(f, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join("testdata", name+".json"), append(b, '\n'), 0o644); err != nil { //nolint:gosec // public test data
			t.Fatal(err)
		}
		t.Logf("%s: %s hash=%s", name, errString(outcome), hash)
	}
	wait := func(c *Client, hash chain.TxHash) {
		for i := 0; i < 30; i++ {
			if seen, err := c.landed(ctx, hash); err == nil && seen.found {
				return
			}
			time.Sleep(2 * time.Second)
		}
		t.Fatal("the transaction did not land")
	}

	// Two transactions prepared from the same account state: they share a sequence number, so only
	// one of them can land.
	rec := &sequencer{next: http.DefaultTransport, seq: map[string][]json.RawMessage{}, one: map[string]json.RawMessage{}}
	c := newClient(rec, 0)
	first, err := c.Prepare(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	req2 := req
	if req2.Amount, err = kernel.NewMoney(TestnetAssets()[0], 60_000_000); err != nil {
		t.Fatal(err)
	}
	second, err := c.Prepare(ctx, req2)
	if err != nil {
		t.Fatal(err)
	}
	// Prepare's own calls are not part of these fixtures.
	rec.seq = map[string][]json.RawMessage{}

	// 1. The ordinary submission: accepted, then read back by hash.
	signed := sign(first)
	hash, serr := c.Submit(ctx, signed)
	if serr != nil {
		t.Fatal(serr)
	}
	wait(c, hash)
	save("submit_ok", signed, hash, rec, serr, nil)

	// 2. The same transaction again after it landed: the real answer to a resubmission.
	rec2 := &sequencer{next: http.DefaultTransport, seq: map[string][]json.RawMessage{}, one: map[string]json.RawMessage{}}
	c2 := newClient(rec2, 0)
	hash2, serr2 := c2.Submit(ctx, signed)
	save("submit_again_after_landed", signed, hash, rec2, serr2, map[string]any{"returned": hash2})

	// 3. A transaction that shares its sequence number with one that landed: refused, not found.
	rec3 := &sequencer{next: http.DefaultTransport, seq: map[string][]json.RawMessage{}, one: map[string]json.RawMessage{}}
	c3 := newClient(rec3, 0)
	signed3 := sign(second)
	h3, serr3 := c3.Submit(ctx, signed3)
	if !errors.Is(serr3, chain.ErrAmbiguous) {
		t.Logf("expected an ambiguous result for the stale sequence while its window is open, got %v", serr3)
	}
	save("submit_bad_seq", signed3, chain.TxHash(second.Hash), rec3, serr3, map[string]any{"returned": h3})

	// 4. A transaction whose ledger window closed before it was sent.
	rec4 := &sequencer{next: http.DefaultTransport, seq: map[string][]json.RawMessage{}, one: map[string]json.RawMessage{}}
	c4 := newClient(rec4, 1)
	late, err := c4.Prepare(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	rec4.seq = map[string][]json.RawMessage{}
	time.Sleep(20 * time.Second)
	signed4 := sign(late)
	h4, serr4 := c4.Submit(ctx, signed4)
	save("submit_too_late", signed4, late.Hash, rec4, serr4, map[string]any{"returned": h4})
}

func errString(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}
