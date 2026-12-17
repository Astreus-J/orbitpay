package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Astreus-J/orbitpay/services/kernel"
	paymentengine "github.com/Astreus-J/orbitpay/services/payment-engine"
	"github.com/Astreus-J/orbitpay/services/payment-engine/lifecycle"
)

// Store is a PostgreSQL IntentStore. It is safe for concurrent use.
type Store struct {
	pool  *pgxpool.Pool
	clock kernel.Clock
}

var _ paymentengine.IntentStore = (*Store)(nil)

// NewStore returns a store over pool. The clock stamps state changes.
func NewStore(pool *pgxpool.Pool, clock kernel.Clock) (*Store, error) {
	switch {
	case pool == nil:
		return nil, errors.New("postgres: nil pool")
	case clock == nil:
		return nil, errors.New("postgres: nil clock")
	}
	return &Store{pool: pool, clock: clock}, nil
}

// Constraint names the store maps to the engine's errors (db/migrations/00002, 00003).
const (
	intentsPrimaryKey = "core_payment_intents_pkey"
	stateGuard        = "core_payment_intents_guard_state"
	keysPrimaryKey    = "core_idempotency_keys_pkey"
)

// CreateWithKey stores a new intent, its creation event and the idempotency key of the request
// in one transaction. If the agent already stored the key, nothing is written and the error is
// paymentengine.ErrIdempotencyKeyTaken; of several concurrent calls with one key exactly one
// succeeds, because the key's primary key makes the others wait for its commit and then fail,
// and their intent and event are rolled back with it.
func (s *Store) CreateWithKey(ctx context.Context, key paymentengine.IdempotencyKey, digest paymentengine.RequestDigest, i paymentengine.Intent) error {
	if i.IsZero() || i.State() != lifecycle.Requested {
		return errors.New("postgres: only a new intent in REQUESTED can be created")
	}
	if key.IsZero() || !digest.IsValid() {
		return errors.New("postgres: an intent is created with an idempotency key and a valid request digest")
	}
	ev, err := paymentengine.CreationEvent(i)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO core_payment_intents (
				id, agent_id, state, route_kind, payer_address, payee_address,
				source_network, source_asset_id, source_decimals, amount,
				destination_network, destination_asset_id, destination_decimals,
				protocol_kind, protocol_reference, expires_at, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)`,
			i.ID().String(), i.AgentID().String(), string(i.State()), string(i.Route()),
			i.Payer().Address, i.Payee().Address,
			string(i.Amount().Asset().Network()), i.Amount().Asset().ID(), int16(i.Amount().Asset().Decimals()), i.Amount().Amount(),
			string(i.Destination().Network()), i.Destination().ID(), int16(i.Destination().Decimals()),
			string(i.Protocol().Kind), i.Protocol().Reference, i.ExpiresAt(), i.CreatedAt(), i.UpdatedAt())
		if err != nil {
			if isUnique(err, intentsPrimaryKey) {
				return paymentengine.ErrIntentExists
			}
			return err
		}
		if err := appendEvent(ctx, tx, ev); err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO core_idempotency_keys (agent_id, idempotency_key, request_digest, intent_id, created_at)
			 VALUES ($1, $2, $3, $4, $5)`,
			i.AgentID().String(), key.String(), string(digest), i.ID().String(), i.CreatedAt())
		if isUnique(err, keysPrimaryKey) {
			return paymentengine.ErrIdempotencyKeyTaken
		}
		return err
	})
}

// isUnique reports whether err is a unique violation of the named constraint.
func isUnique(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}

// isCheck reports whether err is a violation of the named CHECK constraint.
func isCheck(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == constraint
}

