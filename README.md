# Agento Android stack

The Agento **Android app** (Tasks/Projects, Task Manager, Files<!-- #584 TEMP-REMOVE (∃-Mail): , ∃-Mail -->, Health Sync, reminders and widgets) against a small Go backend: **`health-api`** for sync and domain data, an nginx **proxy** as the app's single URL, a one-shot **`retention`** job, a token-authenticated **`wol-relay`** queue for remote Wake-on-LAN, and remote **MongoDB Atlas**.

The agent does not run in this stack any more (#494). **T3/opencode runs on the host**, with the kept MCP servers built from this repo (`./scripts/build-mcps.sh` → `bin/<server>`) and wired in `opencode.json`. It reads and writes the same Atlas database the phone uses.

---

## Architecture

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
                       └─► scripts/workspace-mcp.sh ──► .workspace-mcp/venv
                              (Gmail: read + label changes)

  Retention ─────────────► one-shot container (cron 03:00 / on start)

  Phone app (anywhere) ───► proxy ─► /api/device/* ─► health-api ─► wol-relay
  (app password)                       (WOL_TOKEN)
  ESP32 (CGNAT) ──────────► proxy ─► /wol/poll ───────────────────► wol-relay
  Laptop agent (sleep) ───► proxy ─► /wol/agent/poll ─────────────► wol-relay
  Laptop agent (active) ──► proxy ─► /wol/heartbeat ──────────────► wol-relay
```

Every public arrow goes through the proxy (`:8080`, `APP_PORT`); the published `8090` serves the same routes **bare** (`/poll`, `/agent/poll`, …) and is LAN/manual only.
(Ports are compose defaults: `APP_PORT` / `HEALTH_HOST_PORT` / `WOL_HOST_PORT` remap the host side.)

| Service | Container / Process | Published Port | Purpose |
|---|---|---|---|
| `health-api` | `health-api` container | `8001` (`HEALTH_HOST_PORT` remaps) | Tasks, projects, files<!-- #584 TEMP-REMOVE (∃-Mail): , ∃-Mail reports -->, Health Connect sync for the app; persists to MongoDB |
| `proxy` | `proxy` container (nginx) | `8080` (`APP_PORT` remaps) | Single app URL: routes `/api/*` and `/health` → health-api, and `/wol/*` → wol-relay |
| `retention` | `retention` container (one-shot) | — | Data retention policy runner (`cmd/retention`, its own `docker/retention/Dockerfile` image) |
| `wol-relay` | `wol-relay` container | `8090` (`WOL_HOST_PORT` remaps) | Token-authenticated Wake-on-LAN queue (`cmd/wol-relay`, its own `docker/wol-relay/Dockerfile` image). Through the proxy the paths carry the prefix (`/wol/poll`, `/wol/wake`, `/wol/heartbeat`, `/wol/agent/poll`); the published `8090` serves the same routes **bare** (`/poll`, `/wake`, …) for LAN/manual use. An ESP32 behind CGNAT polls through the proxy, the app queues via `/api/device/*`, and a laptop agent heartbeats and takes its sleep command. No database |

---

## Agent side (host)

| Piece | What it is |
|---|---|
| `opencode.json` | T3/opencode config: the five Go MCP servers (`task-manager`, `project-manager`, `miser-money`, `cookbook`, `health-check`) each launched as `./scripts/mcp-run.sh <server>`, plus `workspace-mcp` (Gmail: read + label changes — no send, draft, filter/label management or permanent delete) via `./scripts/workspace-mcp.sh`. Both launchers read the root `.env` themselves: T3 passes no environment of its own, and a variable inherited from whatever shell started T3 still reaches a server (beating the `.env` value for the keys a launcher fills) |
| `.opencode/chat.md` | The operator persona and per-server rules |
| `.opencode/skills/` | Shared skills (`podman-management`, `project-manager`, `task-manager`) |
| `scripts/build-mcps.sh` | Builds the kept MCP binaries into the git-ignored `bin/` |
| `scripts/mcp-run.sh` | Launches one built server with `MONGODB_URI`/`MONGODB_DB` loaded from the root `.env` (that is what `opencode.json` runs); an already-exported value wins over the file |
| `scripts/build-workspace-mcp.sh` | Installs the Google Workspace/Gmail MCP server into the git-ignored `.workspace-mcp/venv` (also run by `init`) |

---

## Data domains & retention

| Domain | Storage | Retention policy |
|---|---|---|
| Money | `money_transactions` | **Permanent until flagged** — unflagged rows never expire; `delete_transactions` flags (recoverable via `restore_transactions`), flagged rows TTL away 10 days after flagging |
| Cookbook | `cookbook_*` | **Permanent** |
| Health tracking | `hc_food_log`, `hc_days`, `hc_sleep`, `hc_workouts`, `hc_weight`, `hc_profile` (targets + per-target modes singleton) + Health Connect sync via `health-api` | **Permanent** — no prune, no TTL (boot refuses a non-empty frozen pre-v2 `hc_meals`; wipe or back it up first) |
| Tasks / projects | `tasks`, `projects` (+ `task_mutations`, `tasks_changes`) | Task TTL 3 days; history outlives it |
<!-- #584 TEMP-REMOVE (∃-Mail): retention row.
| ∃-Mail | `reports` | Read + unstarred >7d; unread and starred are never pruned |
-->

(Retired in #289: the `story` and `resumes` side profiles. Their checkouts,
`workspace/portals` and `workspace/portfolio-resume`, stay on disk, orphaned
and unmanaged.)

---

## Prerequisites & System Requirements

### VPS Sizing Guidelines

| Specification | Minimum Requirement | Recommended (Production) | Notes |
|---|---|---|---|
| **CPU** | 1 vCPU (x86_64 or ARM64) | 2 vCPUs | Image builds (Go) benefit from multiple cores. |
| **RAM** | 1 GB RAM | 2 GB RAM | The stack is `health-api` + nginx + the small `wol-relay` sidecar + a one-shot retention job; the former ~350 MB agent container is gone. T3/opencode runs on the host when used, and its footprint is the host tool's, not a container's. |
| **Disk Storage** | 10 GB SSD | 20+ GB SSD | Base images, Go build cache and logs. |
| **OS** | Linux (Ubuntu 22.04+, Debian 12+, Arch, Fedora) | Ubuntu 22.04/24.04 LTS or Debian 12 | Linux kernel 5.10+ with systemd and package manager (`apt`, `pacman`, or `dnf`). |

### Required Host Tools & Access
- **Git** (`git`) and **sudo** privileges (pre-installed).
- **Podman** (4.0+) & **podman-compose** (`podman-compose`). Auto-installed by `./scripts/hermes.sh init` if missing. No daemon — Podman is daemonless.
- **T3/opencode** on the host, only if you want the agent. It is not installed by `init`.

### Required External Services & API Keys
- **OpenCode API Key**: `OPENCODE_API_KEY` from [opencode.ai](https://opencode.ai), for T3/opencode on the host.
- **Android App Password**: `PASSWORD` (single bearer credential for sync; generate with `openssl rand -hex 32`).
- **Wake-on-LAN token (optional)**: `WOL_TOKEN` for the `wol-relay` service (generate with `openssl rand -hex 32`); with it empty the binary boot-refuses, so the container restart-loops (`Exited (1)`) instead of serving an unauthenticated relay.
- **MongoDB Cluster**: MongoDB Atlas connection URI (`MONGODB_URI`) and database name (`MONGODB_DB`, default `hermes`) — the single data backend for money/health/cookbook/tasks/projects<!-- #584 TEMP-REMOVE (∃-Mail): /reports -->.
- **Google Workspace (optional)**: `GOOGLE_OAUTH_CLIENT_ID`, `GOOGLE_OAUTH_CLIENT_SECRET` and `USER_GOOGLE_EMAIL` from a Google Cloud **Desktop app** OAuth client with the Gmail API enabled. Gmail for the agent — read plus label changes (mark read/unread, archive, trash), no send, draft, filter management, label management or permanent delete; setup and the headless consent steps are in [`documentation.md`](documentation.md#google-workspace-gmail).
- (Retired: `USDA_API_KEY` — health-check takes user-supplied macros only. Retired: `API_SERVER_KEY`, `HEALTH_SYNC_TOKEN` — `PASSWORD` is now the only app password. Retired with the agent container: every `PI_*` variable and `VPS_SSH_DIR`.)

### Network & Firewall Ports
(Ports are compose defaults: `APP_PORT` / `HEALTH_HOST_PORT` / `WOL_HOST_PORT` remap the host side.)
- Port `${APP_PORT:-8080}/tcp` (App proxy — single URL) — Inbound HTTP access for the Android app (sync, single-password auth). The phone must reach the VPS: public IP + firewall rule; put a TLS reverse proxy in front if exposed publicly. App Settings: Server URL `http://<host>:${APP_PORT:-8080}`, Password = `PASSWORD`.
- Port `${HEALTH_HOST_PORT:-8001}/tcp` (Health API) — direct access for debugging (same reachability note as the proxy).
- Port `${WOL_HOST_PORT:-8090}/tcp` (Wake-on-LAN relay) — the relay does **not** need its own public port: the proxy publishes it at `http://<host>:${APP_PORT:-8080}/wol/`, which is the path the ESP32 (behind CGNAT) polls and the app's device control uses. Publish `8090` separately only for a LAN/manual setup, and note that it serves the routes **bare** (`/poll`, `/wake` — no `/wol` prefix). The relay is token-authenticated (`WOL_TOKEN`); the ESP32 and the laptop agent send that token, and health-api adds it for `/api/device*`, so the phone never holds it.
- Outbound HTTPS (`443/tcp`) for OpenCode Go (`opencode.ai`), MongoDB Atlas and GitHub.

---

## Quick Start

### Setup and Execution

```bash
# 1. Initialize environment file
cp .env.example .env && nano .env

# 2. Build images and register daily retention cron
./scripts/hermes.sh init

# 3. Start the entire container stack
./scripts/hermes.sh start

# 4. Inspect container health and logs
./scripts/hermes.sh status
sudo podman-compose --env-file .env -f docker/docker-compose.yml logs -f health-api  # from the repo root; the stack unit owns the stack in root's store after step 3 (hermes.sh status probes both stores and prints the matching command for a rootless/un-migrated stack)

# 5. Stop the stack
./scripts/hermes.sh stop
```

---

## Management CLI

`scripts/hermes.sh` is the single entry-point orchestrator — run the commands, not the parenthesised spellings, which are what the script's `podman_compose()` wrapper executes (it supplies `--env-file .env -f docker/docker-compose.yml` from the repo root; bare `podman-compose` fails wherever secrets are interpolated — `up`/`build` — without them, while read-only `ps`/`down` work as written). Once `init` has installed the stack systemd unit, `start`/`restart` go through `systemctl` on `podman-compose@docker.service` instead of calling compose directly; `stop` does too only while the unit is active (otherwise it stops directly with `podman-compose down` on both stores — see the table below) ([documentation.md → stack supervision](documentation.md#stack-supervision-podman-composedockerservice)):

| Command | Action |
|---|---|
| `./scripts/hermes.sh init` | Self-installs host deps (curl, podman + compose, python3, cron), builds images, creates the exports dir, sets up cron and installs the `podman-compose@docker.service` systemd unit. Container harness only — never installs the opencode CLI. |
| `./scripts/hermes.sh start` | Starts all services through the unit (`systemctl restart podman-compose@docker.service` → `podman-compose --env-file .env -f docker/docker-compose.yml up -d --build --force-recreate`, plain `up -d` with `NO_BUILD=1` (skips the rebuild; an active unit still runs `down` then `up`); direct compose when the unit is absent), prunes dangling images in root's store through the unit, and runs retention once. |
| `./scripts/hermes.sh stop` | Shuts down the stack (`systemctl stop podman-compose@docker.service`, i.e. `podman-compose down` in root's store, when the unit is **active**, plus a direct `down` on the caller's store for any out-of-unit stack; direct `down` otherwise, including an installed-but-inactive unit, where both root's store and the caller's rootless store are stopped; a failed stop exits nonzero). |
| `./scripts/hermes.sh restart` | Rebuilds changed layers and recreates containers through the unit (`systemctl restart`, or direct `podman-compose ... up -d --build --force-recreate` when it is absent). |
| `./scripts/hermes.sh status` | Displays container health and published ports: probes both stores for this checkout's containers and runs `ps` in whichever holds them (`sudo podman-compose ps` when root's store holds it — a unit-owned stack, or an un-migrated stack started from a root session; plain `podman-compose ps` when it is in the invoking user's rootless store, including hosts without the unit), so an un-migrated stack still shows. |
| `./scripts/hermes.sh clean` | **Destructive.** Wipes containers, volumes, `run/`, the stack systemd unit, and the retention/sysmon/container-watchdog cron entries. Remote MongoDB and every tracked file are untouched. |

The unit runs as root and owns the stack in root's podman store: a stack already there is recreated inside the unit by a plain `start`/`restart`, while a rootless stack started by another user cannot be "adopted" — stop it first, then start through the unit (see [documentation.md → stack supervision](documentation.md#stack-supervision-podman-composedockerservice)).

---

## Development Mode

All services read the same root `.env`, so a dev checkout just points `MONGODB_URI` at a separate Atlas database (or a throwaway `MONGODB_DB` name) — no local MongoDB container, no profile switching. Which direction wins depends on the entry point: an **exported** value beats `.env` for the MCP servers, while `./scripts/hermes.sh` / `./scripts/retention.sh` / `./scripts/sysmon.sh` / `./scripts/container-watchdog.sh` let `.env` win — [documentation.md → Development Mode Isolation](documentation.md#development-mode-isolation).

---

## Health Connect Ingestion

1. **Agento Android App** (`android/agento/`): Reads steps, calories, sleep stages, and workout sessions from Health Connect. Syncs periodically or manually to `POST /api/health/sync` with Bearer auth (`PASSWORD`).
2. **`health-api` Service**: Validates auth, writes sync scalars to `hc_days` (steps, active kcal) plus sleep sessions to `hc_sleep` and workouts to `hc_workouts` — the same store (and shapes) the health-check MCP writes through.

Daily targets are separate from the sync and live in the server-side `hc_profile` singleton: the app's Settings → Health card edits them through `GET`/`PUT /api/health/profile` (outside the Health Connect gate) and refetches after saving, and the health-check MCP's `daily_summary` resolves them into per-day targets and status. The app no longer hardcodes target constants. Each target has a mode: `manual` keeps the configured value, `auto_maintain` follows 30-day statistics, and `auto_gains` follows a logarithmic improvement curve toward the 30-day high (the all-time personal record for activity). Auto targets are recomputed server-side on every read and never stored; with no history they fall back to the manual values. Missing data stays unknown, activity targets keep the configured minimum as a floor and expose the all-time personal record as the best observed day (the target can exceed it when the floor is higher), and the app only renders the server's display strings and record.

> **Upgrading from Health Gateway?** Agento is a new app listing (`com.vishnu.agento`), so it installs **alongside** the old Health Gateway build — no auto-update, no settings carry-over (Android sandboxes are per-package).
> 1. Install Agento, then re-enter the sync server URL + password by hand.
> 2. Re-grant Health Connect permissions inside Agento (grants are per-package).
> 3. Verify one hourly sync lands in `hc_days`, then **uninstall Health Gateway** so its hourly worker stops and the two apps don't double-sync.

## Agento Releases & In-App Updates

- Releases are cut by **pushing a version tag** — merging to `main` only runs tests + lint, so nothing ships until you say so. Version bumps happen in a dedicated release PR (`release/X.Y.Z`, which bumps `VERSION` + `CHANGELOG.md` exactly once); feature PRs never touch the version. After the release PR is merged, update local `main` (`git switch main && git pull --ff-only origin main`), then run `git tag agento-v<version>` (e.g. `agento-v8.0.0`) and `git push origin agento-v<version>`; the tag must point at the merged release-PR commit and its name must equal `android/agento/VERSION`, or the job fails before publishing.
- A release ships **per-ABI APKs** plus a universal fallback: `agento-<version>-arm64-v8a.apk` (nearly every phone), `-armeabi-v7a.apk`, `-x86_64.apk`, `-x86.apk`, and `agento-<version>-universal.apk` for anything unsure. A compat copy of the universal build is also published as `agento-<version>-release.apk` — and it is the only asset whose name contains "release", so clients from 9.21.x and earlier (which look for that word) can always auto-update and can never pick another ABI's split.
- In the app, **Settings → App updates → Check for updates** diffs `/releases/latest` against the installed build and picks the APK for the device's ABI (falling back to the universal one), then **Download & install** streams it and fires the platform installer (grants "install unknown apps" when prompted). Same-package updates keep all Settings + Health Connect grants.
- Stable signing is required for updates to install: add these repo secrets once (Settings → Secrets → Actions) with your upload keystore — `ANDROID_KEYSTORE_BASE64`, `KEYSTORE_PASSWORD`, `KEY_ALIAS`, `KEY_PASSWORD`. Without them CI signs with a throwaway debug key and those APKs will not install over each other. `versionCode` derives from semver (`MAJOR*1000000+MINOR*1000+PATCH`) so every version bump sorts higher than the last — no build numbers anywhere.

## Android App Screens (8.x thin client)

- **Sidebar**: Tasks (Projects) + Task Manager + Files<!-- #584 TEMP-REMOVE (∃-Mail): + ∃-Mail --> + Settings.
- **Tasks / Projects**: project board and the task manager; task reminders arrive as exact-alarm notifications and survive reboot.
- **Files**: two-way file shelf over the VPS `exports/` folder (subfolders supported) — upload from the device picker, download to mobile Downloads; uploads never replace an existing file and refuse past 25 MiB with a named error.
<!-- #584 TEMP-REMOVE (∃-Mail): inbox bullet.
- **∃-Mail**: the agent-filed report inbox.
-->
- **Task widget**: every setting is per placement — custom title, Tasks shown (Open/Done/All), row style and order, section headers, the header's title and count lines, and three independent row-content switches (due date and time, repeat condition, parallel marker), so a placement can show a repeat condition without the date. The list scrolls, or shows a fixed 4/6/8 rows.
- **Settings sections**: Connection / Health / Appearance / Widget / Notifications / Behaviour / Wake up device / Storage / About, plus app updates and settings backup.
- Chat, Skills, Tools, Teach, Memory, Runs, Approvals, Questions, Connectors and model pickers were removed in 8.0.0 (#493); the agent now runs in T3/opencode.

## Settings Backup (Survives Upgrade, Reinstall, Reinstall-After-Gap)

- All config lives in one `SharedPreferences("agento")` file, which Android preserves across same-package upgrades automatically.
- `backup_rules.xml` / `data_extraction_rules.xml` include sharedprefs + databases in Google Auto Backup, so settings also restore on reinstall from the same account.
- For a reinstall after a long gap (cloud backup expired), use **Settings → Settings backup → Export settings** to keep a JSON copy, then **Import settings** to re-apply it. Import only applies known keys (old chat-era keys are skipped) and reloads the on-screen fields.

---

## Remote MongoDB & Data Retention

The shared CLI tool `mongo` (`cmd/mongo/main.go`) provides database operations:

```bash
go run ./cmd/mongo insert money_transactions '{"date":"2026-08-08","amount":300,"type":"expense","category":"groceries"}'
go run ./cmd/mongo aggregate money_transactions '[{"$group":{"_id":"$category","total":{"$sum":"$amount"}}}]'
```

Data lifecycle is governed by the `retention` Go binary (`cmd/retention/main.go`, `scripts/retention.sh run`):
- `money_transactions`: **Permanent until flagged** (unflagged rows never expire; `delete_transactions` flags, flagged rows TTL away 10 days after flagging).
- `hc_food_log`, `hc_days`, `hc_sleep`, `hc_workouts`, `hc_weight`, `hc_profile`: **Permanent retention** (never expires, never pruned; the only explicit deletes are by id for food/sleep/workouts and by date for weight; `hc_days` is upserted per date, and `hc_profile` is a singleton with no delete — it is replaced whole through `update_health_profile` / `PUT /api/health/profile`, per-target `modes` included).
- `cookbook_ingredients`, `cookbook_recipes`, `cookbook_cook_log`: **Permanent retention** (never pruned).
<!-- #584 TEMP-REMOVE (∃-Mail): reports retention bullet.
- `reports` (∃-Mail): purges records where `createdAt < today - 7d AND read AND NOT starred` — unread and starred are never pruned.
-->
- `tasks`: reconciled, never pruned — completed structured repeats with no successor are reported (#180).
- `task_mutations`: purges entries where `at < today - 90d`.

---

## Repository Layout

<!-- #584 TEMP-REMOVE (∃-Mail): tree below omits the reports MCP/server entries and two inline fragments; restore them on revert. -->
```
├── AGENTS.md                # Agent rules and guidelines
├── README.md                # Stack overview and quickstart guide
├── documentation.md         # Deep-dive architecture and component documentation
├── opencode.json            # T3/opencode config: five Go MCP servers + workspace-mcp (Gmail)
├── .opencode/               # Persona (chat.md) + shared skills
├── .workspace-mcp/          # Gmail MCP venv + OAuth token cache (git-ignored runtime state)
├── bin/                     # MCP binaries built by scripts/build-mcps.sh (git-ignored)
├── docker/
│   ├── docker-compose.yml   # Unified compose configuration (health-api + proxy + wol-relay + retention)
│   ├── health-api/          # Health Connect + domain Go service
│   ├── retention/           # The one-shot retention image (one Go binary)
│   ├── wol-relay/           # Wake-on-LAN relay image (cmd/wol-relay)
│   └── proxy/               # nginx conf: the app's single URL, incl. /wol/
├── mcps/
│   ├── money/               # miser-money MCP (accounts + transactions; code in cmd/ + internal/)
│   ├── cookbook/            # cookbook MCP (permanent recipe library; code in cmd/ + internal/)
│   ├── health_check/        # health-check MCP (flat food log + weight + sleep + workouts + health profile; code in cmd/ + internal/)
│   ├── task-manager/        # tasks MCP (code in cmd/ + internal/)
│   └── project-manager/     # projects MCP (code in cmd/ + internal/)
├── cmd/                     # Go services (each builds to a static binary)
│   ├── mongo/               # MongoDB CLI helper
│   ├── retention/           # Data lifecycle prune runner
│   ├── health-api/          # App backend (sync, tasks, projects, files, device control)
│   ├── wol-relay/           # Wake-on-LAN queue + laptop agent endpoints (stdlib)
│   ├── miser-money/         # money MCP server (stdio)
│   ├── cookbook/            # cookbook MCP server (stdio)
│   ├── health-check/        # health-check MCP server (stdio)
│   ├── task-manager/        # tasks MCP server (stdio)
│   └── project-manager/     # projects MCP server (stdio)
├── internal/                # Shared Go packages (mongo, validate, money, cookbook, healthcheck, tasks, projects)
└── scripts/
    ├── hermes.sh            # Main orchestration CLI
    ├── retention.sh         # Retention execution wrapper
    ├── container-watchdog.sh  # Recreates stale containers (podman says Up, process gone)
    ├── wol-agent.sh         # Wake-target agent: heartbeat + sleep long-poll
    ├── wol-agent.service    # systemd unit for wol-agent.sh
    ├── build-mcps.sh        # Builds the kept MCP binaries into bin/
    ├── build-workspace-mcp.sh  # Installs the Gmail MCP server into .workspace-mcp/venv
    ├── workspace-mcp.sh        # Launches it (Gmail: read + label changes) for opencode.json
    ├── mcp-run.sh           # Launches one built MCP server with .env loaded from the root
    └── sysmon.sh            # Resource metrics monitoring script
```
