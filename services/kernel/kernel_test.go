package kernel

import (
	"errors"
	"math"
	"strings"
	"testing"
	"testing/quick"
	"time"
)

func mustAsset(t *testing.T, id string, decimals uint8) Asset {
	t.Helper()
	a, err := NewAsset(StellarTestnet, id, decimals)
	if err != nil {
		t.Fatalf("NewAsset(%q, %d): %v", id, decimals, err)
	}
	return a
}

func mustEquivalence(t *testing.T, a, b Asset) Equivalence {
	t.Helper()
	e, err := NewEquivalence(a, b)
	if err != nil {
		t.Fatalf("NewEquivalence: %v", err)
	}
	return e
}

func mustMoney(t *testing.T, a Asset, s string) Money {
	t.Helper()
	m, err := ParseMoney(a, s)
	if err != nil {
		t.Fatalf("ParseMoney(%q): %v", s, err)
	}
	return m
}

func TestParseNetwork(t *testing.T) {
	valid := []string{"stellar:testnet", "eip155:11155111", "eip155:1", "solana:5eykt4UsFv8P8NJdTREpY1vzqKqZKvdp", "abc:" + strings.Repeat("a", 32)}
	for _, s := range valid {
		if n, err := ParseNetwork(s); err != nil || n.String() != s || !n.Valid() {
			t.Errorf("ParseNetwork(%q) = %q, %v; want valid", s, n, err)
		}
	}
	invalid := []string{"", "stellar", "stellar:", ":testnet", "st:testnet", "stellarxyz:testnet", "Stellar:testnet",
		"stellar:test net", "stellar:test:net", "stellar:" + strings.Repeat("a", 33), "stellar:téstnet", "stellar:testnet\n"}
	for _, s := range invalid {
		if n, err := ParseNetwork(s); !errors.Is(err, ErrInvalidNetwork) || n != "" {
			t.Errorf("ParseNetwork(%q) = %q, %v; want ErrInvalidNetwork", s, n, err)
		}
	}
	if Network("").Valid() {
		t.Error("the zero Network must not be valid")
	}
}

func TestNewAsset(t *testing.T) {
	if _, err := NewAsset(StellarTestnet, "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5", 7); err != nil {
		t.Errorf("valid asset rejected: %v", err)
	}
	if _, err := NewAsset(StellarTestnet, "native", MaxDecimals); err != nil {
		t.Errorf("max decimals rejected: %v", err)
	}
	cases := map[string]struct {
		net      Network
		id       string
		decimals uint8
	}{
		"bad network":    {"nonsense", "native", 7},
		"empty id":       {StellarTestnet, "", 7},
		"space in id":    {StellarTestnet, "US DC", 7},
		"control in id":  {StellarTestnet, "US\x00DC", 7},
		"non-ascii id":   {StellarTestnet, "USDÇ", 7},
		"id too long":    {StellarTestnet, strings.Repeat("a", 129), 7},
		"too many decim": {StellarTestnet, "native", MaxDecimals + 1},
	}
	for name, c := range cases {
		if _, err := NewAsset(c.net, c.id, c.decimals); !errors.Is(err, ErrInvalidAsset) {
			t.Errorf("%s: err = %v; want ErrInvalidAsset", name, err)
		}
	}
	a := mustAsset(t, "USDC", 7)
	if a.Network() != StellarTestnet || a.ID() != "USDC" || a.Decimals() != 7 || a.IsZero() || a.String() != "stellar:testnet/USDC" {
		t.Errorf("accessors wrong: %+v", a)
	}
	if !(Asset{}).IsZero() {
		t.Error("zero Asset must report IsZero")
	}
	if mustAsset(t, "USDC", 7) == mustAsset(t, "USDC", 6) {
		t.Error("same id with different decimals must be different assets")
	}
}

