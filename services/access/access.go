// Package access authenticates the callers of the OrbitPay API: agents and approvers present
// an API credential, and this package says who they are and what they may do.
//
// It is domain logic with ports (a Reader and a Writer for credentials) and no I/O of its own.
// The HTTP layer (apps/api) reads the Authorization header and calls Authenticator; the
// PostgreSQL adapter stores credentials; the operator tool (apps/credctl) issues and revokes
// them. The mechanism and the reasons for it are in docs/decisions/0018-api-credentials.md.
//
// The rules this package exists to keep:
//   - a credential is generated from a CSPRNG, shown once, and only a keyed hash of its secret
//     part is stored (HMAC-SHA256 under a Pepper that lives outside the database);
//   - the hash is compared in constant time, and a wrong, unknown and malformed credential are
//     indistinguishable to the caller;
//   - a credential has exactly one scope, so an agent credential can never act as an approver;
//   - a credential value never reaches a log, an error message or a JSON document by accident:
//     Token, Pepper and VerifierHash print as a fixed placeholder.
package access

import (
	"errors"
	"fmt"
	"time"

	"github.com/Astreus-J/orbitpay/services/kernel"
)

// Scope says what a credential may do. A credential has exactly one.
type Scope string

const (
	// ScopeAgent acts for one agent: it creates and reads that agent's own intents.
	ScopeAgent Scope = "agent"
	// ScopeApprover decides approval requests (EPIC-06). An agent cannot hold it.
	ScopeApprover Scope = "approver"
)

// ParseScope returns the scope named by s, or an error that names nothing from s.
func ParseScope(s string) (Scope, error) {
	switch sc := Scope(s); sc {
	case ScopeAgent, ScopeApprover:
		return sc, nil
	}
	return "", errors.New("access: unknown scope (want agent or approver)")
}

// subjectPrefix is the kind of ID a credential of this scope belongs to.
func (s Scope) subjectPrefix() kernel.Prefix {
	if s == ScopeApprover {
		return kernel.PrefixApprover
	}
	return kernel.PrefixAgent
}

// Principal is who a credential belongs to, as the API sees it after authentication. Its
// fields are not exported, so the only way to get a non-zero Principal is a successful
// Authenticate.
type Principal struct {
	credential kernel.ID
	scope      Scope
	subject    kernel.ID
}

// CredentialID is the (public) id of the credential that was presented.
func (p Principal) CredentialID() kernel.ID { return p.credential }

// Scope is the one scope of the credential.
func (p Principal) Scope() Scope { return p.scope }

// Subject is the agent id (ScopeAgent) or approver id (ScopeApprover) the credential belongs to.
func (p Principal) Subject() kernel.ID { return p.subject }

// IsZero reports whether p is the zero Principal, which is nobody.
func (p Principal) IsZero() bool { return p.credential.IsZero() }

// Agent returns the agent a ScopeAgent principal acts for. For any other scope, including the
// zero Principal, it reports false: an approver is not an agent.
func (p Principal) Agent() (kernel.ID, bool) {
	if p.scope == ScopeAgent && !p.subject.IsZero() {
		return p.subject, true
	}
	return kernel.ID{}, false
}

// Credential is what the store keeps about a credential: never the credential itself.
type Credential struct {
	ID      kernel.ID
	Scope   Scope
	Subject kernel.ID
	// VerifierHash is the keyed hash of the secret part. It is not the secret, but it is
	// treated like one: it prints as a placeholder.
	VerifierHash VerifierHash
	CreatedAt    time.Time
	// RevokedAt is the zero time while the credential is live.
	RevokedAt time.Time
}

// Revoked reports whether the credential has been revoked.
func (c Credential) Revoked() bool { return !c.RevokedAt.IsZero() }

// validate checks the shape a store may rely on.
func (c Credential) validate() error {
	switch {
	case c.ID.IsZero() || c.ID.Prefix() != kernel.PrefixCredential:
		return errors.New("access: credential id is not a credential id")
	case c.Scope != ScopeAgent && c.Scope != ScopeApprover:
		return errors.New("access: credential has no valid scope")
	case c.Subject.IsZero() || c.Subject.Prefix() != c.Scope.subjectPrefix():
		return fmt.Errorf("access: a %s credential belongs to a %s id", c.Scope, c.Scope.subjectPrefix())
	case !c.VerifierHash.IsValid():
		return errors.New("access: credential has no valid verifier hash")
	case c.CreatedAt.IsZero():
		return errors.New("access: credential has no creation time")
	}
	return nil
}

// Errors. None of them carries any part of a credential.
var (
	// ErrUnauthenticated is matched by every error that means "this caller is not
	// authenticated": use errors.Is(err, ErrUnauthenticated) to answer 401. Any other error
	// from Authenticate is a failure of a dependency and must not be answered as 401.
	ErrUnauthenticated = errors.New("access: not authenticated")
	// ErrInvalidCredential: the credential is malformed, unknown, or its secret is wrong. The
	// three are deliberately the same error.
	ErrInvalidCredential = fmt.Errorf("%w: invalid credential", ErrUnauthenticated)
	// ErrCredentialRevoked: the secret is right and the credential was revoked. It is only
	// reported to a caller that proved it knows the secret.
	ErrCredentialRevoked = fmt.Errorf("%w: credential revoked", ErrUnauthenticated)
	// ErrCredentialNotFound is returned by a store when no credential has the id.
	ErrCredentialNotFound = errors.New("access: credential not found")
	// ErrRevokedBeforeCreated is returned by a store when the revocation time is earlier than the
	// credential's creation time: the clock that asked is behind the one that issued. Nothing was
	// changed and the credential is still live.
	ErrRevokedBeforeCreated = errors.New("access: the revocation time is earlier than the credential's creation time; check this machine's clock (the credential is still live)")
	// ErrCredentialExists is returned by a store when a credential with the id exists.
	ErrCredentialExists = errors.New("access: credential already exists")
)
