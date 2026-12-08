package hasavshevet

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// Every name and code below is made up: no company's own table is in a fixture.

type fakeDocumentCodes struct {
	rows  []documentCodeRow
	err   error
	asked int
}

func (f *fakeDocumentCodes) documentCodeRows(context.Context) ([]documentCodeRow, error) {
	f.asked++
	return f.rows, f.err
}

func TestReadDocumentCodes(t *testing.T) {
	f := &fakeDocumentCodes{rows: []documentCodeRow{
		// as the database orders them (by type, then code): the answer is by code
		{Version6Code: "74", Version6Name: "החזרה לדוגמה", ID: 905, Defined: 1, DocName: "תעודת החזרה לדוגמה", SalesDoc: 1, StockUpdate: 1},
		{Version6Code: "30  ", Version6Name: " הזמנה לדוגמה ", ID: 906, Defined: 1, DocName: "הזמנת לקוח לדוגמה",
			ForseenOrder: -1, StockInOut: 1, SalesDoc: 1, FixNumerator: 1},
		{Version6Code: "40", Version6Name: "הצעה לדוגמה", ID: 931, Defined: 1, DocName: "חשבונית רכש לדוגמה", StockUpdate: 1, UpdatFJurnal: -1},
		// a code whose type the company does not define: it shows, with nothing of a type
		{Version6Code: "32", Version6Name: "הזמנה במטבע לדוגמה", ID: 999, Defined: 0, DocName: "x", ForseenOrder: -1, SalesDoc: 1},
		// no code an order can name: counted, not listed
		{Version6Code: "WIN_7", ID: 7, Defined: 1},
		{Version6Code: " 30", ID: 8, Defined: 1},
		{Version6Code: "", ID: 9, Defined: 1},
	}}
	got, err := ReadDocumentCodes(context.Background(), f)
	if err != nil || f.asked != 1 {
		t.Fatalf("err %v, asked %d", err, f.asked)
	}
	if got.Truncated || got.OtherCodes != 3 {
		t.Fatalf("truncated %v, otherCodes %d", got.Truncated, got.OtherCodes)
	}
	var codes []string
	for _, c := range got.Codes {
		codes = append(codes, c.Version6Code)
	}
	if strings.Join(codes, ",") != "30,32,40,74" {
		t.Fatalf("codes %v", codes)
	}
	order := got.Codes[0]
	if order.ID != 906 || !order.Defined || order.Version6Name != "הזמנה לדוגמה" || order.DocName != "הזמנת לקוח לדוגמה" ||
		order.ForseenOrder != -1 || order.StockInOut != 1 || order.SalesDoc != 1 || order.StockUpdate != 0 ||
		order.UpdatFJurnal != 0 || order.FixNumerator != 1 {
		t.Fatalf("code 30 %+v", order)
	}
	if u := got.Codes[1]; u.Defined || u.ID != 999 || u.DocName != "" || u.ForseenOrder != 0 || u.SalesDoc != 0 {
		t.Fatalf("an undefined type carries a type's values: %+v", u)
	}
	if q := got.Codes[2]; q.ID != 931 || q.StockUpdate != 1 || q.UpdatFJurnal != -1 || q.SalesDoc != 0 {
		t.Fatalf("code 40 %+v", q)
	}
}