func TestNewMoneyRejectsNegativeAndZeroAsset(t *testing.T) {
	a := mustAsset(t, "USDC", 7)
	if _, err := NewMoney(a, -1); !errors.Is(err, ErrInvalidAmount) {
		t.Errorf("negative: err = %v; want ErrInvalidAmount", err)
	}
	if _, err := NewMoney(a, math.MinInt64); !errors.Is(err, ErrInvalidAmount) {
		t.Errorf("MinInt64: err = %v; want ErrInvalidAmount", err)
	}
	if _, err := NewMoney(Asset{}, 1); !errors.Is(err, ErrInvalidAsset) {
		t.Errorf("zero asset: err = %v; want ErrInvalidAsset", err)
	}
	if m, err := NewMoney(a, math.MaxInt64); err != nil || m.Amount() != math.MaxInt64 {
		t.Errorf("max amount rejected: %v", err)
	}
	if m, err := NewMoney(a, 0); err != nil || !m.IsZero() {
		t.Errorf("zero amount rejected: %v", err)
	}
}

func TestParseMoney(t *testing.T) {
	usdc7 := mustAsset(t, "USDC", 7)
	usdc6 := mustAsset(t, "USDC", 6)
	whole := mustAsset(t, "SHARE", 0)

	ok := []struct {
		asset Asset
		in    string
		want  int64
	}{
		{usdc7, "0", 0},
		{usdc7, "1", 10_000_000},
		{usdc7, "1.0000001", 10_000_001},
		{usdc7, "0.0000001", 1},
		{usdc7, "12.5", 125_000_000},
		{usdc7, "922337203685.4775807", math.MaxInt64},
		{usdc6, "1.000001", 1_000_001},
		{whole, "42", 42},
		{whole, "9223372036854775807", math.MaxInt64},
	}
	for _, c := range ok {
		m, err := ParseMoney(c.asset, c.in)
		if err != nil || m.Amount() != c.want || m.Asset() != c.asset {
			t.Errorf("ParseMoney(%s, %q) = %v, %v; want %d", c.asset, c.in, m, err, c.want)
		}
	}

	malformed := []string{"", ".", ".5", "5.", "-1", "+1", "-0", "1e3", "1E3", "0x10", "1,000", " 1", "1 ", "1_000",
		"00.5", "01", "1.2.3", "NaN", "Inf", "١٢٣", "1\n", "٣.٥"}
	for _, in := range malformed {
		if _, err := ParseMoney(usdc7, in); !errors.Is(err, ErrInvalidAmount) {
			t.Errorf("ParseMoney(%q): err = %v; want ErrInvalidAmount", in, err)
		}
	}
	overflow := []string{"922337203685.4775808", "922337203686", "9223372036854775808", "99999999999999999999999"}
	for _, in := range overflow {
		if _, err := ParseMoney(usdc7, in); !errors.Is(err, ErrInvalidAmount) {
			t.Errorf("ParseMoney(%q): err = %v; want ErrInvalidAmount (overflow)", in, err)
		}
	}
	for _, in := range []string{"9223372036854775808", "-5"} {
		if _, err := ParseMoney(whole, in); !errors.Is(err, ErrInvalidAmount) {
			t.Errorf("ParseMoney(whole, %q): err = %v; want ErrInvalidAmount", in, err)
		}
	}
	// Extra fractional digits that carry value are a refusal to round, never a rounding.
	for _, in := range []string{"1.00000001", "0.12345678", "1.00000000000001"} {
		if _, err := ParseMoney(usdc7, in); !errors.Is(err, ErrPrecisionLoss) {
			t.Errorf("ParseMoney(%q): err = %v; want ErrPrecisionLoss", in, err)
		}
	}
	if _, err := ParseMoney(whole, "1.5"); !errors.Is(err, ErrPrecisionLoss) {
		t.Errorf("0-decimal asset with a fraction: err = %v; want ErrPrecisionLoss", err)
	}
	// Extra zeros lose nothing, so this is not a precision loss: it is a non-canonical spelling.
	for _, in := range []string{"1.00000000", "1.0000000000", "0.00000000"} {
		_, err := ParseMoney(usdc7, in)
		if !errors.Is(err, ErrInvalidAmount) || errors.Is(err, ErrPrecisionLoss) {
			t.Errorf("ParseMoney(%q): err = %v; want ErrInvalidAmount and not ErrPrecisionLoss", in, err)
		}
	}
	if _, err := ParseMoney(whole, "1.0"); !errors.Is(err, ErrInvalidAmount) || errors.Is(err, ErrPrecisionLoss) {
		t.Errorf("0-decimal asset with .0: err = %v; want ErrInvalidAmount", err)
	}
	if _, err := ParseMoney(Asset{}, "1"); !errors.Is(err, ErrInvalidAsset) {
		t.Errorf("zero asset: err = %v; want ErrInvalidAsset", err)
	}
}

