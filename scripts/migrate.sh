#!/bin/sh
# Apply database migrations, explicitly. Never run by the API (ADR-0016).
#
#   scripts/migrate.sh up            apply every pending migration
#   scripts/migrate.sh up 1          apply the next one only
#   scripts/migrate.sh version       show the current version (and whether it is dirty)
#   scripts/migrate.sh force N       after a failed migration was repaired by hand: mark version N
#
# Connection settings come from the environment (or from ./.env if the password is not set):
#   ORBITPAY_DB_PASSWORD   required; passed to the tool as PGPASSWORD, never on the command line
#   ORBITPAY_DB_HOST       default 127.0.0.1
#   ORBITPAY_DB_PORT       default 5432
#   ORBITPAY_DB_USER       default orbitpay
#   ORBITPAY_DB_NAME       default orbitpay
#   ORBITPAY_DB_SSLMODE    default "disable" for a loopback host, otherwise "verify-full"
#   ORBITPAY_MIGRATIONS_DIR  default db/migrations
#
# Use the owner role of the schema here, not the API's runtime role (E02-03).
set -eu

# Pinned: go run verifies the module against the Go checksum database and leaves go.mod alone.
TOOL='github.com/golang-migrate/migrate/v4/cmd/migrate@v4.20.1'

fail() {
	echo "migrate.sh: $*" >&2
	exit 2
}

cmd="${1:-help}"
case "$cmd" in
up | version | force) ;;
help | -h | --help)
	sed -n '2,/^set -eu/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
	exit 0
	;;
down | drop | goto | steps | create)
	fail "'$cmd' is not available: migrations are forward-only (ADR-0016). Add a new migration instead."
	;;
*) fail "unknown command '$cmd' (up, version, force)" ;;
esac

if [ -z "${ORBITPAY_DB_PASSWORD:-}" ] && [ -f .env ]; then
	set -a
	# shellcheck disable=SC1091
	. ./.env
	set +a
fi
[ -n "${ORBITPAY_DB_PASSWORD:-}" ] || fail "set ORBITPAY_DB_PASSWORD (see .env.example)"

host="${ORBITPAY_DB_HOST:-127.0.0.1}"
port="${ORBITPAY_DB_PORT:-5432}"
user="${ORBITPAY_DB_USER:-orbitpay}"
name="${ORBITPAY_DB_NAME:-orbitpay}"
dir="${ORBITPAY_MIGRATIONS_DIR:-db/migrations}"
case "$host" in
127.0.0.1 | localhost | ::1) sslmode="${ORBITPAY_DB_SSLMODE:-disable}" ;;
*) sslmode="${ORBITPAY_DB_SSLMODE:-verify-full}" ;;
esac

# The values go into a URL: keep them to characters that need no escaping.
for v in "$host" "$port" "$user" "$name" "$sslmode"; do
	case "$v" in
	*[!A-Za-z0-9_.:-]*) fail "unsupported character in a database setting: '$v'" ;;
	esac
done

[ -d "$dir" ] || fail "no such directory: $dir"

# The tool reads any file named like 0001_x.up.<anything> as a migration, so the names are checked here.
count=0
for f in "$dir"/*; do
	[ -e "$f" ] || continue
	base="${f##*/}"
	[ "$base" = README.md ] && continue
	case "$base" in
	[0-9][0-9][0-9][0-9][0-9]_*.up.sql) ;;
	*) fail "$dir/$base: migrations are named NNNNN_description.up.sql, and forward-only (no .down.sql, no other files)" ;;
	esac
	desc="${base#*_}"
	desc="${desc%.up.sql}"
	case "$desc" in
	"" | *[!a-z0-9_]*) fail "$dir/$base: the description may use only a-z, 0-9 and _" ;;
	esac
	count=$((count + 1))
	want="$(printf '%05d' "$count")"
	[ "${base%%_*}" = "$want" ] || fail "$dir/$base: expected number $want (numbers start at 00001, with no gaps and no repeats)"
done

if [ "$cmd" = up ] && [ "$count" -eq 0 ]; then
	echo "migrate.sh: no migrations in $dir, nothing to apply"
	exit 0
fi

url="postgres://${user}@${host}:${port}/${name}?sslmode=${sslmode}"
PGPASSWORD="$ORBITPAY_DB_PASSWORD" exec go run -tags postgres "$TOOL" -path "$dir" -database "$url" "$@"
