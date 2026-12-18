package stellar

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/Astreus-J/orbitpay/services/kernel"
	"github.com/Astreus-J/orbitpay/services/payment-engine/chain"
)

// fixture is a scenario recorded from the real testnet by record_test.go: what was asked and what
// the RPC answered, call by call.
type fixture struct {
	Scenario   string                     `json:"scenario"`
	Source     string                     `json:"source"`
	Payee      string                     `json:"payee"`
	Amount     int64                      `json:"amount"`
	Asset      string                     `json:"asset"`
	Hash       string                     `json:"hash"`
	ValidUntil uint64                     `json:"validUntil"`
	Calls      map[string]json.RawMessage `json:"calls"`

	// A submission fixture also keeps the signed transaction that was sent (a public record: the
	// payload is the unsigned envelope and the signatures are ed25519 signatures over its hash) and,
	// per method, the answers in the order the network gave them.
	Payload    string                       `json:"payload,omitempty"`
	Signatures []fixtureSignature           `json:"signatures,omitempty"`
	Sequences  map[string][]json.RawMessage `json:"sequences,omitempty"`
}

type fixtureSignature struct {
	Account string `json:"account"`
	Data    string `json:"data"`
}

// signed rebuilds the chain.Signed the fixture was recorded with.
func (f fixture) signed(t testing.TB) chain.Signed {
	t.Helper()
	payload, err := base64.StdEncoding.DecodeString(f.Payload)
	if err != nil {
		t.Fatal(err)
	}
	s := chain.Signed{Payload: payload}
	for _, sg := range f.Signatures {
		data, err := base64.StdEncoding.DecodeString(sg.Data)
		if err != nil {
			t.Fatal(err)
		}
		s.Signatures = append(s.Signatures, chain.Signature{Account: chain.Account{Network: kernel.StellarTestnet, Address: sg.Account}, Data: data})
	}
	return s
}

func loadFixture(t testing.TB, name string) fixture {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".json")) //nolint:gosec // a fixture named by the test itself
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// request rebuilds the PrepareRequest the fixture was recorded with.
func (f fixture) request(t testing.TB) chain.PrepareRequest {
	t.Helper()
	var asset kernel.Asset
	for _, a := range TestnetAssets() {
		if a.ID() == f.Asset {
			asset = a
		}
	}
	m, err := kernel.NewMoney(asset, f.Amount)
	if err != nil {
		t.Fatal(err)
	}
	return chain.PrepareRequest{
		Source: chain.Account{Network: kernel.StellarTestnet, Address: f.Source},
		Payee:  chain.Account{Network: kernel.StellarTestnet, Address: f.Payee},
		Amount: m,
	}
}

// answer is what a fake RPC says to one call: a result, or a JSON-RPC error.
type answer struct {
	result any
	err    string
	status int
	// raw, when set, is the whole HTTP body, sent as it is with status (200 when zero).
	raw string
}

// rpcServer replays JSON-RPC answers and counts the calls it gets.
type rpcServer struct {
	*httptest.Server
	mu      sync.Mutex
	calls   map[string]int
	answers map[string]func() answer
	// onBody, when set, sees every request body.
	onBody func([]byte)
}

// replay serves the recorded answers of a fixture. Entries of override replace a method's answer.
func replay(t testing.TB, f fixture, override map[string]func() answer) *rpcServer {
	t.Helper()
	s := &rpcServer{calls: map[string]int{}, answers: map[string]func() answer{}}
	for method, raw := range f.Calls {
		s.answers[method] = func() answer { return answer{result: raw} }
	}
	for method, list := range f.Sequences {
		s.answers[method] = inOrder(list)
	}
	for method, a := range override {
		s.answers[method] = a
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

func (s *rpcServer) handle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	body, _ := io.ReadAll(r.Body)
	if s.onBody != nil {
		s.onBody(body)
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.calls[req.Method]++
	answer := s.answers[req.Method]
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if answer == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
		return
	}
	a := answer()
	if a.raw != "" {
		if a.status != 0 {
			w.WriteHeader(a.status)
		}
		_, _ = io.WriteString(w, a.raw)
		return
	}
	if a.status != 0 {
		http.Error(w, a.err, a.status)
		return
	}
	if a.err != "" {
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32000, "message": a.err}})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": a.result})
}

// count is how many times a method was called.
func (s *rpcServer) count(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[method]
}

// total is how many calls were made in all.
func (s *rpcServer) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		n += c
	}
	return n
}

// connect makes a Client against the server.
func connect(t testing.TB, s *rpcServer) *Client {
	t.Helper()
	c, err := New(context.Background(), Config{RPCURL: s.URL, Passphrase: network.TestNetworkPassphrase})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// inOrder answers with each recorded result in turn and then keeps repeating the last.
func inOrder(list []json.RawMessage) func() answer {
	var mu sync.Mutex
	i := 0
	return func() answer {
		mu.Lock()
		defer mu.Unlock()
		a := answer{result: list[i]}
		if i < len(list)-1 {
			i++
		}
		return a
	}
}

func decodeInto(raw json.RawMessage, v any) error { return json.Unmarshal(raw, v) }

// extractTransaction returns the transaction a sendTransaction request body carried.
func extractTransaction(t testing.TB, body string) string {
	t.Helper()
	var req struct {
		Method string `json:"method"`
		Params struct {
			Transaction string `json:"transaction"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(body), &req); err != nil || req.Params.Transaction == "" {
		t.Fatalf("not a sendTransaction body: %v %s", err, body)
	}
	return req.Params.Transaction
}

// TestnetAssetContract is the native asset's contract id, for tests that build a transfer.
func TestnetAssetContract(t testing.TB) xdr.ContractId {
	t.Helper()
	as, err := testnetAssets()
	if err != nil {
		t.Fatal(err)
	}
	return as[0].contractID
}