func TestMoneyDecimalAndString(t *testing.T) {
	usdc7 := mustAsset(t, "USDC", 7)
	whole := mustAsset(t, "SHARE", 0)
	cases := map[string]string{"1": "1.0000000", "0": "0.0000000", "1.0000001": "1.0000001", "12.5": "12.5000000"}
	for in, want := range cases {
		if got := mustMoney(t, usdc7, in).Decimal(); got != want {
			t.Errorf("Decimal(%q) = %q; want %q", in, got, want)
		}
	}
	if got := mustMoney(t, whole, "42").Decimal(); got != "42" {
		t.Errorf("0-decimal Decimal = %q; want 42", got)
	}
	if got := mustMoney(t, usdc7, "1.5").String(); got != "1.5000000 stellar:testnet/USDC" {
		t.Errorf("String = %q", got)
	}
}

func TestAddSubCmp(t *testing.T) {
	usdc := mustAsset(t, "USDC", 7)
	other := mustAsset(t, "EURC", 7)
	one, two := mustMoney(t, usdc, "1"), mustMoney(t, usdc, "2")

	if sum, err := one.Add(two); err != nil || sum.Decimal() != "3.0000000" {
		t.Errorf("1+2 = %v, %v", sum, err)
	}
	if diff, err := two.Sub(one); err != nil || diff.Decimal() != "1.0000000" {
		t.Errorf("2-1 = %v, %v", diff, err)
	}
	if _, err := one.Sub(two); !errors.Is(err, ErrInvalidAmount) {
		t.Errorf("1-2: err = %v; want ErrInvalidAmount", err)
	}
	max, _ := NewMoney(usdc, math.MaxInt64)
	if _, err := max.Add(Money{asset: usdc, amount: 1}); !errors.Is(err, ErrInvalidAmount) {
		t.Errorf("max+1: err = %v; want ErrInvalidAmount", err)
	}
	foreign := mustMoney(t, other, "1")
	if _, err := one.Add(foreign); !errors.Is(err, ErrAssetMismatch) {
		t.Errorf("add across assets: err = %v; want ErrAssetMismatch", err)
	}
	if _, err := one.Sub(foreign); !errors.Is(err, ErrAssetMismatch) {
		t.Errorf("sub across assets: err = %v; want ErrAssetMismatch", err)
	}
	if _, err := one.Cmp(foreign); !errors.Is(err, ErrAssetMismatch) {
		t.Errorf("cmp across assets: err = %v; want ErrAssetMismatch", err)
	}
	var unset Money
	if unset.IsValid() || !one.IsValid() {
		t.Error("IsValid wrong")
	}
	if _, err := unset.Add(unset); !errors.Is(err, ErrInvalidAsset) {
		t.Errorf("zero Money + zero Money: err = %v; want ErrInvalidAsset", err)
	}
	if _, err := one.Add(unset); !errors.Is(err, ErrInvalidAsset) {
		t.Errorf("Add with a zero-value operand: err = %v; want ErrInvalidAsset", err)
	}
	if _, err := unset.Sub(one); !errors.Is(err, ErrInvalidAsset) {
		t.Errorf("Sub with a zero-value operand: err = %v; want ErrInvalidAsset", err)
	}
	if _, err := one.Cmp(unset); !errors.Is(err, ErrInvalidAsset) {
		t.Errorf("Cmp with a zero-value operand: err = %v; want ErrInvalidAsset", err)
	}
	for _, c := range []struct {
		a, b Money
		want int
	}{{one, two, -1}, {two, one, 1}, {one, one, 0}} {
		if got, err := c.a.Cmp(c.b); err != nil || got != c.want {
			t.Errorf("Cmp(%v, %v) = %d, %v; want %d", c.a, c.b, got, err, c.want)
		}
	}
	if !one.Equal(mustMoney(t, usdc, "1")) || one.Equal(two) {
		t.Error("Equal wrong")
	}
}

