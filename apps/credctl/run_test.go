package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Astreus-J/orbitpay/services/access"
	"github.com/Astreus-J/orbitpay/services/kernel"
)

type fakeStore struct {
	created []access.Credential
	revoked []kernel.ID
	revErr  error
}

func (s *fakeStore) CreateCredential(_ context.Context, c access.Credential) error {
	s.created = append(s.created, c)
	return nil
}

func (s *fakeStore) RevokeCredential(_ context.Context, id kernel.ID, _ time.Time) error {
	s.revoked = append(s.revoked, id)
	return s.revErr
}

const goodKey = "0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20"

type harness struct {
	store  *fakeStore
	env    map[string]string
	files  map[string]string
	opened int
	closed int
	openOK error
}

func (h *harness) deps() deps {
	return deps{
		getenv: func(k string) string { return h.env[k] },
		readFile: func(p string) ([]byte, error) {
			if c, ok := h.files[p]; ok {
				return []byte(c), nil
			}
			return nil, errors.New("no such file")
		},
		open: func(context.Context, func(string) string) (access.Writer, func(), error) {
			h.opened++
			if h.openOK != nil {
				return nil, nil, h.openOK
			}
			return h.store, func() { h.closed++ }, nil
		},
		clock: kernel.NewFakeClock(time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)),
		ids:   kernel.RandomIDs{},
	}
}

func newHarness() *harness {
	return &harness{store: &fakeStore{}, env: map[string]string{"ORBITPAY_CREDENTIAL_SECRET": goodKey}, files: map[string]string{}}
}

func (h *harness) run(args ...string) (code int, stdout, stderr string) {
	var o, e bytes.Buffer
	code = run(context.Background(), args, h.deps(), &o, &e)
	return code, o.String(), e.String()
}

func TestIssueAgentPrintsOnlyTheCredentialOnStdout(t *testing.T) {
	h := newHarness()
	code, out, errOut := h.run("issue", "--scope", "agent")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	tok := strings.TrimSuffix(out, "\n")
	if strings.Contains(tok, "\n") || !strings.HasPrefix(tok, "opk_") || len(tok) != 74 {
		t.Fatalf("stdout is not exactly one credential: %q", out)
	}
	if strings.Contains(errOut, tok) || strings.Contains(errOut, tok[len(tok)-43:]) {
		t.Error("stderr repeats the credential")
	}
	if len(h.store.created) != 1 || h.store.created[0].Scope != access.ScopeAgent || h.store.created[0].Subject.Prefix() != kernel.PrefixAgent {
		t.Fatalf("stored = %+v", h.store.created)
	}
	if !strings.Contains(errOut, h.store.created[0].ID.String()) || !strings.Contains(errOut, "(generated)") {
		t.Errorf("stderr does not say what was created: %s", errOut)
	}
	// The stored row is checkable with the printed credential and nothing else.
	pepper, _ := access.ParsePepper(goodKey)
	a, _ := access.NewAuthenticator(readerOf(h.store.created), pepper)
	if p, err := a.Authenticate(context.Background(), tok); err != nil || p.Scope() != access.ScopeAgent {
		t.Errorf("the printed credential does not authenticate: %v", err)
	}
	if h.opened != 1 || h.closed != 1 {
		t.Errorf("opened %d, closed %d", h.opened, h.closed)
	}
}

type sliceReader []access.Credential

func readerOf(c []access.Credential) sliceReader { return c }

func (r sliceReader) FindCredential(_ context.Context, id kernel.ID) (access.Credential, error) {
	for _, c := range r {
		if c.ID == id {
			return c, nil
		}
	}
	return access.Credential{}, access.ErrCredentialNotFound
}

