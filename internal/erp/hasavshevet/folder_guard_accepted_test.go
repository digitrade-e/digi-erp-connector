package hasavshevet

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/platform/dataacl"
)

// The owner's decision (2026-12-03): the order importer's writers a person accepted (config
// hasImporterAcceptedWriters) are not counted behind the link; any other writer still refuses it.
func TestFolderGuard_AcceptedImporterWriters(t *testing.T) {
	b := newGuardBox(t)
	b.cfg.HasBatFile = filepath.Join(filepath.Dir(b.cfg.SendOrderDir), "Hash7", "digi.bat")
	b.cfg.SendOrderPickupDir, b.cfg.SendOrderFormat = "", ""
	everyone := dataacl.Writer{SID: "S-1-1-0", Name: "Everyone"}
	b.who = map[string][]dataacl.Writer{"digi.bat": {everyone, usersW}}
	b.cfg.HasImporterAcceptedWriters = []string{"everyone", `BUILTIN\Users`}
	g := b.guard(true)
	g.checkAll()
	if err := g.Allowed(KeyOrderImporter); err != nil {
		t.Fatalf("the accepted writers: %v, want run", err)
	}
	if !b.log.warned("accepted by a person") {
		t.Errorf("no warning naming the accepted writers")
	}

	// Another account gains write: refused again, naming it.
	b.who["digi.bat"] = append(b.who["digi.bat"], schedulerW)
	g = b.guard(true)
	g.checkAll()
	if err := g.Allowed(KeyOrderImporter); !errors.Is(err, ErrImporterWritable) || !strings.Contains(err.Error(), schedulerW.Name) {
		t.Fatalf("a writer nobody accepted: %v, want IMPORTER_WRITABLE naming it", err)
	}

	// Only part of them accepted: the rest still refuses.
	b.who["digi.bat"] = []dataacl.Writer{everyone, usersW}
	b.cfg.HasImporterAcceptedWriters = []string{"Everyone"}
	g = b.guard(true)
	g.checkAll()
	if err := g.Allowed(KeyOrderImporter); !errors.Is(err, ErrImporterWritable) {
		t.Fatalf("Users not accepted: %v, want IMPORTER_WRITABLE", err)
	}
}
