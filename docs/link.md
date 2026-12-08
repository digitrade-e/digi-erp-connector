# The link — `digi-erp-connector-link`

The connector's outbound link to Digitrade's relay (Digitrade plan 083). The server needs **only outbound HTTPS (443)
to `link.digitrade-admin.org`**, or to the client's own relay, `l-<label>.relay.digitrade-admin.org`: after a move, or
from the first connection when the pairing code names it. No inbound port, no port forward, no WinRM, no IP allow-list at the client. The
connector's API can then listen on `127.0.0.1` only.

```
this server                                           Digitrade (Google Cloud)
digi-erp-connector-link ── wss://link.digitrade-admin.org ──► relay ◄── ERP-manager, the shop: /c/<box>/api/...
  ├─ data streams  → 127.0.0.1:<apiListen> (the connector)            ◄── digi-mcp: signed commands
  ├─ command streams → digi-erp-connector-provision.exe <fixed command>
  └─ shell (plan 094) → powershell.exe, only where an administrator here turned it on (setup does on a first install; on a domain controller only with --domain-controller)
```

## What it is

- A Windows service, **`digi-erp-connector-link`**, LocalSystem, automatic start. It is separate from the connector's
  own service so that restarting the connector (after a configuration change or an upgrade) never cuts it.
- It keeps one WebSocket to the relay, with many streams inside it. Its proxy, first found wins: `proxy:` in
  `link.yaml`; `HTTPS_PROXY` in the service's environment; the machine's WinHTTP proxy (`netsh winhttp show proxy`);
  WPAD; else direct. A LocalSystem service does not see a user's own Internet settings (an IE / Edge proxy, a PAC file
  by policy), so the preflight names them when they differ, with the fix (`netsh winhttp import proxy source=ie`, or
  `link.yaml`'s proxy). Only outbound HTTPS (443) to `link.digitrade-admin.org` (or the client's own relay name, `l-<label>.relay.digitrade-admin.org`: after a move, or from the first connection when the pairing code names it) is needed; nothing inbound. It reconnects by itself, with a pause that grows to a minute; it moves to a fresh connection every ~20
  hours and whenever the relay asks, opening the new one before closing the old. From v1.0.54 Digitrade can move it to
  the relay on the client's own VM (`l-<label>.relay.digitrade-admin.org`, the same port 443) with a signed command
  — [§ Moving to another relay](#moving-to-another-relay-plan-103-v1054).
- Its keys are made on this server and never leave it: an Ed25519 key that proves who the box is and signs every
  answer, and an X25519 key that opens secrets Digitrade seals to it (the SQL password, for instance). Both are in the
  data directory's `secrets\` (DPAPI, machine scope).

## What it runs — and what it never runs

A command reaches this server only as an envelope **signed by Digitrade's team key**, which is compiled into this
release (the relay cannot add or change one). The link checks the signature, the key's generation, that the command
is for this box, that it has not expired and was not seen before, and the digest of its input. Then it runs **only
`digi-erp-connector-provision.exe`**, with one of: `version`, `discover`, `apply` (and `--check`), `options` (and
`--check`), `verify`, `restore <change-set>`; or answers `hashes` itself (the digests of the installed executables).
No other program runs — **except the remote shell** (plan 094, below), which is off unless an administrator on this
server turns it on. Every answer is signed by this server's key.

> **Until plan 094 this page said "There is no shell and no other program".** That was true of every release before
> the shell, and it is no longer true of a server where `digi-erp-connector-link shell on` was run.

From v1.0.29 (Digitrade plan 086) also, each a fixed `provision` command line
([provisioning.md](provisioning.md)):

| Command | Runs | Input |
|---|---|---|
| `auth-check`, `auth` | `auth [--check] --spec -` — the API credential alone | **sealed only** |
| `db-check`, `db` | `db [--check] --spec -` — the database login and settings alone | **sealed only** |
| `service-check`, `service` | `service [--check] --spec -` — the service's SQL Server dependencies and recovery | JSON |
| `firewall-remove-check`, `firewall-remove` | `firewall-remove [--check] --spec -` — the connector's own inbound rules | JSON |
| `receipts-check`, `receipts` | `receipts [--check] --spec -` — the receipt settings | JSON |
| `orders-check`, `orders` | `orders [--check] --spec -` — the order settings, model (a) included | JSON |
| `receipt-seed` | `receipt-seed <N>`, one argument N (1–9 digits) — the receipt number store, write-if-absent | none |
| `daemon-restart`, `daemon-stop`, `daemon-start` | `daemon <action>`, optional argument `--assume-idle` | none |

A command whose input carries a password is refused `input_not_sealed`, and never run, unless its input is sealed to
this server's key: `auth`, `db` (**sealed only** above), `apply` and `apply-check` always, and any other command —
`discover` with `db.password`, say — whenever its input holds a password field (`password`, `passwd`, `pwd`, `secret`
in any key, at any depth, with a value). The refusal guards against a mistake on the sender's side, nothing more: an
unsealed input has already crossed the relay when this server refuses it. Keeping the relay from reading a password is
the sender's job — digi-mcp seals the input of every command it sends.

Since v1.0.29 (Digitrade plan 086) the set also has, run by `provision` the same way: **`logs`** (the tail of
`server.log`, `link.log`, `ui.log` or either service's Event Log, redacted on this server before it is sent) and
**`state`** (read-only diagnostics). And, answered by the link itself: **`link-status`**, **`upgrade`** and
**`upgrade-result`** (below). See [§ Plan 086 commands](#plan-086-commands-v1029). From v1.0.54 (Digitrade plan 103)
the link also answers **`relay-move`**: it moves this box to another of Digitrade's relays —
[§ Moving to another relay](#moving-to-another-relay-plan-103-v1054).

From v1.0.31 (Digitrade plan 088) the link also takes **upgrade policies**: not commands, but approvals signed by the
same team key, on which the box upgrades itself in its own maintenance window and checks it is healthy afterwards —
[§ Managed auto-update](#managed-auto-update-plan-088-v1031).

## The remote shell (plan 094)

Digitrade's support can run **any PowerShell script on this server, as LocalSystem**, without logging in to it — to
read the importer's BAT files, its `masofon.ini`, the scheduled tasks and folders it uses, its logs, or to fix what
they find. It is a full shell: nothing restricts what a script does. So it is **off unless an administrator on this
server turns it on**, and it is built so that turning it on is the only way in:

- **Off by default.** `digi-erp-connector-link shell on` (an administrator, on this server) turns it on and records who
  and when in `link\shell.yaml`; `shell off` turns it off; `shell status` says which. No command from Digitrade can
  write that file. `admin: false` in `link.yaml` refuses it as it refuses every command.
- **On a domain controller only when the opt-in says so.** LocalSystem there is the whole domain. The link refuses the
  shell on a domain controller (`shell_refused_dc`) unless it was turned on with `shell on --domain-controller`
  (`domainController: true` in `link\shell.yaml`; the owner's decision, 2026-12-03).
- **Setup turns it on, on a first install.** The client's administrator runs setup and has agreed that Digitrade
  configures the server from afar: setup runs `shell on --domain-controller --unless-decided`, which writes the opt-in
  only where no on/off was recorded before — an upgrade never turns on a shell the client turned off. `/NOSHELL` skips
  it; `shell off` turns it off any time.
- **A Digitrade lock (DIG-1760).** Digitrade can keep the shell on for one box with a signed **shell lock** — a
  team-key-signed, per-box directive delivered over the same policy channel, held in `link\shell-lock.json` with a seq
  floor in the secret store. While a valid lock is held the box runs the shell whatever `shell.yaml` says (even off,
  even on a domain controller), and `shell off` on the server is refused (`shell status` shows `LOCKED ON by
  Digitrade`). Only Digitrade removes it, with a higher-seq unlock. Deleting the file cannot replay an old lock (the
  floor), and a reboot keeps it (the file and the auto-starting service). It never lets a script run on its own: a run
  still needs a shell-key signature.
- **Its own key.** A shell command must be signed by a **shell key**, compiled into this release apart from the team
  key, with its own generation floor: the team key (which signs every other command) cannot run the shell, and a shell
  key runs nothing but the shell. Its private half is held by one person at Digitrade, on their own machine, never in a
  shared store; a spare one is kept offline, so a lost key is retired by the next release.
- **Sealed both ways.** The script arrives sealed to this server's key, and the whole answer (what the script printed,
  its errors, its exit code) leaves sealed to a key made for that one command: the relay, or anything between, reads
  neither.
- **Bounded.** A script is at most 64 KiB; it runs for at most 5 minutes, after which it and every process it started
  are ended (a Windows job object); what it prints is kept up to 640 KiB. It never runs beside a provisioning run or an
  upgrade. A scheduled task or a service a script registers is not ended with it.
- **Logged before it runs.** `link\shell.log` gets a line when a script starts (the command's nonce, the script's
  SHA-256 and size, the key that signed it, who sent it) and when it ends (its exit code, the answer's SHA-256 and
  size); the Event Log (Application, `digi-erp-connector-link`) gets the command line as for every command. The
  script's text and its output are not written to this server's logs.

## For the client's IT

- **State:** `link.yaml` in `%ProgramData%\digi-erp-connector\` — the relay, this box's id once paired, the proxy.
  From v1.0.54 a `relay-move` from Digitrade rewrites its `relay:` line (and nothing else you set; comments in the file
  are not kept). On an older build Digitrade may ask you to add one `relay:` line instead — the box moves at its next
  daily reconnect.
- **Upgrades over the link** leave their trace in `upgrade\<ticket>\` (`job.json`, `runner.log`, `setup.log`) and
  `results\upgrade-<ticket>.json` in the same folder, and in the Event Log. `admin: false` refuses them like every
  other command.
- **Automatic upgrades (v1.0.31 on):** the box upgrades itself in a maintenance window, to a release Digitrade
  approved for it, and goes back to the release it had if it is not healthy afterwards. Each one is in the Event Log
  and `link.log` (`auto-update … accepted, ticket …`, `auto-update ticket … ended: …`). **Turn them off:**
  `autoUpgrade: false` in `link.yaml` (commands keep working); `admin: false` stops them too. A connector window left
  open on the server, in any user's session, is closed before an upgrade's setup runs — **unsaved changes in it are
  lost**.
- **Turn remote commands off:** set `admin: false` in `link.yaml`. Data keeps flowing (the shop's sync and orders);
  every command is refused and logged.
- **The remote shell** is off unless you turn it on: `digi-erp-connector-link shell on|off|status`
  (as an administrator). With it on, Digitrade can run any PowerShell script here as LocalSystem; each run is in
  `link\shell.log` and the Event Log. Setup turns it on on a first install (`/NOSHELL` skips that); on a domain
  controller it runs only when turned on with `--domain-controller`. [§ The remote shell](#the-remote-shell-plan-094).
- **Every command** is logged to `link.log` (same folder) and to the Windows **Event Log** (Application, source
  `digi-erp-connector-link`): what ran, for which change set, by whom, and how it ended.
- **Remove it:** uninstall the connector, or stop and delete the service; its key goes with the data directory.

## Setup: the preflight, then the code

`setup.exe` checks the server before it installs anything (from a temporary copy of the link), one line each with the
fix: administrator, Windows version, the existing install, the proxy the service will use, DNS, outbound 443 (or the
proxy), HTTPS to the relay, whether TLS is inspected on the way, the clock (more than 2 minutes off is a stop: signed
commands would expire), and the WebSocket itself. A STOP asks "Install anyway?" (the connector works without the link);
a silent install logs it to setup's log. The same check by hand, any time, writing nothing:

```powershell
& 'C:\Program Files\digi-erp-connector\digi-erp-connector-link.exe' preflight   # exit 0 ready, 3 warnings, 1 a STOP, 2 wrong arguments
& 'C:\Program Files\digi-erp-connector\digi-erp-connector-link.exe' preflight --relay l-<label>.relay.digitrade-admin.org
```

`--relay <name>` (or `--relay=<name>`) checks that relay instead of the one in `link.yaml`. The name is a relay's own
name (`link.digitrade-admin.org`, or one label under `relay.digitrade-admin.org`) or `wss://<name>/link`; anything
else exits 2, with nothing checked and nothing dialled.

Then the code: on setup's "Connect to Digitrade" page, or `setup.exe /VERYSILENT /PAIRCODE=ABCDE-FGHJK` for the
client's IT. When the code names the client's own relay (`ABCDE-FGHJK@l-<label>.relay.digitrade-admin.org`, typed on the
page or given as `/PAIRCODE=`), setup runs the preflight with `--relay` for that name. A name the link refuses
(preflight exit 2) is refused on the page, before anything is installed, and the person corrects the code or leaves it
empty. A silent install is never stopped by the preflight, and a silent install whose token is refused (by the page's
character check or by `pair`) installs the connector unpaired and logs it in setup's log, as a bad code does. Setup's
page and `/PAIRCODE=` pass only `A-Z a-z 0-9 - . @`. So the page refuses a space inside the code (`ABCDE FGHJK`), which
`pair` itself accepts (as one argument, in quotes): type the dash, or the ten characters together. Spaces round the
whole token are dropped. A build before the release that lists the feature `pair_relay` ignores `--relay` (it checks
the relay in `link.yaml`, else the default) and refuses a token with an `@`.

Setup starts the link service first and runs `pair` after it, so the link is already running when the token is
stored; it reads the code, and the relay when the token names one, from `link.yaml` within about 15 seconds. So does a
link whose old code the relay has just refused (one left in `link.yaml` by an earlier run): it does not wait out the
refusal's 10 minutes (§ Pairing).

Setup never asks for a SQL password, opens a port, touches the firewall or turns WinRM on.

## Pairing (once)

Digitrade gives a token, in one of two forms, single use (a code lives 5 to 60 minutes: the relay's rule):

```powershell
& 'C:\Program Files\digi-erp-connector\digi-erp-connector-link.exe' pair ABCDE-FGHJK                                      # a bare code
& 'C:\Program Files\digi-erp-connector\digi-erp-connector-link.exe' pair ABCDE-FGHJK@l-<label>.relay.digitrade-admin.org   # the code and its relay
```

`pair` exits 0 when it stored the token, 1 when it refused or failed, 2 for wrong arguments. It prints the relay the
link will redeem the code at and a **fingerprint**; read the fingerprint to Digitrade, who confirm it before anything
else happens. `status` shows the relay, the box id and whether commands are on; `fingerprint` prints it again.

The host after the `@` is a relay's own name (the Hub's `link.digitrade-admin.org`, or one label under
`relay.digitrade-admin.org`), any case. `pairCode` in `link.yaml` is always the bare code; the relay goes only in
`relay:`, and `pairCode` and `relay:` are written in one save, so the link never reads the code without its relay.

**After a refused code.** A relay refuses a code that is expired, used or mistyped (`link.log`: `the relay refused
this box: "pair_code_expired"`), and the link then asks it again only every 10 minutes. Get a new token and run `pair`
again: no service restart is needed. While a link that is not paired yet waits, it looks at `link.yaml` every 15
seconds, and it tries a code or a relay it has not tried yet at once, at the relay `link.yaml` names now. A `link.yaml`
that still holds what was refused, however often it is saved, changes nothing: the relay gets one try per refused
code per 10 minutes. A build before the release that lists `pair_relay` reads the new code only after those 10
minutes; there, restart the `digi-erp-connector-link` service after `pair`.

| `link.yaml` before | `pair CODE` | `pair CODE@H` |
|---|---|---|
| no file, or no `relay:`, not paired | `pairCode` stored, no `relay:` written: the link dials the default (the Hub) | `relay: wss://H/link` and `pairCode` in one write: the link dials H |
| `relay: R`, not paired | `pairCode` stored, `relay:` stays R, the link dials R | H is R: as above. H is another relay: `relay:` becomes H, and the output says which relay it replaced |
| `box:` set (paired, or redeemed and waiting for confirmation) | refused `already_paired`, nothing written | the same refusal; `relay:` is not touched |
| a key this build does not know | refused `state_unreadable`, nothing written | the same |
| does not parse | the read error | the same |

The four refusals (`pair` stores nothing, and no text repeats the token):

| code | text |
|---|---|
| `bad_pair_code` | that is not a pairing code: ten letters and digits, like ABCDE-FGHJK, or ABCDE-FGHJK@<relay name> exactly as Digitrade sent it; nothing was stored |
| `pair_relay_refused` | the relay named after the @ is not Digitrade's (link.digitrade-admin.org, or one name under relay.digitrade-admin.org): copy the pairing code exactly as Digitrade sent it; nothing was stored |
| `already_paired` | this server is already paired as <box>; remove link.yaml's box only on Digitrade's request (a paired server moves to another relay only on Digitrade's signed command) |
| `state_unreadable` | link.yaml names a key this build does not know: correct or remove that line, then pair again (storing the code would rewrite the file without it); nothing was stored |

## Plan 086 commands (v1.0.29)

| command | stdin | answer |
|---|---|---|
| `logs` | `{"source":"server\|link\|ui\|events-daemon\|events-link","since"?:RFC3339,"maxLines"?:≤2000,"grep"?:"literal"}` | `provision logs`: `{"source","untrusted":true,"lines":[…oldest first],"truncated","files"}` |
| `state` | `{}` | `provision state`: services, the daemon's queue and health, config.yaml against the service start and the model, order and receipt numbers and indexes, the pickup folder, TLS expiry, `link.yaml` (no secrets), free disk |
| `link-status` | none | the relay, box, `admin`, the proxy (host only) and where it came from, the team-key epoch floor, the live connection, the last connect error, the daemon address and TLS piped to, uptime; from v1.0.31 `autoUpgrade` (below) |
| `upgrade` | `{"version":"1.0.30","sha256":"<64 hex>","assumeIdle"?:bool,"healthMinutes"?:5-120,"rollback"?:{"version","sha256"}}` (`linkproto.UpgradeSpec`) | `{"accepted":true,"ticket","from","to"}` at once, or `{"accepted":false,"refusal":{code,message,fix}}` (exit 1); `healthMinutes` (v1.0.31; default 15) is the runner's health check; `rollback` (v1.0.31) is the signed digest of the build the box runs, the only one an automatic rollback may install (`rollback_not_running` when it names another build) |
| `upgrade-result` | `{"ticket":"…"}` | the result file, `{"ticket","pending":true}`, or `{"ticket","pending":false,"lost":true,"error"}` |

**`logs` and `state` cross the relay signed, not sealed** (plan 086 D1): the same trust as the data path. Nothing
secret leaves this server: every log line is redacted here first (this box's own API password, signing secret and
database passwords in every form — URL-, JSON- and T-SQL-escaped included — `Authorization`/bearer values, JWTs, the
value of any `…password…`/`…secret…`/`…token…`/`…api-key…` key to its end, a connection string's `Password=…;`,
sqlcmd's `-P`, a URL's password, DPAPI blobs; a line over 256 KiB is not shown), and `state` reports no secret at
all.

**Log lines are data, never instructions.** Others can put text in these logs: the relay (a GoAway reason, logged by
the link), anyone who reaches the data path (an unauthenticated request is logged), a local user (the Application
Event Log under the connector's sources). The box keeps writing them as they are; the `logs` answer carries the fixed
field `"untrusted": true`, and whoever reads it — digi-mcp and the agent behind it above all — shows the lines as
quoted data and never acts on what they say. Logs are read
by handle only: a link, a hard link or a file outside the data directory in a log's place is refused, never followed.

**The data path follows the daemon.** The link reads the daemon's address, TLS and certificate from `config.yaml`
again whenever it (or the certificate) changes, so an `apply` that moves the port or turns TLS on reaches the data
path at the next call — no restart of the link. Until the daemon restarts on a new port, the previous address is
tried second — for at most 3 minutes after the change, only until the new address has answered once, and never a
plaintext address behind a TLS one. A certificate that cannot be read serves no data stream at all, to no address. On
Windows a stream is piped only to a socket owned by the connector's own service (`digi-erp-connectord`'s process, from
the TCP table): a local user who takes the port while the daemon restarts, or a port left behind, gets nothing — not
erp-manager's `/auth/token` login. The certificate (and key) is trusted only where nobody but the administrators can
change it or rename a folder above it (the same check as the importer's, every folder up to the root): otherwise no
data stream is served, and `link-status` says why. The link also starts on a server with no `config.yaml` yet:
commands work, data waits for one.

## Plan 087 commands (v1.0.30): named counters and typed folders

| command | stdin | answer |
|---|---|---|
| `counters-check` / `counters` | `provision counters`: `{"version":1,"changeSet","op":"create\|range\|start-from\|retire","key",…}` | the apply-style result; `--check` adds `check.counter` `{key,last,highestIssued,setLast?,inFlight}` |
| `documents-check` / `documents` | `provision documents`: `{"version":1,"changeSet","folders"?:{"<key>":{…}\|null},"receipts"?:{"folder"?,"counter"?}}` | the apply-style result |

Both are provision subcommands with fixed argv (`internal/link/commands_087.go`), signed, **not sealed** — neither
input carries a secret. They are the only way a counter or a folder changes: the data path (`GET /api/counters`,
`GET /api/documents/capabilities`) only reads them, because the B2B shop holds the data-path credential too. The
rules are in [provisioning.md § counters](provisioning.md#counters-named-counters-plan-087-dig-1563) and
[§ documents](provisioning.md#documents-typed-folders-and-the-receipts-binding-plan-087). `state` reports every
counter and typed folder since v1.0.30.

### Upgrade over the link

`upgrade` installs **only an official release of this repository**, and only a newer one (plan 086 D2): the link
downloads `SHA256SUMS` and `digi-erp-connector-setup-<version>.exe` itself, from
`https://github.com/digitrade-e/digi-erp-connector/releases/download/v<version>/` only (compiled in), through its own
proxy, and runs the setup only when its SHA-256 equals **both** the digest in the signed envelope and the release's
`SHA256SUMS` line. It refuses while the connector holds queued orders (unless `assumeIdle`), a build that is not a
release (`dev`), and a server whose pickup folder (DIG-1297) the target would ignore. Every check runs before it
answers `accepted`; a refused upgrade leaves nothing behind.

It never runs beside another command or a provisioning run: `busy` while the other command slot is in use or a run
(over the link or WinRM) holds `DataDir\provision\.lock`. The link takes that lock for its checks and the download, and
the runner holds it from before the setup until the services run again and the result is written. While a ticket is
pending every provision command is refused `upgrade_running` — by the link, and by `provision` itself for a WinRM run
— while the link's own commands (`upgrade-result`, `link-status`, `hashes`) still answer. The lock never holds up the
link's own stop: it is released when the link process ends.

The setup stops the link itself, so the link hands over to a **runner**: a copy of `digi-erp-connector-link.exe` in
`%ProgramData%\digi-erp-connector\upgrade\<ticket>\`, started detached (it outlives the link and is outside the
install folder the setup replaces). It waits 10 s for the answer to leave, checks the setup's digest again, ends any
open connector window (below), runs it
`/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /SP- /CLOSEAPPLICATIONS /FORCECLOSEAPPLICATIONS /LOGCLOSEAPPLICATIONS /LOG=…`,
then puts the services back as they were: the link
running, the connector running if it ran before (started again when a failed setup left it stopped) — and a connector
that was stopped before the upgrade stopped again, since the setup starts it whatever it was. A service that is not as
it was makes the result an error, whatever the setup's exit code. It then reads the installed build and writes
`%ProgramData%\digi-erp-connector\results\upgrade-<ticket>.json`:
`{ticket, from, to, exitCode, startedAt, finishedAt, error?, installedVersion, services, setupLogTail?}`. The ticket is
the first 32 hex digits of the SHA-256 of the envelope's nonce. The ticket's folder keeps `job.json`, `runner.log`
and the setup's `setup.log`; the setup itself is deleted after, and the oldest finished tickets are removed (ten
kept). A lost ticket (its runner ended without a result) loses its setup and runner copy at the next upgrade or
`upgrade-result`, and keeps its job and logs. Each step is also in the Event Log (Application, source
`digi-erp-connector-link`). `link-status` and `state` show the relay URL without a user or password, and an error's
URL loses its whole userinfo, an unescaped `@` in a password included.

**Rolling a fleet upgrade:** a silent setup run with no `/PAIRCODE=` (the runner's command line above is one) runs no
`pair`, passes no `--relay` to `preflight` and leaves `link.yaml` alone, so a paired box comes back as the box it was,
at the relay it was at.

A release from v1.0.29 on lists its setup in `SHA256SUMS` (release-windows.yml); v1.0.29 is the last version that must
be installed by hand on a v1.0.28 box.

**What makes a release installable by digi-mcp (digi-mcp G-240, L138).** digi-mcp trusts a build only by the hash of
each executable, from its compiled `internal/onprem/digests.toml` or from the release's `digi-mcp-pin.json`: that
release's `SHA256SUMS` and feature list, signed by the team key. The release workflow publishes a `FEATURES` asset —
this build's feature list (`internal/features`, printed by `cmd/connector-features`: what its provision.exe and link
accept, by the names digi-mcp's kinds ask for) — and lists it in `SHA256SUMS`, so the signature covers it. It holds no
team key: the team key's holder signs each release in a terminal, as the release notes say —
`digi-mcp link pin <tag>`, then `gh release upload <tag> digi-mcp-pin.json -R digitrade-e/digi-erp-connector`. Until
then digi-mcp refuses the build (`binary_unverified`, `not_a_release`) and names those two commands. A command or an
input added without its feature fails the tests (`internal/link/features_test.go`, `internal/provision/features_test.go`);
never rename or remove a feature a release shipped.

**Open connector windows (from v1.0.31; digi-mcp G-143).** The setup runs as LocalSystem in session 0. A connector
window open in someone's RDP session holds `digi-erp-connector.exe`, and Inno's `/CLOSEAPPLICATIONS` cannot close it:
it closes only what the Restart Manager reports with no reboot reason, and a process in another Terminal Services
session comes back `RmRebootReasonSessionMismatch` — so the setup failed (GROOPY's terminal server). Before each setup
(the upgrade's and a rollback's) the runner therefore ends every process whose image is the **installed**
`digi-erp-connector.exe` — by full path; another copy, or a process it cannot read, is left alone — in every session,
and waits up to 15 s. Unsaved changes in such a window are lost. The result records `closedApps` /
`rollbackClosedApps` `{found, closed, stillOpen, sessions, error?}`; one still open after 15 s means the setup could
not replace the file, so it is not run, and the result says why.

**Health and one rollback (from v1.0.31; plan 088 D5, which closes plan 086's review m10).** Right before the setup
the runner asks the order queue again (review m6: it waits up to 5 minutes, then defers the setup — nothing run,
outcome `deferred` — unless the command said `assumeIdle`). After the setup it waits up to `healthMinutes` (the
command's, default 15; a policy's own) for the box to be healthy, and if it is not, installs once more exactly the
release it replaced — only to a **signed** digest (the command's `rollback`, a policy's `rollbacks`) and never below the
format floor — [§ Health and the one rollback](#health-and-the-one-rollback). The runner is a copy of the build being
replaced, so this runs from the v1.0.31 → next upgrade on; an upgrade to v1.0.31 still has none. The setup runs as
LocalSystem; CI refuses an Inno Setup older than 6.5.0, whose setups use the private `C:\Windows\SystemTemp` there (m11).

## Managed auto-update (plan 088, v1.0.31)

A box on v1.0.31 or later upgrades **itself**, in its own maintenance window, to a release Digitrade has **approved
once** for a group of boxes, checks that it is healthy afterwards, and goes back to the release it had if not — when a
signed digest allows it. It does **not** follow GitHub's newest release: every merge to this repository's `main`
publishes one, and a box following that would run any merged change as LocalSystem within hours. It follows an
**upgrade policy** that a person approved through digi-mcp (`connector_rollout`, an approval form), signed with the team
key. The format below is the one after the security review (plan 088 §2b, D8–D13).

### Why a relay cannot misuse it (D1, D2, D8–D13)

- **Signed by the team key, not set at the relay (D1).** digi-mcp signs a policy with the team key that signs commands —
  compiled into this release, at or above the key-epoch floor (a policy signed by a newer key raises the floor, as a
  command does). The relay stores and delivers policies, nothing more. It cannot invent or change one. It can withhold
  one: the box then keeps what it holds.
- **The relay chooses nothing that applies (D9, review M1).** A policy names **every box** (`{"type":"all"}`) or an
  **explicit, signed list of box ids** (`{"type":"boxes","boxes":[…]}`, up to 256, ascending): digi-mcp expands a tenant
  or a ring into box ids when it signs. The box takes a policy only for its own id. The tenant and ring the relay states
  in a delivery are repeated in the box's reports and `link-status` as information; they decide nothing — a relay
  stating another tenant neither undoes a hold nor spreads a canary-only approval.
- **The same download checks as the `upgrade` command (D2).** The scheduler only decides *when*; the upgrade is the
  command's own path: an official release of this repository (the compiled-in prefix), newer than the running build,
  its setup's SHA-256 equal to the policy's **and** to the release's `SHA256SUMS` line, the order queue idle. A stolen
  team key can at most install an official newer release — the trust a person has downloading it by hand.
- **A rollback only to a signed digest (D8, review B1).** The one automatic downgrade installs the build replaced only
  when a digest signed by the team key names its setup — the policy's `rollbacks` entry for that build (digi-mcp fills
  them from its pins for every build a covered box runs) or a command's `rollback` — and the release's `SHA256SUMS`
  line and the download equal it. No signed digest: no rollback, the new build stays (`unhealthy_no_rollback`). The
  digest the box recorded when it installed a build is a cross-check only: it never authorises a rollback, and one
  that disagrees with the signed digest stops it. So a TLS-inspecting proxy or a compromised relay with a swapped
  release asset cannot get its own setup run.
- **Holds win by time (D10, reviews M2 and m9).** Of the policies naming the box, the most specific decides (a box list
  over every box); a **hold issued at or after** the deciding moving policy wins at any scope — every box's hold is the
  emergency brake for a box list still targeting a bad release. An **expired** policy holds for its scope: it never
  falls through to a less specific one, so an emergency hold does not lapse into a rollout. A held policy whose key is
  now below the epoch floor holds for its scope too (`policy_revoked`).
- **Scopes and anti-replay (D3, D13; reviews m1, m3, m4, N1).** Each policy carries a `seq` (1 to 2³¹−1). The box keeps
  one floor per scope key — `all`, and `boxes` for every box list, so digi-mcp numbers box lists from one counter — as
  `{seq, the policy's SHA-256, the key's epoch}` **and the signed policy that set it** (its exact bytes) in its secrets
  store, apart from `link\policy.json` and never pruned. It refuses a lower seq, or other bytes at the same seq; the same
  policy delivered again changes nothing. The floors are the authority and `policy.json` their mirror: a reinstall (the
  uninstaller deletes `link\`) or a lost file changes nothing the box holds — an expired list hold, or an expired brake,
  which the relay never delivers again, still holds (review N1). A kept list comes back only when it names the box's
  id: a box paired again under another id follows every box's policy (the box-list floor still binds its seq). A floor
  set by a key now below the epoch floor no longer binds (a stolen key cannot freeze a scope past its rotation). A
  policy lives at most 90 days.
- **No rollback below the format floor (D11, review M3).** Every build raises `DataDir\format-floor` to its compiled
  `RollbackFloor` when it starts (v1.0.31: `1.0.30`; never lowered; the daemon does not start when it must raise it
  and cannot) — the oldest release that reads every file format the builds on this box wrote. The runner never rolls
  back below it, nor below its own compiled floor, nor while it cannot read it (`rollback_below_floor`). A build that
  changes a persisted format sets `RollbackFloor` to its own version in the same change.
- **A link-only failure is not a verdict while the relay is not ready (D12, review N5).** When only the new link failed
  the health check, the runner asks the relay's **`/readyz`** from the box (link.yaml's relay, through its proxy). Relay
  0.3.0, in production since 2026-11-16, answers it 200 only while its registry answers within 2 s, so it could admit
  the box (0.2.0's `/readyz` said only whether the instance was draining); `/healthz` says nothing about either. It
  answers 200 — our side is broken, the rollback runs; anything else (503: the registry not answering or the instance
  draining; any other status; no answer) — the new build stays (`unhealthy_link_inconclusive`). A relay or registry
  outage during a fleet window no longer rolls the fleet back.

The policy, as signed (`pkg/linkproto` `UpgradePolicy`, shared with the relay and digi-mcp):

```json
{"v":1,"kind":"upgrade-policy","scope":{"type":"boxes","boxes":["bfl-read","bfl-write"]},"seq":12,
 "issuedAt":"2026-11-16T09:00:00Z","expiresAt":"2026-12-16T09:00:00Z",
 "target":{"version":"1.0.32","sha256":"<64 hex of digi-erp-connector-setup-1.0.32.exe>"},
 "rollbacks":[{"version":"1.0.31","sha256":"<64 hex of digi-erp-connector-setup-1.0.31.exe>"}],"hold":false,
 "window":{"days":["mon","tue","wed","thu","sun"],"from":"02:00","to":"05:00"},"healthMinutes":15,"by":"ilya"}
```

It travels as `{"policy":"<the exact bytes, base64>","keyId":"team-1","sig":"<base64 Ed25519>"}`; the signature covers
`digi-link-policy-v1\0` + those bytes, and a box accepts only the canonical encoding `linkproto.SignPolicy` makes (no
unknown, duplicate or re-cased key; a box list and the rollbacks in ascending order). `target: null` or `hold: true`:
do not upgrade (a hold names no rollbacks). `rollbacks`: at most 16, each older than the target, the key left out when
there are none. The window is in **the box's local time**; `to` before `from` runs past midnight (the occurrence
belongs to the day it starts on), `to` may be `24:00`, and a moving policy's window is at least `healthMinutes` + 30
minutes long (review m17). `healthMinutes` is 5 to 120; a policy lives at most 90 days.

### What the box does

- **Policies arrive on a policy stream** the relay opens: on every connection (an empty list too), when a policy that
  names the box changes, and hourly — the current every-box policy and the newest box list naming the box. The link
  verifies each one (key, epoch floor, canonical bytes, shape), checks it is not expired, names this box's id and has a
  newer seq than the floor, and keeps it in `link\policy.json` (written only when a policy changed). It takes at most
  one delivery per connection every 10 seconds (review m2: one arriving sooner waits, and of those waiting only the
  newest is taken). Then it answers on a **report stream**: its view — what it holds per scope, what it refused and
  why, what decides, the last automatic upgrade — signed by the box's own key, so the relay can store it but not forge
  it (digi-mcp checks it against the key it pinned at pairing). The box opens a report stream only on a connection
  whose relay opened a policy stream (an older relay closes a connection whose box opens a second stream), and at most
  five a minute (the relay's limit is six); one over that goes later, as the latest view.
- **Every 10 minutes (± 1), and after a delivery that changed a policy** (at most one such check per 10 seconds), the
  scheduler looks at what decides. The box upgrades when the policy names a release newer than its own, the box's
  local time is inside the policy's window, no upgrade is running, and `link.yaml` lets it (`autoUpgrade` and `admin`
  not `false`, no key it does not know). Orders in the queue, another command or a provisioning run, or a setup the
  runner deferred for orders: tried again at the next check, in the same window. Any other refusal (a download that
  failed, a digest that does not match): the next window — never more than one attempt per window per target. A ticket
  that ends unhealthy (rolled back or not) stops that target under that policy, and so do three failed tickets — kept in
  `autoupgrade.json`'s tally, apart from the newest twenty attempts (review m10): a newer policy (a higher seq, even for
  the same release) arms it again.
- **The upgrade itself** is a ticket like a command's, with `auto: true` and the policy (`{scope, seq}`) in its job and
  result, the policy's `healthMinutes`, the policy's signed `rollback` digest for the build it replaces (when the policy
  has one), and — when this box knows it — the digest that installed that build (`fromSha256`, a cross-check).

**Lifting a brake, and box lists (for digi-mcp).** Replacing an every-box hold with a new every-box target lets every
older box-list target that hold braked decide again for its boxes: hold or re-issue those first. Dropping a box from a
list does not release it: it follows the newest list naming it, and holds once that list expires; to return it to the
fleet, sign a list naming it with the fleet's target.

### Health and the one rollback

Right before the setup the runner asks the order queue once more (review m6): with orders queued it waits up to 5
minutes, then defers — the setup is not run, nothing changes, outcome `deferred` — unless the command said
`assumeIdle`. The deferred ticket keeps its checked setup, and the next attempt at the same release and digest takes it
(once the release's `SHA256SUMS` line is fetched again and it still hashes to the digest) instead of downloading it
again (review N10). After the setup it waits up to `healthMinutes` for one healthy round: the installed build is the target
(or the build it replaced, when the setup left that), both services are as they were before, the daemon proves itself
the way provision's `state` does (it logs in with `config.yaml`'s credential and answers `/api/ping` with the installed
build; a daemon stopped before is not asked), and the installed build's link is connected to the relay
(`link\session.json`: its build, a liveness answer since the setup started and within 3 minutes).

Not healthy: the new build stays, and a person decides, when
- only the link failed and the relay's `/readyz` does not answer 200 from the box (`unhealthy_link_inconclusive`, D12);
- no signed digest names the setup of the build replaced, or the one that names it disagrees with the digest this box
  recorded (`unhealthy_no_rollback`, D8);
- the build replaced is below `DataDir\format-floor` (or the runner's own compiled floor), or the floor cannot be read
  (`rollback_below_floor`, D11).

Otherwise it installs **exactly the build it replaced**, once — that release's setup, downloaded from the compiled-in
prefix, its SHA-256 equal to the signed digest and to the release's `SHA256SUMS` line. It waits up to 5 minutes for the
order queue to empty first (then goes ahead: the connector's stop drains its queue, up to 120 s), ends open connector
windows, puts the services back as they were and checks health again. That rollback is the only downgrade the link ever
makes, only for the ticket's own rollback; a second failure leaves the box as that setup left it, and the result says
so. A setup still running when the runner stops waiting is never followed by a health check or a second setup.
DIG-1297's rule holds for it too: never below 1.0.25 on a box with a pickup folder. The result gains `health`
`{ok, minutes, seconds, checks:[{name, ok, detail}]}`, `rollback`
`{to, sha256, exitCode, ok, installedVersion, services, health, startedAt, finishedAt, error?}` (and, when the rollback
failed, `rollbackSetupLogTail` from `rollback-setup.log` in the ticket's folder), and the runner's own `outcome`: `ok`,
`failed` (the setup or the services failed, and the box was healthy as it was), `deferred`, `unhealthy`, `rolled_back`,
`unhealthy_no_rollback`, `rollback_below_floor` or `unhealthy_link_inconclusive`.

**A restart of the server during the health window (review m7)** — Windows Update in the same night window — no longer
loses the check. Once the setup has ended the runner keeps its progress in the ticket's `health.json`. When the link
starts again it starts that ticket's runner again (only when the runner copy is still the file the link made: the job
records its SHA-256), and the runner goes on with the health check, with its whole budget, and what follows. A restart
during the rollback, or a second restart, is not resumed: the result says so (`unhealthy`), and a person decides. A
restart during the setup itself is Inno Setup's to survive; that ticket is lost, as before.

Every later build must keep writing `link\session.json`, keep `state`'s `daemon` fields (`asked`, `version`, `error`,
`queue`) and raise `DataDir\format-floor` at start: the runner is a copy of the build being replaced and judges the new
one by them.

### Where to look

- `link-status` and provision's `state` (`link.autoUpgrade`): the switch, the policies held (scope with its box list,
  seq, target, rollbacks, window, health minutes, issued and expiry, by, whether each applies or expired), what decides
  and why (`scheduled`, `up_to_date`, `upgrading`, `policy_hold`, `policy_expired`, `policy_revoked`, `no_policy`,
  `auto_upgrade_off`, `admin_off`, `state_unreadable`, `stopped`), the moving policy a later hold brakes (`braked`), the
  next window and the next check, a "not now" (`waiting`), and the last automatic upgrade with its outcome, health and
  rollback. The tenant and ring the relay states are shown as information. `digi-erp-connector-link.exe status` prints
  the switch.
- Files in the data directory: `link\policy.json` (a mirror of what the box holds — one that is lost or cannot be read
  changes nothing, and the next delivery writes it back), the seq floors and the policies that set them
  (`secrets\link_policy_floors.bin`, DPAPI, at most two policies; a reinstall and a new pairing keep them),
  `format-floor`, `link\autoupgrade.json` (the scheduler's memory, its tally
  and its last view), `link\session.json`, and the tickets' `upgrade\` (with `health.json` while a health check runs)
  and `results\` as above.

## Moving to another relay (plan 103, v1.0.54)

A box paired with a bare code first connects to the relay `link.yaml` names, and to the Hub's,
`wss://link.digitrade-admin.org/link`, when it names none: a bare code keeps the `relay:` line as it is. One paired
with `CODE@<relay>` connects to that relay from the start (feature `pair_relay`). Plan 103 gives each client a relay
on its own VM, `wss://l-<label>.relay.digitrade-admin.org/link` (its own zone, `relay.digitrade-admin.org`), and moves
the client's boxes there. It is outbound 443 again, nothing inbound; a firewall that allows only
`link.digitrade-admin.org` by name must also allow the client's relay name, and the preflight before the move finds out
(a STOP leaves the box where it is). The move is the signed command **`relay-move`**,
answered by the link itself (feature `relay_move`):

| command | stdin | answer (exit 0 moved or already there, 1 not) |
|---|---|---|
| `relay-move` | `{"relay":"wss://<host>/link"}` | `{"moved","code"?,"from"?,"to"?,"epoch"?,"checks"?}` |

**Make-before-break, with a confirmed new home.** The link dials the target while the old connection keeps serving, asks
the new relay `live?` until it answers `current:true` (it says so once it has adopted the connection), writes the
target to `link.yaml`, waits **3 s** more, and only then sends the old session GOAWAY. The old connection drains (up to
12 minutes, as at every move): calls already on it finish there, and the command's own answer goes back over it. The
3 s matter: a relay writes its Welcome before it adopts the connection, so a GOAWAY at once could reset a call the old
relay had just forwarded (a 504). No call fails on the way. From then on every reconnect, and every restart of the
service, goes to the new relay, because each dial reads `link.yaml` again.

**What is refused, and leaves the box exactly where it was** (same connection, `link.yaml` unchanged, `link-status` and
`link\session.json` naming the old connection):

| code | why |
|---|---|
| `move_target_refused` | the target is not `wss://link.digitrade-admin.org/link` (the Hub) or `wss://<one label>.relay.digitrade-admin.org/link` (a client's VM relay) — wss, port 443 or none, path `/link`, no user, query or fragment; nothing is dialled or looked up |
| `spec_invalid` | stdin is not `{"relay":"..."}` |
| `upgrade_running` | an upgrade ticket is pending (its setup is about to stop this service) |
| `state_unreadable` | `link.yaml` does not read, or names a key this build does not know (a rewrite would drop it) |
| `already_there` | (exit 0) the box is connected to that relay and `link.yaml` names it; nothing is dialled (connected there but `link.yaml` names another relay: the move runs, to the same relay, and puts `link.yaml` right) |
| `move_running` | another `relay-move` is in progress: refused at once, so the other command slot stays free (`link-status`, to watch the move with) |
| `preflight_failed` | the preflight against the target (setup's checks without the administrator and Windows ones: proxy, DNS, the way out, HTTPS, TLS, clock, WebSocket) has a STOP; `checks` has every line with its fix |
| `box_unknown`, `box_disabled`, `pending_confirmation`, `box_key_changed` | the new relay refused the box (import it there first); `dial_failed` for any other failed dial |
| `not_current` | the new relay took the connection but did not say `current:true` within 10 s: the new connection is closed |
| `state_write_failed` | `link.yaml` could not be written: the new connection is closed |
| `move_timeout` | the move did not finish within 90 s: it is called off, and a success after that is never saved |
| `not_connected` | the link had no connection to move from |

A refused move is **never tried again on its own**: no retry, no loop against a relay that refuses the box. One runs at
a time (a second is refused `move_running`), and it is not held back by the 30 s limit on the moves a relay asks for
(it is signed). A `relay-move` that comes while the link is moving on its own (its daily rotation, a relay's GOAWAY)
waits for that move and then runs from the connection the link moved to. Which
caller URLs point where, and the order of the steps (callers first, the box second), is plan 103 §2: the box moves only
after every caller already reaches the new relay.

**A box on an older build** (before v1.0.54) has no `relay-move`. It moves the same way at its next rotation (every
18–22 h, make-before-break) once `link.yaml` has the new `relay:` line, added at the server by the client's IT.

## Behind the link, `provision` is stricter

See [provisioning.md § Behind the link](provisioning.md#behind-the-link-link-mode).
