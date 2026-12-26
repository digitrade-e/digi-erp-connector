# The Digi views (`digi-views`)

Digi, the AI sales rep, may read a Hashavshevet company only through views that show it exactly what it may see. This
page is the command that installs, checks and removes them (`internal/digiviews`, `internal/provision/digi_views_cmd.go`).

**This release ships no views yet**, so `plan`, `apply` and `verify` answer `digi_views_none` and nothing changes on any
box. The views come with a later release; the route that reads through them is not built.

## What is in the database

| Object | What it is |
|---|---|
| schema `digi`, owned by `dbo` | Holds the views and nothing else. `dbo` owns it so the views can read `dbo`'s tables for a user who may not |
| user `digi_reader`, without a login | May `SELECT` in the schema, and nothing else in the database. Nobody can log in as it |
| the connector's own database user | Gets `IMPERSONATE` on `digi_reader` (it becomes that user for one read) and `VIEW DEFINITION` on the schema (it checks the views' text) |

The schema, the user and each view carry the extended property `digi_views`, whose value is the catalog's version. The
views' text is fixed in the connector's release and is the same for every company: this repository is public, so no
client's names, numbers or choice of columns are in it.

## The four actions

| Command | Runs as | What it does |
|---|---|---|
| `digi-views plan` | the connector's own login | Prints the exact statements `apply` would run. Writes nothing |
| `digi-views apply --spec -` | the administrator on stdin | Replaces what an earlier version made with this release's, in one transaction, then runs `verify` as the connector's own login |
| `digi-views verify` | the connector's own login | Checks everything below. Writes nothing in the database |
| `digi-views remove --spec -` | the administrator on stdin | Drops all of it, in one transaction. Needs no working login of the connector's |

The input of `apply` and `remove` is `{"admin":{"user":"…","password":"…"}}`. It is used once and never stored.

**The administrator must own the database** (`db_owner`, or sysadmin). `CREATE SCHEMA`, `ALTER ANY USER` and
`CREATE VIEW` granted one by one are not enough: SQL Server refuses such a login both `CREATE SCHEMA … AUTHORIZATION
dbo` and the grant of `IMPERSONATE`. `apply` checks this first and answers `digi_views_not_owner`.

`apply` and `remove` change nothing when:
- the database has a schema `digi`, a user `digi_reader` or an object in that schema without our mark
  (`digi_views_foreign`). `plan` runs as the connector's login, which the server does not show a user it has no right
  on, so a foreign `digi_reader` is found by `apply` only;
- the connector's own login owns the database, or has no user of its own there (`digi_views_login`, `apply` only). Give
  it a login of its own first (`db`, `leastPrivilege`);
- a lock is not free within 5 seconds, or any statement fails (`digi_views_failed`).

## What `verify` checks

- the connector's login does not own the database, and can become `digi_reader`;
- the installed version is this release's, every view's text is the shipped one, and the schema holds nothing else;
- `digi_reader` can read every view (`SELECT TOP (0)`: no row is read), and has no right outside the schema, none in the
  whole database, and none but `SELECT` in the schema;
- the database is not `TRUSTWORTHY`.

Anything else is a refusal, `digi_views_not_whole`, that lists the findings. `digi_views_unchecked` means the database
did not answer.

## The nightly check

On a box where `apply` ran, the service runs the same check at its start and every night at 03:00 local time, and again
after 15 minutes when it could not be made. `state` reports it as `digiViews`: the version applied and when, and the
last check with its time and findings. An ERP upgrade, a restored database or a changed grant shows there by the
morning. No check, an old one or one that is not `ok` means nothing may read through the views.

The record is two files in the data directory, `digi-views-applied.json` and `digi-views-check.json`. `remove` deletes
both.
