package paymentengine

import (
	"context"
	"errors"
	"fmt"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
	"github.com/Astreus-J/orbitpay/services/payment-engine/signer"
)

// Reasons the executor gives for moving an intent. They are closed codes.
const (
	ReasonPolicyApproved   = "policy_approved"
	ReasonPolicyBlocked    = "policy_blocked"
	ReasonProtocolRefused  = "protocol_refused"
	ReasonExpired          = "expired"
	ReasonPrepareFailed    = "prepare_failed"
	ReasonSignerRefused    = "signer_refused"
	ReasonSubmitted        = "submitted"
	ReasonSubmitAmbiguous  = "submit_ambiguous"
	ReasonSubmitRejected   = "submit_rejected"
	ReasonChainConfirmed   = "chain_confirmed"
	ReasonChainFailed      = "chain_failed"
	ReasonResultMismatch   = "result_mismatch"
	ReasonNotIncluded      = "not_included"
	executorComponent      = "payment-engine"
	maxStepsPerRun         = 16
	submissionHashMismatch = "the network answered for another transaction"
)

// Wait says what a run is waiting for when it stops without an end.
type Wait string

const (
	// WaitNone: the run went as far as the executor goes (a terminal state, or the source chain
	// confirmed: what follows belongs to settlement).
	WaitNone Wait = ""
	// WaitReview: the policy asked for a human decision.
	WaitReview Wait = "review"
	// WaitChain: the transaction is submitted and the chain has not made its result final. Run
	// again later.
	WaitChain Wait = "chain"
)

// RunResult is where a run stopped.
type RunResult struct {
	Intent Intent
	Wait   Wait
}

// Deps are what an Executor needs. Every one is required, except Protocols: DirectProtocol is
// added if the list has no adapter for ProtocolDirect.
type Deps struct {
	Store     IntentStore
	Policy    PolicyDecider
	Signer    signer.Signer
	Chains    map[kernel.Network]chain.Client
	Protocols []ProtocolAdapter
	Evidence  EvidenceRecorder
	Clock     kernel.Clock
}

// Executor drives an intent through authorize, prepare, sign, submit and track.
//
// It is built to be killed at any point and started again with Run:
//
//   - It keeps nothing in memory. Every run reads the intent from the store and does what its
//     state calls for, and every move is a compare-and-set, so a run that loses a race reads the
//     winner's state and goes on from there.
//   - The signed transaction is recorded before it is sent and is the only one ever sent for the
//     intent. A run that dies after sending, or never learns the answer, finds it again and sends
//     the same transaction, which the network counts once; an ambiguous answer moves the intent to
//     SUBMITTED, where the hash is read until the chain settles the question.
//   - Nothing is rebuilt or re-signed once a submission exists. Before one exists nothing has been
//     sent, so building again is safe.
//   - The executor never moves an intent to VERIFIED (that is settlement's decision, from
//     evidence of its own) and never to FAILED on a guess: a transaction that may have landed stays
//     SUBMITTED until the chain says it failed or its window closed without it.
//
// Concurrent runs for one intent do not duplicate a payment (the first recorded submission wins),
// but they do repeat work; the per-intent execution lock is E02-12.
type Executor struct {
	store     IntentStore
	policy    PolicyDecider
	signer    signer.Signer
	chains    map[kernel.Network]chain.Client
	protocols map[ProtocolKind]ProtocolAdapter
	evidence  EvidenceRecorder
	clock     kernel.Clock
	actor     Actor
}

// NewExecutor checks the dependencies.
func NewExecutor(d Deps) (*Executor, error) {
	switch {
	case d.Store == nil:
		return nil, errors.New("paymentengine: nil IntentStore")
	case d.Policy == nil:
		return nil, errors.New("paymentengine: nil PolicyDecider")
	case d.Signer == nil:
		return nil, errors.New("paymentengine: nil Signer")
	case d.Evidence == nil:
		return nil, errors.New("paymentengine: nil EvidenceRecorder")
	case d.Clock == nil:
		return nil, errors.New("paymentengine: nil Clock")
	case len(d.Chains) == 0:
		return nil, errors.New("paymentengine: no chain client")
	}
	for n, c := range d.Chains {
		if c == nil || !n.Valid() {
			return nil, fmt.Errorf("paymentengine: invalid chain client for %q", string(n))
		}
	}
	actor, err := SystemActor(executorComponent)
	if err != nil {
		return nil, err
	}
	e := &Executor{store: d.Store, policy: d.Policy, signer: d.Signer, chains: d.Chains,
		protocols: map[ProtocolKind]ProtocolAdapter{}, evidence: d.Evidence, clock: d.Clock, actor: actor}
	for _, p := range d.Protocols {
		if p == nil {
			return nil, errors.New("paymentengine: nil ProtocolAdapter")
		}
		if _, dup := e.protocols[p.Kind()]; dup {
			return nil, fmt.Errorf("paymentengine: two adapters for protocol %q", p.Kind())
		}
		e.protocols[p.Kind()] = p
	}
	if _, ok := e.protocols[ProtocolDirect]; !ok {
		e.protocols[ProtocolDirect] = DirectProtocol{}
	}
	return e, nil
}

