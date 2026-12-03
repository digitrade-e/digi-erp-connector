package hasavshevet

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeImportUsers struct {
	rows  []importUserRow
	err   error
	asked []string
}

func (f *fakeImportUsers) importUserRows(_ context.Context, login string) ([]importUserRow, error) {
	f.asked = append(f.asked, login)
	return f.rows, f.err
}

func TestCheckImportUser(t *testing.T) {
	good := importUserRow{UseFID: 59, UsSCreat: 1, UssSort: 1, DataImport: 1}
	for name, c := range map[string]struct {
		rows   []importUserRow
		result string
		reason string
	}{
		"ok":               {[]importUserRow{good}, ImportUserOK, ""},
		"ok as supervisor": {[]importUserRow{{UseFID: 3, UsSCreat: 2, UssSort: 2, Supervisor: 1}}, ImportUserOK, ""},
		"not found":        {nil, ImportUserNotFound, "קוד עובד לא קיים"},
		"other user kind":  {[]importUserRow{{UseFID: 59, UsSCreat: 5, UssSort: 1, DataImport: 1}}, ImportUserRefused, "UsSCreat 5"},
		"no permission":    {[]importUserRow{{UseFID: 59, UsSCreat: 1, UssSort: 1}}, ImportUserRefused, "לייבא"},
		// NotActive is reported, never refused: no import script reads it (a live box's import user has it set and imports)
		"not active": {[]importUserRow{{UseFID: 59, NotActive: 1, UsSCreat: 1, UssSort: 1, DataImport: 1}}, ImportUserOK, ""},
		"ambiguous":  {[]importUserRow{good, {UseFID: 60, UsSCreat: 1, UssSort: 1, DataImport: 1}}, ImportUserRefused, "2 Users rows"},
	} {
		f := &fakeImportUsers{rows: c.rows}
		got, err := CheckImportUser(context.Background(), f, "משתמש")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.Result != c.result {
			t.Errorf("%s: result %s, want %s (%+v)", name, got.Result, c.result, got)
		}
		if c.reason != "" && !strings.Contains(strings.Join(got.Reasons, "|"), c.reason) {
			t.Errorf("%s: reasons %q lack %q", name, got.Reasons, c.reason)
		}
		if len(f.asked) != 1 || f.asked[0] != "משתמש" {
			t.Errorf("%s: asked %q", name, f.asked)
		}
	}
	ok, _ := CheckImportUser(context.Background(), &fakeImportUsers{rows: []importUserRow{good}}, "wms")
	if ok.UseFID != 59 || !ok.Active || !ok.SameUserKind || !ok.CanImport || ok.Matches != 1 {
		t.Fatalf("ok %+v", ok)
	}
}

func TestCheckImportUser_InvalidLoginIsNotAsked(t *testing.T) {
	// A UseFID typed where the login goes is a valid login text; a dash is not.
	f := &fakeImportUsers{}
	got, err := CheckImportUser(context.Background(), f, "a-b")
	if err != nil || got.Result != ImportUserInvalid || len(f.asked) != 0 {
		t.Fatalf("got %+v err %v asked %q", got, err, f.asked)
	}
}

func TestCheckImportUser_ReadErrorIsUncheckedWithoutTheDriverText(t *testing.T) {
	f := &fakeImportUsers{err: errors.New("login failed for sqlserver://u:secret@h")}
	got, err := CheckImportUser(context.Background(), f, "wms")
	if err == nil || got.Result != ImportUserUnchecked || strings.Contains(got.Detail, "secret") {
		t.Fatalf("got %+v err %v", got, err)
	}
}

// Supervisor is Users' column: GeneralPermissions has none, and naming it there
// failed every read on a live box (2026-12-01, "the company database's Users
// could not be read"). Users.hds reads [Users]Supervisor and
// [GENERALPERMISSIONS]DataImport.
func TestImportUsersQuery_ColumnsFromTheirTables(t *testing.T) {
	q := importUsersQuery("groopy_new")
	for _, want := range []string{"u.Supervisor", "gp.DataImport", "u.NotActive", "u.UsSCreat", "cd.UssSort", "u.LoginName = @login", "[groopy_new].[dbo].[Users]"} {
		if !strings.Contains(q, want) {
			t.Errorf("the query lacks %s:\n%s", want, q)
		}
	}
	if strings.Contains(q, "gp.Supervisor") {
		t.Errorf("the query reads Supervisor from GeneralPermissions:\n%s", q)
	}
}