// The motivating case of threat T-12: Stellar USDC has 7 decimals, CCTP messages use 6.
func TestRescaleReportsDroppedRemainder(t *testing.T) {
	usdc7 := mustAsset(t, "USDC", 7)
	usdc6 := mustAsset(t, "USDC6", 6)
	m := mustMoney(t, usdc7, "1.0000001")
	eq := mustEquivalence(t, usdc7, usdc6)

	// Strict conversion refuses and says what would have been dropped.
	_, err := m.Rescale(eq)
	if !errors.Is(err, ErrPrecisionLoss) {
		t.Fatalf("Rescale err = %v; want ErrPrecisionLoss", err)
	}
	var pl *PrecisionLossError
	if !errors.As(err, &pl) {
		t.Fatalf("Rescale err = %T; want *PrecisionLossError", err)
	}
	if pl.Remainder.Amount() != 1 || pl.Remainder.Asset() != usdc7 || pl.Remainder.Decimal() != "0.0000001" {
		t.Errorf("remainder = %v; want 0.0000001 of the 7-decimal asset", pl.Remainder)
	}
	if pl.Converted.Decimal() != "1.000000" || pl.Converted.Asset() != usdc6 {
		t.Errorf("converted = %v; want 1.000000 of the 6-decimal asset", pl.Converted)
	}
	if !strings.Contains(err.Error(), "0.0000001") {
		t.Errorf("error text %q must name the dropped amount", err)
	}

	// The explicit split returns both parts; nothing is hidden.
	conv, rem, err := m.SplitRescale(eq)
	if err != nil || conv.Amount() != 1_000_000 || rem.Amount() != 1 {
		t.Errorf("SplitRescale = %v, %v, %v", conv, rem, err)
	}

	// An exact value converts strictly.
	exact := mustMoney(t, usdc7, "1.0000000")
	if got, err := exact.Rescale(eq); err != nil || got.Decimal() != "1.000000" {
		t.Errorf("exact Rescale = %v, %v", got, err)
	}
	// Converting up is lossless and reversible.
	up, err := mustMoney(t, usdc6, "2.5").Rescale(eq)
	if err != nil || up.Decimal() != "2.5000000" {
		t.Errorf("up = %v, %v", up, err)
	}
}

