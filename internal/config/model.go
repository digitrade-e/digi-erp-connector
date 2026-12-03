package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type ERPType string
type DBDriver string

const (
	ERPSAP         ERPType = "sap"
	ERPHasavshevet ERPType = "hasavshevet"
)

const (
	DBDriverMSSQL DBDriver = "mssql"
)

type DBConfig struct {
	Driver   DBDriver `yaml:"driver"`
	Host     string   `yaml:"host"`
	Port     int      `yaml:"port"`
	User     string   `yaml:"user"`
	Database string   `yaml:"database"`
	// Encrypt requests TLS for the connection. When false the DSN omits the
	// option entirely and the driver default applies — unchanged behaviour for
	// existing installs. electron-mssql-app set encrypt:true.
	Encrypt bool `yaml:"encrypt,omitempty"`
	// TrustServerCertificate skips certificate validation — required when SQL
	// Server presents a self-signed certificate, as a default local instance
	// does. Only meaningful together with Encrypt.
	TrustServerCertificate bool `yaml:"trustServerCertificate,omitempty"`
}

// TLSConfig serves the API over HTTPS instead of plaintext HTTP.
//
// Without it every request — including the bearer token — crosses the network in
// cleartext, which matters as soon as apiListen is anything but a loopback
// address. Configure it whenever the backend is on another machine.
//
// Both files must be PEM. A certificate chain goes in CertFile, leaf first.
type TLSConfig struct {
	CertFile string `yaml:"certFile,omitempty"`
	KeyFile  string `yaml:"keyFile,omitempty"`
}

// Enabled reports whether TLS was asked for. Setting only one of the two counts
// as enabled on purpose: the server then refuses to start rather than quietly
// serving plaintext when the operator believed they had configured HTTPS.
func (t TLSConfig) Enabled() bool {
	return strings.TrimSpace(t.CertFile) != "" || strings.TrimSpace(t.KeyFile) != ""
}

// AuthConfig holds this installation's only credential.
//
// A caller posts the username and password to /auth/token, gets a short-lived
// HS256 token back, and presents that token on every other route. There is no
// second way in: the static bearer token this connector used to accept was
// removed on 2026-08-09, because two credentials meant two things to rotate and
// two ways in for no benefit — erp-manager, the caller that matters, only ever
// used this one.
//
// Both weaknesses of the scheme it descends from are fixed here:
//   - Secret is generated per installation and never has a default. A constant
//     compiled into the binary would let anyone with the source mint tokens.
//   - Username and Password are set by the operator, not shipped.
type AuthConfig struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	// Secret signs issued tokens. Generated on first run if empty; changing it
	// invalidates every token already issued, which callers recover from by
	// re-authenticating on the 401.
	Secret string `yaml:"secret"`
	// TokenTTL is a Go duration ("30m", "1h"). Empty means DefaultTokenTTL.
	TokenTTL string `yaml:"tokenTTL,omitempty"`
}

// Validate reports why this installation has no usable credential, so the daemon
// refuses to start and the GUI refuses to save rather than serving an exchange
// that accepts blanks — which would be an open door, not an inconvenience.
//
// Both callers share this one function: a check that lives in only one of them
// is a check the other can walk past.
//
// Secret is not required here — the daemon generates one on first run — but the
// server checks it separately, because by the time it builds a signer a missing
// secret means generation failed.
func (a AuthConfig) Validate() error {
	if strings.TrimSpace(a.Username) == "" || strings.TrimSpace(a.Password) == "" {
		return errors.New("auth.username and auth.password are required")
	}
	return nil
}

// TokenTTLValid reports whether TokenTTL parses. TTL falls back silently on a
// malformed value so a typo cannot take a running installation offline; this
// exists for the GUI, where the same typo can be pointed at while the operator
// is still in front of the field.
func (a AuthConfig) TokenTTLValid() bool {
	t := strings.TrimSpace(a.TokenTTL)
	if t == "" {
		return true
	}
	d, err := time.ParseDuration(t)
	return err == nil && d > 0
}

// DefaultTokenTTL matches what callers of this exchange have historically
// assumed. Note a caller may cache the token past its expiry and only
// re-authenticate when a request is rejected, so this bounds damage rather than
// controlling refresh timing.
const DefaultTokenTTL = 30 * time.Minute

