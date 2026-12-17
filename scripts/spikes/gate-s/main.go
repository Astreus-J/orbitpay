// Command gate-s is the evidence run for Gate S (issue #19): can OrbitPay prepare, simulate, submit
// and read back a Stellar testnet payment with the Go SDK's Soroban RPC client?
//
// It is a throwaway spike, not product code, and it is its own Go module so the SDK's dependencies
// stay out of the product build. It refuses to talk to anything but the public Stellar testnet
// (the passphrase is checked against what the RPC reports, the endpoint and the faucet host are
// fixed), generates two throwaway keys in memory, never prints or stores a key, and sends only
// testnet lumens that the faucet gave it.
//
// Usage: go run . (needs network access; it prints one JSON line per step).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/stellar/go-stellar-sdk/amount"
	"github.com/stellar/go-stellar-sdk/clients/rpcclient"
	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"
)

const (
	rpcURL      = "https://soroban-testnet.stellar.org"
	friendbot   = "https://friendbot.stellar.org"
	horizon     = "https://horizon-testnet.stellar.org" // only to cross-check what the RPC says
	passphrase  = network.TestNetworkPassphrase         // the one network this program may touch
	testnetUSDC = "CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA"
	// testnetUSDCIssuer is the issuer that the contract's own metadata names (see usdc.instance).
	testnetUSDCIssuer = "GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"
	stroops           = 10_000_000
)

var start = time.Now()

