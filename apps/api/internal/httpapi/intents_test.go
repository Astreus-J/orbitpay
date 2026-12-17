package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Astreus-J/orbitpay/adapters/stellar"
	"github.com/Astreus-J/orbitpay/services/access"
	"github.com/Astreus-J/orbitpay/services/kernel"
	paymentengine "github.com/Astreus-J/orbitpay/services/payment-engine"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
)

// intentStore is an in-memory paymentengine.IntentStore, like the engine's own test double.
type intentStore struct {
	mu      sync.Mutex
	intents map[kernel.ID]paymentengine.Intent
	keys    map[[2]string]storedKey
	getErr  error
	putErr  error
}

type storedKey struct {
	id     kernel.ID
	digest paymentengine.RequestDigest
}

func newIntentStore() *intentStore {
	return &intentStore{intents: map[kernel.ID]paymentengine.Intent{}, keys: map[[2]string]storedKey{}}
}

func (s *intentStore) CreateWithKey(_ context.Context, key paymentengine.IdempotencyKey, d paymentengine.RequestDigest, i paymentengine.Intent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.putErr != nil {
		return s.putErr
	}
	k := [2]string{i.AgentID().String(), key.String()}
	if _, ok := s.keys[k]; ok {
		return paymentengine.ErrIdempotencyKeyTaken
	}
	s.intents[i.ID()] = i
	s.keys[k] = storedKey{i.ID(), d}
	return nil
}

func (s *intentStore) FindByKey(_ context.Context, agent kernel.ID, key paymentengine.IdempotencyKey) (paymentengine.KeyedIntent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.keys[[2]string{agent.String(), key.String()}]
	if !ok {
		return paymentengine.KeyedIntent{}, paymentengine.ErrIdempotencyKeyNotFound
	}
	return paymentengine.KeyedIntent{Intent: s.intents[k.id], Digest: k.digest}, nil
}

func (s *intentStore) Get(_ context.Context, id kernel.ID) (paymentengine.Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.getErr != nil {
		return paymentengine.Intent{}, s.getErr
	}
	i, ok := s.intents[id]
	if !ok {
		return paymentengine.Intent{}, paymentengine.ErrIntentNotFound
	}
	return i, nil
}

func (s *intentStore) Transition(context.Context, paymentengine.Intent, lifecycle.State, paymentengine.Actor, string) (paymentengine.Intent, error) {
	return paymentengine.Intent{}, errors.New("not used by the API yet")
}

const (
	testAlice = "GAAAAAAAAAAA"
	testBob   = "GBBBBBBBBBBB"
)

func testStellarAddress(a string) (string, error) {
	if len(a) != 12 || a[0] != 'G' || strings.Trim(a[1:], "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return "", errors.New("not a stellar address")
	}
	return a, nil
}

type intentEnv struct {
	*authEnv
	intents *intentStore
	clock   *kernel.FakeClock
	tokenB  string // another agent
	agentB  kernel.ID
	logs    *bytes.Buffer
	srv     *httptest.Server
}

func newIntentEnv(t *testing.T) *intentEnv {
	t.Helper()
	base := newAuthEnv(t)
	e := &intentEnv{authEnv: base, intents: newIntentStore(), clock: kernel.NewFakeClock(time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)), logs: &bytes.Buffer{}}

	usdc, err := kernel.NewAsset(kernel.StellarTestnet, "USDC", 7)
	if err != nil {
		t.Fatal(err)
	}
	// The catalog holds a made-up asset and a 12-character address form, which most tests use, and
	// also what the real deployment enables (the Stellar adapter's assets and address check), so
	// that the example in the OpenAPI document is accepted exactly as written.
	catalog, err := paymentengine.NewStaticCatalog(append([]kernel.Asset{usdc}, stellar.TestnetAssets()...), nil,
		map[kernel.Network]paymentengine.AddressCanonicalizer{kernel.StellarTestnet: func(a string) (string, error) {
			if canonical, err := stellar.CanonicalAddress(a); err == nil {
				return canonical, nil
			}
			return testStellarAddress(a)
		}})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := paymentengine.NewService(e.intents, e.clock, kernel.RandomIDs{}, paymentengine.Rules{Catalog: catalog, MaxExpiry: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	e.agentB, _ = kernel.RandomIDs{}.NewID(kernel.PrefixAgent)
	b, err := e.issuer.Issue(context.Background(), access.ScopeAgent, e.agentB)
	if err != nil {
		t.Fatal(err)
	}
	e.tokenB = b.Token.Reveal()

	log := slog.New(slog.NewJSONHandler(e.logs, nil))
	e.srv = httptest.NewServer(New(log, "test", "testnet", PaymentIntentRoutes(log, e.auth, svc)...))
	t.Cleanup(e.srv.Close)
	return e
}

func (e *intentEnv) validBody() map[string]any {
	return map[string]any{
		"payer":       map[string]any{"network": "stellar:testnet", "address": testAlice},
		"payee":       map[string]any{"network": "stellar:testnet", "address": testBob},
		"amount":      map[string]any{"value": "100000000", "asset": map[string]any{"network": "stellar:testnet", "id": "USDC", "decimals": 7}},
		"destination": map[string]any{"network": "stellar:testnet", "id": "USDC", "decimals": 7},
		"protocol":    map[string]any{"kind": "direct"},
		"expires_at":  e.clock.Now().Add(time.Hour).Format(time.RFC3339),
	}
}

func (e *intentEnv) do(t *testing.T, method, path, token string, hdr map[string]string, body []byte) result {
	t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return result{StatusCode: resp.StatusCode, Header: resp.Header, Body: b}
}

func (e *intentEnv) post(t *testing.T, token, key string, body map[string]any) result {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	h := map[string]string{"Content-Type": "application/json"}
	if key != "" {
		h["Idempotency-Key"] = key
	}
	return e.do(t, http.MethodPost, "/v1/payment-intents", token, h, raw)
}

func decode[T any](t *testing.T, r result) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(r.Body, &v); err != nil {
		t.Fatalf("not JSON: %q", r.Body)
	}
	return v
}