// TTL returns the configured token lifetime, or the default when unset or
// unparseable. Malformed values fall back rather than failing startup: a typo
// here must not take an installation offline.
func (a AuthConfig) TTL() time.Duration {
	if strings.TrimSpace(a.TokenTTL) == "" {
		return DefaultTokenTTL
	}
	d, err := time.ParseDuration(a.TokenTTL)
	if err != nil || d <= 0 {
		return DefaultTokenTTL
	}
	return d
}

// DBPasswordKey is the secrets-store key of erp's database password
// (secrets/db_password_<erp>.bin). One definition: the daemon reads what the
// GUI and digi-erp-connector-provision write.
func DBPasswordKey(erp ERPType) string {
	return "db_password_" + string(erp)
}

// QueriesConfig tunes execution of saved queries (the /api/sqlqueries runner).
type QueriesConfig struct {
	TimeoutSeconds int `yaml:"timeoutSeconds,omitempty"` // 0 → default (30s)
	MaxRows        int `yaml:"maxRows,omitempty"`        // 0 → default (10000)
}

type Config struct {
	ERP          ERPType  `yaml:"erp"`
	APIListen    string   `yaml:"apiListen"`
	Debug        bool     `yaml:"debug"`
	ERPUser      string   `yaml:"erpUser"`
	ImageFolders []string `yaml:"imageFolders"`
	// SendOrderDir is the working directory for Hasavshevet import files.
	// IMOVEIN.doc/.prm are written here; history/<orderNum>/ subdirs are created beneath it.
	SendOrderDir string `yaml:"sendOrderDir"`
	// HasExePath is the absolute path to has.exe (Hasavshevet importer, Windows only).
	// Leave empty to skip automatic import execution — files will still be written.
	HasExePath string `yaml:"hasExePath"`
	// HasParamFile is the parameter file passed to has.exe (e.g. digi_perm.bat).
	HasParamFile string `yaml:"hasParamFile"`
	// HasBatFile is the absolute path to the Masofon-generated BAT launcher
	// (e.g. C:\Hash7\digi.bat). When set, it is invoked via cmd.exe /C after
	// each order's IMOVEIN files are written. Takes precedence over HasExePath.
	// The BAT is executed from its own directory so relative paths inside it
	// (e.g. -p"digi.bat") resolve correctly.
	HasBatFile string `yaml:"hasBatFile"`
	// HasImporterAcceptedWriters are the accounts besides the administrators a
	// person accepted may change the order importer (hasBatFile or hasExePath),
	// as Writers names them ("Everyone", "BUILTIN\Users"): behind the link the
	// daemon runs it while every writer is one of these, and refuses it again
	// when another appears (the owner's decision, 2026-12-03; digi-brain
	// decisions). Written only by the signed orders/apply commands with
	// importer.allowWritable and acceptedWriters; never by the GUI. A build
	// before it ignores the key and refuses the importer (fails closed).
	HasImporterAcceptedWriters []string `yaml:"hasImporterAcceptedWriters,omitempty"`
	// HasImportTimeoutSeconds caps one run of the order importer (hasBatFile
	// or hasExePath): when it passes, the importer's whole process tree is
	// killed (cmd.exe and has.exe) and the next order can go. 0 (the default)
	// = no cap, today's behaviour: a run that never ends — a message box under
	// the service account — then blocks every later order and receipt. When
	// set, 30–3600. Killing has.exe can interrupt an import mid-way: pick a
	// value well above the box's slowest run and confirm the order in
	// Hashavshevet (the order status's import check) before resending it.
	// research/reverse-engineering/hasavshevet-importer.md P5.
	HasImportTimeoutSeconds int `yaml:"hasImportTimeoutSeconds,omitempty"`
	// HasMoveRefusedOrders (opt-in, P3): when the order importer refused the
	// order (its import check is failed), move the IMOVEIN.doc it left in
	// sendOrderDir to sendOrderDir\refused\IMOVEIN_<n>.doc, so no later run of
	// the Masofon profile imports it again behind the connector's back (a
	// refused file is retried by every run). Needs an order importer
	// (hasBatFile or hasExePath); refused with sendOrderPickupDir. Whether a
	// refused order may be retried by the ERP is the tenant's decision: off
	// by default.
	HasMoveRefusedOrders bool `yaml:"hasMoveRefusedOrders,omitempty"`
	// HasRunLogDir is the folder where the Masofon runs leave their logs
	// (<bat>.ok|err.DMY-….LOG): Masofon2's "error-log folder". Empty (the
	// default) = masofon.ini's [general] ErrDataPath, read on every order
	// from beside the BAT, else beside has.exe. Set it when the service
	// cannot read masofon.ini or the logs are elsewhere. Absolute; needs an
	// order importer (hasBatFile or hasExePath); refused with
	// sendOrderPickupDir. research/reverse-engineering/hasavshevet-run-logs.md P9.
	HasRunLogDir string `yaml:"hasRunLogDir,omitempty"`
	// HasOrderPrecheck (opt-in, P4): before a new order gets a number, check
	// in the company database what Hashavshevet's importer would refuse — the
	// account (when the order carries none), every item key, and the line-4
	// document code (DocumentsDefV6 → DocumentsDef) — and answer 400
	// VALIDATION_ERROR instead of a refused import later. A repeat of a known
	// historyId is never checked. A database that cannot be read lets the order
	// through (logged). Needs db.database. Refusing orders up front is the
	// tenant's decision: off by default.
	HasOrderPrecheck bool `yaml:"hasOrderPrecheck,omitempty"`
	// SendOrderPickupDir switches orders to model (a) (DIG-1297): each order is
	// published as ONE file, IMOVEIN_<n>.doc (TMP_IMOVEIN_<n>.doc for a
	// return), into this folder, where the ERP's own scheduler imports it — on
	// BFL, WizSched reading C:\xampp\htdocs\herp beside the legacy app. The
	// connector then writes no .prm there (the scheduler has its own), runs no
	// importer, and never replaces a file: a name already taken fails the
	// order. sendOrderDir stays the connector's own folder (counter and
	// history copies), so it must not be this folder. Empty = today's model:
	// the fixed IMOVEIN.doc/.prm in sendOrderDir and the configured importer.
	// Absolute. See docs/hasavshevet-send-order.md § Model (a).
	SendOrderPickupDir string `yaml:"sendOrderPickupDir,omitempty"`
	// SendOrderFormat is the IMOVEIN layout the order file is written in:
	// "official" (empty = official: Hashavshevet's documented 2891-byte record,
	// today's bytes) or "legacy" (the old Digitrade app's layout, the one a
	// scheduler set up for it reads: 37 fields, each padded plus one space).
	SendOrderFormat string `yaml:"sendOrderFormat,omitempty"`

	// SendReceiptDir is the folder Hashavshevet's receipt importer reads
	// (KUPAIN_{n}.doc + KUPAIN.prm) — POST /api/sendReceipt. Unset means this
	// installation does not write receipts: the route answers 503
	// RECEIPTS_NOT_CONFIGURED and touches no disk. It must not be
	// SendOrderDir (ValidateReceipts). The receipt number store, the
	// idempotency index and the history copies live in the data directory,
	// never here. See docs/hasavshevet-send-receipt.md.
	SendReceiptDir string `yaml:"sendReceiptDir,omitempty"`
	// HasReceiptBatFile switches receipts to model (b): this BAT is run (via
	// cmd.exe /C, from its own folder, 90 s cap) once after each receipt file
	// is written. Empty (and no HasReceiptParamFile) is model (a): files only,
	// imported by hand. Absolute.
	HasReceiptBatFile string `yaml:"hasReceiptBatFile,omitempty"`
	// HasReceiptParamFile is model (b) the has.exe way, the mirror of
	// sendOrder's HasExePath + HasParamFile: the orders' has.exe (HasExePath)
	// is run with this parameter file, from SendReceiptDir, 90 s cap, once
	// after each receipt file is written. Absolute; needs an absolute
	// HasExePath; refused together with HasReceiptBatFile (ambiguous).
	HasReceiptParamFile string `yaml:"hasReceiptParamFile,omitempty"`
	// ReceiptCardNames overrides the built-in card-name table used for the
	// receipt's card name (KUPAIN F17), keyed by the raw HYP code.
	ReceiptCardNames ReceiptCardNamesConfig `yaml:"receiptCardNames,omitempty"`

	// Documents (plan 087, DIG-1563): typed folders and named counters, the
	// meaning on this box of the keys a documentRule names. Empty = today's
	// behaviour. Written by the provision commands counters and documents.
	Documents DocumentsConfig `yaml:"documents,omitempty"`

	DB      DBConfig      `yaml:"db"`
	TLS     TLSConfig     `yaml:"tls"`
	Auth    AuthConfig    `yaml:"auth"`
	Queries QueriesConfig `yaml:"queries"`
}

