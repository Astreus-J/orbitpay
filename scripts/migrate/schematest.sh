#!/bin/sh
# Test the schema that db/migrations creates, against a real PostgreSQL: every constraint
# (db/tests/schema.sql), and the privileges of the API's database user, connecting as one.
#
# It creates a scratch database, applies the real migrations with scripts/migrate.sh (twice: the
# second run must change nothing), runs the SQL tests, then drops the database. Needs ORBITPAY_DB_*
# as scripts/migrate.sh, for a role that may create databases and roles, and psql (or PSQL, as in
# scripts/migrate/selftest.sh).
set -eu

root="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$root"

: "${ORBITPAY_DB_PASSWORD:?set ORBITPAY_DB_PASSWORD}"
host="${ORBITPAY_DB_HOST:-127.0.0.1}"
port="${ORBITPAY_DB_PORT:-5432}"
user="${ORBITPAY_DB_USER:-orbitpay}"
psql_cmd="${PSQL:-psql}"
db="orbitpay_schematest_$$"
login="orbitpay_schematest_$$"
# A fresh random password per run, and a role that expires: if this script is killed before it can
# drop the role, nobody can log in as it for long, and nobody can guess the password.
login_password="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
created_db=0
created_role=0
failures=0

# psql_as USER PASSWORD DATABASE [psql args...]: stdin passes through.
psql_as() {
	u="$1" p="$2" d="$3"
	shift 3
	# shellcheck disable=SC2086 # PSQL may be a command with arguments
	PGPASSWORD="$p" $psql_cmd -h "$host" -p "$port" -U "$u" -d "$d" -X "$@"
}
owner() { psql_as "$user" "$ORBITPAY_DB_PASSWORD" "$@"; }

