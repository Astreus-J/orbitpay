package stellar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/stellar/go-stellar-sdk/network"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

// maxInlineBytes is the most of one XDR string that Raw keeps inline. A longer one is kept as its
// SHA-256 digest, so the evidence stays small whatever the network sends.
const maxInlineBytes = 16 << 10

// Get implements chain.Client: it reads a transaction by hash and reports what the chain recorded,
// together with the payment facts, for the caller to match to the intent (threat T-07).
//
// What the answer is made of, and how far each part is trusted:
//
//   - The envelope is hashed here and must hash to the hash that was asked for. The facts (who
//     paid, who was paid, which asset, how much) are read from that envelope, so an RPC cannot
//     make a transaction say something it does not: it can only say whether, and where, the
//     transaction landed.
//   - The status is the RPC's word, checked against the result it sends along: a SUCCESS with a
//     failing result (or the reverse) is not believed. A second RPC (E03-11) is what would catch
//     a lying one.
//   - The facts are only given for a transaction that is exactly one transfer of an asset this
//     adapter carries, between plain accounts, with no memo. Anything else is still reported
//     (status, ledger, raw) but with no facts: a result with a zero Source, Payee or Amount never
//     matches an intent.
//
// A hash the network does not know is StatusNotFound, not an error. The RPC does not list pending
// transactions, so StatusPending is never returned: a transaction that was accepted but is not in a
// ledger yet reads as not found.
func (c *Client) Get(ctx context.Context, hash chain.TxHash) (chain.TxResult, error) {
	got, err := c.read(ctx, hash)
	if err != nil {
		return chain.TxResult{}, err
	}
	switch got.Status {
	case protocol.TransactionStatusNotFound:
		return chain.TxResult{Hash: hash, Status: chain.StatusNotFound, Raw: rawEvidence(got)}, nil
	case protocol.TransactionStatusSuccess, protocol.TransactionStatusFailed:
		return c.recorded(hash, got)
	}
	return chain.TxResult{}, fmt.Errorf("%w: getTransaction gave a status this adapter does not know", chain.ErrUnavailable)
}

// Finality implements chain.Client. A ledger the network has closed is final on Stellar (nothing
// closes after it that could undo it), so a transaction is final as soon as a ledger includes it,
// whether it succeeded or failed: the answer says where the transaction is, not what it did. The
// answer is held to the same checks as Get's (the envelope hashes to the hash asked for, the result
// agrees with the status). A transaction that is not found is not final.
func (c *Client) Finality(ctx context.Context, hash chain.TxHash) (chain.FinalityResult, error) {
	got, err := c.read(ctx, hash)
	if err != nil {
		return chain.FinalityResult{}, err
	}
	switch got.Status {
	case protocol.TransactionStatusNotFound:
		return chain.FinalityResult{Latest: uint64(got.LatestLedger)}, nil
	case protocol.TransactionStatusSuccess, protocol.TransactionStatusFailed:
		// Final on the same proof Get asks for, not on the RPC's say-so.
		if _, _, err := c.verified(hash, got); err != nil {
			return chain.FinalityResult{}, err
		}
		return chain.FinalityResult{Final: true, Ledger: uint64(got.Ledger), Latest: max(uint64(got.LatestLedger), uint64(got.Ledger))}, nil
	}
	return chain.FinalityResult{}, fmt.Errorf("%w: getTransaction gave a status this adapter does not know", chain.ErrUnavailable)
}

// read asks the network about a hash. The hash is checked before anything is sent, and an answer
// that names another transaction is not an answer.
func (c *Client) read(ctx context.Context, hash chain.TxHash) (protocol.GetTransactionResponse, error) {
	if !validHash(hash.String()) {
		return protocol.GetTransactionResponse{}, fmt.Errorf("%w: not a transaction hash", chain.ErrInvalidRequest)
	}
	if err := ctx.Err(); err != nil {
		return protocol.GetTransactionResponse{}, err
	}
	got, err := call[protocol.GetTransactionResponse](ctx, c.rpc, protocol.GetTransactionMethodName,
		protocol.GetTransactionRequest{Hash: hash.String()})
	if err != nil {
		return protocol.GetTransactionResponse{}, unavailable(ctx, "getTransaction")
	}
	if got.TransactionHash != "" && got.TransactionHash != hash.String() {
		return protocol.GetTransactionResponse{}, fmt.Errorf("%w: getTransaction answered for another hash", chain.ErrUnavailable)
	}
	return got, nil
}

