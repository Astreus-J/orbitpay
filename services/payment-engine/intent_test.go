package paymentengine

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
)

func newID(t *testing.T, p kernel.Prefix) kernel.ID {
	t.Helper()
	id, err := (&kernel.SequentialIDs{}).NewID(p)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func violationFields(t *testing.T, err error) []string {
	t.Helper()
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %T %v; want *ValidationError", err, err)
	}
	fields := make([]string, len(ve.Violations))
	for i, v := range ve.Violations {
		fields[i] = v.Field
	}
	return fields
}

func TestNewIntentSingleChain(t *testing.T) {
	f := newFixture(t)
	id := newID(t, kernel.PrefixPaymentIntent)
	terms := f.terms()
	i, err := NewIntent(id, terms, f.clock.Now(), f.rules)
	if err != nil {
		t.Fatal(err)
	}
	if i.IsZero() || i.ID() != id || i.AgentID() != f.agent {
		t.Errorf("identity wrong: %+v", i)
	}
	if i.State() != lifecycle.Requested {
		t.Errorf("state = %s; want REQUESTED", i.State())
	}
	if i.Route() != lifecycle.SingleChain {
		t.Errorf("route = %s; want SINGLE_CHAIN", i.Route())
	}
	if !i.ExpiresAt().Equal(terms.ExpiresAt) || i.ExpiresAt().Location() != time.UTC {
		t.Errorf("expiry = %v; want %v in UTC", i.ExpiresAt(), terms.ExpiresAt)
	}
	if !i.CreatedAt().Equal(f.clock.Now()) || i.CreatedAt().Location() != time.UTC {
		t.Errorf("createdAt = %v", i.CreatedAt())
	}
	if i.Amount() != terms.Amount || i.Destination() != f.usdc || i.Payer() != terms.Payer || i.Payee() != terms.Payee || i.Protocol() != terms.Protocol {
		t.Errorf("terms not preserved: %+v", i)
	}
	// The state machine accepts the first step from the state the intent starts in.
	if !lifecycle.CanTransition(i.Route(), i.State(), lifecycle.Authorized) {
		t.Error("a new intent must be able to move to AUTHORIZED")
	}
}

func TestNewIntentCrossChain(t *testing.T) {
	f := newFixture(t)
	i, err := NewIntent(newID(t, kernel.PrefixPaymentIntent), f.crossTerms(), f.clock.Now(), f.rules)
	if err != nil {
		t.Fatal(err)
	}
	if i.Route() != lifecycle.CrossChain || i.State() != lifecycle.Requested {
		t.Errorf("route/state = %s/%s; want CROSS_CHAIN/REQUESTED", i.Route(), i.State())
	}
	if i.Destination() != f.evmUSDC {
		t.Errorf("destination = %v", i.Destination())
	}
}

func TestIntentTermsAreImmutable(t *testing.T) {
	f := newFixture(t)
	terms := f.terms()
	i, err := NewIntent(newID(t, kernel.PrefixPaymentIntent), terms, f.clock.Now(), f.rules)
	if err != nil {
		t.Fatal(err)
	}
	// Changing the caller's copy of the terms must not change the intent.
	terms.Payee = AccountRef{Network: kernel.StellarTestnet, Address: "GZZZZZZZZZZZ"}
	terms.Amount = f.money(f.usdc, "9999")
	terms.ExpiresAt = terms.ExpiresAt.Add(100 * time.Hour)
	if i.Payee().Address != bob || i.Amount().Decimal() != "10.0000000" || i.ExpiresAt().Sub(f.clock.Now()) != time.Hour {
		t.Errorf("intent changed through the caller's Terms: %+v", i)
	}
	// Accessors return copies.
	p := i.Payer()
	p.Address = "x"
	if i.Payer().Address != alice {
		t.Error("intent changed through an accessor's return value")
	}
}

func TestIsExpiredAt(t *testing.T) {
	f := newFixture(t)
	i, _ := NewIntent(newID(t, kernel.PrefixPaymentIntent), f.terms(), f.clock.Now(), f.rules)
	exp := i.ExpiresAt()
	for _, c := range []struct {
		at   time.Time
		want bool
	}{
		{exp.Add(-time.Nanosecond), false},
		{exp, true},
		{exp.Add(time.Second), true},
		{f.clock.Now(), false},
	} {
		if got := i.IsExpiredAt(c.at); got != c.want {
			t.Errorf("IsExpiredAt(%v) = %v; want %v", c.at.Sub(exp), got, c.want)
		}
	}
}

