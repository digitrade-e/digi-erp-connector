// Package mssqltest gives a test a real SQL Server database with a small synthetic Hashavshevet company in it.
//
// New(t) makes a database of the test's own and drops it at the end, so tests can run beside each other and change what
// they like. Without a test server (scripts/test/mssql.sh starts one) every test that asks for it is skipped.
//
// Never import it outside a _test.go file.
package mssqltest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/db"
)

// The test server, on 127.0.0.1. Both or neither.
const (
	EnvPort     = "MSSQL_TEST_PORT"
	EnvPassword = "MSSQL_TEST_PASSWORD" // of sa
)

const namePrefix = "digi_test_"

//go:embed schema.sql
var schema string

// DB is one test's own database.
type DB struct {
	*sql.DB        // as sa
	Name    string // digi_test_…
	t       testing.TB
	port    int
}

// New makes the database: the schema, and the rows of the fixed seed.
func New(t testing.TB) *DB {
	t.Helper()
	port, password, err := server(os.Getenv(EnvPort), os.Getenv(EnvPassword))
	if err != nil {
		t.Fatal(err)
	}
	if port == 0 {
		t.Skipf("no test SQL Server (%s is not set): run scripts/test/mssql.sh", EnvPort)
	}
	master := open(t, port, "sa", password, "master")
	refuseRealServer(t, master)

	name := namePrefix + random(t)
	exec(t, master, "CREATE DATABASE "+name+" COLLATE Hebrew_CI_AS")
	t.Cleanup(func() {
		exec(t, master, "ALTER DATABASE "+name+" SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE "+name)
	})
	d := &DB{DB: open(t, port, "sa", password, name), Name: name, t: t, port: port}
	for _, batch := range strings.Split(schema, "\nGO\n") {
		exec(t, d.DB, batch)
	}
	for _, tb := range seed() {
		for _, insert := range tb.inserts() {
			exec(t, d.DB, insert)
		}
	}
	return d
}

// Login makes a server login that is a user of this database with nothing but the grants given (each a whole GRANT or
// DENY, with {user} for its name), and returns a pool opened as it: what the connector's own login is on a box.
func (d *DB) Login(grants ...string) (user string, pool *sql.DB) {
	d.t.Helper()
	user, password := "digi_login_"+random(d.t), "Aa1!"+random(d.t)
	exec(d.t, d.DB, "CREATE LOGIN "+user+" WITH PASSWORD = '"+password+"', DEFAULT_DATABASE = "+d.Name)
	d.t.Cleanup(func() {
		// The server may still be ending the connections the test just closed, and drops no login that has one.
		for try := 0; ; try++ {
			_, err := d.Exec("DROP LOGIN " + user)
			if err == nil {
				return
			}
			if try == 40 {
				d.t.Fatalf("DROP LOGIN %s: %v", user, err)
			}
			time.Sleep(250 * time.Millisecond)
		}
	})
	exec(d.t, d.DB, "CREATE USER "+user+" FOR LOGIN "+user)
	for _, grant := range grants {
		exec(d.t, d.DB, strings.ReplaceAll(grant, "{user}", user))
	}
	return user, open(d.t, d.port, user, password, d.Name)
}

// Hashes is a sha256 per table over its rows as the server returns them, by the primary key.
func (d *DB) Hashes() map[string]string {
	d.t.Helper()
	out := map[string]string{}
	for _, tb := range seed() {
		rows, err := d.Query("SELECT " + strings.Join(tb.columns, ", ") + " FROM dbo." + tb.name + " ORDER BY 1")
		if err != nil {
			d.t.Fatalf("%s: %v", tb.name, err)
		}
		h := sha256.New()
		values, into := make([]any, len(tb.columns)), make([]any, len(tb.columns))
		for i := range values {
			into[i] = &values[i]
		}
		for rows.Next() {
			if err := rows.Scan(into...); err != nil {
				d.t.Fatalf("%s: %v", tb.name, err)
			}
			fmt.Fprintf(h, "%#v\n", values)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			d.t.Fatalf("%s: %v", tb.name, err)
		}
		out[tb.name] = hex.EncodeToString(h.Sum(nil))
	}
	return out
}

// server reads the two variables: port 0 when neither is set, an error when only one is or the port is no port.
func server(port, password string) (int, string, error) {
	if port == "" && password == "" {
		return 0, "", nil
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || password == "" {
		return 0, "", fmt.Errorf("%s and %s go together: a port and sa's password", EnvPort, EnvPassword)
	}
	return n, password, nil
}

// refuseRealServer stops before anything is written on a server that is no throwaway: the tests' one is SQL Server on
// Linux with no database but its own and the tests'. A client's box runs Windows and holds the company.
func refuseRealServer(t testing.TB, master *sql.DB) {
	t.Helper()
	var platform string
	var others int
	err := master.QueryRow(`SELECT (SELECT host_platform FROM sys.dm_os_host_info),
		(SELECT COUNT(*) FROM sys.databases WHERE database_id > 4 AND name NOT LIKE @p1)`,
		strings.ReplaceAll(namePrefix, "_", "[_]")+"%").Scan(&platform, &others)
	if err != nil {
		t.Fatalf("the test server: %v", err)
	}
	if platform != "Linux" || others != 0 {
		t.Fatalf("this is no throwaway test server (platform %s, %d databases that are not the tests'): nothing was written", platform, others)
	}
}

// open is the connector's own way to a pool, so a test reads through the driver settings production has.
func open(t testing.TB, port int, user, password, database string) *sql.DB {
	t.Helper()
	pool, err := db.Open(config.Config{DB: config.DBConfig{
		Driver: config.DBDriverMSSQL, Host: "127.0.0.1", Port: port, User: user, Database: database,
		Encrypt: true, TrustServerCertificate: true,
	}}, password, db.Options{MaxOpenConns: 4, PingTimeout: 15 * time.Second})
	if err != nil {
		t.Fatalf("the test SQL Server as %s: %v", user, err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

func exec(t testing.TB, pool *sql.DB, statement string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := pool.ExecContext(ctx, statement); err != nil {
		t.Fatalf("%.80s: %v", statement, err)
	}
}

func random(t testing.TB) string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// inserts is the table's rows as INSERT statements of at most 500 rows (the server takes 1,000). Text goes as N'…', so
// the server itself puts Hebrew into the varchar columns' code page.
func (tb *table) inserts() []string {
	var out []string
	for from := 0; from < len(tb.rows); from += 500 {
		var b strings.Builder
		fmt.Fprintf(&b, "INSERT INTO dbo.%s (%s) VALUES ", tb.name, strings.Join(tb.columns, ", "))
		for i, row := range tb.rows[from:min(from+500, len(tb.rows))] {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteByte('(')
			for j, v := range row {
				if j > 0 {
					b.WriteByte(',')
				}
				b.WriteString(literal(v))
			}
			b.WriteByte(')')
		}
		out = append(out, b.String())
	}
	return out
}

func literal(v any) string {
	switch v := v.(type) {
	case nil:
		return "NULL"
	case int:
		return strconv.Itoa(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case string:
		return "N'" + strings.ReplaceAll(v, "'", "''") + "'"
	case time.Time:
		return "'" + v.Format("20060102 15:04:05") + "'"
	}
	panic(fmt.Sprintf("mssqltest: no literal for %T", v))
}
