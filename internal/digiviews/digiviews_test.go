package digiviews

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/mssqltest"
)

// sample stands for a release's catalog: the views themselves come with TE.23.
var sample = Catalog{Version: "1.0.0", Views: []View{
	{"accounts", "CREATE VIEW digi.accounts AS\nSELECT AccountKey, FullName FROM dbo.Accounts"},
	{"items", "CREATE VIEW digi.items AS\nSELECT ItemKey, ItemName FROM dbo.Items"},
}}

const reads = "GRANT SELECT TO {user}"

func run(t *testing.T, db *sql.DB, statements ...string) {
	t.Helper()
	for _, q := range statements {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.90s: %v", q, err)
		}
	}
}

// left is everything apply could leave behind.
func left(t *testing.T, d *mssqltest.DB) []string {
	t.Helper()
	got, err := names(context.Background(), d.DB, `SELECT N'schema ' + name COLLATE DATABASE_DEFAULT FROM sys.schemas WHERE name LIKE N'digi%' AND name NOT LIKE N'digi_login%'
		UNION ALL SELECT N'user ' + name COLLATE DATABASE_DEFAULT FROM sys.database_principals WHERE name = N'digi_reader'
		UNION ALL SELECT N'view ' + name COLLATE DATABASE_DEFAULT FROM sys.views WHERE is_ms_shipped = 0 AND schema_id <> SCHEMA_ID(N'dbo')
		UNION ALL SELECT N'property ' + name COLLATE DATABASE_DEFAULT FROM sys.extended_properties WHERE name = N'digi_views'
		UNION ALL SELECT N'grant ' + permission_name COLLATE DATABASE_DEFAULT FROM sys.database_permissions
			WHERE class IN (3, 4) AND permission_name IN (N'IMPERSONATE', N'VIEW DEFINITION', N'SELECT')`)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func applied(t *testing.T) (*mssqltest.DB, string, *sql.DB) {
	t.Helper()
	d := mssqltest.New(t)
	user, own := d.Login(reads)
	connector, err := ReadConnector(context.Background(), own)
	if err != nil {
		t.Fatal(err)
	}
	if connector != (Connector{User: user}) {
		t.Fatalf("the connector's login reads as %+v", connector)
	}
	if _, err := Apply(context.Background(), d.DB, sample, connector); err != nil {
		t.Fatal(err)
	}
	return d, user, own
}

func verify(t *testing.T, own *sql.DB, c Catalog) []string {
	t.Helper()
	findings, err := Verify(context.Background(), own, c)
	if err != nil {
		t.Fatal(err)
	}
	return findings
}

func TestApplyVerifyRemove(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, user, own := applied(t)
	if f := verify(t, own, sample); len(f) != 0 {
		t.Fatalf("after apply: %q", f)
	}
	// Verify became the reader: the pool must not hand that connection to anyone.
	for range 5 {
		var name string
		if err := own.QueryRow("SELECT USER_NAME()").Scan(&name); err != nil || name != user {
			t.Fatalf("the pool's connection is %q (%v)", name, err)
		}
	}

	// A newer version replaces the older one, its dropped view included.
	next := Catalog{Version: "1.1.0", Views: []View{sample.Views[0], {"lists", "CREATE VIEW digi.lists AS SELECT PriceListID FROM dbo.PriceListNames"}}}
	if f := verify(t, own, next); len(f) != 1 || !strings.Contains(f[0], `version "1.0.0"`) {
		t.Fatalf("an old version: %q", f)
	}
	before, err := Apply(ctx, d.DB, next, Connector{User: user})
	if err != nil || before != "1.0.0" {
		t.Fatalf("the upgrade: before %q, %v", before, err)
	}
	if f := verify(t, own, next); len(f) != 0 {
		t.Fatalf("after the upgrade: %q", f)
	}

	if any, err := Remove(ctx, d.DB); err != nil || !any {
		t.Fatalf("remove: %v, %v", any, err)
	}
	if l := left(t, d); len(l) != 0 {
		t.Fatalf("remove left %q", l)
	}
	if any, err := Remove(ctx, d.DB); err != nil || any {
		t.Fatalf("a second remove: %v, %v", any, err)
	}
	if f := verify(t, own, next); len(f) != 1 {
		t.Fatalf("after remove: %q", f)
	}
}

func TestPlanIsWhatApplyRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := mssqltest.New(t)
	user, own := d.Login(reads)
	plan, err := Plan(ctx, own, sample, Connector{User: user})
	if err != nil {
		t.Fatal(err)
	}
	if l := left(t, d); len(l) != 0 {
		t.Fatalf("plan wrote %q", l)
	}
	run(t, d.DB, plan...)
	if f := verify(t, own, sample); len(f) != 0 {
		t.Fatalf("the plan run by hand: %q", f)
	}
	// Over an installation the connector's own login sees all there is to take away.
	if plan, err = Plan(ctx, own, sample, Connector{User: user}); err != nil {
		t.Fatal(err)
	}
	run(t, d.DB, plan...)
	if f := verify(t, own, sample); len(f) != 0 {
		t.Fatalf("the second plan run by hand: %q", f)
	}
}

