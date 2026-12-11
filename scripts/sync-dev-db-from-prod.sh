#!/bin/sh
# Refreshes the local dev Postgres (`elc-postgres` container) with a snapshot of production DATA.
# One-directional: production -> dev only, never touches production (pg_dump is read-only there).
# NOT automatic: dev and prod drift apart again between runs; re-run it whenever dev needs current data.
#
# Data-only by design: this never touches schema (no DROP SCHEMA, no table/function definitions).
# Schema is owned by `make migrate-up` / migrate-all.sh; this script only replaces row data.
#
# Only tables that exist on BOTH sides are touched (schema_migrations* excluded: each machine
# tracks its own applied migrations). Prod has leftovers dev does not (`*_bk_*` backup tables, tables
# dropped locally) and dev has tables prod does not (provinces, wards...): the first are skipped, the
# second are left exactly as they are. Both lists are printed.
#
# Safe on failure (elc-go#92): the dump is finished and checked BEFORE dev is touched, and the
# truncate + load run in ONE transaction. A load that fails rolls back, dev keeps the data it had,
# the exit status is not 0 and the error names the table. TRUNCATE has no CASCADE, and a dev-only
# table that points at a shared table (directly or through another) cannot keep its rows once the
# shared table is replaced: by default the run STOPS before touching anything and names those tables
# with their row counts; SYNC_EMPTY_DEPENDENTS=1 empties exactly those tables, announced first.
#
# Requires passwordless SSH to the production VPS (`ssh root@103.179.189.179` must just work).
# Tests point the script at throwaway databases through PROD_RUN, DEV_RUN, DB_USER, PROD_DB_NAME,
# DEV_DB_NAME and RESTORE_LOG (see sync-dev-db-from-prod.test.sh); the defaults are the real ones.
#
# Usage: ./scripts/sync-dev-db-from-prod.sh
set -eu

PROD_HOST="${PROD_HOST:-root@103.179.189.179}"
PROD_CONTAINER="${PROD_CONTAINER:-elc-postgres}"
DEV_CONTAINER="${DEV_CONTAINER:-elc-postgres}"
PROD_RUN="${PROD_RUN:-ssh $PROD_HOST docker exec -i $PROD_CONTAINER}"
DEV_RUN="${DEV_RUN:-docker exec -i $DEV_CONTAINER}"
DB_USER="${DB_USER:-elc}"
PROD_DB_NAME="${PROD_DB_NAME:-elc}"
DEV_DB_NAME="${DEV_DB_NAME:-elc}"
RESTORE_LOG="${RESTORE_LOG:-/tmp/elc_dev_sync_restore.log}"

WORK=$(mktemp -d)
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT

say() { echo "sync-dev-db-from-prod: $1"; }
fail() { echo "sync-dev-db-from-prod: FAILED: $1" >&2; exit 1; }

# SQL goes in on stdin, not as an argument: over ssh the remote shell would eat the quotes.
LIST_SQL="SELECT table_name FROM information_schema.tables
  WHERE table_schema = 'public' AND table_type = 'BASE TABLE' AND table_name NOT LIKE 'schema\\_migrations%'
  ORDER BY 1;"

say "reading the table lists (prod and dev)..."
printf '%s\n' "$LIST_SQL" | $PROD_RUN psql -U "$DB_USER" -d "$PROD_DB_NAME" -tA >"$WORK/prod.raw" ||
  fail "could not read production's table list (ssh or docker failed); dev was not touched"
printf '%s\n' "$LIST_SQL" | $DEV_RUN psql -U "$DB_USER" -d "$DEV_DB_NAME" -tA >"$WORK/dev.raw" ||
  fail "could not read dev's table list; dev was not touched"

# Plain names only: they are put into pg_dump -t and TRUNCATE below without quoting.
for side in prod dev; do
  grep -E '^[a-z0-9_]+$' "$WORK/$side.raw" | sort >"$WORK/$side.tables" || true
  odd=$(grep -Ev '^[a-z0-9_]+$' "$WORK/$side.raw" | grep -v '^$' || true)
  [ -z "$odd" ] || say "skipping $side tables with unusual names: $(echo "$odd" | tr '\n' ' ')"
done
comm -12 "$WORK/prod.tables" "$WORK/dev.tables" >"$WORK/common.tables"
comm -23 "$WORK/prod.tables" "$WORK/dev.tables" >"$WORK/prod_only.tables"
comm -13 "$WORK/prod.tables" "$WORK/dev.tables" >"$WORK/dev_only.tables"

[ -s "$WORK/common.tables" ] || fail "no table exists on both sides: run migrations on dev first (migrate-all.sh); dev was not touched"
say "$(wc -l <"$WORK/common.tables" | tr -d ' ') shared tables will be replaced."
say "$(wc -l <"$WORK/prod_only.tables" | tr -d ' ') tables exist only in production and are SKIPPED: $(tr '\n' ' ' <"$WORK/prod_only.tables")"
say "$(wc -l <"$WORK/dev_only.tables" | tr -d ' ') tables exist only in dev and are LEFT AS THEY ARE: $(tr '\n' ' ' <"$WORK/dev_only.tables")"

