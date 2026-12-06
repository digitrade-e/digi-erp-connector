package provision

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/digitrade-e/digi-erp-connector/internal/api"
	"github.com/digitrade-e/digi-erp-connector/internal/config"
)

// Plan 086 C9: the receipts and orders settings of config.yaml, each without
// restating the credential or the database — today a hand edit of config.yaml
// over RDP. Both run options' flow (runConfigChange): every check before the
// first write, the change set's pre-image of config.yaml, the order queue, the
// restart only when the file changed, the proof with the box's own
// credential, and the rollback on a failed proof.

// ReceiptsInput is the receipts command's stdin. Each field left out keeps
// the box's value.
type ReceiptsInput struct {
	Version   int    `json:"version"` // 1
	ChangeSet string `json:"changeSet"`
	// SendReceiptDir is the folder Hashavshevet's receipt importer reads; ""
	// turns receipts off (POST /api/sendReceipt answers 503).
	SendReceiptDir *string `json:"sendReceiptDir,omitempty"`
	// HasReceiptBatFile and HasReceiptParamFile are model (b)'s importer: a
	// BAT, or the orders' has.exe with this parameter file — not both; ""
	// clears one. Both run as LocalSystem once per receipt.
	HasReceiptBatFile   *string `json:"hasReceiptBatFile,omitempty"`
	HasReceiptParamFile *string `json:"hasReceiptParamFile,omitempty"`
	// ReceiptCardNames replaces the whole receiptCardNames block; {} clears it.
	ReceiptCardNames *config.ReceiptCardNamesConfig `json:"receiptCardNames,omitempty"`
	// AllowWritable is apply's importer.allowWritable (WinRM only): it
	// accepts a receipt importer — and a receipt folder (plan 087 review M1)
	// — that accounts besides the administrators can change.
	AllowWritable bool `json:"allowWritable,omitempty"`
	// AcceptUnreadable is documents' (review R7): the unreadable receipt index
	// entries a human checked, when the receipt folder moves.
	AcceptUnreadable *int    `json:"acceptUnreadable,omitempty"`
	AssumeIdle       bool    `json:"assumeIdle,omitempty"`
	Expect           *Expect `json:"expect,omitempty"`
	// EnsureFolders and Lockdown (digi-mcp G-259, feature receipts_folders)
	// name the receipt folder this command binds — sendReceiptDir — as the
	// orders command's do (documents_folders.go): created private when
	// missing; locked down as folder-acl's lockdown does, before it is bound,
	// when others can write to it (instead of folder_writable). CarryOver is
	// folder-acl's carryOver. Both are in the change set's pre-image.
	EnsureFolders []string `json:"ensureFolders,omitempty"`
	Lockdown      []string `json:"lockdown,omitempty"`
	CarryOver     bool     `json:"carryOver,omitempty"`
}

