package stellar

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

// What Soroban RPC answers to sendTransaction.
const (
	sendPending   = "PENDING"         // accepted into the queue
	sendDuplicate = "DUPLICATE"       // already in the queue: the same transaction
	sendTryAgain  = "TRY_AGAIN_LATER" // not accepted now (a full queue, a low fee, or already applied)
	sendError     = "ERROR"           // refused, with a result code
)

// Limits of what Submit accepts from its caller.
const (
	maxPayloadBytes = 64 << 10
	maxSignatures   = 20
	// maxEvidenceBytes bounds the Response of a SubmitEvidence.
	maxEvidenceBytes = 4 << 10
)

// Submit implements chain.Client: it sends a signed transaction and says whether the network took
// it, without ever leaving the caller to guess.
//
// The checks that need no network come first: the payload must be an unsigned transaction envelope
// and every signature must verify, by its account, over the transaction's hash. A transaction that
// fails them is chain.ErrRejected and nothing is sent.
//
// Then the transaction is sent, and what the answer means is decided as follows.
//
//   - PENDING, or DUPLICATE (the same transaction is already queued): the network has it. The
//     hash is returned and the caller reads the result with Get.
//   - ERROR: the network refused it. Before saying so, the hash is read: core can refuse a
//     transaction that was already applied (a bad sequence number, too late), and calling that a
//     rejection would let the caller build a second payment. Found: the hash is returned as
//     submitted. Not found: chain.ErrRejected, the one outcome after which a new attempt is
//     safe, only when the RPC's latest ledger is past the transaction's ledger bounds (nothing
//     can include it any more) or the transaction is malformed in itself. Anything else, a
//     refusal while the window is still open included, is ambiguous.
//   - TRY_AGAIN_LATER (which is also what the network says to a transaction that was already
//     applied), a call that fails or does not answer, an answer that names another hash, or a
//     status this adapter does not know: nothing is known. The hash is read; if the transaction is
//     on the chain, it was submitted and nothing is sent again. If not, the same bytes are sent
//     again (the same transaction cannot land twice), up to Config.SubmitAttempts with jittered
//     pauses between them. When the attempts are used up the answer is *chain.AmbiguousError with
//     the hash: the transaction may still land until its ledger bounds pass, so the caller reads
//     it by hash, and never rebuilds, until then.
//
// A context that ends before anything was sent is returned as itself. One that ends after a send
// was attempted is ambiguous too, because the request may have been delivered.
func (c *Client) Submit(ctx context.Context, tx chain.Signed) (chain.TxHash, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	sub, err := c.assemble(tx)
	if err != nil {
		return "", err
	}
	envelope, hash := sub.envelope, sub.hash

	var (
		unsure   bool // an attempt ended with no usable answer: the transaction may be on its way
		lastCode string
	)
	for attempt := 1; attempt <= c.cfg.SubmitAttempts; attempt++ {
		if attempt > 1 {
			if err := c.pause(ctx, attempt-1); err != nil {
				return "", ambiguous(hash, "the context ended between attempts")
			}
		}
		resp, err := call[protocol.SendTransactionResponse](ctx, c.rpc, protocol.SendTransactionMethodName,
			protocol.SendTransactionRequest{Transaction: envelope})
		var code string // why this attempt settled nothing
		switch {
		case err != nil:
			c.evidence(hash, attempt, protocol.SendTransactionResponse{}, "no_answer")
			if ctx.Err() != nil {
				return "", ambiguous(hash, "the context ended while the transaction was being sent")
			}
			code = "no_answer"
		default:
			c.evidence(hash, attempt, resp, "")
			known := resp.Status == sendPending || resp.Status == sendDuplicate || resp.Status == sendError
			switch {
			case known && resp.Hash != hash.String():
				code = "other_hash" // not an answer about this transaction: nothing it says is believed
			case resp.Status == sendPending || resp.Status == sendDuplicate:
				return hash, nil
			case resp.Status == sendError:
				return c.refused(ctx, sub, resp, unsure)
			case resp.Status == sendTryAgain:
				code = "try_again_later"
			default:
				code = "unknown_status"
			}
		}
		// Nothing is settled. Before the same bytes are sent again, read the hash: if the
		// transaction is already on the chain there is nothing to send.
		unsure, lastCode = true, code
		seen, err := c.landed(ctx, hash)
		switch {
		case err != nil:
		case seen.found:
			return hash, nil
		case seen.closed(sub.maxLedger):
			return "", expired()
		}
	}
	return "", ambiguous(hash, lastCode)
}

