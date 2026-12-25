# Development

Read [../CLAUDE.md](../CLAUDE.md) before changing code — it lists the constraints
that are enforced rather than suggested. This document is the practical side:
build, test, CI, and how to add things without breaking the rules.

## Toolchain

Go, version pinned in `go.mod`; CI resolves it with `go-version-file`, so bump it
there and nowhere else.

```bash
go build ./...
go vet ./...
go test ./...
gofmt -l ./cmd ./internal    # must print nothing
```

**The GUI is Windows-only.** `cmd/digi-erp-connector` consists of
`//go:build windows` files, so on Linux the package has no `main` and
`go build ./...` fails. Build and test on Windows.

Release-style binaries:

```bash
go build -trimpath -ldflags "-s -w" -o digi-erp-connectord.exe ./cmd/digi-erp-connectord
go build -trimpath -ldflags "-s -w -H=windowsgui" -o digi-erp-connector.exe ./cmd/digi-erp-connector
```

`-H=windowsgui` suppresses the console window. `*.exe` is gitignored — never commit
binaries.

## Tests

Table-driven, standard library only (and a real SQL Server for the few that need one, below). `t.TempDir()` for the filesystem, `httptest`
for HTTP, `t.Setenv("PROGRAMDATA", …)` to redirect the data directory so a test can
never touch a real installation.

```bash
go test ./...
go test ./internal/queries/ -run TestRun -v
go test -cover ./...
```

Where the suites are, and what they actually protect:

| Package | Protects |
|---|---|
| `internal/queries` | Parameter binding and type inference; the JSON shape of scanned values (datetime and decimal formatting — **a wire contract with a live backend**) |
| `internal/api` | The route table (`http.ServeMux` panics on conflicting patterns, so constructing the server is itself a test), the auth matrix (static token, issued token, dual acceptance, exactly-401), the `POST /auth/token` contract, and that the deleted legacy routes — `POST /api/query` above all — stay deleted |
| `internal/api/handlers` | Saved-query CRUD over `httptest`, send-order validation |
| `internal/erp/hasavshevet` | The 2891-byte IMOVEIN record layout, Windows-1255 encoding, sequential order numbers |
| `internal/files` | Traversal rejection and allow-list enforcement |
| `internal/config`, `internal/secrets`, `internal/platform/atomicfile` | Round-trips, atomic replacement, and that failures are *reported* rather than swallowed |
| `internal/db` | DSN construction, password URL-encoding, the TLS options |

One test is environment-gated and skips by default:
`MIGRATED_QUERIES_PATH=<file> go test -run TestMigratedFileParses ./internal/queries`
validates that a real `queries.json` parses.

### On a real SQL Server

```bash
scripts/test/mssql.sh                  # Linux or macOS with Docker, about 10 s once the image is there
scripts/test/mssql.sh -run ExecuteAs   # the arguments go to go test
```

`internal/mssqltest` gives a test its own database with a small Hashavshevet company in it: `d := mssqltest.New(t)`, and
`d.Login(grants…)` for a login that is no sysadmin, as the connector's is on a box. The script starts a throwaway SQL
Server in Docker and removes it; CI's `mssql` job runs the same script. Without it these tests skip. A new package with
such tests goes into the script's `PACKAGES`.

- **This repository is public.** `schema.sql` holds the vendor's tables with the columns a test needs, and `seed.go`
  invents every row from a fixed seed. No client's names, notes, numbers or choice of columns, ever.
- **The rows are pinned** by `testdata/hashes.txt`. After a meant change of the seed: `scripts/test/mssql.sh -update`.
- **It writes only to a throwaway server:** SQL Server on Linux, with no database but the tests' own. Anything else is
  refused before the first write.
- **`EXECUTE AS … WITH NO REVERT` needs a batch with no parameter.** The driver sends a statement with one through
  `sp_executesql`, where the server refuses it. Set the session context first, then switch the user in a call of its own.
- **Discard a connection that switched its user** (`conn.Raw` returning `driver.ErrBadConn`): `Close` hands it back to
  the pool as it is.

### Coverage, honestly

The order pipeline (`erp/hasavshevet/send_order.go`) is the largest and least
covered code in the repo. The IMOVEIN byte layout and order numbering are tested;
`ProcessOrder` end-to-end is not. If you touch it, that is the gap to close —
ideally by comparing generated output against known-good captured files.

