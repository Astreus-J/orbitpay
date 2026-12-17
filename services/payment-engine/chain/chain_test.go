package chain

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

func usdc(t *testing.T) kernel.Asset {
	t.Helper()
	a, err := kernel.NewAsset(kernel.StellarTestnet, "USDC", 7)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAmbiguousErrorIsErrAmbiguousAndKeepsTheHash(t *testing.T) {
	var err error = &AmbiguousError{Hash: "abc", Cause: ErrUnavailable}
	if !errors.Is(err, ErrAmbiguous) {
		t.Error("an AmbiguousError is ErrAmbiguous")
	}
	var amb *AmbiguousError
	if !errors.As(err, &amb) || amb.Hash != "abc" {
		t.Errorf("errors.As lost the hash: %+v", amb)
	}
	// Whatever the cause, it must not lend the error another meaning: those say what happened.
	for _, cause := range []error{ErrUnavailable, ErrRejected, context.DeadlineExceeded, context.Canceled} {
		var e error = &AmbiguousError{Hash: "abc", Cause: cause}
		if errors.Is(e, cause) || errors.Is(e, ErrUnavailable) || errors.Is(e, ErrRejected) {
			t.Errorf("an ambiguous submission with cause %v also matches it", cause)
		}
	}
	if !strings.Contains(err.Error(), "abc") {
		t.Errorf("the message does not say which transaction: %q", err)
	}
}

func TestPrepareRequestValidate(t *testing.T) {
	a := usdc(t)
	m := func(n int64) kernel.Money { v, _ := kernel.NewMoney(a, n); return v }
	src := Account{Network: kernel.StellarTestnet, Address: "GA"}
	dst := Account{Network: kernel.StellarTestnet, Address: "GB"}
	ok := PrepareRequest{Source: src, Payee: dst, Amount: m(1), Reference: "pi_abc"}
	if err := ok.Validate(); err != nil {
		t.Fatalf("a valid request: %v", err)
	}
	bad := func(f func(*PrepareRequest)) PrepareRequest { r := ok; f(&r); return r }
	for name, r := range map[string]PrepareRequest{
		"zero source":     bad(func(r *PrepareRequest) { r.Source = Account{} }),
		"empty address":   bad(func(r *PrepareRequest) { r.Source.Address = "" }),
		"invalid network": bad(func(r *PrepareRequest) { r.Payee.Network = "nope" }),
		"zero payee":      bad(func(r *PrepareRequest) { r.Payee = Account{} }),
		"same account":    bad(func(r *PrepareRequest) { r.Payee = r.Source }),
		"zero amount":     bad(func(r *PrepareRequest) { r.Amount = m(0) }),
		"no amount":       bad(func(r *PrepareRequest) { r.Amount = kernel.Money{} }),
		"payee elsewhere": bad(func(r *PrepareRequest) { r.Payee.Network = "eip155:1" }),
		"long reference":  bad(func(r *PrepareRequest) { r.Reference = strings.Repeat("x", MaxReferenceLen+1) }),
		"space":           bad(func(r *PrepareRequest) { r.Reference = "a b" }),
		"control":         bad(func(r *PrepareRequest) { r.Reference = "a\nb" }),
		"non-ASCII":       bad(func(r *PrepareRequest) { r.Reference = "ação" }),
	} {
		if err := r.Validate(); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%s: err = %v; want ErrInvalidRequest", name, err)
		}
	}
	edge := ok
	edge.Reference = strings.Repeat("x", MaxReferenceLen)
	if err := edge.Validate(); err != nil {
		t.Errorf("a reference of exactly %d characters: %v", MaxReferenceLen, err)
	}
	edge.Reference = ""
	if err := edge.Validate(); err != nil {
		t.Errorf("no reference is allowed: %v", err)
	}
}

func TestParseTxHash(t *testing.T) {
	for _, s := range []string{"a", strings.Repeat("f", 64), strings.Repeat("x", 128), "0xAbC_-1"} {
		if _, err := ParseTxHash(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"", strings.Repeat("x", 129), "a b", "a\x00b", "é", "tab\t"} {
		if _, err := ParseTxHash(s); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%q: err = %v; want ErrInvalidRequest", s, err)
		}
	}
}

func TestAccountString(t *testing.T) {
	a := Account{Network: kernel.StellarTestnet, Address: "GA"}
	if a.String() != "stellar:testnet:GA" || a.IsZero() || !(Account{}).IsZero() {
		t.Errorf("account = %q zero=%v", a, a.IsZero())
	}
}
