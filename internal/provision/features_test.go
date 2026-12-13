package provision

import (
	"reflect"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/features"
	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

// featureInputs are the commands whose inputs a feature may name, and the type each one decodes its stdin into.
var featureInputs = map[string]reflect.Type{
	"apply":      reflect.TypeOf(Spec{}),
	"orders":     reflect.TypeOf(OrdersInput{}),
	"receipts":   reflect.TypeOf(ReceiptsInput{}),
	"documents":  reflect.TypeOf(DocumentsInput{}),
	"folder-acl": reflect.TypeOf(FolderACLInput{}),
	"state":      reflect.TypeOf(StateInput{}),
	"logs":       reflect.TypeOf(LogsInput{}),
	"verify":     reflect.TypeOf(VerifyInput{}),
	"upgrade":    reflect.TypeOf(linkproto.UpgradeSpec{}),
}

// Every input a feature of the build's list names (internal/features) is a field of that command's input: a feature
// whose field was renamed or removed fails here, before a release says it has it.
func TestFeatures_InputsAreTheCode(t *testing.T) {
	for _, f := range features.List {
		for _, in := range f.Inputs {
			cmd, path, _ := strings.Cut(in, ".")
			ty, ok := featureInputs[cmd]
			if !ok {
				t.Errorf("feature %s names input %s of command %s, which this test does not know: add the command's input type to featureInputs", f.Name, in, cmd)
				continue
			}
			if !features.HasInput(ty, path) {
				t.Errorf("feature %s names input %s, but %s has no field %s", f.Name, in, ty, path)
			}
		}
	}
}
