# Changelog

Human-written release notes. The `## [x.y.z]` section for the version in
`android/agento/VERSION` becomes the GitHub Release body (and the in-app
updater text) — the release PR that bumps `VERSION` must add or update its
entry here, or the release job fails. Feature/fix/docs PRs never add a
version section; they leave the current one intact.

Entries before 3.12.1 are partial (the changelog was introduced in 3.12.1);
see GitHub Releases for older notes.

## [11.3.0]
- **Money: future-dated transactions are blocked (#666).** Logging a
  transaction dated after today, or editing one onto a future date, now
  fails on the server, and the app's log sheet shows the date field with
  the red-border field error instead of saving. An edit that leaves the
  existing date untouched stays valid; rows already stored with a future
  date keep working and keep rendering.

## [11.2.1]
- **Settings → Wake up device: the button no longer stays on "Sleep" after
  the laptop suspends.** The section now re-reads the laptop's state every
  15 seconds while it is on screen (and drops the last answer if a read
  fails, showing Retry instead of a stale state), so a laptop that suspends
  while the screen is open flips the button to "Wake up" 60–75 seconds after
  its last heartbeat instead of offering "Sleep" indefinitely.

## [11.2.0]
- **Settings → Wake up device: wake or sleep the laptop from the phone
  (#678).** One button that follows the laptop's reported state: **Wake up**
  queues a wake for the ESP32 on the home LAN when the laptop is inactive,
  and **Sleep** suspends an active laptop so it can be woken later. The
  state comes from the laptop agent's heartbeat through the relay, and the
  commands go through the server you already configured, so there is
  nothing new to set up. Sleep keeps the USB Ethernet adapter powered so
  the magic packet still reaches it (a full power-off usually cannot);
  after a command the screen waits for the state to actually flip instead
  of trusting a stale answer.

## [11.1.0]
- **Health sync heals its own gaps, and warns you when the watch stalls
  (#672).** Every routine sync — after the one-time 30-day backfill — now
  re-reads the last three days instead of only
  today, so a watch app that flushes late — MI Fitness does, by a day or
  two — lands in a later run instead of being skipped forever. Days are read
  on IST calendar days, matching how the server stores them; steps taken
  before 05:30 IST used to be filed under the previous day.
- **"Watch data" line and a once-a-day stall nudge.** Health and Settings →
  Health sync now show how old the newest step reading is, and once it is
  past 12 hours you get one notification per day telling you to open MI
  Fitness — with all Health Connect permissions granted, a server
  configured, the schedule active and Health Connect answering, even if
  the server upload failed or the network is down; it stays silent when
  Settings → Connection needs fixing first (unconfigured server, wrong
  password or answerable URL, paused schedule) — an unreachable host
  still nudges like a dead server. A silent pipeline no longer looks like a quiet day. The
  nudge covers the last 3 days of catch-up: a stall that outlasts the
  rolling window still leaves its oldest days missing.
- **Settings → Health sync: Background reliability.** Shows whether Agento
  is battery-optimized (so the hourly sync can be deferred) and opens the
  system list to exempt it. MI Fitness needs the same exemption from
  Xiaomi's own battery settings.

## [11.0.0]
- **Reminders: no more noisy alerts.**
  Posted notifications no longer carry the "inexact alarm" warning — the
  exact-alarm grant state lives in Settings (Task reminders toggle sub and
  hint), not in every alert. A reminder whose task can't be fetched (server
  unreachable) posts nothing at all instead of a "couldn't load details"
  alert; the point re-arms for a retry (best-effort — a successful
  refresh supersedes it with the current Due/Overdue schedule).
- **Money: note required on every transaction write (#664). BREAKING.**
  `log_transaction` rejects a missing or blank note for all three types
  (expense, income, transfer), and `edit_transaction` rejects clearing the
  note to blank — an edit that leaves the note untouched stays valid. The
  note is the row's human-readable identity; existing untitled rows keep
  working. Old clients that log without a note now get a 422.

## [10.0.0]
- **Money accounts no longer have a type (#662). BREAKING.**
  Name, balance and archived state only — the cash/bank/card/wallet/other
  field is deleted from storage on boot, and a type-only edit is now a 422.
  Transaction types are unchanged.

## [9.22.0]
- **Releases now ship from a version tag, in per-ABI APKs (#659).**
  Merging to `main` only runs tests and lint; pushing `agento-v<version>`
  cuts the GitHub Release, so nothing reaches users until you say so. Each
  release carries an APK per ABI (arm64-v8a, armeabi-v7a, x86_64, x86) plus
  a universal fallback, and **Check for updates** now downloads the build
  for your phone's architecture (falling back to the universal APK) instead
  of the all-in-one file. The universal build is also published under the
  old `agento-<version>-release.apk` name, so installs from 9.21.x and
  earlier can still update.

## [9.21.9]
- **Home: scrollable charts now say they scroll (#652).**
  The 30-day spend and 7-day completions charts keep their swipeable
  columns, but now open on the newest bars with an edge fade hinting at
  more bars in that direction (the hint hides once an edge is reached),
  instead of reading as a truncated chart.

## [9.21.8]
- **Home: weight trend no longer blank for non-daily weigh-ins (#651).**
  Gaps still break the line (one series per contiguous run), but every
  entry now draws a dot — previously a lone weigh-in with rest days on
  both sides rendered as nothing, so anyone not weighing in on
  back-to-back days saw an empty chart.

## [9.21.7]
- **Attempted fix for every dialog crashing on open (#650, awaiting confirmation).**
  Opening any dialog (Projects new/edit/delete, Money log/edit/budgets/
  categories, Tasks, Task Manager, Storage) killed the process, because
  `OverlayDialog` installs a back handler needing a
  `NavigationEventDispatcherOwner` that `activity-compose` 1.9.3 never
  installed. This build bumps activity to 1.12.4 (which provides the
  owner, with an enforced >= 1.12 floor), aligns lifecycle to 2.9.4, and
  provides the activity's owner explicitly at the composition root.
  Please update and check the dialogs open — if any still crash, report
  it on #650 rather than treating this as closed.

## [9.21.6]
- **Health: one error surface per incident for a failed sync.** A failed sync
  used to render the same "Server had a problem" twice — a top card with
  Retry plus a second card nested inside the Sync card with no way to act.
  While the summary card reports that same incident, the nested copy is now
  suppressed (a different incident stays visible — its Details prescribe a
  different fix), and the nested card, when shown, carries a Retry that
  re-runs the sync while idle (same gate as Sync now). A successful reload also clears the recorded failure for the
  incident that just recovered, so it no longer goes stale next to fresh
  cards; anything else — a sync-only failure, a different incident,
  provider-side text — stays until the next sync overwrites it.

## [9.21.5]
- **Task Manager: rapid triage no longer resurrects rows.** Completing a task
  starts a silent refetch, and a second action (complete, skip, delete, reopen
  or edit) taken while it was still in flight could be undone when that page
  landed: the page had been read before the second action reached the server,
  so it still listed the row — and once the row's exit animation had finished
  there was nothing left on screen to carry. It flickered back onto the list,
  then left again. The list now stamps every mutation as its response lands and
  discards a page that went out before one landed, refetching instead; rows
  whose request is still in flight keep their local version, so a page read
  mid-mutation cannot undo that either.

## [9.21.4]
- **Core fix: the stripped Room constructor is kept.** Device logcat on
  9.21.0 names the launch crash: R8 strips the no-arg constructor of the
  generated `WorkDatabase_Impl`, which WorkManager builds reflectively
  during startup init — before `Application.onCreate`, so the app dies
  before our code runs (`NoSuchMethodException
  androidx.work.impl.WorkDatabase_Impl.<init>` via
  `WorkManagerInitializer`). `proguard-rules.pro` now keeps `<init>()` on
  every `RoomDatabase`; full shrinking (code + resources) is back behind
  that rule, so the APK should return to ~6 MB. Verify on device: install,
  launch, confirm it opens.

## [9.21.3]
- **Back to a build that opens: shrinking off again.** 9.21.2 turned code
  shrinking back on alone and still closes on launch, so the bisect is
  decided — code shrinking (R8 tree-shaking/obfuscation) alone reproduces
  it; resource shrinking was not needed to reproduce (and it is inert with
  minify off, so that half was never tested on its own). Both stay off here, so the APK returns to
  ~59 MB until the stripped class is pinned with a keep rule. To name it:
  install 9.21.2 once, capture `adb logcat -d -v brief | grep -i -A 30 FATAL >
  stack.txt` at the crash, and retrace with the published 9.21.2 mapping —
  `java -cp r8.jar com.android.tools.r8.retrace.Retrace mapping.txt
  stack.txt` (r8.jar from the Gradle cache). The keep-rule fix is the
  follow-up, not this build.

## [9.21.2]
- **Size back: code shrinking returns.** 9.21.1 turned shrinking off and the
  app opens again, which pinned the launch crash on shrinking — but not on
  which half of it. This build turns R8 code shrinking (and obfuscation) back
  on alone, resource shrinking still off. Code shrinking is the half expected
  to carry most of the 5.8 MB → 59 MB jump that turning both off produced, so
  expect well below 59 MB and above 5.8 MB, since unused resources stay
  packaged. If it still closes on launch, code shrinking was the culprit:
  capture the trace with `adb logcat -d -v brief | grep -i -A 30 FATAL > stack.txt`,
  then retrace it with the uploaded mapping or the frames stay obfuscated —
  `java -cp r8.jar com.android.tools.r8.retrace.Retrace mapping.txt stack.txt`,
  with r8.jar from the Gradle cache. If it opens, the next build keeps code
  shrinking and re-adds resource shrinking; if it does not, the next build
  turns code shrinking back off.

## [9.21.1]
- **Hotfix attempt: release builds may open again.** 9.14.1+ closed on
  launch with zero Kotlin source changes across the boundary (AGP 8→9, R8,
  Compose 1.7→1.12 jump) — release-only shrinking is the prime suspect,
  so it is off in this build. If the app still closes on launch, that
  result itself narrows it (shrinking eliminated) — report it with a
  logcat if you can (`adb logcat -d -v brief | grep -i -A 30 FATAL`).

## [9.21.0]
- **Home landing (#632).** The app opens on a new Home destination:
  summary cards per area with links into each section, plus charts fully
  derived client-side from existing endpoints — 30-day spend, weight
  trend, 7-day completions. Deep-links still land directly.

## [9.20.0]
- **Health page lands (#632).** A new Health destination shows today at a
  glance over the Phase C endpoints: calories in/out, protein and fiber
  against targets (104–143 g protein, 14 g fiber per 1000 kcal), weight
  against the 65 kg target, sleep, workouts, and sync status with a manual
  trigger. Missing data reads as not-logged, never zero.

## [9.19.0]
- **Money budgets go full client (#632).** Manage budgets from the Money
  screen: create per-category monthly limits, edit limits, delete with a
  dry-run preview of what governs the month afterwards. This completes the
  app Money section — transactions, accounts, categories and budgets are
  all client-manageable.

## [9.18.0]
- **Money categories go full client (#632).** Manage categories from the
  Money screen: create, rename everywhere, delete with a dry-run usage
  preview — the live delete moves referenced rows to a chosen target.
  `other` stays put as the blank fallback. Budgets arrive next.

## [9.17.0]
- **Money accounts go full client (#632).** Manage accounts from the Money
  screen: create with type and optional opening balance, rename/retype/
  reseed, archive and unarchive — over the Phase A account endpoints with
  the same validation as the agent path. Categories and budgets arrive next.

## [9.16.0]
- **Money transactions go full client (#632).** Log new transactions from either
  screen, tap a row to edit it, delete with a confirm step — all over the
  new write endpoints with the same validation as the agent path. Amounts
  type in rupees and convert to paise with no float in between; Save blocks
  the obvious client-side misses (the server still has the final say).
  Archived accounts stay selectable on old rows but never as a new
  destination. Account creation and the budget views arrive next.

## [9.15.6]
- **Medium-width rail goes HyperOS (#623).** The tablet/landscape rail is
  a Miuix `NavigationRail` (it owns its own scroll now). The modal and
  permanent drawers have no Miuix counterpart and stay Material, as does
  the hub badge slot for the day ∃-Mail returns. Verify the rail on a
  wide screen.

## [9.15.5]
- **Files go HyperOS (#623).** The tree rows, top bar and delete confirm
  are Miuix — folders press with the HyperOS sink effect, and the delete
  prompt is an overlay dialog inside the scaffold content. Same tree,
  same uploads/downloads/deletes — verify on device.

## [9.15.4]
- **Task Manager goes HyperOS (#623).** Both top bars, rows, swipe
  backdrops, headers and the detail sheet are Miuix; the add/edit and
  delete prompts are Miuix overlay dialogs (composed inside the scaffold
  content, where the popup host lives). The sheet's Delete buttons stay
  Material outlined-red — Miuix button tinting is unverified and the red
  carries meaning; the two dialog Deletes take the primary style like
  Save. Filter chips, text fields, pickers and the bottom-sheet container
  stay as they were; the sort menu stays M3, anchor restyled. Same list,
  same flows — verify swipe, bulk select, the sheet and both dialogs on
  device.

## [9.15.3]
- **Projects go HyperOS (#623).** Task cards, section headers and the swipe
  backdrop are Miuix, the add/edit and delete prompts are Miuix overlay
  dialogs, and the status picker is a `PrefsSpinner`. Text fields, swipe
  handling and drag-to-reorder stay as they were; the sort menu stays M3,
  anchor restyled. Same board,
  same gestures — new styling. The snooze line takes Miuix primary (the
  library has no tertiary); verify on device.

## [9.15.2]
- **Money goes HyperOS (#623).** Balances, totals and transaction rows are
  Miuix cards and text, account rows press with the HyperOS sink effect,
  and both top bars are Miuix (long account names now truncate in the
  Miuix bar instead of ellipsizing mid-title). Same figures, same order,
  same drill-in — new styling only. Verify totals and the older-rows
  paging on device.

## [9.15.1]
- **Settings go HyperOS (#623).** Settings hub rows are Miuix preference
  rows, all eight option menus are Miuix dropdown spinners, toggles are
  Miuix switches, and buttons/top bar/texts follow the Miuix theme (the
  text fields and radio/progress widgets stay Material until their turn).
  Same sections, same order, same copy — new styling. The hub rows lose
  their spoken "Open …" label until the library exposes one; verify on
  device.

## [9.15.0]
- **HyperOS look: Miuix design system lands (#623).** The app theme is now
  Miuix, tracking the same color source as before (wallpaper dynamic color
  on Android 12+, brand green below), and the shared components — empty
  states, settings cards, error cards, hint lines — are rebuilt on it.
  Settings rows, dialogs, top bars and the remaining screens migrate screen
  by screen next; the old Material widgets keep their exact colors
  underneath until then. Verify on device: same content, new styling.

## [9.14.1]
- **Modern Compose toolchain, no intentional UI change.** Kotlin 2.4.21,
  AGP 9.5.3, Gradle 9.6.0, compileSdk 37 and Compose 1.12.1 (markdown renderer
  0.46.0) replace the 2024-era stack, unblocking the Miuix (HyperOS) design
  system in the next release. No app source, storage or server-contract
  change — but the underlying Compose/M3 runtime is five minors newer, so
  behavior may differ in places; verify on device.

## [9.14.0]
- **Speech settings return under Notifications (#615).** Settings →
  Notifications gains a Speech card — voice picker, rate and pitch for
  reminder speech (restored from the #596 removal, now owned by
  Notifications instead of Behaviour). Customs apply at speak time;
  engine defaults apply when nothing is picked, and imported backups
  apply subject to the existing coercion.

## [9.13.0]
- **Task Manager drops toasts and the Select button (#603).** No toast
  popups anywhere in Task Manager — the list updating in place plus the
  spinning sync button is the feedback (except creates/duplicates that
  don't belong under the Done filter — switch filters to verify); failures revert
  and log with the failing item named. Invalid estimates keep Save
  disabled with the form's own hint. An edit conflict reloads silently
  and reopens the draft once the fresh rows land — stamped with the
  fresh revision, so typed input survives the reload and re-saves guard
  against the new server state (unless you've opened another editor in
  the meantime, in which case the conflicted draft is dropped with a
  log line, or the row was deleted elsewhere, in which case the save
  fails as unknown). Bulk Skip/Complete disable when nothing is actionable and stay icon buttons like
  Move/Duplicate; a stale move leaves the date dialog open. Long-press
  is the only way into multi-select (the top-bar Select button is
  gone), and deselecting the last row exits selection instead of
  leaving an empty bar.

## [9.12.1]
- **Connection drops the guidance hint (#598).** Settings →
  Connection no longer shows "Save the server above first, then test the
  connection" before the first probe — just the fields plus Test
  connection. The probe result line and failure `ErrorCard` are unchanged.

## [9.12.0]
- **About drops widget diagnostics and info tags (#597).** Settings →
  About is just the Version card now — no "Widget diagnostics" card
  (copy/save/clear report buttons, reminder-budget banner) and no info
  `HintLine`s (manual-check result, update-check status, update cadence).
  Check for updates, Download & install, the progress bar and release
  notes work as before; transient confirmations arrive as toasts, and
  failures — fresh or persisted from a background check — surface via
  `ErrorCard`.
  The diagnostics backend (`TaskWidget.diagnostics`/`buildReport`/
  `dumpLog`) stays in place.

## [9.11.0]
- **Speech section removed from settings (#596).** Settings → Behaviour
  no longer has a Speech card — no voice, rate, or pitch controls.
  Reminder speech runs on engine defaults, and imported backups with
  custom voice/rate/pitch stay harmless (still imported, never applied).

## [9.10.0]
- **Task refresh and widget refresh split onto independent schedules (#595).**
  Settings → Behaviour keeps a "Task refresh" card (reminders and snoozed
  projects) while Settings → Widget gains a "Widget refresh" card — each
  with its own interval picker and short description, no cadence or
  import-range hints. Changing one never touches the other.


## [9.9.0]
- **Widget section trimmed to one static entry (#592).** The section is
  now just "Widget": a single "Tasks" entry (custom title prefix kept
  when set, view appended past Open) plus Configure — no summary line,
  no per-widget list. Settings configures the lowest-numbered placement
  id, so Configure cannot retarget silently; extra widgets keep rendering
  with their saved settings.
- **Configure dialog cleaned up (#592).** Gone: the live preview and its
  size switch, the Title group and "Show the title" switch (the title is
  always on, falling back to the view name), and the density choice
  (always Comfortable). Row order options now describe what they do.
- **Due date and due time split (#592).** Two independent toggles (and
  two backed-up prefs, falling back to the old combined switch) replace
  the single due-date switch in the widget row and its tests.

## [9.8.0]
- **Sidebar gets an update check button (#591).** The drawer bottom (and
  the rail, icon-only with a dot) shows a sync button plus an
  "Update available :- x.y.z" line when a release pends. Tapping the
  line opens Settings → About; tapping the button re-checks and opens
  About whenever the check confirms a pending release. Launch checks run through the existing
  debounced path where due; the sidebar surfaces the last completed
  check and converges on resume or manual check.

## [9.7.5]
- **Settings hub drops the footer hint (#590).** The hub ends with the
  section rows; the Connection row's own status already says what needs
  doing.

## [9.7.4]
- **Settings hub drops the Open buttons (#589).** Each section row was
  already fully tappable — the trailing button duplicated it. The row
  keeps its Button role and "Open <section>" TalkBack action.

## [9.7.3]
- **Health sync cadence moves into Health sync (#588).** The interval
  picker, Wi-Fi-only switch and pause switch now sit next to the Sync
  card instead of in Settings → Behaviour, and the Sync subtitle is
  just the push line — no repeated cadence, no pointer elsewhere.

## [9.7.2]
- **Connection section drops its subtitle (#587).** Settings →
  Connection is now just the title plus the Server URL and Password
  fields.

## [9.7.1]
- **Widget compact tap opens the task (#586).** Tapping the next-task
  name or its due line now deep-links into that task's detail sheet,
  like notification taps and full-size widget rows do. A task that no
  longer exists lands on the plain list instead.

## [9.7.0]
- **∃-Mail temporarily removed (#584).** The Reports destination, its
  drawer/rail entries and unread badge, the `reports` MCP server entry,
  the `/api/reports*` routes and the reports retention pruning are all
  commented out with `#584` markers — restore is a revert, not a rewrite.
  Stored `reports` documents in Atlas are untouched; uploads of new
  reports have nowhere to file until the feature returns. Pre-update apps
  get 404 on the Reports screen and badge fetch until upgraded.

## [9.6.1]
- **Files top bar goes sync-style (#582).** The header is two actions:
  Upload (cloud icon, still disabled mid-upload) and Sync, which spins
  while folders load or an upload runs and rests idle otherwise. The
  linear progress bar is gone — the first load shows a centered spinner
  instead. (No Up button to remove: the #583 tree already replaced
  drill-down navigation with expand/collapse.)

## [9.6.0]
- **Files grows a tree with download + delete (#583).** The Files tab is
  now an indented tree: folders expand inline (one list per folder,
  cached), files show name + size with download and delete icon buttons.
  The old `Save` text button is gone — the system downloader owns the
  completion notice; tapping download toasts that it started. Deletes ask
  first, then refresh the parent folder.
  Server side, `DELETE /api/files/delete?path=<relative file>` removes
  one file (folders, escapes and missing rows are named refusals). Uploads
  now land at the exports root.

## [9.5.2]
- **Projects swipe directions swapped (#579).** Swipe left to edit, swipe
  right to delete — the delete swipe still asks first (*Delete project?*,
  then Undo), the edit swipe never moves the card, and neither gesture
  fires while a delete/restore is in flight.
- **Projects sync moves onto the sync button (#579).** Same treatment as
  Task Manager (#578): the top bar's Refresh becomes a shared spinning
  Sync icon (now in `UiKit`, used by both boards) that rotates while a
  load or a mutation is in flight. The linear progress bar is gone; a
  clean load shows no toast.

## [9.5.1]
- **Sync state moves onto the sync button (#578).** The top bar's Refresh
  becomes Sync: it rotates while any fetch or mutation write is in flight
  — bulk batches included — and rests idle otherwise. The thin linear
  progress bar is gone, and a clean fetch shows no toast: the list just
  updates in place and the "synced x ago" stamp moves on. Mutation result
  toasts (completed/duplicated/deleted) and the background-fetch failure
  toast are unchanged.

## [9.5.0]
- **Task rows swipe (#576).** Swipe right to skip an open task, swipe left
  to duplicate it — both settle straight back and reuse the sheet's own
  flows. Tap still opens the detail sheet and long-press still enters
  bulk-select; closed tasks offer no skip swipe.
- **Task rows shed the document glyph (#576).** The "Has details" icon is
  gone: the note is already the row's second line when there is no due line,
  and the rest is one tap away.
- **Detail sheet drops the status badge (#576).** No more "Open" /
  "Overdue" / "Skipped" / "Done" text beside the title — the Due line still
  highlights when overdue.

## [9.4.2]
- **Projects board gestures swapped.** Swipe right to edit, swipe left to
  delete — the swipe-left reveal stays gated by the *Delete project?* prompt,
  and neither gesture moves the card. Delete now sits on the trailing edge,
  where a destructive gesture is expected, with edit on the leading edge.

## [9.4.1]
- **Deleting a project asks first.** Swipe right on the Projects board now
  opens a **Delete project?** prompt instead of removing the row on the
  swipe: *Delete* removes it (Undo stays available in the snackbar) and
  *Cancel* settles the row back untouched, so a mis-swipe costs nothing.

## [9.4.0]
- **Money section (read-only).** New Money destination: per-account balances
  plus the active total, with tap-through to recent transactions per account.
  Amounts render from int64 paise; the app only reads (`GET
  /api/money/balances`, `GET /api/money/transactions` on `health-api`) —
  logging, edits and deletes stay on the agent side.
- **Money deletes are soft now.** `delete_transactions` flags rows instead
  of removing them; flagged rows vanish from every ledger read at once and a
  `restore_transactions` call brings one back inside 10 days, after which
  the `ttl_deleted_at` index removes it for good. Unflagged rows stay
  permanent.

## [9.3.1]
- Money has no retention window any more (rows are permanent unless deleted), so the `BehaviourSettings` inventory no longer lists one — comment-only, no behavior change.

## [9.3.0]
- **Task widget settings rework (#536).** The settings screen is rebuilt
  around categories — Title, Row content, Row style, Row order, List — and
  the preview above it reflects each switch as you flip it, with two stated
  exceptions: row order is captioned rather than previewed (the preview rows
  are fixed), and the Small preview ignores density, scrolling and the row
  cap, like the small layout on-device.
- **Row content is three independent switches.** *Due date and time*,
  *Repeat condition* and *Parallel marker* can be turned off one at a time,
  so a placement can show "Every 3 days" without the date and time — the
  behaviour the old single *Show due dates* switch had, now visible and
  separately choosable. A parallel marker is no longer glued to the date.
- **More list control.** Section headers can be turned off for one flat list,
  the non-scrolling list now takes 4, 6 or 8 rows (8 still the default), and
  the header's title and count line can each be hidden — the refresh button
  stays either way.
- Every setting is per placement, saved on Save, pruned when the placement is
  deleted and carried in Settings backup. Defaults reproduce the previous
  widget exactly, so existing placements render unchanged.

## [9.2.0]
- **Project snooze.** A Paused project now carries an optional snooze: pick a
  date **and** a time (both required, defaulting to 6 PM tomorrow), and the
  server wakes it back to **Ongoing** one minute before that moment, clearing
  the snooze. The board shows "Snoozed until …" on the card, the edit sheet can
  set, change or clear it, and a passed or half-filled time is rejected inline.
- **Server-owned, so every client agrees.** The wake-up runs in health-api,
  not on the phone: the agent (project-manager `snooze_at`) and any other client
  see the same transition, and nothing fires twice because a second device
  happened to be awake.
- **One notification when the snooze ends.** "Snooze ended — moved to Ongoing"
  lands on the same periodic worker that refreshes task reminders, on each
  device that had seen the project snoozed, with its own notification channel.

## [9.1.0]
- **Task widget rebuilt around the agenda (#532).** The home-screen widget
  now groups open tasks the way the Task Manager does — Overdue → Current →
  today's hours → Tomorrow → This week → Later → No due date — with a header
  per non-empty section and its count, Overdue in the error colour. Rows
  carry the same due · repeat · parallel line as the app, so a repeating
  task shows its condition, and that line survives turning due dates off.
- **Inline complete and skip, without opening the app.** On full-size
  surfaces the ring completes and a new skip button moves past a task;
  widgets built from direct items (Android 12+) and the non-scrolling
  plain-rows layout (any Android version) send both as broadcasts, so a tap
  no longer brings Agento to the foreground on its Task Manager tab
  (the old trampoline did). Only the scrolling collection on Android 11 and older
  keeps the invisible trampoline, where the shared collection template
  makes it unavoidable. The compact layout is display-only — title, count
  and next task; everything but refresh opens the Task Manager. A failed mutation now
  says so with a toast instead of looking like it worked, on both
  full-size paths.
- **Custom widget title.** Each placement can name itself from its settings
  (30 characters, blank means the view name), and the title is included in
  backups.
- **Size-aware layout.** A placement smaller than either full-size bound
  (narrower than three cells wide, i.e. under 180dp, or shorter than two
  rows tall, i.e. under 110dp) switches to a compact layout — title, count
  and the next task — and resizing re-renders immediately instead of
  waiting for the next refresh.

## [9.0.0]
- **BREAKING: Blocked status removed from the app board (#527).** The board
  has five sections — Ongoing → Testing → Paused → Todo → Done — and legacy
  `Blocked` rows render in `Paused` (`blocked` / `block` / `stuck` /
  `on hold` normalize to `Paused`). Server + Atlas migration still pending
  in #527: the API may still return stored `Blocked` rows until those land,
  so this entry claims app rendering only, not a server 422 yet.

## [8.1.0]
- **Projects board rework (#519).** Statuses are now collapsible sections
  (Ongoing → Testing → Blocked → Paused → Todo → Done) instead of a filter
  chip row, the three-dot menu and per-card status chip are gone, and the
  card is gesture-driven: swipe left to edit, swipe right to delete (with
  Undo), long press to drag a project into a new order inside its section.
  Manual order is the default sort and is stored server-side (`position`),
  so it syncs across devices and survives restarts; Name/Newest/Oldest stay
  read-only views and disable dragging. Two-column layouts keep swipe but
  not drag.

## [8.0.0]
- **Thin phone client: Chat and agent-management surfaces removed (#493).**
  The app is now Tasks/Projects, Task Manager, Files, ∃-Mail, Health Sync,
  reminders/widgets and Settings. Chat is gone outright (no replacement):
  the Chat screen, its threads, attachments, voice, notifications and model /
  effort pickers are deleted, along with the Skills, Tools, Connectors and
  Usage screens, the teach / memory / runs / approvals / questions dialogs
  and their APIs, live voice mode and the live widget, the task-instruction
  deep link, and the chat-only prefs and backup keys. Old backups still
  import (unknown chat-era keys are skipped); export now covers the current
  keys plus the stored tasks file. Notifications settings keep the system
  grant plus the reminder and update-notice switches in Behaviour.

## [7.0.0]
- **Cron/Scheduler surface removed (#491).** The Scheduler screen, its
  navigation destination, the background cron poll worker, the scheduler
  notification kind (toggle and backup entry), and the skill schedule /
  promote entry points are gone — the server deleted its cron worker in
  #490, so the app no longer polls, notifies, or schedules anything cron.
  Task reminders (AlarmManager) and the update check (WorkManager) are
  untouched.

## [6.4.0]
- **In-chat connector mentions (#441).** Typing `@` in the composer offers
  `@gmail` / `@calendar` rows; tapping one inserts the mention and the turn
  sends wire-verbatim for the agent (which holds the connector tools) to
  resolve — stored text untouched, `@<id>` rendering as a chip like
  `/skill:` commands. Any message carrying the server's dead-grant wording
  ("reconnect in Settings") renders a reconnect card that navigates to
  Settings → Connectors instead of ever asking for a password or token in
  chat.

## [6.3.0]
- **Connectors screen (#440).** New Settings → Connectors section with one row
  per connector (Gmail, Calendar): live status, the exact scopes a tap grants
  (`gmail.read`/`gmail.draft`, `calendar.read`/`calendar.draft`), a Connect
  button that opens the one-time Google consent URL in the browser, and a
  per-connector Disconnect. The app polls the list for ~2 minutes of wall
  clock total across rotations while a consent page is outstanding and
  resolves automatically when the row flips to connected ("Check again"
  covers slower consents — the server attempt lives 10 minutes); the
  dead-server verdict accumulates across rotations with the budget. A
  missing consent URL or connector row fails loudly like the list. A missing or empty
  `connectors` array fails loudly instead of reading as an empty list, and
  a failed refresh banners even over stale rows (healed by the next good
  list). Overlapping writers resolve by fetch sequence so stale results
  cannot plant over fresher rows; mutation taps guard synchronously so a
  same-frame double-tap cannot mint two consent attempts. Disconnect maps
  its row optimistically from the confirmed POST (advancing freshness past
  in-flight fetches so nothing stale reverts it) and toasts the action
  itself; the re-list heals the rest, banners only on a fresh failure.
  Expired rows surface the server's `reconnect` hint as a Reconnect prompt
  and offer Disconnect next to it, so revoking never requires re-consenting
  first; unconfigured servers read as "not set up". The app never sees
  code/verifier/token (server-only exchange), and disconnect stops future
  access without wiping already-fetched chat history.

## [6.2.4]
- **Voice input failures show errors (#432).** One-shot mic: an empty
  result now toasts "Didn't catch that — tap the mic to try again." (Error);
  an incomplete one toasts "Voice input didn't complete — tap the mic to
  try again." (Info — the recognizer reports its own errors as cancelled,
  so even a genuine Back-button cancel toasts: a silent CANCELED could be
  a recognizer error, unlike the camera/gallery pickers which stay
  silent). Live mode: when
  barge-in detection fails its bounded retry — or dies mid-session, which a
  watchdog promotes to the same flag — a persistent "Barge-in unavailable —
  end the live session and start a new one." line shows until detection
  recovers or the session ends, so tap-to-talk is distinguishable from a
  working detector that never triggered.

## [6.2.3]
- **Settings sidebar loses its duplicate subsections (#418).** The drawer
  and rail show one Settings entry that opens the hub; subsection rows are
  gone (the hub rows already navigate there). Subsection screens gain a
  back arrow returning to the hub.

## [6.2.2]
- **Reset values say so (#437).** A stored value that falls back to its
  default no longer does it silently: a corrupt or version-skewed Task
  Manager filter/sort toasts once per vintage naming what was stored and
  what it became (a clean read re-arms, so a re-corruption notifies
  again), each widget placement logs its view/density/sort reset (once per
  value per vintage — dedupe on the full stored value, display truncated;
  a fix re-arms the log, so a re-corruption notifies
  again) into Settings → About diagnostics alongside a per-key summary
  (cleared when the pref is fixed or the placement deleted, so
  diagnostics reflects current state, not history), and task rows whose
  numbers arrive mistyped (e.g.
  `estimated_minutes: "abc"`, a negative estimate clamped to 0,
  `"NaN"`/overflow/fractions no task can hold (blank strings report
  verbatim, never as empty) — negative repeat and
  revision clamp likewise) keep
  showing with the reset value while the list carries a hint counting
  rows (the per-field detail reads as a sample, not a second total);
  single-row reads (`get`/`create`/`update`/`reopen`/`complete`/`skip`/
  `batch`) join both channels under a bounded hash of their row id
  instead of riding the log only; a list page evicts the single entries
  of the rows it contains, so the two never disagree (the single
  namespace is global — any containing page subsumes the entry, so a
  clean page from one screen clears a single entry another surface
  wrote); and a 404 naming
  the row evicts it on every verb (already-gone included), not just
  `get` — batch matches the quoted, server-truncated id, and only on a
  uniquely-echoed row, so one gone row can never evict a live sibling
  (a gone row sharing its echo with a live sibling instead keeps its
  entry — no list page will ever contain a deleted row — until a
  single-verb 404, a delete, or process restart clears it).
  the key, the raw value and what it became ride both the log and
  the diagnostics summary — per fetch source and state, so one screen's
  fetch can neither clobber nor clear another's per-fetch entry (each surface that
  switches states — manager per landed load, widget factory per settled
  bind in its own per-placement namespace — prunes its own stale ones;
  failed/empty binds and preview binds prune nothing; deleting a widget
  drops that placement's factory entries, deleting the last one drops
  the push entries too (counted through the provider-filtered list, so
  a foreign id on the affected launcher cannot pin them), and turning
  reminders off drops theirs) — the
  log and the page carry the same capped sample while the diagnostics
  record keeps every row (the About line shows the first 500 chars, so
  very large pages reconcile by count, not by full text), so the hint
  points at a sample of the on-screen detail.
  Defaults themselves are unchanged — only the
  rewriting is now visible.

## [6.2.1]
- **Inexact alarms say so (#436).** The Due-time reminders toggle no
  longer reads exact when the exact-alarm grant is missing: its own
  sub-line carries a persistent "Inexact — reminders may be late" badge
  (on or off), with a hint explaining the inexact mode until the grant
  is allowed in system settings. Each inexactly-armed reminder carries
  the short badge collapsed and the long inexact notice as the last
  expanded-view line, so a late fire traces to its cause in-app instead
  of reading as an app bug. The badge records what was actually armed (including the
  SecurityException-fallback arm), not a re-read at fire time — except
  alarms armed before the flag existed, which fall back to the live grant
  until re-armed (one-shots on the next refresh; an already-armed overdue
  nag when it fires and re-arms its own cadence).

## [6.2.0]
- **Stale and failed data says so (#435).** The task widget badges cached
  rows after a failed fetch ("12 open · updated 09:14 — refresh failed", with
  the date when the fetch is older than today; timeless "refresh failed —
  showing saved tasks" when the stamp itself is missing) instead of
  presenting yesterday's tasks as live. A thread-file write failure (disk
  full, OOM) now banners the conversation sheet with
  "Conversations couldn't be saved — storage may be full." and toasts once,
  because memory is ahead of disk and the next launch would silently show
  the older conversation. The flag survives restarts via a synchronously
  committed prefs marker cleared by the next landed save (a disk-full marker
  targets the same full disk, so that path stays best-effort and re-reports
  on the next failed save), so the next launch banners and toasts too; a
  task instruction whose save fails posts an "Instruction not saved" card
  (gated on the failure kind, never the muted success kind; branched on
  that save's own result, not the tab-global flag a concurrent persist can
  flip; keyed per thread, so two failed forwards never collapse into one
  card) instead of a "saved" card that deep-links a thread that was never
  persisted. A successful backup import clears the failure state, so a
  restore never launches into a stale banner. The restart-seeded banner
  names the loss ("was lost on restart") instead of claiming memory-only
  messages that died with the process — and "seeded" means the
  restart-surviving marker alone, so a same-process failure still reads
  as memory-only with its turn intact. Health sync on a device
  without Health Connect reports "Health Connect unavailable on this
  device" ("needs an update" when the SDK says so, like the settings card;
  "isn't responding — try again" for a transient client failure, where the
  settings section offers the same retry instead of a useless permission
  grant, the card headline reads "isn't responding" instead of "ready",
  and the card's permission line reads unknown rather than
  "not granted") instead of "permissions not granted", and never posts an empty
  day that reads as no data. The settings Health card's update branch was
  dead code behind the availability check; all three surfaces lead with
  the update state now.

## [6.1.0]
- **Reminder speech failures are loud now (#434).** Every spoken alert the
  engine drops says so: a toast plus a companion "Spoken alert couldn't
  play" notice next to the reminder (auto-cancel, like the reminder
  itself), instead of Log-only silence that was indistinguishable from
  success. That covers a dead engine, a rejected or interrupted utterance,
  a timeout, and a queue overflow — and a stored voice the engine no
  longer offers still speaks, but says it fell back to the default voice.
  (DND/silent stays visual-only by design, and a notice for an engine
  failure that later recovers is retracted when the queued speech plays.)
  Notices clear when that reminder point fires again, when the task goes
  away or reschedules, or on successful Complete/Skip (a failed tap keeps
  both, like the reminder itself); otherwise swipe them away like the
  reminder itself. Queued speech purges with the task too: completing it
  drops its unplayed utterances (stopping a playing one) instead of
  speaking a done task or resurrecting its failure notice —
  and that covers the in-app Complete/Skip/Delete/Edit paths, not just
  notification taps (an edit/move also clears failure notices, which
  describe the pre-edit schedule). Turning reminders off purges the whole
  speech queue (stopping playback too) so nothing queued can outlive the
  toggle; failures racing the toggle stay Log-only instead of toasting.
  Failure notices retract by enumerating live failure tags, so terminal
  failures (reported after their queue item is gone) also clear on
  disable or task-drop — including pre-death ones, since tags outlive
  the process that posted them. Speech queued before DND flipped drops silently
  at dequeue, audio playing when DND flips is stopped by a ringer-mode
  listener, and the stored-voice check runs after the toggle re-check —
  extending the visual-only rule past the enqueue gate on all three sides.
  The toggle is honored at both ends of every fetch: an alarm firing into
  a disable drops silently (no visual, no nag re-arm), and a refresh
  overtaken by one never arms over the wiped set. The toggle is honored
  at both ends of every fetch and before every side effect: an alarm
  firing into a disable drops silently (no visual, no nag re-arm — the
  re-arm is decided early but acted on only under a live toggle), a
  refresh overtaken by one never arms, and an imported toggle reconciles
  through the same refresh/cancel paths instead of writing the pref raw.
  Bulk updates purge on value diffs, not key presence, so same-value
  rewrites keep live speech like no-op single edits. Failure reports carry
  the drop generations stamped at enqueue, so a task-drop or disable
  landing between capture and post swallows the report instead of
  resurrecting a cancelled tag — including across a quick re-enable.
  pump() re-checks utterance liveness right before speaking (a drop
  inside the slow voice block retracts the point's notice too), not just
  at dequeue. In-app edits purge only when speech/schedule fields moved
  (description/repeat-only saves keep live speech, like the background
  diff), bulk updates gate on the same wire keys, and lead changes purge
  only BeforeStart points (only that text names the lead) — while a
  reschedule riding a lead change still purges fully. Drop generations
  ride per point, so a kind-scoped drop never swallows another kind's
  concurrent failure; a DND dequeue drop retracts the point's notice
  like the receiver does.
  Stopping speech always clears its flags and advances the queue (a
  callback-less stop must not wedge it). A refresh that cancels a task's
  last triggers purges its posted visuals, failure notices and queued
  speech too — but only for tasks with no live bid left (a lingering
  fired key or a budget cut keeps its task live). That purge runs only on
  a complete page: past the server cap "no bids" means "unseen", so a
  truncated page skips it rather than risk yanking live alerts. A
  background reschedule diffs the last-seen schedule (due, estimate,
  spoken name) and purges speech and failure notices like an in-app edit
  (posted visuals stay — the task is live); the diff only ever matches
  ids on the page, so truncated pages purge reschedules too and only skip
  storing the partial snapshot. In-app edits purge only when
  speech/schedule fields moved (description/repeat-only saves keep live
  speech, like the background diff), and lead changes purge only
  BeforeStart points (only that text names the lead). When the device language isn't available in the engine,
  the alert is skipped with an error rather than spoken in US English. The
  voice picker tells a dead engine ("isn't answering — Reload retries it")
  apart from one that genuinely offers no voices. Chat read-aloud is
  unchanged (it leaves with Chat to T3).

## [6.0.0]
- **Every legacy fallback is gone (#433).** One canonical key per setting,
  one endpoint per action, one envelope shape — and anything still on a
  retired contract fails loudly with the fix in the message instead of
  being silently bridged:
  - **Server config:** only `server_base_url` + `app_password` are read, by
    one resolver shared by every client (chat, tasks, runs, jobs, memory,
    projects, reports, storage, teach, approvals, inventory, sync). The
    retired `server_url`/`api_base_url`/`auth_token` keys are no longer read
    or backed up, and the app says "Server URL not configured — re-enter it
    in Settings → Connection" instead of quietly talking to a stale server
    with the wrong credential. A config that only ever held those keys
    re-enters once.
  - **Chat settings:** the retired `provider_god`/`model_god`/`effort_god*`
    fallbacks are no longer read; a pre-#289 install re-picks its
    provider/model/effort once.
  - **Gateway shapes:** task and job lists accept only the canonical
    `tasks`/`jobs` arrays (no `data`/`items`), task rows accept only `id`
    (no `_id`), and the Scheduler pauses/resumes through the canonical POST
    actions only (no `PATCH {paused}` downgrade). An older gateway fails
    loudly instead of reading as an empty list or being driven through a
    different contract: lists and details throw "Update the server", while
    pause/resume surfaces its HTTP 404 (unknown action route on the old
    gateway — and unknown job id on any gateway — so the status, not the
    shape string, is the signal there). Job rows that still carry a
    retired alias (`job_id`, `cron`, `enabled`/`state`/`status`, `deliver`,
    `lastRun`/`nextRun`) are counted as unparseable rather than rendered as
    a blank-but-healthy row.
  - **Projects and reports:** project lists accept only the `projects`
    envelope and rows only `id`; the report list accepts only `reports`
    and details only `id` (reports get a canonical `id` from health-api —
    the `_id` read fallback is gone). A retired `_id`-only row throws
    with "Update the server" instead of rendering as an empty board or
    inbox; corrupt rows are skipped and counted. Toolsets/skills/session
    lists accept only their canonical shape (bare array or the named
    wrapper, no `data`/`items`) and likewise fail with "Update the
    server". Session totals require the wrapped `{"session":{...}}`
    shape.
  - **Tools inventory:** MCP servers come only from the gateway's explicit
    toolset rows; the derived `mcp__<server>__*` fallback is removed.

## [5.18.3]
- **Failed reminder fetches never look healthy (#431).** When the task
  lookup behind an alarm fails, the notification still fires on cadence
  (a missed alarm is worse than an ugly one) but its title reads
  "Task due — couldn't load details" and the expanded view carries a
  "Task details couldn't be loaded" line — instead of the clean generic
  title that was indistinguishable from a healthy reminder. A gone task
  (null on success) still cancels silently; a blank-titled task still
  falls back to the plain default.

## [5.18.2]
- **Gateway failures surface instead of reading as empty (#430).**
  A failed model-catalog fetch leaves the picker and Settings → Server
  in a sticky error state with retry — the offline list is no longer
  shown masquerading as live data, and dismissing the error cannot fall
  through to a clean-empty read. Task, job, and catalog rows the server
  sent but the app cannot parse are counted: the task/scheduler screens
  and the model picker show their counts ("N tasks/jobs/providers ...",
  an error when every row drops) while the screenless readers (widget,
  reminders) log the drops to the Settings → About diagnostics —
  instead of silently shrinking the list. A response with none of the
  known list envelopes fails with a visible error instead of reading as
  "no tasks"/"no scheduled jobs".

## [5.18.1]
- **Updater never installs a non-release APK (#429).** The release-asset
  fallback is gone: when a release carries no `release` APK, the check
  fails loudly with the existing "no APK asset" error (shown on the App
  updates button/screen) instead of silently installing whatever APK
  happened to be attached.

## [5.18.0]
- **∃-Mail inbox: agents file reports, you read them (#365).** New inbox
  screen (drawer) listing agent-filed markdown reports newest-first, with
  unread badge, open-marks-read, star toggle, and delete-with-confirm.
  Bodies render markdown natively; inline/block LaTeX math is compiled on
  the server and displayed offline via a vendored KaTeX stylesheet — the app
  ships no math compiler. Read + unstarred reports are pruned after 7 days
  (unread/starred never); there are no compose/reply/send paths.

## [5.17.3]
- **Approval-gate comments describe the in-process gate (ADR-0011).** No
  behaviour change: the approvals API said an audit row was a "proxied"
  call, degraded meant the gateway and "the relay" held different stores,
  and approving let "the relay" forward the call. Stage 2 folded the gate
  into each server, so the comments now say gated, servers, and the gate.

## [5.17.2]
- **The slash menu stops promising what it cannot send (#395, #396,
  #390, #391, #394, #397, #392, #393, #411).** `/SKILL:notes` and
  `/skill:na!me` are plain text to the send path, so the picker now closes
  on both — and on any token carrying characters outside the command
  alphabet — instead of offering a row that would never chip. A failure
  with no cached list says so honestly instead of promising a cached list
  over zero rows; a refresh over a cached list shows its progress bar; the
  row area is height-capped and scrolls, so a full inventory cannot push
  the composer off a small screen; offline, a failed fetch is reused for
  ten seconds rather than refired on every keystroke; and the resend paths
  (retry, regenerate, continue, replace, fork, park) reset the picker along
  with the text they rewrite.
- **Reminder actions either complete or say why (#384, #385, #386, #387).**
  Complete and Skip share one mutation path, the task id is read before the
  broadcast is held, and the wait drops to 12 s — inside the wake lock the
  system actually grants — with a warning logged when it runs out instead
  of failing silently. A tap carrying no task id does nothing,
  deliberately: a corrupt notification must not open the app.
- **Adopting a reply that finished while the app was closed is stricter
  (#400, #401, #402, #403, #404).** The run fetched by id must be the run
  that matched, a failed detail fetch is logged instead of vanishing, the
  live re-check goes through the same match helper as the selection, and
  the "detail carries the full reply" assumption is written down where the
  next reader will find it.
- **Quieter, more honest chrome (#382, #383, #388, #389, #398, #399, #405, #406,
  #407, #408, #409).** The update-available nudge moves to a quiet
  channel for new installs — no sound, no heads-up — while an existing
  channel is left exactly as it is. An ask_user dialog with no question text is
  cancelled server-side instead of carding a generic line, and the
  empty-answer error now uses plain language instead of naming the
  internal cancel field the gateway speaks on the wire.
  The chat and question clients now resolve the server URL and password
  through one rule rather than two. Comment-only cleanups pin the
  intentional single-key effect in App updates, the update poll's re-arm
  asymmetry at boot, and the widget's tap contract.
- **Known one-release skew (#410):** alerts posted by 5.14.0 carry a Skip
  action for the since-removed skip screen, so tapping one before the next
  alarm reposts it does nothing. The repost heals it; Complete taps from
  that build still work.

## [5.17.1]
- **A reply that finished while the app was closed is adopted, not lost
  (#374).** Opening a thread whose last message is an unanswered user turn
  now checks the conversation's runs: a still-live run reattaches as
  before, a finished run appends its stored answer (with usage) instead of
  leaving the thread dangling, and a failed/cancelled/interrupted run
  labels the tail with its outcome rather than a fabricated reply. No
  duplicate turn is ever sent; reopening twice cannot append twice.

## [5.17.0]
- **The agent can ask you a question mid-turn (#373).** A new `ask_user`
  tool lets the model ask something it cannot decide itself; the question
  appears as an inline card above the composer (one button per option, or
  a free-text field plus Send, plus Cancel) and the turn waits for the
  answer. The card survives an app restart (the gateway holds the pending
  question and re-emits it on reattach), a failure to send restores the
  card with a retry, and scheduler fires never block on a human — an
  unattended question fails the tool fast instead.

## [5.16.0]
- **Chat composer: type `/` to invoke a skill (#372).** A picker lists
  the profile's Pi-loaded skills (name + description, filtered as you
  type); tapping one inserts `/skill:<name> ` with the cursor at the end.
  Taught drafts Pi never loaded are excluded. Sent skill turns render as
  a `skill: <name>` chip plus the argument text — the stored text stays
  byte-identical, so retry/queue/fork/regenerate resend verbatim.

## [5.15.1]
- **Task widget taps follow one contract (#370).** Ring completes inline,
  a row opens its detail sheet, and everything else — background, title,
  count, view label, empty line — opens the Task Manager. Two gaps are
  closed: the plain-rows title opened widget settings and the view label
  cycled the view (now both open Task Manager; settings live in
  Settings → Home-screen widget), and the scrollable title/count/empty
  line relied on body-tap inheritance some launchers don't propagate
  (now explicit handlers). The wiring table is unit-pinned, so the
  contract survives without an on-device tap-through.

## [5.15.0]
- **Task widget: rows can match the Task Manager's order (#369).** Each
  placement gains a Row order setting (Server order, Start time, Name,
  Newest, Estimate) — the non-Server orders are the Task Manager's own
  sort, so the two can never disagree about what "Name" means. Server
  order stays the default, the setting lives per placement (system
  configure screen and Settings → Home-screen widget, whose summary now
  names a non-default order), and it rides the backup like the other
  display keys.

## [5.14.1]
- **Tapping Completed on a reminder no longer opens the app (#368).**
  The notification actions were activity trampolines, which Android 12+
  brings to the foreground even when translucent. Both actions (and Skip,
  which shared the shape) now go straight to a background receiver with
  the same success semantics — alerts dismiss, widget and alarms refresh,
  and an offline tap keeps the reminder. The widget rows keep their
  trampoline; the now-unused skip trampoline is removed.

## [5.14.0]
- **App updates check themselves now (#366).** Tapping Check for updates
  still works, but Agento also checks once on startup (at most every 6
  hours) and on a configurable schedule (hourly to weekly, daily by
  default, or off). Cadence, the startup check and an opt-in per-release
  notification live in Settings → Behaviour. Checking never downloads
  anything — install stays a tap in Settings → About.

## [5.13.2]
- **Chat header: the title reads again (#354).** The bar carried seven
  action icons, so Material 3 measured the actions first and the title got
  what was left — "Chat" clipped to "C" with "…" where the model name
  belongs. Model, Conversations, Auto-read and New stay on the bar; Runs,
  Approvals and Memory move behind a labelled "More" overflow whose badge
  sums both pending counts, so a held approval is never invisible. The
  title and model lines ellipsize instead of clipping mid-glyph.

## [5.13.1]
- **Reasoning effort: the picker and the first turn agree again (#360,
  #361).** Every DeepSeek V4 row was re-measured against Pi with the model
  applied and each provider copy: `deepseek-v4.1-flash` offers low/high/max
  (the old row also offered none and xhigh, both refused by the server),
  `deepseek-v4-flash` and `deepseek-v4-flash-vision` offer low/high/max, and
  `deepseek-v4-pro` offers high/max. Where the two provider copies disagree
  (`opencode-go` additionally allows off on three of them), the picker lists
  only the levels both accept, because a row is keyed on the model alone;
  the dead `deepseek-flash` row named no live model and is gone. Separately,
  a tab with no saved effort no longer sends a request without
  `model_options`: the unset pick, and a stale pick the current model does
  not offer, resolve at the wire boundary to the level the picker already
  shows — so the first turn on a fresh tab succeeds instead of being
  refused. The drawer subtitle now shows that same level (legacy `god`
  keys included).

## [5.13.0]
- **Settings → Behaviour: the device owns its behaviour (#355).** A new
  Behaviour section gathers every device-local knob that used to be a
  constant, an env var or a buried toggle: health-sync cadence (1–24h) with
  Wi-Fi-only and pause, task/widget refresh (15–120 min), reminder lead
  time (0–60 min, default 5), TTS voice/rate/pitch for chat read-aloud and
  reminder speech (engine defaults until picked), per-kind notification
  gates (reply failed, instruction saved, scheduler responses — each under
  the existing master reply-alerts switch, all default on), plus the two
  settings that lived outside Settings (due-time reminders, moved from the
  Task Manager bell; auto-read, shared with the chat-bar toggle). Defaults
  are byte-identical to 5.12.0, everything is additive (old backups import,
  new keys round-trip, no backup format change), and the user-facing copy
  no longer asserts a constant. Retention windows, gateway timeouts and the
  profile prompt stay operator-set by design (see documentation.md).

## [5.12.0]
- **Files tab: uploads + rename (#340).** The Storage tab is now the Files
  tab: a two-way file shelf over the VPS `exports/` folder. An Upload action
  picks any file on device (system picker, no storage permission needed) and
  parks it in the current folder; downloading it back matches byte-for-byte.
  Server adds `POST /api/files/upload` (multipart, confined to the exports
  root): uploads refuse past 25 MiB with a named, actionable error
  (`file_too_large`) and never replace an existing file — a name collision
  answers 409 (`file_exists`), rename on device and retry. `../` escapes and
  absolute paths are rejected server-side.
- **Settings backup section renamed.** The Settings subsection formerly
  titled "Storage" (backup export/import) is now titled "Backup", so the old
  name is gone everywhere the user sees it. Code identifiers (`StorageScreen`,
  `StorageApi`, `/api/files`) are unchanged.

## [5.11.0]
- **Task Manager change log (#350).** Every task change is now readable: a
  new `GET /api/tasks/mutations` endpoint and a `task_history` agent tool
  return what changed, which task, who changed it (`mcp` for the agent, the
  app's own label otherwise) and when, filterable by `task_id`, `op` and
  time (`since`), and capped by `limit`. It
  matters because a completed task is auto-deleted after 3 days — the log is
  kept 90 days, so it is the only record left of what happened to it. The
  `duplicate` op in that log comes from the batch path (a single duplicate
  has no verb of its own yet).
- **Task Manager bulk select + per-task Skip (#341).** Long-press or the
  Select action enters selection mode (checkboxes, tap-to-toggle, up to 50
  tasks); the bulk bar completes, skips, moves (one date picker), or
  duplicates the whole set in one atomic batch — either everything applies
  or nothing does, with the failing item named. The detail sheet and each
  open row gain a Skip button next to Complete. Server adds
  `POST /api/tasks/batch` and a canonical server-side duplicate op (the
  store's, not a verb of its own) used by the batch — one copy or many.

## [5.10.1]
- **Fixed:** the connection test counts only real model names. Blank entries
  in the provider catalog no longer inflate the reported model count,
  matching what the provider picker lists.

## [5.10.0]
- **Chat photo attachments (#318).** The composer gains an attach menu:
  pick up to two photos from the gallery or take one with the camera, add
  text or send the photos alone. Photos are shrunk (1568px, JPEG) before
  sending, ride as image parts with the turn, and render as thumbnails in
  the thread. Oversized photos refuse with a named, actionable message
  instead of a silent failure. Limits: 2 photos/turn, ~1.1 MB each after
  shrinking; photo threads cost more on disk and in Settings backups
  (exports refuse past ~12 MB on disk, ~25 MB heap peak — delete old photo
  threads in the thread switcher to shrink; see
  `docs/adr/0007-chat-attachments.md`). Documents stay unsupported — Pi
  takes no file input, so unknown attachment types still refuse rather
  than arrive half-parsed.

## [5.9.0]
- **Live mode is a proper call (#317).** Talking over the agent now cuts
  the in-flight turn, not just the readout — the loop re-listens instead
  of speaking the stopped partial. Long tool tasks are audible:
  newly-appearing tools are announced once mid-task (one cue per change,
  naming the latest), then the reply when it lands. Hang-up stays silent —
  every turn, including stopped partials, already lives in the thread.
  Still half-duplex (no realtime transport): calibration windows and
  ~1–2 s milestone cues can miss speech; see `docs/adr/0006-live-call-mode.md`.

## [5.8.0]
- **Projects: Testing and Blocked phases.** The project board grows from
  four statuses to six — Todo, Ongoing, **Testing**, **Blocked**, Paused,
  Done — across the agent tools, the API, and the app's Projects tab
  (filters, picker, status chips, tap-to-advance).
- **Projects: long-press a card to edit.** Press-and-hold anywhere on a
  project card opens the edit dialog (with haptic confirmation); the status
  chip still tap-advances and the menu still holds Edit/Delete.

## [5.7.0]
- **Approval gates: sensitive agent actions pause for your decision**
  (#313). Money writes, deletes, archives and destructive rewrites no longer
  execute on model say-so: the turn holds, the app raises an **Approvals**
  entry (badged, with a banner while streaming), and you approve or deny
  with the redacted arguments in front of you. Deny fails the call back to
  the turn as a tool error — the reply continues, nothing breaks. The sheet
  also carries the recent **audit trail**: every gated or sensitive call,
  what was decided, and when. Reads and routine writes run free, and older
  servers (no gate surface) behave exactly as before.
- **Per-profile memory: the agent remembers what you tell it** (#315). The
  agent can save a durable fact — a preference, a format rule, a correction
  — and it lands **pending** in a new **Memory** screen (badged while
  proposals await review). Confirm it and the next turn carries it; edit or
  delete it and the next answer reflects that. Topics pause individually
  (kept on screen, skipped at injection), **Forget all** wipes items but
  keeps pauses, and your own entries save confirmed with no review loop. The
  prompt shows what the screen shows: confirmed, unpaused items only.
- **Teach the agent: save procedures as skills** (#314). Any conversation
  can become a draft skill from its menu ("Save as skill") — the transcript
  lands in the **Skills** tab's "Taught by you" section for review. Edit the
  procedure, run a **test** to see the transcript, then **activate** it (the
  server refuses untested activations) so the model loads it from the next
  start. **Schedule** turns a tested skill into a cron routine carrying a
  copy of the reviewed text, with the scheduler's run history and pause. The
  Skills inventory also marks taught rows, and drafts never steer a turn.

## [5.6.0]
- **Chat turns survive app kills: resumable runs with steer, stop and a
  runs list** (#311). A turn is now a server-side run, not the lifetime of
  its stream: killing the app mid-reply no longer kills the work, and
  reopening the thread picks up the same run's continued progress instead
  of starting over. While a turn runs, the composer offers **Steer** (sends
  the text into the running turn) next to Queue send, and the stop button
  cancels the server run too — the cancelled reply lands marked stopped,
  not lost. A busy profile answers 429 naming the in-flight run instead of
  failing blindly, and the new **Runs** sheet lists the thread's turns with
  status and last output, in-flight vs finished, with cancel for the
  running ones. Older servers (no runs surface) behave exactly as before:
  local stop, queue and the #214 drop recovery are unchanged.

## [5.5.1]
- **Task Manager: completing a task animates, instead of reloading the
  list** (#308). Ticking a task off no longer blanks the list to a spinner:
  the row ticks, dims and slides out where it was, and the fresh data is
  pulled in the background underneath the rows you are already reading. The
  same silent refresh now covers returning to a stale screen, the toolbar
  refresh, and a conflict reload — a thin bar above the list reports the work
  instead of the full-list spinner. When a repeat rolls over, the next
  occurrence grows in after the completed row has left, rather than the whole
  list being rebuilt around it. Edits, creates and deletes already patched in
  place; completion was the last path that still flashed the list.

## [5.5.0]
- **Task reminders speak: per-kind voice + Speak-as field** (#306). Each of
  the 4 reminder kinds now speaks its own line — "In 5 minutes you need to
  start …", "You need to start …", "Time to … is up", "… has been pending
  for y hr x min" — through one queued voice, so simultaneous alarms speak
  in order instead of cutting each other off. DND/silent stays silent
  (visual notification only). The editor gains an optional **Speak as
  (voice)** field — a verb phrase like "pay the power bill" for tasks whose
  list name would sound wrong out loud; blank falls back to the name. The
  task contract is now `3`, so an older server or install warns instead of
  silently dropping the phrase.

## [5.4.0]
- **Repeats: pick the days of the week** (#304). The task editor gains a
  **Select days** row — Mon…Sun chips, always weekly — as a third shape
  alongside "every N days/weeks/months/years" and the custom condition, so
  "gym Mon/Wed/Fri" no longer needs the free-text box. It is a STRUCTURED
  repeat: the server creates each next occurrence on completion, exactly like
  the count-based cadence, and the due date you pick must be one of the days
  you selected (the form says so and keeps Save disabled until it is). The
  agent's `task-manager` tools and skill speak the same shape, so chat can
  create and roll one over too. The task contract is now `2` — the response
  carries `repeat_days` — so an older server or install warns instead of
  reading a days task as a one-shot.

## [5.3.0]
- **Task reminders finish #287: Skip, Instruct Agent, honest copy** (#287).
  Every reminder now carries all three actions: `[Completed]` (existing),
  `[Skip]` — closes the occurrence without claiming the work was done, via
  a new `POST /api/tasks/{id}/skip` (plus a `skip_task` agent tool with the
  same rollover reporting as `complete_task`; skipped rows read as "not
  done" and `reopen_task` restores them) — and `[Instruct Agent]`, an
  inline reply box that starts a new Chat thread tagging the task plus your
  instruction (tap the saved card to open and auto-send it). The expanded
  view's window is the bare `8:30 to 9:00` range, overdue without a known
  duration reads just `Overdue` instead of inventing a start time, and
  action taps now dismiss all four reminder points for the task (the old
  tag missed and the alert survived its own tap).
- **Reply-failed pings join the reply-finished one** (#287). A turn cut off
  or errored while backgrounded notifies as `<tab> reply failed` with the
  fragment preview; clean finishes still ping as `<tab> replied`. One card
  per tab either way.

## [5.2.0]
- **Scheduler hosts stored cron chats** (#289). Each job row shows its
  latest stored response; tap opens the prompt plus the short history
  (capped at 10 server-side, newest first, misses labelled). A new half-
  hourly worker plus every Scheduler refresh compare stored runs against
  a device-local seen cursor and post one notification per job on the
  replies channel — tap deep-links into that job's history. First check
  records without notifying, so installing over old history never blasts;
  the cursor is device-local bookkeeping, not backed up.

## [5.1.0]
- **Crash logs, client and server, 5-day TTL** (#290). Fatal crashes only,
  never swallowed: the app writes one file per crash to internal storage
  (`filesDir/crashlogs/crash-<timestamp>-<pid>.log` — timestamp, app
  version, model + effort, device + Android version, thread, full stack;
  no tokens or URLs) and chains to the previous handler so the app still
  dies normally. `pi-gateway` turns a handler panic into a 500 plus a stack
  file under `$PI_CODING_AGENT_DIR/logs/` (survives restarts, gitignored),
  and a Pi agent dying mid-turn leaves a crash file with its stderr tail.
  `health-api` has no log mount, so its panics go to stdout with the same
  detail instead. Server files redact `PASSWORD`, `MONGODB_URI` and bearer
  headers; everything prunes files older than 5 days at startup (and the
  app prunes after each write too). Crash files are adb-pullable and
  appended to the Settings → About diagnostics export — no new screen.

## [5.0.0]
- **BREAKING: one Chat tab** (#289). The Story and Resume tabs are gone
  and God is now Chat, backed by the single `chat` profile (`/p/chat`).
  Provider/model/effort prefs moved to `provider_chat`, `model_chat`,
  `effort_chat[_<model>]` — the old `god` keys are read once as fallback
  so configured installs keep working, then never written again; `story`
  and `resumes` keys and thread files (`chat_threads_story.json`,
  `chat_threads_resumes.json`) are orphaned on disk. Skills/Tools show the
  one profile with no tab picker; usage totals and Settings backup/export
  cover Chat only (backup format version stays 1 — import skips unknown
  keys). Scheduler jobs resolve against `/p/chat`.

## [4.17.0]
- **Task Manager no longer freezes on slow connections** (#288).
  Completing, editing, deleting, duplicating or creating a task applies
  instantly to the local list and dismisses the sheet/dialog, with the
  request running in the background. Success patches the row with the
  server answer (revision included); failure reverts and toasts. Only the
  row with an in-flight request is disabled — the bell, New, Refresh and
  every other row stay live. A 409 (someone else wrote first) reverts,
  reloads and says so. Rollover completions still take a full reload,
  because the next occurrence is a new row this response does not carry.
- **The count line shows when the list was last synced** (#288).
  E.g. "12 of 12 · synced 2m ago" ("just now" under a minute), set on
  successful loads, persisted across restarts, left untouched by failures.
- **Toasts replace snackbars on every screen** (#288). One top-end
  slide-in card with a dismiss button, auto-dismissing after ~4.5s,
  queued one at a time behind a non-suspending `toast(msg, kind)` API —
  so plain button callbacks call it directly and the contract-warning
  collector no longer suspends for the toast duration.

## [4.16.1]
- **Reminder notifications say the moment, overdue names the delay**
  (#287). The collapsed line is the bare fact — "Starting in 5 minutes",
  "Start now", "Due now" — with the description and the start-to-due
  window in the expanded view only. Overdue reads "Overdue for x hr y
  min" (minutes alone under an hour) instead of "Overdue since …", and
  the inline action is labelled "Completed". `[Skip]` and
  `[Instruct Agent]` stay out: Skip has no server endpoint and Instruct
  has no receiver-to-chat path yet — both need design.

## [4.16.0]
- **Agent-made task changes now reach the app** (#178). A task the agent
  created or completed over MCP used to stay invisible until something else
  forced a reload — the store kept no record that *anything* had changed.
  Every task write now advances one collection-wide counter
  (`tasks_changes`), the server answers `GET /api/tasks/changes?since=`, and
  the open Task Manager list re-reads on resume when the marker moved. A
  marker that cannot be read refreshes rather than going stale.
- **Settings backup finally covers reminders and widget display** (#169).
  `task_reminders_enabled` and the per-widget view/density/due/scroll
  settings are exported and restored; the armed-alarm set and the refresh
  budget stay out on purpose — they are device-local bookkeeping, not
  settings, and restoring them would make a new phone believe alarms it
  never scheduled are armed.
- **Chat accessibility pass** (#283). The four message-action buttons were
  28dp targets and are back to the standard 48dp; each bubble is one
  TalkBack unit instead of four disconnected fragments; streaming and tool
  activity announce politely; the auto-read toggle carries a switch role.
- **Shell is now gated in CI** (#182). Every script under `scripts/` must
  pass `bash -n` and `shellcheck`, and the five findings the first run
  reported are fixed (two dead variables, an `A && B || C`, an `export`
  idiom, one unused colour).
- **The one-time migration binary is gone** (#172). `cmd/migrate-repeat`
  ran once, is a documented no-op on re-run, and no longer ships.
- **Two red tests fixed.** A rollover test hard-coded one calendar date and
  could only pass on the day it was written; it now derives the expected
  date. A skill-labelling test could not see emphasis through `**`, so a
  correctly-labelled skill failed; the matcher is emphasis-tolerant without
  accepting unrelated words.

## [4.15.0]
- **Skills and Tools screens drop the Default/Custom split.** Both screens
  now show a single searchable, sortable list instead of Default vs Custom
  sections with origin filter chips — the `category`-based skill split and
  the custom-MCP toolset split (plus the Category sort) are gone, and the
  totals header just reports the inventory size.

## [4.14.10]
- **God chat works again: the tab now hits the `god` profile.** The app
  mapped the God tab to the old Hermes-era `default` profile path
  (`/p/default/...`), but the server only serves `god`, `resumes`, and
  `story` — so every God reachability probe and chat request 404'd as
  "unknown profile default" and the tab sat on the offline banner with
  saved conversations only. Story and Resume tabs were unaffected (their
  paths already matched). One-line fix plus the comment that still
  described the old mapping.

## [4.14.9]
- **The model picker now selects; unknown models fail loudly** (#251). The
  gateway ran its startup model no matter what the app asked for, and the
  response echoed the running model while the app stamped the requested one,
  so the substitution was invisible end to end. A turn that names a different
  model now switches the profile's process first (`set_model` — in-process,
  transcripts survive, audited by Pi itself), then reads that model's thinking
  levels before validating effort — so the ladder is checked against the
  model that answers, not the one that happened to be running. Unknown models
  and providers 400 naming the value; a Pi-side refusal mid-switch reads as
  unknown when it names a model, wedged otherwise. The MiMo effort rows are
  corrected to the live-probed graded ladder (the toggle claim came from
  files that no longer exist) and the fallback drops "ultra", which no model
  recognises. No contract break: stricter 400s on previously-silent garbage,
  additive behavior otherwise.

## [4.14.8]
- **A dropped turn can now come back; a resend never replays the fragment**
  (#214). Flagging the drop (4.14.6) made it visible but still lost the
  turn's text: the orphaned turn keeps running server-side, so after an
  interrupted reply the app polls the session transcript twice and adopts a
  longer text when it finds one. Two identical polls mean the orphan stopped
  producing — the only completion signal without a server resume primitive —
  so the flag clears only then; still-growing text stays flagged. A poll that
  finds nothing, a resend, a thread switch, or any edit in between ends the
  attempt rather than writing into a turn the user moved past. Separately, an
  `Error` carrying partial text is now flagged as a drop (it was a cut-off
  turn rendering as finished), `retry()` strips a trailing flagged fragment
  instead of resending it as context, and a mid-body socket reset maps to the
  drop path rather than a generic error. Deliberately no auto-resend:
  re-POSTing starts a second server turn while the orphan may still run,
  which is the duplicate execution this issue exists to stop.

## Unreleased
- **Read-back rule for writes** (#210). An agent closed a 33-write task
  reporting "verified against a fresh list (39 open = 33 + 6 clones)". The count
  was right and the claim was false: three of the six records were dated the
  current day rather than the next iteration, so three chores were double-booked
  for one evening and three expected occurrences did not exist. A count cannot
  detect a wrong field — the `list_tasks` call that "verified" it was checking
  that the right *number* of rows existed, not that they held the right dates.
  `pi/AGENTS.md` now carries a hard rule: read the specific records back by id,
  compare the field that was supposed to change, and report the fields verified
  rather than the calls made. No app code, no VERSION bump.

## [4.14.7]
- **Task responses now carry their contract version, and the app asserts it**
  (#185). The 4.14.5 check compared the fields the app sent against the ones
  that came back — but a response from a server older than versions has no
  version key at all, and every field still defaulted silently. Every task
  response now carries `contract_version` (1 today), and a write whose
  response speaks any other contract warns naming `contract_version`: 0 means
  the server predates versions, anything higher means the server is newer
  than the app. `complete` and `reopen` send no fields to compare, so the
  version is the only thing those paths assert — fitting, since the
  complete-response shape change is the break this issue was written about.
  The app also records the highest contract it has seen, and shows it in
  Settings → About diagnostics ("seen" vs "speaks"), so a stale install is
  diagnosable instead of guesswork. The version is parsed leniently (numeric
  strings read as their number) but strictly in meaning: anything
  unparseable is "predates versions", never a silent pass. `complete`
  versions the rolled-over `next` occurrence as well as the task, and a CI
  step asserts the app's create key set equals the server's fingerprint set,
  so neither side can add, rename or drop a field without the other. A Go round-trip
  test pins the literal bodies the app sends through validation and the
  idempotency fingerprint, so the next shape change fails a test instead of
  waiting for a reviewer to happen to look.

## [4.14.6]

- **A dropped stream is no longer reported as a finished reply** (#214). The SSE
  read loop exited on EOF exactly as it did on the `[DONE]` terminal frame, and
  both paths fell through to a single `ChatEvent.Done`. So a turn cut off
  mid-flight — after its tool calls had already executed server-side — reached
  the UI as a completed reply with nothing marking it as incomplete, and the
  user resent it. In the reported session that happened 3 times in 27 calls and
  forced 2 duplicate submissions.
  `readSseStream` now returns *how* the stream ended (`Terminal` / `EndOfStream` /
  `ErrorFrame`) and `Done` carries `interrupted`, which the existing
  interrupted-reply UI already knew how to render — the field and its "Continue"
  affordance were already there, only the producer never set it.
  The partial text is still kept: it is real output, and discarding it would
  throw away something the user can see.
  The label says *Connection lost* rather than *Stopped*, because a boolean
  cannot tell a user-initiated stop from a dropped stream and "Stopped" blames
  the user for a failure they did not cause. Queued text is handed back to the
  composer instead of auto-firing: a dropped turn is a fragment, and the
  server-side turn may still be running with its tool calls half done. A
  connection that dies before a single frame no longer raises an empty
  notification either — there is no reply to look at, so a blank ping on the
  lock screen only reads as a bug.

## [4.14.5]
- **The app now checks what the server actually stored** (#185). Every task
  field was parsed with a default, so a response from an older server — or one
  where a field failed to persist — was indistinguishable from a genuine zero,
  empty or false. After the 4.6.0 structured-repeat change that meant an
  un-updated client read every structured cadence as a one-shot and rendered
  the task with no repeat at all, with nothing warning. During the 4.7.0 review
  the complete-response shape changed and the old client read `nextDueDate = ""`,
  decided the task had not rolled over, and opened a recreate draft asking for a
  date that already existed.
  `contractMismatches` compares the repeat and due fields the app sent against
  the ones that came back, and names every field that differs.
  It **warns rather than throws**: the write did succeed, so failing it would
  tell the user their task was not saved when it was — the same class of lie as
  #214, and reporting an outcome that did not happen is worse than a
  missing feature. Text is compared trimmed, and zeros are compared as real
  values, because `estimated_minutes: 0` is a legal answer and a falsy-default
  check would report it missing on every one-shot task.
  A partial edit asserts only the fields it actually sent — a field the app
  never sent is unknown, not unchanged, so it is skipped rather than compared.
  An `update` also checks the id came back: a server answering with a
  different, perfectly valid record is otherwise invisible when every field
  matches.
  Both write paths build that record once through one shared, testable
  constructor, and the request body is written from that same record — every
  field, not just the trimmed strings — so what is asserted is literally the
  value that was sent, rather than a second construction of it that could
  drift.
  `description` is asserted too, and every string is trimmed at the send site so
  the app sends exactly what it asserts. The warning reaches the user as a
  snackbar naming the task (elided past 40 characters) and the fields, shown
  long enough to read them — without the task it is unactionable on a list
  screen. It is a warning to act on, not a confirmation. It is a `StateFlow` so the IO-thread
  write and the main-thread read are ordered correctly, and so there is exactly
  one obvious collector. Each mismatch carries a generation, so clearing one
  warning cannot eat a second one that arrived while the snackbar was still up —
  including a second warning about the same fields, which is what happens
  against one broken server. The clear is a compare-and-set, so a warning that
  lands mid-cleanup is still shown; when several arrive at once only the newest
  is kept, on purpose. Reporting increments and stores under one lock, so two
  concurrent writes cannot land out of order and drop the newer warning.
  The list is refreshed BEFORE the warning is shown, and the message asks the user to
  reload rather than claiming a reload — that load is async and can fail, and a claim is
  not something to make about it.

## [4.14.3]

- **Unit tests, and a CI step that runs them** (#162). The app had no tests at
  all and the workflow never invoked a test task, so even a test that existed
  would not have gated a merge. Added `testDebugUnitTest` to the APK workflow
  (before lint and the build, so a broken rule fails fast) plus a report
  artifact.
- First three suites cover the rules that had each been the subject of a real
  bug caught only by reading a diff, never by a failing test: the reminder
  ladder (`reminderPoints` — the zero-estimate case that must *not* fire
  "Start now", and the collapse that must keep the later reminder), the
  start-time rule shared by the reminder engine and the task list, and the
  repeat validation whose bounds must match the server's.

## [4.14.2]

- **Documentation that outlived the Hermes migration** (no behaviour change).
  The KDoc named `/p/default` as the profile path example — `default` was
  Hermes' name for the home profile, and pi serves `god`, `story` and
  `resumes`, so the documented example 404s. The tool-progress frames are no
  longer `hermes.tool.progress` frames: pi-gateway writes unlabelled
  `{"tool":…,"status":…}` ones, deliberately without a `type` or a `label`
  because Pi reports no per-call label to forward (the app already read the
  label optionally, so nothing changes). "Gateway session" is now
  "conversation" where that is what it meant.
- **`GET api/sessions/{id}` documented as missing, not deleted.** It is the
  Hermes route behind multi-device token reconciliation (#121) and
  pi-gateway serves no equivalent — usage arrives per-device on the chat
  response's own `usage` object — so `refreshServerTotals` 404s and keeps the
  last value silently. The feature is real and the server side is all of it;
  that gap is now written down instead of implied by a KDoc quoting a
  response shape from a server that no longer exists.
- **The `X-Hermes-Session-Id` header name is unchanged, on purpose.** It is
  what pi-gateway reads, so renaming it is an app-plus-server change (send
  the new name, accept both for a release, drop the old one) and a MAJOR, not
  a comment cleanup.

## [4.14.1]

- **Android lint runs on every build** (#177). Errors fail the job; the
  report uploads always. Fixed the full inventory instead of baselining:
  an internal Health Connect API replaced with an explicit stage mapping,
  33 `edit()`/`Uri.parse` call sites on the KTX extensions, dead SDK
  guards, modifier-first composables, RTL padding, two dead strings (the
  manifest now uses `@string/app_name`), `tools:targetApi` on the
  31-only widget attributes, an SDK-guarded foreground-service type,
  primitive state holders, and a monochrome launcher icon. Left standing
  with reasons: dependency bumps and the targetSdk raise are release
  decisions, not lint cleanup; cleartext stays because the server URL is
  user-configured; one `stopService` warning is a lint false positive
  (identical component intents match).

## [4.14.0]

- **Shared Mongo plumbing, split HTTP routes** (#171, backend only — no
  app delta, so no version bump of its own). `internal/mongostore`
  holds the one shape three stores repeated: connect-with-convention,
  the env pair, tolerant int/bool readers (including the driver's int32),
  and the list cap policy — with pure unit tests that run in CI. The
  1,033-line `health-api/main.go` is now five files (`main`, `health`,
  `files`, `tasks`, `projects`) with one `register(mux)` each, and the
  task store's repeat rules and rollover live in `repeat.go`/`rollover.go`.
  No behaviour changes. Two honest corrections to the issue: only two
  `toInt` copies existed (not three), and cookbook/healthcheck keep their
  env-internal constructors (a different shape, not a duplication).

- **One validation authority for repeats.** The HTTP layer stated the
  repeat bounds a second time, as a string inside an error message, while
  the store enforced them for real. The HTTP layer now checks types only
  and the store decides shape — the bounds live in exactly one place, so
  the next range change cannot update one message and miss the other.
- **The absence convention is written down.** Omit all four repeat keys and
  the recurrence is left alone; send keys and they are validated whole.
  The old "empty rule text clears everything" behaviour stays for older
  clients, but it is a documented compatibility rule now, not a comment.
  The app's literal request bodies (one-shot zeros, cadence, custom words,
  absent entirely) are asserted to round-trip unchanged.
- **Edits carry a revision.** Every task has a `revision`, bumped on each
  mutation. Pass the one you read as `expected_revision` and a task someone
  else touched rejects with 409 ("reload and retry") instead of silently
  overwriting — the agent editing in chat while the app editor is open is
  the case this exists for. Absent means unchecked, so old callers keep
  working; the app sends what it read.

## [4.13.0]

- **Task lists are bounded.** Every task fetch now carries a limit (server
  default 200, ceiling 500 — the same policy the projects endpoint already
  had), and the server reports whether rows were held back. The Task Manager
  says so in its count line instead of silently ending mid-collection; the
  widget fetches 50 rows per state rather than the whole collection; the
  reminder engine asks for the ceiling so its budget sees every task it
  could arm.
- **The alarm receiver asks for one task, not all of them.** It already knew
  the id — now `GET /api/tasks/{id}` answers in one indexed lookup where the
  full open list made every 15-minute nag quadratic. Gone (done/deleted)
  still cancels silently; an unknowable fetch still alerts generic.
- No cursor paging yet, on purpose: nothing in the UI pages, so an `after`
  cursor would be dead API surface. The bound removes the cost; paging can
  arrive with the UI that needs it.

## [4.12.4]

- **Remaining screens moved out of MainActivity** (#163, last of four
  moves). Chat (`ChatScreen.kt`), the legacy projects board
  (`TasksScreen.kt`), storage, scheduler, skills and tools each live in
  their own file now — moved verbatim apart from `private` → `internal`
  and per-file imports. What stays in `MainActivity.kt` (556 lines) is the
  navigation shell, the drawer/rail, the theme store and three small
  helpers shared across screens. No behaviour changes. Closes #163.

## [4.12.3]

- **Settings UI moved out of MainActivity** (#163, third of four moves).
  The hub, every section and the widget diagnostics now live in
  `SettingsScreen.kt`, moved verbatim apart from `private` → `internal`
  and the import list. The two helpers settings still take from the old
  file (`catalogPath`, `formatSyncTime`) were widened there. No behaviour
  changes.

## [4.12.2]

- **Task Manager UI moved out of MainActivity** (#163, second of four
  moves). The list screen, rows, detail sheet, editor dialog and the
  date/time pickers now live in `TaskManagerScreen.kt`, with the two small
  helpers only they use (`DetailLine`, `FormLabel`). Moved verbatim apart
  from `private` → `internal` and the import list, which carries exactly
  what the moved code references. No behaviour changes.

## [4.12.1]

- **Task domain moved out of MainActivity** (#163, first of four moves).
  The filter/sort/bucket rules, the editor draft and its repeat validation —
  everything with no Compose in it — now live in `TaskDomain.kt`, moved
  verbatim with only `private` widened to `internal`. No behaviour changes;
  the next moves are the task UI, then the settings UI.

## [4.12.0]

- **The task widget now refreshes on its own, every 30 minutes.** It used to
  show whatever was true when it was last pushed, and the only pushes came
  from a task being changed *in the app*. So a task created or completed by
  the assistant — the entire reason the list is shared — reached the home
  screen only when the app was next opened and something else was touched.
  The widget now goes stale within half an hour rather than indefinitely,
  which is when it matters: when you are not looking at the app.
- The same periodic run re-derives the reminder alarms, so reminders for
  tasks created elsewhere are armed without waiting for you to open the app.
- It is its own scheduled job rather than something the hourly health sync
  also does. Health sync runs behind a foreground notification and retries
  with backoff when it fails; coupling the task list to it would let a
  failed health sync quietly starve the widget.
- Costs nothing when unused: both refreshes return immediately if reminders
  are off and no widget is placed.

## [4.11.2]

- **The start-time rule is defined once.** "A task starts `estimated_minutes`
  before it is due, and a zero estimate has no start of its own" lived twice —
  once in the task model and once re-derived in the reminder engine, with a
  comment in each file pointing at the other as the only thing keeping them
  in step. Both now call one function. No behaviour changes: the list still
  sorts and groups with the deadline as a zero-estimate task's start, and a
  zero-estimate task still gets no "Start now" alert.

## [4.11.1]

- **The reminder budget is no longer silent.** Past the cap, reminders were
  dropped and the alarms that were already set were cancelled, with nothing
  anywhere saying so — a task in your list that simply never alerts. What the
  last refresh had to leave out is now reported in Settings -> Widget
  diagnostics, in the exported report, and in the clipboard copy.
- **Alerts outrank nags when the budget runs out.** The cap used to keep the
  nearest fire times, which let a task due in a week take away every kind of
  alert from a task due tomorrow. A start or due alert now ranks ahead of a
  repeating overdue nag, each group nearest-first: the right thing to lose is
  the nag, because its task is still listed and still shown as overdue.
- **Live nags now count against the budget.** They used to sit outside the cap
  on the grounds that cancelling a running nag is worse than exceeding the
  cap, so the nag set grew without bound and the cap only ever applied to new
  work. They compete now, ordered by how long each task has been overdue.
- **The cap rose from 90 to 200.** It is a self-imposed guard, not a platform
  limit — Samsung's documented ceiling is 500 alarms per app — so 200 is a
  floor for correctness rather than a limit on capacity. At three points per
  task that is about 65 timed tasks, past the point where the list itself
  wants paging.

## [4.11.0]

- **Duplicate** on a task's detail sheet: one tap copies it 1:1 into a new
  open task — name, details, due date and time, estimate, the entire repeat
  and the parallel flag, all carried over verbatim. Nothing is adjusted on
  the way through: a copy is a starting point to edit, not a rescheduled
  twin, so a past due date stays past and a cadence comes across as the
  same cadence. It sits beside Delete rather than crowding the primary row,
  and a task missing anything the app itself requires says exactly which
  field — without closing the task, so the thing that needed fixing is
  still on screen.

## [4.10.0]

- **Four reminder types, as specified** (issue #160), each with its own
  message instead of one generic alert:
  - **5 minutes before the start time** — "Starting in 5 minutes · starts
    Today, 07:30"
  - **At the start time** — "Start now · due Today, 09:00"
  - **At the due time** — "Due now"
  - **Every 15 minutes past due** — "Overdue since Today, 09:00"

  Each line names the time that is actionable at that moment, which is why
  they are written separately rather than composed from one suffix.
- A reminder's expanded view now opens whenever it would add something, not
  only when the task has a description — so a task with no description still
  shows when it starts and when it is due.
- **Notifications stopped echoing the whole task.** The expanded view was
  repeating the due line, the start line, the estimate, the repeat rule and
  the parallel flag — six lines of a record already visible in the app. It
  is now the message, the task's own description, and the window it has to
  happen in. The locked-screen line names the moment and the one time that
  matters.
- The "5 minutes before due" heads-up is replaced by "at the due time", per
  the four types above, and the 5-minute lead now sits before the *start*.
- A task with no estimate gets the due alert only: there is no start time
  for the 5-minute warning to lead into, and a "Start now" alert arriving
  at the due moment would say the wrong thing.
- Reminders that would land within two minutes of each other collapse, and
  the **later** one wins: a one-minute estimate no longer fires "Start now"
  and "Due now" a minute apart, and it is "Start now" that goes, so a task
  that has just come due is never the alert that gets dropped.
- The alarm budget rose from 60 to 90, because a task now arms up to three
  points rather than two. See issue #165 for why that cap matters more than
  its size suggests.

## [4.9.0]

- New **Current** section at the top of the task list: tasks whose start
  time (`due time − estimate`) has arrived but whose due time has not — the
  window in which the work is actually meant to happen, and the moment the
  "Start now" reminder fires.
- **The horizon groups are measured to the start time**, not the due time,
  which is what a list like this is for: a task due in three hours with a
  one-hour estimate is something to start in the next hour or two, not in
  three. This matches the reminder engine's own rule, including the
  zero-estimate fallback to the due time.
- A task now belongs to the day it **starts** on, not the day it is due:
  due tomorrow at 00:30 with a one-hour estimate starts tonight, so it
  shows under tonight and becomes **Current** the moment it should begin.
  Rows predating mandatory due times — 11 of 59 when this was written —
  keep their day group (a today one lands in Later today, since nothing is
  known about when), and their detail sheet says the start needs a due time
  rather than echoing one.
- **Everything sorts by start time** (the default order; the due time
  breaks ties). Tasks with no usable due time sort last rather than first —
  an undated task is not the most urgent thing you have.
- **Rows and the detail sheet now show the start and the due time** —
  "Today, 07:00 → 09:00" — instead of the estimate, always anchored on the
  start's day, which is the day the row is grouped under. A task crossing
  midnight (due 00:30, 1h estimate) therefore reads "Today, 23:30 → 00:30"
  rather than restating the deadline's own day and contradicting the group
  above it; the detail sheet still spells that day out under "Due". A zero
  estimate has no start of its own, so the start is left out rather than
  printed twice. The estimate is now purely an input:
  it still decides when the start moment and the "Start now" reminder fall,
  it is just no longer a number you have to read.
- The home-screen widget row and reminder notifications carry the start and
  due times in place of the estimate, like the task list. The estimate is
  now shown in exactly one place: the editor, which is also where it is
  stored.
- Corrected the 2-3 hour group's label, which shipped as "Next 1-3 hours"
  and so appeared to overlap "Next hour". Every group name now matches the
  range it holds.

## [4.8.0]

- The task list now groups by **how long is left** instead of showing one
  undifferentiated "Today" pile. Today is split into **This hour**, **Next
  hour**, **Next 1-3 hours**, **Next 3-6 hours**, **Next 6-12 hours** and
  **Later today**; days from tomorrow on keep their plain day groups, where
  a time-of-day split adds nothing. The horizons stop at the end of today on
  purpose — a task due in three hours is not "tomorrow", and hiding it there
  is what makes a list untrustworthy.
- A task due earlier today now counts as **overdue** (red row, Overdue
  group) instead of sitting in "Today" as if it were still ahead. The
  reminder engine has been nagging those every 15 minutes all along, so the
  list and the alerts now agree.
- The grouping toggle reads **Group by time**, and a minute ticker re-buckets
  the list as the clock moves, so a task walks from "This hour" into "Next
  hour" on its own instead of only on the next refresh.
- The due quick-picks are out of the task editor: the date and time pickers
  are the only way to set a due moment.

## [4.7.1]

- Due shortcuts became horizons — **Next hour**, **3 hours**, **8 hours**,
  **Later today** — each setting the date *and* time together, with "Today"
  and "Tomorrow" removed (they filled a date and left the mandatory time to
  be picked by hand, so each was a dead end that looked like an answer).
  Superseded by 4.8.0, which moves those horizons out of the editor and into
  the task list as groups, and refines them into six time buckets.

## [4.7.0]

- Repeats that can be computed now roll themselves over. Completing a task
  with a structured cadence (`every 3 days`, `every month`) creates the next
  occurrence automatically — the date advances, the time and every other
  field carry over, and nobody is asked to pick a date the server can
  already work out. Completing it in the app just says which date landed.
  Custom conditions ("every 3rd Friday", "end of every month") still ask,
  because a rule with an exception in it is not something a server should
  interpret on its own.
  - Month ends clamp instead of rolling over: 31 Jan + 1 month is 28 Feb
    (29th in a leap year), not 3 March.
  - A task left overdue for months is advanced to the next *upcoming*
    occurrence, not into a new past-due one.
  - Completing a task answers exactly as before, with the new occurrence
    added under `next` — an older app build can still complete tasks
    against the new server.
- FIX: the voice widget's placement was listed in **Settings → Home-screen
  widget** as a second task widget, and could be configured as one. Widget
  ids are now cross-checked against their own provider before being shown,
  listed or configured, so only real task placements appear.

## [4.6.0]

- Task widget settings moved out of the Task Manager into **Settings →
  Home-screen widget**, its own subsection. It configures the home screen,
  not the task list, so it no longer sits under your task rows. Each
  placement is listed with what it currently shows plus a Configure
  button; with no widget placed you get instructions and an "Add the
  widget" button instead of a button that does nothing.
- Reminders now fire at the times you actually need them, and only for
  open tasks that have a due time:
  - **Start now** at `due time − estimated minutes` — the last moment you
    can begin and still finish on time.
  - **Due in 5 min**, five minutes before the due time.
  - **Overdue** — once the due time has passed, repeating every 15
    minutes until you complete, delete or reschedule the task.
  - A zero estimate gets no start nudge (there is nothing to start early
    for); when a task's start nudge and heads-up land on the same minute
    you get one alert, not two; and points already in the past are
    dropped, so a late-created task never fires a burst of stale alerts.
  - Each reminder is its own notification and is never bundled into a
    group, so simultaneous alerts — and one task's own reminders — stay
    readable instead of overwriting each other.
- The reminder channel description now spells out the three reminders
  and the 15-minute overdue repeat.
- The due quick-picks no longer stop at "Today", which left the mandatory
  time to be set by hand. They are now **reminder presets** — remind me in
  1h / 3h / 8h, or by the end of today — and each fills the date *and*
  time together. They are counted from the reminder, not the due time: the
  "start now" alert fires `estimated_minutes` before due, so the estimate
  is added to the offset and the due time lands that much later. "End of
  today" is wall-clock (23:59, with its heads-up 5 minutes before), and
  "Tomorrow" stays date-only, because "tomorrow at what time?" is worth
  asking.
- Repeats are now real values instead of a sentence: **every N
  days/weeks/months/years** (N = 1-28), or a **custom condition** for the
  rules that genuinely need words ("mon-fri only", "daily, skip
  Wednesdays", "end of every month"). The task editor replaces the
  free-text box and its four chips with a count, a unit, a custom tickbox
  and the custom text; a blank count means the task doesn't repeat.
  Existing tasks were migrated: plain cadences ("daily", "every 5 days")
  became structured repeats, and the rules carrying an exception ("mon-fri
  only", "daily, skip Wednesdays", "end of every month") kept their exact
  words as a custom condition.

## [4.5.1]

- FIX: recreating a completed task no longer throws away its due time
  (issue #148). Completing a task opens a prefilled draft with only the
  date blank — name, details, estimate, repeat rule, parallel flag and
  the time you set are all carried over. The draft says so in-line, and
  an explicit "clear due date" still drops the time with it.
- Agent-side repeat rollover (MCP `follow_up` + skill contract) now keeps
  `due_time` identical and advances only the date, instead of inviting a
  recomputed time to drift between occurrences.
- Tasks created before times were required keep reading back an empty
  time rather than an invented one, and become valid again on first edit;
  the skill tells the agent to ask for a time instead of guessing.

## [4.5.0]

- FIX: task widget load error on Android 16 / OxygenOS (issue #137) —
  root cause was a single decorative 1dp divider `View` in the widget
  layout; removing it makes the widget render again. The temporary
  diagnostic style ladder is gone: the widget is back to two modes,
  the scrolling list (default) and plain rows, with the view switched
  in its settings screen.
- Task widget rows carry explicit per-row taps instead of the mutable
  pending-intent template, and widget text colors are concrete
  day/night values rather than theme attributes.
- Widget settings screen rebuilt: live preview of the placement, grouped
  cards, segmented choices for the shown slice and row style, switches
  with explanations, and a sticky Cancel/Save bar.

## [4.4.4]

- FIX: the task widget's 1dp divider `View` is the element this launcher
  rejects outright — the style ladder isolated it (C and D1 render, D2
  fails, and D2 only adds that separator). Removed for good; the ladder
  continues with the empty-state text, header toggle and settings tap.

## [4.4.3]

- DIAGNOSTIC: each widget style step (D1-D5) now inflates its own
  layout, byte-identical in the header to the known-good style C and
  adding exactly one element — previously the later elements were
  merely GONE in a shared layout, so a failing step did not isolate
  its own element (issue #137).

## [4.4.2]

- FIX (attempt) for the task widget load error (issue #137): the widget
  is rebuilt on the exact chrome the bisect proved renders, with a
  diagnostic style ladder (C, D1-D5, E). Each D step has its own
  layout, byte-identical to C in the header and adding exactly one
  element — task rows, divider, empty-state text, header view toggle,
  title-to-settings tap — so the first failing step names the culprit. The platform Button is gone for good (its default style
  resolves theme attributes against the host's theme), as are the
  theme-attribute text colors; divider and toggle return only as
  diagnostic steps.
- Task widget settings (view, density, due line) move into the widget's
  settings screen, reachable from the Task Manager; the header shows the
  current view name.

## [4.4.1]

- FIX: task widget load error on some launchers (issue #137) — the
  header's view toggle is a TextView instead of a platform Button,
  whose default style resolves theme attributes against the host's
  theme when a widget is inflated. The bisect (styles A–E) showed the
  working styles contained no Button; this was the difference.

## [4.4.0]

- DIAGNOSTIC: task widget display settings gain a style ladder (A–E)
  that swaps progressively simpler widget layouts — one text label up
  to the full scrolling widget — to identify which piece a launcher
  rejects (issue #137). Default is the full widget; the styles are
  removed once the cause is found.

## [4.3.1]

- FIX: task widget load error on some launchers (issue #137) — widget
  text colors are now concrete day/night values instead of
  `?android:attr/textColor*` theme attributes, which a host that
  inflates widget layouts with a bare theme can fail to resolve.

## [4.3.0]

- Task widget: the complete-ring drawable uses a concrete day/night
  color instead of a theme attribute, and direct collection rows carry
  explicit per-row taps instead of the mutable template + fill-ins —
  both were host-sensitive pieces of the widget load path (issue #137).
- Widget display settings gain a "Scrolling list" toggle: off renders
  plain rows with no collection, template, or service bind, which
  isolates a collection-binding failure from the rest of the widget.
  Off by default while #137 is open; the collection path is unchanged
  and is the intended end state.
- Widget diagnostics (Settings → About) capture system-wide log
  alongside our own — a host-side widget failure is thrown in the
  launcher's process and is invisible in ours. Reports are capped,
  filtered to widget signatures, and secret-redacted; the report can be
  saved to a file for upload, and copy carries the same content.
  Adds a best-effort "Clear system log" action.

## [4.2.4]

- FIX: task widget load error on some launchers (issue #137) — direct
  collection rows now carry explicit per-row taps instead of the
  mutable template + fill-ins. Same taps, zero functional loss.

## [4.2.3]

- FIX: task widget load error on some launchers (issue #137) — the row
  complete-ring drawable used a theme attribute that fails to resolve
  in certain widget hosts; it now uses a concrete day/night color.

## [4.2.2]

- Task UI for narrow screens: detail sheet stacks label above value so
  nothing wraps mid-word, and the task dialog is a single scrolling
  column with section headers, quick chips (Today/Tomorrow, minutes,
  repeat presets), and a Save hint until all required fields are set.

## [4.2.1]

- FIX: task widget on Android 16 — service-backed collections broke
  there, so API 31+ devices now get rows directly via
  RemoteCollectionItems (no service bind); older devices keep the
  legacy factory path.

## [4.2.0]

- Widget diagnostics can be saved to a file and shared for upload
  (Settings → About), with a larger redacted log slice than the
  clipboard variant. Factory throwables are recorded and crash log
  lines surface first, so an on-device widget crash names itself
  without adb.

## [4.1.0]

- Widget hardening: one bad placement can no longer abort the initial
  render for the rest, and Settings → About gains a Widget diagnostics
  card (placement state plus one-tap copy of recent device log, so
  widget failures are debuggable without adb).

## [4.0.0]

- BREAKING: tasks require every field except Repeats — name, details,
  due date + time, estimate, and the parallel tickbox. The agent and app
  collect them all up front; old versions that create near-empty tasks
  get a plain error instead. Repeat-less one-shot tasks still work.
- Task due notifications carry the task: friendly due line + estimate in
  the collapsed text, description + due + estimate + repeat in the
  expanded view, and a Done action that completes inline (reuses the
  widget trampoline — no app open).
- Tasks gain a "Can run in parallel" tickbox (list badge, detail line,
  reminder text, agent tools) marking tasks that can run alongside
  other tasks.
- New/edit task dialog: due date and time are picked (calendar + clock,
  Today/Tomorrow shortcuts), not typed. Completing a task opens a
  prefilled draft with the date cleared, so recreating means picking a
  fresh date.

## [3.20.1]

- Task Manager bug fix: open tasks no longer render as completed — JSON
  `completedAt: null` was coerced to the string `"null"` by `optString`
  (all string fields now parse through a null-guarded helper), which also
  restores the Overdue/Today date grouping.
- Task Manager looks: flat rows with dividers instead of Card-per-row,
  friendly due lines (`Today, 09:00`, `Tomorrow`, `Mon 29 Sep`),
  section headers with counts, dim + strikethrough for done rows.
- Task widget: the error view names the failure reason and taps to retry,
  and one wedged placement can no longer abort the rest.

## [3.20.0]

- Skills/Tools UI: rows tap to expand the full description and complete
  tool list, each assistant gets a totals header (skills / toolsets /
  tools / MCP servers) as a context-load proxy, explicitly-off toolsets
  stay visible with an Off badge, and an explicit `configured: false`
  adds a "Not configured" badge (invisible otherwise).
- All displayed times are pinned to IST: chat/thread/project stamps, task
  today-comparisons, due-reminder parse/compare, and the Settings last-sync
  stamp (previously raw UTC ISO) render through one `Asia/Kolkata` zone.

## [3.19.0]

- Chat feel and control: auto-scroll pins to the latest message (a manual
  scroll-up unpins and reveals Jump-to-latest), Regenerate resends without
  the last reply, stopped replies are marked with Continue + Regenerate,
  and the composer stays live mid-stream with Queue send.
- Message substance: assistant text is selectable, reasoning traces render
  in a collapsible Thinking section, every reply carries its serving model
  in the meta line, and user messages support edit-and-resubmit (Replace
  with drop-turns confirmation, Fork to a new thread).
- Deferred: code-block copy buttons (needs a version-pinned mikepenz
  components override) and the TalkBack/keyboard/reduced-motion pass.

## [3.18.0]

- Usage display: every assistant reply carries its token report
  (`~1.2k tok`, persisted per message), and each thread shows a header
  with the thread total, current context size, counted turns, and
  replies without reports. The header reconciles against the gateway
  session total (the multi-device truth) and notes the first-turn
  baseline (SOUL + skills + tools). Settings totals gain a cached-tokens
  row. No cost UI — the gateway reports no real pricing yet.

## [3.17.1]

- Chat reuses one stable gateway session per conversation thread instead
  of minting a session per turn, so server-side titles, token/cost
  accounting, and compression read per conversation. Tool/skill chips
  still backfill correctly: the post-turn fetch slices to the last turn
  only.

## [3.17.0]

- Widget completes tasks inline: a ring button on every row finishes the
  task without opening the app, row taps deep-link into the detail sheet,
  and the header cycles Open/Done/All per placement. Display settings
  (comfortable/compact density, due line) live behind a tap on the title.
- Task Manager groups rows by day (Overdue/Today/Tomorrow/This week/
  Later/No due date) behind a Day groups chip, and a bell toggles
  due-time reminders that fire a notification deep-linking to the task.

## [3.16.1]

- Task widget no longer risks a load error on slow/cold starts: the
  collection factory's fallback fetch is capped at 10s and never throws
  (it runs on the AppWidget binder thread, where the shared 30s
  timeout could stall the host bind).

## [3.16.0]

- Task widget redo: rounded card with dark-mode surface, header divider,
  and a scrollable task list that fills any placement at/above the 3x2
  minimum — no row cap, no "+N more", every task reachable by scroll.
- Task Manager redo: compact rows (checkbox + name + one due line,
  overdue in red) with a detail bottom sheet holding the full
  description, due, estimate, repeat, and history plus
  Complete/Reopen, Edit, and Delete. Search across name/details,
  sort by due date / name / newest / estimate, and a result count.

## [3.15.0]

- Task widget is dynamic: 3x2 minimum, resizable both ways, with the
  row count adapting to placement height (2 rows at 3x2, up to 6),
  a "+N more" overflow line, and due labels on wide placements.

## [3.14.1]

- Tools screen no longer lists each MCP server twice: derived server
  rows now show only when the gateway doesn't already list the server
  as its own toolset (4 servers showed as 8; 5 with project-manager).

## [3.14.0]

- Tools move out of Skills into their own sidebar section, with the
  same per-assistant picker, search, filters, and sorts.

## [3.13.1]

- Sidebar scrolls: the drawer and rail no longer cut off entries on
  short screens.

## [3.13.0]

- Projects are now a shared server board: the app's Projects tab reads
  and writes the `projects` collection over `/api/projects`, and the
  assistant manages the same rows over the new `project-manager` MCP
  (Todo/Ongoing/Paused/Done, permanent). Local `tasks.json` imports once
  on first launch, then is retired.

## [3.12.1]

- Update notes render as Markdown (no raw `#` markers) and come from a
  human-written changelog — no more auto-generated commit hashes.

## [3.7.0]

- Conversations show which tools and skills were used: a live `Using …`
  indicator while the reply streams, and a per-reply `Tools:` / `Skills:`
  line that persists with history and exports.

## [3.6.1]

- Renamed the Portfolio section to Resume and Portfolio (labels only).

## [3.6.0]

- Skills screen split into Skills (Default vs Custom) and Tools (Default
  vs Custom MCP), each with search, origin filters, and sorts.

## [3.5.3]

- Chat header subtitle ellipsize; message input rides above the keyboard.
