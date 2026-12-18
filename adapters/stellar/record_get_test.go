//go:build record

package stellar

// Records the Get fixtures against the real Stellar testnet: a payment that succeeded, one that was
// included and failed, and a hash nobody has sent. Throwaway accounts funded by friendbot; the
// fixtures keep the answers of getTransaction, trimmed to the fields Get reads.
//
//	ORBITPAY_RECORD=1 go test -tags record -run TestRecordGetFixtures -count=1 ./adapters/stellar

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

func TestRecordGetFixtures(t *testing.T) {
	if os.Getenv("ORBITPAY_RECORD") != "1" {
		t.Skip("set ORBITPAY_RECORD=1 to record against the Stellar testnet")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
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

	client := func(rec *sequencer) *Client {
		c, err := New(ctx, Config{RPCURL: "https://soroban-testnet.stellar.org", Passphrase: network.TestNetworkPassphrase,
			HTTPClient: &http.Client{Transport: rec, Timeout: 30 * time.Second}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	newRec := func() *sequencer {
		return &sequencer{next: http.DefaultTransport, seq: map[string][]json.RawMessage{}, one: map[string]json.RawMessage{},
			keep: map[string][]string{"getTransaction": {"status", "txHash", "ledger", "latestLedger", "createdAt", "applicationOrder", "feeBump", "envelopeXdr", "resultXdr", "resultMetaXdr"}}}
	}
	signPayload := func(payload []byte, hash string) chain.Signed {
		hb, err := hex.DecodeString(hash)
		if err != nil {
			t.Fatal(err)
		}
		data, err := payer.Sign(hb)
		if err != nil {
			t.Fatal(err)
		}
		return chain.Signed{Payload: payload, Signatures: []chain.Signature{{Account: req.Source, Data: data}}}
	}
	save := func(name string, hash string, rec *sequencer, extra map[string]any) {
		f := map[string]any{
			"scenario": name, "recorded": time.Now().UTC().Format(time.RFC3339), "hash": hash,
			"source": req.Source.Address, "payee": req.Payee.Address, "amount": req.Amount.Amount(), "asset": NativeID,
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
		t.Logf("%s: hash=%s", name, hash)
	}
	landAndRead := func(name string, signed chain.Signed, hash chain.TxHash) {
		rec := newRec()
		c := client(rec)
		if _, err := c.Submit(ctx, signed); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for i := 0; i < 30; i++ {
			if seen, err := c.landed(ctx, hash); err == nil && seen.found {
				break
			}
			time.Sleep(2 * time.Second)
		}
		// Only the last read, the one that found it, is the fixture.
		if got := rec.seq["getTransaction"]; len(got) > 1 {
			rec.seq["getTransaction"] = got[len(got)-1:]
		}
		save(name, hash.String(), rec, nil)
	}

	base := client(newRec())
	// A payment that succeeds.
	ok, err := base.Prepare(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	landAndRead("get_success", signPayload(ok.Payload, ok.Hash.String()), ok.Hash)

	// A payment that is included and fails: the resources it declares are far too small, which the
	// network can only find out when it runs it.
	bad, err := base.Prepare(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	var env xdr.TransactionEnvelope
	if err := xdr.SafeUnmarshal(bad.Payload, &env); err != nil {
		t.Fatal(err)
	}
	env.V1.Tx.Ext.SorobanData.Resources.Instructions = 1
	mutated, err := env.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	gen, err := txnbuild.TransactionFromXDR(base64.StdEncoding.EncodeToString(mutated))
	if err != nil {
		t.Fatal(err)
	}
	tx, _ := gen.Transaction()
	badHash, err := tx.HashHex(network.TestNetworkPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	landAndRead("get_failed", signPayload(mutated, badHash), chain.TxHash(badHash))

	// A hash that nobody sent.
	rec := newRec()
	c := client(rec)
	var h [32]byte
	copy(h[:], []byte(time.Now().UTC().Format(time.RFC3339Nano)))
	unknown := hex.EncodeToString(h[:])
	if _, err := c.landed(ctx, chain.TxHash(unknown)); err != nil {
		t.Fatal(err)
	}
	save("get_not_found", unknown, rec, nil)
}
