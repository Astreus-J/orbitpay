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

	"github.com/Astreus-J/orbitpay/services/access"
	"github.com/Astreus-J/orbitpay/services/kernel"
)

// credStore is an in-memory access.Reader and access.Writer.
type credStore struct {
	mu   sync.Mutex
	rows map[kernel.ID]access.Credential
	err  error
}

func (s *credStore) FindCredential(_ context.Context, id kernel.ID) (access.Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return access.Credential{}, s.err
	}
	c, ok := s.rows[id]
	if !ok {
		return access.Credential{}, access.ErrCredentialNotFound
	}
	return c, nil
}

func (s *credStore) CreateCredential(_ context.Context, c access.Credential) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[c.ID] = c
	return nil
}

func (s *credStore) RevokeCredential(_ context.Context, id kernel.ID, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.rows[id]
	c.RevokedAt = at
	s.rows[id] = c
	return nil
}

type authEnv struct {
	store    *credStore
	issuer   *access.Issuer
	auth     *access.Authenticator
	logs     *bytes.Buffer
	srv      *httptest.Server
	seen     func() (access.Principal, bool)
	agentTok string
	apprTok  string
	agentCID kernel.ID
	agent    kernel.ID
}

// newAuthEnv serves the real handler chain (New) plus two protected routes: /agent-only needs the
// agent scope, /approver-only the approver scope.
func newAuthEnv(t *testing.T) *authEnv {
	t.Helper()
	e := &authEnv{store: &credStore{rows: map[kernel.ID]access.Credential{}}, logs: &bytes.Buffer{}}
	key := bytes.Repeat([]byte{3}, 32)
	pepper, err := access.NewPepper(key)
	if err != nil {
		t.Fatal(err)
	}
	clock := kernel.NewFakeClock(time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC))
	if e.issuer, err = access.NewIssuer(e.store, pepper, clock, kernel.RandomIDs{}, nil); err != nil {
		t.Fatal(err)
	}
	if e.auth, err = access.NewAuthenticator(e.store, pepper); err != nil {
		t.Fatal(err)
	}
	e.agent, _ = kernel.RandomIDs{}.NewID(kernel.PrefixAgent)
	a, err := e.issuer.Issue(context.Background(), access.ScopeAgent, e.agent)
	if err != nil {
		t.Fatal(err)
	}
	approver, _ := kernel.RandomIDs{}.NewID(kernel.PrefixApprover)
	b, err := e.issuer.Issue(context.Background(), access.ScopeApprover, approver)
	if err != nil {
		t.Fatal(err)
	}
	e.agentTok, e.apprTok, e.agentCID = a.Token.Reveal(), b.Token.Reveal(), a.Credential.ID

	log := slog.New(slog.NewJSONHandler(e.logs, nil))
	var mu sync.Mutex
	var last access.Principal
	var lastOK bool
	e.seen = func() (access.Principal, bool) { mu.Lock(); defer mu.Unlock(); return last, lastOK }
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, has := PrincipalFrom(r.Context())
		mu.Lock()
		last, lastOK = p, has
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	e.srv = httptest.NewServer(New(log, "test", "testnet",
		WithRoute("GET /agent-only", RequireScope(log, e.auth, access.ScopeAgent, ok)),
		WithRoute("GET /approver-only", RequireScope(log, e.auth, access.ScopeApprover, ok)),
	))
	t.Cleanup(e.srv.Close)
	return e
}

