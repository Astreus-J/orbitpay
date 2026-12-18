package stellar

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/stellar/go-stellar-sdk/network"
)

// ErrNotTestnet: the configuration or the network behind the endpoint is not the Stellar testnet.
// OrbitPay accepts the testnet only (ADR-0010); mainnet is a separate, reviewed decision.
var ErrNotTestnet = errors.New("stellar: only the Stellar testnet is supported")

// Defaults and limits of Config.
const (
	// DefaultValidityLedgers is how many ledgers a prepared transaction stays valid for: about five
	// minutes at five seconds a ledger.
	DefaultValidityLedgers = 60
	// MaxValidityLedgers bounds ValidityLedgers: a transaction that stays valid for long is one that
	// can be submitted long after the payment it paid for was decided.
	MaxValidityLedgers = 720
	// DefaultInclusionFee is the fee, in stroops, offered for inclusion in a ledger on top of the
	// resource fee the simulation asks for.
	DefaultInclusionFee = 1000
	// DefaultMaxFee is the most a prepared transaction may cost, in stroops (one lumen). The
	// simulation is the RPC's word, and a wrong or hostile RPC must not be able to name any fee.
	DefaultMaxFee = 10_000_000
	// DefaultSubmitAttempts is how many times Submit sends a transaction before reading its hash.
	DefaultSubmitAttempts = 3
	// MaxSubmitAttempts bounds SubmitAttempts.
	MaxSubmitAttempts = 8
	// DefaultTimeout bounds one RPC call when the config brings no HTTP client of its own.
	DefaultTimeout = 30 * time.Second
)

// Config configures a Client. The zero value of every field but RPCURL and Passphrase means the
// default.
type Config struct {
	// RPCURL is the Soroban RPC endpoint: an https URL, or http for a loopback address (tests).
	// It carries no user info. Whatever it points at must report the testnet passphrase.
	RPCURL string
	// Passphrase must be the Stellar testnet's. It is a safeguard, not a choice: the client refuses
	// any other, and refuses an endpoint that reports any other.
	Passphrase string
	// HTTPClient is used for every call. Nil means a client with DefaultTimeout. Whatever it is, a
	// call whose context has no deadline is cut off after DefaultTimeout.
	HTTPClient *http.Client
	// ValidityLedgers is how many ledgers a prepared transaction stays valid for.
	ValidityLedgers uint32
	// InclusionFee is the fee offered for inclusion, in stroops.
	InclusionFee int64
	// MaxFee is the most a prepared transaction may cost in total, in stroops.
	MaxFee int64
	// SubmitAttempts is how many times Submit sends the same signed transaction before it reads the
	// hash and gives up with an ambiguous result. Zero means DefaultSubmitAttempts.
	SubmitAttempts int
	// OnSubmit, when set, is called with the network's answer to every attempt to send a
	// transaction, so the caller can keep it as evidence (E10-01). It is called on the goroutine
	// of Submit and must return quickly. Its argument holds no signature and no key.
	OnSubmit func(SubmitEvidence)

	// Unexported so tests can run without waiting: the pause between attempts and its jitter.
	sleep     func(context.Context, time.Duration) error
	jitter    func(time.Duration) time.Duration
	retryBase time.Duration
	retryCap  time.Duration
}

// withDefaults returns the config with every unset field filled in and every field checked.
func (c Config) withDefaults() (Config, error) {
	if c.Passphrase != network.TestNetworkPassphrase {
		return Config{}, fmt.Errorf("%w: the network passphrase is not the testnet's", ErrNotTestnet)
	}
	if err := checkEndpoint(c.RPCURL); err != nil {
		return Config{}, err
	}
	switch {
	case c.ValidityLedgers == 0:
		c.ValidityLedgers = DefaultValidityLedgers
	case c.ValidityLedgers > MaxValidityLedgers:
		return Config{}, fmt.Errorf("stellar: ValidityLedgers is above %d", MaxValidityLedgers)
	}
	switch {
	case c.InclusionFee == 0:
		c.InclusionFee = DefaultInclusionFee
	case c.InclusionFee < 100:
		return Config{}, errors.New("stellar: InclusionFee is below the network's minimum of 100 stroops")
	}
	switch {
	case c.MaxFee == 0:
		c.MaxFee = DefaultMaxFee
	case c.MaxFee < c.InclusionFee:
		return Config{}, errors.New("stellar: MaxFee is below InclusionFee")
	}
	switch {
	case c.SubmitAttempts == 0:
		c.SubmitAttempts = DefaultSubmitAttempts
	case c.SubmitAttempts < 0 || c.SubmitAttempts > MaxSubmitAttempts:
		return Config{}, fmt.Errorf("stellar: SubmitAttempts must be between 1 and %d", MaxSubmitAttempts)
	}
	if c.sleep == nil {
		c.sleep, c.jitter = realSleep, realJitter
	}
	if c.retryBase == 0 {
		c.retryBase, c.retryCap = 250*time.Millisecond, 2*time.Second
	}
	// The endpoint is the one that was checked, so the signed transaction goes there and nowhere
	// else: a redirect is an answer, not a place to follow. The caller's client is copied, not
	// changed.
	hc := &http.Client{Timeout: DefaultTimeout}
	if c.HTTPClient != nil {
		copied := *c.HTTPClient
		hc = &copied
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.HTTPClient = hc
	return c, nil
}

// mainnetWords are what an endpoint that is meant for the public network tends to be called. They
// are a tripwire on the text of the URL, checked before any request is made; what decides is the
// passphrase the endpoint reports, which New checks with one call.
var mainnetWords = []string{"mainnet", "pubnet", "public-network", "publicnetwork"}

func checkEndpoint(raw string) error {
	if raw == "" || len(raw) > 2048 {
		return errors.New("stellar: RPCURL is empty or too long")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("stellar: RPCURL is not a URL")
	}
	if u.User != nil {
		return errors.New("stellar: RPCURL must not carry user info")
	}
	lower := strings.ToLower(raw)
	for _, w := range mainnetWords {
		if strings.Contains(lower, w) {
			return fmt.Errorf("%w: the endpoint looks like a mainnet one", ErrNotTestnet)
		}
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !loopback(u.Hostname()) {
			return errors.New("stellar: RPCURL must be https (http is for loopback addresses only)")
		}
	default:
		return errors.New("stellar: RPCURL must be https")
	}
	return nil
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
