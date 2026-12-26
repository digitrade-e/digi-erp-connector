# The Digi views (`digi-views`)

Digi, the AI sales rep, may read a Hashavshevet company only through views that show it exactly what it may see. This
page is the command that installs, checks and removes them (`internal/digiviews`, `internal/provision/digi_views_cmd.go`).

**The views are version 0.2.0: not for a company's database yet.** They cover a buyer, a sales rep acting for one
customer, and an employee (`internal/digiviews/shipped.go`; the whole text: `internal/digiviews/testdata/shipped.sql`). Version 1.0.0 comes
once the reads were timed on a database of a real size, so that a company's IT agrees once. The route that reads through them is not built, so nothing reads them.

## What is in the database

| Object | What it is |
|---|---|
| schema `digi`, owned by `dbo` | Holds the views and nothing else. `dbo` owns it so the views can read `dbo`'s tables for a user who may not |
| user `digi_reader`, without a login | May `SELECT` in the schema, and nothing else in the database. Nobody can log in as it |
| the connector's own database user | Gets `IMPERSONATE` on `digi_reader` (it becomes that user for one read) and `VIEW DEFINITION` on the schema (it checks the views' text) |

The schema, the user and each view carry the extended property `digi_views`, whose value is the catalog's version. The
views' text is fixed in the connector's release and is the same for every company: this repository is public, so no
client's names, numbers or choice of columns are in it.

## The views

### A buyer, or a rep acting for one customer

| View | One row is | Beyond the ERP's own columns |
|---|---|---|
| `account_card` | the account: key, name, city | |
| `account_balance` | the account's balance | |
| `account_docs` | a document | `is_opposite` 1: a credit note or a return, so its amounts are to be taken off. `before_vat`: the total after the document's discount, before VAT |
| `account_doc_lines` | a line of such a document, every item | `to_supply`: what an order line still waits for |
| `account_purchases` | a line of a sale, only items the shop sells | `quantity` and `before_vat` are below zero on an opposite document, so a plain `SUM` is right |
| `account_cheques` | a cheque on one of the account's receipts | |
| `account_ledger` | a posted entry of the account card | |
| `account_open_items` | an entry not matched yet, with what is left | |
| `items` | an item the shop sells: key, name, group, unit | |
| `doc_types` | a document type the caller may see, with the company's name for it | `is_opposite` |

- **Left out by the views themselves:** drafts and replaced orders, a cancelled document, and the credit note or return
  that answers it. Both sides go, so lists and sums are right. A real return stays.
- **The account card and its open items keep a cancellation's two entries,** as the card the company prints does. Without
  them the entries would not add up to the balance on a day between the two.
- **Absent, because nobody has decided to show them:** cost and margin, card notes, guarantees and free-text remarks,
  from every view; the credit limit, stock quantities and prices, from these. A column cut from the answer only could
  still be filtered and summed on, so such a column is in no view.

### An employee

| View | One row is | Money |
|---|---|---|
| `docs`, `doc_lines` | a customer's document, a line of one | none: no amount, price or discount |
| `docs_amounts`, `doc_lines_amounts` | the same | totals, prices, discounts. A line's `before_vat` is below zero on an opposite document |
| `cheques` | a cheque on a customer's receipt | yes |
| `customers` | a customer: name, group, city, agent and terms codes | none |
| `customers_amounts` | the same customer | the balance |
| `customers_credit` | the same customer | the balance, the credit limit and what counts against it |
| `ledger`, `open_items` | a posted entry, an entry not matched yet | yes |
| `prices` | an item's price on an allowed list, from a date on | yes |
| `stock` | an item the shop sells, in one warehouse | none |
| `doc_type_counts` | a document type: a hash of its name and flags, and its documents in the last year | none, and no document |

`items` and `doc_types` serve employees too. Documents, cancellations and the books follow the same rules as above. A
document's `Reference` is left out: it is the number of the document it was built on, whose type may not be allowed.

An employee reads customers only: accounts of the groups in `digi.population` that are no dummies. Suppliers, banks and
the company's own accounts are in the same table, and no key opens them.

### The keys of a read

A read sets these in `SESSION_CONTEXT`, read-only, before it becomes `digi_reader`. **Each one is needed: a view gives no
row when a key it uses is missing.** What differs between companies is in them, never in the views' text.

| Key | Value |
|---|---|
| `digi.account` | the one account. A value longer than an account key, or with a letter the database cannot hold, matches nothing. In the employees' views `*` is every customer: it is said, so a lost key closes the read |
| `digi.population` | the account groups that are customers (employees' views) |
| `digi.price_lists` | the price lists this caller may see (employees' views). To the ERP a cost list is a price list like any other: leave it out here |
| `digi.views` | the views this caller may read, by name |
| `digi.doc_types` | the document types this caller may see |
| `digi.sales_types` | the types a purchase is counted from, credit notes included |
| `digi.opposite_types` | the types that take goods or money back; empty when the company has none |
| `digi.item_groups` | the item groups the shop sells. Dummy items are left out anyway |

Lists are comma lists without spaces, at most 4,000 characters. Set a key through an `nvarchar(4000)` variable:
`sp_set_session_context` refuses the type the Go driver gives an empty text. Refuse a longer list before it is cut.

In a row of another account every column is empty, not only filtered out: the server may try a condition of the caller's
text before it drops the row, and the message of an error there would carry the value.

### Changing the views

- Raise the version in `shipped.go`, then `scripts/test/mssql.sh -update` writes the text (`testdata/shipped.sql`) and the
  manifest (`manifest.json`). The tests fail until both match.
- **The views only grow.** CI refuses a view or a column that is gone, a column of another type, a key a view newly needs
  or no longer reads, and a changed text under an old version. The reads and the boxes are upgraded apart, so a box must
  answer yesterday's reads. Before 1.0.0 only the last rule holds.

Every release publishes the manifest as `DIGI_VIEWS.json`, listed in `SHA256SUMS`: the version, a hash of the whole text,
and per view its hash, its columns with their types and the keys it needs. `go run ./cmd/connector-views` prints it. The
types are those of the test company's tables, which follow the vendor's.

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
