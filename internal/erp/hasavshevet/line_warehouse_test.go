package hasavshevet

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
)

// DIG-1741: a line's own warehouse goes to IMOVEIN line72 (מחסן בתנועה, 9
// digits) of that line's record; the document's warehouse (line12) is
// unchanged, so a line without one takes it.

func TestLineWarehouse_FieldIs72And9Wide(t *testing.T) {
	if got := imoveInFieldLengths["line72"]; got != 9 {
		t.Fatalf("line72 width = %d; want 9 (Hasavshevet IMOVEIN מחסן בתנועה)", got)
	}
	if lineWarehouseLine != 72 {
		t.Fatalf("lineWarehouseLine = %d; want 72", lineWarehouseLine)
	}
}

// No line warehouse on any line writes exactly the goldens' bytes.
func TestLineWarehouse_NoneIsTheGoldenBytes(t *testing.T) {
	for _, tc := range imoveinGoldenCases() {
		req := tc.req
		req.Details = append([]OrderLineItem(nil), tc.req.Details...)
		for i := range req.Details {
			req.Details[i].Warehouse = 0
		}
		if got, want := renderWith(t, "", req, tc.number), readFile(t, goldenPath(tc.name+".doc")); !bytes.Equal(got, want) {
			t.Errorf("%s: bytes differ from the golden%s", tc.name, firstDiff(got, want))
		}
	}
}

// Each line's warehouse lands in line72 of its own record; a line without one
// leaves line72 blank; line12 and every other byte stay the golden's.
func TestLineWarehouse_LandsInLine72OfItsRecord(t *testing.T) {
	tc := imoveinGoldenCases()[0]
	req := tc.req
	req.Details = append([]OrderLineItem(nil), tc.req.Details...)
	req.Details = append(req.Details, req.Details[0], req.Details[0])
	want := make([]string, len(req.Details))
	for i := range req.Details {
		wh := []int{3, 0, 19, 34}[i%4]
		req.Details[i].Warehouse = wh
		want[i] = lineWarehouseValue(wh)
	}
	base := tc.req
	base.Details = append([]OrderLineItem(nil), req.Details...)
	for i := range base.Details {
		base.Details[i].Warehouse = 0
	}
	doc := renderWith(t, "", req, tc.number)
	golden := renderWith(t, "", base, tc.number)
	if len(doc) != len(golden) {
		t.Fatalf("length %d; without line warehouses %d", len(doc), len(golden))
	}
	rec := prmTotalRecordLength + 1
	start, end := imoveinSpan("line72")
	for r := 0; r*rec < len(doc); r++ {
		if got := strings.TrimRight(string(doc[r*rec+start:r*rec+end]), " "); got != want[r] {
			t.Errorf("record %d line72 = %q; want %q", r, got, want[r])
		}
	}
	for i := range doc {
		at := i % rec
		if (at < start || at >= end) && doc[i] != golden[i] {
			t.Fatalf("byte %d (%s) changed outside line72", i, fieldAt(at))
		}
	}
}

// The order-level warehouse still goes to line12 of every record, beside the
// lines' own warehouses.
func TestLineWarehouse_KeepsTheDocumentWarehouse(t *testing.T) {
	tc := imoveinGoldenCases()[0]
	req := tc.req
	req.Warehouse = 81
	req.Details = append([]OrderLineItem(nil), tc.req.Details...)
	req.Details[0].Warehouse = 19
	doc := renderWith(t, "", req, tc.number)
	s12, e12 := imoveinSpan("line12")
	s72, e72 := imoveinSpan("line72")
	if got := strings.TrimSpace(string(doc[s12:e12])); got != "81" {
		t.Fatalf("line12 = %q; want the order's 81", got)
	}
	if got := strings.TrimSpace(string(doc[s72:e72])); got != "19" {
		t.Fatalf("line72 = %q; want the line's 19", got)
	}
}

func TestValidateLineWarehouses(t *testing.T) {
	for _, tc := range []struct {
		name    string
		whs     []int
		wantErr string
	}{
		{"none", []int{0, 0}, ""},
		{"set", []int{3, 19, 34}, ""},
		{"nine digits fit", []int{999999999}, ""},
		{"ten digits refused", []int{1000000000}, "details[0]/warehouse"},
		{"negative refused", []int{0, -1}, "details[1]/warehouse"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := make([]OrderLineItem, len(tc.whs))
			for i, w := range tc.whs {
				lines[i] = OrderLineItem{SKU: "A", Title: "a", Quantity: 1, Warehouse: w}
			}
			err := ValidateLineWarehouses(lines)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			var fe *FieldError
			if !errors.As(err, &fe) || fe.Field != tc.wantErr {
				t.Fatalf("err = %v; want a FieldError on %s", err, tc.wantErr)
			}
		})
	}
}

// The writer refuses an out-of-range line warehouse before any file exists.
func TestSender_RefusesABadLineWarehouseBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	s := NewSender(nil, config.Config{SendOrderDir: dir}, NewOrderNumberStore(filepath.Join(dir, "lastOrderNumber.json")), noopLogger{})
	req := imoveinGoldenCases()[0].req
	req.Details = append([]OrderLineItem(nil), req.Details...)
	req.Details[0].Warehouse = 1000000000
	_, err := s.processOrderWithNumber(context.Background(), req, 9)
	if err == nil || !strings.Contains(err.Error(), "details[0]/warehouse") {
		t.Fatalf("processOrderWithNumber = %v; want refused on details[0]/warehouse", err)
	}
	if !errors.Is(err, ErrOrderNotWritten) {
		t.Fatalf("not marked ErrOrderNotWritten: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files were written: %v", entries)
	}
}

// The legacy layout has no field 72: a line warehouse equal to the document's
// loses nothing and is accepted; any other is refused, never dropped.
func TestValidateLegacyFit_LineWarehouse(t *testing.T) {
	tc := legacyRequestCases()[0]
	req := tc.req
	if err := ValidateLegacyFit(req); err != nil {
		t.Fatalf("the legacy case without line warehouses is refused: %v", err)
	}
	h, _ := buildIMOVEIN(1, accountInfo{}, req, 1)
	req.Details = append([]OrderLineItem(nil), tc.req.Details...)
	last := len(req.Details) - 1
	req.Details[last].Warehouse = h.WareHouse
	if err := ValidateLegacyFit(req); err != nil {
		t.Fatalf("a line warehouse equal to the document's is refused: %v", err)
	}
	req.Details[last].Warehouse = h.WareHouse + 1
	var fe *FieldError
	if err := ValidateLegacyFit(req); !errors.As(err, &fe) || !strings.HasSuffix(fe.Field, "/warehouse") {
		t.Fatalf("ValidateLegacyFit = %v; want a FieldError on the line's warehouse", err)
	}
}

// A request without line warehouses hashes as before DIG-1741; one changes it.
func TestOrderRequestHash_UnchangedWithoutLineWarehouses(t *testing.T) {
	req := imoveinGoldenCases()[0].req
	req.Header = nil
	want := strings.TrimSpace(string(readFile(t, goldenPath("request-sha256.txt"))))
	if got := orderRequestHash(req); got != want {
		t.Fatalf("orderRequestHash = %s; golden %s", got, want)
	}
	req.Details = append([]OrderLineItem(nil), req.Details...)
	req.Details[0].Warehouse = 19
	if orderRequestHash(req) == want {
		t.Fatal("a line warehouse does not change the hash: a changed repeat would not be noticed")
	}
}
