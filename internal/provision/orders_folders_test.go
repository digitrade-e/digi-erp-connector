package provision

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/platform/dataacl"
)

// digi-mcp G-160, GROOPY's C:\digiorders (DIG-1551): a missing order folder is
// created by the orders command itself, private from its first moment, every
// missing level top-down; --check names what it would create and creates
// nothing; restore <changeSet> removes the folders it created while they are
// empty, and puts config.yaml back.
func TestOrders_EnsureFolders(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	linkBox(t, sys)
	env := testEnv(sys, fdb)
	root := mkdir(t, "C")
	top := filepath.Join(root, "digitrade")
	orders := filepath.Join(top, "orders")
	pickup := filepath.Join(root, "digiorders")
	_, before := readConfig(t, sys.dir)
	in := ordersInput(func(in *OrdersInput) {
		in.SendOrderDir, in.SendOrderPickupDir, in.SendOrderFormat, in.Importer = &orders, &pickup, ptr(config.OrderFormatLegacy), &ImporterSpec{Mode: "none"}
		in.EnsureFolders = []string{FolderRoleSendOrderDir, FolderRolePickup}
	})

	// Without ensureFolders a missing folder is refused, as before.
	without := in
	without.EnsureFolders = nil
	_, err := ApplyOrders(context.Background(), env, without, false)
	wantRefusal(t, err, CodeSendOrderDirMissing)

	chk, err := ApplyOrders(context.Background(), env, in, true)
	if err != nil || chk.Check == nil || !slices.Equal(chk.Check.Create, []string{top, orders, pickup}) || !chk.Check.Restart {
		t.Fatalf("--check: %+v %v", chk.Check, err)
	}
	if _, err := os.Stat(top); !errors.Is(err, os.ErrNotExist) || slices.ContainsFunc(sys.calls, func(c string) bool { return strings.HasPrefix(c, "mkdir-private:") }) {
		t.Fatalf("--check created a folder: %v", sys.calls)
	}

	sys.calls = nil
	res, err := ApplyOrders(context.Background(), env, in, false)
	if err != nil || !res.Restarted || res.Proof == nil {
		t.Fatalf("apply: %+v %v", res, err)
	}
	if !slices.Equal(res.Created, []string{top, orders, pickup}) {
		t.Errorf("created %v", res.Created)
	}
	at := func(c string) int { return slices.Index(sys.calls, c) }
	if at("mkdir-private:digitrade") < 0 || at("mkdir-private:digitrade") > at("mkdir-private:orders") || at("mkdir-private:digiorders") > at("stop") {
		t.Errorf("calls %v: each level created top-down, before the restart", sys.calls)
	}
	after, _ := readConfig(t, sys.dir)
	if after.SendOrderDir != orders || after.SendOrderPickupDir != pickup {
		t.Errorf("config %+v", after)
	}
	pre, err := loadPreimage(preimageDir(sys.dir, in.ChangeSet))
	if err != nil || len(pre.m.Folders) != 3 || !pre.m.Folders[0].Created || pre.m.Folders[0].Path != top {
		t.Fatalf("the change set's pre-image folders %+v %v", pre.m.Folders, err)
	}

	// A re-run finds them: nothing to create.
	sys.calls = nil
	if res, err := ApplyOrders(context.Background(), env, in, false); err != nil || len(res.Created) != 0 {
		t.Fatalf("a re-run: %+v %v", res, err)
	}

	// restore: config.yaml back, the empty folders gone — the order folder
	// holding a file is kept, and said.
	if err := os.WriteFile(filepath.Join(pickup, "IMOVEIN_1.doc"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	rres, err := Restore(context.Background(), env, RestoreInput{ChangeSet: in.ChangeSet})
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, now := readConfig(t, sys.dir); !bytes.Equal(now, before) {
		t.Error("config.yaml is not the one before")
	}
	if _, err := os.Stat(top); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the created %s is still there: %v", top, err)
	}
	if _, err := os.Stat(pickup); err != nil || !warned(rres, "folder_kept: the restore left "+pickup) {
		t.Errorf("the pickup folder holding an order: %v, warnings %v", err, rres.Warnings)
	}
}

// An existing folder is never touched by ensureFolders; a file where the
// folder goes, a forbidden place, a link on the way and a folder someone else
// makes during the run are refused — and a failure part way removes what the
// run created.
func TestOrders_EnsureFolders_Refusals(t *testing.T) {
	t.Run("an existing folder is left alone", func(t *testing.T) {
		sys, fdb, _ := handInstallBox(t)
		pickup := mkdir(t, "herp")
		res, err := ApplyOrders(context.Background(), testEnv(sys, fdb), ordersInput(func(in *OrdersInput) {
			in.SendOrderPickupDir, in.SendOrderFormat, in.Importer = &pickup, ptr("legacy"), &ImporterSpec{Mode: "none"}
			in.EnsureFolders = []string{FolderRolePickup, FolderRoleSendOrderDir}
		}), false)
		if err != nil || len(res.Created) != 0 || slices.ContainsFunc(sys.calls, func(c string) bool { return strings.HasPrefix(c, "mkdir-private:") }) {
			t.Fatalf("%+v %v (calls %v)", res, err, sys.calls)
		}
	})
	file := filepath.Join(mkdir(t, "f"), "IMOVEIN")
	touch(t, file)
	forbidden := mkdir(t, "Windows")
	linkRoot := mkdir(t, "link")
	tests := []struct {
		name  string
		path  string
		setup func(*fakeSys)
		code  string
	}{
		{"a file", file, nil, CodeSendOrderDirMissing},
		{"in a system folder", filepath.Join(forbidden, "orders"), func(s *fakeSys) { s.folderRules = FolderRules{Dirs: []string{forbidden}} }, CodeFolderForbidden},
		{"a junction on the way", filepath.Join(linkRoot, "orders"), func(s *fakeSys) { s.reparse = map[string]string{filepath.Join(linkRoot, "orders"): linkRoot} }, CodeFolderReparse},
		{"made meanwhile", filepath.Join(mkdir(t, "race"), "orders"), func(s *fakeSys) { s.mkdirErr = map[string]error{} }, CodeFolderReparse},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sys, fdb, _ := handInstallBox(t)
			if tc.setup != nil {
				tc.setup(sys)
			}
			if sys.mkdirErr != nil {
				sys.mkdirErr[tc.path] = &os.PathError{Op: "mkdir", Path: tc.path, Err: os.ErrExist}
			}
			_, before := readConfig(t, sys.dir)
			res, err := ApplyOrders(context.Background(), testEnv(sys, fdb), ordersInput(func(in *OrdersInput) {
				in.SendOrderPickupDir, in.SendOrderFormat, in.Importer = &tc.path, ptr("legacy"), &ImporterSpec{Mode: "none"}
				in.EnsureFolders = []string{FolderRolePickup}
			}), false)
			wantRefusal(t, err, tc.code)
			if _, after := readConfig(t, sys.dir); !bytes.Equal(before, after) || res.Restarted {
				t.Errorf("config changed or restarted: %+v", res)
			}
		})
	}

	t.Run("a level fails part way: the levels made are removed", func(t *testing.T) {
		sys, fdb, _ := handInstallBox(t)
		root := mkdir(t, "C")
		top, pickup := filepath.Join(root, "digitrade"), filepath.Join(root, "digitrade", "herp")
		sys.mkdirErr = map[string]error{pickup: errors.New("access denied")}
		_, before := readConfig(t, sys.dir)
		res, err := ApplyOrders(context.Background(), testEnv(sys, fdb), ordersInput(func(in *OrdersInput) {
			in.SendOrderPickupDir, in.SendOrderFormat, in.Importer = &pickup, ptr("legacy"), &ImporterSpec{Mode: "none"}
			in.EnsureFolders = []string{FolderRolePickup}
		}), false)
		wantRefusal(t, err, CodeWriteFailed)
		if _, err := os.Stat(top); !errors.Is(err, os.ErrNotExist) || !res.RolledBack {
			t.Errorf("%s after the rollback: %v (rolled back %v)", top, err, res.RolledBack)
		}
		if _, after := readConfig(t, sys.dir); !bytes.Equal(before, after) {
			t.Error("config.yaml changed")
		}
	})
}

