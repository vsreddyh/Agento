#!/usr/bin/env bash
set -euo pipefail

# Fully-containerized live stack orchestrator (Podman).
#
# The stack is health-api, proxy, wol-relay and the one-shot retention job, all as compose
# services in docker/docker-compose.yml, against MongoDB Atlas. The agent no
# longer runs here: T3/opencode runs on the host (#494) and is started outside
# this script. init self-installs the host tools it needs (curl, podman +
# podman-compose, python3, cron), builds the images, seeds the single root .env
# and installs the retention cron. Only git + sudo must pre-exist. All env lives
# in the root .env. init also installs the external Google Workspace MCP server
# (`scripts/build-workspace-mcp.sh`, repo-local venv); the Go MCP binaries are
# `scripts/build-mcps.sh`, run separately.
# NOTE: container harness only — this script never installs the opencode CLI.
#
# The name is left over from when the agent host was the Hermes gateway.
# Renaming is a separate mechanical change — README.md, documentation.md,
# AGENTS.md, vps.md and the cron/sysmon helpers all reference it — and a
# half-renamed script is worse than an honestly-documented old name.

REPO="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPTS_DIR="$(cd "$(dirname "$0")" && pwd)"
RUN_DIR="$REPO/run"
COMPOSE="$REPO/docker/docker-compose.yml"
# The systemd unit that owns the stack (scripts/podman-compose@.service,
# installed by init): its persistent cgroup keeps conmon alive independently
# of whatever shell started the stack. The instance name is the compose
# project, which defaults to the compose dir basename (`docker`).
STACK_UNIT_NAME="podman-compose@docker.service"
STACK_UNIT_PATH="/etc/systemd/system/podman-compose@.service"

# shellcheck source=scripts/lib/common.sh
. "$REPO/scripts/lib/common.sh"

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; NC='\033[0m'
info()    { echo -e "${GREEN}[INFO]${NC}  $*"; }
warn()    { echo -e "${YELLOW}[WARN]${NC}  $*"; }
error()   { echo -e "${RED}[ERROR]${NC} $*"; }
active()  { echo -e "  ${GREEN}●${NC} $1"; }
inactive(){ echo -e "  ${RED}○${NC} $1"; }

