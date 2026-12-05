#!/bin/sh
# Two sessions changing the same path at once must not leave a stale state.
# COPY of the database only (it commits, then removes its own rows):
#   PSQL="psql -d <copy>" scripts/test-url-ledger-concurrent.sh
set -eu
PSQL="${PSQL:?set PSQL to a psql command pointing at a copy}"
q() { echo "$1" | $PSQL -q -At -v ON_ERROR_STOP=1; }
clean() { q "delete from redirects where from_path like '/tin-tuc/zz-race%'; delete from news where slug like 'zz-race%'; delete from urls where path like '/tin-tuc/zz-race%';"; }
trap clean EXIT
clean
q "insert into news (title, slug, content, is_published) values ('t', 'zz-race', '{}'::jsonb, false);"

# session 1 publishes and holds its transaction; session 2 adds a redirect from the same path meanwhile
q "begin; update news set is_published = true where slug = 'zz-race'; select pg_sleep(3); commit;" >/dev/null &
sleep 1
q "insert into redirects (from_path, to_path) values ('/tin-tuc/zz-race', '/tin-tuc');"
wait

got=$(q "select status from urls where path = '/tin-tuc/zz-race'")
[ "$got" = live ] || { echo "FAIL: published page is recorded as '$got'"; exit 1; }
echo "ok  concurrent publish and redirect"

# session 1 publishes and holds its transaction; session 2 removes the redirect on that path meanwhile
clean
q "insert into news (title, slug, content, is_published) values ('t', 'zz-race', '{}'::jsonb, false);"
q "insert into redirects (from_path, to_path) values ('/tin-tuc/zz-race', '/tin-tuc');"
q "begin; update news set is_published = true where slug = 'zz-race'; select pg_sleep(3); commit;" >/dev/null &
sleep 1
q "delete from redirects where from_path = '/tin-tuc/zz-race';"
wait

got=$(q "select status || ' ' || keep_gone from urls where path = '/tin-tuc/zz-race'")
[ "$got" = "live false" ] || { echo "FAIL: published page is recorded as '$got'"; exit 1; }
echo "ok  concurrent publish and redirect removal"