func TestValidationErrors(t *testing.T) {
	f := newFixture(t)
	zeroUSDC := f.money(f.usdc, "0")
	cases := []struct {
		name   string
		mutate func(*Terms)
		want   error
		field  string
	}{
		{"missing agent", func(t *Terms) { t.AgentID = kernel.ID{} }, ErrInvalidAgent, "agent_id"},
		{"wrong kind of agent id", func(t *Terms) { t.AgentID = newID(f.t, kernel.PrefixPaymentIntent) }, ErrInvalidAgent, "agent_id"},
		{"zero value amount", func(t *Terms) { t.Amount = kernel.Money{} }, ErrInvalidAmount, "amount"},
		{"zero amount", func(t *Terms) { t.Amount = zeroUSDC }, ErrInvalidAmount, "amount"},
		{"unsupported source asset", func(t *Terms) { t.Amount = f.money(f.unlisted, "1"); t.Destination = f.unlisted }, ErrUnsupportedAsset, "amount.asset"},
		{"missing destination", func(t *Terms) { t.Destination = kernel.Asset{} }, ErrUnsupportedAsset, "destination"},
		{"unsupported destination", func(t *Terms) { t.Destination = f.unlisted }, ErrUnsupportedAsset, "destination"},
		{"swap on one network", func(t *Terms) { t.Destination = f.eurc }, ErrUnsupportedRoute, "destination"},
		{"cross-chain route not enabled", func(t *Terms) {
			t.Amount = f.money(f.eurc, "1")
			t.Destination = f.evmUSDC
			t.Payee = AccountRef{Network: evmTestnet, Address: evmTo}
		}, ErrUnsupportedRoute, "destination"},
		{"payer network differs from asset", func(t *Terms) { t.Payer.Network = evmTestnet }, ErrNetworkMismatch, "payer.network"},
		{"payee network differs from destination", func(t *Terms) { t.Payee.Network = evmTestnet }, ErrNetworkMismatch, "payee.network"},
		{"missing payer network", func(t *Terms) { t.Payer.Network = "" }, ErrInvalidAddress, "payer.network"},
		{"missing payer", func(t *Terms) { t.Payer = AccountRef{} }, ErrInvalidAddress, "payer.address"},
		{"missing payee", func(t *Terms) { t.Payee = AccountRef{} }, ErrInvalidAddress, "payee.network"},
		{"payer address longer than the bound", func(t *Terms) { t.Payer.Address = strings.Repeat("G", 257) }, ErrInvalidAddress, "payer.address"},
		{"payee network longer than the bound", func(t *Terms) { t.Payee.Network = kernel.Network(strings.Repeat("a", 257)) }, ErrInvalidAddress, "payee.network"},
		{"malformed payer address", func(t *Terms) { t.Payer.Address = "nope" }, ErrInvalidAddress, "payer.address"},
		{"malformed payee address", func(t *Terms) { t.Payee.Address = bob + "X" }, ErrInvalidAddress, "payee.address"},
		{"empty payee address", func(t *Terms) { t.Payee.Address = "" }, ErrInvalidAddress, "payee.address"},
		{"evm address on a stellar payee", func(t *Terms) { t.Payee.Address = evmTo }, ErrInvalidAddress, "payee.address"},
		{"payer is payee", func(t *Terms) { t.Payee = t.Payer }, ErrSamePayerAndPayee, "payee.address"},
		{"asset with the wrong decimals", func(t *Terms) {
			wrong, _ := kernel.NewAsset(kernel.StellarTestnet, "USDC", 6)
			m, _ := kernel.NewMoney(wrong, 1)
			t.Amount, t.Destination = m, wrong
		}, ErrUnsupportedAsset, "amount.asset"},
		{"missing expiry", func(t *Terms) { t.ExpiresAt = time.Time{} }, ErrInvalidExpiry, "expires_at"},
		{"expiry now", func(t *Terms) { t.ExpiresAt = f.clock.Now() }, ErrInvalidExpiry, "expires_at"},
		{"expiry in the past", func(t *Terms) { t.ExpiresAt = f.clock.Now().Add(-time.Hour) }, ErrInvalidExpiry, "expires_at"},
		{"expiry less than a microsecond ahead", func(t *Terms) { t.ExpiresAt = f.clock.Now().Add(300 * time.Nanosecond) }, ErrInvalidExpiry, "expires_at"},
		{"expiry beyond the maximum", func(t *Terms) { t.ExpiresAt = f.clock.Now().Add(24*time.Hour + time.Nanosecond) }, ErrInvalidExpiry, "expires_at"},
		{"x402 without a reference", func(t *Terms) { t.Protocol = ProtocolContext{Kind: ProtocolX402} }, ErrInvalidProtocolContext, "protocol"},
		{"unknown protocol", func(t *Terms) { t.Protocol.Kind = "carrier-pigeon" }, ErrInvalidProtocolContext, "protocol"},
		{"mpp is not implemented", func(t *Terms) { t.Protocol.Kind = "mpp" }, ErrInvalidProtocolContext, "protocol"},
		{"empty protocol kind", func(t *Terms) { t.Protocol = ProtocolContext{} }, ErrInvalidProtocolContext, "protocol"},
		{"direct with a reference", func(t *Terms) { t.Protocol.Reference = "abc" }, ErrInvalidProtocolContext, "protocol"},
		{"x402 reference too long", func(t *Terms) { t.Protocol = ProtocolContext{Kind: ProtocolX402, Reference: strings.Repeat("a", 257)} }, ErrInvalidProtocolContext, "protocol"},
		{"x402 reference with a space", func(t *Terms) { t.Protocol = ProtocolContext{Kind: ProtocolX402, Reference: "a b"} }, ErrInvalidProtocolContext, "protocol"},
		{"x402 reference with a newline", func(t *Terms) { t.Protocol = ProtocolContext{Kind: ProtocolX402, Reference: "a\nb"} }, ErrInvalidProtocolContext, "protocol"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			terms := f.terms()
			c.mutate(&terms)
			_, err := NewIntent(newID(t, kernel.PrefixPaymentIntent), terms, f.clock.Now(), f.rules)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v; want %v", err, c.want)
			}
			found := false
			for _, field := range violationFields(t, err) {
				found = found || field == c.field
			}
			if !found {
				t.Errorf("fields %v do not include %q", violationFields(t, err), c.field)
			}
		})
	}
}