// Run takes the intent as far as it can go now. It returns when the intent is terminal or
// confirmed on the source chain, when it waits for a review or for the chain, or at the first
// error. An error leaves the intent where the last successful move put it; run again to resume.
func (e *Executor) Run(ctx context.Context, id kernel.ID) (RunResult, error) {
	cur, err := e.load(ctx, id)
	if err != nil {
		return RunResult{}, err
	}
	if cur.Route() != lifecycle.SingleChain {
		return RunResult{}, ErrCrossChainNotDriven
	}
	for range maxStepsPerRun {
		if err := ctx.Err(); err != nil {
			return RunResult{Intent: cur}, err
		}
		var wait Wait
		var next Intent
		switch cur.State() {
		case lifecycle.Requested:
			next, wait, err = e.authorize(ctx, cur)
		case lifecycle.Authorized:
			next, wait, err = e.submit(ctx, cur)
		case lifecycle.Submitted:
			next, wait, err = e.track(ctx, cur)
		default:
			return RunResult{Intent: cur}, nil
		}
		if err != nil {
			return RunResult{Intent: cur}, err
		}
		cur = next
		if wait != WaitNone {
			return RunResult{Intent: cur, Wait: wait}, nil
		}
	}
	return RunResult{Intent: cur}, fmt.Errorf("%w: the intent kept moving", ErrInconsistent)
}

func (e *Executor) load(ctx context.Context, id kernel.ID) (Intent, error) {
	got, err := e.store.Get(ctx, id)
	if err != nil {
		if errors.Is(err, ErrIntentNotFound) {
			return Intent{}, err
		}
		return Intent{}, fmt.Errorf("paymentengine: reading intent %s: %w", id, err)
	}
	return got, nil
}

// move is a compare-and-set to the next state. If another run moved the intent first, the intent
// as it is now is returned and the caller carries on from there.
func (e *Executor) move(ctx context.Context, cur Intent, to lifecycle.State, reason string) (Intent, error) {
	next, err := e.store.Transition(ctx, cur, to, e.actor, reason)
	switch {
	case err == nil:
		return next, nil
	case errors.Is(err, ErrStateConflict):
		return e.load(ctx, cur.ID())
	}
	return Intent{}, fmt.Errorf("paymentengine: moving intent %s to %s: %w", cur.ID(), to, err)
}

// fail ends the intent in FAILED. It is only called for a payment that did not and will not happen.
func (e *Executor) fail(ctx context.Context, cur Intent, reason string) (Intent, Wait, error) {
	next, err := e.move(ctx, cur, lifecycle.Failed, reason)
	return next, WaitNone, err
}

// authorize asks the policy and moves REQUESTED to AUTHORIZED or FAILED.
func (e *Executor) authorize(ctx context.Context, cur Intent) (Intent, Wait, error) {
	if cur.IsExpiredAt(e.clock.Now()) {
		return e.fail(ctx, cur, ReasonExpired)
	}
	d, err := e.policy.Decide(ctx, cur)
	if err != nil {
		return Intent{}, WaitNone, fmt.Errorf("paymentengine: policy: %w", err)
	}
	switch d.Outcome {
	case Approve:
		next, err := e.move(ctx, cur, lifecycle.Authorized, ReasonPolicyApproved)
		return next, WaitNone, err
	case Block:
		return e.fail(ctx, cur, ReasonPolicyBlocked)
	case Review:
		return cur, WaitReview, nil
	}
	return Intent{}, WaitNone, ErrInvalidDecision
}

