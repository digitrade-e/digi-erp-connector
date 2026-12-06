package provision

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/platform/atomicfile"
	"github.com/digitrade-e/digi-erp-connector/internal/platform/dataacl"
)

// digi-mcp G-160 (DIG-1551 GROOPY's C:\digiorders, DIG-1564 BFL's herp): the
// orders command's own folders, so binding one no longer waits on a person.
// Until v1.0.50 a pickup folder others can write to could be neither bound
// (orders: folder_writable — behind the link no allowWritable) nor locked
// down (folder-acl: folder_unknown — it names only a bound folder), and no
// command created a missing one (send_order_dir_missing). BFL's was done by
// hand through the remote shell and icacls, with no pre-image the box knew.
//
//   - ensureFolders [sendOrderDir, pickup]: a folder of this command that is
//     missing is created — every missing level of its path, top-down — each
//     one private from its first moment (dataacl.PrivateDirSDDL: owner
//     Administrators, SYSTEM and Administrators only, nothing inherited). An
//     existing folder is never touched by it. Its path passes the document
//     folder rules first (review T3: no junction, link or mount point on the
//     way, never a drive's root or a system, profile or the connector's own
//     folder), and each level created must resolve to itself.
//   - lockdown [sendOrderDir, pickup] (carryOver as folder-acl's): a folder of
//     this command that accounts besides the administrators (and its trusted
//     writers) can write to is locked down exactly as folder-acl's lockdown
//     does — the same plan, the same refusals (T1, T3, reparse points and hard
//     links beneath, the entry bound, executables), masked, never granted —
//     BEFORE it is bound, instead of the folder_writable refusal. One others
//     cannot write to is left as it is (a warning says so). Its pre-image is
//     recorded in folder-acl's store under the role's name, so once bound
//     `folder-acl restore {folder, preimage}` takes it.
//   - Both are in the change set's pre-image (manifest folders): a rollback,
//     and `restore <changeSet>`, put the ACLs back from those pre-images and
//     remove the folders created that are still empty — never one holding a
//     file (an order, the counter).
//   - --check creates and writes nothing: check.create lists the folders it
//     would create, folderAcl what each lock-down would change.
//
// After the review of digi-erp-connector #44 (G-259):
//   - a level two folders share (C:\digitrade above two keys) is created once:
//     each folder's levels leave out the ones an earlier folder of the run
//     makes, so --check and the write agree;
//   - the existing part of a path is judged where its handle resolves before
//     anything is created (a SUBST or mapped drive, an 8.3 name), in WinRM
//     mode too;
//   - each folder created is recorded by its file ID (createdIDsFile, in both
//     pre-images) the moment it exists; a rollback or restore removes one only
//     while it is that same folder, plain and empty;
//   - folder_created_private says that a created folder grants nothing, the
//     trusted writers included: an importer running as another account cannot
//     reach it;
//   - putBackFolders carries on past a folder whose ACL cannot be put back,
//     and names each one left behind, and each lock-down's entries it skipped.

// preFolder is a folder an orders run created or locked down, in the change set's pre-image.
type preFolder struct {
	Path string `json:"path"`
	// Created: the run created it (it was not there); a restore removes it while it is empty.
	Created bool `json:"created,omitempty"`
	// Name and ACLPreimage: the folder-acl pre-image (DataDir\folder-acl\<sha256>.json) the lock-down of folder Name
	// recorded before it wrote; a restore puts it back.
	Name        string `json:"name,omitempty"`
	ACLPreimage string `json:"aclPreimage,omitempty"`
}

// orderFolderRoles are the folders ensureFolders and lockdown name.
var orderFolderRoles = []string{FolderRoleSendOrderDir, FolderRolePickup}