// ReceiptCardNamesConfig is the receiptCardNames block: HYP Issuer and Brand
// codes (as strings) to the card name written in the receipt. An entry
// replaces the built-in name for that code only; an empty name means no
// override. hasavshevet.ValidateReceiptConfig refuses a name that cannot be
// written (not Windows-1255, wider than the field).
type ReceiptCardNamesConfig struct {
	Issuer map[string]string `yaml:"issuer,omitempty"`
	Brand  map[string]string `yaml:"brand,omitempty"`
}

// OrdersConfigured reports whether this installation writes orders: it needs
// erp: hasavshevet and a sendOrderDir. Derived rather than a separate switch,
// so the two can never disagree.
func (c Config) OrdersConfigured() bool {
	return c.ERP == ERPHasavshevet && strings.TrimSpace(c.SendOrderDir) != ""
}

// The values of sendOrderFormat.
const (
	OrderFormatOfficial = "official"
	OrderFormatLegacy   = "legacy"
)

// OrderFormat is the configured IMOVEIN layout: OrderFormatOfficial when
// sendOrderFormat is empty. ValidateOrders refuses any other value.
func (c Config) OrderFormat() string {
	if f := strings.TrimSpace(c.SendOrderFormat); f != "" {
		return f
	}
	return OrderFormatOfficial
}

