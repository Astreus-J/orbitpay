package stellar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

// What follows reads real answers of the testnet (get_success, get_failed, get_not_found, recorded
// with throwaway accounts) and, for what the testnet cannot be asked to produce, answers built
// around transactions made here.

func readFixture(t testing.TB, name string) (chain.TxResult, *rpcServer, error) {
	t.Helper()
	f := loadFixture(t, name)
	srv := replay(t, f, nil)
	res, err := connect(t, srv).Get(bg, chain.TxHash(f.Hash))
	return res, srv, err
}

func TestGetASucceededPaymentReportsWhatTheChainRecorded(t *testing.T) {
	f := loadFixture(t, "get_success")
	res, srv, err := readFixture(t, "get_success")
	if err != nil {
		t.Fatal(err)
	}
	want := f.request(t)
	if res.Status != chain.StatusSucceeded || res.Hash.String() != f.Hash || res.Reason != "" || res.Reference != "" {
		t.Errorf("got %+v", res)
	}
	if res.Source != want.Source || res.Payee != want.Payee || res.Amount != want.Amount {
		t.Errorf("facts: source %v, payee %v, amount %v; want %v, %v, %v", res.Source, res.Payee, res.Amount, want.Source, want.Payee, want.Amount)
	}
	if res.Ledger == 0 {
		t.Error("no ledger")
	}
	if srv.count("getTransaction") != 1 {
		t.Errorf("read %d times", srv.count("getTransaction"))
	}
}

func TestGetAFailedPaymentIsFailedWithAReasonAndWhatItTried(t *testing.T) {
	f := loadFixture(t, "get_failed")
	res, _, err := readFixture(t, "get_failed")
	if err != nil {
		t.Fatal(err)
	}
	want := f.request(t)
	if res.Status != chain.StatusFailed || res.Reason != "TxFailed/ResourceLimitExceeded" {
		t.Errorf("status %q, reason %q", res.Status, res.Reason)
	}
	// What it tried to do is still on the record; it did not happen, which is what the status says.
	if res.Source != want.Source || res.Payee != want.Payee || res.Amount != want.Amount {
		t.Errorf("facts: %v %v %v", res.Source, res.Payee, res.Amount)
	}
}

func TestGetAnUnknownHashIsNotFoundNotAnError(t *testing.T) {
	f := loadFixture(t, "get_not_found")
	res, _, err := readFixture(t, "get_not_found")
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != chain.StatusNotFound || res.Hash.String() != f.Hash || res.Ledger != 0 || res.Source != (chain.Account{}) || !res.Amount.IsZero() || len(res.Raw) == 0 {
		t.Errorf("got %+v", res)
	}
}

func TestGetKeepsTheNetworksAnswerAsEvidence(t *testing.T) {
	f := loadFixture(t, "get_success")
	res, _, err := readFixture(t, "get_success")
	if err != nil {
		t.Fatal(err)
	}
	var recorded, kept map[string]any
	if err := json.Unmarshal(f.Sequences["getTransaction"][0], &recorded); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(res.Raw, &kept); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"envelopeXdr", "resultXdr", "resultMetaXdr", "txHash", "status"} {
		if kept[k] != recorded[k] {
			t.Errorf("%s was not kept as the network gave it", k)
		}
	}
	// Reading the same answer twice leaves the same bytes.
	again, _, _ := readFixture(t, "get_success")
	if string(again.Raw) != string(res.Raw) {
		t.Error("the evidence is not stable")
	}
}

// ----- answers built around transactions made here -----

// onChain is a transaction as the RPC would hand it back.
type onChain struct {
	hash, envelope string
}

