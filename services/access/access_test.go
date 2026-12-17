package access

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

// memStore is an in-memory Reader and Writer with error injection.
type memStore struct {
	mu      sync.Mutex
	byID    map[kernel.ID]Credential
	findErr error
	failPut error
	finds   int
}

func newMemStore() *memStore { return &memStore{byID: map[kernel.ID]Credential{}} }

func (s *memStore) FindCredential(_ context.Context, id kernel.ID) (Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finds++
	if s.findErr != nil {
		return Credential{}, s.findErr
	}
	c, ok := s.byID[id]
	if !ok {
		return Credential{}, ErrCredentialNotFound
	}
	return c, nil
}

func (s *memStore) CreateCredential(_ context.Context, c Credential) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failPut != nil {
		return s.failPut
	}
	if _, ok := s.byID[c.ID]; ok {
		return ErrCredentialExists
	}
	s.byID[c.ID] = c
	return nil
}

func (s *memStore) RevokeCredential(_ context.Context, id kernel.ID, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.byID[id]
	if !ok {
		return ErrCredentialNotFound
	}
	if c.Revoked() {
		return ErrCredentialRevoked
	}
	c.RevokedAt = at
	s.byID[id] = c
	return nil
}

func mustID(t testing.TB, p kernel.Prefix, body string) kernel.ID {
	t.Helper()
	id, err := kernel.ParseID(p, string(p)+"_"+body)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func testPepper(t testing.TB) Pepper {
	t.Helper()
	key := make([]byte, 32)
	for n := range key {
		key[n] = byte(n + 1)
	}
	p, err := NewPepper(key)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

type env struct {
	t      *testing.T
	store  *memStore
	pepper Pepper
	clock  *kernel.FakeClock
	issuer *Issuer
	auth   *Authenticator
	agent  kernel.ID
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, store: newMemStore(), pepper: testPepper(t), clock: kernel.NewFakeClock(time.Date(2026, 12, 17, 12, 0, 0, 123456789, time.UTC))}
	var err error
	if e.issuer, err = NewIssuer(e.store, e.pepper, e.clock, kernel.RandomIDs{}, nil); err != nil {
		t.Fatal(err)
	}
	if e.auth, err = NewAuthenticator(e.store, e.pepper); err != nil {
		t.Fatal(err)
	}
	e.agent, err = kernel.RandomIDs{}.NewID(kernel.PrefixAgent)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) issueAgent() Issued {
	e.t.Helper()
	got, err := e.issuer.Issue(context.Background(), ScopeAgent, e.agent)
	if err != nil {
		e.t.Fatal(err)
	}
	return got
}

func TestParseScope(t *testing.T) {
	for _, ok := range []Scope{ScopeAgent, ScopeApprover} {
		if got, err := ParseScope(string(ok)); err != nil || got != ok {
			t.Errorf("ParseScope(%q) = %q, %v", ok, got, err)
		}
	}
	for _, bad := range []string{"", "admin", "Agent", "agent ", "agent,approver", "*"} {
		if _, err := ParseScope(bad); err == nil {
			t.Errorf("ParseScope(%q) must fail", bad)
		}
	}
}

// The token layout and the keyed hash are contracts (stored hashes are checked against them for as
// long as credentials live): this vector was computed outside the Go code (Python's hmac and
// base64) and must never change silently.
type fixedIDs struct{ id kernel.ID }

func (g fixedIDs) NewID(kernel.Prefix) (kernel.ID, error) { return g.id, nil }

func TestTokenAndHashVector(t *testing.T) {
	store := newMemStore()
	id := mustID(t, kernel.PrefixCredential, strings.Repeat("a", 26))
	secret := make([]byte, 32)
	for n := range secret {
		secret[n] = byte(n)
	}
	issuer, err := NewIssuer(store, testPepper(t), kernel.NewFakeClock(time.Now()), fixedIDs{id}, bytes.NewReader(secret))
	if err != nil {
		t.Fatal(err)
	}
	subject, _ := kernel.RandomIDs{}.NewID(kernel.PrefixAgent)
	got, err := issuer.Issue(context.Background(), ScopeAgent, subject)
	if err != nil {
		t.Fatal(err)
	}
	const wantToken = "opk_aaaaaaaaaaaaaaaaaaaaaaaaaa_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	const wantHash = "d9aee79221901ddd836bd6b605c2c23c6a1ef96362dd8558157c442cd23dd686"
	if got.Token.Reveal() != wantToken {
		t.Errorf("token = %q; want %q", got.Token.Reveal(), wantToken)
	}
	if got.Credential.VerifierHash.Hex() != wantHash {
		t.Errorf("hash = %s; want %s", got.Credential.VerifierHash.Hex(), wantHash)
	}
	if strings.Contains(got.Credential.VerifierHash.Hex(), wantToken[len(wantToken)-43:]) {
		t.Error("the stored hash contains the secret")
	}
}

func TestIssueAndAuthenticate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	issued := e.issueAgent()
	if issued.Credential.Scope != ScopeAgent || issued.Credential.Subject != e.agent || issued.Credential.Revoked() {
		t.Errorf("credential = %+v", issued.Credential)
	}
	if !issued.Credential.CreatedAt.Equal(e.clock.Now().Truncate(time.Microsecond)) {
		t.Errorf("created at %v; want the clock's time at microsecond precision", issued.Credential.CreatedAt)
	}
	p, err := e.auth.Authenticate(ctx, issued.Token.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	if agent, ok := p.Agent(); !ok || agent != e.agent || p.Scope() != ScopeAgent || p.CredentialID() != issued.Credential.ID || p.IsZero() {
		t.Errorf("principal = %+v", p)
	}

	// An approver credential is a different scope with a different kind of subject.
	approver := mustID(t, kernel.PrefixApprover, strings.Repeat("a", 26))
	a, err := e.issuer.Issue(ctx, ScopeApprover, approver)
	if err != nil {
		t.Fatal(err)
	}
	ap, err := e.auth.Authenticate(ctx, a.Token.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ap.Agent(); ok || ap.Scope() != ScopeApprover || ap.Subject() != approver {
		t.Errorf("an approver is not an agent: principal %+v", ap)
	}
	if _, ok := (Principal{}).Agent(); ok || !(Principal{}).IsZero() {
		t.Error("the zero principal is nobody")
	}

	// Two credentials are never the same, and the secret comes from the random source.
	if b := e.issueAgent(); b.Token.Reveal() == issued.Token.Reveal() || b.Credential.ID == issued.Credential.ID {
		t.Error("two issued credentials are equal")
	}
}

func TestIssueRefusesWhatItShouldNot(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	approver := mustID(t, kernel.PrefixApprover, strings.Repeat("a", 26))
	intent, _ := kernel.RandomIDs{}.NewID(kernel.PrefixPaymentIntent)
	for name, c := range map[string]struct {
		scope   Scope
		subject kernel.ID
	}{
		"agent scope, approver subject": {ScopeAgent, approver},
		"approver scope, agent subject": {ScopeApprover, e.agent},
		"an intent id as subject":       {ScopeAgent, intent},
		"zero subject":                  {ScopeAgent, kernel.ID{}},
		"unknown scope":                 {Scope("admin"), e.agent},
		"empty scope":                   {Scope(""), e.agent},
	} {
		if got, err := e.issuer.Issue(ctx, c.scope, c.subject); err == nil || !got.Token.IsZero() {
			t.Errorf("%s: Issue = %v, %v; want an error and no token", name, got.Credential.ID, err)
		}
	}
	if len(e.store.byID) != 0 {
		t.Errorf("%d credentials stored by refused calls", len(e.store.byID))
	}
}

// If the credential cannot be stored, no token comes back: a credential that was shown exists.
func TestIssueFailuresShowNothing(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	boom := errors.New("boom")

	e.store.failPut = boom
	if got, err := e.issuer.Issue(ctx, ScopeAgent, e.agent); !errors.Is(err, boom) || !got.Token.IsZero() {
		t.Errorf("store failure: token zero %v, err %v", got.Token.IsZero(), err)
	}
	e.store.failPut = nil

	failing, _ := NewIssuer(e.store, e.pepper, e.clock, kernel.RandomIDs{}, errReader{boom})
	if got, err := failing.Issue(ctx, ScopeAgent, e.agent); !errors.Is(err, boom) || !got.Token.IsZero() {
		t.Errorf("random failure: token zero %v, err %v", got.Token.IsZero(), err)
	}
	short, _ := NewIssuer(e.store, e.pepper, e.clock, kernel.RandomIDs{}, bytes.NewReader(make([]byte, 31)))
	if _, err := short.Issue(ctx, ScopeAgent, e.agent); err == nil {
		t.Error("a short read must fail")
	}
	zeros, _ := NewIssuer(e.store, e.pepper, e.clock, kernel.RandomIDs{}, bytes.NewReader(make([]byte, 32)))
	if got, err := zeros.Issue(ctx, ScopeAgent, e.agent); err == nil || !got.Token.IsZero() {
		t.Error("a source of zeros must be refused")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := e.issuer.Issue(cancelled, ScopeAgent, e.agent); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled context: err = %v", err)
	}
	if len(e.store.byID) != 0 {
		t.Errorf("%d credentials stored by failed calls", len(e.store.byID))
	}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func TestAuthenticateRefusals(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	good := e.issueAgent()
	tok := good.Token.Reveal()
	secret := tok[len(tok)-43:]
	body := tok[4:30]

	otherSecret := strings.Repeat("A", 42) + "A"
	unknownID := "opk_" + strings.Repeat("b", 25) + "a_" + secret

	malformed := map[string]string{
		"empty":                    "",
		"only the prefix":          "opk_",
		"too short":                tok[:len(tok)-1],
		"too long":                 tok + "A",
		"trailing newline":         tok + "\n",
		"leading space":            " " + tok,
		"a Bearer prefix":          "Bearer " + tok,
		"wrong prefix":             "xpk_" + tok[4:],
		"upper-case id":            "opk_" + strings.ToUpper(body) + "_" + secret,
		"no separator":             "opk_" + body + "-" + secret,
		"padding in the secret":    tok[:len(tok)-1] + "=",
		"a space in the secret":    tok[:len(tok)-1] + " ",
		"a character outside b64u": tok[:len(tok)-1] + "+",
		"non-canonical last char":  tok[:len(tok)-1] + "B", // two bits too many for 32 bytes
		"an id with non-base32":    "opk_" + strings.Repeat("1", 26) + "_" + secret,
		"a nul byte":               tok[:10] + "\x00" + tok[11:],
		"multi-byte characters":    strings.Repeat("é", 37),
	}
	for name, s := range malformed {
		_, err := e.auth.Authenticate(ctx, s)
		if !errors.Is(err, ErrInvalidCredential) || !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%s: err = %v; want ErrInvalidCredential", name, err)
		}
		if err != nil && s != "" && strings.Contains(err.Error(), s) {
			t.Errorf("%s: the error repeats the input", name)
		}
	}
	if e.store.finds != 0 {
		t.Errorf("%d lookups for malformed credentials: they must be refused before the store", e.store.finds)
	}

	wrongSecret := "opk_" + body + "_" + otherSecret
	_, errWrong := e.auth.Authenticate(ctx, wrongSecret)
	_, errUnknown := e.auth.Authenticate(ctx, unknownID)
	if !errors.Is(errWrong, ErrInvalidCredential) || errWrong.Error() != errUnknown.Error() {
		t.Errorf("wrong secret: %v; unknown id: %v; they must be the same error", errWrong, errUnknown)
	}
	for _, err := range []error{errWrong, errUnknown} {
		if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), body) {
			t.Errorf("error repeats part of a credential: %v", err)
		}
	}

	// A key that is not the issuing key does not verify.
	otherKey := make([]byte, 32)
	otherKey[0] = 9
	op, _ := NewPepper(otherKey)
	other, _ := NewAuthenticator(e.store, op)
	if _, err := other.Authenticate(ctx, tok); !errors.Is(err, ErrInvalidCredential) {
		t.Errorf("another key: err = %v", err)
	}
}