func TestOnlyAnOwnerApplies(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := mssqltest.New(t)
	user, own := d.Login(reads)
	_, named := d.Login(reads, "GRANT CREATE SCHEMA TO {user}", "GRANT ALTER ANY USER TO {user}", "GRANT CREATE VIEW TO {user}")
	ownerUser, owner := d.Login("ALTER ROLE db_owner ADD MEMBER {user}")
	for name, pool := range map[string]*sql.DB{"the connector's own login": own, "a login with the separate rights": named} {
		if _, err := Apply(ctx, pool, sample, Connector{User: user}); !errors.Is(err, ErrNotOwner) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := Remove(ctx, pool); !errors.Is(err, ErrNotOwner) {
			t.Errorf("%s removes: %v", name, err)
		}
	}
	if l := left(t, d); len(l) != 0 {
		t.Fatalf("a refused apply left %q", l)
	}
	if _, err := Apply(ctx, owner, sample, Connector{User: user}); err != nil {
		t.Fatalf("db_owner: %v", err)
	}
	if f := verify(t, own, sample); len(f) != 0 {
		t.Fatalf("applied by db_owner: %q", f)
	}
	// Digi never reads through a login that owns the database.
	c, err := ReadConnector(ctx, owner)
	if err != nil || !c.Owner || c.User != ownerUser {
		t.Fatalf("the owner reads as %+v, %v", c, err)
	}
	if _, err := Apply(ctx, d.DB, sample, c); err == nil {
		t.Error("the views were given to an owner")
	}
	if f := verify(t, owner, sample); len(f) != 1 || !strings.Contains(f[0], "owns the database") {
		t.Errorf("verify as an owner: %q", f)
	}
	if _, err := Remove(ctx, owner); err != nil {
		t.Errorf("db_owner removes: %v", err)
	}
}

func TestAFailedApplyChangesNothing(t *testing.T) {
	t.Parallel()
	d, user, own := applied(t)
	broken := Catalog{Version: "2.0.0", Views: []View{sample.Views[0], {"bad", "CREATE VIEW digi.bad AS SELECT x FROM dbo.NoSuchTable"}}}
	if _, err := Apply(context.Background(), d.DB, broken, Connector{User: user}); err == nil {
		t.Fatal("a view of no table was applied")
	}
	if f := verify(t, own, sample); len(f) != 0 {
		t.Fatalf("the version before is not whole: %q", f)
	}
}

func TestNothingForeignIsTouched(t *testing.T) {
	ctx := context.Background()
	for name, setup := range map[string]string{
		"a schema":  "CREATE SCHEMA digi",
		"a user":    "CREATE USER digi_reader WITHOUT LOGIN",
		"an object": "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := mssqltest.New(t)
			user, own := d.Login(reads)
			if setup == "" {
				if _, err := Apply(ctx, d.DB, sample, Connector{User: user}); err != nil {
					t.Fatal(err)
				}
				setup = "CREATE TABLE digi.theirs (id int)"
			}
			run(t, d.DB, setup)
			before := left(t, d)
			var foreign *ForeignError
			if _, err := Apply(ctx, d.DB, sample, Connector{User: user}); !errors.As(err, &foreign) {
				t.Errorf("apply: %v", err)
			}
			if _, err := Remove(ctx, d.DB); !errors.As(err, &foreign) {
				t.Errorf("remove: %v", err)
			}
			// The server does not show the connector's login a user it has no right on: apply is what finds that one.
			if _, err := Plan(ctx, own, sample, Connector{User: user}); errors.As(err, &foreign) == (name == "a user") {
				t.Errorf("plan: %v", err)
			}
			if after := left(t, d); !slices.Equal(before, after) {
				t.Errorf("before %q, after %q", before, after)
			}
		})
	}
}

