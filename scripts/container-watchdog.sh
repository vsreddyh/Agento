#!/usr/bin/env bash
set -euo pipefail

# Container watchdog for the live stack (#644).
#
# podman kept reporting a dead health-api as `Up (healthy)` because conmon
# died with the process: no exit file was ever written, `restart:
# unless-stopped` was never evaluated, and the health check failed forever
# against a container that no longer existed. The compose healthcheck alone
# cannot fix that — something has to notice the record is wrong and
# recreate the container.
#
# `check` (every minute via cron) inspects the long-running services
# (health-api, proxy, wol-relay — the one-shot retention job is excluded:
# Exited 0 is its healthy state) and force-recreates a service whose record
# is stale:
#   - Running=true but `podman exec` refuses twice a few seconds apart
#     (process gone, record says running — the exact #644 signature; a
#     single refusal can be a transient socket hiccup, so one probe never
#     recreates), or
#   - health not "healthy" with a failing streak past UNHEALTHY_STREAK
#     (covers "unhealthy", where retries are already exhausted; a
#     "starting" container is always hands-off — boots resolve on their
#     own past the start period), or
#   - not running — exited records, or no container while a sibling service
#     is still running (a bare `podman stop` leaves an exited record;
#     `hermes.sh stop`/`clean` remove everything, which reads as
#     intentionally down and is left alone — as is a fully stopped stack
#     where no sibling is running).
#
# A container with no health data at all ("none") never triggers the streak
# path — there is no failing signal to act on, and the exec probe above is
# its only liveness check.
#
# All long-running services are expected to be always up: stopping one alone
# for maintenance is recreated within a minute by design — take the whole
# stack down with `hermes.sh stop` instead.
#
# Recreate removes the record first and then lets compose bring the service
# back (`podman-compose --env-file .env -f docker/docker-compose.yml up -d`,
# from the repo root; the `podman_compose()` wrapper in scripts/lib/common.sh
# supplies those flags — without `--env-file`, compose reads `.env` from
# `docker/` and every secret falls back empty): plain `up -d` keeps a
# stale-"running" record, so the record has to go first. podman-compose puts
# the services in one pod, where a per-container `rm -f` is refused ("has
# dependent containers") — a pod member's whole pod is removed and the
# whole project brought back instead. Success is the container id changing:
# `up -d` exits 0 as a no-op on the old record, so its exit code alone is
# never proof.
#
# `install` / `remove` manage the every-minute crontab entry (mirroring
# sysmon.sh). Wired into `hermes.sh init` / `clean`, like the sysmon sampler —
# `start`/`restart` do not install it, so existing hosts need an `init` (or a
# direct `container-watchdog.sh install`) before the watchdog is live.

REPO="$(cd "$(dirname "$0")/.." && pwd)"
COMPOSE="$REPO/docker/docker-compose.yml"
# Overridable for tests (a temp dir keeps the fake-run state, lock and log
# off the live ones).
RUN_DIR="${RUN_DIR:-$REPO/run}"
# Overridable for tests (a fake podman + temp log keep the live log clean).
LOG_FILE="${LOG_FILE:-$RUN_DIR/container-watchdog.log}"
# Set when the watchdog itself removed the pod for a heal. If the following
# `up -d` fails, every service is gone and the stack reads as "intentionally
# down" (the watchdog stands down when no sibling is live) — that is how a
# single failed heal turns into a permanent outage. The marker keeps `check`
# retrying the whole-project `up -d` until it succeeds; `hermes.sh stop`/`clean`
# clear it because that is a deliberate hold.
HEAL_FILE="$RUN_DIR/container-watchdog.heal-pending"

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

# Long-running compose services only: retention is one-shot, so an exited
# retention record is healthy and must never trigger a recreate.
SERVICES="health-api proxy wol-relay"
# A non-healthy container is only recreated once its failing streak passes
# this: "unhealthy" already implies retries exhausted (10 x 10s). Boots need
# no bar here — "starting" containers are hands-off before the streak is
# ever consulted (see check_service).
UNHEALTHY_STREAK=3

