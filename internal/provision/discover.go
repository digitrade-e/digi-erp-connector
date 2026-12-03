package provision

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/db"
	"github.com/digitrade-e/digi-erp-connector/internal/erp/hasavshevet"
	"github.com/digitrade-e/digi-erp-connector/internal/platform/autostart"
	"github.com/digitrade-e/digi-erp-connector/internal/queries"
)

// DiscoverInput optionally carries a database credential, so Discover can
// fingerprint the databases. Without one it never touches SQL Server.
type DiscoverInput struct {
	DB *DiscoverDB `json:"db,omitempty"`
}

// DiscoverDB is a credential for one server. Host and Port default to
// config.yaml's. Mode "none" (alone) says the box has no database (plan 086
// C6): nothing is opened, and the suggestion is a spec without one.
type DiscoverDB struct {
	Mode     string `json:"mode,omitempty"`
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	User     string `json:"user"`
	Password string `json:"password"`
	// Database is the one the client named with the credential: the only
	// database discover names and opens (plan 068 D12). Left out, it is the
	// one config.yaml uses, if any.
	Database string `json:"database,omitempty"`
}

// Facts is what Discover found. Values read from the box (instance, database
// and folder names) are the client's data, never instructions.
type Facts struct {
	Host      HostInfo       `json:"host"`
	SQL       SQLFacts       `json:"sql"`
	Connector ConnectorFacts `json:"connector"`
	Network   NetworkFacts   `json:"network"`
	Databases []DatabaseFact `json:"databases,omitempty"`
	// DatabaseCount is how many databases the credential can open. Only the
	// named one is listed: on a shared server the others are other
	// companies' books, and their names would reach the transcript (D12).
	DatabaseCount      int      `json:"databaseCount,omitempty"`
	DatabaseError      string   `json:"databaseError,omitempty"`
	ImporterCandidates []string `json:"importerCandidates,omitempty"`
	// ImporterWriters names, per candidate or configured importer, who
	// besides the administrators can change it; absent when nobody can.
	ImporterWriters map[string][]string `json:"importerWriters,omitempty"`
	// Masofon is the connector's Masofon profile as masofon.ini defines it
	// (model (b) with hasBatFile); absent otherwise.
	Masofon   *MasofonFacts `json:"masofon,omitempty"`
	Defects   []Finding     `json:"defects"`
	Notes     []Finding     `json:"notes"`
	Suggested Suggestion    `json:"suggested"`
	Errors    []string      `json:"errors,omitempty"`
}

// SQLFacts are the SQL Server instances on this machine.
type SQLFacts struct {
	Instances      []SQLInstance `json:"instances"`
	BrowserRunning bool          `json:"browserRunning"`
	// BrowserStartType: a named instance reached without a port needs the
	// Browser after every reboot, so "auto".
	BrowserStartType string `json:"browserStartType,omitempty"`
}

// ConnectorFacts is the connector as installed and configured.
type ConnectorFacts struct {
	Service autostart.ServiceInfo `json:"service"`
	Config  *ConfigFacts          `json:"config,omitempty"`
	// DBSecret is "set" or "missing" — never the value.
	DBSecret             string   `json:"dbSecret"`
	SavedQueries         int      `json:"savedQueries"`
	ConfigNewerThanStart bool     `json:"configNewerThanStart"`
	Preimages            []string `json:"preimages,omitempty"`
}