cleanup() {
	if [ "$created_db" -eq 1 ]; then owner postgres -Atq -c "DROP DATABASE IF EXISTS $db WITH (FORCE)" >/dev/null 2>&1 || true; fi
	if [ "$created_role" -eq 1 ]; then owner postgres -Atq -c "DROP ROLE IF EXISTS $login" >/dev/null 2>&1 || true; fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

check() { # check DESCRIPTION ok|no
	if [ "$2" = ok ]; then
		echo "ok    $1"
	else
		echo "FAIL  $1"
		failures=$((failures + 1))
	fi
}

command -v "${psql_cmd%% *}" >/dev/null 2>&1 || {
	echo "schematest: psql not found; set PSQL (see scripts/migrate/selftest.sh)" >&2
	exit 2
}

owner postgres -Atq -c "CREATE DATABASE $db" >/dev/null
created_db=1

# 1. The real migrations apply to a fresh database, and a second run changes nothing.
want="$(find "${ORBITPAY_MIGRATIONS_DIR:-db/migrations}" -name '*.up.sql' | wc -l | tr -d ' ')"
check "the migrations apply to a fresh database" "$(if ORBITPAY_DB_NAME="$db" scripts/migrate.sh up </dev/null >/dev/null 2>&1; then echo ok; else echo no; fi)"
check "a second run changes nothing" "$(if ORBITPAY_DB_NAME="$db" scripts/migrate.sh up </dev/null >/dev/null 2>&1; then echo ok; else echo no; fi)"
check "all $want migrations are recorded, clean" "$([ "$(owner "$db" -Atq -c 'select version || dirty::text from schema_migrations')" = "${want}false" ] && echo ok || echo no)"

# 2. Every constraint, in one rolled-back transaction. The first failure stops it.
out="$(mktemp)"
if owner "$db" -q -o /dev/null -v ON_ERROR_STOP=1 <db/tests/schema.sql 2>"$out"; then
	# NOTICE lines carry the results; strip psql's prefix.
	sed -n -e 's/^psql:[^ ]* NOTICE:  //p' -e 's/^NOTICE:  //p' "$out"
	checks="$(grep -c 'NOTICE:  ok ' "$out" || true)"
	check "the SQL tests passed ($checks checks)" "$([ "$checks" -gt 0 ] && echo ok || echo no)"
else
	sed 's/^psql:[^ ]* //' "$out" >&2
	check "the SQL tests passed" no
fi
rm -f "$out"

# 2b. Every constraint of the core_ and access_ tables is named in the SQL tests, so a later migration cannot
# add one without a test (the file explains the two that are named only in a comment).
untested=""
for c in $(owner "$db" -Atq -c "SELECT conname FROM pg_constraint WHERE contype IN ('c', 'u', 'p', 'f') AND conrelid::regclass::text ~ '^(core|access)\_' ORDER BY conname"); do
	grep -q -F "$c" db/tests/schema.sql || untested="$untested $c"
done
check "every constraint is named in db/tests/schema.sql${untested:+ (missing:$untested)}" "$([ -z "$untested" ] && echo ok || echo no)"

# 3. Connect as a login user that is a member of the API role, the way the API will.
# The statement goes in on stdin, so the password is on no command line.
created_role=1
printf "CREATE ROLE %s LOGIN PASSWORD '%s' VALID UNTIL '%s' IN ROLE orbitpay_api;\n" "$login" "$login_password" "$(owner postgres -Atq -c "SELECT (now() + interval '10 minutes')::text")" | owner postgres -Atq -v ON_ERROR_STOP=1 >/dev/null
as_api() { psql_as "$login" "$login_password" "$db" -Atq -v ON_ERROR_STOP=1 -c "$1"; }
refused() { # refused STATEMENT: must fail with "permission denied" or an append-only refusal
	as_api "$1" 2>&1 | grep -q -e 'permission denied' -e 'must be owner'
}
as_api "INSERT INTO core_payment_intents (id, agent_id, state, route_kind, payer_address, payee_address, source_network, source_asset_id, source_decimals, amount, destination_network, destination_asset_id, destination_decimals, protocol_kind, expires_at, created_at, updated_at) VALUES ('pi_aaaaaaaaaaaaaaaaaaaaaaaaaa', 'agt_aaaaaaaaaaaaaaaaaaaaaaaaaa', 'REQUESTED', 'SINGLE_CHAIN', 'GPAYER', 'GPAYEE', 'stellar:testnet', 'USDC:GISSUER', 7, 10000000, 'stellar:testnet', 'USDC:GISSUER', 7, 'direct', '2030-01-02', '2030-01-01', '2030-01-01')" >/dev/null 2>&1 && ok1=ok || ok1=no
check "the API user can create an intent" "$ok1"
as_api "INSERT INTO core_audit_events (intent_id, event_type, actor, to_state, prev_hash, hash, occurred_at) VALUES ('pi_aaaaaaaaaaaaaaaaaaaaaaaaaa', 'intent.created', 'system:schematest', 'REQUESTED', repeat('0', 64), repeat('a', 64), now())" >/dev/null 2>&1 && ok2=ok || ok2=no
check "the API user can append an audit event" "$ok2"
as_api "UPDATE core_payment_intents SET state = 'AUTHORIZED', updated_at = '2030-01-01 01:00:00+00'" >/dev/null 2>&1 && ok3=ok || ok3=no
check "the API user can change the state of an intent" "$ok3"
check "the API user cannot UPDATE an audit event" "$(if refused "UPDATE core_audit_events SET actor = 'system:x'"; then echo ok; else echo no; fi)"
check "the API user cannot DELETE an audit event" "$(if refused "DELETE FROM core_audit_events"; then echo ok; else echo no; fi)"
check "the API user cannot TRUNCATE the audit events" "$(if refused "TRUNCATE core_audit_events"; then echo ok; else echo no; fi)"
check "the API user cannot change the amount of an intent" "$(if refused "UPDATE core_payment_intents SET amount = 1"; then echo ok; else echo no; fi)"
check "the API user cannot delete an intent" "$(if refused "DELETE FROM core_payment_intents"; then echo ok; else echo no; fi)"
check "the API user cannot create a table" "$(if refused "CREATE TABLE loose (i int)"; then echo ok; else echo no; fi)"

if [ "$failures" -ne 0 ]; then
	echo "schematest: $failures check(s) failed" >&2
	exit 1
fi
echo "schematest: all checks passed"
