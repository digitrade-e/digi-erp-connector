package features

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestList_NamesAndShape(t *testing.T) {
	seen := map[string]bool{}
	for _, f := range List {
		if !NameShape.MatchString(f.Name) || seen[f.Name] {
			t.Errorf("feature %q: a name of its own, %s", f.Name, NameShape)
		}
		seen[f.Name] = true
		if len(f.Commands) == 0 && len(f.Inputs) == 0 && strings.TrimSpace(f.Other) == "" {
			t.Errorf("feature %s names no command, no input and nothing else: what does it add?", f.Name)
		}
		for _, in := range f.Inputs {
			if cmd, path, ok := strings.Cut(in, "."); !ok || cmd == "" || path == "" {
				t.Errorf("feature %s: input %q is not <command>.<json path>", f.Name, in)
			}
		}
		for _, c := range f.Commands {
			if slices.Contains(BaseCommands, c) {
				t.Errorf("feature %s claims P1's command %s", f.Name, c)
			}
		}
	}
}

// The first list published is the one digi-mcp pinned for v1.0.49 by hand (digests.toml): a release built from this
// code without a change to it must sign the same features.
func TestList_StartsWithTheHandPinnedV1049(t *testing.T) {
	v1049 := []string{"options", "options_cmd", "link", "auth", "service", "db", "dbless", "daemon", "logs", "state", "link_status",
		"firewall_remove", "upgrade_link", "receipts", "orders", "receipt_seed", "doc_rules", "folder_acl", "auto_upgrade", "inflight",
		"folder_acl_carry_over", "order_import", "masofon_read", "shell", "receipt_import", "masofon_profile"}
	names := Names()
	if len(names) < len(v1049) || !slices.Equal(names[:len(v1049)], v1049) {
		t.Fatalf("the list must start with v1.0.49's pinned features, in order:\n got %v\nwant %v…", names, v1049)
	}
}

func TestFile(t *testing.T) {
	b := File()
	if !bytes.HasSuffix(b, []byte("\n")) || bytes.Contains(b, []byte("\r")) {
		t.Fatalf("FEATURES is one name per line, LF, a trailing newline: %q", b)
	}
	if got := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"); !slices.Equal(got, Names()) {
		t.Fatalf("FEATURES lines %v, want %v", got, Names())
	}
}

func TestHasInput(t *testing.T) {
	type inner struct {
		Mode string `json:"mode,omitempty"`
	}
	type Embedded struct {
		Shared string `json:"shared"`
	}
	type spec struct {
		Embedded
		DB      inner    `json:"db"`
		Opt     *inner   `json:"opt,omitempty"`
		List    []*inner `json:"list"`
		Skipped string   `json:"-"`
		Plain   int
	}
	ty := reflect.TypeOf(spec{})
	for path, want := range map[string]bool{"db.mode": true, "opt.mode": true, "list.mode": true, "shared": true, "Plain": true,
		"db": true, "db.other": false, "Skipped": false, "-": false, "mode": false, "shared.x": false} {
		if got := HasInput(ty, path); got != want {
			t.Errorf("HasInput(%s) = %v, want %v", path, got, want)
		}
	}
}