log() {
    echo "$(date '+%F %T') container-watchdog: $*" >>"$LOG_FILE"
}

# Shared podman helpers (compose_container_for, inspect_field, health_of)
# live in lib/common.sh, so the watchdog and sysmon read a container the
# same way.
# pod_all_ours <pod> — every container in the pod is verifiably this
# checkout's. `podman pod rm -f` removes the whole pod, and the compose
# project name defaults to the dir basename, so every checkout on the host
# shares `pod_docker`: the one verified container that led us here is not
# enough. Fails CLOSED: the gate guards a destructive removal, so a failed
# or empty listing (dead socket, sudo failure, nothing to enumerate) is a
# refusal, not a pass. Any unverifiable member means hands off.
pod_all_ours() {
    local pod="$1" member members
    if ! members="$(podman_or_sudo ps -a --filter "pod=${pod}" --format '{{.Names}}' 2>/dev/null)"; then
        return 1
    fi
    [[ -n "$members" ]] || return 1
    while IFS= read -r member; do
        [[ -z "$member" ]] && continue
        container_is_ours "$member" || return 1
    done <<<"$members"
    return 0
}

# recreate <service> <container-or-empty> <reason> — drop the (possibly
# stale) record, then let compose bring the service back. `up -d` alone
# would keep a stale-"running" record (config unchanged), so the removal
# first is the whole fix, not belt and braces. Before the record goes, its
# last words are preserved in the log: exit code, OOM flag and daemon error
# plus a bounded log tail — the removal destroys all three, so this happens
# here, once, for every recreate path (not just the exited one, where the
# evidence is most obviously needed).
#
# podman-compose puts every service of a project in ONE pod, and a
# per-container `rm -f` inside a pod is refused ("has dependent containers
# which must be removed before it"). A pod member's whole pod is therefore
# removed and the whole project brought back; only a container outside a pod
# is recreated per service. A failed removal is a failed recreate, never a
# silently continued one.
#
# Success is verified by the container id changing: `up -d` exits 0 as a
# no-op while the old record still exists (that false success once logged
# "recreated" forever on a record that never changed), so the exit code is
# not proof on its own.
recreate() {
    local svc="$1" name="$2" reason="$3" detail pod old_id new_id new_name rm_out
    if [[ -n "$name" ]]; then
        # Preserve the triage signal before the record is destroyed (#644):
        # exit code, OOM flag and daemon error distinguish a crash from a
        # silent death, and a bounded log tail keeps the last words.
        # The removal destroys all three, so this happens here, once,
        # for every recreate path — not just the exited one, where the
        # evidence is most obviously needed.
        detail="$(inspect_field "$name" 'exit={{.State.ExitCode}} oom={{.State.OOMKilled}} err={{.State.Error}}')"
        log "$svc ($name): last words before recreate:"
        podman_or_sudo logs --tail 30 "$name" 2>/dev/null | head -c 4000 >>"$LOG_FILE" 2>&1 || true
        reason="$reason${detail:+, $detail}"
        log "$svc ($name): $reason — recreating"
        # Read the identity BEFORE removing: the pod decides how to remove,
        # the id decides afterwards whether anything actually changed.
        pod="$(inspect_field "$name" '{{.Pod}}' 2>/dev/null || true)"
        old_id="$(inspect_field "$name" '{{.Id}}' 2>/dev/null || true)"
        if [[ -n "$pod" ]]; then
            log "$svc ($name): in pod $pod, where per-container rm is refused — recreating the whole pod"
            if ! pod_all_ours "$pod"; then
                log "$svc ($name): pod $pod holds containers that are not verifiably this checkout's — leaving the pod alone"
                return 0
            fi
            # Two lines: the service, then the store the pod was found in.
            # If `up -d` below fails, check() retries in that same store
            # instead of letting the empty-stack socket fallback relocate
            # the stack (a pre-migration rootless stack must not move into
            # root's store just because the unit file exists).
            mkdir -p "$RUN_DIR"
            printf '%s\n%s\n' "$svc" "$_PODMAN_STORE" >"$HEAL_FILE"
            if ! podman_or_sudo pod rm -f "$pod" >>"$LOG_FILE" 2>&1; then
                log "$svc: RECREATE FAILED — pod rm $pod failed — manual 'hermes.sh restart' needed"
                return 1
            fi
            # No service argument: the whole pod went down, so the whole
            # project comes back (a per-service up would start only one).
            if ! podman_compose -f "$COMPOSE" up -d >>"$LOG_FILE" 2>&1; then
                log "$svc: RECREATE FAILED — up -d after pod rm $pod failed — manual 'hermes.sh restart' needed"
                return 1
            fi
        else
            if ! rm_out="$(podman_or_sudo rm -f "$name" 2>&1)"; then
                log "$svc ($name): RECREATE FAILED — rm failed: ${rm_out:0:500} — manual 'hermes.sh restart' needed"
                return 1
            fi
            if ! podman_compose -f "$COMPOSE" up -d "$svc" >>"$LOG_FILE" 2>&1; then
                log "$svc: RECREATE FAILED — manual 'hermes.sh restart' needed"
                return 1
            fi
        fi
        # `up -d` exiting 0 proves nothing (a stale record survives it as a
        # no-op), so success is the id actually changing. The name can change
        # on recreate, so fall back to compose discovery when the old name is
        # gone.
        new_id="$(inspect_field "$name" '{{.Id}}' 2>/dev/null || true)"
        if [[ -z "$new_id" ]]; then
            new_name="$(compose_container_for "$svc")"
            if [[ -n "$new_name" ]]; then
                new_id="$(inspect_field "$new_name" '{{.Id}}' 2>/dev/null || true)"
            fi
        fi
        if [[ -n "$new_id" && "$new_id" != "$old_id" ]]; then
            rm -f "$HEAL_FILE"
            log "$svc: recreated"
        else
            log "$svc: RECREATE FAILED — record unchanged (up -d left the old container) — manual 'hermes.sh restart' needed"
            return 1
        fi
    else
        log "$svc: $reason — recreating"
        if ! podman_compose -f "$COMPOSE" up -d "$svc" >>"$LOG_FILE" 2>&1; then
            log "$svc: RECREATE FAILED — manual 'hermes.sh restart' needed"
            return 1
        fi
        # `up -d` exiting 0 is not proof: it can be a no-op. With no old
        # record/id to compare, a running container that passes ownership
        # verification is the proof.
        new_name="$(compose_container_for "$svc")"
        if [[ -z "$new_name" ]] || [[ "$(inspect_field "$new_name" '{{.State.Running}}')" != "true" ]]; then
            log "$svc: RECREATE FAILED — no running verified container after up -d — manual 'hermes.sh restart' needed"
            return 1
        fi
        log "$svc: recreated"
    fi
}

