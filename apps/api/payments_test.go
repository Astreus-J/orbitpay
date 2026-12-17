package main

import (
	"testing"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

// Until the Stellar adapter registers assets, nothing is accepted: a made-up address validator
// would accept payments to accounts that do not exist.
func TestNoAssetIsEnabledYet(t *testing.T) {
	c, err := paymentCatalog()
	if err != nil {
		t.Fatal(err)
	}
	usdc, _ := kernel.NewAsset(kernel.StellarTestnet, "USDC", 7)
	if c.SupportsAsset(usdc) || c.SupportsRoute(usdc, usdc) {
		t.Error("the catalog accepts an asset")
	}
	if _, err := c.CanonicalAddress(kernel.StellarTestnet, "GAAAAAAAAAAA"); err == nil {
		t.Error("the catalog accepts an address")
	}
}
