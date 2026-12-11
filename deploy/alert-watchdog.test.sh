#!/usr/bin/env bash
# Tests for alert-watchdog.sh with a fake `docker` (replays events) and a fake `curl` (records calls).
# No network, no Docker needed. Takes about a minute. Run: bash deploy/alert-watchdog.test.sh
set -u
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
pass=0
fail=0

TOKEN=SECRET-TOKEN-123
PASSWORD=SECRET-PASSWORD-456

cat >"$work/docker" <<'EOF'
#!/usr/bin/env bash
_events() { exec "$0" _events; }
case $1 in
  exec) # fake psql: FAKE_PG_FAIL=1 fails; else prints FAKE_PG_IDS (one per line)
    [ "${FAKE_PG_HANG:-}" = 1 ] && exec sleep 31
    [ "${FAKE_PG_FAIL:-}" = 1 ] && { echo "psql: error with $ZALO_BOT_TOKEN" >&2; exit 1; }
    printf '%b' "${FAKE_PG_IDS:-}" ;;
  inspect) if [ "${FAKE_DEAD:-}" = 1 ]; then echo "Cannot connect to the Docker daemon" >&2; exit 1; fi; echo "${FAKE_INSPECT:-running healthy}" ;;
  events) if [ "${FAKE_DEAD:-}" = 1 ] || [ "${FAKE_EVENTS_DEAD:-}" = 1 ]; then echo "Cannot connect to the Docker daemon" >&2; exit 1; fi; _events ;;
  _events)
    while IFS= read -r line; do
      case $line in sleep\ *) sleep "${line#sleep }" ;; *) echo "$line" ;; esac
    done <"$FAKE_EVENTS"
    echo $$ >"$FAKE_PIDFILE"
    exec sleep "${FAKE_HOLD:-30}"
    ;;
esac
EOF
cat >"$work/curl" <<'EOF'
#!/usr/bin/env bash
case "$*" in
  *'%{http_code}'*) # a probe: answer by URL, never counts as a message
    echo "PROBE: $*" >>"$FAKE_CURL_LOG"
    case "$*" in
      *public.test*) printf '%s' "${FAKE_CODE_PUBLIC:-200}" ;;
      *) printf '%s' "${FAKE_CODE_LOCAL:-200}" ;;
    esac
    [ "${FAKE_CODE_LOCAL:-200}" = 000 ] && [ "${*#*public.test}" = "$*" ] && exit 7
    [ "${FAKE_CODE_PUBLIC:-200}" = 000 ] && [ "${*#*public.test}" != "$*" ] && exit 7
    exit 0 ;;
esac
{ echo "ARGS: $*"; sed 's/^/STDIN: /'; } >>"$FAKE_CURL_LOG" 2>/dev/null </dev/stdin
EOF
cat >"$work/df" <<'EOF'
#!/usr/bin/env bash
echo "Filesystem 1024-blocks Used Available Capacity Mounted on"
echo "/dev/vda1 100 ${FAKE_DISK_PCT:-40} 60 ${FAKE_DISK_PCT:-40}% /"
EOF
chmod +x "$work/df"
chmod +x "$work/docker" "$work/curl"

# run SECONDS: runs the watchdog for that long, then stops it. Sets $out (its stderr) and $code.
run() {
  : >"$work/curl.log"
  FAKE_PIDFILE="$work/pid" READ_TICK=1 ALIVE_AFTER=1 LOST_BACKOFF=0 LOST_FILE="$work/lost" FAKE_EVENTS="$work/events" FAKE_CURL_LOG="$work/curl.log" DOCKER="$work/docker" CURL="$work/curl" \
    GRACE=2 ENV_FILE=/nonexistent STATE_FILE="$work/state" \
    WEB_URL=http://web.test:3000/ WEB_PUBLIC_URL=https://public.test/ DF="$work/df" PROBE_EVERY=1 PROBE_GRACE=2 \
    ZALO_BOT_TOKEN=$TOKEN ALERT_ZALO_CHAT_IDS="chat-a" ADMIN_EMAILS="boss@x.vn:super_admin,staff@x.vn:user" \
    SMTP_HOST=smtp.test SMTP_PORT=587 SMTP_USERNAME=u SMTP_PASSWORD=$PASSWORD SMTP_FROM=no-reply@x.vn \
    bash "$here/alert-watchdog.sh" 2>"$work/err" &
  local pid=$!
  sleep "$1"
  if kill -0 "$pid" 2>/dev/null; then
    kill "$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
    code=running
  else
    wait "$pid"
    code=$?
  fi
  out=$(cat "$work/err")
  [ -r "$work/pid" ] && kill "$(cat "$work/pid")" 2>/dev/null
  rm -f "$work/pid"
  true
}