// OrdersInput is the orders command's stdin. Each field left out keeps the
// box's value.
type OrdersInput struct {
	Version   int    `json:"version"` // 1
	ChangeSet string `json:"changeSet"`
	// SendOrderDir and Importer are apply's (the counter moves with the
	// folder; orders without an importer say {"mode":"none"}).
	SendOrderDir *string       `json:"sendOrderDir,omitempty"`
	Importer     *ImporterSpec `json:"importer,omitempty"`
	// SendOrderPickupDir switches orders to model (a) (DIG-1297): one file per
	// order into this folder, imported by the ERP's scheduler; "" turns it
	// off. SendOrderFormat is official or legacy ("" = official), required
	// with a pickup folder.
	SendOrderPickupDir *string `json:"sendOrderPickupDir,omitempty"`
	SendOrderFormat    *string `json:"sendOrderFormat,omitempty"`
	// The order importer's run and its check (research/reverse-engineering
	// hasavshevet-importer.md P3–P5, hasavshevet-run-logs.md P9), each left out
	// = the box's value: HasImportTimeoutSeconds 0 (no cap) or 30–3600;
	// HasMoveRefusedOrders and HasOrderPrecheck the opt-in switches (tenant
	// decisions); HasRunLogDir Masofon2's error-log folder, absolute, "" =
	// masofon.ini's ErrDataPath. The connector's own start check refuses what
	// it would not run on (an importer needed, no pickup folder, a database
	// for the pre-check).
	HasImportTimeoutSeconds *int    `json:"hasImportTimeoutSeconds,omitempty"`
	HasMoveRefusedOrders    *bool   `json:"hasMoveRefusedOrders,omitempty"`
	HasOrderPrecheck        *bool   `json:"hasOrderPrecheck,omitempty"`
	HasRunLogDir            *string `json:"hasRunLogDir,omitempty"`
	// AllowWritable accepts, over WinRM only, a sendOrderDir or pickup folder
	// that accounts besides the administrators can write to (plan 087 review
	// M1); the importer keeps importer.allowWritable. Behind the link it is
	// refused.
	AllowWritable bool    `json:"allowWritable,omitempty"`
	AssumeIdle    bool    `json:"assumeIdle,omitempty"`
	Expect        *Expect `json:"expect,omitempty"`
	// EnsureFolders (v1.0.50, digi-mcp G-160) names this command's folders —
	// sendOrderDir, pickup — created when missing: every missing level, each
	// private from its first moment (owner Administrators, SYSTEM and
	// Administrators only, nothing inherited); an existing one is left alone.
	EnsureFolders []string `json:"ensureFolders,omitempty"`
	// Lockdown (v1.0.50, digi-mcp G-160) names this command's folders —
	// sendOrderDir, pickup — locked down as folder-acl's lockdown does, before
	// they are bound, when others can write to them (instead of
	// folder_writable); CarryOver is folder-acl's carryOver for them. Both
	// are in the change set's pre-image: restore undoes them (orders_folders.go).
	Lockdown  []string `json:"lockdown,omitempty"`
	CarryOver bool     `json:"carryOver,omitempty"`
}

// DecodeReceipts and DecodeOrders read one JSON input, strictly like
// DecodeSpec.
func DecodeReceipts(r io.Reader) (ReceiptsInput, *Refusal) {
	var in ReceiptsInput
	if err := decodeStrict(r, &in); err != nil {
		return ReceiptsInput{}, refuse(CodeSpecInvalid, "send one JSON object with only the documented fields", "the receipts input does not decode: %v", err)
	}
	return in, nil
}

func DecodeOrders(r io.Reader) (OrdersInput, *Refusal) {
	var in OrdersInput
	if err := decodeStrict(r, &in); err != nil {
		return OrdersInput{}, refuse(CodeSpecInvalid, "send one JSON object with only the documented fields", "the orders input does not decode: %v", err)
	}
	return in, nil
}

func validateHeader(version int, changeSet string, e *Expect) *Refusal {
	if version != 1 {
		return refuse(CodeSpecInvalid, `send "version": 1`, "version %d is not supported", version)
	}
	if !changeSetRe.MatchString(changeSet) {
		return refuse(CodeChangeSetID, "use 8 to 64 letters, digits, - or _", "changeSet is not a valid id")
	}
	return validateExpect(e)
}

// absOrEmpty refuses a value that is neither "" nor an absolute path, and,
// behind the link, one link mode does not take (linkPathRefusal).
func absOrEmpty(field string, p *string, linked bool) *Refusal {
	if p == nil || strings.TrimSpace(*p) == "" {
		return nil
	}
	v := strings.TrimSpace(*p)
	if hasControl(v) || !filepath.IsAbs(v) {
		return refuse(CodeSpecInvalid, "use an absolute path, or \"\" to clear it", "%s %q is not an absolute path", field, v)
	}
	if linked {
		if why := linkPathRefusal(v); why != "" {
			return refuse(CodeSpecInvalid, "name it by its plain path on a local drive", "%s %q: %s", field, v, why)
		}
	}
	return nil
}

