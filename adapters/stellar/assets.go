package stellar

import (
	"fmt"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

// Decimals is the number of decimal places every Stellar asset uses: the smallest unit is a stroop,
// one ten-millionth.
const Decimals = 7

// Asset ids. The id is how an asset is named in an intent: "native" for lumens and "CODE:ISSUER"
// for an issued asset. The contract an asset's payments go through is derived from the id and the
// network, never configured, so the two cannot disagree.
const (
	// NativeID is the id of lumens (XLM).
	NativeID = "native"
	// TestnetUSDCIssuer is the issuer of the testnet USDC the Stellar documentation lists. The
	// asset's contract on testnet was read from the ledger on 2026-12-17 and names this issuer
	// (docs/integrations/evidence/gate-s-2026-12-17.md).
	TestnetUSDCIssuer = "GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"
	// TestnetUSDCID is the id of testnet USDC.
	TestnetUSDCID = "USDC:" + TestnetUSDCIssuer
)

// asset is an enabled asset together with the contract its payments go through.
type asset struct {
	kernel     kernel.Asset
	contractID xdr.ContractId
}

// testnetAssets builds the assets this adapter carries on the testnet, in a fixed order. The
// contracts are derived from the testnet passphrase.
func testnetAssets() ([]asset, error) {
	native := xdr.MustNewNativeAsset()
	usdc, err := xdr.NewCreditAsset("USDC", TestnetUSDCIssuer)
	if err != nil {
		return nil, fmt.Errorf("stellar: the USDC asset: %w", err)
	}
	out := make([]asset, 0, 2)
	for _, def := range []struct {
		id string
		a  xdr.Asset
	}{{NativeID, native}, {TestnetUSDCID, usdc}} {
		k, err := kernel.NewAsset(kernel.StellarTestnet, def.id, Decimals)
		if err != nil {
			return nil, err
		}
		cid, err := def.a.ContractID(network.TestNetworkPassphrase)
		if err != nil {
			return nil, fmt.Errorf("stellar: the contract of %s: %w", def.id, err)
		}
		out = append(out, asset{kernel: k, contractID: xdr.ContractId(cid)})
	}
	return out, nil
}

// TestnetAssets are the assets the adapter carries on the Stellar testnet: lumens and USDC. It is
// what a payment-engine catalog enables for the network.
func TestnetAssets() []kernel.Asset {
	as, err := testnetAssets()
	if err != nil { // fixed inputs: a failure here is a programming error caught by the tests
		panic(err)
	}
	out := make([]kernel.Asset, len(as))
	for i, a := range as {
		out[i] = a.kernel
	}
	return out
}

// ContractAddress is the "C..." address of the contract an asset's payments go through, for
// display and for tests. It returns false for an asset the adapter does not carry.
func ContractAddress(a kernel.Asset) (string, bool) {
	as, err := testnetAssets()
	if err != nil {
		return "", false
	}
	for _, c := range as {
		if c.kernel == a {
			s, err := strkey.Encode(strkey.VersionByteContract, c.contractID[:])
			return s, err == nil
		}
	}
	return "", false
}

// decodeContract reads a "C..." address into a contract id.
func decodeContract(address string) (xdr.ContractId, error) {
	raw, err := strkey.Decode(strkey.VersionByteContract, address)
	if err != nil || len(raw) != 32 {
		return xdr.ContractId{}, fmt.Errorf("stellar: not a contract address")
	}
	var id xdr.ContractId
	copy(id[:], raw)
	return id, nil
}