type problemDoc struct {
	Type      string       `json:"type"`
	Title     string       `json:"title"`
	Status    int          `json:"status"`
	Detail    string       `json:"detail"`
	RequestID string       `json:"request_id"`
	Errors    []FieldError `json:"errors"`
}

func wantProblem(t *testing.T, r result, status int, slug string) problemDoc {
	t.Helper()
	if r.StatusCode != status {
		t.Fatalf("status %d; want %d: %s", r.StatusCode, status, r.Body)
	}
	if ct := r.Header.Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("content type %q", ct)
	}
	p := decode[problemDoc](t, r)
	if p.Type != "urn:orbitpay:problem:"+slug || p.Status != status || p.Title == "" {
		t.Errorf("problem = %+v; want slug %q", p, slug)
	}
	if p.RequestID == "" || p.RequestID != r.Header.Get("X-Request-Id") {
		t.Errorf("request_id %q does not match the X-Request-Id header %q", p.RequestID, r.Header.Get("X-Request-Id"))
	}
	return p
}

func TestCreateIntent(t *testing.T) {
	e := newIntentEnv(t)
	r := e.post(t, e.agentTok, "key-1", e.validBody())
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("status %d: %s", r.StatusCode, r.Body)
	}
	if r.Header.Get("X-Request-Id") == "" || r.Header.Get("Cache-Control") != "no-store" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		t.Errorf("headers = %v", r.Header)
	}
	got := decode[IntentResponse](t, r)
	if !strings.HasPrefix(got.ID, "pi_") || got.AgentID != e.agent.String() || got.State != "REQUESTED" || got.Route != "SINGLE_CHAIN" {
		t.Errorf("intent = %+v", got)
	}
	if got.Amount.Value != "100000000" || got.Amount.Asset.ID != "USDC" || got.Amount.Asset.Decimals != 7 || got.Destination.ID != "USDC" {
		t.Errorf("money = %+v / %+v", got.Amount, got.Destination)
	}
	if got.Payer.Address != testAlice || got.Payee.Address != testBob || got.Protocol.Kind != "direct" {
		t.Errorf("parties = %+v %+v %+v", got.Payer, got.Payee, got.Protocol)
	}
	if got.CreatedAt != "2026-12-17T12:00:00Z" || got.ExpiresAt != "2026-12-17T13:00:00Z" || got.UpdatedAt != got.CreatedAt {
		t.Errorf("times = %s %s %s", got.CreatedAt, got.ExpiresAt, got.UpdatedAt)
	}
	if loc := r.Header.Get("Location"); loc != "/v1/payment-intents/"+got.ID {
		t.Errorf("Location = %q", loc)
	}
	if r.Header.Get("Idempotent-Replayed") != "" {
		t.Error("a new intent is not a replay")
	}

	// The same key and body again: the same intent, 200, marked as a replay.
	again := e.post(t, e.agentTok, "key-1", e.validBody())
	if again.StatusCode != http.StatusOK || again.Header.Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay: status %d, replayed %q: %s", again.StatusCode, again.Header.Get("Idempotent-Replayed"), again.Body)
	}
	if decode[IntentResponse](t, again).ID != got.ID || len(e.intents.intents) != 1 {
		t.Errorf("replay created another intent (%d stored)", len(e.intents.intents))
	}
}

