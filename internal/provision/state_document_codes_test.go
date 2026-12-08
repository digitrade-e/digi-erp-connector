package provision

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	mssql "github.com/microsoft/go-mssqldb"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/erp/hasavshevet"
	"github.com/digitrade-e/digi-erp-connector/internal/features"
)

// Every code and name below is made up: no company's own table is in a fixture.
var sampleDocumentCodes = hasavshevet.DocumentCodes{Codes: []hasavshevet.DocumentCode{
	{Version6Code: "30", Version6Name: "הזמנה לדוגמה", ID: 906, Defined: true, DocName: "הזמנת לקוח לדוגמה", ForseenOrder: -1, StockInOut: 1, SalesDoc: 1},
	{Version6Code: "40", Version6Name: "הצעה לדוגמה", ID: 931, Defined: true, DocName: "חשבונית רכש לדוגמה", StockUpdate: 1, UpdatFJurnal: -1,
		AgentDocComrade: 940, Comrade: &hasavshevet.DocumentType{Defined: true, DocName: "הצעת מחיר לדוגמה", SalesDoc: 1}},
	{Version6Code: "74", Version6Name: "החזרה לדוגמה", ID: 974, Defined: true, DocName: "תעודת החזרה לדוגמה", SalesDoc: 1, StockUpdate: 1, AgentDocComrade: -1},
}}

// state {documentCodes: true} reads the company database this box reads, and only when asked.
func TestStateDocumentCodesReadsTheCompanyDatabase(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	fdb.documentCodes = sampleDocumentCodes
	st, err := State(context.Background(), testEnv(sys, fdb), StateInput{DocumentCodes: true})
	if err != nil {
		t.Fatal(err)
	}
	c := st.DocumentCodes
	if c == nil || c.Database != "erp_db" || c.Detail != "" || c.NoDatabase || !c.Untrusted || c.Truncated || len(c.Codes) != 3 {
		t.Fatalf("documentCodes %+v", c)
	}
	if o := c.Codes[0]; o.Version6Code != "30" || o.ID != 906 || o.ForseenOrder != -1 || o.SalesDoc != 1 {
		t.Fatalf("code 30 %+v", o)
	}
	if len(fdb.codesAsked) != 1 || fdb.codesAsked[0] != "erp_db" {
		t.Fatalf("asked %v", fdb.codesAsked)
	}

	st, _ = State(context.Background(), testEnv(sys, fdb), StateInput{})
	if st.DocumentCodes != nil || len(fdb.codesAsked) != 1 {
		t.Fatalf("unasked: %+v, asked %v", st.DocumentCodes, fdb.codesAsked)
	}
	st, _ = State(context.Background(), testEnv(sys, fdb), StateInput{ImportUser: "wms"})
	if st.DocumentCodes != nil || len(fdb.codesAsked) != 1 {
		t.Fatalf("asked by another part: %+v, asked %v", st.DocumentCodes, fdb.codesAsked)
	}
}