// FindByKey returns the intent the agent created with the key, as it is now, with the digest of
// the request that created it, or paymentengine.ErrIdempotencyKeyNotFound.
func (s *Store) FindByKey(ctx context.Context, agent kernel.ID, key paymentengine.IdempotencyKey) (paymentengine.KeyedIntent, error) {
	if agent.IsZero() || key.IsZero() {
		return paymentengine.KeyedIntent{}, paymentengine.ErrIdempotencyKeyNotFound
	}
	row := s.pool.QueryRow(ctx, `
		SELECT i.id, i.agent_id, i.state, i.payer_address, i.payee_address,
			i.source_network, i.source_asset_id, i.source_decimals, i.amount,
			i.destination_network, i.destination_asset_id, i.destination_decimals,
			i.protocol_kind, i.protocol_reference, i.expires_at, i.created_at, i.updated_at,
			k.request_digest
		FROM core_idempotency_keys k
		JOIN core_payment_intents i ON i.id = k.intent_id AND i.agent_id = k.agent_id
		WHERE k.agent_id = $1 AND k.idempotency_key = $2`, agent.String(), key.String())
	var digest string
	i, err := scanIntent(row, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return paymentengine.KeyedIntent{}, paymentengine.ErrIdempotencyKeyNotFound
	}
	if err != nil {
		return paymentengine.KeyedIntent{}, err
	}
	return paymentengine.KeyedIntent{Intent: i, Digest: paymentengine.RequestDigest(digest)}, nil
}

// Get returns the intent with the id, or paymentengine.ErrIntentNotFound.
func (s *Store) Get(ctx context.Context, id kernel.ID) (paymentengine.Intent, error) {
	row := s.pool.QueryRow(ctx, selectIntent+` WHERE id = $1`, id.String())
	i, err := scanIntent(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return paymentengine.Intent{}, paymentengine.ErrIntentNotFound
	}
	return i, err
}

// Transition moves prev to state to and appends the event, in one transaction. See
// paymentengine.IntentStore.Transition.
//
// The order matters. The move is checked against the lifecycle table first, with no
// database access. Then the UPDATE takes the intent's row lock, so concurrent moves of one
// intent queue up and the later ones find the state changed (zero rows: a conflict). Only
// then is the head of the intent's audit chain read, which is why the chain cannot fork.
//
// If the commit fails in a way that leaves its outcome unknown (a lost connection), the
// error says so and the move may or may not have happened: Get the intent before deciding.
func (s *Store) Transition(ctx context.Context, prev paymentengine.Intent, to lifecycle.State, by paymentengine.Actor, reason string) (paymentengine.Intent, error) {
	next, err := prev.Transition(to, s.clock.Now())
	if err != nil {
		return paymentengine.Intent{}, err
	}
	ev, err := paymentengine.TransitionEvent(prev, next, by, reason)
	if err != nil {
		return paymentengine.Intent{}, err
	}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE core_payment_intents SET state = $3, updated_at = $4 WHERE id = $1 AND state = $2`,
			prev.ID().String(), string(prev.State()), string(next.State()), next.UpdatedAt())
		if err != nil {
			// The lifecycle check above uses the route of the intent the caller holds. If it
			// differs from the stored one, the database's own state guard is what refuses.
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == stateGuard {
				return fmt.Errorf("%w: %s -> %s refused by the database (the stored route differs from the intent given)",
					lifecycle.ErrIllegalTransition, prev.State(), next.State())
			}
			return err
		}
		if tag.RowsAffected() == 0 {
			var current string
			err := tx.QueryRow(ctx, `SELECT state FROM core_payment_intents WHERE id = $1`, prev.ID().String()).Scan(&current)
			if errors.Is(err, pgx.ErrNoRows) {
				return paymentengine.ErrIntentNotFound
			}
			if err != nil {
				return err
			}
			return fmt.Errorf("%w: stored %s, expected %s", paymentengine.ErrStateConflict, current, prev.State())
		}
		return appendEvent(ctx, tx, ev)
	})
	if err != nil {
		return paymentengine.Intent{}, err
	}
	return next, nil
}

// appendEvent adds ev to the end of its intent's hash chain. The caller holds the intent's
// row lock (it has just inserted or updated the row), so no other event of the intent can be
// appended between reading the head and inserting.
func appendEvent(ctx context.Context, tx pgx.Tx, ev paymentengine.AuditEvent) error {
	prevHash := paymentengine.GenesisHash
	err := tx.QueryRow(ctx,
		`SELECT hash FROM core_audit_events WHERE intent_id = $1 ORDER BY seq DESC LIMIT 1`,
		ev.IntentID.String()).Scan(&prevHash)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var from, reason *string
	if ev.From != "" {
		v := string(ev.From)
		from = &v
	}
	if ev.Reason != "" {
		reason = &ev.Reason
	}
	to := string(ev.To)
	_, err = tx.Exec(ctx, `
		INSERT INTO core_audit_events (intent_id, event_type, actor, from_state, to_state, reason_code, prev_hash, hash, occurred_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		ev.IntentID.String(), ev.Type, ev.Actor.String(), from, to, reason, prevHash, ev.Hash(prevHash), ev.OccurredAt)
	return err
}