// refused handles an ERROR answer. A rejection is the one result after which the caller may build
// a new payment, so it needs proof that this transaction can never land:
//
//   - the hash is read and is not on the chain, and the RPC's own latest ledger is past the
//     transaction's ledger bounds, so nothing can include it any more; or
//   - the hash is not on the chain, no earlier attempt is in doubt, and the code says the
//     transaction itself is malformed (a verdict no applied transaction could get).
//
// "Not found" alone is not proof, and neither is the code: a transaction that was applied is
// refused with a bad sequence number or as too late when it is sent again, and the RPC reads the
// ledgers a little behind the network. Anything else is ambiguous.
func (c *Client) refused(ctx context.Context, sub assembled, resp protocol.SendTransactionResponse, unsure bool) (chain.TxHash, error) {
	seen, err := c.landed(ctx, sub.hash)
	switch {
	case err != nil:
		return "", ambiguous(sub.hash, "refused, but the hash could not be read")
	case seen.found:
		return sub.hash, nil
	case seen.closed(sub.maxLedger):
		return "", fmt.Errorf("%w: the network did not accept it (%s) and its ledger window has closed", chain.ErrRejected, resultCode(resp.ErrorResultXDR))
	case !unsure && malformed(resp.ErrorResultXDR):
		return "", fmt.Errorf("%w: the network did not accept it (%s)", chain.ErrRejected, resultCode(resp.ErrorResultXDR))
	}
	return "", ambiguous(sub.hash, "refused, but it may have been applied: its ledger window is still open")
}

// expired is the rejection of a transaction that was never taken and whose window has closed.
func expired() error {
	return fmt.Errorf("%w: the transaction was not taken before its ledger window closed", chain.ErrRejected)
}

// seen is what a read of a hash found.
type seen struct {
	found  bool
	latest uint32 // the newest ledger the RPC has ingested, as it said in the same answer
}

// closed reports whether, as far as this RPC has read, no later ledger can include a transaction
// whose ledger bounds end at maxLedger (exclusive): found is false and the next ledger would be
// the last that was allowed.
func (s seen) closed(maxLedger uint32) bool {
	return !s.found && s.latest > 0 && maxLedger > 0 && s.latest >= maxLedger-1
}

// landed reads the hash: found when the transaction is in a ledger, whether it succeeded or failed.
// An error means it could not be read, which is not an answer.
func (c *Client) landed(ctx context.Context, hash chain.TxHash) (seen, error) {
	if ctx.Err() != nil {
		return seen{}, ctx.Err()
	}
	got, err := call[protocol.GetTransactionResponse](ctx, c.rpc, protocol.GetTransactionMethodName,
		protocol.GetTransactionRequest{Hash: hash.String()})
	if err != nil {
		return seen{}, unavailable(ctx, "getTransaction")
	}
	switch got.Status {
	case protocol.TransactionStatusSuccess, protocol.TransactionStatusFailed:
		// An answer about another transaction is not an answer about this one.
		if got.TransactionHash != "" && got.TransactionHash != hash.String() {
			return seen{}, fmt.Errorf("%w: getTransaction answered for another hash", chain.ErrUnavailable)
		}
		return seen{found: true, latest: got.LatestLedger}, nil
	case protocol.TransactionStatusNotFound:
		return seen{latest: got.LatestLedger}, nil
	}
	return seen{}, fmt.Errorf("%w: getTransaction gave a status this adapter does not know", chain.ErrUnavailable)
}

func ambiguous(hash chain.TxHash, why string) error {
	return &chain.AmbiguousError{Hash: hash, Cause: errors.New("stellar: " + why)}
}

// pause waits before retry n (1 for the first retry): a random time up to a ceiling that doubles
// each time ("full jitter"), so many callers that fail together do not retry together.
func (c *Client) pause(ctx context.Context, n int) error {
	ceiling := c.cfg.retryBase << (n - 1)
	if ceiling > c.cfg.retryCap || ceiling <= 0 {
		ceiling = c.cfg.retryCap
	}
	return c.cfg.sleep(ctx, c.cfg.jitter(ceiling))
}

func realSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func realJitter(max time.Duration) time.Duration {
	if max <= 0 {
		return 0
	}
	return time.Duration(rand.Int64N(int64(max))) //nolint:gosec // a retry delay, not a secret
}

// SubmitEvidence is what the network answered to one attempt to send a transaction, handed to
// Config.OnSubmit so the caller can keep it as evidence. It holds the transaction's hash and the
// network's answer; it holds no signature and no key.
type SubmitEvidence struct {
	Hash    chain.TxHash
	Attempt int
	// Status is the network's status, or "" when the call got no answer.
	Status string
	// Outcome is "no_answer" when the call failed, otherwise "".
	Outcome string
	// Response is the answer as JSON: status, hash, latest ledger and the error result, bounded in
	// size. Nil when there was no answer.
	Response []byte
}

func (c *Client) evidence(hash chain.TxHash, attempt int, resp protocol.SendTransactionResponse, outcome string) {
	if c.cfg.OnSubmit == nil {
		return
	}
	ev := SubmitEvidence{Hash: hash, Attempt: attempt, Status: resp.Status, Outcome: outcome}
	if outcome == "" {
		b, err := json.Marshal(struct {
			Status       string `json:"status"`
			Hash         string `json:"hash"`
			LatestLedger uint32 `json:"latestLedger"`
			ErrorResult  string `json:"errorResultXdr,omitempty"`
		}{resp.Status, resp.Hash, resp.LatestLedger, resp.ErrorResultXDR})
		if err == nil && len(b) <= maxEvidenceBytes {
			ev.Response = b
		}
	}
	c.cfg.OnSubmit(ev)
}

