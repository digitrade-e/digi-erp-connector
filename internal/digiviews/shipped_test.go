package digiviews

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/mssqltest"
)

var update = flag.Bool("update", false, "write testdata/shipped.sql")

const shippedFile = "testdata/shipped.sql"

// The text is what a company's IT agrees to and what verify compares. It changes with the version or not at all.
func TestTheShippedText(t *testing.T) {
	var b strings.Builder
	fmt.Fprintf(&b, "-- The Digi views, version %s. Written by: go test ./internal/digiviews -run TheShippedText -update\n", Shipped.Version)
	for _, v := range Shipped.Views {
		fmt.Fprintf(&b, "\n%s;\nGO\n", v.SQL)
	}
	if err := Shipped.Check(); err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(shippedFile, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(shippedFile)
	if err != nil {
		t.Fatal(err)
	}
	if b.String() != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("the views' text is not %s: give the catalog a new version, then run with -update", shippedFile)
	}
}

// A column nobody has decided to show is in no view: these are the ones the plan's open questions name.
func TestUndecidedColumnsAreAbsent(t *testing.T) {
	for _, v := range Shipped.Views {
		if !strings.HasPrefix(v.Name, "account_") && v.Name != "items" && v.Name != "doc_types" {
			continue // the employees' have a rule of their own
		}
		columns, _, _ := strings.Cut(v.SQL, "\nFROM ")
		for _, hidden := range []string{"MaxObligo", "MaxCredit", "obligo", "Cost", "Margin", "Note", "Remarks", "ITEMWARHBAL", "Warehouse", "i.Price", "Agent", "Description"} {
			if strings.Contains(strings.ToLower(columns), strings.ToLower(hidden)) {
				t.Errorf("%s shows %s", v.Name, hidden)
			}
		}
		for _, table := range []string{"ExtraNotes", "ExtraSums", "PriceLists", "SpecialPrices", "Discounts", "vBalItemWarehouse"} {
			if strings.Contains(v.SQL, "dbo."+table) {
				t.Errorf("%s reads %s", v.Name, table)
			}
		}
	}
}

// The lower rung holds no money: neither a column's name nor what it is made of.
func TestTheDetailsVariantsHoldNoMoney(t *testing.T) {
	details := []string{"docs", "doc_lines", "customers", "stock", "items"}
	for _, v := range Shipped.Views {
		columns, _, _ := strings.Cut(v.SQL, "\nFROM ")
		money := false
		for _, word := range []string{"TFtal", "Price", "Discount", "Vat", "SuF", "Balance", "obligo", "FullMatch", "ExtraSum", "before_vat", "is_opposite", "Currency"} {
			money = money || strings.Contains(strings.ToLower(columns), strings.ToLower(word))
		}
		if slices.Contains(details, v.Name) == money && v.Name != "account_card" && v.Name != "doc_type_counts" {
			t.Errorf("%s: money is %v", v.Name, money)
		}
		// The number of the document it was built on, which may be of a type the caller may not see.
		if !strings.HasPrefix(v.Name, "account_") && strings.Contains(columns, "Reference") {
			t.Errorf("%s shows the base document's number", v.Name)
		}
	}
}

// general is the views that hold no one account's rows.
var general = []string{"items", "doc_types", "prices", "stock", "doc_type_counts"}

// company is a test database with the shipped views, and the connector's own login.
type company struct {
	*mssqltest.DB
	own *sql.DB
}

func shipped(t *testing.T) company {
	t.Helper()
	d := mssqltest.New(t)
	user, own := d.Login(reads)
	if _, err := Apply(context.Background(), d.DB, Shipped, Connector{User: user}); err != nil {
		t.Fatal(err)
	}
	if f := verify(t, own, Shipped); len(f) != 0 {
		t.Fatalf("the shipped views: %q", f)
	}
	return company{d, own}
}

// keys is a whole session for one account: every view, every document type, the groups the shop sells, the customers'
// group, one price list of the two.
func keys(account string) map[string]string {
	var all []string
	for _, v := range Shipped.Views {
		all = append(all, v.Name)
	}
	return map[string]string{
		KeyAccount: account, KeyViews: strings.Join(all, ","), KeyDocTypes: "1,3,11,31,40",
		KeySalesTypes: "1,3", KeyOppositeTypes: "3", KeyItemGroups: "1,2,3",
		KeyPopulation: "1", KeyPriceLists: "1",
	}
}

