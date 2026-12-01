//go:build windows

package dataacl

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// digi-mcp G-160: a folder the orders command creates is private from its first moment — owned by Administrators,
// protected, SYSTEM and Administrators only, handed down to what is created inside — and an existing one is never
// adopted.
func TestCreatePrivateDir(t *testing.T) {
	parent := longTemp(t)
	dir := filepath.Join(parent, "digiorders")
	if err := CreatePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	sd, ctl := kernelOf(t, dir)
	if ctl&windows.SE_DACL_PROTECTED == 0 {
		t.Errorf("the DACL is not protected: %s", sd)
	}
	if !strings.HasPrefix(sd, "O:BA") || !strings.Contains(sd, "(A;OICI;FA;;;SY)") || !strings.Contains(sd, "(A;OICI;FA;;;BA)") || strings.Count(sd, "(") != 2 {
		t.Errorf("the folder's owner and DACL = %s, want %s", sd, PrivateDirSDDL)
	}
	who, err := FolderWriters(dir)
	if err != nil || len(who) != 0 {
		t.Errorf("writers besides the administrators: %v %v", who, err)
	}
	// What is created inside inherits the same two entries, nothing from above.
	if err := os.WriteFile(filepath.Join(dir, "IMOVEIN.doc"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if fsd, _ := kernelOf(t, filepath.Join(dir, "IMOVEIN.doc")); strings.Contains(fsd, ";;;BU)") || strings.Contains(fsd, ";;;AU)") {
		t.Errorf("a file inside carries users' entries: %s", fsd)
	}
	if err := CreatePrivateDir(dir); !errors.Is(err, os.ErrExist) {
		t.Errorf("an existing folder: %v, want os.ErrExist", err)
	}
	if err := CreatePrivateDir(filepath.Join(parent, "missing", "child")); err == nil || errors.Is(err, os.ErrExist) {
		t.Errorf("a missing parent: %v, want a refusal", err)
	}
}