// rollbackTimeout bounds the rollback of an abandoned transaction, which runs even when the
// caller's context is already cancelled.
const rollbackTimeout = 5 * time.Second

// inTx runs fn in a transaction: committed if fn returns nil, rolled back otherwise, also when
// fn panics (the panic continues after the rollback).
func (s *Store) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("postgres: begin: %w", err)
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		// The original error matters; a failed rollback of an aborted transaction adds nothing.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		_ = tx.Rollback(rctx)
	}()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit (the outcome may be unknown): %w", err)
	}
	committed = true
	return nil
}

const selectIntent = `
	SELECT id, agent_id, state, payer_address, payee_address,
		source_network, source_asset_id, source_decimals, amount,
		destination_network, destination_asset_id, destination_decimals,
		protocol_kind, protocol_reference, expires_at, created_at, updated_at
	FROM core_payment_intents`

// scanIntent reads the intent columns of selectIntent, then any extra destinations after them.
func scanIntent(row pgx.Row, extra ...any) (paymentengine.Intent, error) {
	var (
		id, agent, state, payer, payee, srcNet, srcAsset, dstNet, dstAsset, protoKind, protoRef string
		srcDec, dstDec                                                                          int16
		amount                                                                                  int64
		expires, created, updated                                                               time.Time
	)
	dest := append([]any{&id, &agent, &state, &payer, &payee, &srcNet, &srcAsset, &srcDec, &amount,
		&dstNet, &dstAsset, &dstDec, &protoKind, &protoRef, &expires, &created, &updated}, extra...)
	if err := row.Scan(dest...); err != nil {
		return paymentengine.Intent{}, err
	}
	corrupt := func(err error) (paymentengine.Intent, error) {
		return paymentengine.Intent{}, fmt.Errorf("%w: %w", paymentengine.ErrCorruptIntent, err)
	}
	intentID, err := kernel.ParseID(kernel.PrefixPaymentIntent, id)
	if err != nil {
		return corrupt(err)
	}
	agentID, err := kernel.ParseID(kernel.PrefixAgent, agent)
	if err != nil {
		return corrupt(err)
	}
	source, err := asset(srcNet, srcAsset, srcDec)
	if err != nil {
		return corrupt(err)
	}
	destination, err := asset(dstNet, dstAsset, dstDec)
	if err != nil {
		return corrupt(err)
	}
	money, err := kernel.NewMoney(source, amount)
	if err != nil {
		return corrupt(err)
	}
	return paymentengine.RestoreIntent(paymentengine.StoredIntent{
		ID: intentID,
		Terms: paymentengine.Terms{
			AgentID:     agentID,
			Payer:       paymentengine.AccountRef{Network: source.Network(), Address: payer},
			Payee:       paymentengine.AccountRef{Network: destination.Network(), Address: payee},
			Amount:      money,
			Destination: destination,
			Protocol:    paymentengine.ProtocolContext{Kind: paymentengine.ProtocolKind(protoKind), Reference: protoRef},
			ExpiresAt:   expires,
		},
		State:     lifecycle.State(state),
		CreatedAt: created,
		UpdatedAt: updated,
	})
}

func asset(network, id string, decimals int16) (kernel.Asset, error) {
	n, err := kernel.ParseNetwork(network)
	if err != nil {
		return kernel.Asset{}, err
	}
	if decimals < 0 || decimals > 255 {
		return kernel.Asset{}, fmt.Errorf("decimals %d out of range", decimals)
	}
	return kernel.NewAsset(n, id, uint8(decimals))
}
