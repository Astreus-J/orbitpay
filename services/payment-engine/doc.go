// Package paymentengine is the public API of the payment engine module: the PaymentIntent
// aggregate, the ports it depends on, and the use case that creates an intent.
//
// An intent is the root of a payment's life. Its core terms (who pays whom, how much,
// in which asset and on which networks, under which protocol, until when) are fixed at
// creation and never edited; changing a term means a new intent, because a policy
// decision applies to exactly what is paid (ADR-0006). Its state starts at REQUESTED and
// moves only through the lifecycle transition table (package lifecycle).
//
// The package depends on the shared kernel and on the ports it declares itself. It never
// imports adapters or apps: the composition root injects the implementations
// (docs/architecture/modules.md). Invalid input yields typed errors (*ValidationError and
// the sentinel errors in errors.go), never a panic.
//
// Not here yet, on purpose: idempotency keys (E02-05), the PostgreSQL store and state
// compare-and-set (E02-03, E02-06), policy evaluation and execution (EPIC-06, E02-10).
package paymentengine