// digi-mcp G-160, BFL's herp (DIG-1564): a pickup folder others can write to
// is locked down by the orders command before it is bound — behind the link,
// where allowWritable is refused. The lock-down is folder-acl's: the same
// plan on --check, its pre-image recorded under the role's name (so
// folder-acl restore takes it once bound), and restore <changeSet> puts the
// ACL and config.yaml back.
func TestOrders_LockdownBindsAWritablePickup(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	linkBox(t, sys)
	env := testEnv(sys, fdb)
	herp := mkdir(t, "herp")
	sys.writers = map[string][]string{herp: {usersWrite}}
	_, before := readConfig(t, sys.dir)
	bind := ordersInput(func(in *OrdersInput) {
		in.SendOrderPickupDir, in.SendOrderFormat, in.Importer = &herp, ptr("legacy"), &ImporterSpec{Mode: "none"}
	})
	_, err := ApplyOrders(context.Background(), env, bind, false)
	wantRefusal(t, err, CodeFolderWritable) // as before: the dead end G-160 names

	lock := bind
	lock.Lockdown = []string{FolderRolePickup}
	chk, err := ApplyOrders(context.Background(), env, lock, true)
	if err != nil || chk.FolderACL == nil || len(chk.FolderACL.Folders) != 1 || chk.Check == nil || !chk.Check.Restart {
		t.Fatalf("--check: %+v %v", chk, err)
	}
	if f := chk.FolderACL.Folders[0]; f.Name != FolderRolePickup || f.Path != herp || f.Preimage != "" || len(f.Principals) == 0 || f.Principals[0].After != "read" {
		t.Errorf("--check folder %+v", f)
	}
	if slices.ContainsFunc(sys.calls, func(c string) bool { return strings.HasPrefix(c, "lockdown:") }) {
		t.Fatalf("--check locked down: %v", sys.calls)
	}
	if _, err := os.Stat(folderACLDir(sys.dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("--check recorded a pre-image")
	}

	sys.calls = nil
	res, err := ApplyOrders(context.Background(), env, lock, false)
	if err != nil || !res.Restarted || res.Proof == nil {
		t.Fatalf("apply: %+v %v", res, err)
	}
	sha := res.FolderACL.Folders[0].Preimage
	if sha == "" || res.FolderACL.Folders[0].Written != 2 {
		t.Fatalf("answer %+v", res.FolderACL.Folders[0])
	}
	at := func(c string) int { return slices.Index(sys.calls, c) }
	if at("lockdown:herp") < 0 || at("protect") > at("lockdown:herp") || at("lockdown:herp") > at("stop") {
		t.Errorf("calls %v: the lock-down before the folder is bound and the service restarted", sys.calls)
	}
	if after, _ := readConfig(t, sys.dir); after.SendOrderPickupDir != herp {
		t.Errorf("pickup not bound: %+v", after)
	}
	st, err := State(context.Background(), env, StateInput{})
	if err != nil || slices.ContainsFunc(st.WritableFolders, func(w StateWritableFolder) bool { return w.Path == herp }) {
		t.Errorf("herp still writable: %+v %v", st.WritableFolders, err)
	}
	if !slices.ContainsFunc(st.FolderACL.Preimages, func(p StatePreimage) bool {
		return p.SHA256 == sha && p.Folder == FolderRolePickup && p.ChangeSet == lock.ChangeSet
	}) {
		t.Errorf("state's folder pre-images %+v", st.FolderACL)
	}

	// Bound now, folder-acl restore takes the pre-image by the role's name.
	chkRestore, err := ApplyFolderACL(context.Background(), env, aclIn("restore", func(in *FolderACLInput) { in.Folder, in.Preimage = FolderRolePickup, sha }), true)
	if err != nil || len(chkRestore.FolderACL.Folders) != 1 {
		t.Fatalf("folder-acl restore --check of the pickup: %+v %v", chkRestore, err)
	}

	// restore <changeSet>: the ACL back from that pre-image, then config.yaml.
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

// lockdown keeps every folder-acl guard, and a folder others cannot write to
// is left as it is.
func TestOrders_Lockdown_Guards(t *testing.T) {
	t.Run("not needed", func(t *testing.T) {
		sys, fdb, _ := handInstallBox(t)
		herp := mkdir(t, "herp")
		res, err := ApplyOrders(context.Background(), testEnv(sys, fdb), ordersInput(func(in *OrdersInput) {
			in.SendOrderPickupDir, in.SendOrderFormat, in.Importer = &herp, ptr("legacy"), &ImporterSpec{Mode: "none"}
			in.Lockdown = []string{FolderRolePickup}
		}), false)
		if err != nil || !warned(res, "lockdown_not_needed: pickup") || slices.ContainsFunc(sys.calls, func(c string) bool { return strings.HasPrefix(c, "lockdown:") }) {
			t.Fatalf("%+v %v (calls %v)", res, err, sys.calls)
		}
	})
	type box struct {
		sys  *fakeSys
		herp string
	}
	tests := []struct {
		name  string
		setup func(b box, in *OrdersInput)
		code  string
	}{
		{"a junction beneath", func(b box, _ *OrdersInput) {
			b.sys.lockdownErr = map[string]error{b.herp: fmt.Errorf("%w: %s\\zz", dataacl.ErrReparsePoint, b.herp)}
		}, CodeFolderReparse},
		{"too many entries", func(b box, _ *OrdersInput) {
			b.sys.lockdownErr = map[string]error{b.herp: fmt.Errorf("%w: 20001", dataacl.ErrTooManyEntries)}
		}, CodeFolderTooLarge},
		{"programs in it", func(b box, _ *OrdersInput) { b.sys.executables = map[string][]string{b.herp: {"run.bat"}} }, CodeFolderHasExecutables},
		{"the importer's BAT in it", func(b box, in *OrdersInput) {
			// sendOrderDir, where the importer's BAT sits (a pickup folder takes no importer)
			bat := filepath.Join(b.herp, "import.bat")
			if err := os.WriteFile(bat, []byte("@echo off\r\n"), 0o600); err != nil {
				panic(err)
			}
			in.SendOrderDir, in.SendOrderPickupDir, in.SendOrderFormat = &b.herp, nil, nil
			in.Importer, in.Lockdown = &ImporterSpec{Mode: "bat", HasBatFile: bat}, []string{FolderRoleSendOrderDir}
		}, CodeFolderHasExecutables},
		{"resolves elsewhere", func(b box, _ *OrdersInput) { b.sys.finalPath = map[string]string{b.herp: `\\?\D:\elsewhere`} }, CodeFolderReparse},
		{"in a system folder", func(b box, _ *OrdersInput) { b.sys.folderRules = FolderRules{Dirs: []string{filepath.Dir(b.herp)}} }, CodeFolderForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sys, fdb, _ := handInstallBox(t)
			herp := mkdir(t, "herp")
			sys.writers = map[string][]string{herp: {usersWrite}}
			in := ordersInput(func(in *OrdersInput) {
				in.SendOrderPickupDir, in.SendOrderFormat, in.Importer = &herp, ptr("legacy"), &ImporterSpec{Mode: "none"}
				in.Lockdown = []string{FolderRolePickup}
			})
			tc.setup(box{sys, herp}, &in)
			_, before := readConfig(t, sys.dir)
			res, err := ApplyOrders(context.Background(), testEnv(sys, fdb), in, false)
			wantRefusal(t, err, tc.code)
			if _, after := readConfig(t, sys.dir); !bytes.Equal(before, after) || res.Restarted || res.PreimageCaptured ||
				slices.ContainsFunc(sys.calls, func(c string) bool { return strings.HasPrefix(c, "lockdown:") }) {
				t.Errorf("work was done before the refusal: %+v (calls %v)", res, sys.calls)
			}
			if _, err := os.Stat(folderACLDir(sys.dir)); !errors.Is(err, os.ErrNotExist) {
				t.Error("a pre-image was recorded before the refusal")
			}
		})
	}
}

// A failure after the lock-down puts its ACL back with config.yaml.
func TestOrders_Lockdown_RolledBackOnAFailedProof(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	env := testEnv(sys, fdb)
	herp := mkdir(t, "herp")
	sys.writers = map[string][]string{herp: {usersWrite}}
	_, before := readConfig(t, sys.dir)
	// The connector does not come back on the new config: the proof fails, and the run is rolled back.
	sys.onStart = func(cfg config.Config) {
		sys.daemon.set(func(d *fakeDaemon) { d.down = cfg.SendOrderPickupDir == herp })
	}
	res, err := ApplyOrders(context.Background(), env, ordersInput(func(in *OrdersInput) {
		in.SendOrderPickupDir, in.SendOrderFormat, in.Importer = &herp, ptr("legacy"), &ImporterSpec{Mode: "none"}
		in.Lockdown = []string{FolderRolePickup}
	}), false)
	wantRefusal(t, err, CodePortProofFailed)
	if !res.RolledBack || !slices.Contains(sys.calls, "restore-acl:herp") || sys.folderSD[herp] != "O:S-1-5-21-0-0-0-1001D:AI(A;OICIID;0x1301bf;;;BU)" {
		t.Errorf("rolled back %v, calls %v, ACL %q", res.RolledBack, sys.calls, sys.folderSD[herp])
	}
	if _, after := readConfig(t, sys.dir); !bytes.Equal(before, after) {
		t.Error("config.yaml was not put back")
	}
}

func TestOrders_FolderInputRefusals(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	env := testEnv(sys, fdb)
	for name, tc := range map[string]struct {
		in   OrdersInput
		code string
	}{
		"a path":                  {ordersInput(func(in *OrdersInput) { in.EnsureFolders = []string{`C:\digiorders`} }), CodeSpecInvalid},
		"twice":                   {ordersInput(func(in *OrdersInput) { in.Lockdown = []string{"pickup", "pickup"} }), CodeSpecInvalid},
		"a receipt folder":        {ordersInput(func(in *OrdersInput) { in.Lockdown = []string{"sendReceiptDir"} }), CodeSpecInvalid},
		"carryOver alone":         {ordersInput(func(in *OrdersInput) { in.EnsureFolders, in.CarryOver = []string{"sendOrderDir"}, true }), CodeSpecInvalid},
		"lockdown with no pickup": {ordersInput(func(in *OrdersInput) { in.Lockdown = []string{"pickup"} }), CodeFolderUnknown},
		"ensure with no pickup":   {ordersInput(func(in *OrdersInput) { in.EnsureFolders = []string{"pickup"} }), CodeFolderUnknown},
	} {
		_, err := ApplyOrders(context.Background(), env, tc.in, false)
		if r := (*Refusal)(nil); !errors.As(err, &r) || r.Code != tc.code {
			t.Errorf("%s: %v, want %s", name, err, tc.code)
		}
	}
}

// lockdown alone — the bound sendOrderDir others can write to, nothing else
// changed — is a command of its own: config.yaml stays, the folder is locked
// down, the service restarted to read it.
func TestOrders_LockdownAlone(t *testing.T) {
	sys, fdb, orders := handInstallBox(t)
	sys.writers = map[string][]string{orders: {usersWrite}}
	_, before := readConfig(t, sys.dir)
	res, err := ApplyOrders(context.Background(), testEnv(sys, fdb), ordersInput(func(in *OrdersInput) {
		in.Lockdown, in.Importer = []string{FolderRoleSendOrderDir}, &ImporterSpec{Mode: "none"}
	}), false)
	if err != nil || res.FolderACL == nil || len(res.FolderACL.Folders) != 1 || res.FolderACL.Folders[0].Name != FolderRoleSendOrderDir || !res.Restarted {
		t.Fatalf("%+v %v", res, err)
	}
	if _, after := readConfig(t, sys.dir); !bytes.Equal(before, after) {
		t.Error("config.yaml changed")
	}
}

// Review of #44 (GROOPY's C:\digitrade): two folders under one new parent. The parent is listed and created once, so
// --check and the write agree (each folder planned on its own made apply fail folder_reparse on the second mkdir of
// the parent, and roll back); each created folder is said to be private; restore removes all three.
func TestOrders_EnsureFolders_SharedParent(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	linkBox(t, sys)
	env := testEnv(sys, fdb)
	root := mkdir(t, "C")
	top := filepath.Join(root, "digitrade")
	orders, pickup := filepath.Join(top, "orders"), filepath.Join(top, "pickup")
	in := ordersInput(func(in *OrdersInput) {
		in.SendOrderDir, in.SendOrderPickupDir, in.SendOrderFormat, in.Importer = &orders, &pickup, ptr(config.OrderFormatLegacy), &ImporterSpec{Mode: "none"}
		in.EnsureFolders = []string{FolderRoleSendOrderDir, FolderRolePickup}
	})
	want := []string{top, orders, pickup}

	chk, err := ApplyOrders(context.Background(), env, in, true)
	if err != nil || chk.Check == nil || !slices.Equal(chk.Check.Create, want) {
		t.Fatalf("--check: %+v %v", chk.Check, err)
	}
	for _, p := range []string{orders, pickup} {
		if !slices.ContainsFunc(chk.Warnings, func(w string) bool {
			return strings.HasPrefix(w, "folder_created_private: ") && strings.Contains(w, "("+p+")") && strings.Contains(w, "no trusted writers are set")
		}) {
			t.Errorf("--check does not say %s is created private: %v", p, chk.Warnings)
		}
	}
	if slices.ContainsFunc(chk.Warnings, func(w string) bool { return strings.Contains(w, "could not be read") }) {
		t.Errorf("--check reads the writers of a folder it would create: %v", chk.Warnings)
	}

	sys.calls = nil
	res, err := ApplyOrders(context.Background(), env, in, false)
	if err != nil || !res.Restarted || !slices.Equal(res.Created, want) {
		t.Fatalf("apply: %+v %v", res, err)
	}
	n := 0
	for _, c := range sys.calls {
		if c == "mkdir-private:digitrade" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the shared parent was created %d times: %v", n, sys.calls)
	}
	pre, err := loadPreimage(preimageDir(sys.dir, in.ChangeSet))
	if err != nil || len(pre.m.Folders) != 3 || !pre.m.CreatedIDs || len(readCreatedIDs(pre.dir)) != 3 {
		t.Fatalf("the pre-image: %+v %v (ids %v)", pre.m, err, readCreatedIDs(pre.dir))
	}
	if _, err := Restore(context.Background(), env, RestoreInput{ChangeSet: in.ChangeSet}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := os.Stat(top); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the created %s is still there: %v", top, err)
	}
}

// Review of #44: the part of the path that exists is judged where its handle resolves BEFORE anything is created —
// over WinRM too, where only the created levels were judged, after they were made.
func TestOrders_EnsureFolders_JudgedBeforeCreating(t *testing.T) {
	for _, link := range []bool{false, true} {
		sys, fdb, _ := handInstallBox(t)
		if link {
			linkBox(t, sys)
		}
		root := mkdir(t, "S")
		sys.finalPath = map[string]string{root: `\\?\C:\Users\someone\S`} // a SUBST drive
		orders := filepath.Join(root, "digitrade", "orders")
		in := ordersInput(func(in *OrdersInput) {
			in.SendOrderDir, in.SendOrderFormat, in.Importer = &orders, ptr(config.OrderFormatLegacy), &ImporterSpec{Mode: "none"}
			in.EnsureFolders = []string{FolderRoleSendOrderDir}
		})
		for _, check := range []bool{true, false} {
			_, err := ApplyOrders(context.Background(), testEnv(sys, fdb), in, check)
			wantRefusal(t, err, CodeFolderReparse)
		}
		if slices.ContainsFunc(sys.calls, func(c string) bool { return strings.HasPrefix(c, "mkdir-private:") }) {
			t.Errorf("link %v: created before judging: %v", link, sys.calls)
		}
	}
}

// Review of #44: a created folder is removed only while it is the folder the change set created — by the file ID
// recorded the moment it was made, never by its path alone; state's createdFolders reads each one again (there, the
// same, who can write to it).
func TestEnsureFolders_RemovesOnlyTheFolderItCreated(t *testing.T) {
	ids := map[string]string{}
	old := folderID
	folderID = func(p string) (string, error) {
		if _, ok := ids[p]; !ok {
			ids[p] = "id-1-" + filepath.Base(p)
		}
		return ids[p], nil
	}
	t.Cleanup(func() { folderID = old })
	sys, fdb, _ := handInstallBox(t)
	linkBox(t, sys)
	env := testEnv(sys, fdb)
	root := mkdir(t, "C")
	top := filepath.Join(root, "digitrade")
	orders := filepath.Join(top, "orders")
	in := ordersInput(func(in *OrdersInput) {
		in.SendOrderDir, in.SendOrderFormat, in.Importer = &orders, ptr(config.OrderFormatLegacy), &ImporterSpec{Mode: "none"}
		in.EnsureFolders = []string{FolderRoleSendOrderDir}
	})
	if _, err := ApplyOrders(context.Background(), env, in, false); err != nil {
		t.Fatalf("apply: %v", err)
	}
	st, err := State(context.Background(), env, StateInput{})
	if err != nil || len(st.CreatedFolders) != 2 {
		t.Fatalf("state's createdFolders: %+v %v", st.CreatedFolders, err)
	}
	for _, c := range st.CreatedFolders {
		if c.ChangeSet != in.ChangeSet || !c.Present || c.Same == nil || !*c.Same || len(c.Writers) != 0 || c.Error != "" {
			t.Errorf("created folder %+v: want there, the same, private", c)
		}
	}

	// Someone removes the order folder and makes another at its path, which others can write to.
	ids[orders] = "id-2-orders"
	sys.writers = map[string][]string{orders: {usersWrite}}
	st, _ = State(context.Background(), env, StateInput{})
	i := slices.IndexFunc(st.CreatedFolders, func(c StateCreatedFolder) bool { return c.Path == orders })
	if i < 0 || st.CreatedFolders[i].Same == nil || *st.CreatedFolders[i].Same || !slices.Equal(st.CreatedFolders[i].Writers, []string{usersWrite}) {
		t.Errorf("state after the swap: %+v", st.CreatedFolders)
	}
	// Second review of #44: another folder at a created folder's path is a swap's sign — kept, named, and the restore
	// refuses at its end, as for an ACL not put back.
	res, err := Restore(context.Background(), env, RestoreInput{ChangeSet: in.ChangeSet})
	if r := wantRefusal(t, err, CodeWriteFailed); !strings.Contains(r.Message, orders+" (not the folder the change set created") {
		t.Errorf("the refusal: %v", r)
	}
	if _, err := os.Stat(orders); err != nil || !warned(res, "folder_swapped: the restore left "+orders+" (not the folder the change set created") {
		t.Errorf("another folder at the path: %v, warnings %v", err, res.Warnings)
	}
}

// Second review of #44: a created folder that is no longer a plain folder (a link put at its path) is a swap's sign
// too: kept, named folder_swapped, and the restore refuses at its end.
func TestEnsureFolders_ALinkAtACreatedFolderIsASwap(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	linkBox(t, sys)
	env := testEnv(sys, fdb)
	root := mkdir(t, "C")
	orders := filepath.Join(root, "orders")
	in := ordersInput(func(in *OrdersInput) {
		in.SendOrderDir, in.SendOrderFormat, in.Importer = &orders, ptr(config.OrderFormatLegacy), &ImporterSpec{Mode: "none"}
		in.EnsureFolders = []string{FolderRoleSendOrderDir}
	})
	if _, err := ApplyOrders(context.Background(), env, in, false); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if err := os.Remove(orders); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mkdir(t, "elsewhere"), orders); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	res, err := Restore(context.Background(), env, RestoreInput{ChangeSet: in.ChangeSet})
	if r := wantRefusal(t, err, CodeWriteFailed); !strings.Contains(r.Message, orders+" (no longer a plain folder)") {
		t.Errorf("the refusal: %v", r)
	}
	if _, err := os.Lstat(orders); err != nil || !warned(res, "folder_swapped: the restore left "+orders+" (no longer a plain folder)") {
		t.Errorf("the link: %v, warnings %v", err, res.Warnings)
	}
}