func build(t testing.TB, source string, ops ...txnbuild.Operation) onChain {
	t.Helper()
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount: &txnbuild.SimpleAccount{AccountID: source, Sequence: 7}, IncrementSequenceNum: true,
		Operations: ops, BaseFee: 1000,
		Preconditions: txnbuild.Preconditions{TimeBounds: txnbuild.NewInfiniteTimeout(), LedgerBounds: &txnbuild.LedgerBounds{MaxLedger: 1000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return wrap(t, tx)
}

func wrap(t testing.TB, tx *txnbuild.Transaction) onChain {
	t.Helper()
	h, err := tx.HashHex(network.TestNetworkPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	e, err := tx.Base64()
	if err != nil {
		t.Fatal(err)
	}
	return onChain{hash: h, envelope: e}
}

func opResult(code xdr.InvokeHostFunctionResultCode) xdr.OperationResult {
	r := xdr.InvokeHostFunctionResult{Code: code}
	if code == xdr.InvokeHostFunctionResultCodeInvokeHostFunctionSuccess {
		r.Success = &xdr.Hash{}
	}
	return xdr.OperationResult{Code: xdr.OperationResultCodeOpInner, Tr: &xdr.OperationResultTr{Type: xdr.OperationTypeInvokeHostFunction, InvokeHostFunctionResult: &r}}
}

func resultXDR(t testing.TB, code xdr.TransactionResultCode, ops ...xdr.OperationResult) string {
	t.Helper()
	r := xdr.TransactionResult{FeeCharged: 100, Result: xdr.TransactionResultResult{Code: code}}
	if code == xdr.TransactionResultCodeTxSuccess || code == xdr.TransactionResultCodeTxFailed {
		r.Result.Results = &ops
	}
	s, err := xdr.MarshalBase64(r)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func succeeded(t testing.TB) string {
	return resultXDR(t, xdr.TransactionResultCodeTxSuccess, opResult(xdr.InvokeHostFunctionResultCodeInvokeHostFunctionSuccess))
}

// answers makes the replay server answer getTransaction with m.
func answers(t testing.TB, m map[string]any) *Client {
	t.Helper()
	srv := replay(t, loadFixture(t, "get_success"), map[string]func() answer{"getTransaction": func() answer { return answer{result: m} }})
	return connect(t, srv)
}

func chainAnswer(tx onChain, status, result string) map[string]any {
	return map[string]any{"status": status, "txHash": tx.hash, "ledger": 100, "latestLedger": 105, "createdAt": "1", "envelopeXdr": tx.envelope, "resultXdr": result}
}

func transfer(contract xdr.ContractId, fn string, args ...xdr.ScVal) *txnbuild.InvokeHostFunction {
	return &txnbuild.InvokeHostFunction{HostFunction: xdr.HostFunction{
		Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
		InvokeContract: &xdr.InvokeContractArgs{
			ContractAddress: xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &contract},
			FunctionName:    xdr.ScSymbol(fn), Args: args,
		},
	}}
}

func contractVal(id xdr.ContractId) xdr.ScVal {
	return xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &id}}
}

func usdcContract(t testing.TB) xdr.ContractId {
	t.Helper()
	as, err := testnetAssets()
	if err != nil {
		t.Fatal(err)
	}
	return as[1].contractID
}

func TestGetReportsTheFactsOfTheTransactionNotOfTheQuestion(t *testing.T) {
	// A successful transaction for another destination, amount or asset reports exactly that, so a
	// caller matching it to an intent finds the difference.
	payer, payee, other := keypair.MustRandom().Address(), keypair.MustRandom().Address(), keypair.MustRandom().Address()
	native, usdc := TestnetAssetContract(t), usdcContract(t)
	intent := func(asset kernel.Asset, amount int64) (chain.Account, chain.Account, kernel.Money) {
		m, err := kernel.NewMoney(asset, amount)
		if err != nil {
			t.Fatal(err)
		}
		return chain.Account{Network: kernel.StellarTestnet, Address: payer}, chain.Account{Network: kernel.StellarTestnet, Address: payee}, m
	}
	assets := TestnetAssets()
	for name, c := range map[string]struct {
		tx    func() onChain
		asset kernel.Asset
		to    string
		amt   int64
	}{
		"the payment that was meant": {func() onChain {
			return build(t, payer, transfer(native, "transfer", accountVal(payer), accountVal(payee), i128(1000)))
		}, assets[0], payee, 1000},
		"another destination": {func() onChain {
			return build(t, payer, transfer(native, "transfer", accountVal(payer), accountVal(other), i128(1000)))
		}, assets[0], other, 1000},
		"another amount": {func() onChain {
			return build(t, payer, transfer(native, "transfer", accountVal(payer), accountVal(payee), i128(999)))
		}, assets[0], payee, 999},
		"another asset": {func() onChain {
			return build(t, payer, transfer(usdc, "transfer", accountVal(payer), accountVal(payee), i128(1000)))
		}, assets[1], payee, 1000},
		"the largest amount that fits": {func() onChain {
			return build(t, payer, transfer(native, "transfer", accountVal(payer), accountVal(payee), i128(math.MaxInt64)))
		}, assets[0], payee, math.MaxInt64},
	} {
		t.Run(name, func(t *testing.T) {
			tx := c.tx()
			cl := answers(t, chainAnswer(tx, "SUCCESS", succeeded(t)))
			res, err := cl.Get(bg, chain.TxHash(tx.hash))
			if err != nil || res.Status != chain.StatusSucceeded {
				t.Fatalf("got %+v, %v", res, err)
			}
			src, _, _ := intent(c.asset, c.amt)
			wantTo := chain.Account{Network: kernel.StellarTestnet, Address: c.to}
			wantAmt, _ := kernel.NewMoney(c.asset, c.amt)
			if res.Source != src || res.Payee != wantTo || res.Amount != wantAmt {
				t.Errorf("facts: %v -> %v, %v; want %v -> %v, %v", res.Source, res.Payee, res.Amount, src, wantTo, wantAmt)
			}
		})
	}
}

func TestGetTheDebitedAccountIsThePayerNotTheTransactionSource(t *testing.T) {
	feePayer, payer, payee := keypair.MustRandom().Address(), keypair.MustRandom().Address(), keypair.MustRandom().Address()
	tx := build(t, feePayer, transfer(TestnetAssetContract(t), "transfer", accountVal(payer), accountVal(payee), i128(5)))
	cl := answers(t, chainAnswer(tx, "SUCCESS", succeeded(t)))
	res, err := cl.Get(bg, chain.TxHash(tx.hash))
	if err != nil || res.Source.Address != payer {
		t.Fatalf("source = %q, %v; the account the transfer debits is %q", res.Source.Address, err, payer)
	}
}

func TestGetGivesNoFactsForATransactionThatIsNotExactlyOneTransfer(t *testing.T) {
	a, b := keypair.MustRandom().Address(), keypair.MustRandom().Address()
	native := TestnetAssetContract(t)
	good := func() *txnbuild.InvokeHostFunction {
		return transfer(native, "transfer", accountVal(a), accountVal(b), i128(10))
	}
	unknownContract := xdr.ContractId{1, 2, 3}
	memo := func(m txnbuild.Memo) onChain {
		tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
			SourceAccount: &txnbuild.SimpleAccount{AccountID: a, Sequence: 7}, IncrementSequenceNum: true,
			Operations: []txnbuild.Operation{good()}, BaseFee: 1000, Memo: m,
			Preconditions: txnbuild.Preconditions{TimeBounds: txnbuild.NewInfiniteTimeout()},
		})
		if err != nil {
			t.Fatal(err)
		}
		return wrap(t, tx)
	}
	for name, tx := range map[string]onChain{
		"two operations":                 build(t, a, good(), good()),
		"a classic payment":              build(t, a, &txnbuild.Payment{Destination: b, Amount: "0.0000010", Asset: txnbuild.NativeAsset{}}),
		"a memo":                         memo(txnbuild.MemoText("hi")),
		"a contract we do not carry":     build(t, a, transfer(unknownContract, "transfer", accountVal(a), accountVal(b), i128(10))),
		"another function":               build(t, a, transfer(native, "mint", accountVal(a), accountVal(b), i128(10))),
		"two arguments":                  build(t, a, transfer(native, "transfer", accountVal(a), accountVal(b))),
		"four arguments":                 build(t, a, transfer(native, "transfer", accountVal(a), accountVal(b), i128(10), i128(1))),
		"a contract payee":               build(t, a, transfer(native, "transfer", accountVal(a), contractVal(native), i128(10))),
		"a contract payer":               build(t, a, transfer(native, "transfer", contractVal(native), accountVal(b), i128(10))),
		"an amount above int64":          build(t, a, transfer(native, "transfer", accountVal(a), accountVal(b), xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &xdr.Int128Parts{Hi: 0, Lo: xdr.Uint64(math.MaxInt64) + 1}})),
		"an amount of zero":              build(t, a, transfer(native, "transfer", accountVal(a), accountVal(b), i128(0))),
		"an amount above 2^64":           build(t, a, transfer(native, "transfer", accountVal(a), accountVal(b), xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &xdr.Int128Parts{Hi: 1, Lo: 5}})),
		"a negative amount":              build(t, a, transfer(native, "transfer", accountVal(a), accountVal(b), xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &xdr.Int128Parts{Hi: -1, Lo: xdr.Uint64(math.MaxUint64)}})),
		"an amount that is not a number": build(t, a, transfer(native, "transfer", accountVal(a), accountVal(b), xdr.ScVal{Type: xdr.ScValTypeScvBool, B: new(bool)})),
	} {
		t.Run(name, func(t *testing.T) {
			cl := answers(t, chainAnswer(tx, "SUCCESS", succeeded(t)))
			res, err := cl.Get(bg, chain.TxHash(tx.hash))
			if err != nil {
				t.Fatal(err)
			}
			// It is still reported: it landed and succeeded. It just is not a payment this adapter can
			// vouch for, so nothing in it can match an intent.
			if res.Status != chain.StatusSucceeded || res.Ledger != 100 {
				t.Errorf("status %q, ledger %d", res.Status, res.Ledger)
			}
			if res.Source != (chain.Account{}) || res.Payee != (chain.Account{}) || !res.Amount.IsZero() {
				t.Errorf("facts were given: %v -> %v, %v", res.Source, res.Payee, res.Amount)
			}
		})
	}
}

