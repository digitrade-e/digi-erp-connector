package hasavshevet

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
)

type fakeAgents struct {
	known bool
	err   error
	asked []string
}

func (f *fakeAgents) agentKnown(_ context.Context, code string) (bool, error) {
	f.asked = append(f.asked, code)
	return f.known, f.err
}

// writeWithAgent runs the whole sender with header.agent and returns the
// written IMOVEIN.
func writeWithAgent(t *testing.T, code string, r agentReader) []byte {
	t.Helper()
	tc := imoveinGoldenCases()[0]
	req := tc.req
	header := OrderHeader{Agent: code}
	req.Header = &header
	dir := t.TempDir()
	s := NewSender(nil, config.Config{SendOrderDir: dir}, NewOrderNumberStore(filepath.Join(dir, "lastOrderNumber.json")), noopLogger{})
	s.agents = r
	if _, err := s.processOrderWithNumber(context.Background(), req, tc.number); err != nil {
		t.Fatalf("the order was not written: %v", err)
	}
	if header.Agent != code {
		t.Fatalf("the caller's header was changed to %q", header.Agent)
	}
	doc, err := os.ReadFile(filepath.Join(dir, "IMOVEIN.doc"))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// A known code is written to line11 of every record, and no other byte moves.
func TestSendingAgent_KnownIsWritten(t *testing.T) {
	tc := imoveinGoldenCases()[0]
	r := &fakeAgents{known: true}
	got := writeWithAgent(t, "8642", r)

	start := 0
	for i := 1; i < 11; i++ {
		start += imoveInFieldLengths["line"+strconv.Itoa(i)]
	}
	want := append([]byte(nil), readFile(t, goldenPath(tc.name+".doc"))...)
	record := len(want) / len(tc.req.Details)
	field := padW1255("8642", imoveInFieldLengths["line11"])
	for i := range tc.req.Details {
		copy(want[i*record+start:], field)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("not the golden with only line11 replaced%s", firstDiff(got, want))
	}
	if len(r.asked) != 1 || r.asked[0] != "8642" {
		t.Fatalf("asked for %v", r.asked)
	}
}

// An unknown code, or one that cannot be checked, leaves the account's own
// agent and never stops the order.
func TestSendingAgent_UnknownKeepsTheAccountsAgent(t *testing.T) {
	want := readFile(t, goldenPath(imoveinGoldenCases()[0].name+".doc"))
	for name, r := range map[string]agentReader{
		"unknown":        &fakeAgents{},
		"the read fails": &fakeAgents{err: errors.New("timeout")},
		"no database":    nil,
	} {
		if got := writeWithAgent(t, "8642", r); !bytes.Equal(got, want) {
			t.Errorf("%s: not the account's agent%s", name, firstDiff(got, want))
		}
	}
}

// No code, or the account's own, asks nothing.
func TestSendingAgent_NothingToCheckAsksNothing(t *testing.T) {
	tc := imoveinGoldenCases()[0]
	want := readFile(t, goldenPath(tc.name+".doc"))
	for _, code := range []string{"", tc.req.Account.Agent} {
		r := &fakeAgents{}
		if got := writeWithAgent(t, code, r); !bytes.Equal(got, want) || len(r.asked) != 0 {
			t.Errorf("code %q: asked %v%s", code, r.asked, firstDiff(got, want))
		}
	}
}

func TestSendingAgent_Query(t *testing.T) {
	if got, want := agentKnownQuery("Co1", "Stock"), "SELECT TOP 1 1 FROM [Co1].[dbo].[Stock] WHERE Agent = @agent"; got != want {
		t.Fatalf("query = %s; want %s", got, want)
	}
}
