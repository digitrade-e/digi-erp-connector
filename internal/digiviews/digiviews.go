// Package digiviews installs, checks and removes the views Digi reads a Hashavshevet company through (plan 101 TE.22,
// DIG-2274; docs/digi-views.md).
//
// The views live in a schema of their own, digi, in the company's database. digi_reader, a user with no login, sees
// them and nothing else; the connector's own login may become that user for one read. The views' text ships with the
// connector and is the same for every company. This repository is public: no client's names, notes, numbers or choice
// of columns belong in it.
package digiviews

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	Schema = "digi"
	Reader = "digi_reader"
	// mark is the extended property that says a schema, a user or a view is this package's; its value is the version.
	mark = "digi_views"
)

// View is one view: its name in the schema, and the whole CREATE VIEW statement.
type View struct {
	Name string
	SQL  string
}

// Catalog is the views of one release, under one version.
type Catalog struct {
	Version string
	Views   []View
}

// Shipped is this release's catalog. It is empty until the buyer and rep views (TE.23): apply then refuses.
var Shipped = Catalog{}

var (
	viewName    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	versionName = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
)

// ErrNoViews: this build ships no views yet.
var ErrNoViews = errors.New("this release of the connector ships no Digi views")

// Check says whether the catalog can be installed. A shipped catalog that cannot is a bug of the release.
func (c Catalog) Check() error {
	if len(c.Views) == 0 {
		return ErrNoViews
	}
	if !versionName.MatchString(c.Version) {
		return fmt.Errorf("the catalog's version %q is not x.y.z", c.Version)
	}
	seen := map[string]bool{}
	for _, v := range c.Views {
		if !viewName.MatchString(v.Name) || seen[v.Name] {
			return fmt.Errorf("%q is not a view's name, or comes twice", v.Name)
		}
		seen[v.Name] = true
		if !strings.HasPrefix(v.SQL, "CREATE VIEW "+Schema+"."+v.Name+" ") && !strings.HasPrefix(v.SQL, "CREATE VIEW "+Schema+"."+v.Name+"\n") {
			return fmt.Errorf("the text of %s does not begin with its CREATE VIEW", v.Name)
		}
	}
	return nil
}

// ForeignError is a schema digi, a user digi_reader or an object in the schema that this package did not make. Nothing
// is changed around it.
type ForeignError struct{ What []string }

func (e *ForeignError) Error() string {
	return "not made by digi-views: " + strings.Join(e.What, ", ")
}

// Installed is what a database holds of the views, as the asking login may see it.
type Installed struct {
	Schema  bool
	Version string // the schema's mark; "" when it has none
	Reader  bool
	Views   []string // the marked ones
	foreign []string
	grantee []string // who may become the reader
}

// Any: something of ours, or of its name, is there.
func (i Installed) Any() bool { return i.Schema || i.Reader }

// Session is one connection's work: a transaction's or a connection's own.
type session interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const markOf = `(SELECT CAST(p.value AS nvarchar(64)) FROM sys.extended_properties p WHERE p.name = N'` + mark + `' AND `

