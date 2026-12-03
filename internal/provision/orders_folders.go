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
			info, err := os.Lstat(cur)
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
		a.creates = append(a.creates, folderCreate{role: role, path: p, levels: levels})
	}
	return nil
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
		for _, lvl := range c.levels {
			if err := a.env.Sys.CreatePrivateFolder(lvl); err != nil {
				if errors.Is(err, os.ErrExist) {
					return refuse(CodeFolderReparse, "look at who made it, then run it again: a folder someone else made is never adopted",
						"%s appeared while the run created %s %s", lvl, c.role, c.path)
				}
				return refuse(CodeWriteFailed, "run it elevated (as an administrator)", "create %s: %v", lvl, err)
			}
			a.res.Created = append(a.res.Created, lvl)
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

// putBackFolders undoes a pre-image's folders in the reverse of the run: each lock-down's ACL put back from its
// pre-image (only on the objects recorded), then each folder created removed while it is a plain, empty folder. left
// names the created folders kept, with why.
func putBackFolders(env Env, folders []preFolder) (changed bool, left []string, err error) {
	for i := len(folders) - 1; i >= 0; i-- {
		f := folders[i]
		switch {
		case f.ACLPreimage != "":
			pre, r := readFolderPreimage(env.Sys.DataDir(), f.ACLPreimage)
			if r != nil {
				return changed, left, fmt.Errorf("folder %s: %s", f.Name, r.Message)
			}
			if pre.Folder != f.Name || !sameFolder(pre.Path, f.Path) {
				return changed, left, fmt.Errorf("folder pre-image %s was recorded for %s at %s, not %s at %s", f.ACLPreimage, pre.Folder, pre.Path, f.Name, f.Path)
			}
			restored, _, err := env.Sys.RestoreFolderACL(f.Path, pre.Entries)
			if err != nil {
				return changed, left, fmt.Errorf("restore folder %s (%s) from pre-image %s: %w", f.Name, f.Path, f.ACLPreimage, err)
			}
			changed = changed || restored > 0
		case f.Created:
			info, err := os.Lstat(f.Path)
			switch {
			case errors.Is(err, os.ErrNotExist):
				continue
			case err != nil:
				left = append(left, fmt.Sprintf("%s (%v)", f.Path, err))
				continue
			case !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0:
				left = append(left, f.Path+" (no longer a plain folder)")
				continue
			}
			if entries, err := os.ReadDir(f.Path); err != nil || len(entries) > 0 {
				left = append(left, f.Path+" (not empty)")
				continue
			}
			if err := os.Remove(f.Path); err != nil {
				left = append(left, fmt.Sprintf("%s (%v)", f.Path, err))
				continue
			}
			changed = true
		}
	}
	return changed, left, nil
}
