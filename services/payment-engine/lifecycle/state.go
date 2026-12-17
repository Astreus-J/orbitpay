// Package lifecycle defines the OrbitPay payment state machine.
//
// It is pure domain logic: no I/O, no clock, no chain knowledge. Adapters report
// observations; the payment engine and the settlement verifier decide whether an
// observation is allowed to move a payment forward by calling CanTransition.
//
// The invariant this package exists to protect: a payment is never VERIFIED
// unless the source chain confirmed it, and "submitted" is never "settled".
// See docs/architecture/payment-lifecycle.md and ADR-0009.
package lifecycle

import (
	"errors"
	"fmt"
)

// State is the position of a payment in its lifecycle.
type State string

const (
	// Requested: the intent exists. No authorization decision has been applied yet.
	Requested State = "REQUESTED"
	// Authorized: the Policy Engine returned APPROVE (or a human approved a REVIEW).
	Authorized State = "AUTHORIZED"
	// Submitted: a signed transaction was handed to a network. This is not settlement.
	Submitted State = "SUBMITTED"
	// SourceChainConfirmed: the source chain finalized the transaction.
	SourceChainConfirmed State = "SOURCE_CHAIN_CONFIRMED"
	// MessageDelivered: the cross-chain message or attestation reached the destination.
	MessageDelivered State = "MESSAGE_DELIVERED"
	// DestinationChainSettled: the destination chain finalized the credit to the recipient.
	DestinationChainSettled State = "DESTINATION_CHAIN_SETTLED"
	// Verified: OrbitPay independently checked the evidence and produced a receipt.
	Verified State = "VERIFIED"
	// Failed: terminal failure. The failure record says at which stage and whether funds are at risk.
	Failed State = "FAILED"
)

// Route tells the state machine whether a payment crosses chains.
type Route string

const (
	// SingleChain payments settle on the chain they were submitted to.
	SingleChain Route = "SINGLE_CHAIN"
	// CrossChain payments need a message/attestation and a destination settlement.
	CrossChain Route = "CROSS_CHAIN"
)

// States lists every state in lifecycle order.
func States() []State {
	return []State{
		Requested, Authorized, Submitted, SourceChainConfirmed,
		MessageDelivered, DestinationChainSettled, Verified, Failed,
	}
}

// ParseState converts a wire value into a State, rejecting unknown values.
func ParseState(s string) (State, error) {
	for _, st := range States() {
		if string(st) == s {
			return st, nil
		}
	}
	return "", fmt.Errorf("lifecycle: unknown state %q", s)
}

// IsTerminal reports whether no further transition is allowed from s.
func (s State) IsTerminal() bool { return s == Verified || s == Failed }

// next holds the allowed forward transitions per route. FAILED is added for every
// non-terminal state in allowed().
var next = map[Route]map[State][]State{
	SingleChain: {
		Requested:            {Authorized},
		Authorized:           {Submitted},
		Submitted:            {SourceChainConfirmed},
		SourceChainConfirmed: {Verified},
	},
	CrossChain: {
		Requested:  {Authorized},
		Authorized: {Submitted},
		Submitted:  {SourceChainConfirmed},
		// MESSAGE_DELIVERED may be skipped only when a protocol delivers and
		// settles in one destination transaction (for example an lzReceive that
		// credits the recipient). The verifier must still record evidence for both.
		SourceChainConfirmed:    {MessageDelivered, DestinationChainSettled},
		MessageDelivered:        {DestinationChainSettled},
		DestinationChainSettled: {Verified},
	},
}

func allowed(r Route, from State) []State {
	if from.IsTerminal() {
		return nil
	}
	out := append([]State(nil), next[r][from]...)
	return append(out, Failed)
}

// CanTransition reports whether a payment on route r may move from -> to.
// Unknown routes allow nothing.
func CanTransition(r Route, from, to State) bool {
	for _, s := range allowed(r, from) {
		if s == to {
			return true
		}
	}
	return false
}

// ErrIllegalTransition is wrapped by the error Transition returns for a move the table does
// not allow.
var ErrIllegalTransition = errors.New("lifecycle: illegal transition")

// Transition returns to if the move is allowed, and an error that matches
// ErrIllegalTransition otherwise.
func Transition(r Route, from, to State) (State, error) {
	if !CanTransition(r, from, to) {
		return from, fmt.Errorf("%w: %s -> %s is not allowed on route %s", ErrIllegalTransition, from, to, r)
	}
	return to, nil
}