// validOrderFolders refuses a list that names anything but the roles, or one twice.
func validOrderFolders(field string, names []string) *Refusal {
	for i, n := range names {
		if !slices.Contains(orderFolderRoles, n) || slices.Contains(names[:i], n) {
			return refuse(CodeSpecInvalid, "name sendOrderDir or pickup, each once — never a path",
				"%s names %q: not sendOrderDir or pickup, or twice", field, n)
		}
	}
	return nil
}

// orderFolderPath is the folder of role in cfg ("" when cfg has none: no orders, no pickup).
func orderFolderPath(cfg config.Config, role string) string {
	switch role {
	case FolderRoleSendOrderDir:
		if cfg.OrdersConfigured() {
			return strings.TrimSpace(cfg.SendOrderDir)
		}
	case FolderRolePickup:
		if cfg.OrdersPickup() {
			return strings.TrimSpace(cfg.SendOrderPickupDir)
		}
	}
	return ""
}

// writeFolderRole is the role of a WriteFolders entry the orders command owns ("" for the others).
func writeFolderRole(name string) string {
	switch name {
	case "sendOrderDir":
		return FolderRoleSendOrderDir
	case "sendOrderPickupDir":
		return FolderRolePickup
	}
	return ""
}

// folderCreate is one folder ensureFolders creates: its role, path and the levels missing, top-down.
type folderCreate struct {
	role, path string
	levels     []string
}

// planCreates finds, for each folder the orders command's ensureFolders names, the levels of its path that are
// missing (planCreatesFor).
func (a *applier) planCreates(names []string) error {
	return a.planCreatesFor(names, func(role string) string { return orderFolderPath(a.tgt, role) },
		"set the folder in the same command (sendOrderDir, sendOrderPickupDir), or leave it out of ensureFolders", CodeSendOrderDirMissing)
}

// planCreatesFor finds, for each folder an ensureFolders names, the levels of its path that are missing, after the path
// passed the document folder rules: nothing for a folder that exists, a refusal for a file where a folder goes
// (fileCode). pathOf is the folder's path in the TARGET config ("" when it has none: unknownFix says how to set it) —
// the orders command's roles, the receipts command's sendReceiptDir, the documents command's typed keys (G-259).
// A level an earlier folder of the run creates is not listed again (two keys under one new C:\digitrade: review of
// #44), and the part of the path that exists is judged where its handle resolves before anything is created.
func (a *applier) planCreatesFor(names []string, pathOf func(string) string, unknownFix, fileCode string) error {
	for _, role := range names {
		p := pathOf(role)
		if p == "" {
			return refuse(CodeFolderUnknown, unknownFix, "ensureFolders names %s, but this command leaves the box with no such folder", role)
		}
		if info, err := os.Stat(p); err == nil {
			if !info.IsDir() {
				return refuse(fileCode, "name a folder, not a file", "%s %s is a file", role, p)
			}
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return refuse(CodeWriteFailed, "run it elevated (as an administrator)", "read %s %s: %v", role, p, err)
		}
		if err := a.lockdownPathRefusal(role, p); err != nil {
			return err
		}
		var levels []string
		for cur := filepath.Clean(p); ; {
			info, err := lstatLevel(cur)
			if err == nil {
				if !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
					return refuse(CodeFolderReparse, "name a folder whose existing part is a plain folder", "%s %s: %s is not a plain folder", role, p, cur)
				}
				break
			}
			if !errors.Is(err, os.ErrNotExist) {
				return refuse(CodeWriteFailed, "run it elevated (as an administrator)", "read %s: %v", cur, err)
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				return refuse(CodeFolderForbidden, "name a folder on a drive that exists", "%s %s: its drive is not there", role, p)
			}
			levels = append([]string{cur}, levels...)
			cur = parent
		}
		if len(levels) == 0 { // review of #44: it was not there for the Stat above and is for the Lstat — someone made it now
			return refuse(CodeFolderReparse, "look at who made it, then run it again: a folder someone else made is never adopted",
				"%s %s appeared while the run read it", role, p)
		}
		if !a.planned(levels[0]) { // the deepest part that exists, judged before anything is made under it
			if err := a.existingPartRefusal(role, p, filepath.Dir(levels[0])); err != nil {
				return err
			}
		}
		levels = slices.DeleteFunc(levels, a.planned)
		a.creates = append(a.creates, folderCreate{role: role, path: p, levels: levels})
		a.warnCreatedPrivate(role, p)
	}
	return nil
}