// Validate checks the receipts input before anything is read.
func (in ReceiptsInput) Validate(linked bool, systemDirs []string) *Refusal {
	if r := validateHeader(in.Version, in.ChangeSet, in.Expect); r != nil {
		return r
	}
	if in.SendReceiptDir == nil && in.HasReceiptBatFile == nil && in.HasReceiptParamFile == nil && in.ReceiptCardNames == nil &&
		len(in.EnsureFolders) == 0 && len(in.Lockdown) == 0 {
		return refuse(CodeSpecInvalid, "name at least one receipt setting", "the input changes nothing")
	}
	if r := validReceiptFolders("ensureFolders", in.EnsureFolders); r != nil {
		return r
	}
	if r := validReceiptFolders("lockdown", in.Lockdown); r != nil {
		return r
	}
	if in.CarryOver && len(in.Lockdown) == 0 {
		return refuse(CodeSpecInvalid, "leave carryOver out, or name the folder to lock down", "carryOver is lockdown's")
	}
	if r := validAcceptUnreadable(in.AcceptUnreadable); r != nil {
		return r
	}
	for field, p := range map[string]*string{"sendReceiptDir": in.SendReceiptDir, "hasReceiptBatFile": in.HasReceiptBatFile,
		"hasReceiptParamFile": in.HasReceiptParamFile} {
		if r := absOrEmpty(field, p, linked); r != nil {
			return r
		}
	}
	if linked {
		if p := in.SendReceiptDir; p != nil && winUnder(*p, systemDirs) {
			return refuse(CodeSpecInvalid, "name the folder the receipt importer reads, outside the system folders",
				"sendReceiptDir %s is in a system folder", strings.TrimSpace(*p))
		}
		if in.AllowWritable {
			return refuse(CodeImporterNotERP, "leave allowWritable out: behind the link the importer is one only administrators can change",
				"allowWritable is refused behind the link: the receipt importer runs as LocalSystem")
		}
		if p := in.HasReceiptBatFile; p != nil && strings.TrimSpace(*p) != "" {
			ext := strings.ToLower(winExt(*p))
			if (ext != ".bat" && ext != ".cmd") || winUnder(*p, systemDirs) {
				return refuse(CodeImporterNotERP, "name a .bat or .cmd outside the Windows and Program Files folders",
					"hasReceiptBatFile %s is not a batch file outside the system folders", strings.TrimSpace(*p))
			}
		}
	}
	return nil
}

// Validate checks the orders input before anything is read.
func (in OrdersInput) Validate(linked bool, systemDirs []string) *Refusal {
	if r := validateHeader(in.Version, in.ChangeSet, in.Expect); r != nil {
		return r
	}
	if in.SendOrderDir == nil && in.Importer == nil && in.SendOrderPickupDir == nil && in.SendOrderFormat == nil &&
		in.HasImportTimeoutSeconds == nil && in.HasMoveRefusedOrders == nil && in.HasOrderPrecheck == nil && in.HasRunLogDir == nil &&
		len(in.EnsureFolders) == 0 && len(in.Lockdown) == 0 {
		return refuse(CodeSpecInvalid, "name at least one order setting", "the input changes nothing")
	}
	if r := validOrderFolders("ensureFolders", in.EnsureFolders); r != nil {
		return r
	}
	if r := validOrderFolders("lockdown", in.Lockdown); r != nil {
		return r
	}
	if in.CarryOver && len(in.Lockdown) == 0 {
		return refuse(CodeSpecInvalid, "leave carryOver out, or name the folders to lock down", "carryOver is lockdown's")
	}
	paths := map[string]*string{"sendOrderDir": in.SendOrderDir, "sendOrderPickupDir": in.SendOrderPickupDir, "hasRunLogDir": in.HasRunLogDir}
	for field, p := range paths {
		if r := absOrEmpty(field, p, linked); r != nil {
			return r
		}
	}
	if t := in.HasImportTimeoutSeconds; t != nil && *t != 0 && (*t < config.MinImportTimeoutSeconds || *t > config.MaxImportTimeoutSeconds) {
		return refuse(CodeSpecInvalid, fmt.Sprintf("use 0 (no cap) or %d-%d", config.MinImportTimeoutSeconds, config.MaxImportTimeoutSeconds),
			"hasImportTimeoutSeconds %d is out of range", *t)
	}
	if f := in.SendOrderFormat; f != nil {
		switch strings.TrimSpace(*f) {
		case "", config.OrderFormatOfficial, config.OrderFormatLegacy:
		default:
			return refuse(CodeSpecInvalid, `use "official", "legacy", or "" (official)`, "sendOrderFormat %q is not a layout", *f)
		}
	}
	if linked {
		if r := refuseAllowWritableLinked(in.AllowWritable); r != nil {
			return r
		}
		for field, p := range paths {
			if p != nil && winUnder(*p, systemDirs) {
				return refuse(CodeSpecInvalid, "name a folder outside the system folders", "%s %s is in a system folder", field, strings.TrimSpace(*p))
			}
		}
		return validateImporterLinked(in.Importer, systemDirs)
	}
	return nil
}