// Bounds of hasImportTimeoutSeconds when it is set (0 = no cap).
const (
	MinImportTimeoutSeconds = 30
	MaxImportTimeoutSeconds = 3600
)

// OrderImportTimeout is the cap on one run of the order importer; 0 = none.
func (c Config) OrderImportTimeout() time.Duration {
	if c.HasImportTimeoutSeconds <= 0 {
		return 0
	}
	return time.Duration(c.HasImportTimeoutSeconds) * time.Second
}

// OrdersPickup reports whether orders are written for a scheduler to pick up
// (model (a)): orders configured and a sendOrderPickupDir.
func (c Config) OrdersPickup() bool {
	return c.OrdersConfigured() && strings.TrimSpace(c.SendOrderPickupDir) != ""
}

// ValidateOrders — only when orders are configured (erp: hasavshevet and a
// sendOrderDir; otherwise it accepts anything) — refuses an unknown
// sendOrderFormat and, for model (a), a pickup folder without an explicit
// sendOrderFormat (the scheduler's PRM reads one layout), or one that is relative, is the
// sendOrderDir or the sendReceiptDir, or holds the sendOrderDir (the counter
// and the history copies, customer data, would sit in the folder the ERP's
// scheduler reads — on a real install under a web root), and an order importer
// configured beside it (hasBatFile, hasParamFile: two importers for one
// stream). hasExePath alone is allowed: receipts' model (b) may use it.
// Folders compare as in ValidateReceipts.
//
// The daemon (api.NewServer, api.CheckConfig) and the GUI save path call it.
// It ends with ValidateDocuments (plan 087), so the three callers check the
// documents block too, whether or not orders are configured.
func (c Config) ValidateOrders() error {
	if err := c.validateOrderKeys(); err != nil {
		return err
	}
	return c.ValidateDocuments()
}

