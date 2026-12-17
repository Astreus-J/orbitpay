package access

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

// Reader is the port the API process needs: find a credential by its public id. The adapter
// returns ErrCredentialNotFound for an unknown id. The database role behind it can only read.
type Reader interface {
	FindCredential(ctx context.Context, id kernel.ID) (Credential, error)
}

// Writer is the port the operator tool needs. It is a different port, and in production a
// different database role, from Reader: the API process cannot create or revoke credentials.
type Writer interface {
	// CreateCredential stores a new credential. ErrCredentialExists if the id is taken.
	CreateCredential(ctx context.Context, c Credential) error
	// RevokeCredential marks the credential revoked at the given time. ErrCredentialNotFound
	// if there is none, ErrCredentialRevoked if it was already revoked (nothing changes),
	// ErrRevokedBeforeCreated if at is earlier than the credential's creation.
	RevokeCredential(ctx context.Context, id kernel.ID, at time.Time) error
}

// Authenticator checks presented credentials. It is safe for concurrent use.
type Authenticator struct {
	store  Reader
	pepper Pepper
}

// NewAuthenticator wires the check. Both dependencies are required.
func NewAuthenticator(store Reader, pepper Pepper) (*Authenticator, error) {
	switch {
	case store == nil:
		return nil, errors.New("access: nil credential reader")
	case pepper.IsZero():
		return nil, errors.New("access: no credential key")
	}
	return &Authenticator{store: store, pepper: pepper}, nil
}

// Authenticate returns who a presented credential belongs to.
//
// Every refusal matches ErrUnauthenticated: ErrInvalidCredential for a credential that is
// malformed, unknown or has a wrong secret (the caller cannot tell which), and
// ErrCredentialRevoked only after the secret matched. A failure of the store is returned
// wrapped and does not match ErrUnauthenticated: an outage must not read as "wrong password".
//
// The work done does not depend on whether the id exists: the keyed hash is computed before the
// lookup, and an unknown id is compared against a fixed value, in constant time like the rest.
func (a *Authenticator) Authenticate(ctx context.Context, presented string) (Principal, error) {
	tok, err := ParseToken(presented)
	if err != nil {
		return Principal{}, err
	}
	id, secret, err := tok.parts()
	if err != nil {
		return Principal{}, err
	}
	got := a.pepper.verifier(id, secret)

	cred, err := a.store.FindCredential(ctx, id)
	switch {
	case errors.Is(err, ErrCredentialNotFound):
		hmac.Equal([]byte(got.hex), []byte(unknownCredentialHash)) // the same comparison, discarded
		return Principal{}, ErrInvalidCredential
	case err != nil:
		return Principal{}, fmt.Errorf("access: looking up credential: %w", err)
	}
	if !hmac.Equal([]byte(got.hex), []byte(cred.VerifierHash.hex)) {
		return Principal{}, ErrInvalidCredential
	}
	// A store that returns a row the database would never hold must not authenticate it.
	if err := cred.validate(); err != nil || cred.ID != id {
		return Principal{}, fmt.Errorf("access: stored credential is malformed")
	}
	if cred.Revoked() {
		return Principal{}, ErrCredentialRevoked
	}
	return Principal{credential: cred.ID, scope: cred.Scope, subject: cred.Subject}, nil
}

// unknownCredentialHash is what an unknown id is compared against: 64 hex characters that no
// HMAC output is known to equal.
const unknownCredentialHash = "0000000000000000000000000000000000000000000000000000000000000000"

// Issued is a new credential: its record, and the only copy of the credential itself.
type Issued struct {
	Credential Credential
	// Token is shown to its owner once. It is not stored anywhere: only its keyed hash is.
	Token Token
}

// Issuer creates and revokes credentials. It is used by the operator tool, not by the API.
type Issuer struct {
	store  Writer
	pepper Pepper
	clock  kernel.Clock
	ids    kernel.IDGenerator
	random io.Reader
}

// NewIssuer wires issuing. random is the source of the secret: nil means crypto/rand, the only
// source production should use; tests pass a fixed reader.
func NewIssuer(store Writer, pepper Pepper, clock kernel.Clock, ids kernel.IDGenerator, random io.Reader) (*Issuer, error) {
	switch {
	case store == nil:
		return nil, errors.New("access: nil credential writer")
	case pepper.IsZero():
		return nil, errors.New("access: no credential key")
	case clock == nil:
		return nil, errors.New("access: nil clock")
	case ids == nil:
		return nil, errors.New("access: nil id generator")
	}
	if random == nil {
		random = rand.Reader
	}
	return &Issuer{store: store, pepper: pepper, clock: clock, ids: ids, random: random}, nil
}

// Issue creates a credential for the subject: an agent id for ScopeAgent, an approver id for
// ScopeApprover. The secret is 32 bytes from the random source. If the credential cannot be
// stored no token is returned, so a credential that was shown always exists.
func (i *Issuer) Issue(ctx context.Context, scope Scope, subject kernel.ID) (Issued, error) {
	if err := ctx.Err(); err != nil {
		return Issued{}, err
	}
	if scope != ScopeAgent && scope != ScopeApprover {
		return Issued{}, errors.New("access: unknown scope")
	}
	if subject.IsZero() || subject.Prefix() != scope.subjectPrefix() {
		return Issued{}, fmt.Errorf("access: a %s credential belongs to a %s id", scope, scope.subjectPrefix())
	}
	id, err := i.ids.NewID(kernel.PrefixCredential)
	if err != nil {
		return Issued{}, fmt.Errorf("access: generating credential id: %w", err)
	}
	secret := make([]byte, secretBytes)
	if _, err := io.ReadFull(i.random, secret); err != nil {
		return Issued{}, fmt.Errorf("access: reading random bytes: %w", err)
	}
	if allZero(secret) {
		return Issued{}, errors.New("access: the random source returned only zeros")
	}
	tok := newToken(id, secret)
	_, encoded, err := tok.parts()
	if err != nil {
		return Issued{}, errors.New("access: built a malformed token")
	}
	cred := Credential{
		ID: id, Scope: scope, Subject: subject,
		VerifierHash: i.pepper.verifier(id, encoded),
		CreatedAt:    i.clock.Now().UTC().Truncate(time.Microsecond),
	}
	if err := i.store.CreateCredential(ctx, cred); err != nil {
		return Issued{}, fmt.Errorf("access: storing credential: %w", err)
	}
	return Issued{Credential: cred, Token: tok}, nil
}

// Revoke revokes the credential from now on. Revoking twice is ErrCredentialRevoked.
func (i *Issuer) Revoke(ctx context.Context, id kernel.ID) error {
	if id.IsZero() || id.Prefix() != kernel.PrefixCredential {
		return errors.New("access: not a credential id")
	}
	return i.store.RevokeCredential(ctx, id, i.clock.Now().UTC().Truncate(time.Microsecond))
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