// ApplyReceipts sets the receipt settings of config.yaml and nothing else.
func ApplyReceipts(ctx context.Context, env Env, in ReceiptsInput, check bool) (*ApplyResult, error) {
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
	set := func(t *config.Config) {
		setTrimmed(&t.SendReceiptDir, in.SendReceiptDir)
		setTrimmed(&t.HasReceiptBatFile, in.HasReceiptBatFile)
		setTrimmed(&t.HasReceiptParamFile, in.HasReceiptParamFile)
		if in.ReceiptCardNames != nil {
			t.ReceiptCardNames = *in.ReceiptCardNames
		}
	}
	err = a.runConfigChange(ctx, set, func() error { return a.checkReceipts(in) })
	a.settle()
	return res, err
}

// checkReceipts: receipts are Hasavshevet's; the folder and the importer are
// on this machine; and the importer — run as LocalSystem once per receipt —
// and the receipt folder (review M1: receipts are written there for an
// importer, which may run with it as its working directory) are ones only the
// administrators can change (allowWritable, WinRM only).
func (a *applier) checkReceipts(in ReceiptsInput) error {
	t := a.tgt
	if strings.TrimSpace(t.SendReceiptDir) != "" && t.ERP != config.ERPHasavshevet {
		return refuse(CodeSpecInvalid, "leave sendReceiptDir empty: only Hasavshevet takes receipt files", "sendReceiptDir is set for erp %s", t.ERP)
	}
	// A reserved receipt is finished into the receipt folder in use: it does
	// not move under one (review m5, as the documents command).
	if err := a.documentsIdle(a.cur, t); err != nil {
		return err
	}
	if err := a.checkSetFolderPaths(); err != nil { // review T3, behind the link
		return err
	}
	// digi-mcp G-259: the folder this command creates, before the check that
	// refuses a missing one; a lockdown names a folder this command binds.
	if err := a.planCreatesFor(in.EnsureFolders, func(string) string { return receiptFolderPath(t) }, receiptFolderUnknownFix(t), CodeReceiptDirMissing); err != nil {
		return err
	}
	if len(in.Lockdown) > 0 && receiptFolderPath(t) == "" {
		return refuse(CodeFolderUnknown, receiptFolderUnknownFix(t), "lockdown names %s, but this command leaves the box with no such folder", FolderRoleSendReceiptDir)
	}
	if !t.ReceiptsConfigured() {
		return nil
	}
	// The receipt folder: documents.receipts.folder's path when bound (plan
	// 087), else sendReceiptDir.
	if dir := t.ReceiptDir(); dir != "" {
		if !a.willCreate(dir) {
			if info, err := os.Stat(dir); err != nil || !info.IsDir() {
				return refuse(CodeReceiptDirMissing, "create the folder the receipt importer reads, or name sendReceiptDir in ensureFolders",
					"the receipt folder %s is not a folder on this machine", dir)
			}
		}
		switch cur := a.cur.ReceiptDir(); {
		case slices.Contains(in.Lockdown, FolderRoleSendReceiptDir):
			// digi-mcp G-259: locked down before it is bound (moved or not),
			// never refused for its writers.
			if err := a.lockdownForBinding(FolderRoleSendReceiptDir, dir, in.CarryOver); err != nil {
				return err
			}
		case cur == "" || !sameFolder(cur, dir):
			// Review R1a: refused only when the receipt folder moves (or
			// receipts start); left where it was, it is reported, not refused.
			if err := a.checkFolderWriters("the receipt folder", dir, in.AllowWritable); err != nil {
				return err
			}
		}
	}
	runs := []string{t.HasReceiptBatFile}
	if t.HasReceiptParamFile != "" {
		runs = append(runs, t.HasExePath)
	}
	for _, p := range append(runs, t.HasReceiptParamFile) {
		if p == "" {
			continue
		}
		if info, err := os.Stat(p); err != nil || info.IsDir() {
			return refuse(CodeImporterMissing, "name a file that exists", "receipt importer file %s is not on this machine", p)
		}
	}
	if err := a.checkLinkedPaths(); err != nil { // review m6's rest (v1.0.32), behind the link
		return err
	}
	for _, p := range runs {
		if p == "" {
			continue
		}
		who, err := a.env.Sys.Writers(p)
		if err != nil {
			return refuse(CodeImporterWritable, "run it elevated (as an administrator)", "read who can change %s: %v", p, err)
		}
		if len(who) == 0 {
			continue
		}
		if in.AllowWritable {
			a.warn("importer_writable: %s can be changed by %s, and the connector runs it as LocalSystem", p, strings.Join(who, ", "))
			continue
		}
		return refuse(CodeImporterWritable, "let only the administrators change it and its folder, or set allowWritable once a human accepted the risk",
			"%s can be changed by %s, and the connector would run it as LocalSystem for every receipt", p, strings.Join(who, ", "))
	}
	a.reportWritableFolders(t)
	return nil
}