usage() {
    cat <<EOF
Usage: $(basename "$0") <command>

Commands:
  init       Build images, seed the root .env, set up host tools (curl, podman, python, cron), install the Gmail MCP server, retention cron, sysmon sampler, container watchdog and the stack systemd unit
  start      Start the whole container stack (health-api, proxy, wol-relay, retention) through the systemd unit (a full down+up when the unit is active; NO_BUILD=1 skips the build)
  stop       Stop the container stack (through the systemd unit when active, plus a direct down on the caller's store; direct podman-compose down otherwise)
  restart    Rebuild and restart the stack (through the systemd unit: down then up --build --force-recreate, new container IPs; up --build --force-recreate when not installed)
  status     Show all service states
  clean      Wipe run state, containers, cron and the stack unit. Destructive.
EOF
}

# ────────────────────────────────────────────────────────────
# RETENTION CRON
# ────────────────────────────────────────────────────────────
retention_cron_line() {
    echo "0 3 * * * bash $SCRIPTS_DIR/retention.sh run >> $RUN_DIR/retention.log 2>&1"
}

install_retention_cron() {
    local line cmd
    line="$(retention_cron_line)"
    cmd="$(command -v crontab || true)"
    if [[ -z "$cmd" ]]; then
        warn "crontab not found — install cron or run scripts/retention.sh manually."
        return 0
    fi
    mkdir -p "$RUN_DIR"
    {
        flock -n 9 || { warn "cron update already in progress — skipping install."; return 0; }
        if crontab -l 2>/dev/null | grep -qF "retention.sh run"; then
            info "Retention cron already installed."
        else
            ( crontab -l 2>/dev/null | grep -vF "retention.sh run" || true; echo "$line" ) | crontab -
            info "Retention cron installed (daily 03:00): $line"
        fi
    } 9>"$RUN_DIR/cron.lock"
}

remove_retention_cron() {
    if command -v crontab &>/dev/null; then
        mkdir -p "$RUN_DIR"
        {
            flock -n 9 || { warn "cron update already in progress — skipping removal."; return 0; }
            ( crontab -l 2>/dev/null | grep -vF "retention.sh run" || true ) | crontab - || true
            info "Retention cron removed."
        } 9>"$RUN_DIR/cron.lock"
    fi
}

# ────────────────────────────────────────────────────────────
# HOST TOOLS (podman, curl, python, cron)
# ────────────────────────────────────────────────────────────
# apt-install <pkgs...> — runs apt-get install, prints output indented, and
# returns apt's real exit code (the pipe to sed must not mask failures).
apt_install() {
    local out rc
    set +e
    sudo apt-get update -qq 2>/dev/null
    out="$(sudo apt-get install -y "$@" 2>&1)"
    rc=$?
    set -e
    printf '%s\n' "$out" | sed 's/^/  /'
    return "$rc"
}

# Generic installer that dispatches to the host's package manager.
# Debian/Ubuntu → apt, Arch → pacman, Fedora → dnf. Maps common package names.
pkg_install() {
    if command -v apt-get &>/dev/null; then
        apt_install "$@"
        return $?
    elif command -v pacman &>/dev/null; then
        local mapped=()
        local p
        for p in "$@"; do
            case "$p" in
                cron) p="cronie" ;;
                python3-venv) p="python-virtualenv" ;;
                python3-pip) p="python-pip" ;;
            esac
            mapped+=("$p")
        done
        local out rc
        set +e
        out="$(sudo pacman -Sy --noconfirm "${mapped[@]}" 2>&1)"
        rc=$?
        set -e
        printf '%s\n' "$out" | sed 's/^/  /'
        return "$rc"
    elif command -v dnf &>/dev/null; then
        local out rc
        set +e
        out="$(sudo dnf install -y "$@" 2>&1)"
        rc=$?
        set -e
        printf '%s\n' "$out" | sed 's/^/  /'
        return "$rc"
    else
        warn "No supported package manager (apt-get/pacman/dnf) — install manually: $*"
        return 1
    fi
}

ensure_curl() {
    command -v curl &>/dev/null && return 0
    info "curl not found — installing (needed for healthchecks and image builds)."
    pkg_install curl || { warn "curl install failed — install curl manually."; return 1; }
    info "curl installed."
}

ensure_podman() {
    if command -v podman &>/dev/null; then
        info "podman available ($(podman --version 2>&1))."
    else
        info "podman not found — installing podman..."
        pkg_install podman || {
            warn "podman install failed — install manually: https://podman.io/docs/installation"
            return 1
        }
    fi
    if command -v podman-compose &>/dev/null; then
        info "podman-compose available."
    elif pkg_install podman-compose 2>/dev/null; then
        info "podman-compose installed."
    else
        info "podman-compose not in system repos — trying pip..."
        # ensure_podman runs before ensure_python in init, so guarantee pip
        # exists first. PIPESTATUS (like apt_install) — `| sed` would mask
        # pip's exit code and the failure branch below would never fire.
        ensure_python || true
        set +e
        { pip install podman-compose 2>&1 \
            || python3 -m pip install --break-system-packages podman-compose 2>&1; } | sed 's/^/  /'
        rc=${PIPESTATUS[0]}
        set -e
        if [[ "$rc" != "0" ]]; then
            warn "podman-compose install failed — install manually (apt: podman-compose, or pip: pip install podman-compose)."
            return 1
        fi
        info "podman-compose installed via pip."
    fi
    # Rootless podman needs lingering so user containers survive logout
    # (the retention cron runs outside any login session). enable-linger
    # takes a username, so this works both rootless and under sudo.
    sudo loginctl enable-linger "${SUDO_USER:-$USER}" 2>&1 | sed 's/^/  /' || true
}

