package kernel

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

var (
	// ErrInvalidAmount is returned for a negative, malformed or overflowing amount.
	ErrInvalidAmount = errors.New("kernel: invalid amount")
	// ErrAssetMismatch is returned when an operation mixes two different assets.
	ErrAssetMismatch = errors.New("kernel: asset mismatch")
	// ErrPrecisionLoss is returned (wrapped) when a decimal count change or a parsed
	// string would drop value.
	ErrPrecisionLoss = errors.New("kernel: precision loss")
)

// pow10 holds 10^0 .. 10^MaxDecimals, all of which fit in int64.
var pow10 = [MaxDecimals + 1]int64{
	1, 10, 100, 1_000, 10_000, 100_000, 1_000_000, 10_000_000, 100_000_000,
	1_000_000_000, 10_000_000_000, 100_000_000_000, 1_000_000_000_000,
	10_000_000_000_000, 100_000_000_000_000, 1_000_000_000_000_000,
	10_000_000_000_000_000, 100_000_000_000_000_000, 1_000_000_000_000_000_000,
}

// Money is a non-negative amount of an asset, stored as an integer count of the
// asset's smallest unit (stroops for Stellar, with 7 decimals). There is no
// constructor that takes a float, and no arithmetic that can wrap or go negative.
//
// The amount is bounded by math.MaxInt64, the range of a Stellar amount, so a value
// that is valid here can always be placed in a Stellar operation.
type Money struct {
	asset  Asset
	amount int64
}

// NewMoney builds Money from an integer count of the asset's smallest unit.
func NewMoney(asset Asset, amount int64) (Money, error) {
	if asset.IsZero() {
		return Money{}, fmt.Errorf("%w: zero asset", ErrInvalidAsset)
	}
	if amount < 0 {
		return Money{}, fmt.Errorf("%w: %d is negative", ErrInvalidAmount, amount)
	}
	return Money{asset: asset, amount: amount}, nil
}

// ParseMoney parses a decimal string such as "12.5" or "0.0000001" exactly.
//
// The grammar is strict so one amount has one spelling: digits, optionally a dot and
// more digits; no sign, exponent, spaces, thousands separators or leading zeros
// ("0.5" is fine, "00.5" is not). A fractional part with more digits than the asset
// has decimals is refused with ErrPrecisionLoss, never rounded.
func ParseMoney(asset Asset, s string) (Money, error) {
	if asset.IsZero() {
		return Money{}, fmt.Errorf("%w: zero asset", ErrInvalidAsset)
	}
	whole, frac, hasDot := strings.Cut(s, ".")
	if !isDigits(whole) || (len(whole) > 1 && whole[0] == '0') {
		return Money{}, fmt.Errorf("%w: %q is not a plain decimal number", ErrInvalidAmount, s)
	}
	d := int(asset.decimals)
	if hasDot {
		if !isDigits(frac) {
			return Money{}, fmt.Errorf("%w: %q is not a plain decimal number", ErrInvalidAmount, s)
		}
		if len(frac) > d {
			if strings.Trim(frac[d:], "0") == "" {
				// No value would be lost, but one amount must have one spelling.
				return Money{}, fmt.Errorf("%w: %q has redundant trailing zeros: %s has %d decimals",
					ErrInvalidAmount, s, asset, d)
			}
			return Money{}, fmt.Errorf("%w: %q has %d fractional digits but %s has %d decimals",
				ErrPrecisionLoss, s, len(frac), asset, d)
		}
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return Money{}, fmt.Errorf("%w: %q exceeds the maximum amount", ErrInvalidAmount, s)
	}
	scaled, ok := mulInt64(w, pow10[d])
	if !ok {
		return Money{}, fmt.Errorf("%w: %q exceeds the maximum amount", ErrInvalidAmount, s)
	}
	var f int64
	if len(frac) > 0 {
		// frac has at most d <= 18 digits, so the padded value is below 10^18.
		f, err = strconv.ParseInt(frac+strings.Repeat("0", d-len(frac)), 10, 64)
		if err != nil {
			return Money{}, fmt.Errorf("%w: %q is not a plain decimal number", ErrInvalidAmount, s)
		}
	}
	total, ok := addInt64(scaled, f)
	if !ok {
		return Money{}, fmt.Errorf("%w: %q exceeds the maximum amount", ErrInvalidAmount, s)
	}
	return Money{asset: asset, amount: total}, nil
}

