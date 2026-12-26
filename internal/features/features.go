// Package features is this build's feature list: what its provision.exe and link accept beyond plan 068 P1's
// commands, by the names digi-mcp gives them (digi-mcp internal/onprem: knownFeatures, plan086Features,
// plan087Features and the features08x.go files). digi-mcp refuses a change that needs a feature the box's pinned build
// lacks (box_too_old) before anything reaches the box, so the list is what a box can be asked to do.
//
// The release workflow publishes it as the FEATURES asset (cmd/connector-features), listed in SHA256SUMS, and the team
// key's holder signs it with that SHA256SUMS: `digi-mcp link pin <tag>` reads FEATURES instead of guessing the features
// from the newest pinned release (digi-mcp G-240, L138). The release never signs itself: the workflow holds no team key.
//
// The list is held to the code by two tests: internal/link (every command a feature names is in the link's fixed set,
// every command of that set is P1's or claimed by exactly one feature, the upgrade spec's inputs) and
// internal/provision (every provision input a feature names is a field of that command's input). A command or an
// input added without its feature fails there; a feature named here that the code does not have fails there too.
package features

import (
	"reflect"
	"regexp"
	"strings"
)

// Feature is one name and the code that makes it true.
type Feature struct {
	Name string
	// Commands are the link commands it adds (internal/link's fixed set, the link's own answers included).
	Commands []string
	// Inputs are the input fields it adds, "<command>.<json path>": "orders.hasRunLogDir", "apply.db.mode".
	Inputs []string
	// Other says what it adds that no command or input shows (the link's own executable, the policy stream).
	Other string
}

// BaseCommands are plan 068 P1's (and the link's hashes): every build has them, so no feature names them.
var BaseCommands = []string{"version", "discover", "apply-check", "apply", "verify", "restore", "hashes"}