func TestIdempotencyKeyReuseWithDifferentTermsIsAConflict(t *testing.T) {
	e := newIntentEnv(t)
	if r := e.post(t, e.agentTok, "k", e.validBody()); r.StatusCode != http.StatusCreated {
		t.Fatal(string(r.Body))
	}
	other := e.validBody()
	other["amount"].(map[string]any)["value"] = "200000000"
	r := e.post(t, e.agentTok, "k", other)
	p := wantProblem(t, r, http.StatusConflict, "idempotency-key-reused")
	if strings.Contains(string(r.Body), "200000000") || strings.Contains(p.Detail, "100000000") {
		t.Error("the conflict repeats the terms")
	}
	if len(e.intents.intents) != 1 {
		t.Errorf("%d intents stored; want 1", len(e.intents.intents))
	}
	// The same key from another agent is another key.
	if r := e.post(t, e.tokenB, "k", other); r.StatusCode != http.StatusCreated {
		t.Errorf("another agent's use of the key: status %d: %s", r.StatusCode, r.Body)
	}
}

func TestIdempotencyKeyIsRequiredAndChecked(t *testing.T) {
	e := newIntentEnv(t)
	for name, key := range map[string]string{
		"missing":        "",
		"with a space":   "a b",
		"256 characters": strings.Repeat("k", 256),
	} {
		hdr := map[string]string{"Content-Type": "application/json"}
		if key != "" {
			hdr["Idempotency-Key"] = key
		}
		raw, _ := json.Marshal(e.validBody())
		r := e.do(t, http.MethodPost, "/v1/payment-intents", e.agentTok, hdr, raw)
		if r.StatusCode == http.StatusBadRequest {
			p := wantProblem(t, r, http.StatusBadRequest, "idempotency-key-invalid")
			if key != "" && strings.Contains(p.Detail, key) {
				t.Errorf("%s: the detail repeats the key", name)
			}
			continue
		}
		t.Errorf("%s: status %d: %s", name, r.StatusCode, r.Body)
	}
	if len(e.intents.intents) != 0 {
		t.Errorf("%d intents stored by requests without a valid key", len(e.intents.intents))
	}

	// Two Idempotency-Key headers are ambiguous.
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/v1/payment-intents", bytes.NewReader([]byte("{}")))
	req.Header.Set("Authorization", "Bearer "+e.agentTok)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Add("Idempotency-Key", "a")
	req.Header.Add("Idempotency-Key", "b")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("two keys: status %d", resp.StatusCode)
	}
}

func TestAnAgentOnlyReadsItsOwnIntents(t *testing.T) {
	e := newIntentEnv(t)
	created := decode[IntentResponse](t, e.post(t, e.agentTok, "k", e.validBody()))

	r := e.do(t, http.MethodGet, "/v1/payment-intents/"+created.ID, e.agentTok, nil, nil)
	if r.StatusCode != http.StatusOK || decode[IntentResponse](t, r).ID != created.ID {
		t.Fatalf("owner read: %d %s", r.StatusCode, r.Body)
	}
	if r.Header.Get("X-Request-Id") == "" || r.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("headers = %v", r.Header)
	}

	// Another agent gets the very same 404 as for an id that does not exist.
	other := e.do(t, http.MethodGet, "/v1/payment-intents/"+created.ID, e.tokenB, nil, nil)
	pOther := wantProblem(t, other, http.StatusNotFound, "not-found")
	missingID, _ := kernel.RandomIDs{}.NewID(kernel.PrefixPaymentIntent)
	missing := e.do(t, http.MethodGet, "/v1/payment-intents/"+missingID.String(), e.tokenB, nil, nil)
	pMissing := wantProblem(t, missing, http.StatusNotFound, "not-found")
	if pOther.Detail != pMissing.Detail || pOther.Title != pMissing.Title {
		t.Errorf("another agent's intent (%q) and an unknown one (%q) differ", pOther.Detail, pMissing.Detail)
	}
	if bytes.Contains(other.Body, []byte(created.AgentID)) || bytes.Contains(other.Body, []byte(created.Payer.Address)) {
		t.Error("the 404 for another agent's intent leaks something about it")
	}

	// A malformed id is a 404 too, not a 400 that tells a caller what an id looks like.
	for _, id := range []string{"x", "pi_short", "agt_" + strings.Repeat("a", 26), strings.ToUpper(created.ID), created.ID + "x", "%00", "pi_" + strings.Repeat("a", 25) + "b"} {
		wantProblem(t, e.do(t, http.MethodGet, "/v1/payment-intents/"+id, e.agentTok, nil, nil), http.StatusNotFound, "not-found")
	}
}

