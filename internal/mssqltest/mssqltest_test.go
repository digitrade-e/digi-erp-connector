package mssqltest

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"flag"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write testdata/hashes.txt")

const hashesFile = "testdata/hashes.txt"

// Two databases made apart hold the same rows, and they are the rows the file names.
func TestTheSeedIsReproducible(t *testing.T) {
	t.Parallel()
	first, second := New(t).Hashes(), New(t).Hashes()
	if !maps.Equal(first, second) {
		t.Fatalf("two runs differ:\n%v\n%v", first, second)
	}
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(first)) {
		fmt.Fprintf(&b, "%s %s\n", name, first[name])
	}
	if *update {
		if err := os.WriteFile(hashesFile, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(hashesFile)
	if err != nil {
		t.Fatal(err)
	}
	if b.String() != string(want) {
		t.Fatalf("the rows are not those of %s (after a change that is meant: scripts/test/mssql.sh -update):\n%s", hashesFile, b.String())
	}
}

// What the views will rely on holds in the seed.
func TestTheSeedIsACompany(t *testing.T) {
	t.Parallel()
	d := New(t)
	for name, c := range map[string]struct {
		query string
		want  int
	}{
		"every journal entry balances": {`SELECT COUNT(*) FROM (SELECT TransID FROM JurnalTransMoves GROUP BY TransID
			HAVING ABS(SUM(CASE WHEN DebitCredit = 1 THEN SuF ELSE -SuF END)) > 0.001) x`, 0},
		"a balance is its account's moves": {`SELECT COUNT(*) FROM Accounts a WHERE ABS(a.Balance - ISNULL((SELECT
			SUM(CASE WHEN m.DebitCredit = 0 THEN m.SuF ELSE -m.SuF END) FROM JurnalTransMoves m WHERE m.AccountKey = a.AccountKey), 0)) > 0.001`, 0},
		"cancelled invoices": {`SELECT COUNT(*) FROM Stock WHERE DocumentID = 1 AND DocCancel = 1 AND Status = 1`, 4},
		"each answered by a credit note on its lines": {`SELECT COUNT(DISTINCT s.ID) FROM Stock s JOIN StockMoves m ON m.StockID = s.ID
			JOIN StockMoves c ON c.BaseMoveID = m.ID AND c.DocumentID = 3 AND c.Quantity = m.Quantity WHERE s.DocCancel = 1`, 4},
		"drafts":                          {`SELECT COUNT(*) FROM Stock WHERE Status = 0`, 2},
		"no draft in the journal":         {`SELECT COUNT(*) FROM JurnalTrans j JOIN Stock s ON s.ID = j.StockID WHERE s.Status = 0`, 0},
		"replaced orders":                 {`SELECT COUNT(*) FROM Stock WHERE Status = 2 AND DocumentID = 11`, 3},
		"each with its number twice":      {`SELECT COUNT(*) FROM (SELECT DocNumber FROM Stock WHERE DocumentID = 11 GROUP BY DocNumber HAVING COUNT(*) = 2) x`, 3},
		"a customer without a document":   {`SELECT COUNT(*) FROM Accounts a WHERE SortGroup = 1 AND NOT EXISTS (SELECT 1 FROM Stock s WHERE s.AccountKey = a.AccountKey)`, 1},
		"nothing after today":             {`SELECT COUNT(*) FROM Stock WHERE ValueDate > '20261201'`, 0},
		"the on-hand view has every item": {`SELECT COUNT(*) FROM vBalItemWarehouse WHERE ItemWarhBal > 0`, 12},
	} {
		var got int
		if err := d.QueryRow(c.query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	// Hebrew and quotes come back from a varchar column as they were.
	var name string
	if err := d.QueryRow("SELECT FullName FROM Accounts WHERE AccountKey = '1001'").Scan(&name); err != nil || name != `לקוח "אלף" בע"מ` {
		t.Errorf("FullName %q, %v", name, err)
	}
}

// A read as another user, the way the Digi read route will read: the connector's own login, which is no sysadmin,
// puts the account in the session and becomes a user that sees one view, and cannot go back.
func TestAReadThroughExecuteAs(t *testing.T) {
	t.Parallel()
	d := New(t)
	for _, statement := range []string{
		"CREATE SCHEMA digi",
		`CREATE VIEW digi.my_invoices AS SELECT DocNumber, TFtal FROM dbo.Stock
			WHERE DocumentID = 1 AND Status = 1 AND AccountKey = CAST(SESSION_CONTEXT(N'account') AS varchar(15))`,
		"CREATE USER digi_reader WITHOUT LOGIN",
		"GRANT SELECT ON SCHEMA::digi TO digi_reader",
	} {
		exec(t, d.DB, statement)
	}
	_, allowed := d.Login("GRANT IMPERSONATE ON USER::digi_reader TO {user}")
	_, refused := d.Login()

	const read = "SELECT COUNT(*) FROM digi.my_invoices"
	conn := become(t, allowed, "1001")
	defer discard(conn)
	var got, want int
	if err := conn.QueryRowContext(t.Context(), read).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow("SELECT COUNT(*) FROM Stock WHERE DocumentID = 1 AND Status = 1 AND AccountKey = '1001'").Scan(&want); err != nil {
		t.Fatal(err)
	}
	if got != want || want == 0 {
		t.Errorf("account 1001 sees %d invoices, want its %d", got, want)
	}
	for what, c := range map[string]struct{ statement, refusal string }{
		"a base table":        {"SELECT COUNT(*) FROM dbo.Stock", "SELECT permission was denied"},
		"another account":     {"EXEC sp_set_session_context N'account', N'1002'", "read_only"},
		"a table of its own":  {"CREATE TABLE digi.x (a int)", "permission"},
		"a write to the view": {"UPDATE digi.my_invoices SET TFtal = 0", "UPDATE permission was denied"},
	} {
		// Each on a connection of its own: the server may end one after an error.
		conn := become(t, allowed, "1001")
		_, err := conn.ExecContext(t.Context(), c.statement)
		discard(conn)
		if err == nil || !strings.Contains(err.Error(), c.refusal) {
			t.Errorf("the reader and %s: %v, want %q", what, err, c.refusal)
		}
	}
	// REVERT is no error there: it does nothing.
	other := become(t, allowed, "1001")
	defer discard(other)
	var user string
	_, err := other.ExecContext(t.Context(), "REVERT")
	if scan := other.QueryRowContext(t.Context(), "SELECT USER_NAME()").Scan(&user); scan != nil || user != "digi_reader" {
		t.Errorf("after REVERT (%v) the connection is %q, %v", err, user, scan)
	}
	if _, err := tryBecome(t.Context(), refused, "1001"); err == nil || !strings.Contains(err.Error(), "digi_reader") {
		t.Errorf("a login without IMPERSONATE became the reader: %v", err)
	}
}

// become returns one connection that is digi_reader for as long as it lives. The caller discards it: the pool has four.
func become(t *testing.T, pool *sql.DB, account string) *sql.Conn {
	t.Helper()
	conn, err := tryBecome(t.Context(), pool, account)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func tryBecome(ctx context.Context, pool *sql.DB, account string) (*sql.Conn, error) {
	conn, err := pool.Conn(ctx)
	if err != nil {
		return nil, err
	}
	var user string
	_, err = conn.ExecContext(ctx, "EXEC sp_set_session_context N'account', @p1, @read_only = 1", account)
	if err == nil {
		// In a batch of its own, without a parameter: the driver sends a statement that has one through sp_executesql,
		// and the server refuses NO REVERT there.
		_, err = conn.ExecContext(ctx, "EXECUTE AS USER = 'digi_reader' WITH NO REVERT")
	}
	if err == nil {
		err = conn.QueryRowContext(ctx, "SELECT USER_NAME()").Scan(&user)
	}
	if err == nil && user != "digi_reader" {
		err = fmt.Errorf("the connection is %q", user)
	}
	if err != nil {
		discard(conn)
		return nil, err
	}
	return conn, nil
}

// discard ends the connection instead of handing it back to the pool, where the next caller would get the reader.
func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

// These need no server, so they run in the Windows job too.

func TestTheSeedIsTheSameEveryTime(t *testing.T) {
	if !reflect.DeepEqual(seed(), seed()) {
		t.Fatal("two seeds differ")
	}
}

func TestTheServerIsNamedWholeOrNotAtAll(t *testing.T) {
	if port, _, err := server("", ""); port != 0 || err != nil {
		t.Errorf("neither: %d, %v", port, err)
	}
	if port, password, err := server("1433", "x"); port != 1433 || password != "x" || err != nil {
		t.Errorf("both: %d, %v", port, err)
	}
	for _, c := range [][2]string{{"1433", ""}, {"", "x"}, {"0", "x"}, {"70000", "x"}, {"db:1433", "x"}} {
		if _, _, err := server(c[0], c[1]); err == nil {
			t.Errorf("%q was accepted", c)
		}
	}
}

func TestALiteralKeepsAQuote(t *testing.T) {
	tb := &table{name: "T", columns: []string{"a", "b", "c", "d"}}
	tb.add("it's", nil, 0.1, Today)
	want := "INSERT INTO dbo.T (a, b, c, d) VALUES (N'it''s',NULL,0.1,'20261201 00:00:00')"
	if got := tb.inserts(); len(got) != 1 || got[0] != want {
		t.Errorf("got %q", got)
	}
}
