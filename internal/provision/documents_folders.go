package provision

import (
	"os"
	"slices"
	"strings"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
)

// digi-mcp G-259 (bflstore's herp, GROOPY's folders under C:\): the orders
// command's own folders (v1.0.50, orders_folders.go) for the two other
// commands that bind a folder the connector writes documents into. Until now a
// typed folder or a receipt folder others can write to could be neither bound
// (folder_writable: behind the link allowWritable is refused) nor locked down
// first (folder-acl: folder_unknown, it names only a bound folder), and no
// command created a missing one (folder_missing: "the connector never creates
// it"). It was done by hand through the remote shell and icacls, with no
// pre-image the box knew.
//
//   - receipts (feature receipts_folders): ensureFolders and lockdown name the
//     role sendReceiptDir — the receipt folder this command binds. A receipt
//     folder the documents command bound (documents.receipts.folder, a typed
//     folder) is that command's to name: folder_unknown says so.
//   - documents (feature documents_folders): ensureFolders and lockdown name
//     typed folder keys of the TARGET config (the folders this command sets,
//     or ones it keeps), never a path. A key spelled like a role ("pickup") is
//     refused: folder-acl would read it as the orders' pickup folder, and the
//     lock-down's pre-image could not be named afterwards.
//
// Both are exactly the orders command's: planCreatesFor creates each missing
// level private from its first moment; lockdownForBinding replaces
// checkFolderWriters for a folder lockdown names — folder-acl's own plan and
// every one of its guards (T1: no trusted writer where an importer runs; T3;
// reparse points and hard links beneath; executables or an importer's file in
// it), never a grant — before the folder is bound, moved or not; one only the
// administrators and its trusted writers can write to is left as it is
// (lockdown_not_needed). runConfigChange's writeWithFolders records the
// lock-downs' pre-images (folder-acl's store, under the role or key) and the
// change set's manifest folders before it writes; the rollback and
// restore <changeSet> put them back (putBackFolders). Nothing here widens
// what a folder may be: one Users or Everyone can write to is still refused
// unless it is locked down first.

// receiptFolderRoles are the folders the receipts command's ensureFolders and lockdown name.
var receiptFolderRoles = []string{FolderRoleSendReceiptDir}

// validReceiptFolders refuses a list that names anything but sendReceiptDir, or it twice.
func validReceiptFolders(field string, names []string) *Refusal {
	for i, n := range names {
		if !slices.Contains(receiptFolderRoles, n) || slices.Contains(names[:i], n) {
			return refuse(CodeSpecInvalid, "name sendReceiptDir, once — never a path",
				"%s names %q: not sendReceiptDir, or twice", field, n)
		}
	}
	return nil
}

// receiptFolderPath is the receipt folder the receipts command binds in cfg: its sendReceiptDir, while receipts are
// Hasavshevet's and no typed folder is bound to them ("" otherwise).
func receiptFolderPath(cfg config.Config) string {
	if cfg.ERP != config.ERPHasavshevet || strings.TrimSpace(cfg.Documents.Receipts.Folder) != "" {
		return ""
	}
	return strings.TrimSpace(cfg.SendReceiptDir)
}

// receiptFolderUnknownFix is the fix of a receipts ensureFolders or lockdown that names no folder of this command.
func receiptFolderUnknownFix(cfg config.Config) string {
	if k := strings.TrimSpace(cfg.Documents.Receipts.Folder); k != "" {
		return "the receipt folder is the typed folder " + k + ", bound by the documents command: name " + k + " in its ensureFolders or lockdown"
	}
	return "set sendReceiptDir in the same command, or leave it out of ensureFolders and lockdown"
}

// validDocumentFolders refuses a list that names anything but a typed folder key, a key twice, or a key spelled like
// a folder-acl role.
func validDocumentFolders(field string, names []string) *Refusal {
	for i, n := range names {
		if !config.ValidDocumentKey(n) || slices.Contains(names[:i], n) {
			return refuse(CodeSpecInvalid, "name typed folder keys, each once — never a path", "%s names %q: not a folder key, or twice", field, n)
		}
		if folderRoleName(n) {
			return refuse(CodeSpecInvalid, "give the typed folder another key: folder-acl reads "+n+" as a role, not a typed folder",
				"%s names %q, the name of a folder-acl role", field, n)
		}
	}
	return nil
}

// folderRoleName says whether n is a folder-acl role (sendOrderDir, pickup, sendReceiptDir): folder-acl resolves those
// before the typed folders, so a typed folder by that key could be neither locked down nor restored by its name.
func folderRoleName(n string) bool {
	return n == FolderRoleSendOrderDir || n == FolderRolePickup || n == FolderRoleSendReceiptDir
}

// documentFolderPath is typed folder key's path in cfg ("" when cfg has no such folder).
func documentFolderPath(cfg config.Config, key string) string {
	return strings.TrimSpace(cfg.Documents.Folders[key].Path)
}

// lockdownDocumentFolders locks down, before they are bound, the folders the documents command's lockdown names that
// the folder and binding checks did not reach: a typed folder this input keeps (it exists, or ensureFolders makes it).
func (a *applier) lockdownDocumentFolders(in DocumentsInput) error {
	for _, k := range in.Lockdown {
		p := documentFolderPath(a.tgt, k)
		if a.folderChecked[folderKey(p)] {
			continue
		}
		if !a.willCreate(p) {
			if info, err := os.Lstat(p); err != nil || !info.IsDir() {
				return refuse(CodeFolderMissing, "create the folder the ERP's importer reads, or name it in ensureFolders", "folder %s: %s is not a folder on this machine", k, p)
			}
		}
		if err := a.lockdownForBinding(k, p, in.CarryOver); err != nil {
			return err
		}
	}
	return nil
}
