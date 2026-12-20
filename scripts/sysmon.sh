#!/usr/bin/env bash
set -euo pipefail

# Whole-host Linux usage sampler + reporter.
#
# `record` appends one line per run to run/sysmon/YYYY-MM-DD.tsv with
#   epoch  cpu%  load1  mem%  swap%  disk%
# (CPU% is measured as a 1s delta inside the call, so each cron run is
# self-contained — no state between runs.)
#
# It also appends one line per long-running compose service to
# run/sysmon/containers-YYYY-MM-DD.tsv with
#   epoch  service  running  health  streak
# (running 0/1; health healthy/unhealthy/starting/none/missing; a missing
# container records running=0, health=missing, streak=-1) — #644: a dead
# upstream shows up as a sample instead of only as an app-side 502.
#
# `report [YYYY-MM-DD]` prints current / avg / min / max / p95 for each
# metric from that day's samples (default: today).
#
# `install` / `remove` manage the every-minute sampler crontab entry.

REPO="$(cd "$(dirname "$0")/.." && pwd)"
TSV_DIR="$REPO/run/sysmon"

# shellcheck source=scripts/lib/common.sh
. "$REPO/scripts/lib/common.sh"
load_root_env

# Minimal log helpers when run standalone (hermes.sh defines these itself).
# Test for a shell FUNCTION (declare -F), not for any command of that name:
# /usr/bin/info (GNU texinfo) exists on the host, so `command -v info`
# succeeded, the helper was never defined, and `install` paged texinfo and
# exited 1 under `set -e` after already writing crontab.
declare -F warn >/dev/null 2>&1 || warn() { echo -e "\033[1;33m[WARN]\033[0m  $*" >&2; }
declare -F info >/dev/null 2>&1 || info() { echo -e "\033[0;32m[INFO]\033[0m  $*" >&2; }

# ── Sample one row ─────────────────────────────────────
sample() {
    local cpu load1 now mem_pct swap_pct disk_pct
    local pre_total pre_idle post_total post_idle dtotal didle

    # One store decision for the whole sample: probe for the store holding
    # our containers first, then fall back to the socket. Without this,
    # concurrent sysmon/container-watchdog runs could read different stores
    # for the same minute.
    # shellcheck disable=SC2086
    _podman_probe_store $CONTAINER_SERVICES || true
    _podman_pick_store

    load1="$(cut -d' ' -f1 /proc/loadavg)"

    # CPU% via two /proc/stat reads ~1s apart (tmp worktables keep /proc/stat
    # deltas local to this call, so each cron run is self-contained).
    read -r pre_total pre_idle < <(awk '/^cpu /{t=0; for(i=2;i<=NF;i++) t+=$i; print t, $5}' /proc/stat)
    sleep 1
    read -r post_total post_idle < <(awk '/^cpu /{t=0; for(i=2;i<=NF;i++) t+=$i; print t, $5}' /proc/stat)

    dtotal=$((post_total - pre_total)); didle=$((post_idle - pre_idle))
    if (( dtotal > 0 )); then
        cpu=$(( (dtotal - didle) * 100 / dtotal ))
    else
        cpu=0
    fi

    read -r total_mem free_mem < <(awk '/MemTotal/{t=$2} /MemAvailable/{a=$2} END{print t, a}' /proc/meminfo)
    total_mem="${total_mem:-0}"; free_mem="${free_mem:-0}"
    if (( total_mem > 0 )); then
        mem_pct=$(( (total_mem - free_mem) * 100 / total_mem ))
    else
        mem_pct=0
    fi

    read -r swap_total swap_free < <(awk '/SwapTotal/{t=$2} /SwapFree/{f=$2} END{print t, f}' /proc/meminfo)
    swap_total="${swap_total:-0}"; swap_free="${swap_free:-0}"
    if (( swap_total > 0 )); then
        swap_pct=$(( (swap_total - swap_free) * 100 / swap_total ))
    else
        swap_pct=0
    fi

    disk_pct="$(df / --output=pcent 2>/dev/null | tail -1 | tr -dc '0-9' || echo 0)"

    now="$(date +%s)"
    # Day file resolved per-call so long-lived shells crossing midnight
    # don't keep appending to yesterday's file. Lock so concurrent
    # manual runs can't interleave short writes.
    {
        flock -n 9 || { warn "sysmon sample already in progress — skipping."; return 0; }
        printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$now" "$cpu" "$load1" "$mem_pct" "$swap_pct" "$disk_pct" >> "$TSV_DIR/$(date +%F).tsv"
        sample_containers "$now"
    } 9>"$TSV_DIR/.lock"
}

# ── Container health rows ────────────────────────────────
# One row per long-running compose service per sample, in a SEPARATE day
# file (`containers-YYYY-MM-DD.tsv`: `epoch service running health
# streak`) — the main TSV's 6-column contract feeds `report`'s parser,
# which skips anything else, so container columns must never ride along
# (#644: a dead upstream shows up here as a sample, not just as an app
# 502). Missing container: running=0, health=missing, streak=-1.
CONTAINER_SERVICES="health-api proxy wol-relay"