// List is every feature this build has, in the order digi-mcp's pins list them. Add one with its code, at the end;
// never rename or remove one a release shipped (digi-mcp reads the name).
var List = []Feature{
	{Name: "options", Inputs: []string{"apply.options"}},
	{Name: "options_cmd", Commands: []string{"options-check", "options"}},
	{Name: "link", Other: "the connector link: digi-erp-connector-link.exe ships, and the installer pairs it with a code (plan 083)"},
	{Name: "auth", Commands: []string{"auth-check", "auth"}},
	{Name: "service", Commands: []string{"service-check", "service"}},
	{Name: "db", Commands: []string{"db-check", "db"}},
	{Name: "dbless", Inputs: []string{"apply.db.mode"}},
	{Name: "daemon", Commands: []string{"daemon-restart", "daemon-stop", "daemon-start"}},
	{Name: "logs", Commands: []string{"logs"}},
	{Name: "state", Commands: []string{"state"}},
	{Name: "link_status", Commands: []string{"link-status"}},
	{Name: "firewall_remove", Commands: []string{"firewall-remove-check", "firewall-remove"}},
	{Name: "upgrade_link", Commands: []string{"upgrade", "upgrade-result"}},
	{Name: "receipts", Commands: []string{"receipts-check", "receipts"}},
	{Name: "orders", Commands: []string{"orders-check", "orders"}},
	{Name: "receipt_seed", Commands: []string{"receipt-seed"}},
	{Name: "doc_rules", Commands: []string{"counters-check", "counters", "documents-check", "documents"}},
	{Name: "folder_acl", Commands: []string{"folder-acl-check", "folder-acl"}},
	{Name: "auto_upgrade", Inputs: []string{"upgrade.healthMinutes", "upgrade.rollback"},
		Other: "the link's policy stream: signed upgrade policies, the window, the health check and one rollback (plan 088)"},
	{Name: "inflight", Commands: []string{"inflight-check", "inflight"}},
	{Name: "folder_acl_carry_over", Inputs: []string{"folder-acl.carryOver"}},
	{Name: "order_import", Inputs: []string{"orders.hasImportTimeoutSeconds", "orders.hasMoveRefusedOrders", "orders.hasOrderPrecheck", "orders.hasRunLogDir"}},
	{Name: "masofon_read", Inputs: []string{"state.orderNumber"}, Other: "logs' sources masofon and masofon-errors"},
	{Name: "shell", Commands: []string{"shell"}},
	{Name: "receipt_import", Inputs: []string{"state.receiptNumber"}},
	{Name: "masofon_profile", Commands: []string{"masofon-profile-check", "masofon-profile"}, Inputs: []string{"state.importUser"}},
	// digi-mcp G-160 (v1.0.50): the orders command creates its missing folders privately and locks down a folder
	// others can write to before it binds it, both undone by restore <changeSet>.
	{Name: "orders_folders", Inputs: []string{"orders.ensureFolders", "orders.lockdown", "orders.carryOver"}},
	// plan 103 (v1.0.54): the box moves to another relay make-before-break on a signed command (internal/link
	// commands_relay.go).
	{Name: "relay_move", Commands: []string{"relay-move"}},
	// The owner's decision (2026-12-03): behind the link an order importer others can change runs once a person
	// accepted its writers by name (importer.acceptedWriters, kept as hasImporterAcceptedWriters).
	{Name: "importer_accepted_writers", Inputs: []string{"orders.importer.acceptedWriters", "apply.importer.acceptedWriters"}},
	// The owner's decision (2026-12-03): the remote shell on a domain controller where its opt-in says so, and setup
	// turning the shell on on a first install.
	{Name: "shell_dc", Other: "the remote shell on a domain controller where its opt-in (link shell.yaml) says domainController (shell on --domain-controller); setup runs shell on --domain-controller --unless-decided on a first install"},
	// digi-mcp G-259: the documents command (typed folder keys) and the receipts command (sendReceiptDir) create
	// their missing folders privately and lock down a folder others can write to before they bind it, as the orders
	// command does (orders_folders), both undone by restore <changeSet>.
	{Name: "documents_folders", Inputs: []string{"documents.ensureFolders", "documents.lockdown", "documents.carryOver"}},
	{Name: "receipts_folders", Inputs: []string{"receipts.ensureFolders", "receipts.lockdown", "receipts.carryOver"}},
	// Review of #44: state's createdFolders — each folder a kept change set created, read again (there, the same
	// folder by its recorded file ID, who besides the administrators can write to it) — for digi-mcp's verify.
	{Name: "created_folders_state", Other: "state's createdFolders: each folder a kept change set created, read again"},
	// digi-mcp G-291: state {"documentCodes": true} reads the company's Hashavshevet-6 document codes and the
	// document type each becomes (internal/provision state_document_codes.go) — what an order's documentId, or the
	// connector's own 30 / 32 / 40 / 74, would create in this company.
	{Name: "document_codes", Inputs: []string{"state.documentCodes"}},
	// plan 103 phase 4: a pairing token may name its relay. digi-mcp hands a CODE@host token only to an installer whose
	// build lists this.
	{Name: "pair_relay", Other: "pair CODE@<relay host> (the Hub's name or one label under relay.digitrade-admin.org) writes relay: to link.yaml before the link dials; preflight --relay <name or wss URL>; setup's pairing page and /PAIRCODE= take the token"},
	// digi-mcp G-325: apply's db.skipProcedures creates no Hasavshevet procedures in the company's database (a vendor
	// that allows no object of ours there; prices and stock then come from saved queries).
	{Name: "skip_procedures", Inputs: []string{"apply.db.skipProcedures"}},
	// digi-mcp G-327 (maayan, 2026-12-13): with skipProcedures and leastPrivilege off, apply keeps the client's own
	// login — behind the link too — only once the box proved, with it, that it reads and nothing else (apply --check,
	// apply; verify's db.reader again).
	{Name: "reader_login", Inputs: []string{"verify.db.reader"}, Other: "behind the link apply takes skipProcedures with the client's own login once it is proved read-only (login_not_read_only otherwise)"},
	// plan 101 TE.22 (DIG-2274): the views Digi reads the company database through (docs/digi-views.md).
	{Name: "digi_views", Other: "the box's own command digi-views plan|apply|verify|remove, the daemon's nightly check of the views, state's digiViews"},
}

// NameShape is a feature name as digi-mcp reads one from FEATURES.
var NameShape = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// Names is List's names, in its order.
func Names() []string {
	out := make([]string, len(List))
	for i, f := range List {
		out[i] = f.Name
	}
	return out
}

// File is the FEATURES asset: one name per line, LF, a trailing newline.
func File() []byte {
	var b []byte
	for _, n := range Names() {
		b = append(b, n...)
		b = append(b, '\n')
	}
	return b
}

// HasInput says whether the struct type t (a command's input) has the field path names: json names, dot-separated, a
// pointer or a slice element followed into its struct. The tests hold Inputs to the code with it.
func HasInput(t reflect.Type, path string) bool {
	for _, part := range strings.Split(path, ".") {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return false
		}
		f, ok := jsonField(t, part)
		if !ok {
			return false
		}
		t = f.Type
	}
	return true
}

// jsonField is t's field whose json name is name, embedded structs' fields included.
func jsonField(t reflect.Type, name string) (reflect.StructField, bool) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case tag == "-":
			continue
		case tag == "" && f.Anonymous:
			et := f.Type
			if et.Kind() == reflect.Pointer {
				et = et.Elem()
			}
			if et.Kind() == reflect.Struct {
				if sub, ok := jsonField(et, name); ok {
					return sub, true
				}
			}
			continue
		case tag == "":
			tag = f.Name
		}
		if tag == name {
			return f, true
		}
	}
	return reflect.StructField{}, false
}
