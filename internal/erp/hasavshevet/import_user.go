package hasavshevet

import (
	"context"
	"database/sql"
	"fmt"
)

// The Hashavshevet user a Masofon profile names (digi-brain
// erp/hashavshevet/masofon-profile.md). A run takes the profile's argument 8
// as a LoginName and refuses the whole file unless
//   - Users.hds GetUserID_Param finds it: [LOGINNAME] = login AND [USSCREAT] =
//     CompanyDefenitions.USSSORT ("ERROR קוד עובד לא קיים"), and
//   - CanImportData_Param: GeneralPermissions.DataImport + Users.Supervisor > 0
//     for its UseFID ("DataImport + Supervisor from GeneralPermissions,users":
//     Supervisor is Users' column — Users.hds reads [Users]Supervisor; GeneralPermissions has none) ("ERROR לעובד אין הרשאות לייבא נתונים").
// The password is never used by a run, so it is never asked for here.

// Import-user verdicts.
const (
	ImportUserOK        = "ok"
	ImportUserNotFound  = "not_found" // no Users row with that LoginName
	ImportUserRefused   = "refused"   // found, but a run would refuse it (Reasons)
	ImportUserUnchecked = "unchecked" // the database could not be asked (Detail)
	ImportUserInvalid   = "invalid"   // the login cannot be a profile's user (Detail)
)

// ImportUser is what the company database says about one login.
type ImportUser struct {
	Login  string `json:"login"`
	Result string `json:"result"`
	Detail string `json:"detail,omitempty"`
	// UseFID is the user's id (what Masofon2's screen shows; never what the profile carries).
	UseFID  int64 `json:"useFid,omitempty"`
	Matches int   `json:"matches"` // Users rows with that LoginName
	// Active is Users.NotActive = 0, reported only: no import script reads
	// NotActive, and Users.hds itself sets it to 1 on users it migrates
	// ("SET Users.usscreat = 1, Users.NotActive = 1 WHERE usscreat IS NULL"),
	// so 1 is common on users a run accepts.
	Active       bool     `json:"active"`
	SameUserKind bool     `json:"sameUserKind"` // UsSCreat = CompanyDefenitions.UssSort
	CanImport    bool     `json:"canImport"`    // DataImport + Supervisor > 0
	Reasons      []string `json:"reasons,omitempty"`
}

// importUserRow is one Users row with that login, its permissions and the
// company's UssSort.
type importUserRow struct {
	UseFID     int64
	NotActive  int64
	UsSCreat   int64
	UssSort    int64
	DataImport int64
	Supervisor int64
}

type importUserReader interface {
	importUserRows(ctx context.Context, login string) ([]importUserRow, error)
}

// maxImportUserRows bounds the read: two rows already make the login ambiguous.
const maxImportUserRows = 5

// SQLImportUsers reads dbName (which must have passed IsSafeDBName) with conn.
func SQLImportUsers(conn *sql.DB, dbName string) importUserReader {
	return sqlImportUsers{db: conn, dbName: dbName}
}

type sqlImportUsers struct {
	db     *sql.DB
	dbName string
}

func (r sqlImportUsers) importUserRows(ctx context.Context, login string) ([]importUserRow, error) {
	q := importUsersQuery(r.dbName)
	rows, err := r.db.QueryContext(ctx, q, sql.Named("login", login))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []importUserRow
	for rows.Next() {
		var u importUserRow
		if err := rows.Scan(&u.UseFID, &u.NotActive, &u.UsSCreat, &u.UssSort, &u.DataImport, &u.Supervisor); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// importUsersQuery reads one login's Users rows with the company's UssSort and
// the user's DataImport. Supervisor is Users' own column (GeneralPermissions
// has none: naming it there fails the whole read). Each column is cast on its
// own: nothing relies on its exact type.
func importUsersQuery(dbName string) string {
	return fmt.Sprintf(`SELECT TOP (%d) CAST(u.UseFID AS bigint),
  CAST(ISNULL(u.NotActive, 0) AS bigint), CAST(ISNULL(u.UsSCreat, 0) AS bigint),
  CAST(ISNULL(cd.UssSort, 0) AS bigint),
  CAST(ISNULL(gp.DataImport, 0) AS bigint), CAST(ISNULL(u.Supervisor, 0) AS bigint)
FROM [%s].[dbo].[Users] u
OUTER APPLY (SELECT TOP (1) UssSort FROM [%s].[dbo].[CompanyDefenitions]) cd
LEFT JOIN [%s].[dbo].[GeneralPermissions] gp ON gp.UseFID = u.UseFID
WHERE u.LoginName = @login
ORDER BY u.UseFID`, maxImportUserRows, dbName, dbName, dbName)
}

// CheckImportUser judges login as a profile's user. A read error is
// "unchecked" with a fixed detail (a driver's text is never echoed) and
// returned for the caller's log.
func CheckImportUser(ctx context.Context, r importUserReader, login string) (ImportUser, error) {
	out := ImportUser{Login: login}
	if err := ValidImportLogin(login); err != nil {
		out.Result, out.Detail = ImportUserInvalid, err.Error()
		return out, nil
	}
	rows, err := r.importUserRows(ctx, login)
	if err != nil {
		out.Result, out.Detail = ImportUserUnchecked, "the company database's Users could not be read with this box's login"
		return out, err
	}
	return judgeImportUser(out, rows), nil
}

func judgeImportUser(out ImportUser, rows []importUserRow) ImportUser {
	out.Matches = len(rows)
	if len(rows) == 0 {
		out.Result = ImportUserNotFound
		out.Reasons = []string{"no Users row has this LoginName: a run would refuse the file (קוד עובד לא קיים)"}
		return out
	}
	u := rows[0]
	out.UseFID = u.UseFID
	out.Active = u.NotActive == 0
	out.SameUserKind = u.UsSCreat == u.UssSort
	out.CanImport = u.DataImport+u.Supervisor > 0
	if len(rows) > 1 {
		out.Reasons = append(out.Reasons, fmt.Sprintf("%d Users rows share this LoginName: which one a run takes is Hashavshevet's", len(rows)))
	}
	if !out.SameUserKind {
		out.Reasons = append(out.Reasons, fmt.Sprintf("UsSCreat %d differs from CompanyDefenitions.UssSort %d: a run would not find the user (קוד עובד לא קיים)", u.UsSCreat, u.UssSort))
	}
	if !out.CanImport {
		out.Reasons = append(out.Reasons, "neither GeneralPermissions.DataImport nor Users.Supervisor is set: a run would refuse the file (לעובד אין הרשאות לייבא נתונים)")
	}
	out.Result = ImportUserOK
	if len(out.Reasons) > 0 {
		out.Result = ImportUserRefused
	}
	return out
}
