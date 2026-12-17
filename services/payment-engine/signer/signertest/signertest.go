// Package signertest is a signer.Signer for tests: it holds an ed25519 key generated when it is
// created, in memory, and signs for the one testnet account that key makes. It exists so a test
// can pay on a test network without a key being committed, configured or read from anywhere.
//
// It is made to be hard to misuse:
//
//   - The key is generated at run time and never leaves the value. There is no way to give it a
//     key or a seed (a seed in a test is a key in the repository), no accessor for the private
//     part, and printing the signer, formatting it or encoding it shows only its address. The
//     package imports nothing that writes to disk, the network or a log.
//   - It signs for testnet only, and refuses a payload that looks like mainnet even when asked for
//     testnet: a test must not be one wrong constant away from signing a real payment.
//   - Production code must never import it. A depguard rule and a test over every source file in the
//     module enforce that; only _test.go files and this package may.
package signertest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
	"github.com/Astreus-J/orbitpay/services/payment-engine/signer"
)

// MaxPayload bounds what the signer will sign.
const MaxPayload = 1 << 20

// mainnetPassphrase is Stellar's public network passphrase. Its hash is what a Stellar signature
// payload starts with, and its text is what a human-readable payload may carry.
const mainnetPassphrase = "Public Global Stellar Network ; September 2015"

// Signer is a test signer for one generated testnet account. It is safe for concurrent use.
type Signer struct {
	key     ed25519.PrivateKey
	account chain.Account
}

var _ signer.Signer = (*Signer)(nil)

// New generates a key and returns the signer for the account it makes.
func New() (*Signer, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("signertest: generating a key: %w", err)
	}
	return &Signer{
		key:     key,
		account: chain.Account{Network: kernel.StellarTestnet, Address: stellarAddress(pub)},
	}, nil
}

// Account is the testnet account this signer signs for: a Stellar address (G...) made from the
// public key, to be funded from the test network's faucet.
func (s *Signer) Account() chain.Account { return s.account }

// PublicKey is the public half of the key, for verifying what it signed.
func (s *Signer) PublicKey() ed25519.PublicKey {
	return append(ed25519.PublicKey(nil), s.key.Public().(ed25519.PublicKey)...)
}

// SignTransaction implements signer.Signer.
func (s *Signer) SignTransaction(ctx context.Context, req signer.Request) (chain.Signature, error) {
	return s.sign(ctx, req)
}

// SignAuthEntry implements signer.Signer.
func (s *Signer) SignAuthEntry(ctx context.Context, req signer.Request) (chain.Signature, error) {
	return s.sign(ctx, req)
}

func (s *Signer) sign(ctx context.Context, req signer.Request) (chain.Signature, error) {
	if err := ctx.Err(); err != nil {
		return chain.Signature{}, err
	}
	// Reasons are fixed text: they never repeat the payload or the request.
	switch {
	case req.Network != kernel.StellarTestnet:
		return chain.Signature{}, fmt.Errorf("%w: this signer signs for stellar:testnet only", signer.ErrRefused)
	case req.Account != s.account:
		return chain.Signature{}, signer.ErrUnknownAccount
	case len(req.Payload) == 0 || len(req.Payload) > MaxPayload:
		return chain.Signature{}, fmt.Errorf("%w: the payload is empty or too large", signer.ErrRefused)
	case looksLikeMainnet(req.Payload):
		return chain.Signature{}, fmt.Errorf("%w: the payload looks like mainnet", signer.ErrRefused)
	}
	return chain.Signature{Account: s.account, Data: ed25519.Sign(s.key, req.Payload)}, nil
}

// mainnetText are the words that make a payload look like it is for a real network; they are
// matched without regard to case. A testnet payload that happens to carry one is refused too: a
// test signer fails closed.
var mainnetText = [][]byte{[]byte("public global stellar network"), []byte("pubnet"), []byte("mainnet")}

var mainnetHash = sha256.Sum256([]byte(mainnetPassphrase))

func looksLikeMainnet(payload []byte) bool {
	if bytes.Contains(payload, mainnetHash[:]) {
		return true
	}
	lower := bytes.ToLower(payload)
	for _, m := range mainnetText {
		if bytes.Contains(lower, m) {
			return true
		}
	}
	return false
}

// Format keeps the key out of anything that prints the signer: %v, %+v, %#v, %s and every logger
// that formats with fmt show the address and nothing else.
func (s Signer) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "signertest.Signer("+s.account.Address+")")
}

// String is the same as Format.
func (s Signer) String() string { return "signertest.Signer(" + s.account.Address + ")" }

// MarshalJSON encodes the address only, so a signer that ends up in a JSON log shows no key.
func (s Signer) MarshalJSON() ([]byte, error) {
	return []byte(`{"account":"` + s.account.Address + `"}`), nil
}
