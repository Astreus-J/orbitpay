-- Schema tests: every constraint, and the API role's privileges, against a database that
-- scripts/migrate/schematest.sh has just migrated with scripts/migrate.sh. Each case states the
-- SQLSTATE and the constraint that must fire, so a row that fails for another reason is a failure.
--
-- Everything runs in one transaction that is rolled back. The first failure stops the run.
--
-- scripts/migrate/schematest.sh also checks that every constraint of the core_ tables is named in
-- this file, so a constraint added by a later migration cannot go untested. Two cannot be reached
-- by a statement that a stronger constraint does not stop first, so they are named here instead:
--   core_payment_intents_id_agent_key  (UNIQUE (id, agent_id): implied by the primary key; it exists so
--                                       that core_idempotency_keys_intent_fkey can refer to it)
--   core_audit_events_pkey             (the generated seq: its uniqueness follows from the identity)

\set ON_ERROR_STOP on
\set QUIET on
BEGIN;

-- Run as the migrating role, with SET ROLE for the API's privileges.
GRANT orbitpay_api TO CURRENT_USER;

-- ---------------------------------------------------------------- helpers
-- t_expect: the statement must fail with this SQLSTATE and this constraint ('' for none).
CREATE FUNCTION t_expect(label text, want_state text, want_constraint text, stmt text, as_role text DEFAULT NULL)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
	got_state text;
	got_constraint text;
	got_msg text;
BEGIN
	BEGIN
		IF as_role IS NOT NULL THEN EXECUTE format('SET LOCAL ROLE %I', as_role); END IF;
		EXECUTE stmt;
	EXCEPTION WHEN OTHERS THEN
		GET STACKED DIAGNOSTICS got_constraint = CONSTRAINT_NAME, got_msg = MESSAGE_TEXT;
		got_state := SQLSTATE;
		IF got_state = want_state AND coalesce(got_constraint, '') = want_constraint THEN
			RAISE NOTICE 'ok    %', label;
			RETURN;
		END IF;
		RAISE EXCEPTION 'FAIL  %: wanted % [%], got % [%]: %', label, want_state, want_constraint, got_state, coalesce(got_constraint, ''), got_msg;
	END;
	RAISE EXCEPTION 'FAIL  %: the statement succeeded', label;
END $$;

-- t_ok: the statement must succeed.
CREATE FUNCTION t_ok(label text, stmt text, as_role text DEFAULT NULL)
RETURNS void LANGUAGE plpgsql AS $$
BEGIN
	IF as_role IS NOT NULL THEN EXECUTE format('SET LOCAL ROLE %I', as_role); END IF;
	EXECUTE stmt;
	IF as_role IS NOT NULL THEN RESET ROLE; END IF;
	RAISE NOTICE 'ok    %', label;
EXCEPTION WHEN OTHERS THEN
	RAISE EXCEPTION 'FAIL  %: %  [%]', label, SQLERRM, SQLSTATE;
END $$;

-- t_true: a fact about the schema.
CREATE FUNCTION t_true(label text, cond boolean) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
	IF cond IS TRUE THEN RAISE NOTICE 'ok    %', label; ELSE RAISE EXCEPTION 'FAIL  %', label; END IF;
END $$;

CREATE FUNCTION t_pid(c text) RETURNS text LANGUAGE sql IMMUTABLE AS $$ SELECT 'pi_' || repeat(c, 26) $$;
CREATE FUNCTION t_aid(c text) RETURNS text LANGUAGE sql IMMUTABLE AS $$ SELECT 'agt_' || repeat(c, 26) $$;

-- t_intent: a valid single-chain intent unless an argument says otherwise.
CREATE FUNCTION t_intent(
	p_id text DEFAULT t_pid('a'), p_agent text DEFAULT t_aid('a'),
	p_state text DEFAULT 'REQUESTED', p_route text DEFAULT 'SINGLE_CHAIN',
	p_payer text DEFAULT 'GPAYER', p_payee text DEFAULT 'GPAYEE',
	p_src_net text DEFAULT 'stellar:testnet', p_src_asset text DEFAULT 'USDC:GISSUER', p_src_dec int DEFAULT 7,
	p_amount bigint DEFAULT 10000000,
	p_dst_net text DEFAULT 'stellar:testnet', p_dst_asset text DEFAULT 'USDC:GISSUER', p_dst_dec int DEFAULT 7,
	p_proto text DEFAULT 'direct', p_ref text DEFAULT '',
	p_expires timestamptz DEFAULT '2030-01-02 00:00:00+00',
	p_created timestamptz DEFAULT '2030-01-01 00:00:00+00',
	p_updated timestamptz DEFAULT '2030-01-01 00:00:00+00'
) RETURNS void LANGUAGE sql AS $$
	INSERT INTO core_payment_intents (id, agent_id, state, route_kind, payer_address, payee_address,
		source_network, source_asset_id, source_decimals, amount,
		destination_network, destination_asset_id, destination_decimals,
		protocol_kind, protocol_reference, expires_at, created_at, updated_at)
	VALUES (p_id, p_agent, p_state, p_route, p_payer, p_payee,
		p_src_net, p_src_asset, p_src_dec, p_amount,
		p_dst_net, p_dst_asset, p_dst_dec,
		p_proto, p_ref, p_expires, p_created, p_updated)
