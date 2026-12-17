package kernel

import (
	"errors"
	"fmt"
)

// ErrInvalidNetwork is returned for a string that is not a CAIP-2 chain id.
var ErrInvalidNetwork = errors.New("kernel: invalid network id")

// StellarTestnet is the only network OrbitPay runs against in this stage.
// There is deliberately no constant for a production network.
const StellarTestnet Network = "stellar:testnet"

// Network identifies a blockchain network as a CAIP-2 chain id, "namespace:reference",
// for example "stellar:testnet" or "eip155:11155111".
type Network string

// ParseNetwork validates s as a CAIP-2 chain id.
//
// CAIP-2: the namespace is 3 to 8 characters of [-a-z0-9], the reference is 1 to 32
// characters of [-_a-zA-Z0-9].
func ParseNetwork(s string) (Network, error) {
	i := -1
	for j := 0; j < len(s); j++ {
		if s[j] == ':' {
			i = j
			break
		}
	}
	if i < 0 {
		return "", fmt.Errorf("%w: %q has no ':' separator", ErrInvalidNetwork, s)
	}
	ns, ref := s[:i], s[i+1:]
	if len(ns) < 3 || len(ns) > 8 || !onlyBytes(ns, isNamespaceByte) {
		return "", fmt.Errorf("%w: %q has an invalid namespace", ErrInvalidNetwork, s)
	}
	if len(ref) < 1 || len(ref) > 32 || !onlyBytes(ref, isReferenceByte) {
		return "", fmt.Errorf("%w: %q has an invalid reference", ErrInvalidNetwork, s)
	}
	return Network(s), nil
}

// String returns the CAIP-2 id.
func (n Network) String() string { return string(n) }

// Valid reports whether n is a well-formed CAIP-2 chain id. The zero value is not.
func (n Network) Valid() bool {
	_, err := ParseNetwork(string(n))
	return err == nil
}

func isNamespaceByte(c byte) bool {
	return c == '-' || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

func isReferenceByte(c byte) bool {
	return c == '-' || c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func onlyBytes(s string, ok func(byte) bool) bool {
	for i := 0; i < len(s); i++ {
		if !ok(s[i]) {
			return false
		}
	}
	return true
}
