# Implementation Log — 2026-07-20 initial build

Chronological record of how this repo was built (single session).

## 1. Research
- Read electron-mssql-app completely (server.js, main.js, configStore.js, renderer).
- Deep-scanned erp-connector (all packages, routes, config, CI, installer).
- Findings and plan written to `PLAN.md` (root).

## 2. Port (commit 1608f24)
- Copied erp-connector tree: `internal/` verbatim, `cmd/erp-connector` →
  `cmd/digi-erp-connector`, `cmd/erp-connectord` → `cmd/digi-erp-connectord`,
  `assets/`, `.github/`, accurate docs only (README/config.md/gui-migration.md
  were stale in the old repo and were rewritten instead of copied).
- Bulk import rewrite: `"erp-connector/...` → `"github.com/digitrade-e/digi-erp-connector/...`.
- Regex rename with negative lookbehind `(?<!digi-)erp-connector` →
  `digi-erp-connector` for service name, AppName, binary-discovery globs,
  log messages. User-agent strings set to `digi-erp-connector/...`.

## 3. Deletions
- `internal/api/handlers/sql.go` + `sql_test.go` + `internal/api/dto/sql.go`
  (the raw-SQL endpoint). `ensureEOF` moved to `handlers/json.go`; the binder
  logic (normalizeParamValue, detectIntegerParams, stripStringLiterals,
  collectRecordsets) moved into `internal/queries`.

