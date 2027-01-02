# Documentation

Deep dive into every component of the Agento stack. For a fast start, refer to [README.md](README.md).

## Table of Contents

1. [System Architecture](#system-architecture)
2. [Agent Surface (T3/opencode)](#agent-surface-t3opencode)
3. [Stack Lifecycle (Podman)](#stack-lifecycle-podman)
4. [Remote MongoDB & Storage Model](#remote-mongodb--storage-model)
5. [Data Retention & Lifecycle](#data-retention--lifecycle)
6. [Health Connect Pipeline](#health-connect-pipeline)
7. [Android App API](#android-app-api)
8. [Development Mode Isolation](#development-mode-isolation)
9. [Configuration & Environment Reference](#configuration--environment-reference)
10. [Security & Isolation](#security--isolation)
11. [Extending the Stack](#extending-the-stack)

---

## System Architecture

The stack runs a health/domain API, an nginx proxy, a scheduled retention job and a Wake-on-LAN relay — **fully in containers**. Everything is defined in a single Compose file ([`docker/docker-compose.yml`](docker/docker-compose.yml)). The agent no longer runs in this stack: T3/opencode runs on the host (#494).

<!-- #584 TEMP-REMOVE (∃-Mail): architecture diagram below omits the reports MCP; restore `,reports`. -->
```
                                        Remote MongoDB Atlas
                                                  ▲
                                                  │
  Agento (Android) ──► proxy (:8080 compose default) ──► /api/* ──► health-api ──┘
                                                          /health ──┘
  T3/opencode (host) ──► scripts/mcp-run.sh <server> ──► bin/{task-manager,
                              project-manager,miser-money,cookbook,
                              health-check} ──► MongoDB Atlas
                       └─► scripts/workspace-mcp.sh (venv, Gmail: read + labels)

  Both launchers read the root .env themselves (T3 supplies no configuration
  of its own, though an inherited shell variable still passes through).

  Retention ─────────────► one-shot container (cron 03:00 / on start)

  Phone app ───► proxy ─► /api/device/* ─► health-api ─► wol-relay
  (app password)             (WOL_TOKEN)
  ESP32 (home LAN) ─► proxy ─► /wol/poll ─────────────────► wol-relay
  Laptop agent (sleep) ─► proxy ─► /wol/agent/poll ───────► wol-relay
  Laptop agent (active) ► proxy ─► /wol/heartbeat ────────► wol-relay
```

Every public arrow goes through the proxy (`:8080`, `APP_PORT`); the published `8090` serves the same routes bare (`/poll`, `/agent/poll`, …) and is LAN/manual only.

- **health-api**: Go service (`cmd/health-api/main.go`, net/http) on container port `:8000` (compose default host publish `:8001`, `HEALTH_HOST_PORT` remaps the host side). Serves sync, tasks, projects, files and the health profile<!-- #584 TEMP-REMOVE (∃-Mail): , and ∃-Mail reports -->, and writes them to MongoDB.
- **proxy**: nginx single entrypoint (`:8080` compose default, `APP_PORT` remaps; `docker/proxy/nginx.conf`) — routes `/api/*`, `/health` → health-api and `/wol/*` → wol-relay. The app's one Server URL points here.
- **retention**: one-shot retention job executing the `retention` Go binary (`cmd/retention/main.go`) via cron or on stack start.
- **wol-relay**: token-authenticated Wake-on-LAN queue (`cmd/wol-relay/main.go`, stdlib only) on container port `:8000` (compose default host publish `:8090`, `WOL_HOST_PORT` remaps). The internet path is the proxy, not that port: `location /wol/` in `docker/proxy/nginx.conf` strips the prefix and forwards to `wol-relay:8000`, so the public routes are `GET /wol/poll` (the ESP32 long-polls), `POST /wol/wake` (a direct trigger), the laptop agent's `POST /wol/heartbeat` + `GET /wol/agent/poll`, and the one-button page at `/wol/`. Against the published port the same routes are **bare** (`GET /poll`, `POST /wake`, …): the `/wol/` prefix exists only on the proxy, so a client pointed at `APP_PORT` must include it. The host publish on `:8090` stays for LAN/manual use only; on a host behind provider NAT it is not reachable from outside and does not need to be. One pending flag per queue, 90s TTL, at most one accepted command per 2s per queue, `?wait=SECONDS` long-poll up to 25s, no storage and no database — a restart costs one lost command. `WOL_TOKEN` is the only credential; an empty one makes the binary `log.Fatal` at boot, so the container restart-loops (`Exited (1)`) instead of serving an unauthenticated relay. Clients send it as `X-Wol-Token`; `?token=` still works for a manual curl but lands in the proxy/nginx access log, so prefer the header (the page uses the URL fragment + localStorage for the same reason). The container always listens on `:8000` — compose does not pass `WOL_LISTEN` and both healthchecks hardcode `localhost:8000`, so that variable only matters when running the binary directly. On a fresh checkout with the default empty `WOL_TOKEN` the relay restart-loops and the watchdog keeps recreating it while a sibling service is up: set the token (or `hermes.sh stop`) — it never blocks the sync stack.
- **Device control (app)**: `cmd/health-api/device.go` exposes `GET /api/device` (`{"active":bool,"lastSeen":"…","reason":"…"}` — `reason` optional, set when the agent refuses a sleep), `POST /api/device/wake` and `POST /api/device/sleep`, authed by the normal app password. health-api forwards them to the relay with `WOL_TOKEN` (compose passes `${WOL_TOKEN}` and defaults `WOL_RELAY_URL` to `http://wol-relay:8000`, overridable from `.env`), so the app never holds the relay token. The app's Settings → **Wake up device** section reads `/api/device` and shows **Wake up** when inactive or **Sleep** when active, surfacing `reason` instead of claiming the laptop is asleep when a sleep is refused (#711). `active` flips to `false` 3s after `/wol/agent/poll` delivers `sleep` (a brief grace for the agent to report a preflight refusal instead); the 60s heartbeat window stays only as the fallback for an agent that disappears without a sleep command, and any heartbeat clears the asleep marker (so a refused suspend self-heals).

### Laptop agent (wake target)

The wake target runs [`scripts/wol-agent.sh`](scripts/wol-agent.sh): it heartbeats every poll cycle and long-polls `/wol/agent/poll`, running `systemctl suspend` when a sleep is queued. Before suspending it preflights a wired NIC armed for Wake-on-LAN (`ethtool` `Wake-on: g` or an enabled USB device/interface `power/wakeup`); without one it does **not** suspend and reports `no wired adapter attached (Wake-on-LAN not armed)` as a `reason` form field on `POST /heartbeat`, which `/status` and the app show instead of "asleep" (the relay also accepts `?reason=` for a manual probe). A failed suspend likewise reports its reason and clears it after one idle poll cycle (default 20s), restoring `active=true`. Install it on the laptop:

```bash
sudo install -m 0755 scripts/wol-agent.sh /usr/local/bin/wol-agent.sh
sudo install -m 0644 scripts/wol-agent.service /etc/systemd/system/wol-agent.service
sudo install -d -m 0755 /etc/agento
sudo sh -c 'printf "WOL_RELAY_URL=%s\nWOL_TOKEN=%s\n" \
  "http://<host>:<APP_PORT>/wol" "<WOL_TOKEN>" > /etc/agento/wol-agent.env'
sudo chmod 0600 /etc/agento/wol-agent.env
sudo systemctl daemon-reload && sudo systemctl enable --now wol-agent.service
```

The action is **suspend, not power-off**, on purpose: this laptop's Ethernet is a USB adapter, and a full shutdown cuts its power, so nothing can receive the magic packet. Suspend keeps the NIC armed (see `wol-ethernet-only` rules on the target).
- **Development Isolation**: all database operations go to the Atlas `MONGODB_URI` — point dev checkouts at a separate database to keep prod data untouched (see [Development Mode Isolation](#development-mode-isolation) for which of an exported variable or `.env` wins, per entry point).

---

## Agent Surface (T3/opencode)

The agent runs on the host, not in a container. T3 discovers `opencode.json` by walking up from its working directory, and the relative `./scripts/...` commands in `mcp.servers` resolve against that same directory, so **the repo root must be the cwd** — start T3 anywhere else and no server starts. Once a launcher is running, its own `.env`/`bin/` lookup no longer depends on the cwd: each one resolves the checkout from its own path.

- Build the servers with `./scripts/build-mcps.sh` (static `CGO_ENABLED=0` binaries into git-ignored `bin/`). Kept servers: `task-manager`, `project-manager`, `miser-money`, `cookbook`, `health-check`<!-- #584 TEMP-REMOVE (∃-Mail): , `reports` -->. A launcher refuses to exec a stale `bin/<server>` — one older than the non-test files under `cmd/<server>`, its own `internal/<store>` package, or the shared `internal/*` libs that server imports (exact per-server mapping in `scripts/mcp-run.sh`, pinned by `TestMCPWatchSetsMatchGoDeps`), or `go.mod`/`go.sum` (git HEAD backs the mtime check with the same test exclusion, so deletions trip it but test-only commits don't — merge-brought deletions included via `-m --full-history`) — naming the newer file and the rebuild command: pulling and restarting T3 does **not** rebuild `bin/`, so a stale server keeps serving its old tool list (#557). Rebuild after every merge touching those paths, then restart T3.
- One server is not built from this repo: `workspace-mcp` (Google Workspace/Gmail: read + label changes) runs from a git-ignored Python venv via [`scripts/workspace-mcp.sh`](scripts/workspace-mcp.sh). Install it with `./scripts/build-workspace-mcp.sh` — or `./scripts/hermes.sh init`, which does it too. See [Google Workspace (Gmail)](#google-workspace-gmail) below.
- **Each server loads its own environment from the root `.env`** — T3 passes no configuration of its own (it runs from an empty systemd unit; anything it inherited still passes through the launchers, which is why a `.env` value only fills a gap). Every `mcp.servers` entry runs a launcher ([`scripts/mcp-run.sh <server>`](scripts/mcp-run.sh) for the five Go servers, `scripts/workspace-mcp.sh` for Gmail), and the launcher fills only the keys its server needs (`MONGODB_URI`, `MONGODB_DB`; the three Google credentials plus `WORKSPACE_MCP_PORT` and `WORKSPACE_MCP_CREDENTIALS_DIR` for Gmail) through the shared loader in `scripts/lib/common.sh`: parsed, never `source .env` (a pasted Atlas URI carries `&` query params and a secret may hold `$`/backticks, which bare sourcing mangles or executes). In the launchers a variable already exported in the environment wins, so pointing a session at a throwaway Atlas database works — note that `./scripts/hermes.sh`, `./scripts/retention.sh` and `./scripts/sysmon.sh` are the other way round (they load with `load_root_env`, where the file wins), so exporting a throwaway `MONGODB_URI` does not redirect compose, a retention run or sysmon. `.env` holds more than the servers need — `PASSWORD`, the provider key and the compose ports stay there too; the launchers simply do not read them, so a server only sees such a value if it was inherited from whatever started T3 (start T3 from a clean shell if that matters). Do **not** reintroduce `{env:VAR}` in `opencode.json`: under T3's empty systemd environment it expands to `""`, which a launcher then treats as unset and fills anyway, so it buys nothing for the keys a launcher covers — and for a key no launcher covers the empty value is indistinguishable from unset: a required key fails loudly, an optional one silently takes its default (`MONGODB_DB`→`hermes` in the Go servers, the callback port→`8000` in the launcher), which is the quiet failure to watch for. `TestMCPServersLoadTheirOwnEnv` pins this.

- No secret is written into git; `.env` stays git-ignored.
- The persona and shared skills live in `.opencode/chat.md` and `.opencode/skills/`; `opencode.json`'s `instructions` entry loads the former.

### Google Workspace (Gmail)

The one non-Go MCP server (#515): [taylorwilsdon/google_workspace_mcp](https://github.com/taylorwilsdon/google_workspace_mcp) (MIT), pinned in `scripts/build-workspace-mcp.sh` and installed into the git-ignored `.workspace-mcp/venv`. `scripts/workspace-mcp.sh` launches it over stdio with a deliberately fixed, narrow surface:

```
--single-user --permissions gmail:organize --tool-tier complete
--disabled-tools send_gmail_message draft_gmail_message manage_gmail_label manage_gmail_filter
```

`--permissions gmail:organize` adds exactly three Gmail scopes — `gmail.readonly`, `gmail.labels` and `gmail.modify` — on top of the base `openid`/`email`/`profile` ones, which is the least that can mark a message read (`gmail.readonly` cannot). The verified tool list is eight read/utility tools (`search_gmail_messages`, `get_gmail_message_content`, `get_gmail_messages_content_batch`, `get_gmail_thread_content`, `get_gmail_threads_content_batch`, `get_gmail_attachment_content`, `list_gmail_labels`, `start_google_auth`) plus **exactly two write tools**, both label modifications:

- `modify_gmail_message_labels` — add/remove labels on one message
- `batch_modify_gmail_message_labels` — the same for up to 1000 message ids per call, or per conversation via `thread_ids`, with a read-back that reports what actually changed

What that means in practice: **mark read/unread** (`remove_label_ids: ["UNREAD"]`), **archive** (`remove INBOX`), **move to trash** (`add TRASH`), apply or clear custom labels. What does not exist here: send, draft, filter management, label management and permanent delete. Be precise about **why** each is absent, because the scopes are not the barrier for most of them:

| Tool | Held back by |
| --- | --- |
| `send_gmail_message`, `draft_gmail_message` | `--disabled-tools` — Google accepts `gmail.modify` for `users.messages.send` and `users.drafts.create`, so the scope *does* permit them |
| `manage_gmail_label` | `--disabled-tools` — `gmail.labels` comes with `organize` |
| `manage_gmail_filter` | `--disabled-tools` plus the un-requested settings scope |
| `list_gmail_filters` | not in the block list — it is held back by the un-requested settings scope, which is why it never registers at this permission level |
| permanent delete | the missing full-mail scope (`mail.google.com`) — no tool requests it |

So the disabled list is load-bearing, not belt-and-braces: `TestWorkspaceMCPWriteSurfaceStaysNarrow` pins it for exactly that reason.

Both write tools are `ask`-gated in `opencode.json` (`*modify_gmail_message_labels*`, `*batch_modify_gmail_message_labels*`), so every mail mutation prompts with its scope before it runs. `TestWorkspaceMCPWriteSurfaceStaysNarrow` (`opencode_perm_test.go`) pins the flags, the disabled list and the two gated tools; widening the surface means editing the launcher, the `ask` rules and that test in the same change. This is a real mailbox surface.

**Where the credentials live**

| What | Where |
| --- | --- |
| OAuth client id + secret | root `.env` (`GOOGLE_OAUTH_CLIENT_ID`, `GOOGLE_OAUTH_CLIENT_SECRET`) — git-ignored |
| Account the agent reads | root `.env` (`USER_GOOGLE_EMAIL`), also sent as the consent `login_hint` |
| Refresh-token cache | `.workspace-mcp/credentials/` (mode 0700, git-ignored) |
| Venv | `.workspace-mcp/venv/` (git-ignored) |

Nothing in that table is committed: `clean` never touches `.workspace-mcp/`, and a fresh clone does not contain it. It is runtime state, recreated by `./scripts/build-workspace-mcp.sh` plus one consent.

**One-time Google Cloud setup (human-only)**

1. Create a Google Cloud project, enable the **Gmail API** (nothing else is in scope).
2. Configure the OAuth consent screen and create an OAuth client of type **Desktop app**. A desktop client accepts any loopback redirect, so `http://localhost:<port>/oauth2callback` needs no registration (`8000` by default, or your `WORKSPACE_MCP_PORT`) — do not pick "Web application", which would require an exact URI. Leave **Use this client for an AI-powered agent** unchecked: it is a self-declaration that grants no scopes and changes no consent, and it only gates Google's *hosted* Workspace MCP endpoints — this server calls the Gmail REST API with your own client, so it is not required. Tick it on a **separate** client only if you later want Workspace-admin agent policies or plan to use Google's hosted MCP servers; the flag cannot be changed on an existing client after Nov 12, 2026.
3. Leave the publishing status on **Testing** and add the account as a test user. That avoids Google's verification/CASA assessment for the restricted Gmail scopes it asks for (`gmail.readonly` and `gmail.modify`, both restricted; `gmail.labels` is not), at the cost of a **7-day refresh-token lifetime** — expect to re-consent roughly weekly (below). Publishing the app instead means the full assessment.
4. Put the client id + secret and `USER_GOOGLE_EMAIL` into the root `.env` — or export any of the three for a one-off test, since for the launchers an exported value wins over the file — then reload the MCP servers (or restart T3/opencode): the launcher parses `.env` when it spawns, so a running server keeps the values it started with.

**Headless first-run consent**

The callback listener binds loopback on the host — `127.0.0.1:8000` by default, or `127.0.0.1:$WORKSPACE_MCP_PORT` when that is set — so a laptop browser reaches it through an SSH forward:

1. `ssh -L 8000:127.0.0.1:8000 <host>` and keep that session open — both numbers are the callback port, so substitute `$WORKSPACE_MCP_PORT` on both sides if it is set. The remote side is spelled `127.0.0.1`, not `localhost`: the listener is IPv4 loopback, and a remote `localhost` that resolves to `::1` first would forward to `[::1]:8000` and be refused.
2. Ask the agent for mail (e.g. "search my unread mail"). The tool call does not fail hard: it returns an **Authorization URL** for that account.
3. Open the URL on the laptop, sign in as `USER_GOOGLE_EMAIL`, approve. The browser is redirected to `http://localhost:<port>/oauth2callback`, the forward hands it to the host, and the page reports success.
4. Repeat the request. The token is now cached; later calls neither prompt nor print a URL.

The callback listener lives inside the spawned server process, so finish consent **while that T3 session is running** — if the process restarted in between, just make the request again for a fresh URL. `WORKSPACE_MCP_PORT` changes the port: set it in the root `.env` or export it (an exported value wins, like the credentials), then reload the MCP servers (or restart T3/opencode) — a launcher reads its inputs once, when it spawns — and forward the new port. That port is the **only** knob: the launcher assigns `GOOGLE_OAUTH_REDIRECT_URI` from it outright, so an inherited or exported redirect URI (say, one left over from a registered GCP URI) is discarded rather than honoured.

**Re-consent** — after the 7-day expiry, or to switch mailbox: delete the cache and respawn the MCP servers (reload, or restart T3/opencode), then repeat the four steps above (change `USER_GOOGLE_EMAIL` first if the account is changing). The cache is `.workspace-mcp/credentials/` unless you set `WORKSPACE_MCP_CREDENTIALS_DIR` — in `.env` (the launcher reads it, like the port) or in the environment; give a plain absolute path, since a parsed `.env` expands nothing (the launcher refuses any value containing `~` or `$`, and refuses a relative path, instead of creating a literal `~` directory or a cwd-dependent cache). Delete where you pointed it:

```bash
# from the repo root (the source path is relative); $REPO comes from the loader
source scripts/lib/common.sh
load_root_env_fill WORKSPACE_MCP_CREDENTIALS_DIR
trim_env_keys WORKSPACE_MCP_CREDENTIALS_DIR   # same normalisation as the launcher
rm -f "${WORKSPACE_MCP_CREDENTIALS_DIR:-$REPO/.workspace-mcp/credentials}/"*.json
```

(`$REPO` is the checkout root: the loader resolves it from *its own* path unless `REPO` is already exported, while the launchers always set it from theirs — so run the snippet from the repo root and do not rely on an exported `REPO`; the `source` line is relative too. `load_root_env_fill`, not `load_root_env`, so an exported override wins — but only one visible to this shell: a `fill` sees its own environment, so if the launcher gets `WORKSPACE_MCP_CREDENTIALS_DIR` from an export rather than from `.env`, export it here too or the `rm` deletes a different directory and re-consent loops.)

**Check it works**: the launcher parses the root `.env` itself, so there is no pre-load step — run it bare:

```bash
./scripts/workspace-mcp.sh
```

It refuses a malformed `WORKSPACE_MCP_PORT` first, then names whichever of the three credentials (`GOOGLE_OAUTH_CLIENT_ID`, `GOOGLE_OAUTH_CLIENT_SECRET`, `USER_GOOGLE_EMAIL`) is missing or still the `.env.example` placeholder, and finally checks the token-cache directory (absolute, with no `~`/`$`). With all of those satisfied it opens stdio and waits for a client (that is the point — there is no mail to print and no consent URL until an MCP client calls a tool), so the real proof is a read through T3: ask for mail, complete consent once, ask again. `opencode mcp list` shows the server once the MCP servers have respawned (reload, or restart T3/opencode) — an edit to `.env` needs a respawn because the launcher reads it at spawn time.

The bind is loopback because the launcher scrubs every env-only knob that could widen it — `WORKSPACE_MCP_HOST`/`WORKSPACE_MCP_BASE_URI`/`WORKSPACE_EXTERNAL_URL`, the extra unauthenticated listener `WORKSPACE_MCP_HTTP_PORT`, and the five tool-surface variables `WORKSPACE_MCP_TOOLS`/`WORKSPACE_MCP_TOOL_TIER`/`WORKSPACE_MCP_READ_ONLY`/`WORKSPACE_MCP_PERMISSIONS`/`WORKSPACE_MCP_DISABLED_TOOLS`. For `PERMISSIONS`/`TOOL_TIER`/`DISABLED_TOOLS` the flags below are what take effect and the unset keeps the two out of conflict; `TOOLS` and `READ_ONLY` are ignored by 2.4.2 while `--permissions` is present (it warns and drops them), and the unset means they are never considered at all. The host/URL knobs are the ones with no flag and no permission-mode protection, so their unset is load-bearing (the CLI flags above win where they exist, but the host/URL/HTTP-port are env-only); setting any of them outside the file has no effect. Verified against 2.4.2 at the default port with `PORT=9999` in the environment, which still yields `127.0.0.1:8000` and a redirect of `http://localhost:8000/oauth2callback` (with `WORKSPACE_MCP_PORT=9000` both become 9000 — `PORT` never wins).

### LLM connection

T3/opencode talks directly to OpenCode Go (`https://opencode.ai/zen/go/v1`) using `OPENCODE_API_KEY` from the root `.env`. The provider and model are selected in T3; no proxy and no in-repo model config remain.

---

## Stack Lifecycle (Podman)

All container management is orchestrated through [`scripts/hermes.sh`](scripts/hermes.sh), backed by [`docker/docker-compose.yml`](docker/docker-compose.yml) and (once `init` has installed it) the `podman-compose@docker.service` systemd unit below. Run the commands through the script, not the parenthesised spellings: the script's `podman_compose()` wrapper adds `--env-file .env -f docker/docker-compose.yml` from the repo root, and the bare `podman-compose` spellings below fail wherever secrets are interpolated (`up`/`build`) without those flags — read-only ones (`down`/`ps`) work as written.

### `init`
1. Verifies host dependencies (podman, compose, python3, curl, cron) and installs missing requirements.
2. Builds the `health-api`, `retention` and `wol-relay` images.
3. Initializes root `.env` from `.env.example` if not already present.
4. Installs the daily data retention cron job (runs daily at 03:00), the sysmon sampler, the container watchdog (every minute), and the stack systemd unit (below).
5. Installs the Google Workspace/Gmail MCP server into `.workspace-mcp/venv` (`./scripts/build-workspace-mcp.sh`). A failure warns instead of aborting — the container stack does not need it.

### `container-watchdog` (every minute, via cron)

Podman can report a dead container as `Up (healthy)` (#644): when the process exits and conmon dies with it, no exit file is written, `restart: unless-stopped` is never evaluated, and the health check fails forever against a container that no longer exists. [`scripts/container-watchdog.sh`](scripts/container-watchdog.sh) `check` runs every minute and force-recreates a long-running service (`health-api`, `proxy`, `wol-relay` — the one-shot `retention` job is excluded) whose record is wrong: running but `podman exec`-refused *twice* a few seconds apart (process gone — one refusal never recreates), health non-healthy past the failing-streak bar (*starting* containers are always hands-off while booting, as is a running container with no health data at all — `none`, whose only liveness check is the exec probe above), or exited/missing while a sibling service still runs (a bare `podman stop` leaves an exited record; `hermes.sh stop`/`clean` remove everything and read as intentionally down — as does a fully stopped stack where records remain but no sibling is genuinely up, e.g. stopping every long-running service for maintenance). Recreate is `podman rm -f <name>` + `podman-compose --env-file .env -f docker/docker-compose.yml up -d <service>` from the repo root (exit code, OOM flag and daemon error plus a bounded log tail are written to the log first, on every recreate path — the removal destroys all of them) (the `podman_compose()` wrapper in [`scripts/lib/common.sh`](scripts/lib/common.sh) supplies those flags — without `--env-file`, compose reads `.env` from `docker/` and every secret falls back empty): plain `up -d` keeps a stale-"running" record, so the record has to go first. `podman-compose` puts every service of a project in one pod, where a per-container `rm -f` is refused (`has dependent containers which must be removed before it`) — so when the recovered container is a pod member the watchdog removes the whole pod (`podman pod rm -f`) and brings the whole project back (`up -d` with no service argument), after verifying that every container in the pod belongs to this checkout (`container_is_ours`; a pod holding another checkout's container is left alone with a log line, and that member verification fails closed — a failed or empty pod-member listing leaves the pod alone rather than removing it), and only a container outside a pod is recreated per service. A failed removal is a failed recreate, logged as `RECREATE FAILED`, never followed by a claimed success. A failed `up -d` after the pod removal leaves the heal-pending marker (`run/container-watchdog.heal-pending`) so the watchdog retries the whole-project `up -d` every minute instead of standing down on an empty stack, and a retry only counts as recovered once every long-running service is verified live (a running container whose `podman exec` probe succeeds) — `up -d` exiting 0 is not proof; the marker is cleared on that verified liveness, never on a merely "running" record (a #644 zombie reads running but fails the probe, so it keeps the marker for the retry); `hermes.sh stop`/`clean` clear the marker (deliberate hold), and a restart that succeeds clears it too. Success itself is verified after `up -d`: on the named-container path by the container id changing; on the no-container path there is no old id to compare, so it is a running container that passes ownership verification. `up -d` exiting 0 is not proof, because it exits 0 as a no-op while the old record still exists (the incident logged `recreated` three times with the record unchanged). Findings land in `run/container-watchdog.log`; a healthy run is silent, as is a steady down state — only the transitions log (while a pod-heal retry is pending, each attempt logs its outcome), and a down transition with a heal pending says the retry continues rather than claiming the watchdog stood down. A first run that finds the stack down logs too (no silent baseline for an outage), and a down transition while podman itself is unreachable logs its own line (`podman unreachable …`) instead of the down one, so a sudo failure never masquerades as a deliberate stop. Retries continue on later runs only while a sibling service is still live or a pod-removal heal is pending; otherwise, with no live service, the watchdog stands down entirely, so a persistently failing `up -d` (bad `.env`, pull failure, full disk) needs a manual `hermes.sh restart` — nothing pages, so the `RECREATE FAILED` line in the log is the signal. The watchdog only recreates containers it can see: with podman itself down or unreachable there is nothing to act on (it never starts podman), and the down-transition line is the record. All long-running services are expected to be always up: a lone `podman stop` is recreated within a minute by design — hold one service still with `podman pause` (a *paused* service is skipped by its own check, but pausing does not survive a sibling's pod-wide heal: the pod removal takes paused siblings too and the bare `up -d` brings everything back unpaused, starting the one-shot `retention` container as well), or take the whole stack down with `hermes.sh stop` for maintenance. Discovery and mutation agree on one store per run: the picker prefers the store that actually holds this checkout's (verified) containers, so a working-but-empty user socket does not shadow a root-owned stack — only when neither store has anything does the socket decide. The heal-pending marker is part of that same decision: it records the store that held the healed pod (a second line next to the service name, written before the pod removal), and a pending-heal retry pins discovery, verification and `up -d` to that store. A root-store stack therefore retries into root's store, while a pre-migration rootless stack retries into the caller's rootless store instead of being silently relocated into root's store just because the unit file is installed (which would put conmon outside the store the stack actually lived in and let `hermes.sh stop` trust the active unit while only root's store was stopped). A legacy one-line marker records no store and falls back to the probe/socket decision as before. `sudo` runs non-interactively (`-n`), so cron never blocks on a password prompt; a root-owned stack therefore needs NOPASSWD for those commands (or a user socket that answers, since *some* socket must).

The cron installs on `hermes.sh init` (or immediately via `scripts/container-watchdog.sh install`) — `start`/`restart` never install it, so existing hosts need one of those two before the watchdog is live.

### stack supervision (`podman-compose@docker.service`)

Podman is daemonless: `conmon`, the per-container supervisor that enforces `restart: unless-stopped`, is a child of whatever shell launched compose and inherits that shell's cgroup. A stack started from an agent/T3 session therefore ran inside the session's `t3code-opencode-*.scope`, and when the session ended systemd stopped the scope and SIGKILLed conmon with it (`Killing process <pid> (conmon) with signal SIGKILL`): the container record stayed `Up (unhealthy)`, the restart policy was never evaluated (conmon was the thing evaluating it), and the app served 502 for ~13 hours.

[`scripts/podman-compose@.service`](scripts/podman-compose@.service) is a template unit, installed by `hermes.sh init` at `/etc/systemd/system/podman-compose@.service` (removed by `clean`) and instantiated as `podman-compose@docker.service` (the instance name is the compose project). Its `ExecStart`/`ExecStop` run [`scripts/stack-unit.sh`](scripts/stack-unit.sh) `up`/`down` with `Type=oneshot` + `RemainAfterExit=yes`, so the unit's cgroup persists under `/system.slice/` after `up -d` returns and the containers (and conmon) no longer depend on the shell that asked for them. `start` and `restart` route through `systemctl` on that unit, and so does `stop` while the unit is active (an installed but inactive unit has no `ExecStop` to run, so `stop` stops the stack directly instead — see [`stop`](#stop)); `NO_BUILD=1` still skips the rebuild (written to `run/stack-env`, which the unit reads as its optional `EnvironmentFile=`) but not the `down` that an active unit's restart runs first. The unit runs as root, so the stack lives in root's podman store; `status` probes both stores and reads whichever holds this checkout's containers (root's store for a stack owned by the unit or an un-migrated stack started from a root session, the calling user's rootless store otherwise), while the other commands that modify the stack's store target root's store when the unit is installed: `start`'s dangling-image prune targets root's store only, and `clean` wipes root's store `down -v` and still runs the direct `down -v` on the caller's store (the safety net for a pre-migration rootless stack). Without systemd or the installed unit, `hermes.sh` falls back to direct `podman-compose`, exactly as before.

`init` only *installs* the unit — it never moves an already-running stack into it. On an existing host whose stack already lives in root's podman store (the normal case when T3/opencode runs as root, as on this deployment), the first **plain** `start` or `restart` after `init` (no `NO_BUILD=1`) recreates the containers inside the unit's cgroup (existing hosts need one of those two, mirroring the watchdog above). A stack started by a different user into that user's rootless store is NOT visible to the root unit: a plain `start`/`restart` would create a second set in root's store whose published ports collide with the old containers, and the old conmon would keep running in its old cgroup. Migrate such a host by stopping the rootless stack first (as that user, e.g. `./scripts/hermes.sh stop` before the unit is installed, or `podman-compose -f docker/docker-compose.yml down` directly), then running a plain `start`/`restart` so the stack is created in root's store inside the unit. `NO_BUILD=1 start` runs a plain `podman-compose up -d` without `--force-recreate`, so on an **inactive** unit (e.g. the first start after `init`) with an unchanged stack that is already running in root's store it is a no-op: the unit reads `active` while the containers and conmon stay in the old cgroup; follow it with a plain `start` or `restart` to move them into the unit. On an already-**active** unit, `systemctl restart` still runs `ExecStop` (`down`) then `ExecStart` even with `NO_BUILD=1` — it skips the rebuild, not the down, so there is a brief full-stack gap and new container IPs and conmon does move into the unit's cgroup. Watchdog heals (`podman-compose up -d` run from cron) create their containers in `cron.service`'s cgroup rather than the unit's: the unit still reads `active` and the conmon stays under `/system.slice`, but only a later `hermes.sh start`/`restart` re-adopts the containers into the unit — after a heal the unit is still active, so any `start`/`restart` (even with `NO_BUILD=1`, which still runs `down` then `up`) moves them into the unit's cgroup; no full rebuild is required for that.

### `start`
1. Starts the compose stack in detached mode, rebuilding changed layers and
   recreating containers. With the unit installed this is `systemctl restart podman-compose@docker.service` (`restart`, not `start`: an active unit would make `start` a no-op and skip the rebuild); the unit itself runs `podman-compose --env-file .env -f docker/docker-compose.yml up -d --build --force-recreate`.
   (skipped build with `NO_BUILD=1` — it skips the rebuild, not the `down` of an active unit's restart; written to `run/stack-env` for the unit; `PI_NO_BUILD` / `HERMES_NO_BUILD` are honoured as legacy names). Without `--force-recreate` a rebuild silently keeps the OLD container running.
   When the unit is already active, `systemctl restart` is a full stop-then-start for the stack: `ExecStop` runs `down`, which removes the containers, the pod and its network before `ExecStart` brings them back — a brief full-stack gap and new container IPs, unlike the old in-place recreate.
2. Runs an initial retention check using [`scripts/retention.sh`](scripts/retention.sh).

### `stop`
Gracefully halts running containers: when the unit is **active**, `systemctl stop podman-compose@docker.service` (its `ExecStop` runs `podman-compose -f docker/docker-compose.yml down` in root's store) *and* a direct `podman-compose down` on the calling account's store, so an out-of-unit stack (a pre-migration rootless one, or one recreated there by an old pending-heal retry) is stopped too instead of left serving behind a successful unit stop. An installed but inactive unit (e.g. right after `init`, before the first start through the unit) has nothing for `systemctl stop` to run — it skips `ExecStop` and exits 0 as a no-op — so the stack is stopped directly instead: `sudo podman-compose ... down` on root's store (where the unit's stack lives) *and* `podman-compose down` on the calling account's store (the rootless store for a non-root caller; covers a pre-migration stack). Without the unit, only the direct `down` runs. Any failed stop is reported and exits nonzero: the watchdog's heal-pending marker is cleared and "All services stopped." printed only when every stop succeeded, otherwise it warns the stack may still be running.

### `restart`
Rebuilds changed layers and recreates the containers: `systemctl restart podman-compose@docker.service` (whose `ExecStop`/`ExecStart` run `down` then `up -d --build --force-recreate`), or the direct `podman-compose --env-file .env -f docker/docker-compose.yml up -d --build
--force-recreate` when the unit is not installed. Like `start`, the flags matter: without `--env-file`, secrets silently fall back empty.

### `status`
Displays container states and published ports via `podman-compose -f docker/docker-compose.yml ps`. It first probes both podman stores for this checkout's containers (`_podman_probe_store` in [`scripts/lib/common.sh`](scripts/lib/common.sh), the same ownership check the watchdog uses) and reads whichever holds them: root's store via `sudo podman-compose` for a unit-owned stack or an un-migrated stack started from a root session, the invoking user's rootless store for a stack in it (a non-root user's stack before migration, or hosts without the unit). When the stack is down and neither store has anything, it falls back to the store whose socket answers (`_podman_pick_store`). The logs hint it prints uses the matching spelling (`sudo podman-compose` or `podman-compose`).

### `clean` (Destructive)
Stops containers, removes the stack systemd unit, wipes volumes (`down -v`), removes `run/`, and removes the retention, sysmon and container-watchdog crontab entries. With the unit installed, `clean` wipes root's store via `sudo podman-compose ... down -v` and also runs the direct `podman-compose ... down -v` on the calling account's store, covering a pre-migration rootless stack. The unit-file removal is best-effort: if it fails, `clean` warns and continues wiping containers, volumes, crons and `run/` rather than aborting. **Never touches remote MongoDB** and never deletes a tracked file; the root `.env` is never touched either.

---

## Remote MongoDB & Storage Model

Domain data is managed in MongoDB (default database: `hermes`, configurable via `MONGODB_DB`):

| Collection | Associated server | Schema / Keys |
|---|---|---|
| `money_accounts` | Miser-money | `name` (unique), `openingBalance` (int64 paise seed, seeded at creation — read back as `balance_paise`; changeable only via `edit_account`, which moves the balance by exactly the delta with no transaction row), `archived`, `createdAt` — **permanent**. An archived name stays taken; `unarchive_account` restores it |
| `money_transactions` | Miser-money | `date` (YYYY-MM-DD, real calendar date — `2026-02-30` rejected; writes reject a changed date after today in IST (today allowed; an edit resupplying the row's stored date is no change), so already-stored future rows still read), `amount` (int64 paise, >0 — read back as `amount_paise`; the surface takes integers only, so fractional money fails schema validation), `type` (income\|expense\|transfer — fixed once logged (#679): edits echoing the stored type are a no-op, a differing type is rejected), `category` (must exist in `money_categories`; writes reject unknown names, while read filters with an unknown account/category return the empty page), `note` (required, non-blank on every write for all three types — missing or whitespace-only is rejected on log; on edit a supplied blank is rejected while `null`/absent means no change (#664); capped at 300 bytes, UTF-8-safe cut — the handler trims, unlike log which stores whitespace as-is), `source`, `accountId` (required), `sending_to` (transfers only), `idempotencyKey` (optional, UNIQUE+SPARSE, trimmed, max 200 bytes — a retried log returns the original row instead of writing a second — unless the row was soft-deleted, in which case even the same payload is rejected naming `restore_transactions` — but the same key with a different payload is always **rejected** as a mismatch first (restore cannot fix that, use a new key)), `createdAt`, `deletedAt` (soft-delete flag; excluded from every ledger read — query/match/analyses/balances/budget spend; the by-id verbs edit/restore/delete/idempotency-replay check the flag explicitly to reject or restore) — rows are **soft-deleted**: `delete_transactions` flags them (recoverable via `restore_transactions`), and the `ttl_deleted_at` index removes them 10 days after flagging |
| `money_budgets` | Miser-money | `category` (must exist in `money_categories`; writes reject unknown names and `salary` — income is not budgeted — while the `list_budgets` read filter with an unknown name or salary returns the empty list), `month` (`YYYY-MM`, effective from this month), `monthlyLimit` (int64 paise, > 0 — written as `monthly_limit_paise`, read back as `monthly_limit_paise`), `createdAt`, `updatedAt` — **permanent**. Unique on (`category`, `month`); only `delete_budget` removes a row |
| `money_categories` | Miser-money | `name` (unique, trimmed, lowercased) — **permanent**. Seeded with the ten defaults; `other` is the reserved blank fallback and cannot be renamed, renamed to, or deleted. Renames rewrite `money_transactions` and `money_budgets`; deletes are refused while rows reference the category unless `reassign_to` moves them |
| `hc_food_log` | Health-check | `datetime` (BSON Date, =now if absent), `day` (YYYY-MM-DD, IST-derived, indexed), `what` (trimmed, required) + `what_lc` (lowercased copy, exact-match filter), `qty` free-text, `kcal/protein/carbs/fat/fiber` (optional 1-decimal, >= 0 — absent means unknown; absurd values fail: kcal>100000, others>10000), `note?`, `createdAt` — one row per thing eaten, no meals/items/totals grouping, **permanent** |
| `hc_days` | Health-check / Health Sync | `date` (YYYY-MM-DD, unique), `steps` (0–1000000), `active_kcal` (0–100000), `updatedAt` (BSON Date, always) — scalars only; sleep/workouts live in their own collections — **permanent** |
| `hc_sleep` | Health-check / Health Sync | `day` (YYYY-MM-DD, indexed), `start` (BSON Date, sync sessions only), `minutes` (whole, 1–1440), `hash` (content dedup, unique), `createdAt` — **permanent** |
| `hc_workouts` | Health-check / Health Sync | `day` (YYYY-MM-DD, indexed), `type` (free text, lowercased+trimmed, empty → `other` — sync falls back to `Title` when `type` is empty, max 60 runes), `minutes` (whole 1–1440), `kcal?` (absent means unknown, never stored as 0; max 100000), `hash` (content dedup, unique), `createdAt` — **permanent** |
| `hc_weight` | Health-check | `date` (YYYY-MM-DD, unique), `kg` (float, 0 < kg <= 500), `createdAt` (set once on insert, never rewritten by re-logs) — **permanent** |
| `hc_profile` | Health-check | The health profile singleton: exactly one document `_id: "profile"` (never per-day rows) holding `weight_goal_kg` (default 65), `protein_g` `{lo,hi}` (104/143), `fat_pct_of_cal` `{lo,hi}` (25/35), `fiber_g_per_1000_kcal` (14), `carbs_pct_of_cal` `{lo,hi}` (45/65 — stored and reserved, not evaluated yet), `active_kcal_min` (300), `workout_kcal_min` (300), `steps_min` (8000), and `modes` `{weight,protein,fat,fiber,active_kcal,workout_kcal,steps}` with each value one of `manual` (default), `auto_maintain` or `auto_gains` (no plain `auto`; `carbs_pct_of_cal` has no mode; absent/legacy `modes` reads as all manual). Validation: finite numbers >= 0, `lo <= hi`, percentages 0–100, modes one of the three accepted values, plus plausibility caps (`weight_goal_kg` <= 500, `protein_g`/`fiber_g_per_1000_kcal` <= 10000, `active_kcal_min`/`workout_kcal_min` <= 100000, `steps_min` <= 1000000) — **permanent** |
| `cookbook_ingredients` | Cookbook | `name` (unique, case-sensitive, trimmed), `note` (≤2000 bytes, trimmed, UTF-8-safe cut), `createdAt`, `updatedAt` — **permanent** |
| `cookbook_recipes` | Cookbook | `name` (unique, case-sensitive, trimmed), `note` (≤2000 bytes, trimmed, UTF-8-safe cut), `tags[]` (≤20 entries, ≤40 bytes each, trimmed), `createdAt`, `updatedAt` — **permanent** |
| `cookbook_cook_log` | Cookbook (retired #600) | pre-trim rows stay in Atlas untouched; nothing reads or writes them — **permanent** |
| `tasks` | Task-manager | `idempotency_key` (client key, UNIQUE+SPARSE — makes create idempotent, #176), `source` (app vs MCP), `name`, `description`, `due_date`, `due_time`, `estimated_minutes`, `repeat_rule` (verbatim) — no status field; `completedAt` null = open, done tasks TTL 3d via `expiresAt`; `skippedAt` + derived `skipped` on occurrences skipped via the skip verb (#287) — still read as "not done" |
| `timetable_entries` | health-api (`/api/timetable`) | Editable recurring schedule (#709, PR 1): `name`, `description`, `speak_name`, `due_time`, `estimated_minutes`, `parallelable`, structured repeat (`repeat_every`/`repeat_unit` or `repeat_days`), `start_date` anchor, `createdAt`, `updatedAt` — no custom rules (not computable at midnight); CRUD only, never modified by task actions; saving an entry does not create a task |
| `timetable_materializations` | health-api | Once-only ledger keyed UNIQUE on (`timetable_entry_id`, `scheduled_for`) with the generated `task_id` (#709, PR 1). The index and `Claim` exist in this PR, but no midnight materializer calls them yet — no ledger rows or tasks are created until the cutover PR |
| `tasks_changes` | Task-manager | Single document (`_id: "revision"`) holding the collection-wide change counter every task write advances — create, update, complete (plus its rollover successor), skip, reopen, delete — from **both** writers, because the marker is bumped by the store itself (#178). Served read-only as `GET /api/tasks/changes?since=`; a collection that has never been written reports revision 0. **Permanent** |
| `task_mutations` | Task-manager | The change log (#176): one row per mutation — `op`, `task_id`, `source`, `detail`, `at` — from **both** writers. Served read-only as `GET /api/tasks/mutations?task_id=&op=&since=&limit=` and as the `task_history` MCP tool (#350). It outlives its subject on purpose (done tasks are TTL-deleted after 3 days). Pruned at 90 days. Indexed `{task_id, at}` and `{at, _id}` |
| `projects` | Project-manager | `name`, `status` (Todo\|Ongoing\|Testing\|Paused\|Done), `note`, `position` (manual board order), `snoozeAt` (RFC3339 instant, Paused only, must be strictly >60s ahead), `snoozeFiredAt` (the snooze instant the server ticker fired), `createdAt`, `updatedAt` — **permanent**, shared with the app's Projects tab. health-api wakes a due snooze to Ongoing and clears `snoozeAt` one minute early; no client schedules it |
| `counters` | Project-manager | Single doc `_id: "projects_position"` holding `seq`, the atomic source of `projects.position` (`findOneAndUpdate` `$inc`, seeded from the max in `EnsureSchema`). Inspect with `go run ./cmd/mongo get counters`; back up and restore with `projects` — a counter restored behind the max reissues an existing position |
<!-- #584 TEMP-REMOVE (∃-Mail): reports collection row.
| `reports` | Reports (∃-Mail, #365) | `title`, `body_md` (markdown with `$..$`/`$$..$$` LaTeX, compiled server-side on read), `source`, `read`, `starred`, `createdAt` — **7-day conditional retention**: pruned when `createdAt < today - 7d AND read AND NOT starred` |
-->

### Database Helper CLI
Operators use the `mongo` Go CLI (`cmd/mongo/main.go`) directly:

```bash
go run ./cmd/mongo count money_transactions '{"type":"expense"}'
go run ./cmd/mongo insert hc_weight '{"date":"2026-08-08","kg":63.2}'  # raw escape hatch: skips LogWeight validation (real date, 0<kg<=500) + upsert semantics — prefer the log_weight MCP verb
go run ./cmd/mongo get hc_days '{"date":"2026-08-08"}'  # read-only: steps/sleep/workouts write through POST /api/health/sync (validated) — never raw upserts
# update rewrites every match (UpdateMany $set — plain fields, not a full
# update doc). The project Blocked migration, then its verify:
go run ./cmd/mongo update projects '{"status":"Blocked"}' '{"status":"Paused"}'
go run ./cmd/mongo count projects '{"status":"Blocked"}' # must be {"count":0}
```

---

## Data Retention & Lifecycle

Automated data pruning is executed by the `retention` Go binary (`cmd/retention/main.go`):

| Target | Retention Window | Action |
|---|---|---|
| `money_transactions` | Flagged 10 days | **Soft delete** — `delete_transactions` flags rows with `deletedAt` (recoverable via `restore_transactions`); the `ttl_deleted_at` index removes flagged rows 10 days after flagging. Unflagged rows are permanent; the retention job itself is a no-op for money |
| `money_budgets` | Permanent | **Never expires** — rows live until `delete_budget` removes them; money retention is a no-op |
| `hc_food_log` / `hc_days` / `hc_sleep` / `hc_workouts` / `hc_weight` / `hc_profile` | Permanent | **Never pruned** — fully permanent going forward; no TTL, no prune tool. Upgrading is gated: `EnsureSchema` refuses to boot with a non-empty frozen pre-v2 `hc_meals` (back it up or wipe it); an empty one is dropped quietly |
| `cookbook_*` | Permanent | **Never pruned** |
<!-- #584 TEMP-REMOVE (∃-Mail): reports retention row.
| `reports` (#365) | > 7 days, conditional | Pruned when `createdAt < today - 7d AND read AND NOT starred` — unread/starred never pruned |
-->
| `task_mutations` | > 90 days | Pruned when `at < today - 90d` — the task audit log (#176) |
| `tasks_changes` | Permanent | **Never pruned** — one single-document counter, not a log (#178) |
| `tasks` (repeats) | n/a | **Reconciled, not pruned**: completed structured repeats with no successor are reported (#180) |

Run manual dry-runs via:
```bash
./scripts/retention.sh --dry-run
```

### Operator-set, not app settings (#355)

The retention windows above and the agent's personality and instructions
(`.opencode/chat.md`, `.opencode/skills/`) are operator-set by design: they live
in the repo / deployment, not in the app. The app's Settings → Behaviour section
owns the device-local knobs (reminder lead time, notifications) — everything
with an obvious default that the device can apply itself. Health sync cadence
lives with the Sync card in Settings → Health sync (#588).

---

## Health Connect Pipeline

```
Agento Android App ──POST /api/health/sync──► proxy (:8080 compose default) ──► health-api (:8000 container; :8001 direct-host default)
                                                        │
                                                        ▼
                     MongoDB: hc_days (scalars) + hc_sleep + hc_workouts (one row per entry)
```

1. **Agento** (`android/agento/`): Built with Jetpack Compose & Health Connect SDK 1.1.0. Backfills 30 days on initial setup, then every background sync (hourly by default, Settings → Health sync) re-reads the **newest three IST days** and posts up to one day payload per non-empty day (plus a single entries-only carrier when the window holds sessions but no scalars, and overflow carriers when sessions exceed what the day payloads hold — each carries ≤100 sleeps + ≤100 workouts) (#672) — a quiet day posts nothing, and an empty three-day window posts nothing at all ("no health data in the window"). The overlap is deliberate: the watch's phone app (MI Fitness) flushes late, and a today-only read turns a late flush into a permanently missing day even though Health Connect holds the record. Re-sending is idempotent — the server upserts the day's scalars and dedupes sleep entries by (day, start, minutes) and workouts by (day, type, minutes, kcal) — so a repeat costs nothing. Each run also records the newest step record's timestamp (probed over the last 30 days, falling back to the stored value when the probe comes back empty so long stalls keep ageing), which the Health and Settings cards show as a "Watch data" age and which raises one notification per day past 12 hours of silence — once the full grant is in place, a server is configured, the schedule is active and Health Connect answers the probe, even if the server POST failed or the network is down; a failed read, and any run aborted on a wrong password or an answerable wrong URL, stay silent instead of prescribing the wrong fix — while an unreachable host still nudges like a dead server (transport failure cannot tell a typo'd host from a down one): a stalled watch and an empty day used to look identical.
2. **`health-api` Endpoint** (compose default `:8001`, `HEALTH_HOST_PORT` remaps the host side): Authenticates requests via `Authorization: Bearer <PASSWORD>` and upserts metrics into MongoDB.

   Bucketing: sleep sessions land on the wake date, workouts on the start date, scalars on the sync date. The app reads IST calendar days and stamps each day's payload at noon IST — or `now` when the run happens before noon, so the stamp is never in the future — so the day it aggregated and the day the server stores are the same day; a UTC-day read stamped with `now` filed everything taken before 05:30 IST under the previous day. Batches are capped at 100 sleep sessions + 100 workouts — an oversized batch 422s with nothing written (over-cap counts in `sessions_over_cap`/`workouts_over_cap`, distinct from corrupt-entry `*_invalid`), so large backfills must be chunked: the app spreads sessions across its payloads in ≤100-entry chunks, with overflow riding entries-only payloads. Unparseable entries are skipped and counted (`sessions_invalid`/`workouts_invalid` in the response, on both ok and 422); a bad batch date with no scalars still writes valid entries, but bad scalars 422 that day's payload — the run skips the refused day and still lands newer ones, retrying it on subsequent runs while it remains inside the rolling window (a refused backfill day that falls outside the window is not retried). The response echoes `date` only when scalars were written — entries-only syncs omit it. Sleep hours are 2-decimal; food macros, active_kcal and workout kcal are 1-decimal; steps are ints; workout minutes are whole; weight kg is stored as-sent.

> **Upgrading from Health Gateway?** Agento ships under a new `applicationId` (`com.vishnu.agento`), so it installs **alongside** the old Health Gateway app — settings do not transfer automatically.
> 1. Install Agento → re-enter the sync server URL/password by hand.
> 2. Re-grant Health Connect permissions in Agento (grants are per-package).
> 3. Confirm hourly syncs arrive, then **uninstall Health Gateway** to stop its worker and avoid double-syncs.

### Health targets (profile)

Daily targets are server-side data, not app constants: one `hc_profile`
singleton holds the weight goal, the protein and fat bands (grams and percent
of calories respectively), the fiber rate (g per 1000 kcal), the reserved
carbs band (percent of calories, stored but not evaluated yet), the
active-kcal, workout-kcal and steps minimums, and a per-target `modes` object
(`weight`, `protein`, `fat`, `fiber`, `active_kcal`, `workout_kcal`, `steps`;
each `manual`, `auto_maintain` or `auto_gains` — plain `auto` is invalid and
carbs has no mode). Defaults, fields and validation are in the
[collection table](#remote-mongodb--storage-model). The app's Settings →
Health card edits it through `GET`/`PUT /api/health/profile` even without a
Health Connect grant, with mode selectors (Manual / Auto maintain / Auto
gains), and refetches after saving; the app no longer hardcodes `HEALTH_*`
target constants and never computes auto targets itself. The health-check
MCP's `daily_summary` evaluates the profile server-side into that day's
targets, status and display strings, so every client sees the same numbers:
missing data still reads as unknown (`null`), a day with only some macros
logged stays a partial lower bound, and each target entry carries its `mode`
alongside the resolved fields (protein/fat `lo`/`hi`, fiber `rate`, weight
`target`; activity entries `min`, `personal_record` and `target`).

`manual` keeps the configured value and its existing display exactly.
`auto_maintain` and `auto_gains` are recomputed server-side on every read
from the 30-day history window ending on the requested day, and the resolved
values are never stored back into the profile. `auto_maintain` follows recent
habits: weight and activity use the 30-day median (activity clamped to at
least the configured minimum), the protein band is centered on the 30-day
average logged protein with a ±12% width, the fat band is centered on the
average daily fat share ±3 percentage points (clamped 0–100), and the fiber
rate is re-fit from 30-day totals as grams per 1000 kcal. `auto_gains`
follows a logarithmic improvement curve: with
`progress = ln(1 + observations) / ln(31)`, a resolved value is
`base + (ceiling - base) * progress`, capped at the ceiling, so increments
diminish and 30 observations reach it. For protein, fat and fiber the center
moves from the 30-day baseline toward the 30-day high before the existing
band widths apply; weight moves from the median toward the 30-day high;
activity moves from `max(min, median)` toward the all-time personal record
only when the record is above that base, and the curve never pushes past it;
the record is the best observed day, not a ceiling on the floor, so a
configured minimum (or 30-day median) above it wins and the target can exceed
it. With no history both auto modes fall back to the stored manual values
(activity to its minimum).

Activity targets therefore expose the configured minimum as an unconditional
floor and the all-time personal record as the best observed day; the gains
curve moves from `max(min, median)` toward the record only when the record is
above that base and never pushes past it, while a floor (or median) above the
record wins, so `target` can exceed `personal_record`. In manual mode the
resolved `target` equals `min`.

---

## Android App API

The custom Android app (`android/agento/`) uses ONE Server URL + Password — the proxy (`:8080` compose default, `APP_PORT` remaps) — which routes `/api/*` and `/health` to health-api (`:8000` container, `:8001` direct-host default). Every domain route is bearer-authenticated with `PASSWORD`, except `GET /health` (unauthenticated liveness).

| Route | Purpose |
|---|---|
| `POST /api/health/sync` | Health Connect batch upsert |
| `GET /api/health/profile`, `PUT /api/health/profile` | The health profile singleton. `PUT` takes the profile fields directly, validates them like the MCP tool (finite numbers >= 0, `lo <= hi`, percentages 0–100, plausibility caps: weight <= 500, protein/fiber <= 10000, active/workout kcal <= 100000, steps <= 1000000) and returns `{"ok":true,"profile":{…}}`. `modes` is optional: omitted means all manual; when present all seven keys are required, each `manual`, `auto_maintain` or `auto_gains`. The app's Settings → Health card edits it (mode selectors included) outside the Health Connect gate and refetches after saving |
| `/api/tasks`, `/api/tasks/batch`, `/api/tasks/mutations`, `/api/tasks/changes` | Task CRUD, batch, audit log and change counter |
| `/api/timetable`, `/api/timetable/{id}` | Timetable entry CRUD (#709, PR 1): GET list (sorted by `next_materialization`, then time, with `next_materialization` computed in IST; `limit` default 100 clamp 500, `offset` default 0, `total`, `truncated`, `next_offset`), POST create, GET/PATCH(PUT)/DELETE by id. Structured rules only; full replacement on edit; saving never creates today's task immediately |
| `/api/projects`, `POST /api/projects/reorder`, `POST /api/projects/move` | Project board CRUD + manual order (full-section rewrite, single-row move). health-api also runs the snooze ticker: every 30s it flips due `Paused` rows (`snoozeAt - 1m`) to `Ongoing` and clears `snoozeAt`, so the transition is server-owned and shared by every client |
| `/api/files`, `/api/files/upload`, `/api/files/download`, `DELETE /api/files/delete?path=<relative file>`, `POST /api/files/folder?path=<existing dir>&name=<bare name>`, `POST /api/files/move?path=<relative file>&to=<dest dir>[&name=<new name>]` | The Files tab shelf over `exports/` (delete removes one file; `folder` creates one level in an existing parent — taken names are 409 `folder_exists`, invalid names 400 `invalid_name`, missing parents 404 `folder not found`; `move` moves one regular file, optionally renaming via `name`, refusing 409 `file_exists`, 400 `same_file`/`not a file`/`invalid_name`/`invalid path` and 404 `not found`/`folder not found`; folders, escapes and missing rows are named refusals) |
<!-- #584 TEMP-REMOVE (∃-Mail): reports route row.
| `/api/reports` | ∃-Mail inbox (markdown + LaTeX) |
-->
| `/api/money/balances`, `/api/money/transactions` | Money read surface for the app (derived per-account `balance_paise` + total; paged `amount_paise` rows, `order=asc` oldest-first default, `desc` newest-first). `start`/`end` (YYYY-MM-DD) are required; `limit` defaults 100, clamped to 500 (an explicit `limit=0` is rejected — unlike MCP; any negative `limit`/`offset` is rejected with 422, not defaulted or clamped); optional `account` (name or id hex, matches either side of a transfer; an unknown account matches nothing and returns the empty page, not an error — same rule as the MCP filters); `total` counts the window (not the balances total, which has no date cap); page with `offset` (default 0) = `next_offset` until `truncated` is false (`next_offset` is null when done — never send `offset=null`) |
| `POST /api/money/transactions`, `PATCH/DELETE /api/money/transactions/{id}`, `POST …/{id}/restore` | Money writes for the app (#632): log (date defaults to today IST and is rejected when after today IST, note required — missing/whitespace-only is rejected (#664), `idempotency_key` supported, echoes the normalized row; `source="app"`), edit any subset (blank = no change, except a supplied blank note is rejected while `null`/absent note means no change; type cannot be changed — echoing the stored type is a no-op, a differing type is 422; a changed date after today IST is rejected, resupplying the stored date stays valid; echoes the edited row), delete (dry-run default with the matched row echoed, `?dry_run=false` flags), restore a flagged row. Error text matches the MCP verbs verbatim (tool prefixes and CheckDay date wording included); ids are canonical `id`, never `_id` |
| `/api/money/accounts` (+`/{id}`, `/archive`, `/unarchive`), `/api/money/categories`, `/api/money/budgets` (+`/{id}`), `/api/money/budget-status` | Money reference data + budgets for the app (#632): account list (archived hidden unless `?include_archived=true`) / create (`balance_paise`) / edit (`new_name`/`opening_balance_paise`; an empty edit is a 422) / archive / unarchive (stored name echoed); category list / create / rename (`name`+`new_name`) / delete (`?dry_run=` default true, `reassign_to`); budget list (`rows` with `effective_now`/stamps) / create / update / delete (`?dry_run=`); budget-status table (`days` + rows + footer) for a `start`/`end` window (comma `categories` filter normalized like MCP). Error text matches the MCP verbs verbatim; ids are canonical `id`, never `_id` |
| `/health`, `/health/` | Liveness probe (unauthenticated) |

```bash
curl http://<host>:8080/api/tasks/changes -H "Authorization: Bearer <PASSWORD>"
```

---

## Development Mode Isolation

There is no local MongoDB service — every environment (dev included) uses the Atlas `MONGODB_URI`. Isolate development by pointing `MONGODB_URI`/`MONGODB_DB` at a separate throwaway database, but mind **which direction wins**, because it differs per entry point:

- **MCP servers** (`scripts/mcp-run.sh`, `scripts/workspace-mcp.sh`) load with `load_root_env_fill`: a value already **exported** in the environment wins over the file. So `export MONGODB_DB=agento_dev` in the shell that starts T3 redirects the agent.
- **Compose and the orchestrator scripts** (`scripts/hermes.sh`, `scripts/retention.sh`, `scripts/sysmon.sh`, `scripts/container-watchdog.sh`, and the stack unit's `scripts/stack-unit.sh`) load with `load_root_env`, where the **file wins**. Exporting a throwaway `MONGODB_URI` there does nothing — edit `.env` (or point a separate checkout at a separate `.env`).

---

## Configuration & Environment Reference

All settings are configured in the single root `.env` file:

| Variable | Required | Description |
|---|---|---|
| `OPENCODE_API_KEY` | For the agent | API key for OpenCode Go, read by T3/opencode on the host |
| `MONGODB_URI` | **Yes** | Remote MongoDB connection string |
| `MONGODB_DB` | No | Target MongoDB database name (default: `hermes`) |
| `PASSWORD` | **Yes** | Single password for the Android app's bearer authentication |
| `WOL_TOKEN` | For the relay | Relay token (`openssl rand -hex 32`): the ESP32 and the laptop agent send it, and health-api adds it for `/api/device*`. Empty ⇒ the relay restart-loops (`Exited`) and device control answers 503; the rest of the stack is unaffected |
| `WOL_HOST_PORT` | No | Host-side publish for the relay (default `8090`, LAN/manual only) |
| `WOL_RELAY_URL` | No | Base URL health-api uses for the relay; compose defaults it to `http://wol-relay:8000` and passes a `.env` value through, so set it to point at a relay outside this compose project |

The relay's own `WOL_LISTEN` is binary-only (compose and both healthchecks are pinned to `:8000`). [`README.md`](README.md) and [`.env.example`](.env.example) carry the same list when you need a copy-paste starting point.

Every `PI_*` variable and `VPS_SSH_DIR` was removed with the agent container in #494.

---

## Security & Isolation

- **Secrets Management**: Live API keys and database credentials reside exclusively in the git-ignored `.env` file.
- **Container Isolation**: `health-api` mounts only `exports/` (writable — the Files upload stages and renames there, jailed by the handler which never replaces an existing file) and the docker socket is not mounted anywhere (Podman is daemonless — there is no shared socket). No container runs the agent; T3/opencode runs as the invoking host user.
- **Single credential, one principal**: the same `PASSWORD` bearer authenticates every `health-api` route except the unauthenticated `GET /health` liveness, so domain writes from the app and the agent share one principal. Per-user auth arrives only with per-user auth, not before.

### Approval prompts (#313, #487, #503)

Sensitive tool calls are approved by the T3/opencode permission prompts configured in `opencode.json` (pinned by `opencode_perm_test.go`) — the old in-app approval queue and the in-process approval gate are both gone (#503 removed `internal/approvals` and `internal/approvalgate` outright: no wrapper, no audit rows, no `approvals`/`audit_log` collections).

Upgrading with an existing database (e.g. a separate dev database): deleting the code does not delete existing collections or their TTL indexes — drop the retired ones by hand (`go run ./cmd/mongo drop approvals`, `go run ./cmd/mongo drop audit_log`). Fresh databases simply never create them.

- Money writes, account lifecycle (`create_account`/`archive_account`), every `delete_*`, destructive rewrites (`fix_last_*`), and prunes prompt first; reads and routine writes run free. (The harness cannot see arguments, so even a counting prune with `dry_run=true` prompts.)
- Error text in the Health Sync response (`POST /api/health/sync`) is pattern-scrubbed (128-rune cap on the `detail` envelope; 300 is the scrub's internal bound). Other endpoints echo decode errors raw — treat every `detail` string as untrusted display text regardless. (MCP tool handlers return their errors raw — scrubbing happens at the HTTP envelope, not in the servers.)

---

## Extending the Stack

### Adding an MCP server
1. Add `cmd/<name>/` and `internal/<name>/` (stdio MCP server, Mongo-backed).
2. Add the server to `SERVERS` in `scripts/build-mcps.sh`, and to `mcp.servers` in `opencode.json` as `"command": ["./scripts/mcp-run.sh", "<name>"]` — **no `environment` block**: `mcp-run.sh` fills `MONGODB_URI`/`MONGODB_DB` from the root `.env`. A server that needs any other key gets its own launcher script (the way `scripts/workspace-mcp.sh` does it), not a wider list in the shared `mcp-run.sh` — `TestMCPServersLoadTheirOwnEnv` pins that list to exactly those two keys, because one wrapper serves all five servers. `{env:VAR}` expands to `""` under T3's empty systemd environment and the same test rejects it.
3. Run `./scripts/build-mcps.sh`, then confirm with `opencode mcp list` from the repo root.

An external (non-Go) server follows the `workspace-mcp` pattern instead: an installer script that pins the upstream version into a git-ignored directory, a launcher script named in `mcp.servers`, its credentials in the root `.env`, and — if it can write anything — `ask` rules plus a pin like `TestWorkspaceMCPWriteSurfaceStaysNarrow`.

### Adding a skill
Put the skill directory containing `SKILL.md` under `.opencode/skills/<name>/` and commit it. T3/opencode discovers that tree; `opencode.json` only needs the `instructions` entry that loads the persona.
