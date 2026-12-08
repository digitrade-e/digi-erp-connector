package hasavshevet

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// The company's document codes (digi-mcp G-291; digi-brain
// erp/hashavshevet/database.md § Documents). IMOVEIN line 4 is a
// Hashavshevet-6 code, which the importer translates per company through
// DocumentsDefV6 (Version6Code → ID, the company's DocumentsDef.DocumentID):
// the same code is another document in another company, and a code the
// company does not map refuses every line (Stock.015). A code that exists but
// names another kind of document imports with no error at all — a quote sent
// as a purchase invoice. The read below is what tells them apart before the
// first order: each code, the document type it becomes and that type's kind
// flags. Configuration only: no document, no account, no person.
//
// The type a code becomes is not always DocumentsDefV6.ID. The vendor's import
// script (MLAYIN.HDS ConvertDocumentId; digi-brain
// reverse-engineering/hashavshevet/hds/MLAYIN.txt:7588) reads
// DocumentsDefV6.AgentDocComrade too: when the run issues its documents
// (import type -6; a -118 run leaves drafts and does not convert) and the
// value is above 0, the document is created as THAT type; and -1 marks the
// code not importable ("this document type cannot be imported"). So each code
// answers its comrade as well.

// MaxDocumentCodes bounds the read: a company has about 150 codes.
const MaxDocumentCodes = 500

// maxDocumentName bounds a name shown (runes): Hashavshevet's own are short.
const maxDocumentName = 60

// DocumentCode is one Hashavshevet-6 code of the company and the document type
// it becomes.
type DocumentCode struct {
	// Version6Code is the code as IMOVEIN line 4 carries it: digits only.
	Version6Code string `json:"version6Code"`
	Version6Name string `json:"version6Name"`
	// ID is DocumentsDefV6.ID: the company's document type (Stock.DocumentID
	// of a document imported with this code).
	ID int64 `json:"id"`
	// Defined is whether DocumentsDef has that type; false leaves the name
	// and the flags below empty.
	Defined bool   `json:"defined"`
	DocName string `json:"docName"`
	// ForseenOrder: -1 a customer order, +1 a purchase order, 0 not an order.
	ForseenOrder int64 `json:"forseenOrder"`
	// StockUpdate: +1 stock in, -1 stock out, 0 no stock effect.
	StockUpdate int64 `json:"stockUpdate"`
	// StockInOut is the direction: 1 out (toward the customer), 0 in. On a
	// type with no stock effect (an order, a quote) that is the side: 1 the
	// customer's, 0 the supplier's. A sales return is 0: its goods come in.
	StockInOut int64 `json:"stockInOut"`
	// SalesDoc: 1 a sales document, 0 a purchase one — the side, whatever the
	// direction.
	SalesDoc int64 `json:"salesDoc"`
	// UpdatFJurnal: not 0 when issuing the document writes the journal.
	UpdatFJurnal int64 `json:"updatFJurnal"`
	// FixNumerator: 1 when issuing gives the document the type's own next
	// number (ours then stays in Reference only).
	FixNumerator int64 `json:"fixNumerator"`
	// AgentDocComrade is DocumentsDefV6.AgentDocComrade as the importer reads
	// it: 0 none; -1 the importer refuses a document with this code (not
	// importable); above 0 the document type an import that issues its
	// documents creates instead of ID (an import that leaves drafts keeps ID).
	// Any other value is none to the importer, and answers 0.
	AgentDocComrade int64 `json:"agentDocComrade"`
	// Comrade is that type, present only when AgentDocComrade is above 0.
	Comrade *DocumentType `json:"comrade,omitempty"`
}

// DocumentType is a company's document type as DocumentsDef has it: a code's
// comrade. The fields are DocumentCode's own, with the same meaning.
type DocumentType struct {
	// Defined is whether DocumentsDef has the type; false leaves the name and
	// the flags empty.
	Defined      bool   `json:"defined"`
	DocName      string `json:"docName"`
	ForseenOrder int64  `json:"forseenOrder"`
	StockUpdate  int64  `json:"stockUpdate"`
	StockInOut   int64  `json:"stockInOut"`
	SalesDoc     int64  `json:"salesDoc"`
	UpdatFJurnal int64  `json:"updatFJurnal"`
	FixNumerator int64  `json:"fixNumerator"`
}

