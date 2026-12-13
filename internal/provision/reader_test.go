package provision

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The client's own read-only login behind the link (digi-mcp G-327, maayan 2026-12-13).

// readerSpec is a linked box's spec that keeps the vendor's read-only login: skipProcedures, leastPrivilege off.
func readerSpec(orders string, fdb *fakeDB) Spec {
	s := handInstallSpec(orders)
	s.APIListen, s.Firewall = "127.0.0.1:8082", nil
	fdb.setLogin("reader", "reader-pass")
	s.DB.User, s.DB.Password = "reader", "reader-pass"
	s.DB.LeastPrivilege, s.DB.SkipProcedures = false, true
	return s
}

func linkReaderBox(t *testing.T, sys *fakeSys) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(sys.DataDir(), "link.yaml"), []byte("box: maayan-erp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The link-mode rule takes the client's login with skipProcedures, and only then; allowSa stays refused.
func TestLinkMode_SkipProceduresTakesTheClientsLogin(t *testing.T) {
	orders := filepath.Join(longTempDir(t), "digiorders")
	fdb := &fakeDB{}
	cases := map[string]struct {
		edit func(*Spec)
		want string
	}{
		"skipProcedures with the client's login":    {func(*Spec) {}, ""},
		"the client's login without skipProcedures": {func(s *Spec) { s.DB.SkipProcedures = false }, CodeSaLinkMode},
		"skipProcedures with allowSa":               {func(s *Spec) { s.DB.AllowSa = true }, CodeSaLinkMode},
	}
	for name, c := range cases {
		s := readerSpec(orders, fdb)
		c.edit(&s)
		r := s.ValidateFor(true, nil)
		got := ""
		if r != nil {
			got = r.Code
		}
		if got != c.want {
			t.Errorf("%s: %v, want %q", name, r, c.want)
		}
	}
}

// Behind the link, a login proved read-only is kept: the proof runs once, nothing of ours is made in the database.
func TestApply_LinkedKeepsAProvedReader(t *testing.T) {
	sys, fdb, orders := handInstallBox(t)
	linkReaderBox(t, sys)
	res, err := Apply(context.Background(), testEnv(sys, fdb), readerSpec(orders, fdb))
	if err != nil {
		t.Fatalf("Apply: %v\nresult: %+v", err, res)
	}
	if fdb.readerAsked != 1 {
		t.Errorf("the proof ran %d times, want 1", fdb.readerAsked)
	}
	if fdb.procsMade || fdb.loginCalls != 0 {
		t.Errorf("something was made in the database: procedures %v, login calls %d", fdb.procsMade, fdb.loginCalls)
	}
	if st, ok := stepByName(res, "reader"); !ok || !strings.Contains(st.Detail, "only reads") {
		t.Errorf("reader step = %+v (found %v)", st, ok)
	}
	if cfg, _ := readConfig(t, sys.dir); cfg.DB.User != "reader" {
		t.Errorf("config.yaml logs in as %q", cfg.DB.User)
	}
}

// A login that does more than read, or whose permissions cannot be read, is refused before anything is written —
// at apply --check and at apply, linked or not.
func TestApply_RefusesALoginThatIsNotProvedReadOnly(t *testing.T) {
	for name, set := range map[string]func(*fakeDB){
		"a server role":       func(f *fakeDB) { f.readerFindings = []string{"server role sysadmin"} },
		"a write on a table":  func(f *fakeDB) { f.readerFindings = []string{"INSERT on object [dbo].[Stock]"} },
		"an unreadable proof": func(f *fakeDB) { f.readerErr = errors.New("permission denied on fn_my_permissions") },
	} {
		for _, linked := range []bool{true, false} {
			sys, fdb, orders := handInstallBox(t)
			if linked {
				linkReaderBox(t, sys)
			}
			s := readerSpec(orders, fdb)
			if !linked {
				s.APIListen = "0.0.0.0:8082"
			}
			set(fdb)
			before, _ := os.ReadFile(filepath.Join(sys.dir, configFile))
			if _, err := ApplyCheck(context.Background(), testEnv(sys, fdb), s); !isRefusal(err, CodeLoginNotReadOnly) {
				t.Errorf("%s (linked %v): apply --check: %v", name, linked, err)
			}
			if _, err := Apply(context.Background(), testEnv(sys, fdb), s); !isRefusal(err, CodeLoginNotReadOnly) {
				t.Errorf("%s (linked %v): apply: %v", name, linked, err)
			}
			if after, _ := os.ReadFile(filepath.Join(sys.dir, configFile)); !bytes.Equal(before, after) {
				t.Errorf("%s (linked %v): config.yaml was written", name, linked)
			}
			if fdb.procsMade || fdb.loginCalls != 0 {
				t.Errorf("%s (linked %v): something was made in the database", name, linked)
			}
		}
	}
}

// A login of the connector's own is not this proof's: leastPrivilege makes the login, skipProcedures or not.
func TestApply_LeastPrivilegeAsksNoReaderProof(t *testing.T) {
	sys, fdb, orders := handInstallBox(t)
	s := handInstallSpec(orders)
	s.DB.SkipProcedures = true
	if _, err := Apply(context.Background(), testEnv(sys, fdb), s); err != nil {
		t.Fatal(err)
	}
	if fdb.readerAsked != 0 {
		t.Errorf("the proof ran %d times for a login of the connector's own", fdb.readerAsked)
	}
}

// verify's db.reader proves the configured login again; mode none and reader together are refused.
func TestVerify_Reader(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	vr, err := Verify(context.Background(), testEnv(sys, fdb), VerifyInput{DB: &VerifyDB{Reader: true}})
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := check(vr, "reader"); !ok || !c.OK {
		t.Errorf("reader check = %+v (found %v)", c, ok)
	}
	if c, _ := check(vr, "database"); !c.OK {
		t.Errorf("db.reader turned the database check off: %+v", c)
	}
	fdb.readerFindings = []string{"database permission INSERT"}
	vr, _ = Verify(context.Background(), testEnv(sys, fdb), VerifyInput{DB: &VerifyDB{Reader: true}})
	if c, _ := check(vr, "reader"); c.OK || vr.OK {
		t.Errorf("a login that writes passed: %+v", c)
	}
	fdb.readerFindings, fdb.readerErr = nil, errors.New("sqlserver://sa:"+testSaPass+"@x: denied")
	vr, _ = Verify(context.Background(), testEnv(sys, fdb), VerifyInput{DB: &VerifyDB{Reader: true}})
	if c, _ := check(vr, "reader"); c.OK || strings.Contains(c.Detail, testSaPass) {
		t.Errorf("an unread proof: %+v", c)
	}
	if vr, _ := Verify(context.Background(), testEnv(sys, fdb), VerifyInput{}); func() bool { _, ok := check(vr, "reader"); return ok }() {
		t.Error("verify without db.reader asked the proof")
	}
	for _, in := range []VerifyDB{{Mode: DBModeNone, Reader: true}, {Mode: "off", Reader: true}} {
		if _, err := Verify(context.Background(), testEnv(sys, fdb), VerifyInput{DB: &in}); !isRefusal(err, CodeSpecInvalid) {
			t.Errorf("db %+v: %v", in, err)
		}
	}
}

func isRefusal(err error, code string) bool {
	var r *Refusal
	return errors.As(err, &r) && r.Code == code
}