// ApplyOrders sets the order settings of config.yaml and nothing else, with
// apply's order checks: the importer stated, its files on this machine and
// changeable by the administrators only, the counter carried to a new
// sendOrderDir at the restart (two different counters refused).
func ApplyOrders(ctx context.Context, env Env, in OrdersInput, check bool) (*ApplyResult, error) {
	res := &ApplyResult{ChangeSet: in.ChangeSet, Steps: []Step{}}
	if r := in.Validate(LinkMode(env.Sys.DataDir()), SystemDirs()); r != nil {
		return res, r
	}
	a := &applier{env: env, s: Spec{Version: in.Version, ChangeSet: in.ChangeSet, SendOrderDir: in.SendOrderDir, Importer: in.Importer,
		AssumeIdle: in.AssumeIdle, Expect: in.Expect}, dir: env.Sys.DataDir(), res: res, check: check}
	unlock, err := lockRuns(a.dir)
	if err != nil {
		return res, err
	}
	defer unlock()
	set := func(t *config.Config) {
		setTrimmed(&t.SendOrderDir, in.SendOrderDir)
		if imp := in.Importer; imp != nil {
			t.HasExePath, t.HasParamFile, t.HasBatFile = "", "", ""
			switch imp.Mode {
			case "hasExe":
				t.HasExePath, t.HasParamFile = strings.TrimSpace(imp.HasExePath), strings.TrimSpace(imp.HasParamFile)
			case "bat":
				t.HasBatFile = strings.TrimSpace(imp.HasBatFile)
			}
			t.HasImporterAcceptedWriters = acceptedWriters(imp)
		}
		setTrimmed(&t.SendOrderPickupDir, in.SendOrderPickupDir)
		setTrimmed(&t.SendOrderFormat, in.SendOrderFormat)
		if v := in.HasImportTimeoutSeconds; v != nil {
			t.HasImportTimeoutSeconds = *v
		}
		if v := in.HasMoveRefusedOrders; v != nil {
			t.HasMoveRefusedOrders = *v
		}
		if v := in.HasOrderPrecheck; v != nil {
			t.HasOrderPrecheck = *v
		}
		setTrimmed(&t.HasRunLogDir, in.HasRunLogDir)
	}
	err = a.runConfigChange(ctx, set, func() error { return a.checkOrders(in) })
	a.settle()
	return res, err
}

