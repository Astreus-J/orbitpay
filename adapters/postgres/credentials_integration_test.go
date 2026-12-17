//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Astreus-J/orbitpay/services/access"
	"github.com/Astreus-J/orbitpay/services/kernel"
)

// credEnv has the two sides of the deployment: the operator tool, connected as the database owner
// (it issues and revokes), and the API process, connected as a member of orbitpay_api (it only
// authenticates). A credential issued by the first must be accepted by the second.
type credEnv struct {
	db     *testDB
	issuer *access.Issuer
	auth   *access.Authenticator
	ops    *CredentialStore // owner
	api    *CredentialStore // orbitpay_api
	pepper access.Pepper
	clock  *kernel.FakeClock
}

func newCredEnv(t *testing.T) *credEnv {
	t.Helper()
	e := &credEnv{db: newTestDB(t), clock: kernel.NewFakeClock(time.Date(2026, 12, 17, 12, 0, 0, 123456789, time.UTC))}
	key := make([]byte, 32)
	for n := range key {
		key[n] = byte(n + 1)
	}
	var err error
	if e.pepper, err = access.NewPepper(key); err != nil {
		t.Fatal(err)
	}
	if e.ops, err = NewCredentialStore(e.db.admin); err != nil {
		t.Fatal(err)
	}
	if e.api, err = NewCredentialStore(e.db.api); err != nil {
		t.Fatal(err)
	}
	if e.issuer, err = access.NewIssuer(e.ops, e.pepper, e.clock, kernel.RandomIDs{}, nil); err != nil {
		t.Fatal(err)
	}
	if e.auth, err = access.NewAuthenticator(e.api, e.pepper); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *credEnv) agent(t *testing.T) kernel.ID {
	t.Helper()
	id, err := kernel.RandomIDs{}.NewID(kernel.PrefixAgent)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestIssuedCredentialAuthenticatesThroughTheAPIRole(t *testing.T) {
	e := newCredEnv(t)
	ctx := context.Background()
	agentA, agentB := e.agent(t), e.agent(t)
	a, err := e.issuer.Issue(ctx, access.ScopeAgent, agentA)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.issuer.Issue(ctx, access.ScopeAgent, agentB)
	if err != nil {
		t.Fatal(err)
	}
	approver, _ := kernel.RandomIDs{}.NewID(kernel.PrefixApprover)
	ap, err := e.issuer.Issue(ctx, access.ScopeApprover, approver)
	if err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		issued access.Issued
		scope  access.Scope
		who    kernel.ID
	}{"agent A": {a, access.ScopeAgent, agentA}, "agent B": {b, access.ScopeAgent, agentB}, "approver": {ap, access.ScopeApprover, approver}} {
		p, err := e.auth.Authenticate(ctx, c.issued.Token.Reveal())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p.Scope() != c.scope || p.Subject() != c.who || p.CredentialID() != c.issued.Credential.ID {
			t.Errorf("%s: principal = %+v", name, p)
		}
	}
	got, err := e.api.FindCredential(ctx, a.Credential.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.VerifierHash != a.Credential.VerifierHash || !got.CreatedAt.Equal(a.Credential.CreatedAt) || got.Revoked() {
		t.Errorf("stored credential differs: %+v", got)
	}
}

// The acceptance criterion: no plaintext credential anywhere in the database. Every table is
// searched for the whole token, for its secret part and for the pepper.
func TestTheDatabaseHoldsNoPlaintextCredential(t *testing.T) {
	e := newCredEnv(t)
	ctx := context.Background()
	issued, err := e.issuer.Issue(ctx, access.ScopeAgent, e.agent(t))
	if err != nil {
		t.Fatal(err)
	}
	// A failed attempt must not leave the secret behind either.
	_, _ = e.auth.Authenticate(ctx, issued.Token.Reveal()[:70]+"AAAA")

	token := issued.Token.Reveal()
	needles := map[string]string{"the token": token, "its secret part": token[len(token)-43:], "its id body": token[4:30]}
	rows, err := e.db.admin.Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, n)
	}
	rows.Close()
	if len(tables) < 4 {
		t.Fatalf("only %d tables found: %v", len(tables), tables)
	}
	for _, table := range tables {
		for what, needle := range needles {
			if what == "its id body" && table == "access_credentials" {
				continue // the id is public: it is the row's primary key
			}
			var n int
			e.db.queryOne(t, `SELECT count(*) FROM `+table+` AS x WHERE x::text LIKE '%' || $1 || '%'`, []any{needle}, &n)
			if n != 0 {
				t.Errorf("%s appears in %s", what, table)
			}
		}
	}
	var hash string
	e.db.queryOne(t, `SELECT verifier_hash FROM access_credentials`, nil, &hash)
	if hash != issued.Credential.VerifierHash.Hex() || len(hash) != 64 || strings.Contains(token, hash) {
		t.Errorf("stored value %q is not the keyed hash", hash)
	}
}