// maxLedgerLead is how far past the RPC's latest ledger a transaction's ledger may be: the RPC
// ingests one ledger at a time, so an answer read between two of them can show the newest one.
const maxLedgerLead = 1

// verified checks the answer about a transaction that is in a ledger and returns what it carries:
// the ledger is a real one, the envelope hashes to the hash asked for, the result is readable and
// agrees with the status. It is what Get and Finality both rest on.
func (c *Client) verified(hash chain.TxHash, got protocol.GetTransactionResponse) (xdr.TransactionEnvelope, xdr.TransactionResult, error) {
	bad := func(why string) (xdr.TransactionEnvelope, xdr.TransactionResult, error) {
		return xdr.TransactionEnvelope{}, xdr.TransactionResult{}, fmt.Errorf("%w: %s", chain.ErrUnavailable, why)
	}
	if got.Ledger == 0 || uint64(got.Ledger) > uint64(got.LatestLedger)+maxLedgerLead {
		return bad("the transaction's ledger is not a ledger the network has closed")
	}
	var env xdr.TransactionEnvelope
	if got.EnvelopeXDR == "" || xdr.SafeUnmarshalBase64(got.EnvelopeXDR, &env) != nil {
		return bad("the answer carries no readable transaction")
	}
	if h, err := network.HashTransactionInEnvelope(env, c.cfg.Passphrase); err != nil || hex.EncodeToString(h[:]) != hash.String() {
		return bad("the transaction in the answer is not the one asked for")
	}
	var res xdr.TransactionResult
	if got.ResultXDR == "" || xdr.SafeUnmarshalBase64(got.ResultXDR, &res) != nil {
		return bad("the answer carries no readable result")
	}
	if resultSucceeded(res) != (got.Status == protocol.TransactionStatusSuccess) {
		return bad("the status and the result disagree")
	}
	return env, res, nil
}

// resultSucceeded reports whether a result is a success. A fee-bump transaction reports its inner
// transaction's success under its own code.
func resultSucceeded(res xdr.TransactionResult) bool {
	return res.Result.Code == xdr.TransactionResultCodeTxSuccess || res.Result.Code == xdr.TransactionResultCodeTxFeeBumpInnerSuccess
}

// recorded builds the result of a transaction that is in a ledger.
func (c *Client) recorded(hash chain.TxHash, got protocol.GetTransactionResponse) (chain.TxResult, error) {
	env, res, err := c.verified(hash, got)
	if err != nil {
		return chain.TxResult{}, err
	}
	out := chain.TxResult{Hash: hash, Status: chain.StatusFailed, Ledger: uint64(got.Ledger), Raw: rawEvidence(got)}
	if resultSucceeded(res) {
		out.Status = chain.StatusSucceeded
	} else {
		out.Reason = failureReason(res)
	}
	if src, payee, amount, ok := c.facts(env); ok {
		out.Source, out.Payee, out.Amount = src, payee, amount
	}
	return out, nil
}