// checkOrders is apply's order checks, model (a)'s pickup folder on this
// machine, and sendOrderDir and the pickup folder ones only the
// administrators can write to (review M1; allowWritable, WinRM only):
// sendOrderDir holds the order counter and the history the recovery reads,
// and has.exe runs there.
func (a *applier) checkOrders(in OrdersInput) error {
	a.s.ERP = string(a.tgt.ERP)
	if r := a.s.validateOrders(); r != nil {
		return r
	}
	// digi-mcp G-160: the folders this command creates, before the checks
	// that refuse a missing one.
	if err := a.planCreates(in.EnsureFolders); err != nil {
		return err
	}
	for _, role := range in.Lockdown {
		if orderFolderPath(a.tgt, role) == "" {
			return refuse(CodeFolderUnknown, "set the folder in the same command (sendOrderDir, sendOrderPickupDir), or leave it out of lockdown",
				"lockdown names %s, but this command leaves the box with no such folder", role)
		}
	}
	checks := []func() error{a.checkFilesExist, a.checkLinkedPaths, a.checkImporterWriters, a.checkOrderNumbers}
	if !a.tgt.OrdersPickup() { // model (a): the ERP's scheduler imports
		checks = append([]func() error{a.checkImporterStated}, checks...)
	}
	checks = append([]func() error{a.checkSetFolderPaths}, checks...) // review T3, behind the link
	for _, f := range checks {
		if err := f(); err != nil {
			return err
		}
	}
	if d := strings.TrimSpace(a.tgt.SendOrderPickupDir); d != "" && a.tgt.OrdersPickup() && !a.willCreate(d) {
		if info, err := os.Stat(d); err != nil || !info.IsDir() {
			return refuse(CodeSendOrderDirMissing, "create the folder the ERP's scheduler reads", "sendOrderPickupDir %s is not a folder on this machine", d)
		}
	}
	for _, f := range a.tgt.WriteFolders() {
		if f.Typed || f.Receipts {
			continue // the documents and receipts commands' to check
		}
		// Review R1a: refused only for a folder this command sets or moves.
		cur := ""
		switch {
		case f.Name == "sendOrderDir" && a.cur.OrdersConfigured():
			cur = a.cur.SendOrderDir
		case f.Name == "sendOrderPickupDir" && a.cur.OrdersPickup():
			cur = a.cur.SendOrderPickupDir
		}
		// digi-mcp G-160: a folder lockdown names is locked down before it is
		// bound (moved or not), never refused for its writers.
		if role := writeFolderRole(f.Name); role != "" && slices.Contains(in.Lockdown, role) {
			if err := a.lockdownForBinding(role, f.Path, in.CarryOver); err != nil {
				return err
			}
			continue
		}
		if strings.TrimSpace(cur) == "" || !sameFolder(cur, f.Path) {
			if err := a.checkFolderWriters(f.Name, f.Path, in.AllowWritable); err != nil {
				return err
			}
		}
	}
	a.reportWritableFolders(a.tgt)
	return nil
}