// IsValid reports whether m was built by a constructor. The zero value Money{} has no
// asset and is not valid: arithmetic and conversion methods refuse it.
func (m Money) IsValid() bool { return !m.asset.IsZero() }

// Asset returns the asset of m.
func (m Money) Asset() Asset { return m.asset }

// Amount returns the integer count of the smallest unit.
func (m Money) Amount() int64 { return m.amount }

// IsZero reports whether the amount is zero.
func (m Money) IsZero() bool { return m.amount == 0 }

// Equal reports whether both the asset and the amount are identical.
func (m Money) Equal(o Money) bool { return m == o }

// Decimal renders the amount with exactly Decimals() fractional digits, for example
// "1.0000001" or "5.0000000". The output parses back to the same Money.
func (m Money) Decimal() string {
	d := int(m.asset.decimals)
	if d == 0 {
		return strconv.FormatInt(m.amount, 10)
	}
	p := pow10[d]
	return fmt.Sprintf("%d.%0*d", m.amount/p, d, m.amount%p)
}

// String returns the decimal amount and the asset, for logs and messages.
func (m Money) String() string { return m.Decimal() + " " + m.asset.String() }

// Add returns m + o. It fails if the assets differ or the sum would exceed the maximum.
func (m Money) Add(o Money) (Money, error) {
	if !m.IsValid() || !o.IsValid() {
		return Money{}, fmt.Errorf("%w: zero-value Money", ErrInvalidAsset)
	}
	if m.asset != o.asset {
		return Money{}, fmt.Errorf("%w: %s and %s", ErrAssetMismatch, m.asset, o.asset)
	}
	sum, ok := addInt64(m.amount, o.amount)
	if !ok {
		return Money{}, fmt.Errorf("%w: sum exceeds the maximum amount", ErrInvalidAmount)
	}
	return Money{asset: m.asset, amount: sum}, nil
}

// Sub returns m - o. It fails if the assets differ or the result would be negative.
func (m Money) Sub(o Money) (Money, error) {
	if !m.IsValid() || !o.IsValid() {
		return Money{}, fmt.Errorf("%w: zero-value Money", ErrInvalidAsset)
	}
	if m.asset != o.asset {
		return Money{}, fmt.Errorf("%w: %s and %s", ErrAssetMismatch, m.asset, o.asset)
	}
	if o.amount > m.amount {
		return Money{}, fmt.Errorf("%w: %s - %s would be negative", ErrInvalidAmount, m.Decimal(), o.Decimal())
	}
	return Money{asset: m.asset, amount: m.amount - o.amount}, nil
}

// Cmp compares two amounts of the same asset: -1, 0 or +1.
func (m Money) Cmp(o Money) (int, error) {
	if !m.IsValid() || !o.IsValid() {
		return 0, fmt.Errorf("%w: zero-value Money", ErrInvalidAsset)
	}
	if m.asset != o.asset {
		return 0, fmt.Errorf("%w: %s and %s", ErrAssetMismatch, m.asset, o.asset)
	}
	switch {
	case m.amount < o.amount:
		return -1, nil
	case m.amount > o.amount:
		return 1, nil
	}
	return 0, nil
}

// PrecisionLossError is the error behind ErrPrecisionLoss for a conversion: it carries
// what the conversion would have produced and what it would have dropped, so the
// caller can show or act on the remainder instead of losing it.
type PrecisionLossError struct {
	// Converted is the value in the target asset with the remainder cut off.
	Converted Money
	// Remainder is the dropped value, expressed in the source asset's smallest unit.
	Remainder Money
}

