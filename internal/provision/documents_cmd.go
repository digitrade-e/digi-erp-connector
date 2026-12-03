package provision

import (
	"context"
	"fmt"
	"github.com/digitrade-e/digi-erp-connector/internal/platform/dataacl"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/erp/hasavshevet"
)

// Plan 087 (DIG-1563): the documents command — the typed folders a
// documentRule names (config.yaml's documents.folders) and the receipts'
// folder and counter (documents.receipts). Signed, run by digi-mcp over the
// link; config.yaml only, so it is the flow of every config command
// (runConfigChange): every check before the first write, the change set's
// pre-image of config.yaml (restore puts it back), the order queue asked, the
// restart and the proof. Not sealed: it carries no secret.

// DocumentsInput is the documents command's stdin. Each folder named is set
// whole (an object) or removed (null); folders not named are kept.
type DocumentsInput struct {
	Version   int                     `json:"version"` // 1
	ChangeSet string                  `json:"changeSet"`
	Folders   map[string]*FolderInput `json:"folders,omitempty"`
	// Receipts binds POST /api/sendReceipt to a receipts folder and a
	// receipts counter; a field left out keeps the box's, "" clears it.
	Receipts *DocumentsReceiptsInput `json:"receipts,omitempty"`
	// AllowWritable accepts, over WinRM only, a folder set or bound that
	// accounts besides the administrators can write to (review M1): a risk a
	// human was shown. Behind the link it is refused.
	AllowWritable bool `json:"allowWritable,omitempty"`
	// AcceptUnreadable is the number of unreadable order and receipt index
	// entries a human checked (review R7): without it, or with another count,
	// a change the in-flight guard must scan for refuses (index_unreadable).
	AcceptUnreadable *int `json:"acceptUnreadable,omitempty"`
	// TrustedWriters (review R1b) replaces documents.trustedWriters: account
	// names (DOMAIN\name, name@domain, or a local name) of the ERP's own
	// importer and scheduler, at most config.MaxTrustedWriters; [] clears
	// it, absent keeps it. The box resolves each to a SID (writer_unknown)
	// and refuses anything but a single user account (writer_too_broad).
	// Over WinRM and behind the link alike.
	TrustedWriters *[]string `json:"trustedWriters,omitempty"`
	AssumeIdle     bool      `json:"assumeIdle,omitempty"`
	Expect         *Expect   `json:"expect,omitempty"`
	// EnsureFolders and Lockdown (digi-mcp G-259, feature documents_folders)
	// name typed folder keys of the target config — never a path — as the
	// orders command's name its roles (documents_folders.go): a folder
	// created private when missing; a folder locked down as folder-acl's
	// lockdown does, before it is set or bound, when others can write to it
	// (instead of folder_writable). CarryOver is folder-acl's carryOver. Both
	// are in the change set's pre-image.
	EnsureFolders []string `json:"ensureFolders,omitempty"`
	Lockdown      []string `json:"lockdown,omitempty"`
	CarryOver     bool     `json:"carryOver,omitempty"`
}

// FolderInput is one typed folder (config.FolderConfig).
type FolderInput struct {
	Kind        string `json:"kind"`                 // orders | receipts
	Path        string `json:"path"`                 // absolute; the folder must exist
	NamePattern string `json:"namePattern"`          // {prefix}<stem>{n}.doc, {prefix} optional
	TempPrefix  string `json:"tempPrefix,omitempty"` // orders, with {prefix}
	Layout      string `json:"layout,omitempty"`     // orders: official | legacy
	Test        bool   `json:"test,omitempty"`
}

// DocumentsReceiptsInput is documents.receipts.
type DocumentsReceiptsInput struct {
	Folder  *string `json:"folder,omitempty"`
	Counter *string `json:"counter,omitempty"`
}

// DecodeDocuments reads one JSON input, strictly like DecodeSpec.
func DecodeDocuments(r io.Reader) (DocumentsInput, *Refusal) {
	var in DocumentsInput
	if err := decodeStrict(r, &in); err != nil {
		return DocumentsInput{}, refuse(CodeSpecInvalid, "send one JSON object with only the documented fields", "the documents input does not decode: %v", err)
	}
	return in, nil
}

