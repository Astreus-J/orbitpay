// Package signer is the port between the payment engine and whatever holds a key. OrbitPay is
// non-custodial (ADR-0005): no key exists in the backend, so a signature is always requested from a
// Signer that lives outside OrbitPay's trust boundary: the agent's own process through the SDK, a
// wallet, or a signing service the user runs. The engine prepares an unsigned transaction, asks the
// Signer, and submits what comes back.
//
// A Signer is the last thing between a payment and the chain, so the port gives it what it needs
// to refuse: the network the payload is for, the account that must sign and the bytes to sign. A
// Signer that signs whatever it is handed is a bug in the Signer, and one that refuses is working:
// ErrRefused is an ordinary answer, not a failure of the system.
//
// The only implementation in this repository is signertest.Signer, which holds a key generated at
// run time for tests and refuses everything that is not testnet. Production code must never import
// it (a lint rule and a test enforce that); the package depends on the kernel and the chain port
// and nothing else.
package signer

import (
	"context"
	"errors"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

// Signer signs on behalf of the accounts it holds keys for. Every method honours its context and
// returns an error satisfying errors.Is(err, ctx.Err()) when the context ended the call.
type Signer interface {
	// SignTransaction signs the whole transaction in req.Payload as req.Account.
	SignTransaction(ctx context.Context, req Request) (chain.Signature, error)

	// SignAuthEntry signs a Soroban authorization entry in req.Payload as req.Account. x402 and MPP
	// in pull mode have the payer sign entries, not the transaction, and someone else submits.
	SignAuthEntry(ctx context.Context, req Request) (chain.Signature, error)
}

// Request is what a Signer is asked to sign.
type Request struct {
	// Network is the network the payload is for, as the engine understands it. A Signer compares it
	// with what it is willing to sign for, and with the payload where it can read the network out
	// of it.
	Network kernel.Network
	// Account is the account whose signature is wanted.
	Account chain.Account
	// Payload is exactly the bytes to sign. What they are is the network adapter's business (for
	// Stellar, a signature is ed25519 over the 32-byte hash of the transaction, which is what
	// Prepared.Hash spells in hex; which of the two the engine hands a Signer, the hash or the
	// envelope it can recompute the hash from and read the network out of, is settled with the
	// Stellar signing flow, E03-07); the Signer signs them as given and signs nothing it has not
	// been shown.
	Payload []byte
	// Intent is the payment intent being paid, so a Signer or a wallet can show it and an audit can
	// tie the signature to it. It may be zero for a signature that belongs to no intent.
	Intent kernel.ID
}

// Failures. Implementations return these (wrapped, with a reason that never repeats the payload or
// a key); callers test them with errors.Is.
var (
	// ErrRefused: the Signer declined to sign this request. It is final for this request: signing
	// it again changes nothing, and nothing was signed.
	ErrRefused = errors.New("signer: refused to sign")
	// ErrUnknownAccount: the Signer holds no key for the account.
	ErrUnknownAccount = errors.New("signer: no key for that account")
	// ErrUnavailable: the Signer could not be reached or did not answer (a wallet closed, a
	// timeout). Nothing was signed that the caller knows of.
	ErrUnavailable = errors.New("signer: unavailable")
)