ensure_python() {
    # 3.10 is the floor because the Google Workspace MCP server
    # (scripts/build-workspace-mcp.sh) needs it; nothing else here does.
    if command -v python3 &>/dev/null &&
        python3 -c 'import sys; raise SystemExit(0 if sys.version_info >= (3, 10) else 1)' 2>/dev/null; then
        # `-m venv` needs the distro's venv module (python3-venv on Debian/
        # Ubuntu), which is a separate package from the interpreter.
        if python3 -m venv --help &>/dev/null; then
            info "python3 $(python3 --version 2>&1 | sed 's/Python //') available."
            return 0
        fi
        warn "python3 has no venv module — installing python3-venv (workspace-mcp needs it)."
        pkg_install python3-venv || warn "python3-venv install failed — the Gmail MCP server stays unavailable."
        return 0
    fi
    warn "python3 >= 3.10 not found — installing python3 + pip (host tooling)."
    pkg_install python3 python3-pip python3-venv \
        || { warn "python install failed — install python3 manually."; return 1; }
    info "python3 installed: $(python3 --version 2>&1)."
}

ensure_cron() {
    command -v crontab &>/dev/null && return 0
    info "cron not found — installing."
    if ! pkg_install cron; then
        warn "cron install failed — retention won't schedule. On Arch: sudo pacman -S cronie && sudo systemctl enable --now cronie"
        return 1
    fi
    sudo systemctl enable --now cron 2>&1 | sed 's/^/  /' || sudo systemctl enable --now cronie 2>&1 | sed 's/^/  /' || true
    info "cron installed."
}

# ────────────────────────────────────────────────────────────
# SYSTEMD STACK UNIT
# ────────────────────────────────────────────────────────────
# Podman is daemonless: conmon, which enforces restart policies, is a child
# of the shell that launched compose and inherits its cgroup. A stack started
# from an agent/T3 session lived in that session's scope, and session
# teardown SIGKILLed conmon with it (stale `Up` record, 502 for hours).
# Running the stack from a real systemd unit keeps it in a persistent
# /system.slice cgroup instead; start/stop/restart route through it when it is
# installed and fall back to direct podman-compose otherwise.
systemd_available() {
    command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]]
}

stack_unit_installed() {
    [[ -f "$STACK_UNIT_PATH" ]]
}

# install_stack_unit — render scripts/podman-compose@.service with this
# checkout's path and install it. Best-effort: init still succeeds when the
# host has no systemd or the caller cannot write /etc/systemd/system. The
# direct podman-compose path keeps working in that case, it just does not fix
# the cgroup inheritance.
install_stack_unit() {
    if ! systemd_available; then
        warn "systemd not running here — skipping the stack unit (podman-compose runs directly)."
        return 0
    fi
    local rendered
    if [[ ! -f "$SCRIPTS_DIR/podman-compose@.service" ]]; then
        warn "scripts/podman-compose@.service is missing — skipping the stack unit."
        return 0
    fi
    rendered="$(<"$SCRIPTS_DIR/podman-compose@.service")"
    rendered="${rendered//__REPO__/$REPO}"
    # Plain sudo, not _sudo: on the right side of a pipe stdin is the pipe,
    # never a tty, so _sudo would always pick `sudo -n` and silently skip the
    # install on a password-sudo host even with an operator present. sudo
    # reads its password from the controlling tty, not from the data pipe.
    if printf '%s\n' "$rendered" | sudo tee "$STACK_UNIT_PATH" >/dev/null \
        && _sudo chmod 0644 "$STACK_UNIT_PATH"; then
        _sudo systemctl daemon-reload 2>&1 | sed 's/^/  /' || warn "systemctl daemon-reload failed."
        info "Installed $STACK_UNIT_NAME ($STACK_UNIT_PATH)."
    else
        warn "Could not install $STACK_UNIT_PATH (need root) — stack commands stay direct podman-compose."
    fi
}