// read finds what is installed.
func read(ctx context.Context, s session) (Installed, error) {
	var in Installed
	var version sql.NullString
	err := s.QueryRowContext(ctx, `SELECT `+markOf+`p.class = 3 AND p.major_id = s.schema_id) FROM sys.schemas s WHERE s.name = N'`+Schema+`'`).Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return in, fmt.Errorf("the schema: %w", err)
	default:
		in.Schema, in.Version = true, version.String
		if !version.Valid {
			in.foreign = append(in.foreign, "the schema "+Schema)
		}
	}
	var userMark sql.NullString
	err = s.QueryRowContext(ctx, `SELECT `+markOf+`p.class = 4 AND p.major_id = u.principal_id) FROM sys.database_principals u WHERE u.name = N'`+Reader+`'`).Scan(&userMark)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return in, fmt.Errorf("the user: %w", err)
	default:
		in.Reader = true
		if !userMark.Valid {
			in.foreign = append(in.foreign, "the user "+Reader)
		}
	}
	rows, err := s.QueryContext(ctx, `SELECT o.name, CASE WHEN o.type = 'V' THEN `+markOf+`p.class = 1 AND p.major_id = o.object_id AND p.minor_id = 0) END
		FROM sys.objects o WHERE o.schema_id = SCHEMA_ID(N'`+Schema+`') ORDER BY o.name`)
	if err != nil {
		return in, fmt.Errorf("the objects: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var m sql.NullString
		if err := rows.Scan(&name, &m); err != nil {
			return in, fmt.Errorf("the objects: %w", err)
		}
		if m.Valid {
			in.Views = append(in.Views, name)
		} else {
			in.foreign = append(in.foreign, "the object "+Schema+"."+printable(name))
		}
	}
	if err := rows.Err(); err != nil {
		return in, fmt.Errorf("the objects: %w", err)
	}
	in.grantee, err = names(ctx, s, `SELECT DISTINCT USER_NAME(p.grantee_principal_id) FROM sys.database_permissions p
		WHERE p.class = 4 AND p.major_id = USER_ID(N'`+Reader+`') ORDER BY 1`)
	if err != nil {
		return in, fmt.Errorf("the user's grants: %w", err)
	}
	return in, nil
}

// removal undoes an installation, whichever version made it.
func (i Installed) removal() []string {
	var out []string
	for _, v := range i.Views {
		out = append(out, "DROP VIEW "+Schema+"."+quote(v))
	}
	for _, g := range i.grantee {
		// The server counts these as granted by the user itself, and would not drop it.
		out = append(out, "REVOKE IMPERSONATE ON USER::"+Reader+" FROM "+quote(g))
	}
	if i.Reader {
		out = append(out, "DROP USER "+Reader)
	}
	if i.Schema {
		out = append(out, "DROP SCHEMA "+Schema)
	}
	return out
}

// creation installs the catalog in a database without it, for the connector's database user.
func (c Catalog) creation(connector string) []string {
	stamp := func(target string) string {
		return "EXEC sp_addextendedproperty N'" + mark + "', N'" + c.Version + "', " + target
	}
	out := []string{
		// dbo owns the schema, so the views read dbo's tables for a user who may not.
		"CREATE SCHEMA " + Schema + " AUTHORIZATION dbo",
		stamp("N'SCHEMA', N'" + Schema + "'"),
		"CREATE USER " + Reader + " WITHOUT LOGIN WITH DEFAULT_SCHEMA = " + Schema,
		stamp("N'USER', N'" + Reader + "'"),
	}
	for _, v := range c.Views {
		out = append(out, v.SQL, stamp("N'SCHEMA', N'"+Schema+"', N'VIEW', N'"+v.Name+"'"))
	}
	return append(out,
		"GRANT SELECT ON SCHEMA::"+Schema+" TO "+Reader,
		"GRANT VIEW DEFINITION ON SCHEMA::"+Schema+" TO "+quote(connector),
		"GRANT IMPERSONATE ON USER::"+Reader+" TO "+quote(connector))
}

// Connector is the login the connector reads with, as the database knows it.
type Connector struct {
	User string // its user in the database
	// Owner: it can do anything in the database (sysadmin, db_owner).
	Owner bool
}

// ReadConnector asks the connector's own connection who it is.
func ReadConnector(ctx context.Context, db *sql.DB) (Connector, error) {
	var c Connector
	err := db.QueryRowContext(ctx, `SELECT USER_NAME(), CAST(HAS_PERMS_BY_NAME(DB_NAME(), 'DATABASE', 'CONTROL') AS bit)`).Scan(&c.User, &c.Owner)
	return c, err
}