// Second review of #44: a folder the run created whose file ID could not be read is recorded as being created before
// it is made, so the rollback keeps it as created by this run, its ID unknown — never "someone else made it", never
// removed.
func TestEnsureFolders_AFolderCreatedWithNoIDIsTheRunsAndKept(t *testing.T) {
	old := folderID
	folderID = func(string) (string, error) { return "", errors.New("no identity") }
	t.Cleanup(func() { folderID = old })
	sys, fdb, _ := handInstallBox(t)
	linkBox(t, sys)
	root := mkdir(t, "C")
	orders := filepath.Join(root, "orders")
	in := ordersInput(func(in *OrdersInput) {
		in.SendOrderDir, in.SendOrderFormat, in.Importer = &orders, ptr(config.OrderFormatLegacy), &ImporterSpec{Mode: "none"}
		in.EnsureFolders = []string{FolderRoleSendOrderDir}
	})
	res, err := ApplyOrders(context.Background(), testEnv(sys, fdb), in, false)
	wantRefusal(t, err, CodeWriteFailed)
	if _, err := os.Stat(orders); err != nil || !warned(res, "folder_kept: the rollback left "+orders+" (created by this run, its file ID unknown: kept)") {
		t.Errorf("the run's folder: %v, warnings %v", err, res.Warnings)
	}
	if warned(res, "folder_swapped:") {
		t.Errorf("an unknown ID read as a swap: %v", res.Warnings)
	}

	// A kept change set whose pre-image still says a folder was being created (a run stopped between the two writes):
	// state's createdFolders says neither the same nor another folder.
	sys2, fdb2, _ := handInstallBox(t)
	linkBox(t, sys2)
	folderID = func(string) (string, error) { return "id-1", nil }
	env2 := testEnv(sys2, fdb2)
	orders2 := filepath.Join(mkdir(t, "C2"), "orders")
	in2 := ordersInput(func(in *OrdersInput) {
		in.SendOrderDir, in.SendOrderFormat, in.Importer = &orders2, ptr(config.OrderFormatLegacy), &ImporterSpec{Mode: "none"}
		in.EnsureFolders = []string{FolderRoleSendOrderDir}
	})
	if _, err := ApplyOrders(context.Background(), env2, in2, false); err != nil {
		t.Fatalf("apply: %v", err)
	}
	b, _ := json.Marshal(map[string]string{folderKey(orders2): creatingID})
	if err := os.WriteFile(filepath.Join(preimageDir(sys2.dir, in2.ChangeSet), createdIDsFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := State(context.Background(), env2, StateInput{})
	if i := slices.IndexFunc(st.CreatedFolders, func(c StateCreatedFolder) bool { return c.Path == orders2 }); err != nil || i < 0 || st.CreatedFolders[i].Same != nil || !st.CreatedFolders[i].Present {
		t.Errorf("state's createdFolders: an unknown ID is neither the same nor another folder: %+v %v", st.CreatedFolders, err)
	}
}

// Second review of #44: a folder that is not there for planCreatesFor's Stat but is for its Lstat (someone made it in
// between) is refused, never a panic on an empty walk.
func TestEnsureFolders_AFolderMadeBetweenTheReadsIsRefused(t *testing.T) {
	sys, fdb, _ := handInstallBox(t)
	linkBox(t, sys)
	root := mkdir(t, "C")
	orders := filepath.Join(root, "orders")
	old := lstatLevel
	lstatLevel = func(p string) (os.FileInfo, error) {
		if p == orders {
			if err := os.Mkdir(orders, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
				t.Fatal(err)
			}
		}
		return os.Lstat(p)
	}
	t.Cleanup(func() { lstatLevel = old })
	in := ordersInput(func(in *OrdersInput) {
		in.SendOrderDir, in.SendOrderFormat, in.Importer = &orders, ptr(config.OrderFormatLegacy), &ImporterSpec{Mode: "none"}
		in.EnsureFolders = []string{FolderRoleSendOrderDir}
	})
	_, err := ApplyOrders(context.Background(), testEnv(sys, fdb), in, false)
	if r := wantRefusal(t, err, CodeFolderReparse); !strings.Contains(r.Message, "appeared while the run read it") {
		t.Errorf("the refusal: %v", r)
	}
}
