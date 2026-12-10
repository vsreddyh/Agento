#!/usr/bin/env bash
# wol-agent — runs on the Wake-on-LAN target (the laptop), not on the VPS.
#
# It heartbeats to the relay so the app can show "active" vs "inactive", and
# long-polls the agent queue for a sleep command. Separate queues mean this
# can never consume the ESP32's wake flag (or vice versa).
#
# Config (environment, normally /etc/agento/wol-agent.env):
#   WOL_RELAY_URL  base of the relay, e.g. http://host:8080/wol
#                  (8080 is the compose default APP_PORT; remap it if needed)
#   WOL_TOKEN      the relay token (same one the ESP32 uses)
#   WOL_SLEEP_CMD  optional, default: systemctl suspend
#
# Install: see documentation.md → "Laptop agent (wake target)".
set -euo pipefail

: "${WOL_RELAY_URL:?set WOL_RELAY_URL, e.g. http://host:8080/wol}"
: "${WOL_TOKEN:?set WOL_TOKEN}"
SLEEP_CMD=${WOL_SLEEP_CMD:-systemctl suspend}
URL=${WOL_RELAY_URL%/}
WAIT=${WOL_POLL_WAIT:-20}

log() { printf '[wol-agent] %s\n' "$*" >&2; }

# A relay that is down, or a deploy that has not landed yet, answers 404/502.
# Back off instead of turning that into a request-per-second loop.
backoff=1
log "polling $URL"
while :; do
  # One beat per cycle keeps "active" fresh without a second loop. A failed
  # beat is not fatal: the link may be coming back after resume.
  curl -fsS -m 5 -X POST -H "X-Wol-Token: $WOL_TOKEN" \
    "$URL/heartbeat" >/dev/null 2>&1 || true

  reply=$(curl -sS -m "$((WAIT + 10))" -H "X-Wol-Token: $WOL_TOKEN" \
    -w '\n%{http_code}' "$URL/agent/poll?wait=$WAIT" 2>/dev/null || true)
  code=$(printf '%s' "$reply" | tail -n 1)
  body=$(printf '%s' "$reply" | sed '$d')

  case "$code" in
    200)
      backoff=1
      if [[ "$body" == *'"action":"sleep"'* ]]; then
        log "sleep requested; running: $SLEEP_CMD"
        # shellcheck disable=SC2086 # deliberate word-splitting of the command
        $SLEEP_CMD || log "sleep command failed"
      fi
      ;;
    204)
      backoff=1
      ;;
    *)
      log "poll returned HTTP ${code:-none}; retrying in ${backoff}s"
      sleep "$backoff"
      backoff=$(( backoff < 30 ? backoff * 2 : 30 ))
      continue
      ;;
  esac

  # The long poll already spaces cycles; this only back off the immediate
  # 200 we get right after a command, so a failed suspend cannot spin.
  sleep 1
done