# Dev-only tables that point (directly or through each other) at a shared table: replacing the
# shared rows would leave them dangling, so they either stop the run or are emptied on purpose.
REG_LIST=""
while IFS= read -r t; do REG_LIST="${REG_LIST:+$REG_LIST,}'public.$t'"; done <"$WORK/common.tables"
printf '%s\n' "WITH RECURSIVE dep(rel) AS (
    SELECT conrelid FROM pg_constraint WHERE contype = 'f' AND confrelid = ANY (ARRAY[$REG_LIST]::regclass[])
  UNION
    SELECT c.conrelid FROM pg_constraint c JOIN dep ON c.confrelid = dep.rel WHERE c.contype = 'f'
) SELECT DISTINCT rel::regclass::text FROM dep;" |
  $DEV_RUN psql -U "$DB_USER" -d "$DEV_DB_NAME" -tA >"$WORK/dep.raw" ||
  fail "could not read dev's foreign keys; dev was not touched"
# regclass text has no schema prefix for public tables; keep only the dev-only ones
sort -u "$WORK/dep.raw" >"$WORK/dep.all"
comm -12 "$WORK/dep.all" "$WORK/dev_only.tables" >"$WORK/dependents.tables"
if [ -s "$WORK/dependents.tables" ]; then
  DEP_INFO=""
  while IFS= read -r t; do
    n=$(printf 'SELECT count(*) FROM public.%s;\n' "$t" | $DEV_RUN psql -U "$DB_USER" -d "$DEV_DB_NAME" -tA) ||
      fail "could not count rows of $t; dev was not touched"
    DEP_INFO="$DEP_INFO $t($n rows)"
  done <"$WORK/dependents.tables"
  if [ "${SYNC_EMPTY_DEPENDENTS:-0}" != 1 ]; then
    fail "dev-only tables point at shared tables, so their rows cannot survive the replacement:$DEP_INFO. Nothing was changed. Re-run with SYNC_EMPTY_DEPENDENTS=1 to empty exactly those tables."
  fi
  say "SYNC_EMPTY_DEPENDENTS=1: these dev-only tables will be EMPTIED too:$DEP_INFO"
fi

T_ARGS=""
TRUNCATE_LIST=""
while IFS= read -r t; do
  T_ARGS="$T_ARGS -t public.$t"
  TRUNCATE_LIST="${TRUNCATE_LIST:+$TRUNCATE_LIST, }public.$t"
done <"$WORK/common.tables"
while IFS= read -r t; do
  [ -n "$t" ] && TRUNCATE_LIST="$TRUNCATE_LIST, public.$t"
done <"$WORK/dependents.tables"

say "dumping production data of the shared tables (read-only; --disable-triggers keeps FK order from mattering)..."
# shellcheck disable=SC2086 # T_ARGS is a list of plain -t options
$PROD_RUN pg_dump -U "$DB_USER" -d "$PROD_DB_NAME" --data-only --disable-triggers $T_ARGS >"$WORK/dump.sql" ||
  fail "pg_dump failed; dev was not touched"
# A dump cut short (ssh dropped) still has a header: only the closing line proves it is whole.
grep -q 'PostgreSQL database dump complete' "$WORK/dump.sql" ||
  fail "the dump is incomplete (no closing line); dev was not touched"

{
  printf 'TRUNCATE TABLE %s RESTART IDENTITY;\n' "$TRUNCATE_LIST"
  cat "$WORK/dump.sql"
} >"$WORK/load.sql"

say "replacing dev's rows in one transaction (any error rolls everything back)..."
if ! $DEV_RUN psql -U "$DB_USER" -d "$DEV_DB_NAME" -v ON_ERROR_STOP=1 --single-transaction <"$WORK/load.sql" >"$RESTORE_LOG" 2>&1; then
  echo "sync-dev-db-from-prod: FAILED: the load was rolled back, dev keeps the data it had. Last lines of $RESTORE_LOG:" >&2
  tail -n 15 "$RESTORE_LOG" >&2
  exit 1
fi

say "finished: $(wc -l <"$WORK/common.tables" | tr -d ' ') tables replaced. Row count check:"
printf '%s\n' "SELECT 'products' t, count(*) FROM products
UNION ALL SELECT 'brands', count(*) FROM brands
UNION ALL SELECT 'categories', count(*) FROM categories;" | $DEV_RUN psql -U "$DB_USER" -d "$DEV_DB_NAME" ||
  say "(the row count check could not run; the load itself succeeded)"
say "full restore log at $RESTORE_LOG"
