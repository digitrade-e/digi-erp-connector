package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/link"
)

// What preflight says, with "error: " before it and exit 2, when its arguments are wrong. Neither repeats an argument.
const (
	preflightUsageError = "preflight takes no argument, or --relay <a Digitrade relay's name>; nothing was checked"
	preflightRelayError = "--relay does not name a Digitrade relay (link.digitrade-admin.org, or one name under relay.digitrade-admin.org); nothing was checked"
)

// Plan 103: preflight --relay names the relay to check, the one a pairing token names: a relay's own name or its
// wss URL, and nothing else.
func TestPreflightRelayArgument(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{}, ""},
		{[]string{"--relay", "l-groopy.relay.digitrade-admin.org"}, "wss://l-groopy.relay.digitrade-admin.org/link"},
		{[]string{"--relay=l-groopy.relay.digitrade-admin.org"}, "wss://l-groopy.relay.digitrade-admin.org/link"},
		{[]string{"--relay=wss://link.digitrade-admin.org/link"}, "wss://link.digitrade-admin.org/link"},
		{[]string{"--relay", "wss://link.digitrade-admin.org/link"}, "wss://link.digitrade-admin.org/link"},
	} {
		got, err := preflightRelay(tc.args)
		if err != nil || got != tc.want {
			t.Errorf("preflight %q checks %q (%v), want %q", tc.args, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--relay"}, preflightUsageError},
		{[]string{"--relay", ""}, preflightUsageError},
		{[]string{"--relay="}, preflightUsageError},
		{[]string{"--relay", "evil.example"}, preflightRelayError},
		{[]string{"--relay=evil.example"}, preflightRelayError},
		{[]string{"--relay", "wss://evil.example/link"}, preflightRelayError},
		{[]string{"--relay", "l-x.relay.digitrade-admin.org", "more"}, preflightUsageError},
		{[]string{"--relay=l-x.relay.digitrade-admin.org", "more"}, preflightUsageError},
		{[]string{"--proxy", "x"}, preflightUsageError},
		{[]string{"relay", "x"}, preflightUsageError},
		{[]string{"l-x.relay.digitrade-admin.org"}, preflightUsageError},
	} {
		got, err := preflightRelay(tc.args)
		if err == nil || got != "" {
			t.Errorf("preflight %q was taken: it checks %q", tc.args, got)
			continue
		}
		if err.Error() != tc.want {
			t.Errorf("preflight %q said %q, want %q", tc.args, err, tc.want)
		}
		if strings.Contains(err.Error(), "evil.example") {
			t.Errorf("preflight %q repeats its argument: %q", tc.args, err)
		}
	}
}

// The command line and link.yaml make what preflight checks: --relay's relay beside link.yaml's own state, whose
// relay, box and proxy stay as the file has them. Wrong arguments are exit 2 before link.yaml is read: one that does
// not parse, exit 1 on its own, goes unnoticed. Nothing here dials, and nothing is written.
func TestPreflightEnvFromTheCommandLine(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "link.yaml")
	m := link.Machine{DataDir: dir}
	const state = "relay: wss://l-old.relay.digitrade-admin.org/link\nbox: bfl-read\nproxy: http://proxy.example.local:8080\n"
	if err := os.WriteFile(file, []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"--relay", "l-groopy.relay.digitrade-admin.org"}, "wss://l-groopy.relay.digitrade-admin.org/link"},
		{[]string{"--relay=l-groopy.relay.digitrade-admin.org"}, "wss://l-groopy.relay.digitrade-admin.org/link"},
	} {
		env, code, err := preflightEnv(m, tc.args)
		if err != nil || code != 0 {
			t.Fatalf("preflight %q: exit %d, %v", tc.args, code, err)
		}
		if env.PairRelay != tc.want {
			t.Errorf("preflight %q checks %q, want %q", tc.args, env.PairRelay, tc.want)
		}
		if env.State.Relay != "wss://l-old.relay.digitrade-admin.org/link" || env.State.Box != "bfl-read" ||
			env.Proxy == nil || env.Proxy.Explicit != "http://proxy.example.local:8080" {
			t.Errorf("preflight %q: link.yaml's state did not reach the checks: %+v, proxy %+v", tc.args, env.State, env.Proxy)
		}
	}

	if err := os.WriteFile(file, []byte("relay: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--relay", "evil.example"}, 2, preflightRelayError},
		{[]string{"--relay"}, 2, preflightUsageError},
		{[]string{"--relay", "l-groopy.relay.digitrade-admin.org", "more"}, 2, preflightUsageError},
		{nil, 1, "link.yaml does not parse"},
		{[]string{"--relay", "l-groopy.relay.digitrade-admin.org"}, 1, "link.yaml does not parse"},
	} {
		_, code, err := preflightEnv(m, tc.args)
		if err == nil || code != tc.code || !strings.HasPrefix(err.Error(), tc.want) {
			t.Errorf("preflight %q with a link.yaml that does not parse: exit %d, %v; want exit %d, %q", tc.args, code, err, tc.code, tc.want)
		}
	}

	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 1 || left[0].Name() != "link.yaml" {
		t.Fatalf("preflight left %v in the data directory (%v)", left, err)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "relay: [\n" {
		t.Fatalf("preflight changed link.yaml: %q (%v)", b, err)
	}
}

func TestPreflightUsageLine(t *testing.T) {
	const line = "\n  digi-erp-connector-link preflight [--relay <name>]   check this server can reach Digitrade, the way the service will (setup runs it); --relay checks that relay instead of link.yaml's\n"
	if !strings.Contains(usage, line) {
		t.Fatalf("the usage does not hold preflight's line:\n%s", usage)
	}
}