// Usable says why the views cannot be given to this login; nil when they can.
func (c Connector) Usable() error {
	switch {
	case c.Owner:
		return fmt.Errorf("the connector's login owns the database (its user is %s): Digi reads only through a login that may read and nothing else", printable(c.User))
	case strings.EqualFold(c.User, "guest") || c.User == "":
		return errors.New("the connector's login has no user of its own in the database")
	}
	return nil
}

// Plan is what apply would run, in order, as the connector's own login sees the database. It writes nothing.
// The server hides from that login a user it has no right on, so a digi_reader it was never given shows only in Apply.
func Plan(ctx context.Context, db *sql.DB, c Catalog, connector Connector) ([]string, error) {
	if err := c.Check(); err != nil {
		return nil, err
	}
	in, err := read(ctx, db)
	if err != nil {
		return nil, err
	}
	if len(in.foreign) > 0 {
		return nil, &ForeignError{in.foreign}
	}
	return append(in.removal(), c.creation(connector.User)...), nil
}

// ErrNotOwner: the administrator's login lacks the right to do it.
var ErrNotOwner = errors.New("the administrator's login does not own the database (db_owner or sysadmin)")

// Apply installs the catalog as the administrator, in one transaction: an earlier version goes and this one comes, or
// nothing changes. It returns the version that was there ("" for none).
func Apply(ctx context.Context, admin *sql.DB, c Catalog, connector Connector) (before string, err error) {
	if err := c.Check(); err != nil {
		return "", err
	}
	if err := connector.Usable(); err != nil {
		return "", err
	}
	in, err := change(ctx, admin, func(in Installed) []string { return append(in.removal(), c.creation(connector.User)...) })
	return in.Version, err
}

// Remove takes everything Apply made out of the database, in one transaction. any is false when there was nothing.
func Remove(ctx context.Context, admin *sql.DB) (any bool, err error) {
	in, err := change(ctx, admin, Installed.removal)
	return in.Any(), err
}

func change(ctx context.Context, admin *sql.DB, statements func(Installed) []string) (Installed, error) {
	tx, err := admin.BeginTx(ctx, nil)
	if err != nil {
		return Installed{}, err
	}
	defer func() { _ = tx.Rollback() }()
	// The company works while this runs: wait a few seconds for a lock and give up, rather than queue the ERP behind it.
	if _, err := tx.ExecContext(ctx, "SET XACT_ABORT ON; SET LOCK_TIMEOUT 5000"); err != nil {
		return Installed{}, err
	}
	var owner, locked sql.NullInt64
	if err := tx.QueryRowContext(ctx, `DECLARE @r int; EXEC @r = sp_getapplock N'`+mark+`', 'Exclusive', 'Transaction', 5000;
		SELECT HAS_PERMS_BY_NAME(DB_NAME(), 'DATABASE', 'CONTROL'), @r`).Scan(&owner, &locked); err != nil {
		return Installed{}, err
	}
	if owner.Int64 != 1 {
		return Installed{}, ErrNotOwner
	}
	if locked.Int64 < 0 {
		return Installed{}, errors.New("another digi-views run holds the database")
	}
	in, err := read(ctx, tx)
	if err != nil {
		return in, err
	}
	if len(in.foreign) > 0 {
		return in, &ForeignError{in.foreign}
	}
	for _, q := range statements(in) {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			first, _, _ := strings.Cut(q, "\n")
			return in, fmt.Errorf("%.120s: %w", first, err)
		}
	}
	return in, tx.Commit()
}

