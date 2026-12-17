package stellar

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

var bg = context.Background()

// futurenet is the passphrase of Stellar's other test network, which is not the one this adapter serves.
const futurenet = "Test SDF Future Network ; October 2022"

// decode reads a prepared payload back into a transaction, as a signer or the network would.
func decode(t testing.TB, p chain.Prepared) *txnbuild.Transaction {
	t.Helper()
	gen, err := txnbuild.TransactionFromXDR(base64.StdEncoding.EncodeToString(p.Payload))
	if err != nil {
		t.Fatal(err)
	}
	tx, ok := gen.Transaction()
	if !ok {
		t.Fatal("not a plain transaction")
	}
	return tx
}

func TestPrepareReplaysTheRecordedNativePayment(t *testing.T) {
	f := loadFixture(t, "native_ok")
	srv := replay(t, f, nil)
	c := connect(t, srv)
	req := f.request(t)

	p, err := c.Prepare(bg, req)
	if err != nil {
		t.Fatal(err)
	}

	// The same inputs build the same transaction: the hash is the one recorded, and the one the
	// recorded transaction was submitted under on the real network.
	if p.Hash.String() != f.Hash {
		t.Errorf("hash = %s; recorded %s", p.Hash, f.Hash)
	}
	if p.ValidUntil != f.ValidUntil {
		t.Errorf("ValidUntil = %d; recorded %d", p.ValidUntil, f.ValidUntil)
	}
	tx := decode(t, p)
	if got, _ := tx.HashHex(network.TestNetworkPassphrase); got != p.Hash.String() {
		t.Errorf("hash %s is not the hash of the payload (%s)", p.Hash, got)
	}
	if len(tx.Signatures()) != 0 {
		t.Errorf("the payload carries %d signatures; it must be unsigned", len(tx.Signatures()))
	}
	if tx.SourceAccount().AccountID != req.Source.Address {
		t.Errorf("source = %s", tx.SourceAccount().AccountID)
	}
	// What the transaction can cost is the inclusion fee plus the simulated resource fee, once.
	var sim struct {
		MinResourceFee string `json:"minResourceFee"`
	}
	_ = json.Unmarshal(f.Calls["simulateTransaction"], &sim)
	if want := DefaultInclusionFee + mustInt(t, sim.MinResourceFee); tx.MaxFee() != want {
		t.Errorf("max fee = %d; want the inclusion fee plus the resource fee once, %d", tx.MaxFee(), want)
	}
	env := tx.ToXDR().V1.Tx
	if env.Cond.Type != xdr.PreconditionTypePrecondV2 || env.Cond.V2 == nil || env.Cond.V2.LedgerBounds == nil {
		t.Fatalf("no ledger bounds: %+v", env.Cond)
	}
	// The bounds are valid for ledgers below the maximum; ValidUntil is the last one that is valid.
	if lb := env.Cond.V2.LedgerBounds; lb.MinLedger != 0 || uint64(lb.MaxLedger) != p.ValidUntil+1 {
		t.Errorf("ledger bounds = %+v; the last valid ledger is %d", lb, p.ValidUntil)
	}
	if env.Memo.Type != xdr.MemoTypeMemoNone {
		t.Errorf("memo = %v; a contract call carries none", env.Memo.Type)
	}

	// The one operation is transfer(source, payee, amount) on the native asset's contract.
	ops := tx.Operations()
	if len(ops) != 1 {
		t.Fatalf("%d operations", len(ops))
	}
	inv, ok := ops[0].(*txnbuild.InvokeHostFunction)
	if !ok {
		t.Fatalf("operation is %T", ops[0])
	}
	call := inv.HostFunction.InvokeContract
	contract, ok := ContractAddress(req.Amount.Asset())
	if !ok || call == nil || call.ContractAddress.ContractId == nil {
		t.Fatal("no contract call")
	}
	if got := encodeContract(t, *call.ContractAddress.ContractId); got != contract {
		t.Errorf("contract = %s; want %s", got, contract)
	}
	if string(call.FunctionName) != "transfer" || len(call.Args) != 3 {
		t.Fatalf("call = %s with %d args", call.FunctionName, len(call.Args))
	}
	if a := call.Args[0].Address.AccountId.Address(); a != req.Source.Address {
		t.Errorf("from = %s", a)
	}
	if a := call.Args[1].Address.AccountId.Address(); a != req.Payee.Address {
		t.Errorf("to = %s", a)
	}
	if v := call.Args[2].I128; v.Hi != 0 || int64(v.Lo) != req.Amount.Amount() { //nolint:gosec // small test value
		t.Errorf("amount = %+v; want %d", v, req.Amount.Amount())
	}
	if len(inv.Auth) != 1 || inv.Auth[0].Credentials.Type != xdr.SorobanCredentialsTypeSorobanCredentialsSourceAccount {
		t.Errorf("auth = %+v; want the source account's own", inv.Auth)
	}

	// Who must sign, and nothing more.
	want := []chain.SigningRequirement{{Account: req.Source, Kind: chain.SignTransaction}}
	if len(p.Requirements) != 1 || p.Requirements[0] != want[0] {
		t.Errorf("requirements = %+v; want %+v", p.Requirements, want)
	}

	// The network was asked for what it needed, once: the passphrase at New, then the ledger, the
	// account and the simulation.
	for method, n := range map[string]int{"getNetwork": 1, "getLatestLedger": 1, "getLedgerEntries": 1, "simulateTransaction": 1} {
		if got := srv.count(method); got != n {
			t.Errorf("%s called %d times; want %d", method, got, n)
		}
	}
}

