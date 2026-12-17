package stellar

import (
	"testing"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

func TestTestnetAssets(t *testing.T) {
	as := TestnetAssets()
	if len(as) != 2 {
		t.Fatalf("assets = %v", as)
	}
	for i, id := range []string{NativeID, TestnetUSDCID} {
		a := as[i]
		if a.Network() != kernel.StellarTestnet || a.ID() != id || a.Decimals() != Decimals || Decimals != 7 {
			t.Errorf("asset %d = %v with %d decimals", i, a, a.Decimals())
		}
	}
	if as[0] == as[1] {
		t.Error("the two assets are one")
	}
}

// The contract an asset's payments go through is derived from the asset and the passphrase. These
// are the contract addresses that were read from the live testnet (the lumens contract was called
// in the Gate S run, and the USDC contract's ledger entry names this issuer), so an error in the
// derivation, or a changed id, shows here without a network.
func TestContractsAreTheOnesSeenOnTheTestnet(t *testing.T) {
	as := TestnetAssets()
	for a, want := range map[kernel.Asset]string{
		as[0]: "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC",
		as[1]: "CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA",
	} {
		got, ok := ContractAddress(a)
		if !ok || got != want {
			t.Errorf("%s: contract %q, %v; want %s", a, got, ok, want)
		}
	}
}

func TestContractAddressOfAnAssetWeDoNotCarry(t *testing.T) {
	other, err := kernel.NewAsset(kernel.StellarTestnet, "USDC:GAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAWHF", Decimals)
	if err != nil {
		t.Fatal(err)
	}
	pubnet, err := kernel.NewAsset("stellar:pubnet", NativeID, Decimals)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []kernel.Asset{{}, other, pubnet} {
		if got, ok := ContractAddress(a); ok || got != "" {
			t.Errorf("%v: %q, %v", a, got, ok)
		}
	}
}
