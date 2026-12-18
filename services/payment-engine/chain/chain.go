// Package chain is the port between the payment engine and a blockchain: what the engine needs
// from a network, and nothing about how a network does it. One adapter implements it per network
// (adapters/stellar); the mock chain in package mockchain implements it for tests, and package
// conformance holds the suite every implementation must pass.
//
// Three rules shape the port (docs/architecture/blockchain-integration.md):
//
//   - OrbitPay never signs. Prepare returns an unsigned transaction and says who must sign it;
//     the caller gets signatures from outside and passes them to Submit.
//   - Submit is never retried blindly. When its outcome is unknown the error is ErrAmbiguous and
//     carries the transaction's hash, and the only safe next step is Get by that hash.
//   - What a chain reports is evidence to be checked, not a verdict. Get returns the facts the
//     chain recorded (who, whom, how much) so the caller can match them to the intent; a result
//     that does not match is the caller's to reject.
//
// The package depends on the shared kernel and nothing else of the module.
package chain

import (
	"context"
	"errors"
	"fmt"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

// Client is a connection to one network. Every method honours its context and returns an error
// that satisfies errors.Is(err, ctx.Err()) when the context ended the call.
type Client interface {
	// Describe says which network this is, which assets it moves and when a result is final.
	Describe(ctx context.Context) (Description, error)

	// Prepare builds the unsigned transaction for the payment and simulates it. A payment the
	// network would refuse is ErrSimulationFailed, never a payload.
	Prepare(ctx context.Context, req PrepareRequest) (Prepared, error)

	// Submit sends a signed transaction and returns its hash. The hash is known from the payload,
	// so it is returned even when the outcome is not: ErrAmbiguous means the transaction may or
	// may not be on the chain, and the caller must read it by hash before doing anything else.
	// ErrRejected means it was definitively not accepted. Submitting the same transaction again
	// is safe: it is one transaction. A context that ends after the transaction may have been sent
	// is ErrAmbiguous, not the context's error (the one place this port departs from the rule
	// above): the transaction may be on its way, and a caller that took it for "never sent" could
	// build a second payment.
	Submit(ctx context.Context, tx Signed) (TxHash, error)

	// Get reads a transaction by hash. A hash the chain does not know is StatusNotFound, not an
	// error. A transaction that is not found is not proof that it never landed until its validity
	// window has passed.
	Get(ctx context.Context, hash TxHash) (TxResult, error)

	// Finality says whether the transaction is final on this network: a read, not a guess. It is
	// false for a transaction that is pending or not found.
	Finality(ctx context.Context, hash TxHash) (FinalityResult, error)

	// Balance is what the account holds of the asset now. It is for pre-checks only and is never
	// proof that a payment settled.
	Balance(ctx context.Context, account Account, asset kernel.Asset) (kernel.Money, error)
}

// Failures. Implementations return these (wrapped, with a reason that never repeats provider
// text); callers test them with errors.Is.
var (
	// ErrUnavailable: the network could not be reached or did not answer in time. Nothing is
	// known about the effect of the call (for Submit that is ErrAmbiguous instead).
	ErrUnavailable = errors.New("chain: network unavailable")
	// ErrAmbiguous: Submit's outcome is unknown. The error is an *AmbiguousError with the hash.
	ErrAmbiguous = errors.New("chain: outcome of the submission is unknown")
	// ErrRejected: the network definitively did not accept the transaction.
	ErrRejected = errors.New("chain: transaction rejected")
	// ErrSimulationFailed: the network would not execute the payment as prepared.
	ErrSimulationFailed = errors.New("chain: simulation failed")
	// ErrInvalidRequest: the request is malformed, whatever the network.
	ErrInvalidRequest = errors.New("chain: invalid request")
	// ErrUnsupportedAsset: the network does not carry the asset.
	ErrUnsupportedAsset = errors.New("chain: unsupported asset")
	// ErrAccountNotFound: the network has no such account.
	ErrAccountNotFound = errors.New("chain: account not found")
)

// AmbiguousError is Submit's answer when the outcome is unknown. Hash is what to read next.
//
// Cause is for logs only and is deliberately not unwrapped: an error that wraps ErrUnavailable or
// context.DeadlineExceeded would answer errors.Is for them as well, and a caller that checks those
// first would take an ambiguous submission for one that is safe to rebuild. The only sentinel an
// AmbiguousError matches is ErrAmbiguous.
type AmbiguousError struct {
	Hash  TxHash
	Cause error
}

func (e *AmbiguousError) Error() string {
	return fmt.Sprintf("%v (hash %s)", ErrAmbiguous, e.Hash)
}

// Is makes errors.Is(err, ErrAmbiguous) true.
func (e *AmbiguousError) Is(target error) bool { return target == ErrAmbiguous }

// Account is an address on a network. It names an account; it holds no key.
type Account struct {
	Network kernel.Network
	Address string
}

// IsZero reports whether the account is unset.
func (a Account) IsZero() bool { return a == Account{} }

func (a Account) String() string { return a.Network.String() + ":" + a.Address }

// Finality says when a result can no longer change.
type Finality struct {
	// Confirmations is how many ledgers must close after the one that includes a transaction before
	// its result is final. Zero means the including ledger is final (Stellar).
	Confirmations uint32
}

// Description is what a network says about itself.
type Description struct {
	Network  kernel.Network
	Assets   []kernel.Asset
	Finality Finality
}

// MaxReferenceLen bounds PrepareRequest.Reference.
const MaxReferenceLen = 64

// PrepareRequest is a payment to prepare. Reference ties the transaction to the intent it pays
// (a memo on networks that have one); the chain reports it back in Get.
type PrepareRequest struct {
	Source    Account
	Payee     Account
	Amount    kernel.Money
	Reference string
}

// Validate checks what is wrong with the request whatever the network. The error is
// ErrInvalidRequest with the reason.
func (r PrepareRequest) Validate() error {
	switch {
	case r.Source.IsZero() || !r.Source.Network.Valid() || r.Source.Address == "":
		return fmt.Errorf("%w: source", ErrInvalidRequest)
	case r.Payee.IsZero() || !r.Payee.Network.Valid() || r.Payee.Address == "":
		return fmt.Errorf("%w: payee", ErrInvalidRequest)
	case r.Source == r.Payee:
		return fmt.Errorf("%w: source and payee are the same account", ErrInvalidRequest)
	case !r.Amount.IsValid() || r.Amount.Amount() <= 0:
		return fmt.Errorf("%w: amount must be positive", ErrInvalidRequest)
	case r.Source.Network != r.Payee.Network || r.Source.Network != r.Amount.Asset().Network():
		return fmt.Errorf("%w: source, payee and asset are on different networks", ErrInvalidRequest)
	case len(r.Reference) > MaxReferenceLen || !printable(r.Reference):
		return fmt.Errorf("%w: reference", ErrInvalidRequest)
	}
	return nil
}

func printable(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// SigningKind says what a signature covers.
type SigningKind string

const (
	// SignTransaction: the whole transaction.
	SignTransaction SigningKind = "transaction"
	// SignAuthEntry: an authorization entry of a contract invocation (x402 and MPP pull mode
	// have the payer sign these, not the transaction).
	SignAuthEntry SigningKind = "auth_entry"
)

// SigningRequirement is one signature the transaction needs.
type SigningRequirement struct {
	Account Account
	Kind    SigningKind
}

// Prepared is an unsigned transaction. Hash is what the transaction will be known by once it is
// signed and submitted; Payload is what the signers sign.
type Prepared struct {
	Hash         TxHash
	Payload      []byte
	Requirements []SigningRequirement
	// ValidUntil is the last ledger in which the network will accept the transaction. After the
	// network passes it, a transaction that is not found never landed and never will.
	ValidUntil uint64
}

// Signature is one signature, by the account named, over what its requirement says.
type Signature struct {
	Account Account
	Data    []byte
}

// Signed is a payload with the signatures it needs.
type Signed struct {
	Payload    []byte
	Signatures []Signature
}

// TxStatus is where a transaction stands.
type TxStatus string

const (
	StatusNotFound  TxStatus = "not_found"
	StatusPending   TxStatus = "pending"
	StatusSucceeded TxStatus = "succeeded"
	StatusFailed    TxStatus = "failed"
)

// TxResult is what the chain recorded. The payment facts (Source, Payee, Amount, Reference) are
// the chain's own account of what the transaction did: the caller matches them to the intent and
// does not take Status alone as proof. Raw is the network's result, kept as evidence.
type TxResult struct {
	Hash      TxHash
	Status    TxStatus
	Ledger    uint64
	Source    Account
	Payee     Account
	Amount    kernel.Money
	Reference string
	// Reason is a short code for a failed transaction, never provider text.
	Reason string
	Raw    []byte
}

// FinalityResult answers Finality. Ledger is the one that includes the transaction (zero if it is
// not included) and Latest the newest ledger the network has closed.
type FinalityResult struct {
	Final  bool
	Ledger uint64
	Latest uint64
}

// TxHash identifies a transaction on its network: 1 to 128 printable ASCII characters without
// spaces.
type TxHash string

// ParseTxHash validates a hash that came from outside.
func ParseTxHash(s string) (TxHash, error) {
	if s == "" || len(s) > 128 || !printable(s) {
		return "", fmt.Errorf("%w: transaction hash", ErrInvalidRequest)
	}
	return TxHash(s), nil
}

func (h TxHash) String() string { return string(h) }
