package stellar

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// maxResponseBytes bounds what is read from one RPC answer. A getLatestLedger answer is about
// 850 KB; nothing this adapter asks for comes near eight times that.
const maxResponseBytes = 8 << 20

// callTimeout bounds one RPC call whose context has no deadline. A variable only so a test can
// shorten it.
var callTimeout = DefaultTimeout

// rpcClient speaks JSON-RPC 2.0 over HTTP to a Soroban RPC endpoint. The request carries the
// caller's context, so a call that is cancelled or runs out of time is abandoned on the wire and
// nothing else waits behind it. (The SDK's own client does not offer that: one call that hangs
// holds up every later call on the same client until the HTTP client's timeout, which is exactly
// when Submit needs to read a hash.) Only the SDK's protocol types are used, for the shapes.
type rpcClient struct {
	url  string
	http *http.Client
}

// errRPC is every failure of a call. What the endpoint or the transport said is not kept: callers
// turn this into fixed text, and a provider's words never reach an error.
var errRPC = errors.New("stellar: the RPC call failed")

// call runs one method and decodes its result as T. A context with no deadline gets callTimeout.
func call[T any](ctx context.Context, r *rpcClient, method string, params any) (T, error) {
	var zero T
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, callTimeout)
		defer cancel()
	}
	body := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		body["params"] = params
	}
	b, err := json.Marshal(body)
	if err != nil {
		return zero, errRPC
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, bytes.NewReader(b))
	if err != nil {
		return zero, errRPC
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		return zero, errRPC
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return zero, errRPC
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		return zero, errRPC
	}
	if len(raw) > maxResponseBytes {
		return zero, fmt.Errorf("%w: the answer is too large", errRPC)
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || len(env.Error) > 0 && string(env.Error) != "null" || len(env.Result) == 0 || string(env.Result) == "null" {
		return zero, errRPC
	}
	var out T
	if err := json.Unmarshal(env.Result, &out); err != nil {
		return zero, errRPC
	}
	return out, nil
}
