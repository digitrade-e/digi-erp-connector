package provision

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// The client's own login behind the link (digi-mcp G-327, maayan 2026-12-13).
//
// Behind the link the connector keeps a login of its own (linkmode.go): whoever holds the connector's credential runs
// SQL through custom_sql with the login it keeps, so a login the client gave could be sa by another name. A company
// whose ERP vendor allows nothing of ours in its database (no procedure, login, user or grant: G-325) has no way to a
// login of ours. There, with skipProcedures, apply keeps the login the client gave only once the box has proved, with
// that login, that it reads and does nothing else — at apply --check, at apply, and at verify with db.reader. The
// proof reads the login's own effective permissions; any one beyond reading refuses (login_not_read_only), and so does
// a proof that could not be read.

// readerProofTime bounds the whole proof: a company database holds some thousand objects, each asked seven times.
const readerProofTime = 60 * time.Second

// ReaderProof is what a login may do beyond reading. Findings is empty when it only reads.
type ReaderProof struct {
	// Database is the database the connection opened (DB_NAME()).
	Database string `json:"database"`
	// Objects is how many objects of that database were asked.
	Objects  int      `json:"objects"`
	Findings []string `json:"findings,omitempty"`
}

// The proof's fixed reads. None takes a value from the caller: the login is the connection's, the database is the
// connection's (DB_NAME()), every other name comes from the server's own catalogue and is only compared there.
const (
	// The fixed server roles that administer or write anything.
	readerServerRoles = `SELECT r FROM (VALUES (N'sysadmin'), (N'securityadmin'), (N'serveradmin'), (N'setupadmin'),
	(N'processadmin'), (N'diskadmin'), (N'dbcreator'), (N'bulkadmin')) AS v(r) WHERE IS_SRVROLEMEMBER(r) = 1`
	// Every server permission but connecting and viewing (a user-defined server role's included).
	readerServerPerms = `SELECT permission_name FROM sys.fn_my_permissions(NULL, N'SERVER')
WHERE permission_name NOT IN (N'CONNECT SQL', N'CONNECT ANY DATABASE', N'SELECT ALL USER SECURABLES')
	AND permission_name NOT LIKE N'VIEW %'`
	// Every permission in the connection's database but connecting, reading and viewing.
	readerDatabasePerms = `SELECT permission_name FROM sys.fn_my_permissions(NULL, N'DATABASE')
WHERE permission_name NOT IN (N'CONNECT', N'SELECT', N'SHOWPLAN', N'REFERENCES', N'UNMASK')
	AND permission_name NOT LIKE N'VIEW %'`
	readerObjectCount = `SELECT COUNT(*) FROM sys.objects WHERE is_ms_shipped = 0
	AND type IN ('U', 'V', 'P', 'PC', 'X', 'FN', 'IF', 'TF', 'FS', 'FT', 'SN')`
	// A write, a change or EXECUTE on any object of the connection's database: four of them by name, and the count.
	readerObjectPerms = `SELECT TOP (4) QUOTENAME(SCHEMA_NAME(o.schema_id)) + N'.' + QUOTENAME(o.name), p.n, COUNT(*) OVER ()
FROM sys.objects AS o
CROSS JOIN (VALUES (N'INSERT'), (N'UPDATE'), (N'DELETE'), (N'ALTER'), (N'CONTROL'), (N'TAKE OWNERSHIP'), (N'EXECUTE')) AS p(n)
WHERE o.is_ms_shipped = 0 AND o.type IN ('U', 'V', 'P', 'PC', 'X', 'FN', 'IF', 'TF', 'FS', 'FT', 'SN')
	AND HAS_PERMS_BY_NAME(QUOTENAME(SCHEMA_NAME(o.schema_id)) + N'.' + QUOTENAME(o.name), N'OBJECT', p.n) = 1
ORDER BY o.name, p.n`
	// A write or a change in any other database the login can open (the system ones left out).
	readerOtherDatabases = `SELECT TOP (4) d.name, p.n, COUNT(*) OVER ()
FROM sys.databases AS d
CROSS JOIN (VALUES (N'CONTROL'), (N'ALTER'), (N'INSERT'), (N'UPDATE'), (N'DELETE'), (N'EXECUTE'), (N'CREATE TABLE'),
	(N'CREATE PROCEDURE'), (N'CREATE VIEW'), (N'CREATE FUNCTION'), (N'ALTER ANY SCHEMA'), (N'ALTER ANY USER'),
	(N'ALTER ANY ROLE'), (N'TAKE OWNERSHIP')) AS p(n)
WHERE d.database_id > 4 AND d.state = 0 AND d.name <> DB_NAME() AND HAS_DBACCESS(d.name) = 1
	AND HAS_PERMS_BY_NAME(d.name, N'DATABASE', p.n) = 1
ORDER BY d.name, p.n`
)

