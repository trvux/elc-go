#!/bin/bash
# Tests sync-dev-db-from-prod.sh on two throwaway databases inside the LOCAL `elc-postgres`
# container. Never touches the `elc` database or production: the script is pointed at the
# throwaway ones through PROD_RUN / DEV_RUN / *_DB_NAME. Skips when the container is not running.
#   bash scripts/sync-dev-db-from-prod.test.sh
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
SCRIPT=$HERE/sync-dev-db-from-prod.sh
C=elc-postgres
U=elc
ID=$$
PROD_DB=zz_sync_prod_$ID
DEV_DB=zz_sync_dev_$ID
WORK=$(mktemp -d)

if ! docker exec "$C" true >/dev/null 2>&1; then echo "skip: container $C is not running"; exit 0; fi

pg() { docker exec -i "$C" psql -U "$U" -v ON_ERROR_STOP=1 -tA "$@"; }
on() { pg -d "$1" -c "$2"; }
cleanup() {
  pg -d postgres -c "DROP DATABASE IF EXISTS $PROD_DB" >/dev/null 2>&1
  pg -d postgres -c "DROP DATABASE IF EXISTS $DEV_DB" >/dev/null 2>&1
  rm -rf "$WORK"
}
trap cleanup EXIT
pass=0; fail=0
check() { if [ "$2" = ok ]; then pass=$((pass + 1)); echo "ok   - $1"; else fail=$((fail + 1)); echo "FAIL - $1"; fi; }
is() { if [ "$1" = "$2" ]; then echo ok; else echo "got '$1', want '$2'"; fi; }

run_sync() {
  PROD_RUN="docker exec -i $C" DEV_RUN="docker exec -i $C" DB_USER=$U \
    PROD_DB_NAME=$PROD_DB DEV_DB_NAME=$DEV_DB RESTORE_LOG="$WORK/restore.log" \
    sh "$SCRIPT" >"$WORK/out.txt" 2>&1
}

pg -d postgres -c "CREATE DATABASE $PROD_DB" >/dev/null || exit 1
pg -d postgres -c "CREATE DATABASE $DEV_DB" >/dev/null || exit 1
# prod: two shared tables (one referencing the other), a leftover backup table, migrations table
on "$PROD_DB" "CREATE TABLE t_common (id serial PRIMARY KEY, v text);
  CREATE TABLE t_child (id serial PRIMARY KEY, common_id int REFERENCES t_common(id));
  CREATE TABLE t_common_bk_20261117 (id int);
  CREATE TABLE schema_migrations (version bigint);
  INSERT INTO t_common (v) VALUES ('prod-1'), ('prod-2'); INSERT INTO t_child (common_id) VALUES (1);
  INSERT INTO t_common_bk_20261117 VALUES (1); INSERT INTO schema_migrations VALUES (99);" >/dev/null
# dev: same shared tables with stale rows, a dev-only table, its own migrations state
on "$DEV_DB" "CREATE TABLE t_common (id serial PRIMARY KEY, v text);
  CREATE TABLE t_child (id serial PRIMARY KEY, common_id int REFERENCES t_common(id));
  CREATE TABLE dev_only (id int, note text);
  CREATE TABLE schema_migrations (version bigint);
  INSERT INTO t_common (v) VALUES ('stale'); INSERT INTO dev_only VALUES (1, 'keep');
  INSERT INTO schema_migrations VALUES (5);" >/dev/null

