package link

import (
	"slices"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/features"
)

// The build's feature list (internal/features, published as FEATURES and signed with SHA256SUMS by the team key's
// holder) is held to the link's fixed command set: every command a feature names is in it, and every command in it is
// P1's or claimed by exactly one feature. A command added without its feature fails here, and digi-mcp would never
// know the build has it.
func TestFeatures_CoverTheCommandSet(t *testing.T) {
	all := map[string]bool{}
	for name := range commands {
		all[name] = true
	}
	for name := range selfCommands {
		all[name] = true
	}
	claimed := map[string]string{}
	for _, f := range features.List {
		for _, c := range f.Commands {
			if !all[c] {
				t.Errorf("feature %s names command %s, which the link does not run", f.Name, c)
			}
			if other, dup := claimed[c]; dup {
				t.Errorf("command %s is claimed by %s and %s", c, other, f.Name)
			}
			claimed[c] = f.Name
		}
	}
	for c := range all {
		if !slices.Contains(features.BaseCommands, c) && claimed[c] == "" {
			t.Errorf("the link runs command %s, but no feature in internal/features names it: add it to the feature it belongs to (or a new one)", c)
		}
	}
	for _, c := range features.BaseCommands {
		if !all[c] {
			t.Errorf("P1's command %s is not in the link's set", c)
		}
	}
}
