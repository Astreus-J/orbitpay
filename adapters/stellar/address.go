// Package stellar is the Stellar adapter: it implements the payment engine's chain port for the
// Stellar testnet (Prepare and Describe; submitting, reading results and balances arrive with the
// issues that follow, see docs/architecture/blockchain-integration.md) and knows what a Stellar
// address and a Stellar asset look like, which the engine must not.
//
// It talks to a Soroban RPC endpoint through the Stellar Go SDK and nothing else. It never holds,
// receives or generates a key: it builds unsigned transactions and says who must sign them.
package stellar

import (
	"errors"
	"fmt"

	"github.com/stellar/go-stellar-sdk/strkey"
)

// ErrInvalidAddress: the text is not a Stellar account address this adapter accepts. The message
// says what is wrong with the shape and never repeats the text, because a mistyped field may hold a
// secret seed.
var ErrInvalidAddress = errors.New("stellar: invalid account address")

// addressLen is the length of every Stellar strkey that holds a 32-byte key.
const addressLen = 56

// CanonicalAddress validates a Stellar account address and returns its one canonical spelling. It
// has the shape of paymentengine.AddressCanonicalizer.
//
// Only a plain ed25519 account (a "G..." address) is accepted: no muxed address ("M..."), no
// contract ("C..."), no secret seed ("S..."), no lower case, no spaces. A strkey has one spelling,
// so the canonical form is the input itself; anything else is refused instead of repaired, so two
// spellings can never be two accounts. The all-zero key is refused too: nobody holds its key, so
// a payment to it is a burn.
func CanonicalAddress(address string) (string, error) {
	if len(address) != addressLen {
		return "", fmt.Errorf("%w: an account address has %d characters", ErrInvalidAddress, addressLen)
	}
	switch address[0] {
	case 'G':
	case 'M':
		return "", fmt.Errorf("%w: muxed addresses are not supported", ErrInvalidAddress)
	case 'C':
		return "", fmt.Errorf("%w: contract addresses are not supported", ErrInvalidAddress)
	default:
		return "", fmt.Errorf("%w: an account address starts with G", ErrInvalidAddress)
	}
	for i := 0; i < len(address); i++ {
		if c := address[i]; (c < 'A' || c > 'Z') && (c < '2' || c > '7') {
			return "", fmt.Errorf("%w: only upper case letters and the digits 2 to 7 are allowed", ErrInvalidAddress)
		}
	}
	raw, err := strkey.Decode(strkey.VersionByteAccountID, address)
	if err != nil {
		return "", fmt.Errorf("%w: the checksum or the version does not match", ErrInvalidAddress)
	}
	if len(raw) != 32 || allZero(raw) {
		return "", fmt.Errorf("%w: this key cannot be a payee", ErrInvalidAddress)
	}
	return address, nil
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
