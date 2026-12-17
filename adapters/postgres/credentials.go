package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Astreus-J/orbitpay/services/access"
	"github.com/Astreus-J/orbitpay/services/kernel"
)

// CredentialStore implements access.Reader and access.Writer over access_credentials.
//
// Which of the two a process can really use is decided by the database role of its pool, not by
// this code: the API's role (orbitpay_api) can only SELECT, so FindCredential works there and
// CreateCredential and RevokeCredential fail with "permission denied"; the operator tool connects
// as the owner. The table holds a keyed hash of each credential's secret, never the credential.
type CredentialStore struct {
	pool *pgxpool.Pool
}

var (
	_ access.Reader = (*CredentialStore)(nil)
	_ access.Writer = (*CredentialStore)(nil)
)

// NewCredentialStore returns a store over pool.
func NewCredentialStore(pool *pgxpool.Pool) (*CredentialStore, error) {
	if pool == nil {
		return nil, errors.New("postgres: nil pool")
	}
	return &CredentialStore{pool: pool}, nil
}

const credentialsRevokedOrder = "access_credentials_revoked_not_before_creation"

const credentialsPrimaryKey = "access_credentials_pkey"

// FindCredential returns the credential with the id, or access.ErrCredentialNotFound. The secret
// itself is not in the database; the row holds only its keyed hash.
func (s *CredentialStore) FindCredential(ctx context.Context, id kernel.ID) (access.Credential, error) {
	var (
		rawID, scope, subject, hash string
		created                     time.Time
		revoked                     *time.Time
	)
	err := s.pool.QueryRow(ctx,
		`SELECT id, scope, subject_id, verifier_hash, created_at, revoked_at FROM access_credentials WHERE id = $1`,
		id.String()).Scan(&rawID, &scope, &subject, &hash, &created, &revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return access.Credential{}, access.ErrCredentialNotFound
	}
	if err != nil {
		return access.Credential{}, err
	}
	corrupt := func(err error) (access.Credential, error) {
		return access.Credential{}, fmt.Errorf("postgres: stored credential is malformed: %w", err)
	}
	cid, err := kernel.ParseID(kernel.PrefixCredential, rawID)
	if err != nil {
		return corrupt(err)
	}
	sc, err := access.ParseScope(scope)
	if err != nil {
		return corrupt(err)
	}
	prefix := kernel.PrefixAgent
	if sc == access.ScopeApprover {
		prefix = kernel.PrefixApprover
	}
	sid, err := kernel.ParseID(prefix, subject)
	if err != nil {
		return corrupt(err)
	}
	vh, err := access.ParseVerifierHash(hash)
	if err != nil {
		return corrupt(err)
	}
	c := access.Credential{ID: cid, Scope: sc, Subject: sid, VerifierHash: vh, CreatedAt: created.UTC()}
	if revoked != nil {
		c.RevokedAt = revoked.UTC()
	}
	return c, nil
}

// CreateCredential stores a new credential: its keyed hash, its scope and subject. The database
// checks the shape of every column.
func (s *CredentialStore) CreateCredential(ctx context.Context, c access.Credential) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO access_credentials (id, scope, subject_id, verifier_hash, created_at) VALUES ($1, $2, $3, $4, $5)`,
		c.ID.String(), string(c.Scope), c.Subject.String(), c.VerifierHash.Hex(), c.CreatedAt)
	if isUnique(err, credentialsPrimaryKey) {
		return access.ErrCredentialExists
	}
	return err
}

// RevokeCredential revokes a live credential at the given time.
func (s *CredentialStore) RevokeCredential(ctx context.Context, id kernel.ID, at time.Time) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE access_credentials SET revoked_at = $2 WHERE id = $1 AND revoked_at IS NULL`, id.String(), at)
	if isCheck(err, credentialsRevokedOrder) {
		return access.ErrRevokedBeforeCreated
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM access_credentials WHERE id = $1)`, id.String()).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return access.ErrCredentialRevoked
	}
	return access.ErrCredentialNotFound
}
