package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// DIG-1741: the optional "warehouse" on each line of POST /api/sendOrder.

// line72Span is IMOVEIN line72's byte span (0-based, end exclusive) in record 0.
var line72Span = [2]int{line71Span[1], line71Span[1] + 9}

func bodyWithLineWarehouse(t *testing.T, wh any) string {
	t.Helper()
	body := validOrderBody()
	body["account"] = map[string]any{"accountKey": "CUST001", "fullName": "לקוח בדיקה"}
	line := body["details"].([]any)[0].(map[string]any)
	line["warehouse"] = wh
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSendOrderHandler_LineWarehouseIsWrittenToLine72(t *testing.T) {
	for _, wh := range []any{19, "19"} {
		_, doc := postAndWrite(t, bodyWithLineWarehouse(t, wh))
		if got := strings.TrimSpace(string(doc[line72Span[0]:line72Span[1]])); got != "19" {
			t.Fatalf("warehouse %#v: line72 = %q; want 19", wh, got)
		}
	}
}

func TestSendOrderHandler_NoLineWarehouseIsTodaysOrder(t *testing.T) {
	_, base := postAndWrite(t, bodyWithHeader(t, ""))
	_, null := postAndWrite(t, bodyWithLineWarehouse(t, nil))
	if string(base) != string(null) {
		t.Fatal(`"warehouse": null on a line changed the file`)
	}
}

// Like the order-level warehouse: 0, a sign, a fraction, text or more than
// nine digits is a 400 naming the line, before any number is given.
func TestSendOrderHandler_BadLineWarehouseIs400(t *testing.T) {
	for _, wh := range []any{0, -3, 3.5, "3a", "", true, 1000000000} {
		q := startedIndexedQueue(t, t.TempDir())
		w := sendRawOrder(t, NewSendOrderHandler(q, true), bodyWithLineWarehouse(t, wh))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("warehouse %#v: POST = %d %s; want 400", wh, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "VALIDATION_ERROR") || !strings.Contains(w.Body.String(), `"details[0]/warehouse"`) {
			t.Fatalf("warehouse %#v: answer %s; want VALIDATION_ERROR with field details[0]/warehouse", wh, w.Body.String())
		}
		if p := q.Pending(); p != 0 {
			t.Fatalf("%d orders queued after a refusal", p)
		}
	}
}