// step prints one evidence line. Values are public data (hashes, ledgers, fees, addresses of
// throwaway accounts); a key is never passed here.
func step(name string, kv map[string]any) {
	kv["step"] = name
	kv["t_ms"] = time.Since(start).Milliseconds()
	b, _ := json.Marshal(kv)
	fmt.Println(string(b))
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	if err := run(ctx); err != nil {
		step("FAILED", map[string]any{"error": err.Error()})
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	client := rpcclient.NewClient(rpcURL, &http.Client{Timeout: 30 * time.Second})
	defer client.Close()

	// 1. The network is the testnet, or nothing else happens.
	health, err := client.GetHealth(ctx)
	if err != nil {
		return fmt.Errorf("getHealth: %w", err)
	}
	ver, err := client.GetVersionInfo(ctx)
	if err != nil {
		return fmt.Errorf("getVersionInfo: %w", err)
	}
	net, err := client.GetNetwork(ctx)
	if err != nil {
		return fmt.Errorf("getNetwork: %w", err)
	}
	step("rpc", map[string]any{
		"url": rpcURL, "health": health.Status, "latestLedger": health.LatestLedger, "oldestLedger": health.OldestLedger,
		"retentionLedgers": health.LedgerRetentionWindow, "rpcVersion": ver.Version, "rpcCommit": ver.CommitHash,
		"protocol": ver.ProtocolVersion, "passphrase": net.Passphrase, "friendbotURL": net.FriendbotURL,
	})
	if net.Passphrase != passphrase {
		return fmt.Errorf("the endpoint reports passphrase %q: refusing to continue", net.Passphrase)
	}

	// 2. Two throwaway accounts. The seeds exist only in these two values and are never printed.
	payer, payee := keypair.MustRandom(), keypair.MustRandom()
	for _, kp := range []*keypair.Full{payer, payee} {
		if err := fund(ctx, kp.Address()); err != nil {
			return err
		}
	}
	balPayer, err := nativeBalance(ctx, client, payer.Address())
	if err != nil {
		return err
	}
	balPayee, err := nativeBalance(ctx, client, payee.Address())
	if err != nil {
		return err
	}
	step("funded", map[string]any{"payer": payer.Address(), "payee": payee.Address(), "payerStroops": balPayer, "payeeStroops": balPayee})

	// 3. Classic payment: build, try to simulate, sign, submit, poll, read back by hash, match.
	if err := classicPayment(ctx, client, payer, payee); err != nil {
		return err
	}
	// 4. Soroban: the native asset's contract (SAC) transfer: simulate, sign, submit, read back.
	if err := sacTransfer(ctx, client, payer, payee); err != nil {
		return err
	}
	// 5. The USDC contract published for testnet: does it exist, and what does a read simulate to?
	usdcRead(ctx, client, payer)
	return nil
}

// fund asks the public testnet faucet for lumens. Only the address of a throwaway key is sent.
func fund(ctx context.Context, address string) error {
	t0 := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, friendbot+"/?addr="+url.QueryEscape(address), nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("friendbot: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("friendbot: %s: %.200s", resp.Status, body)
	}
	step("friendbot", map[string]any{"address": address, "status": resp.StatusCode, "ms": time.Since(t0).Milliseconds()})
	return nil
}

// nativeBalance reads an account's lumen balance in stroops with getLedgerEntries, no Horizon.
func nativeBalance(ctx context.Context, c *rpcclient.Client, address string) (int64, error) {
	var key xdr.LedgerKey
	if err := key.SetAccount(xdr.MustAddress(address)); err != nil {
		return 0, err
	}
	k, err := xdr.MarshalBase64(key)
	if err != nil {
		return 0, err
	}
	resp, err := c.GetLedgerEntries(ctx, protocol.GetLedgerEntriesRequest{Keys: []string{k}})
	if err != nil {
		return 0, fmt.Errorf("getLedgerEntries: %w", err)
	}
	if len(resp.Entries) != 1 {
		return 0, fmt.Errorf("getLedgerEntries: %d entries for %s", len(resp.Entries), address)
	}
	var data xdr.LedgerEntryData
	if err := xdr.SafeUnmarshalBase64(resp.Entries[0].DataXDR, &data); err != nil {
		return 0, err
	}
	acc, ok := data.GetAccount()
	if !ok {
		return 0, errors.New("the entry is not an account")
	}
	return int64(acc.Balance), nil
}

func classicPayment(ctx context.Context, c *rpcclient.Client, payer, payee *keypair.Full) error {
	acct, err := c.LoadAccount(ctx, payer.Address())
	if err != nil {
		return fmt.Errorf("loadAccount: %w", err)
	}
	const amount = "10.0000000"
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount:        acct,
		IncrementSequenceNum: true,
		Operations: []txnbuild.Operation{&txnbuild.Payment{
			Destination: payee.Address(), Amount: amount, Asset: txnbuild.NativeAsset{},
		}},
		BaseFee:       txnbuild.MinBaseFee,
		Preconditions: txnbuild.Preconditions{TimeBounds: txnbuild.NewTimeout(120)},
	})
	if err != nil {
		return err
	}
	unsigned, err := tx.Base64()
	if err != nil {
		return err
	}
	hash, err := tx.HashHex(passphrase)
	if err != nil {
		return err
	}
	step("classic.prepared", map[string]any{"hash": hash, "unsignedXdrBytes": len(unsigned), "sequence": tx.SequenceNumber(), "fee": tx.BaseFee()})

	// simulateTransaction is a Soroban call: what does it say about a classic payment?
	sim, err := c.SimulateTransaction(ctx, protocol.SimulateTransactionRequest{Transaction: unsigned})
	step("classic.simulate", map[string]any{"rpcError": errString(err), "simError": sim.Error, "minResourceFee": sim.MinResourceFee})

	signed, err := tx.Sign(passphrase, payer)
	if err != nil {
		return err
	}
	signedXDR, err := signed.Base64()
	if err != nil {
		return err
	}
	if err := submitAndVerify(ctx, c, "classic", signedXDR, hash, intent{source: payer.Address(), dest: payee.Address(), amount: amountStroops(amount)}); err != nil {
		return err
	}
	// What the node says to a second submission of the same envelope, and to a hash it has never seen.
	again, err := c.SendTransaction(ctx, protocol.SendTransactionRequest{Transaction: signedXDR})
	step("classic.resubmit", map[string]any{"rpcError": errString(err), "status": again.Status, "errorResult": again.ErrorResultXDR})
	unknown, err := c.GetTransaction(ctx, protocol.GetTransactionRequest{Hash: "00000000000000000000000000000000000000000000000000000000deadbeef"})
	step("unknown.hash", map[string]any{"rpcError": errString(err), "status": unknown.Status})
	return nil
}