func TestX402IntentWithAReferenceIsAccepted(t *testing.T) {
	f := newFixture(t)
	terms := f.terms()
	terms.Protocol = ProtocolContext{Kind: ProtocolX402, Reference: "sha256-0123456789abcdef"}
	i, err := NewIntent(newID(t, kernel.PrefixPaymentIntent), terms, f.clock.Now(), f.rules)
	if err != nil || i.Protocol() != terms.Protocol {
		t.Fatalf("x402 intent: %v, %v", i, err)
	}
}

// Two spellings of one account are one account: the engine stores and compares the
// canonical form, so the self-payment rule and later allowlists cannot be bypassed.
func TestAddressesAreStoredAndComparedInCanonicalForm(t *testing.T) {
	f := newFixture(t)
	terms := f.evmTerms()
	terms.Payer.Address = "0xABCDEF01"
	terms.Payee.Address = "0xabcdef01"
	if err := terms.Validate(f.clock.Now(), f.rules); !errors.Is(err, ErrSamePayerAndPayee) {
		t.Errorf("same account in two spellings: err = %v; want ErrSamePayerAndPayee", err)
	}

	terms = f.evmTerms()
	terms.Payer.Address = "0x1A2B3C4D"
	terms.Payee.Address = "0xABCDEF01"
	i, err := NewIntent(newID(t, kernel.PrefixPaymentIntent), terms, f.clock.Now(), f.rules)
	if err != nil {
		t.Fatal(err)
	}
	if i.Payer().Address != "0x1a2b3c4d" || i.Payee().Address != "0xabcdef01" {
		t.Errorf("stored addresses %q and %q are not canonical", i.Payer().Address, i.Payee().Address)
	}
	// The caller's terms are untouched.
	if terms.Payee.Address != "0xABCDEF01" {
		t.Error("normalisation changed the caller's Terms")
	}
}

func TestUntrustedTextInErrorsIsBounded(t *testing.T) {
	f := newFixture(t)
	huge := strings.Repeat("x", 5<<20)
	terms := f.terms()
	terms.Payer = AccountRef{Network: kernel.Network(huge), Address: huge}
	terms.Payee = AccountRef{Network: kernel.StellarTestnet, Address: huge}
	terms.Protocol.Kind = ProtocolKind(huge)
	err := terms.Validate(f.clock.Now(), f.rules)
	if err == nil {
		t.Fatal("accepted")
	}
	if n := len(err.Error()); n > 4096 {
		t.Errorf("error text is %d bytes: caller-supplied text must be bounded", n)
	}
}

func TestUnsupportedAssetMessageShowsDecimals(t *testing.T) {
	f := newFixture(t)
	terms := f.terms()
	wrong, _ := kernel.NewAsset(kernel.StellarTestnet, "USDC", 6)
	terms.Amount, _ = kernel.NewMoney(wrong, 1)
	terms.Destination = wrong
	err := terms.Validate(f.clock.Now(), f.rules)
	if err == nil || !strings.Contains(err.Error(), "6 decimals") {
		t.Errorf("err = %v; the message must show the decimals that differ", err)
	}
}