# peer_live <service> — the record exists, claims running, and is not in a
# pausing one service for inspection is an operator hold on that service,
# not a stack shutdown — the other service must keep healing beside it.
# Transitional states (restarting/created/removing) still do not count:
# those are compose mid-operation.
peer_live() {
    local svc="$1" name running status
    name="$(compose_container_for "$svc")"
    [[ -n "$name" ]] || return 1
    running="$(inspect_field "$name" '{{.State.Running}}')"
    [[ "$running" == "true" ]] || return 1
    status="$(inspect_field "$name" '{{.State.Status}}')"
    case "$status" in
        restarting|created|removing) return 1 ;;
    esac
    return 0
}

# sibling_live <service> — another long-running service is live enough that
# the stack counts as up: a fully paused stack reads as intentionally held,
# but one paused service next to a dead one is an anomaly to heal, not a
# reason to stand down the survivor.
sibling_live() {
    local svc="$1" other
    for other in $SERVICES; do
        [[ "$other" == "$svc" ]] && continue
        if peer_live "$other"; then
            return 0
        fi
    done
    return 1
}

# any_live — at least one long-running service is live (a paused one
# counts: the stack is up, even if held). Drives the state file below.
any_live() {
    local svc
    for svc in $SERVICES; do
        if peer_live "$svc"; then
            return 0
        fi
    done
    return 1
}