container_state() {
    local svc="$1" name running health streak
    # Shared resolver + health reader (lib/common.sh); `|| true` so a dead
    # socket degrades to "missing" instead of aborting the sample under
    # `set -o pipefail`.
    name="$(compose_container_for "$svc" || true)"
    if [[ -z "$name" ]]; then
        printf '0 missing -1\n'
        return 0
    fi
    running="$(inspect_field "$name" '{{.State.Running}}')"
    [[ "$running" == "true" ]] && running=1 || running=0
    read -r health streak < <(health_of "$name"; echo) || true
    printf '%s %s %s\n' "$running" "${health:-none}" "${streak:-0}"
}

sample_containers() {
    local now="$1" svc running health streak
    command -v podman >/dev/null 2>&1 || return 0
    for svc in $CONTAINER_SERVICES; do
        read -r running health streak < <(container_state "$svc"; echo) || true
        running="${running:-0}"
        health="${health:-missing}"
        streak="${streak:--1}"
        printf '%s\t%s\t%s\t%s\t%s\n' "$now" "$svc" "$running" "$health" "$streak" >> "$TSV_DIR/containers-$(date +%F).tsv"
    done
}

# ── Stats for one day's file ───────────────────────────
stats() {
    local date="${1:-$(date +%F)}" f
    f="$TSV_DIR/$date.tsv"
    [[ -f "$f" ]] || { warn "no samples for $date ($f)"; exit 1; }

    local body
    body="$(python3 - "$f" "$date" "$TSV_DIR/containers-$date.tsv" <<'PY'
import statistics, sys
f, date, cfile = sys.argv[1], sys.argv[2], sys.argv[3]
rows = []
for line in open(f):
    parts = line.rstrip("\n").split("\t")
    if len(parts) == 6:
        rows.append([float(p) for p in parts])
if not rows:
    print("no rows"); raise SystemExit(0)
cur = rows[-1]
lines = [f"sysmon · {date} · {len(rows)} samples", ""]
labels = ["cpu%", "load1", "mem%", "swap%", "disk%"]
hdr = f"{'':<8}{'cur':>8}{'avg':>8}{'min':>8}{'max':>8}{'p95':>8}"
lines.append(hdr)
lines.append("-" * len(hdr))
for i, label in enumerate(labels, start=1):
    col = [r[i] for r in rows]
    avg = statistics.fmean(col)
    p95 = sorted(col)[int(0.95 * (len(col) - 1))]
    lines.append(f"{label:<8}{cur[i]:>8.1f}{avg:>8.1f}{min(col):>8.1f}{max(col):>8.1f}{p95:>8.1f}")
# Container health (#644): last sample per service plus how many of today's
# samples were not healthy — a dead upstream shows up here as a count, not
# just as an app-side 502. Absent file (pre-upgrade days) skips silently.
try:
    crows = {}
    with open(cfile) as fh:
        for line in fh:
            parts = line.rstrip("\n").split("\t")
            if len(parts) == 5:
                crows[parts[1]] = parts
    if crows:
        # bad = samples needing attention, not samples the watchdog would
        # act on: "unhealthy" (or a stopped container) wants a look, and so
        # does "none"/"missing" (no health data — rare, all long-running
        # services define healthchecks). The watchdog deliberately leaves running/none alone
        # (no failing signal; the exec probe is its only check there).
        lines += ["", "containers (last sample + non-healthy samples today):"]
        with open(cfile) as fh:
            allrows = [l.rstrip("\n").split("\t") for l in fh]
        for svc in sorted(crows):
            last = crows[svc]
            bad = sum(1 for r in allrows if len(r) == 5 and r[1] == svc and r[3] != "healthy")
            lines.append(f"{svc:<12}running={last[2]} health={last[3]} streak={last[4]} bad={bad}")
except FileNotFoundError:
    pass
print("\n".join(lines))
PY
)"
    echo "$body"
}

# ── Cron management ────────────────────────────────────
cron_lines() {
    echo "* * * * * bash $REPO/scripts/sysmon.sh record >> $REPO/run/sysmon.log 2>&1"
}

install_cron() {
    command -v crontab >/dev/null 2>&1 || { warn "crontab not found"; return 1; }
    mkdir -p "$REPO/run"
    {
        flock -n 9 || { warn "cron update already in progress — skipping."; return 0; }
        if crontab -l 2>/dev/null | grep -qF "sysmon.sh record"; then
            info "sysmon cron already installed."
            return 0
        fi
        ( crontab -l 2>/dev/null | grep -vF "sysmon.sh" || true; cron_lines ) | crontab -
        info "sysmon cron installed: sample every minute."
    } 9>"$REPO/run/cron.lock"
}

remove_cron() {
    if command -v crontab >/dev/null 2>&1; then
        mkdir -p "$REPO/run"
        {
            flock -n 9 || { warn "cron update already in progress — skipping."; return 0; }
            ( crontab -l 2>/dev/null | grep -vF "sysmon.sh" || true ) | crontab - || true
            info "sysmon cron removed."
        } 9>"$REPO/run/cron.lock"
    fi
}

# ── Entry ──────────────────────────────────────────────
cmd="${1:-report}"
case "$cmd" in
    record) mkdir -p "$TSV_DIR"; sample ;;
    report) stats "${2:-$(date +%F)}" ;;
    install) install_cron ;;
    remove) remove_cron ;;
    *) warn "usage: $0 {record|report [YYYY-MM-DD]|install|remove}"; exit 1 ;;
esac