func (c Config) validateOrderKeys() error {
	if !c.OrdersConfigured() {
		return nil
	}
	switch strings.TrimSpace(c.SendOrderFormat) {
	case "", OrderFormatOfficial, OrderFormatLegacy:
	default:
		return fmt.Errorf("sendOrderFormat %q is not a layout this connector writes: use %q or %q",
			strings.TrimSpace(c.SendOrderFormat), OrderFormatOfficial, OrderFormatLegacy)
	}
	if t := c.HasImportTimeoutSeconds; t != 0 && (t < MinImportTimeoutSeconds || t > MaxImportTimeoutSeconds) {
		return fmt.Errorf("hasImportTimeoutSeconds %d is out of range: 0 (no cap) or %d-%d",
			t, MinImportTimeoutSeconds, MaxImportTimeoutSeconds)
	}
	if c.HasMoveRefusedOrders {
		if strings.TrimSpace(c.SendOrderPickupDir) != "" {
			return errors.New("hasMoveRefusedOrders works with the connector's own importer (model (b)); it is refused with sendOrderPickupDir")
		}
		if strings.TrimSpace(c.HasBatFile) == "" && strings.TrimSpace(c.HasExePath) == "" {
			return errors.New("hasMoveRefusedOrders needs an order importer: hasBatFile or hasExePath")
		}
	}
	if dir := strings.TrimSpace(c.HasRunLogDir); dir != "" {
		if strings.TrimSpace(c.SendOrderPickupDir) != "" {
			return errors.New("hasRunLogDir works with the connector's own importer (model (b)); it is refused with sendOrderPickupDir")
		}
		if strings.TrimSpace(c.HasBatFile) == "" && strings.TrimSpace(c.HasExePath) == "" {
			return errors.New("hasRunLogDir needs an order importer: hasBatFile or hasExePath")
		}
		if !filepath.IsAbs(dir) {
			return fmt.Errorf("hasRunLogDir %q must be an absolute path", dir)
		}
	}
	if c.HasOrderPrecheck && strings.TrimSpace(c.DB.Database) == "" {
		return errors.New("hasOrderPrecheck needs the company database (db.database) to check orders against")
	}
	pickup := strings.TrimSpace(c.SendOrderPickupDir)
	if pickup == "" {
		return nil
	}
	// The scheduler reads with a PRM of its own, made for one layout; a pickup
	// folder with the layout left to the default would hand BFL's
	// legacy-layout PRM the official record (a garbled document in the books).
	if strings.TrimSpace(c.SendOrderFormat) == "" {
		return fmt.Errorf("sendOrderPickupDir is set but sendOrderFormat is not: name the layout the scheduler's PRM reads (%q or %q)",
			OrderFormatOfficial, OrderFormatLegacy)
	}
	if !filepath.IsAbs(pickup) {
		return fmt.Errorf("sendOrderPickupDir %q must be an absolute path", pickup)
	}
	fold := runtime.GOOS == "windows"
	order := strings.TrimSpace(c.SendOrderDir)
	if sameDir(order, pickup, fold) || insideDir(order, pickup, fold) {
		return fmt.Errorf("sendOrderPickupDir %q holds the sendOrderDir: the order counter and history copies must not sit in the folder the scheduler reads", pickup)
	}
	if receipt := c.ReceiptDir(); receipt != "" && sameDir(receipt, pickup, fold) {
		return fmt.Errorf("sendOrderPickupDir %q is the sendReceiptDir: orders and receipts need folders of their own", pickup)
	}
	if strings.TrimSpace(c.HasBatFile) != "" || strings.TrimSpace(c.HasParamFile) != "" {
		return errors.New("sendOrderPickupDir is set together with an order importer (hasBatFile / hasParamFile): " +
			"with a pickup folder the ERP's scheduler imports and the connector runs none — keep one")
	}
	return nil
}

// ReceiptsConfigured reports whether this installation writes receipts: it
// needs erp: hasavshevet and a receipt folder (ReceiptDir: the typed folder
// documents.receipts.folder names, else sendReceiptDir). Derived, like
// orders, so a switch and the folder can never disagree.
func (c Config) ReceiptsConfigured() bool {
	return c.ERP == ERPHasavshevet && c.ReceiptDir() != ""
}

// ValidateReceipts — only when receipts are configured (erp: hasavshevet and a
// sendReceiptDir; otherwise it accepts anything) — refuses an ambiguous or
// relative receipt import (validateReceiptImport), a relative sendReceiptDir,
// and one that is the sendOrderDir. Both importers write fixed-name files into their folder and run
// from it, and the receipt folder sits under a web root on a real install;
// sharing one would mix the two imports. The comparison is after Clean and symlink resolution,
// and case-insensitive on Windows, so a trailing slash, a "..", a link or a
// different case cannot sneak the same folder past it.
//
// The daemon (api.NewServer) and the GUI save path both call it, through
// hasavshevet.ValidateReceiptConfig.
func (c Config) ValidateReceipts() error {
	// Nothing is checked where nothing is used: a stray receipt line on a
	// connector that writes no receipts (no sendReceiptDir, or erp: sap) must
	// never stop it serving orders.
	if !c.ReceiptsConfigured() {
		return nil
	}
	if err := c.validateReceiptImport(); err != nil {
		return err
	}
	order, receipt := strings.TrimSpace(c.SendOrderDir), c.ReceiptDir()
	// A relative folder would resolve against the service's working
	// directory — System32 under the service manager — not where the
	// operator meant.
	if !filepath.IsAbs(receipt) {
		return fmt.Errorf("%s %q must be an absolute path", c.receiptDirName(), receipt)
	}
	if order == "" {
		return nil
	}
	if sameDir(order, receipt, runtime.GOOS == "windows") {
		return fmt.Errorf("%s %q is the sendOrderDir: receipts need a folder of their own", c.receiptDirName(), receipt)
	}
	return nil
}