// A value cannot be relabelled as an unrelated asset: Rescale needs an explicit
// Equivalence that names the asset being converted.
func TestRescaleRequiresAnEquivalenceThatNamesTheAsset(t *testing.T) {
	usdc7 := mustAsset(t, "USDC", 7)
	usdc6 := mustAsset(t, "USDC6", 6)
	eurc6 := mustAsset(t, "EURC", 6)
	usdcToEurc := mustEquivalence(t, usdc7, eurc6)
	m := mustMoney(t, usdc7, "1.5")

	// The pairing is symmetric, and a value converts to the side it is not on.
	got, err := m.Rescale(usdcToEurc)
	if err != nil || got.Asset() != eurc6 || got.Decimal() != "1.500000" {
		t.Errorf("Rescale across the stated pairing = %v, %v", got, err)
	}
	back, err := got.Rescale(usdcToEurc)
	if err != nil || back != m {
		t.Errorf("Rescale back = %v, %v; want %v", back, err, m)
	}

	// An equivalence between other assets does not apply to m.
	other := mustEquivalence(t, usdc6, eurc6)
	if _, err := m.Rescale(other); !errors.Is(err, ErrAssetMismatch) {
		t.Errorf("Rescale with an unrelated equivalence: err = %v; want ErrAssetMismatch", err)
	}
	if _, _, err := m.SplitRescale(other); !errors.Is(err, ErrAssetMismatch) {
		t.Errorf("SplitRescale with an unrelated equivalence: err = %v; want ErrAssetMismatch", err)
	}
	// The zero Equivalence and the zero Money are refused.
	if _, err := m.Rescale(Equivalence{}); !errors.Is(err, ErrAssetMismatch) {
		t.Errorf("Rescale with the zero Equivalence: err = %v; want ErrAssetMismatch", err)
	}
	if _, err := (Money{}).Rescale(Equivalence{}); !errors.Is(err, ErrInvalidAsset) {
		t.Errorf("zero Money Rescale: err = %v; want ErrInvalidAsset", err)
	}
	if _, err := NewEquivalence(Asset{}, usdc7); !errors.Is(err, ErrInvalidAsset) {
		t.Errorf("NewEquivalence with a zero asset: err = %v; want ErrInvalidAsset", err)
	}
	if _, err := NewEquivalence(usdc7, Asset{}); !errors.Is(err, ErrInvalidAsset) {
		t.Errorf("NewEquivalence with a zero asset: err = %v; want ErrInvalidAsset", err)
	}
}

func TestRescaleUpOverflows(t *testing.T) {
	low := mustAsset(t, "X", 0)
	high := mustAsset(t, "Y", 18)
	m, _ := NewMoney(low, 10)
	eq := mustEquivalence(t, low, high)
	if _, err := m.Rescale(eq); !errors.Is(err, ErrInvalidAmount) {
		t.Errorf("10 -> 18 decimals: err = %v; want ErrInvalidAmount (overflow)", err)
	}
	small, _ := NewMoney(low, 9)
	if got, err := small.Rescale(eq); err != nil || got.Amount() != 9_000_000_000_000_000_000 {
		t.Errorf("9 -> 18 decimals = %v, %v", got, err)
	}
}

// --- properties -------------------------------------------------------------------

func quickConfig() *quick.Config { return &quick.Config{MaxCount: 2000} }

func normalize(raw int64, d uint8) (amount int64, decimals uint8) {
	decimals = d % (MaxDecimals + 1)
	if raw == math.MinInt64 {
		raw = math.MaxInt64
	}
	if raw < 0 {
		raw = -raw
	}
	return raw, decimals
}

func TestPropertyDecimalRoundTrip(t *testing.T) {
	f := func(raw int64, d uint8) bool {
		amount, decimals := normalize(raw, d)
		a, err := NewAsset(StellarTestnet, "T", decimals)
		if err != nil {
			return false
		}
		m, err := NewMoney(a, amount)
		if err != nil {
			return false
		}
		back, err := ParseMoney(a, m.Decimal())
		return err == nil && back == m
	}
	if err := quick.Check(f, quickConfig()); err != nil {
		t.Error(err)
	}
}

func TestPropertySplitRescaleLosesNothing(t *testing.T) {
	f := func(raw int64, from, to uint8) bool {
		amount, fd := normalize(raw, from)
		_, td := normalize(0, to)
		src, _ := NewAsset(StellarTestnet, "S", fd)
		dst, _ := NewAsset(StellarTestnet, "D", td)
		m, _ := NewMoney(src, amount)
		eq, _ := NewEquivalence(src, dst)
		conv, rem, err := m.SplitRescale(eq)
		if td > fd {
			// Growing decimals is either exact or an overflow error, never a silent change.
			if err != nil {
				return errors.Is(err, ErrInvalidAmount)
			}
			return rem.IsZero() && conv.Amount()/pow10[td-fd] == amount && conv.Amount()%pow10[td-fd] == 0
		}
		if err != nil {
			return false
		}
		k := pow10[fd-td]
		// converted * 10^k + remainder == original, and the remainder is smaller than one unit of the target.
		return conv.Amount()*k+rem.Amount() == amount && rem.Amount() < k && rem.Asset() == src && conv.Asset() == dst
	}
	if err := quick.Check(f, quickConfig()); err != nil {
		t.Error(err)
	}
}