# verified_live <service> — a running, verified container whose process
# actually answers an exec probe. any_live/peer_live read the record only,
# and a #644 zombie also reads "running"; anything that decides the stack
# is genuinely back (or that a heal marker may be cleared) must use this.
verified_live() {
    local svc="$1" name
    name="$(compose_container_for "$svc")"
    [[ -n "$name" ]] || return 1
    [[ "$(inspect_field "$name" '{{.State.Running}}')" == "true" ]] || return 1
    podman_or_sudo exec "$name" true >/dev/null 2>&1
}

# all_verified_live — every long-running service is verified live: the
# proof a whole-project `up -d` actually restored the stack.
all_verified_live() {
    local svc
    for svc in $SERVICES; do
        verified_live "$svc" || return 1
    done
    return 0
}

# any_verified_live — at least one long-running service is verified live.
any_verified_live() {
    local svc
    for svc in $SERVICES; do
        verified_live "$svc" && return 0
    done
    return 1
}

# has_unverifiable_container <service> — a same-service container exists
# that ownership verification rejects: another checkout's record, or an
# unrecognizable one. Only consulted when compose_container_for found
# nothing verifiable; recreating then could rm -f a foreign container or
# up -d into a taken name, so the caller stands down with a log line
# instead. Service labels are deliberately NOT project-scoped here: a
# foreign checkout shares the default project name, which is exactly the
# record this guards.
has_unverifiable_container() {
    local svc="$1" project candidate
    project="$(basename "$(dirname "${COMPOSE:-$REPO/docker/docker-compose.yml}")")"
    while IFS= read -r candidate; do
        [[ -z "$candidate" ]] && continue
        if ! container_is_ours "$candidate"; then
            return 0
        fi
    done < <({
        podman_or_sudo ps -a --filter "label=io.podman.compose.service=${svc}" --format '{{.Names}}' 2>/dev/null || true
        podman_or_sudo ps -a --filter "label=com.docker.compose.service=${svc}" --format '{{.Names}}' 2>/dev/null || true
        podman_or_sudo ps -a --format '{{.Names}}' 2>/dev/null | grep -E "^${project}[_-]${svc}[_-]1$" || true
    })
    return 1
}