func with(account, key, value string) map[string]string {
	k := keys(account)
	k[key] = value
	return k
}

func without(account, key string) map[string]string {
	k := keys(account)
	delete(k, key)
	return k
}

// as runs f on a connection that is digi_reader under these keys, the way the read route will.
func (c company) as(t *testing.T, session map[string]string, f func(*sql.Conn)) {
	t.Helper()
	conn, err := c.own.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		_ = conn.Close()
	}()
	for k, v := range session {
		// Through a variable: the driver sends an empty text as a type the procedure refuses.
		if _, err := conn.ExecContext(t.Context(), "DECLARE @v nvarchar(4000) = @p2; EXEC sp_set_session_context @p1, @v, @read_only = 1", k, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.ExecContext(t.Context(), "EXECUTE AS USER = N'digi_reader' WITH NO REVERT"); err != nil {
		t.Fatal(err)
	}
	f(conn)
}

// texts is the first column of every row, sorted.
func texts(t *testing.T, from session, q string) []string {
	t.Helper()
	got, err := names(t.Context(), from, q)
	if err != nil {
		t.Fatalf("%.120s: %v", q, err)
	}
	slices.Sort(got)
	return got
}

func (c company) read(t *testing.T, session map[string]string, q string) (got []string) {
	t.Helper()
	c.as(t, session, func(conn *sql.Conn) { got = texts(t, conn, q) })
	return got
}

// oneRow writes a view's row as text, every column of it, so that two sets of rows can be compared.
const oneRow = "SELECT (SELECT v.* FOR JSON PATH, INCLUDE_NULL_VALUES, WITHOUT_ARRAY_WRAPPER) FROM digi.%s AS v"

// cancelled is the documents no view of documents may show, by the seed: the cancelled ones, and the credit notes built
// on their lines.
const cancelled = `(SELECT ID FROM dbo.Stock WHERE DocCancel <> 0 UNION SELECT l.StockID FROM dbo.StockMoves l
	JOIN dbo.StockMoves b ON b.ID = l.BaseMoveID JOIN dbo.Stock x ON x.ID = b.StockID WHERE x.DocCancel <> 0 AND l.DocumentID = 3)`

func TestEachViewHoldsTheAccountsOwnRowsOnly(t *testing.T) {
	t.Parallel()
	c := shipped(t)
	docs := `s.Status = 1 AND s.AccountKey = '%[1]s' AND s.ID NOT IN ` + cancelled
	// What the ERP's own tables say each view must hold: its first column, for one account.
	want := map[string]string{
		"account_card":       `SELECT AccountKey FROM dbo.Accounts WHERE AccountKey = '%[1]s'`,
		"account_balance":    `SELECT AccountKey FROM dbo.Accounts WHERE AccountKey = '%[1]s'`,
		"account_docs":       `SELECT CAST(s.ID AS nvarchar(20)) FROM dbo.Stock s WHERE ` + docs,
		"account_doc_lines":  `SELECT CAST(m.ID AS nvarchar(20)) FROM dbo.StockMoves m JOIN dbo.Stock s ON s.ID = m.StockID WHERE ` + docs,
		"account_purchases":  `SELECT CAST(m.StockID AS nvarchar(20)) FROM dbo.StockMoves m JOIN dbo.Stock s ON s.ID = m.StockID WHERE m.DocumentID IN (1, 3) AND m.ItemKey NOT LIKE 'IT-9%%' AND ` + docs,
		"account_cheques":    `SELECT CAST(q.ID AS nvarchar(20)) FROM dbo.Cheqs q JOIN dbo.Stock s ON s.ID = q.StockID WHERE ` + docs,
		"account_ledger":     `SELECT CAST(ID AS nvarchar(20)) FROM dbo.JurnalTransMoves WHERE AccountKey = '%[1]s'`,
		"account_open_items": `SELECT CAST(TransID AS nvarchar(20)) FROM dbo.JurnalTransMoves WHERE AccountKey = '%[1]s' AND FullMatch = 0`,
		"items":              `SELECT ItemKey FROM dbo.Items WHERE ItemKey NOT LIKE 'IT-9%%'`,
		"doc_types":          `SELECT CAST(DocumentID AS nvarchar(20)) FROM dbo.DocumentsDef`,
		"customers":          `SELECT AccountKey FROM dbo.Accounts WHERE AccountKey = '%[1]s'`,
		"open_items":         `SELECT CAST(ID AS nvarchar(20)) FROM dbo.JurnalTransMoves WHERE AccountKey = '%[1]s' AND FullMatch = 0`,
		"prices":             `SELECT CAST(ID AS nvarchar(20)) FROM dbo.PriceLists WHERE PriceListNumber = 1`,
		"stock":              `SELECT ItemKey FROM dbo.vBalItemWarehouse WHERE ItemKey NOT LIKE 'IT-9%%'`,
		"doc_type_counts":    `SELECT CAST(DocumentID AS nvarchar(20)) FROM dbo.DocumentsDef`,
	}
	for name, same := range map[string]string{
		"docs": "account_docs", "docs_amounts": "account_docs", "doc_lines": "account_doc_lines", "doc_lines_amounts": "account_doc_lines",
		"cheques": "account_cheques", "ledger": "account_ledger", "customers_amounts": "customers", "customers_credit": "customers",
	} {
		want[name] = want[same]
	}
	for _, v := range Shipped.Views {
		q, ok := want[v.Name]
		if !ok {
			t.Errorf("%s has no test", v.Name)
			continue
		}
		general := slices.Contains(general, v.Name)
		seen := map[string]string{}
		for _, account := range []string{"1001", "10011", "1002"} {
			rows := texts(t, c.DB, strings.ReplaceAll(strings.ReplaceAll(q, "%[1]s", account), "%%", "%"))
			var got, whole []string
			c.as(t, keys(account), func(conn *sql.Conn) {
				r, err := conn.QueryContext(t.Context(), "SELECT * FROM digi."+v.Name)
				if err != nil {
					t.Fatal(err)
				}
				columns, _ := r.Columns()
				_ = r.Close()
				got = texts(t, conn, "SELECT CAST("+columns[0]+" AS nvarchar(20)) FROM digi."+v.Name)
				whole = texts(t, conn, fmt.Sprintf(oneRow, v.Name))
			})
			if !slices.Equal(got, rows) {
				t.Errorf("%s for %s: %q, want %q", v.Name, account, got, rows)
			}
			if len(got) == 0 && (!strings.HasSuffix(v.Name, "cheques") || account != "1002") {
				t.Errorf("%s for %s is empty: the test shows nothing", v.Name, account)
			}
			for _, row := range whole {
				if other := seen[row]; other != "" && !general {
					t.Errorf("%s: %s and %s both see %s", v.Name, other, account, row)
				}
				seen[row] = account
			}
		}
		// A key that is no account of the company, a longer one that begins like one, and an empty one, which the
		// company's own opening stock has.
		for _, nobody := range []string{"1999", "1001           1", "1001%", "", " ", "**", "*,1001"} {
			if got := c.read(t, keys(nobody), fmt.Sprintf(oneRow, v.Name)); len(got) != 0 && !general {
				t.Errorf("%s for the account %q gives %d rows", v.Name, nobody, len(got))
			}
		}
	}
}

func TestAMissingKeyGivesNoRow(t *testing.T) {
	t.Parallel()
	c := shipped(t)
	documents := []string{"docs", "docs_amounts", "doc_lines", "doc_lines_amounts", "cheques"}
	employees := append(slices.Clone(documents), "customers", "customers_amounts", "customers_credit", "ledger", "open_items")
	needs := map[string][]string{
		KeyAccount:       append([]string{"account_card", "account_balance", "account_docs", "account_doc_lines", "account_purchases", "account_cheques", "account_ledger", "account_open_items"}, employees...),
		KeyDocTypes:      append([]string{"account_docs", "account_doc_lines", "account_purchases", "account_cheques", "doc_types"}, documents...),
		KeyOppositeTypes: append([]string{"account_docs", "account_doc_lines", "account_purchases", "account_cheques"}, documents...),
		KeySalesTypes:    {"account_purchases"},
		KeyItemGroups:    {"account_purchases", "items", "stock"},
		KeyPopulation:    employees,
		KeyPriceLists:    {"prices"},
	}
	for _, v := range Shipped.Views {
		needs[KeyViews] = append(needs[KeyViews], v.Name)
	}
	if got, want := slices.Sorted(maps.Keys(needs)), slices.Sorted(maps.Keys(keys("1001"))); !slices.Equal(got, want) {
		t.Fatalf("the keys tested are %q, the session has %q", got, want)
	}
	for key, views := range needs {
		c.as(t, without("1001", key), func(conn *sql.Conn) {
			for _, v := range Shipped.Views {
				got := texts(t, conn, fmt.Sprintf(oneRow, v.Name))
				if empty := slices.Contains(views, v.Name); empty != (len(got) == 0) {
					t.Errorf("without %s, %s gives %d rows", key, v.Name, len(got))
				}
			}
		})
	}
}

func TestACallerReadsTheViewsItIsGiven(t *testing.T) {
	t.Parallel()
	c := shipped(t)
	c.as(t, with("1001", KeyViews, "account_docs,items"), func(conn *sql.Conn) {
		for _, v := range Shipped.Views {
			got := texts(t, conn, fmt.Sprintf(oneRow, v.Name))
			if (v.Name == "account_docs" || v.Name == "items") != (len(got) > 0) {
				t.Errorf("%s gives %d rows", v.Name, len(got))
			}
		}
	})
	// A name that is a part of a listed one is not in the list.
	if got := c.read(t, with("1001", KeyViews, "account_docs_more,my_account_docs"), "SELECT DocNumber FROM digi.account_docs"); len(got) != 0 {
		t.Errorf("a longer name opened account_docs: %q", got)
	}
	if got := c.read(t, with("1001", KeyDocTypes, "31,111"), "SELECT DocNumber FROM digi.account_docs"); len(got) != 0 {
		t.Errorf("types 31 and 111 opened others: %q", got)
	}
	if got := c.read(t, with("1001", KeyDocTypes, "11"), "SELECT DISTINCT DocumentID FROM digi.account_docs"); !slices.Equal(got, []string{"11"}) {
		t.Errorf("only orders: %q", got)
	}
}

// Every customer, and nobody else: a supplier's invoice, a dummy account's and the company's own accounts stay out.
func TestAnEmployeeReadsTheCustomers(t *testing.T) {
	t.Parallel()
	c := shipped(t)
	const customers = `(SELECT AccountKey FROM dbo.Accounts WHERE SortGroup = 1 AND Dumi = 0)`
	docs := `s.Status = 1 AND s.AccountKey IN ` + customers + ` AND s.ID NOT IN ` + cancelled
	lines := `SELECT CAST(m.ID AS nvarchar(20)) FROM dbo.StockMoves m JOIN dbo.Stock s ON s.ID = m.StockID WHERE ` + docs
	want := map[string]string{
		"docs":              `SELECT CAST(s.ID AS nvarchar(20)) FROM dbo.Stock s WHERE ` + docs,
		"docs_amounts":      `SELECT CAST(s.ID AS nvarchar(20)) FROM dbo.Stock s WHERE ` + docs,
		"doc_lines":         lines,
		"doc_lines_amounts": lines,
		"cheques":           `SELECT CAST(q.ID AS nvarchar(20)) FROM dbo.Cheqs q JOIN dbo.Stock s ON s.ID = q.StockID WHERE ` + docs,
		"customers":         `SELECT AccountKey FROM dbo.Accounts WHERE AccountKey IN ` + customers,
		"customers_amounts": `SELECT AccountKey FROM dbo.Accounts WHERE AccountKey IN ` + customers,
		"customers_credit":  `SELECT AccountKey FROM dbo.Accounts WHERE AccountKey IN ` + customers,
		"ledger":            `SELECT CAST(ID AS nvarchar(20)) FROM dbo.JurnalTransMoves WHERE AccountKey IN ` + customers,
		"open_items":        `SELECT CAST(ID AS nvarchar(20)) FROM dbo.JurnalTransMoves WHERE FullMatch = 0 AND AccountKey IN ` + customers,
	}
	for name, q := range want {
		rows := texts(t, c.DB, q)
		var got []string
		c.as(t, keys(AllCustomers), func(conn *sql.Conn) {
			r, err := conn.QueryContext(t.Context(), "SELECT TOP (0) * FROM digi."+name)
			if err != nil {
				t.Fatal(err)
			}
			columns, _ := r.Columns()
			_ = r.Close()
			got = texts(t, conn, "SELECT CAST("+columns[0]+" AS nvarchar(20)) FROM digi."+name)
		})
		if !slices.Equal(got, rows) || len(rows) == 0 {
			t.Errorf("%s: %d rows, want %d", name, len(got), len(rows))
		}
		// One account that is no customer is not opened by its own key.
		for _, other := range []string{mssqltest.SupplierAccount, mssqltest.DummyAccount, mssqltest.SalesAccount} {
			if got := c.read(t, keys(other), fmt.Sprintf(oneRow, name)); len(got) != 0 {
				t.Errorf("%s for %s: %d rows", name, other, len(got))
			}
		}
	}
	// "Every customer" is a word of the employees' views only.
	for _, v := range Shipped.Views {
		if strings.HasPrefix(v.Name, "account_") {
			if got := c.read(t, keys(AllCustomers), fmt.Sprintf(oneRow, v.Name)); len(got) != 0 {
				t.Errorf("%s for every customer: %d rows", v.Name, len(got))
			}
		}
	}
	if got := c.read(t, with(AllCustomers, KeyDocTypes, "11"), "SELECT DISTINCT DocumentID FROM digi.docs_amounts UNION SELECT DISTINCT DocumentID FROM digi.doc_lines"); !slices.Equal(got, []string{"11"}) {
		t.Errorf("only orders: %q", got)
	}
	// Amounts of the lines, against the ERP's own headers: net, less the credit notes.
	const net = `CAST(CAST(SUM(%s) AS decimal(12, 2)) AS nvarchar(20)) FROM `
	sold := texts(t, c.DB, `SELECT `+fmt.Sprintf(net, "CASE DocumentID WHEN 1 THEN 1 ELSE -1 END * TFtalVat * (1 - DiscountPrc / 100)")+`dbo.Stock WHERE Status = 1 AND DocumentID IN (1, 3) AND AccountKey IN `+customers)
	for _, from := range []string{fmt.Sprintf(net, "before_vat") + `digi.doc_lines_amounts`, fmt.Sprintf(net, "CASE is_opposite WHEN 1 THEN -before_vat ELSE before_vat END") + `digi.docs_amounts`} {
		if got := c.read(t, with(AllCustomers, KeyDocTypes, "1,3"), "SELECT "+from); !slices.Equal(got, sold) {
			t.Errorf("sold %q by %s, want %q", got, from, sold)
		}
	}
	run(t, c.DB.DB, `UPDATE dbo.Accounts SET Dumi = NULL WHERE Dumi = 0`)
	if got := c.read(t, keys(AllCustomers), "SELECT AccountKey FROM digi.customers"); len(got) != 5 {
		t.Errorf("customers with an empty dummy flag: %q", got)
	}
}

// The nightly check sees a type that is new, renamed or used, and no document.
func TestTheTypeCounts(t *testing.T) {
	t.Parallel()
	c := shipped(t)
	only := map[string]string{KeyViews: "doc_type_counts"}
	read := func() map[string][2]string {
		out := map[string][2]string{}
		c.as(t, only, func(conn *sql.Conn) {
			r, err := conn.QueryContext(t.Context(), "SELECT * FROM digi.doc_type_counts")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			for r.Next() {
				var id, hash, count string
				if err := r.Scan(&id, &hash, &count); err != nil {
					t.Fatal(err)
				}
				out[id] = [2]string{hash, count}
			}
			if err := r.Err(); err != nil {
				t.Fatal(err)
			}
		})
		return out
	}
	// The year is the server's own, not the seed's: put one document today and one well before.
	run(t, c.DB.DB, `UPDATE dbo.Stock SET ValueDate = '20000101'`, `UPDATE dbo.Stock SET ValueDate = GETDATE() WHERE ID IN (SELECT TOP (3) ID FROM dbo.Stock WHERE DocumentID = 1)`)
	before := read()
	if len(before) != 5 || before["1"][1] != "3" || before["11"][1] != "0" || len(before["1"][0]) != 64 {
		t.Fatalf("the counts: %v", before)
	}
	run(t, c.DB.DB, `UPDATE dbo.DocumentsDef SET DocName = N'other' WHERE DocumentID = 1`,
		`UPDATE dbo.DocumentsDef SET UpdatFJurnal = 9 WHERE DocumentID = 3`, `UPDATE dbo.DocumentsDef SET SalesDoc = 9 WHERE DocumentID = 11`,
		`UPDATE dbo.DocumentsDef SET StockInOut = 9 WHERE DocumentID = 31`, `UPDATE dbo.DocumentsDef SET ForseenOrder = 9 WHERE DocumentID = 40`)
	after := read()
	for id := range before {
		if before[id][0] == after[id][0] {
			t.Errorf("a change of type %s does not show", id)
		}
	}
	run(t, c.DB.DB, `UPDATE dbo.DocumentsDef SET StockUpdate = 9 WHERE DocumentID = 1`)
	if again := read(); again["1"][0] == after["1"][0] || again["3"] != after["3"] {
		t.Error("the hash of the stock flag, or of a type nobody changed")
	}
}

func TestCancelledDocumentsAndReturns(t *testing.T) {
	t.Parallel()
	c := shipped(t)
	for _, account := range []string{"1001", "10011", "1002", "1003"} {
		// The pair is gone from both sides, so what is left adds up to what the company sold: the ERP's own sum keeps
		// both and takes the credit off.
		const sum = `SELECT CAST(CAST(SUM(%s) AS decimal(12, 2)) AS nvarchar(20)) FROM `
		want := texts(t, c.DB, fmt.Sprintf(sum, "CASE DocumentID WHEN 1 THEN TFtal ELSE -TFtal END")+`dbo.Stock WHERE Status = 1 AND DocumentID IN (1, 3) AND AccountKey = '`+account+`'`)
		got := c.read(t, keys(account), fmt.Sprintf(sum, "CASE is_opposite WHEN 0 THEN TFtal ELSE -TFtal END")+`digi.account_docs WHERE DocumentID IN (1, 3)`)
		if !slices.Equal(got, want) {
			t.Errorf("%s bought %q, want %q", account, got, want)
		}
		// Lines after the document's own discount, against the headers: every item, then what the shop does not sell off.
		want = c.read(t, keys(account), fmt.Sprintf(sum, "CASE is_opposite WHEN 0 THEN before_vat ELSE -before_vat END")+`digi.account_docs WHERE DocumentID IN (1, 3)`)
		got = c.read(t, with(account, KeyItemGroups, "1,2,3,9"), fmt.Sprintf(sum, "before_vat")+`digi.account_purchases`)
		if account == "1001" { // one line of the dummy item, 50.00
			want = texts(t, c.DB, `SELECT CAST(CAST(`+want[0]+` - 50 AS decimal(12, 2)) AS nvarchar(20))`)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: its lines add up to %q, its documents to %q", account, got, want)
		}
	}
	// The real return stays, and takes its quantity off.
	const returned = `SELECT CAST(quantity AS nvarchar(20)) FROM digi.account_purchases WHERE DocumentID = 3`
	if got := c.read(t, keys("1001"), returned); !slices.Equal(got, []string{"-3"}) {
		t.Errorf("the return: %q", got)
	}
	// The books keep a cancellation's two entries, and add up to the balance.
	const balance = `SELECT CAST(CAST(b.Balance - (SELECT SUM(CASE DebitCredit WHEN 0 THEN SuF ELSE -SuF END) FROM digi.account_ledger) AS decimal(12, 2)) AS nvarchar(20)) FROM digi.account_balance b`
	if got := c.read(t, keys("1001"), balance); !slices.Equal(got, []string{"0.00"}) {
		t.Errorf("the balance less the ledger is %q", got)
	}
	// The cheque of the cancelled receipt is on the one that replaced it, once.
	if got := c.read(t, keys("1001"), `SELECT CAST(SuF AS nvarchar(20)) FROM digi.account_cheques`); !slices.Equal(got, []string{"100"}) {
		t.Errorf("the cheques: %q", got)
	}

	// Only an opposite type answers a cancellation: an invoice built on an order that was cancelled later stands.
	before := c.read(t, keys("1002"), `SELECT ID FROM digi.account_docs WHERE DocumentID = 1`)
	run(t, c.DB.DB, `UPDATE dbo.Stock SET DocCancel = 2 WHERE DocumentID = 11 AND AccountKey = '1002'`)
	if after := c.read(t, keys("1002"), `SELECT ID FROM digi.account_docs WHERE DocumentID = 1`); !slices.Equal(before, after) || len(before) == 0 {
		t.Errorf("invoices of cancelled orders: %q, before %q", after, before)
	}
	if got := c.read(t, keys("1002"), `SELECT ID FROM digi.account_docs WHERE DocumentID = 11`); len(got) != 0 {
		t.Errorf("cancelled orders: %q", got)
	}
	// Real rows leave these empty where the vendor's default is 0.
	run(t, c.DB.DB, `UPDATE dbo.Stock SET DocCancel = NULL, DiscountPrc = NULL, TFtalVatFree = NULL WHERE DocCancel = 0 AND AccountKey = '1002'`,
		`UPDATE dbo.Items SET Dumi = NULL WHERE Dumi = 0`)
	if after := c.read(t, keys("1002"), `SELECT ID FROM digi.account_docs WHERE DocumentID = 1 AND before_vat > 0`); !slices.Equal(before, after) {
		t.Errorf("with empty fields: %q, want %q", after, before)
	}
	if got := c.read(t, keys("1002"), `SELECT ItemKey FROM digi.account_purchases WHERE before_vat IS NULL OR quantity IS NULL`); len(got) != 0 {
		t.Errorf("purchases without an amount: %q", got)
	}
	if got := c.read(t, keys("1002"), `SELECT TOP (1) ItemKey FROM digi.account_purchases`); len(got) != 1 {
		t.Error("no purchases with empty fields")
	}
	// What is left of a line closed by hand is void.
	run(t, c.DB.DB, `UPDATE dbo.StockMoves SET Status = 2 WHERE DocumentID = 11 AND LineNum = 1`)
	const open = `SELECT DISTINCT CASE WHEN to_supply = 0 THEN N'none' ELSE N'some' END FROM digi.account_doc_lines WHERE DocumentID = 11 AND LineNum `
	if a, b := c.read(t, keys("1001"), open+`= 1`), c.read(t, keys("1001"), open+`= 2`); !slices.Equal(a, []string{"none"}) || !slices.Equal(b, []string{"some"}) {
		t.Errorf("to supply on the closed line %q, on another %q", a, b)
	}
}

// A caller's text may make the server look at a row before the view's own condition drops it. An error it raises there
// must not tell what the row holds: the column is empty in that row.
func TestAnErrorTellsNothingOfAnotherAccount(t *testing.T) {
	t.Parallel()
	c := shipped(t)
	for _, v := range Shipped.Views {
		if v.Name == "doc_type_counts" {
			continue // every type's row is the caller's
		}
		c.as(t, keys("1002"), func(conn *sql.Conn) {
			r, err := conn.QueryContext(t.Context(), "SELECT TOP (0) * FROM digi."+v.Name)
			if err != nil {
				t.Fatal(err)
			}
			columns, _ := r.Columns()
			_ = r.Close()
			for _, column := range columns {
				// The conversion fails on every value there is, and the message carries the first one the server meets.
				q := fmt.Sprintf("SELECT COUNT(*) FROM digi.%s WHERE CASE WHEN %s IS NULL THEN 0 ELSE CONVERT(int, N'!' + CONVERT(nvarchar(60), %[2]s)) END = 1", v.Name, column)
				_, err := conn.ExecContext(t.Context(), q)
				if err == nil {
					continue
				}
				_, value, _ := strings.Cut(err.Error(), "'!")
				if end := strings.LastIndex(value, "' to data type"); end >= 0 {
					value = value[:end]
				}
				var mine int
				if err := conn.QueryRowContext(t.Context(), fmt.Sprintf("SELECT COUNT(*) FROM digi.%s WHERE CONVERT(nvarchar(60), %s) = @p1", v.Name, column), value).Scan(&mine); err != nil {
					t.Fatal(err)
				}
				if mine == 0 {
					t.Errorf("%s.%s: an error shows %q, which is not this account's", v.Name, column, value)
				}
			}
		})
	}
}

// On a table of a company's size the server must go to the account's documents, not read them all.
func TestDocumentsAreFoundByTheAccount(t *testing.T) {
	t.Parallel()
	c := shipped(t)
	run(t, c.DB.DB, `UPDATE STATISTICS dbo.Stock WITH ROWCOUNT = 400000, PAGECOUNT = 40000`)
	conn, err := c.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(t.Context(), "SET SHOWPLAN_TEXT ON"); err != nil {
		t.Fatal(err)
	}
	r, err := conn.QueryContext(t.Context(), "SELECT ID, DocNumber FROM digi.account_docs")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	var plan []string
	for more := true; more; more = r.NextResultSet() {
		for r.Next() {
			var line string
			if err := r.Scan(&line); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, line)
		}
	}
	if all := strings.Join(plan, "\n"); !strings.Contains(all, "[StockByAccount] AS [s]), SEEK:([s].[AccountKey]=") {
		t.Errorf("no seek on the account:\n%s", all)
	}
	if _, err := conn.ExecContext(t.Context(), "SET SHOWPLAN_TEXT OFF"); err != nil {
		t.Fatal(err)
	}
}

