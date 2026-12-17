# Hasavshevet Send-Order Flow

## Overview

`POST /api/sendOrder` accepts an order JSON payload, generates Hasavshevet
`IMOVEIN.doc` + `IMOVEIN.prm` import files, and optionally executes `has.exe`.
Processing is **asynchronous**: the API returns `202 Accepted` with a `jobId`
immediately; file writing and has.exe invocation happen in a single background
worker.

`jobId` is the reserved `lastOrderNumber` value (returned as a string).

**`historyId` is the idempotency key** (DIG-1291): one order per `historyId`. A
retry, a redelivery or a resend with the same `historyId` answers the first
order — same `jobId`, nothing written again. See [Idempotency](#idempotency--historyid-dig-1291).

## Improvements over the legacy Node.js flow

| Legacy (Node.js)                         | New (Go)                                      |
|------------------------------------------|-----------------------------------------------|
| External Windows Task Scheduler (5 min delay) | Immediate processing via in-process queue |
| BAT-based rename + has.exe orchestration | Direct Go exec.Command (Windows), no BAT     |
| Fragile JSON file increment (no locking) | Mutex-protected `OrderNumberStore`           |
| File collision possible under concurrency | Single-worker queue — one import at a time   |
| No structured logs or exit-code capture  | Structured logs with order number, duration, exit code |

---

## Architecture

```
HTTP POST /api/sendOrder
        │
        ▼
  Handler (validate)
        │
        ▼
  OrderQueue.Accept()  ──► historyId in DataDir/orders/index?
                           ├─ yes ─► 202 { status:"<its state>", jobId:"<its number>", replay:true }  (nothing else)
                           └─ no  ─► Peek counter → save entry (reserved) → move counter past it → queue
                                     └─► 202 { status:"queued", jobId:"<lastOrderNumber>" }
        │
        ▼ (background, single worker)
  Sender.ProcessOrder()
    1. validateOrderRequest()
    2. queryAccount()               — DB: [dbName].[dbo].[Accounts]
    3. queryRate()                  — DB: [dbName].[dbo].[Rates]
    4. buildIMOVEIN()               — map request → stockHeader + []stockMove
    5. generateDOC()                — fixed-length Windows-1255 bytes
    6. generatePRM()                — position-map Windows-1255 bytes
    7. Write IMOVEIN.doc/.prm       — to SendOrderDir (active files)
    8. Write IMOVEIN_N.doc/.prm     — to SendOrderDir/history/<N>/ (audit)
    9. runImporter()                — exec has.exe (Windows); no-op elsewhere
   10. index entry → written (files), retryable (failed before any file) or
       failed (error), then the job status
```

---

## File format

### IMOVEIN.doc

- One row per order line item.
- Fixed-length fields in Windows-1255 encoding.
- Each row is exactly **2891 bytes** followed by `\n`.
- Field positions match `IMOVEIN.prm`.

### IMOVEIN.prm

- Line 1: total record length (`2891`).
- Lines 2–87: `start end ;title` (1-based byte positions).
- Zero-length fields (line63) use `0 0 ;title`.
- Encoded in Windows-1255.

### Field mapping (key columns)

| PRM line | Field              | Width | Notes                                 |
|----------|--------------------|-------|---------------------------------------|
| line2    | AccountKey         | 15    | Required for some doc types           |
| line3    | MyID               | 9     | Always the connector's order number   |
| line4    | DocumentID         | 2     | **Required** — Hasavshevet doc type; `documentId`, else the table below |
| line8    | Asmahta2           | 9     | **Required** — external reference; `asmahta2`, else the order number |
| line12   | Warehouse          | 9     | `warehouse`, else `1`                 |
| line18   | VAT %              | 5     | `vatPercent`, else `18.00`            |
| line22   | ItemKey / SKU      | 20    | **Required**                          |
| line23   | Quantity           | 10    | **Required, must not be zero**        |
| line24   | Price              | 10    | originalPrice from request            |
| line71   | Move details       | 20    | `details[i].note` (DIG-1551), else blank |
| line31   | Customer's item number | 20 | `customerItemNumbers` (DIG-2927), else blank |
| line72   | Move warehouse     | 9     | `details[i].warehouse` (DIG-1741), else blank = line12 |
| line63   | (unused)           | 0     | Skipped per Hasavshevet docs          |
| line87   | Allocation number  | 250   | Written as empty; Hasavshevet fills   |

### Document type codes

When the request has no `documentId` (see [Document fields](#document-fields-dig-1295)):

| Request `documentType` | Header `line4` | Currency condition |
|------------------------|----------------|--------------------|
| `ORDER`                | `30`           | `ש"ח` (ILS)        |
| `ORDER`                | `32`           | Any other currency |
| `QUOATE`               | `40`           | —                  |
| `RETURN`               | `74`           | —                  |

These are Hashavshevet-6 codes, and what each one **is** differs per company: the importer translates line 4 through
the company's own `DocumentsDefV6`. A code the company does not map refuses every line; a code it maps to another kind
of document (a purchase invoice where a quote was meant) imports with no error. `digi-erp-connector-provision state`
with `{"documentCodes":true}` reads the company's table — each code, the document type it becomes and that type's kind
flags ([provisioning.md § logs and state](provisioning.md#logs-and-state-plan-086-c4)). The type is not always the
code's own `ID`: when the import issues its documents and the code's `AgentDocComrade` is above 0, Hashavshevet
creates the document as that type, and −1 there makes the code not importable. The read answers both.

### Document fields (DIG-1295)

The IMOVEIN header's ERP details belong to the tenant, not the connector: they
are erp-manager configuration (mapping constants per document mode — e.g. BFL:
ORDER → 31, price offer 40, return 74; warehouse 81, 8 for quotes and returns —
plan 075 P1-2) sent with each order. All four are **optional**; each one absent
or `null` keeps today's value, so a request without them writes exactly the
bytes it always did (pinned by `testdata/imovein/*`, generated from the code
before DIG-1295).

| Request field | IMOVEIN | Accepted | Written as | Absent |
|---|---|---|---|---|
| `documentId` | line4, 2 chars | whole number 1–99 | `31` | the type table above (30 / 32 / 40 / 74) |
| `warehouse` | line12, 9 chars | whole number 1–999 999 999 | `81` | `1` |
| `vatPercent` | line18, 5 chars | 0–99.99, at most two decimals | always two decimals: `17` → `17.00`, `18.5` → `18.50` | `18.00` |
| `asmahta2` | line8, 9 chars | 1–9 digits — the B2B cart id | as sent (`000123` stays `000123`) | the order number |

- Each may be a JSON number or a string (`31` or `"31"`). `documentId` replaces
  the whole type rule, ORDER's currency switch included. `MyID` (line3) is
  always the connector's order number, whatever `asmahta2` says.
- Anything else — a fraction where a whole number belongs, a sign, an
  exponent, `0` for `documentId` / `warehouse`, a VAT rate that would have to be
  rounded (`18.555`) or does not fit (`100`), a 10-digit `asmahta2`, `true` — is
  `400 VALIDATION_ERROR` with `details.field` naming the field, checked before
  anything is reserved. Nothing is ever cut to fit (the writer would truncate
  silently, so it is never handed a value that does not fit).
- Idempotency (DIG-1291) is unchanged: a repeat of a `historyId` answers the
  first order and writes nothing, whatever document fields it now carries (a
  different body is logged). A `retryable` order re-queued by a repeat is
  written from the repeat's body, as before. A request without the fields
  hashes as it did before them, so replays across the upgrade are not
  reported as changed.
- Not here: BFL's legacy writes returns as `TMP_` drafts. That is a choice of
  file and import flow, not a header field, and waits on BFL's answer (plan 075
  §8 Q6); nothing in these fields blocks it. Model (a) below names a return's
  file `TMP_IMOVEIN_<n>.doc`, as the legacy does.

### Header fields (DIG-1315)

A tenant's declared order fields (delivery name, address, city, phone, PO
number, delivery flags; plan 075 § P3-4) reach the document header through an
optional `header` object, which erp-manager's mapping fills per tenant. The
connector knows only the Hashavshevet fields; which order field goes where, and
with which value (BFL: delivery note → `extraSum2` = 99, self pickup →
`extraSum3` = 18), is the tenant's erp-manager config, never code.

| `header` key | IMOVEIN | Kind | Max (official / legacy) | Written |
|---|---|---|---|---|
| `accountNameDetail` | line5 AccountName | text | 49 / 49 | `<account name>\|<detail>` (the legacy's `name + "\|" + CustName`) |
| `address` | line6 Address | text | 50 / 50 | replaces the account's address |
| `city` | line7 City | text | 50 / 50 | replaces the account's city |
| `phone` | line35 Phone | text | 30 / 30 | replaces the account's phone |
| `agent` | line11 Agent | text | 9 / 9 | replaces the account's agent: the Hashavshevet code of the agent who sent the order. Written only when an account or a document in Hashavshevet carries the code; unknown, or not checkable (no database, a failed read): the account's agent stays and the log says why |
| `extraText1`…`extraText5` | line45…49 | text | 50 / 50 | as sent |
| `extraSum1`…`extraSum3` | line50…52 | number | 13 / 12 | as sent |
| `extraNum1`, `extraNum2` | line81, 82 | number | 13 / 12 | as sent |

- **Absent stays today's.** No `header`, `null`, `{}`, or a key that is
  absent, `null` or blank (`""`, spaces only) writes exactly what was written
  before: the account's value for line5/6/7/11/35, blank for the extras. Pinned by
  the goldens (`testdata/imovein`, `testdata/imovein-legacy`) and
  `TestHeader_EmptyIsTheGoldenBytes`; a request without `header` hashes as
  before (DIG-1291 replays are not reported as changed).
- **Values.** A JSON string or number. A text counts characters as written:
  one Windows-1255 byte each (Hebrew included), a line break (CR LF, CR or LF)
  written `. ` counts two, a `'` is dropped (as for every other text of the
  record), a character Windows-1255 lacks is written `?` (as for every other
  text). Any other control character (a tab, NUL) is refused. A number is
  `-?digits(.digits)?` in ASCII, written exactly as sent (`99`, `12.50`); no
  exponent, `+`, spaces or comma.
- **Refused, never cut.** An unknown key (no free-form keys; also the
  Hashavshevet spelling `ExtraText1` — keys are case-sensitive), a key given
  twice, a value of another kind (`true`, an object, an array), a `header` that
  is not an object, or a value over its field is `400 VALIDATION_ERROR` with
  `details.field` = `header/<key>` (or `header`), before a number is reserved.
  The value is never echoed. With `sendOrderFormat: legacy` the numbers are
  12 characters: a 13-character one is refused unless the cut drops only zeros
  after the point.
- **`accountNameDetail`** is joined to the account name with `|`. The detail
  is always written whole; when the account name is too long for both, the name
  loses its end (it was always cut to the 50 characters of line5).
- **Echo.** When the request carries `header` (anything but absent or `null`),
  the 202 answer adds `"headerApplied": [<keys written>]`, in the table's order
  (`[]` when none was set). A connector older than DIG-1315 ignores `header`
  silently and never answers `headerApplied`: a caller that sends a header and
  gets no `headerApplied` knows the fields were not written. On a replay
  (DIG-1291) the echo names this request's fields; the document is the first
  request's, as for every other field.
- **Upgrade order.** The connector on the tenant's write node must be this
  release or later BEFORE erp-manager's mapping sends any `header` field;
  otherwise the order is written without them and only the missing echo says
  so.

### Line notes (DIG-1551)

Each line of `details` may carry a `note`: the buyer's note on that line, written
to IMOVEIN **line71, פרטים בתנועה** (20 characters) of that line's record. Every
other field of the record is unchanged; a request with no notes writes exactly the
goldens' bytes and hashes as before (omitempty, the DIG-1291 index).

| Request field | IMOVEIN | Accepted | Absent / `""` |
|---|---|---|---|
| `details[i].note` | line71, 20 chars | text, ≤ 20 characters as written | blank, as before |

- **Never cut** (decision 2026-11-26): a note that does not fit is `400
  VALIDATION_ERROR`, `details.field` `details[<i>]/note`, checked before a number
  is reserved; the writer checks again for every other caller
  (`ValidateLineNotes`, `line_note.go`). The B2B shop caps the input at the same
  20 characters, so a buyer never meets the 400.
- **Characters (v1.0.44):** only Hebrew letters (א–ת), Latin letters, digits, a space
  and `. , - / ( ) + :`. A line break, a quote, a tab, `% & | ^ < > ! ; \`, niqqud or an
  emoji is refused (naming the character), never stripped or converted: operators
  report that such characters in a free text break the importer's BAT run
  (Digitrade, 2026-11-26). Counted after the edge spaces are trimmed; every admitted
  character is one Windows-1255 byte. Only spaces is refused too.
- `sendOrderFormat: legacy` has no field 71 (width 0): any note is refused there
  (`ValidateLegacyFit`), never dropped.

### Customer item numbers (DIG-2927)

`customerItemNumbers: true` on the order (off by default) writes each line's own
number at this customer to line31 (מפתח חליפי, 20 characters), read from
`dbo.AlterKeys` when the file is built (`customer_item_number.go`).

- The account's own numbers come first, then those of the account it is assigned
  to (`Accounts.AssignKey`). With several numbers for one item, the first in
  ascending order is written. Leading zeros are kept.
- It never stops an order. No number, no database, a failed read (10 s cap), a
  number over 20 characters or with a character a line note may not carry: the
  field stays blank, and all but the first are logged.
- `sendOrderFormat: legacy` has no field 31: nothing is written, and it is logged.
- Idempotency: the field is `omitempty`, so a request without it hashes as before.

### Line warehouses (DIG-1741)

Each line of `details` may carry its own `warehouse`: the warehouse that line is
taken from, written to IMOVEIN **line72, מחסן בתנועה** (9 digits) of that line's
record. One document can then take its lines from several warehouses (Groopy: by
the item's product line, 3 / 19 / 34).

| Request field | IMOVEIN | Accepted | Absent / `null` |
|---|---|---|---|
| `details[i].warehouse` | line72, 9 digits | whole number 1-999 999 999, a JSON number or a string | blank: the line takes the document's warehouse |

- **The fallback order** is Hashavshevet's own: a blank line72 means the
  document's warehouse, line12, which is still the order-level `warehouse`, else
  `1` (DIG-1295). A line without a warehouse is therefore written exactly as before.
- **Why line72 and not line12 on that row:** line12 (מחסן) is a header field. It
  is repeated on every row of one document and read as the document's warehouse,
  so a different value per row would not say "this line's warehouse". line72 is
  the per-move warehouse the official layout carries for exactly this. The
  document's line12 is unchanged.
- **Validation** is the order-level `warehouse`'s: `0`, a sign, a fraction, text or
  more than nine digits is `400 VALIDATION_ERROR`, `details.field`
  `details[<i>]/warehouse`, before a number is reserved; the writer checks again
  for every other caller (`ValidateLineWarehouses`, `line_warehouse.go`).
- **Idempotency:** `OrderLineItem.Warehouse` is `omitempty`, so a request with no
  line warehouses hashes as before (the DIG-1291 index); adding one changes the
  hash like any other change of the order.
- **Legacy layout:** `sendOrderFormat: legacy` has no field 72 (width 0). A line
  warehouse equal to the document's warehouse loses nothing and is accepted; any
  other is refused (`ValidateLegacyFit`), never dropped: the line would otherwise
  leave from the wrong warehouse.
- An older connector ignores `details[i].warehouse` silently: every line takes the
  document's warehouse.
- **To prove on the first test order:** Hashavshevet imports one document whose
  lines carry different line72 values, and each move's warehouse (`StockMoves`)
  is the line's.

### The legacy layout (DIG-1297) — `sendOrderFormat: legacy`

The old Digitrade app writes IMOVEIN in a layout of its own, and a Hashavshevet
scheduler set up beside it (BFL: WizSched with the static `imovein.prm` in
`herp`) reads only that layout. `sendOrderFormat: legacy` writes it, byte for
byte:

- 37 of the fields 2–86 are written; each is the Windows-1255 value cut to its
  width, padded with spaces, plus **one separator space**: **1296 bytes** + `\n`
  per line. Widths differ from the official table (17: 6, 18: 4, 23: 9, 24: 9,
  26: 6, 50–52: 12); 20, 21, 25, 27 (currency, rate), 33 (packs), 60 (VAT id),
  79, 80 and 87 are absent; 13, 58 and 59 are written blank.
- Its PRM lists fields 2–86 as `start end ;title` with the next start two past
  the end, `0 0` for a field not written, and line 1 = `1297`, the next start.
  Titles are the legacy's (line 69 carries a TAB).
- Only the layout is the legacy's: what goes into each field is the request's,
  built exactly as for the official layout (the document fields above
  included). The legacy's content quirks are not copied — it cut remarks at
  250 UTF-8 bytes (half a Hebrew letter makes iconv drop the field), turned a
  newline in a name into a space (here `. `), and rounded half up where Go's
  `%.2f` rounds the binary value; and its `iconv //TRANSLIT` spells some
  symbols out (`©` → `(C)`) where the connector writes `?` — Hebrew, ASCII and
  Windows-1255's own punctuation are identical. A byte-compare with real legacy
  orders (plan 075 P1-6) should expect those: the harness and its procedure are
  [order-cutover-proof.md](order-cutover-proof.md) (`cmd/imovein-compare`).
- A number the narrower fields would change is refused with `400
  VALIDATION_ERROR` naming the field (`vatPercent`, `discount`,
  `details[i].quantity|originalPrice|discount`) before a number is reserved,
  and again by the writer. A cut that drops only trailing zeros after the point
  keeps the number and passes: `18.00` is written `18.0`, exactly what the
  legacy writes for 18 % VAT. Text fields are cut as the legacy cuts them.
- Goldens: `internal/erp/hasavshevet/testdata/imovein-legacy/`, written by
  **running** the legacy functions (`generate.php`, which lifts
  `WriteDocSpaces`, `getHerpOrderConstantLengths`, `prepareForHerpDoc`,
  `CreatePrmDoc` and `CreateMainDoc` out of the old app's `global_api.php` and
  calls them on `cases.json`; `source.txt` pins the file). Regenerate, never
  hand-edit.

---

## Configuration

Add these fields to `digi-erp-connector.yaml`:

```yaml
sendOrderDir: "C:\\digiorders"       # Working directory for IMOVEIN files
hasBatFile:   "C:\\Hash7\\digi.bat"  # Masofon-generated BAT launcher (preferred)
# hasExePath and hasParamFile are the legacy direct has.exe path.
# Use hasBatFile instead when Masofon generates the BAT launcher.
hasExePath:   ""
hasParamFile: ""
```

`sendOrderDir` is also where `lastOrderNumber.json` is written (compatible
with the legacy Node app's `config/lastOrderNumber.json` format).

**Execution priority**: `hasBatFile` is checked first. If set, `cmd.exe /C <hasBatFile>`
is run from the BAT file's own directory (so relative paths like `-p"digi.bat"` inside
the BAT resolve correctly). If `hasBatFile` is empty, `hasExePath` is used as fallback.
If both are empty, files are written but no importer is invoked (useful for testing
file output on non-Windows or before the importer is configured).

Because orders are processed by a **single worker**, the sequence for each order is:
1. Write `IMOVEIN.doc` + `IMOVEIN.prm` to `sendOrderDir`
2. Run `digi.bat` and **wait** for it to exit
3. Only then dequeue and start the next order

This guarantees that `IMOVEIN.doc/.prm` always contain the current order when the
importer runs, eliminating the race that caused only the last order to be imported.

### Model (a) — `sendOrderPickupDir` (DIG-1297)

When the ERP already has an importer watching a folder — BFL's WizSched reading
`C:\xampp\htdocs\herp` beside the legacy app — a second `has.exe` from the
connector would race it and overwrite its PRM. With `sendOrderPickupDir` set,
the connector only leaves each order there for that importer (the receipts'
model (a), A-2', DIG-929):

```yaml
sendOrderDir:       'C:\digi\orders'          # the connector's own: counter + history copies
sendOrderPickupDir: 'C:\xampp\htdocs\herp'   # the scheduler's folder: one IMOVEIN_<n>.doc per order
sendOrderFormat:    legacy                     # the layout that scheduler's imovein.prm describes
# no hasBatFile / hasParamFile: the scheduler imports, the connector runs nothing
```

Per order, under the single worker:
1. The number must be free in the pickup folder: no `IMOVEIN_<n>.*` or
   `TMP_IMOVEIN_<n>.*` there, any case — someone's order waiting, its `.prm`, or
   one already imported (Masofon renames it `<name>.….MASOFON2.BAK`). A used
   number fails the order **for good** (`failed`, nothing written): writing
   would put a second document under one reference into the books. It means the
   counter overlaps another writer's numbers — seed it past them (plan 075
   cutover). A file the scheduler moved away cannot be seen; the seed is what
   keeps the ranges apart, this check only stops the mistake it can see.
2. The history copies `history/<n>/IMOVEIN_<n>.doc` + `.prm` go to
   `sendOrderDir` — never the pickup folder, which on a real install sits under
   a web root.
3. Last, `IMOVEIN_<n>.doc` (`TMP_IMOVEIN_<n>.doc` for a `RETURN`, the legacy's
   name for its returns) appears in the pickup folder **whole and never over
   another file**: written as `.IMOVEIN_<n>.doc.tmp-*` (which `imovein*.doc`
   does not match) and renamed without replacing (`MoveFileEx` without
   `MOVEFILE_REPLACE_EXISTING`; a hard link off Windows). No `.prm` is written
   there — the scheduler has its own — and no importer runs, whatever
   `hasExePath` says (receipts may use it).

A pickup folder that cannot be read (missing, a share not there) or takes no
file (read-only, a write the ACL denies — probed with an empty temp file before
the history copies) fails the order before anything is written, so a repeat of
its `historyId` queues it again under the same number once the folder is
fixed. Only the final no-replace rename can still fail after the history
copies; that order is `failed` for good (troubleshooting.md § The order index).
The connector never creates the pickup folder.

Refused at start and at the GUI's save (`config.ValidateOrders`, only when
orders are configured): a `sendOrderPickupDir` without an explicit
`sendOrderFormat` (the scheduler's PRM reads one layout — BFL's the legacy one —
so the layout is never left to the default there); a relative one; one that is, or
holds, `sendOrderDir`; one that is `sendReceiptDir` (`herp\receipts` beside
`herp` is fine); `hasBatFile` or `hasParamFile` set beside it; a
`sendOrderFormat` other than `official` / `legacy`. Unset, every install writes
and imports exactly as before.

The names follow the plan 056 survey of BFL's write node (2026-10-20): its
receipt profile is the wildcard `kupain*.doc`, and `ImportLog` shows the order
profile reading `herp\imovein_<n>.doc` with the static `imovein.prm`. Read
`masofon.ini`'s `digitrade` and `digitrade_tmp` lines on the box before the
first live order (plan 075 P1-6; BFL §8 Q4).

### documentRule — `POST /api/v2/sendOrder` (plan 087)

Each tenant writes Hashavshevet documents by its own rules (BFL: order 31 / quote 40 permanent, return 74 temporary
with the `TMP_` prefix; several counters with disjoint ranges; test ranges before cutover). Two layers:

- **ERP-manager's outbound mapping** (per order mode) sends, with each order, a `documentRule` of **keys only**:
  `{"v": 1, "temporary": false, "folder": "herp", "counter": "b2b"}`. Never a path or a file name: the connector runs
  as LocalSystem, and whoever can edit a mapping must not be able to choose where it writes or which name the
  importer sees.
- **The box** (`config.yaml`'s `documents`, set only by the signed `counters` / `documents` provision commands)
  says what each key means:

```yaml
documents:
  counters:
    b2b:      {kind: orders,   min: 1000000, max: 1999999, store: lastOrderNumber}  # today's counter, in place
    b2b_test: {kind: orders,   min: 9000000, max: 9099999, test: true}               # DataDir\counters\b2b_test.json
    receipts: {kind: receipts, min: 500000,  max: 599999,  store: receiptNumber}     # today's receipt store, in place
  folders:
    herp:      {kind: orders, path: 'C:\xampp\htdocs\herp',      namePattern: '{prefix}IMOVEIN_{n}.doc', tempPrefix: TMP_, layout: legacy}
    herp_test: {kind: orders, path: 'C:\xampp\htdocs\herp_test', namePattern: '{prefix}IMOVEIN_{n}.doc', tempPrefix: TMP_, layout: legacy, test: true}
    herp_receipts: {kind: receipts, path: 'C:\xampp\htdocs\herp\receipts', namePattern: 'KUPAIN_{n}.doc'}
  receipts: {folder: herp_receipts, counter: receipts}
```

The rule is read on **`POST /api/v2/sendOrder` only**. An older connector answers that route 404 and writes nothing
(its lenient decoder would drop `documentRule` from `/api/sendOrder` silently and write under the default counter and
name), and `/api/sendOrder` ignores the key as before. No rule = exactly today's output (the DIG-1295 precedent).

Before anything is reserved (else `400 VALIDATION_ERROR`, `details.field` `documentRule/<key>`): the object's keys
are exactly `v`, `temporary`, `folder`, `counter` (case-sensitive, each once); `v` the number `1`; `temporary` a
JSON boolean or the string `"true"`/`"false"` (any case), `"1"`/`"0"` (review R8: the B2B casts only INT, FLOAT and
BOOLEAN outbound values, and ERP-manager's boolean constant type is BOOL — normalised at decode, so `"true"` and
`true` are the same frozen rule); `folder` an orders
folder and `counter` an orders counter configured on the box; a **test counter only into a test folder** (a test
number must never reach the production books) and **a test folder only from a test counter** (review m10: a
production number there is a real order the books never import, and a gap in the production series); `temporary: true` only on a folder with a temporary prefix; a retired
counter issues nothing. The folder's layout (`official`/`legacy`) replaces `sendOrderFormat` for that order, its
legacy-fit check included.

**A repeat is checked against what was frozen, not against the box** (review m3): the `historyId` is looked up in the
order index first, and a known key replays, re-queues (retryable) or answers 409 by the rule frozen at its
reservation — even when its folder or counter key is gone (a folder removed with nothing in flight, a `restore`, the
implicit `orders` key adopted under another name). Only a **new** order has its rule's keys and its layout checked
(the malformed-rule checks above apply to every request). A re-queued order whose folder key is gone is refused by
the worker and stays retryable until the folder is back.

**Frozen at reservation.** Under the queue's lock the counter's next number is taken (`503 COUNTER_EXHAUSTED` outside
its range, nothing reserved), and the index entry stores the rule with the resolved file name:
`"rule":{"counter":"b2b","folder":"herp","temporary":true,"fileName":"TMP_IMOVEIN_1000123.doc","counterTest":false,"folderTest":false}`
— the counter's and the folder's test flags frozen too (review R2): a re-queue or a write that finds the folder's
flag changed since writes nothing and leaves the order retryable (`503 FOLDER_TEST_CHANGED`; `state`'s
`orders.folderTestChanged` lists them) until the flag is back. Every re-queue and
recovery uses the stored rule, never the repeat's (before plan 087 a retry re-queued with the repeat's body); a repeat
of the `historyId` with another rule — or none, through `/api/sendOrder` — answers `409 DOCUMENT_RULE_CONFLICT`. The
`202` echoes `{"counter","number","fileName","folder"}` (the frozen ones on a replay): the reference DIG-1300 lacks,
and the per-document proof that the rule was applied.

**The write** is model (a) into the typed folder, whatever the box does with rule-less orders: the number must be
free there under the folder's pattern — `<stem><n>.` and `<tempPrefix><stem><n>.`, any case, `.MASOFON2.BAK` included
— else the order fails for good; the folder must take a file (probed first: retryable); the history copies keep
`history/<n>/IMOVEIN_<n>.doc/.prm` (recovery and the re-queue check read that name); last the file appears whole and
never over another (`.<name>.tmp-*`, a no-replace rename). No `.prm` in the folder, no importer. The folder's path
and layout are read from the config when the worker writes; a folder removed from the config makes the order
retryable (`documents` refuses removing or moving a folder with unfinished orders frozen for it).

**Who can write to the folder** (plan 087 review M1): only the administrators. The `documents` command refuses a
folder others can write to (`folder_writable`; `allowWritable` over WinRM only), and the daemon reads every typed
folder's writers in the background (review R3: right after its start — until then a typed folder behind the link
counts as refused —, a refused folder again at most once a minute when an order needs it, an allowed one every ten
minutes): behind the link an order into one others can write to is `503 FOLDER_WRITABLE`, nothing reserved (a re-queue
waits the same way) — [troubleshooting.md](troubleshooting.md#a-folder-others-can-write-to).

**Downgrade.** Never put a build older than v1.0.30 back on a box that has counters or folders configured, or that
took an order with a rule: it ignores `documents` (lenient YAML), refuses index entries holding a `rule` (strict
decode: `ORDER_INDEX_UNREADABLE` for those keys), its global recovery pushes `lastOrderNumber.json` past every
range's history (its production orders take test-range numbers; upgraded back, the production counter is above its
`max`: `COUNTER_EXHAUSTED`), and its GUI's save drops the `documents` block. The hand repair:
[troubleshooting.md § A downgrade below v1.0.30](troubleshooting.md#a-downgrade-below-v1030-plan-087).

---

## Order numbering

`lastOrderNumber.json` format (identical to legacy Node):

```json
{ "lastOrderNumber": 1000295 }
```

The file can be seeded by copying the legacy file to `SendOrderDir/lastOrderNumber.json`.
The Go store will continue from where the legacy app left off.

A **missing** file starts at 1 (a fresh install). A file that exists but holds
no usable number (not JSON, no `lastOrderNumber`, `null`, a string, a fraction,
a negative) is refused and left as found: no new order is accepted (`503
ORDER_COUNTER_UNREADABLE`, the reason in the log) until a person repairs it. Until
DIG-1291 such a file silently restarted at 1. Other fields in a legacy file are
ignored. The file is written by atomic rename.

**Plan 087 (v1.0.30):**

- The order counter never issues past **999 999 999** (`503 COUNTER_EXHAUSTED`): IMOVEIN's MyID (line3) and the
  default asmahta2 are nine digits, and a tenth was cut silently.
- Today's counter becomes a **named counter in place** (`counters create … store: lastOrderNumber`); the file stays
  here in its legacy format. With counters configured a **missing** file is refused (`503 COUNTER_MISSING`), never 1
  again; and the counter's range applies (`COUNTER_EXHAUSTED` outside it). Other counters keep their own store,
  `DataDir\counters\<key>.json` `{"last": N}`, failing closed when missing.
- **Recovery and the "never at or below the highest issued" guard are per counter**, over the numbers in its range
  (index entries and `history/<n>`). Before, both were global: with a second counter in another range (b2b
  1 000 000–1 999 999, shopify 5 000 000–5 999 999) the first shopify order made the next b2b number "already issued",
  and recovery moved b2b's counter into shopify's range. A counter that cannot be read refuses its own orders only.
- **Ranges are disjoint on a box** — test and production, orders and receipts, retired counters included (the
  daemon refuses an overlap at start, the GUI at save, provision before writing). The job id, the status lookup, the
  history folder and the re-queue check are keyed by the number alone; disjoint ranges keep them unique without
  changing the `jobId` on the wire. A number in no range (an old series) fences nothing and is logged.
- A counter moves only through the signed `counters` command (create, range, start-from upward with `expectLast`,
  retire), never on the data path; `GET /api/counters` reads them.

---

## Idempotency — historyId (DIG-1291)

Before DIG-1291 every POST reserved a new number, so a retry, a redelivery or a
resend of the same order wrote a second Hashavshevet document. Now `historyId`
is the order's key; the B2B sends `<cartId>-<releaseToken>` per release (the
same for every retry of that release, new for a new release) or `Web-<cartId>`
for an order that never waited for approval. The connector treats it as an
opaque string: compared byte for byte, never trimmed or re-cased.

**The index** — `DataDir/orders/index/<sha256(historyId)>.json`, one file per
key. The file name is the key's SHA-256 (the key is free text, so it never
becomes a path); the raw key is stored inside and checked against the name on
every read. Fields: `key`, `number`, `state`, `requestSha256`, `files`,
`error`, `retries`, `reservedAt`, `finishedAt` — no order content. Directories
0700 and files 0600 on Unix; on Windows the data directory's protected DACL
applies. Every reservation is logged — `sendOrder historyId="…": order N
reserved and queued (index <file>)` — which is how a person maps a key to its
number and file.

| `state` | Meaning | A repeat of the key answers |
|---|---|---|
| `reserved` | number owned; queued or being written | `queued` / `running` (from memory) — or **`unknown`** after a restart |
| `written` | files written (importer run, if any) | `done` |
| `retryable` | failed **before any file was written**, or never started (the connector stopped first); the error text is kept | **queues it again under the same number** → `queued` |
| `failed` | failed once a file may exist (IMOVEIN.doc written, a later file not); the error text is kept | `failed` — never written again |

**A repeat** (same `historyId`) answers `202` with the **first** `jobId`, the
order's current `status` and `"replay": true`; it reserves no number and writes
nothing — with one exception, below. It needs no queue slot, no counter and no
recovery (a known key is answered even while `lastOrderNumber.json` is
unreadable). A first answer has no `replay` key (its shape is unchanged). A
repeat whose body differs from the first is still answered with the first order
and logged as a warning. ⚠ So a `202` is not by itself "the order was written":
read `status` (`failed`, `unknown`), or poll `GET /api/sendOrder/{jobId}`.

**Retryable** — most failures happen before anything is written: validation,
the customer account (no details, database unreachable), building the file, the
history folder, or `IMOVEIN.doc` that cannot even be opened (a Windows sharing
violation while the importer holds it). The worker marks those
(`ErrOrderNotWritten`) and the entry `retryable`; so are orders still queued
when the worker is stopped (the drain timed out: `Stop` waits for that record).
A repeat of the key (the B2B's resend reuses it) queues the order again **under
its first number** — no new number, no gap — and answers `202 {"status":
"queued", "replay": true}`. The entry is saved `reserved` before the job is
sent, so racing repeats queue it once. A repeat uses its own body (the entry
holds none). A full queue answers `QUEUE_FULL` and leaves it retryable. A
retryable entry whose number is not safely its own — `history/<n>/IMOVEIN_<n>.doc`
already exists, or another entry holds `n` (a hand edit gone wrong, a number
reissued) — is never queued again: the repeat is answered `failed` and the log
says `ORDER NOT QUEUED AGAIN` with the reason. Once `IMOVEIN.doc` has been
opened a file may hold part of the order, so any later failure is `failed`,
final for the key: a re-release is a new key from the B2B.

⚠ **`failed` does not say whether a resend will write it.** The status
endpoint and a repeat's answer show a `retryable` order as `failed`, the same
word as a final failure, so a poller cannot tell the two apart. The caller's
rule must be **resend once on `failed`** (same `historyId`): a retryable order
is then queued again (the answer says `queued`), a final one answers `failed`
again, and that second `failed` is final. For the B2B this is plan 075 P1-4
(the outcome) and P1-5 (resend).

**`unknown`** — an entry still `reserved` when the connector starts: the order
was accepted, and whether its files were written (and imported) was never
recorded. It is never written again on its own; startup logs `ORDER OUTCOME
UNKNOWN` with the key, the number and where to look. The supported way back is
in [troubleshooting.md](troubleshooting.md): with no
`sendOrderDir/history/<n>/IMOVEIN_<n>.doc`, set `state` to `retryable` and the
next repeat writes it under order `n`.

**Order of writes** — under the queue's lock, so two POSTs of one key never
both miss the index: read the counter (`Peek`) → save the entry (`reserved`) →
move `lastOrderNumber.json` past it → queue. The entry that owns a number is on
disk before the counter moves on, so a number is never owned by nobody, and
never by two keys:

- crash after the entry, before the counter: at startup `Recover` moves the
  counter past the highest number issued (warning logged); the key answers
  `unknown`;
- the counter cannot be written: the order still goes ahead under its number
  (the index owns it), and no new order is accepted until the counter has been
  moved past it;
- the counter moved back (a restore, a hand edit): moved forward, with a
  warning, before any number is issued — at startup, and while running (any
  number at or below the highest issued is refused, and the next attempt
  recovers first).

"The highest number issued" is the highest readable index entry, or the
highest folder under `sendOrderDir/history/` if higher: orders written before
the index existed, or whose entry is damaged, still hold their numbers.

The worker saves `written` / `retryable` / `failed` **before** the job's
in-memory status changes. A crash after the files are written but before that
save leaves the entry `reserved` → `unknown` after the restart (never written
twice).

**An entry that cannot be read** (bad JSON, an unknown field, another key, a bad
number or state, data after it) refuses its own key: `500
ORDER_INDEX_UNREADABLE`, never `202`, never a second number. It costs only that
key: at startup recovery logs it (`ORDER INDEX ENTRY SKIPPED: <file>: <reason>`)
and skips it, and every other order goes on — the counter still moves past the
history folders, so the damaged entry's number is not reissued once its order
was written. Two keys holding one number are logged the same way. Never delete
an index file to "unblock" a 500 — see troubleshooting.md for what is safe.

**Status after a restart** — `GET /api/sendOrder/{jobId}` answers a jobId the
memory no longer has from the index (`done`, `failed` — also for `retryable`,
see the ⚠ above — and `unknown`).

**Windows** — a rename over an index entry (or any file written through
`atomicfile`) fails while another process holds the target open without
sharing delete access (Defender, a backup agent, a reader); it is retried for
up to about 0.8 s on `ERROR_ACCESS_DENIED` / `ERROR_SHARING_VIOLATION` before
the write fails.

**Back up both** with the install: `DataDir/orders/index/` and
`sendOrderDir/lastOrderNumber.json`. Never restore the counter backwards, and
never restore or copy the index while the service runs.

Not here (other tickets): a pre-send lookup of the number in Hashavshevet's
`Stock` (needs a database the write node does not have).

---

## Concurrency and safety

- **Single worker**: `OrderQueue` runs one goroutine. Only one order's
  IMOVEIN files exist in `SendOrderDir` at a time during active import.
- **Order number mutex**: `OrderNumberStore.Next()` holds a `sync.Mutex`
  for the read-increment-write cycle. Safe under concurrent HTTP requests.
- **Queue capacity**: defaults to 64. Returns `503 QUEUE_FULL` when exceeded.
- **Importer timeout** (`hasImportTimeoutSeconds`, opt-in): unset, a run that
  never ends blocks every later order and receipt (the shared import lock).
  Set (30–3600), the run's whole process tree is killed when it passes —
  cmd.exe **and** has.exe, so no has.exe keeps reading the IMOVEIN.doc the next
  order rewrites — and the order's import check says `timedOut`. The order
  stays `done` (its files were written): confirm it in Hashavshevet before any
  resend.

---

## Import confirmation (ImportLog)

The importer's exit code carries nothing: the Masofon BAT ends with a bare
`EXIT`, and a refused file is not an error exit
([research](../research/reverse-engineering/hasavshevet-importer.md)). What
does record a run is Hashavshevet's table `dbo.ImportLog` in the company
database: the file read, the profile (BAT name), `&Status=Success|Failed`, and
the range of `dbo.Stock` IDs created (`FirstStockID`, `LastStockID`).

For a model (b) order (`hasBatFile` / `hasExePath`), with the connector's
database configured:

1. Before the importer runs: `MAX(ID)` of `ImportLog` (the mark).
2. After it: the rows with `ID` above the mark (≤ 50), and of those the last one
   whose `FileName` is `<sendOrderDir>\IMOVEIN.doc` (case-insensitive).
3. On `Success`: the `Stock` rows in its range whose `DocNumber` is the order
   number (line 3), or whose `Reference` is line 8 (`asmahta2`, else the order
   number) — a document type with automatic numbering replaces `DocNumber`
   when it is issued.

All three are fixed, parameterised read statements on the connector's
read-only login (`db_datareader` reads `ImportLog` and `Stock`), each bounded
to 15 s. The result is stored as `DataDir\orders\imports\<n>.json` — beside
the order index, never in its entries, so an older build never reads it — and
answered as `import` by `GET /api/sendOrder/{jobId}`, also after a restart:

| `result` | Meaning |
|---|---|
| `imported` | A run for this file ended Success and created the document: `stockIds`, `documentId` (the company's own type — the code sent in line 4 is translated per company), `stockStatus` (1 issued, 0 not issued), `matchedBy` (`docNumber` / `reference`) |
| `logged_no_document` | Success, but no document in the run's range carries the number |
| `partial` | The run was logged `partial`: Masofon2's general setting "יבוא (חלקי) על אף שגיאות" (`[general] ImportWithErrors=YES`) imported the good lines and dropped the refused ones. The document is looked up like a success (`stockIds`) but lacks the refused lines |
| `failed` | A run for this file was logged with another status (`logStatus`) |
| `not_logged` | No run for this file was logged after the mark. A refused Masofon run is almost never logged — the run's own log says why (`runLog`, below); also the sign of a Masofon profile whose data file is not the connector's |
| `unchecked` | No database, no `ImportLog`, or a read failed (`detail`; the driver's text goes to `server.log` only) |

`profile` names the BAT that logged the run; a `detail` warns when it is not
the configured `hasBatFile` (another integration reads the connector's file).
The check is a **report**: it never changes the order's `status`, its index
entry or a resend's behaviour. Model (a) and typed folders run no importer and
get no check (yet).

**`outcome`: the one verdict to act on.** Decided from `ImportLog` and the
order's own section of the run's log (below), in this order:

| `outcome` | When | What to do |
|---|---|---|
| `imported` | `ImportLog` Success (with or without the document found), or the order's section says imported | done |
| `partial` | `ImportLog` logged the run `partial`, or the order's section ends "חלק מהרשומות לא נקלט בהצלחה" — partial import is on (`discover`: `masofon_partial_import_on`) | the order is in Hashavshevet **without** the lines in `runLog.refusals`: send those lines as a new order once fixed; never resend the whole order |
| `duplicate` | the section's only refusals are `Stock.063` "this document number was already imported" | already in Hashavshevet: do not send again |
| `refused` | the section has refusal lines, or `ImportLog` logged the file Failed | show `runLog.refusals` (`code`, `message`, `row`, `value`); fix and send again |
| `retry` | refused for a reason that passes: another station issuing (`Inv` semaphore), a second run of the BAT ("double click"), a reduce, a deadlock | not imported by this run; the file stays (never moved) |
| `not_run` | the command that reads the order's file found no file | setup: the profile reads another file (`discover`: `masofon_data_file_mismatch`) |
| `unknown` | nothing says: no database and no log, a run stopped at the timeout, a log folder that cannot be read | check the order in Hashavshevet |

A check stored by an older connector gets its `outcome` when it is read back.

**The run's own log (`runLog`).** While a Masofon run works it writes
`<ErrDataPath>\<bat>.err`; when it ends it stamps it
`<bat>.ok|err.DMY-dd.mm.yy.HMS-hh.mm.ss.LOG` (`.ok` only when a command ran
and **nothing in the whole run** failed). Inside, each command of the profile
has a block and each file it read a **section**: the file's path, then
"…הסתיימה בהצלחה" or one line per refusal (`value <TAB> Stock.NNN message <TAB>
row`); `<pattern> : File Not Found(SetDsn)` when the command found nothing. A
wildcard profile reads many files in one run, so one log holds several
orders' results, and `.ok` / `.err` is the run's, not the order's — most
`.err` logs only say "no input file", and an `.err` can follow an order that
imported. So the connector:

1. reads the log folder from `hasRunLogDir` when set, else `masofon.ini`'s
   `[general] ErrDataPath` (beside the BAT, else beside `has.exe`), on every
   order;
2. takes, of the BAT's logs written since the importer started, the **earliest
   with a section for `<sendOrderDir>\IMOVEIN.doc`** — the run that read it; a
   later run of the same BAT (a scheduler) is not mistaken for it. A log with no
   section at all (an older layout) is read whole, as before;
3. reports only that section: `section` (`imported` / `refused` / `duplicate`
   / `retry` / `no_input`), `refusals`, `errors` (`value | message | row`),
   `summary`; `otherFiles` counts the other files' sections, whose contents are
   never returned; `ok` is the log's name;
4. when no finished log has the order's file, reads the unfinished
   `<bat>.err` of a stopped run (`live`);
5. unless the order imported, adds up to 20 lines of
   `<has.exe folder>\DataImpExpLogs\WizImportError*.log` time-stamped during
   the run and tagged with this BAT (or untagged) as `systemErrors`
   (`systemError` when the log points there). A second run of the BAT is
   refused there, before any run log is opened: such a line makes the outcome
   `retry`.

`ImportLog` decides `result` when it has the file; otherwise the section does:
refused / duplicate / retry → `failed`, no input → `not_logged` with a pointer
to `masofon_data_file_mismatch`. Error lines also go to `server.log`.

**A refused file stays and is retried.** Hashavshevet renames an imported file
`….MASOFON2.BAK` and leaves a refused one in place, so every later run of the
profile tries it again. With `hasMoveRefusedOrders` (opt-in) an order whose
`outcome` is `refused` has its `IMOVEIN.doc` moved to
`sendOrderDir\refused\IMOVEIN_<n>.doc` (`movedTo`); never `retry`, `duplicate`
or `unknown`, and never because of another file's section. The history copy
stays. Off, the file stays until the next order overwrites it.

**A run stopped at the timeout.** `has.exe` copies the BAT to
`<bat>.IsWorking` in the BAT's folder when a run starts and deletes it when
the run ends; a second run that finds it is refused as a "double click". A run
killed at `hasImportTimeoutSeconds` cannot delete it, so the connector removes
it — only when it was created since that run started — and says so in
`detail`.

**Pre-check (`hasOrderPrecheck`, opt-in).** One refused line fails the
importer's whole file. With the switch on, a NEW order is checked against the
company database before it gets a number — the document code (translated
through `DocumentsDefV6`), the account, every item — and what Hashavshevet
would refuse is a `400 VALIDATION_ERROR` naming the field. Repeats are never
checked; a database that cannot be read lets the order through. It checks that
the document code **exists**, not what kind of document it is: a code that
maps to another kind passes (`state {"documentCodes":true}` shows the kinds;
refusing an order for its kind is not built — which document a tenant sends is
the tenant's decision).

---

### A refusal that passes: run again, never overwritten

Hashavshevet has no queue: every company's BAT is its own `has.exe`, and a run that finds another station issuing
(the "Inv" semaphore, "תחנה אחרת מעדכנת קובץ הגדרות או מפיקה"), a second run of the BAT, a reduce or a deadlock imports
nothing and leaves `IMOVEIN.doc` for "the next run" (outcome `retry`). The connector runs its BAT only when it sends
an order, so before this the next order overwrote the waiting file and the refused order never reached Hashavshevet
(digi-brain `reverse-engineering/hashavshevet/concurrency.md`).

- **Run again in place.** A `retry` is run again after 5 s, 15 s and 30 s while `IMOVEIN.doc` is still there; the
  worker holds the order meanwhile, so later orders wait in the connector's queue. The check's `attempts` says how
  many runs it took.
- **Never overwritten.** If it is still refused, the file stays and the worker remembers the order. The next order
  runs it again first (the same three pauses); while it still waits, the next order is refused **retryable** with
  nothing written (`ErrImportWaiting`, logged "order not written") — a resend later writes it.
- Only `retry` is held back. A `refused`, `duplicate`, `not_run` or `unknown` file is overwritten as before (it would
  never import, or nothing says why), with a warning naming the order whose history copy it is.
- The memory is the worker's: after a restart a waiting file is overwritten with that warning. The waiting order's
  stored check keeps its `retry`; the log line "run again before the next order" says how it ended.

## Observability

Every `ProcessOrder` call emits structured log lines:

```
[INFO]  processing order orderNumber=1000295 historyId=HID-001 userExtId=CUST001
[OK]    order complete orderNumber=1000295 files=[..., ...]
[INFO]  has.exe exit=0 durationMs=312 output="" orderNumber=1000295
[INFO]  import check orderNumber=1000295 result=imported logStatus="Success" profile="digi.bat" stockIds=[1786355] matchedBy="docNumber" detail=""
```

Failures:

```
[ERROR] order job abc123def456 failed: query account "CUST001": account not found
[ERROR] has.exe failed orderNumber=1000295: exit status 1
```

---

## Audit trail

For each order `N`:

```
DataDir/orders/index/
└── <sha256(historyId)>.json ← the key's order number and outcome (DIG-1291)

SendOrderDir/
├── IMOVEIN.doc              ← active import file (overwritten each order)
├── IMOVEIN.prm              ← active param file  (overwritten each order)
├── lastOrderNumber.json
└── history/
    └── 1000295/
        ├── IMOVEIN_1000295.doc   ← permanent copy
        └── IMOVEIN_1000295.prm   ← permanent copy
```

---

## Runbook

### Start

The queue starts automatically when `digi-erp-connectord` starts. No separate
process or Task Scheduler job is needed.

### Monitor

Check `digi-erp-connectord` log file for `[OK] order complete` or `[ERROR]` lines.

### Troubleshoot

- **`sendOrderDir is not configured`**: set `sendOrderDir` in config and restart.
- **`account not found`**: verify `userExtId` exists in `[dbName].[dbo].[Accounts]`.
- **has.exe exit ≠ 0**: check `output` in the log; consult Hasavshevet error logs
  in `SendOrderDir` (Masofon generates diagnostic files on import failure).
- **`QUEUE_FULL`**: reduce request rate or increase `defaultQueueSize` in source.
- **`ORDER_INDEX_UNREADABLE`** (500): this key's index entry is damaged (the
  log names the file). See troubleshooting.md; never just delete it.
- **`ORDER_COUNTER_UNREADABLE`** (503): `lastOrderNumber.json` exists but holds
  no usable number. No new order until a person repairs it; known keys are
  still answered.
- **`ORDER_NOT_QUEUED`** (503): the index could not be written or recovered —
  the log says why. Nothing was reserved; retrying with the same `historyId` is
  safe.
- **A repeat answers `unknown`**: see [Idempotency](#idempotency--historyid-dig-1291).

### Recover from failed import

1. Find the history copy: `SendOrderDir/history/<N>/IMOVEIN_<N>.doc`.
2. Copy it to `SendOrderDir/IMOVEIN.doc` (and `.prm`).
3. Run `has.exe <paramFile>` manually from `SendOrderDir`.

---

## Phase 2 (not yet implemented)

- ODBC direct import path (Phase 2, behind adapter interface).
- Delimited-mode IMOVEIN (Masofon flexible import) as config option.
