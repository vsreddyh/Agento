# AGENTS.md

## Hard rule: this repo on this machine IS the live stack

- This checkout is the live deployment: the container stack
  (`docker/docker-compose.yml`) runs from here, and the agent side
  (`opencode.json` + `.opencode/`) runs from this checkout too. There is no
  separate "live machine" — changes here affect production.
- `gateway/` holds the *former* Hermes runtime state (transcripts, sqlite WALs,
  caches) and nothing reads it any more, but it is not in git and cannot be
  recovered from git, so it is left on disk. NEVER commit runtime state: only
  edit source files (scripts, compose, code, docs). Check `git status` before staging and leave
  state files (`.pid`, `.heartbeat`, `logs/`, `*.db*`, `cache/`,
  `.curator_state` churn, `.workspace-mcp/` — Gmail venv + OAuth refresh
  tokens) uncommitted.
- Read-only live inspection is always fine: `podman ps/logs`,
  `scripts/hermes.sh status`, reading logs/config, `curl` against
  localhost ports.
- Disruptive actions need explicit user go-ahead first (STOP and ask):
  `start|stop|restart|init|clean`, recreating containers, editing the live
  `.env`, touching MongoDB data. No surprise restarts.
- There is no agent container any more (#494): T3/opencode runs on the host,
  and the compose stack below is `health-api` + `proxy` + `retention` +
  `wol-relay` only.
  The script name `scripts/hermes.sh` is a leftover from the Hermes era and is
  kept so the cron/sysmon helpers and the docs keep pointing at something real.

## What this project is

A **thin Android client** — Tasks/Projects, Task Manager, Files<!-- #584 TEMP-REMOVE (∃-Mail): , ∃-Mail -->, Health
Sync, reminders/widgets — plus the small Go backend it talks to: `health-api`
(sync, tasks, projects, files<!-- #584 TEMP-REMOVE (∃-Mail): , reports -->), an nginx proxy, and a one-shot retention
job. **The live stack is fully containerized** — one compose file
(`docker/docker-compose.yml`) — against remote MongoDB Atlas. Development runs
the SAME single compose file against Atlas. There is no agent service in it.

The agent runs **on the host in T3/opencode**, configured by `opencode.json`
and `.opencode/`, with the five kept MCP servers built from this repo
(`./scripts/build-mcps.sh` → `bin/<server>`) reading the same Atlas database,
plus one external Gmail server (`workspace-mcp`: read + label changes) from a repo-local
Python venv. (#584 TEMP-REMOVE (∃-Mail): the `reports` server returns by revert.)

<!-- #584 TEMP-REMOVE (∃-Mail): architecture diagram below omits the reports MCP; restore `,reports`. -->
```
Agento (Android) ──► proxy (:8080 compose default — APP_PORT remaps)
                       └─► /api/* + /health → health-api (:8001 compose default — HEALTH_HOST_PORT remaps)
T3/opencode (host) ──► scripts/mcp-run.sh <server> ──► bin/{task-manager,project-manager,miser-money,cookbook,health-check}
                       └─► scripts/workspace-mcp.sh ──► .workspace-mcp/venv (Gmail: read + labels)
MongoDB (Atlas)  •  retention (one-shot container)
Phone app ───► proxy ─► /api/device/* ─► health-api ─► wol-relay
                 (app password)   (WOL_TOKEN)
ESP32 (home LAN, behind CGNAT) ─► proxy ─► /wol/poll ───────────► wol-relay
Laptop agent (sleep) ─► proxy ─► /wol/agent/poll ───────────────► wol-relay
Laptop agent (active) ► proxy ─► /wol/heartbeat ────────────────► wol-relay
(the published 8090 is bare /poll, /agent/poll, … — LAN/manual only)
workspace/portals + workspace/portfolio-resume stay on disk, orphaned (retired story/resumes checkouts, unmanaged)
```

## Repo facts

- ONLY the root `.env` exists (git-ignored; `.env.example` tracked). Every env
  var for the whole stack lives there — provider key, Mongo URI, app password.
  compose maps them into each service; there are no per-profile env files.
- Docs: `README.md` = quick start; `documentation.md` = deep dive.
- `scripts/hermes.sh` = single entry point (`init|start|stop|restart|status|clean`),
  a thin Podman orchestrator over `docker/docker-compose.yml`. No host installs.
  `start`/`restart` go through the `podman-compose@docker.service` systemd
  unit once `init` has installed it (`scripts/podman-compose@.service` →
  `/etc/systemd/system/podman-compose@.service`, removed by `clean`); `stop`
  uses the unit while it is active (root's store) plus a direct
  `podman-compose down` on the caller's store, and otherwise stops directly
  with `podman-compose down` on both stores (root's and the caller's rootless
  one).
  The unit keeps the stack's conmon in a persistent `/system.slice/` cgroup
  instead of the invoking agent session's scope; without systemd or the unit
  all three fall back to direct `podman-compose`. The unit runs as root, so
  the stack lives in root's podman store (when it is installed, `start`'s
  image prune targets root's store, `clean` wipes root's store and the
  caller's store, while `status` probes both stores and reads whichever holds
  this checkout's containers —
  root's for a unit-owned or un-migrated root-session stack, the caller's
  rootless store otherwise): a stack already in root's
  store is recreated inside the unit by the first plain `start`/`restart`,
  while a non-root user's rootless stack cannot be adopted — stop it first,
  then start through the unit.
  `init` self-installs the host tools it needs: **podman + compose, curl,
  python3, cron** (only git + sudo must pre-exist). Container harness only —
  `init` never installs the opencode CLI. health-api (`:8001` compose default —
  `HEALTH_HOST_PORT` remaps) binds `0.0.0.0` inside its container.
- `scripts/retention.sh` = wrapper for the one-shot `retention` service
  (`podman-compose --env-file .env -f docker/docker-compose.yml run --rm retention` from the repo root → `cmd/retention` Go binary); cron daily 03:00
   installed by `init`, also runs on every `start`. money is soft-deleted (flagged
   rows vanish from ledger reads at once; the `ttl_deleted_at` index removes them 10
   days after flagging; unflagged rows are permanent);
   health-check is fully permanent going forward (all six collections:
   hc_food_log, hc_weight, hc_days, hc_sleep, hc_workouts and the
   hc_profile singleton — no prune tool, no TTL, retention is a no-op).
   First run of the v2 binary refuses to boot with a non-empty frozen pre-v2
   `hc_meals` collection via `EnsureSchema`, so upgrading needs a wipe/backup
   there first;
   cookbook is
   permanent;<!-- #584 TEMP-REMOVE (∃-Mail): reports pruning disabled, data left as-is — reports (∃-Mail) pruned read+unstarred >7d (never unread/starred); -->
   task_mutations prunes entries >90d.
   It also **reconciles** tasks: completed structured repeats with no successor
   are REPORTED (#180), never repaired — rollover is a side effect of `Complete`,
   so a repeat can stop recurring with nothing else noticing.
- `cmd/mongo` = shared MongoDB CLI; `cmd/retention` = data lifecycle (both Go).
  `MONGODB_URI`/`MONGODB_DB` in root `.env` (Atlas, all environments).
- Podman: `docker/docker-compose.yml` = the whole stack (health-api
   + proxy + retention + wol-relay) — the ONLY compose file. All environments run the
   same file against the Atlas `MONGODB_URI`. `PASSWORD` and the Mongo
   variables are injected via compose `environment:` interpolation from the
   root `.env`; `podman_compose()` always passes `--env-file "$REPO/.env"`
   (compose otherwise looks for `.env` in the compose file's dir and every
   `${VAR}` silently falls back empty/default). `wol-relay` (port 8090 compose
   default — `WOL_HOST_PORT` remaps) has no Mongo and no state: a
   token-authenticated (`WOL_TOKEN`) queue an ESP32 behind CGNAT polls, plus a
   separate agent queue for a laptop's sleep/heartbeat. It is usually reached
   through the proxy's `/wol/` route rather than its own port, so a host with
   one public HTTP port still works; the app queues wakes and sleeps through
   health-api's `/api/device*`, which adds the relay token server-side.
   `podman build -f docker/wol-relay/Dockerfile .` is
   hermetic — the relay is stdlib-only, so its build stage copies `go.mod` but
   runs no `go mod download`. The Hermes `gateway` service,
   `test/Dockerfile`, `docker/pi/`, `cmd/pi-gateway/` and the tracked
   `gateway/` config are gone; `gateway/` on disk is untracked runtime state only.
- Agent: `opencode.json` wires the five kept MCP servers (`task-manager`,
  `project-manager`, `miser-money`, `cookbook`, `health-check`) to
  `./scripts/mcp-run.sh <server>`, which loads the two Mongo variables from the
  root `.env` and execs `bin/<server>`; `.opencode/chat.md` is the
  persona loaded through `instructions`, and `.opencode/skills/` holds the
  shared skills. `./scripts/build-mcps.sh` builds the binaries into git-ignored
  `bin/`. T3 supplies no environment of its own (it runs from a systemd unit),
  so `{env:VAR}` in `opencode.json` expands to `""` — the launchers read `.env`
  themselves and `TestMCPServersLoadTheirOwnEnv` pins that. Anything T3 did
  inherit is still passed through, so start it from a clean shell if that
  matters.
- Google Workspace (Gmail), #515: the sixth entry, `workspace-mcp`, is the
  upstream Python server (`taylorwilsdon/google_workspace_mcp`, pinned in
  `scripts/build-workspace-mcp.sh`) in the git-ignored `.workspace-mcp/venv/`,
  launched by `scripts/workspace-mcp.sh` with
  <!-- #584 TEMP-REMOVE (∃-Mail): was the seventh entry with reports; restore on revert. -->
  `--single-user --permissions gmail:organize --tool-tier complete` and
  `--disabled-tools` covering send/draft/label-management/filters. The verified
  tool list is eight read/utility tools plus **exactly two write tools**,
  `modify_gmail_message_labels` and `batch_modify_gmail_message_labels` —
  label changes only: mark read/unread, archive, trash, custom labels. No
  send, draft, filter management, label management or permanent delete — but
  the barrier is uneven: filters (settings) and permanent delete (`mail.google.com`)
  are unreachable because no such scope is granted, while send, draft and label
  management rest on `--disabled-tools` (`gmail.modify` permits
  `users.messages.send`/`users.drafts.create`, `gmail.labels` comes with
  organize). Both write tools carry `ask` rules;
  widening this (a broader permission level, a lower tier block, un-blocking
  send) needs the matching update to `TestWorkspaceMCPWriteSurfaceStaysNarrow`,
  which pins the flags. Creds: `GOOGLE_OAUTH_CLIENT_ID`/`GOOGLE_OAUTH_CLIENT_SECRET`/
  `USER_GOOGLE_EMAIL` in the root `.env`; refresh tokens in
  `.workspace-mcp/credentials/` (0700). Procedure, 7-day re-consent and the
  headless SSH-forward first run: `documentation.md` → "Google Workspace
  (Gmail)".
- LLM: T3/opencode talks directly to OpenCode Go
  (`https://opencode.ai/zen/go/v1`); one `OPENCODE_API_KEY` in the root `.env`.
  No proxy container and no in-repo model config.
- App API: `health-api` (`cmd/health-api`) on `:8001` compose default
  (`HEALTH_HOST_PORT` remaps), single-password `PASSWORD`; the proxy (`:8080`,
  `APP_PORT` remaps) is the app's one URL and routes `/api/*` + `/health`.
  The health profile singleton is served at `GET`/`PUT /api/health/profile`
  and is where daily health targets come from: it holds the target values
  plus per-target `modes` (`manual`, `auto_maintain` or `auto_gains`), and
  `daily_summary` resolves them server-side from the 30-day history window
  (no resolved auto values are stored). Activity targets expose the
  configured minimum as an unconditional floor and the all-time personal
  record as the best observed day (the target can exceed it when the floor is
  higher); the gains curve never pushes past the record when the baseline is
  below it. The modes live inside the same singleton, so the six
  health-check collections are unchanged.
  health-api also owns the project-snooze ticker (an in-process goroutine, not
  a container): a `Paused` project with `snoozeAt` wakes to `Ongoing` at
  `snoozeAt - 1m` and is stamped with `snoozeFiredAt`, so the transition is
  shared by the app, the agent and any future client; a snooze must be strictly
  more than 60s ahead, and the app only notifies from its own per-device cache
  when that marker is at or past the instant it cached (a resnooze elsewhere
  still ends in a genuine ticker wake, so it notifies too; a manual move never
  notifies).
  Chat, resumable runs and the pi-gateway surface are gone
  with #494. The provider key lives only in the git-ignored `.env`.
- CI: `android-apk.yml` (unit tests + lint on PRs and `main`; pushing an `agento-v<version>` tag assembles and publishes the per-ABI + universal release APKs) and `mcps-test.yml` (`go build` + `go vet` + `go test ./...` over `cmd/`/`internal/`, `main` only; DB tests skip without `MONGODB_URI`). `./gradlew lintRelease` on a release tag (and `lintDebug` otherwise) fails on errors; the report uploads always. Fix what it reports rather than baselining. Verify shell with `bash -n scripts/*.sh`,
  `podman-compose --env-file .env -f docker/docker-compose.yml config` (from the repo root), then check health-api logs on the live machine.
- PR review loop (`opencode-review.yml`): every push to an open PR triggers an automatic review (usually ~2 min; timeout 10 min; a new push cancels the in-flight one). While waiting for review/checks, sleep between polls (`sleep 60`, then `gh pr checks` / `gh pr view --comments`) — never busy-loop. Verify each finding before fixing, then fix correctness, security, CI, documented rules and docs. Nothing real → ask the user to merge.
- Android is CI-only: NEVER install an Android SDK, `local.properties`, or Gradle caches on this machine (no `./gradlew` builds/tests/lint locally — there is no local SDK and none must be created). App verification happens exclusively through `android-apk.yml` on the pushed PR (unit tests + lint; release APKs assemble only on an `agento-v*` tag): push, read the CI logs, fix, push again. `android/agento/local.properties` is git-ignored; never commit it, never recreate it locally.
- Git identity: every commit as `vsreddyh <shouryanreddyh@gmail.com>` (`git -c user.name=vsreddyh -c user.email=shouryanreddyh@gmail.com commit ...`). Never use another name/email.
- Agent model: always run agent sessions on `muse-spark-1.3-contributor` ONLY (cheapest; everything else is too expensive). This is the agent-side rule — the Android app default (`mimo-v2.6-flash`) is separate and stays.
- Git workflow (no exceptions): ALL changes land on `main` via branch + PR — never commit or push directly to `main`, not even one-line fixes. After a PR merges, delete the branch locally AND remotely (`git branch -d <b>` + `git push origin --delete <b>`), then prune (`git fetch --prune`). Wipe any other branches already merged into `main` at the same time.
- **The Nth PR of a piece of work targets the branch of PR N−1, never `main`.** Start PR 1 against `main`; every PR after it targets the previous PR's branch, all the way up. Merge strictly bottom-up, one at a time. This holds for the Nth PR — it is not a "second PR" special case. PR 3 targets PR 2's branch whether or not PR 1 has merged yet. Why: stacked PRs share files, and two open PRs that both edit the same file conflict the moment either merges under the other; out-of-order merges can also land a state no PR ever tested. GitHub reports this as `DIRTY`, not as a failure, so it looks like a transient state and gets missed. A release PR stacked on feature PRs is the clearest case: its `VERSION` + `CHANGELOG.md` bump only makes sense once every PR below it has landed, so `release/X.Y.Z` targets the top of the stack, never `main` directly. A stacked chain also makes the dependency explicit — `mergeable: true` against another PR's branch means "safe once the one below lands", whereas `true` against `main` means "safe now" and is a claim that is false whenever two PRs touch the same file.

## Agento app versioning (semver — MAJOR.MINOR.PATCH)

- Source of truth is `android/agento/VERSION` (holds `MAJOR.MINOR.PATCH`, nothing else). Gradle reads it with NO fallback (missing/malformed file fails the build); CI reads the same file for the tag, release name/notes, and artifact names. `versionCode` is derived from semver in Gradle (`MAJOR*1000000+MINOR*1000+PATCH`, segments <1000) — never set it by hand, no env needed.
- Version-only scheme, NO build numbers anywhere: tags are `agento-v<version>` (e.g. `agento-v0.3.0`), and pushing that tag is what publishes a Release — a merge to `main` never ships on its own. APKs are `agento-<version>-<abi>.apk` (arm64-v8a, armeabi-v7a, x86_64, x86) plus `agento-<version>-universal.apk`; the universal bytes are also copied to `agento-<version>-release.apk` for clients from <= 9.21.x, which pick the first asset containing `release`. Release splits deliberately omit that word, and GitHub does not guarantee asset order, so the compat copy is the only name those clients can match — they can never land on another ABI's split. Same-version tag re-pushes upsert the existing Release. The in-app updater compares semver only (old `-<build>` tags still parse).
- **PATCH** (`x.y.Z+1`): bug fixes with no behavior contract change — crash fix, sync bug, UI text/layout, proguard/R8 tweak. No new prefs keys, no new permissions, no workflow/tag changes.
- **MINOR** (`x.Y+1.0`): backward-compatible features — new screen/section, new OPTIONAL prefs keys (old backups must still import: `SettingsBackup` skips unknown keys, so additive is safe), new permissions that degrade gracefully, new non-breaking server endpoints.
- **MAJOR** (`X+1.0.0`): anything breaking — prefs key renames/removals, `PREFS_NAME` change, `applicationId` change, signing-key change, `SettingsBackup` export `version` bump, tag/scheme change, or a server API contract the old app can't speak (even if the breaking change lives outside `android/`).
- Rules: normal feature/fix/docs PRs — including ones that touch `android/**` or `.github/workflows/android-apk.yml` behavior — MUST NOT bump `android/agento/VERSION` and MUST NOT add a new `## [x.y.z]` section to `CHANGELOG.md`. They leave the version state untouched (the current-version changelog section stays as it is, so the current CI gate keeps passing); their notes land in the release PR. A dedicated release PR does the one bump: branch `release/X.Y.Z` from `main` when no stack is open, otherwise from the top of the open stack, and target that base branch (`main` or the top of the stack), bump `VERSION` EXACTLY ONCE to `X.Y.Z` at the highest applicable level for all app changes since the previous release (lower segments reset to 0), add or update the matching `## [X.Y.Z]` section covering those changes, open the PR titled `release/X.Y.Z`, wait for CI, merge. Then pull the merged release PR into local `main` (`git switch main && git pull --ff-only origin main`) and create and push the tag (`git tag agento-v<X.Y.Z> && git push origin agento-v<X.Y.Z>`); that tag publishes the release, so never tag before the release PR is merged, and never tag stale local `main`. The MAJOR rules above are assessed when preparing the release PR and choosing its version. Pure docs/notes-text tweaks don't bump. Non-app PRs (`.opencode/`, `docker/`, `scripts/`, `mcps/`, `cmd/`, `internal/`, docs) NEVER touch `VERSION` either; a non-app change that forces an app MAJOR is folded into the next release PR's version choice.
- CI split: branches/PRs and `main` push runs unit tests + lint only (no APK artifact, no upload) — `main` is the gate, not the publish button. An `agento-v*` tag runs the full pipeline, verifies the tag equals `VERSION`, checks all five APKs exist under the split names, adds the legacy `agento-<version>-release.apk` copy, and publishes the Release. Release ritual: open the `release/X.Y.Z` PR that bumps `VERSION` + `CHANGELOG.md`, merge it, then update local `main` (`git switch main && git pull --ff-only origin main`) and `git tag agento-v<version> && git push origin agento-v<version>` (the tag must point at the merged release-PR commit). A tag pushed for a commit whose `VERSION` differs fails loudly instead of publishing a mislabeled Release; after fixing, delete it locally and on the remote (`git tag -d agento-v<version> 2>/dev/null || true; git push origin :refs/tags/agento-v<version>`), pull the merged release PR into local `main`, then recreate and push it (`git tag agento-v<version> && git push origin agento-v<version>`) — a local delete plus re-push is rejected while the remote tag exists, and pushing without recreating the tag fails with `src refspec ... does not match any`.

## Agent skills

### Issue tracker

Issues live in this repo's GitHub Issues (`vsreddyh/Agento`, via the `gh` CLI). See `docs/agents/issue-tracker.md`.

### Triage labels

Five canonical triage roles, mapped onto the existing `P0`–`P3` / `area:*` / `size:*` vocabulary; `needs-decision` doubles as `needs-info`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` + `docs/adr/` at the repo root, created lazily. See `docs/agents/domain.md`.

## Gotchas

- `init` copies `.env.example` → `.env` (single root file) when none exists, then
  tells you to EDIT it — placeholder tokens/URIs won't work until you do.
- `make setup` in docker/ references `docker/.env.example` which doesn't exist;
  compose reads the ROOT `.env` via `--env-file "$REPO/.env"` (there is no
  `env_file:` directive). `make` targets wrap compose in `docker/`.
- A leftover `hermes-gateway` systemd unit is best-effort stopped by `stop`;
  it is inert on a host that never had one.
- Build the MCP binaries before launching T3/opencode: `./scripts/build-mcps.sh`
  writes `bin/<server>`, and each `opencode.json` entry runs
  `./scripts/mcp-run.sh <server>`, which resolves the checkout from its own
  path (the repo root must still be the cwd so `opencode.json` is discovered).
  The servers' configuration comes from the root `.env`, not from T3's own
  environment: T3 is a systemd unit with an empty env (`WorkingDirectory=%h`, no
  `EnvironmentFile`), so a `{env:VAR}` in `opencode.json` expanded to `""` and
  the six Go servers of the time (five since #584 TEMP-REMOVEd ∃-Mail)
  exited with "MONGODB_URI is not set" (workspace-mcp
  reported its Google credentials unset). That is the bug the launchers fixed:
  they fill from `.env` when the environment has no value, so an empty `{env:}`
  no longer stops a covered key — which is exactly why `{env:}` stays banned
  rather than merely broken: for a key no launcher covers, empty is
  indistinguishable from unset, so a required key fails loudly and an optional
  one silently takes its default. Read the launchers, not the unit, when a
  server claims its config is missing. A variable T3 did inherit still passes through
  the launchers, and for `fill` it wins over `.env`.
  The Gmail server needs its own
  one-time install: `./scripts/build-workspace-mcp.sh` (init runs it) writes
  `.workspace-mcp/venv`; `scripts/workspace-mcp.sh` then refuses to start until
  `GOOGLE_OAUTH_CLIENT_ID`/`GOOGLE_OAUTH_CLIENT_SECRET` and `USER_GOOGLE_EMAIL`
  are set in `.env` or exported in the environment (the launcher reads the file
  itself, like `mcp-run.sh` does for the two Mongo variables, and an exported
  value wins).
- Rebuilding is not part of a pull or a restart: `bin/` is git-ignored and only
  `./scripts/build-mcps.sh` writes it, while T3 re-execs whatever is already
  there. `scripts/mcp-run.sh` now refuses a `bin/<server>` binary older than the
  sources that server builds on — non-test files under `cmd/<server>`, its own
  `internal/<store>` package, and the shared `internal/*` libs it actually
  imports (exact per-server mapping in the launcher, pinned by
  `TestMCPWatchSetsMatchGoDeps` so a new import without a mapping update fails
  CI instead of serving stale tools), plus `go.mod`/`go.sum` and a git HEAD
  check with the same test exclusion, so deletion-only commits trip it too
  (merge-brought deletions included via `-m --full-history`, since default
  simplification prunes merges TREESAME to one parent) —
  instead of serving the old tool list (#557); rebuild after every merge
  touching those paths, then restart T3 — restarting the
  compose stack cannot help, there is no MCP container.
- The Google Workspace entry is deliberately narrow: `gmail:organize` scopes
  (readonly + labels + modify) and only the two label-modification tools as
  writes — no send, draft, filter-management, label-management or
  permanent-delete surface is registered. Filters and permanent delete are
  unreachable through missing scopes; send, draft and label management rest on
  `--disabled-tools` alone (`gmail.modify` is accepted for
  `users.messages.send`/`users.drafts.create`, and `gmail.labels` comes with
  `organize`) — so never drop an entry there without a new ADR. Both write
  tools prompt. `opencode mcp list` reflects the RUNNING T3 process, so
  reload the MCP servers (or restart T3) after editing those `.env` keys — a
  launcher reads `.env` once, when it spawns, and a stale listing keeps showing
  the old state.
- Remote MongoDB is never touched by `clean`. Creds live only in git-ignored `.env`.
- Dev isolation = point `MONGODB_URI`/`MONGODB_DB` at a separate throwaway Atlas database — there is no local MongoDB service. The mechanism differs: an **exported** value wins for the MCP launchers (`load_root_env_fill`), while `./scripts/hermes.sh` (compose) and `./scripts/retention.sh`/`./scripts/sysmon.sh` use `load_root_env`, where `.env` wins — see documentation.md → "Development Mode Isolation".
