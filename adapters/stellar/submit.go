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
//   - ERROR: the network refused it. Before saying so, the hash is read: a transaction that was
//     applied by an earlier attempt is refused with a bad sequence number, and calling that a
//     rejection would let the caller build a second payment. Found: the hash is returned as
//     submitted. Not found and every attempt got a usable answer: chain.ErrRejected, which is
//     the one outcome after which a new attempt is safe.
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
	envelope, hash, err := c.assemble(tx)
	if err != nil {
		return "", err
	}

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
				return c.refused(ctx, hash, resp, unsure)
			case resp.Status == sendTryAgain:
				code = "try_again_later"
			default:
				code = "unknown_status"
			}
		}
		// Nothing is settled. Before the same bytes are sent again, read the hash: if the
		// transaction is already on the chain there is nothing to send.
		unsure, lastCode = true, code
		if landed, _ := c.landed(ctx, hash); landed {
			return hash, nil
		}
	}
	return "", ambiguous(hash, lastCode)
}

// refused handles an ERROR answer: a rejection only when the hash is not on the chain and no earlier
// attempt is still in doubt.
func (c *Client) refused(ctx context.Context, hash chain.TxHash, resp protocol.SendTransactionResponse, unsure bool) (chain.TxHash, error) {
	landed, err := c.landed(ctx, hash)
	switch {
	case landed:
		return hash, nil
	case err != nil || unsure:
		return "", ambiguous(hash, "refused, but the hash could not be read or an earlier attempt is in doubt")
	}
	return "", fmt.Errorf("%w: the network did not accept it (%s)", chain.ErrRejected, resultCode(resp.ErrorResultXDR))
}

// landed reads the hash: true when the transaction is in a ledger, whether it succeeded or failed.
// An error means it could not be read, which is not an answer.
func (c *Client) landed(ctx context.Context, hash chain.TxHash) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	got, err := call[protocol.GetTransactionResponse](ctx, c.rpc, protocol.GetTransactionMethodName,
		protocol.GetTransactionRequest{Hash: hash.String()})
	if err != nil {
		return false, unavailable(ctx, "getTransaction")
	}
	switch got.Status {
	case protocol.TransactionStatusSuccess, protocol.TransactionStatusFailed:
		// An answer about another transaction is not an answer about this one.
		if got.TransactionHash != "" && got.TransactionHash != hash.String() {
			return false, fmt.Errorf("%w: getTransaction answered for another hash", chain.ErrUnavailable)
		}
		return true, nil
	case protocol.TransactionStatusNotFound:
		return false, nil
	}
	return false, fmt.Errorf("%w: getTransaction gave a status this adapter does not know", chain.ErrUnavailable)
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

// assemble checks a signed transaction without the network and returns the envelope to send and
// its hash. Everything wrong with it is chain.ErrRejected.
func (c *Client) assemble(s chain.Signed) (string, chain.TxHash, error) {
	reject := func(why string) (string, chain.TxHash, error) {
		return "", "", fmt.Errorf("%w: %s", chain.ErrRejected, why)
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
	return envelope, h, nil
}
