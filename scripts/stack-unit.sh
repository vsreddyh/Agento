#!/usr/bin/env bash
set -euo pipefail

# ExecStart/ExecStop of podman-compose@.service (see
# scripts/podman-compose@.service): runs the compose stack inside the unit's
# persistent cgroup, so conmon does not die with the shell that invoked
# hermes.sh. systemd runs this as root from WorkingDirectory=<repo root>.
#
# `up` mirrors what `hermes.sh start` used to do directly -- build changed
# layers and force-recreate (see the long note in hermes.sh cmd_start for why
# --force-recreate is not optional) -- unless NO_BUILD=1 comes from the unit's
# EnvironmentFile (run/stack-env) or the environment. `down` mirrors
# `hermes.sh stop`.

REPO="$(cd "$(dirname "$0")/.." && pwd)"
COMPOSE="$REPO/docker/docker-compose.yml"

# shellcheck source=scripts/lib/common.sh
. "$REPO/scripts/lib/common.sh"
load_root_env

case "${1:-}" in
    up)
        if [[ "${NO_BUILD:-${PI_NO_BUILD:-${HERMES_NO_BUILD:-0}}}" == "1" ]]; then
            podman_compose -f "$COMPOSE" up -d
        else
            podman_compose -f "$COMPOSE" up -d --build --force-recreate
        fi
        ;;
    down)
        podman_compose -f "$COMPOSE" down
        ;;
    *)
        echo "usage: $0 {up|down}" >&2
        exit 1
        ;;
esac