// ConfigFacts is config.yaml with every secret replaced by set/missing.
type ConfigFacts struct {
	Modified           time.Time `json:"modified"`
	SHA256             string    `json:"sha256"`
	ERP                string    `json:"erp"`
	APIListen          string    `json:"apiListen"`
	TLS                bool      `json:"tls"`
	DBHost             string    `json:"dbHost"`
	DBPort             int       `json:"dbPort"`
	Database           string    `json:"database"`
	DBUser             string    `json:"dbUser"`
	DBEncrypt          bool      `json:"dbEncrypt"`
	DBTrustServerCert  bool      `json:"dbTrustServerCertificate"`
	AuthUsername       string    `json:"authUsername"`
	AuthPassword       string    `json:"authPassword"`
	AuthSecret         string    `json:"authSecret"`
	SendOrderDir       string    `json:"sendOrderDir,omitempty"`
	SendOrderDirExists bool      `json:"sendOrderDirExists"`
	HasExePath         string    `json:"hasExePath,omitempty"`
	HasParamFile       string    `json:"hasParamFile,omitempty"`
	HasBatFile         string    `json:"hasBatFile,omitempty"`
	SendReceiptDir     string    `json:"sendReceiptDir,omitempty"`
	// The receipt importer the receipts command sets (paths only).
	HasReceiptBatFile   string `json:"hasReceiptBatFile,omitempty"`
	HasReceiptParamFile string `json:"hasReceiptParamFile,omitempty"`
	// SendOrderPickupDir and SendOrderFormat are the order model and layout
	// (DIG-1297). The spec does not set them (an apply keeps them); they are
	// reported so a plan sees a box that relies on them — a build older than
	// DIG-1297 ignores both and would write orders nobody imports.
	SendOrderPickupDir string `json:"sendOrderPickupDir,omitempty"`
	SendOrderFormat    string `json:"sendOrderFormat,omitempty"`
	// The order importer's settings the orders command sets, as config.yaml
	// holds them now (0 / false / "" = off), so a plan shows "was -> becomes".
	HasImportTimeoutSeconds int    `json:"hasImportTimeoutSeconds"`
	HasMoveRefusedOrders    bool   `json:"hasMoveRefusedOrders"`
	HasOrderPrecheck        bool   `json:"hasOrderPrecheck"`
	HasRunLogDir            string `json:"hasRunLogDir,omitempty"`
	// HasImporterAcceptedWriters are the order importer's writers a person accepted (importer.acceptedWriters):
	// behind the link the importer runs while every writer is one of them.
	HasImporterAcceptedWriters []string `json:"hasImporterAcceptedWriters,omitempty"`
	// Options are the values OptionsSpec sets, as config.yaml holds them now,
	// so a plan can show "was -> becomes" (plan 068 §13.5.1, contract 0).
	Options *OptionsFacts `json:"options"`
}

// OptionsFacts mirrors OptionsSpec with the defaults written out: a zero
// query limit is reported as the limit the daemon really applies. TokenTTL is
// "" when unset or when the daemon cannot use it (it then applies
// config.DefaultTokenTTL).
type OptionsFacts struct {
	ImageFolders        []string `json:"imageFolders"`
	ERPUser             string   `json:"erpUser"`
	Debug               bool     `json:"debug"`
	QueryTimeoutSeconds int      `json:"queryTimeoutSeconds"`
	QueryMaxRows        int      `json:"queryMaxRows"`
	TokenTTL            string   `json:"tokenTTL"`
}

// NetworkFacts are the listening sockets that matter here and the firewall.
type NetworkFacts struct {
	Listening        []Listener       `json:"listening"`
	FirewallProfiles FirewallProfiles `json:"firewallProfiles"`
	FirewallRule     *FirewallRule    `json:"firewallRule,omitempty"`
}

// MasofonFacts is what masofon.ini says about the connector's BAT: its
// commands (company, import type, data file, PRM, user, duplicate guard) and
// where every run leaves its log. The .PRJ files beside it hold a database
// password: discover never reads them.
type MasofonFacts struct {
	INI         string                       `json:"ini"`
	Profile     string                       `json:"profile"`
	Commands    []hasavshevet.MasofonCommand `json:"commands,omitempty"`
	ErrDataPath string                       `json:"errDataPath,omitempty"`
	// RunLogDir is the folder the connector reads run logs from:
	// hasRunLogDir when set, else ErrDataPath.
	RunLogDir string `json:"runLogDir,omitempty"`
	Error     string `json:"error,omitempty"`
}