// submit takes an AUTHORIZED intent to SUBMITTED: it finds the recorded submission or builds,
// signs and records one, then sends it.
func (e *Executor) submit(ctx context.Context, cur Intent) (Intent, Wait, error) {
	cl, ok := e.chains[cur.Payer().Network]
	if !ok {
		return Intent{}, WaitNone, ErrNoChain
	}
	sub, failure, err := e.obtain(ctx, cur, cl)
	if err != nil {
		return Intent{}, WaitNone, err
	}
	if failure != "" {
		return e.fail(ctx, cur, failure)
	}

	hash, err := cl.Submit(ctx, sub.Signed)
	switch {
	case err == nil:
		if hash != sub.Hash {
			return Intent{}, WaitNone, fmt.Errorf("%w: %s", ErrInconsistent, submissionHashMismatch)
		}
		return e.sent(ctx, cur, sub, ReasonSubmitted)
	case errors.Is(err, chain.ErrAmbiguous):
		// The transaction may be on the chain. It is submitted as far as anyone can tell, and the
		// hash is read until the chain says.
		if err := e.evidence.RecordObservation(ctx, Observation{Intent: cur.ID(), Kind: ObservationSubmitAmbiguous, Hash: sub.Hash}); err != nil {
			return Intent{}, WaitNone, fmt.Errorf("paymentengine: recording evidence: %w", err)
		}
		return e.sent(ctx, cur, sub, ReasonSubmitAmbiguous)
	case errors.Is(err, chain.ErrRejected), errors.Is(err, chain.ErrInvalidRequest):
		return e.refused(ctx, cur, cl, sub)
	}
	// Unavailable, a cancelled context, anything else: nothing is known, the submission is
	// recorded, and the next run sends the same transaction.
	return Intent{}, WaitNone, fmt.Errorf("paymentengine: submitting: %w", err)
}

// sent moves the intent to SUBMITTED after a send. If another run moved it first and it now reads
// FAILED, a payment may be on its way for a failed intent: the evidence says so.
func (e *Executor) sent(ctx context.Context, cur Intent, sub Submission, reason string) (Intent, Wait, error) {
	next, err := e.move(ctx, cur, lifecycle.Submitted, reason)
	if err != nil {
		return Intent{}, WaitNone, err
	}
	if next.State() == lifecycle.Failed {
		if err := e.evidence.RecordObservation(ctx, Observation{Intent: cur.ID(), Kind: ObservationSentAfterFailure, Hash: sub.Hash}); err != nil {
			return Intent{}, WaitNone, fmt.Errorf("paymentengine: recording evidence: %w", err)
		}
	}
	return next, WaitNone, nil
}

// refused handles a network that says it did not accept the transaction. That is a failure only if
// the chain does not hold the transaction: a run that sends again after a crash cannot know
// whether an earlier send landed, and a chain may answer "rejected" to a transaction it already
// applied. The hash is read first; a chain that holds it has the payment, and the intent is
// SUBMITTED.
func (e *Executor) refused(ctx context.Context, cur Intent, cl chain.Client, sub Submission) (Intent, Wait, error) {
	res, err := cl.Get(ctx, sub.Hash)
	if err != nil {
		return Intent{}, WaitNone, fmt.Errorf("paymentengine: reading the transaction after a rejection: %w", err)
	}
	if res.Hash != sub.Hash {
		return Intent{}, WaitNone, fmt.Errorf("%w: the chain answered for another transaction", ErrInconsistent)
	}
	if res.Status == chain.StatusNotFound {
		return e.fail(ctx, cur, ReasonSubmitRejected)
	}
	if err := e.evidence.RecordObservation(ctx, Observation{Intent: cur.ID(), Kind: ObservationRejectedButHeld, Hash: sub.Hash, Raw: res.Raw}); err != nil {
		return Intent{}, WaitNone, fmt.Errorf("paymentengine: recording evidence: %w", err)
	}
	return e.sent(ctx, cur, sub, ReasonSubmitAmbiguous)
}

