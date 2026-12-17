// Package mockchain is an in-memory chain.Client for tests: a ledger that holds balances, takes
// signed payments, closes ledgers when the test says so, and can be made to misbehave the ways a
// real network and its RPC providers do (see Fault).
//
// It is a test double, not a simulation of any network: it has accounts, one asset per balance,
// one payment per transaction and a ledger counter, and nothing else. It holds no key and checks
// no cryptography: Sign produces a value the mock knows how to check, so the flow "ask for
// signatures, then submit" is exercised without a key existing anywhere.
package mockchain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

// Chain is the mock network. It is safe for concurrent use.
type Chain struct {
	mu            sync.Mutex
	network       kernel.Network
	assets        []kernel.Asset
	confirmations uint32
	validity      uint64
	sleep         func(context.Context, time.Duration) error

	ledger   uint64
	nonce    uint64
	balances map[string]int64
	accounts map[chain.Account]bool
	txs      map[chain.TxHash]*record
	pending  []*record

	faults  map[Op][]*Fault
	calls   map[Op]int
	handled map[Op]int
}

// Option configures New.
type Option func(*Chain)

// WithConfirmations sets how many ledgers must close after the one that includes a transaction
// before it is final (default 0: the including ledger is final, as on Stellar).
func WithConfirmations(n uint32) Option { return func(c *Chain) { c.confirmations = n } }

// WithValidity sets how many ledgers a prepared transaction stays valid (default 10, at least 1:
// with none, nothing prepared could ever be submitted).
func WithValidity(ledgers uint64) Option { return func(c *Chain) { c.validity = ledgers } }

// WithSleeper replaces the wait that Delay faults perform, so a test need not spend real time.
// The function must return ctx.Err() if the context ends first.
func WithSleeper(f func(ctx context.Context, d time.Duration) error) Option {
	return func(c *Chain) { c.sleep = f }
}

// New returns an empty chain on the network that carries the assets.
func New(network kernel.Network, assets []kernel.Asset, opts ...Option) (*Chain, error) {
	if !network.Valid() {
		return nil, errors.New("mockchain: invalid network")
	}
	if len(assets) == 0 {
		return nil, errors.New("mockchain: at least one asset")
	}
	for _, a := range assets {
		if a.IsZero() || a.Network() != network {
			return nil, fmt.Errorf("mockchain: asset %v is not on %s", a, network)
		}
	}
	c := &Chain{
		network:  network,
		assets:   append([]kernel.Asset(nil), assets...),
		validity: 10,
		sleep:    realSleep,
		ledger:   1,
		balances: map[string]int64{},
		accounts: map[chain.Account]bool{},
		txs:      map[chain.TxHash]*record{},
		faults:   map[Op][]*Fault{},
		calls:    map[Op]int{},
		handled:  map[Op]int{},
	}
	for _, o := range opts {
		o(c)
	}
	if c.validity < 1 {
		return nil, errors.New("mockchain: a transaction must stay valid for at least one ledger")
	}
	return c, nil
}

func realSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// --- control, for tests ---

// Fund gives the account the amount (creating it): the faucet.
func (c *Chain) Fund(account chain.Account, amount kernel.Money) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if account.Network != c.network || account.Address == "" || !c.supports(amount.Asset()) || amount.Amount() < 0 {
		return errors.New("mockchain: cannot fund that account with that amount")
	}
	c.accounts[account] = true
	c.balances[balanceKey(account, amount.Asset())] += amount.Amount()
	return nil
}

// Close closes a ledger: every pending transaction is applied, in the order submitted, and its
// result recorded. It returns the new ledger number.
func (c *Chain) Close() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ledger++
	for _, r := range c.pending {
		c.apply(r)
	}
	c.pending = nil
	return c.ledger
}

// Advance closes n ledgers.
func (c *Chain) Advance(n int) {
	for range n {
		c.Close()
	}
}

// Ledger is the newest closed ledger.
func (c *Chain) Ledger() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ledger
}

// Pending is how many transactions wait for the next ledger.
func (c *Chain) Pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending)
}

// Calls is how many times the operation was called, whatever happened to the call: a call whose
// context had already ended counts too.
func (c *Chain) Calls(op Op) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[op]
}

// Handled is how many times a request of the operation reached the chain: a dropped call does
// not count and a duplicated call counts twice.
func (c *Chain) Handled(op Op) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.handled[op]
}

// Sign is the mock's signature: a value Submit checks, not cryptography. Nothing signs for real.
func Sign(p chain.Prepared, signer chain.Account) chain.Signature {
	return chain.Signature{Account: signer, Data: signatureData(signer, p.Hash)}
}

