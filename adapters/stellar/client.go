package stellar

import (
	"context"
	"fmt"
	"math"

	"github.com/stellar/go-stellar-sdk/clients/rpcclient"
	"github.com/stellar/go-stellar-sdk/network"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

// callTimeout bounds one RPC call whose context has no deadline. A variable only so a test can
// shorten it.
var callTimeout = DefaultTimeout

// Client prepares payments on the Stellar testnet through a Soroban RPC endpoint. It is safe for
// concurrent use and holds no key.
type Client struct {
	rpc    *rpcclient.Client
	cfg    Config
	assets []asset
}

// New checks the configuration, connects, and verifies with one call that the endpoint is the
// Stellar testnet. A configuration or an endpoint for any other network is ErrNotTestnet; an
// endpoint that cannot be reached is chain.ErrUnavailable.
func New(ctx context.Context, cfg Config) (*Client, error) {
	cfg, err := cfg.withDefaults()
	if err != nil {
		return nil, err
	}
	assets, err := testnetAssets()
	if err != nil {
		return nil, err
	}
	c := &Client{rpc: rpcclient.NewClient(cfg.RPCURL, cfg.HTTPClient), cfg: cfg, assets: assets}
	got, err := call(ctx, c.rpc.GetNetwork)
	if err != nil {
		_ = c.rpc.Close()
		return nil, unavailable(ctx, "getNetwork")
	}
	if got.Passphrase != network.TestNetworkPassphrase {
		_ = c.rpc.Close()
		return nil, fmt.Errorf("%w: the endpoint reports another network", ErrNotTestnet)
	}
	return c, nil
}

// Close releases the connection.
func (c *Client) Close() error { return c.rpc.Close() }

// Describe implements chain.Client: the testnet, the assets this adapter carries, and Stellar's
// finality (the ledger that includes a transaction is final).
func (c *Client) Describe(ctx context.Context) (chain.Description, error) {
	if err := ctx.Err(); err != nil {
		return chain.Description{}, err
	}
	d := chain.Description{Network: kernel.StellarTestnet, Finality: chain.Finality{Confirmations: 0}}
	for _, a := range c.assets {
		d.Assets = append(d.Assets, a.kernel)
	}
	return d, nil
}

// Prepare implements chain.Client. It builds the unsigned transaction that pays req and simulates
// it on the network.
//
// Everything that can be checked without the network is checked first, and a request that fails
// those checks makes no call: the addresses, the network, the asset, the amount and the reference
// (which must be empty).
// The payment is a transfer through the asset's contract (the same form for lumens and for issued
// assets, so every payment can be simulated and every one reads back the same way); the source is
// the transaction's source and the only account that must sign. A reference is refused: a contract
// call cannot carry a memo.
//
// The result:
//
//   - Payload is the unsigned transaction envelope, in binary XDR, exactly as it must be submitted
//     once signed. It holds no secret: addresses, amounts and the simulation's resource data.
//   - Hash is the transaction's hash (hex). It does not depend on signatures, so it is known now.
//   - The single requirement is a signature by the source over that hash: an ed25519 signature of
//     the 32 bytes Hash spells in hex. The caller hands them to a signer outside OrbitPay.
//   - ValidUntil is the last ledger that will accept the transaction.
func (c *Client) Prepare(ctx context.Context, req chain.PrepareRequest) (chain.Prepared, error) {
	if err := ctx.Err(); err != nil {
		return chain.Prepared{}, err
	}
	in, err := c.check(req)
	if err != nil {
		return chain.Prepared{}, err
	}

	latest, err := call(ctx, c.rpc.GetLatestLedger)
	if err != nil {
		return chain.Prepared{}, unavailable(ctx, "getLatestLedger")
	}
	seq, err := c.sequence(ctx, in.source)
	if err != nil {
		return chain.Prepared{}, err
	}
	// The ledger is the RPC's word. A sequence of 0 is no ledger, and one so high that the bound
	// would not fit in 32 bits would wrap to 0, which the SDK reads as "no bound at all": a
	// transaction that never expires. Both are refused.
	last := uint64(latest.Sequence) + uint64(c.cfg.ValidityLedgers) // the last ledger that may include it
	if latest.Sequence == 0 || last+1 > math.MaxUint32 {
		return chain.Prepared{}, fmt.Errorf("%w: getLatestLedger gave a ledger that cannot be used", chain.ErrUnavailable)
	}
	maxLedger := uint32(last) + 1 // exclusive upper bound of the ledger bounds

	op := transferOp(in)
	build := func(fee int64) (*txnbuild.Transaction, error) {
		return txnbuild.NewTransaction(txnbuild.TransactionParams{
			SourceAccount:        &txnbuild.SimpleAccount{AccountID: in.source, Sequence: seq},
			IncrementSequenceNum: true,
			Operations:           []txnbuild.Operation{op},
			BaseFee:              fee,
			Preconditions: txnbuild.Preconditions{
				TimeBounds:   txnbuild.NewInfiniteTimeout(),
				LedgerBounds: &txnbuild.LedgerBounds{MaxLedger: maxLedger},
			},
		})
	}
	probe, err := build(txnbuild.MinBaseFee)
	if err != nil {
		return chain.Prepared{}, fmt.Errorf("stellar: building the transaction: %w", err)
	}
	probeXDR, err := probe.Base64()
	if err != nil {
		return chain.Prepared{}, fmt.Errorf("stellar: encoding the transaction: %w", err)
	}
	sim, err := call(ctx, func(ctx context.Context) (protocol.SimulateTransactionResponse, error) {
		return c.rpc.SimulateTransaction(ctx, protocol.SimulateTransactionRequest{Transaction: probeXDR})
	})
	if err != nil {
		return chain.Prepared{}, unavailable(ctx, "simulateTransaction")
	}
	data, auth, err := c.accept(sim, in)
	if err != nil {
		return chain.Prepared{}, err
	}

	op.Auth = auth
	op.Ext = xdr.TransactionExt{V: 1, SorobanData: &data}
	tx, err := build(c.cfg.InclusionFee) // the SDK adds the resource fee in data to it
	if err != nil {
		return chain.Prepared{}, fmt.Errorf("stellar: building the transaction: %w", err)
	}
	hash, err := tx.HashHex(c.cfg.Passphrase)
	if err != nil {
		return chain.Prepared{}, fmt.Errorf("stellar: hashing the transaction: %w", err)
	}
	h, err := chain.ParseTxHash(hash)
	if err != nil {
		return chain.Prepared{}, err
	}
	payload, err := tx.MarshalBinary()
	if err != nil {
		return chain.Prepared{}, fmt.Errorf("stellar: encoding the transaction: %w", err)
	}
	return chain.Prepared{
		Hash:         h,
		Payload:      payload,
		Requirements: []chain.SigningRequirement{{Account: req.Source, Kind: chain.SignTransaction}},
		ValidUntil:   last,
	}, nil
}

// input is a request after every check that needs no network.
type input struct {
	source, payee string
	amount        int64
	contract      xdr.ContractId
}

// check validates req without any network call and reduces it to what building needs.
func (c *Client) check(req chain.PrepareRequest) (input, error) {
	if err := req.Validate(); err != nil {
		return input{}, err
	}
	if req.Source.Network != kernel.StellarTestnet {
		return input{}, fmt.Errorf("%w: this adapter serves %s only", chain.ErrInvalidRequest, kernel.StellarTestnet)
	}
	var in input
	for _, f := range []struct {
		name string
		from chain.Account
		to   *string
	}{{"source", req.Source, &in.source}, {"payee", req.Payee, &in.payee}} {
		addr, err := CanonicalAddress(f.from.Address)
		if err != nil {
			return input{}, fmt.Errorf("%w: %s: %w", chain.ErrInvalidRequest, f.name, err)
		}
		*f.to = addr
	}
	found := false
	for _, a := range c.assets {
		if a.kernel == req.Amount.Asset() {
			in.contract, found = a.contractID, true
			break
		}
	}
	if !found {
		return input{}, fmt.Errorf("%w: %s", chain.ErrUnsupportedAsset, req.Amount.Asset())
	}
	in.amount = req.Amount.Amount()
	if in.amount <= 0 { // Validate already says so; the transfer below must never see otherwise
		return input{}, fmt.Errorf("%w: amount must be positive", chain.ErrInvalidRequest)
	}
	// A contract call cannot carry a memo ("Soroban transactions do not support memos", seen on the
	// testnet), so a reference cannot be put on the chain, and the adapter refuses it instead of
	// dropping it: a caller that asked for one would otherwise believe the transaction carries it.
	// The payment is tied to its intent by the transaction hash.
	if req.Reference != "" {
		return input{}, fmt.Errorf("%w: a Stellar contract payment cannot carry a reference", chain.ErrInvalidRequest)
	}
	return in, nil
}

// sequence reads the source account's sequence number. A missing account is
// chain.ErrAccountNotFound.
func (c *Client) sequence(ctx context.Context, address string) (int64, error) {
	id, err := xdr.AddressToAccountId(address)
	if err != nil {
		return 0, fmt.Errorf("%w: source", chain.ErrInvalidRequest)
	}
	lk, err := id.LedgerKey()
	if err != nil {
		return 0, fmt.Errorf("%w: source", chain.ErrInvalidRequest)
	}
	key, err := xdr.MarshalBase64(lk)
	if err != nil {
		return 0, fmt.Errorf("stellar: encoding the account key: %w", err)
	}
	resp, err := call(ctx, func(ctx context.Context) (protocol.GetLedgerEntriesResponse, error) {
		return c.rpc.GetLedgerEntries(ctx, protocol.GetLedgerEntriesRequest{Keys: []string{key}})
	})
	if err != nil {
		return 0, unavailable(ctx, "getLedgerEntries")
	}
	if len(resp.Entries) == 0 {
		return 0, fmt.Errorf("%w: the source", chain.ErrAccountNotFound)
	}
	var entry xdr.LedgerEntryData
	if err := xdr.SafeUnmarshalBase64(resp.Entries[0].DataXDR, &entry); err != nil || entry.Type != xdr.LedgerEntryTypeAccount || entry.Account == nil {
		return 0, fmt.Errorf("%w: the account entry could not be read", chain.ErrUnavailable)
	}
	// The entry is the RPC's word too: it must be the account that was asked for.
	if entry.Account.AccountId.Address() != address {
		return 0, fmt.Errorf("%w: the account entry is for another account", chain.ErrUnavailable)
	}
	return int64(entry.Account.SeqNum), nil
}

// accept turns a simulation into what the final transaction needs, or refuses it. The simulation
// is an RPC's word and is checked as such: it must not fail, must not ask for a restore, must name a
// fee within the limit, and the authorization it proposes must be the source's own for exactly the
// call that was built, with nothing else under it.
func (c *Client) accept(sim protocol.SimulateTransactionResponse, in input) (xdr.SorobanTransactionData, []xdr.SorobanAuthorizationEntry, error) {
	var zero xdr.SorobanTransactionData
	if sim.Error != "" {
		return zero, nil, fmt.Errorf("%w: the network would not execute the payment", chain.ErrSimulationFailed)
	}
	if sim.RestorePreamble != nil {
		return zero, nil, fmt.Errorf("%w: ledger state must be restored first, which is not supported", chain.ErrSimulationFailed)
	}
	if len(sim.Results) != 1 || sim.MinResourceFee <= 0 {
		return zero, nil, fmt.Errorf("%w: the simulation gave no usable result", chain.ErrUnavailable)
	}
	var data xdr.SorobanTransactionData
	if err := xdr.SafeUnmarshalBase64(sim.TransactionDataXDR, &data); err != nil {
		return zero, nil, fmt.Errorf("%w: the simulation's resource data could not be read", chain.ErrUnavailable)
	}
	// What the transaction can cost is the inclusion fee plus the resource fee in the data (the SDK
	// adds the second to the first). Both the simulation's figure and the data's are held to the limit.
	if data.ResourceFee < 0 || sim.MinResourceFee > c.cfg.MaxFee-c.cfg.InclusionFee || int64(data.ResourceFee) > c.cfg.MaxFee-c.cfg.InclusionFee {
		return zero, nil, fmt.Errorf("%w: the fee the simulation asks for is above the limit", chain.ErrSimulationFailed)
	}
	// The fee the transaction will carry is the one in the data, and the network will not include
	// a transaction that offers less than the minimum the simulation named.
	if int64(data.ResourceFee) < sim.MinResourceFee {
		return zero, nil, fmt.Errorf("%w: the resource data offers less than the simulated minimum fee", chain.ErrSimulationFailed)
	}
	var auth []xdr.SorobanAuthorizationEntry
	if sim.Results[0].AuthXDR != nil {
		for _, a := range *sim.Results[0].AuthXDR {
			var e xdr.SorobanAuthorizationEntry
			if err := xdr.SafeUnmarshalBase64(a, &e); err != nil {
				return zero, nil, fmt.Errorf("%w: the simulation's authorization could not be read", chain.ErrUnavailable)
			}
			if !ownsTheCall(e, in) {
				return zero, nil, fmt.Errorf("%w: the simulation asks for an authorization this payment does not need", chain.ErrSimulationFailed)
			}
			auth = append(auth, e)
		}
	}
	return data, auth, nil
}

// ownsTheCall reports whether an authorization entry is the source account's own, for exactly the
// transfer that was built and nothing under it.
func ownsTheCall(e xdr.SorobanAuthorizationEntry, in input) bool {
	if e.Credentials.Type != xdr.SorobanCredentialsTypeSorobanCredentialsSourceAccount {
		return false
	}
	root := e.RootInvocation
	if len(root.SubInvocations) != 0 || root.Function.Type != xdr.SorobanAuthorizedFunctionTypeSorobanAuthorizedFunctionTypeContractFn || root.Function.ContractFn == nil {
		return false
	}
	want := transferArgs(in)
	got := root.Function.ContractFn
	if got.ContractAddress.Type != xdr.ScAddressTypeScAddressTypeContract || got.ContractAddress.ContractId == nil ||
		*got.ContractAddress.ContractId != in.contract || string(got.FunctionName) != "transfer" || len(got.Args) != len(want) {
		return false
	}
	for i := range want {
		if !got.Args[i].Equals(want[i]) {
			return false
		}
	}
	return true
}

// transferOp is the one operation of a payment: SEP-41 transfer(from, to, amount) on the asset's
// contract, from the source to the payee.
func transferOp(in input) *txnbuild.InvokeHostFunction {
	cid := in.contract
	return &txnbuild.InvokeHostFunction{
		HostFunction: xdr.HostFunction{
			Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
			InvokeContract: &xdr.InvokeContractArgs{
				ContractAddress: xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &cid},
				FunctionName:    "transfer",
				Args:            transferArgs(in),
			},
		},
	}
}

