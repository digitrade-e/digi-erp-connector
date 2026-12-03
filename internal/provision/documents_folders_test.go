package provision

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// digi-mcp G-259: the receipts and documents commands create their missing
// folders and lock down a folder others can write to before they bind it, as
// the orders command does (orders_folders_test.go): the same private
// creation, folder-acl's plan and guards, the change set's pre-image, and
// restore <changeSet> putting it all back.

func lockdownCalls(sys *fakeSys) bool {
	return slices.ContainsFunc(sys.calls, func(c string) bool { return strings.HasPrefix(c, "lockdown:") })
}

func mkdirCalls(sys *fakeSys) bool {
	return slices.ContainsFunc(sys.calls, func(c string) bool { return strings.HasPrefix(c, "mkdir-private:") })
}

// receiptBat is a receipt importer outside the receipt folder, one only the administrators can change.
func receiptBat(t *testing.T) string {
	t.Helper()
	return touch(t, filepath.Join(mkdir(t, "kupain-import"), "import_kupain.bat"))
}

// A missing receipt folder is created by the receipts command itself, private,
// every missing level top-down; --check names it and creates nothing; restore
// removes it while it is empty and puts config.yaml back.
func TestReceipts_EnsureFolders(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	linkBox(t, sys)
	env := testEnv(sys, fdb)
	root := mkdir(t, "C")
	top := filepath.Join(root, "digitrade")
	kupain := filepath.Join(top, "kupain")
	bat := receiptBat(t)
	_, before := readConfig(t, sys.dir)
	in := receiptsInput(func(in *ReceiptsInput) {
		in.SendReceiptDir, in.HasReceiptBatFile = &kupain, &bat
		in.EnsureFolders = []string{FolderRoleSendReceiptDir}
	})

	without := in
	without.EnsureFolders = nil
	_, err := ApplyReceipts(context.Background(), env, without, false)
	wantRefusal(t, err, CodeReceiptDirMissing) // as before

	chk, err := ApplyReceipts(context.Background(), env, in, true)
	if err != nil || chk.Check == nil || !slices.Equal(chk.Check.Create, []string{top, kupain}) || !chk.Check.Restart {
		t.Fatalf("--check: %+v %v", chk.Check, err)
	}
	if _, err := os.Stat(top); !errors.Is(err, os.ErrNotExist) || mkdirCalls(sys) {
		t.Fatalf("--check created a folder: %v", sys.calls)
	}

	sys.calls = nil
	res, err := ApplyReceipts(context.Background(), env, in, false)
	if err != nil || !res.Restarted || !slices.Equal(res.Created, []string{top, kupain}) {
		t.Fatalf("apply: %+v %v", res, err)
	}
	at := func(c string) int { return slices.Index(sys.calls, c) }
	if at("mkdir-private:digitrade") < 0 || at("mkdir-private:digitrade") > at("mkdir-private:kupain") || at("mkdir-private:kupain") > at("stop") {
		t.Errorf("calls %v: each level created top-down, before the restart", sys.calls)
	}
	if after, _ := readConfig(t, sys.dir); after.SendReceiptDir != kupain {
		t.Errorf("config %+v", after)
	}
	pre, err := loadPreimage(preimageDir(sys.dir, in.ChangeSet))
	if err != nil || len(pre.m.Folders) != 2 || !pre.m.Folders[0].Created || pre.m.Folders[0].Path != top {
		t.Fatalf("the change set's pre-image folders %+v %v", pre.m.Folders, err)
	}

	sys.calls = nil
	if res, err := ApplyReceipts(context.Background(), env, in, false); err != nil || len(res.Created) != 0 {
		t.Fatalf("a re-run: %+v %v", res, err)
	}

	if _, err := Restore(context.Background(), env, RestoreInput{ChangeSet: in.ChangeSet}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, now := readConfig(t, sys.dir); !bytes.Equal(now, before) {
		t.Error("config.yaml is not the one before")
	}
	if _, err := os.Stat(top); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the created %s is still there: %v", top, err)
	}
}

