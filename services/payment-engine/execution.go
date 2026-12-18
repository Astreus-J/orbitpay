package paymentengine

import (
	"context"
	"errors"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

// The ports the Executor drives an intent through. The engine declares them; adapters and the
// composition root implement them. The chain and the signer have ports of their own (packages
// chain and signer).

// Outcome is a policy decision.
type Outcome string

const (
	// Approve lets the payment go on to be signed and submitted.
	Approve Outcome = "approve"
	// Block ends the payment: nothing is signed.
	Block Outcome = "block"
	// Review holds the payment until a human decides. The engine stops and leaves the intent as
	// it is; what happens next is the policy module's business (EPIC-06).
	Review Outcome = "review"
)

// Decision is what a PolicyDecider says about an intent. Reason is a short code, for the audit
// trail only.
type Decision struct {
	Outcome Outcome
	Reason  string
}

// PolicyDecider decides whether an intent may be paid. It is asked once per intent, before
// anything is prepared or signed, and an answer it cannot give (an error) is never an approval.
type PolicyDecider interface {
	Decide(ctx context.Context, intent Intent) (Decision, error)
}

// ProtocolAdapter is the engine's view of the protocol that asked for a payment (x402 and the
// like). The full port is fixed by the first protocol adapter (ADR-0008); the engine needs only
// this: a protocol that is no longer willing to be paid can stop the payment before a signature is
// asked for.
type ProtocolAdapter interface {
	// Kind is the protocol this adapter speaks for.
	Kind() ProtocolKind
	// Check returns nil if the payment may go ahead, or an error that matches ErrProtocolRefused
	// (a demand that expired, terms that no longer match). Any other error means the adapter could
	// not answer, which leaves the intent as it is.
	Check(ctx context.Context, intent Intent) error
}

// DirectProtocol is the adapter for payments requested straight through the OrbitPay API: there
// is no demand to go stale, so it always agrees.
type DirectProtocol struct{}

// Kind implements ProtocolAdapter.
func (DirectProtocol) Kind() ProtocolKind { return ProtocolDirect }

// Check implements ProtocolAdapter.
func (DirectProtocol) Check(context.Context, Intent) error { return nil }

// Submission is the signed transaction an intent will be paid with. It is recorded before it is
// sent, and it is the only transaction ever sent for the intent: a run that starts again after a
// crash sends this one again (the same transaction, so still one payment) instead of building a
// new one.
type Submission struct {
	Intent kernel.ID
	// Network is where it is sent.
	Network kernel.Network
	// Hash is what the transaction is known by on the network.
	Hash chain.TxHash
	// ValidUntil is the last ledger in which the network accepts it. After the network passes it, a
	// transaction that is not found never landed and never will.
	ValidUntil uint64
	Signed     chain.Signed
}

// Observation kinds. A kind is a closed code.
const (
	// ObservationSubmitAmbiguous: Submit could not say whether the network took the transaction.
	ObservationSubmitAmbiguous = "submit_ambiguous"
	// ObservationChainResult: the chain reported the transaction succeeded and final.
	ObservationChainResult = "chain_result"
	// ObservationChainFailed: the chain reported the transaction failed.
	ObservationChainFailed = "chain_failed"
	// ObservationResultMismatch: the chain reported a success that is not the payment the intent
	// asked for.
	ObservationResultMismatch = "result_mismatch"
	// ObservationNotIncluded: the transaction's window closed and the chain never had it.
	ObservationNotIncluded = "not_included"
	// ObservationRejectedButHeld: the network said it rejected the transaction and holds it.
	ObservationRejectedButHeld = "rejected_but_held"
	// ObservationSentAfterFailure: a transaction was sent for an intent that another run had
	// failed in the meantime. The payment may land; a person must look.
	ObservationSentAfterFailure = "sent_after_failure"
)

// Observation is something the chain said about an intent's transaction, kept as evidence. Raw is
// the network's own answer.
type Observation struct {
	Intent kernel.ID
	Kind   string
	Hash   chain.TxHash
	Raw    []byte
}

// EvidenceRecorder keeps what the executor must not lose: the transaction it is about to send, and
// what the chain said. It must be durable (what it accepted survives a crash) and safe for
// concurrent use.
type EvidenceRecorder interface {
	// RecordSubmission stores the submission of an intent unless the intent already has one, and
	// returns the one that is stored: the first write wins, so two runs that built different
	// transactions for one intent end up sending the same one.
	RecordSubmission(ctx context.Context, s Submission) (Submission, error)
	// Submission returns the intent's submission, and false if it has none.
	Submission(ctx context.Context, intent kernel.ID) (Submission, bool, error)
	// RecordObservation stores an observation. The executor calls it again for the same
	// observation after a crash, so the recorder must not mind a repeat.
	RecordObservation(ctx context.Context, o Observation) error
}

// Failures of the executor itself. A payment that fails is not an error: it ends in FAILED with a
// reason. These are the cases where the executor cannot go on and has changed nothing.
var (
	// ErrProtocolRefused is what a ProtocolAdapter returns to stop a payment.
	ErrProtocolRefused = errors.New("paymentengine: the protocol refused the payment")
	// ErrNoProtocolAdapter: no adapter was given for the intent's protocol.
	ErrNoProtocolAdapter = errors.New("paymentengine: no adapter for the intent's protocol")
	// ErrNoChain: no chain client was given for the network the payment is on.
	ErrNoChain = errors.New("paymentengine: no chain client for the network")
	// ErrCrossChainNotDriven: the executor drives single-chain payments only.
	ErrCrossChainNotDriven = errors.New("paymentengine: the executor does not drive cross-chain payments")
	// ErrInvalidDecision: a PolicyDecider answered with something that is not a decision.
	ErrInvalidDecision = errors.New("paymentengine: the policy gave no valid decision")
	// ErrInconsistent: what the dependencies returned contradicts itself or the intent (a stored
	// submission without a hash, a submit answer for another hash). Nothing is changed; a person
	// must look.
	ErrInconsistent = errors.New("paymentengine: inconsistent state")
)
