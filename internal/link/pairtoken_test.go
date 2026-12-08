package link

import (
	"errors"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

// wantRefusal checks err is a *linkproto.Refusal with code and that its text holds none of the input.
func wantRefusal(t *testing.T, err error, code, input string) {
	t.Helper()
	var r *linkproto.Refusal
	if !errors.As(err, &r) {
		t.Fatalf("%q: err = %v, want a *linkproto.Refusal", input, err)
	}
	if r.Code != code {
		t.Fatalf("%q: code = %q, want %q", input, r.Code, code)
	}
	if input != "" && strings.Contains(err.Error(), input) {
		t.Fatalf("%q: error text carries the input: %q", input, err.Error())
	}
}

func TestSplitPairToken(t *testing.T) {
	ok := []struct{ in, code, relay string }{
		{"abcde fghjk", "ABCDE-FGHJK", ""},
		{"ABCDE-FGHJK@l-groopy.relay.digitrade-admin.org", "ABCDE-FGHJK", "wss://l-groopy.relay.digitrade-admin.org/link"},
		{"o1il0-abcde@L-Groopy.Relay.Digitrade-Admin.Org", "01110-ABCDE", "wss://l-groopy.relay.digitrade-admin.org/link"},
		{" ABCDE-FGHJK @ link.digitrade-admin.org ", "ABCDE-FGHJK", "wss://link.digitrade-admin.org/link"},
	}
	for _, c := range ok {
		code, relay, err := SplitPairToken(c.in)
		if err != nil || code != c.code || relay != c.relay {
			t.Errorf("SplitPairToken(%q) = %q, %q, %v; want %q, %q", c.in, code, relay, err, c.code, c.relay)
		}
	}

	for _, in := range []string{"", "ABCDE", "ABCDE-FGHJU", "@l-x.relay.digitrade-admin.org", "ABCDE-FGHJ!@link.digitrade-admin.org"} {
		_, _, err := SplitPairToken(in)
		wantRefusal(t, err, linkproto.CodeBadPairCode, in)
	}

	hosts := []string{
		"", "evil.example", "link.digitrade-admin.org.evil.com", "a.b.relay.digitrade-admin.org",
		"l-x.link.digitrade-admin.org", "relay.digitrade-admin.org", "-x.relay.digitrade-admin.org",
		"x-.relay.digitrade-admin.org", strings.Repeat("a", 64) + ".relay.digitrade-admin.org",
		"wss://link.digitrade-admin.org/link", "link.digitrade-admin.org:443", "link.digitrade-admin.org/link",
		"link.digitrade-admin.org.", "l-x.relay.digitrade-admin.org@link.digitrade-admin.org",
		"user:pw@link.digitrade-admin.org", "lin\u212A.digitrade-admin.org", "l-x.relay.digitrade-admin.org&calc",
		"l-x.relay.digitrade-admin.org\x00",
		"K-x.relay.digitrade-admin.org", // KELVIN SIGN lower-cases to k
	}
	for _, h := range hosts {
		tok := "ABCDE-FGHJK@" + h
		_, _, err := SplitPairToken(tok)
		wantRefusal(t, err, CodePairRelayRefused, h)
	}
	// the very token is not echoed either
	_, _, err := SplitPairToken("ABCDE-FGHJK@evil.example")
	wantRefusal(t, err, CodePairRelayRefused, "ABCDE-FGHJK@evil.example")
}

func TestRelayArg(t *testing.T) {
	ok := map[string]string{
		"l-groopy.relay.digitrade-admin.org":            "wss://l-groopy.relay.digitrade-admin.org/link",
		"LINK.digitrade-admin.org":                      "wss://link.digitrade-admin.org/link",
		"wss://l-groopy.relay.digitrade-admin.org/link": "wss://l-groopy.relay.digitrade-admin.org/link",
		"wss://link.digitrade-admin.org:443/link":       "wss://link.digitrade-admin.org/link",
	}
	for in, want := range ok {
		got, err := RelayArg(in)
		if err != nil || got != want {
			t.Errorf("RelayArg(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "ws://link.digitrade-admin.org/link", "https://link.digitrade-admin.org", "wss://evil.example/link",
		"wss://link.digitrade-admin.org/c/x", "wss://link.digitrade-admin.org/link?x=1",
		"wss://LINK.digitrade-admin.org/link", "evil.example",
	} {
		_, err := RelayArg(in)
		wantRefusal(t, err, CodePairRelayRefused, in)
	}
}

func TestRelayNamesAreOneRule(t *testing.T) {
	if !moveTarget.MatchString(HubRelayHost) {
		t.Error("the Hub's host does not match moveTarget")
	}
	if !moveTarget.MatchString("l-groopy." + ClientRelayZone) {
		t.Error("a client relay's host does not match moveTarget")
	}
	if moveTarget.MatchString(ClientRelayZone) {
		t.Error("the zone itself matches moveTarget")
	}
	if DefaultRelay != "wss://"+HubRelayHost+"/link" {
		t.Errorf("DefaultRelay = %q", DefaultRelay)
	}
}

// RelayHost is what pair and the preflight print of link.yaml's relay line, so into setup's log: the host, never a
// password. A line written by hand with no scheme does not parse as a URL; what stands before its last @ goes too.
func TestRelayHostNeverShowsCredentials(t *testing.T) {
	for in, want := range map[string]string{
		"wss://l-groopy.relay.digitrade-admin.org/link": "l-groopy.relay.digitrade-admin.org",
		"wss://user:s3cret@relay.example/link":          "relay.example",
		"wss://user:s3@cret@relay.example:8443/link":    "relay.example:8443",
		"ws://127.0.0.1:41234/link":                     "127.0.0.1:41234",
		"user:s3cret@relay.example/link":                "relay.example/link",
		"user:s3@cret@relay.example:8443/link":          "relay.example:8443/link",
		"s3cret@relay.example":                          "relay.example",
		"relay.example/link":                            "relay.example/link",
		"l-groopy.relay.digitrade-admin.org":            "l-groopy.relay.digitrade-admin.org",
		"wss://relay.example/link\x00\u05d0":            "wss://relay.example/link??", // a control byte: not a URL, the line as it is
		"rel\u05d0y.example":                            "rel?y.example",
		"":                                              "",
	} {
		got := RelayHost(in)
		if got != want {
			t.Errorf("RelayHost(%q) = %q, want %q", in, got, want)
		}
		if strings.Contains(got, "s3") || strings.Contains(got, "user") {
			t.Errorf("RelayHost(%q) = %q shows the line's credentials", in, got)
		}
	}
}
