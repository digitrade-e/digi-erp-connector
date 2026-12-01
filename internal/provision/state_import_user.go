package provision

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/erp/hasavshevet"
	"github.com/digitrade-e/digi-erp-connector/internal/secrets"
)

// The Hashavshevet user a Masofon profile would name (digi-brain
// erp/hashavshevet/masofon-profile.md): state {"importUser": "<LoginName>"}
// asks the company database this box reads whether a run would accept that
// login — found by LoginName with the company's user kind, allowed to import.
// Read-only, with the box's own login; no password of the Hashavshevet user is
// sent or kept (a run never uses it).

// importUserTimeout bounds the lookup: one indexed read.
const importUserTimeout = 15 * time.Second

// StateImportUser is state's importUser block.
type StateImportUser struct {
	// Database is the company database asked: config.yaml's db.database, the one a profile must import into.
	Database string `json:"database,omitempty"`
	hasavshevet.ImportUser
}

// companyDB opens the company database this box reads, for a read; detail says why not when it cannot.
func companyDB(env Env, cfg *config.Config) (Database, string, string) {
	if cfg == nil {
		return nil, "", "config.yaml cannot be read: no database to look in"
	}
	if cfg.ERP != config.ERPHasavshevet {
		return nil, "", "this box's ERP is not Hashavshevet"
	}
	dbName := strings.TrimSpace(cfg.DB.Database)
	if strings.TrimSpace(cfg.DB.Host) == "" || dbName == "" {
		return nil, "", "this box reads no database (db.host / db.database): ask the box that does"
	}
	if !hasavshevet.IsSafeDBName(dbName) {
		return nil, "", "db.database is not a plain database name"
	}
	pw, err := env.Sys.SecretGet(config.DBPasswordKey(cfg.ERP))
	switch {
	case errors.Is(err, secrets.ErrNotFound):
		return nil, dbName, "the database password is not stored on this box"
	case err != nil:
		return nil, dbName, "the database password cannot be read"
	}
	conn, err := env.OpenDB(*cfg, string(pw))
	if err != nil {
		// A driver's error can carry the DSN, password included: never echoed.
		return nil, dbName, "the database cannot be opened with this box's login"
	}
	return conn, dbName, ""
}

// checkImportUser judges login in the company database this box reads.
func checkImportUser(ctx context.Context, env Env, cfg *config.Config, login string) *StateImportUser {
	out := &StateImportUser{ImportUser: hasavshevet.ImportUser{Login: login}}
	if err := hasavshevet.ValidImportLogin(login); err != nil {
		out.Result, out.Detail = hasavshevet.ImportUserInvalid, err.Error()
		return out
	}
	conn, dbName, detail := companyDB(env, cfg)
	out.Database = dbName
	if conn == nil {
		out.Result, out.Detail = hasavshevet.ImportUserUnchecked, detail
		return out
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, importUserTimeout)
	defer cancel()
	got, _ := conn.ImportUser(ctx, dbName, login) // a driver's error is never echoed: got says unchecked
	out.ImportUser = got
	return out
}
