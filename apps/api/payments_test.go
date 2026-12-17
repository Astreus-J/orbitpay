package main

import (
	"testing"

	"github.com/Astreus-J/orbitpay/adapters/stellar"
	"github.com/Astreus-J/orbitpay/services/kernel"
)

// The deployment accepts the Stellar testnet's two assets and nothing else, and checks addresses
// with the Stellar adapter.
func TestOnlyTheStellarTestnetAssetsAreEnabled(t *testing.T) {
	c, err := paymentCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range stellar.TestnetAssets() {
		if !c.SupportsAsset(a) || !c.SupportsRoute(a, a) {
			t.Errorf("%s is not enabled", a)
		}
	}
	native := stellar.TestnetAssets()[0]
	usdc := stellar.TestnetAssets()[1]
	if c.SupportsRoute(native, usdc) || c.SupportsRoute(usdc, native) {
		t.Error("a route between two assets exists: there is no swap")
	}
	other := func(n kernel.Network, id string, decimals uint8) kernel.Asset {
		a, err := kernel.NewAsset(n, id, decimals)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	for name, a := range map[string]kernel.Asset{
		"a made-up USDC":        other(kernel.StellarTestnet, "USDC", 7),
		"USDC at six decimals":  other(kernel.StellarTestnet, stellar.TestnetUSDCID, 6),
		"lumens on mainnet":     other("stellar:pubnet", stellar.NativeID, 7),
		"an EVM chain's native": other("eip155:1", "native", 18),
	} {
		if c.SupportsAsset(a) {
			t.Errorf("%s is enabled", name)
		}
	}
}

func TestAddressesAreCheckedByTheStellarAdapter(t *testing.T) {
	c, err := paymentCatalog()
	if err != nil {
		t.Fatal(err)
	}
	const good = "GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"
	if got, err := c.CanonicalAddress(kernel.StellarTestnet, good); err != nil || got != good {
		t.Errorf("a real account: %q, %v", got, err)
	}
	for _, bad := range []string{"GAAAAAAAAAAA", "", "0x71C7656EC7ab88b098defB751B7401B5f6d8976F", "gbbd47if6lwk7p7mdevscwr7dpuwv3ny3dtqevfl4nat4aqh3zllfla5"} {
		if _, err := c.CanonicalAddress(kernel.StellarTestnet, bad); err == nil {
			t.Errorf("the catalog accepts %q", bad)
		}
	}
	if _, err := c.CanonicalAddress("stellar:pubnet", good); err == nil {
		t.Error("the catalog has an address check for the public network")
	}
}
