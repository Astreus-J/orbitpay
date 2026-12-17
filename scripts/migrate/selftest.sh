#!/bin/sh
# Prove that the migration pipeline does what ADR-0016 relies on, against a real PostgreSQL:
# good migrations apply, a broken one fails, bad names are refused, `down` is refused, two
# runners at once apply a migration once, and the password never appears on a command line.
#
# Needs ORBITPAY_DB_* (as scripts/migrate.sh) for a role that may create databases, and psql.
# Without a psql on the PATH, point PSQL at one, for example:
#   PSQL="docker exec -i <container> psql -U orbitpay" scripts/migrate/selftest.sh
set -eu

root="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$root"
data="scripts/migrate/testdata"

: "${ORBITPAY_DB_PASSWORD:?set ORBITPAY_DB_PASSWORD}"
host="${ORBITPAY_DB_HOST:-127.0.0.1}"
port="${ORBITPAY_DB_PORT:-5432}"
user="${ORBITPAY_DB_USER:-orbitpay}"
psql_cmd="${PSQL:-psql}"
run_id="$$"
failures=0
created=""

sql() { # sql DATABASE STATEMENT -> prints the single value
	# shellcheck disable=SC2086 # PSQL may be a command with arguments
	PGPASSWORD="$ORBITPAY_DB_PASSWORD" $psql_cmd -h "$host" -p "$port" -U "$user" -d "$1" -Atq -c "$2"
}