zalo() { grep -c 'sendMessage' "$work/curl.log"; }
mail() { grep -c 'smtp://' "$work/curl.log"; }
check() { # check NAME CONDITION-RESULT
  if [ "$2" = ok ]; then pass=$((pass + 1)); echo "ok   - $1"; else fail=$((fail + 1)); echo "FAIL - $1"; fi
}
is() { if [ "$1" = "$2" ]; then echo ok; else echo "got '$1', want '$2'"; fi; }

events() { printf '%s\n' "$@" >"$work/events"; }
rm -f "$work/state"

events "health_status: unhealthy" "sleep 1" "health_status: healthy"
run 4
check "unhealthy then healthy within grace sends nothing" "$(is "$(zalo)$(mail)" "00")"

rm -f "$work/state"
events "health_status: unhealthy"
run 4
check "unhealthy for grace sends one zalo and one mail (admins only)" "$(is "$(zalo) $(mail)" "1 1")"
grep -q 'boss@x.vn' "$work/curl.log" && ! grep -q 'staff@x.vn' "$work/curl.log"
check "the mail goes to the super_admin and not to the user role" "$(is "$?" 0)"
check "it remembers it alerted" "$(is "$(cat "$work/state")" alerted)"

rm -f "$work/state"
events die "sleep 1" start "sleep 0" "health_status: healthy"
FAKE_INSPECT="running healthy" run 4
check "die, start, healthy within grace (a deploy) sends nothing" "$(is "$(zalo)$(mail)" "00")"

rm -f "$work/state"
events "health_status: unhealthy" "sleep 3" "health_status: healthy"
run 6
check "healthy after the alert sends one recovery (two messages in all)" "$(is "$(zalo) $(mail)" "2 2")"
check "recovery clears the state" "$(is "$(cat "$work/state")" ok)"

rm -f "$work/state" "$work/lost"
events "health_status: unhealthy"
FAKE_HOLD=1 run 5
check "the events stream ending sends a lost-watch alert and exits with an error" "$(is "$code" 1)"
grep -q 'theo dõi' "$work/curl.log"
check "the lost-watch text is the one sent" "$(is "$?" 0)"

rm -f "$work/state"
events "health_status: unhealthy"
run 4
leak=ok
if grep -q "$TOKEN" "$work/err" || grep -q "$PASSWORD" "$work/err"; then leak=printed; fi
if grep 'ARGS:' "$work/curl.log" | grep -q -e "$TOKEN" -e "$PASSWORD"; then leak=in-arguments; fi
check "token and password are never printed nor put in curl's arguments" "$(is "$leak" ok)"

echo alerted >"$work/state"
events "sleep 1"
FAKE_INSPECT="running healthy" run 3
check "restarting while healthy after an alert sends the recovery once" "$(is "$(zalo) $(mail)" "1 1")"

echo alerted >"$work/state"
events "sleep 1"
FAKE_INSPECT="running unhealthy" run 5
check "restarting while still unhealthy after an alert does not alert again" "$(is "$(zalo)$(mail)" "00")"

# Docker down: its error text goes to stderr and the stream ends. systemd restarts us; the second start must stay quiet.
rm -f "$work/state" "$work/lost"
events "sleep 0"
FAKE_DEAD=1 run 3
first=$(zalo)
FAKE_DEAD=1 run 3
check "a second start while the stream is still lost sends nothing more" "$(is "$(zalo)" 0)"
check "the first start did tell once" "$(is "$first" 1)"

