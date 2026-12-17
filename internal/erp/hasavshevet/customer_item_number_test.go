package hasavshevet

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
)

type fakeItemNumbers struct {
	rows    []customerItemNumber
	err     error
	account string
	keys    []string
	calls   int
}

func (f *fakeItemNumbers) customerItemNumbers(_ context.Context, account string, keys []string) ([]customerItemNumber, error) {
	f.account, f.keys = account, keys
	f.calls++
	return f.rows, f.err
}

// writeWithNumbers runs the whole sender and returns the written IMOVEIN.
func writeWithNumbers(t *testing.T, cfg config.Config, req OrderRequest, number int64, r customerItemNumberReader) []byte {
	t.Helper()
	dir := t.TempDir()
	cfg.SendOrderDir = dir
	s := NewSender(nil, cfg, NewOrderNumberStore(filepath.Join(dir, "lastOrderNumber.json")), noopLogger{})
	s.itemNumbers = r
	if _, err := s.processOrderWithNumber(context.Background(), req, number); err != nil {
		t.Fatalf("the order was not written: %v", err)
	}
	doc, err := os.ReadFile(filepath.Join(dir, "IMOVEIN.doc"))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// Off is the golden's bytes, and nothing is read.
func TestCustomerItemNumbers_OffIsTheGoldenBytes(t *testing.T) {
	tc := imoveinGoldenCases()[0]
	r := &fakeItemNumbers{rows: []customerItemNumber{{"1001", "555"}}}
	got := writeWithNumbers(t, config.Config{}, tc.req, tc.number, r)
	if want := readFile(t, goldenPath(tc.name+".doc")); !bytes.Equal(got, want) {
		t.Fatalf("bytes differ from the golden%s", firstDiff(got, want))
	}
	if r.calls != 0 {
		t.Fatal("the numbers were read for an order that did not ask for them")
	}
}

// On, each line gets its own number in line31 and no other byte moves.
func TestCustomerItemNumbers_OnlyLine31Changes(t *testing.T) {
	tc := imoveinGoldenCases()[0]
	req := tc.req
	req.CustomerItemNumbers = true
	r := &fakeItemNumbers{rows: []customerItemNumber{
		{" 1001 ", " 00555 "}, {"1001", "777"}, // the first wins, leading zeros kept
		{"sku-2002", strings.Repeat("9", 21)}, {"sku-2002", "a\"b"}, {"sku-2002", "AB-12"}, // unfit ones are passed over
	}}
	got := writeWithNumbers(t, config.Config{}, req, tc.number, r)
	if r.account != "40217" || strings.Join(r.keys, ",") != "1001,SKU-2002" {
		t.Fatalf("asked for account %q items %v", r.account, r.keys)
	}

	start := 0
	for i := 1; i < 31; i++ {
		start += imoveInFieldLengths["line"+strconv.Itoa(i)]
	}
	want := append([]byte(nil), readFile(t, goldenPath(tc.name+".doc"))...)
	record := len(want) / len(req.Details)
	for i, n := range []string{"00555", "AB-12"} {
		copy(want[i*record+start:], n)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("not the golden with only line31 filled%s", firstDiff(got, want))
	}
}

// Nothing to write, or nothing to read it from, never stops the order: it is
// written exactly as today.
func TestCustomerItemNumbers_NeverStopTheOrder(t *testing.T) {
	tc := imoveinGoldenCases()[0]
	req := tc.req
	req.CustomerItemNumbers = true
	want := readFile(t, goldenPath(tc.name+".doc"))
	for name, r := range map[string]customerItemNumberReader{
		"no database":    nil,
		"the read fails": &fakeItemNumbers{err: errors.New("no such table")},
		"no number":      &fakeItemNumbers{},
		"a blank number": &fakeItemNumbers{rows: []customerItemNumber{{"1001", "  "}}},
		"only unfit":     &fakeItemNumbers{rows: []customerItemNumber{{"1001", "12;3"}}},
		"another item's": &fakeItemNumbers{rows: []customerItemNumber{{"3003", "12"}}},
	} {
		if got := writeWithNumbers(t, config.Config{}, req, tc.number, r); !bytes.Equal(got, want) {
			t.Errorf("%s: not today's bytes%s", name, firstDiff(got, want))
		}
	}
}

// The legacy layout has no field 31: the order is written as today.
func TestCustomerItemNumbers_LegacyLayoutIsUnchanged(t *testing.T) {
	tc := imoveinGoldenCases()[0]
	cfg := config.Config{SendOrderFormat: config.OrderFormatLegacy}
	today := writeWithNumbers(t, cfg, tc.req, tc.number, nil)
	req := tc.req
	req.CustomerItemNumbers = true
	r := &fakeItemNumbers{rows: []customerItemNumber{{"1001", "555"}}}
	if got := writeWithNumbers(t, cfg, req, tc.number, r); !bytes.Equal(got, today) || r.calls != 0 {
		t.Fatalf("legacy order changed (reads: %d)%s", r.calls, firstDiff(got, today))
	}
}

func TestCustomerItemNumbers_FieldIs20Wide(t *testing.T) {
	if got := imoveInFieldLengths["line31"]; got != 20 {
		t.Fatalf("line31 width = %d; want 20 (מפתח חליפי)", got)
	}
}

// A request without it hashes as before (the DIG-1291 index).
func TestCustomerItemNumbers_HashUnchangedWhenOff(t *testing.T) {
	req := imoveinGoldenCases()[0].req
	req.Header = nil
	want := strings.TrimSpace(string(readFile(t, goldenPath("request-sha256.txt"))))
	if got := orderRequestHash(req); got != want {
		t.Fatalf("orderRequestHash = %s; golden %s", got, want)
	}
}
