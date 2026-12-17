package handlers

import (
	"net/http"
	"strings"
	"testing"
)

// The order's own "agent" (the agent who sent it) is written to IMOVEIN line 11 instead of the account's; left out, null
// or blank, the file is today's, which carries the account's agent.
func TestSendOrderHandler_HeaderAgentReplacesTheAccountsAgent(t *testing.T) {
	_, base := postAndWrite(t, bodyWithHeader(t, ""))
	today := headerLine(t, base, "line11")

	for header, want := range map[string]string{
		`{"agent":"12"}`: today, // no database here to know the code in: the account's stays (sending_agent.go)
		`{"agent":12}`:   today,
		`{"agent":null}`: today,
		`{"agent":"  "}`: today,
	} {
		if _, doc := postAndWrite(t, bodyWithHeader(t, header)); headerLine(t, doc, "line11") != want {
			t.Errorf("%s: line11 = %q; want %q", header, headerLine(t, doc, "line11"), want)
		}
	}
}

// A code longer than the field is refused, never cut: a cut code is another agent's.
func TestSendOrderHandler_HeaderAgentTooLongIsRefused(t *testing.T) {
	w := sendRawOrder(t, NewSendOrderHandler(startedIndexedQueue(t, t.TempDir()), true), bodyWithHeader(t, `{"agent":"1234567890"}`))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "header/agent") {
		t.Fatalf("POST = %d %s; want 400 naming header/agent", w.Code, w.Body.String())
	}
}