# check_service <service> — inspect one service, recreating when stale.
# Prints nothing when healthy (cron captures stdout to the log; silence is
# the healthy signal, matching sysmon.sh record).
check_service() {
    local svc="$1" name status running health streak
    name="$(compose_container_for "$svc")"
    if [[ -z "$name" ]]; then
        # No verified record: a live sibling means the stack is up and this
        # service is unexpectedly gone — unless a same-named record exists
        # that is not verifiably ours (another checkout, or unrecognizable),
        # in which case recreating could fight it (rm a foreign container,
        # or up -d into a taken name).
        if sibling_live "$svc"; then
            if has_unverifiable_container "$svc"; then
                log "$svc: same-named record is not verifiably ours — leaving alone"
                return 0
            fi
            recreate "$svc" "" "no container while a sibling is still running"
            return $?
        fi
        return 0
    fi

    status="$(inspect_field "$name" '{{.State.Status}}')"
    case "$status" in
        # The orchestrator's own transitional states (restart/recreate/down
        # in flight) and an operator hold: recreating here would fight
        # compose/hermes mid-operation instead of healing anything.
        restarting|paused|created|removing) return 0 ;;
    esac

    running="$(inspect_field "$name" '{{.State.Running}}')"
    if [[ "$running" != "true" ]]; then
        # Exited/crashed records with a live sibling: the restart policy
        # should have handled these, so a lingering one is itself the
        # anomaly. No live siblings means the whole stack is down on
        # purpose — hands off as well.
        if sibling_live "$svc"; then
            # Evidence (exit code, log tail) is preserved inside recreate(),
            # which runs for every path with a record to lose.
            recreate "$svc" "$name" "not running (status $status)"
            return $?
        fi
        return 0
    fi

    read -r health streak < <(health_of "$name"; echo)
    health="${health:-none}"
    streak="${streak:-0}"
    if [[ "$health" == "starting" ]]; then
        # Boot in progress: refused execs and failing checks are the process
        # still coming up, not staleness. Note this is the *health* state,
        # not .State.Status (which reads "running" throughout): it resolves
        # to healthy/unhealthy on its own past the start period, and
        # unhealthy is handled below.
        return 0
    fi

    # Running per the record: prove the process is really there. A refused
    # exec on a "running" container is the #644 signature — conmon died with
    # the process and podman never noticed — but one refusal can be a
    # transient socket hiccup, and recreating on it churns a healthy
    # container to heal nothing. Probe twice a few seconds apart
    # (EXEC_RETRY_DELAY, default 5): the signature fails both instantly,
    # while one success means alive.
    if ! podman_or_sudo exec "$name" true >/dev/null 2>&1; then
        sleep "${EXEC_RETRY_DELAY:-5}"
        if ! podman_or_sudo exec "$name" true >/dev/null 2>&1; then
            recreate "$svc" "$name" "record says running but exec fails twice (process gone)"
            return $?
        fi
    fi

    read -r health streak < <(health_of "$name"; echo)
    health="${health:-none}"
    streak="${streak:-0}"
    # UNHEALTHY_STREAK is a backstop for non-healthy states outside the
    # normal boot path (boots are covered by the "starting" skip above):
    # "unhealthy" already implies retries exhausted. A running container
    # with no health data at all ("none") is hands-off here too — there is
    # no failing signal to act on, and the exec probe above remains its
    # only liveness check.
    if [[ "$health" != "healthy" && "$health" != "none" ]] && (( streak >= UNHEALTHY_STREAK )); then
        recreate "$svc" "$name" "health $health (failing streak $streak)"
        return $?
    fi
    return 0
}

# State file recording the last observed stack state ("up" or "down"):
# transitions log one line, steady states stay silent, so a dual crash
# (or a deliberate full stop) leaves exactly one line — diagnosable
# instead of silent — and recovery logs one more.
STATE_FILE="$RUN_DIR/container-watchdog.state"