// planned says whether an earlier folder of the run creates level.
func (a *applier) planned(level string) bool {
	return slices.ContainsFunc(a.createdPaths(), func(l string) bool { return folderKey(l) == folderKey(level) })
}

// existingPartRefusal judges the deepest existing folder above a folder ensureFolders creates by the path its handle
// resolves to, before anything is created under it (review of #44: WinRM mode judged only after creating): it must be
// the path itself — no SUBST or mapped drive, 8.3 name or link on the way. The document folder rules are the created
// folder's own (lockdownPathRefusal): the folder above may be a drive's root.
func (a *applier) existingPartRefusal(role, p, existing string) error {
	final, err := a.env.Sys.FinalPath(existing)
	if err != nil {
		return refuse(CodeFolderReparse, "run it elevated (as an administrator)", "read where %s, above %s %s, resolves: %v", existing, role, p, err)
	}
	fp, ok := finalDrivePath(final)
	if !ok || !strings.EqualFold(filepath.Clean(fp), filepath.Clean(existing)) {
		return refuse(CodeFolderReparse, "name the folder by its real path (its long name, no SUBST or mapped drive, junction, link or mount point on the way)",
			"%s %s: %s, the part of it that exists, resolves to %s — nothing was created", role, p, existing, final)
	}
	return nil
}

// warnCreatedPrivate says that folder role at p is created private (review of #44): a lock-down never grants and a
// created folder carries SYSTEM and the administrators alone, so an importer or scheduler running as another account
// — a trusted writer too — cannot pick files up there until a person gives that account its own entry. Not for a
// folder the connector runs the importer in itself (its own service reads it).
func (a *applier) warnCreatedPrivate(role, p string) {
	if a.tgt.ExecutesIn(p) {
		return
	}
	who := "no trusted writers are set (documents.trustedWriters)"
	if ws := a.tgt.Documents.TrustedWriters; len(ws) > 0 {
		names := make([]string, len(ws))
		for i, w := range ws {
			names[i] = w.Name
		}
		who = "the trusted writers (documents.trustedWriters: " + strings.Join(names, ", ") + ") get no entry on it either"
	}
	a.warn("folder_created_private: %s (%s) is created private — only SYSTEM and the administrators can read or write it, and nothing is granted to anyone; %s: "+
		"an importer or scheduler running as another account cannot pick files up there until a person on the server gives that account its own entry", role, p, who)
}

// willCreate says whether this run creates folder p (ensureFolders).
func (a *applier) willCreate(p string) bool {
	return slices.ContainsFunc(a.creates, func(c folderCreate) bool { return folderKey(c.path) == folderKey(p) })
}

// createdPaths are every level the run creates, top-down.
func (a *applier) createdPaths() []string {
	var out []string
	for _, c := range a.creates {
		out = append(out, c.levels...)
	}
	return out
}

// lockdownPathRefusal is resolveFolder's for a path no config names yet: absolute, neither the data directory nor
// holding it, and the document folder rules (review T3).
func (a *applier) lockdownPathRefusal(name, p string) error {
	if !filepath.IsAbs(p) || inside(p, a.dir) || inside(a.dir, p) {
		return refuse(CodeFolderForbidden, "name the folder the ERP's importer reads, not a drive, a system folder or the connector's data directory",
			"folder %s (%s) is not absolute, or is or holds the data directory", name, p)
	}
	return a.folderPathRefusal("folder "+name, p)
}