cleanup() {
	for db in $created; do sql postgres "DROP DATABASE IF EXISTS $db WITH (FORCE)" >/dev/null 2>&1 || true; done
	rm -f "$root/.selftest-env.$$" "$root/.selftest-marker.$$"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

newdb() { # newdb NAME -> creates a scratch database and sets $db (not run in a subshell: cleanup needs the list)
	db="orbitpay_selftest_${run_id}_$1"
	sql postgres "CREATE DATABASE $db" >/dev/null
	created="$created $db"
}

migrate() { # migrate DATABASE DIR args...
	mdb="$1" mdir="$2"
	shift 2
	# stdin is closed so that a tool waiting for a confirmation fails instead of hanging.
	ORBITPAY_DB_NAME="$mdb" ORBITPAY_MIGRATIONS_DIR="$mdir" scripts/migrate.sh "$@" </dev/null
}

check() { # check DESCRIPTION CONDITION(exit status 0 = pass)
	if [ "$2" = ok ]; then
		echo "ok    $1"
	else
		echo "FAIL  $1"
		failures=$((failures + 1))
	fi
}
status() { if "$@" >/dev/null 2>&1; then echo ok; else echo no; fi; }

command -v "${psql_cmd%% *}" >/dev/null 2>&1 || {
	echo "selftest: psql not found; set PSQL (see the top of this file)" >&2
	exit 2
}

# 1. Good migrations apply, and a second run is a no-op.
newdb good
check "good migrations apply" "$(status migrate "$db" "$data/good" up)"
check "a second run changes nothing" "$(status migrate "$db" "$data/good" up)"
check "both migrations are recorded, clean" "$([ "$(sql "$db" 'select version || dirty::text from schema_migrations')" = "2false" ] && echo ok || echo no)"

# 1b. Where the script is run from, and where settings come from.
gooddb="$db"
from_subdir() { # the relative directory is relative to here, the defaults to the repository root
	(cd scripts/migrate && ORBITPAY_DB_HOST="$host" ORBITPAY_DB_PORT="$port" ORBITPAY_DB_NAME="$gooddb" ORBITPAY_MIGRATIONS_DIR=testdata/good ../migrate.sh version)
}
check "it works from another directory, with a relative migrations dir" "$(status from_subdir)"
envname=".selftest-env.$$" # in the repository root: the script must look for it there, wherever it is run from
envf="$root/$envname"
marker="$root/.selftest-marker.$$"
# The file holds a good password but a wrong port; the environment says the right port. FOO is a
# line a shell would execute.
printf 'ORBITPAY_DB_PASSWORD="%s"\nORBITPAY_DB_PORT=1\nFOO=$(touch %s)\n' "$ORBITPAY_DB_PASSWORD" "$marker" >"$envf"
from_envfile() {
	(cd scripts/migrate && env -u ORBITPAY_DB_PASSWORD ORBITPAY_ENV_FILE="$envname" ORBITPAY_DB_HOST="$host" ORBITPAY_DB_PORT="$port" ORBITPAY_DB_NAME="$gooddb" ORBITPAY_MIGRATIONS_DIR="$root/$data/good" ../migrate.sh version </dev/null)
}
check "a setting missing from the environment is read from the env file (found from another directory); the environment wins" "$(status from_envfile)"
check "the env file is read as data, never executed" "$([ ! -e "$marker" ] && echo ok || echo no)"
rm -f "$envf" "$marker"

# 2. A broken migration fails the run; its statements are rolled back; the database is marked dirty.
newdb broken
check "a broken migration fails the run" "$(if migrate "$db" "$data/broken" up >/dev/null 2>&1; then echo no; else echo ok; fi)"
check "its statements were rolled back" "$([ "$(sql "$db" "select count(*) from pg_tables where tablename = 'selftest_c'")" = 0 ] && echo ok || echo no)"
check "the database is marked dirty at the failed version" "$([ "$(sql "$db" 'select version || dirty::text from schema_migrations')" = "2true" ] && echo ok || echo no)"
check "a dirty database refuses further runs" "$(if migrate "$db" "$data/broken" up >/dev/null 2>&1; then echo no; else echo ok; fi)"
# The runbook: after a failure at version N, `force N-1`, then run again.
check "force N-1 clears the dirty state" "$(if migrate "$db" "$data/broken" force 1 >/dev/null 2>&1 && [ "$(sql "$db" 'select version || dirty::text from schema_migrations')" = "1false" ]; then echo ok; else echo no; fi)"
check "up resumes from the repaired version" "$(if migrate "$db" "$data/good" up >/dev/null 2>&1 && [ "$(sql "$db" 'select version || dirty::text from schema_migrations')" = "2false" ]; then echo ok; else echo no; fi)"

# 2b. The first migration fails: there is no previous version, so the runbook is `force -1`.
newdb first
check "a failing first migration fails the run, dirty at version 1" "$(if ! migrate "$db" "$data/broken1" up >/dev/null 2>&1 && [ "$(sql "$db" 'select version || dirty::text from schema_migrations')" = "1true" ]; then echo ok; else echo no; fi)"
check "'force 0' is refused (it would leave a version no file matches)" "$(if migrate "$db" "$data/broken1" force 0 2>&1 | grep -q "force -1"; then echo ok; else echo no; fi)"
check "'force -1' clears the version" "$(if migrate "$db" "$data/broken1" force -1 >/dev/null 2>&1 && [ "$(sql "$db" 'select count(*) from schema_migrations')" = 0 ]; then echo ok; else echo no; fi)"
check "up applies from scratch after 'force -1'" "$(if migrate "$db" "$data/good" up >/dev/null 2>&1 && [ "$(sql "$db" 'select version || dirty::text from schema_migrations')" = "2false" ]; then echo ok; else echo no; fi)"

# 3. Bad names and gaps are refused before the database is touched.
newdb names
check "a .down.sql file is refused" "$(if migrate "$db" "$data/badname" up >/dev/null 2>&1; then echo no; else echo ok; fi)"
check "a gap in the numbers is refused" "$(if migrate "$db" "$data/gap" up >/dev/null 2>&1; then echo no; else echo ok; fi)"
check "nothing was applied for them" "$([ "$(sql "$db" "select count(*) from pg_tables where tablename like 'selftest%' or tablename = 'schema_migrations'")" = 0 ] && echo ok || echo no)"

# 4. Backwards commands are refused.
for c in down drop goto; do
	# Refused by the wrapper itself, not by a failure further down.
	check "'$c' is refused by the wrapper" "$(if migrate "$db" "$data/good" "$c" 2>&1 | grep -q 'is not available'; then echo ok; else echo no; fi)"
done

# 5. Two runners at once: the second waits for the lock (and we see it wait), so the migration is applied once.
newdb slow
out1="$(mktemp)"
out2="$(mktemp)"
migrate "$db" "$data/slow" up >"$out1" 2>&1 &
p1=$!
migrate "$db" "$data/slow" up >"$out2" 2>&1 &
p2=$!
# While the runners are alive, look at every command line that carries the database URL.
seen=0
leaked=0
i=0
while [ "$i" -lt 20 ] && [ "$seen" -eq 0 ]; do
	lines="$(ps -eo args | grep -E '^(go run |[^ ]*/migrate -path )' | grep -F -e '-database postgres://' || true)"
	if [ -n "$lines" ]; then
		seen=1
		if printf '%s\n' "$lines" | grep -q -F -e "$ORBITPAY_DB_PASSWORD"; then leaked=1; fi
	fi
	i=$((i + 1))
	[ "$seen" -eq 1 ] || sleep 0.2
done
check "the password is not on any command line (and a runner was seen)" "$([ "$seen" -eq 1 ] && [ "$leaked" -eq 0 ] && echo ok || echo no)"
# The check below is only meaningful if the second runner really waited: look for it in pg_locks while
# the first still holds the lock (the migration sleeps for 4 seconds).
waited=0
i=0
while [ "$i" -lt 40 ] && [ "$waited" -eq 0 ]; do
	n="$(sql postgres "select count(*) from pg_locks where locktype = 'advisory' and not granted and database = (select oid from pg_database where datname = '$db')" 2>/dev/null || echo 0)"
	[ "$n" -ge 1 ] && waited=1
	i=$((i + 1))
	[ "$waited" -eq 1 ] || sleep 0.2
done
check "the second runner waited on the advisory lock" "$([ "$waited" -eq 1 ] && echo ok || echo no)"
s1=ok s2=ok
wait "$p1" || s1=no
wait "$p2" || s2=no
check "both concurrent runners succeed" "$([ "$s1$s2" = okok ] && echo ok || echo no)"
check "the migration ran once" "$([ "$(sql "$db" 'select count(*) from selftest_slow')" = 1 ] && echo ok || echo no)"
rm -f "$out1" "$out2"

if [ "$failures" -ne 0 ]; then
	echo "selftest: $failures check(s) failed" >&2
	exit 1
fi
echo "selftest: all checks passed"
