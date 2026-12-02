#!/usr/bin/env bash
# Shared helpers for the orchestrator scripts (hermes.sh, retention.sh) and
# the MCP launchers (mcp-run.sh, workspace-mcp.sh), which read the root .env
# through the same parser instead of relying on an inherited environment.
# Sourced, never executed; REPO defaults to the checkout this file lives in.

# Resolve the repo root from the directory of whatever script sources us.
REPO="${REPO:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}"

# Apply the single root .env to the shell environment (no per-profile .env).
# NOTE: parsed, never sourced — sourcing would execute $(...)/backticks in
# values as shell code. `KEY=value`, `KEY = value` and a leading `export` are
# all accepted; a quoted value is taken verbatim and an unquoted one is
# trimmed, and a quoted value keeps its interior verbatim (`KEY="  a  "`).
# Whole-line comments and blank lines are skipped, and so is an inline comment:
# in an unquoted value whitespace followed by `#` starts it (`FOO=bar # baz` →
# `bar`), while a quoted value runs to its closing quote and the rest of the
# line is dropped (`FOO="a # b" # note` → `a # b`). A `#` with no whitespace
# before it stays part of the value, so a URL fragment (`.../db#frag`)
# survives.
#
#   _env_file_apply overwrite [KEY...]  every key (or only KEY...) wins
#   _env_file_apply fill      [KEY...]  only keys that are unset or empty
#
# `fill` exists for the MCP launch path (scripts/mcp-run.sh,
# scripts/workspace-mcp.sh): the servers are started by T3/opencode, whose
# environment is empty on this host, so `.env` supplies whatever the
# environment does not — a real variable in it (a throwaway MONGODB_URI for
# dev isolation, say) still wins, because `fill` treats empty as unset and
# leaves a non-empty value alone.
_env_file_apply() {
    local mode="${1:-overwrite}"
    shift || true
    local -a only=("$@")
    [[ -f "$REPO/.env" ]] || return 0
    local line key val k wanted q rest
    while IFS= read -r line || [[ -n "$line" ]]; do
        # trim leading/trailing whitespace
        line="${line#"${line%%[![:space:]]*}"}"
        line="${line%"${line##*[![:space:]]}"}"
        [[ -z "$line" || "${line:0:1}" == "#" ]] && continue
        line="${line#export }"
        line="${line#"${line%%[![:space:]]*}"}"
        [[ "$line" =~ ^([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*=(.*)$ ]] || continue
        key="${BASH_REMATCH[1]}"
        val="${BASH_REMATCH[2]}"
        if [[ ${#only[@]} -gt 0 ]]; then
            wanted=1
            for k in "${only[@]}"; do
                [[ "$k" == "$key" ]] && { wanted=0; break; }
            done
            [[ "$wanted" == 0 ]] || continue
        fi
        [[ "$mode" == "fill" && -n "${!key:-}" ]] && continue
        # trim first, so `KEY=  value` and `KEY = "value"` both work
        val="${val#"${val%%[![:space:]]*}"}"
        val="${val%"${val##*[![:space:]]}"}"
        if [[ "${val:0:1}" == '"' || "${val:0:1}" == "'" ]]; then
            # Quoted: take the quoted run verbatim and drop whatever follows the
            # closing quote, which is how `KEY="a # b" # note` keeps `a # b`
            # (a comment inside the quotes belongs to the value). A quote that
            # never closes is used as-is, with a warning — it would otherwise be
            # loaded with the quote in it and fail every downstream check.
            q="${val:0:1}"
            rest="${val:1}"
            if [[ "$rest" == *"$q"* ]]; then
                val="${rest%%"$q"*}"
            else
                echo "common.sh: $REPO/.env: KEY=${key} opens a quote it never closes — the value is used verbatim and will fail downstream" >&2
            fi
        elif [[ "$val" == *[[:space:]]"#"* ]]; then
            # Unquoted: whitespace followed by `#` starts a comment. A `#` with
            # no whitespace before it stays (a URL fragment is part of the
            # value), so this cannot silently eat a URI's `#fragment`.
            val="${val%%[[:space:]]#*}"
            val="${val%"${val##*[![:space:]]}"}"
        fi
        printf -v "$key" '%s' "$val"
        export "${key?}"
    done < "$REPO/.env"
    # All data consumers use MONGODB_URI as-is (remote Atlas) — there is no
    # local MongoDB service anymore.
}

# Load every key from the root .env, overriding the environment.
load_root_env() {
    _env_file_apply overwrite
}

# Trim the surrounding whitespace of the named variables. The parser trims
# values it reads, but an already-exported one arrives verbatim, so a padded
# export would defeat a launcher's `-z`/placeholder checks; launchers call this
# after filling.
trim_env_keys() {
    local k v
    for k in "$@"; do
        v="${!k:-}"
        v="${v#"${v%%[![:space:]]*}"}"
        v="${v%"${v##*[![:space:]]}"}"
        printf -v "$k" '%s' "$v"
        export "${k?}"
    done
}

# Load only the named keys, and only where the environment has no value yet.
# `load_root_env_fill` rather than `load_root_env` is what the MCP launchers
# call, so a server has a value for the keys it names. It only fills — it
# never unsets anything, so whatever the parent process already exported
# (PASSWORD, the provider key, ...) still reaches the server through `exec`;
# starting T3 from a clean shell is what keeps that out.
load_root_env_fill() {
    [[ $# -gt 0 ]] || return 0
    _env_file_apply fill "$@"
}

# _sudo — sudo that never blocks waiting for a password: prompts when a
# human is present (tty on stdin), fails fast otherwise (cron has no one
# to ask — a bare sudo would hang on the prompt while holding locks).
_sudo() {
    if [[ -t 0 ]]; then
        sudo "$@"
    else
        sudo -n "$@"
    fi
}

# _PODMAN_STORE — which podman store this process uses ("user" or "sudo").
# Resolved once per process in the main flow (check(), sample()): every
# podman call here runs inside $() (command substitution), and assignments
# made in a subshell die with it — so a lazy memoize inside podman_or_sudo
# would silently re-evaluate on every call and the store could flip
# mid-run.
_PODMAN_STORE=""
# _podman_probe_store <svc>... — probe for the store holding this
# checkout's containers (see container_is_ours): a working-but-empty user
# socket must not shadow a root-owned stack, or vice versa. Sets
# _PODMAN_STORE on the first hit and returns 0; returns 1 (leaving the
# variable alone) when neither store has any, so the socket fallback in
# _podman_pick_store decides. Each probe call is forced to one store with
# a VAR=value prefix (dynamic scope: visible to every callee), since
# assignments made inside $() would die with the subshell it runs in —
# without the prefix the probe could not steer discovery at all.
_podman_probe_store() {
    local svc name store
    for store in user sudo; do
        for svc in "$@"; do
            name="$(_PODMAN_STORE="$store" compose_container_for "$svc" 2>/dev/null)" || true
            if [[ -n "$name" ]]; then
                _PODMAN_STORE="$store"
                return 0
            fi
        done
    done
    return 1
}
# _podman_pick_store — socket fallback for when probing found nothing (or
# was skipped): user socket if it answers, else sudo. Takes no services of
# its own; the probing above does the container matching. Idempotent:
# re-entry after a decision is a no-op, which is what keeps discovery and
# mutation on one store for the whole run.
_podman_pick_store() {
    if [[ -n "$_PODMAN_STORE" ]]; then
        return 0
    fi
    if podman info &>/dev/null 2>&1; then
        _PODMAN_STORE=user
    else
        _PODMAN_STORE=sudo
    fi
}

# _podman_store_alive — does the resolved store actually answer right
# now? Used to tell "stack down" apart from "cannot see anything" in the
# down-transition log: a sudo failure reads the same as down to
# discovery, but the operator needs to tell a stopped stack from a broken
# one. Mirrors podman_or_sudo's transport exactly (including the tty
# rule), so it can never disagree with what discovery just did.
_podman_store_alive() {
    _podman_pick_store
    if [[ "$_PODMAN_STORE" == sudo ]]; then
        _sudo podman info &>/dev/null
    else
        podman info &>/dev/null
    fi
}

# podman_or_sudo — podman against the single store this checkout's stack
# lives in. Which store is decided once per run by _podman_pick_store
# (above): containers first, socket liveness only as a fallback — so a
# working-but-empty user socket never blinds a root-owned stack.
# Discovery (ps/inspect/exec) and mutation (rm/up) must agree on the
# store: a bare `podman` discovery that sees nothing while a sudo `up -d`
# could have healed is a silent blind spot, and vice versa.
podman_or_sudo() {
    _podman_pick_store
    if [[ "$_PODMAN_STORE" == sudo ]]; then
        _sudo podman "$@"
    else
        podman "$@"
    fi
}

# compose_container_for <service> — the container name for a compose
# service, scoped to this checkout (#644). Label filters first (both the
# podman- and docker-compose spellings); the project-prefixed
# `<project>_<service>_1` / `<project>-<service>-1` name as a last resort.
# Candidates are verified against this checkout (see container_is_ours):
# the compose project name defaults to the compose dir basename, so every
# checkout on a host shares it — labels and names alone cannot tell two
# checkouts apart. Empty when no such container exists. Every podman call
# carries `|| true`, so a dead socket degrades to "missing" instead of
# aborting the caller under `set -e` (and `pipefail` where set).
compose_container_for() {
    local svc="$1" project candidate domain
    project="$(basename "$(dirname "${COMPOSE:-$REPO/docker/docker-compose.yml}")")"
    for domain in io.podman.compose com.docker.compose; do
        while IFS= read -r candidate; do
            [[ -z "$candidate" ]] && continue
            if container_is_ours "$candidate"; then
                printf '%s' "$candidate"
                return 0
            fi
        done < <(podman_or_sudo ps -a --filter "label=${domain}.service=${svc}" --filter "label=${domain}.project=${project}" --format '{{.Names}}' 2>/dev/null || true)
    done
    while IFS= read -r candidate; do
        [[ -z "$candidate" ]] && continue
        if container_is_ours "$candidate"; then
            printf '%s' "$candidate"
            return 0
        fi
    done < <(podman_or_sudo ps -a --format '{{.Names}}' 2>/dev/null | grep -E "^${project}[_-]${svc}[_-]1$" || true)
    return 0
}

# inspect_field <container> <go-template> — podman inspect, blank on failure
# (a container that vanishes mid-check reads as empty, never fatal).
inspect_field() {
    podman_or_sudo inspect --format "$2" "$1" 2>/dev/null || true
}

# health_of <container> — "<status> <streak>", trying the podman-5
# `.State.Healthcheck` spelling first, then the older `.State.Health`.
# An empty status (exited containers keep a blank health block) is no
# status at all — it falls through to "none" instead of parsing as a
# garbage one-word row.
health_of() {
    local name="$1" h
    h="$(inspect_field "$name" '{{with .State.Healthcheck}}{{.Status}} {{.FailingStreak}}{{end}}')"
    if [[ -z "${h%% *}" ]]; then
        h="$(inspect_field "$name" '{{with .State.Health}}{{.Status}} {{.FailingStreak}}{{end}}')"
    fi
    if [[ -z "${h%% *}" ]]; then
        printf 'none 0\n'
    else
        printf '%s\n' "$h"
    fi
}

# container_is_ours <name> — the record belongs to THIS checkout (#644).
# Two independent signals, either of which suffices:
# - the compose working-dir label matches this checkout's docker dir, or
# - (no working-dir label) a bind mount sourced under this checkout, which
#   this repo's compose file always sets for both watched services.
# Anything else (a positive mismatch, or neither signal) is refused: acting
# on an unverifiable record could rm -f another checkout's container, while
# skipping only delays a heal the next minute retries. Failing inspect
# (container vanishing mid-check) reads as empty and is likewise refused;
# the subsequent inspects fail closed the same way. Discovery and mutation
# agree on the store because every podman invocation goes through
# podman_or_sudo() above — a bare-`podman` discovery that sees nothing while
# a sudo `up -d` could have healed would be a silent blind spot, and vice
# versa.
container_is_ours() {
    local dir src
    dir="$(podman_or_sudo inspect --format '{{with index .Config.Labels "com.docker.compose.project.working_dir"}}{{.}}{{end}}' "$1" 2>/dev/null || true)"
    if [[ -n "$dir" ]]; then
        if [[ "$dir" == "$REPO/docker" ]]; then
            return 0
        fi
        return 1
    fi
    while IFS= read -r src; do
        [[ "$src" == "$REPO" || "$src" == "$REPO/"* ]] && return 0
    done < <(podman_or_sudo inspect --format '{{range .Mounts}}{{.Source}}{{"\n"}}{{end}}' "$1" 2>/dev/null || true)
    return 1
}

# Run podman-compose, transparently falling back to sudo when the current
# session has no user podman socket (fresh install / first run). Shares the
# memoized store decision with podman_or_sudo above, so a compose `up -d`
# always acts on the store discovery just read — never a mix.
#
# --env-file: interpolation reads the single root .env. Without it, compose
# looks for .env in the compose file's dir (docker/ or test/) and every
# ${VAR} (tokens, MONGODB_URI, ...) silently falls back to empty/default.
podman_compose() {
    _podman_pick_store
    if [[ "$_PODMAN_STORE" == sudo ]]; then
        _sudo podman-compose --env-file "$REPO/.env" "$@"
    else
        podman-compose --env-file "$REPO/.env" "$@"
    fi
}