func TestRevokedCredential(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	good := e.issueAgent()
	tok := good.Token.Reveal()
	if err := e.issuer.Revoke(ctx, good.Credential.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.auth.Authenticate(ctx, tok); !errors.Is(err, ErrCredentialRevoked) || !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("revoked: err = %v; want ErrCredentialRevoked", err)
	}
	// Revoked is only told to someone who knows the secret: a wrong secret still looks wrong.
	wrong := tok[:len(tok)-43] + strings.Repeat("A", 43)
	if _, err := e.auth.Authenticate(ctx, wrong); !errors.Is(err, ErrInvalidCredential) || errors.Is(err, ErrCredentialRevoked) {
		t.Errorf("wrong secret on a revoked credential: err = %v; want ErrInvalidCredential", err)
	}
	if err := e.issuer.Revoke(ctx, good.Credential.ID); !errors.Is(err, ErrCredentialRevoked) {
		t.Errorf("second revoke: err = %v", err)
	}
	if err := e.issuer.Revoke(ctx, mustID(t, kernel.PrefixCredential, strings.Repeat("c", 25)+"a")); !errors.Is(err, ErrCredentialNotFound) {
		t.Errorf("revoke of an unknown credential: err = %v", err)
	}
	if err := e.issuer.Revoke(ctx, e.agent); err == nil {
		t.Error("revoke of an id that is not a credential id must fail")
	}
}