// obtain returns the intent's submission: the recorded one, or one it builds, signs and records.
// failure is the reason code when the payment cannot go ahead.
func (e *Executor) obtain(ctx context.Context, cur Intent, cl chain.Client) (sub Submission, failure string, err error) {
	recorded := func() (Submission, bool, error) {
		s, found, err := e.evidence.Submission(ctx, cur.ID())
		if err != nil {
			return Submission{}, false, fmt.Errorf("paymentengine: reading the submission: %w", err)
		}
		if found {
			if err := checkSubmission(cur, s); err != nil {
				return Submission{}, false, err
			}
		}
		return s, found, nil
	}
	if s, found, err := recorded(); err != nil || found {
		return s, "", err
	}
	built, failure, err := e.build(ctx, cur, cl)
	if err != nil {
		return Submission{}, "", err
	}
	if failure != "" {
		// Another run may have recorded a submission while this one was deciding that it could not
		// pay: a payment that is on its way is not failed from under it.
		if s, found, err := recorded(); err != nil || found {
			return s, "", err
		}
		return Submission{}, failure, nil
	}
	rec, err := e.evidence.RecordSubmission(ctx, built)
	if err != nil {
		return Submission{}, "", fmt.Errorf("paymentengine: recording the submission: %w", err)
	}
	if err := checkSubmission(cur, rec); err != nil {
		return Submission{}, "", err
	}
	return rec, "", nil
}

// checkSubmission refuses a stored submission that does not look like one for the intent.
func checkSubmission(cur Intent, s Submission) error {
	if s.Intent != cur.ID() || s.Hash == "" || len(s.Signed.Payload) == 0 || s.Network != cur.Payer().Network {
		return fmt.Errorf("%w: the recorded submission does not belong to intent %s", ErrInconsistent, cur.ID())
	}
	return nil
}

// build asks the protocol, prepares, and signs. failure is the reason code when the payment cannot
// go ahead; err is a dependency that did not answer, after which nothing has been signed that a
// later run could not simply build again.
func (e *Executor) build(ctx context.Context, cur Intent, cl chain.Client) (s Submission, failure string, err error) {
	if cur.IsExpiredAt(e.clock.Now()) {
		return Submission{}, ReasonExpired, nil
	}
	proto, ok := e.protocols[cur.Protocol().Kind]
	if !ok {
		return Submission{}, "", ErrNoProtocolAdapter
	}
	switch err := proto.Check(ctx, cur); {
	case errors.Is(err, ErrProtocolRefused):
		return Submission{}, ReasonProtocolRefused, nil
	case err != nil:
		return Submission{}, "", fmt.Errorf("paymentengine: protocol check: %w", err)
	}

	payer := chain.Account{Network: cur.Payer().Network, Address: cur.Payer().Address}
	p, err := cl.Prepare(ctx, chain.PrepareRequest{
		Source: payer,
		Payee:  chain.Account{Network: cur.Payee().Network, Address: cur.Payee().Address},
		Amount: cur.Amount(),
	})
	switch {
	case err == nil:
	case errors.Is(err, chain.ErrSimulationFailed), errors.Is(err, chain.ErrInvalidRequest),
		errors.Is(err, chain.ErrUnsupportedAsset), errors.Is(err, chain.ErrAccountNotFound):
		return Submission{}, ReasonPrepareFailed, nil
	default:
		return Submission{}, "", fmt.Errorf("paymentengine: preparing: %w", err)
	}
	if p.Hash == "" || len(p.Payload) == 0 || p.ValidUntil == 0 || len(p.Requirements) == 0 {
		return Submission{}, ReasonPrepareFailed, nil
	}

	signed := chain.Signed{Payload: p.Payload}
	for _, req := range p.Requirements {
		sreq := signer.Request{Network: payer.Network, Account: req.Account, Payload: p.Payload, Intent: cur.ID()}
		var sig chain.Signature
		switch req.Kind {
		case chain.SignTransaction:
			sig, err = e.signer.SignTransaction(ctx, sreq)
		case chain.SignAuthEntry:
			sig, err = e.signer.SignAuthEntry(ctx, sreq)
		default:
			return Submission{}, ReasonPrepareFailed, nil
		}
		switch {
		case err == nil:
		case errors.Is(err, signer.ErrRefused), errors.Is(err, signer.ErrUnknownAccount):
			return Submission{}, ReasonSignerRefused, nil
		default:
			return Submission{}, "", fmt.Errorf("paymentengine: signing: %w", err)
		}
		if sig.Account != req.Account || len(sig.Data) == 0 {
			return Submission{}, ReasonSignerRefused, nil
		}
		signed.Signatures = append(signed.Signatures, sig)
	}
	return Submission{Intent: cur.ID(), Network: payer.Network, Hash: p.Hash, ValidUntil: p.ValidUntil, Signed: signed}, "", nil
}

