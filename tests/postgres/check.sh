#!/bin/sh
# PostgreSQL compatibility check: applies Tempora's migrations, translated
# by the documented rules, to a throwaway PostgreSQL container; prepares
# every store query against the schema; runs a data round trip with
# assertions; then applies the down migrations. Exits non-zero on any
# error. See docs/POSTGRESQL_MIGRATION.md for what this does and does not
# prove.
#
#   sh tests/postgres/check.sh            PostgreSQL 17
#   PG_IMAGE=postgres:16-alpine sh tests/postgres/check.sh
set -eu

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
image="${PG_IMAGE:-postgres:17-alpine}"
name="tempora-pgcheck-$$"
core="$root/internal/api/store/sqlite"
queue="$root/internal/mailer/queue"

docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=pgcheck-throwaway "$image" >/dev/null
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT
until docker exec "$name" pg_isready -U postgres -q 2>/dev/null; do sleep 1; done
sleep 1

psql() { docker exec -i "$name" psql -U postgres -v ON_ERROR_STOP=1 -q "$@"; }
psql -c "CREATE DATABASE core" -c "CREATE DATABASE queue"

echo "== $(docker exec "$name" postgres --version)"
echo "== core: migrations up"
python3 "$here/pgcheck.py" schema up "$core/migrations" | psql -d core
echo "== core: prepare store queries"
n=$( (python3 "$here/pgcheck.py" prepare "$core" | grep -v '^\\echo'; echo "SELECT 'prepared=' || count(*) FROM pg_prepared_statements;") | psql -d core -t | grep -o 'prepared=[0-9]*' | cut -d= -f2)
echo "   $n statements prepared"
echo "== core: data round trip"
psql -d core < "$here/roundtrip.sql"
echo "== core: migrations down"
python3 "$here/pgcheck.py" schema down "$core/migrations" | psql -d core
left=$(psql -d core -t -c "SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'goose_db_version'" | tr -d ' ')
[ "$left" = 0 ] || { echo "tables left after down migrations: $left" >&2; exit 1; }

echo "== queue: migrations up"
python3 "$here/pgcheck.py" schema up "$queue/migrations" | psql -d queue
echo "== queue: prepare queries"
n=$( (python3 "$here/pgcheck.py" prepare "$queue" | grep -v '^\\echo'; echo "SELECT 'prepared=' || count(*) FROM pg_prepared_statements;") | psql -d queue -t | grep -o 'prepared=[0-9]*' | cut -d= -f2)
echo "   $n statements prepared"
echo "== queue: migrations down"
python3 "$here/pgcheck.py" schema down "$queue/migrations" | psql -d queue
echo "== all checks passed"