// A broken store is not "wrong password": it must not be answered as 401, and it must never
// authenticate.
func TestStoreFailureIsNotAnAuthenticationFailure(t *testing.T) {
	e := newEnv(t)
	good := e.issueAgent()
	boom := errors.New("database down")
	e.store.findErr = boom
	p, err := e.auth.Authenticate(context.Background(), good.Token.Reveal())
	if !errors.Is(err, boom) || errors.Is(err, ErrUnauthenticated) || !p.IsZero() {
		t.Errorf("principal zero %v, err %v; want the store error, not ErrUnauthenticated", p.IsZero(), err)
	}
}

// Even a row whose hash matches is refused if it is not a row the database could hold.
func TestAMalformedStoredRowIsNotAuthenticated(t *testing.T) {
	e := newEnv(t)
	good := e.issueAgent()
	row := e.store.byID[good.Credential.ID]
	row.Scope = ScopeApprover // an approver scope with an agent subject
	e.store.byID[good.Credential.ID] = row
	if p, err := e.auth.Authenticate(context.Background(), good.Token.Reveal()); err == nil || !p.IsZero() {
		t.Errorf("principal %+v err %v; want a refusal", p, err)
	}
}

func TestNothingPrintsACredential(t *testing.T) {
	e := newEnv(t)
	got := e.issueAgent()
	secret := got.Token.Reveal()[len(got.Token.Reveal())-43:]
	hash := got.Credential.VerifierHash.Hex()

	var out []string
	for _, v := range []any{got.Token, &got.Token, got.Credential.VerifierHash, e.pepper, got.Credential} {
		out = append(out, fmt.Sprint(v), fmt.Sprintf("%v %+v %#v %s %q %x", v, v, v, v, v, v))
	}
	out = append(out, fmt.Sprintf("%+v", got), fmt.Sprintf("%#v", got))

	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	log.Info("issued", "token", got.Token, "pepper", e.pepper, "hash", got.Credential.VerifierHash, "credential", got.Credential)
	log.Info("issued", slog.Any("issued", got))
	out = append(out, buf.String())

	for _, s := range out {
		if strings.Contains(s, secret) || strings.Contains(s, hash) || strings.Contains(s, got.Token.Reveal()) {
			t.Errorf("output contains a credential, a secret or a hash: %q", s)
		}
	}
	if _, err := json.Marshal(struct{ T Token }{got.Token}); err == nil {
		t.Error("a Token must not marshal to JSON")
	}
	if _, err := got.Token.MarshalText(); err == nil {
		t.Error("a Token must not marshal to text")
	}
	if got.Token.String() != redacted || e.pepper.String() != redacted || got.Credential.VerifierHash.String() != redacted {
		t.Error("the placeholder is not what the types print")
	}
}