// receiptDirName names where ReceiptDir comes from, for an error.
func (c Config) receiptDirName() string {
	if k := strings.TrimSpace(c.Documents.Receipts.Folder); k != "" {
		return "documents.receipts.folder " + k + "'s path"
	}
	return "sendReceiptDir"
}

// validateReceiptImport checks the model-(b) keys: at most one runner, and
// every path it runs absolute (a relative one would resolve against the
// service's working directory, System32). hasExePath is checked only when the
// receipt import uses it: the order importer has never required it absolute.
func (c Config) validateReceiptImport() error {
	bat := strings.TrimSpace(c.HasReceiptBatFile)
	prm := strings.TrimSpace(c.HasReceiptParamFile)
	exe := strings.TrimSpace(c.HasExePath)
	if bat != "" && prm != "" {
		return errors.New("hasReceiptBatFile and hasReceiptParamFile are both set: the receipt import is ambiguous — keep one")
	}
	if bat != "" && !filepath.IsAbs(bat) {
		return fmt.Errorf("hasReceiptBatFile %q must be an absolute path", bat)
	}
	if prm == "" {
		return nil
	}
	if !filepath.IsAbs(prm) {
		return fmt.Errorf("hasReceiptParamFile %q must be an absolute path", prm)
	}
	if exe == "" {
		return errors.New("hasReceiptParamFile is set but hasExePath is not: the receipt import runs the orders' has.exe")
	}
	if !filepath.IsAbs(exe) {
		return fmt.Errorf("hasExePath %q must be an absolute path when hasReceiptParamFile is set", exe)
	}
	return nil
}

// sameDir reports whether a and b name the same folder after Abs, Clean and
// (when the path exists) symlink resolution; foldCase compares ignoring case.
func sameDir(a, b string, foldCase bool) bool {
	ca, cb := canonicalDir(a), canonicalDir(b)
	if foldCase {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// insideDir reports whether child lies strictly inside parent, compared like
// sameDir.
func insideDir(child, parent string, foldCase bool) bool {
	c, p := canonicalDir(child), canonicalDir(parent)
	if foldCase {
		c, p = strings.ToLower(c), strings.ToLower(p)
	}
	rel, err := filepath.Rel(p, c)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func canonicalDir(p string) string {
	p = filepath.Clean(strings.TrimSpace(p))
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	// A folder that does not exist yet is resolved through its nearest
	// existing ancestor, so it compares with the folders around it: that
	// ancestor may be a link, or on Windows an 8.3 short name
	// (C:\Users\RUNNER~1\…) that EvalSymlinks expands for an existing path only.
	var rest []string
	for dir := p; ; {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			for i := len(rest) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, rest[i])
			}
			return resolved
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return p // nothing on the path exists: its cleaned absolute form is what it will be
		}
		rest = append(rest, filepath.Base(dir))
		dir = parent
	}
}

func ErpValues() []ERPType {
	return []ERPType{ERPSAP, ERPHasavshevet}
}

func ErpOption() []string {
	vals := ErpValues()
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, string(v))
	}
	return out
}

func DBDriverValues() []DBDriver {
	return []DBDriver{DBDriverMSSQL}
}

func DBDriverOptions() []string {
	vals := DBDriverValues()
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, string(v))
	}
	return out
}

func Default() Config {
	return Config{
		ERP:          ERPHasavshevet,
		APIListen:    "127.0.0.1:8080",
		Debug:        false,
		ImageFolders: []string{},
		SendOrderDir: "",
		HasExePath:   "",
		HasParamFile: "",
		HasBatFile:   "",
		DB: DBConfig{
			Driver:   "mssql",
			Host:     "localhost",
			Port:     1433,
			Database: "",
			User:     "",
		},
		Queries: QueriesConfig{
			TimeoutSeconds: 30,
			MaxRows:        10000,
		},
	}
}