func sacTransfer(ctx context.Context, c *rpcclient.Client, payer, payee *keypair.Full) error {
	native := xdr.MustNewNativeAsset()
	id, err := native.ContractID(passphrase)
	if err != nil {
		return err
	}
	sac, err := strkey.Encode(strkey.VersionByteContract, id[:])
	if err != nil {
		return err
	}
	const amount = 5 * stroops
	cid := xdr.ContractId(id)
	op := &txnbuild.InvokeHostFunction{
		HostFunction: xdr.HostFunction{
			Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
			InvokeContract: &xdr.InvokeContractArgs{
				ContractAddress: contractAddress(id),
				FunctionName:    "transfer",
				Args:            []xdr.ScVal{accountVal(payer.Address()), accountVal(payee.Address()), i128(amount)},
			},
		},
	}
	build := func(fee int64) (*txnbuild.Transaction, error) {
		acct, err := c.LoadAccount(ctx, payer.Address())
		if err != nil {
			return nil, fmt.Errorf("loadAccount: %w", err)
		}
		return txnbuild.NewTransaction(txnbuild.TransactionParams{
			SourceAccount: acct, IncrementSequenceNum: true, Operations: []txnbuild.Operation{op},
			BaseFee: fee, Preconditions: txnbuild.Preconditions{TimeBounds: txnbuild.NewTimeout(120)},
		})
	}
	tx, err := build(txnbuild.MinBaseFee)
	if err != nil {
		return err
	}
	unsigned, err := tx.Base64()
	if err != nil {
		return err
	}
	sim, err := c.SimulateTransaction(ctx, protocol.SimulateTransactionRequest{Transaction: unsigned})
	if err != nil {
		return fmt.Errorf("simulateTransaction: %w", err)
	}
	if sim.Error != "" {
		return fmt.Errorf("simulation failed: %s", sim.Error)
	}
	var auths []xdr.SorobanAuthorizationEntry
	credentials := []string{}
	if len(sim.Results) == 1 && sim.Results[0].AuthXDR != nil {
		for _, a := range *sim.Results[0].AuthXDR {
			var e xdr.SorobanAuthorizationEntry
			if err := xdr.SafeUnmarshalBase64(a, &e); err != nil {
				return err
			}
			auths = append(auths, e)
			credentials = append(credentials, e.Credentials.Type.String())
		}
	}
	var data xdr.SorobanTransactionData
	if err := xdr.SafeUnmarshalBase64(sim.TransactionDataXDR, &data); err != nil {
		return err
	}
	step("sac.simulate", map[string]any{
		"contract": sac, "minResourceFee": sim.MinResourceFee, "authEntries": len(auths), "authCredentials": credentials,
		"latestLedger": sim.LatestLedger, "restorePreamble": sim.RestorePreamble != nil, "events": len(sim.EventsXDR),
	})
	op.Auth = auths
	op.Ext = xdr.TransactionExt{V: 1, SorobanData: &data}
	// One operation, so BaseFee is the whole fee: the inclusion fee plus the simulated resource fee.
	tx, err = build(1000 + sim.MinResourceFee)
	if err != nil {
		return err
	}
	hash, err := tx.HashHex(passphrase)
	if err != nil {
		return err
	}
	signed, err := tx.Sign(passphrase, payer)
	if err != nil {
		return err
	}
	signedXDR, err := signed.Base64()
	if err != nil {
		return err
	}
	step("sac.prepared", map[string]any{"hash": hash, "fee": tx.BaseFee()})
	return submitAndVerify(ctx, c, "sac", signedXDR, hash, intent{source: payer.Address(), dest: payee.Address(), amount: amount, contract: &cid})
}

// submitAndVerify sends a signed envelope, polls for it, reads it back by hash and checks that what
// is on the chain is what was meant: the source, a payment (or transfer) to the payee of the amount.
func submitAndVerify(ctx context.Context, c *rpcclient.Client, label, signedXDR, hash string, want intent) error {
	t0 := time.Now()
	send, err := c.SendTransaction(ctx, protocol.SendTransactionRequest{Transaction: signedXDR})
	if err != nil {
		return fmt.Errorf("%s sendTransaction: %w", label, err)
	}
	step(label+".sent", map[string]any{"status": send.Status, "hash": send.Hash, "errorResult": send.ErrorResultXDR, "latestLedger": send.LatestLedger, "ms": time.Since(t0).Milliseconds()})
	if send.Hash != hash {
		return fmt.Errorf("%s: the node hashed it as %s, we as %s", label, send.Hash, hash)
	}
	if send.Status != "PENDING" {
		return fmt.Errorf("%s: send status %s", label, send.Status)
	}
	if _, err := c.PollTransaction(ctx, hash); err != nil {
		return fmt.Errorf("%s pollTransaction: %w", label, err)
	}
	// Read it back by hash, independently of the polling.
	got, err := c.GetTransaction(ctx, protocol.GetTransactionRequest{Hash: hash})
	if err != nil {
		return fmt.Errorf("%s getTransaction: %w", label, err)
	}
	var env xdr.TransactionEnvelope
	if err := xdr.SafeUnmarshalBase64(got.EnvelopeXDR, &env); err != nil {
		return err
	}
	match, why := matches(env, want)
	step(label+".readback", map[string]any{
		"status": got.Status, "ledger": got.Ledger, "ledgerCloseTime": got.LedgerCloseTime, "hash": got.TransactionHash,
		"applicationOrder": got.ApplicationOrder, "latestLedger": got.LatestLedger, "matchesIntent": match, "mismatch": why,
		"ms": time.Since(t0).Milliseconds(),
	})
	if got.Status != protocol.TransactionStatusSuccess || !match {
		return fmt.Errorf("%s: status %s, matches intent %v (%s)", label, got.Status, match, why)
	}
	return crossCheck(ctx, label, hash, got.Ledger)
}