func TestHashBindsTheKeyAndTheID(t *testing.T) {
	id1 := mustID(t, kernel.PrefixCredential, strings.Repeat("a", 26))
	id2 := mustID(t, kernel.PrefixCredential, strings.Repeat("c", 25)+"a")
	p := testPepper(t)
	secret := strings.Repeat("A", 43)
	if p.verifier(id1, secret) == p.verifier(id2, secret) {
		t.Error("the same secret under two ids gave the same hash: a row could be moved between credentials")
	}
	other := make([]byte, 32)
	other[5] = 1
	op, _ := NewPepper(other)
	if p.verifier(id1, secret) == op.verifier(id1, secret) {
		t.Error("two keys gave the same hash")
	}
	if p.verifier(id1, secret) == p.verifier(id1, secret[:42]+"B") {
		t.Error("two secrets gave the same hash")
	}
}

func TestNewPepperAndConstructors(t *testing.T) {
	if _, err := NewPepper(make([]byte, 31)); err == nil {
		t.Error("a 31-byte key must be refused")
	}
	if _, err := NewPepper(make([]byte, 64)); err == nil {
		t.Error("an all-zero key must be refused")
	}
	key := bytes.Repeat([]byte{7}, 32)
	p, err := NewPepper(key)
	if err != nil {
		t.Fatal(err)
	}
	before := p.verifier(mustID(t, kernel.PrefixCredential, strings.Repeat("a", 26)), strings.Repeat("A", 43))
	key[0] = 0 // the caller's slice must not alias the pepper
	if p.verifier(mustID(t, kernel.PrefixCredential, strings.Repeat("a", 26)), strings.Repeat("A", 43)) != before {
		t.Error("NewPepper kept the caller's slice")
	}
	if !(Pepper{}).IsZero() || p.IsZero() {
		t.Error("IsZero is wrong")
	}
	if _, err := NewAuthenticator(nil, p); err == nil {
		t.Error("a nil reader must fail")
	}
	if _, err := NewAuthenticator(newMemStore(), Pepper{}); err == nil {
		t.Error("no key must fail")
	}
	if _, err := NewIssuer(nil, p, kernel.NewFakeClock(time.Now()), kernel.RandomIDs{}, nil); err == nil {
		t.Error("a nil writer must fail")
	}
	if _, err := NewIssuer(newMemStore(), Pepper{}, kernel.NewFakeClock(time.Now()), kernel.RandomIDs{}, nil); err == nil {
		t.Error("no key must fail")
	}
}