// A company with no code at all answers an empty list, never null: "read, none" is not "not read".
func TestReadDocumentCodes_NoneIsAnEmptyList(t *testing.T) {
	got, err := ReadDocumentCodes(context.Background(), &fakeDocumentCodes{})
	if err != nil || got.Codes == nil || len(got.Codes) != 0 || got.Truncated {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// AgentDocComrade is answered as the importer reads it (MLAYIN ConvertDocumentId): above 0 the type an issuing import
// creates instead, with that type's own name and flags; -1 not importable; anything else none.
func TestReadDocumentCodes_Comrade(t *testing.T) {
	f := &fakeDocumentCodes{rows: []documentCodeRow{
		// an order numbered by Hashavshevet whose issued document is the agent order, which is not
		{Version6Code: "30", ID: 906, Defined: 1, DocName: "הזמנת לקוח לדוגמה", ForseenOrder: -1, StockInOut: 1, SalesDoc: 1, FixNumerator: 1,
			AgentDocComrade: 907, Comrade: documentTypeRow{Defined: 1, DocName: " הזמנת\u202e סוכן\nלדוגמה ", ForseenOrder: -1, StockInOut: 1, SalesDoc: 1}},
		// a comrade the company does not define: it shows, with nothing of a type
		{Version6Code: "31", ID: 907, Defined: 1, AgentDocComrade: 999, Comrade: documentTypeRow{DocName: "x", ForseenOrder: -1, SalesDoc: 1, FixNumerator: 1}},
		// its own comrade
		{Version6Code: "32", ID: 908, Defined: 1, AgentDocComrade: 908, Comrade: documentTypeRow{Defined: 1, UpdatFJurnal: -1, StockUpdate: 1}},
		// not importable: no comrade, whatever the row carries
		{Version6Code: "40", ID: 940, Defined: 1, AgentDocComrade: -1, Comrade: documentTypeRow{Defined: 1, DocName: "x", SalesDoc: 1}},
		// none, and what the importer reads as none
		{Version6Code: "74", ID: 974, Defined: 1, Comrade: documentTypeRow{Defined: 1, DocName: "x"}},
		{Version6Code: "75", ID: 975, Defined: 1, AgentDocComrade: -7, Comrade: documentTypeRow{Defined: 1, DocName: "x"}},
	}}
	got, err := ReadDocumentCodes(context.Background(), f)
	if err != nil || len(got.Codes) != 6 {
		t.Fatalf("got %+v, %v", got, err)
	}
	by := map[string]DocumentCode{}
	for _, c := range got.Codes {
		by[c.Version6Code] = c
	}
	if c := by["30"]; c.AgentDocComrade != 907 || c.Comrade == nil || !c.Comrade.Defined || c.Comrade.DocName != "הזמנת סוכן לדוגמה" ||
		c.Comrade.ForseenOrder != -1 || c.Comrade.StockInOut != 1 || c.Comrade.SalesDoc != 1 || c.Comrade.FixNumerator != 0 ||
		c.FixNumerator != 1 || c.ID != 906 {
		t.Errorf("code 30 and its comrade: %+v %+v", c, c.Comrade)
	}
	if c := by["31"]; c.AgentDocComrade != 999 || c.Comrade == nil || *c.Comrade != (DocumentType{}) {
		t.Errorf("an undefined comrade carries a type's values: %+v %+v", c, c.Comrade)
	}
	if c := by["32"]; c.AgentDocComrade != 908 || c.Comrade == nil || c.Comrade.UpdatFJurnal != -1 || c.Comrade.StockUpdate != 1 {
		t.Errorf("code 32 %+v %+v", c, c.Comrade)
	}
	if c := by["40"]; c.AgentDocComrade != -1 || c.Comrade != nil {
		t.Errorf("a code that is not importable: %+v %+v", c, c.Comrade)
	}
	for _, code := range []string{"74", "75"} {
		if c := by[code]; c.AgentDocComrade != 0 || c.Comrade != nil {
			t.Errorf("code %s has no comrade: %+v %+v", code, c, c.Comrade)
		}
	}
}

// The row cap: one row past it is cut and said (truncated), so a code missing from the answer is not read as
// missing from the company.
func TestReadDocumentCodes_RowCap(t *testing.T) {
	rows := func(n int) []documentCodeRow {
		out := make([]documentCodeRow, n)
		for i := range out {
			out[i] = documentCodeRow{Version6Code: fmt.Sprint(i + 1), ID: int64(i + 1), Defined: 1}
		}
		return out
	}
	if MaxDocumentCodes != 500 {
		t.Fatalf("MaxDocumentCodes = %d, want 500", MaxDocumentCodes)
	}
	at, err := ReadDocumentCodes(context.Background(), &fakeDocumentCodes{rows: rows(MaxDocumentCodes)})
	if err != nil || len(at.Codes) != MaxDocumentCodes || at.Truncated {
		t.Fatalf("at the cap: %d codes, truncated %v, %v", len(at.Codes), at.Truncated, err)
	}
	over, err := ReadDocumentCodes(context.Background(), &fakeDocumentCodes{rows: rows(MaxDocumentCodes + 1)})
	if err != nil || len(over.Codes) != MaxDocumentCodes || !over.Truncated {
		t.Fatalf("past the cap: %d codes, truncated %v, %v", len(over.Codes), over.Truncated, err)
	}
	// and a reader that ignores the cap altogether still answers no more than it
	many, _ := ReadDocumentCodes(context.Background(), &fakeDocumentCodes{rows: rows(3 * MaxDocumentCodes)})
	if len(many.Codes) != MaxDocumentCodes || !many.Truncated {
		t.Fatalf("far past the cap: %d codes, truncated %v", len(many.Codes), many.Truncated)
	}
}

// The read is one bounded SELECT of two tables in the box's own database, and nothing else.
func TestDocumentCodesQuery(t *testing.T) {
	q := documentCodesQuery("erp_db")
	for _, want := range []string{
		"SELECT TOP (501) ",
		"FROM [erp_db].[dbo].[DocumentsDefV6] v",
		"LEFT JOIN [erp_db].[dbo].[DocumentsDef] d ON d.DocumentID = v.ID",
		// the comrade: joined only when the code has one (above 0), so -1 and 0 join nothing
		"LEFT JOIN [erp_db].[dbo].[DocumentsDef] c ON v.AgentDocComrade > 0 AND c.DocumentID = v.AgentDocComrade",
		"ISNULL(CAST(v.AgentDocComrade AS bigint), 0)",
		"ORDER BY v.ID, v.Version6Code",
	} {
		if !strings.Contains(q, want) {
			t.Errorf("the query lacks %q:\n%s", want, q)
		}
	}
	if strings.Count(strings.ToUpper(q), "SELECT") != 1 {
		t.Errorf("more than one SELECT:\n%s", q)
	}
	if strings.Count(q, "[dbo].[") != 3 || strings.Count(q, "[erp_db].[dbo].[DocumentsDefV6] ") != 1 ||
		strings.Count(q, "[erp_db].[dbo].[DocumentsDef] ") != 2 || strings.Count(strings.ToUpper(q), "JOIN") != 2 {
		t.Errorf("the query reads another table than the two (DocumentsDef twice: the type and its comrade):\n%s", q)
	}
	// every column the row scans is in the select list, in the same number: the main type's eight and the comrade's
	// eight are the same eight
	list := q[len("SELECT TOP (501) "):strings.Index(q, "\nFROM")]
	var columns, depth int
	for _, r := range list {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				columns++
			}
		}
	}
	if dest := len((&documentCodeRow{}).scanDest()); columns+1 != dest || dest != 20 {
		t.Errorf("the select list has %d columns, the row scans %d (want 20)", columns+1, dest)
	}
	if strings.ReplaceAll(documentTypeColumns("d"), "d.", "c.") != documentTypeColumns("c") || strings.Count(q, documentTypeColumns("c")) != 1 ||
		strings.Count(q, documentTypeColumns("d")) != 1 {
		t.Errorf("the comrade's columns are not the type's own:\n%s", q)
	}
	for _, never := range []string{";", "--", "/*", "@"} {
		if strings.Contains(q, never) {
			t.Errorf("the query holds %q:\n%s", never, q)
		}
	}
	if w := regexp.MustCompile(`(?i)\b(insert|update|delete|merge|exec|execute|into|drop|alter|create|grant|openrowset|waitfor)\b`).FindString(q); w != "" {
		t.Errorf("the query holds the word %q:\n%s", w, q)
	}
}