// Validate checks the input before anything is read. Behind the link a path
// is one link mode takes (a plain path on a local drive, no "." or "..", none
// of cmd.exe's characters) outside the system folders.
func (in DocumentsInput) Validate(linked bool, systemDirs []string) *Refusal {
	if r := validateHeader(in.Version, in.ChangeSet, in.Expect); r != nil {
		return r
	}
	if len(in.Folders) == 0 && in.Receipts == nil && in.TrustedWriters == nil && len(in.EnsureFolders) == 0 && len(in.Lockdown) == 0 {
		return refuse(CodeSpecInvalid, "name at least one folder, the receipts binding, or trustedWriters", "the input changes nothing")
	}
	if r := validDocumentFolders("ensureFolders", in.EnsureFolders); r != nil {
		return r
	}
	if r := validDocumentFolders("lockdown", in.Lockdown); r != nil {
		return r
	}
	if in.CarryOver && len(in.Lockdown) == 0 {
		return refuse(CodeSpecInvalid, "leave carryOver out, or name the folders to lock down", "carryOver is lockdown's")
	}
	if ws := in.TrustedWriters; ws != nil {
		if len(*ws) > config.MaxTrustedWriters {
			return refuse(CodeSpecInvalid, fmt.Sprintf("name at most %d accounts: the ERP's own importer and scheduler", config.MaxTrustedWriters),
				"trustedWriters names %d accounts", len(*ws))
		}
		seen := map[string]bool{}
		for _, n := range *ws {
			k := strings.ToLower(strings.TrimSpace(n))
			if k == "" || len(n) > 256 || hasControl(n) || seen[k] {
				return refuse(CodeSpecInvalid, "name each account once, as DOMAIN\\name, name@domain or a local name", "trustedWriters entry %q is not an account name", n)
			}
			seen[k] = true
		}
	}
	if linked {
		if r := refuseAllowWritableLinked(in.AllowWritable); r != nil {
			return r
		}
	}
	if r := validAcceptUnreadable(in.AcceptUnreadable); r != nil {
		return r
	}
	for _, k := range sortedFolderKeys(in.Folders) {
		f := in.Folders[k]
		if !config.ValidDocumentKey(k) {
			return refuse(CodeSpecInvalid, config.DocumentKeyGrammar, "folder key %q is not a key", k)
		}
		if f == nil {
			continue
		}
		if folderRoleName(k) { // review of #44: folder-acl would read the key as a role; removing one stays possible
			return refuse(CodeSpecInvalid, "give the typed folder another key: folder-acl reads "+k+" as a role, so it could never lock the folder down or restore it by its key",
				"folder key %q is the name of a folder-acl role", k)
		}
		p := f.Path
		if strings.TrimSpace(p) == "" {
			return refuse(CodeSpecInvalid, "give the folder's absolute path", "folder %s has no path", k)
		}
		if r := absOrEmpty("folder "+k+" path", &p, linked); r != nil {
			return r
		}
		if linked && winUnder(p, systemDirs) {
			return refuse(CodeFolderForbidden, "name the folder the ERP's importer reads, outside the system folders", "folder %s (%s) is in a system folder", k, strings.TrimSpace(p))
		}
		if _, _, err := config.ParseNamePattern(f.NamePattern, f.TempPrefix); err != nil {
			return refuse(CodeSpecInvalid, "use {prefix}<stem>{n}.doc: ASCII letters, digits and _, {prefix} optional, .doc only", "folder %s: %v", k, err)
		}
	}
	if b := in.Receipts; b != nil {
		for name, v := range map[string]*string{"folder": b.Folder, "counter": b.Counter} {
			if v != nil && *v != "" && !config.ValidDocumentKey(*v) {
				return refuse(CodeSpecInvalid, "name a key, or \"\" to clear it", "receipts.%s %q is not a key", name, *v)
			}
		}
	}
	return nil
}

