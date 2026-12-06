package queries

import (
	"context"
	"errors"
	"fmt"
	"testing"

	mssql "github.com/microsoft/go-mssqldb"
)

// chain is an error as the driver builds one: its own fields describe the last error, All every error first to last.
func chain(numbers ...int32) mssql.Error {
	all := make([]mssql.Error, len(numbers))
	for i, n := range numbers {
		all[i] = mssql.Error{Number: n, Class: 16, Message: fmt.Sprintf("message %d quoting '0501234567'", n)}
	}
	last := all[len(all)-1]
	last.All = all
	return last
}

func TestSQLErrorClass_EveryClassedNumber(t *testing.T) {
	for number, want := range map[int32]string{
		208: "object_not_found", 207: "column_not_found", 209: "column_ambiguous", 4104: "identifier_not_bound",
		102: "syntax_error", 156: "syntax_error", 170: "syntax_error",
		229: "permission_denied", 230: "permission_denied",
		245: "conversion_failed", 241: "conversion_failed", 8114: "conversion_failed",
		220: "arithmetic_error", 8115: "arithmetic_error", 8134: "arithmetic_error",
	} {
		if got := SQLErrorClass(chain(number)); got != want {
			t.Errorf("error %d: %q, want %q", number, got, want)
		}
	}
	if len(sqlErrorClasses) != 15 {
		t.Fatalf("%d numbers are classed; the test names 15", len(sqlErrorClasses))
	}
}

// The driver's own fields describe the LAST error; the class is the first classed one of the chain, so a describe's
// 208 followed by 11501 is still object_not_found.
func TestSQLErrorClass_FirstClassedErrorOfTheChainWins(t *testing.T) {
	cases := map[string]struct {
		err  error
		want string
	}{
		"208 then a describe's 11501":       {chain(208, 11501), "object_not_found"},
		"207 then 8180 (not prepared)":      {chain(207, 8180), "column_not_found"},
		"an unclassed one, then 4104":       {chain(50000, 4104), "identifier_not_bound"},
		"4104 then 207":                     {chain(4104, 207), "identifier_not_bound"},
		"a deadlock":                        {chain(1205), "other"},
		"a lock timeout, then 3621":         {chain(1222, 3621), "other"},
		"no All (built by hand)":            {mssql.Error{Number: 208, Message: "Invalid object name 'u0501234567'."}, "object_not_found"},
		"no All, an unclassed number":       {mssql.Error{Number: 2627}, "other"},
		"wrapped":                           {fmt.Errorf("run: %w", chain(245)), "conversion_failed"},
		"not SQL Server's: a plain error":   {errors.New("Invalid object name 'ExtraNotesNames'"), ""},
		"not SQL Server's: a context error": {context.DeadlineExceeded, ""},
		"no error":                          {nil, ""},
	}
	for name, c := range cases {
		if got := SQLErrorClass(c.err); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