# ────────────────────────────────────────────────────────────
# INIT
# ────────────────────────────────────────────────────────────
cmd_init() {
    if [[ ! -f "$REPO/.env" ]]; then
        if [[ -f "$REPO/.env.example" ]]; then
            cp "$REPO/.env.example" "$REPO/.env"
            warn "root .env created from .env.example — EDIT IT (all tokens, API keys, Mongo URI)."
        else
            warn "root .env missing and no .env.example exists — create it (the whole stack needs it)."
        fi
    fi
    load_root_env
    mkdir -p "$RUN_DIR"

    ensure_curl || true
    ensure_podman || true
    ensure_python || true
    ensure_cron || true

    # The one external MCP server — Google Workspace (Gmail), #515 — installs
    # into a git-ignored repo-local venv instead of `bin/`. It is not needed by
    # the container stack, so a failed pip install (offline host, no
    # python3-venv) warns here and leaves init green; scripts/workspace-mcp.sh
    # then refuses to start with the same instruction.
    info "Installing the Google Workspace (Gmail) MCP server..."
    bash "$SCRIPTS_DIR/build-workspace-mcp.sh" 2>&1 | sed 's/^/  /' \
        || warn "workspace-mcp install failed — re-run ./scripts/build-workspace-mcp.sh (agent Gmail stays unavailable until then)."

    info "Building container images (health-api, retention, wol-relay)..."
    podman_compose -f "$COMPOSE" build 2>&1 || { error "podman-compose build failed."; exit 1; }
    info "Pruning unused images (prevents GBs of bloat)..."
    podman image prune -f 2>&1 | sed 's/^/  /' || true

    # The retired side-profile checkouts (workspace/portals,
    # workspace/portfolio-resume) stay on disk, orphaned and unmanaged:
    # init neither clones nor deletes them (#289), and nothing mounts them
    # any more. An empty orphan dir would later read as deliberate, so
    # nothing is created here either.

    install_retention_cron
    bash "$SCRIPTS_DIR/sysmon.sh" install || true
    bash "$SCRIPTS_DIR/container-watchdog.sh" install || true
    install_stack_unit

    echo
    info "Initialization complete."
    echo "  Next: edit .env with real keys (PASSWORD, Mongo URI), then ./scripts/hermes.sh start"
    echo "  Access: Agento app (sync) at http://<host>:${APP_PORT:-8080}  (APP_PORT in .env)"
    echo "  Access: health-api at http://<host>:${HEALTH_HOST_PORT:-8001}  (HEALTH_HOST_PORT in .env)"
}

# ────────────────────────────────────────────────────────────
# START / STOP / RESTART
# ────────────────────────────────────────────────────────────
cmd_start() {
    load_root_env
    mkdir -p "$RUN_DIR"

    info "Starting container stack (health-api, proxy, wol-relay, retention)..."
    # Restarts reuse layers; only `init` prunes. `up --build` rebuilds layers
    # whose COPY/requirements changed.
    # NO_BUILD, with PI_NO_BUILD / HERMES_NO_BUILD still honoured: the old names are
    # what any existing muscle memory, runbook or .env uses, and silently ignoring
    # them would turn "skip the rebuild" into a full rebuild — the expensive direction.
    # --force-recreate whenever we build, because `up --build` on its own does NOT
    # recreate a container whose compose config is unchanged — and rebuilding the image does
    # not change that config. Without this flag a restart silently keeps the OLD container:
    # the build succeeds and the deploy is a no-op that reports success. That is not
    # hypothetical; it is how a live fix sat in an image while the running server 404'd,
    # through two restarts.
    #
    # Skipped when NO_BUILD=1, where nothing was built and there is nothing to roll.
    local no_build
    no_build="${NO_BUILD:-${PI_NO_BUILD:-${HERMES_NO_BUILD:-0}}}"
    if systemd_available && stack_unit_installed; then
        # The unit runs the same `up` (scripts/stack-unit.sh) from its own
        # persistent cgroup. restart, not start: an active unit would make
        # start a no-op and skip the build/force-recreate; on an inactive unit
        # restart simply starts it. NO_BUILD reaches the unit through
        # run/stack-env (its EnvironmentFile), not this shell's environment.
        if [[ "$no_build" == "1" ]]; then
            printf 'NO_BUILD=1\n' >"$RUN_DIR/stack-env"
        else
            rm -f "$RUN_DIR/stack-env"
        fi
        _sudo systemctl restart "$STACK_UNIT_NAME" 2>&1 | sed 's/^/  /' \
            || { error "systemctl restart $STACK_UNIT_NAME failed."; exit 1; }
        if [[ "$no_build" != "1" ]]; then
            # The unit runs as root, so the images it builds live in root's
            # store; prune that store, not the caller's.
            _sudo podman image prune -f 2>&1 | sed 's/^/  /' || true
        fi
    elif [[ "$no_build" == "1" ]]; then
        podman_compose -f "$COMPOSE" up -d 2>&1 || { error "podman-compose up failed."; exit 1; }
    else
        podman_compose -f "$COMPOSE" up -d --build --force-recreate 2>&1 || { error "podman-compose up failed."; exit 1; }
        podman image prune -f 2>&1 | sed 's/^/  /' || true
    fi

    info "Running data retention ..."
    bash "$SCRIPTS_DIR/retention.sh" run 2>&1 | sed 's/^/  /' || true

    echo ""
    cmd_status
}

