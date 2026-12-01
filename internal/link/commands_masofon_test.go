package link

import (
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

// The masofon-profile commands: fixed argv, no argument taken; a reviewed
// change (TestTheFixedCommandSet counts them). Not sealed: no secret.
func TestMasofonProfileCommands(t *testing.T) {
	tests := []struct {
		command string
		args    []string
		argv    string // "" = refused (malformed)
	}{
		{"masofon-profile-check", nil, "masofon-profile --check --spec -"},
		{"masofon-profile", nil, "masofon-profile --spec -"},
		{"masofon-profile", []string{"--check"}, ""},
		{"masofon-profile", []string{`C:\Hash7\x.bat`}, ""},
	}
	for _, tc := range tests {
		argv, err := Argv(linkproto.Envelope{Command: tc.command, Args: tc.args})
		switch {
		case tc.argv == "" && err == nil:
			t.Errorf("%s %v: ran %v, want refused", tc.command, tc.args, argv)
		case tc.argv != "" && (err != nil || strings.Join(argv, " ") != tc.argv):
			t.Errorf("%s %v = %v %v, want %q", tc.command, tc.args, argv, err, tc.argv)
		}
	}
	for name := range provisionCommandsMasofon {
		if MustBeSealed(name) {
			t.Errorf("%s must not require sealing: it carries no secret", name)
		}
	}
}
