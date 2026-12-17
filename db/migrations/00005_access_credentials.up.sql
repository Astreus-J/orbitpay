-- access_credentials: the API credentials of agents and approvers. The database never holds a
-- credential, only a keyed hash of its secret part (verifier_hash: HMAC-SHA256 under a key that
-- lives outside the database, docs/decisions/0018-api-credentials.md), so a copy of this table
-- cannot be replayed against the API and cannot be checked against guesses without that key.
--
-- A credential has exactly one scope, so an agent credential can never act as an approver:
--   agent     subject_id is an agent id (agt_...)     creates and reads that agent's intents
--   approver  subject_id is an approver id (apv_...)  decides approval requests (EPIC-06)
--
-- The API role can only read this table. Creating and revoking credentials is an operator action
-- (apps/credctl) under the owner role: a compromised API process cannot mint itself an approver
-- credential. The only change a row can ever get is its revocation, once; a trigger refuses
-- everything else for every role, the owner included.
CREATE TABLE access_credentials (
	id            text        NOT NULL,
	scope         text        NOT NULL,
	subject_id    text        NOT NULL,
	verifier_hash text        NOT NULL,
	created_at    timestamptz NOT NULL,
	revoked_at    timestamptz,

	CONSTRAINT access_credentials_pkey PRIMARY KEY (id),
	CONSTRAINT access_credentials_id_format CHECK (id ~ '^crd_[a-z2-7]{26}$'),
	CONSTRAINT access_credentials_scope_valid CHECK (scope IN ('agent', 'approver')),
	-- The subject is of the kind the scope names.
	CONSTRAINT access_credentials_subject_matches_scope CHECK (
		(scope = 'agent' AND subject_id ~ '^agt_[a-z2-7]{26}$')
		OR (scope = 'approver' AND subject_id ~ '^apv_[a-z2-7]{26}$')
	),
	CONSTRAINT access_credentials_hash_format CHECK (verifier_hash ~ '^[0-9a-f]{64}$'),
	CONSTRAINT access_credentials_revoked_not_before_creation CHECK (revoked_at IS NULL OR revoked_at >= created_at)
);

-- Revoking everything a subject holds is a lookup by subject.
CREATE INDEX access_credentials_subject_idx ON access_credentials (subject_id);

CREATE FUNCTION access_credentials_guard_change() RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
	IF TG_OP = 'UPDATE'
		AND OLD.revoked_at IS NULL AND NEW.revoked_at IS NOT NULL
		AND NEW.id = OLD.id AND NEW.scope = OLD.scope AND NEW.subject_id = OLD.subject_id
		AND NEW.verifier_hash = OLD.verifier_hash AND NEW.created_at = OLD.created_at
	THEN
		RETURN NEW;
	END IF;
	RAISE EXCEPTION 'access_credentials: % is not allowed (a credential can only be revoked, once)', TG_OP
		USING ERRCODE = 'restrict_violation';
END
$$;

CREATE TRIGGER access_credentials_guard_update_delete
	BEFORE UPDATE OR DELETE ON access_credentials
	FOR EACH ROW EXECUTE FUNCTION access_credentials_guard_change();

CREATE TRIGGER access_credentials_no_truncate
	BEFORE TRUNCATE ON access_credentials
	FOR EACH STATEMENT EXECUTE FUNCTION access_credentials_guard_change();

REVOKE ALL ON FUNCTION access_credentials_guard_change() FROM PUBLIC;

-- Read only. A credential is created and revoked by the operator, never by the API process.
GRANT SELECT ON access_credentials TO orbitpay_api;
