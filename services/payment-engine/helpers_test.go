package paymentengine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

// Fake address formats: these are test doubles, not the real Stellar or EVM rules (those
// belong to the adapters). Stellar fake: "G" + 11 upper-case letters or digits.
// EVM fake: "0x" + 8 hex digits.
// The EVM fake is case-insensitive like real hex addresses and canonicalises to lower case.
func fakeStellarAddress(a string) (string, error) {
	if len(a) != 12 || a[0] != 'G' || strings.Trim(a[1:], "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return "", errors.New("not a stellar address")
	}
	return a, nil
}

func fakeEVMAddress(a string) (string, error) {
	lower := strings.ToLower(a)
	if len(lower) != 10 || !strings.HasPrefix(lower, "0x") || strings.Trim(lower[2:], "0123456789abcdef") != "" {
		return "", errors.New("not an evm address")
	}
	return lower, nil
}

const (
	alice = "GAAAAAAAAAAA"
	bob   = "GBBBBBBBBBBB"
	evmTo = "0xabcdef01"
)

var evmTestnet = kernel.Network("eip155:11155111")

type fixture struct {
	t        *testing.T
	usdc     kernel.Asset // Stellar testnet USDC, 7 decimals
	eurc     kernel.Asset // Stellar testnet EURC, 7 decimals
	evmUSDC  kernel.Asset // EVM testnet USDC, 6 decimals
	unlisted kernel.Asset // Stellar asset that is not enabled
	catalog  *StaticCatalog
	clock    *kernel.FakeClock
	agent    kernel.ID
	rules    Rules
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	asset := func(n kernel.Network, id string, d uint8) kernel.Asset {
		a, err := kernel.NewAsset(n, id, d)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	f := &fixture{
		t:        t,
		usdc:     asset(kernel.StellarTestnet, "USDC", 7),
		eurc:     asset(kernel.StellarTestnet, "EURC", 7),
		evmUSDC:  asset(evmTestnet, "USDC", 6),
		unlisted: asset(kernel.StellarTestnet, "SCAM", 7),
		clock:    kernel.NewFakeClock(time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)),
	}
	cat, err := NewStaticCatalog(
		[]kernel.Asset{f.usdc, f.eurc, f.evmUSDC},
		[]RoutePair{{Source: f.usdc, Destination: f.evmUSDC}},
		map[kernel.Network]AddressCanonicalizer{kernel.StellarTestnet: fakeStellarAddress, evmTestnet: fakeEVMAddress},
	)
	if err != nil {
		t.Fatal(err)
	}
	f.catalog = cat
	f.agent, err = (&kernel.SequentialIDs{}).NewID(kernel.PrefixAgent)
	if err != nil {
		t.Fatal(err)
	}
	f.rules = Rules{Catalog: cat, MaxExpiry: 24 * time.Hour}
	return f
}

func (f *fixture) money(a kernel.Asset, s string) kernel.Money {
	f.t.Helper()
	m, err := kernel.ParseMoney(a, s)
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

// terms returns valid single-chain terms: 10 USDC from alice to bob on Stellar testnet.
func (f *fixture) terms() Terms {
	return Terms{
		AgentID:     f.agent,
		Payer:       AccountRef{Network: kernel.StellarTestnet, Address: alice},
		Payee:       AccountRef{Network: kernel.StellarTestnet, Address: bob},
		Amount:      f.money(f.usdc, "10"),
		Destination: f.usdc,
		Protocol:    ProtocolContext{Kind: ProtocolDirect},
		ExpiresAt:   f.clock.Now().Add(time.Hour),
	}
}

// evmTerms returns valid single-chain terms on the EVM testnet: 5 EVM USDC between two accounts.
func (f *fixture) evmTerms() Terms {
	t := f.terms()
	t.Payer = AccountRef{Network: evmTestnet, Address: "0x11111111"}
	t.Payee = AccountRef{Network: evmTestnet, Address: evmTo}
	t.Amount = f.money(f.evmUSDC, "5")
	t.Destination = f.evmUSDC
	return t
}

// crossTerms returns valid cross-chain terms: Stellar USDC to EVM USDC.
func (f *fixture) crossTerms() Terms {
	t := f.terms()
	t.Payee = AccountRef{Network: evmTestnet, Address: evmTo}
	t.Destination = f.evmUSDC
	return t
}

// memStore is an in-memory IntentStore with error injection.
type memStore struct {
	mu      sync.Mutex
	intents map[kernel.ID]Intent
	fail    error
	calls   int
}

func newMemStore() *memStore { return &memStore{intents: map[kernel.ID]Intent{}} }

func (s *memStore) Create(_ context.Context, i Intent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.fail != nil {
		return s.fail
	}
	if _, ok := s.intents[i.ID()]; ok {
		return ErrIntentExists
	}
	s.intents[i.ID()] = i
	return nil
}

// failingIDs is an IDGenerator that always fails.
type failingIDs struct{ err error }

func (g failingIDs) NewID(kernel.Prefix) (kernel.ID, error) { return kernel.ID{}, g.err }

// spyCatalog accepts every address as is and records the longest one it was asked about,
// so a test can prove the engine bounds untrusted text before a catalog sees it.
type spyCatalog struct {
	Catalog
	mu         sync.Mutex
	longestNet int
	longestAdr int
}

func (c *spyCatalog) CanonicalAddress(n kernel.Network, a string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.longestNet = max(c.longestNet, len(n))
	c.longestAdr = max(c.longestAdr, len(a))
	return a, nil
}