// crossCheck asks Horizon, a second and independent service, about the same hash. It is used here
// only to check the RPC's answer; the payment path itself never calls Horizon.
func crossCheck(ctx context.Context, label, hash string, ledger uint32) error {
	var last string
	for range 6 { // Horizon ingests a moment after the RPC
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, horizon+"/transactions/"+url.PathEscape(hash), nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return fmt.Errorf("%s horizon: %w", label, err)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			last = "not ingested yet"
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
			continue
		}
		var tx struct {
			Hash       string `json:"hash"`
			Ledger     uint32 `json:"ledger"`
			Successful bool   `json:"successful"`
			Fee        string `json:"fee_charged"`
			Ops        int    `json:"operation_count"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &tx) != nil {
			return fmt.Errorf("%s horizon: %s", label, resp.Status)
		}
		ok := tx.Hash == hash && tx.Ledger == ledger && tx.Successful && tx.Ops == 1
		step(label+".horizon", map[string]any{"ledger": tx.Ledger, "successful": tx.Successful, "feeCharged": tx.Fee, "operations": tx.Ops, "agreesWithRPC": ok})
		if !ok {
			return fmt.Errorf("%s: Horizon disagrees with the RPC", label)
		}
		return nil
	}
	return fmt.Errorf("%s: Horizon never showed %s (%s)", label, hash, last)
}

// usdcRead looks at the USDC contract published for testnet: it reads the contract's instance, then
// simulates the read-only balance call before and after the throwaway account gets a trustline.
// Nothing is transferred.
func usdcRead(ctx context.Context, c *rpcclient.Client, who *keypair.Full) {
	raw, err := strkey.Decode(strkey.VersionByteContract, testnetUSDC)
	if err != nil {
		step("usdc.contract", map[string]any{"error": err.Error()})
		return
	}
	var id xdr.ContractId
	copy(id[:], raw)
	usdcInstance(ctx, c, id)
	usdcBalance(ctx, c, who, id, "usdc.balance.no-trustline")
	if err := addTrustline(ctx, c, who); err != nil {
		step("usdc.trustline", map[string]any{"error": err.Error()})
		return
	}
	usdcBalance(ctx, c, who, id, "usdc.balance.with-trustline")
}

// usdcBalance simulates the read-only balance(who) call on the USDC contract.
func usdcBalance(ctx context.Context, c *rpcclient.Client, who *keypair.Full, id xdr.ContractId, label string) {
	acct := txnbuild.NewSimpleAccount(who.Address(), 0)
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount: &acct, IncrementSequenceNum: true,
		Operations: []txnbuild.Operation{&txnbuild.InvokeHostFunction{HostFunction: xdr.HostFunction{
			Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
			InvokeContract: &xdr.InvokeContractArgs{
				ContractAddress: xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &id},
				FunctionName:    "balance", Args: []xdr.ScVal{accountVal(who.Address())},
			},
		}}},
		BaseFee: txnbuild.MinBaseFee, Preconditions: txnbuild.Preconditions{TimeBounds: txnbuild.NewTimeout(120)},
	})
	if err != nil {
		step(label, map[string]any{"error": err.Error()})
		return
	}
	x, _ := tx.Base64()
	sim, err := c.SimulateTransaction(ctx, protocol.SimulateTransactionRequest{Transaction: x})
	out := map[string]any{"rpcError": errString(err), "simError": sim.Error, "minResourceFee": sim.MinResourceFee}
	if len(sim.Results) == 1 && sim.Results[0].ReturnValueXDR != nil {
		var v xdr.ScVal
		if xdr.SafeUnmarshalBase64(*sim.Results[0].ReturnValueXDR, &v) == nil {
			out["returnType"] = v.Type.String()
			if v.Type == xdr.ScValTypeScvI128 {
				out["balance"] = new(big.Int).SetUint64(uint64(v.MustI128().Lo)).String()
			}
		}
	}
	step(label, out)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func amountStroops(s string) int64 {
	v, err := amount.ParseInt64(s)
	if err != nil {
		panic(err)
	}
	return v
}

func accountVal(address string) xdr.ScVal {
	id := xdr.MustAddress(address)
	a := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &id}
	return xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &a}
}

func contractAddress(id [32]byte) xdr.ScAddress {
	cid := xdr.ContractId(id)
	return xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &cid}
}

func i128(v int64) xdr.ScVal {
	p := xdr.Int128Parts{Hi: 0, Lo: xdr.Uint64(v)} //nolint:gosec // v is a small positive constant here
	return xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &p}
}

// usdcInstance reads the contract's instance entry from the ledger: it says whether the contract is
// deployed, whether it is a Stellar Asset Contract, and what its metadata names.
func usdcInstance(ctx context.Context, c *rpcclient.Client, id xdr.ContractId) {
	key := xdr.LedgerKey{
		Type: xdr.LedgerEntryTypeContractData,
		ContractData: &xdr.LedgerKeyContractData{
			Contract:   xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &id},
			Key:        xdr.ScVal{Type: xdr.ScValTypeScvLedgerKeyContractInstance},
			Durability: xdr.ContractDataDurabilityPersistent,
		},
	}
	k, err := xdr.MarshalBase64(key)
	if err != nil {
		step("usdc.instance", map[string]any{"error": err.Error()})
		return
	}
	resp, err := c.GetLedgerEntries(ctx, protocol.GetLedgerEntriesRequest{Keys: []string{k}})
	if err != nil || len(resp.Entries) != 1 {
		step("usdc.instance", map[string]any{"rpcError": errString(err), "entries": len(resp.Entries)})
		return
	}
	var data xdr.LedgerEntryData
	if err := xdr.SafeUnmarshalBase64(resp.Entries[0].DataXDR, &data); err != nil {
		step("usdc.instance", map[string]any{"error": err.Error()})
		return
	}
	inst := data.MustContractData().Val.MustInstance()
	out := map[string]any{"executable": inst.Executable.Type.String()}
	if inst.Storage != nil {
		for _, e := range *inst.Storage {
			if e.Key.Type == xdr.ScValTypeScvSymbol && string(*e.Key.Sym) == "METADATA" && e.Val.Map != nil {
				for _, kv := range **e.Val.Map {
					name := ""
					if kv.Key.Sym != nil {
						name = string(*kv.Key.Sym)
					}
					switch {
					case kv.Val.Str != nil:
						out["metadata."+name] = string(*kv.Val.Str)
					case kv.Val.U32 != nil:
						out["metadata."+name] = uint32(*kv.Val.U32)
					}
				}
			}
		}
	}
	step("usdc.instance", out)
}

// addTrustline lets the throwaway account hold the testnet USDC asset, so a read of its balance
// can be told apart from "no trustline".
func addTrustline(ctx context.Context, c *rpcclient.Client, who *keypair.Full) error {
	acct, err := c.LoadAccount(ctx, who.Address())
	if err != nil {
		return err
	}
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount: acct, IncrementSequenceNum: true,
		Operations: []txnbuild.Operation{&txnbuild.ChangeTrust{
			Line:  txnbuild.ChangeTrustAssetWrapper{Asset: txnbuild.CreditAsset{Code: "USDC", Issuer: testnetUSDCIssuer}},
			Limit: txnbuild.MaxTrustlineLimit,
		}},
		BaseFee: txnbuild.MinBaseFee, Preconditions: txnbuild.Preconditions{TimeBounds: txnbuild.NewTimeout(120)},
	})
	if err != nil {
		return err
	}
	hash, err := tx.HashHex(passphrase)
	if err != nil {
		return err
	}
	signed, err := tx.Sign(passphrase, who)
	if err != nil {
		return err
	}
	x, err := signed.Base64()
	if err != nil {
		return err
	}
	send, err := c.SendTransaction(ctx, protocol.SendTransactionRequest{Transaction: x})
	if err != nil {
		return err
	}
	got, err := c.PollTransaction(ctx, hash)
	if err != nil {
		return err
	}
	step("usdc.trustline", map[string]any{"hash": hash, "sendStatus": send.Status, "status": got.Status, "ledger": got.Ledger})
	if got.Status != protocol.TransactionStatusSuccess {
		return fmt.Errorf("trustline: %s", got.Status)
	}
	return nil
}