// A name is the company's free text: it leaves as one short line with nothing invisible in it.
func TestDocumentName_Shape(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"plain":            {"הזמנה לדוגמה", "הזמנה לדוגמה"},
		"trimmed":          {"  הזמנה לדוגמה \t", "הזמנה לדוגמה"},
		"one line":         {"שורה א\r\nשורה ב", "שורה א שורה ב"},
		"runs of space":    {"a   b\u00a0\u2003c", "a b c"},
		"control":          {"a\x00b\x1bc\x7fd", "abcd"},
		"direction marks":  {"abc\u202egnp.exe\u202c \u200fd\u2066e\u2069", "abcgnp.exe de"},
		"zero width, BOM":  {"a\u200bb\ufeffc\u00add", "abcd"},
		"private, invalid": {"a\ue000b\ufffdc", "abc"},
		"only invisible":   {"\u202e\u200b \x00", ""},
	} {
		if got := documentName(c.in); got != c.want {
			t.Errorf("%s: documentName(%q) = %q, want %q", name, c.in, got, c.want)
		}
	}
	long := documentName(strings.Repeat("ש", 3*maxDocumentName))
	if utf8.RuneCountInString(long) != maxDocumentName+1 || !strings.HasSuffix(long, "…") {
		t.Errorf("a long name is %d runes: %q", utf8.RuneCountInString(long), long)
	}
	if exact := strings.Repeat("ש", maxDocumentName); documentName(exact) != exact {
		t.Errorf("a name of exactly the bound is changed: %q", documentName(exact))
	}
	// what ReadDocumentCodes answers is the shaped name, both of them
	got, _ := ReadDocumentCodes(context.Background(), &fakeDocumentCodes{rows: []documentCodeRow{
		{Version6Code: "30", Version6Name: "שם\u202e\nלדוגמה", ID: 906, Defined: 1, DocName: "סוג\x00 \u200fלדוגמה"},
	}})
	if c := got.Codes[0]; c.Version6Name != "שם לדוגמה" || c.DocName != "סוג לדוגמה" {
		t.Errorf("names as answered: %q, %q", c.Version6Name, c.DocName)
	}
}

// A failed read is the caller's to class: nothing half-read is answered.
func TestReadDocumentCodes_ReadError(t *testing.T) {
	boom := errors.New("login failed for sqlserver://sa:secret@host")
	got, err := ReadDocumentCodes(context.Background(), &fakeDocumentCodes{rows: []documentCodeRow{{Version6Code: "30"}}, err: boom})
	if !errors.Is(err, boom) || got.Codes != nil || got.Truncated || got.OtherCodes != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}