// writeWithFolders is runConfigChange's write for an orders run that creates
// or locks down folders (digi-mcp G-160): the queue, the lock-downs'
// pre-images, the change set's pre-image naming them with config.yaml, the
// folders created and locked down, config.yaml written when it changed, then
// the restart and its proof — a failure from the first folder on puts the
// run's pre-image back, folders included.
func (a *applier) writeWithFolders(ctx context.Context, changed bool) error {
	if err := a.idle(ctx, "before anything is written"); err != nil {
		return err
	}
	if err := a.env.Sys.ProtectDataDir(); err != nil {
		return refuse(CodeWriteFailed, `see "The service will not start" in docs/troubleshooting.md`,
			"the data directory could not be protected, so nothing was written: %v", err)
	}
	pre, err := a.recordFolders()
	if err != nil {
		return err
	}
	if err := a.captureState([]string{configFile}, preState{Folders: pre}); err != nil {
		return err
	}
	if err := a.writeFolders(); err != nil {
		return a.fail(err)
	}
	if changed {
		if err := a.writeConfig(); err != nil {
			return a.fail(err)
		}
	} else {
		a.step("config", false, "")
	}
	if err := a.env.Sys.ProtectDataDir(); err != nil {
		a.warn("the data directory could not be protected after the write (%v); the service sets it at its start, and refuses to start if it cannot", err)
	}
	return a.restartAndProve(ctx)
}

// validAcceptUnreadable refuses an acceptUnreadable that is not a count.
func validAcceptUnreadable(n *int) *Refusal {
	if n != nil && *n < 1 {
		return refuse(CodeSpecInvalid, "give the number of unreadable index entries a human checked (1 or more), or leave it out",
			"acceptUnreadable %d is not a count", *n)
	}
	return nil
}

func setTrimmed(dst *string, v *string) {
	if v != nil {
		*dst = strings.TrimSpace(*v)
	}
}

// runConfigChange is the flow of a command that changes config.yaml alone:
// set applies the input to the target, checks refuse before any write.
func (a *applier) runConfigChange(ctx context.Context, set func(*config.Config), checks ...func() error) error {
	if err := a.readCurrent(); err != nil {
		return err
	}
	if a.curBytes == nil {
		return refuse(CodeConfigRefused, "provision the connector with apply first", "there is no config.yaml: this command changes a configured connector")
	}
	a.tgt = a.cur
	a.tgt.ImageFolders = append([]string(nil), a.cur.ImageFolders...)
	set(&a.tgt)
	startCheck := a.tgt
	startCheck.TLS = config.TLSConfig{} // the pair is not this command's
	if err := api.CheckConfig(startCheck); err != nil {
		return refuse(CodeConfigRefused, "fix the input: the connector would refuse to start on this config", "%v", err)
	}
	for _, f := range checks {
		if err := f(); err != nil {
			return err
		}
	}
	if r := a.unreadableSettled(); r != nil { // review m3: the command's one total
		return r
	}
	out, err := config.Marshal(a.tgt)
	if err != nil {
		return refuse(CodeWriteFailed, "report it", "%v", err)
	}
	changed := !bytes.Equal(out, a.curBytes)
	folders := len(a.creates) > 0 || len(a.lockdowns) > 0 // the orders command's (digi-mcp G-160)
	if a.check {
		c := &CheckResult{Config: "unchanged", OrderCounter: a.moveOrders, Create: a.createdPaths()}
		if changed {
			c.Config = configDiff(a.cur, a.tgt)
		}
		c.Restart = changed || folders || (a.running && configStale(a.curMod, a.svc.ProcessStart))
		a.res.Check = c
		return nil
	}
	if folders {
		return a.writeWithFolders(ctx, changed)
	}
	if !changed {
		a.step("config", false, "")
		if !a.running {
			a.step("restart", false, "the service is stopped, and a command with nothing to change does not start it")
			return nil
		}
		return a.restartAndProve(ctx)
	}
	if err := a.idle(ctx, "before anything is written"); err != nil {
		return err
	}
	if err := a.env.Sys.ProtectDataDir(); err != nil {
		return refuse(CodeWriteFailed, `see "The service will not start" in docs/troubleshooting.md`,
			"the data directory could not be protected, so nothing was written: %v", err)
	}
	if err := a.captureFiles(configFile); err != nil {
		return err
	}
	if err := a.writeConfig(); err != nil {
		return a.fail(err)
	}
	if err := a.env.Sys.ProtectDataDir(); err != nil {
		a.warn("the data directory could not be protected after the write (%v); the service sets it at its start, and refuses to start if it cannot", err)
	}
	return a.restartAndProve(ctx)
}
