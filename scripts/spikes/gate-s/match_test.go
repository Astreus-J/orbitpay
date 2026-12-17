package main

import (
	"testing"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"
)

type fixture struct {
	source, dest, other *keypair.Full
	contract, another   xdr.ContractId
}

func newFixture() fixture {
	return fixture{
		source: keypair.MustRandom(), dest: keypair.MustRandom(), other: keypair.MustRandom(),
		contract: xdr.ContractId{1}, another: xdr.ContractId{2},
	}
}

func (f fixture) intentClassic() intent {
	return intent{source: f.source.Address(), dest: f.dest.Address(), amount: 100_000_000}
}

func (f fixture) intentSAC() intent {
	c := f.contract
	return intent{source: f.source.Address(), dest: f.dest.Address(), amount: 50_000_000, contract: &c}
}

func envelope(t *testing.T, source string, ops ...txnbuild.Operation) xdr.TransactionEnvelope {
	t.Helper()
	acct := txnbuild.NewSimpleAccount(source, 1)
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount: &acct, IncrementSequenceNum: true, Operations: ops, BaseFee: txnbuild.MinBaseFee,
		Preconditions: txnbuild.Preconditions{TimeBounds: txnbuild.NewInfiniteTimeout()},
	})
	if err != nil {
		t.Fatal(err)
	}
	return tx.ToXDR()
}

func payment(dest, amount string, asset txnbuild.Asset, opSource string) *txnbuild.Payment {
	return &txnbuild.Payment{Destination: dest, Amount: amount, Asset: asset, SourceAccount: opSource}
}

func transfer(contract xdr.ContractId, fn string, args ...xdr.ScVal) *txnbuild.InvokeHostFunction {
	cid := contract
	return &txnbuild.InvokeHostFunction{HostFunction: xdr.HostFunction{
		Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
		InvokeContract: &xdr.InvokeContractArgs{
			ContractAddress: xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &cid},
			FunctionName:    xdr.ScSymbol(fn), Args: args,
		},
	}}
}

func TestMatchesTheIntendedClassicPayment(t *testing.T) {
	f := newFixture()
	env := envelope(t, f.source.Address(), payment(f.dest.Address(), "10", txnbuild.NativeAsset{}, ""))
	if ok, why := matches(env, f.intentClassic()); !ok {
		t.Errorf("mismatch on %s", why)
	}
	// An operation source that is the same account is not a difference.
	env = envelope(t, f.source.Address(), payment(f.dest.Address(), "10", txnbuild.NativeAsset{}, f.source.Address()))
	if ok, why := matches(env, f.intentClassic()); !ok {
		t.Errorf("same operation source: mismatch on %s", why)
	}
}

func TestMatchesTheIntendedTransfer(t *testing.T) {
	f := newFixture()
	env := envelope(t, f.source.Address(), transfer(f.contract, "transfer", accountVal(f.source.Address()), accountVal(f.dest.Address()), i128(50_000_000)))
	if ok, why := matches(env, f.intentSAC()); !ok {
		t.Errorf("mismatch on %s", why)
	}
}

func TestClassicPaymentMismatches(t *testing.T) {
	f := newFixture()
	usd := txnbuild.CreditAsset{Code: "USD", Issuer: f.other.Address()}
	for name, c := range map[string]struct {
		env  xdr.TransactionEnvelope
		want string
	}{
		"another destination": {envelope(t, f.source.Address(), payment(f.other.Address(), "10", txnbuild.NativeAsset{}, "")), "destination"},
		"another amount":      {envelope(t, f.source.Address(), payment(f.dest.Address(), "10.0000001", txnbuild.NativeAsset{}, "")), "amount"},
		"another asset":       {envelope(t, f.source.Address(), payment(f.dest.Address(), "10", usd, "")), "asset"},
		"another tx source":   {envelope(t, f.other.Address(), payment(f.dest.Address(), "10", txnbuild.NativeAsset{}, "")), "source"},
		"operation source":    {envelope(t, f.source.Address(), payment(f.dest.Address(), "10", txnbuild.NativeAsset{}, f.other.Address())), "operation source"},
		"two operations": {envelope(t, f.source.Address(),
			payment(f.dest.Address(), "10", txnbuild.NativeAsset{}, ""), payment(f.dest.Address(), "10", txnbuild.NativeAsset{}, "")), "operation count"},
		"no operations": {xdr.TransactionEnvelope{Type: xdr.EnvelopeTypeEnvelopeTypeTx, V1: &xdr.TransactionV1Envelope{
			Tx: envelope(t, f.source.Address(), payment(f.dest.Address(), "10", txnbuild.NativeAsset{}, "")).V1.Tx}}, ""},
		"another kind of operation": {envelope(t, f.source.Address(), &txnbuild.CreateAccount{Destination: f.dest.Address(), Amount: "10"}), "operation type"},
		"a contract call":           {envelope(t, f.source.Address(), transfer(f.contract, "transfer")), "operation type"},
	} {
		if name == "no operations" {
			c.env.V1.Tx.Operations = nil
			c.want = "operation count"
		}
		ok, why := matches(c.env, f.intentClassic())
		if ok || why != c.want {
			t.Errorf("%s: ok=%v why=%q; want a mismatch on %q", name, ok, why, c.want)
		}
	}
}