func sortedFolderKeys(m map[string]*FolderInput) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ApplyDocuments sets the typed folders and the receipts binding of
// config.yaml and nothing else.
func ApplyDocuments(ctx context.Context, env Env, in DocumentsInput, check bool) (*ApplyResult, error) {
	res := &ApplyResult{ChangeSet: in.ChangeSet, Steps: []Step{}}
	if r := in.Validate(LinkMode(env.Sys.DataDir()), SystemDirs()); r != nil {
		return res, r
	}
	a := &applier{env: env, s: Spec{Version: in.Version, ChangeSet: in.ChangeSet, AssumeIdle: in.AssumeIdle, Expect: in.Expect},
		dir: env.Sys.DataDir(), res: res, check: check, acceptUnreadable: in.AcceptUnreadable}
	unlock, err := lockRuns(a.dir)
	if err != nil {
		return res, err
	}
	defer unlock()
	// Review R1b: the trusted writers' names are resolved on the box first.
	var trusted []config.TrustedWriter
	var checks []TrustedWriterCheck
	if in.TrustedWriters != nil {
		if trusted, checks, err = a.resolveTrustedWriters(*in.TrustedWriters); err != nil {
			return res, err
		}
	}
	set := func(t *config.Config) {
		t.Documents = t.Documents.Clone()
		if in.TrustedWriters != nil {
			t.Documents.TrustedWriters = trusted
		}
		for k, f := range in.Folders {
			if f == nil {
				delete(t.Documents.Folders, k)
				continue
			}
			if t.Documents.Folders == nil {
				t.Documents.Folders = map[string]config.FolderConfig{}
			}
			t.Documents.Folders[k] = config.FolderConfig{Kind: f.Kind, Path: strings.TrimSpace(f.Path), NamePattern: f.NamePattern,
				TempPrefix: f.TempPrefix, Layout: f.Layout, Test: f.Test}
		}
		if len(t.Documents.Folders) == 0 {
			t.Documents.Folders = nil
		}
		if b := in.Receipts; b != nil {
			setTrimmed(&t.Documents.Receipts.Folder, b.Folder)
			setTrimmed(&t.Documents.Receipts.Counter, b.Counter)
		}
	}
	err = a.runConfigChange(ctx, set, func() error { return a.checkDocuments(in) })
	if res.Check != nil {
		res.Check.TrustedWriters = checks
	}
	a.settle()
	return res, err
}

// resolveTrustedWriters resolves each name on the box (review R1b): one that
// maps to no account is writer_unknown; one that is not a single user account
// — a group, an alias, a computer, a well-known SID such as Everyone, Users,
// Authenticated Users, INTERACTIVE, NETWORK, ANONYMOUS, Domain
// Users/Guests/Computers, LOCAL SERVICE, NETWORK SERVICE — writer_too_broad.
func (a *applier) resolveTrustedWriters(names []string) ([]config.TrustedWriter, []TrustedWriterCheck, error) {
	var out []config.TrustedWriter
	var checks []TrustedWriterCheck
	seen := map[string]bool{}
	for _, n := range names {
		acc, err := a.env.Sys.LookupAccount(strings.TrimSpace(n))
		if err != nil {
			return nil, nil, refuse(CodeWriterUnknown, "name an account this machine resolves (DOMAIN\\name, name@domain or a local name); a domain account needs the domain controller",
				"trusted writer %q does not resolve to an account: %v", n, err)
		}
		if acc.Type != dataacl.AccountUser || !config.AccountSID(acc.SID) {
			return nil, nil, refuse(CodeWriterTooBroad, "trust single user accounts only: the ERP's importer and scheduler, never a group or a built-in account",
				"trusted writer %q is %s (%s, a %s), not a single user account", n, acc.Name, acc.SID, acc.Type)
		}
		if seen[acc.SID] {
			return nil, nil, refuse(CodeSpecInvalid, "name each account once", "trusted writers %q and another name are the same account (%s)", n, acc.SID)
		}
		seen[acc.SID] = true
		out = append(out, config.TrustedWriter{SID: acc.SID, Name: acc.Name})
		checks = append(checks, TrustedWriterCheck{Name: n, SID: acc.SID, Resolved: acc.Name, Type: acc.Type})
	}
	return out, checks, nil
}