func TestExpiryBoundaries(t *testing.T) {
	f := newFixture(t)
	for _, c := range []struct {
		name string
		at   time.Duration
		ok   bool
	}{
		// The boundary is the stored precision: less than a microsecond ahead would be stored
		// equal to the creation time.
		{"one nanosecond ahead", time.Nanosecond, false},
		{"just under a microsecond ahead", time.Microsecond - time.Nanosecond, false},
		{"one microsecond ahead", time.Microsecond, true},
		{"exactly the maximum", 24 * time.Hour, true},
	} {
		terms := f.terms()
		terms.ExpiresAt = f.clock.Now().Add(c.at)
		if _, err := NewIntent(newID(t, kernel.PrefixPaymentIntent), terms, f.clock.Now(), f.rules); (err == nil) != c.ok {
			t.Errorf("%s: err = %v; ok = %v", c.name, err, c.ok)
		}
	}
}

func TestExpiryInAnotherTimeZoneIsStoredInUTC(t *testing.T) {
	f := newFixture(t)
	terms := f.terms()
	terms.ExpiresAt = terms.ExpiresAt.In(time.FixedZone("UTC+3", 3*3600))
	i, err := NewIntent(newID(t, kernel.PrefixPaymentIntent), terms, f.clock.Now(), f.rules)
	if err != nil {
		t.Fatal(err)
	}
	if i.ExpiresAt().Location() != time.UTC || !i.ExpiresAt().Equal(terms.ExpiresAt) {
		t.Errorf("expiry = %v", i.ExpiresAt())
	}
}

func TestAllViolationsAreReportedTogether(t *testing.T) {
	f := newFixture(t)
	terms := f.terms()
	terms.Amount = f.money(f.usdc, "0")
	terms.Payee.Address = "nope"
	terms.ExpiresAt = time.Time{}
	terms.Protocol.Kind = "x"
	err := terms.Validate(f.clock.Now(), f.rules)
	got := violationFields(t, err)
	want := []string{"amount", "payee.address", "expires_at", "protocol"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("fields = %v; want %v (stable order)", got, want)
	}
	for _, e := range []error{ErrInvalidAmount, ErrInvalidAddress, ErrInvalidExpiry, ErrInvalidProtocolContext} {
		if !errors.Is(err, e) {
			t.Errorf("errors.Is(err, %v) = false", e)
		}
	}
	if !strings.Contains(err.Error(), "amount:") || !strings.Contains(err.Error(), "payee.address:") {
		t.Errorf("error text %q must name the fields", err)
	}
}

func TestInvalidTermsNeverPanic(t *testing.T) {
	f := newFixture(t)
	now := f.clock.Now()
	garbage := []Terms{
		{},
		{AgentID: f.agent},
		{Amount: f.money(f.usdc, "1")},
		{Destination: f.usdc},
		{Payer: AccountRef{Address: "\x00\xff"}, Payee: AccountRef{Network: "x", Address: strings.Repeat("A", 10000)}},
		{Protocol: ProtocolContext{Kind: "\x00", Reference: strings.Repeat("é", 400)}},
		{ExpiresAt: time.Unix(1<<40, 0)},
		{ExpiresAt: time.Unix(-1<<40, 0)},
	}
	for n, terms := range garbage {
		err := terms.Validate(now, f.rules)
		if err == nil {
			t.Errorf("garbage %d accepted", n)
			continue
		}
		var ve *ValidationError
		if !errors.As(err, &ve) || len(ve.Violations) == 0 {
			t.Errorf("garbage %d: err = %T %v; want a *ValidationError with violations", n, err, err)
		}
		if _, err := NewIntent(newID(t, kernel.PrefixPaymentIntent), terms, now, f.rules); err == nil {
			t.Errorf("garbage %d accepted by NewIntent", n)
		}
	}
}

func TestNewIntentRefusesBadIDs(t *testing.T) {
	f := newFixture(t)
	for name, id := range map[string]kernel.ID{"zero": {}, "agent id": newID(t, kernel.PrefixAgent)} {
		if _, err := NewIntent(id, f.terms(), f.clock.Now(), f.rules); err == nil {
			t.Errorf("%s: NewIntent accepted a non payment-intent id", name)
		}
	}
}