func TestIssueForAGivenSubject(t *testing.T) {
	h := newHarness()
	agent, _ := kernel.RandomIDs{}.NewID(kernel.PrefixAgent)
	code, _, errOut := h.run("issue", "--scope", "agent", "--subject", agent.String())
	if code != 0 || len(h.store.created) != 1 || h.store.created[0].Subject != agent || strings.Contains(errOut, "(generated)") {
		t.Fatalf("exit %d, stored %+v, stderr %s", code, h.store.created, errOut)
	}
	h = newHarness()
	if code, _, errOut := h.run("issue", "--scope", "approver"); code != 0 || h.store.created[0].Subject.Prefix() != kernel.PrefixApprover {
		t.Fatalf("approver: exit %d, %s", code, errOut)
	}
}

func TestIssueUsageErrors(t *testing.T) {
	agent, _ := kernel.RandomIDs{}.NewID(kernel.PrefixAgent)
	approver, _ := kernel.RandomIDs{}.NewID(kernel.PrefixApprover)
	for name, args := range map[string][]string{
		"no scope":                  {"issue"},
		"unknown scope":             {"issue", "--scope", "admin"},
		"agent scope, approver id":  {"issue", "--scope", "agent", "--subject", approver.String()},
		"approver scope, agent id":  {"issue", "--scope", "approver", "--subject", agent.String()},
		"subject that is not an id": {"issue", "--scope", "agent", "--subject", "bob"},
		"a stray argument":          {"issue", "--scope", "agent", "extra"},
		"an unknown flag":           {"issue", "--scope", "agent", "--token", "x"},
		"the key as a flag":         {"issue", "--scope", "agent", "--secret", goodKey},
		"no command":                {},
		"an unknown command":        {"frobnicate"},
	} {
		h := newHarness()
		code, out, errOut := h.run(args...)
		if code != 2 || out != "" || len(h.store.created) != 0 || h.opened != 0 {
			t.Errorf("%s: exit %d, stdout %q, created %d, opened %d", name, code, out, len(h.store.created), h.opened)
		}
		if strings.Contains(errOut, goodKey) {
			t.Errorf("%s: stderr repeats the key", name)
		}
	}
}

func TestKeyConfiguration(t *testing.T) {
	for name, set := range map[string]func(*harness){
		"no key":               func(h *harness) { delete(h.env, "ORBITPAY_CREDENTIAL_SECRET") },
		"both inline and file": func(h *harness) { h.env["ORBITPAY_CREDENTIAL_SECRET_FILE"] = "/k"; h.files["/k"] = goodKey },
		"short key":            func(h *harness) { h.env["ORBITPAY_CREDENTIAL_SECRET"] = "abcd" },
		"not hex":              func(h *harness) { h.env["ORBITPAY_CREDENTIAL_SECRET"] = strings.Repeat("zz", 32) },
		"all zeros":            func(h *harness) { h.env["ORBITPAY_CREDENTIAL_SECRET"] = strings.Repeat("00", 32) },
		"missing file": func(h *harness) {
			delete(h.env, "ORBITPAY_CREDENTIAL_SECRET")
			h.env["ORBITPAY_CREDENTIAL_SECRET_FILE"] = "/nope"
		},
	} {
		h := newHarness()
		set(h)
		code, out, errOut := h.run("issue", "--scope", "agent")
		if code != 1 || out != "" || len(h.store.created) != 0 || h.opened != 0 {
			t.Errorf("%s: exit %d, stdout %q, created %d, opened %d: %s", name, code, out, len(h.store.created), h.opened, errOut)
		}
		if strings.Contains(errOut, goodKey) || strings.Contains(errOut, "zzzz") {
			t.Errorf("%s: stderr repeats the key: %s", name, errOut)
		}
	}
	// The file form works, with a trailing newline as editors leave it.
	h := newHarness()
	delete(h.env, "ORBITPAY_CREDENTIAL_SECRET")
	h.env["ORBITPAY_CREDENTIAL_SECRET_FILE"] = "/k"
	h.files["/k"] = goodKey + "\n"
	if code, _, errOut := h.run("issue", "--scope", "agent"); code != 0 {
		t.Errorf("key file: exit %d: %s", code, errOut)
	}
}