func TestPropertyStrictRescaleEqualsSplitWhenExact(t *testing.T) {
	f := func(raw int64, from, to uint8) bool {
		amount, fd := normalize(raw, from)
		_, td := normalize(0, to)
		src, _ := NewAsset(StellarTestnet, "S", fd)
		dst, _ := NewAsset(StellarTestnet, "D", td)
		m, _ := NewMoney(src, amount)
		eq, _ := NewEquivalence(src, dst)
		strict, serr := m.Rescale(eq)
		conv, rem, perr := m.SplitRescale(eq)
		switch {
		case perr != nil:
			return errors.Is(serr, ErrInvalidAmount)
		case rem.IsZero():
			return serr == nil && strict == conv
		default:
			return errors.Is(serr, ErrPrecisionLoss)
		}
	}
	if err := quick.Check(f, quickConfig()); err != nil {
		t.Error(err)
	}
}

func TestPropertyAddSubInverse(t *testing.T) {
	a := mustAsset(t, "USDC", 7)
	f := func(x, y int64) bool {
		x, _ = normalize(x, 0)
		y, _ = normalize(y, 0)
		mx, _ := NewMoney(a, x)
		my, _ := NewMoney(a, y)
		sum, err := mx.Add(my)
		if err != nil {
			return x > math.MaxInt64-y // only fails on genuine overflow
		}
		back, err := sum.Sub(my)
		return err == nil && back == mx
	}
	if err := quick.Check(f, quickConfig()); err != nil {
		t.Error(err)
	}
}

func FuzzParseMoney(f *testing.F) {
	for _, s := range []string{"0", "1", "1.0000001", "922337203685.4775807", "-1", "1e5", ".", "00", "٣"} {
		f.Add(s, uint8(7))
	}
	f.Fuzz(func(t *testing.T, s string, d uint8) {
		a, err := NewAsset(StellarTestnet, "F", d%(MaxDecimals+1))
		if err != nil {
			t.Skip()
		}
		m, err := ParseMoney(a, s)
		if err != nil {
			return
		}
		// Anything accepted is canonical: it round-trips and is never negative.
		if m.Amount() < 0 {
			t.Fatalf("ParseMoney(%q) produced a negative amount", s)
		}
		back, err := ParseMoney(a, m.Decimal())
		if err != nil || back != m {
			t.Fatalf("round trip of %q failed: %v, %v", s, back, err)
		}
	})
}

// --- ids and clock ----------------------------------------------------------------