func TestRulesAreRequired(t *testing.T) {
	f := newFixture(t)
	for name, r := range map[string]Rules{
		"no catalog":    {MaxExpiry: time.Hour},
		"no max expiry": {Catalog: f.catalog},
		"negative max":  {Catalog: f.catalog, MaxExpiry: -time.Hour},
	} {
		err := f.terms().Validate(f.clock.Now(), r)
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
		var ve *ValidationError
		if errors.As(err, &ve) {
			t.Errorf("%s: a configuration error must not look like invalid input: %v", name, err)
		}
	}
}

func TestZeroIntent(t *testing.T) {
	var i Intent
	if !i.IsZero() {
		t.Error("the zero Intent must report IsZero")
	}
}

func TestStaticCatalogRejectsMisconfiguration(t *testing.T) {
	f := newFixture(t)
	good := map[kernel.Network]AddressCanonicalizer{kernel.StellarTestnet: fakeStellarAddress, evmTestnet: fakeEVMAddress}
	cases := map[string]func() (*StaticCatalog, error){
		"zero asset": func() (*StaticCatalog, error) { return NewStaticCatalog([]kernel.Asset{{}}, nil, good) },
		"asset on a network with no validator": func() (*StaticCatalog, error) {
			return NewStaticCatalog([]kernel.Asset{f.usdc}, nil, map[kernel.Network]AddressCanonicalizer{evmTestnet: fakeEVMAddress})
		},
		"nil validator": func() (*StaticCatalog, error) {
			return NewStaticCatalog(nil, nil, map[kernel.Network]AddressCanonicalizer{kernel.StellarTestnet: nil})
		},
		"route with a disabled asset": func() (*StaticCatalog, error) {
			return NewStaticCatalog([]kernel.Asset{f.usdc}, []RoutePair{{Source: f.usdc, Destination: f.evmUSDC}}, good)
		},
		"route inside one network": func() (*StaticCatalog, error) {
			return NewStaticCatalog([]kernel.Asset{f.usdc, f.eurc}, []RoutePair{{Source: f.usdc, Destination: f.eurc}}, good)
		},
	}
	for name, build := range cases {
		if c, err := build(); err == nil || c != nil {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}

	c := f.catalog
	if !c.SupportsAsset(f.usdc) || c.SupportsAsset(f.unlisted) || c.SupportsAsset(kernel.Asset{}) {
		t.Error("SupportsAsset wrong")
	}
	if !c.SupportsRoute(f.usdc, f.usdc) || !c.SupportsRoute(f.usdc, f.evmUSDC) {
		t.Error("expected routes are not supported")
	}
	if c.SupportsRoute(f.evmUSDC, f.usdc) || c.SupportsRoute(f.eurc, f.evmUSDC) || c.SupportsRoute(f.usdc, f.unlisted) || c.SupportsRoute(f.unlisted, f.unlisted) {
		t.Error("unlisted routes must not be supported (routes are one-way and explicit)")
	}
	if _, err := c.CanonicalAddress("nowhere:1", "x"); err == nil {
		t.Error("an unknown network must be an error")
	}
	if got, err := c.CanonicalAddress(evmTestnet, "0xABCDEF01"); err != nil || got != "0xabcdef01" {
		t.Errorf("CanonicalAddress = %q, %v; want the canonical spelling", got, err)
	}
}

func TestCatalogNeverSeesOversizedAccountFields(t *testing.T) {
	f := newFixture(t)
	spy := &spyCatalog{Catalog: f.catalog}
	rules := Rules{Catalog: spy, MaxExpiry: f.rules.MaxExpiry}

	for name, mutate := range map[string]func(*Terms){
		"address": func(t *Terms) { t.Payee.Address = strings.Repeat("G", 257) },
		"network": func(t *Terms) { t.Payer.Network = kernel.Network(strings.Repeat("a", 257)) },
	} {
		terms := f.terms()
		mutate(&terms)
		if err := terms.Validate(f.clock.Now(), rules); !errors.Is(err, ErrInvalidAddress) {
			t.Errorf("%s: err = %v; want ErrInvalidAddress", name, err)
		}
	}
	if spy.longestAdr > 256 || spy.longestNet > 256 {
		t.Errorf("the catalog saw a %d-byte address and a %d-byte network; the engine must cap both at 256", spy.longestAdr, spy.longestNet)
	}

	// At the bound itself the value is passed through.
	terms := f.terms()
	terms.Payee.Address = strings.Repeat("G", 256)
	if err := terms.Validate(f.clock.Now(), rules); err != nil {
		t.Errorf("a 256-byte address is within the bound: %v", err)
	}
	if spy.longestAdr != 256 {
		t.Errorf("the catalog saw at most %d bytes; want 256 passed through", spy.longestAdr)
	}
}