func TestTransferMismatches(t *testing.T) {
	f := newFixture()
	from, to, amt := accountVal(f.source.Address()), accountVal(f.dest.Address()), i128(50_000_000)
	huge := xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &xdr.Int128Parts{Hi: 1, Lo: 50_000_000}}
	top := xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &xdr.Int128Parts{Hi: 0, Lo: 1 << 63}}
	contractVal := xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &f.contract}}
	u32 := xdr.Uint32(7)
	for name, c := range map[string]struct {
		op   txnbuild.Operation
		want string
	}{
		"another contract (asset)": {transfer(f.another, "transfer", from, to, amt), "asset (contract)"},
		"another function":         {transfer(f.contract, "burn", from, to, amt), "function"},
		"too few arguments":        {transfer(f.contract, "transfer", from, to), "function"},
		"another sender":           {transfer(f.contract, "transfer", accountVal(f.other.Address()), to, amt), "from/to"},
		"another recipient":        {transfer(f.contract, "transfer", from, accountVal(f.other.Address()), amt), "from/to"},
		"a contract as recipient":  {transfer(f.contract, "transfer", from, contractVal, amt), "from/to"},
		"a number as sender":       {transfer(f.contract, "transfer", xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: &u32}, to, amt), "from/to"},
		"another amount":           {transfer(f.contract, "transfer", from, to, i128(50_000_001)), "amount"},
		"amount in the high part":  {transfer(f.contract, "transfer", from, to, huge), "amount"},
		"amount above int64":       {transfer(f.contract, "transfer", from, to, top), "amount"},
		"amount of the wrong type": {transfer(f.contract, "transfer", from, to, xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: &u32}), "amount"},
		"a payment":                {payment(f.dest.Address(), "5", txnbuild.NativeAsset{}, ""), "operation type"},
	} {
		env := envelope(t, f.source.Address(), c.op)
		ok, why := matches(env, f.intentSAC())
		if ok || why != c.want {
			t.Errorf("%s: ok=%v why=%q; want a mismatch on %q", name, ok, why, c.want)
		}
	}
}

func TestHostileEnvelopesNeverPanic(t *testing.T) {
	f := newFixture()
	good := envelope(t, f.source.Address(), payment(f.dest.Address(), "10", txnbuild.NativeAsset{}, ""))

	feeBump := xdr.TransactionEnvelope{Type: xdr.EnvelopeTypeEnvelopeTypeTxFeeBump, FeeBump: &xdr.FeeBumpTransactionEnvelope{}}
	v0 := xdr.TransactionEnvelope{Type: xdr.EnvelopeTypeEnvelopeTypeTxV0, V0: &xdr.TransactionV0Envelope{}}
	typeWithoutBody := xdr.TransactionEnvelope{Type: xdr.EnvelopeTypeEnvelopeTypeTx}

	muxed := good
	v1 := *good.V1
	v1.Tx.SourceAccount = xdr.MuxedAccount{Type: xdr.CryptoKeyTypeKeyTypeMuxedEd25519, Med25519: &xdr.MuxedAccountMed25519{Id: 9, Ed25519: *good.V1.Tx.SourceAccount.Ed25519}}
	muxed.V1 = &v1

	nilPayment := envelope(t, f.source.Address(), payment(f.dest.Address(), "10", txnbuild.NativeAsset{}, ""))
	nilPayment.V1.Tx.Operations[0].Body.PaymentOp = nil

	nilCall := envelope(t, f.source.Address(), transfer(f.contract, "transfer"))
	nilCall.V1.Tx.Operations[0].Body.InvokeHostFunctionOp.HostFunction.InvokeContract = nil

	// Type and body that disagree: a union a decoder would not produce, but this must not trust one.
	typeSaysFeeBump := good
	typeSaysFeeBump.Type = xdr.EnvelopeTypeEnvelopeTypeTxFeeBump

	accountWithContractType := envelope(t, f.source.Address(), transfer(f.contract, "transfer", accountVal(f.source.Address()), accountVal(f.dest.Address()), i128(50_000_000)))
	call := accountWithContractType.V1.Tx.Operations[0].Body.InvokeHostFunctionOp.HostFunction.InvokeContract
	call.ContractAddress.Type = xdr.ScAddressTypeScAddressTypeAccount // the contract id is still set and correct

	argTypeLies := envelope(t, f.source.Address(), transfer(f.contract, "transfer", accountVal(f.source.Address()), accountVal(f.dest.Address()), i128(50_000_000)))
	args := argTypeLies.V1.Tx.Operations[0].Body.InvokeHostFunctionOp.HostFunction.InvokeContract.Args
	args[1].Address.Type = xdr.ScAddressTypeScAddressTypeContract // the account id is still set and correct

	for name, env := range map[string]xdr.TransactionEnvelope{
		"type says fee bump, body is a tx": typeSaysFeeBump, "contract address typed as an account": accountWithContractType,
		"argument typed as a contract": argTypeLies,
		"zero value":                   {}, "fee bump": feeBump, "v0": v0, "tx without a body": typeWithoutBody,
		"muxed source": muxed, "nil payment": nilPayment, "nil call": nilCall,
	} {
		for _, want := range []intent{f.intentClassic(), f.intentSAC()} {
			if ok, why := matches(env, want); ok {
				t.Errorf("%s: matched (%s)", name, why)
			}
		}
	}
}

func TestTheFixtureUsesTheTestnetPassphrase(t *testing.T) {
	// The envelopes above are only structures; this pins the passphrase the program signs with.
	if passphrase != network.TestNetworkPassphrase {
		t.Fatalf("passphrase = %q", passphrase)
	}
}