## 4. New package: internal/queries
- `store.go` — JSON registry, RWMutex, atomic writes (temp+rename, 0600),
  name validation (≤200 chars, no control/`/`/`\`), legacy-array-params
  tolerance in `Definition.UnmarshalJSON`.
- `binder.go` — `BuildNamedArgs` (sorted, `sql.Named`), forced-string params,
  `InferStringValue`, integer hints for TOP/OFFSET/FETCH.
- `runner.go` — timeout + row cap + multi-recordset; plain-DML-without-OUTPUT
  detection routes to ExecContext for real rowsAffected.

## 5. New/changed API
- Handlers: `custom_sql.go` (CRUD), `sql_queries.go` (runner),
  `send_order_status.go`; DTOs in `dto/queries.go`.
- `middleware/auth.go`: `subtle.ConstantTimeCompare`.
- `middleware/ratelimit.go`: per-IP token bucket, 4096-bucket cap with idle
  eviction.
- `server.go`: full route table (see docs/api.md), requires QueryStore,
  builds Runner from `cfg.Queries`.
- `cmd/digi-erp-connectord/app.go`: loads the store from
  `DataDir()/queries.json` at startup.

## 6. Rebranding of ship artifacts
- `assets/installer/digi-erp-connector.iss` — new AppId GUID, new names,
  service `digi-erp-connectord`; `launch-admin.vbs` updated.
- `release-windows.yml` — new binary/installer names; dropped the stale
  "MinGW for Fyne" step (walk needs no cgo).
- Fresh `CLAUDE.md`, `README.md`, `docs/saved-queries.md`, `docs/api.md`;
  ported accurate docs (architecture, security, printing, autostart,
  pdf-email, hasavshevet-send-order) with renames.

## 7. Tests added
- `internal/queries`: binder (hints, coercion, forced strings, inference,
  isPlainDML), store (CRUD, partial update, validation, electron-format
  round-trip), env-gated `TestMigratedFileParses` (real-file validation).
- `internal/api/handlers/custom_sql_test.go`: full CRUD flow over httptest,
  409/400/404 paths, runner fails closed without DB.
- `internal/api/middleware/middleware_test.go`: auth matrix, burst/refill,
  429 response.
- `internal/api/server_test.go`: route-table registration (mux panics on
  conflicts), QueryStore requirement.

## 8. Toolchain
No Go on this machine; installed Go 1.26.5 (zip) to `C:\Users\digi\tools\go`.
`go build ./...`, `go vet ./...`, `go test ./...` all green; both release-style
binaries build (GUI with `-H=windowsgui`).

## 9. Publish saga (worth remembering)
- First push rejected: stored OAuth token lacked `workflow` scope (repo
  contains `.github/workflows/`). GCM interactive re-auth is impossible in
  this environment (no TTY, `/dev/tty` unavailable even via `!`).
- Solved with a classic PAT (repo+workflow) pushed via token-in-URL; token
  then embedded in the local remote URL for future pushes (see 04-operations).
- Branch renamed master → main (CI triggers on main), default branch set via
  GitHub API, remote master deleted.
- CI ran end-to-end on first push: tag v1.0.0 + released installer.

## 10. PDF/print/email removal (2026-07-20, after v1.0.2)
User requested deletion of everything related to PDF & Email settings; scope
confirmed as the full subsystem. Deleted: internal/pdf, internal/print,
internal/email, hasavshevet/pdf_hook.go, cmd GUI pdf_settings.go + its
button/handler, PDFConfig/SMTPConfig + defaults, app.go hook wiring +
printer-validation helpers, installer print-binary entries, workflow
PDFtoPrinter bundling step, docs/printing.md + docs/pdf-email.md.
go mod tidy dropped chromedp + go-mail. Kept: PostOrderHook interface,
CustomerEmail DTO field (wire compat). All builds/tests green.

## 12. Production cutover on the b4l box (2026-08-05)

Replaced the still-running electron-mssql-app connector with digi-erp-connectord
on this machine. Full detail in `04-operations.md`; sequence and findings:

1. **Merge audit first.** Diffed every erp-connector `.go` file against this repo:
   31 identical bar import paths, 3 differing only by the documented PDF/print/email
   removal, missing files exactly the deliberate deletions. All electron logic
   present except `/api/ping`, `/api/test-connection`, the two sample routes and
   `POST /api/query`.
2. **Discovered the real deployment**, which contradicted assumptions: the live API
   was on **port 8082** (not 3001), bound to all interfaces with a firewall rule
   opening it to the LAN, authenticated by **JWT** — and digi had no `config.yaml`
   at all, so its service had never started.
3. **Built the compat layer** (see decision 10b) — `internal/legacyauth` (hand-rolled
   HS256, no new dependency), `AuthWithLegacy`, the five legacy handlers,
   `queries.ValidateReadOnly`, config `legacyCompat` + `db.encrypt`/
   `trustServerCertificate`. New tests: `legacyauth/jwt_test.go`,
   `queries/readonly_test.go`, `queries/normalize_test.go`,
   `api/legacy_compat_test.go`.
4. **Ran both connectors side by side** (old on 8082, new on 8092) and diffed the
   response of all 25 saved queries. That comparison is what found the row cap,
   datetime and decimal problems (decision 10c) — none were visible from reading
   code. `Lable Recommended` appeared to differ until an old-vs-old run at the same
   instant proved it was live data changing (a sale between calls).
5. **Cut over** with an auto-rollback script: deploy binaries, switch `apiListen`
   to `[::]:8082`, stop electron, remove its HKCU Run entry, start the service,
   probe `/auth/token` + `/api/health`, roll back to electron on any failure.
   Downtime 16:35:05 → 16:35:09, **~4 seconds**.
6. **Hardened the service**: `depend= MSSQL$WIZSOFT2017` and restart-on-failure,
   because the daemon aborts when the DB is unreachable at startup whereas the
   electron app did not (decision in 04-operations).

Toolchain note: `cmd/cutover-seed` was added to write config.yaml, store the DB
password through DPAPI and import queries using the app's own code paths, so the
on-disk formats could not drift from what the daemon reads.

Gotcha worth remembering: PowerShell 5.1 strips double quotes when passing a
string to a native exe, so `curl -d '{"a":1}'` silently sends invalid JSON. This
produced a completely bogus first test run (every endpoint 401). Pass bodies with
`--data-binary "@file"`.

## 11. Saved-query migration (commit 646689e)
- Real data found at `%APPDATA%\electron-mssql-app\custom_sql_data.json`
  (25 queries) and copied to `%PROGRAMDATA%\digi-erp-connector\queries.json`.
- Parser initially rejected it: electron stored `"params": []` for
  "no defaults". Fixed via tolerant UnmarshalJSON; validated all 25 queries
  parse; committed + pushed (auto-released v1.0.1).

## 13. DRY/KISS refactor (2026-08-05, branch refactor/dry-kiss)

Requested straight after the cutover. The directory layout was already close to
idiomatic Go, so nothing was reshuffled for its own sake; the work went into
duplication, naming, missing tests and the bugs those turned up.

1. **Baseline commit first** — the exact bits running in production, so the
   refactor had a rollback point (plus a filesystem snapshot in scratch).
2. **atomicfile** — `config.Save`, `secrets.Set` and `Store.persistLocked` each
   had their own temp+sync+rename. Consolidated with tests. Found: `secrets.Set`
   returned the nil encrypt error on a failed rename (silent failure), and all
   three removed the target before renaming (window with no file at all).
3. **Handlers** — seven copies of the same 12-line decode ritual and five
   identical 1 MiB constants became `decodeJSONBody` + `maxRequestBody`.
   `internal/api/utils` → `internal/api/respond` (`respond.JSON`/`respond.Error`,
   69 call sites). `/api/test-connection` stopped comparing `err.Error()` to the
   string `"EOF"`.
4. **Tests** — config, db and secrets had none. Data dir resolves through
   PROGRAMDATA, so `t.Setenv` redirects it and tests can never touch a live
   install. Notable: the DSN encrypt/trust options added at cutover were
   completely untested until now.
5. **Line endings** — git stored LF while `core.autocrlf` checked out CRLF, so
   `gofmt -l` flagged all 52 files and hid real problems. `.gitattributes` pins
   LF; with the noise gone exactly 4 files were genuinely misformatted.
6. **GUI split** — 683-line `main.go` → five files by responsibility. Found two
   dead-code bugs: `main()` re-checked an already-returned error instead of the
   config-load error (so a corrupt config.yaml was never shown in the window),
   and `onStartServer` branched on `runtime.GOOS` inside a `//go:build windows`
   file. Verified the window reaches its run loop with the data dir sandboxed.

**Deployed 2026-08-05 17:37** (commit 3567157), ~6s downtime, verified by
before/after response capture rather than by spot checks:

- captured all 25 saved-query responses plus 13 endpoint probes from the running
  production *before* the deploy, normalised (rows as sorted `key:type=value`)
- deployed with auto-rollback to the previous binaries on any failed probe
- captured again and diffed: **37 of 38 byte-identical**. The only difference was
  `/api/ping`'s `ts`, 85 seconds apart — the gap between the two captures.

That is the right test for a refactor: it proves nothing observable changed,
which spot-checking endpoints cannot. Scripts: `scratchpad/capture.ps1`,
`cutover-backup-2026-08-05/deploy-refactor.ps1`; the replaced binaries are kept
as `deploy-backup-2026-08-05-refactor/*.previous`.

## 2026-08-09 — credential exchange restored as a feature (`feature/auth-exchange`)

Same day as the legacy deletion, and a direct consequence of it: erp-manager
replied that it cannot drop the login/password fields
(`docs/connector-adaptation-plan.md`), so the connector implements §3 and §4 of
that plan. Decision and rationale: `.claude/docs/02-decisions.md` §15.

What was built:

- `internal/auth` — the HS256 signer recovered from `949f4fc^:internal/legacyauth/jwt.go`,
  renamed and re-documented as a supported package, plus `NewSecret()` (32 random
  bytes, hex) and `NewPassword()` (18 bytes, base64url).
- `config.AuthConfig` with `Validate()` and `TTL()`. `Validate` is called by both
  `api.NewServer` and the GUI's `readFormConfig`, so the two cannot drift.
- `handlers.NewTokenHandler` (`POST /auth/token`, registered only when enabled)
  and `handlers.NewPingHandler` (`GET /api/ping`, always registered, no DB touch).
- `middleware.AuthWithExchange` — static compare first, then signature. `Auth`
  remains as the single-credential wrapper.
- First-run secret generation in the daemon: if `auth.enabled` and the secret is
  blank, generate and `config.Save`. Logged as having happened, never with the
  value.
- GUI: a **Credential exchange** section with generate buttons for the password
  and the secret, and a show/hide toggle; `cutover-seed -auth-user/-auth-password/-auth-ttl`
  for headless provisioning, which prints the credentials to hand to the backend.

Verified on a sandboxed instance (`PROGRAMDATA` redirected to a scratch dir,
port 18099, production on 8082 untouched): exchange → 200 with `access_token`;
`digitrade`/`123456` → 401; issued token and static token both → 200 on
`/api/custom_sql`, which is still a bare array; wrong token → 401; ping → 200
with both credentials and 401 with none; `POST /api/query` → 404. Then the secret
was blanked and the daemon restarted: it generated a new one, persisted it with
the rest of the config intact, issued against it, and rejected the token from
before the regeneration.

Not deployed. b4l stays on 1.0.4 until erp-manager updates ClientConnection rows
67 and 76 — see `.claude/docs/04-operations.md`.

## 2026-08-09 (later) — the static bearer token removed (v1.0.16)

Two follow-ups to the exchange work, both driven by the operator looking at the
result and saying it still offered more than one way to authenticate.

**v1.0.15** replaced the GUI's bearer-token field and "exchange enabled"
tick-box with a single *Authentication method* dropdown that shows only the
selected method's fields.

**v1.0.16** removed the static token altogether. Gone from `config.Config`
(`bearerToken`), from `AuthConfig` (`Enabled` — the block is no longer
optional), from the GUI, from `cutover-seed`, and from the middleware, which now
takes a verifier and nothing else. `NewServer` requires a valid `auth:` block and
always registers `/auth/token`.

Test surface changed with it: `TestBothCredentialsAreAccepted` became
`TestOnlyAnIssuedTokenAuthenticates` (the password, the signing secret, a
foreign installation's token and JWT-shaped garbage all 401), and
`TestExchangeAbsentWhenDisabled` is gone — it cannot be disabled.

Verified on a fresh sandboxed install seeded by `cutover-seed -auth-user`:
config.yaml contains no `bearerToken` key at all; the exchange returns 200 with a
token; that token gets 200 on `/api/custom_sql` and `/api/ping`; a wrong token,
an absent header and bad credentials all 401; `/api/query` 404.

The cost, recorded in decision 17: every probe now does a login round-trip, and
the B2B backend's pre-provisioned-static-token mode no longer works against this
connector.

## 2026-11-16 — plan 086 B2: link diagnostics and upgrade over the link (for v1.0.29)

Digitrade plan 086 (every connector operation through digi-mcp), builder B2, branch `feat/086-link-commands`:

- `provision logs` (C4): server/link/ui logs and both services' Event Log, redacted on the box, ≤ 900 KiB; files read by
  handle only (new `dataacl.OpenRead`/`PlainDir`).
- `provision state` (C4): read-only diagnostics in one object (services, daemon queue, config vs start and model,
  order/receipt numbers and indexes, pickup folder, TLS, link.yaml, disk).
- `link-status` (C5), answered by the link; the data path re-reads the daemon's address per stream (`DaemonWatch`) —
  the "apply moved the port, the link is stranded" bug — and the link now starts without config.yaml (a fresh install
  could not start it at all).
- `upgrade` / `upgrade-result` (C8, decision D2): official newer releases only, setup digest = envelope = SHA256SUMS,
  a detached runner (copy of the link in DataDir\upgrade\<ticket>\) writes DataDir\results\upgrade-<ticket>.json;
  the release workflow now lists the setup in SHA256SUMS.

## 2026-11-16 — plan 087 C1: document rules and named counters (for v1.0.30)

Digitrade plan 087 (DIG-1563, the answer to July's proposal — Jira comment 17522), builder C1, branch
`feat/087-document-rules`:

- **Named counters** (`config.documents.counters`, `hasavshevet/counters.go`): today's `lastOrderNumber.json` and
  `receiptNumber.json` adopted in place (`store:`), others in `DataDir\counters\<key>.json` `{"last":N}` failing
  closed; one meaning, last issued. Implicit keys `orders` / `receipts` while none is configured.
- **Blockers fixed:** recovery and the "never at or below the highest" guard per counter over its range (queue and
  receipt writer) — the research's "second counter in another range" test fails with a global highest (mutation
  checked); the order counter stops at 999 999 999; with counters configured a missing `lastOrderNumber.json` is
  `ErrCounterMissing`, never 1.
- **Disjoint ranges per box** (all counters) instead of re-keying the job id / status / history / re-queue check by
  counter+number: one check in `ValidateDocuments` and in the commands, against a wire change of `jobId` and of the
  history layout troubleshooting relies on.
- **Typed folders** (`config.documents.folders`): closed name grammar, layout per folder, validated in
  `ValidateOrders` (daemon, `CheckConfig`, GUI save); provision adds the box checks (exists, not a link/junction,
  outside the data directory, link-mode path rules).
- **`POST /api/v2/sendOrder`** with `documentRule {v:1, temporary, folder, counter}` (strict), frozen in the order
  index entry at reservation (409 on another rule), 503 `COUNTER_EXHAUSTED`, 202 echo `{counter, number, fileName,
  folder}`; ruled orders are written model (a) into their folder (pattern-aware "taken" scan, history keeps
  `IMOVEIN_<n>.doc`). `/api/sendOrder` unchanged.
- **Read routes** `GET /api/counters`, `GET /api/documents/capabilities`; no write route (pinned).
- **Signed commands** `counters` / `documents` (+ `-check`), link entries in `commands_087.go`, not sealed.
  `start-from` stops the service, re-reads, sets (receipt counters under `writer.lock`), restarts, proves — chosen
  over a handoff to the running daemon because its only channel is the API, which the data path reaches from loopback
  with a credential the B2B shop holds. A counter store is never in a pre-image.
- **Receipts:** no documentRule (frozen body, strict decoder); `documents.receipts {folder, counter}` binds them; the
  bound folder's path replaces `sendReceiptDir`.
- `state` reports `counters` and `folders`.
- Downgrade below v1.0.30 is forbidden once `documents` is set or a ruled order was taken (lenient YAML ignores the
  block; the strict index decode refuses the `rule` field).

## 2026-11-16 — plan 087 security reviews: two rounds of fixes on PR #16

First review (M1, m1–m13): only administrators may write to a document folder (`dataacl.FolderWriters`; commands
refuse, the daemon refuses typed folders behind the link); no relative counter store path; no device-name keys; a
repeat is answered by its frozen rule before the box's keys are checked; `counters range` keeps in-flight entries;
any folder change waits for in-flight work; `GET /api/counters` error codes; no production counter into a test
folder; no test/production nesting, no stem ending in a digit; unreadable entries refuse the counters command; the
downgrade danger documented; the counters route cached; restore runs the guards; link-mode path spellings.

Second review (R1–R5, R7, R8; R6 is a follow-up): `folder_writable` only for a folder a command adds or moves (R1a);
`documents.trustedWriters` — the ERP's own accounts, resolved on the box, never counted (R1b); the `folder-acl` command
— a lock-down by handle with a sha256-addressed pre-image and a restore that takes only that (R1c); the test flags
frozen in the rule (R2); the daemon's folder guard reads ACLs in the background and again (R3); object, callback and
conditional allow entries count as writers (R4); the cache generation moves after the store (R5); the in-flight guards
refuse unreadable entries (R7); `documentRule.temporary` also as text (R8).

Third review (T1–T5, m1–m3), round 4: **a lock-down never grants** — `dataacl.MaskDACL` lowers each entry's own DACL
in place (SYSTEM/Administrators/TrustedInstaller unchanged, a trusted writer ∩ Modify, anyone else ∩ read & execute,
generic rights mapped, emptied entries dropped, deny/conditional/object entries kept, no entry ever added; the folder
cut from its parent with its inherited entries made explicit; an untrusted owner handed to Administrators), proved by
a property test over generated DACLs, with the check output per principal across the whole tree (T2, T4); trusted
writers count where code runs (sendOrderDir with an order importer, the receipt folder with a receipt importer, the
importers' folders), `folder-acl` refuses folders holding importer files or executables, and the daemon reads the
importer before each run — behind the link a writable one is `503 IMPORTER_WRITABLE` (T1); document folders are judged
where Windows resolves them — no reparse point on the path, never in or holding the system, profile, ProgramData,
install or data folders, never in an AppData — and `folder-acl` judges the handle's final path too (T3); `state` lists
the recorded pre-images (T5); the guard reads in parallel with a 10 s bound per read (m1); a refused receipt folder
skips the recovery scan (m2); `acceptUnreadable` is one total per command (m3).

## 2026-11-16 — plan 088 A: managed auto-update (for v1.0.31)

Digitrade plan 088 (the box upgrades itself to a release a person approved once), builder A, branch
`feat/088-auto-update`:

- `pkg/linkproto/policy.go` (pushed first, commit 962048e, which the relay and digi-mcp pin): the signed
  `UpgradePolicy` of plan 088 §3, `SignPolicy` / `VerifySignedPolicy` / `VerifyPolicy` (canonical bytes only,
  domain-separated signature), `ActiveAt`, `Applies`, `MostSpecific`, `Effective`, window `Start` / `NextStart` in box
  time, `PolicyDelivery`, the signed `Report`, stream types `P` and `R`.
- The link: policy streams verified at the epoch floor and kept per scope in `link\policy.json` (seq never lower, fail
  closed); signed reports, only to a relay that sent policies, at most five a minute; the scheduler (10 min ± 1) runs the
  upgrade command's own path in the policy's window with the queue idle — one attempt per window per target, a
  rolled-back target stopped until a newer policy; `link\autoupgrade.json`; `link\session.json`; `link.yaml
  autoUpgrade`.
- The runner: health within `healthMinutes` and one rollback to the exact build replaced (release SHA256SUMS + the
  recorded `fromSha256`), closing plan 086's review m10; before each setup it ends the installed GUI in every session
  (digi-mcp G-143: Inno's `/CLOSEAPPLICATIONS` cannot reach another Terminal Services session — GROOPY's failure).
- `link-status` and `state` show the policies, what decides, the next check, the last automatic upgrade.

## 2026-11-16 — plan 088: the security review's fixes (D8–D13, B1, M1–M3, m1–m7, m9–m11, m16, m17)

Same branch, before any merge (v1.0.31 is unreleased, so the policy format changed in place, `v` still 1). The review
(B1, M1–M4, m1–m17) found that a rollback could install whatever the network served, that the relay's tenant/ring
could undo holds, that a later hold did not brake a more specific target, that a rollback had no data floor; plan 088
§2b decided D8–D13.

- `pkg/linkproto` (commit fcd0277, which the relay and digi-mcp re-pin): scopes `all` / `boxes:[ids]` (D9; ring,
  tenant and box scope types removed), `rollbacks` on a policy and `rollback` on `UpgradeSpec` (D8), `Decide` (D10:
  the most specific decides, an expired policy holds for its scope, a hold issued at or after a moving policy wins),
  seq ≤ 2³¹−1, lifetime ≤ 90 days, a window ≥ healthMinutes + 30 min (D13, m16, m17), new outcome and why codes.
- The runner: rolls back only to a signed digest (B1), never below `DataDir\format-floor` (D11, new
  `internal/formatfloor`, raised by the daemon and the link at start), and keeps the new build on a link-only failure
  while the relay is not ready (D12); checks the order queue again right before the setup (m6); ends windows
  through the handle it checked (m5); resumes the health check once after a restart (m7, `health.json`).
- The link: the relay's statements are information only (M1); deliveries coalesced, writes and kicks only on a
  change (m2); seq floors in the secrets store, never pruned, judge every policy (m3, m4); a retired key's floor no
  longer binds (m1); stops and failures tallied apart from the attempts (m10); `knownSetupSHA` at the epoch floor (m11).
- Not here: M4, m13–m15 are digi-mcp's; the relay's 90-day cap comes with its linkproto re-pin; m8 (a CI contract
  test for the health probe's fields) and m12 (binding a policy to a relay) are open.

## 2026-11-16 — plan 088: the second security review's fixes (N1, N5, N10)

The re-review of `1aed12f` found every round-1 finding fixed and one new MAJOR; `pkg/linkproto` is unchanged (the relay
and digi-mcp stay pinned at `fcd0277`):

- N1: the DPAPI floor record keeps, per scope key, the signed policy that set the floor (its exact bytes); `loadHeld`
  makes the floors the authority and `policy.json` their mirror, so a reinstall (which deletes `link\`) loses no
  expired list hold and no expired brake — the relay never delivers an expired policy again. A kept list comes back
  only when it names the box's id.
- N5: D12 asks the relay's `/readyz` (200 only while its registry answers), not `/healthz`.
- N10: a deferred ticket keeps its checked setup; the next attempt at the same release and digest takes it.

## 2026-11-16 — plan 088: main (v1.0.30) merged in; plan 087's fourth review's minors (R4-1, R4-3, R4-4)

- origin/main (fb93e4f, plan 087, v1.0.30) merged into `feat/088-auto-update` with a merge commit — no rebase:
  linkproto `fcd0277`, which relay 0.3.0 (in production) and digi-mcp pin, stays reachable and `pkg/linkproto` is
  byte-identical to it. Conflicts were docs only (both kept). `formatfloor.RollbackFloor` stays `1.0.30`: v1.0.30
  introduced the counter and order-index formats, and plan 088 changes no format a v1.0.30 daemon reads.
- R4-1: behind the link `apply`'s `sendOrderDir` takes link mode's path rule, and a `sendOrderDir`, pickup or receipt
  folder that exists is judged by the path its handle resolves to (`System.FinalPath`, `dataacl.FinalDirPath`).
- R4-3: a guard re-check that does not finish in 10 s keeps the folder's last answer (no 503 every ten minutes on a
  slow domain controller); only a folder never read is unknown.
- R4-4: the importer guard reads the parameter file has.exe is handed (`OrderImporterFiles`, `ReceiptImporterFiles`).
- D12's comments now say what the relays serve: 0.3.0's `/readyz` checks its registry; 0.2.0's only said draining.

## 2026-11-17 — v1.0.32: plan 087/088 follow-ups (unattended; decisions recorded here)

Branch `feat/v1.0.32-followups` from v1.0.31 (775d937); a security review comes before any merge.

- **R6, the `inflight` command** (`provision/inflight_cmd.go`, `hasavshevet/inflight.go`, link `commands_v1032.go`;
  digi-mcp feature `inflight`): resolves ONE unfinished order (by `historyId`) or receipt (by `number`) as `fail`
  (no candidate file may exist — `may_be_written`; a place that cannot be looked at counts as written) or `done` (its
  written file or history copy must exist — `not_written`); CAS on `expect` (`entry_moved`), `entry_final`,
  `entry_busy` (the daemon's `GET /api/sendOrder/<n>` queued/running; a receipt's `writer.lock` held), `entry_missing`.
  Decisions: the run stops and restarts the service as `counters start-from` does, orders included (a concurrent
  re-queue of a retryable entry is otherwise possible); `expect` takes a string or `{state, configSha256}`; model (b)'s
  evidence is the history copy (the importer runs only after it; the live `IMOVEIN.doc` is not attributable); `done`
  takes the history copy alone, as asked, the check showing which files exist. Orders are resolved into values v1.0.31
  reads (`failed`/`written`, the change set and time in `error`) — no format floor; a receipt resolved as failed needs
  a new state (`failed`, `409 RECEIPT_FAILED`) and raises `DataDir\format-floor` to 1.0.32 when written — not the
  compiled RollbackFloor, so a box that never does keeps its rollback to v1.0.31.
- **Carry-over at lock-down** (`dataacl/carry.go`, `authz_windows.go`; `folder-acl` `carryOver`, answer
  `carriedOver`; proposed digi-mcp feature `folder_acl_carry_over`): ONE explicit allow per trusted writer per entry =
  AuthZ effective on the old descriptor ∩ Modify, only where the masking took some; inheritable only as far as the old
  DACL handed it down (a lower bound); none on an entry with a conditional entry for it; after the leading explicit
  denies. AuthZ failure → no carry-over, `carry_over_failed:` warning; resolved again before the run writes (refusal
  `carry_over_failed`). Property test; Windows test with a real local account.
- **m6's rest**: behind the link, image folders and importer files a command sets are judged where they resolve
  (`checkLinkedPaths`: reparse point → refused; an existing one must resolve to itself) — `image_folder_forbidden`,
  `importer_not_erp`.
- **m8**: golden contracts of what the v1.0.31 upgrade runner reads (`state`'s daemon fields, `session.json`).
- **ProtectTree / ProtectFile** keep the auto-inherited mark (templates carry P|AI|REQ); entries written before are
  not rewritten for it (the comparison ignores the mark — a one-time rewrite of the whole data directory was not worth
  it: its root is truly protected, so no propagation reaches it).

## 2026-11-17 — v1.0.32: the re-review's minors (at dfa8a31)

- **MINOR 1, `history_missing`** (`hasavshevet/inflight.go`): a delivered or imported file proves `done` only when its
  bytes equal a READABLE history copy's. Without one (missing, a link, unreadable) the connector cannot show the file
  is its own — it writes history first, so the file may be planted, or the legacy app's under the same number in a
  shared `herp` — and `done` answers `history_missing` (a new code rather than reusing `not_written`: the file IS there,
  and the fix is a check by hand, not a resend). The comparison streams both files (64 KiB blocks, sizes first), so the
  old 8 MiB read cap is gone and a large history copy compares instead of counting as absent.
- **MINOR 2, `acceptHistoryOnly` for model (b) only** (`hasavshevet/inflight.go` `historyOnlyOK`,
  `ErrDeliveryLeavesFile`): a typed-folder order (a frozen rule) or a model (a) order refuses the flag
  (`history_only`). Their delivery leaves the file, or the importer's `*.MASOFON2.BAK` rename of it, so history alone
  says the document never got there. Decision: the model is today's config, because the entry does not record it. A
  configured `sendOrderPickupDir` counts as model (a), the same test the view uses to decide whether to look for pickup
  files. Those two orders now have no remote way out on history alone (`fail` still answers `may_be_written` while the
  history copy exists). That is accepted: the fix is by hand, putting the history copy where the importer reads it,
  whose rename then proves `done`.
- **MINOR 3, no `folder_in_flight` in `folder-acl`** (`provision/folder_acl_cmd.go`: `folderACLIdle` removed, from
  both lock-down and restore). An ACL change touches none of SYSTEM's rights, and the connector writes as SYSTEM.
  Unfinished index entries are not in the running connector's memory. The one hazard is the restart afterwards, and
  `a.idle` already guards it (`orders_pending`). The refusal turned a reserved receipt in a refused bound folder into a
  dead end: Recover waits for the folder, the lock-down that would allow the folder refused, and `inflight` sends the
  receipt back to Recover. Decisions:
  - Restore loses the check too: it puts back recorded entries and SYSTEM's are as they were, so it cannot break a
    write either.
  - `acceptUnreadable` stays in folder-acl's input (digi-mcp may send it) but accepts nothing, since no index is read.
  - Test `TestFolderACL_LockdownLetsRecoverDeliverAReservedReceipt` runs the chain with the daemon's real
    `FolderGuard` (over the fake's writers) and receipt writer: refused → lock-down → start → delivered and `written`.

## 2026-11-26 — DIG-1551: a note per order line → IMOVEIN line71

- `details[i].note` on `POST /api/sendOrder` (and v2) is written to IMOVEIN **line71, פרטים בתנועה** (20 characters)
  of that line's record (`hasavshevet/line_note.go`, `stockMove.Details`). First caller: Groopy's B2B shop, whose
  buyers and reps write a note on a cart line.
- **Never cut** (Digitrade decision 2026-11-26): a note that does not fit is `400 VALIDATION_ERROR` `details[i]/note`,
  checked by the route before a number is reserved and again by the writer (`ValidateLineNotes`). Counted as written,
  like the header texts (line breaks ". " = two, quotes dropped); spaces only or a control character is refused.
- The legacy layout has no field 71 (width 0): `ValidateLegacyFit` refuses any note rather than drop it.
- `OrderLineItem.Note` is `omitempty`: a request with no notes writes the goldens' bytes and hashes as before (DIG-1291).
- Tests: `hasavshevet/line_note_test.go`, `handlers/send_order_line_note_test.go`.

## 2026-11-26 — v1.0.44: a line note takes only safe characters (DIG-1551)

- `lineNoteAllowed`: Hebrew letters, Latin letters, digits, space and `. , - / ( ) + :`. Anything else (line break,
  quotes, tab, `% & | ^ < > ! ; \`, niqqud, emoji) is a 400 `details[i]/note` naming the character, never stripped or
  converted. Why: operators of Hashavshevet's importer report that a line break or a special character in a free text
  breaks its BAT run (Digitrade, 2026-11-26). v1.0.43 converted line breaks to ". " and dropped quotes; no tenant had
  sent a note yet, so nothing changes for anyone.

## 2026-11-30: DIG-1741, a warehouse per order line → IMOVEIN line72

- `details[i].warehouse` on `POST /api/sendOrder` (and v2) is written to IMOVEIN **line72, מחסן בתנועה** (9 digits)
  of that line's record (`hasavshevet/line_warehouse.go`, `stockMove.WareHouse`). First caller: Groopy, whose agent
  orders take each item from its product line's warehouse (3 / 19 / 34).
- line72, not line12: line12 is the document's warehouse (a header field repeated on every row); line72 is the
  move's. A blank line72 is the document's warehouse, so the fallback (order-level `warehouse`, else 1) is
  Hashavshevet's own and a line without one is written as before.
- Parsed like the order-level `warehouse` (`parseWholeNumber`, shared now); refused with `details[i]/warehouse` before
  a number is reserved and again by the writer (`ValidateLineWarehouses`).
- Legacy layout (no field 72): a line warehouse equal to the document's is accepted, any other refused.
- `OrderLineItem.Warehouse` is `omitempty`: no line warehouses = the goldens' bytes and the same request hash.
- Tests: `hasavshevet/line_warehouse_test.go`, `handlers/send_order_line_warehouse_test.go`.

## 2026-11-30: the folder listing gives each file's size and modified time (DIG-1727)

- `GET /api/folders/list` adds `fileDetails: [{name, size, modified}]` per folder (`dto.FileDetail`,
  `files.ListFileEntries`): the same files as `files`, same order; `modified` is RFC 3339 UTC, whole seconds
  (`dto.FormatModified`). `folderPath` and `files` are unchanged, so an older caller is unaffected.
- Why: the B2B backend's image index keyed a photo on md5(folder + name) only, so a photo replaced under the same name
  was never re-imported (Groopy, 2026-11-30). The backend now adds size and modified time to that key when the listing
  carries them.
- A symlink is described by its target (`os.Stat`); a file that vanishes between the directory read and the stat stays
  in `files` and is left out of `fileDetails`.
- Tests: `handlers/folders_test.go` (exact wire shape, UTC, empty folder = `[]`), `files/files_test.go`.

## 2026-12-06: DB_ERROR names SQL Server's failure class (digi-mcp G-290, DIG-1740)

- `GET /api/sqlqueries/{name}`: a query SQL Server failed is still `500 DB_ERROR`, now with `details.sql_error`, a
  closed code from the error number (`queries.SQLErrorClass`, `internal/queries/sqlerror.go`): 208 `object_not_found`,
  207 `column_not_found`, 209 `column_ambiguous`, 4104 `identifier_not_bound`, 102/156/170 `syntax_error`, 229/230
  `permission_denied`, 245/241/8114 `conversion_failed`, 220/8115/8134 `arithmetic_error`, any other `other`. A failure
  that is not SQL Server's (driver, network) has no `sql_error`. The message is never read, never returned.
- The class is the first classed error of `mssql.Error.All`: the driver's own fields describe the last error, often a
  consequence (a describe's 208 is followed by 11501 "could not be analyzed").
- Why: digi-mcp's `sql_probe` answered a mistyped table (`ExtraNotesNames`) and a refused one alike. erp-manager's
  helper H6 passes the class on as its probe's `run_failed` reason; digi-mcp already shows it (v0.26.61) and then
  skips its schema diagnosis. An older erp-manager ignores `details`, an older connector sends none: each side works
  without the other.
- Tests: `queries/sqlerror_test.go` (every number, the chain), `handlers/sql_queries_test.go` (the envelope through a
  fake database, no driver text in the body).
