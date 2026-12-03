package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/digitrade-e/digi-erp-connector/internal/link"
	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

type memSecrets map[string][]byte

func (m memSecrets) Get(k string) ([]byte, error) {
	if v, ok := m[k]; ok {
		return v, nil
	}
	return nil, link.ErrNoSecret
}
func (m memSecrets) Set(k string, v []byte) error { m[k] = v; return nil }

// Plan 094: a person at the server turns the shell on and off; nothing else writes link\shell.yaml.
func TestShellOnOffAtTheServer(t *testing.T) {
	store := &link.Store{Dir: t.TempDir(), Secrets: memSecrets{}}
	if o, err := store.LoadShellOptIn(); err != nil || o.Enabled {
		t.Fatalf("a new server: %+v %v", o, err)
	}
	if err := shellCommand(store, "on"); err != nil {
		t.Fatal(err)
	}
	o, err := store.LoadShellOptIn()
	if err != nil || !o.Enabled || o.EnabledBy == "" || o.EnabledAt == "" {
		t.Fatalf("after on: %+v %v", o, err)
	}
	if err := shellCommand(store, "status"); err != nil {
		t.Fatal(err)
	}
	if err := shellCommand(store, "off"); err != nil {
		t.Fatal(err)
	}
	if o, _ := store.LoadShellOptIn(); o.Enabled {
		t.Fatal("still on after off")
	}
	if err := shellCommand(store, "maybe"); err == nil {
		t.Fatal("an unknown op passed")
	}
}

// Setup on a first install: on --domain-controller --unless-decided records the domain-controller opt-in where nothing
// was decided, and leaves an off (or on) recorded before alone — an upgrade never turns on a shell a client turned off.
func TestShellOnFromSetup(t *testing.T) {
	store := &link.Store{Dir: t.TempDir(), Secrets: memSecrets{}}
	if err := shellCommand(store, "on", "--domain-controller", "--unless-decided"); err != nil {
		t.Fatal(err)
	}
	if o, err := store.LoadShellOptIn(); err != nil || !o.Enabled || !o.DomainController {
		t.Fatalf("a first install: %+v %v", o, err)
	}
	if err := shellCommand(store, "off"); err != nil {
		t.Fatal(err)
	}
	if err := shellCommand(store, "on", "--domain-controller", "--unless-decided"); err != nil {
		t.Fatal(err)
	}
	if o, _ := store.LoadShellOptIn(); o.Enabled {
		t.Fatal("an upgrade turned on a shell the client had turned off")
	}
	if err := shellCommand(store, "on", "--domain-controller"); err != nil { // a person at the server decides again
		t.Fatal(err)
	}
	if o, _ := store.LoadShellOptIn(); !o.Enabled || !o.DomainController {
		t.Fatalf("on by hand: %+v", o)
	}
	for _, bad := range [][]string{{"off", "--domain-controller"}, {"on", "--everything"}} {
		if err := shellCommand(store, bad[0], bad[1:]...); err == nil {
			t.Errorf("shell %v passed", bad)
		}
	}
}

// DIG-1760: while a shell lock is present for the box, shell off (and deleting the opt-in) is refused on the server.
func TestShellOffRefusedUnderALock(t *testing.T) {
	dir := t.TempDir()
	store := &link.Store{Dir: dir, Secrets: memSecrets{}}
	if err := store.SaveState(link.State{Box: "bfl-read"}); err != nil {
		t.Fatal(err)
	}
	// A lock file for this box (its signature is not what the CLI reads; ShellLockedLocally decodes the body).
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	sl, err := linkproto.SignShellLock(priv, "team-1", linkproto.ShellLock{Box: "bfl-read", Seq: 1, Locked: true, IssuedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(sl)
	if err := os.MkdirAll(filepath.Join(dir, "link"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "link", "shell-lock.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := shellCommand(store, "off"); err == nil {
		t.Fatal("shell off was allowed while a lock is present")
	}
	if o, _ := store.LoadShellOptIn(); o.Enabled {
		t.Fatal("the opt-in should be untouched")
	}
}
