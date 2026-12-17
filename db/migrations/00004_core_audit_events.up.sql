-- core_audit_events: append-only record of what changed an intent, and who changed it.
--
-- Append-only is enforced twice: the API role has no UPDATE, DELETE or TRUNCATE privilege, and
-- triggers refuse all three for every role, the owner included. (A superuser or the table
-- owner can still drop the triggers; that is a schema change and shows up in review.)
--
-- Events are hash-chained per intent (docs/decisions/0009-settlement-verification-model.md): each
-- event carries the hash of the one before it, 64 zeros for the first. The unique constraint on
-- (intent_id, prev_hash) means the chain cannot fork. Computing and verifying the hashes is the
-- application's job; the database guarantees the shape and that the history is not rewritten.
--
-- There is no free-form column (no JSON, no message): an event is a closed set of codes, so it
-- cannot be used to carry key material or personal data.
CREATE TABLE core_audit_events (
	seq         bigint      GENERATED ALWAYS AS IDENTITY,
	intent_id   text        NOT NULL,
	event_type  text        NOT NULL,
	actor       text        NOT NULL,
	from_state  text,
	to_state    text,
	reason_code text,
	prev_hash   text        NOT NULL,
	hash        text        NOT NULL,
	occurred_at timestamptz NOT NULL,

	CONSTRAINT core_audit_events_pkey PRIMARY KEY (seq),
	CONSTRAINT core_audit_events_intent_fkey FOREIGN KEY (intent_id) REFERENCES core_payment_intents (id),
	-- One successor per event, so the chain of an intent is a line, not a tree.
	CONSTRAINT core_audit_events_chain_key UNIQUE (intent_id, prev_hash),
	CONSTRAINT core_audit_events_hash_key UNIQUE (hash),

	CONSTRAINT core_audit_events_event_type_format CHECK (event_type ~ '^[a-z][a-z0-9_]{0,31}(\.[a-z][a-z0-9_]{0,31}){0,3}$'),
	-- "agent:<agent id>" or "system:<component>".
	CONSTRAINT core_audit_events_actor_format CHECK (actor ~ '^(agent|system):[A-Za-z0-9_.-]{1,64}$'),
	CONSTRAINT core_audit_events_from_state_valid CHECK (from_state IS NULL OR from_state IN (
		'REQUESTED', 'AUTHORIZED', 'SUBMITTED', 'SOURCE_CHAIN_CONFIRMED',
		'MESSAGE_DELIVERED', 'DESTINATION_CHAIN_SETTLED', 'VERIFIED', 'FAILED'
	)),
	CONSTRAINT core_audit_events_to_state_valid CHECK (to_state IS NULL OR to_state IN (
		'REQUESTED', 'AUTHORIZED', 'SUBMITTED', 'SOURCE_CHAIN_CONFIRMED',
		'MESSAGE_DELIVERED', 'DESTINATION_CHAIN_SETTLED', 'VERIFIED', 'FAILED'
	)),
	-- A transition has both ends; a creation has only the state it starts in.
	CONSTRAINT core_audit_events_from_needs_to CHECK (from_state IS NULL OR to_state IS NOT NULL),
	CONSTRAINT core_audit_events_reason_format CHECK (reason_code IS NULL OR reason_code ~ '^[a-z0-9_.]{1,64}$'),
	CONSTRAINT core_audit_events_prev_hash_format CHECK (prev_hash ~ '^[0-9a-f]{64}$'),
	CONSTRAINT core_audit_events_hash_format CHECK (hash ~ '^[0-9a-f]{64}$')
);

CREATE FUNCTION core_audit_events_refuse_change() RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
	RAISE EXCEPTION 'core_audit_events is append-only: % is not allowed', TG_OP
		USING ERRCODE = 'restrict_violation';
END
$$;

CREATE TRIGGER core_audit_events_no_update_delete
	BEFORE UPDATE OR DELETE ON core_audit_events
	FOR EACH ROW EXECUTE FUNCTION core_audit_events_refuse_change();

CREATE TRIGGER core_audit_events_no_truncate
	BEFORE TRUNCATE ON core_audit_events
	FOR EACH STATEMENT EXECUTE FUNCTION core_audit_events_refuse_change();

REVOKE ALL ON FUNCTION core_audit_events_refuse_change() FROM PUBLIC;

GRANT SELECT, INSERT ON core_audit_events TO orbitpay_api;