// lockdownForBinding is the orders command's lock-down of folder role at path in place of checkFolderWriters: nothing
// for a folder the run creates (private) or one only the administrators and its trusted writers can write to;
// otherwise folder-acl's plan, which the write phase records and writes before the folder is bound.
func (a *applier) lockdownForBinding(role, path string, carry bool) error {
	if a.folderChecked == nil {
		a.folderChecked = map[string]bool{}
	}
	a.folderChecked[folderKey(path)] = true
	if a.willCreate(path) {
		return nil
	}
	all, err := a.env.Sys.FolderWriters(path)
	if err != nil {
		return refuse(CodeFolderWritable, "run it elevated (as an administrator)", "read who can write to %s (%s): %v", role, path, err)
	}
	if who, _ := splitTrusted(all, a.tgt.TrustedSIDsFor(path)); len(who) == 0 {
		a.warn("lockdown_not_needed: %s (%s): only the administrators and its trusted writers can write to it — left as it is", role, path)
		return nil
	}
	if err := a.lockdownPathRefusal(role, path); err != nil {
		return err
	}
	trusted, err := a.lockdownTrusted(role, path, a.tgt)
	if err != nil {
		return err
	}
	pl, err := a.planLockdown(role, path, trusted, a.tgt, carry)
	if err != nil {
		return err
	}
	a.lockdowns = append(a.lockdowns, pl)
	return nil
}

// recordFolders records each planned lock-down's pre-image (folder-acl's store), before anything of the run is
// written, and answers the change set's pre-image entries: the folders to create, then the lock-downs.
func (a *applier) recordFolders() ([]preFolder, error) {
	var out []preFolder
	for _, p := range a.createdPaths() {
		out = append(out, preFolder{Path: p, Created: true})
	}
	a.lockdownSHAs = make([]string, len(a.lockdowns))
	for i, pl := range a.lockdowns {
		sha, err := a.recordLockdown(pl)
		if err != nil {
			return nil, err
		}
		a.lockdownSHAs[i] = sha
		out = append(out, preFolder{Path: pl.path, Name: pl.name, ACLPreimage: sha})
	}
	return out, nil
}

// writeFolders creates the folders (each level private, judged where it resolves) and writes the lock-downs.
func (a *applier) writeFolders() error {
	for _, c := range a.creates {
		if len(c.levels) == 0 { // an earlier folder of the run made it
			continue
		}
		for _, lvl := range c.levels {
			if err := a.writeCreatedID(lvl, creatingID); err != nil {
				return err
			}
			if err := a.env.Sys.CreatePrivateFolder(lvl); err != nil {
				a.forgetCreatedID(lvl) // not made by this run: a restore says someone else made it
				if errors.Is(err, os.ErrExist) {
					return refuse(CodeFolderReparse, "look at who made it, then run it again: a folder someone else made is never adopted",
						"%s appeared while the run created %s %s", lvl, c.role, c.path)
				}
				return refuse(CodeWriteFailed, "run it elevated (as an administrator)", "create %s: %v", lvl, err)
			}
			a.res.Created = append(a.res.Created, lvl)
			if err := a.recordCreatedID(lvl); err != nil {
				return err
			}
			final, err := a.env.Sys.FinalPath(lvl)
			if err != nil {
				return refuse(CodeFolderReparse, "run it elevated (as an administrator)", "read where %s resolves: %v", lvl, err)
			}
			if err := a.finalPathRefusal(c.role, lvl, final); err != nil {
				return err
			}
		}
		a.step("folder", true, fmt.Sprintf("%s %s created: owner Administrators, SYSTEM and Administrators only", c.role, c.path))
	}
	for i, pl := range a.lockdowns {
		if err := a.writeLockdown(pl, a.lockdownSHAs[i]); err != nil {
			return err
		}
	}
	if len(a.creates) > 0 || len(a.lockdowns) > 0 {
		a.restart = true // the daemon reads the folders' ACLs at its start
	}
	return nil
}