func TestAuthenticationAndScopeAreRequired(t *testing.T) {
	e := newIntentEnv(t)
	created := decode[IntentResponse](t, e.post(t, e.agentTok, "k", e.validBody()))
	for _, c := range map[string]struct {
		method, path, token string
		want                int
		slug                string
	}{
		"post, no credential":    {http.MethodPost, "/v1/payment-intents", "", 401, "authentication-required"},
		"get, no credential":     {http.MethodGet, "/v1/payment-intents/" + created.ID, "", 401, "authentication-required"},
		"post, wrong credential": {http.MethodPost, "/v1/payment-intents", e.agentTok[:70] + "AAAA", 401, "invalid-credential"},
		"post, approver scope":   {http.MethodPost, "/v1/payment-intents", e.apprTok, 403, "insufficient-scope"},
		"get, approver scope":    {http.MethodGet, "/v1/payment-intents/" + created.ID, e.apprTok, 403, "insufficient-scope"},
	} {
		raw, _ := json.Marshal(e.validBody())
		r := e.do(t, c.method, c.path, c.token, map[string]string{"Content-Type": "application/json", "Idempotency-Key": "k2"}, raw)
		wantProblem(t, r, c.want, c.slug)
	}
	if len(e.intents.intents) != 1 {
		t.Errorf("%d intents stored; want only the first", len(e.intents.intents))
	}
}

func TestOtherMethodsAreProblems(t *testing.T) {
	e := newIntentEnv(t)
	created := decode[IntentResponse](t, e.post(t, e.agentTok, "k", e.validBody()))
	for _, c := range []struct{ method, path, allow string }{
		{http.MethodGet, "/v1/payment-intents", "POST"},
		{http.MethodPut, "/v1/payment-intents", "POST"},
		{http.MethodDelete, "/v1/payment-intents", "POST"},
		{http.MethodPost, "/v1/payment-intents/" + created.ID, "GET"},
		{http.MethodDelete, "/v1/payment-intents/" + created.ID, "GET"},
		{http.MethodPatch, "/v1/payment-intents/" + created.ID, "GET"},
	} {
		r := e.do(t, c.method, c.path, e.agentTok, nil, nil)
		wantProblem(t, r, http.StatusMethodNotAllowed, "method-not-allowed")
		if r.Header.Get("Allow") != c.allow {
			t.Errorf("%s %s: Allow = %q; want %q", c.method, c.path, r.Header.Get("Allow"), c.allow)
		}
	}
}

func TestInvalidTermsAreReportedAllAtOnce(t *testing.T) {
	e := newIntentEnv(t)
	body := e.validBody()
	body["amount"] = map[string]any{"value": "0", "asset": map[string]any{"network": "stellar:testnet", "id": "SCAM", "decimals": 7}}
	body["payer"] = map[string]any{"network": "stellar:testnet", "address": "not-an-address"}
	body["payee"] = map[string]any{"network": "stellar:testnet", "address": "not-an-address-either"}
	body["expires_at"] = e.clock.Now().Add(-time.Hour).Format(time.RFC3339)
	body["protocol"] = map[string]any{"kind": "mpp"}
	r := e.post(t, e.agentTok, "k", body)
	p := wantProblem(t, r, http.StatusUnprocessableEntity, "invalid-payment-intent")

	got := map[string]string{}
	for _, f := range p.Errors {
		got[f.Field] = f.Code
	}
	for field, code := range map[string]string{
		"amount":        "invalid_amount",
		"amount.asset":  "unsupported_asset",
		"payer.address": "invalid_address",
		"payee.address": "invalid_address",
		"expires_at":    "invalid_expiry",
		"protocol":      "invalid_protocol",
	} {
		if got[field] != code {
			t.Errorf("field %s: code %q; want %q (all: %v)", field, got[field], code, got)
		}
	}
	for _, leak := range []string{"not-an-address", "SCAM", "mpp"} {
		if strings.Contains(string(r.Body), leak) {
			t.Errorf("the response repeats %q", leak)
		}
	}
	if len(e.intents.intents) != 0 {
		t.Error("an invalid request created an intent")
	}
	// An invalid request does not use up the key.
	if r := e.post(t, e.agentTok, "k", e.validBody()); r.StatusCode != http.StatusCreated {
		t.Errorf("a valid retry with the same key: status %d: %s", r.StatusCode, r.Body)
	}
}