// DocumentCodes is the company's code table as read.
type DocumentCodes struct {
	// Codes are the digit codes, by code then type; never nil once read.
	Codes []DocumentCode `json:"codes"`
	// Truncated: the table holds more rows than MaxDocumentCodes, so a code
	// missing here is not known to be missing there.
	Truncated bool `json:"truncated,omitempty"`
	// OtherCodes counts the rows left out because their code is not digits:
	// line 4 carries a number, so they are no code an order can name.
	OtherCodes int `json:"otherCodes,omitempty"`
}

// documentCodeRow is one row as the database answers it.
type documentCodeRow struct {
	Version6Code, Version6Name string
	ID                         int64
	Defined                    int64
	DocName                    string
	ForseenOrder, StockUpdate  int64
	StockInOut, SalesDoc       int64
	UpdatFJurnal, FixNumerator int64
	// AgentDocComrade as the table has it, and the DocumentsDef row it names
	// (joined only when it is above 0).
	AgentDocComrade int64
	Comrade         documentTypeRow
}

// documentTypeRow is the comrade's DocumentsDef row as the database answers it.
type documentTypeRow struct {
	Defined                    int64
	DocName                    string
	ForseenOrder, StockUpdate  int64
	StockInOut, SalesDoc       int64
	UpdatFJurnal, FixNumerator int64
}

// scanDest are the row's fields in the query's column order.
func (c *documentCodeRow) scanDest() []any {
	return []any{&c.Version6Code, &c.Version6Name, &c.ID,
		&c.Defined, &c.DocName, &c.ForseenOrder, &c.StockUpdate, &c.StockInOut, &c.SalesDoc, &c.UpdatFJurnal, &c.FixNumerator,
		&c.AgentDocComrade,
		&c.Comrade.Defined, &c.Comrade.DocName, &c.Comrade.ForseenOrder, &c.Comrade.StockUpdate, &c.Comrade.StockInOut,
		&c.Comrade.SalesDoc, &c.Comrade.UpdatFJurnal, &c.Comrade.FixNumerator}
}

type documentCodeReader interface {
	// documentCodeRows returns at most MaxDocumentCodes+1 rows: one more than
	// the cap says the table is larger.
	documentCodeRows(ctx context.Context) ([]documentCodeRow, error)
}

// SQLDocumentCodes reads dbName (which must have passed IsSafeDBName) with conn.
func SQLDocumentCodes(conn *sql.DB, dbName string) documentCodeReader {
	return sqlDocumentCodes{db: conn, dbName: dbName}
}

type sqlDocumentCodes struct {
	db     *sql.DB
	dbName string
}