$$;

-- t_at: an intent of the given route, walked through legal moves to the given state.
CREATE FUNCTION t_at(p_id text, p_route text, p_state text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
	path text[];
	s text;
BEGIN
	IF p_route = 'SINGLE_CHAIN' THEN
		PERFORM t_intent(p_id => p_id);
		path := ARRAY['AUTHORIZED', 'SUBMITTED', 'SOURCE_CHAIN_CONFIRMED', 'VERIFIED'];
	ELSE
		PERFORM t_intent(p_id => p_id, p_route => 'CROSS_CHAIN', p_dst_net => 'eip155:11155111', p_dst_asset => 'USDC:0xabc', p_dst_dec => 6, p_payee => '0xPAYEE');
		path := ARRAY['AUTHORIZED', 'SUBMITTED', 'SOURCE_CHAIN_CONFIRMED', 'MESSAGE_DELIVERED', 'DESTINATION_CHAIN_SETTLED', 'VERIFIED'];
	END IF;
	IF p_state = 'FAILED' THEN
		UPDATE core_payment_intents SET state = 'FAILED' WHERE id = p_id;
		RETURN;
	END IF;
	IF p_state = 'REQUESTED' THEN RETURN; END IF;
	FOREACH s IN ARRAY path LOOP
		UPDATE core_payment_intents SET state = s WHERE id = p_id;
		EXIT WHEN s = p_state;
	END LOOP;
END $$;

CREATE FUNCTION t_key(p_agent text, p_key text, p_intent text, p_digest text DEFAULT repeat('a', 64))
RETURNS void LANGUAGE sql AS $$
	INSERT INTO core_idempotency_keys (agent_id, idempotency_key, request_digest, intent_id, created_at)
	VALUES (p_agent, p_key, p_digest, p_intent, '2030-01-01 00:00:00+00')
$$;

CREATE FUNCTION t_cred(p_id text DEFAULT 'crd_' || repeat('a', 26), p_scope text DEFAULT 'agent', p_subject text DEFAULT t_aid('a'),
	p_hash text DEFAULT repeat('a', 64), p_revoked timestamptz DEFAULT NULL)
RETURNS void LANGUAGE sql AS $$
	INSERT INTO access_credentials (id, scope, subject_id, verifier_hash, created_at, revoked_at)
	VALUES (p_id, p_scope, p_subject, p_hash, '2030-01-01 00:00:00+00', p_revoked)
$$;

CREATE FUNCTION t_event(
	p_intent text, p_type text DEFAULT 'intent.created', p_actor text DEFAULT 'system:test',
	p_from text DEFAULT NULL, p_to text DEFAULT 'REQUESTED', p_reason text DEFAULT NULL,
	p_prev text DEFAULT repeat('0', 64), p_hash text DEFAULT repeat('a', 64)
) RETURNS void LANGUAGE sql AS $$
	INSERT INTO core_audit_events (intent_id, event_type, actor, from_state, to_state, reason_code, prev_hash, hash, occurred_at)
	VALUES (p_intent, p_type, p_actor, p_from, p_to, p_reason, p_prev, p_hash, '2030-01-01 00:00:00+00')
$$;

-- ---------------------------------------------------------------- 1. payment intents
SELECT t_ok('a valid single-chain intent is accepted', $$SELECT t_intent()$$);
SELECT t_ok('a second intent of the same agent', $$SELECT t_intent(p_id => t_pid('b'))$$);
SELECT t_ok('an intent of another agent', $$SELECT t_intent(p_id => t_pid('c'), p_agent => t_aid('b'))$$);
SELECT t_ok('a valid cross-chain intent is accepted', $$SELECT t_intent(p_id => t_pid('d'), p_route => 'CROSS_CHAIN',
	p_dst_net => 'eip155:11155111', p_dst_asset => 'USDC:0xabc', p_dst_dec => 6, p_payee => '0xPAYEE')$$);
SELECT t_ok('an x402 intent with a reference', $$SELECT t_intent(p_id => t_pid('e'), p_proto => 'x402', p_ref => 'req-1')$$);

-- A new intent starts in REQUESTED; the trigger refuses every other state.
DO $$
DECLARE s text;
BEGIN
	FOREACH s IN ARRAY ARRAY['AUTHORIZED','SUBMITTED','SOURCE_CHAIN_CONFIRMED','MESSAGE_DELIVERED','DESTINATION_CHAIN_SETTLED','VERIFIED','FAILED','BOGUS'] LOOP
		PERFORM t_expect('a new intent in ' || s || ' is refused', '23514', 'core_payment_intents_guard_state', format('SELECT t_intent(p_id => t_pid(%L), p_state => %L)', 'z', s));
	END LOOP;
END $$;

-- The check constraint is the second layer: with the trigger off it alone limits the state to the
-- eight lifecycle states.
ALTER TABLE core_payment_intents DISABLE TRIGGER core_payment_intents_guard_state;
DO $$
DECLARE s text; i int := 0;
BEGIN
	FOREACH s IN ARRAY ARRAY['REQUESTED','AUTHORIZED','SUBMITTED','SOURCE_CHAIN_CONFIRMED','MESSAGE_DELIVERED','DESTINATION_CHAIN_SETTLED','VERIFIED','FAILED'] LOOP
		i := i + 1;
		PERFORM t_ok('state ' || s || ' passes the check constraint', format('SELECT t_intent(p_id => t_pid(%L), p_state => %L)', substr('fghijklm', i, 1), s));
	END LOOP;
END $$;
SELECT t_expect('an unknown state is refused', '23514', 'core_payment_intents_state_valid', $$SELECT t_intent(p_id => t_pid('z'), p_state => 'BOGUS')$$);
SELECT t_expect('a state in lower case is refused', '23514', 'core_payment_intents_state_valid', $$SELECT t_intent(p_id => t_pid('z'), p_state => 'requested')$$);
SELECT t_expect('PENDING_APPROVAL is not a state', '23514', 'core_payment_intents_state_valid', $$SELECT t_intent(p_id => t_pid('z'), p_state => 'PENDING_APPROVAL')$$);
ALTER TABLE core_payment_intents ENABLE TRIGGER core_payment_intents_guard_state;

-- Every move of every route, against the lifecycle table (docs/architecture/payment-lifecycle.md):
-- a state changes only along it, any non-terminal state may fail, a terminal state never changes.
DO $$
DECLARE
	legal text[] := ARRAY[
		'SINGLE_CHAIN:REQUESTED:AUTHORIZED', 'SINGLE_CHAIN:AUTHORIZED:SUBMITTED',
		'SINGLE_CHAIN:SUBMITTED:SOURCE_CHAIN_CONFIRMED', 'SINGLE_CHAIN:SOURCE_CHAIN_CONFIRMED:VERIFIED',
		'CROSS_CHAIN:REQUESTED:AUTHORIZED', 'CROSS_CHAIN:AUTHORIZED:SUBMITTED',
		'CROSS_CHAIN:SUBMITTED:SOURCE_CHAIN_CONFIRMED', 'CROSS_CHAIN:SOURCE_CHAIN_CONFIRMED:MESSAGE_DELIVERED',
		'CROSS_CHAIN:SOURCE_CHAIN_CONFIRMED:DESTINATION_CHAIN_SETTLED', 'CROSS_CHAIN:MESSAGE_DELIVERED:DESTINATION_CHAIN_SETTLED',
		'CROSS_CHAIN:DESTINATION_CHAIN_SETTLED:VERIFIED'];
	states text[] := ARRAY['REQUESTED','AUTHORIZED','SUBMITTED','SOURCE_CHAIN_CONFIRMED','MESSAGE_DELIVERED','DESTINATION_CHAIN_SETTLED','VERIFIED','FAILED'];
	routes text[] := ARRAY['SINGLE_CHAIN','CROSS_CHAIN'];
	r int; f int; t int; v_route text; v_from text; v_to text; v_id text;
	should boolean; did boolean; cname text; n int := 0;
BEGIN
	FOR r IN 1..2 LOOP
		FOR f IN 1..8 LOOP
			v_route := routes[r];
			v_from := states[f];
			CONTINUE WHEN v_route = 'SINGLE_CHAIN' AND v_from IN ('MESSAGE_DELIVERED', 'DESTINATION_CHAIN_SETTLED');
			FOR t IN 1..8 LOOP
				v_to := states[t];
				v_id := 'pi_' || repeat('t', 23) || chr(96 + r) || chr(96 + f) || chr(96 + t);
				PERFORM t_at(v_id, v_route, v_from);
				should := v_from NOT IN ('VERIFIED', 'FAILED')
					AND (v_to = v_from OR v_to = 'FAILED' OR (v_route || ':' || v_from || ':' || v_to) = ANY (legal));
				BEGIN
					UPDATE core_payment_intents SET state = v_to WHERE id = v_id;
					did := true;
				EXCEPTION WHEN check_violation THEN
					did := false;
					GET STACKED DIAGNOSTICS cname = CONSTRAINT_NAME;
					IF cname IS DISTINCT FROM 'core_payment_intents_guard_state' THEN
						RAISE EXCEPTION 'FAIL  %: % to % was refused by % instead of the guard', v_route, v_from, v_to, cname;
					END IF;
				END;
				IF did <> should THEN
					RAISE EXCEPTION 'FAIL  %: % to % % but should have been %', v_route, v_from, v_to,
						CASE WHEN did THEN 'was allowed' ELSE 'was refused' END, CASE WHEN should THEN 'allowed' ELSE 'refused' END;
				END IF;
				n := n + 1;
			END LOOP;
		END LOOP;
	END LOOP;
	RAISE NOTICE 'ok    all % moves between states behave as the lifecycle table says', n;
END $$;
SELECT t_ok('a legal walk: REQUESTED to VERIFIED, single-chain', $$SELECT t_at(t_pid('s'), 'SINGLE_CHAIN', 'VERIFIED')$$);
SELECT t_ok('a legal walk: REQUESTED to VERIFIED, cross-chain', $$SELECT t_at(t_pid('u'), 'CROSS_CHAIN', 'VERIFIED')$$);
SELECT t_expect('a verified intent cannot go back to REQUESTED', '23514', 'core_payment_intents_guard_state', $$UPDATE core_payment_intents SET state = 'REQUESTED' WHERE id = t_pid('s')$$);
SELECT t_expect('a verified intent cannot even touch updated_at', '23514', 'core_payment_intents_guard_state', $$UPDATE core_payment_intents SET updated_at = '2030-01-01 05:00:00+00' WHERE id = t_pid('s')$$);

SELECT t_true('amounts are bigint', (SELECT data_type FROM information_schema.columns WHERE table_name = 'core_payment_intents' AND column_name = 'amount') = 'bigint');
SELECT t_ok('the largest amount (int64) is accepted', $$SELECT t_intent(p_id => t_pid('n'), p_amount => 9223372036854775807)$$);
SELECT t_expect('a zero amount is refused', '23514', 'core_payment_intents_amount_positive', $$SELECT t_intent(p_id => t_pid('z'), p_amount => 0)$$);
SELECT t_expect('a negative amount is refused', '23514', 'core_payment_intents_amount_positive', $$SELECT t_intent(p_id => t_pid('z'), p_amount => -1)$$);
SELECT t_expect('a missing agent is refused', '23502', '', $$SELECT t_intent(p_id => t_pid('z'), p_agent => NULL)$$);

SELECT t_expect('an intent id of another kind is refused', '23514', 'core_payment_intents_id_format', $$SELECT t_intent(p_id => t_aid('z'))$$);
SELECT t_expect('a short intent id is refused', '23514', 'core_payment_intents_id_format', $$SELECT t_intent(p_id => 'pi_abc')$$);
SELECT t_expect('an intent id in upper case is refused', '23514', 'core_payment_intents_id_format', $$SELECT t_intent(p_id => upper(t_pid('z')))$$);
SELECT t_expect('an agent id of another kind is refused', '23514', 'core_payment_intents_agent_format', $$SELECT t_intent(p_id => t_pid('z'), p_agent => t_pid('z'))$$);
SELECT t_expect('a duplicate intent id is refused', '23505', 'core_payment_intents_pkey', $$SELECT t_intent()$$);

SELECT t_expect('an unknown route is refused', '23514', 'core_payment_intents_route_valid', $$SELECT t_intent(p_id => t_pid('z'), p_route => 'DIAGONAL')$$);
SELECT t_expect('single-chain to another network is refused', '23514', 'core_payment_intents_terms_route_matches_assets',
	$$SELECT t_intent(p_id => t_pid('z'), p_dst_net => 'eip155:11155111')$$);
SELECT t_expect('single-chain to another asset (a swap) is refused', '23514', 'core_payment_intents_terms_route_matches_assets',
	$$SELECT t_intent(p_id => t_pid('z'), p_dst_asset => 'EURC:GISSUER')$$);
SELECT t_expect('single-chain with other decimals is refused', '23514', 'core_payment_intents_terms_route_matches_assets',
	$$SELECT t_intent(p_id => t_pid('z'), p_dst_dec => 6)$$);
SELECT t_expect('cross-chain on one network is refused', '23514', 'core_payment_intents_terms_route_matches_assets',
	$$SELECT t_intent(p_id => t_pid('z'), p_route => 'CROSS_CHAIN')$$);
SELECT t_expect('payer and payee the same account is refused', '23514', 'core_payment_intents_payer_is_not_payee',
	$$SELECT t_intent(p_id => t_pid('z'), p_payee => 'GPAYER')$$);
SELECT t_ok('the same address on two networks is two accounts', $$SELECT t_intent(p_id => t_pid('o'), p_route => 'CROSS_CHAIN',
	p_dst_net => 'eip155:11155111', p_dst_asset => 'USDC:0xabc', p_dst_dec => 6, p_payee => 'GPAYER')$$);

SELECT t_expect('an empty payer address is refused', '23514', 'core_payment_intents_payer_length', $$SELECT t_intent(p_id => t_pid('z'), p_payer => '')$$);
SELECT t_expect('a payee address over 256 bytes is refused', '23514', 'core_payment_intents_payee_length', $$SELECT t_intent(p_id => t_pid('z'), p_payee => repeat('x', 257))$$);
SELECT t_ok('a payee address of 256 bytes is accepted', $$SELECT t_intent(p_id => t_pid('p'), p_payee => repeat('x', 256))$$);
SELECT t_expect('a malformed source network is refused', '23514', 'core_payment_intents_source_network_format',
	$$SELECT t_intent(p_id => t_pid('z'), p_src_net => 'Stellar:Testnet')$$);
SELECT t_expect('a malformed destination network is refused', '23514', 'core_payment_intents_destination_network_format',
	$$SELECT t_intent(p_id => t_pid('z'), p_route => 'CROSS_CHAIN', p_dst_net => 'eip155:')$$);
SELECT t_expect('an asset id with a space is refused', '23514', 'core_payment_intents_source_asset_format',
	$$SELECT t_intent(p_id => t_pid('z'), p_src_asset => 'USDC GISSUER')$$);
SELECT t_expect('a destination asset id with a space is refused', '23514', 'core_payment_intents_destination_asset_format',
	$$SELECT t_intent(p_id => t_pid('z'), p_route => 'CROSS_CHAIN', p_dst_net => 'eip155:11155111', p_dst_asset => 'USDC 0xabc')$$);
SELECT t_expect('decimals above 18 are refused', '23514', 'core_payment_intents_source_decimals_range',
	$$SELECT t_intent(p_id => t_pid('z'), p_src_dec => 19)$$);
SELECT t_expect('negative decimals are refused', '23514', 'core_payment_intents_destination_decimals_range',
	$$SELECT t_intent(p_id => t_pid('z'), p_route => 'CROSS_CHAIN', p_dst_net => 'eip155:11155111', p_dst_dec => (-1)::smallint)$$);

SELECT t_expect('an MPP intent is refused (its gate has not passed)', '23514', 'core_payment_intents_protocol_valid', $$SELECT t_intent(p_id => t_pid('z'), p_proto => 'mpp', p_ref => 'x')$$);
SELECT t_expect('a direct intent with a reference is refused', '23514', 'core_payment_intents_protocol_valid', $$SELECT t_intent(p_id => t_pid('z'), p_ref => 'x')$$);
SELECT t_expect('an x402 intent without a reference is refused', '23514', 'core_payment_intents_protocol_valid', $$SELECT t_intent(p_id => t_pid('z'), p_proto => 'x402')$$);
SELECT t_expect('an x402 reference over 256 bytes is refused', '23514', 'core_payment_intents_protocol_valid', $$SELECT t_intent(p_id => t_pid('z'), p_proto => 'x402', p_ref => repeat('r', 257))$$);

SELECT t_expect('an intent that expires at creation is refused', '23514', 'core_payment_intents_expires_after_creation',
	$$SELECT t_intent(p_id => t_pid('z'), p_expires => '2030-01-01 00:00:00+00')$$);
SELECT t_expect('updated_at before created_at is refused', '23514', 'core_payment_intents_updated_not_before_creation',
	$$SELECT t_intent(p_id => t_pid('z'), p_updated => '2029-12-31 00:00:00+00')$$);

-- ---------------------------------------------------------------- 2. idempotency keys
SELECT t_ok('a key for an intent is accepted', $$SELECT t_key(t_aid('a'), 'key-1', t_pid('a'))$$);
SELECT t_expect('the same key for the same agent is refused, whatever the body digest', '23505', 'core_idempotency_keys_pkey', $$SELECT t_key(t_aid('a'), 'key-1', t_pid('b'), repeat('b', 64))$$);
SELECT t_ok('the same key for another agent is a different key', $$SELECT t_key(t_aid('b'), 'key-1', t_pid('c'))$$);
SELECT t_ok('a second key for another intent of the agent', $$SELECT t_key(t_aid('a'), 'key-2', t_pid('b'))$$);
SELECT t_expect('a second key for an intent that has one is refused', '23505', 'core_idempotency_keys_intent_key', $$SELECT t_key(t_aid('a'), 'key-3', t_pid('a'))$$);
SELECT t_expect('a key that points at another agent''s intent is refused', '23503', 'core_idempotency_keys_intent_fkey', $$SELECT t_key(t_aid('b'), 'key-4', t_pid('d'))$$);
SELECT t_expect('a key for an intent that does not exist is refused', '23503', 'core_idempotency_keys_intent_fkey', $$SELECT t_key(t_aid('a'), 'key-5', t_pid('y'))$$);
SELECT t_expect('a digest in upper case is refused', '23514', 'core_idempotency_keys_digest_format', $$SELECT t_key(t_aid('a'), 'key-6', t_pid('e'), repeat('A', 64))$$);
SELECT t_expect('a short digest is refused', '23514', 'core_idempotency_keys_digest_format', $$SELECT t_key(t_aid('a'), 'key-6', t_pid('e'), 'abc')$$);
SELECT t_expect('an empty key is refused', '23514', 'core_idempotency_keys_key_format', $$SELECT t_key(t_aid('a'), '', t_pid('e'))$$);
SELECT t_expect('a key with a space is refused', '23514', 'core_idempotency_keys_key_format', $$SELECT t_key(t_aid('a'), 'a b', t_pid('e'))$$);
SELECT t_expect('a key over 255 bytes is refused', '23514', 'core_idempotency_keys_key_format', $$SELECT t_key(t_aid('a'), repeat('k', 256), t_pid('e'))$$);
SELECT t_ok('a key of 255 bytes is accepted', $$SELECT t_key(t_aid('a'), repeat('k', 255), t_pid('e'))$$);
SELECT t_expect('an agent id of another kind is refused', '23514', 'core_idempotency_keys_agent_format', $$SELECT t_key(t_pid('a'), 'key-7', t_pid('f'))$$);

-- ---------------------------------------------------------------- 3. audit events
SELECT t_ok('a creation event is accepted', $$SELECT t_event(t_pid('a'))$$);
SELECT t_ok('a transition event chained to it', $$SELECT t_event(t_pid('a'), 'intent.state_changed', 'agent:' || t_aid('a'), 'REQUESTED', 'AUTHORIZED', 'policy.approved', repeat('a', 64), repeat('b', 64))$$);
SELECT t_expect('a second event with the same predecessor (a fork) is refused', '23505', 'core_audit_events_chain_key',
	$$SELECT t_event(t_pid('a'), p_hash => repeat('c', 64))$$);
SELECT t_expect('a repeated hash is refused', '23505', 'core_audit_events_hash_key', $$SELECT t_event(t_pid('b'), p_hash => repeat('a', 64))$$);
SELECT t_ok('the first event of another intent starts its own chain', $$SELECT t_event(t_pid('b'), p_hash => repeat('d', 64))$$);
SELECT t_expect('an event for an unknown intent is refused', '23503', 'core_audit_events_intent_fkey', $$SELECT t_event(t_pid('y'), p_hash => repeat('e', 64))$$);
SELECT t_expect('an unknown to_state is refused', '23514', 'core_audit_events_to_state_valid', $$SELECT t_event(t_pid('b'), p_to => 'BOGUS', p_prev => repeat('d', 64), p_hash => repeat('e', 64))$$);
SELECT t_expect('an unknown from_state is refused', '23514', 'core_audit_events_from_state_valid', $$SELECT t_event(t_pid('b'), p_from => 'BOGUS', p_prev => repeat('d', 64), p_hash => repeat('e', 64))$$);
SELECT t_expect('a from_state without a to_state is refused', '23514', 'core_audit_events_from_needs_to', $$SELECT t_event(t_pid('b'), p_from => 'REQUESTED', p_to => NULL, p_prev => repeat('d', 64), p_hash => repeat('e', 64))$$);
SELECT t_expect('an event type with spaces is refused', '23514', 'core_audit_events_event_type_format', $$SELECT t_event(t_pid('b'), p_type => 'private key leaked', p_prev => repeat('d', 64), p_hash => repeat('e', 64))$$);
SELECT t_expect('an actor that is not agent: or system: is refused', '23514', 'core_audit_events_actor_format', $$SELECT t_event(t_pid('b'), p_actor => 'root', p_prev => repeat('d', 64), p_hash => repeat('e', 64))$$);
SELECT t_expect('a free-text reason is refused', '23514', 'core_audit_events_reason_format', $$SELECT t_event(t_pid('b'), p_reason => 'seed words: abandon abandon', p_prev => repeat('d', 64), p_hash => repeat('e', 64))$$);
SELECT t_expect('a hash that is not 64 hex characters is refused', '23514', 'core_audit_events_hash_format', $$SELECT t_event(t_pid('b'), p_prev => repeat('d', 64), p_hash => 'xyz')$$);
SELECT t_expect('a previous hash that is not 64 hex characters is refused', '23514', 'core_audit_events_prev_hash_format', $$SELECT t_event(t_pid('b'), p_prev => 'xyz', p_hash => repeat('e', 64))$$);
SELECT t_expect('the sequence number cannot be chosen', '428C9', '',
	$$INSERT INTO core_audit_events (seq, intent_id, event_type, actor, prev_hash, hash, occurred_at) VALUES (1, t_pid('b'), 'intent.created', 'system:test', repeat('d', 64), repeat('e', 64), now())$$);

-- ---------------------------------------------------------------- 3b. credentials
SELECT t_ok('an agent credential is accepted', $$SELECT t_cred()$$);
SELECT t_ok('an approver credential is accepted', $$SELECT t_cred('crd_' || repeat('b', 26), 'approver', 'apv_' || repeat('a', 26))$$);
SELECT t_expect('a second credential with the same id is refused', '23505', 'access_credentials_pkey', $$SELECT t_cred()$$);
SELECT t_expect('an id of another kind is refused', '23514', 'access_credentials_id_format', $$SELECT t_cred(t_pid('c'))$$);
SELECT t_expect('an id with upper-case letters is refused', '23514', 'access_credentials_id_format', $$SELECT t_cred('crd_' || repeat('A', 26))$$);
SELECT t_expect('an unknown scope is refused', '23514', 'access_credentials_scope_valid', $$SELECT t_cred('crd_' || repeat('c', 26), 'admin')$$);
SELECT t_expect('an agent credential for an approver subject is refused', '23514', 'access_credentials_subject_matches_scope',
	$$SELECT t_cred('crd_' || repeat('c', 26), 'agent', 'apv_' || repeat('a', 26))$$);
SELECT t_expect('an approver credential for an agent subject is refused', '23514', 'access_credentials_subject_matches_scope',
	$$SELECT t_cred('crd_' || repeat('c', 26), 'approver', t_aid('a'))$$);
SELECT t_expect('a subject that is not an id is refused', '23514', 'access_credentials_subject_matches_scope', $$SELECT t_cred('crd_' || repeat('c', 26), 'agent', 'someone')$$);
SELECT t_expect('a hash that is not 64 lower-case hex characters is refused', '23514', 'access_credentials_hash_format',
	$$SELECT t_cred('crd_' || repeat('c', 26), p_hash => repeat('A', 64))$$);
SELECT t_expect('a plaintext-looking secret in the hash column is refused', '23514', 'access_credentials_hash_format',
	$$SELECT t_cred('crd_' || repeat('c', 26), p_hash => 'opk_' || repeat('a', 26) || '_' || repeat('S', 43))$$);
SELECT t_expect('a credential revoked before it was created is refused', '23514', 'access_credentials_revoked_not_before_creation',
	$$SELECT t_cred('crd_' || repeat('c', 26), p_revoked => '2029-12-31 00:00:00+00')$$);
SELECT t_ok('a credential can be revoked, once', $$UPDATE access_credentials SET revoked_at = '2030-01-02 00:00:00+00' WHERE id = 'crd_' || repeat('a', 26)$$);
SELECT t_expect('a revoked credential cannot be revoked again (or un-revoked)', '23001', '',
	$$UPDATE access_credentials SET revoked_at = NULL WHERE id = 'crd_' || repeat('a', 26)$$);
SELECT t_expect('the revocation time cannot be moved', '23001', '',
	$$UPDATE access_credentials SET revoked_at = '2030-01-03 00:00:00+00' WHERE id = 'crd_' || repeat('a', 26)$$);
SELECT t_expect('the hash of a credential cannot be replaced, even by the owner', '23001', '',
	$$UPDATE access_credentials SET verifier_hash = repeat('b', 64) WHERE id = 'crd_' || repeat('b', 26)$$);
SELECT t_expect('the scope of a credential cannot be changed, even by the owner', '23001', '',
	$$UPDATE access_credentials SET scope = 'approver', subject_id = 'apv_' || repeat('a', 26) WHERE id = 'crd_' || repeat('b', 26)$$);
SELECT t_expect('revoking and changing the hash in one statement is refused', '23001', '',
	$$UPDATE access_credentials SET revoked_at = '2030-01-02 00:00:00+00', verifier_hash = repeat('c', 64) WHERE id = 'crd_' || repeat('b', 26)$$);
SELECT t_expect('DELETE on a credential is refused for the owner too', '23001', '', $$DELETE FROM access_credentials$$);
SELECT t_expect('TRUNCATE on the credentials is refused for the owner too', '23001', '', $$TRUNCATE access_credentials$$);

-- ---------------------------------------------------------------- 4. append-only, for every role
SELECT t_expect('UPDATE on an audit event is refused for the owner too', '23001', '', $$UPDATE core_audit_events SET actor = 'system:other'$$);
SELECT t_expect('DELETE on an audit event is refused for the owner too', '23001', '', $$DELETE FROM core_audit_events$$);
SELECT t_expect('TRUNCATE on the audit events is refused for the owner too', '23001', '', $$TRUNCATE core_audit_events$$);
SELECT t_ok('an intent with an event and no key', $$SELECT t_intent(p_id => t_pid('r')); SELECT t_event(t_pid('r'), p_hash => repeat('9', 64))$$);
SELECT t_expect('deleting an intent that has events is refused', '23503', 'core_audit_events_intent_fkey', $$DELETE FROM core_payment_intents WHERE id = t_pid('r')$$);

-- ---------------------------------------------------------------- 5. what the API role can do
SELECT t_true('the API role cannot log in, and has no extra attributes',
	(SELECT NOT rolcanlogin AND NOT rolsuper AND NOT rolcreaterole AND NOT rolcreatedb AND NOT rolbypassrls AND NOT rolreplication FROM pg_roles WHERE rolname = 'orbitpay_api'));
SELECT t_ok('the API role can read intents', $$SELECT count(*) FROM core_payment_intents$$, 'orbitpay_api');
SELECT t_ok('the API role can create an intent', $$SELECT t_intent(p_id => t_pid('q'))$$, 'orbitpay_api');
SELECT t_ok('the API role can move an intent to another state', $$UPDATE core_payment_intents SET state = 'AUTHORIZED', updated_at = '2030-01-01 01:00:00+00' WHERE id = t_pid('q')$$, 'orbitpay_api');
SELECT t_expect('the API role cannot move an intent to an unknown state', '23514', 'core_payment_intents_guard_state',
	$$UPDATE core_payment_intents SET state = 'BOGUS' WHERE id = t_pid('q')$$, 'orbitpay_api');
SELECT t_expect('the API role cannot create an intent that is already VERIFIED', '23514', 'core_payment_intents_guard_state',
	$$SELECT t_intent(p_id => t_pid('x'), p_state => 'VERIFIED')$$, 'orbitpay_api');
SELECT t_expect('the API role cannot skip states to VERIFIED', '23514', 'core_payment_intents_guard_state',
	$$UPDATE core_payment_intents SET state = 'VERIFIED' WHERE id = t_pid('q')$$, 'orbitpay_api');
SELECT t_expect('the API role cannot move an intent back to REQUESTED', '23514', 'core_payment_intents_guard_state',
	$$UPDATE core_payment_intents SET state = 'REQUESTED' WHERE id = t_pid('q')$$, 'orbitpay_api');
SELECT t_expect('the API role cannot reopen a verified intent', '23514', 'core_payment_intents_guard_state',
	$$UPDATE core_payment_intents SET state = 'SUBMITTED' WHERE id = t_pid('s')$$, 'orbitpay_api');
SELECT t_expect('the API role cannot change the amount of an intent', '42501', '', $$UPDATE core_payment_intents SET amount = 1 WHERE id = t_pid('q')$$, 'orbitpay_api');
SELECT t_expect('the API role cannot change the payee of an intent', '42501', '', $$UPDATE core_payment_intents SET payee_address = 'GOTHER' WHERE id = t_pid('q')$$, 'orbitpay_api');
SELECT t_expect('the API role cannot change the agent of an intent', '42501', '', $$UPDATE core_payment_intents SET agent_id = t_aid('b') WHERE id = t_pid('q')$$, 'orbitpay_api');
SELECT t_expect('the API role cannot delete an intent', '42501', '', $$DELETE FROM core_payment_intents WHERE id = t_pid('q')$$, 'orbitpay_api');
SELECT t_expect('the API role cannot truncate intents', '42501', '', $$TRUNCATE core_payment_intents CASCADE$$, 'orbitpay_api');

SELECT t_ok('the API role can record an idempotency key', $$SELECT t_key(t_aid('a'), 'key-api', t_pid('q'))$$, 'orbitpay_api');
SELECT t_expect('the API role cannot change an idempotency key', '42501', '', $$UPDATE core_idempotency_keys SET request_digest = repeat('b', 64)$$, 'orbitpay_api');
SELECT t_expect('the API role cannot delete an idempotency key', '42501', '', $$DELETE FROM core_idempotency_keys$$, 'orbitpay_api');

SELECT t_ok('the API role can append an audit event', $$SELECT t_event(t_pid('q'), p_hash => repeat('f', 64))$$, 'orbitpay_api');
SELECT t_ok('the API role can read audit events', $$SELECT count(*) FROM core_audit_events$$, 'orbitpay_api');
SELECT t_expect('the API role cannot UPDATE an audit event', '42501', '', $$UPDATE core_audit_events SET actor = 'system:other'$$, 'orbitpay_api');
SELECT t_expect('the API role cannot DELETE an audit event', '42501', '', $$DELETE FROM core_audit_events$$, 'orbitpay_api');
SELECT t_expect('the API role cannot TRUNCATE the audit events', '42501', '', $$TRUNCATE core_audit_events$$, 'orbitpay_api');
SELECT t_expect('the API role cannot create a table', '42501', '', $$CREATE TABLE t_loose (i int)$$, 'orbitpay_api');
SELECT t_expect('the API role cannot drop the audit triggers', '42501', '', $$DROP TRIGGER core_audit_events_no_update_delete ON core_audit_events$$, 'orbitpay_api');
SELECT t_expect('the API role cannot disable the audit triggers', '42501', '', $$ALTER TABLE core_audit_events DISABLE TRIGGER ALL$$, 'orbitpay_api');

SELECT t_ok('the API role can read credentials', $$SELECT count(*) FROM access_credentials$$, 'orbitpay_api');
SELECT t_expect('the API role cannot create a credential', '42501', '', $$SELECT t_cred('crd_' || repeat('d', 26))$$, 'orbitpay_api');
SELECT t_expect('the API role cannot revoke a credential', '42501', '',
	$$UPDATE access_credentials SET revoked_at = '2030-01-02 00:00:00+00' WHERE id = 'crd_' || repeat('b', 26)$$, 'orbitpay_api');
SELECT t_expect('the API role cannot change a credential', '42501', '', $$UPDATE access_credentials SET scope = 'approver'$$, 'orbitpay_api');
SELECT t_expect('the API role cannot delete a credential', '42501', '', $$DELETE FROM access_credentials$$, 'orbitpay_api');
SELECT t_expect('the API role cannot truncate the credentials', '42501', '', $$TRUNCATE access_credentials$$, 'orbitpay_api');

-- ---------------------------------------------------------------- 6. no key material
SELECT t_true('no column is named like key material, a credential or a token',
	NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name ~ '^(core|access)\_'
		AND column_name ~* '(secret|seed|mnemonic|private|passphrase|signing|credential|token|password|keypair)'));
SELECT t_true('the credentials table holds an id, a scope, a subject, a keyed hash and two times: nothing else',
	(SELECT array_agg(column_name::text ORDER BY column_name) FROM information_schema.columns WHERE table_name = 'access_credentials')
		= ARRAY['created_at', 'id', 'revoked_at', 'scope', 'subject_id', 'verifier_hash']);
SELECT t_true('the only column with "key" in its name is the client-chosen idempotency key',
	(SELECT array_agg(column_name::text ORDER BY column_name) FROM information_schema.columns
		WHERE table_name ~ '^(core|access)\_' AND column_name ~* 'key') = ARRAY['idempotency_key']);
SELECT t_true('no column can hold arbitrary documents or binary data (json, jsonb, bytea, xml)',
	NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name ~ '^(core|access)\_' AND data_type IN ('json', 'jsonb', 'bytea', 'xml')));

ROLLBACK;
\echo schema tests: all passed
