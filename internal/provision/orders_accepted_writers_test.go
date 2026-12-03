package provision

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The owner's decision (2026-12-03): behind the link an importer others can change runs once a person accepted its
// writers by name (importer.acceptedWriters): allowWritable alone is refused, a writer the list misses is refused, and
// the list accepted is what config.yaml keeps (hasImporterAcceptedWriters) for the daemon's guard.
func TestOrders_AcceptedImporterWritersBehindTheLink(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	linkBox(t, sys)
	bat := filepath.Join(longTempDir(t), "digi.bat")
	if err := os.WriteFile(bat, []byte("@echo off\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sys.writers = map[string][]string{bat: {"Everyone", `BUILTIN\Users`}}
	env := testEnv(sys, fdb)
	run := func(cs string, accepted ...string) (*ApplyResult, error) {
		imp := &ImporterSpec{Mode: "bat", HasBatFile: bat, AllowWritable: true, AcceptedWriters: accepted}
		return ApplyOrders(context.Background(), env, OrdersInput{Version: 1, ChangeSet: cs, Importer: imp}, false)
	}

	if _, err := run("cs-orders-acc-1"); err == nil {
		t.Fatal("allowWritable without acceptedWriters passed behind the link")
	} else {
		wantRefusal(t, err, CodeImporterNotERP)
	}
	if _, err := run("cs-orders-acc-2", "Everyone"); err == nil {
		t.Fatal("a writer acceptedWriters does not name passed")
	} else if r := wantRefusal(t, err, CodeImporterWritable); !strings.Contains(r.Message, `BUILTIN\Users`) {
		t.Errorf("refusal %q does not name the writer left out", r.Message)
	}

	res, err := run("cs-orders-acc-3", "everyone", `BUILTIN\Users`, "Everyone")
	if err != nil {
		t.Fatalf("every writer accepted: %v", err)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "(accepted)") {
		t.Errorf("warnings %q", res.Warnings)
	}
	cfg, _ := readConfig(t, sys.dir)
	if cfg.HasBatFile != bat || !slices.Equal(cfg.HasImporterAcceptedWriters, []string{`BUILTIN\Users`, "everyone"}) {
		t.Fatalf("config.yaml: hasBatFile %q, accepted %q", cfg.HasBatFile, cfg.HasImporterAcceptedWriters)
	}

	// An importer set again without allowWritable clears the acceptance.
	sys.writers = map[string][]string{}
	if _, err := ApplyOrders(context.Background(), env, OrdersInput{Version: 1, ChangeSet: "cs-orders-acc-4",
		Importer: &ImporterSpec{Mode: "bat", HasBatFile: bat}}, false); err != nil {
		t.Fatalf("a locked importer: %v", err)
	}
	if cfg, _ := readConfig(t, sys.dir); len(cfg.HasImporterAcceptedWriters) != 0 {
		t.Fatalf("the acceptance stayed: %q", cfg.HasImporterAcceptedWriters)
	}
}