// facts reads the payment out of an envelope taken from the chain. It never panics: anything it
// does not expect is not a payment. The payer is the account the transfer debits, which is not
// necessarily the transaction's source (the source pays the fee and supplies the sequence number).
func (c *Client) facts(env xdr.TransactionEnvelope) (source, payee chain.Account, amount kernel.Money, ok bool) {
	if env.Type != xdr.EnvelopeTypeEnvelopeTypeTx || env.V1 == nil {
		return
	}
	tx := env.V1.Tx
	if len(tx.Operations) != 1 || tx.Memo.Type != xdr.MemoTypeMemoNone {
		return
	}
	op := tx.Operations[0]
	if op.Body.Type != xdr.OperationTypeInvokeHostFunction || op.Body.InvokeHostFunctionOp == nil {
		return
	}
	fn := op.Body.InvokeHostFunctionOp.HostFunction
	if fn.Type != xdr.HostFunctionTypeHostFunctionTypeInvokeContract || fn.InvokeContract == nil {
		return
	}
	call := fn.InvokeContract
	if call.ContractAddress.Type != xdr.ScAddressTypeScAddressTypeContract || call.ContractAddress.ContractId == nil ||
		string(call.FunctionName) != "transfer" || len(call.Args) != 3 {
		return
	}
	var asset kernel.Asset
	for _, a := range c.assets {
		if a.contractID == *call.ContractAddress.ContractId {
			asset = a.kernel
		}
	}
	from, okFrom := scAccount(call.Args[0])
	to, okTo := scAccount(call.Args[1])
	v := call.Args[2]
	if asset.IsZero() || !okFrom || !okTo || v.Type != xdr.ScValTypeScvI128 || v.I128 == nil || v.I128.Hi != 0 || v.I128.Lo == 0 || v.I128.Lo > math.MaxInt64 {
		return
	}
	money, err := kernel.NewMoney(asset, int64(v.I128.Lo)) //nolint:gosec // bounded by the check above
	if err != nil {
		return
	}
	net := asset.Network()
	return chain.Account{Network: net, Address: from}, chain.Account{Network: net, Address: to}, money, true
}

// scAccount reads a plain account address out of a contract argument. A contract address or a
// muxed account is not one.
func scAccount(v xdr.ScVal) (string, bool) {
	if v.Type != xdr.ScValTypeScvAddress || v.Address == nil || v.Address.Type != xdr.ScAddressTypeScAddressTypeAccount || v.Address.AccountId == nil {
		return "", false
	}
	return v.Address.AccountId.Address(), true
}

// failureReason names why a transaction failed from a fixed vocabulary (the XDR's own enums),
// never the provider's text: the transaction's result code and, when the transaction ran, the code
// of its operation.
func failureReason(res xdr.TransactionResult) string {
	reason := strings.TrimPrefix(res.Result.Code.String(), "TransactionResultCode")
	if res.Result.Results == nil || len(*res.Result.Results) != 1 {
		return reason
	}
	op := (*res.Result.Results)[0]
	if op.Tr != nil && op.Tr.InvokeHostFunctionResult != nil {
		code := strings.TrimPrefix(op.Tr.InvokeHostFunctionResult.Code.String(), "InvokeHostFunctionResultCode")
		return reason + "/" + strings.TrimPrefix(code, "InvokeHostFunction")
	}
	return reason + "/" + strings.TrimPrefix(op.Code.String(), "OperationResultCode")
}

// validHash reports whether s is a transaction hash as this network writes it: 64 lowercase hex
// digits.
func validHash(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// rawEvidence is the network's answer kept as evidence: the status, the hash and ledgers, and the
// envelope, result and meta XDR as the network gave them, so that anyone can read the transaction
// again from the evidence alone. An XDR string above maxInlineBytes is replaced by its SHA-256
// digest and size.
func rawEvidence(got protocol.GetTransactionResponse) []byte {
	m := map[string]any{
		"status":       got.Status,
		"txHash":       got.TransactionHash,
		"ledger":       got.Ledger,
		"latestLedger": got.LatestLedger,
		"createdAt":    got.LedgerCloseTime,
	}
	for name, s := range map[string]string{"envelopeXdr": got.EnvelopeXDR, "resultXdr": got.ResultXDR, "resultMetaXdr": got.ResultMetaXDR} {
		switch {
		case s == "":
		case len(s) <= maxInlineBytes:
			m[name] = s
		default:
			sum := sha256.Sum256([]byte(s))
			m[name+"Sha256"] = hex.EncodeToString(sum[:])
			m[name+"Bytes"] = len(s)
		}
	}
	b, err := json.Marshal(m) // keys sorted, so the same answer is the same bytes
	if err != nil {           // plain strings and numbers cannot fail to marshal
		return nil
	}
	return b
}
