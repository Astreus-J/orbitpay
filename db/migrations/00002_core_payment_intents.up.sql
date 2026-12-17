-- core_payment_intents: the PaymentIntent aggregate (docs/architecture/domain-model.md).
--
-- Terms are immutable by privilege: the API role may INSERT a row and UPDATE only state and
-- updated_at, and a trigger lets the state change only along the lifecycle. Amounts are integers in the smallest unit of the asset (bigint is the range of
-- kernel.Money). There is no column for key material: only addresses are stored.
CREATE TABLE core_payment_intents (
	id                   text        NOT NULL,
	agent_id             text        NOT NULL,
	state                text        NOT NULL,
	route_kind           text        NOT NULL,

	-- payer is on the source network and payee on the destination network, so neither
	-- carries a network of its own; addresses are stored in the canonical form of that network.
	payer_address        text        NOT NULL,
	payee_address        text        NOT NULL,

	source_network       text        NOT NULL,
	source_asset_id      text        NOT NULL,
	source_decimals      smallint    NOT NULL,
	amount               bigint      NOT NULL,

	destination_network  text        NOT NULL,
	destination_asset_id text        NOT NULL,
	destination_decimals smallint    NOT NULL,

	protocol_kind        text        NOT NULL,
	protocol_reference   text        NOT NULL DEFAULT '',

	expires_at           timestamptz NOT NULL,
	created_at           timestamptz NOT NULL,
	updated_at           timestamptz NOT NULL,

	CONSTRAINT core_payment_intents_pkey PRIMARY KEY (id),
	-- Lets child tables prove that a row belongs to the same agent as its intent.
	CONSTRAINT core_payment_intents_id_agent_key UNIQUE (id, agent_id),

	CONSTRAINT core_payment_intents_id_format CHECK (id ~ '^pi_[a-z2-7]{26}$'),
	CONSTRAINT core_payment_intents_agent_format CHECK (agent_id ~ '^agt_[a-z2-7]{26}$'),
	CONSTRAINT core_payment_intents_state_valid CHECK (state IN (
		'REQUESTED', 'AUTHORIZED', 'SUBMITTED', 'SOURCE_CHAIN_CONFIRMED',
		'MESSAGE_DELIVERED', 'DESTINATION_CHAIN_SETTLED', 'VERIFIED', 'FAILED'
	)),
	CONSTRAINT core_payment_intents_route_valid CHECK (route_kind IN ('SINGLE_CHAIN', 'CROSS_CHAIN')),

	CONSTRAINT core_payment_intents_payer_length CHECK (octet_length(payer_address) BETWEEN 1 AND 256),
	CONSTRAINT core_payment_intents_payee_length CHECK (octet_length(payee_address) BETWEEN 1 AND 256),

	CONSTRAINT core_payment_intents_source_network_format CHECK (source_network ~ '^[-a-z0-9]{3,8}:[-_a-zA-Z0-9]{1,32}$'),
	CONSTRAINT core_payment_intents_source_asset_format CHECK (source_asset_id ~ '^[!-~]{1,128}$'),
	CONSTRAINT core_payment_intents_source_decimals_range CHECK (source_decimals BETWEEN 0 AND 18),
	CONSTRAINT core_payment_intents_amount_positive CHECK (amount > 0),

	CONSTRAINT core_payment_intents_destination_network_format CHECK (destination_network ~ '^[-a-z0-9]{3,8}:[-_a-zA-Z0-9]{1,32}$'),
	CONSTRAINT core_payment_intents_destination_asset_format CHECK (destination_asset_id ~ '^[!-~]{1,128}$'),
	CONSTRAINT core_payment_intents_destination_decimals_range CHECK (destination_decimals BETWEEN 0 AND 18),

	-- (PostgreSQL checks constraints in name order: the "terms_" ones, which relate several columns, sort after
	-- the ones that check a single value, so a bad value is reported by its own constraint.)
	-- The route is derived from the assets: single-chain means the very same asset, there is
	-- no swap; cross-chain means another network.
	CONSTRAINT core_payment_intents_terms_route_matches_assets CHECK (
		(route_kind = 'SINGLE_CHAIN'
			AND destination_network = source_network
			AND destination_asset_id = source_asset_id
			AND destination_decimals = source_decimals)
		OR (route_kind = 'CROSS_CHAIN' AND destination_network <> source_network)
	),
	-- Two spellings of one account are already one account: addresses are canonical.
	CONSTRAINT core_payment_intents_payer_is_not_payee CHECK (
		NOT (source_network = destination_network AND payer_address = payee_address)
	),

	CONSTRAINT core_payment_intents_protocol_valid CHECK (
		(protocol_kind = 'direct' AND protocol_reference = '')
		OR (protocol_kind = 'x402' AND octet_length(protocol_reference) BETWEEN 1 AND 256)
	),

	CONSTRAINT core_payment_intents_expires_after_creation CHECK (expires_at > created_at),
	CONSTRAINT core_payment_intents_updated_not_before_creation CHECK (updated_at >= created_at)
);