func transferArgs(in input) []xdr.ScVal {
	return []xdr.ScVal{accountVal(in.source), accountVal(in.payee), i128(in.amount)}
}

func accountVal(address string) xdr.ScVal {
	id := xdr.MustAddress(address)
	a := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &id}
	return xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &a}
}

// i128 is a non-negative amount as a Soroban i128.
func i128(v int64) xdr.ScVal {
	p := xdr.Int128Parts{Hi: 0, Lo: xdr.Uint64(v)} //nolint:gosec // v is positive: check refuses anything else
	return xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &p}
}

// unavailable is what every failed RPC call becomes. A context that ended is reported as itself, so
// errors.Is(err, ctx.Err()) holds; anything else is chain.ErrUnavailable. The reason is fixed text:
// whatever the endpoint or the transport said is not repeated.
func unavailable(ctx context.Context, call string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("stellar: %s: %w", call, err)
	}
	return fmt.Errorf("%w: %s did not answer", chain.ErrUnavailable, call)
}

// call runs one RPC call and gives up on it when ctx ends. The SDK's client does not always return
// when its context ends while the endpoint is slow, and a payment engine that cannot stop waiting
// is worse than one that abandons the answer; the abandoned call finishes in the background, bounded
// by its context, and its result is dropped. A context with no deadline gets callTimeout, so a
// caller that brings neither a deadline nor an HTTP client with a timeout cannot wait forever.
func call[T any](ctx context.Context, f func(context.Context) (T, error)) (T, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, callTimeout)
		defer cancel()
	}
	type result struct {
		v   T
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := f(ctx)
		ch <- result{v, err}
	}()
	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}
