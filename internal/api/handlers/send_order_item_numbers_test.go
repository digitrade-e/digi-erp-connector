package handlers

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

func bodyWithItemNumbers(t *testing.T, value string) string {
	t.Helper()
	return strings.TrimSuffix(bodyWithHeader(t, ""), "}") + `,"customerItemNumbers":` + value + `}`
}

// customerItemNumbers is true, false or their text; with no database to read
// the numbers from, the order is still written, as today.
func TestSendOrderHandler_CustomerItemNumbers(t *testing.T) {
	_, today := postAndWrite(t, bodyWithHeader(t, ""))
	for _, v := range []string{`true`, `"true"`, `"1"`, `false`, `"false"`, `null`} {
		if _, doc := postAndWrite(t, bodyWithItemNumbers(t, v)); !bytes.Equal(doc, today) {
			t.Errorf("%s: the order is not today's", v)
		}
	}
	for _, v := range []string{`"yes"`, `1`, `{}`} {
		w := sendRawOrder(t, NewSendOrderHandler(startedIndexedQueue(t, t.TempDir()), true), bodyWithItemNumbers(t, v))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "customerItemNumbers") {
			t.Errorf("%s: POST = %d %s; want 400 naming customerItemNumbers", v, w.Code, w.Body.String())
		}
	}
}
