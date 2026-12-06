package queries

import (
	"errors"

	mssql "github.com/microsoft/go-mssqldb"
)

// The classes of a failed saved query (digi-mcp G-290): the closed set of codes GET /api/sqlqueries/{name} puts in
// its DB_ERROR's details.sql_error, so a caller can tell "the table does not exist" from "a value did not convert"
// without the driver's text. A class is chosen from SQL Server's error NUMBER only, never its message: the message can
// quote a row's value ("Conversion failed when converting the varchar value '0501234567' to data type int.") or a name
// the caller wrote, and the error envelope never carries driver text (internal/api/respond).
//
// erp-manager's helper H6 passes the class on as its probe's run_failed reason when it is on its own copy of this list
// (SqlProbe::SQL_ERRORS); digi-mcp holds the same names in erpm.ProbeReasons. Add a class in all three, never rename one.
const (
	SQLErrorObjectNotFound     = "object_not_found"
	SQLErrorColumnNotFound     = "column_not_found"
	SQLErrorColumnAmbiguous    = "column_ambiguous"
	SQLErrorIdentifierNotBound = "identifier_not_bound"
	SQLErrorSyntax             = "syntax_error"
	SQLErrorPermissionDenied   = "permission_denied"
	SQLErrorConversionFailed   = "conversion_failed"
	SQLErrorArithmetic         = "arithmetic_error"
	// SQLErrorOther is an SQL Server error whose number is classed here as none of the above (a lock timeout, a
	// deadlock, a constraint): the caller learns only that SQL Server failed the query.
	SQLErrorOther = "other"
)

// sqlErrorClasses maps SQL Server's error numbers to their class.
var sqlErrorClasses = map[int32]string{
	208:  SQLErrorObjectNotFound,     // Invalid object name '%s'.
	207:  SQLErrorColumnNotFound,     // Invalid column name '%s'.
	209:  SQLErrorColumnAmbiguous,    // Ambiguous column name '%s'.
	4104: SQLErrorIdentifierNotBound, // The multi-part identifier "%s" could not be bound.
	102:  SQLErrorSyntax,             // Incorrect syntax near '%s'.
	156:  SQLErrorSyntax,             // Incorrect syntax near the keyword '%s'.
	170:  SQLErrorSyntax,             // Line %d: Incorrect syntax near '%s'.
	229:  SQLErrorPermissionDenied,   // The %s permission was denied on the object '%s' …
	230:  SQLErrorPermissionDenied,   // The %s permission was denied on the column '%s' …
	245:  SQLErrorConversionFailed,   // Conversion failed when converting the %s value '%s' to data type %s.
	241:  SQLErrorConversionFailed,   // Conversion failed when converting date and/or time from character string.
	8114: SQLErrorConversionFailed,   // Error converting data type %s to %s.
	220:  SQLErrorArithmetic,         // Arithmetic overflow error for data type %s, value = %d.
	8115: SQLErrorArithmetic,         // Arithmetic overflow error converting %s to data type %s.
	8134: SQLErrorArithmetic,         // Divide by zero error encountered.
}

// SQLErrorClass is the class of the SQL Server error err holds, or "" when it holds none (a driver, network or context
// error: the caller gets no class at all). SQL Server sends a batch's errors first to last, and the driver's
// mssql.Error describes the LAST one in its own fields — often a consequence of the first, as a describe's 11501 ("The
// batch could not be analyzed because of compile errors.") follows its 208 — so the first error of the chain (All)
// whose number is classed wins; a chain with none classed is SQLErrorOther.
func SQLErrorClass(err error) string {
	var me mssql.Error
	if !errors.As(err, &me) {
		return ""
	}
	chain := me.All
	if len(chain) == 0 {
		chain = []mssql.Error{me}
	}
	for _, e := range chain {
		if class, ok := sqlErrorClasses[e.Number]; ok {
			return class
		}
	}
	return SQLErrorOther
}