check() {
    command -v podman >/dev/null 2>&1 || { warn "podman not found — skipping container check."; return 1; }
    mkdir -p "$RUN_DIR"
    {
        # One check at a time: a stale run sleeps (EXEC_RETRY_DELAY) and
        # recreates (rm + up can exceed the minute), so without this the
        # next cron overlaps it against the same service. Skip-if-running,
        # mirroring sysmon.sh record.
        flock -n 9 || { log "previous check still running — skipping."; return 0; }
        # One store decision for the whole run: probe for the store holding
        # our containers first, then fall back to the socket. Resolved here
        # in the main flow rather than inside $(), where assignments would
        # die with the subshell and the store could flip mid-run.
        # shellcheck disable=SC2086
        _podman_probe_store $SERVICES || true
        _podman_pick_store
        local svc rc=0 prev cur
        for svc in $SERVICES; do
            check_service "$svc" || rc=1
        done
        # A heal that removed the pod and then failed to bring it back: no
        # sibling is live, so the per-service pass above stood down. Retry the
        # whole project here until it succeeds (or the operator stops the
        # stack, which clears the marker).
        if [[ -f "$HEAL_FILE" ]]; then
            # The marker's second line records the store that held the pod
            # the heal removed. Pin the whole marker block (discovery,
            # verification and the retry's `up -d`) to it: after the failed
            # heal the stack is empty, so the probe above found nothing and
            # the socket fallback would decide instead — for a non-root
            # caller with a working rootless socket that is the caller's
            # store, which would recreate a root-store stack there, or move
            # a pre-migration rootless stack into root's store just because
            # the unit file exists. A legacy one-line marker records no
            # store and keeps the probe/socket decision.
            local heal_store=""
            heal_store="$(sed -n '2p' "$HEAL_FILE" 2>/dev/null || true)"
            if [[ "$heal_store" == "user" || "$heal_store" == "sudo" ]]; then
                _PODMAN_STORE="$heal_store"
            fi
            if any_verified_live; then
                # The stack is genuinely back (e.g. an operator started it):
                # the marker's intent is satisfied. A record-only "running"
                # zombie does NOT count — the per-service pass above retries
                # that, and the marker must stay for the whole-project retry.
                rm -f "$HEAL_FILE"
            elif ! any_live; then
                # The pod is gone (the heal removed it) and nothing is up:
                # retry the whole project, and require proof — `up -d`
                # exiting 0 is not proof (a no-op on a stale record is the
                # incident's false success). The store pinned from the
                # marker above is the one the healed pod lived in, so the
                # retry recreates the stack there rather than in whatever
                # the socket fallback happened to pick.
                if podman_compose -f "$COMPOSE" up -d >>"$LOG_FILE" 2>&1 && all_verified_live; then
                    rm -f "$HEAL_FILE"
                    rc=0
                    log "pending heal: project up -d restored the stack (all services verified live)"
                else
                    rc=1
                    log "pending heal: project up -d did not restore the stack — will retry next minute"
                fi
            fi
        fi
        prev="$(cat "$STATE_FILE" 2>/dev/null || true)"
        if any_live; then
            cur=up
        else
            cur=down
        fi
        # Down transitions log once (steady states stay quiet) so a dual
        # crash is diagnosable instead of silent; a first run that finds
        # the stack down also logs, rather than establishing a silent
        # baseline for an outage. A down transition while podman itself is
        # unreachable says so explicitly — a sudo failure reads the same
        # as down to discovery, but the operator needs to tell a stopped
        # stack from a broken one.
        if [[ "$prev" != "$cur" && (-n "$prev" || "$cur" == "down") ]]; then
            if [[ "$cur" == "up" ]]; then
                log "stack live again — resuming checks"
            elif [[ -f "$HEAL_FILE" ]]; then
                log "no live services yet — pending heal keeps retrying the whole project"
            elif _podman_store_alive; then
                log "no live services — leaving the stack alone until one returns"
            else
                log "podman unreachable (dead socket? sudo without NOPASSWD?) — cannot check; will retry"
            fi
        fi
        printf '%s\n' "$cur" >"$STATE_FILE"
        return "$rc"
    } 9>"$RUN_DIR/container-watchdog.lock"
}

# ── Cron management (mirrors sysmon.sh) ───────────────────
cron_line() {
    echo "* * * * * bash $REPO/scripts/container-watchdog.sh check >> $RUN_DIR/container-watchdog.log 2>&1"
}

install_cron() {
    command -v crontab >/dev/null 2>&1 || { warn "crontab not found"; return 1; }
    mkdir -p "$RUN_DIR"
    {
        flock -n 9 || { warn "cron update already in progress — skipping."; return 0; }
        if crontab -l 2>/dev/null | grep -qF "container-watchdog.sh check"; then
            info "container-watchdog cron already installed."
            return 0
        fi
        ( crontab -l 2>/dev/null | grep -vF "container-watchdog.sh" || true; cron_line ) | crontab -
        info "container-watchdog cron installed: check every minute."
    } 9>"$RUN_DIR/cron.lock"
}

remove_cron() {
    if command -v crontab >/dev/null 2>&1; then
        mkdir -p "$RUN_DIR"
        {
            flock -n 9 || { warn "cron update already in progress — skipping."; return 0; }
            ( crontab -l 2>/dev/null | grep -vF "container-watchdog.sh" || true ) | crontab - || true
            info "container-watchdog cron removed."
        } 9>"$RUN_DIR/cron.lock"
    fi
}

# ── Entry ────────────────────────────────────────────────
cmd="${1:-check}"
case "$cmd" in
    check) check ;;
    install) install_cron ;;
    remove) remove_cron ;;
    *) warn "usage: $0 {check|install|remove}"; exit 1 ;;
esac
