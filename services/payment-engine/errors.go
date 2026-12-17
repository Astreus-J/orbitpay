package paymentengine

import (
	"errors"
	"strings"
)

// Sentinel errors for invalid intent terms. They appear inside a *ValidationError, so
// callers match them with errors.Is.
var (
	// ErrInvalidAgent: the agent id is missing or not an agent id.
	ErrInvalidAgent = errors.New("paymentengine: invalid agent")
	// ErrInvalidAmount: the amount is missing, zero or not a valid Money.
	ErrInvalidAmount = errors.New("paymentengine: invalid amount")
	// ErrUnsupportedAsset: the asset is not one this deployment accepts.
	ErrUnsupportedAsset = errors.New("paymentengine: unsupported asset")
	// ErrUnsupportedRoute: no route from the source asset to the destination asset is enabled.
	ErrUnsupportedRoute = errors.New("paymentengine: unsupported route")
	// ErrNetworkMismatch: an account is on a different network than its asset.
	ErrNetworkMismatch = errors.New("paymentengine: account network does not match the asset network")
	// ErrInvalidAddress: an address is not valid for its network.
	ErrInvalidAddress = errors.New("paymentengine: invalid address")
	// ErrSamePayerAndPayee: payer and payee are the same account.
	ErrSamePayerAndPayee = errors.New("paymentengine: payer and payee are the same account")
	// ErrInvalidExpiry: the expiry is missing, not in the future or too far away.
	ErrInvalidExpiry = errors.New("paymentengine: invalid expiry")
	// ErrInvalidProtocolContext: the protocol kind is unknown or its reference is malformed.
	ErrInvalidProtocolContext = errors.New("paymentengine: invalid protocol context")
)

// ErrIntentExists is returned by an IntentStore when an intent with the same id is
// already stored.
var ErrIntentExists = errors.New("paymentengine: intent already exists")

// ErrIntentNotFound is returned by an IntentStore when no intent has the id.
var ErrIntentNotFound = errors.New("paymentengine: intent not found")

// ErrStateConflict is returned by IntentStore.Transition when the stored state is no longer
// the state the caller saw: somebody else moved the intent first. Nothing was written. The
// caller reads the intent again and decides whether its move still makes sense.
var ErrStateConflict = errors.New("paymentengine: the intent is no longer in the expected state")

// Violation is one problem with one field of the terms.
type Violation struct {
	// Field is the name of the offending field, such as "amount" or "payee.address".
	Field string
	// Err is one of the sentinel errors, possibly wrapping a more specific cause.
	Err error
}

// ValidationError reports every invalid term at once, in a stable order, so a caller can
// fix them in one round trip. Only invalid input produces it: infrastructure failures
// (store, id source) are returned as ordinary errors.
type ValidationError struct {
	Violations []Violation
}

// Error lists the violations.
func (e *ValidationError) Error() string {
	parts := make([]string, len(e.Violations))
	for i, v := range e.Violations {
		parts[i] = v.Field + ": " + v.Err.Error()
	}
	return "invalid payment intent: " + strings.Join(parts, "; ")
}

// Unwrap exposes every violation's error, so errors.Is(err, ErrInvalidAmount) works.
func (e *ValidationError) Unwrap() []error {
	errs := make([]error, len(e.Violations))
	for i, v := range e.Violations {
		errs[i] = v.Err
	}
	return errs
}
