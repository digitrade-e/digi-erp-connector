package provision

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/digiviews"
	"github.com/digitrade-e/digi-erp-connector/internal/mssqltest"
)

// kept is a connection the test, not the command, closes.
type kept struct{ sqlDatabase }

func (kept) Close() error { return nil }

type viewsAnswer struct {
	OK      bool             `json:"ok"`
	Refusal *Refusal         `json:"refusal"`
	Result  *DigiViewsResult `json:"result"`
}

func digiViewsRun(t *testing.T, env Env, stdin string, args ...string) (viewsAnswer, string, int) {
	t.Helper()
	out, code := Run(context.Background(), env, append([]string{"digi-views"}, args...), strings.NewReader(stdin))
	var a viewsAnswer
	if code != ExitUsage {
		if err := json.Unmarshal(out, &a); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
	}
	return a, string(out), code
}

func TestDigiViews_Refusals(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	env := testEnv(sys, fdb)
	const admin = `{"admin":{"user":"sa","password":"Adm1n-once"}}`
	for _, args := range [][]string{nil, {"install"}, {"apply", "--check"}} {
		if _, _, code := digiViewsRun(t, env, "", args...); code != ExitUsage {
			t.Errorf("%q: exit %d", args, code)
		}
	}
	env.Views = digiviews.Catalog{}
	for _, action := range []string{"plan", "verify", "apply"} {
		in, args := "", []string{action}
		if action == "apply" {
			in, args = admin, []string{action, "--spec", "-"}
		}
		if a, _, code := digiViewsRun(t, env, in, args...); code != ExitRefused || a.Refusal.Code != CodeDigiViewsNone {
			t.Errorf("%s of an empty catalog: %d %+v", action, code, a.Refusal)
		}
	}
	for _, c := range []struct{ action, in string }{
		{"apply", ""}, {"remove", `{"admin":{"user":"sa","password":""}}`}, {"verify", admin}, {"plan", admin}, {"apply", `{"password":"x"}`},
	} {
		if a, _, code := digiViewsRun(t, env, c.in, c.action, "--spec", "-"); code != ExitRefused || a.Refusal.Code != CodeSpecInvalid {
			t.Errorf("%s with %q: %d %+v", c.action, c.in, code, a.Refusal)
		}
	}
	if len(fdb.opened) != 0 {
		t.Errorf("a refused command opened the database as %q", fdb.opened)
	}
}

func TestDigiViews_OnSQLServer(t *testing.T) {
	d := mssqltest.New(t)
	user, own := d.Login("GRANT SELECT TO {user}")
	const adminPass, ownPass = "Adm1n-once-only", "0wn-stored"

	sys, fdb, _ := handInstallBox(t)
	cfg := handInstallConfig("")
	cfg.DB.User, cfg.DB.Database = user, d.Name
	configBytes := writeConfig(t, sys.dir, cfg)
	if err := sys.SecretSet(config.DBPasswordKey(cfg.ERP), []byte(ownPass)); err != nil {
		t.Fatal(err)
	}
	env := testEnv(sys, fdb)
	env.Views = digiviews.Catalog{Version: "1.0.0", Views: []digiviews.View{{Name: "items", SQL: "CREATE VIEW digi.items AS SELECT ItemKey FROM dbo.Items"}}}
	ownOpens := true
	env.OpenDB = func(cfg config.Config, password string) (Database, error) {
		pools := map[string]*sql.DB{user + ownPass: own, "dba" + adminPass: d.DB}
		if p := pools[cfg.DB.User+password]; p != nil && cfg.DB.Database == d.Name && (ownOpens || p != own) {
			return kept{sqlDatabase{conn: p}}, nil
		}
		return nil, errors.New("login failed with " + password)
	}
	state := func() *digiviews.Record {
		t.Helper()
		rec, err := digiViewsState(sys.dir)
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	admin := `{"admin":{"user":"dba","password":"` + adminPass + `"}}`

	a, _, code := digiViewsRun(t, env, "", "plan")
	if code != ExitOK || a.Result.Login != user || a.Result.Changed || !slices.Contains(a.Result.Statements, env.Views.Views[0].SQL) {
		t.Fatalf("plan: %d %+v %+v", code, a.Refusal, a.Result)
	}
	// verify on a box that applied nothing says so, and records nothing.
	if a, _, code = digiViewsRun(t, env, "", "verify"); code != ExitRefused || a.Refusal.Code != CodeDigiViewsNotWhole || state() != nil {
		t.Fatalf("verify before: %d %+v", code, a.Refusal)
	}
	if left, _ := filepath.Glob(filepath.Join(sys.dir, "digi-views-*")); len(left) != 0 {
		t.Fatalf("verify before left %q", left)
	}
	a, out, code := digiViewsRun(t, env, `{"admin":{"user":"dba","password":"wrong-one"}}`, "apply", "--spec", "-")
	if code != ExitRefused || a.Refusal.Code != CodeDBUnreachable || strings.Contains(out, "wrong-one") {
		t.Fatalf("a wrong administrator: %d %s", code, out)
	}

	a, out, code = digiViewsRun(t, env, admin, "apply", "--spec", "-")
	if code != ExitOK || !a.Result.Changed || a.Result.Check == nil || !a.Result.Check.OK {
		t.Fatalf("apply: %d %s", code, out)
	}
	if rec := state(); rec == nil || rec.Applied.Version != "1.0.0" || rec.Check == nil || !rec.Check.OK {
		t.Fatalf("state after apply: %+v", rec)
	}
	if st, err := State(context.Background(), env, StateInput{}); err != nil || st.DigiViews == nil || !st.DigiViews.Check.OK {
		t.Errorf("the state command: %v %+v", err, st)
	}
	if a, out, code = digiViewsRun(t, env, "", "verify"); code != ExitOK {
		t.Fatalf("verify: %s", out)
	}

	if _, err := d.Exec("REVOKE IMPERSONATE ON USER::digi_reader FROM " + user); err != nil {
		t.Fatal(err)
	}
	if a, _, code = digiViewsRun(t, env, "", "verify"); code != ExitRefused || a.Refusal.Code != CodeDigiViewsNotWhole || state().Check.OK {
		t.Fatalf("verify without IMPERSONATE: %d %+v", code, a.Refusal)
	}

	// The administrator is nowhere on the box: not in a file, not among its secrets, and config.yaml is as it was.
	entries, err := os.ReadDir(sys.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if b, err := os.ReadFile(sys.dir + "/" + e.Name()); err == nil && bytes.Contains(b, []byte(adminPass)) {
			t.Errorf("%s holds the administrator's password", e.Name())
		} else if e.Name() == "config.yaml" && !bytes.Equal(b, configBytes) {
			t.Error("config.yaml changed")
		}
	}
	if b, _ := sys.SecretGet(config.DBPasswordKey(cfg.ERP)); string(b) != ownPass {
		t.Error("the stored password changed")
	}

	// remove needs only the administrator: a connector whose own login broke can still be cleaned up.
	ownOpens = false
	if a, out, code = digiViewsRun(t, env, admin, "remove", "--spec", "-"); code != ExitOK || !a.Result.Changed || state() != nil {
		t.Fatalf("remove: %d %s", code, out)
	}
	var n int
	if err := d.QueryRow("SELECT COUNT(*) FROM sys.schemas WHERE name = N'digi'").Scan(&n); err != nil || n != 0 {
		t.Errorf("the schema is still there: %d, %v", n, err)
	}
	if a, out, code = digiViewsRun(t, env, admin, "remove", "--spec", "-"); code != ExitOK || a.Result.Changed {
		t.Errorf("a second remove: %d %s", code, out)
	}
}
