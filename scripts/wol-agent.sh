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
NO_NIC="no wired adapter attached (Wake-on-LAN not armed)"

log() { printf '[wol-agent] %s\n' "$*" >&2; }

# One beat per cycle keeps "active" fresh without a second loop. A reason tells
# the relay why a sleep was refused so the app shows that instead of "asleep";
# an empty reason clears it. A failed beat is not fatal: the link may be coming
# back after resume.
beat() {
  local reason=${1:-}
  if [[ -n "$reason" ]]; then
    # A refusal reason is the only way the app learns why sleep did not
    # happen, so retry once on a transient relay failure.
    for _ in 1 2; do
      if curl -fsS -m 5 -X POST -H "X-Wol-Token: $WOL_TOKEN" \
        --data-urlencode "reason=$reason" "$URL/heartbeat" >/dev/null 2>&1; then
        return 0
      fi
      sleep 1
    done
    log "could not report reason to relay"
  else
    curl -fsS -m 5 -X POST -H "X-Wol-Token: $WOL_TOKEN" \
      "$URL/heartbeat" >/dev/null 2>&1 || true
  fi
}

# A magic packet needs an armed wired NIC. Prefer ethtool's "Wake-on: g" on a
# wired interface, and also accept an enabled USB device/interface wakeup (the
# RTL8153 dongle armed by wol-enable.service / 81-wol.rules). Without either,
# suspending would strand the laptop un-wakeable (#711).
wol_nic_ready() {
  local path iface wakeon real iface_dir usb_dev
  for path in /sys/class/net/*; do
    iface=${path##*/}
    [[ "$iface" == "lo" || -d "$path/wireless" ]] && continue
    [[ "$(cat "$path/type" 2>/dev/null || true)" == "1" ]] || continue
    if command -v ethtool >/dev/null 2>&1; then
      wakeon=$(ethtool "$iface" 2>/dev/null | sed -n 's/^[[:space:]]*Wake-on:[[:space:]]*//p' || true)
      [[ "$wakeon" == *g* ]] && return 0
    fi
    # USB dongles (RTL8153): the netdev sits at
    # /sys/devices/.../usb1/1-2/1-2:1.0/net/<iface>, so dirname x2 is the USB
    # interface and dirname x3 is the USB device where 81-wol.rules arms
    # power/wakeup. Check both (and the netdev's device symlink), gated on a
    # real USB device so a hub or PCI parent cannot satisfy the fallback.
    real=$(readlink -f "$path" 2>/dev/null || true)
    if [[ -n "$real" ]]; then
      iface_dir=$(dirname "$(dirname "$real")")
      usb_dev=$(dirname "$iface_dir")
      if [[ -f "$usb_dev/idVendor" ]]; then
        if [[ "$(cat "$path/device/power/wakeup" 2>/dev/null || true)" == "enabled" ]] ||
           [[ "$(cat "$iface_dir/power/wakeup" 2>/dev/null || true)" == "enabled" ]] ||
           [[ "$(cat "$usb_dev/power/wakeup" 2>/dev/null || true)" == "enabled" ]]; then
          return 0
        fi
      fi
    fi
  done
  return 1
}

# A relay that is down, or a deploy that has not landed yet, answers 404/502.
# Back off instead of turning that into a request-per-second loop.
backoff=1
refusal=""
log "polling $URL"
while :; do
  # A no-NIC refusal stays visible until a wired adapter is plugged in. Other
  # refusals (a failed suspend) clear after one full poll cycle with no new
  # command, so the app's 5s status polling has time to see the reason.
  if [[ "$refusal" == "$NO_NIC" ]] && wol_nic_ready; then
    refusal=""
  fi
  beat "$refusal"

  reply=$(curl -sS -m "$((WAIT + 10))" -H "X-Wol-Token: $WOL_TOKEN" \
    -w '\n%{http_code}' "$URL/agent/poll?wait=$WAIT" 2>/dev/null || true)
  code=$(printf '%s' "$reply" | tail -n 1)
  body=$(printf '%s' "$reply" | sed '$d')

  case "$code" in
    200)
      backoff=1
      if [[ "$body" == *'"action":"sleep"'* ]]; then
        if ! wol_nic_ready; then
          log "sleep refused: $NO_NIC"
          refusal=$NO_NIC
          beat "$refusal"
          continue
        fi
        # A fresh suspend clears any earlier transient refusal so the first
        # heartbeat after a successful resume cannot re-report an old failure.
        refusal=""
        log "sleep requested; running: $SLEEP_CMD"
        # shellcheck disable=SC2086 # deliberate word-splitting of the command
        if ! $SLEEP_CMD; then
          log "sleep command failed"
          refusal="sleep failed or refused by the host"
          beat "$refusal"
        fi
      fi
      ;;
    204)
      backoff=1
      # A completed poll cycle with no command clears a transient refusal
      # (the no-NIC reason stays until an adapter is plugged in).
      if [[ -n "$refusal" && "$refusal" != "$NO_NIC" ]]; then
        refusal=""
      fi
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
