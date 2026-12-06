#!/usr/bin/env bash
# Tells people when the elc-go container stops answering. It runs on the host, outside Go, because
# a dead Go cannot report itself. It listens to Docker events (no timer, no cron) and sends one
# Zalo message and one email after the container has been unhealthy or gone for GRACE seconds.
#
# Works with bash 3.2 (macOS) and the server's bash. Never prints the token or the password.
# Settings come from the environment (tests set them) or from ENV_FILE (the app's .env).
set -u

DOCKER=${DOCKER:-docker}
CURL=${CURL:-curl}
CONTAINER=${CONTAINER:-elc-go}
PG_CONTAINER=${PG_CONTAINER:-elc-postgres}
PG_WAIT=${PG_WAIT:-5} # seconds to wait for the database before using only ALERT_ZALO_CHAT_IDS
GRACE=${GRACE:-60}
ENV_FILE=${ENV_FILE:-/var/www/elc-go/.env}
STATE_FILE=${STATE_FILE:-/var/lib/elc-alert-watchdog/state}
ZALO_API=${ZALO_API:-https://bot-api.zaloplatforms.com}
LOST_BACKOFF=${LOST_BACKOFF:-60} # seconds to wait before exiting when the event stream ends
LOST_FILE=${LOST_FILE:-$STATE_FILE.lost}
READ_TICK=${READ_TICK:-15}     # seconds between looks at a quiet stream
ALIVE_AFTER=${ALIVE_AFTER:-10} # a stream that stayed open this long proves docker events works again

# Read only the keys we need from .env, as plain text: the file is never run as shell, so a
# password with $ ( ; or a backtick cannot break or hijack this script.
if [ -r "$ENV_FILE" ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    line=${line%$'\r'}
    case $line in
      ZALO_BOT_TOKEN=* | ALERT_ZALO_CHAT_IDS=* | ADMIN_EMAILS=* | SMTP_HOST=* | SMTP_PORT=* | SMTP_USERNAME=* | SMTP_PASSWORD=* | SMTP_FROM=*)
        key=${line%%=*}
        value=${line#*=}
        case $value in
          \"*\") value=${value#\"}; value=${value%\"} ;;
          \'*\') value=${value#\'}; value=${value%\'} ;;
        esac
        export "$key=$value"
        ;;
    esac
  done <"$ENV_FILE"
fi

log() { printf '%s watchdog: %s\n' "$(date -u '+%FT%TZ')" "$1" >&2; }

# db_chat_ids prints the chat ids linked in the database by active admins, one per line. When Go is
# dead only this script can send, so it asks Postgres itself. Any failure (no container, no table
# yet, slow answer) prints nothing and one short log line; the error text is never logged.
# No `timeout` command (macOS has none): the query runs in the background and is killed after PG_WAIT.
db_chat_ids() {
  local sql="SELECT r.chat_id FROM zalo_recipients r JOIN users u ON u.id = r.user_id WHERE u.status = 'active' AND u.role IN ('admin','super_admin')"
  local tmp pid killer rc
  tmp=$(mktemp)
  "$DOCKER" exec "$PG_CONTAINER" sh -c 'PGCONNECT_TIMEOUT=3 PGOPTIONS="-c statement_timeout=4000" psql -tA -U "${POSTGRES_USER:-elc}" -d "${POSTGRES_DB:-elc}" -c "$1"' sh "$sql" >"$tmp" 2>/dev/null &
  pid=$!
  { sleep "$PG_WAIT"; kill "$pid" 2>/dev/null; } >/dev/null 2>&1 &
  killer=$!
  wait "$pid" 2>/dev/null
  rc=$?
  kill "$killer" 2>/dev/null
  wait "$killer" 2>/dev/null
  if [ "$rc" -eq 0 ]; then cat "$tmp"; else log "zalo: cannot read linked recipients, using ALERT_ZALO_CHAT_IDS only"; fi
  rm -f "$tmp"
}

# send_zalo TEXT: one message per chat id (env list plus database list, no repeats). The token goes
# to curl on stdin, not in its arguments. An id with characters outside [A-Za-z0-9_.-] is dropped,
# so nothing can be injected into the JSON body.
send_zalo() {
  if [ -z "${ZALO_BOT_TOKEN:-}" ]; then
    log "zalo: not configured"
    return 0
  fi
  local id seen=$'\n' all
  all=$(printf '%s\n' "${ALERT_ZALO_CHAT_IDS:-}" | tr ',' '\n'; db_chat_ids)
  while IFS= read -r id; do
    id=${id// /}
    id=${id%$'\r'}
    [ -n "$id" ] || continue
    case $id in *[!A-Za-z0-9_.-]*) log "zalo: a chat id was dropped"; continue ;; esac
    case $seen in *$'\n'"$id"$'\n'*) continue ;; esac
    seen=$seen$id$'\n'
    printf 'url = "%s/bot%s/sendMessage"\n' "$ZALO_API" "$ZALO_BOT_TOKEN" |
      "$CURL" -sS -f -m 10 -K - -X POST -H 'Content-Type: application/json' \
        -d "{\"chat_id\":\"$id\",\"text\":\"$1\"}" -o /dev/null ||
      log "zalo: a send failed"
  done <<<"$all"
  [ "$seen" = $'\n' ] && log "zalo: no chat ids"
  return 0
}

# admin_emails prints the addresses ADMIN_EMAILS gives the admin or super_admin role.
admin_emails() {
  local entry email role
  local IFS=,
  for entry in ${ADMIN_EMAILS:-}; do
    entry=${entry// /}
    [ -n "$entry" ] || continue
    email=${entry%%:*}
    role=admin
    case $entry in *:*) role=${entry#*:} ;; esac
    role=$(printf '%s' "$role" | tr '[:upper:]' '[:lower:]')
    case $role in admin | super_admin) printf '%s\n' "$email" ;; esac
  done
}

# send_mail TEXT: one mail per admin, over SMTP with STARTTLS (or TLS on port 465).
send_mail() {
  if [ -z "${SMTP_HOST:-}" ]; then
    log "mail: SMTP_HOST not set"
    return 0
  fi
  local scheme=smtp port=${SMTP_PORT:-587} from=${SMTP_FROM:-no-reply@localhost} to file subject cred
  [ "$port" = 465 ] && scheme=smtps
  subject="=?UTF-8?B?$(printf '%s' '[ELC] Cảnh báo hệ thống' | base64 | tr -d '\n')?="
  file=$(mktemp)
  while read -r to; do
    [ -n "$to" ] || continue
    {
      printf 'From: %s\r\nTo: %s\r\nSubject: %s\r\n' "$from" "$to" "$subject"
      printf 'Date: %s\r\nMessage-ID: <%s.%s@elc-alert-watchdog>\r\n' "$(date -u '+%a, %d %b %Y %H:%M:%S +0000')" "$$" "$RANDOM"
      printf 'MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n'
      printf '%s\n' "$1" | base64 | awk '{printf "%s\r\n", $0}'
    } >"$file"
    {
      if [ -n "${SMTP_USERNAME:-}" ]; then
        cred="$SMTP_USERNAME:${SMTP_PASSWORD:-}"
        cred=${cred//\\/\\\\}
        cred=${cred//\"/\\\"}
        printf 'user = "%s"\n' "$cred"
      fi
      printf 'url = "%s://%s:%s"\n' "$scheme" "$SMTP_HOST" "$port"
    } | "$CURL" -sS -m 20 -K - --ssl-reqd --mail-from "$from" --mail-rcpt "$to" -T "$file" ||
      log "mail: a send failed"
  done < <(admin_emails)
  rm -f "$file"
}

notify() {
  log "sending: $1"
  send_zalo "$1"
  send_mail "$1"
}

TEXT_DOWN="Web ELC: máy chủ dữ liệu (Go) không trả lời trong ${GRACE} giây. Có thể web đang lỗi, hãy mở thử trang chủ. Đã báo kỹ thuật."
TEXT_UP="Web ELC: máy chủ dữ liệu (Go) đã hoạt động lại."
TEXT_LOST="Web ELC: công cụ theo dõi máy chủ dữ liệu bị dừng, nên không còn biết Go sống hay chết. Đã báo kỹ thuật."

alerted=0
if [ -r "$STATE_FILE" ] && [ "$(cat "$STATE_FILE" 2>/dev/null)" = alerted ]; then alerted=1; fi
save() {
  mkdir -p "$(dirname "$STATE_FILE")" 2>/dev/null
  if [ "$alerted" = 1 ]; then echo alerted; else echo ok; fi >"$STATE_FILE" 2>/dev/null || log "cannot write the state file"
}

# Open the event stream first, then look at the state now, so nothing falls between the two.
exec 3< <("$DOCKER" events --filter "container=$CONTAINER" --filter event=health_status \
  --filter event=die --filter event=start --filter event=stop \
  --format '{{.Action}}')

bad=0
deadline=0
become_bad() {
  [ "$bad" = 1 ] && return 0
  bad=1
  deadline=$((SECONDS + GRACE))
}
become_good() {
  bad=0
  if [ "$alerted" = 1 ]; then
    alerted=0
    save
    notify "$TEXT_UP"
  fi
}

now=$("$DOCKER" inspect -f '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}}' "$CONTAINER" 2>/dev/null)
started=$SECONDS
case $now in
  "running healthy") become_good ;;
  *) become_bad ;;
esac

while true; do
  if [ "$bad" = 1 ] && [ "$alerted" = 0 ]; then
    wait=$((deadline - SECONDS))
    [ "$wait" -lt 1 ] && wait=1
    read -r -t "$wait" line <&3
  else
    read -r -t "$READ_TICK" line <&3
  fi
  rc=$?
  # The stream stayed open long enough: events work again, so the next loss is news. (Not at
  # startup: `docker inspect` can answer while `docker events` still fails.)
  if [ "$rc" -eq 0 ] || [ "$rc" -gt 128 ]; then
    [ $((SECONDS - started)) -ge "$ALIVE_AFTER" ] && rm -f "$LOST_FILE"
  fi
  if [ "$rc" -gt 128 ]; then # timed out: still not healthy after GRACE
    if [ "$bad" = 1 ] && [ "$alerted" = 0 ] && [ "$SECONDS" -ge "$deadline" ]; then
      alerted=1
      save
      notify "$TEXT_DOWN"
    fi
    continue
  fi
  if [ "$rc" -ne 0 ]; then # the event stream ended: nobody is watching any more
    # Tell once per outage, not once per restart: with Docker down systemd restarts us every few seconds.
    if [ ! -e "$LOST_FILE" ]; then
      notify "$TEXT_LOST"
      mkdir -p "$(dirname "$LOST_FILE")" 2>/dev/null
      : >"$LOST_FILE" 2>/dev/null
    fi
    sleep "$LOST_BACKOFF"
    exit 1
  fi
  case $line in
    "health_status: unhealthy" | die | stop) become_bad ;;
    "health_status: healthy") become_good ;;
  esac
done
