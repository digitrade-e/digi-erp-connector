package provision

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/digiviews"
)

// The digi-views command (plan 101 TE.22, DIG-2274; docs/digi-views.md): plan, apply, verify and remove the views Digi
// reads the company database through. plan and verify use the connector's own login and write nothing in the database.
// apply and remove take an administrator once, on stdin; it is never stored.

// The command's actions.
const (
	DigiViewsPlan   = "plan"
	DigiViewsApply  = "apply"
	DigiViewsVerify = "verify"
	DigiViewsRemove = "remove"
)

// The command's refusal codes.
const (
	CodeDigiViewsNone      = "digi_views_none"       // this release ships no views
	CodeDigiViewsForeign   = "digi_views_foreign"    // a schema digi or a user digi_reader somebody else made
	CodeDigiViewsLogin     = "digi_views_login"      // the connector's own login cannot be given the views
	CodeDigiViewsNotOwner  = "digi_views_not_owner"  // the administrator does not own the database
	CodeDigiViewsFailed    = "digi_views_failed"     // the server refused a statement: nothing changed
	CodeDigiViewsNotWhole  = "digi_views_not_whole"  // verify, and apply's own verify: findings
	CodeDigiViewsUnchecked = "digi_views_unchecked"  // the check could not be made
	CodeDigiViewsRecord    = "digi_views_not_stored" // the database is done, the box's record of it is not written
)

// digiViewsTime bounds an apply or a remove, its waits for locks included.
const digiViewsTime = 3 * time.Minute

// DigiViewsInput is the command's stdin.
type DigiViewsInput struct {
	// Admin owns the company database (db_owner or sysadmin). apply and remove only.
	Admin *DBAdmin `json:"admin,omitempty"`
}

func (in DigiViewsInput) secrets() []string {
	if in.Admin == nil {
		return nil
	}
	return []string{in.Admin.Password}
}

// DigiViewsResult is what the command did or found.
type DigiViewsResult struct {
	// Version is the one this connector ships.
	Version  string `json:"version,omitempty"`
	Database string `json:"database,omitempty"`
	// Login is the connector's own user in the database, the one that may become the reader.
	Login string `json:"login,omitempty"`
	// Statements are what apply would run, in order (plan).
	Statements []string `json:"statements,omitempty"`
	// Before is the version apply replaced.
	Before string `json:"before,omitempty"`
	// Changed: the database was changed.
	Changed bool              `json:"changed"`
	Check   *digiviews.Report `json:"check,omitempty"`
}

// DecodeDigiViews reads the command's stdin; an empty one is {}.
func DecodeDigiViews(stdin io.Reader) (DigiViewsInput, *Refusal) {
	var in DigiViewsInput
	return in, decodeOptional(stdin, &in)
}