func TestMalformedFieldsAreReportedAsFieldErrors(t *testing.T) {
	e := newIntentEnv(t)
	cases := map[string]struct {
		edit        func(map[string]any)
		field, code string
	}{
		"bad payer network": {func(b map[string]any) { b["payer"] = map[string]any{"network": "x", "address": testAlice} }, "payer.network", "invalid_network"},
		"bad asset network": {func(b map[string]any) { b["destination"] = map[string]any{"network": "x", "id": "USDC", "decimals": 7} }, "destination.network", "invalid_network"},
		"missing decimals":  {func(b map[string]any) { b["destination"] = map[string]any{"network": "stellar:testnet", "id": "USDC"} }, "destination.decimals", "required"},
		"decimals out of range": {func(b map[string]any) {
			b["destination"] = map[string]any{"network": "stellar:testnet", "id": "USDC", "decimals": 19}
		}, "destination.decimals", "invalid_decimals"},
		"negative decimals": {func(b map[string]any) {
			b["destination"] = map[string]any{"network": "stellar:testnet", "id": "USDC", "decimals": -1}
		}, "destination.decimals", "invalid_decimals"},
		"empty asset id": {func(b map[string]any) {
			b["destination"] = map[string]any{"network": "stellar:testnet", "id": "", "decimals": 7}
		}, "destination.id", "invalid_asset_id"},
		"asset id with space": {func(b map[string]any) {
			b["destination"] = map[string]any{"network": "stellar:testnet", "id": "US DC", "decimals": 7}
		}, "destination.id", "invalid_asset_id"},
		"amount as a float":      {func(b map[string]any) { b["amount"].(map[string]any)["value"] = "1.5" }, "amount.value", "invalid_amount"},
		"amount with exponent":   {func(b map[string]any) { b["amount"].(map[string]any)["value"] = "1e7" }, "amount.value", "invalid_amount"},
		"negative amount":        {func(b map[string]any) { b["amount"].(map[string]any)["value"] = "-5" }, "amount.value", "invalid_amount"},
		"leading zeros":          {func(b map[string]any) { b["amount"].(map[string]any)["value"] = "007" }, "amount.value", "invalid_amount"},
		"amount with spaces":     {func(b map[string]any) { b["amount"].(map[string]any)["value"] = " 7" }, "amount.value", "invalid_amount"},
		"above int64":            {func(b map[string]any) { b["amount"].(map[string]any)["value"] = "9223372036854775808" }, "amount.value", "invalid_amount"},
		"20 digits":              {func(b map[string]any) { b["amount"].(map[string]any)["value"] = strings.Repeat("9", 20) }, "amount.value", "invalid_amount"},
		"value without asset":    {func(b map[string]any) { b["amount"] = map[string]any{"value": "5"} }, "amount.asset", "required"},
		"asset without value":    {func(b map[string]any) { delete(b["amount"].(map[string]any), "value") }, "amount.value", "required"},
		"bad timestamp":          {func(b map[string]any) { b["expires_at"] = "tomorrow" }, "expires_at", "invalid_timestamp"},
		"timestamp without zone": {func(b map[string]any) { b["expires_at"] = "2026-12-17T13:00:00" }, "expires_at", "invalid_timestamp"},
	}
	for name, c := range cases {
		body := e.validBody()
		c.edit(body)
		p := wantProblem(t, e.post(t, e.agentTok, "k-"+strings.ReplaceAll(name, " ", "-"), body), http.StatusUnprocessableEntity, "invalid-payment-intent")
		found := false
		for _, f := range p.Errors {
			found = found || (f.Field == c.field && f.Code == c.code)
		}
		if !found {
			t.Errorf("%s: want %s %s; got %v", name, c.field, c.code, p.Errors)
		}
	}
	if len(e.intents.intents) != 0 {
		t.Errorf("%d intents stored by invalid requests", len(e.intents.intents))
	}
}

func TestMissingFieldsAreReportedByTheEngine(t *testing.T) {
	e := newIntentEnv(t)
	p := wantProblem(t, e.post(t, e.agentTok, "k", map[string]any{}), http.StatusUnprocessableEntity, "invalid-payment-intent")
	fields := map[string]bool{}
	for _, f := range p.Errors {
		fields[f.Field] = true
	}
	for _, want := range []string{"amount", "destination", "expires_at", "payer.network", "payee.network"} {
		if !fields[want] {
			t.Errorf("an empty object did not report %s (got %v)", want, p.Errors)
		}
	}
}

