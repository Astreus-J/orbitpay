-- core_idempotency_keys: one row per (agent, Idempotency-Key). The primary key is what makes
-- two parallel creates with the same key produce one intent: the second insert fails.
--
-- request_digest is the SHA-256 (lower-case hex) of the canonical request body, so a replay
-- with the same key and a different body can be told apart (E02-05).
CREATE TABLE core_idempotency_keys (
	agent_id        text        NOT NULL,
	idempotency_key text        NOT NULL,
	request_digest  text        NOT NULL,
	intent_id       text        NOT NULL,
	created_at      timestamptz NOT NULL,

	CONSTRAINT core_idempotency_keys_pkey PRIMARY KEY (agent_id, idempotency_key),
	-- An intent is created by exactly one key.
	CONSTRAINT core_idempotency_keys_intent_key UNIQUE (intent_id),
	-- The intent must belong to the same agent as the key.
	CONSTRAINT core_idempotency_keys_intent_fkey FOREIGN KEY (intent_id, agent_id)
		REFERENCES core_payment_intents (id, agent_id),

	CONSTRAINT core_idempotency_keys_agent_format CHECK (agent_id ~ '^agt_[a-z2-7]{26}$'),
	-- Printable ASCII without spaces, at most 255 bytes: the outer bound; the API may be stricter.
	CONSTRAINT core_idempotency_keys_key_format CHECK (idempotency_key ~ '^[!-~]{1,255}$'),
	CONSTRAINT core_idempotency_keys_digest_format CHECK (request_digest ~ '^[0-9a-f]{64}$')
);

-- No UPDATE and no DELETE: a key is a permanent fact until a retention policy exists.
GRANT SELECT, INSERT ON core_idempotency_keys TO orbitpay_api;