func TestVerifierHashShape(t *testing.T) {
	good := strings.Repeat("a", 64)
	if h, err := ParseVerifierHash(good); err != nil || h.Hex() != good {
		t.Errorf("ParseVerifierHash(good) = %v, %v", h, err)
	}
	for _, bad := range []string{"", "abc", strings.Repeat("A", 64), strings.Repeat("g", 64), strings.Repeat("a", 63), strings.Repeat("a", 65), strings.Repeat("a", 63) + "\n"} {
		if _, err := ParseVerifierHash(bad); err == nil {
			t.Errorf("ParseVerifierHash(%q) must fail", bad)
		}
	}
}

// Parallel authentications of one credential agree, under -race.
func TestAuthenticateIsSafeForConcurrentUse(t *testing.T) {
	e := newEnv(t)
	good := e.issueAgent()
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for n := 0; n < 64; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.auth.Authenticate(context.Background(), good.Token.Reveal())
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
}

func TestParsePepper(t *testing.T) {
	good := strings.Repeat("ab", 32)
	if p, err := ParsePepper(good + "\n"); err != nil || p.IsZero() {
		t.Errorf("ParsePepper(good) = %v, %v", p, err)
	}
	for name, bad := range map[string]string{
		"empty": "", "short": strings.Repeat("ab", 31), "odd length": good + "a",
		"not hex": strings.Repeat("zz", 32), "zeros": strings.Repeat("00", 32),
	} {
		_, err := ParsePepper(bad)
		if err == nil {
			t.Errorf("%s: must fail", name)
		} else if bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("%s: the error repeats the key", name)
		}
	}
}