// DigiViews runs one action.
func DigiViews(ctx context.Context, env Env, action string, in DigiViewsInput) (*DigiViewsResult, error) {
	res := &DigiViewsResult{Version: env.Views.Version}
	writes := action == DigiViewsApply || action == DigiViewsRemove
	switch {
	case writes && (in.Admin == nil || strings.TrimSpace(in.Admin.User) == "" || in.Admin.Password == ""):
		return res, refuse(CodeSpecInvalid, `send {"admin":{"user","password"}}: a login that owns the company database, used once and not stored`,
			"%s needs an administrator", action)
	case !writes && in.Admin != nil:
		return res, refuse(CodeSpecInvalid, "leave admin out", "%s runs with the connector's own login", action)
	}
	if action != DigiViewsRemove {
		if err := env.Views.Check(); err != nil {
			return res, digiViewsRefusal(err)
		}
	}
	dir := env.Sys.DataDir()
	unlock, err := lockRuns(dir)
	if err != nil {
		return res, err
	}
	defer unlock()

	cfg, err := env.readConfig()
	if err != nil {
		return res, err
	}
	own, database, detail := companyDB(env, cfg)
	res.Database = database
	switch {
	case own != nil:
		defer own.Close()
	case action == DigiViewsRemove && database != "": // the administrator does it alone: a broken login must not keep the views there
	default:
		return res, refuse(CodeDBUnreachable, "check the connector's database settings (verify)", "%s", detail)
	}
	ctx, cancel := context.WithTimeout(ctx, digiViewsTime)
	defer cancel()

	if action == DigiViewsVerify {
		return res, digiViewsCheck(ctx, env, dir, own, res)
	}
	var connector digiviews.Connector
	if action != DigiViewsRemove {
		if connector, err = digiviews.ReadConnector(ctx, own.SQL()); err != nil {
			return res, digiViewsRefusal(err)
		}
		res.Login = connector.User
	}
	if action == DigiViewsPlan {
		if err := connector.Usable(); err != nil {
			return res, refuse(CodeDigiViewsLogin, "give the connector a login of its own first (db, leastPrivilege)", "%v", err)
		}
		if res.Statements, err = digiviews.Plan(ctx, own.SQL(), env.Views, connector); err != nil {
			return res, digiViewsRefusal(err)
		}
		return res, nil
	}

	as := *cfg
	as.DB.User = strings.TrimSpace(in.Admin.User)
	admin, err := env.OpenDB(as, in.Admin.Password)
	if err != nil {
		return res, refuse(CodeDBUnreachable, "check the administrator's login and password",
			"the database does not answer with the administrator's credential: %v", err)
	}
	defer admin.Close()
	if action == DigiViewsRemove {
		if res.Changed, err = digiviews.Remove(ctx, admin.SQL()); err != nil {
			return res, digiViewsRefusal(err)
		}
		if err := digiviews.Forget(dir); err != nil {
			return res, refuse(CodeDigiViewsRecord, "run remove again", "the views are removed, but this box's record of them is not: %v", err)
		}
		return res, nil
	}
	if err := connector.Usable(); err != nil {
		return res, refuse(CodeDigiViewsLogin, "give the connector a login of its own first (db, leastPrivilege)", "%v", err)
	}
	if res.Before, err = digiviews.Apply(ctx, admin.SQL(), env.Views, connector); err != nil {
		res.Before = ""
		return res, digiViewsRefusal(err)
	}
	res.Changed = true
	if err := digiviews.SaveApplied(dir, digiviews.Applied{Version: env.Views.Version, At: env.Now().UTC()}); err != nil {
		return res, refuse(CodeDigiViewsRecord, "run apply again", "the views are applied, but this box could not record it: %v", err)
	}
	return res, digiViewsCheck(ctx, env, dir, own, res)
}

// digiViewsCheck verifies with the connector's own login. It is recorded only on a box that applied the views: verify
// on another box says what it sees and leaves nothing.
func digiViewsCheck(ctx context.Context, env Env, dir string, own Database, res *DigiViewsResult) error {
	rec, err := digiviews.ReadRecord(dir)
	if err != nil {
		return refuse(CodeDigiViewsRecord, "run apply again", "this box's record of the views cannot be read: %v", err)
	}
	var r digiviews.Report
	if rec != nil {
		r, err = digiviews.CheckAndSave(ctx, dir, own.SQL(), env.Views, env.Now())
	} else {
		r = digiviews.Look(ctx, own.SQL(), env.Views, env.Now())
	}
	res.Check = &r
	switch {
	case err != nil:
		return refuse(CodeDigiViewsRecord, "run verify again", "the check could not be recorded: %v", err)
	case r.Error != "":
		return refuse(CodeDigiViewsUnchecked, "run verify again when the database answers", "the views could not be checked: %s", r.Error)
	case !r.OK:
		return refuse(CodeDigiViewsNotWhole, "apply this connector's version again as an administrator, or remove it; until then nothing may read through the views",
			"%s", strings.Join(r.Findings, "; "))
	}
	return nil
}

func digiViewsRefusal(err error) *Refusal {
	var foreign *digiviews.ForeignError
	switch {
	case errors.Is(err, digiviews.ErrNoViews):
		return refuse(CodeDigiViewsNone, "install a release that ships them", "%v", err)
	case errors.As(err, &foreign):
		return refuse(CodeDigiViewsForeign, "ask whose they are: digi-views changes nothing it did not make", "%v", err)
	case errors.Is(err, digiviews.ErrNotOwner):
		return refuse(CodeDigiViewsNotOwner, "send a login that is db_owner in the company database, or sysadmin", "%v", err)
	}
	return refuse(CodeDigiViewsFailed, "nothing was changed: read the server's message", "%v", err)
}

// readConfig is the box's config.yaml.
func (e Env) readConfig() (*config.Config, error) {
	a := &applier{env: e, dir: e.Sys.DataDir(), res: &ApplyResult{}}
	if err := a.readCurrent(); err != nil {
		return nil, err
	}
	if a.curBytes == nil {
		return nil, refuse(CodeConfigRefused, "provision the connector with apply first", "there is no config.yaml")
	}
	return &a.cur, nil
}

// digiViewsState is state's digiViews: nil on a box that applied none.
func digiViewsState(dir string) (*digiviews.Record, error) {
	rec, err := digiviews.ReadRecord(dir)
	if err != nil {
		return nil, fmt.Errorf("the record of the Digi views: %w", err)
	}
	return rec, nil
}
