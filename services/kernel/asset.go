package kernel

import (
	"errors"
	"fmt"
)

// MaxDecimals is the largest number of decimals an asset may declare. 18 covers every
// chain OrbitPay considers and keeps 10^decimals inside int64.
const MaxDecimals = 18

// ErrInvalidAsset is returned for an asset that cannot be represented safely.
var ErrInvalidAsset = errors.New("kernel: invalid asset")

// Asset is a token on a network together with the number of decimals its smallest unit
// uses. It is comparable: two assets are the same asset only if network, id and
// decimals all match, so 7-decimal and 6-decimal USDC are different values on purpose.
type Asset struct {
	network  Network
	id       string
	decimals uint8
}

// NewAsset builds an Asset. The id is the network-specific asset identifier, for
// example "native", "USDC:G...ISSUER" or a contract address. It must be 1 to 128
// printable ASCII characters with no spaces.
func NewAsset(network Network, id string, decimals uint8) (Asset, error) {
	if !network.Valid() {
		return Asset{}, fmt.Errorf("%w: %w", ErrInvalidAsset, ErrInvalidNetwork)
	}
	if len(id) < 1 || len(id) > 128 || !onlyBytes(id, func(c byte) bool { return c > 0x20 && c < 0x7f }) {
		return Asset{}, fmt.Errorf("%w: id must be 1-128 printable ASCII characters without spaces", ErrInvalidAsset)
	}
	if decimals > MaxDecimals {
		return Asset{}, fmt.Errorf("%w: %d decimals exceeds the maximum of %d", ErrInvalidAsset, decimals, MaxDecimals)
	}
	return Asset{network: network, id: id, decimals: decimals}, nil
}

// Network returns the network the asset lives on.
func (a Asset) Network() Network { return a.network }

// ID returns the network-specific asset identifier.
func (a Asset) ID() string { return a.id }

// Decimals returns how many decimal places one whole unit has.
func (a Asset) Decimals() uint8 { return a.decimals }

// IsZero reports whether a is the zero value, which is not a usable asset.
func (a Asset) IsZero() bool { return a == Asset{} }

// String returns "network/id", for logs and messages. It does not include decimals.
func (a Asset) String() string { return string(a.network) + "/" + a.id }