# A password with shell characters must not break or run anything.
rm -f "$work/state"
printf 'SMTP_PASSWORD=ab$cd;(`x`)\nZALO_BOT_TOKEN="%s"\n' "$TOKEN" >"$work/env"
events "health_status: unhealthy"
ENV_FILE="$work/env" run 4
check "an .env with shell characters is read as text and still alerts" "$(is "$(zalo)" 1)"

# Docker back: once its event stream has stayed open, the next loss is news again.
: >"$work/lost"
FAKE_INSPECT="running healthy" run 4
check "an event stream that stayed open clears the lost flag" "$(is "$([ -e "$work/lost" ] && echo present || echo gone)" gone)"
FAKE_DEAD=1 run 3
check "after Docker answered again, a new loss is reported again" "$(is "$(zalo)" 1)"

# inspect answers but docker events keeps failing (half-alive daemon): still one tell, not one per restart.
rm -f "$work/state" "$work/lost"
events "sleep 0"
FAKE_EVENTS_DEAD=1 run 3
first=$(zalo)
FAKE_EVENTS_DEAD=1 run 3
check "inspect ok but events dead: told once, then quiet" "$(is "$first $(zalo)" "1 0")"

# A .env with Windows line endings must not leave \r in the values.
rm -f "$work/state" "$work/lost"
printf 'ZALO_BOT_TOKEN=%s\r\nALERT_ZALO_CHAT_IDS=chat-a\r\n' "$TOKEN" >"$work/env"
events "health_status: unhealthy"
ENV_FILE="$work/env" run 4
check "a CRLF .env gives clean values (one Zalo call, token without a CR)" "$(is "$(zalo) $(grep -c "$(printf '%s\r' "$TOKEN")" "$work/curl.log")" "1 0")"

# Chat ids linked in the database (zalo_recipients) are added to ALERT_ZALO_CHAT_IDS.
sent_ids() { grep 'ARGS:.*chat_id' "$work/curl.log" | grep -o '"chat_id":"[^"]*"' | sed 's/"chat_id":"//; s/"$//' | sort | tr '\n' ' '; }
rm -f "$work/state"
events "health_status: unhealthy"
FAKE_PG_IDS='db-1\ndb-2\n' run 4
check "linked ids are added" "$(is "$(sent_ids)" "chat-a db-1 db-2 ")"

rm -f "$work/state"
events "health_status: unhealthy"
FAKE_PG_FAIL=1 run 4
check "psql failing falls back to env ids" "$(is "$(sent_ids) $code" "chat-a  running")"
check "psql failing logs one short line and no secret" "$(is "$(echo "$out" | grep -c 'recipients')$(echo "$out" | grep -c "$TOKEN")" "10")"

rm -f "$work/state"
events "health_status: unhealthy"
FAKE_PG_IDS='chat-a\ndb-1\ndb-1\n' run 4
check "duplicates between env and database are sent once" "$(is "$(sent_ids)" "chat-a db-1 ")"

rm -f "$work/state"
events "health_status: unhealthy"
FAKE_PG_IDS='db-1\nbad"id\nx,y z\n' run 4
check "a chat id with odd characters is dropped" "$(is "$(sent_ids)" "chat-a db-1 ")"

rm -f "$work/state"
events "health_status: unhealthy"
FAKE_PG_FAIL=1 run 4
leak=ok
grep -q "$TOKEN" "$work/err" && leak=printed
check "token never printed (psql error path)" "$(is "$leak" ok)"

# A database that hangs: the wait ends after PG_WAIT, env ids still get the message, and the run is short.
rm -f "$work/state"
events "health_status: unhealthy"
t0=$SECONDS
FAKE_PG_HANG=1 PG_WAIT=1 run 5
check "a hanging database falls back to env ids after PG_WAIT" "$(is "$(sent_ids)" "chat-a ")"
check "the hanging-database run logs one short line" "$(is "$(echo "$out" | grep -c 'recipients')" 1)"
stray=1
for _ in 1 2 3 4 5 6 7 8; do
  pgrep -f "sleep 31" >/dev/null || { stray=0; break; }
  sleep 0.25
