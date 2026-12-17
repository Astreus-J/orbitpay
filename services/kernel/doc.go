// Package kernel holds the small value types every OrbitPay module shares: Network,
// Asset, Money, prefixed IDs and an injectable Clock and ID generator.
//
// It is deliberately tiny and pure. It does no I/O, reads no environment, and imports
// nothing but the Go standard library (enforced by a test). If something here needs
// another module, it does not belong here. See docs/architecture/modules.md.
//
// The invariants it protects:
//
//   - Money is an integer count of an asset's smallest unit. No floating point exists
//     anywhere in the API, so a float can never become an amount.
//   - An amount is never negative and never overflows int64 (the range of a Stellar
//     amount). Arithmetic and parsing fail instead of wrapping.
//   - Changing the number of decimals never silently drops value: the strict conversion
//     fails, and the explicit split conversion returns the dropped remainder
//     (threat T-12, docs/security/threat-model.md).
package kernel