func TestDatabaseFailureIssuesNothing(t *testing.T) {
	h := newHarness()
	h.openOK = errors.New("connection refused")
	code, out, errOut := h.run("issue", "--scope", "agent")
	if code != 1 || out != "" || !strings.Contains(errOut, "connection refused") {
		t.Errorf("exit %d, stdout %q, stderr %s", code, out, errOut)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("closed pipe") }

func TestIssueTellsWhenTheCredentialCouldNotBeWritten(t *testing.T) {
	h := newHarness()
	var e bytes.Buffer
	code := run(context.Background(), []string{"issue", "--scope", "agent"}, h.deps(), brokenWriter{}, &e)
	if code != 1 || !strings.Contains(e.String(), h.store.created[0].ID.String()) || !strings.Contains(e.String(), "revoke") {
		t.Errorf("exit %d: %s", code, e.String())
	}
}

func TestRevoke(t *testing.T) {
	h := newHarness()
	id, _ := kernel.RandomIDs{}.NewID(kernel.PrefixCredential)
	if code, _, errOut := h.run("revoke", id.String()); code != 0 || len(h.store.revoked) != 1 || h.store.revoked[0] != id || !strings.Contains(errOut, "revoked") {
		t.Fatalf("exit %d, revoked %v: %s", code, h.store.revoked, errOut)
	}
	h.store.revErr = access.ErrCredentialRevoked
	if code, _, errOut := h.run("revoke", id.String()); code != 0 || !strings.Contains(errOut, "already revoked") {
		t.Errorf("second revoke: exit %d: %s", code, errOut)
	}
	h.store.revErr = access.ErrCredentialNotFound
	if code, _, _ := h.run("revoke", id.String()); code != 1 {
		t.Errorf("unknown credential: exit %d; want 1", code)
	}
	h.store.revErr = access.ErrRevokedBeforeCreated
	if code, _, errOut := h.run("revoke", id.String()); code != 1 || !strings.Contains(errOut, "clock") || !strings.Contains(errOut, "still live") {
		t.Errorf("clock behind: exit %d: %s", code, errOut)
	}
}

// Pasting the credential itself into revoke must not echo it, and must change nothing.
func TestRevokeNeverEchoesAPastedCredential(t *testing.T) {
	h := newHarness()
	_, out, _ := h.run("issue", "--scope", "agent")
	tok := strings.TrimSpace(out)
	for _, arg := range []string{tok, "", "crd_short", "-x"} {
		h2 := newHarness()
		code, stdout, errOut := h2.run("revoke", arg)
		if code != 2 || stdout != "" || len(h2.store.revoked) != 0 || h2.opened != 0 {
			t.Errorf("revoke %.8q: exit %d, revoked %d, opened %d", arg, code, len(h2.store.revoked), h2.opened)
		}
		if arg != "" && strings.Contains(errOut, arg) {
			t.Errorf("revoke %.8q: stderr repeats the argument", arg)
		}
	}
	if code, _, errOut := h.run("revoke"); code != 2 || errOut == "" {
		t.Errorf("revoke without an id: exit %d", code)
	}
	if code, _, errOut := h.run("revoke", "a", "b"); code != 2 || errOut == "" {
		t.Errorf("revoke with two ids: exit %d", code)
	}
	// An unknown command that is a credential is not echoed either.
	if _, _, errOut := h.run(tok); strings.Contains(errOut, tok) {
		t.Error("an unknown command that is a credential was echoed")
	}
	_ = io.Discard
}

func TestHelp(t *testing.T) {
	h := newHarness()
	if code, out, _ := h.run("--help"); code != 0 || !strings.Contains(out, "usage") {
		t.Errorf("help: exit %d: %s", code, out)
	}
}
