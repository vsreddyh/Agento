---
name: podman-management
description: "The project's Podman stack: health checks, compose commands, and the rules for touching the live VPS deployment."
---

# Podman Management

You run wherever opencode runs (dev checkout or VPS shell) — **not** inside
an agent container. There is no `pi` container anymore: the stack is
`health-api` + `proxy` + one-shot `retention`, all in
`docker/docker-compose.yml`, against MongoDB Atlas.

## What you can check read-only, any time

```bash
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8001/health
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/health
```

200 = that leg up. MCP calls succeeding = that server + MongoDB
reachable. `MONGODB_URI is not set` in a service log = the container got
no database, nothing works.

## Host-side (repo root on the VPS)

Services: `health-api` (8001) · `proxy` (8080, app URL) · `retention`
(one-shot). No agent service.

```bash
scripts/hermes.sh status
podman-compose --env-file .env -f docker/docker-compose.yml logs --tail 50 health-api  # before adding sudo, check which store holds the stack: run scripts/hermes.sh status (probes both stores and prints the right ps/logs command); sudo is needed when it is in root's store
scripts/retention.sh --dry-run  # safe; real run deletes data
```

Whether to prefix `sudo` depends on which podman store actually holds this
checkout's containers, not on whether the unit file exists:

- The stack unit (`podman-compose@docker.service`, when installed) runs as
  root and owns the stack in root's podman store once a plain `start`/`restart`
  has migrated it into the unit.
- `hermes.sh init` only installs the unit file
  (`/etc/systemd/system/podman-compose@.service`) and never moves an existing
  stack: until migrated, an already-running stack stays in the store that
  started it — root's store on a host where a root/agent session started it
  (like this deployment), or the invoking user's rootless store where a
  non-root user started it.
- So do NOT infer the store from the unit file or migration state: run
  `scripts/hermes.sh status`, which probes both stores for this checkout's
  containers and prints the matching `ps`/logs command. Use
  `sudo podman-compose` when root's store holds the stack (unit-owned or an
  un-migrated root-session stack), plain `podman-compose` when the stack is in
  the invoking user's rootless store (including hosts where `init` skipped
  the unit).
- Migration: a rootless stack started by another user is not visible to the
  root unit and must be stopped first (otherwise the unit's `up` collides on
  the published ports), then a plain `start`/`restart` creates it in root's
  store inside the unit.

Retention is a no-op for health-check and cookbook (both fully permanent —
health-check has no prune tool and no TTL; cookbook the same). Miser-money
soft-deletes instead: flagged rows vanish from reads at once and TTL away
10 days after flagging, unflagged rows are permanent.
<!-- #584 TEMP-REMOVE (∃-Mail): reports retention disabled, data left as-is.
`reports` (∃-Mail): read+unstarred pruned after 7d; unread/starred never touched.
-->

## Rules

- Inspection safe, mutation not: `start|stop|restart|init|clean`, recreating
  containers, editing live `.env` — ask first, every time, and never do
  them unannounced: this checkout may BE the live stack.
- After compose changes, `up -d` alone does not recreate. With the stack unit
  installed and owning the stack (root's podman store, per `hermes.sh status`),
  use `./scripts/hermes.sh restart` (force-recreate through the unit) instead
  of manual `rm` + `up -d`. On a rootless/direct stack: `ps`, `podman rm -f
  <container-name>`, `up -d <service>` in the store `hermes.sh status` reports
  (prefix `sudo` for root's store). Keep the explicit
  `podman-compose --env-file .env -f docker/docker-compose.yml` spelling —
  bare `-f` without `--env-file` runs every `${VAR}` empty.
- `podman-compose` cannot parse `condition:` in `depends_on` — short list form only.
- Never `cat`/`echo` `PASSWORD` or `OPENCODE_API_KEY`, never commit them.
  All env lives in the single git-ignored root `.env`.
