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
//   - It signs for testnet only, and refuses a payload that looks like it is for another network
//     (mainnet, futurenet, an EVM chain id...) even when asked for testnet: a test must not be one
//     wrong constant away from signing a real payment.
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
	"regexp"
	"strings"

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
//
// The private key is not a field: it is captured by a closure. Format, String and MarshalJSON keep
// it out of anything that can call them, but fmt cannot call methods on an unexported field and
// prints it by reflection, and even a pointer to a struct holding the key is dumped when the verb
// does not fit (%s). A function value is printed as an address whatever the verb, and reflection
// cannot read what a closure captured, so a struct that holds a Signer in a field of its own,
// printed or logged, shows no key.
type Signer struct {
	signFn  func(payload []byte) []byte
	public  ed25519.PublicKey
	account chain.Account
}

var _ signer.Signer = (*Signer)(nil)

// New generates a key and returns the signer for the account it makes.
func New() (*Signer, error) { return fromRandom(rand.Reader) }

// fromRandom is New with the source of randomness chosen, so a test can know the key it must not
// see printed. Nothing outside the package can reach it.
func fromRandom(r io.Reader) (*Signer, error) {
	pub, key, err := ed25519.GenerateKey(r)
	if err != nil {
		return nil, fmt.Errorf("signertest: generating a key: %w", err)
	}
	return &Signer{
		signFn:  func(payload []byte) []byte { return ed25519.Sign(key, payload) },
		public:  pub,
		account: chain.Account{Network: kernel.StellarTestnet, Address: stellarAddress(pub)},
	}, nil
}

// Account is the testnet account this signer signs for: a Stellar address (G...) made from the
// public key, to be funded from the test network's faucet.
func (s *Signer) Account() chain.Account { return s.account }

// PublicKey is the public half of the key, for verifying what it signed.
func (s *Signer) PublicKey() ed25519.PublicKey {
	return append(ed25519.PublicKey(nil), s.public...)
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
	case looksForeign(req.Payload):
		return chain.Signature{}, fmt.Errorf("%w: the payload looks like it is for another network", signer.ErrRefused)
	}
	return chain.Signature{Account: s.account, Data: s.signFn(req.Payload)}, nil
}

// foreignText are the words that make a payload look like it is for a real network; they are
// matched without regard to case. A testnet payload that happens to carry one is refused too: a
// test signer fails closed.
var foreignText = [][]byte{[]byte("public global stellar network"), []byte("pubnet"), []byte("mainnet")}

// Stellar signature payloads start with the SHA-256 of the network passphrase. The testnet one is
// not here: it is the one network this signer signs for.
var foreignHashes = [][32]byte{
	sha256.Sum256([]byte(mainnetPassphrase)),
	sha256.Sum256([]byte("Test SDF Future Network ; October 2022")),
	sha256.Sum256([]byte("Standalone Network ; February 2017")),
}

const testnetPassphrase = "Test SDF Network ; September 2015"

// networkID is a CAIP-2 chain id as it appears in a payload: a namespace of 3 to 8 lowercase
// characters, a colon and a reference. stellar:testnet is the only one that may appear.
var networkID = regexp.MustCompile(`[a-z][-a-z0-9]{2,7}:[-_a-zA-Z0-9]{1,32}`)

// looksForeign reports whether a payload looks like it is for a network other than the Stellar
// testnet: it names another network, carries another network's passphrase text or hash, or uses
// mainnet wording. It reads text and hashes and is not a parser, so it fails closed. A payload that
// hides its network in another encoding gets past it, which is why the Network in the request,
// not the payload, is what decides.
func looksForeign(payload []byte) bool {
	for _, h := range foreignHashes {
		if bytes.Contains(payload, h[:]) {
			return true
		}
	}
	lower := bytes.ToLower(payload)
	for _, m := range foreignText {
		if bytes.Contains(lower, m) {
			return true
		}
	}
	// Any passphrase in the payload must be the testnet one.
	if rest := bytes.ReplaceAll(lower, []byte(strings.ToLower(testnetPassphrase)), nil); bytes.Contains(rest, []byte("network ;")) {
		return true
	}
	for _, id := range networkID.FindAll(payload, -1) {
		if string(id) != string(kernel.StellarTestnet) {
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