// SignAll signs for every requirement of the prepared transaction.
func SignAll(p chain.Prepared) chain.Signed {
	s := chain.Signed{Payload: p.Payload}
	for _, r := range p.Requirements {
		s.Signatures = append(s.Signatures, Sign(p, r.Account))
	}
	return s
}

func signatureData(signer chain.Account, hash chain.TxHash) []byte {
	sum := sha256.Sum256([]byte("mockchain-test-signature|" + signer.String() + "|" + string(hash)))
	return sum[:]
}

// --- the chain's own state ---

type payload struct {
	Version    int    `json:"v"`
	Network    string `json:"network"`
	Source     string `json:"source"`
	Payee      string `json:"payee"`
	Asset      string `json:"asset"`
	Amount     int64  `json:"amount"`
	Reference  string `json:"reference"`
	ValidUntil uint64 `json:"valid_until"`
	Nonce      uint64 `json:"nonce"`
}

type record struct {
	hash   chain.TxHash
	pay    payload
	status chain.TxStatus
	ledger uint64
	reason string
}

func hashOf(b []byte) chain.TxHash {
	sum := sha256.Sum256(b)
	return chain.TxHash(hex.EncodeToString(sum[:]))
}

func balanceKey(a chain.Account, asset kernel.Asset) string { return a.String() + "|" + asset.ID() }

func (c *Chain) supports(a kernel.Asset) bool {
	for _, x := range c.assets {
		if x == a {
			return true
		}
	}
	return false
}

func (c *Chain) assetByID(id string) (kernel.Asset, bool) {
	for _, x := range c.assets {
		if x.ID() == id {
			return x, true
		}
	}
	return kernel.Asset{}, false
}

// apply records the transaction in the ledger just closed. The caller holds c.mu.
func (c *Chain) apply(r *record) {
	r.ledger = c.ledger
	src := chain.Account{Network: c.network, Address: r.pay.Source}
	dst := chain.Account{Network: c.network, Address: r.pay.Payee}
	asset, _ := c.assetByID(r.pay.Asset)
	from, to := balanceKey(src, asset), balanceKey(dst, asset)
	if c.balances[from] < r.pay.Amount {
		r.status, r.reason = chain.StatusFailed, "insufficient_balance"
		return
	}
	c.balances[from] -= r.pay.Amount
	c.balances[to] += r.pay.Amount
	c.accounts[dst] = true
	r.status = chain.StatusSucceeded
}

func (c *Chain) result(r *record) chain.TxResult {
	asset, _ := c.assetByID(r.pay.Asset)
	amount, _ := kernel.NewMoney(asset, r.pay.Amount)
	raw, _ := json.Marshal(map[string]any{"hash": r.hash, "status": r.status, "ledger": r.ledger, "reason": r.reason, "payload": r.pay})
	return chain.TxResult{
		Hash:      r.hash,
		Status:    r.status,
		Ledger:    r.ledger,
		Source:    chain.Account{Network: c.network, Address: r.pay.Source},
		Payee:     chain.Account{Network: c.network, Address: r.pay.Payee},
		Amount:    amount,
		Reference: r.pay.Reference,
		Reason:    r.reason,
		Raw:       raw,
	}
}

// --- chain.Client ---

var _ chain.Client = (*Chain)(nil)

// Describe implements chain.Client.
func (c *Chain) Describe(ctx context.Context) (chain.Description, error) {
	return run(c, ctx, OpDescribe, nil, func() (chain.Description, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return chain.Description{
			Network:  c.network,
			Assets:   append([]kernel.Asset(nil), c.assets...),
			Finality: chain.Finality{Confirmations: c.confirmations},
		}, nil
	}, func(*Fault, chain.Description) (chain.Description, bool) { return chain.Description{}, false })
}