# 1. happy path: shared tables take prod's rows; tables only on one side are left alone
run_sync; code=$?
check "succeeds although prod has a table dev does not" "$(is "$code" 0)"
check "shared table now holds prod's rows" "$(is "$(on "$DEV_DB" "SELECT string_agg(v, ',' ORDER BY id) FROM t_common")" "prod-1,prod-2")"
check "the child table was restored too" "$(is "$(on "$DEV_DB" "SELECT count(*) FROM t_child")" 1)"
check "a dev-only table keeps its rows" "$(is "$(on "$DEV_DB" "SELECT note FROM dev_only")" keep)"
check "prod's backup table is not created in dev" "$(is "$(on "$DEV_DB" "SELECT to_regclass('t_common_bk_20261117') IS NULL")" t)"
check "dev's own migrations state is untouched" "$(is "$(on "$DEV_DB" "SELECT version FROM schema_migrations")" 5)"
check "it says which tables it skipped" "$(grep -q 't_common_bk_20261117' "$WORK/out.txt" && echo ok || echo 'no mention')"

# 2. a failed load rolls back: dev keeps what it had, exit is not 0, the output names the table
on "$DEV_DB" "TRUNCATE t_common, t_child RESTART IDENTITY; INSERT INTO t_common (v) VALUES ('stale')" >/dev/null
on "$PROD_DB" "ALTER TABLE t_common ADD COLUMN extra text" >/dev/null
run_sync; code=$?
check "a load that fails exits non-zero" "$([ "$code" -ne 0 ] && echo ok || echo 'exit 0')"
check "a failed load leaves dev's rows as they were" "$(is "$(on "$DEV_DB" "SELECT string_agg(v, ',') FROM t_common")" stale)"
check "the failure names the table" "$(grep -q 't_common' "$WORK/out.txt" && echo ok || echo 'table not named')"
check "it does not claim to be done" "$(grep -qi 'done' "$WORK/out.txt" && echo 'printed done' || echo ok)"

# 3. a dev-only table that points at a shared one (directly or through another dev-only table)
#    stops the run before anything changes, naming the tables with their row counts
on "$PROD_DB" "ALTER TABLE t_common DROP COLUMN extra" >/dev/null
on "$DEV_DB" "CREATE TABLE dev_ref (id serial PRIMARY KEY, common_id int REFERENCES t_common(id));
  CREATE TABLE dev_ref_child (id int, ref_id int REFERENCES dev_ref(id));
  INSERT INTO dev_ref (common_id) VALUES (1); INSERT INTO dev_ref_child VALUES (1, 1);" >/dev/null
run_sync; code=$?
check "a dependent dev-only table stops the run" "$([ "$code" -ne 0 ] && echo ok || echo 'exit 0')"
check "its rows are still there" "$(is "$(on "$DEV_DB" "SELECT count(*) FROM dev_ref")" 1)"
check "shared rows were not replaced either" "$(is "$(on "$DEV_DB" "SELECT string_agg(v, ',') FROM t_common")" stale)"
check "the output names both dependents with their row counts" "$(grep -q 'dev_ref(1 rows)' "$WORK/out.txt" && grep -q 'dev_ref_child(1 rows)' "$WORK/out.txt" && echo ok || echo 'not named')"
check "the output tells how to proceed" "$(grep -q 'SYNC_EMPTY_DEPENDENTS=1' "$WORK/out.txt" && echo ok || echo 'no hint')"

# 4. with SYNC_EMPTY_DEPENDENTS=1 exactly those tables are emptied; unrelated dev-only tables stay
SYNC_EMPTY_DEPENDENTS=1 run_sync; code=$?
check "with the flag the sync succeeds" "$(is "$code" 0)"
check "shared table has prod's rows" "$(is "$(on "$DEV_DB" "SELECT string_agg(v, ',' ORDER BY id) FROM t_common")" "prod-1,prod-2")"
check "the dependents were emptied" "$(is "$(on "$DEV_DB" "SELECT (SELECT count(*) FROM dev_ref) + (SELECT count(*) FROM dev_ref_child)")" 0)"
check "the emptying was announced" "$(grep -q 'EMPTIED' "$WORK/out.txt" && echo ok || echo 'not announced')"
check "an unrelated dev-only table still keeps its rows" "$(is "$(on "$DEV_DB" "SELECT note FROM dev_only")" keep)"

echo; echo "$pass passed, $fail failed"
[ "$fail" -eq 0 ]