func mustInt(t testing.TB, s string) int64 {
	t.Helper()
	var n int64
	if _, err := fmt.Sscan(s, &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func encodeContract(t testing.TB, id xdr.ContractId) string {
	t.Helper()
	asset, ok := "", false
	for _, a := range TestnetAssets() {
		if s, found := ContractAddress(a); found {
			cid, err := decodeContract(s)
			if err != nil {
				t.Fatal(err)
			}
			if cid == id {
				asset, ok = s, true
			}
		}
	}
	if !ok {
		return fmt.Sprintf("an unknown contract %x", id[:4])
	}
	return asset
}

func TestPrepareRecordedSimulationFailuresAreSimulationFailures(t *testing.T) {
	for _, name := range []string{"insufficient_funds", "usdc_no_balance"} {
		t.Run(name, func(t *testing.T) {
			f := loadFixture(t, name)
			c := connect(t, replay(t, f, nil))
			p, err := c.Prepare(bg, f.request(t))
			if !errors.Is(err, chain.ErrSimulationFailed) || len(p.Payload) != 0 || p.Hash != "" {
				t.Fatalf("got %+v, %v; want ErrSimulationFailed and no payload", p, err)
			}
			// What the network said is not repeated.
			for _, leak := range []string{"HostError", "Contract", "#10", "#13"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("the error repeats provider text %q: %v", leak, err)
				}
			}
		})
	}
}

func TestPrepareAMissingSourceIsAccountNotFoundAndIsNotSimulated(t *testing.T) {
	f := loadFixture(t, "source_missing")
	srv := replay(t, f, nil)
	c := connect(t, srv)
	_, err := c.Prepare(bg, f.request(t))
	if !errors.Is(err, chain.ErrAccountNotFound) {
		t.Fatalf("err = %v", err)
	}
	if n := srv.count("simulateTransaction"); n != 0 {
		t.Errorf("simulated %d times for an account that does not exist", n)
	}
}

func TestPrepareAPayeeThatDoesNotExistYetIsPrepared(t *testing.T) {
	// Recorded on the testnet and then submitted: a transfer of lumens to an account that does not
	// exist creates it. The adapter does not refuse it; whether to is a policy for the payment
	// engine and for the pre-checks (E03-09).
	f := loadFixture(t, "payee_missing")
	c := connect(t, replay(t, f, nil))
	p, err := c.Prepare(bg, f.request(t))
	if err != nil || p.Hash.String() != f.Hash {
		t.Fatalf("got %+v, %v; want the recorded hash %s", p, err, f.Hash)
	}
}

func TestPrepareDoesNotAcceptARequestThatFailsBeforeTheNetwork(t *testing.T) {
	f := loadFixture(t, "native_ok")
	good := f.request(t)
	srv := replay(t, f, nil)
	c := connect(t, srv)
	base := srv.total() // the call New made to verify the network

	seed := keypair.MustRandom().Seed()
	other := keypair.MustRandom().Address()
	money := func(a kernel.Asset, n int64) kernel.Money {
		m, err := kernel.NewMoney(a, n)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	native := TestnetAssets()[0]
	usdc := TestnetAssets()[1]
	acct := func(address string) chain.Account {
		return chain.Account{Network: kernel.StellarTestnet, Address: address}
	}
	with := func(mut func(*chain.PrepareRequest)) chain.PrepareRequest {
		r := good
		mut(&r)
		return r
	}
	pubnet := kernel.Network("stellar:pubnet")
	pubnetAsset, err := kernel.NewAsset(pubnet, NativeID, Decimals)
	if err != nil {
		t.Fatal(err)
	}
	evm, err := kernel.NewAsset("eip155:1", NativeID, 18)
	if err != nil {
		t.Fatal(err)
	}
	sixDecimals, err := kernel.NewAsset(kernel.StellarTestnet, TestnetUSDCID, 6)
	if err != nil {
		t.Fatal(err)
	}
	unknownIssuer, err := kernel.NewAsset(kernel.StellarTestnet, "USDC:"+other, Decimals)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		req  chain.PrepareRequest
		want error
	}{
		"the zero request":           {chain.PrepareRequest{}, chain.ErrInvalidRequest},
		"an empty payee":             {with(func(r *chain.PrepareRequest) { r.Payee = acct("") }), chain.ErrInvalidRequest},
		"a malformed payee":          {with(func(r *chain.PrepareRequest) { r.Payee = acct(good.Payee.Address[:50]) }), chain.ErrInvalidRequest},
		"a payee in lower case":      {with(func(r *chain.PrepareRequest) { r.Payee = acct(strings.ToLower(good.Payee.Address)) }), chain.ErrInvalidRequest},
		"a secret seed as the payee": {with(func(r *chain.PrepareRequest) { r.Payee = acct(seed) }), chain.ErrInvalidRequest},
		"a contract as the payee": {with(func(r *chain.PrepareRequest) {
			r.Payee = acct("CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC")
		}), chain.ErrInvalidRequest},
		"the null account as the payee": {with(func(r *chain.PrepareRequest) {
			r.Payee = acct("GAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAWHF")
		}), chain.ErrInvalidRequest},
		"a malformed source":         {with(func(r *chain.PrepareRequest) { r.Source = acct("not an address") }), chain.ErrInvalidRequest},
		"the payee as the source":    {with(func(r *chain.PrepareRequest) { r.Payee = good.Source }), chain.ErrInvalidRequest},
		"a payee on another network": {with(func(r *chain.PrepareRequest) { r.Payee = chain.Account{Network: pubnet, Address: other} }), chain.ErrInvalidRequest},
		"a source on mainnet": {with(func(r *chain.PrepareRequest) {
			r.Source.Network = pubnet
			r.Payee.Network = pubnet
			r.Amount = money(pubnetAsset, 1)
		}), chain.ErrInvalidRequest},
		"the zero amount":               {with(func(r *chain.PrepareRequest) { r.Amount = money(native, 0) }), chain.ErrInvalidRequest},
		"no amount at all":              {with(func(r *chain.PrepareRequest) { r.Amount = kernel.Money{} }), chain.ErrInvalidRequest},
		"a reference":                   {with(func(r *chain.PrepareRequest) { r.Reference = "pi_0001" }), chain.ErrInvalidRequest},
		"an asset of another network":   {with(func(r *chain.PrepareRequest) { r.Amount = money(evm, 1) }), chain.ErrInvalidRequest},
		"an asset with the wrong scale": {with(func(r *chain.PrepareRequest) { r.Amount = money(sixDecimals, 1) }), chain.ErrUnsupportedAsset},
		"an issuer we do not carry":     {with(func(r *chain.PrepareRequest) { r.Amount = money(unknownIssuer, 1) }), chain.ErrUnsupportedAsset},
	}
	// Both assets that are carried are accepted by the checks (they would reach the network).
	_ = usdc
	for name, c2 := range cases {
		p, err := c.Prepare(bg, c2.req)
		if !errors.Is(err, c2.want) || len(p.Payload) != 0 {
			t.Errorf("%s: got %+v, %v; want %v and no payload", name, p, err, c2.want)
		}
		if strings.Contains(err.Error(), seed) {
			t.Errorf("%s: the error repeats the seed", name)
		}
	}
	if got := srv.total(); got != base {
		t.Errorf("%d network calls were made for requests that must fail first", got-base)
	}
}

func TestPrepareACancelledContextMakesNoCall(t *testing.T) {
	f := loadFixture(t, "native_ok")
	srv := replay(t, f, nil)
	c := connect(t, srv)
	base := srv.total()
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := c.Prepare(ctx, f.request(t)); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if _, err := c.Describe(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Describe: err = %v", err)
	}
	if srv.total() != base {
		t.Error("a call was made with a cancelled context")
	}
}

func TestPrepareStopsWhenTheContextEndsDuringACall(t *testing.T) {
	f := loadFixture(t, "native_ok")
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	srv := replay(t, f, map[string]func() answer{
		"simulateTransaction": func() answer {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return answer{err: "late"}
		},
	})
	c := connect(t, srv)
	t.Cleanup(func() { close(release) }) // runs before the client closes, which waits for the abandoned call
	ctx, cancel := context.WithTimeout(bg, 300*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.Prepare(ctx, f.request(t)); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v; want the context's", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Prepare did not return when its context ended")
	}
}

func TestPrepareAnUnreachableOrBrokenRPCIsUnavailableAndSaysNothingOfTheProvider(t *testing.T) {
	f := loadFixture(t, "native_ok")
	const provider = "PROVIDER-SECRET-DETAIL"
	for name, calls := range map[string]map[string]func() answer{
		"the ledger call fails":     {"getLatestLedger": func() answer { return answer{err: provider} }},
		"the account call fails":    {"getLedgerEntries": func() answer { return answer{err: provider} }},
		"the simulation fails":      {"simulateTransaction": func() answer { return answer{err: provider} }},
		"the ledger call is a 500":  {"getLatestLedger": func() answer { return answer{status: 500, err: provider} }},
		"the simulation is a 503":   {"simulateTransaction": func() answer { return answer{status: 503, err: provider} }},
		"the account entry is junk": {"getLedgerEntries": func() answer { return answer{result: map[string]any{"entries": []any{map[string]any{"xdr": "AAAA"}}}} }},
	} {
		c := connect(t, replay(t, f, calls))
		_, err := c.Prepare(bg, f.request(t))
		if !errors.Is(err, chain.ErrUnavailable) || strings.Contains(err.Error(), provider) {
			t.Errorf("%s: err = %v; want ErrUnavailable without provider text", name, err)
		}
	}
}

func TestNewNeedsAnEndpointThatIsTheTestnet(t *testing.T) {
	f := loadFixture(t, "native_ok")
	t.Run("an endpoint that reports the public network", func(t *testing.T) {
		srv := replay(t, f, map[string]func() answer{"getNetwork": func() answer {
			return answer{result: map[string]any{"passphrase": "Public Global Stellar Network ; September 2015", "protocolVersion": 30}}
		}})
		_, err := New(bg, Config{RPCURL: srv.URL, Passphrase: network.TestNetworkPassphrase})
		if !errors.Is(err, ErrNotTestnet) {
			t.Errorf("err = %v", err)
		}
		if srv.total() != 1 {
			t.Errorf("%d calls; want exactly the one that asks for the network", srv.total())
		}
	})
	t.Run("an endpoint that reports another test network", func(t *testing.T) {
		srv := replay(t, f, map[string]func() answer{"getNetwork": func() answer {
			return answer{result: map[string]any{"passphrase": futurenet, "protocolVersion": 30}}
		}})
		if _, err := New(bg, Config{RPCURL: srv.URL, Passphrase: network.TestNetworkPassphrase}); !errors.Is(err, ErrNotTestnet) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("an endpoint that does not answer", func(t *testing.T) {
		srv := replay(t, f, nil)
		srv.Close()
		if _, err := New(bg, Config{RPCURL: srv.URL, Passphrase: network.TestNetworkPassphrase}); !errors.Is(err, chain.ErrUnavailable) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("an endpoint that answers with an error", func(t *testing.T) {
		srv := replay(t, f, map[string]func() answer{"getNetwork": func() answer { return answer{err: "no"} }})
		if _, err := New(bg, Config{RPCURL: srv.URL, Passphrase: network.TestNetworkPassphrase}); !errors.Is(err, chain.ErrUnavailable) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestConfigRefusesWhatIsNotTheTestnetBeforeAnyCall(t *testing.T) {
	const ok = "http://127.0.0.1:1"
	for name, c := range map[string]struct {
		cfg  Config
		want error
	}{
		"the public passphrase":       {Config{RPCURL: ok, Passphrase: "Public Global Stellar Network ; September 2015"}, ErrNotTestnet},
		"the futurenet passphrase":    {Config{RPCURL: ok, Passphrase: futurenet}, ErrNotTestnet},
		"no passphrase":               {Config{RPCURL: ok}, ErrNotTestnet},
		"the passphrase in lower":     {Config{RPCURL: ok, Passphrase: strings.ToLower(network.TestNetworkPassphrase)}, ErrNotTestnet},
		"a mainnet endpoint":          {Config{RPCURL: "https://soroban-rpc.mainnet.stellar.gateway.fm", Passphrase: network.TestNetworkPassphrase}, ErrNotTestnet},
		"a pubnet endpoint":           {Config{RPCURL: "https://rpc.PUBNET.example.com/v1", Passphrase: network.TestNetworkPassphrase}, ErrNotTestnet},
		"mainnet in the path":         {Config{RPCURL: "https://rpc.example.com/mainnet", Passphrase: network.TestNetworkPassphrase}, ErrNotTestnet},
		"no endpoint":                 {Config{Passphrase: network.TestNetworkPassphrase}, nil},
		"an endpoint with user info":  {Config{RPCURL: "https://" + "user" + ":" + "x" + "@rpc.example.com", Passphrase: network.TestNetworkPassphrase}, nil},
		"plain http to a remote host": {Config{RPCURL: "http://rpc.example.com", Passphrase: network.TestNetworkPassphrase}, nil},
		"a file URL":                  {Config{RPCURL: "file:///etc/passwd", Passphrase: network.TestNetworkPassphrase}, nil},
		"not a URL":                   {Config{RPCURL: "soroban-testnet.stellar.org", Passphrase: network.TestNetworkPassphrase}, nil},
		"too many validity ledgers":   {Config{RPCURL: ok, Passphrase: network.TestNetworkPassphrase, ValidityLedgers: MaxValidityLedgers + 1}, nil},
		"an inclusion fee below 100":  {Config{RPCURL: ok, Passphrase: network.TestNetworkPassphrase, InclusionFee: 99}, nil},
		"a limit below the fee":       {Config{RPCURL: ok, Passphrase: network.TestNetworkPassphrase, InclusionFee: 5000, MaxFee: 4000}, nil},
	} {
		start := time.Now()
		_, err := New(bg, c.cfg)
		if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
			t.Errorf("%s: err = %v", name, err)
		}
		if errors.Is(err, chain.ErrUnavailable) {
			t.Errorf("%s: the endpoint was called (ErrUnavailable), the config was not refused first", name)
		}
		if time.Since(start) > time.Second {
			t.Errorf("%s: took %v, so a connection was probably attempted", name, time.Since(start))
		}
	}
}

func TestDescribe(t *testing.T) {
	f := loadFixture(t, "native_ok")
	c := connect(t, replay(t, f, nil))
	d, err := c.Describe(bg)
	if err != nil {
		t.Fatal(err)
	}
	if d.Network != kernel.StellarTestnet || d.Finality.Confirmations != 0 {
		t.Errorf("description = %+v", d)
	}
	want := TestnetAssets()
	if len(d.Assets) != len(want) {
		t.Fatalf("assets = %v", d.Assets)
	}
	for i := range want {
		if d.Assets[i] != want[i] || d.Assets[i].Decimals() != 7 {
			t.Errorf("asset %d = %v", i, d.Assets[i])
		}
	}
	d.Assets[0] = kernel.Asset{} // a caller's change must not reach the client
	if again, _ := c.Describe(bg); again.Assets[0] != want[0] {
		t.Error("Describe hands out the client's own slice")
	}
}

func TestPrepareIsSafeForConcurrentUse(t *testing.T) {
	f := loadFixture(t, "native_ok")
	c := connect(t, replay(t, f, nil))
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := c.Prepare(bg, f.request(t))
			if err != nil || p.Hash.String() != f.Hash {
				t.Errorf("got %v, %v", p.Hash, err)
			}
		}()
	}
	wg.Wait()
}

// --- a wrong or hostile RPC: what the simulation says is checked, not trusted ---

// simulation rewrites the recorded simulateTransaction answer.
func simulation(t testing.TB, f fixture, change func(m map[string]any)) map[string]func() answer {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(f.Calls["simulateTransaction"], &m); err != nil {
		t.Fatal(err)
	}
	change(m)
	return map[string]func() answer{"simulateTransaction": func() answer { return answer{result: m} }}
}

func firstAuth(t testing.TB, m map[string]any) xdr.SorobanAuthorizationEntry {
	t.Helper()
	res := m["results"].([]any)[0].(map[string]any)
	var e xdr.SorobanAuthorizationEntry
	if err := xdr.SafeUnmarshalBase64(res["auth"].([]any)[0].(string), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func setAuth(t testing.TB, m map[string]any, entries ...xdr.SorobanAuthorizationEntry) {
	t.Helper()
	enc := make([]any, 0, len(entries))
	for _, e := range entries {
		s, err := xdr.MarshalBase64(e)
		if err != nil {
			t.Fatal(err)
		}
		enc = append(enc, s)
	}
	m["results"].([]any)[0].(map[string]any)["auth"] = enc
}

func TestPrepareDoesNotTrustASimulationThatSaysMoreOrOtherThanThePayment(t *testing.T) {
	f := loadFixture(t, "native_ok")
	otherAccount := xdr.MustAddress(keypair.MustRandom().Address())
	cases := map[string]struct {
		change func(m map[string]any)
		want   error
	}{
		"a fee above the limit":      {func(m map[string]any) { m["minResourceFee"] = "99999999999" }, chain.ErrSimulationFailed},
		"a fee that fills the limit": {func(m map[string]any) { m["minResourceFee"] = fmt.Sprint(DefaultMaxFee) }, chain.ErrSimulationFailed},
		"a zero fee":                 {func(m map[string]any) { m["minResourceFee"] = "0" }, chain.ErrUnavailable},
		"a negative fee":             {func(m map[string]any) { m["minResourceFee"] = "-5" }, chain.ErrUnavailable},
		"no results":                 {func(m map[string]any) { m["results"] = []any{} }, chain.ErrUnavailable},
		"two results":                {func(m map[string]any) { r := m["results"].([]any); m["results"] = append(r, r[0]) }, chain.ErrUnavailable},
		"resource data that is junk": {func(m map[string]any) { m["transactionData"] = "not xdr" }, chain.ErrUnavailable},
		"a restore preamble": {func(m map[string]any) {
			m["restorePreamble"] = map[string]any{"transactionData": "AAAA", "minResourceFee": "100"}
		}, chain.ErrSimulationFailed},
		"an error with a fee":           {func(m map[string]any) { m["error"] = "HostError" }, chain.ErrSimulationFailed},
		"an authorization that is junk": {func(m map[string]any) { m["results"].([]any)[0].(map[string]any)["auth"] = []any{"not xdr"} }, chain.ErrUnavailable},
		"address credentials": {func(m map[string]any) {
			e := firstAuth(t, m)
			e.Credentials = xdr.SorobanCredentials{
				Type: xdr.SorobanCredentialsTypeSorobanCredentialsAddress,
				Address: &xdr.SorobanAddressCredentials{
					Address:   xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &otherAccount},
					Signature: xdr.ScVal{Type: xdr.ScValTypeScvVoid},
				},
			}
			setAuth(t, m, e)
		}, chain.ErrSimulationFailed},
		"an authorization for another contract": {func(m map[string]any) {
			e := firstAuth(t, m)
			e.RootInvocation.Function.ContractFn.ContractAddress.ContractId = &xdr.ContractId{9}
			setAuth(t, m, e)
		}, chain.ErrSimulationFailed},
		"an authorization for another function": {func(m map[string]any) {
			e := firstAuth(t, m)
			e.RootInvocation.Function.ContractFn.FunctionName = "burn"
			setAuth(t, m, e)
		}, chain.ErrSimulationFailed},
		"an authorization for another payee": {func(m map[string]any) {
			e := firstAuth(t, m)
			e.RootInvocation.Function.ContractFn.Args[1] = accountVal(keypair.MustRandom().Address())
			setAuth(t, m, e)
		}, chain.ErrSimulationFailed},
		"an authorization for another amount": {func(m map[string]any) {
			e := firstAuth(t, m)
			e.RootInvocation.Function.ContractFn.Args[2] = i128(1_000_000_000_000)
			setAuth(t, m, e)
		}, chain.ErrSimulationFailed},
		"an authorization with an argument missing": {func(m map[string]any) {
			e := firstAuth(t, m)
			e.RootInvocation.Function.ContractFn.Args = e.RootInvocation.Function.ContractFn.Args[:2]
			setAuth(t, m, e)
		}, chain.ErrSimulationFailed},
		"an authorization that authorizes more underneath": {func(m map[string]any) {
			e := firstAuth(t, m)
			e.RootInvocation.SubInvocations = []xdr.SorobanAuthorizedInvocation{e.RootInvocation}
			setAuth(t, m, e)
		}, chain.ErrSimulationFailed},
	}
	for name, c2 := range cases {
		t.Run(name, func(t *testing.T) {
			c := connect(t, replay(t, f, simulation(t, f, c2.change)))
			p, err := c.Prepare(bg, f.request(t))
			if !errors.Is(err, c2.want) || len(p.Payload) != 0 {
				t.Errorf("got %v, %v; want %v and no payload", p.Hash, err, c2.want)
			}
		})
	}
}

func TestPrepareAcceptsASimulationWithNoAuthorizationEntries(t *testing.T) {
	// A simulation may list none; the transaction is then signed by its source alone.
	f := loadFixture(t, "native_ok")
	c := connect(t, replay(t, f, simulation(t, f, func(m map[string]any) { delete(m["results"].([]any)[0].(map[string]any), "auth") })))
	p, err := c.Prepare(bg, f.request(t))
	if err != nil {
		t.Fatal(err)
	}
	if inv := decode(t, p).Operations()[0].(*txnbuild.InvokeHostFunction); len(inv.Auth) != 0 {
		t.Errorf("auth = %v", inv.Auth)
	}
}

func TestPrepareCapsTheResourceFeeTheDataNames(t *testing.T) {
	// The data inside the simulation carries its own resource fee, the one the SDK adds to the
	// transaction's fee; it is held to the limit like the figure beside it, and a negative one
	// (which would lower the fee below what was simulated) is refused.
	f := loadFixture(t, "native_ok")
	for name, fee := range map[string]int64{"above the limit": DefaultMaxFee + 1, "negative": -1} {
		c := connect(t, replay(t, f, simulation(t, f, func(m map[string]any) {
			var data xdr.SorobanTransactionData
			if err := xdr.SafeUnmarshalBase64(m["transactionData"].(string), &data); err != nil {
				t.Fatal(err)
			}
			data.ResourceFee = xdr.Int64(fee)
			s, err := xdr.MarshalBase64(data)
			if err != nil {
				t.Fatal(err)
			}
			m["transactionData"] = s
		})))
		if _, err := c.Prepare(bg, f.request(t)); !errors.Is(err, chain.ErrSimulationFailed) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestPrepareAUSDCPaymentIsBuiltForTheUSDCContract(t *testing.T) {
	// SYNTHETIC: no USDC payment could be simulated on the testnet (the faucet for testnet USDC is
	// outside this program), so the simulation answer is the recorded native one with the
	// authorization rewritten for the USDC contract. It shows the adapter builds and checks a USDC
	// transfer through the same path; it is not evidence about the network.
	f := loadFixture(t, "native_ok")
	usdc := TestnetAssets()[1]
	contract, _ := ContractAddress(usdc)
	cid, err := decodeContract(contract)
	if err != nil {
		t.Fatal(err)
	}
	m, err := kernel.NewMoney(usdc, f.Amount)
	if err != nil {
		t.Fatal(err)
	}
	req := f.request(t)
	req.Amount = m
	rewrite := simulation(t, f, func(m map[string]any) {
		e := firstAuth(t, m)
		e.RootInvocation.Function.ContractFn.ContractAddress.ContractId = &cid
		setAuth(t, m, e)
	})
	c := connect(t, replay(t, f, rewrite))
	p, err := c.Prepare(bg, req)
	if err != nil {
		t.Fatal(err)
	}
	call := decode(t, p).Operations()[0].(*txnbuild.InvokeHostFunction).HostFunction.InvokeContract
	if *call.ContractAddress.ContractId != cid {
		t.Errorf("the payment is for contract %x, not the USDC contract", call.ContractAddress.ContractId[:4])
	}
	// And the native recording is refused for it: its authorization is for the other contract.
	c2 := connect(t, replay(t, f, nil))
	if _, err := c2.Prepare(bg, req); !errors.Is(err, chain.ErrSimulationFailed) {
		t.Errorf("the native authorization was accepted for a USDC payment: %v", err)
	}
}

func TestOwnsTheCallRefusesAFunctionThatIsNotAContractCall(t *testing.T) {
	// It cannot go through the fake RPC: such an entry does not even encode without a body.
	f := loadFixture(t, "native_ok")
	var m map[string]any
	if err := json.Unmarshal(f.Calls["simulateTransaction"], &m); err != nil {
		t.Fatal(err)
	}
	e := firstAuth(t, m)
	c := connect(t, replay(t, f, nil))
	in, err := c.check(f.request(t))
	if err != nil {
		t.Fatal(err)
	}
	if !ownsTheCall(e, in) {
		t.Fatal("the recorded authorization is not accepted")
	}
	e.RootInvocation.Function = xdr.SorobanAuthorizedFunction{Type: xdr.SorobanAuthorizedFunctionTypeSorobanAuthorizedFunctionTypeCreateContractHostFn}
	if ownsTheCall(e, in) {
		t.Error("an entry that creates a contract was accepted")
	}
	e.RootInvocation.Function = xdr.SorobanAuthorizedFunction{Type: xdr.SorobanAuthorizedFunctionTypeSorobanAuthorizedFunctionTypeContractFn} // no body
	if ownsTheCall(e, in) {
		t.Error("an entry with no call was accepted")
	}
}

// --- findings of the review of #158 ---

func TestPrepareRefusesALatestLedgerThatCannotBeBoundedSafely(t *testing.T) {
	// A bound that wrapped to 0 is read by the SDK as "no bound": a transaction that never expires.
	f := loadFixture(t, "native_ok")
	for name, seq := range map[string]uint64{
		"zero":                          0,
		"one that wraps to the bound 0": uint64(math.MaxUint32) - DefaultValidityLedgers,
		"the largest sequence":          math.MaxUint32,
	} {
		c := connect(t, replay(t, f, map[string]func() answer{"getLatestLedger": func() answer {
			return answer{result: map[string]any{"id": "00", "protocolVersion": 25, "sequence": seq}}
		}}))
		p, err := c.Prepare(bg, f.request(t))
		if !errors.Is(err, chain.ErrUnavailable) || len(p.Payload) != 0 {
			t.Errorf("%s: got %d, %v; want ErrUnavailable and no payload", name, p.ValidUntil, err)
		}
	}
	// The highest sequence that still has room for its whole window is accepted, with a bound.
	seq := uint64(math.MaxUint32) - DefaultValidityLedgers - 1
	c := connect(t, replay(t, f, map[string]func() answer{"getLatestLedger": func() answer {
		return answer{result: map[string]any{"id": "00", "protocolVersion": 25, "sequence": seq}}
	}}))
	p, err := c.Prepare(bg, f.request(t))
	if err != nil {
		t.Fatal(err)
	}
	lb := decode(t, p).ToXDR().V1.Tx.Cond.V2
	if lb == nil || lb.LedgerBounds == nil || uint64(lb.LedgerBounds.MaxLedger) != seq+DefaultValidityLedgers+1 || p.ValidUntil != seq+DefaultValidityLedgers {
		t.Errorf("bounds = %+v, ValidUntil = %d", lb, p.ValidUntil)
	}
}

func TestPrepareRefusesAnAccountEntryForAnotherAccount(t *testing.T) {
	f := loadFixture(t, "native_ok")
	other := keypair.MustRandom().Address()
	var m struct {
		Entries []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(f.Calls["getLedgerEntries"], &m); err != nil || len(m.Entries) == 0 {
		t.Fatal(err)
	}
	var data xdr.LedgerEntryData
	if err := xdr.SafeUnmarshalBase64(m.Entries[0]["xdr"].(string), &data); err != nil {
		t.Fatal(err)
	}
	data.Account.AccountId = xdr.MustAddress(other)
	enc, err := xdr.MarshalBase64(data)
	if err != nil {
		t.Fatal(err)
	}
	m.Entries[0]["xdr"] = enc
	c := connect(t, replay(t, f, map[string]func() answer{"getLedgerEntries": func() answer { return answer{result: m} }}))
	if _, err := c.Prepare(bg, f.request(t)); !errors.Is(err, chain.ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
}

func TestPrepareRefusesResourceDataThatOffersLessThanTheSimulatedMinimum(t *testing.T) {
	f := loadFixture(t, "native_ok")
	var sim struct {
		MinResourceFee string `json:"minResourceFee"`
	}
	if err := json.Unmarshal(f.Calls["simulateTransaction"], &sim); err != nil {
		t.Fatal(err)
	}
	min := mustInt(t, sim.MinResourceFee)
	for name, c := range map[string]struct {
		fee  int64
		want error
	}{"one stroop short": {min - 1, chain.ErrSimulationFailed}, "far short": {1, chain.ErrSimulationFailed}, "exactly the minimum": {min, nil}} {
		srv := replay(t, f, simulation(t, f, func(m map[string]any) {
			var data xdr.SorobanTransactionData
			if err := xdr.SafeUnmarshalBase64(m["transactionData"].(string), &data); err != nil {
				t.Fatal(err)
			}
			data.ResourceFee = xdr.Int64(c.fee)
			s, err := xdr.MarshalBase64(data)
			if err != nil {
				t.Fatal(err)
			}
			m["transactionData"] = s
		}))
		if _, err := connect(t, srv).Prepare(bg, f.request(t)); !errors.Is(err, c.want) && (c.want != nil || err != nil) {
			t.Errorf("%s: err = %v; want %v", name, err, c.want)
		}
	}
}

func TestACallWithNoDeadlineIsCutOff(t *testing.T) {
	// Neither the caller's context nor a caller's HTTP client brings a limit: the call still ends.
	old := callTimeout
	callTimeout = 200 * time.Millisecond
	t.Cleanup(func() { callTimeout = old })
	f := loadFixture(t, "native_ok")
	release := make(chan struct{})
	srv := replay(t, f, map[string]func() answer{"getLatestLedger": func() answer { <-release; return answer{err: "late"} }})
	c, err := New(bg, Config{RPCURL: srv.URL, Passphrase: network.TestNetworkPassphrase, HTTPClient: &http.Client{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { close(release); _ = c.Close() })
	done := make(chan error, 1)
	go func() { _, err := c.Prepare(bg, f.request(t)); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, chain.ErrUnavailable) {
			t.Errorf("err = %v; want ErrUnavailable, the caller's context did not end", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Prepare waited with no limit")
	}
}