// What the API role can and cannot do with the credentials, through the store.
func TestTheAPIRoleCanOnlyReadCredentials(t *testing.T) {
	e := newCredEnv(t)
	ctx := context.Background()
	issued, err := e.issuer.Issue(ctx, access.ScopeAgent, e.agent(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.api.RevokeCredential(ctx, issued.Credential.ID, e.clock.Now()); err == nil || errors.Is(err, access.ErrCredentialRevoked) {
		t.Errorf("the API role revoked a credential: err = %v", err)
	}
	other := issued.Credential
	other.ID, _ = kernel.RandomIDs{}.NewID(kernel.PrefixCredential)
	if err := e.api.CreateCredential(ctx, other); err == nil || errors.Is(err, access.ErrCredentialExists) {
		t.Errorf("the API role created a credential: err = %v", err)
	}
	var n int
	e.db.queryOne(t, `SELECT count(*) FROM access_credentials WHERE revoked_at IS NOT NULL`, nil, &n)
	if n != 0 {
		t.Errorf("%d revoked credentials after the API role tried", n)
	}
	for name, stmt := range map[string]string{
		"change a hash":  `UPDATE access_credentials SET verifier_hash = repeat('0', 64)`,
		"upgrade scope":  `UPDATE access_credentials SET scope = 'approver'`,
		"delete a row":   `DELETE FROM access_credentials`,
		"truncate":       `TRUNCATE access_credentials`,
		"insert by hand": `INSERT INTO access_credentials (id, scope, subject_id, verifier_hash, created_at) VALUES ('crd_` + strings.Repeat("a", 26) + `', 'agent', 'agt_` + strings.Repeat("a", 26) + `', repeat('a', 64), now())`,
	} {
		if _, err := e.db.api.Exec(ctx, stmt); err == nil {
			t.Errorf("the API role could %s", name)
		}
	}
}

// Even the owner can only revoke, once: the hash and the scope of a credential are fixed.
func TestTheOwnerCanOnlyRevokeACredentialOnce(t *testing.T) {
	e := newCredEnv(t)
	ctx := context.Background()
	issued, err := e.issuer.Issue(ctx, access.ScopeAgent, e.agent(t))
	if err != nil {
		t.Fatal(err)
	}
	for name, stmt := range map[string]string{
		"replace the hash": `UPDATE access_credentials SET verifier_hash = repeat('0', 64)`,
		"change the scope": `UPDATE access_credentials SET scope = 'approver', subject_id = 'apv_` + strings.Repeat("a", 26) + `'`,
		"delete":           `DELETE FROM access_credentials`,
		"truncate":         `TRUNCATE access_credentials`,
	} {
		if _, err := e.db.admin.Exec(ctx, stmt); err == nil {
			t.Errorf("the owner could %s", name)
		}
	}
	if err := e.issuer.Revoke(ctx, issued.Credential.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.admin.Exec(ctx, `UPDATE access_credentials SET revoked_at = NULL`); err == nil {
		t.Error("the owner un-revoked a credential")
	}
}

func TestRevokedCredentialIsRefusedAfterRevocation(t *testing.T) {
	e := newCredEnv(t)
	ctx := context.Background()
	issued, err := e.issuer.Issue(ctx, access.ScopeAgent, e.agent(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.auth.Authenticate(ctx, issued.Token.Reveal()); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(time.Minute)
	if err := e.issuer.Revoke(ctx, issued.Credential.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.auth.Authenticate(ctx, issued.Token.Reveal()); !errors.Is(err, access.ErrCredentialRevoked) {
		t.Errorf("err = %v; want ErrCredentialRevoked", err)
	}
	got, err := e.api.FindCredential(ctx, issued.Credential.ID)
	if err != nil || !got.Revoked() || !got.RevokedAt.Equal(e.clock.Now().Truncate(time.Microsecond)) {
		t.Errorf("stored revocation = %+v, %v", got, err)
	}
	if err := e.issuer.Revoke(ctx, issued.Credential.ID); !errors.Is(err, access.ErrCredentialRevoked) {
		t.Errorf("second revoke: err = %v", err)
	}
	ghost, _ := kernel.RandomIDs{}.NewID(kernel.PrefixCredential)
	if err := e.issuer.Revoke(ctx, ghost); !errors.Is(err, access.ErrCredentialNotFound) {
		t.Errorf("revoke of an unknown credential: err = %v", err)
	}
	if _, err := e.api.FindCredential(ctx, ghost); !errors.Is(err, access.ErrCredentialNotFound) {
		t.Errorf("find of an unknown credential: err = %v", err)
	}
}

// Many operators revoke at once: one wins, the others are told it is already revoked.
func TestConcurrentRevocationHasOneWinner(t *testing.T) {
	e := newCredEnv(t)
	ctx := context.Background()
	issued, err := e.issuer.Issue(ctx, access.ScopeAgent, e.agent(t))
	if err != nil {
		t.Fatal(err)
	}
	const callers = 16
	errs := make([]error, callers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for n := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[n] = e.issuer.Revoke(ctx, issued.Credential.ID)
		}()
	}
	close(start)
	wg.Wait()
	wins := 0
	for _, err := range errs {
		switch {
		case err == nil:
			wins++
		case !errors.Is(err, access.ErrCredentialRevoked):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 {
		t.Errorf("%d revocations won; want 1", wins)
	}
}

func TestCreateCredentialIsRefusedWhenTheDatabaseRefusesIt(t *testing.T) {
	e := newCredEnv(t)
	ctx := context.Background()
	issued, err := e.issuer.Issue(ctx, access.ScopeAgent, e.agent(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ops.CreateCredential(ctx, issued.Credential); !errors.Is(err, access.ErrCredentialExists) {
		t.Errorf("a second create of one id: err = %v; want ErrCredentialExists", err)
	}
	// An agent scope with an approver subject never reaches a row, even from a caller that skips
	// the Issuer: the database refuses it.
	bad := issued.Credential
	bad.ID, _ = kernel.RandomIDs{}.NewID(kernel.PrefixCredential)
	bad.Subject, _ = kernel.RandomIDs{}.NewID(kernel.PrefixApprover)
	if err := e.ops.CreateCredential(ctx, bad); err == nil {
		t.Error("an agent credential for an approver subject was stored")
	}
	var n int
	e.db.queryOne(t, `SELECT count(*) FROM access_credentials`, nil, &n)
	if n != 1 {
		t.Errorf("%d credentials stored; want 1", n)
	}
}

// A row the code would not have written is reported, never authenticated.
func TestAMalformedRowIsNotAuthenticated(t *testing.T) {
	e := newCredEnv(t)
	ctx := context.Background()
	issued, err := e.issuer.Issue(ctx, access.ScopeAgent, e.agent(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.admin.Exec(ctx, `ALTER TABLE access_credentials DROP CONSTRAINT access_credentials_hash_format`); err != nil {
		t.Fatal(err)
	}
	// The owner cannot UPDATE the hash (a trigger refuses), so disable it for this one statement.
	if _, err := e.db.admin.Exec(ctx, `ALTER TABLE access_credentials DISABLE TRIGGER access_credentials_guard_update_delete`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.admin.Exec(ctx, `UPDATE access_credentials SET verifier_hash = 'not a hash'`); err != nil {
		t.Fatal(err)
	}
	p, err := e.auth.Authenticate(ctx, issued.Token.Reveal())
	if err == nil || !p.IsZero() || errors.Is(err, access.ErrUnauthenticated) {
		t.Errorf("principal %+v err %v; want a malformed-row error that is not a 401", p, err)
	}
}

// A revocation stamped before the credential existed (the operator's clock is behind) changes
// nothing and says why, instead of surfacing a raw constraint error.
func TestRevokeFromAClockThatIsBehind(t *testing.T) {
	e := newCredEnv(t)
	ctx := context.Background()
	issued, err := e.issuer.Issue(ctx, access.ScopeAgent, e.agent(t))
	if err != nil {
		t.Fatal(err)
	}
	behind := issued.Credential.CreatedAt.Add(-time.Minute)
	if err := e.ops.RevokeCredential(ctx, issued.Credential.ID, behind); !errors.Is(err, access.ErrRevokedBeforeCreated) {
		t.Fatalf("err = %v; want ErrRevokedBeforeCreated", err)
	}
	if _, err := e.auth.Authenticate(ctx, issued.Token.Reveal()); err != nil {
		t.Errorf("the credential must still be live: %v", err)
	}
	// With a sane clock the revocation works.
	if err := e.ops.RevokeCredential(ctx, issued.Credential.ID, issued.Credential.CreatedAt); err != nil {
		t.Errorf("revoke at the creation time: %v", err)
	}
}

// The API refuses to start as anything but a plain member of orbitpay_api.
func TestCheckAPIRole(t *testing.T) {
	e := newCredEnv(t)
	ctx := context.Background()
	if err := CheckAPIRole(ctx, e.db.api); err != nil {
		t.Errorf("the API's login was refused: %v", err)
	}
	if err := CheckAPIRole(ctx, e.db.admin); err == nil {
		t.Error("the owner (a superuser here) was accepted as the API's login")
	}

	// A member of orbitpay_api that was also granted write access to the credentials is refused.
	if _, err := e.db.admin.Exec(ctx, `GRANT INSERT ON access_credentials TO orbitpay_api`); err != nil {
		t.Fatal(err)
	}
	if err := CheckAPIRole(ctx, e.db.api); err == nil || !strings.Contains(err.Error(), "write credentials") {
		t.Errorf("a login that can write credentials: err = %v", err)
	}
}

// A login that is a member of orbitpay_api but does not inherit its privileges would pass a
// membership test and then fail every request: it is refused at start-up instead.
func TestCheckAPIRoleRefusesALoginThatDoesNotInherit(t *testing.T) {
	e := newCredEnv(t)
	ctx := context.Background()
	login := "orbitpay_ni_" + randomHex(t, 6)
	password := randomHex(t, 16)
	until := time.Now().UTC().Add(10 * time.Minute).Format("2006-01-02 15:04:05+00")
	if _, err := e.db.admin.Exec(ctx, fmt.Sprintf("CREATE ROLE %s LOGIN NOINHERIT PASSWORD '%s' VALID UNTIL '%s' IN ROLE orbitpay_api", login, password, until)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.db.admin.Exec(context.Background(), "DROP ROLE IF EXISTS "+login) })
	p := pool(t, ctx, login, password, e.db.name, 1)
	t.Cleanup(p.Close)
	if err := CheckAPIRole(ctx, p); err == nil || !strings.Contains(err.Error(), "inherit") {
		t.Errorf("a NOINHERIT member: err = %v", err)
	}
}

// A plain member of the group that was not granted what the API does (here: the schema is not
// migrated for it) is refused with the privilege that is missing.
func TestCheckAPIRoleNamesAMissingPrivilege(t *testing.T) {
	e := newCredEnv(t)
	ctx := context.Background()
	if _, err := e.db.admin.Exec(ctx, `REVOKE INSERT ON core_idempotency_keys FROM orbitpay_api`); err != nil {
		t.Fatal(err)
	}
	if err := CheckAPIRole(ctx, e.db.api); err == nil || !strings.Contains(err.Error(), "INSERT core_idempotency_keys") {
		t.Errorf("err = %v; want the missing privilege named", err)
	}
}
