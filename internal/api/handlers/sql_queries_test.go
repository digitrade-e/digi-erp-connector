package handlers

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mssql "github.com/microsoft/go-mssqldb"

	"github.com/digitrade-e/digi-erp-connector/internal/queries"
)

// failingConnector is a database whose every query fails with err and whose ping succeeds, so the runner reports the
// query's own error (classifyExecError reads a failed ping as no database).
type failingConnector struct{ err error }

func (c failingConnector) Connect(context.Context) (driver.Conn, error) { return failingConn(c), nil }
func (c failingConnector) Driver() driver.Driver                        { return nil }

type failingConn struct{ err error }

func (c failingConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not used") }
func (c failingConn) Close() error                        { return nil }
func (c failingConn) Begin() (driver.Tx, error)           { return nil, errors.New("not used") }
func (c failingConn) Ping(context.Context) error          { return nil }
func (c failingConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return nil, c.err
}

// runFailing runs one saved query on a database that fails it with err, and returns the status and the raw body.
func runFailing(t *testing.T, err error) (int, string) {
	t.Helper()
	store, serr := queries.NewStore(filepath.Join(t.TempDir(), "queries.json"))
	if serr != nil {
		t.Fatal(serr)
	}
	if serr := store.Create("__digi_mcp_probe", queries.Definition{SQL: "SELECT COUNT(*) AS n FROM ExtraNotesNames"}); serr != nil {
		t.Fatal(serr)
	}
	db := sql.OpenDB(failingConnector{err})
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	mux.Handle("GET /api/sqlqueries/{name}", NewRunSavedQueryHandler(store, queries.NewRunner(db, time.Second, 100), nil))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sqlqueries/__digi_mcp_probe", nil))
	return rec.Code, rec.Body.String()
}

type dbErrorBody struct {
	Error   string         `json:"error"`
	Code    string         `json:"code"`
	Details map[string]any `json:"details"`
}

// G-290: a query SQL Server failed says which class of failure in details.sql_error — from the error number alone, so
// the body never carries the driver's text (which can quote a row's value).
func TestRunSavedQuery_DBErrorNamesTheSQLErrorClass(t *testing.T) {
	missing := mssql.Error{Number: 208, Class: 16, Message: "Invalid object name 'u0501234567'."}
	describeFollowUp := mssql.Error{Number: 11501, Class: 16, Message: "The batch could not be analyzed because of compile errors."}
	last := describeFollowUp
	last.All = []mssql.Error{missing, describeFollowUp}
	conversion := mssql.Error{Number: 245, Class: 16, Message: "Conversion failed when converting the varchar value '0501234567' to data type int."}
	conversion.All = []mssql.Error{conversion}
	deadlock := mssql.Error{Number: 1205, Class: 13, Message: "Transaction (Process ID 61) was deadlocked on lock resources with another process"}
	deadlock.All = []mssql.Error{deadlock}

	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"a missing table":         {missing, "object_not_found"},
		"208 then 11501":          {last, "object_not_found"},
		"a conversion":            {conversion, "conversion_failed"},
		"an unclassed SQL error":  {deadlock, "other"},
		"a driver's plain error":  {errors.New("read tcp 10.0.0.5:1433: u0501234567 connection reset"), ""},
		"a wrapped missing table": {errors.Join(errors.New("ctx"), missing), "object_not_found"},
	} {
		t.Run(name, func(t *testing.T) {
			status, raw := runFailing(t, c.err)
			var body dbErrorBody
			if err := json.Unmarshal([]byte(raw), &body); err != nil {
				t.Fatalf("body %q: %v", raw, err)
			}
			if status != http.StatusInternalServerError || body.Code != "DB_ERROR" || body.Error != "Query execution failed" {
				t.Fatalf("got %d %s", status, raw)
			}
			got, has := body.Details["sql_error"]
			switch {
			case c.want == "" && has:
				t.Fatalf("an error that is not SQL Server's has no class: %s", raw)
			case c.want != "" && got != c.want:
				t.Fatalf("details.sql_error %v, want %q: %s", got, c.want, raw)
			case len(body.Details) > 1:
				t.Fatalf("details carries more than the class: %s", raw)
			}
			for _, leak := range []string{"0501234567", "Invalid object name", "Conversion failed", "deadlocked", "10.0.0.5", "mssql:"} {
				if strings.Contains(raw, leak) {
					t.Fatalf("the body carries the driver's text (%q): %s", leak, raw)
				}
			}
		})
	}
}