cmd_stop() {
    local stop_ok=1
    if systemd_available && stack_unit_installed && systemctl is-active --quiet "$STACK_UNIT_NAME"; then
        # ExecStop runs `podman-compose down` in root's store; the unit's
        # KillMode then takes the cgroup (containers and conmon) with it.
        # Still run the direct down below (whether or not systemctl
        # succeeded): a stack outside the unit — a pre-migration rootless
        # one, or one recreated in the caller's store by an old pending-heal
        # retry — is invisible to ExecStop, and stopping only root's store
        # would leave it serving behind "All services stopped."
        if ! _sudo systemctl stop "$STACK_UNIT_NAME" 2>&1 | sed 's/^/  /'; then
            warn "systemctl stop failed."
            stop_ok=0
        fi
        podman_compose -f "$COMPOSE" down 2>&1 \
            || { warn "podman-compose down failed."; stop_ok=0; }
    else
        # An inactive unit has nothing for `systemctl stop` to run: ExecStop is
        # skipped and it exits 0, so the stack (directly started, or adopted by
        # the watchdog) would keep serving behind a claimed stop. Stop it
        # directly instead — both stores when the unit is installed, since the
        # unit owns root's store while a pre-migration stack can still be in
        # the caller's rootless store.
        if systemd_available && stack_unit_installed; then
            _sudo podman-compose --env-file "$REPO/.env" -f "$COMPOSE" down 2>&1 \
                || { warn "sudo podman-compose down failed."; stop_ok=0; }
        fi
        podman_compose -f "$COMPOSE" down 2>&1 \
            || { warn "podman-compose down failed."; stop_ok=0; }
    fi
    if [[ "$stop_ok" == "1" ]]; then
        rm -f "$RUN_DIR/container-watchdog.heal-pending"
    fi

    # Best-effort: some previous setups still have a hermes-gateway systemd unit.
    if systemctl --user is-active hermes-gateway &>/dev/null 2>&1; then
        warn "Stopping legacy hermes-gateway systemd unit."
        systemctl --user stop hermes-gateway 2>&1 || true
    fi

    echo ""
    if [[ "$stop_ok" == "1" ]]; then
        info "All services stopped."
    else
        error "Some stops failed — the stack may still be running."
        exit 1
    fi
}

cmd_restart() {
    # A stale NO_BUILD from an earlier start must not skip this rebuild.
    rm -f "$RUN_DIR/stack-env"
    echo "=== Restarting (rebuild with cache) ==="
    info "Rebuilding changed layers..."
    if systemd_available && stack_unit_installed; then
        # restart runs the unit's ExecStop (down) then ExecStart
        # (up --build --force-recreate), all inside its persistent cgroup.
        _sudo systemctl restart "$STACK_UNIT_NAME" 2>&1 | sed 's/^/  /' \
            || { error "systemctl restart $STACK_UNIT_NAME failed."; exit 1; }
    else
        # Rebuild for changed files (`--build` only rebuilds layers whose COPY/requirements
        # changed), and recreate unconditionally: see the --force-recreate note in cmd_start.
        # A rebuild that leaves the old container running is not a restart.
        podman_compose -f "$COMPOSE" up -d --build --force-recreate 2>&1 || { error "podman-compose up failed."; exit 1; }
    fi
    # `start` prunes dangling images, `restart` does not
    info "Running data retention ..."
    bash "$SCRIPTS_DIR/retention.sh" run 2>&1 | sed 's/^/  /' || true
    echo ""
    cmd_status
}