// track reads a SUBMITTED intent's transaction and moves it when the chain has settled the
// question.
func (e *Executor) track(ctx context.Context, cur Intent) (Intent, Wait, error) {
	cl, ok := e.chains[cur.Payer().Network]
	if !ok {
		return Intent{}, WaitNone, ErrNoChain
	}
	sub, found, err := e.evidence.Submission(ctx, cur.ID())
	if err != nil {
		return Intent{}, WaitNone, fmt.Errorf("paymentengine: reading the submission: %w", err)
	}
	if !found {
		return Intent{}, WaitNone, fmt.Errorf("%w: intent %s is SUBMITTED with no recorded submission", ErrInconsistent, cur.ID())
	}
	if err := checkSubmission(cur, sub); err != nil {
		return Intent{}, WaitNone, err
	}
	res, err := cl.Get(ctx, sub.Hash)
	if err != nil {
		return Intent{}, WaitNone, fmt.Errorf("paymentengine: reading the transaction: %w", err)
	}
	if res.Hash != sub.Hash {
		return Intent{}, WaitNone, fmt.Errorf("%w: the chain answered for another transaction", ErrInconsistent)
	}
	switch res.Status {
	case chain.StatusFailed:
		return e.conclude(ctx, cur, sub, res, ObservationChainFailed, ReasonChainFailed)
	case chain.StatusSucceeded:
		if !matchesIntent(cur, res) {
			return e.conclude(ctx, cur, sub, res, ObservationResultMismatch, ReasonResultMismatch)
		}
		fin, err := cl.Finality(ctx, sub.Hash)
		if err != nil {
			return Intent{}, WaitNone, fmt.Errorf("paymentengine: reading finality: %w", err)
		}
		if !fin.Final {
			return cur, WaitChain, nil
		}
		if err := e.evidence.RecordObservation(ctx, Observation{Intent: cur.ID(), Kind: ObservationChainResult, Hash: sub.Hash, Raw: res.Raw}); err != nil {
			return Intent{}, WaitNone, fmt.Errorf("paymentengine: recording evidence: %w", err)
		}
		next, err := e.move(ctx, cur, lifecycle.SourceChainConfirmed, ReasonChainConfirmed)
		return next, WaitNone, err
	case chain.StatusNotFound, chain.StatusPending:
		if res.Status == chain.StatusNotFound {
			fin, err := cl.Finality(ctx, sub.Hash)
			if err != nil {
				return Intent{}, WaitNone, fmt.Errorf("paymentengine: reading finality: %w", err)
			}
			// Only a closed window proves it never landed: until then it may still be taken.
			if fin.Latest > sub.ValidUntil {
				// The first read may have been made before the last ledgers of the window were
				// ingested. A read after one that is past the window sees all of them, so this one is
				// the answer.
				again, err := cl.Get(ctx, sub.Hash)
				if err != nil {
					return Intent{}, WaitNone, fmt.Errorf("paymentengine: reading the transaction: %w", err)
				}
				if again.Hash != sub.Hash {
					return Intent{}, WaitNone, fmt.Errorf("%w: the chain answered for another transaction", ErrInconsistent)
				}
				if again.Status == chain.StatusNotFound {
					return e.conclude(ctx, cur, sub, again, ObservationNotIncluded, ReasonNotIncluded)
				}
				// It was there after all: the next run reads it as it is.
			}
		}
		return cur, WaitChain, nil
	}
	return Intent{}, WaitNone, fmt.Errorf("%w: the chain gave a status the engine does not know", ErrInconsistent)
}

// conclude records the evidence and then fails the intent.
func (e *Executor) conclude(ctx context.Context, cur Intent, sub Submission, res chain.TxResult, kind, reason string) (Intent, Wait, error) {
	if err := e.evidence.RecordObservation(ctx, Observation{Intent: cur.ID(), Kind: kind, Hash: sub.Hash, Raw: res.Raw}); err != nil {
		return Intent{}, WaitNone, fmt.Errorf("paymentengine: recording evidence: %w", err)
	}
	return e.fail(ctx, cur, reason)
}

// matchesIntent reports whether what the chain recorded is the payment the intent asked for: the
// payer, the payee and the amount in the asset, and no reference. A chain that reports a success
// for something else is not believed (threat T-07).
func matchesIntent(i Intent, r chain.TxResult) bool {
	return r.Source == chain.Account{Network: i.Payer().Network, Address: i.Payer().Address} &&
		r.Payee == chain.Account{Network: i.Payee().Network, Address: i.Payee().Address} &&
		r.Amount.Equal(i.Amount()) &&
		r.Reference == ""
}