func TestTheAgentComesFromTheCredentialNeverFromTheBody(t *testing.T) {
	e := newIntentEnv(t)
	body := e.validBody()
	body["agent_id"] = e.agentB.String()
	wantProblem(t, e.post(t, e.agentTok, "k", body), http.StatusBadRequest, "invalid-request")
	if len(e.intents.intents) != 0 {
		t.Error("an intent was created for an agent named in the body")
	}
	// Without the extra field the intent belongs to the credential's agent.
	got := decode[IntentResponse](t, e.post(t, e.tokenB, "k", e.validBody()))
	if got.AgentID != e.agentB.String() {
		t.Errorf("agent = %s; want the credential's agent", got.AgentID)
	}
}

func TestRequestBodyChecks(t *testing.T) {
	e := newIntentEnv(t)
	valid, _ := json.Marshal(e.validBody())
	hdr := func(ct string) map[string]string {
		h := map[string]string{"Idempotency-Key": "k"}
		if ct != "" {
			h["Content-Type"] = ct
		}
		return h
	}
	for name, c := range map[string]struct {
		ct   string
		body []byte
		want int
		slug string
	}{
		"no content type":      {"", valid, 415, "unsupported-media-type"},
		"form content type":    {"application/x-www-form-urlencoded", valid, 415, "unsupported-media-type"},
		"text content type":    {"text/plain", valid, 415, "unsupported-media-type"},
		"empty body":           {"application/json", nil, 400, "invalid-request"},
		"not json":             {"application/json", []byte("payer=1"), 400, "invalid-request"},
		"a json array":         {"application/json", []byte("[]"), 400, "invalid-request"},
		"null":                 {"application/json", []byte("null"), 422, "invalid-payment-intent"},
		"truncated json":       {"application/json", valid[:len(valid)-5], 400, "invalid-request"},
		"trailing document":    {"application/json", append(append([]byte{}, valid...), []byte(`{"a":1}`)...), 400, "invalid-request"},
		"trailing garbage":     {"application/json", append(append([]byte{}, valid...), []byte(" x")...), 400, "invalid-request"},
		"a number as a string": {"application/json", []byte(`{"amount":{"value":5,"asset":null}}`), 400, "invalid-request"},
		"decimals as a string": {"application/json", []byte(`{"destination":{"network":"stellar:testnet","id":"USDC","decimals":"7"}}`), 400, "invalid-request"},
		"fractional decimals":  {"application/json", []byte(`{"destination":{"network":"stellar:testnet","id":"USDC","decimals":7.5}}`), 400, "invalid-request"},
		"unknown field":        {"application/json", []byte(`{"unknown_field_xyz":1}`), 400, "invalid-request"},
		"too large":            {"application/json", append(append([]byte(`{"payer":{"address":"`), bytes.Repeat([]byte("a"), 20<<10)...), []byte(`"}}`)...), 413, "request-too-large"},
	} {
		r := e.do(t, http.MethodPost, "/v1/payment-intents", e.agentTok, hdr(c.ct), c.body)
		p := wantProblem(t, r, c.want, c.slug)
		if strings.Contains(p.Detail, "unknown_field_xyz") || strings.Contains(p.Detail, "payer=1") {
			t.Errorf("%s: the detail repeats the input: %q", name, p.Detail)
		}
	}
	// A charset parameter is fine.
	if r := e.do(t, http.MethodPost, "/v1/payment-intents", e.agentTok, hdr("application/json; charset=utf-8"), valid); r.StatusCode != http.StatusCreated {
		t.Errorf("charset: status %d: %s", r.StatusCode, r.Body)
	}
	if len(e.intents.intents) != 1 {
		t.Errorf("%d intents; want the one valid request", len(e.intents.intents))
	}
}

// Dependency failures are not the caller's fault: 500 with a fixed text, logged with the request
// id, and never with the store's message (which can hold anything).
func TestStoreFailuresAreInternalErrors(t *testing.T) {
	e := newIntentEnv(t)
	secret := "postgres://user:hunter2@db/orbitpay" //nolint:gosec // a fake DSN, to prove it is never sent
	e.intents.putErr = errors.New("connection to " + secret + " failed")
	r := e.post(t, e.agentTok, "k", e.validBody())
	wantProblem(t, r, http.StatusInternalServerError, "internal-error")
	if bytes.Contains(r.Body, []byte("hunter2")) || bytes.Contains(r.Body, []byte("postgres://")) {
		t.Error("the response leaks the store error")
	}
	if !strings.Contains(e.authEnv.logs.String(), "payment intent request failed") && !strings.Contains(e.logs.String(), "payment intent request failed") {
		t.Error("the failure was not logged")
	}
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Error("an error answer must not be cached")
	}

	e.intents.putErr = nil
	created := decode[IntentResponse](t, e.post(t, e.agentTok, "k2", e.validBody()))
	e.intents.getErr = errors.New("read failed")
	p := wantProblem(t, e.do(t, http.MethodGet, "/v1/payment-intents/"+created.ID, e.agentTok, nil, nil), http.StatusInternalServerError, "internal-error")
	if strings.Contains(p.Detail, "Idempotency-Key") {
		t.Errorf("a failed read mentions an Idempotency-Key: %q", p.Detail)
	}
}

