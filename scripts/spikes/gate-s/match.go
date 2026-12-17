package main

import "github.com/stellar/go-stellar-sdk/xdr"

// intent is what a payment was meant to do. contract is nil for a classic payment of the native
// asset and the contract of the asset for a Soroban transfer.
type intent struct {
	source, dest string
	amount       int64
	contract     *xdr.ContractId
}

// matches reads the operation out of a transaction envelope taken from the chain and compares it
// with what was meant. It never panics: anything it does not expect is a mismatch, with the name of
// what differed. It checks the transaction source, that there is exactly one operation, that the
// operation does not carry a source of its own, the operation's kind, the asset (the native asset
// or the contract), the destination and the amount.
func matches(env xdr.TransactionEnvelope, want intent) (bool, string) {
	if env.Type != xdr.EnvelopeTypeEnvelopeTypeTx || env.V1 == nil {
		return false, "envelope type"
	}
	tx := env.V1.Tx
	if !sameAccount(tx.SourceAccount, want.source) {
		return false, "source"
	}
	if len(tx.Operations) != 1 {
		return false, "operation count"
	}
	op := tx.Operations[0]
	if op.SourceAccount != nil && !sameAccount(*op.SourceAccount, want.source) {
		return false, "operation source"
	}
	if want.contract == nil {
		return matchesPayment(op.Body, want)
	}
	return matchesTransfer(op.Body, want)
}

func matchesPayment(body xdr.OperationBody, want intent) (bool, string) {
	if body.Type != xdr.OperationTypePayment || body.PaymentOp == nil {
		return false, "operation type"
	}
	p := body.PaymentOp
	if !sameAccount(p.Destination, want.dest) {
		return false, "destination"
	}
	if p.Asset.Type != xdr.AssetTypeAssetTypeNative {
		return false, "asset"
	}
	if int64(p.Amount) != want.amount {
		return false, "amount"
	}
	return true, ""
}

func matchesTransfer(body xdr.OperationBody, want intent) (bool, string) {
	if body.Type != xdr.OperationTypeInvokeHostFunction || body.InvokeHostFunctionOp == nil {
		return false, "operation type"
	}
	fn := body.InvokeHostFunctionOp.HostFunction
	if fn.Type != xdr.HostFunctionTypeHostFunctionTypeInvokeContract || fn.InvokeContract == nil {
		return false, "host function"
	}
	call := fn.InvokeContract
	if call.ContractAddress.Type != xdr.ScAddressTypeScAddressTypeContract || call.ContractAddress.ContractId == nil ||
		*call.ContractAddress.ContractId != *want.contract {
		return false, "asset (contract)"
	}
	if string(call.FunctionName) != "transfer" || len(call.Args) != 3 {
		return false, "function"
	}
	from, okFrom := scAccount(call.Args[0])
	to, okTo := scAccount(call.Args[1])
	if !okFrom || !okTo || from != want.source || to != want.dest {
		return false, "from/to"
	}
	amt := call.Args[2]
	if amt.Type != xdr.ScValTypeScvI128 || amt.I128 == nil || amt.I128.Hi != 0 ||
		int64(amt.I128.Lo) != want.amount { //nolint:gosec // a low part above 2^63 converts to a negative number, which no amount equals
		return false, "amount"
	}
	return true, ""
}

// sameAccount reports whether a (non-muxed) account is the address. A muxed account is not the
// address: the payee a payment names must be exactly the one that was meant.
func sameAccount(m xdr.MuxedAccount, address string) bool {
	return m.Type == xdr.CryptoKeyTypeKeyTypeEd25519 && m.Ed25519 != nil && m.ToAccountId().Address() == address
}

// scAccount reads an account address out of a contract argument.
func scAccount(v xdr.ScVal) (string, bool) {
	if v.Type != xdr.ScValTypeScvAddress || v.Address == nil || v.Address.Type != xdr.ScAddressTypeScAddressTypeAccount || v.Address.AccountId == nil {
		return "", false
	}
	return v.Address.AccountId.Address(), true
}