func problemType(t *testing.T, r result) string {
	t.Helper()
	var p struct {
		Type   string `json:"type"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(r.Body, &p); err != nil {
		t.Fatalf("body is not a problem: %q", r.Body)
	}
	return strings.TrimPrefix(p.Type, "urn:orbitpay:problem:")
}

func bearerHeader(tok string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + tok}
}

func TestAuthorizationHeaderAuthenticates(t *testing.T) {
	e := newAuthEnv(t)
	for _, h := range []string{"Bearer " + e.agentTok, "bearer " + e.agentTok, "BEARER " + e.agentTok} {
		r := get(t, e.srv.URL+"/agent-only", map[string]string{"Authorization": h})
		if r.StatusCode != http.StatusNoContent {
			t.Errorf("%.12s...: status %d, body %s", h, r.StatusCode, r.Body)
		}
	}
	p, ok := e.seen()
	if !ok || p.Scope() != access.ScopeAgent || p.CredentialID() != e.agentCID {
		t.Errorf("handler saw %+v ok=%v", p, ok)
	}
	if agent, isAgent := p.Agent(); !isAgent || agent != e.agent {
		t.Error("the principal is not the agent the credential was issued to")
	}
	if _, has := PrincipalFrom(context.Background()); has {
		t.Error("a bare context has no principal")
	}
}

func TestRefusedCredentials(t *testing.T) {
	e := newAuthEnv(t)
	good := e.agentTok
	wrongSecret := good[:len(good)-43] + strings.Repeat("A", 43)
	unknown := "opk_" + strings.Repeat("b", 25) + "a_" + good[len(good)-43:]

	cases := map[string]map[string]string{
		"no header":         nil,
		"empty header":      {"Authorization": ""},
		"wrong secret":      bearerHeader(wrongSecret),
		"unknown id":        bearerHeader(unknown),
		"malformed":         bearerHeader("opk_nope"),
		"garbage":           bearerHeader("not-a-credential"),
		"bare token":        {"Authorization": good},
		"Basic scheme":      {"Authorization": "Basic " + good},
		"token scheme":      {"Authorization": "Token " + good},
		"two spaces":        {"Authorization": "Bearer  " + good},
		"scheme only":       {"Authorization": "Bearer"},
		"scheme and space":  {"Authorization": "Bearer "},
		"credential header": {"X-Api-Key": good},
		"cookie":            {"Cookie": "token=" + good},
	}
	for name, hdr := range cases {
		r := get(t, e.srv.URL+"/agent-only", hdr)
		if r.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: status %d; want 401", name, r.StatusCode)
			continue
		}
		if !strings.HasPrefix(r.Header.Get("WWW-Authenticate"), "Bearer") || r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: challenge %q, cache-control %q", name, r.Header.Get("WWW-Authenticate"), r.Header.Get("Cache-Control"))
		}
		if bytes.Contains(r.Body, []byte(good[len(good)-43:])) || bytes.Contains(r.Body, []byte(wrongSecret[len(wrongSecret)-43:])) {
			t.Errorf("%s: the response repeats a credential: %s", name, r.Body)
		}
	}
	// A missing credential is told apart from a bad one; a bad one never says why.
	if got := problemType(t, get(t, e.srv.URL+"/agent-only", nil)); got != "authentication-required" {
		t.Errorf("missing: %s", got)
	}
	a := problemType(t, get(t, e.srv.URL+"/agent-only", bearerHeader(wrongSecret)))
	b := problemType(t, get(t, e.srv.URL+"/agent-only", bearerHeader(unknown)))
	if a != "invalid-credential" || a != b {
		t.Errorf("wrong secret %q and unknown id %q must both be invalid-credential", a, b)
	}
	// Two Authorization headers are refused even if one is valid: which one counts is ambiguous.
	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/agent-only", nil)
	req.Header.Add("Authorization", "Bearer "+good)
	req.Header.Add("Authorization", "Bearer "+good)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("two Authorization headers: status %d", resp.StatusCode)
	}
}

func TestRevokedCredentialIsRefused(t *testing.T) {
	e := newAuthEnv(t)
	if r := get(t, e.srv.URL+"/agent-only", bearerHeader(e.agentTok)); r.StatusCode != http.StatusNoContent {
		t.Fatalf("before revocation: %d", r.StatusCode)
	}
	if err := e.issuer.Revoke(context.Background(), e.agentCID); err != nil {
		t.Fatal(err)
	}
	r := get(t, e.srv.URL+"/agent-only", bearerHeader(e.agentTok))
	if r.StatusCode != http.StatusUnauthorized || problemType(t, r) != "credential-revoked" {
		t.Errorf("after revocation: %d %s", r.StatusCode, r.Body)
	}
	if !strings.Contains(r.Header.Get("WWW-Authenticate"), `error="invalid_token"`) {
		t.Errorf("challenge = %q", r.Header.Get("WWW-Authenticate"))
	}
}

func TestScopesAreSeparate(t *testing.T) {
	e := newAuthEnv(t)
	for name, c := range map[string]struct {
		path, tok string
		want      int
	}{
		"agent on agent route":       {"/agent-only", e.agentTok, http.StatusNoContent},
		"approver on approver route": {"/approver-only", e.apprTok, http.StatusNoContent},
		"agent on approver route":    {"/approver-only", e.agentTok, http.StatusForbidden},
		"approver on agent route":    {"/agent-only", e.apprTok, http.StatusForbidden},
	} {
		r := get(t, e.srv.URL+c.path, bearerHeader(c.tok))
		if r.StatusCode != c.want {
			t.Errorf("%s: status %d; want %d (%s)", name, r.StatusCode, c.want, r.Body)
		}
		if c.want == http.StatusForbidden && problemType(t, r) != "insufficient-scope" {
			t.Errorf("%s: problem %q", name, problemType(t, r))
		}
	}
}

// A store outage is a 503, not a 401: a client must not conclude its credential is bad.
func TestStoreOutageIsNotUnauthorized(t *testing.T) {
	e := newAuthEnv(t)
	e.store.err = errors.New("connection refused: postgres://orbitpay:hunter2@db")
	r := get(t, e.srv.URL+"/agent-only", bearerHeader(e.agentTok))
	if r.StatusCode != http.StatusServiceUnavailable || problemType(t, r) != "authentication-unavailable" || r.Header.Get("Retry-After") == "" {
		t.Errorf("status %d %s", r.StatusCode, r.Body)
	}
	if bytes.Contains(r.Body, []byte("hunter2")) {
		t.Error("the response leaks the store error")
	}
	if bytes.Contains(e.logs.Bytes(), []byte(e.agentTok[len(e.agentTok)-43:])) {
		t.Error("the log leaks the credential")
	}
}

// A credential in the URL is refused, whatever the header says, and appears in no log line and
// no response.
func TestCredentialInURLIsRefusedAndNeverLogged(t *testing.T) {
	e := newAuthEnv(t)
	tok := e.agentTok
	secret := tok[len(tok)-43:]
	esc := strings.ReplaceAll(tok, "_", "%5F")
	double := strings.ReplaceAll(strings.ReplaceAll(tok, "_", "%255F"), "opk", "%256Fpk")

	badURLs := map[string]string{ //nolint:gosec // G101: parameter names that carry credentials in other APIs; the values are built from a throwaway test credential
		"query access_token":      "/agent-only?access_token=" + tok,
		"query api_key":           "/agent-only?api_key=" + tok,
		"query any name":          "/agent-only?whatever=" + tok,
		"query, key only":         "/agent-only?" + tok,
		"query, percent-encoded":  "/agent-only?x=" + esc,
		"query, double-encoded":   "/agent-only?x=" + double,
		"query, upper-case":       "/agent-only?x=" + strings.ToUpper(tok),
		"query, plus-joined":      "/agent-only?x=a+" + tok,
		"query, parameter name":   "/agent-only?" + tok + "=1",
		"query credential name":   "/agent-only?credential=not-even-ours",
		"query bearer name":       "/agent-only?Bearer=x",
		"query, semicolon":        "/agent-only?a=1;b=" + tok,
		"path segment":            "/agent-only/" + tok,
		"path, other route":       "/v1/payment-intents/" + tok,
		"path, encoded":           "/v1/" + esc,
		"on a route that is none": "/nothing/here/" + tok,
		"path, double-encoded":    "/x/" + double,
		"path, triple-encoded":    "/x/" + strings.ReplaceAll(strings.ReplaceAll(double, "%25", "%2525"), "%6F", "%256F"),
		"path, marker only 2x":    "/x/%256Fpk_" + tok[4:],
		"query, triple-encoded":   "/x?v=" + strings.ReplaceAll(strings.ReplaceAll(tok, "o", "%25256F"), "_", "%25255F"),
	}
	for name, u := range badURLs {
		for _, hdr := range []map[string]string{nil, bearerHeader(tok)} {
			e.logs.Reset()
			r := get(t, e.srv.URL+u, hdr)
			if r.StatusCode != http.StatusBadRequest {
				t.Errorf("%s (header %v): status %d; want 400", name, hdr != nil, r.StatusCode)
			}
			if problemType(t, r) != "credential-in-url" {
				t.Errorf("%s: problem %q", name, problemType(t, r))
			}
			for where, haystack := range map[string]string{"body": string(r.Body), "headers": headersText(r.Header), "log": e.logs.String()} {
				if strings.Contains(haystack, secret) || strings.Contains(haystack, tok) {
					t.Errorf("%s (header %v): the %s contains the credential: %.200s", name, hdr != nil, where, haystack)
				}
			}
			if _, ok := e.seen(); ok && r.StatusCode == http.StatusNoContent {
				t.Errorf("%s: the handler ran", name)
			}
		}
	}
	// The same URL without a credential in it is fine.
	if r := get(t, e.srv.URL+"/agent-only?limit=10&cursor=abc", bearerHeader(tok)); r.StatusCode != http.StatusNoContent {
		t.Errorf("an ordinary query: status %d: %s", r.StatusCode, r.Body)
	}
}

func headersText(h http.Header) string {
	var b strings.Builder
	for k, v := range h {
		b.WriteString(k + ": " + strings.Join(v, ",") + "\n")
	}
	return b.String()
}

// A well-formed request line with the credential in the path is the one case where the access log
// would see it: the path is logged, so it must be redacted even for a response that is not a 400.
func TestAccessLogRedactsCredentialLikePaths(t *testing.T) {
	for in, want := range map[string]string{
		"/v1/x":                               "/v1/x",
		"/a/opk_abc_DEF-ghi/b":                "/a/opk_[redacted]/b",
		"/a/OPK_abc":                          "/a/opk_[redacted]",
		"/opk_aaaaaaaaaaaaaaaaaaaaaaaaaa_xyz": "/opk_[redacted]",
	} {
		if got := logPath(in); got != want {
			t.Errorf("logPath(%q) = %q; want %q", in, got, want)
		}
	}
}

// A credential smuggled in as a request id is not echoed or logged. Ids are capped at 64
// characters, so what fits is a credential's first 64: its id and most of its secret.
func TestCredentialAsRequestIDIsNotEchoed(t *testing.T) {
	e := newAuthEnv(t)
	e.logs.Reset()
	partial := e.agentTok[:64]
	r := get(t, e.srv.URL+"/healthz", map[string]string{"X-Request-Id": partial})
	if strings.Contains(headersText(r.Header), partial[30:]) || strings.Contains(e.logs.String(), partial[30:]) {
		t.Error("part of a credential was echoed or logged through the request id")
	}
	if r.Header.Get("X-Request-Id") == "" {
		t.Error("a replacement request id was expected")
	}
}

// Token values never leave through the handlers' errors either: drive every refusal once more
// with a recognisable credential and scan everything the server wrote.
func TestNoRefusalLeaksTheCredential(t *testing.T) {
	e := newAuthEnv(t)
	secret := e.agentTok[len(e.agentTok)-43:]
	_ = e.issuer.Revoke(context.Background(), e.agentCID)
	e.store.err = nil
	for _, hdr := range []map[string]string{bearerHeader(e.agentTok), bearerHeader(e.apprTok), bearerHeader(e.agentTok + "x")} {
		for _, p := range []string{"/agent-only", "/approver-only"} {
			r := get(t, e.srv.URL+p, hdr)
			_, _ = io.Discard.Write(r.Body)
			if strings.Contains(string(r.Body), secret) || strings.Contains(headersText(r.Header), secret) {
				t.Errorf("%s: response leaks a credential", p)
			}
		}
	}
	if strings.Contains(e.logs.String(), secret) || strings.Contains(e.logs.String(), e.apprTok[len(e.apprTok)-43:]) {
		t.Errorf("the log leaks a credential: %s", e.logs)
	}
}

// Values that only happen to contain the four characters "opk_" are not credentials: base64url
// text can, and a client must not be refused for it.
func TestLookalikeValuesAreNotRefused(t *testing.T) {
	e := newAuthEnv(t)
	for name, u := range map[string]string{ //nolint:gosec // G101: look-alike values, not credentials
		"a cursor containing opk_":        "/agent-only?cursor=AAAAopk_BBBBBBBBBBBB",
		"a short credential-like prefix":  "/agent-only?cursor=opk_abc",
		"opk_ followed by 25 base32":      "/agent-only?cursor=opk_" + strings.Repeat("a", 25) + "_",
		"opk_ in a path segment":          "/agent-only/opk_abc/x",
		"upper-case opk_ in a query name": "/agent-only?OPK_x=1",
	} {
		r := get(t, e.srv.URL+u, bearerHeader(e.agentTok))
		if r.StatusCode == http.StatusBadRequest {
			t.Errorf("%s: refused as a credential in the URL", name)
		}
	}
	// What is not routed is still not logged as a credential.
	e.logs.Reset()
	get(t, e.srv.URL+"/nothing/opk_abc_xyz", nil)
	if strings.Contains(e.logs.String(), "abc_xyz") {
		t.Errorf("a credential-like path was logged: %s", e.logs)
	}
}

func TestLogPathWithholdsEncodedCredentials(t *testing.T) {
	for in, redacted := range map[string]bool{
		"/x/%6Fpk_aaaaaaaaaaaaaaaaaaaaaaaaaa_SECRET":        true,
		"/x/%256Fpk_aaaaaaaaaaaaaaaaaaaaaaaaaa_SECRET":      true,
		"/x/%25256Fpk_aaaaaaaaaaaaaaaaaaaaaaaaaa_SECRET":    true,
		"/v1/payment-intents/pi_aaaaaaaaaaaaaaaaaaaaaaaaaa": false,
		"/100%25/done": false,
	} {
		got := logPath(in)
		if redacted && (strings.Contains(got, "SECRET") || strings.Contains(got, "aaaaaaaaaaaaaaaaaaaaaaaaaa")) {
			t.Errorf("logPath(%q) = %q: the credential survived", in, got)
		}
		if !redacted && got != in {
			t.Errorf("logPath(%q) = %q; want it unchanged", in, got)
		}
	}
}

// ctxStore fails the way a store does when the caller has gone away.
type ctxAuth struct{ err error }

func (c ctxAuth) Authenticate(context.Context, string) (access.Principal, error) {
	return access.Principal{}, c.err
}

func TestCancelledCallerIsNotAnOutage(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	h := RequireScope(log, ctxAuth{context.Canceled}, access.ScopeAgent, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the handler ran")
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/x", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer opk_aaaaaaaaaaaaaaaaaaaaaaaaaa_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable || logs.Len() != 0 {
		t.Errorf("status %d, log %q; want a quiet 503", w.Code, logs.String())
	}

	// A real outage with a live caller is still logged.
	h = RequireScope(log, ctxAuth{errors.New("db down")}, access.ScopeAgent, http.NotFoundHandler())
	req = httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", "Bearer opk_aaaaaaaaaaaaaaaaaaaaaaaaaa_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if !strings.Contains(logs.String(), "authentication unavailable") {
		t.Error("a real outage was not logged")
	}
}

func TestRequireScopeRefusesMisconfiguration(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	e := newAuthEnv(t)
	next := http.NotFoundHandler()
	for name, build := range map[string]func(){
		"nil logger":        func() { RequireScope(nil, e.auth, access.ScopeAgent, next) },
		"nil authenticator": func() { RequireScope(log, nil, access.ScopeAgent, next) },
		"nil handler":       func() { RequireScope(log, e.auth, access.ScopeAgent, nil) },
		"unknown scope":     func() { RequireScope(log, e.auth, access.Scope("admin"), next) },
		"empty scope":       func() { RequireScope(log, e.auth, access.Scope(""), next) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: RequireScope did not panic", name)
				}
			}()
			build()
		}()
	}
}