func TestGetAFeeBumpedTransactionSucceededWithNoFacts(t *testing.T) {
	a, b, sponsor := keypair.MustRandom(), keypair.MustRandom().Address(), keypair.MustRandom().Address()
	inner, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount: &txnbuild.SimpleAccount{AccountID: a.Address(), Sequence: 7}, IncrementSequenceNum: true,
		Operations: []txnbuild.Operation{transfer(TestnetAssetContract(t), "transfer", accountVal(a.Address()), accountVal(b), i128(10))},
		BaseFee:    1000, Preconditions: txnbuild.Preconditions{TimeBounds: txnbuild.NewInfiniteTimeout()},
	})
	if err != nil {
		t.Fatal(err)
	}
	fb, err := txnbuild.NewFeeBumpTransaction(txnbuild.FeeBumpTransactionParams{Inner: inner, FeeAccount: sponsor, BaseFee: 2000})
	if err != nil {
		t.Fatal(err)
	}
	h, err := fb.HashHex(network.TestNetworkPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	e, err := fb.Base64()
	if err != nil {
		t.Fatal(err)
	}
	ih, _ := inner.Hash(network.TestNetworkPassphrase)
	res, err2 := xdr.MarshalBase64(xdr.TransactionResult{FeeCharged: 200, Result: xdr.TransactionResultResult{
		Code: xdr.TransactionResultCodeTxFeeBumpInnerSuccess,
		InnerResultPair: &xdr.InnerTransactionResultPair{TransactionHash: ih, Result: xdr.InnerTransactionResult{
			FeeCharged: 100, Result: xdr.InnerTransactionResultResult{Code: xdr.TransactionResultCodeTxSuccess, Results: &[]xdr.OperationResult{opResult(xdr.InvokeHostFunctionResultCodeInvokeHostFunctionSuccess)}}}},
	}})
	if err2 != nil {
		t.Fatal(err2)
	}
	cl := answers(t, chainAnswer(onChain{hash: h, envelope: e}, "SUCCESS", res))
	got, err := cl.Get(bg, chain.TxHash(h))
	if err != nil || got.Status != chain.StatusSucceeded || got.Payee != (chain.Account{}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestGetDoesNotBelieveAnAnswerThatDoesNotHoldTogether(t *testing.T) {
	a, b := keypair.MustRandom().Address(), keypair.MustRandom().Address()
	native := TestnetAssetContract(t)
	mine := build(t, a, transfer(native, "transfer", accountVal(a), accountVal(b), i128(10)))
	theirs := build(t, a, transfer(native, "transfer", accountVal(a), accountVal(b), i128(99999)))
	failed := resultXDR(t, xdr.TransactionResultCodeTxFailed, opResult(xdr.InvokeHostFunctionResultCodeInvokeHostFunctionTrapped))
	with := func(mod func(m map[string]any)) map[string]any {
		m := chainAnswer(mine, "SUCCESS", succeeded(t))
		mod(m)
		return m
	}
	for name, m := range map[string]map[string]any{
		"the envelope of another transaction": with(func(m map[string]any) { m["envelopeXdr"] = theirs.envelope }),
		"a hash of another transaction":       with(func(m map[string]any) { m["txHash"] = theirs.hash }),
		"success with a failing result":       with(func(m map[string]any) { m["resultXdr"] = failed }),
		"failure with a successful result":    with(func(m map[string]any) { m["status"] = "FAILED" }),
		"no envelope":                         with(func(m map[string]any) { delete(m, "envelopeXdr") }),
		"an envelope that is not XDR":         with(func(m map[string]any) { m["envelopeXdr"] = "not xdr" }),
		"no result":                           with(func(m map[string]any) { delete(m, "resultXdr") }),
		"a result that is not XDR":            with(func(m map[string]any) { m["resultXdr"] = "not xdr" }),
		"no ledger":                           with(func(m map[string]any) { m["ledger"] = 0 }),
		"a ledger the network has not closed": with(func(m map[string]any) { m["ledger"] = 107 }),
		"a status nobody knows":               with(func(m map[string]any) { m["status"] = "PENDING" }),
		"no status":                           with(func(m map[string]any) { delete(m, "status") }),
	} {
		t.Run(name, func(t *testing.T) {
			cl := answers(t, m)
			res, err := cl.Get(bg, chain.TxHash(mine.hash))
			if !errors.Is(err, chain.ErrUnavailable) || res.Status != "" {
				t.Fatalf("got %+v, %v; want ErrUnavailable and nothing else", res, err)
			}
		})
	}
	t.Run("a not-found answer about another hash", func(t *testing.T) {
		cl := answers(t, map[string]any{"status": "NOT_FOUND", "txHash": theirs.hash, "latestLedger": 105})
		if _, err := cl.Get(bg, chain.TxHash(mine.hash)); !errors.Is(err, chain.ErrUnavailable) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestGetFailedReasonNamesTheOperationOnlyFromTheEnums(t *testing.T) {
	a, b := keypair.MustRandom().Address(), keypair.MustRandom().Address()
	tx := build(t, a, transfer(TestnetAssetContract(t), "transfer", accountVal(a), accountVal(b), i128(10)))
	for name, c := range map[string]struct{ result, want string }{
		"trapped":                             {resultXDR(t, xdr.TransactionResultCodeTxFailed, opResult(xdr.InvokeHostFunctionResultCodeInvokeHostFunctionTrapped)), "TxFailed/Trapped"},
		"insufficient refundable fee":         {resultXDR(t, xdr.TransactionResultCodeTxFailed, opResult(xdr.InvokeHostFunctionResultCodeInvokeHostFunctionInsufficientRefundableFee)), "TxFailed/InsufficientRefundableFee"},
		"a failure with no operation results": {resultXDR(t, xdr.TransactionResultCodeTxSorobanInvalid), "TxSorobanInvalid"},
		"an empty list of operation results":  {resultXDR(t, xdr.TransactionResultCodeTxFailed), "TxFailed"},
		"two operation results":               {resultXDR(t, xdr.TransactionResultCodeTxFailed, opResult(xdr.InvokeHostFunctionResultCodeInvokeHostFunctionTrapped), opResult(xdr.InvokeHostFunctionResultCodeInvokeHostFunctionTrapped)), "TxFailed"},
		"an operation that did not run":       {resultXDR(t, xdr.TransactionResultCodeTxFailed, xdr.OperationResult{Code: xdr.OperationResultCodeOpBadAuth}), "TxFailed/OpBadAuth"},
	} {
		t.Run(name, func(t *testing.T) {
			cl := answers(t, chainAnswer(tx, "FAILED", c.result))
			res, err := cl.Get(bg, chain.TxHash(tx.hash))
			if err != nil || res.Status != chain.StatusFailed || res.Reason != c.want {
				t.Errorf("got %q, %q, %v; want failed, %q", res.Status, res.Reason, err, c.want)
			}
		})
	}
}

func TestGetRefusesAHashThatIsNotOneWithoutAskingTheNetwork(t *testing.T) {
	srv := replay(t, loadFixture(t, "get_success"), nil)
	c := connect(t, srv)
	for name, h := range map[string]string{
		"empty": "", "short": "abcd", "upper case": strings.ToUpper(loadFixture(t, "get_success").Hash),
		"too long": strings.Repeat("a", 65), "not hex": strings.Repeat("g", 64), "with a space": strings.Repeat("a", 63) + " ",
		"an injection": `"},{"method":"x`,
	} {
		if _, err := c.Get(bg, chain.TxHash(h)); !errors.Is(err, chain.ErrInvalidRequest) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if srv.count("getTransaction") != 0 {
		t.Errorf("the network was asked %d times", srv.count("getTransaction"))
	}
}

func TestGetWhenTheNetworkDoesNotAnswer(t *testing.T) {
	f := loadFixture(t, "get_success")
	for name, a := range map[string]answer{
		"a server error":     {status: 500, err: "x"},
		"a JSON-RPC error":   {err: "boom"},
		"an empty result":    {raw: `{"jsonrpc":"2.0","id":1,"result":null}`},
		"something not JSON": {raw: "<html>", status: 200},
	} {
		srv := replay(t, f, map[string]func() answer{"getTransaction": func() answer { return a }})
		res, err := connect(t, srv).Get(bg, chain.TxHash(f.Hash))
		if !errors.Is(err, chain.ErrUnavailable) || res.Status != "" {
			t.Errorf("%s: got %+v, %v", name, res, err)
		}
	}
	ctx, cancel := context.WithCancel(bg)
	cancel()
	srv := replay(t, f, nil)
	if _, err := connect(t, srv).Get(ctx, chain.TxHash(f.Hash)); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled context: err = %v", err)
	}
	if srv.count("getTransaction") != 0 {
		t.Error("a cancelled context still asked the network")
	}
}

func TestGetKeepsAnOversizedXDRAsItsDigest(t *testing.T) {
	a, b := keypair.MustRandom().Address(), keypair.MustRandom().Address()
	tx := build(t, a, transfer(TestnetAssetContract(t), "transfer", accountVal(a), accountVal(b), i128(10)))
	big := strings.Repeat("A", maxInlineBytes+1)
	m := chainAnswer(tx, "SUCCESS", succeeded(t))
	m["resultMetaXdr"] = big
	cl := answers(t, m)
	res, err := cl.Get(bg, chain.TxHash(tx.hash))
	if err != nil {
		t.Fatal(err)
	}
	var kept map[string]any
	if err := json.Unmarshal(res.Raw, &kept); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(big))
	if _, inline := kept["resultMetaXdr"]; inline || kept["resultMetaXdrSha256"] != hex.EncodeToString(sum[:]) || kept["resultMetaXdrBytes"] != float64(len(big)) {
		t.Errorf("meta was not replaced by its digest: %v", kept)
	}
	if kept["envelopeXdr"] != tx.envelope {
		t.Error("the envelope, which fits, was not kept in full")
	}
	if len(res.Raw) > 4*maxInlineBytes {
		t.Errorf("the evidence is %d bytes", len(res.Raw))
	}
}

func TestGetTheEnvelopeProvesTheHashEvenWhenTheAnswerLeavesItOut(t *testing.T) {
	a, b := keypair.MustRandom().Address(), keypair.MustRandom().Address()
	tx := build(t, a, transfer(TestnetAssetContract(t), "transfer", accountVal(a), accountVal(b), i128(10)))
	m := chainAnswer(tx, "SUCCESS", succeeded(t))
	delete(m, "txHash")
	cl := answers(t, m)
	if res, err := cl.Get(bg, chain.TxHash(tx.hash)); err != nil || res.Status != chain.StatusSucceeded {
		t.Fatalf("got %+v, %v", res, err)
	}
}

func TestFinalityOfATransactionInALedgerIsFinalWhateverItDid(t *testing.T) {
	for _, name := range []string{"get_success", "get_failed"} {
		f := loadFixture(t, name)
		var recorded struct{ Ledger, LatestLedger uint64 }
		if err := json.Unmarshal(f.Sequences["getTransaction"][0], &recorded); err != nil {
			t.Fatal(err)
		}
		got, err := connect(t, replay(t, f, nil)).Finality(bg, chain.TxHash(f.Hash))
		if err != nil || !got.Final || got.Ledger != recorded.Ledger || got.Latest != recorded.LatestLedger {
			t.Errorf("%s: got %+v, %v; want final in ledger %d, latest %d", name, got, err, recorded.Ledger, recorded.LatestLedger)
		}
	}
}

func TestFinalityOfAnUnknownHashIsNotFinal(t *testing.T) {
	f := loadFixture(t, "get_not_found")
	var recorded struct{ LatestLedger uint64 }
	if err := json.Unmarshal(f.Sequences["getTransaction"][0], &recorded); err != nil {
		t.Fatal(err)
	}
	got, err := connect(t, replay(t, f, nil)).Finality(bg, chain.TxHash(f.Hash))
	if err != nil || got.Final || got.Ledger != 0 || got.Latest != recorded.LatestLedger {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestFinalityDoesNotBelieveWhatDoesNotHoldTogether(t *testing.T) {
	a, b := keypair.MustRandom().Address(), keypair.MustRandom().Address()
	tx := build(t, a, transfer(TestnetAssetContract(t), "transfer", accountVal(a), accountVal(b), i128(10)))
	other := build(t, a, transfer(TestnetAssetContract(t), "transfer", accountVal(a), accountVal(b), i128(11)))
	for name, mod := range map[string]func(map[string]any){
		"no ledger":                           func(m map[string]any) { m["ledger"] = 0 },
		"a ledger the network has not closed": func(m map[string]any) { m["ledger"] = 107 },
		"another hash":                        func(m map[string]any) { m["txHash"] = other.hash },
		"no envelope":                         func(m map[string]any) { delete(m, "envelopeXdr") },
		"the envelope of another transaction": func(m map[string]any) { m["envelopeXdr"] = other.envelope },
		"no result":                           func(m map[string]any) { delete(m, "resultXdr") },
		"a failing result under SUCCESS": func(m map[string]any) {
			m["resultXdr"] = resultXDR(t, xdr.TransactionResultCodeTxFailed, opResult(xdr.InvokeHostFunctionResultCodeInvokeHostFunctionTrapped))
		},
		"a status nobody knows": func(m map[string]any) { m["status"] = "PENDING" },
	} {
		m := chainAnswer(tx, "SUCCESS", succeeded(t))
		mod(m)
		cl := answers(t, m)
		if got, err := cl.Finality(bg, chain.TxHash(tx.hash)); !errors.Is(err, chain.ErrUnavailable) || got.Final {
			t.Errorf("%s: got %+v, %v", name, got, err)
		}
	}
	srv := replay(t, loadFixture(t, "get_success"), nil)
	if _, err := connect(t, srv).Finality(bg, "not a hash"); !errors.Is(err, chain.ErrInvalidRequest) || srv.count("getTransaction") != 0 {
		t.Errorf("an invalid hash: err = %v, asked %d times", err, srv.count("getTransaction"))
	}
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := connect(t, srv).Finality(ctx, chain.TxHash(tx.hash)); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled context: err = %v", err)
	}
}

func TestAnAnswerReadAsTheNewestLedgerClosedIsNotRefused(t *testing.T) {
	// The RPC ingests one ledger at a time: read between two, the newest transaction can show the
	// ledger after the latest one it reports. One ahead is the race; two is not.
	a, b := keypair.MustRandom().Address(), keypair.MustRandom().Address()
	tx := build(t, a, transfer(TestnetAssetContract(t), "transfer", accountVal(a), accountVal(b), i128(10)))
	m := chainAnswer(tx, "SUCCESS", succeeded(t))
	m["ledger"] = 106
	cl := answers(t, m)
	res, err := cl.Get(bg, chain.TxHash(tx.hash))
	if err != nil || res.Status != chain.StatusSucceeded || res.Ledger != 106 {
		t.Fatalf("Get: %+v, %v", res, err)
	}
	fin, err := cl.Finality(bg, chain.TxHash(tx.hash))
	if err != nil || !fin.Final || fin.Ledger != 106 || fin.Latest < fin.Ledger {
		t.Errorf("Finality: %+v, %v; latest must not be behind the transaction's ledger", fin, err)
	}
}

func TestANotFoundAnswerAboutAnotherHashIsNeverProofThatAWindowClosed(t *testing.T) {
	// Submit read the hash after a refusal; an answer about a different transaction must leave the
	// result ambiguous, whatever latest ledger it carries.
	f := loadFixture(t, "submit_bad_seq")
	other := strings.Repeat("a", 64)
	late := func() answer {
		return answer{result: map[string]any{"status": "NOT_FOUND", "txHash": other, "latestLedger": maxLedgerOf(t, f) + 50}}
	}
	srv := replay(t, f, map[string]func() answer{"getTransaction": late})
	c, _ := submitClient(t, srv, nil)
	_, err := c.Submit(bg, f.signed(t))
	isAmbiguous(t, err, f.Hash)
}
