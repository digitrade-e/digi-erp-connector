package link

import (
	"net/url"
	"strings"

	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

// HubRelayHost is the Hub relay's own name; ClientRelayZone the zone a client's VM relay is one label under.
const (
	HubRelayHost    = "link.digitrade-admin.org"
	ClientRelayZone = "relay.digitrade-admin.org"
)

// CodePairRelayRefused: the host of a pairing token, or preflight's --relay, is not a relay's own name.
const CodePairRelayRefused = "pair_relay_refused"

// RelayOfHost is wss://<host>/link for a relay's own name, any case, surrounding space ignored. Every byte must be
// A-Z a-z 0-9 - . before case folding, so a character that lower-cases into one (U+212A KELVIN SIGN) is refused; the
// name rule itself is moveTarget's, the one relay-move uses.
func RelayOfHost(host string) (string, error) {
	host = strings.TrimSpace(host)
	for i := 0; i < len(host); i++ {
		c := host[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return "", &linkproto.Refusal{Code: CodePairRelayRefused}
		}
	}
	host = strings.ToLower(host)
	if !moveTarget.MatchString(host) {
		return "", &linkproto.Refusal{Code: CodePairRelayRefused}
	}
	return "wss://" + host + "/link", nil
}

// RelayArg is preflight's --relay value as a relay URL: a relay's own name, or wss://<name>/link (exactly what
// relay-move takes).
func RelayArg(v string) (string, error) {
	if strings.Contains(v, "://") {
		u, err := validMoveTarget(v)
		if err != nil {
			return "", &linkproto.Refusal{Code: CodePairRelayRefused}
		}
		return u, nil
	}
	return RelayOfHost(v)
}

// RelayHost is a relay URL's host for a message, never its credentials. A line that names no host (a relay line
// written by hand, with no scheme) is shown as it is from after its last @: what stands before one may be a password.
// A byte outside printable ASCII is shown as ?: setup shows these messages through an AnsiString.
func RelayHost(relay string) string {
	host := withoutCredentials(relay)
	if u, err := url.Parse(host); err == nil && u.Host != "" {
		host = u.Host
	} else if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return '?'
		}
		return r
	}, host)
}

// SplitPairToken splits CODE or CODE@<relay host>. code is ABCDE-FGHJK; relay is "" for a bare code, else the relay's
// wss URL. Nothing is looked up, dialled, read or written, and no error carries the input.
func SplitPairToken(token string) (code, relay string, err error) {
	rawCode, host, hasHost := strings.Cut(token, "@")
	norm, err := linkproto.NormalizePairCode(rawCode)
	if err != nil {
		return "", "", &linkproto.Refusal{Code: linkproto.CodeBadPairCode}
	}
	code = norm[:5] + "-" + norm[5:]
	if !hasHost {
		return code, "", nil
	}
	relay, err = RelayOfHost(host)
	if err != nil {
		return "", "", err
	}
	return code, relay, nil
}