done
check "no stray sleep is left by the hang test" "$(is "$stray" 0)"

echo

# --- web and disk probes (elc-go#9). Docker stays healthy in every case below.
probes_clean() { rm -f "$work/state" "$work/state".*; }
events "sleep 0"
probes_clean
run 6
check "all good: a quiet run sends nothing" "$(is "$(zalo)$(mail)" "00")"

probes_clean
FAKE_CODE_LOCAL=502 run 6
check "web (Next) answering 502 for the grace sends one zalo and one mail" "$(is "$(zalo) $(mail)" "1 1")"
grep -q 'trang web' "$work/curl.log" && grep -q 'boss@x.vn' "$work/curl.log" && ! grep -q 'staff@x.vn' "$work/curl.log"
check "it says the web is down and goes to admins only" "$(is "$?" 0)"

probes_clean
FAKE_CODE_LOCAL=000 run 6
check "web not answering at all (connection refused) alerts too" "$(is "$(zalo) $(mail)" "1 1")"

probes_clean
FAKE_CODE_LOCAL=404 run 6
check "a 404 from Next is not an outage" "$(is "$(zalo)$(mail)" "00")"

probes_clean
FAKE_CODE_PUBLIC=000 run 6
check "web fine inside but unreachable from outside alerts once" "$(is "$(zalo) $(mail)" "1 1")"
grep -q 'bên ngoài' "$work/curl.log"
check "and says it is the outside view" "$(is "$?" 0)"

probes_clean
FAKE_CODE_LOCAL=502 run 6
before=$(zalo)
check "the web outage alerted once" "$(is "$before" 1)"
check "the web outage state is remembered" "$(is "$(cat "$work/state.web" 2>/dev/null)" alerted)"

# an outage that lasts: a restart of the watchdog must not alert again
FAKE_CODE_LOCAL=502 run 6
check "restart during the same outage sends nothing new" "$(is "$(zalo) $(mail)" "0 0")"

# recovery after an alert
probes_clean
echo alerted >"$work/state.web"
run 4
check "web back after an alert sends one recovery" "$(is "$(zalo) $(mail)" "1 1")"
check "recovery clears the web state" "$(is "$(cat "$work/state.web")" ok)"

probes_clean
FAKE_DISK_PCT=93 run 6
check "disk at 93% (limit 90) alerts once" "$(is "$(zalo) $(mail)" "1 1")"
grep -q 'đĩa' "$work/curl.log"
check "and says disk" "$(is "$?" 0)"

probes_clean
FAKE_DISK_PCT=89 run 6
check "disk at 89% does not alert" "$(is "$(zalo)$(mail)" "00")"

probes_clean
echo alerted >"$work/state.disk"
FAKE_DISK_PCT=88 run 4
check "disk at 88% after an alert is not yet recovered (needs 5 points under the limit)" "$(is "$(zalo)$(mail)" "00")"
probes_clean
echo alerted >"$work/state.disk"
FAKE_DISK_PCT=80 run 4
check "disk back to 80% sends one recovery" "$(is "$(zalo) $(mail)" "1 1")"

probes_clean
FAKE_DISK_PCT=93 FAKE_CODE_LOCAL=502 run 6
check "two problems at once: one message each, not a flood" "$(is "$(zalo) $(mail)" "2 2")"

# Go down AND the pages failing: one outage, one message pair (not three)
probes_clean
events "health_status: unhealthy"
FAKE_CODE_LOCAL=502 FAKE_CODE_PUBLIC=502 run 7
check "Go down with the web failing too sends only the Go alert" "$(is "$(zalo) $(mail)" "1 1")"
grep -q 'máy chủ dữ liệu' "$work/curl.log" && ! grep -q 'trang web' "$work/curl.log"
check "and it is the Go message" "$(is "$?" 0)"

echo "$pass passed, $fail failed"
[ "$fail" -eq 0 ]