// Prepare implements chain.Client.
func (c *Chain) Prepare(ctx context.Context, req chain.PrepareRequest) (chain.Prepared, error) {
	return run(c, ctx, OpPrepare, nil, func() (chain.Prepared, error) {
		if err := req.Validate(); err != nil {
			return chain.Prepared{}, err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if req.Source.Network != c.network {
			return chain.Prepared{}, fmt.Errorf("%w: another network", chain.ErrInvalidRequest)
		}
		if !c.supports(req.Amount.Asset()) {
			return chain.Prepared{}, chain.ErrUnsupportedAsset
		}
		if !c.accounts[req.Source] {
			return chain.Prepared{}, fmt.Errorf("%w: source account not found", chain.ErrSimulationFailed)
		}
		if c.balances[balanceKey(req.Source, req.Amount.Asset())] < req.Amount.Amount() {
			return chain.Prepared{}, fmt.Errorf("%w: insufficient balance", chain.ErrSimulationFailed)
		}
		c.nonce++
		pay := payload{
			Version: 1, Network: c.network.String(), Source: req.Source.Address, Payee: req.Payee.Address,
			Asset: req.Amount.Asset().ID(), Amount: req.Amount.Amount(), Reference: req.Reference,
			ValidUntil: c.ledger + c.validity, Nonce: c.nonce,
		}
		b, err := json.Marshal(pay)
		if err != nil {
			return chain.Prepared{}, err
		}
		return chain.Prepared{
			Hash:         hashOf(b),
			Payload:      b,
			Requirements: []chain.SigningRequirement{{Account: req.Source, Kind: chain.SignTransaction}},
			ValidUntil:   pay.ValidUntil,
		}, nil
	}, func(f *Fault, v chain.Prepared) (chain.Prepared, bool) {
		if f.LiePrepared == nil {
			return v, false
		}
		return f.LiePrepared(v), true
	})
}

// Submit implements chain.Client.
func (c *Chain) Submit(ctx context.Context, tx chain.Signed) (chain.TxHash, error) {
	hash := hashOf(tx.Payload)
	lost := func() error { return &chain.AmbiguousError{Hash: hash, Cause: chain.ErrUnavailable} }
	return run(c, ctx, OpSubmit, lost, func() (chain.TxHash, error) {
		var pay payload
		if err := json.Unmarshal(tx.Payload, &pay); err != nil || pay.Version != 1 {
			return "", fmt.Errorf("%w: malformed transaction", chain.ErrRejected)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if pay.Network != c.network.String() {
			return "", fmt.Errorf("%w: another network", chain.ErrRejected)
		}
		if _, ok := c.assetByID(pay.Asset); !ok || pay.Amount <= 0 {
			return "", fmt.Errorf("%w: malformed transaction", chain.ErrRejected)
		}
		if _, known := c.txs[hash]; known {
			return hash, nil // the same transaction again: still one transaction
		}
		if c.ledger+1 > pay.ValidUntil {
			return "", fmt.Errorf("%w: expired", chain.ErrRejected)
		}
		source := chain.Account{Network: c.network, Address: pay.Source}
		signed := false
		for _, s := range tx.Signatures {
			if s.Account == source && string(s.Data) == string(signatureData(source, hash)) {
				signed = true
			}
		}
		if !signed {
			return "", fmt.Errorf("%w: missing or invalid signature", chain.ErrRejected)
		}
		r := &record{hash: hash, pay: pay, status: chain.StatusPending}
		c.txs[hash] = r
		c.pending = append(c.pending, r)
		return hash, nil
	}, func(*Fault, chain.TxHash) (chain.TxHash, bool) { return "", false })
}

// Get implements chain.Client.
func (c *Chain) Get(ctx context.Context, hash chain.TxHash) (chain.TxResult, error) {
	return run(c, ctx, OpGet, nil, func() (chain.TxResult, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		r, ok := c.txs[hash]
		if !ok {
			return chain.TxResult{Hash: hash, Status: chain.StatusNotFound}, nil
		}
		return c.result(r), nil
	}, func(f *Fault, v chain.TxResult) (chain.TxResult, bool) {
		if f.LieTx == nil {
			return v, false
		}
		return f.LieTx(v), true
	})
}

// Finality implements chain.Client.
func (c *Chain) Finality(ctx context.Context, hash chain.TxHash) (chain.FinalityResult, error) {
	return run(c, ctx, OpFinality, nil, func() (chain.FinalityResult, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		r, ok := c.txs[hash]
		if !ok || r.status == chain.StatusPending {
			return chain.FinalityResult{Latest: c.ledger}, nil
		}
		return chain.FinalityResult{
			Final:  c.ledger >= r.ledger+uint64(c.confirmations),
			Ledger: r.ledger,
			Latest: c.ledger,
		}, nil
	}, func(f *Fault, v chain.FinalityResult) (chain.FinalityResult, bool) {
		if f.LieFinality == nil {
			return v, false
		}
		return f.LieFinality(v), true
	})
}

// Balance implements chain.Client.
func (c *Chain) Balance(ctx context.Context, account chain.Account, asset kernel.Asset) (kernel.Money, error) {
	return run(c, ctx, OpBalance, nil, func() (kernel.Money, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.supports(asset) {
			return kernel.Money{}, chain.ErrUnsupportedAsset
		}
		if !c.accounts[account] {
			return kernel.Money{}, chain.ErrAccountNotFound
		}
		return kernel.NewMoney(asset, c.balances[balanceKey(account, asset)])
	}, func(f *Fault, v kernel.Money) (kernel.Money, bool) {
		if f.LieBalance == nil {
			return v, false
		}
		return f.LieBalance(v), true
	})
}