// A receipt folder others can write to is locked down by the receipts command
// before it is bound — behind the link, where allowWritable is refused. The
// lock-down is folder-acl's: its plan on --check, its pre-image under
// sendReceiptDir (folder-acl restore takes it once bound), restore
// <changeSet> puts the ACL and config.yaml back.
func TestReceipts_LockdownBindsAWritableReceiptFolder(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	linkBox(t, sys)
	env := testEnv(sys, fdb)
	kupain := mkdir(t, "kupain")
	bat := receiptBat(t)
	sys.writers = map[string][]string{kupain: {usersWrite}}
	_, before := readConfig(t, sys.dir)
	bind := receiptsInput(func(in *ReceiptsInput) { in.SendReceiptDir, in.HasReceiptBatFile = &kupain, &bat })
	_, err := ApplyReceipts(context.Background(), env, bind, false)
	wantRefusal(t, err, CodeFolderWritable) // the dead end G-259 names

	lock := bind
	lock.Lockdown = []string{FolderRoleSendReceiptDir}
	chk, err := ApplyReceipts(context.Background(), env, lock, true)
	if err != nil || chk.FolderACL == nil || len(chk.FolderACL.Folders) != 1 || chk.Check == nil || !chk.Check.Restart {
		t.Fatalf("--check: %+v %v", chk, err)
	}
	if f := chk.FolderACL.Folders[0]; f.Name != FolderRoleSendReceiptDir || f.Path != kupain || f.Preimage != "" || f.Principals[0].After != "read" {
		t.Errorf("--check folder %+v", f)
	}
	if lockdownCalls(sys) {
		t.Fatalf("--check locked down: %v", sys.calls)
	}

	sys.calls = nil
	res, err := ApplyReceipts(context.Background(), env, lock, false)
	if err != nil || !res.Restarted || res.FolderACL == nil || res.FolderACL.Folders[0].Preimage == "" {
		t.Fatalf("apply: %+v %v", res, err)
	}
	sha := res.FolderACL.Folders[0].Preimage
	at := func(c string) int { return slices.Index(sys.calls, c) }
	if at("lockdown:kupain") < 0 || at("protect") > at("lockdown:kupain") || at("lockdown:kupain") > at("stop") {
		t.Errorf("calls %v: the lock-down before the folder is bound and the service restarted", sys.calls)
	}
	if after, _ := readConfig(t, sys.dir); after.SendReceiptDir != kupain {
		t.Errorf("not bound: %+v", after)
	}
	if _, err := ApplyFolderACL(context.Background(), env, aclIn("restore", func(in *FolderACLInput) { in.Folder, in.Preimage = FolderRoleSendReceiptDir, sha }), true); err != nil {
		t.Fatalf("folder-acl restore --check of the receipt folder: %v", err)
	}

	sys.calls = nil
	if _, err := Restore(context.Background(), env, RestoreInput{ChangeSet: lock.ChangeSet}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !slices.Contains(sys.calls, "restore-acl:kupain") || sys.folderSD[kupain] != "O:S-1-5-21-0-0-0-1001D:AI(A;OICIID;0x1301bf;;;BU)" {
		t.Errorf("the ACL was not put back: %v %q", sys.calls, sys.folderSD[kupain])
	}
	if _, now := readConfig(t, sys.dir); !bytes.Equal(now, before) {
		t.Error("config.yaml is not the one before")
	}
}

// The receipts command's folder guards: the importer's BAT in the folder keeps
// folder-acl's refusal; one only the administrators can write to is left alone.
func TestReceipts_Lockdown_Guards(t *testing.T) {
	t.Run("not needed", func(t *testing.T) {
		sys, fdb, _ := handInstallBox(t)
		kupain, bat := mkdir(t, "kupain"), receiptBat(t)
		res, err := ApplyReceipts(context.Background(), testEnv(sys, fdb), receiptsInput(func(in *ReceiptsInput) {
			in.SendReceiptDir, in.HasReceiptBatFile, in.Lockdown = &kupain, &bat, []string{FolderRoleSendReceiptDir}
		}), false)
		if err != nil || !warned(res, "lockdown_not_needed: sendReceiptDir") || lockdownCalls(sys) {
			t.Fatalf("%+v %v (calls %v)", res, err, sys.calls)
		}
	})
	t.Run("the importer's BAT in it", func(t *testing.T) {
		sys, fdb, _ := handInstallBox(t)
		linkBox(t, sys)
		kupain := mkdir(t, "kupain")
		bat := touch(t, filepath.Join(kupain, "import_kupain.bat"))
		sys.writers = map[string][]string{kupain: {usersWrite}}
		_, before := readConfig(t, sys.dir)
		res, err := ApplyReceipts(context.Background(), testEnv(sys, fdb), receiptsInput(func(in *ReceiptsInput) {
			in.SendReceiptDir, in.HasReceiptBatFile, in.Lockdown = &kupain, &bat, []string{FolderRoleSendReceiptDir}
		}), false)
		wantRefusal(t, err, CodeFolderHasExecutables)
		if _, after := readConfig(t, sys.dir); !bytes.Equal(before, after) || res.Restarted || lockdownCalls(sys) {
			t.Errorf("work was done before the refusal: %+v (calls %v)", res, sys.calls)
		}
		if _, err := os.Stat(folderACLDir(sys.dir)); !errors.Is(err, os.ErrNotExist) {
			t.Error("a pre-image was recorded before the refusal")
		}
	})
}

func TestReceipts_FolderInputRefusals(t *testing.T) {
	sys, env, _ := countersBox(t)
	kupain := mkdir(t, "kupain")
	for name, tc := range map[string]struct {
		in   ReceiptsInput
		code string
	}{
		"a path":           {receiptsInput(func(in *ReceiptsInput) { in.EnsureFolders = []string{`C:\kupain`} }), CodeSpecInvalid},
		"twice":            {receiptsInput(func(in *ReceiptsInput) { in.Lockdown = []string{"sendReceiptDir", "sendReceiptDir"} }), CodeSpecInvalid},
		"an order folder":  {receiptsInput(func(in *ReceiptsInput) { in.Lockdown = []string{"pickup"} }), CodeSpecInvalid},
		"carryOver alone":  {receiptsInput(func(in *ReceiptsInput) { in.EnsureFolders, in.CarryOver = []string{"sendReceiptDir"}, true }), CodeSpecInvalid},
		"no receipts":      {receiptsInput(func(in *ReceiptsInput) { in.Lockdown = []string{"sendReceiptDir"} }), CodeFolderUnknown},
		"ensure, no dir":   {receiptsInput(func(in *ReceiptsInput) { in.EnsureFolders = []string{"sendReceiptDir"} }), CodeFolderUnknown},
		"carryOver no dir": {receiptsInput(func(in *ReceiptsInput) { in.Lockdown, in.CarryOver = []string{"sendReceiptDir"}, true }), CodeFolderUnknown},
	} {
		_, err := ApplyReceipts(context.Background(), env, tc.in, false)
		if r := (*Refusal)(nil); !errors.As(err, &r) || r.Code != tc.code {
			t.Errorf("%s: %v, want %s", name, err, tc.code)
		}
	}
	// A receipt folder the documents command bound is that command's to name — even with a sendReceiptDir still set
	// (the receipt folder is the typed folder then, never sendReceiptDir's).
	legacy, bat := mkdir(t, "kupain-legacy"), receiptBat(t)
	if _, err := ApplyReceipts(context.Background(), env, receiptsInput(func(in *ReceiptsInput) {
		in.ChangeSet, in.SendReceiptDir, in.HasReceiptBatFile = "cs-receipts-r0", &legacy, &bat
	}), false); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyDocuments(context.Background(), env, docsIn(func(in *DocumentsInput) {
		in.ChangeSet = "cs-documents-r1"
		in.Folders = map[string]*FolderInput{"herp_receipts": {Kind: "receipts", Path: kupain, NamePattern: "KUPAIN_{n}.doc"}}
		in.Receipts = &DocumentsReceiptsInput{Folder: strp("herp_receipts"), Counter: strp("receipts")}
	}), false); err != nil {
		t.Fatal(err)
	}
	sys.writers = map[string][]string{kupain: {usersWrite}}
	sys.calls = nil
	_, err := ApplyReceipts(context.Background(), env, receiptsInput(func(in *ReceiptsInput) { in.Lockdown = []string{"sendReceiptDir"} }), false)
	if r := wantRefusal(t, err, CodeFolderUnknown); !strings.Contains(r.Fix, "herp_receipts") || !strings.Contains(r.Fix, "documents") {
		t.Errorf("the fix does not name the documents command's key: %+v", r)
	}
	if lockdownCalls(sys) || slices.Contains(sys.calls, "plan-lockdown:kupain") {
		t.Errorf("the typed folder was planned under sendReceiptDir: %v", sys.calls)
	}
}

// A missing typed folder is created by the documents command itself; restore
// removes it while it is empty.
func TestDocuments_EnsureFolders(t *testing.T) {
	sys, env, _ := countersBox(t)
	linkBox(t, sys)
	root := mkdir(t, "C")
	top := filepath.Join(root, "digitrade")
	herp := filepath.Join(top, "herp")
	_, before := readConfig(t, sys.dir)
	in := docsIn(func(in *DocumentsInput) {
		in.Folders = map[string]*FolderInput{"herp": {Kind: "orders", Path: herp, NamePattern: "IMOVEIN_{n}.doc", Layout: "legacy"}}
		in.EnsureFolders = []string{"herp"}
	})

	without := in
	without.EnsureFolders = nil
	_, err := ApplyDocuments(context.Background(), env, without, false)
	wantRefusal(t, err, CodeFolderMissing) // as before

	chk, err := ApplyDocuments(context.Background(), env, in, true)
	if err != nil || chk.Check == nil || !slices.Equal(chk.Check.Create, []string{top, herp}) || !chk.Check.Restart || mkdirCalls(sys) {
		t.Fatalf("--check: %+v %v (calls %v)", chk.Check, err, sys.calls)
	}

	sys.calls = nil
	res, err := ApplyDocuments(context.Background(), env, in, false)
	if err != nil || !res.Restarted || !slices.Equal(res.Created, []string{top, herp}) {
		t.Fatalf("apply: %+v %v", res, err)
	}
	if after, _ := readConfig(t, sys.dir); after.Documents.Folders["herp"].Path != herp {
		t.Errorf("not set: %+v", after.Documents)
	}
	if _, err := Restore(context.Background(), env, RestoreInput{ChangeSet: in.ChangeSet}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, now := readConfig(t, sys.dir); !bytes.Equal(now, before) {
		t.Error("config.yaml is not the one before")
	}
	if _, err := os.Stat(top); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the created %s is still there: %v", top, err)
	}
}

// bflstore's herp (G-259): a typed folder others can write to is locked down
// by the documents command before it is set — behind the link — and folder-acl
// restore takes the pre-image by the folder's key once it is set.
func TestDocuments_LockdownBindsAWritableTypedFolder(t *testing.T) {
	sys, env, _ := countersBox(t)
	linkBox(t, sys)
	herp := mkdir(t, "herp")
	sys.writers = map[string][]string{herp: {usersWrite}}
	_, before := readConfig(t, sys.dir)
	set := docsIn(func(in *DocumentsInput) {
		in.Folders = map[string]*FolderInput{"herp": {Kind: "orders", Path: herp, NamePattern: "IMOVEIN_{n}.doc", Layout: "legacy"}}
	})
	_, err := ApplyDocuments(context.Background(), env, set, false)
	wantRefusal(t, err, CodeFolderWritable)

	lock := set
	lock.Lockdown = []string{"herp"}
	chk, err := ApplyDocuments(context.Background(), env, lock, true)
	if err != nil || chk.FolderACL == nil || len(chk.FolderACL.Folders) != 1 || chk.FolderACL.Folders[0].Name != "herp" || lockdownCalls(sys) {
		t.Fatalf("--check: %+v %v (calls %v)", chk, err, sys.calls)
	}

	sys.calls = nil
	res, err := ApplyDocuments(context.Background(), env, lock, false)
	if err != nil || !res.Restarted || res.FolderACL == nil || res.FolderACL.Folders[0].Preimage == "" {
		t.Fatalf("apply: %+v %v", res, err)
	}
	at := func(c string) int { return slices.Index(sys.calls, c) }
	if at("lockdown:herp") < 0 || at("lockdown:herp") > at("stop") {
		t.Errorf("calls %v: the lock-down before the restart", sys.calls)
	}
	sha := res.FolderACL.Folders[0].Preimage
	if _, err := ApplyFolderACL(context.Background(), env, aclIn("restore", func(in *FolderACLInput) { in.Folder, in.Preimage = "herp", sha }), true); err != nil {
		t.Fatalf("folder-acl restore --check by the key: %v", err)
	}
	st, err := State(context.Background(), env, StateInput{})
	if err != nil || slices.ContainsFunc(st.WritableFolders, func(w StateWritableFolder) bool { return w.Path == herp }) {
		t.Errorf("herp still writable: %+v %v", st.WritableFolders, err)
	}

	sys.calls = nil
	if _, err := Restore(context.Background(), env, RestoreInput{ChangeSet: lock.ChangeSet}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !slices.Contains(sys.calls, "restore-acl:herp") || sys.folderSD[herp] != "O:S-1-5-21-0-0-0-1001D:AI(A;OICIID;0x1301bf;;;BU)" {
		t.Errorf("the ACL was not put back: %v %q", sys.calls, sys.folderSD[herp])
	}
	if _, now := readConfig(t, sys.dir); !bytes.Equal(now, before) {
		t.Error("config.yaml is not the one before")
	}
}

// The receipt binding to a typed folder others can write to: the documents
// command's lockdown names its key, set earlier, and binds it.
func TestDocuments_LockdownTheReceiptBinding(t *testing.T) {
	sys, env, _ := countersBox(t)
	kupain := mkdir(t, "kupain")
	sys.writers = map[string][]string{kupain: {usersWrite}}
	// Set over WinRM with allowWritable, not bound yet.
	if _, err := ApplyDocuments(context.Background(), env, docsIn(func(in *DocumentsInput) {
		in.ChangeSet, in.AllowWritable = "cs-documents-b1", true
		in.Folders = map[string]*FolderInput{"herp_receipts": {Kind: "receipts", Path: kupain, NamePattern: "KUPAIN_{n}.doc"}}
	}), false); err != nil {
		t.Fatal(err)
	}
	linkBox(t, sys)
	bind := docsIn(func(in *DocumentsInput) {
		in.ChangeSet = "cs-documents-b2"
		in.Receipts = &DocumentsReceiptsInput{Folder: strp("herp_receipts"), Counter: strp("receipts")}
	})
	_, err := ApplyDocuments(context.Background(), env, bind, false)
	wantRefusal(t, err, CodeFolderWritable)

	bind.Lockdown = []string{"herp_receipts"}
	sys.calls = nil
	res, err := ApplyDocuments(context.Background(), env, bind, false)
	if err != nil || res.FolderACL == nil || len(res.FolderACL.Folders) != 1 || res.FolderACL.Folders[0].Name != "herp_receipts" || !slices.Contains(sys.calls, "lockdown:kupain") {
		t.Fatalf("%+v %v (calls %v)", res, err, sys.calls)
	}
	if after, _ := readConfig(t, sys.dir); after.Documents.Receipts.Folder != "herp_receipts" {
		t.Errorf("not bound: %+v", after.Documents.Receipts)
	}
}

// The documents command's folder guards are folder-acl's; one only the
// administrators can write to is left as it is.
func TestDocuments_Lockdown_Guards(t *testing.T) {
	t.Run("not needed", func(t *testing.T) {
		sys, env, _ := countersBox(t)
		herp := mkdir(t, "herp")
		res, err := ApplyDocuments(context.Background(), env, docsIn(func(in *DocumentsInput) {
			in.Folders = map[string]*FolderInput{"herp": {Kind: "orders", Path: herp, NamePattern: "IMOVEIN_{n}.doc", Layout: "legacy"}}
			in.Lockdown = []string{"herp"}
		}), false)
		if err != nil || !warned(res, "lockdown_not_needed: herp") || lockdownCalls(sys) {
			t.Fatalf("%+v %v (calls %v)", res, err, sys.calls)
		}
	})
	t.Run("programs in it", func(t *testing.T) {
		sys, env, _ := countersBox(t)
		linkBox(t, sys)
		herp := mkdir(t, "herp")
		sys.writers = map[string][]string{herp: {usersWrite}}
		sys.executables = map[string][]string{herp: {"run.bat"}}
		_, before := readConfig(t, sys.dir)
		res, err := ApplyDocuments(context.Background(), env, docsIn(func(in *DocumentsInput) {
			in.Folders = map[string]*FolderInput{"herp": {Kind: "orders", Path: herp, NamePattern: "IMOVEIN_{n}.doc", Layout: "legacy"}}
			in.Lockdown = []string{"herp"}
		}), false)
		wantRefusal(t, err, CodeFolderHasExecutables)
		if _, after := readConfig(t, sys.dir); !bytes.Equal(before, after) || res.Restarted || lockdownCalls(sys) {
			t.Errorf("work was done before the refusal: %+v (calls %v)", res, sys.calls)
		}
	})
	t.Run("a kept folder locked down alone", func(t *testing.T) {
		sys, env, _ := countersBox(t)
		herp := mkdir(t, "herp")
		if _, err := ApplyDocuments(context.Background(), env, docsIn(func(in *DocumentsInput) {
			in.ChangeSet = "cs-documents-k1"
			in.Folders = map[string]*FolderInput{"herp": {Kind: "orders", Path: herp, NamePattern: "IMOVEIN_{n}.doc", Layout: "legacy"}}
		}), false); err != nil {
			t.Fatal(err)
		}
		sys.writers = map[string][]string{herp: {usersWrite}}
		_, before := readConfig(t, sys.dir)
		res, err := ApplyDocuments(context.Background(), env, docsIn(func(in *DocumentsInput) {
			in.ChangeSet, in.Lockdown = "cs-documents-k2", []string{"herp"}
		}), false)
		if err != nil || res.FolderACL == nil || len(res.FolderACL.Folders) != 1 || !res.Restarted {
			t.Fatalf("%+v %v", res, err)
		}
		if _, after := readConfig(t, sys.dir); !bytes.Equal(before, after) {
			t.Error("config.yaml changed")
		}
	})
}

func TestDocuments_FolderInputRefusals(t *testing.T) {
	_, env, _ := countersBox(t)
	herp := mkdir(t, "herp")
	setHerp := func(in *DocumentsInput) {
		in.Folders = map[string]*FolderInput{"herp": {Kind: "orders", Path: herp, NamePattern: "IMOVEIN_{n}.doc", Layout: "legacy"}}
	}
	for name, tc := range map[string]struct {
		in   DocumentsInput
		code string
	}{
		"a path":          {docsIn(func(in *DocumentsInput) { setHerp(in); in.EnsureFolders = []string{`C:\herp`} }), CodeSpecInvalid},
		"twice":           {docsIn(func(in *DocumentsInput) { setHerp(in); in.Lockdown = []string{"herp", "herp"} }), CodeSpecInvalid},
		"a role's name":   {docsIn(func(in *DocumentsInput) { in.Lockdown = []string{"pickup"} }), CodeSpecInvalid},
		"carryOver alone": {docsIn(func(in *DocumentsInput) { setHerp(in); in.EnsureFolders, in.CarryOver = []string{"herp"}, true }), CodeSpecInvalid},
		"an unknown key":  {docsIn(func(in *DocumentsInput) { in.Lockdown = []string{"nowhere"} }), CodeFolderUnknown},
		"ensure unknown":  {docsIn(func(in *DocumentsInput) { in.EnsureFolders = []string{"nowhere"} }), CodeFolderUnknown},
		"removed":         {docsIn(func(in *DocumentsInput) { in.Lockdown = []string{"herp"} }), CodeFolderUnknown},
	} {
		_, err := ApplyDocuments(context.Background(), env, tc.in, false)
		if r := (*Refusal)(nil); !errors.As(err, &r) || r.Code != tc.code {
			t.Errorf("%s: %v, want %s", name, err, tc.code)
		}
	}
}