// Verify checks, with the connector's own login, that the database holds this catalog and that the reader sees it and
// nothing else. Findings is empty when it does; an error is a check that could not be made.
func Verify(ctx context.Context, db *sql.DB, c Catalog) (findings []string, err error) {
	if err := c.Check(); err != nil {
		return nil, err
	}
	connector, err := ReadConnector(ctx, db)
	if err != nil {
		return nil, err
	}
	if err := connector.Usable(); err != nil {
		return []string{err.Error()}, nil
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	// It becomes another user below. It never goes back to the pool.
	defer func() {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		_ = conn.Close()
	}()
	if _, err := conn.ExecContext(ctx, "SET LOCK_TIMEOUT 5000"); err != nil {
		return nil, err
	}

	in, err := read(ctx, conn)
	if err != nil {
		return nil, err
	}
	if in.Version != c.Version {
		return []string{fmt.Sprintf("the database holds the views' version %q, this connector needs %q", in.Version, c.Version)}, nil
	}
	var trustworthy bool
	if err := conn.QueryRowContext(ctx, `SELECT is_trustworthy_on FROM sys.databases WHERE database_id = DB_ID()`).Scan(&trustworthy); err != nil {
		return nil, err
	}
	if trustworthy {
		findings = append(findings, "the database is TRUSTWORTHY: a user of it could act outside it")
	}
	texts := map[string]string{}
	rows, err := conn.QueryContext(ctx, `SELECT o.name, m.definition FROM sys.objects o LEFT JOIN sys.sql_modules m ON m.object_id = o.object_id
		WHERE o.schema_id = SCHEMA_ID(N'`+Schema+`')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var text sql.NullString
		if err := rows.Scan(&name, &text); err != nil {
			return nil, err
		}
		texts[name] = text.String
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var whole []string // the views that are as shipped
	for _, v := range c.Views {
		switch text, ok := texts[v.Name]; {
		case !ok:
			findings = append(findings, "the view "+v.Name+" is missing")
		case text != v.SQL:
			findings = append(findings, "the view "+v.Name+" is not the one this connector ships")
		default:
			whole = append(whole, v.Name)
		}
		delete(texts, v.Name)
	}
	for name := range texts {
		findings = append(findings, "the schema holds "+printable(name)+", which this connector does not ship")
	}
	asReader, err := verifyReader(ctx, conn, whole)
	findings = append(findings, asReader...)
	slices.Sort(findings)
	return findings, err
}

// verifyReader becomes the reader on this connection, for good.
func verifyReader(ctx context.Context, conn *sql.Conn, views []string) (findings []string, err error) {
	if _, err := conn.ExecContext(ctx, "EXECUTE AS USER = N'"+Reader+"' WITH NO REVERT"); err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return []string{"the connector's login cannot become " + Reader + " (no such user, or no IMPERSONATE on it)"}, nil
	}
	// The server shows a user the objects it has any right on: outside the schema there must be none.
	for what, q := range map[string]string{
		"has a right on the object": `SELECT TOP (5) SCHEMA_NAME(schema_id) + N'.' + name FROM sys.objects
			WHERE is_ms_shipped = 0 AND schema_id <> SCHEMA_ID(N'` + Schema + `') ORDER BY 1`,
		"may, in the whole database,": `SELECT permission_name FROM sys.fn_my_permissions(NULL, N'DATABASE')
			WHERE permission_name <> N'CONNECT' AND permission_name NOT LIKE N'VIEW ANY COLUMN %' ORDER BY 1`,
		"may, in the schema,": `SELECT permission_name FROM sys.fn_my_permissions(N'` + Schema + `', N'SCHEMA') WHERE permission_name <> N'SELECT' ORDER BY 1`,
	} {
		got, err := names(ctx, conn, q)
		if err != nil {
			return nil, err
		}
		for _, n := range got {
			findings = append(findings, Reader+" "+what+" "+printable(n))
		}
	}
	for _, v := range views {
		// No row is read. A table the ERP's upgrade changed under the view fails here, and so does a missing grant.
		if _, err := conn.ExecContext(ctx, "SELECT TOP (0) * FROM "+Schema+"."+v); err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			findings = append(findings, "the view "+v+" cannot be read as "+Reader+": "+printable(err.Error()))
		}
	}
	return findings, nil
}

func names(ctx context.Context, s session, q string) ([]string, error) {
	rows, err := s.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func quote(name string) string { return "[" + strings.ReplaceAll(name, "]", "]]") + "]" }

// printable keeps a text of the server's short and on one line.
func printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}