`erp/sap` (engine `sap-pricing-v2`) decides in plain Go, and every rule is a table
test (`pricing_test.go`, `stock_test.go`). The loaders' SQL is not run in CI: prove
a change against a real SAP database with `cmd/sap-price-check`
([price-and-stock.md](price-and-stock.md#sap-business-one)), read-only.

## CI

Three workflows, required reading if you change the release process:

| Workflow | Trigger | Does |
|---|---|---|
| `ci` | every push and pull request | gofmt check, vet, build, test — on `windows-latest`; the tests on a real SQL Server — on `ubuntu-latest` |
| `auto-tag` | push to `main` | creates the next patch tag |
| `release-windows` | `auto-tag` completing | **vet + test**, then builds both binaries, compiles the Inno Setup installer, publishes the release |

Consequences worth knowing:

- **Every push to `main` publishes a release.** Do not push half-finished work
  there. `[skip ci]` in the head commit message skips the workflows entirely —
  appropriate for documentation-only pushes.
- **A test failure blocks the release but not the tag.** `auto-tag` runs first, so
  a failed release leaves a tag with no release attached. Deliberate: better a
  dangling tag than a published installer nobody tested. Delete the tag, fix, push
  again.
- CI runs on Windows because of the GUI build tags and because the config/secrets
  tests exercise `PROGRAMDATA` and DPAPI.

### Contracts with older builds (plan 088 review m8, v1.0.32)

The link's upgrade runner of the build BEFORE judges a new build by what the new build writes: it runs the new
`provision.exe state` (`ok`, `result.daemon.{asked, version, health, queue.{queued, running}, error}`) and reads the new
link's `DataDir\link\session.json` (`build`, `connected`, `epoch`, `relay`, `connectedAt`, `liveAt`). A build that drops
or renames one of them, or changes its type, is rolled back in the field by the build before it. The golden files
`internal/provision/testdata/contract/state-runner-v1.0.31.json` and
`internal/link/testdata/contract/session-runner-v1.0.31.json` are those readers' views;
`TestContract_StateForTheOlderRunner` and `TestContract_SessionMarkerForTheOlderRunner` fail when a build breaks them.
Add a field freely; never remove or rename one listed there (a newer runner reading more gets a file of its own).

## House rules

These exist because each one was violated at least once and cost something.

**Write files only through `platform/atomicfile.Write`.** Three separate
temp+rename implementations had drifted apart and one of them reported success
when the rename failed, so a failed secret write looked fine and the daemon later
failed to start with no explanation.

**Decode request bodies with `decodeJSONBody`** (`handlers/json.go`). It applies
the shared 1 MiB limit, rejects trailing data and keeps numbers exact. Do not add
per-handler decoders or per-handler size constants.

**Respond with `respond.JSON` / `respond.Error` only.** One error envelope,
`{error, code, details}`, with a stable machine-readable `code`. There is no
second error shape any more.

**Never return a raw driver or filesystem error to a caller.** Log the detail, give
the caller a generic message plus a code. A DB error names schemas, hosts and
logins.

**`readFormConfig` must start from `f.cfg`**, never a zero `config.Config`, or a
GUI save silently drops every key without a widget, which on a production box
means resetting settings nobody intended to touch.

**Keep the tree gofmt-clean.** `.gitattributes` pins `.go` files to LF so the
formatting check is meaningful; before it existed, `core.autocrlf` made all 52
files look unformatted and hid four real problems.

## Adding an endpoint

1. Request/response structs in `internal/api/dto/`.
2. A `New…Handler(deps) http.HandlerFunc` constructor in `internal/api/handlers/`,
   one file per endpoint group. Decode with `decodeJSONBody`, respond with
   `respond.*`, map domain errors to codes explicitly.
3. Register in `internal/api/server.go` using Go 1.22 method patterns
   (`mux.Handle("POST /api/thing", wrap(h))`). `wrap` gives you logging, rate
   limiting and auth — do not bypass it.
4. Document the route and its error codes in [api.md](api.md).
5. Test it: `server_test.go` already fails if the route table conflicts; add
   behaviour tests over `httptest`.

Business logic belongs in an `internal/` package, not in the handler and never in
`cmd/`. A handler should validate, delegate and translate errors.

## Adding a saved query in production

Do not edit `queries.json` by hand on a live machine — the daemon owns it and holds
it in memory. Use the CRUD endpoints (`POST /api/custom_sql`,
`PATCH /api/custom_sql/{name}`). Hand-editing is for migration only, before the
daemon starts.

## Changing response value formatting

Don't, unless you mean to. Datetimes render as `…T00:00:00.000Z` and
`DECIMAL`/`NUMERIC`/`MONEY` as shortest-form JSON numbers specifically to match
what the old Node connector emitted, because a live backend parses it.
`internal/queries/normalize_test.go` pins this. Changing it is a breaking API
change and needs coordinating with the backend.

## Project memory

`../.claude/docs/` records why things are the way they are — the two predecessor
repos, every significant decision with its rationale, the implementation log
including the production cutover, and the live box's exact settings. When something
looks arbitrary, the answer is usually in `02-decisions.md`.
