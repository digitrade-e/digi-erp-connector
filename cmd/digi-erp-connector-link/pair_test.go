package main

import (
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/link"
)

// Plan 103: what pair prints (and setup shows) names the relay the code is redeemed at, and never the code.
func TestPairMessage(t *testing.T) {
	const (
		stored      = "Pairing code stored. The link redeems it at l-groopy.relay.digitrade-admin.org (outbound HTTPS, port 443).\n"
		replaced    = "link.yaml named l-old.relay.digitrade-admin.org before; it now names l-groopy.relay.digitrade-admin.org.\n"
		fingerprint = "Read this fingerprint to Digitrade:\n\n    AAAA-BBBB\n\n"
	)
	p := link.Paired{Fingerprint: "AAAA-BBBB", Relay: "wss://l-groopy.relay.digitrade-admin.org/link"}
	plain := pairMessage(p)
	if plain != stored+fingerprint {
		t.Fatalf("pair said:\n%s", plain)
	}
	p.Replaced = "wss://l-old.relay.digitrade-admin.org/link"
	moved := pairMessage(p)
	if moved != stored+replaced+fingerprint {
		t.Fatalf("pair, replacing a relay, said:\n%s", moved)
	}
	// a relay line written by hand: no host to name, and a byte setup's AnsiString cannot hold
	odd := pairMessage(link.Paired{Fingerprint: "AAAA-BBBB", Relay: "rel\u00e9"})
	if !strings.HasPrefix(odd, "Pairing code stored. The link redeems it at rel? (outbound") {
		t.Fatalf("pair, on a relay line that is no URL, said:\n%s", odd)
	}
	for _, msg := range []string{plain, moved, odd} {
		for i := 0; i < len(msg); i++ {
			if msg[i] >= 0x80 {
				t.Fatalf("byte %d of the message is not ASCII (setup shows it through an AnsiString):\n%s", i, msg)
			}
		}
		if strings.Contains(msg, "ABCDE") {
			t.Fatalf("the message holds the pairing code:\n%s", msg)
		}
	}
}