func (e *PrecisionLossError) Error() string {
	return fmt.Sprintf("%v: converting would drop %s", ErrPrecisionLoss, e.Remainder)
}

// Unwrap lets errors.Is(err, ErrPrecisionLoss) match.
func (e *PrecisionLossError) Unwrap() error { return ErrPrecisionLoss }

// Equivalence is an explicit statement that two assets are the same economic unit
// written with different precision or on different networks, for example USDC with 7
// decimals on Stellar and USDC with 6 decimals on an EVM chain. Rescale needs one, so a
// value can never be relabelled as an unrelated asset by accident: the pairing is
// created, reviewed and named in one place (an adapter or configuration), not at each
// call site.
type Equivalence struct {
	a, b Asset
}

// NewEquivalence states that a and b are the same unit at face value.
func NewEquivalence(a, b Asset) (Equivalence, error) {
	if a.IsZero() || b.IsZero() {
		return Equivalence{}, fmt.Errorf("%w: zero asset in equivalence", ErrInvalidAsset)
	}
	return Equivalence{a: a, b: b}, nil
}

// counterpart returns the other side of the pairing for x.
func (e Equivalence) counterpart(x Asset) (Asset, bool) {
	switch x {
	case e.a:
		return e.b, true
	case e.b:
		return e.a, true
	}
	return Asset{}, false
}

// Rescale expresses m in the other side of eq without changing its face value, for
// example 1.0000001 USDC with 7 decimals as 6-decimal USDC. m's asset must be one side
// of eq, otherwise it fails with ErrAssetMismatch.
//
// It is strict: if the result would drop value (fewer decimals and a non-zero
// remainder) it fails with a *PrecisionLossError, which matches ErrPrecisionLoss.
// Use SplitRescale when losing the remainder is an explicit, visible decision.
func (m Money) Rescale(eq Equivalence) (Money, error) {
	conv, rem, err := m.SplitRescale(eq)
	if err != nil {
		return Money{}, err
	}
	if !rem.IsZero() {
		return Money{}, &PrecisionLossError{Converted: conv, Remainder: rem}
	}
	return conv, nil
}

// SplitRescale converts m to the other side of eq and returns the converted value and
// the remainder that did not fit, so that nothing disappears:
// converted * 10^k + remainder == m, where k is the number of decimals removed. The
// remainder is in m's own asset and is zero when decimals grow or stay equal. Overflow
// when decimals grow is an error.
func (m Money) SplitRescale(eq Equivalence) (converted, remainder Money, err error) {
	if !m.IsValid() {
		return Money{}, Money{}, fmt.Errorf("%w: zero-value Money", ErrInvalidAsset)
	}
	target, ok := eq.counterpart(m.asset)
	if !ok {
		return Money{}, Money{}, fmt.Errorf("%w: %s is not part of the stated equivalence", ErrAssetMismatch, m.asset)
	}
	from, to := int(m.asset.decimals), int(target.decimals)
	zero := Money{asset: m.asset}
	switch {
	case to == from:
		return Money{asset: target, amount: m.amount}, zero, nil
	case to > from:
		v, ok := mulInt64(m.amount, pow10[to-from])
		if !ok {
			return Money{}, Money{}, fmt.Errorf("%w: %s does not fit in %d decimals", ErrInvalidAmount, m, to)
		}
		return Money{asset: target, amount: v}, zero, nil
	default:
		p := pow10[from-to]
		return Money{asset: target, amount: m.amount / p},
			Money{asset: m.asset, amount: m.amount % p}, nil
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	return onlyBytes(s, func(c byte) bool { return c >= '0' && c <= '9' })
}

// mulInt64 multiplies two non-negative values and reports overflow.
func mulInt64(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	if a > math.MaxInt64/b {
		return 0, false
	}
	return a * b, true
}

// addInt64 adds two non-negative values and reports overflow.
func addInt64(a, b int64) (int64, bool) {
	if a > math.MaxInt64-b {
		return 0, false
	}
	return a + b, true
}
