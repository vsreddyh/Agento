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
podman-compose --env-file .env -f docker/docker-compose.yml logs --tail 50 health-api  # sudo only for a unit-owned stack (migrated into the unit); un-migrated/rootless uses plain podman-compose (see below)
scripts/retention.sh --dry-run  # safe; real run deletes data
```

Whether to prefix `sudo` depends on which podman store actually holds the
stack, not on whether the unit file exists:

- `hermes.sh init` only installs the unit file
  (`/etc/systemd/system/podman-compose@.service`). On an existing host the
  stack can stay in the invoking user's rootless store until it is migrated:
  stop it first, then a plain `start`/`restart` creates it in root's store
  inside the unit (a plain `start`/`restart` over an un-migrated rootless
  stack collides on the published ports).
- Unit-owned stack (unit installed and migrated via plain `start`/`restart`):
  the unit runs as root and owns the stack in root's podman store, so logs
  and raw `ps`/`podman-compose` reads need `sudo` (a plain `podman-compose`
  reads the caller's empty rootless store).
- Un-migrated stack (unit file installed but not migrated yet) and fallback
  hosts where `init` skipped the unit (no systemd / no root): the stack is in
  the caller's rootless store, so plain `podman-compose` works, no `sudo`.
- `scripts/hermes.sh status` probes both stores and prints the right
  `ps`/logs command for whichever holds the stack, so when in doubt follow
  its hint.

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
- After compose changes, `up -d` alone does not recreate: `ps`, `podman rm -f
  <container-name>`, `up -d <service>`. Keep the explicit
  `podman-compose --env-file .env -f docker/docker-compose.yml` spelling —
  bare `-f` without `--env-file` runs every `${VAR}` empty.
- `podman-compose` cannot parse `condition:` in `depends_on` — short list form only.
- Never `cat`/`echo` `PASSWORD` or `OPENCODE_API_KEY`, never commit them.
  All env lives in the single git-ignored root `.env`.