// Each case is one thing that goes wrong after an apply, and what verify says of it.
func TestVerifyFinds(t *testing.T) {
	for name, c := range map[string]struct{ do, want string }{
		"no IMPERSONATE":     {"REVOKE IMPERSONATE ON USER::digi_reader FROM {user}", "cannot become digi_reader"},
		"a changed view":     {"ALTER VIEW digi.items AS SELECT ItemKey, ItemName, Price FROM dbo.Items", "items is not the one"},
		"a missing view":     {"DROP VIEW digi.items", "items is missing"},
		"an extra view":      {"CREATE VIEW digi.more AS SELECT ID FROM dbo.Stock", "holds more"},
		"a grant on a table": {"GRANT SELECT ON dbo.Stock TO digi_reader", "right on the object dbo.Stock"},
		"a column's grant":   {"GRANT SELECT ON dbo.Stock (DocNumber) TO digi_reader", "right on the object dbo.Stock"},
		"a role":             {"ALTER ROLE db_datareader ADD MEMBER digi_reader", "in the whole database, SELECT"},
		"a database right":   {"GRANT CREATE TABLE TO digi_reader", "CREATE TABLE"},
		"a schema right":     {"GRANT INSERT ON SCHEMA::digi TO digi_reader", "in the schema, INSERT"},
		"no SELECT":          {"REVOKE SELECT ON SCHEMA::digi FROM digi_reader", "items cannot be read"},
		"another owner":      {"ALTER AUTHORIZATION ON SCHEMA::digi TO digi_reader", "in the schema, CONTROL"},
		"a lost column":      {"ALTER TABLE dbo.Items DROP COLUMN ItemName", "items cannot be read"},
		"TRUSTWORTHY":        {"DECLARE @q nvarchar(200) = N'ALTER DATABASE ' + DB_NAME() + N' SET TRUSTWORTHY ON'; EXEC (@q)", "TRUSTWORTHY"},
		"the user is gone":   {"REVOKE IMPERSONATE ON USER::digi_reader FROM {user}; DROP USER digi_reader", "cannot become digi_reader"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, user, own := applied(t)
			run(t, d.DB, strings.ReplaceAll(c.do, "{user}", user))
			f := verify(t, own, sample)
			if !slices.ContainsFunc(f, func(s string) bool { return strings.Contains(s, c.want) }) {
				t.Errorf("findings %q, want one with %q", f, c.want)
			}
		})
	}
}

func TestACatalogIsCheckedBeforeTheDatabase(t *testing.T) {
	good := View{"a", "CREATE VIEW digi.a AS SELECT 1 x"}
	for name, c := range map[string]Catalog{
		"no version":     {Views: []View{good}},
		"a quote":        {Version: "1.0.0'", Views: []View{good}},
		"twice":          {Version: "1.0.0", Views: []View{good, good}},
		"a bad name":     {Version: "1.0.0", Views: []View{{"a]b", "CREATE VIEW digi.a]b AS SELECT 1 x"}}},
		"another's text": {Version: "1.0.0", Views: []View{{"b", good.SQL}}},
	} {
		if c.Check() == nil {
			t.Errorf("%s passes", name)
		}
		if _, err := Apply(context.Background(), nil, c, Connector{User: "u"}); err == nil {
			t.Errorf("%s is applied", name)
		}
	}
	if err := sample.Check(); err != nil {
		t.Error(err)
	}
	if err := (Catalog{}).Check(); !errors.Is(err, ErrNoViews) {
		t.Errorf("an empty catalog: %v", err)
	}
	// What this release ships is either nothing or installable.
	if err := Shipped.Check(); err != nil && !errors.Is(err, ErrNoViews) {
		t.Error(err)
	}
}