// What the seed has no row of.
func TestRareRows(t *testing.T) {
	t.Parallel()
	c := shipped(t)
	one := func(what, q, want string) {
		t.Helper()
		if got := c.read(t, keys("1001"), q); !slices.Equal(got, []string{want}) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	run(t, c.DB.DB,
		// Another customer's cheque on this one's receipt.
		`INSERT INTO dbo.Cheqs (ID, StockID, AccKey, SuF, ValueDate, BadCheqFlag) SELECT 99, ID, '1002', 7, ValueDate, 0 FROM dbo.Stock WHERE DocumentID = 40 AND DocCancel = 0 AND AccountKey = '1001'`,
		// An invoice with a part free of VAT.
		`UPDATE dbo.Stock SET TFtalVat = 100, TFtalVatFree = 20, DiscountPrc = 50 WHERE ID = (SELECT MAX(ID) FROM dbo.Stock WHERE DocumentID = 1 AND Status = 1 AND AccountKey = '1001')`,
		// An entry that is not posted, and one with nothing left open.
		`UPDATE dbo.JurnalTrans SET Status = 0 WHERE TransID = (SELECT MIN(TransID) FROM dbo.JurnalTransMoves WHERE AccountKey = '1001')`,
		`UPDATE dbo.JurnalTransMoves SET SuF = 0 WHERE ID = (SELECT MAX(ID) FROM dbo.JurnalTransMoves WHERE AccountKey = '1001' AND FullMatch = 0)`)
	one("cheques", `SELECT CAST(SuF AS nvarchar(20)) FROM digi.account_cheques`, "100")
	one("an employee's cheques", `SELECT CAST(SuF AS nvarchar(20)) FROM digi.cheques`, "100")
	if got := c.read(t, keys("1002"), `SELECT CAST(SuF AS nvarchar(20)) FROM digi.cheques`); len(got) != 0 {
		t.Errorf("the cheque's payer sees it on another's receipt: %q", got)
	}
	one("before VAT", `SELECT TOP (1) CAST(before_vat AS nvarchar(20)) FROM digi.account_docs WHERE DocumentID = 1 ORDER BY ID DESC`, "60")
	for view, rule := range map[string]string{"account_ledger": "1 = 1", "ledger": "1 = 1", "account_open_items": "m.FullMatch = 0 AND m.SuF <> 0", "open_items": "m.FullMatch = 0 AND m.SuF <> 0"} {
		want := texts(t, c.DB, `SELECT CAST(COUNT(*) AS nvarchar(20)) FROM dbo.JurnalTransMoves m JOIN dbo.JurnalTrans j ON j.TransID = m.TransID WHERE j.Status = 1 AND m.AccountKey = '1001' AND `+rule)
		one(view, "SELECT CAST(COUNT(*) AS nvarchar(20)) FROM digi."+view, want[0])
	}
}