// checkDocuments: each folder set is a folder on this machine, not a link or
// junction, outside the data directory, that only the administrators can
// write to (review M1); a folder removed exists; and no folder that
// unfinished work uses, nor the receipt binding, changes under it
// (documentsIdle).
func (a *applier) checkDocuments(in DocumentsInput) error {
	// digi-mcp G-259: the folders this command creates, before the checks that
	// refuse a missing one; a lockdown names a folder of the target config.
	pathOf := func(k string) string { return documentFolderPath(a.tgt, k) }
	if err := a.planCreatesFor(in.EnsureFolders, pathOf, "set the folder in the same command (folders), or leave it out of ensureFolders", CodeFolderMissing); err != nil {
		return err
	}
	for _, k := range in.Lockdown {
		if pathOf(k) == "" {
			return refuse(CodeFolderUnknown, "set the folder in the same command (folders), or leave it out of lockdown",
				"lockdown names %s, but this command leaves the box with no such folder", k)
		}
	}
	for _, k := range sortedFolderKeys(in.Folders) {
		f := in.Folders[k]
		if f == nil {
			if _, ok := a.cur.Documents.Folders[k]; !ok {
				return refuse(CodeFolderUnknown, "name a configured folder to remove", "there is no folder %s", k)
			}
			continue
		}
		p := strings.TrimSpace(f.Path)
		// digi-mcp G-259: a folder ensureFolders makes is not there yet;
		// planCreatesFor judged its path (the data directory, T3, a reparse
		// point on the way).
		if !a.willCreate(p) {
			fi, err := os.Lstat(p)
			switch {
			case err != nil:
				return refuse(CodeFolderMissing, "create the folder the ERP's importer reads, or name it in ensureFolders", "folder %s: %s is not a folder on this machine", k, p)
			case fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0:
				return refuse(CodeFolderReparse, "name the folder itself, not a link or junction to it", "folder %s: %s is a link or a junction", k, p)
			case !fi.IsDir():
				return refuse(CodeFolderMissing, "name a folder", "folder %s: %s is not a folder", k, p)
			}
			if inside(p, a.dir) {
				return refuse(CodeFolderForbidden, "name the folder the ERP's importer reads, outside the connector's data directory", "folder %s: %s is in the data directory", k, p)
			}
			// Review T3: no reparse point on the way to it (link or WinRM); behind
			// the link, none of the folders a document folder may not be in or hold.
			if LinkMode(a.dir) {
				if err := a.folderPathRefusal("folder "+k, p); err != nil {
					return err
				}
			} else if at, err := a.env.Sys.ReparsePointOn(p); err != nil || at != "" {
				return refuse(CodeFolderReparse, "name the folder by its real path: no junction, link or mount point on the way to it",
					"folder %s (%s): %s is a junction, a link or a mount point (%v)", k, p, at, err)
			}
		}
		switch old, ok := a.cur.Documents.Folders[k]; {
		case slices.Contains(in.Lockdown, k):
			// digi-mcp G-259: locked down before it is set (moved or not),
			// never refused for its writers.
			if err := a.lockdownForBinding(k, p, in.CarryOver); err != nil {
				return err
			}
		case !ok || !sameFolder(old.Path, p):
			// Review R1a: refused only for a folder the command adds, or
			// moves; a folder set again where it was is reported, not refused.
			if err := a.checkFolderWriters("folder "+k, p, in.AllowWritable); err != nil {
				return err
			}
		}
	}
	// The receipt folder a binding newly names (another key, or its path moved).
	if k := strings.TrimSpace(a.tgt.Documents.Receipts.Folder); k != "" && a.tgt.ReceiptDir() != "" &&
		(k != strings.TrimSpace(a.cur.Documents.Receipts.Folder) || !sameFolder(a.cur.ReceiptDir(), a.tgt.ReceiptDir())) &&
		!a.folderChecked[folderKey(a.tgt.ReceiptDir())] && !slices.Contains(in.Lockdown, k) {
		if err := a.checkFolderWriters("folder "+k, a.tgt.ReceiptDir(), in.AllowWritable); err != nil {
			return err
		}
	}
	// digi-mcp G-259: the folders lockdown names that the input keeps (the
	// receipt binding's among them).
	if err := a.lockdownDocumentFolders(in); err != nil {
		return err
	}
	a.reportWritableFolders(a.tgt)
	return a.documentsIdle(a.cur, a.tgt)
}

