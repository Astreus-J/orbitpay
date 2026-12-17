package paymentengine

import (
	"fmt"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

// Catalog is the port through which the engine learns what this deployment accepts. It
// holds knowledge the engine must not hard-code: which assets and routes are enabled, and
// what a valid address looks like on each network (chain knowledge lives in adapters).
//
// Implementations must be safe for concurrent use and must give stable answers while a
// request is being validated: the engine shares one Catalog across all callers.
type Catalog interface {
	// SupportsAsset reports whether the asset is enabled.
	SupportsAsset(kernel.Asset) bool
	// SupportsRoute reports whether value can move from src to dst. For a single-chain
	// payment src and dst are the same asset.
	SupportsRoute(src, dst kernel.Asset) bool
	// CanonicalAddress validates address for the network and returns its one canonical
	// spelling, or an error that says why it is invalid. An unknown network is an error.
	//
	// Two spellings of one account must give the same result (for example hex addresses
	// that differ only in letter case). The engine stores and compares only the canonical
	// form, so self-payment checks, allowlists and limits cannot be bypassed by spelling.
	CanonicalAddress(network kernel.Network, address string) (string, error)
}

// AddressCanonicalizer validates an address on one network and returns its canonical
// spelling.
type AddressCanonicalizer func(address string) (string, error)

// RoutePair is an enabled cross-network route.
type RoutePair struct {
	Source, Destination kernel.Asset
}

// StaticCatalog is a Catalog built from configuration. Single-chain routes are enabled
// for every enabled asset; cross-network routes only when listed, so enabling an asset
// never enables a bridge by accident.
type StaticCatalog struct {
	assets     map[kernel.Asset]struct{}
	routes     map[RoutePair]struct{}
	validators map[kernel.Network]AddressCanonicalizer
}

// NewStaticCatalog builds a StaticCatalog. Every route endpoint must be an enabled asset
// and every enabled asset's network must have an address validator, so a misconfiguration
// fails at start-up and not at the first payment.
func NewStaticCatalog(assets []kernel.Asset, routes []RoutePair, validators map[kernel.Network]AddressCanonicalizer) (*StaticCatalog, error) {
	c := &StaticCatalog{
		assets:     make(map[kernel.Asset]struct{}, len(assets)),
		routes:     make(map[RoutePair]struct{}, len(routes)),
		validators: make(map[kernel.Network]AddressCanonicalizer, len(validators)),
	}
	for n, v := range validators {
		if v == nil {
			return nil, fmt.Errorf("paymentengine: nil address validator for %s", clip(string(n)))
		}
		c.validators[n] = v
	}
	for _, a := range assets {
		if a.IsZero() {
			return nil, fmt.Errorf("paymentengine: zero asset in catalog: %w", kernel.ErrInvalidAsset)
		}
		if _, ok := c.validators[a.Network()]; !ok {
			return nil, fmt.Errorf("paymentengine: asset %s has no address validator for %s", a, a.Network())
		}
		c.assets[a] = struct{}{}
	}
	for _, r := range routes {
		_, srcOK := c.assets[r.Source]
		_, dstOK := c.assets[r.Destination]
		if !srcOK || !dstOK {
			return nil, fmt.Errorf("paymentengine: route %s -> %s uses an asset that is not enabled", r.Source, r.Destination)
		}
		if r.Source.Network() == r.Destination.Network() {
			return nil, fmt.Errorf("paymentengine: route %s -> %s stays on one network; same-network swaps are not supported", r.Source, r.Destination)
		}
		c.routes[r] = struct{}{}
	}
	return c, nil
}

// SupportsAsset implements Catalog.
func (c *StaticCatalog) SupportsAsset(a kernel.Asset) bool {
	_, ok := c.assets[a]
	return ok
}

// SupportsRoute implements Catalog.
func (c *StaticCatalog) SupportsRoute(src, dst kernel.Asset) bool {
	if !c.SupportsAsset(src) || !c.SupportsAsset(dst) {
		return false
	}
	if src == dst {
		return true
	}
	_, ok := c.routes[RoutePair{Source: src, Destination: dst}]
	return ok
}

// CanonicalAddress implements Catalog.
func (c *StaticCatalog) CanonicalAddress(n kernel.Network, address string) (string, error) {
	v, ok := c.validators[n]
	if !ok {
		return "", fmt.Errorf("no address validator for network %q", clip(string(n)))
	}
	return v(address)
}

// maxEchoed bounds how much caller-supplied text is copied into an error message.
const maxEchoed = 64

// clip shortens untrusted text before it is put into an error message.
func clip(s string) string {
	if len(s) <= maxEchoed {
		return s
	}
	return s[:maxEchoed] + "..."
}
