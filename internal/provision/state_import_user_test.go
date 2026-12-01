package provision

import (
	"context"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/erp/hasavshevet"
)

// state {importUser} asks the company database this box reads about one login, and only when asked.
func TestStateImportUserAsksTheCompanyDatabase(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	fdb.importUsers = map[string]hasavshevet.ImportUser{
		"דיגיטרייד": {Result: hasavshevet.ImportUserOK, UseFID: 59, Matches: 1, Active: true, SameUserKind: true, CanImport: true},
	}
	st, err := State(context.Background(), testEnv(sys, fdb), StateInput{ImportUser: "דיגיטרייד"})
	if err != nil {
		t.Fatal(err)
	}
	u := st.ImportUser
	if u == nil || u.Result != hasavshevet.ImportUserOK || u.UseFID != 59 || u.Database != "erp_db" {
		t.Fatalf("importUser %+v", u)
	}
	if len(fdb.userAsked) != 1 || fdb.userAsked[0] != "erp_db|דיגיטרייד" {
		t.Fatalf("asked %v", fdb.userAsked)
	}

	// The id typed where the login goes: a login nobody has.
	st, _ = State(context.Background(), testEnv(sys, fdb), StateInput{ImportUser: "59"})
	if st.ImportUser == nil || st.ImportUser.Result != hasavshevet.ImportUserNotFound {
		t.Fatalf("an id as login: %+v", st.ImportUser)
	}

	st, _ = State(context.Background(), testEnv(sys, fdb), StateInput{})
	if st.ImportUser != nil || len(fdb.userAsked) != 2 {
		t.Fatalf("unasked: %+v, asked %v", st.ImportUser, fdb.userAsked)
	}
}

// A login a profile cannot carry is invalid without asking the database.
func TestStateImportUserInvalidLogin(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	st, err := State(context.Background(), testEnv(sys, fdb), StateInput{ImportUser: "a-b"})
	if err != nil || st.ImportUser == nil || st.ImportUser.Result != hasavshevet.ImportUserInvalid || len(fdb.userAsked) != 0 {
		t.Fatalf("got %+v, %v, asked %v", st.ImportUser, err, fdb.userAsked)
	}
}

// The box cannot open its database: unchecked, and the driver's error (DSN and password) is never echoed.
func TestStateImportUserUnchecked(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	fdb.saPass = "another"
	st, err := State(context.Background(), testEnv(sys, fdb), StateInput{ImportUser: "wms"})
	if err != nil || st.ImportUser == nil || st.ImportUser.Result != hasavshevet.ImportUserUnchecked {
		t.Fatalf("got %+v, %v", st.ImportUser, err)
	}
	if d := st.ImportUser.Detail; d != "the database cannot be opened with this box's login" {
		t.Fatalf("detail %q", d)
	}
}