// documentsIdle refuses changing, from cur to tgt, what unfinished work
// depends on (review m5): any attribute of a folder with unfinished orders
// frozen for it — its path (where the file goes), kind, name pattern and
// temporary prefix (the "number taken" scan), layout (the record), test flag
// (whether production may write there) — and the receipt binding — the
// receipt folder, its name pattern and test flag, the receipt counter —
// while a receipt is reserved: Recover or a repeat finishes it into the
// folder in use, under its pattern (a reserved receipt whose file was written
// under the old name would be written again under the new one: two copies a
// kupain*.doc importer takes both of). Restore runs it too (review m9). An
// index entry it cannot read refuses unless accept is their number (review
// R7: an unfinished one among them would be stranded unseen).
func (a *applier) documentsIdle(cur, tgt config.Config) error {
	var changed []string
	for _, k := range cur.FolderKeys() {
		if nf, ok := tgt.Documents.Folders[k]; !ok || !sameFolderConfig(cur.Documents.Folders[k], nf) {
			changed = append(changed, k)
		}
	}
	binding := !sameReceiptBinding(cur, tgt)
	if len(changed) == 0 && !binding {
		return nil
	}
	var orders hasavshevet.OrdersInFlight
	var receipts int
	const why = "an unfinished one among them would be stranded unseen by the change"
	if len(changed) > 0 {
		var err error
		if orders, err = hasavshevet.ScanOrdersInFlight(a.dir); err != nil {
			return refuse(CodeWriteFailed, "run it elevated (as an administrator)", "read the order index: %v", err)
		}
		a.noteUnreadable(config.DocumentKindOrders, orders.Unreadable, why)
	}
	if binding {
		var n int
		var err error
		if receipts, n, err = hasavshevet.ScanReceiptsInFlight(a.dir); err != nil {
			return refuse(CodeWriteFailed, "run it elevated (as an administrator)", "read the receipt index: %v", err)
		}
		a.noteUnreadable(config.DocumentKindReceipts, n, why)
	}
	// Review m3: settled here only when no other guard follows (the restore
	// settles after the counters guards too).
	if !a.unreadableDeferred {
		if r := a.unreadableSettled(); r != nil {
			return r
		}
	}
	for _, k := range changed {
		what := "removed"
		if _, ok := tgt.Documents.Folders[k]; ok {
			what = "changed (path, kind, name pattern, temporary prefix, layout or test)"
		}
		if n := orders.ByFolder[k]; n > 0 {
			return refuse(CodeFolderInFlight, "let them be written (or resolve them, docs/troubleshooting.md), then run it again",
				"%d order(s) frozen for folder %s are not finished, and the folder would be %s under them (a resend writes by it)", n, k, what)
		}
	}
	if binding && receipts > 0 {
		return refuse(CodeReceiptsInFlight, "let the reserved receipts finish (a repeat of their key, or the next start), then run it again",
			"%d receipt(s) are reserved: they would be finished into another folder, under another name or another counter", receipts)
	}
	return nil
}

// sameFolderConfig reports whether two typed folders write the same file the
// same way.
func sameFolderConfig(a, b config.FolderConfig) bool {
	return a.Kind == b.Kind && a.NamePattern == b.NamePattern && a.TempPrefix == b.TempPrefix && a.Layout == b.Layout &&
		a.Test == b.Test && sameFolder(strings.TrimSpace(a.Path), strings.TrimSpace(b.Path))
}

// sameReceiptBinding reports whether receipts go to the same folder, under
// the same name pattern and test flag, from the same counter.
func sameReceiptBinding(a, b config.Config) bool {
	test := func(c config.Config) bool {
		f, ok := c.Documents.Folders[strings.TrimSpace(c.Documents.Receipts.Folder)]
		return ok && f.Test
	}
	da, db := a.ReceiptDir(), b.ReceiptDir()
	return (da == db || (da != "" && db != "" && sameFolder(da, db))) && a.ReceiptNamePattern() == b.ReceiptNamePattern() &&
		a.ReceiptCounterKey() == b.ReceiptCounterKey() && test(a) == test(b)
}

// inside reports whether p is dir or lies under it, compared as the file
// system does (sameFolder).
func inside(p, dir string) bool {
	for cur := filepath.Clean(p); ; {
		if sameFolder(cur, dir) {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}
