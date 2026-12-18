//go:build record

package stellar

// This file regenerates the fixtures in testdata. It talks to the public Stellar testnet (its RPC
// and its faucet), creates throwaway accounts whose keys exist only in this process, and writes the
// RPC answers it saw, nothing else. It is not part of any normal run:
//
//	ORBITPAY_RECORD=1 go test -tags record -run TestRecordFixtures -count=1 ./adapters/stellar
//
// The recorded accounts are public data on a test network and hold nothing of value.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/txnbuild"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

type capture struct {
	next  http.RoundTripper
	mu    sync.Mutex
	calls map[string]json.RawMessage
}

func (c *capture) RoundTrip(r *http.Request) (*http.Response, error) {
	var req struct {
		Method string `json:"method"`
	}
	if r.Body != nil {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &req)
		r.Body = io.NopCloser(bytes.NewReader(b))
	}
	resp, err := c.next.RoundTrip(r)
	if err != nil || req.Method == "" {
		return resp, err
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(b))
	var env struct {
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(b, &env) == nil && env.Result != nil {
		c.mu.Lock()
		c.calls[req.Method] = env.Result
		c.mu.Unlock()
	}
	return resp, nil
}

// trim keeps what Prepare reads from the answers and drops the rest (a getLatestLedger answer
// carries the whole ledger header, nearly a megabyte), plus the calls the submission added.
func (c *capture) trim() {
	keep := map[string][]string{
		"getNetwork":          {"passphrase", "protocolVersion", "friendbotUrl"},
		"getLatestLedger":     {"id", "protocolVersion", "sequence"},
		"getLedgerEntries":    nil,
		"simulateTransaction": {"error", "transactionData", "minResourceFee", "results", "latestLedger", "restorePreamble"},
	}
	for method, raw := range c.calls {
		fields, ok := keep[method]
		if !ok {
			delete(c.calls, method)
			continue
		}
		if fields == nil {
			continue
		}
		var all map[string]json.RawMessage
		if json.Unmarshal(raw, &all) != nil {
			continue
		}
		slim := map[string]json.RawMessage{}
		for _, f := range fields {
			if v, ok := all[f]; ok {
				slim[f] = v
			}
		}
		c.calls[method], _ = json.Marshal(slim)
	}
}

func fundAccount(t *testing.T, address string) {
	t.Helper()
	resp, err := http.Get("https://friendbot.stellar.org/?addr=" + url.QueryEscape(address))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("friendbot: %s", resp.Status)
	}
}

func TestRecordFixtures(t *testing.T) {
	if os.Getenv("ORBITPAY_RECORD") != "1" {
		t.Skip("set ORBITPAY_RECORD=1 to record against the Stellar testnet")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	payer, payee, ghost, missing := keypair.MustRandom(), keypair.MustRandom(), keypair.MustRandom(), keypair.MustRandom()
	fundAccount(t, payer.Address())
	fundAccount(t, payee.Address())
	// ghost is a payee that does not exist yet (the payment creates it); missing is never funded or
	// paid and stays absent from the ledger.

	acct := func(a string) chain.Account { return chain.Account{Network: kernel.StellarTestnet, Address: a} }
	native, usdc := TestnetAssets()[0], TestnetAssets()[1]
	money := func(a kernel.Asset, stroops int64) kernel.Money {
		m, err := kernel.NewMoney(a, stroops)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	scenarios := []struct {
		name string
		req  chain.PrepareRequest
	}{
		{"native_ok", chain.PrepareRequest{Source: acct(payer.Address()), Payee: acct(payee.Address()), Amount: money(native, 50_000_000)}},
		{"payee_missing", chain.PrepareRequest{Source: acct(payer.Address()), Payee: acct(ghost.Address()), Amount: money(native, 50_000_000)}},
		{"insufficient_funds", chain.PrepareRequest{Source: acct(payer.Address()), Payee: acct(payee.Address()), Amount: money(native, 900_000_000_000_000)}},
		{"usdc_no_balance", chain.PrepareRequest{Source: acct(payer.Address()), Payee: acct(payee.Address()), Amount: money(usdc, 10_000_000)}},
		{"source_missing", chain.PrepareRequest{Source: acct(missing.Address()), Payee: acct(payee.Address()), Amount: money(native, 50_000_000)}},
	}
	for _, sc := range scenarios {
		cap := &capture{next: http.DefaultTransport, calls: map[string]json.RawMessage{}}
		c, err := New(ctx, Config{RPCURL: "https://soroban-testnet.stellar.org", Passphrase: network.TestNetworkPassphrase,
			HTTPClient: &http.Client{Transport: cap, Timeout: 30 * time.Second}})
		if err != nil {
			t.Fatal(err)
		}
		prepared, perr := c.Prepare(ctx, sc.req)
		var landed any
		if perr == nil && (sc.name == "native_ok" || sc.name == "payee_missing") {
			landed = signSubmitAndRead(ctx, t, c, payer, prepared)
		}
		_ = c.Close()
		cap.trim()
		fixture := map[string]any{
			"scenario": sc.name,
			"recorded": time.Now().UTC().Format(time.RFC3339),
			"source":   sc.req.Source.Address, "payee": sc.req.Payee.Address, "amount": sc.req.Amount.Amount(),
			"reference": sc.req.Reference, "asset": sc.req.Amount.Asset().ID(),
			"outcome": fmt.Sprint(perr), "hash": prepared.Hash, "validUntil": prepared.ValidUntil,
			"submittedAfterwards": landed,
			"calls":               cap.calls,
		}
		b, err := json.MarshalIndent(fixture, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join("testdata", sc.name+".json"), append(b, '\n'), 0o644); err != nil { //nolint:gosec // public test data
			t.Fatal(err)
		}
		t.Logf("%s: err=%v hash=%s", sc.name, perr, prepared.Hash)
	}
}

// signSubmitAndRead proves a prepared payload is one the network accepts: it signs with the
// throwaway payer key, submits, waits and reads the result back. The recorded fixture keeps the
// outcome, so what the tests assume about Prepare's output was checked against the real network.
func signSubmitAndRead(ctx context.Context, t *testing.T, c *Client, payer *keypair.Full, p chain.Prepared) map[string]any {
	t.Helper()
	gen, err := txnbuild.TransactionFromXDR(base64.StdEncoding.EncodeToString(p.Payload))
	if err != nil {
		t.Fatal(err)
	}
	tx, ok := gen.Transaction()
	if !ok {
		t.Fatal("not a plain transaction")
	}
	hash, err := tx.HashHex(network.TestNetworkPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := tx.Sign(network.TestNetworkPassphrase, payer)
	if err != nil {
		t.Fatal(err)
	}
	b64, err := signed.Base64()
	if err != nil {
		t.Fatal(err)
	}
	send, err := call[protocol.SendTransactionResponse](ctx, c.rpc, protocol.SendTransactionMethodName, protocol.SendTransactionRequest{Transaction: b64})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]any{"hashMatchesPrepared": hash == p.Hash.String(), "sendStatus": send.Status, "errorResult": send.ErrorResultXDR}
	if send.Status == "PENDING" {
		for i := 0; i < 30; i++ {
			got, err := call[protocol.GetTransactionResponse](ctx, c.rpc, protocol.GetTransactionMethodName, protocol.GetTransactionRequest{Hash: hash})
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != protocol.TransactionStatusNotFound {
				out["status"], out["ledger"], out["withinValidUntil"] = got.Status, got.Ledger, uint64(got.Ledger) <= p.ValidUntil
				break
			}
			time.Sleep(2 * time.Second)
		}
	}
	return out
}