func TestRandomIDs(t *testing.T) {
	var g IDGenerator = RandomIDs{}
	seen := map[ID]bool{}
	for i := 0; i < 2000; i++ {
		id, err := g.NewID(PrefixPaymentIntent)
		if err != nil {
			t.Fatal(err)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
		if _, err := ParseID(PrefixPaymentIntent, id.String()); err != nil {
			t.Fatalf("generated id %q does not parse: %v", id, err)
		}
		if id.Prefix() != PrefixPaymentIntent {
			t.Fatalf("Prefix() = %q", id.Prefix())
		}
	}
	if _, err := g.NewID("X"); !errors.Is(err, ErrInvalidID) {
		t.Errorf("bad prefix: err = %v; want ErrInvalidID", err)
	}
}

func TestSequentialIDsAreDeterministic(t *testing.T) {
	g1, g2 := &SequentialIDs{}, &SequentialIDs{}
	for i := 0; i < 50; i++ {
		a, _ := g1.NewID(PrefixAgent)
		b, _ := g2.NewID(PrefixAgent)
		if a != b {
			t.Fatalf("step %d: %q != %q", i, a, b)
		}
		if _, err := ParseID(PrefixAgent, a.String()); err != nil {
			t.Fatalf("sequential id %q does not parse: %v", a, err)
		}
	}
	first, _ := (&SequentialIDs{}).NewID(PrefixAgent)
	second, _ := (&SequentialIDs{}).NewID(PrefixPaymentIntent)
	if first.String()[len("agt_"):] != second.String()[len("pi_"):] {
		t.Error("the Nth id must have the same body for any prefix")
	}
	if _, err := g1.NewID("1"); !errors.Is(err, ErrInvalidID) {
		t.Errorf("bad prefix: err = %v; want ErrInvalidID", err)
	}
}

func TestParseIDRefusesWrongKindAndMalformed(t *testing.T) {
	good, _ := (&SequentialIDs{}).NewID(PrefixPaymentIntent)
	if _, err := ParseID(PrefixAgent, good.String()); !errors.Is(err, ErrInvalidID) {
		t.Errorf("payment intent id parsed as an agent id: err = %v", err)
	}
	body := good.String()[len("pi_"):]
	bad := []string{
		"", "pi_", "pi" + body, "pi_" + body[1:], "pi_" + body + "a", "PI_" + body,
		"pi_" + strings.ToUpper(body), "pi_" + strings.Repeat("1", 26), "pi_" + strings.Repeat("a", 25) + "!",
		// 26 chars whose last character sets the unused trailing bits: a second spelling of an id.
		"pi_" + body[:25] + "b",
	}
	for _, s := range bad {
		if _, err := ParseID(PrefixPaymentIntent, s); !errors.Is(err, ErrInvalidID) {
			t.Errorf("ParseID(%q): err = %v; want ErrInvalidID", s, err)
		}
	}
	if _, err := ParseID("BAD", good.String()); !errors.Is(err, ErrInvalidID) {
		t.Errorf("invalid wanted prefix: err = %v; want ErrInvalidID", err)
	}
	var zero ID
	if !zero.IsZero() || zero.Prefix() != "" || zero.String() != "" {
		t.Error("the zero ID must be zero, with no prefix and no text")
	}
	if good.IsZero() {
		t.Error("a parsed ID must not be zero")
	}
	// A failed parse never returns a usable ID.
	if id, err := ParseID(PrefixPaymentIntent, "pi_nope"); err == nil || !id.IsZero() {
		t.Errorf("ParseID of garbage = %v, %v; want the zero ID and an error", id, err)
	}
}

func TestSystemClockIsUTC(t *testing.T) {
	now := SystemClock{}.Now()
	if now.Location() != time.UTC {
		t.Errorf("location = %v; want UTC", now.Location())
	}
	if d := time.Since(now); d < -time.Second || d > time.Second {
		t.Errorf("SystemClock is %v off the real time", d)
	}
}

func TestFakeClock(t *testing.T) {
	zone := time.FixedZone("X", 3*3600)
	start := time.Date(2026, 12, 17, 12, 0, 0, 0, zone)
	c := NewFakeClock(start)
	var clock Clock = c
	if !clock.Now().Equal(start) || clock.Now().Location() != time.UTC {
		t.Errorf("Now = %v; want the start instant in UTC", clock.Now())
	}
	c.Advance(90 * time.Second)
	if got := clock.Now().Sub(start); got != 90*time.Second {
		t.Errorf("after Advance: %v", got)
	}
	c.Advance(-30 * time.Second)
	if got := clock.Now().Sub(start); got != 60*time.Second {
		t.Errorf("after negative Advance: %v", got)
	}
	c.Set(start)
	if !clock.Now().Equal(start) {
		t.Error("Set did not move the clock")
	}
}

func TestFakeClockIsSafeForConcurrentUse(t *testing.T) {
	c := NewFakeClock(time.Unix(0, 0))
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() {
			for j := 0; j < 200; j++ {
				c.Advance(time.Millisecond)
				_ = c.Now()
			}
			done <- struct{}{}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
	if got := c.Now().Sub(time.Unix(0, 0)); got != 8*200*time.Millisecond {
		t.Errorf("lost updates: clock advanced %v; want %v", got, 8*200*time.Millisecond)
	}
}