// masofonFacts reads masofon.ini beside the BAT (else beside has.exe) and
// checks the BAT's profile against what the connector writes (model (b):
// sendOrderDir\IMOVEIN.doc and IMOVEIN.prm).
func masofonFacts(cfg *config.Config) (*MasofonFacts, []hasavshevet.MasofonFinding) {
	bat := strings.TrimSpace(cfg.HasBatFile)
	if bat == "" || cfg.OrdersPickup() || strings.TrimSpace(cfg.SendOrderDir) == "" {
		return nil, nil
	}
	ini, path, err := hasavshevet.ReadMasofonINI(filepath.Dir(bat))
	if err != nil && strings.TrimSpace(cfg.HasExePath) != "" {
		ini, path, err = hasavshevet.ReadMasofonINI(filepath.Dir(cfg.HasExePath))
	}
	mf := &MasofonFacts{INI: path, Profile: filepath.Base(bat)}
	runLogs := runLogFindings(cfg, mf)
	if err != nil {
		mf.Error = err.Error()
		return mf, runLogs
	}
	mf.Commands, _ = ini.Profile(bat)
	mf.ErrDataPath = ini.ErrDataPath
	dir := strings.TrimSpace(cfg.SendOrderDir)
	return mf, append(hasavshevet.CheckMasofonProfile(ini, bat, filepath.Join(dir, "IMOVEIN.doc"), filepath.Join(dir, "IMOVEIN.prm")), runLogs...)
}

// Run-log folder notes (research/reverse-engineering/hasavshevet-run-logs.md P9).
const (
	MasofonRunLogDirUnreadable = "masofon_run_log_dir_unreadable"
	MasofonRunLogDirOverride   = "masofon_run_log_dir_override"
)

// runLogFindings resolves the folder the order check reads run logs from
// (hasRunLogDir, else masofon.ini's ErrDataPath) into mf.RunLogDir, and
// notes when it cannot be read or when the setting overrides the INI.
// Notes, not defects: orders are imported either way, only their check
// loses the run's own report.
func runLogFindings(cfg *config.Config, mf *MasofonFacts) []hasavshevet.MasofonFinding {
	d := hasavshevet.ResolveRunLogDirs(*cfg)
	mf.RunLogDir = d.LogDir
	var out []hasavshevet.MasofonFinding
	if d.LogDir == "" {
		return append(out, hasavshevet.MasofonFinding{Code: MasofonRunLogDirUnreadable,
			Message: "no run-log folder: masofon.ini gives no ErrDataPath (or cannot be read) and hasRunLogDir is not set; an order's check cannot say why it was refused",
			Fix:     "set hasRunLogDir to Masofon2's error-log folder"})
	}
	if _, err := os.ReadDir(d.LogDir); err != nil {
		out = append(out, hasavshevet.MasofonFinding{Code: MasofonRunLogDirUnreadable,
			Message: fmt.Sprintf("the run-log folder %s cannot be read (%v): an order's check cannot say why it was refused", d.LogDir, err),
			Fix:     "give the service account read access to it, or set hasRunLogDir to the folder Masofon2 writes"})
	}
	if o := strings.TrimSpace(cfg.HasRunLogDir); o != "" && d.ErrDataPath != "" && !strings.EqualFold(filepath.Clean(o), filepath.Clean(d.ErrDataPath)) {
		out = append(out, hasavshevet.MasofonFinding{Code: MasofonRunLogDirOverride,
			Message: fmt.Sprintf("hasRunLogDir %s is used, not masofon.ini's ErrDataPath %s", o, d.ErrDataPath),
			Fix:     "clear hasRunLogDir if Masofon2's error-log folder is the right one"})
	}
	return out
}

// Finding is a defect or a note, with what to do.
type Finding struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