// readFolderPreimage reads the folder-acl pre-image sha from dataDir's store, checked against its name.
func readFolderPreimage(dataDir, sha string) (folderACLPreimage, *Refusal) {
	var pre folderACLPreimage
	b, err := os.ReadFile(filepath.Join(folderACLDir(dataDir), sha+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return pre, refuse(CodePreimageMissing, "give a preimage a lockdown of this folder answered on this box", "there is no folder pre-image %s on this box", sha)
	}
	if err != nil {
		return pre, refuse(CodeWriteFailed, "run it elevated (as an administrator)", "read the folder pre-image: %v", err)
	}
	sum := sha256.Sum256(b)
	switch {
	case hex.EncodeToString(sum[:]) != sha:
		return pre, refuse(CodePreimageMissing, "restore by hand from the file", "the folder pre-image %s does not match its sha256: it was changed", sha)
	case json.Unmarshal(b, &pre) != nil || pre.Version != 1 || len(pre.Entries) == 0:
		return pre, refuse(CodePreimageMissing, "restore by hand from the file", "the folder pre-image %s does not read", sha)
	}
	return pre, nil
}

// createdIDsFile, in a change set's pre-image and its run's, maps each folder the run created to its file ID
// (dataacl.FileID), written the moment the folder exists: a rollback or restore removes a folder only while it is that
// same object (review of #44: never by its path alone).
const createdIDsFile = "created-folders.json"

// creatingID is a folder's entry in createdIDsFile from just before the run creates it until its file ID replaces it
// (second review of #44): a folder the run created whose ID could not be read or recorded is told apart from one
// someone else made — kept as created by this run, its ID unknown, never removed. A creation that fails takes the
// entry out again. No file ID reads so (dataacl.FileID: hex digits and a dash).
const creatingID = "creating"

// folderID is dataacl.FileID; a test swaps it.
var folderID = dataacl.FileID

// lstatLevel is os.Lstat, for planCreatesFor's walk up a folder's path; a test swaps it.
var lstatLevel = os.Lstat

// recordCreatedID records folder lvl, which this run just created, by its file ID in the change set's and the run's
// pre-images.
func (a *applier) recordCreatedID(lvl string) error {
	id, err := folderID(lvl)
	if err != nil {
		return refuse(CodeWriteFailed, "run it elevated (as an administrator)", "read the identity of %s, just created: %v", lvl, err)
	}
	return a.writeCreatedID(lvl, id)
}

// writeCreatedID sets lvl's entry in createdIDsFile, in the change set's and the run's pre-images: its file ID, or
// creatingID just before the run creates it.
func (a *applier) writeCreatedID(lvl, id string) error {
	return a.editCreatedIDs(lvl, func(ids map[string]string) { ids[folderKey(lvl)] = id })
}

// forgetCreatedID takes lvl's creatingID entry out again after its creation failed. Best effort: an entry left says
// "created by this run, its ID unknown", and that folder is kept all the same.
func (a *applier) forgetCreatedID(lvl string) {
	_ = a.editCreatedIDs(lvl, func(ids map[string]string) { delete(ids, folderKey(lvl)) })
}

func (a *applier) editCreatedIDs(lvl string, edit func(map[string]string)) error {
	for _, dir := range []string{preimageDir(a.dir, a.s.ChangeSet), runDir(a.dir, a.s.ChangeSet)} {
		ids := readCreatedIDs(dir)
		edit(ids)
		b, err := json.MarshalIndent(ids, "", "  ")
		if err == nil {
			err = atomicfile.Write(filepath.Join(dir, createdIDsFile), b, 0o600)
		}
		if err != nil {
			return refuse(CodeWriteFailed, "run it elevated (as an administrator)", "record %s in the pre-image: %v", lvl, err)
		}
	}
	return nil
}

// readCreatedIDs is a pre-image's createdIDsFile, by folderKey (empty when there is none: a box before it, or no
// folder created).
func readCreatedIDs(dir string) map[string]string {
	ids := map[string]string{}
	if b, err := os.ReadFile(filepath.Join(dir, createdIDsFile)); err == nil {
		_ = json.Unmarshal(b, &ids)
	}
	return ids
}

// folderRestore is what putBackFolders did and left.
type folderRestore struct {
	changed bool
	// left: the created folders kept, with why; swapped: the created folders kept because something else is at their
	// path now (no longer a plain folder, or another folder: second review of #44, a swap's signs); skipped: the
	// lock-downs whose entries were gone or replaced since, left as they are; failed: the lock-downs whose ACLs were
	// not put back, with why.
	left, swapped, skipped, failed []string
}

// putBackFolders undoes a pre-image's folders in the reverse of the run: each lock-down's ACL put back from its
// pre-image (only on the objects recorded), then each folder created removed while it is the same, plain, empty
// folder — ids are createdIDsFile's; strict (manifest CreatedIDs) keeps a folder with no ID recorded, which the run
// never made; an older pre-image's folders are judged by their path, as before. It carries on past a folder it cannot
// put back (review of #44: config.yaml is back already) and names each one in failed.
func putBackFolders(env Env, folders []preFolder, ids map[string]string, strict bool) folderRestore {
	var out folderRestore
	for i := len(folders) - 1; i >= 0; i-- {
		f := folders[i]
		switch {
		case f.ACLPreimage != "":
			pre, r := readFolderPreimage(env.Sys.DataDir(), f.ACLPreimage)
			if r != nil {
				out.failed = append(out.failed, fmt.Sprintf("folder %s (%s): %s", f.Name, f.Path, r.Message))
				continue
			}
			if pre.Folder != f.Name || !sameFolder(pre.Path, f.Path) {
				out.failed = append(out.failed, fmt.Sprintf("folder %s (%s): its pre-image %s was recorded for %s at %s", f.Name, f.Path, f.ACLPreimage, pre.Folder, pre.Path))
				continue
			}
			restored, skipped, err := env.Sys.RestoreFolderACL(f.Path, pre.Entries)
			out.changed = out.changed || restored > 0
			if err != nil {
				out.failed = append(out.failed, fmt.Sprintf("folder %s (%s) from pre-image %s (%d entries put back before it stopped): %v", f.Name, f.Path, f.ACLPreimage, restored, err))
				continue
			}
			if skipped > 0 {
				out.skipped = append(out.skipped, fmt.Sprintf("folder %s (%s): %d of its %d entries were gone or replaced since the lock-down and were left as they are (pre-image %s)",
					f.Name, f.Path, skipped, len(pre.Entries), f.ACLPreimage))
			}
		case f.Created:
			info, err := os.Lstat(f.Path)
			switch {
			case errors.Is(err, os.ErrNotExist):
				continue
			case err != nil:
				out.left = append(out.left, fmt.Sprintf("%s (%v)", f.Path, err))
				continue
			case !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0:
				out.swapped = append(out.swapped, f.Path+" (no longer a plain folder)")
				continue
			}
			if want, ok := ids[folderKey(f.Path)]; ok && want == creatingID {
				out.left = append(out.left, f.Path+" (created by this run, its file ID unknown: kept)")
				continue
			} else if ok {
				if got, err := folderID(f.Path); err != nil || got != want {
					out.swapped = append(out.swapped, f.Path+" (not the folder the change set created: another folder has its path now)")
					continue
				}
			} else if strict {
				out.left = append(out.left, f.Path+" (the change set never recorded creating it: someone else made it)")
				continue
			}
			if entries, err := os.ReadDir(f.Path); err != nil || len(entries) > 0 {
				out.left = append(out.left, f.Path+" (not empty)")
				continue
			}
			if err := os.Remove(f.Path); err != nil {
				out.left = append(out.left, fmt.Sprintf("%s (%v)", f.Path, err))
				continue
			}
			out.changed = true
		}
	}
	return out
}