func TestEveryAnswerHasARequestID(t *testing.T) {
	e := newIntentEnv(t)
	created := decode[IntentResponse](t, e.post(t, e.agentTok, "k", e.validBody()))
	for name, r := range map[string]result{
		"created":      e.post(t, e.agentTok, "k3", e.validBody()),
		"read":         e.do(t, http.MethodGet, "/v1/payment-intents/"+created.ID, e.agentTok, nil, nil),
		"not found":    e.do(t, http.MethodGet, "/v1/payment-intents/pi_x", e.agentTok, nil, nil),
		"unauthorised": e.do(t, http.MethodGet, "/v1/payment-intents/"+created.ID, "", nil, nil),
		"bad method":   e.do(t, http.MethodDelete, "/v1/payment-intents", e.agentTok, nil, nil),
	} {
		if r.Header.Get("X-Request-Id") == "" {
			t.Errorf("%s: no X-Request-Id", name)
		}
	}
	// A well-formed inbound id is propagated.
	r := e.do(t, http.MethodGet, "/v1/payment-intents/"+created.ID, e.agentTok, map[string]string{"X-Request-Id": "trace-123"}, nil)
	if r.Header.Get("X-Request-Id") != "trace-123" {
		t.Errorf("X-Request-Id = %q", r.Header.Get("X-Request-Id"))
	}
}

// The credential still never reaches the log or a response through these routes.
func TestNoCredentialLeaksThroughIntentRoutes(t *testing.T) {
	e := newIntentEnv(t)
	secret := e.agentTok[len(e.agentTok)-43:]
	e.post(t, e.agentTok, "k", e.validBody())
	e.do(t, http.MethodGet, "/v1/payment-intents/pi_x", e.agentTok, nil, nil)
	r := e.do(t, http.MethodGet, "/v1/payment-intents/"+e.agentTok, "", nil, nil)
	wantProblem(t, r, http.StatusBadRequest, "credential-in-url")
	for _, haystack := range []string{e.logs.String(), e.authEnv.logs.String(), string(r.Body)} {
		if strings.Contains(haystack, secret) {
			t.Error("a credential leaked")
		}
	}
}

func TestRoutesRefuseMisconfiguration(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	defer func() {
		if recover() == nil {
			t.Error("PaymentIntentRoutes did not panic on a nil service")
		}
	}()
	PaymentIntentRoutes(log, nil, nil)
}

// Concurrent creates with one key give one intent and the same answer.
func TestConcurrentCreatesWithOneKeyMakeOneIntent(t *testing.T) {
	e := newIntentEnv(t)
	const n = 20
	ids := make(chan string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := e.post(t, e.agentTok, "same-key", e.validBody())
			if r.StatusCode != http.StatusCreated && r.StatusCode != http.StatusOK {
				t.Errorf("status %d: %s", r.StatusCode, r.Body)
				return
			}
			ids <- decode[IntentResponse](t, r).ID
		}()
	}
	wg.Wait()
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 || len(e.intents.intents) != 1 {
		t.Errorf("%d distinct ids, %d stored; want 1", len(seen), len(e.intents.intents))
	}
}

// Keys the HTTP client refuses to send are checked on the parsed request.
func TestIdempotencyKeyHeaderParsing(t *testing.T) {
	for key, ok := range map[string]bool{
		"abc": true, "a-b_c.d:1": true, "~!": true, strings.Repeat("k", 255): true,
		"": false, "a\x01b": false, "a\x7fb": false, "a\tb": false, "chave-\u00e9": false, strings.Repeat("k", 256): false,
	} {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		if key != "" {
			req.Header["Idempotency-Key"] = []string{key}
		}
		_, err := idempotencyKey(req)
		if (err == nil) != ok {
			t.Errorf("idempotencyKey(%.12q) error = %v; want ok=%v", key, err, ok)
		}
		if err != nil && key != "" && strings.Contains(err.Error(), key) {
			t.Errorf("the error repeats the key")
		}
	}
}

// revokedTok issues a credential for the agent and revokes it.
func (e *authEnv) revokedTok(t *testing.T) string {
	t.Helper()
	got, err := e.issuer.Issue(context.Background(), access.ScopeAgent, e.agent)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.issuer.Revoke(context.Background(), got.Credential.ID); err != nil {
		t.Fatal(err)
	}
	return got.Token.Reveal()
}