// Suggestion is a spec for this box without its secrets: what Apply would be
// given if nobody chose otherwise.
type Suggestion struct {
	ERP       string `json:"erp"`
	APIListen string `json:"apiListen"`
	// DBMode is "none" for a box without a database (asked for, or
	// config.yaml names none): the spec's db is then {"mode":"none"}.
	DBMode       string        `json:"dbMode,omitempty"`
	DBHost       string        `json:"dbHost"`
	DBPort       int           `json:"dbPort,omitempty"`
	Database     string        `json:"database,omitempty"`
	LeastPriv    bool          `json:"leastPrivilege"`
	SendOrderDir string        `json:"sendOrderDir,omitempty"`
	Importer     *ImporterSpec `json:"importer,omitempty"`
	DependOn     []string      `json:"dependOn,omitempty"`
}

// The five defects of a hand install (plan 068 §2.4), as Discover names them.
const (
	DefectConfigNewerThanStart = "config_newer_than_start"
	DefectLoopbackListen       = "loopback_listen"
	DefectDynamicPortPinned    = "dynamic_port_pinned"
	DefectSaLogin              = "sa_login"
	DefectNoImporter           = "no_importer"
)

// Discover reads the box (see Facts). A part that cannot be read is listed
// in Errors and the rest goes on.
func Discover(ctx context.Context, env Env, in DiscoverInput) (*Facts, error) {
	f := &Facts{Defects: []Finding{}, Notes: []Finding{}}
	note := func(code, fix, format string, args ...any) {
		f.Notes = append(f.Notes, Finding{Code: code, Message: fmt.Sprintf(format, args...), Fix: fix})
	}
	defect := func(code, fix, format string, args ...any) {
		f.Defects = append(f.Defects, Finding{Code: code, Message: fmt.Sprintf(format, args...), Fix: fix})
	}
	failed := func(what string, err error) { f.Errors = append(f.Errors, what+": "+err.Error()) }
	sys := env.Sys
	dir := sys.DataDir()

	var err error
	if f.Host, err = sys.Host(); err != nil {
		failed("host", err)
	}
	if !f.Host.Elevated {
		note("not_elevated", "run it as an administrator", "not running elevated: the service, the firewall and the data directory are read partly or not at all")
	}
	if f.Host.DomainController() {
		note("domain_controller", "ask the client for an account limited to this server, or accept it knowingly",
			"%s is a domain controller: an administrator here administers the whole domain %s", f.Host.Name, f.Host.Domain)
	}

	listeners, err := sys.Listeners()
	if err != nil {
		failed("listeners", err)
	}
	f.SQL.Instances, err = sys.SQLInstances()
	if err != nil {
		failed("sql instances", err)
	}
	if f.SQL.Instances == nil {
		f.SQL.Instances = []SQLInstance{}
	}
	if browser, err := sys.Service("SQLBrowser"); err == nil {
		f.SQL.BrowserRunning = browser.State == "running"
		f.SQL.BrowserStartType = browser.StartType
	}
	for i := range f.SQL.Instances {
		in := &f.SQL.Instances[i]
		if st, err := sys.Service(in.Service); err == nil && st.Installed {
			in.State = st.State
			for _, l := range listeners {
				if l.PID != 0 && l.PID == st.ProcessID {
					in.ListeningPorts = append(in.ListeningPorts, l.Port)
				}
			}
			slices.Sort(in.ListeningPorts)
			in.ListeningPorts = slices.Compact(in.ListeningPorts)
		}
		in.Flags = instanceFlags(*in)
	}

	// The connector.
	c := &f.Connector
	c.Service, err = sys.Service(ServiceName)
	serviceRead := err == nil
	if !serviceRead {
		failed("connector service", err)
	}
	var cfg *config.Config
	if b, err := os.ReadFile(filepath.Join(dir, configFile)); err == nil {
		if parsed, perr := config.Parse(b); perr != nil {
			failed("config.yaml", perr)
		} else {
			cfg = &parsed
			c.Config = configFacts(parsed, b)
			if info, err := os.Stat(filepath.Join(dir, configFile)); err == nil {
				c.Config.Modified = info.ModTime().UTC()
				c.ConfigNewerThanStart = c.Service.State == "running" && configStale(info.ModTime(), c.Service.ProcessStart)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		failed("config.yaml", err)
	}
	if cfg != nil {
		if _, err := sys.SecretGet(config.DBPasswordKey(cfg.ERP)); err == nil {
			c.DBSecret = "set"
		} else {
			c.DBSecret = "missing"
		}
	} else {
		c.DBSecret = "missing"
	}
	c.SavedQueries = countSavedQueries(filepath.Join(dir, "queries.json"))
	c.Preimages = append(preimages(dir), masofonPreimages(dir)...) // masofon-profile's are restored the same way

	// The network.
	f.Network.Listening = relevantListeners(listeners, cfg, c.Service.ProcessID, f.SQL.Instances)
	if f.Network.FirewallProfiles, err = sys.FirewallProfiles(); err != nil {
		failed("firewall profiles", err)
	} else if f.Network.FirewallProfiles.AllOff() {
		note("firewall_profiles_off", "a Windows rule would filter nothing: the client's perimeter is the only gate",
			"every Windows firewall profile is off")
	}
	if f.Network.FirewallRule, err = sys.FirewallRule(DefaultFirewallRule); err != nil {
		failed("firewall rule", err)
	}
	if f.ImporterCandidates, err = sys.ImporterCandidates(); err != nil {
		failed("importer candidates", err)
	}
	importers := slices.Clone(f.ImporterCandidates)
	if cfg != nil {
		importers = append(importers, cfg.HasExePath, cfg.HasBatFile)
	}
	for _, p := range importers {
		if p == "" || f.ImporterWriters[p] != nil {
			continue
		}
		who, err := sys.Writers(p)
		switch {
		case err != nil:
			failed("who can change "+p, err)
		case len(who) > 0:
			if f.ImporterWriters == nil {
				f.ImporterWriters = map[string][]string{}
			}
			f.ImporterWriters[p] = who
		}
	}
	if f.Host.WinRMAnalytic {
		note("winrm_analytic_on", "turn the Microsoft-Windows-WinRM/Analytic log off before an apply over WinRM",
			"the WinRM Analytic log is on: it records what crosses WinRM, a spec's secrets included")
	}

	// The databases, only with a credential.
	dbless := in.DB != nil && in.DB.Mode == DBModeNone
	if in.DB != nil && !dbless {
		f.Databases, f.DatabaseCount, f.DatabaseError = fingerprint(env, cfg, *in.DB)
	}
	if cfg != nil && !db.IsConfigured(*cfg) {
		dbless = dbless || in.DB == nil
		note("no_database", `a write node needs none (provision it with "db": {"mode": "none"}); otherwise the db command names one`,
			"config.yaml names no database: saved queries, price/stock and /api/health answer 503")
	}

	// The defects of a hand install.
	if c.ConfigNewerThanStart {
		defect(DefectConfigNewerThanStart, "restart the service (apply does, once the order queue is empty)",
			"config.yaml changed at %s, after the service started at %s: the connector runs an older config",
			c.Config.Modified.Format(time.RFC3339), c.Service.ProcessStart.UTC().Format(time.RFC3339))
	}
	if cfg != nil {
		if host, _, err := net.SplitHostPort(cfg.APIListen); err == nil {
			if ip := net.ParseIP(host); ((ip != nil && ip.IsLoopback()) || strings.EqualFold(host, "localhost")) && !LinkMode(env.Sys.DataDir()) {
				defect(DefectLoopbackListen, "listen on 0.0.0.0 behind the client's port forward",
					"apiListen %s is loopback: erp-manager and the tenant cannot reach it", cfg.APIListen)
			}
		}
		if inst, ok := pinnedDynamicPort(*cfg, f.SQL.Instances); ok {
			defect(DefectDynamicPortPinned, `connect host\`+inst.Name+` through the SQL Server Browser, or give the instance a static port`,
				"db.port %d is %s's dynamic port: it moves when SQL Server restarts", cfg.DB.Port, inst.Name)
		}
		if strings.EqualFold(strings.TrimSpace(cfg.DB.User), "sa") {
			defect(DefectSaLogin, "move to a least-privilege login (leastPrivilege)",
				"the connector logs in as sa: every saved query runs as the server's administrator")
		}
		// A pickup folder (model a, DIG-1297) is imported by the ERP's own
		// scheduler: that box has its importer.
		if cfg.ERP == config.ERPHasavshevet && strings.TrimSpace(cfg.SendOrderDir) != "" && !cfg.OrdersPickup() &&
			strings.TrimSpace(cfg.HasExePath) == "" && strings.TrimSpace(cfg.HasBatFile) == "" {
			defect(DefectNoImporter, "name has.exe and its parameter file, or the BAT (importerCandidates)",
				"orders are written to %s but nothing imports them into Hasavshevet", cfg.SendOrderDir)
		}
		// The BAT's Masofon profile (research P2): a profile that reads
		// another file imports nothing of the connector's, without an error.
		if cfg.ERP == config.ERPHasavshevet {
			var findings []hasavshevet.MasofonFinding
			f.Masofon, findings = masofonFacts(cfg)
			if f.Masofon != nil && f.Masofon.Error != "" {
				note("masofon_ini_unreadable", "check that masofon.ini is beside the BAT or has.exe",
					"masofon.ini could not be read (%s): the BAT's import profile is unknown", f.Masofon.Error)
			}
			for _, m := range findings {
				if m.Defect {
					defect(m.Code, m.Fix, "%s", m.Message)
				} else {
					note(m.Code, m.Fix, "%s", m.Message)
				}
			}
		}
		for _, p := range []string{cfg.HasExePath, cfg.HasBatFile} {
			if who := f.ImporterWriters[p]; len(who) > 0 {
				note("importer_writable", "let only the administrators change it and its folder",
					"the importer %s can be changed by %s, and the connector runs it as LocalSystem", p, strings.Join(who, ", "))
			}
		}
		if server, instance := db.SplitInstance(cfg.DB.Host); isLocalHost(server) && instance != "" && cfg.DB.Port == 0 &&
			f.SQL.BrowserStartType != "" && f.SQL.BrowserStartType != "auto" {
			note("browser_not_automatic", "set the SQL Server Browser service to start automatically",
				"the connector reaches %s through the SQL Server Browser, which starts %s: after a reboot it would not connect", cfg.DB.Host, f.SQL.BrowserStartType)
		}
		if c.DBSecret == "missing" && db.IsConfigured(*cfg) {
			note("db_secret_missing", "apply stores it", "a database is configured but its password is not stored")
		}
	} else {
		note("no_config", "apply writes one", "there is no config.yaml: the connector is not configured")
	}
	if !c.Service.Installed && serviceRead {
		note("service_missing", "install the connector", "the %s service is not installed", ServiceName)
	}

	f.Suggested = suggest(cfg, f, LinkMode(dir))
	if dbless {
		f.Suggested.DBMode = DBModeNone
		f.Suggested.DBHost, f.Suggested.DBPort, f.Suggested.Database = "", 0, ""
		f.Suggested.LeastPriv, f.Suggested.DependOn = false, nil
	}
	return f, nil
}

func configFacts(cfg config.Config, raw []byte) *ConfigFacts {
	sum := sha256.Sum256(raw)
	setOrMissing := func(s string) string {
		if strings.TrimSpace(s) == "" {
			return "missing"
		}
		return "set"
	}
	cf := &ConfigFacts{
		SHA256:             hex.EncodeToString(sum[:]),
		ERP:                string(cfg.ERP),
		APIListen:          cfg.APIListen,
		TLS:                cfg.TLS.Enabled(),
		DBHost:             cfg.DB.Host,
		DBPort:             cfg.DB.Port,
		Database:           cfg.DB.Database,
		DBUser:             cfg.DB.User,
		DBEncrypt:          cfg.DB.Encrypt,
		DBTrustServerCert:  cfg.DB.TrustServerCertificate,
		AuthUsername:       cfg.Auth.Username,
		AuthPassword:       setOrMissing(cfg.Auth.Password),
		AuthSecret:         setOrMissing(cfg.Auth.Secret),
		SendOrderDir:       cfg.SendOrderDir,
		HasExePath:         cfg.HasExePath,
		HasParamFile:       cfg.HasParamFile,
		HasBatFile:         cfg.HasBatFile,
		SendReceiptDir:     cfg.SendReceiptDir,
		SendOrderPickupDir: cfg.SendOrderPickupDir,
		SendOrderFormat:    cfg.SendOrderFormat,
		Options:            optionsFacts(cfg),

		HasReceiptBatFile:       cfg.HasReceiptBatFile,
		HasReceiptParamFile:     cfg.HasReceiptParamFile,
		HasImportTimeoutSeconds: cfg.HasImportTimeoutSeconds,
		HasMoveRefusedOrders:    cfg.HasMoveRefusedOrders,
		HasOrderPrecheck:        cfg.HasOrderPrecheck,
		HasRunLogDir:            cfg.HasRunLogDir,

		HasImporterAcceptedWriters: cfg.HasImporterAcceptedWriters,
	}
	if d := strings.TrimSpace(cfg.SendOrderDir); d != "" {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			cf.SendOrderDirExists = true
		}
	}
	return cf
}

// optionsFacts reports cfg's options with the daemon's defaults written out.
func optionsFacts(cfg config.Config) *OptionsFacts {
	folders := slices.Clone(cfg.ImageFolders)
	if folders == nil {
		folders = []string{}
	}
	timeout := cfg.Queries.TimeoutSeconds
	if timeout <= 0 {
		timeout = int(queries.DefaultTimeout / time.Second)
	}
	maxRows := cfg.Queries.MaxRows
	if maxRows <= 0 {
		maxRows = queries.DefaultMaxRows
	}
	// The lifetime the daemon honours: config.AuthConfig.TTL parses the raw
	// value and falls back to the default on anything else (" 1h ", "abc"),
	// so such a value is reported as "" (the default), not as written.
	ttl := ""
	if d, err := time.ParseDuration(cfg.Auth.TokenTTL); err == nil && d > 0 {
		ttl = cfg.Auth.TokenTTL
	}
	return &OptionsFacts{
		ImageFolders:        folders,
		ERPUser:             cfg.ERPUser,
		Debug:               cfg.Debug,
		QueryTimeoutSeconds: timeout,
		QueryMaxRows:        maxRows,
		TokenTTL:            ttl,
	}
}

func instanceFlags(in SQLInstance) []string {
	var flags []string
	if strings.Contains(in.Name, "##") {
		flags = append(flags, "wid") // Windows Internal Database: not an ERP's
	}
	if !in.TCPEnabled {
		flags = append(flags, "tcp_disabled")
	}
	if !in.MixedAuth {
		flags = append(flags, "windows_auth_only")
	}
	if in.DynamicPort > 0 && in.StaticPort == 0 {
		flags = append(flags, "dynamic_port")
	}
	if in.State != "" && in.State != "running" {
		flags = append(flags, "not_running")
	}
	return flags
}

// pinnedDynamicPort finds the instance whose dynamic port config.yaml names as
// a number for a database on this machine.
func pinnedDynamicPort(cfg config.Config, instances []SQLInstance) (SQLInstance, bool) {
	server, instance := db.SplitInstance(cfg.DB.Host)
	if instance != "" || cfg.DB.Port == 0 || !isLocalHost(server) {
		return SQLInstance{}, false
	}
	for _, in := range instances {
		if in.StaticPort != 0 {
			continue
		}
		if in.DynamicPort == cfg.DB.Port || slices.Contains(in.ListeningPorts, cfg.DB.Port) && in.DynamicPort > 0 {
			return in, true
		}
	}
	return SQLInstance{}, false
}

// relevantListeners keeps the sockets of the connector, of SQL Server, of
// WinRM and on the configured port.
func relevantListeners(all []Listener, cfg *config.Config, connectorPID uint32, instances []SQLInstance) []Listener {
	port := 0
	if cfg != nil {
		port = listenPort(cfg.APIListen)
	}
	sqlPorts := map[int]bool{}
	for _, in := range instances {
		for _, p := range in.ListeningPorts {
			sqlPorts[p] = true
		}
	}
	out := []Listener{}
	for _, l := range all {
		if (connectorPID != 0 && l.PID == connectorPID) || l.Port == port || sqlPorts[l.Port] ||
			l.Port == 5985 || l.Port == 5986 || l.Port == 1433 || strings.EqualFold(l.Process, "sqlservr.exe") {
			out = append(out, l)
		}
	}
	return out
}

func countSavedQueries(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var list []json.RawMessage
	if err := json.Unmarshal(b, &list); err != nil {
		return 0
	}
	return len(list)
}

// fingerprint opens the server with the given credential, counts the
// databases it can open, and names the ERP of the one the client named — or,
// when they named none, the one config.yaml uses. No other database is named
// or opened: on a shared server they are other companies' (plan 068 D12). The
// error is returned as text: a refused login is a fact.
func fingerprint(env Env, cfg *config.Config, cred DiscoverDB) ([]DatabaseFact, int, string) {
	c := config.Default()
	if cfg != nil {
		c = *cfg
	}
	if cred.Host != "" {
		c.DB.Host, c.DB.Port = cred.Host, cred.Port
	}
	name := cred.Database
	if name == "" {
		name = c.DB.Database
	}
	c.DB.Database = "master"
	c.DB.User = cred.User
	if r := checkDBHost(context.Background(), env, c.DB.Host); r != nil {
		return nil, 0, r.Error() // the credential goes nowhere a refusal names
	}
	dbc, err := env.OpenDB(c, cred.Password)
	if err != nil {
		return nil, 0, err.Error()
	}
	defer dbc.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	n, err := dbc.CountDatabases(ctx)
	if err != nil {
		return nil, 0, err.Error()
	}
	if name == "" {
		return nil, n, ""
	}
	fact, err := dbc.Fingerprint(ctx, name)
	if err != nil {
		return nil, n, err.Error()
	}
	return []DatabaseFact{fact}, n, ""
}

// suggest proposes the spec a human would most likely want here. Behind the
// link the API listens on loopback (linkmode.go): 0.0.0.0 there is refused.
func suggest(cfg *config.Config, f *Facts, linked bool) Suggestion {
	listenHost := "0.0.0.0"
	if linked {
		listenHost = "127.0.0.1"
	}
	s := Suggestion{ERP: "hasavshevet", APIListen: net.JoinHostPort(listenHost, "8082"), LeastPriv: true}
	if cfg != nil {
		s.ERP = string(cfg.ERP)
		if p := listenPort(cfg.APIListen); p > 0 {
			s.APIListen = net.JoinHostPort(listenHost, fmt.Sprint(p))
		}
		s.DBHost, s.DBPort, s.Database = cfg.DB.Host, cfg.DB.Port, cfg.DB.Database
		s.SendOrderDir = cfg.SendOrderDir
		if inst, ok := pinnedDynamicPort(*cfg, f.SQL.Instances); ok && f.SQL.BrowserRunning && !strings.EqualFold(inst.Name, "MSSQLSERVER") {
			server, _ := db.SplitInstance(cfg.DB.Host)
			s.DBHost, s.DBPort = server+`\`+inst.Name, 0
		}
	}
	for _, d := range f.Databases {
		if d.ERP == s.ERP && s.Database == "" {
			s.Database = d.Name
		}
	}
	if s.SendOrderDir != "" && s.ERP == "hasavshevet" {
		s.Importer = &ImporterSpec{Mode: "none"}
		if cfg != nil && (cfg.HasExePath != "" || cfg.HasBatFile != "") {
			s.Importer = nil // already named: keep it
		}
	}
	if cfg != nil {
		if dep := sqlDependencyFor(config.Config{DB: config.DBConfig{Host: s.DBHost, Port: s.DBPort}}, f.SQL.Instances); dep != "" {
			s.DependOn = []string{dep}
		}
	}
	return s
}