func (r sqlDocumentCodes) documentCodeRows(ctx context.Context) ([]documentCodeRow, error) {
	rows, err := r.db.QueryContext(ctx, documentCodesQuery(r.dbName))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []documentCodeRow
	for rows.Next() {
		var c documentCodeRow
		if err := rows.Scan(c.scanDest()...); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// documentCodesQuery is the one read: every DocumentsDefV6 row with the
// DocumentsDef type it names and, when its AgentDocComrade is above 0, the
// type that names (the comrade), one row past the cap. LEFT JOINs, so a code
// whose type the company does not define still shows (Defined 0). No
// parameter and no caller's text: dbName is the box's own, IsSafeDBName-
// checked. Each column is cast on its own (nothing relies on its exact type)
// and a NULL reads as empty or 0, as Hashavshevet's own views count it.
func documentCodesQuery(dbName string) string {
	return fmt.Sprintf(`SELECT TOP (%d) ISNULL(CAST(v.Version6Code AS nvarchar(40)), N''),
  ISNULL(CAST(v.Version6Name AS nvarchar(200)), N''), ISNULL(CAST(v.ID AS bigint), 0),
%s,
  ISNULL(CAST(v.AgentDocComrade AS bigint), 0),
%s
FROM [%[4]s].[dbo].[DocumentsDefV6] v
LEFT JOIN [%[4]s].[dbo].[DocumentsDef] d ON d.DocumentID = v.ID
LEFT JOIN [%[4]s].[dbo].[DocumentsDef] c ON v.AgentDocComrade > 0 AND c.DocumentID = v.AgentDocComrade
ORDER BY v.ID, v.Version6Code`, MaxDocumentCodes+1, documentTypeColumns("d"), documentTypeColumns("c"), dbName)
}

// documentTypeColumns are one joined DocumentsDef row's eight columns:
// whether it exists, its name and its six flags.
func documentTypeColumns(alias string) string {
	return strings.ReplaceAll(`  CAST(CASE WHEN d.DocumentID IS NULL THEN 0 ELSE 1 END AS bigint),
  ISNULL(CAST(d.DocName AS nvarchar(200)), N''),
  ISNULL(CAST(d.ForseenOrder AS bigint), 0), ISNULL(CAST(d.StockUpdate AS bigint), 0),
  ISNULL(CAST(d.StockInOut AS bigint), 0), ISNULL(CAST(d.SalesDoc AS bigint), 0),
  ISNULL(CAST(d.UpdatFJurnal AS bigint), 0), ISNULL(CAST(d.FixNumerator AS bigint), 0)`, "d.", alias+".")
}

// documentCodeShape is a code line 4 can carry: the connector writes a
// positive whole number there (documentId, or its own 30 / 32 / 40 / 74).
var documentCodeShape = regexp.MustCompile(`^[0-9]{1,9}$`)

// ReadDocumentCodes reads the company's codes. A read error is returned for
// the caller to class: a driver's text is never part of an answer.
func ReadDocumentCodes(ctx context.Context, r documentCodeReader) (DocumentCodes, error) {
	rows, err := r.documentCodeRows(ctx)
	if err != nil {
		return DocumentCodes{}, err
	}
	out := DocumentCodes{Codes: []DocumentCode{}}
	if len(rows) > MaxDocumentCodes {
		rows, out.Truncated = rows[:MaxDocumentCodes], true
	}
	for _, r := range rows {
		// SQL Server's = ignores trailing spaces only, so only those go: a
		// code with a leading space is not the code without it.
		code := strings.TrimRight(r.Version6Code, " ")
		if !documentCodeShape.MatchString(code) {
			out.OtherCodes++
			continue
		}
		c := DocumentCode{Version6Code: code, Version6Name: documentName(r.Version6Name), ID: r.ID, Defined: r.Defined != 0}
		if c.Defined {
			c.DocName = documentName(r.DocName)
			c.ForseenOrder, c.StockUpdate, c.StockInOut, c.SalesDoc = r.ForseenOrder, r.StockUpdate, r.StockInOut, r.SalesDoc
			c.UpdatFJurnal, c.FixNumerator = r.UpdatFJurnal, r.FixNumerator
		}
		switch {
		case r.AgentDocComrade > 0:
			c.AgentDocComrade = r.AgentDocComrade
			c.Comrade = &DocumentType{Defined: r.Comrade.Defined != 0}
			if c.Comrade.Defined {
				c.Comrade.DocName = documentName(r.Comrade.DocName)
				c.Comrade.ForseenOrder, c.Comrade.StockUpdate = r.Comrade.ForseenOrder, r.Comrade.StockUpdate
				c.Comrade.StockInOut, c.Comrade.SalesDoc = r.Comrade.StockInOut, r.Comrade.SalesDoc
				c.Comrade.UpdatFJurnal, c.Comrade.FixNumerator = r.Comrade.UpdatFJurnal, r.Comrade.FixNumerator
			}
		case r.AgentDocComrade == -1:
			c.AgentDocComrade = -1
		}
		out.Codes = append(out.Codes, c)
	}
	slices.SortStableFunc(out.Codes, func(a, b DocumentCode) int {
		na, _ := strconv.Atoi(a.Version6Code)
		nb, _ := strconv.Atoi(b.Version6Code)
		return cmp.Or(cmp.Compare(na, nb),
			strings.Compare(a.Version6Code, b.Version6Code), // "05" and "5" are two codes
			cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// documentName is a document type's name as an answer shows it: one line of
// text, at most maxDocumentName runes. The name is the company's own free
// text (an accountant types it), and the answer crosses the relay as data, so
// it carries no control character, no invisible or direction-changing one
// (a name could otherwise reorder the line it is shown in), and no line of
// its own: every run of white space is one space.
func documentName(s string) string {
	var kept []rune
	space := false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			space = len(kept) > 0
			continue
		case unicode.IsControl(r), unicode.In(r, unicode.Cf, unicode.Co, unicode.Cs), r == unicode.ReplacementChar:
			continue
		}
		if space {
			kept = append(kept, ' ')
			space = false
		}
		kept = append(kept, r)
	}
	if len(kept) > maxDocumentName {
		return strings.TrimRight(string(kept[:maxDocumentName]), " ") + "…"
	}
	return string(kept)
}