// Times are UTC on the wire whatever zone the clock is in.
func TestTimesAreUTCWhateverTheClocksZone(t *testing.T) {
	e := newIntentEnv(t)
	zone := time.FixedZone("UTC-3", -3*3600)
	e.clock.Set(time.Date(2026, 12, 17, 9, 0, 0, 0, zone)) // 12:00 UTC
	r := e.post(t, e.agentTok, "tz", e.validBody())
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("status %d: %s", r.StatusCode, r.Body)
	}
	got := decode[IntentResponse](t, r)
	for name, v := range map[string]string{"created_at": got.CreatedAt, "updated_at": got.UpdatedAt, "expires_at": got.ExpiresAt} {
		if !strings.HasSuffix(v, "Z") {
			t.Errorf("%s = %q; want UTC (a Z suffix)", name, v)
		}
	}
	if got.CreatedAt != "2026-12-17T12:00:00Z" {
		t.Errorf("created_at = %q", got.CreatedAt)
	}
}

// Names are matched exactly, as the contract says: encoding/json alone would read "PAYER" as
// "payer".
func TestFieldNamesAreMatchedExactly(t *testing.T) {
	e := newIntentEnv(t)
	rename := func(m map[string]any, from, to string) { m[to] = m[from]; delete(m, from) }
	for name, mutate := range map[string]func(map[string]any){
		"top level":  func(b map[string]any) { rename(b, "payer", "PAYER") },
		"mixed case": func(b map[string]any) { rename(b, "expires_at", "Expires_At") },
		"nested":     func(b map[string]any) { rename(b["amount"].(map[string]any), "value", "Value") },
		"deeply nested": func(b map[string]any) {
			rename(b["amount"].(map[string]any)["asset"].(map[string]any), "decimals", "DECIMALS")
		},
		"alongside exact": func(b map[string]any) { b["EXPIRES_AT"] = b["expires_at"] },
	} {
		body := e.validBody()
		mutate(body)
		p := wantProblem(t, e.post(t, e.agentTok, "case-"+strings.ReplaceAll(name, " ", "-"), body), http.StatusBadRequest, "invalid-request")
		if strings.Contains(p.Detail, "PAYER") || strings.Contains(p.Detail, "Value") {
			t.Errorf("%s: the detail repeats the input: %q", name, p.Detail)
		}
	}
	// An empty reference is a documented field and is fine.
	body := e.validBody()
	body["protocol"] = map[string]any{"kind": "direct", "reference": ""}
	if r := e.post(t, e.agentTok, "empty-ref", body); r.StatusCode != http.StatusCreated {
		t.Errorf("an empty reference: %d %s", r.StatusCode, r.Body)
	}
}

// No problem answer may be kept by a cache: not only the ones that carry an intent.
func TestEveryProblemIsNotCacheable(t *testing.T) {
	e := newIntentEnv(t)
	valid, _ := json.Marshal(e.validBody())
	h := map[string]string{"Content-Type": "application/json", "Idempotency-Key": "nc-1"}
	created := decode[IntentResponse](t, e.post(t, e.agentTok, "nc-0", e.validBody()))
	for name, r := range map[string]result{
		"400 key missing": e.do(t, http.MethodPost, "/v1/payment-intents", e.agentTok, map[string]string{"Content-Type": "application/json"}, valid),
		"401":             e.do(t, http.MethodGet, "/v1/payment-intents/"+created.ID, "", nil, nil),
		"404 unknown":     e.do(t, http.MethodGet, "/v1/payment-intents/pi_x", e.agentTok, nil, nil),
		"404 other agent": e.do(t, http.MethodGet, "/v1/payment-intents/"+created.ID, e.tokenB, nil, nil),
		"405":             e.do(t, http.MethodDelete, "/v1/payment-intents", e.agentTok, nil, nil),
		"409": func() result {
			other := e.validBody()
			other["amount"].(map[string]any)["value"] = "1"
			e.post(t, e.agentTok, "nc-9", e.validBody())
			return e.post(t, e.agentTok, "nc-9", other)
		}(),
		"415": e.do(t, http.MethodPost, "/v1/payment-intents", e.agentTok, map[string]string{"Content-Type": "text/plain", "Idempotency-Key": "nc-2"}, valid),
		"422": e.do(t, http.MethodPost, "/v1/payment-intents", e.agentTok, h, []byte(`{}`)),
	} {
		if r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control = %q", name, r.Header.Get("Cache-Control"))
		}
	}
}