// ReaderProof runs the proof's fixed reads with this connection's login.
func (s sqlDatabase) ReaderProof(ctx context.Context) (ReaderProof, error) {
	var p ReaderProof
	if err := s.conn.QueryRowContext(ctx, `SELECT DB_NAME()`).Scan(&p.Database); err != nil {
		return p, fmt.Errorf("the database's name: %w", err)
	}
	for _, q := range []struct{ what, sql string }{
		{"server role", readerServerRoles},
		{"server permission", readerServerPerms},
		{"database permission", readerDatabasePerms},
	} {
		names, err := scanNames(ctx, s.conn, q.sql)
		if err != nil {
			return p, fmt.Errorf("the %ss: %w", q.what, err)
		}
		for _, n := range names {
			p.Findings = append(p.Findings, q.what+" "+clipName(n))
		}
	}
	if err := s.conn.QueryRowContext(ctx, readerObjectCount).Scan(&p.Objects); err != nil {
		return p, fmt.Errorf("the objects: %w", err)
	}
	f, err := scanGrants(ctx, s.conn, readerObjectPerms, "object")
	if err != nil {
		return p, fmt.Errorf("the objects' permissions: %w", err)
	}
	p.Findings = append(p.Findings, f...)
	if f, err = scanGrants(ctx, s.conn, readerOtherDatabases, "database"); err != nil {
		return p, fmt.Errorf("the other databases: %w", err)
	}
	p.Findings = append(p.Findings, f...)
	return p, nil
}

// scanGrants reads up to four (name, permission, total) rows as findings, and one line for the rest.
func scanGrants(ctx context.Context, conn *sql.DB, q, what string) ([]string, error) {
	rows, err := conn.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	total := 0
	for rows.Next() {
		var name, perm string
		if err := rows.Scan(&name, &perm, &total); err != nil {
			return nil, err
		}
		out = append(out, perm+" on "+what+" "+clipName(name))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if rest := total - len(out); rest > 0 {
		out = append(out, fmt.Sprintf("and %d more permission(s) of that kind", rest))
	}
	return out, nil
}

// clipName keeps a catalogue name printable and short: it is the company's own text.
func clipName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80]) + "…"
	}
	return s
}

// proveReader refuses the login the client gave unless it only reads (G-327). It runs at apply --check and at apply,
// before anything is written.
func (a *applier) proveReader(ctx context.Context, conn Database) error {
	if conn == nil {
		return refuse(CodeLoginNotReadOnly, "give the database's host, name and the read-only login",
			"the login could not be proved read-only: no database was opened")
	}
	ctx, cancel := context.WithTimeout(ctx, readerProofTime)
	defer cancel()
	p, err := conn.ReaderProof(ctx)
	if err != nil {
		return refuse(CodeLoginNotReadOnly, "check that the login can read its own permissions (sys.fn_my_permissions), then run it again",
			"the login %s could not be proved read-only: %v", a.s.DB.User, err)
	}
	if len(p.Findings) > 0 {
		return refuse(CodeLoginNotReadOnly,
			"give a login that only reads (db_datareader, nothing written, administered or executed), or a login of the connector's own (leastPrivilege)",
			"the login %s does more than read in %s: %s", a.s.DB.User, p.Database, strings.Join(p.Findings, "; "))
	}
	a.step("reader", false, fmt.Sprintf("the login %s only reads in %s (%d objects asked, no server role, no other database written)",
		a.s.DB.User, p.Database, p.Objects))
	return nil
}