-- The database is the second line behind lifecycle.Transition (services/payment-engine/lifecycle),
-- not a replacement: a new intent starts in REQUESTED, a terminal intent (VERIFIED, FAILED) never
-- changes again, and a state changes only along the lifecycle table of its route (any other state
-- may fail). A bug, or a compromised API process, cannot write VERIFIED or reopen a payment.
-- The pairs below mirror the lifecycle table; a Go test compares them with it.
CREATE FUNCTION core_payment_intents_guard_state() RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
	IF TG_OP = 'INSERT' THEN
		IF NEW.state <> 'REQUESTED' THEN
			RAISE EXCEPTION 'a new payment intent starts in REQUESTED, not in %', NEW.state
				USING ERRCODE = 'check_violation', CONSTRAINT = 'core_payment_intents_guard_state';
		END IF;
		RETURN NEW;
	END IF;

	IF OLD.state IN ('VERIFIED', 'FAILED') THEN
		RAISE EXCEPTION 'payment intent % is % and a terminal state is final', OLD.id, OLD.state
			USING ERRCODE = 'check_violation', CONSTRAINT = 'core_payment_intents_guard_state';
	END IF;
	IF NEW.state = OLD.state OR NEW.state = 'FAILED' THEN
		RETURN NEW;
	END IF;
	IF NOT EXISTS (
		SELECT 1
		FROM (VALUES
			('SINGLE_CHAIN', 'REQUESTED', 'AUTHORIZED'),
			('SINGLE_CHAIN', 'AUTHORIZED', 'SUBMITTED'),
			('SINGLE_CHAIN', 'SUBMITTED', 'SOURCE_CHAIN_CONFIRMED'),
			('SINGLE_CHAIN', 'SOURCE_CHAIN_CONFIRMED', 'VERIFIED'),
			('CROSS_CHAIN', 'REQUESTED', 'AUTHORIZED'),
			('CROSS_CHAIN', 'AUTHORIZED', 'SUBMITTED'),
			('CROSS_CHAIN', 'SUBMITTED', 'SOURCE_CHAIN_CONFIRMED'),
			('CROSS_CHAIN', 'SOURCE_CHAIN_CONFIRMED', 'MESSAGE_DELIVERED'),
			('CROSS_CHAIN', 'SOURCE_CHAIN_CONFIRMED', 'DESTINATION_CHAIN_SETTLED'),
			('CROSS_CHAIN', 'MESSAGE_DELIVERED', 'DESTINATION_CHAIN_SETTLED'),
			('CROSS_CHAIN', 'DESTINATION_CHAIN_SETTLED', 'VERIFIED')
		) AS allowed (route_kind, from_state, to_state)
		WHERE allowed.route_kind = OLD.route_kind AND allowed.from_state = OLD.state AND allowed.to_state = NEW.state
	) THEN
		RAISE EXCEPTION 'payment intent %: % to % is not a transition of route %', OLD.id, OLD.state, NEW.state, OLD.route_kind
			USING ERRCODE = 'check_violation', CONSTRAINT = 'core_payment_intents_guard_state';
	END IF;
	RETURN NEW;
END
$$;

CREATE TRIGGER core_payment_intents_guard_state
	BEFORE INSERT OR UPDATE ON core_payment_intents
	FOR EACH ROW EXECUTE FUNCTION core_payment_intents_guard_state();

GRANT SELECT, INSERT ON core_payment_intents TO orbitpay_api;
-- The only columns that change after creation. Everything else is a term of the payment.
GRANT UPDATE (state, updated_at) ON core_payment_intents TO orbitpay_api;