// resultCode names the result code of an ERROR answer from a fixed vocabulary (the XDR's own
// enum), never the provider's text. An unreadable result is "unreadable".
func resultCode(resultXDR string) string {
	var r xdr.TransactionResult
	if resultXDR == "" || xdr.SafeUnmarshalBase64(resultXDR, &r) != nil {
		return "unreadable"
	}
	return strings.TrimPrefix(r.Result.Code.String(), "TransactionResultCode")
}

// malformed reports whether an error result says the transaction itself is unacceptable whatever
// the state of the chain: a verdict a transaction that was applied could never be given.
func malformed(resultXDR string) bool {
	var r xdr.TransactionResult
	if resultXDR == "" || xdr.SafeUnmarshalBase64(resultXDR, &r) != nil {
		return false
	}
	switch r.Result.Code {
	case xdr.TransactionResultCodeTxMalformed, xdr.TransactionResultCodeTxMissingOperation, xdr.TransactionResultCodeTxNotSupported:
		return true
	}
	return false
}

// assembled is a signed transaction ready to send.
type assembled struct {
	envelope string
	hash     chain.TxHash
	// maxLedger is the exclusive upper bound of the ledgers that may include it. Never zero.
	maxLedger uint32
}

// assemble checks a signed transaction without the network and returns the envelope to send and
// its hash. Everything wrong with it is chain.ErrRejected.
func (c *Client) assemble(s chain.Signed) (assembled, error) {
	reject := func(why string) (assembled, error) {
		return assembled{}, fmt.Errorf("%w: %s", chain.ErrRejected, why)
	}
	if len(s.Payload) == 0 || len(s.Payload) > maxPayloadBytes {
		return reject("the payload is empty or too large")
	}
	gen, err := txnbuild.TransactionFromXDR(base64.StdEncoding.EncodeToString(s.Payload))
	if err != nil {
		return reject("the payload is not a transaction envelope")
	}
	tx, ok := gen.Transaction()
	if !ok {
		return reject("a fee-bump transaction is not supported")
	}
	if len(tx.Signatures()) != 0 {
		return reject("the payload already carries signatures; it must be the unsigned transaction")
	}
	if len(s.Signatures) == 0 || len(s.Signatures) > maxSignatures {
		return reject("the transaction is not signed")
	}
	// A transaction with no last ledger can land at any time, so a caller could never know that one
	// that was not found never will. Prepare always sets one.
	cond := tx.ToXDR().V1.Tx.Cond
	if cond.Type != xdr.PreconditionTypePrecondV2 || cond.V2 == nil || cond.V2.LedgerBounds == nil || cond.V2.LedgerBounds.MaxLedger == 0 {
		return reject("the transaction has no last ledger")
	}
	maxLedger := uint32(cond.V2.LedgerBounds.MaxLedger)
	hashHex, err := tx.HashHex(c.cfg.Passphrase)
	if err != nil {
		return reject("the transaction cannot be hashed")
	}
	hashBytes, err := hex.DecodeString(hashHex)
	if err != nil || len(hashBytes) != 32 {
		return reject("the transaction cannot be hashed")
	}
	source, err := CanonicalAddress(tx.SourceAccount().AccountID)
	if err != nil {
		return reject("the transaction's source is not a plain account")
	}

	seen := map[string]bool{}
	sawSource := false
	var decorated []xdr.DecoratedSignature
	for _, sig := range s.Signatures {
		if sig.Account.Network != kernel.StellarTestnet {
			return reject("a signature is by an account of another network")
		}
		addr, err := CanonicalAddress(sig.Account.Address)
		if err != nil || seen[addr] {
			return reject("a signature names an invalid or repeated account")
		}
		seen[addr] = true
		key, err := strkey.Decode(strkey.VersionByteAccountID, addr)
		if err != nil || len(key) != ed25519.PublicKeySize {
			return reject("a signature names an invalid account")
		}
		if len(sig.Data) != ed25519.SignatureSize || !ed25519.Verify(ed25519.PublicKey(key), hashBytes, sig.Data) {
			return reject("a signature does not verify over the transaction hash")
		}
		var hint xdr.SignatureHint
		copy(hint[:], key[len(key)-4:])
		decorated = append(decorated, xdr.DecoratedSignature{Hint: hint, Signature: xdr.Signature(sig.Data)})
		sawSource = sawSource || addr == source
	}
	if !sawSource {
		return reject("the transaction's source account has not signed it")
	}
	signed, err := tx.AddSignatureDecorated(decorated...)
	if err != nil {
		return reject("the signatures cannot be attached")
	}
	envelope, err := signed.Base64()
	if err != nil {
		return reject("the signed transaction cannot be encoded")
	}
	h, err := chain.ParseTxHash(hashHex)
	if err != nil {
		return reject("the transaction cannot be hashed")
	}
	return assembled{envelope: envelope, hash: h, maxLedger: maxLedger}, nil
}