// The answer on the wire, as digi-mcp reads it: the block's keys and each code's, and a zero flag is written (0 is
// a value: no stock effect, not an order).
func TestStateDocumentCodesWire(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	fdb.documentCodes = sampleDocumentCodes
	e, _, out := runState(t, sys, testEnv(sys, fdb), `{"documentCodes":true}`)
	if !e.OK {
		t.Fatalf("state: %s", out)
	}
	var got struct {
		Result struct {
			DocumentCodes map[string]json.RawMessage `json:"documentCodes"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	block := got.Result.DocumentCodes
	if string(block["database"]) != `"erp_db"` || string(block["untrusted"]) != "true" || block["detail"] != nil || block["truncated"] != nil {
		t.Fatalf("block %s", out)
	}
	var codes []map[string]json.RawMessage
	if err := json.Unmarshal(block["codes"], &codes); err != nil || len(codes) != 3 {
		t.Fatalf("codes %s: %v", block["codes"], err)
	}
	for _, k := range []string{"version6Code", "version6Name", "id", "defined", "docName", "forseenOrder", "stockUpdate", "stockInOut",
		"salesDoc", "updatFJurnal", "fixNumerator", "agentDocComrade"} {
		for i := range codes {
			if codes[i][k] == nil {
				t.Errorf("code %d lacks %q: %s", i, k, block["codes"])
			}
		}
	}
	// no comrade: 0 is written (a value: none), and no comrade object
	if len(codes[0]) != 12 || string(codes[0]["version6Code"]) != `"30"` || string(codes[0]["stockUpdate"]) != "0" ||
		string(codes[0]["agentDocComrade"]) != "0" {
		t.Errorf("code 30 on the wire: %s", block["codes"])
	}
	// a comrade: the type an issuing import creates, with the same eight type fields and nothing else
	var comrade map[string]json.RawMessage
	if err := json.Unmarshal(codes[1]["comrade"], &comrade); err != nil || len(codes[1]) != 13 || string(codes[1]["agentDocComrade"]) != "940" {
		t.Fatalf("code 40 on the wire: %s: %v", block["codes"], err)
	}
	for _, k := range []string{"defined", "docName", "forseenOrder", "stockUpdate", "stockInOut", "salesDoc", "updatFJurnal", "fixNumerator"} {
		if comrade[k] == nil {
			t.Errorf("a comrade lacks %q: %s", k, codes[1]["comrade"])
		}
	}
	if len(comrade) != 8 || string(comrade["defined"]) != "true" || string(comrade["salesDoc"]) != "1" || string(comrade["stockUpdate"]) != "0" {
		t.Errorf("code 40's comrade on the wire: %s", codes[1]["comrade"])
	}
	// not importable: -1, and no comrade object
	if len(codes[2]) != 12 || string(codes[2]["agentDocComrade"]) != "-1" {
		t.Errorf("code 74 on the wire: %s", block["codes"])
	}

	// an unknown key is still refused, as every state input is: documentCodes is a switch, not a place for SQL
	if e, _, out := runState(t, sys, testEnv(sys, fdb), `{"documentCodes":true,"query":"SELECT 1"}`); e.OK {
		t.Fatalf("an extra input is accepted: %s", out)
	}
	if e, _, out := runState(t, sys, testEnv(sys, fdb), `{"documentCodes":"DocumentsDef"}`); e.OK {
		t.Fatalf("a text where the switch goes is accepted: %s", out)
	}
}

// The read is given 15 seconds and no more: a database that does not answer never holds the link's command.
func TestStateDocumentCodesTimeout(t *testing.T) {
	if documentCodesTimeout != 15*time.Second {
		t.Fatalf("documentCodesTimeout = %s, want 15s", documentCodesTimeout)
	}
	sys, fdb, _ := handInstallBox(t)
	fdb.documentCodes = sampleDocumentCodes
	if _, err := State(context.Background(), testEnv(sys, fdb), StateInput{DocumentCodes: true}); err != nil {
		t.Fatal(err)
	}
	if len(fdb.codesGiven) != 1 || fdb.codesGiven[0] <= 0 || fdb.codesGiven[0] > 15*time.Second || fdb.codesGiven[0] < 10*time.Second {
		t.Fatalf("the read was given %v, want a deadline of 15s", fdb.codesGiven)
	}

	// the deadline passed: said in fixed words, with no code
	fdb.codesErr = context.DeadlineExceeded
	st, err := State(context.Background(), testEnv(sys, fdb), StateInput{DocumentCodes: true})
	if err != nil || st.DocumentCodes == nil {
		t.Fatalf("got %+v, %v", st.DocumentCodes, err)
	}
	if c := st.DocumentCodes; c.Detail != "the document codes were not read within 15 s" || len(c.Codes) != 0 || c.Codes == nil || c.Database != "erp_db" {
		t.Fatalf("timed out: %+v", c)
	}
}

// A failed read is named by its class and never by the driver's words; the codes are an empty list.
func TestStateDocumentCodesReadFailure(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	fdb.documentCodes = sampleDocumentCodes // what a failed read must not answer
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"no table":   {mssql.Error{Number: 208, Message: "Invalid object name 'erp_db.dbo.DocumentsDefV6'."}, "this database has no DocumentsDefV6 or DocumentsDef table: is it a Hashavshevet company database?"},
		"no column":  {mssql.Error{Number: 207, Message: "Invalid column name 'SalesDoc'."}, "DocumentsDefV6 or DocumentsDef lacks a column this build reads"},
		"denied":     {mssql.Error{Number: 229, Message: "The SELECT permission was denied on the object 'DocumentsDef', database 'erp_db'."}, "this box's login may not read DocumentsDefV6 and DocumentsDef"},
		"conversion": {mssql.Error{Number: 245, Message: "Conversion failed when converting the nvarchar value 'PRIVATE-NAME' to data type bigint."}, "the document codes cannot be read"},
		"driver":     {errors.New("read tcp 10.0.0.5:1433: sqlserver://sa:" + testSaPass + "@10.0.0.5 reset"), "the document codes cannot be read"},
	} {
		fdb.codesErr = c.err
		st, err := State(context.Background(), testEnv(sys, fdb), StateInput{DocumentCodes: true})
		if err != nil || st.DocumentCodes == nil {
			t.Fatalf("%s: got %+v, %v", name, st.DocumentCodes, err)
		}
		got := st.DocumentCodes
		if got.Detail != c.want || got.Codes == nil || len(got.Codes) != 0 || got.Database != "erp_db" {
			t.Errorf("%s: %+v", name, got)
		}
		b, _ := json.Marshal(got)
		for _, never := range []string{testSaPass, "10.0.0.5", "PRIVATE-NAME", "Invalid", "denied on"} {
			if strings.Contains(string(b), never) {
				t.Errorf("%s: the answer carries %q: %s", name, never, b)
			}
		}
	}
}

// The box cannot reach its database: said why, and the driver's error (DSN and password) is never echoed.
func TestStateDocumentCodesUnread(t *testing.T) {
	sys, fdb, orders := handInstallBox(t)
	fdb.documentCodes = sampleDocumentCodes
	fdb.saPass = "another"
	st, err := State(context.Background(), testEnv(sys, fdb), StateInput{DocumentCodes: true})
	if err != nil || st.DocumentCodes == nil {
		t.Fatalf("got %+v, %v", st.DocumentCodes, err)
	}
	if c := st.DocumentCodes; c.Detail != "the database cannot be opened with this box's login" || c.NoDatabase || c.Codes == nil || len(c.Codes) != 0 || len(fdb.codesAsked) != 0 {
		t.Fatalf("unopened: %+v, asked %v", c, fdb.codesAsked)
	}
	fdb.saPass = testSaPass

	// a box that only writes files (a split install's writer) reads no database: ask the other box
	cfg := handInstallConfig(orders)
	cfg.DB.Host, cfg.DB.Database = "", ""
	writeConfig(t, sys.dir, cfg)
	st, _ = State(context.Background(), testEnv(sys, fdb), StateInput{DocumentCodes: true})
	if c := st.DocumentCodes; c == nil || c.Detail != "this box reads no database (db.host / db.database): ask the box that does" || !c.NoDatabase || len(fdb.codesAsked) != 0 {
		t.Fatalf("no database: %+v, asked %v", c, fdb.codesAsked)
	}

	// another ERP's box has no such table
	cfg = handInstallConfig(orders)
	cfg.ERP = config.ERPSAP
	writeConfig(t, sys.dir, cfg)
	st, _ = State(context.Background(), testEnv(sys, fdb), StateInput{DocumentCodes: true})
	if c := st.DocumentCodes; c == nil || c.Detail != "this box's ERP is not Hashavshevet" || c.NoDatabase || len(fdb.codesAsked) != 0 {
		t.Fatalf("another ERP: %+v, asked %v", c, fdb.codesAsked)
	}
}

// The build says it reads the codes: digi-mcp sends documentCodes only to a box whose FEATURES names document_codes
// (an older box refuses the unknown input), so a build that read them without announcing it could never be asked.
func TestFeatures_DocumentCodesIsAnnounced(t *testing.T) {
	for _, f := range features.List {
		if f.Name != "document_codes" {
			continue
		}
		if len(f.Inputs) != 1 || f.Inputs[0] != "state.documentCodes" || len(f.Commands) != 0 {
			t.Fatalf("document_codes names %v / %v, want the input state.documentCodes alone", f.Inputs, f.Commands)
		}
		return
	}
	t.Fatal("the feature list has no document_codes")
}