# ────────────────────────────────────────────────────────────
# STATUS
# ────────────────────────────────────────────────────────────
cmd_status() {
    local logs_cmd="podman-compose"
    echo "Stack Status (podman stack)" && echo ""
    # Probe which store holds this checkout's containers: the unit owns root's
    # store once adopted, but a pre-migration stack can still be in the
    # caller's rootless store, and hosts without the unit are rootless always.
    # Fall back to the socket store when the stack is down.
    _podman_probe_store health-api proxy wol-relay retention || true
    _podman_pick_store
    if [[ "$_PODMAN_STORE" == "sudo" ]]; then
        _sudo podman-compose --env-file "$REPO/.env" -f "$COMPOSE" ps
        logs_cmd="sudo podman-compose"
    else
        podman_compose -f "$COMPOSE" ps
    fi
    echo ""
    echo "Logs (from repo root): $logs_cmd --env-file .env -f docker/docker-compose.yml logs -f <service>"
}

# ────────────────────────────────────────────────────────────
# CLEAN (destructive)
# ────────────────────────────────────────────────────────────
cmd_clean() {
    echo -e "${RED}This wipes:${NC}"
    echo "  - the retention cron entry, the every-minute sysmon sampler and the container watchdog"
    echo "  - the stack systemd unit (podman-compose@docker.service)"
    echo "  - container volumes and containers"
    echo "  - run/ (logs and sampled metrics)"
    echo -e "${RED}Remote MongoDB is NOT touched, and no tracked file is deleted.${NC}"
    read -r -p "Type 'yes' to wipe everything: " answer
    if [[ "$answer" != "yes" ]]; then
        warn "Clean aborted."
        exit 0
    fi

    if systemd_available && stack_unit_installed; then
        _sudo systemctl stop "$STACK_UNIT_NAME" 2>/dev/null || true
        _sudo systemctl disable "$STACK_UNIT_NAME" 2>/dev/null || true
        # The unit runs as root and owns the stack in root's store. Wipe that
        # store before the unit file is removed, while the check still holds;
        # the direct `down -v` below covers a pre-migration rootless stack.
        _sudo podman-compose --env-file "$REPO/.env" -f "$COMPOSE" down -v 2>&1 || true
        if _sudo rm -f "$STACK_UNIT_PATH"; then
            info "Stack unit removed."
        else
            warn "Could not remove $STACK_UNIT_PATH — remove it by hand."
        fi
        _sudo systemctl daemon-reload 2>/dev/null || true
    fi

    podman_compose -f "$COMPOSE" down -v 2>&1 || true
    rm -f "$RUN_DIR/container-watchdog.heal-pending"
    info "Containers and volumes removed."

    remove_retention_cron
    bash "$SCRIPTS_DIR/sysmon.sh" remove || true
    bash "$SCRIPTS_DIR/container-watchdog.sh" remove || true
    rm -rf "$RUN_DIR"
    info "run/ removed."

    echo ""
    info "Clean complete. Re-run ./scripts/hermes.sh init to start over."
}

# ────────────────────────────────────────────────────────────
# MAIN
# ────────────────────────────────────────────────────────────
case "${1:-help}" in
    init)    cmd_init ;;
    start)   cmd_start ;;
    stop)    cmd_stop ;;
    restart) cmd_restart ;;
    status)  cmd_status ;;
    clean)   cmd_clean ;;
    help|--help|-h) usage ;;
    *)       error "Unknown command: $1" && usage && exit 1 ;;
esac
