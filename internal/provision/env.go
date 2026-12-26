package provision

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/digiviews"
	"github.com/digitrade-e/digi-erp-connector/internal/erp/hasavshevet"
	"github.com/digitrade-e/digi-erp-connector/internal/platform/autostart"
	"github.com/digitrade-e/digi-erp-connector/internal/platform/dataacl"
)

// System is everything provisioning touches outside the data directory's
// files and the database: the service manager, the firewall, the registry's
// SQL Server entries, the TCP table and the host. NewSystem is the Windows
// one; tests pass a fake. Files under DataDir are read and written directly.
type System interface {
	DataDir() string
	// ProtectDataDir gives the data directory the daemon's DACL (dataacl),
	// before anything is written in it and again after.
	ProtectDataDir() error

	SecretGet(key string) ([]byte, error) // wraps secrets.ErrNotFound when absent
	SecretSet(key string, value []byte) error

	Service(name string) (autostart.ServiceInfo, error)
	SetServiceDependencies(name string, deps []string) error
	EnsureServiceRecovery(name string) (changed bool, err error)
	StopService(name string) error
	StartService(name string) error

	FirewallProfiles() (FirewallProfiles, error)
	FirewallRule(name string) (*FirewallRule, error) // nil, nil when there is none
	SetFirewallRule(rule FirewallRule) error         // creates, or replaces the rule of that name
	RemoveFirewallRule(name string) error

	Listeners() ([]Listener, error)
	SQLInstances() ([]SQLInstance, error)
	Host() (HostInfo, error)
	// ImporterCandidates lists has.exe files and BATs where Hasavshevet
	// usually lives (C:\Hash*), for a human to choose from.
	ImporterCandidates() ([]string, error)
	// Writers names who besides the administrators can change what a file
	// runs (dataacl.Writers); empty when nobody can.
	Writers(path string) ([]string, error)
	// FolderWriters names who besides the administrators can add to, delete
	// from or rename away a folder the connector writes documents into
	// (dataacl.FolderWriters; plan 087 review M1), each with its SID (review
	// R1b: trusted writers are matched by SID); empty when nobody can.
	FolderWriters(dir string) ([]dataacl.Writer, error)
	// LookupAccount resolves an account name to its SID, canonical name and
	// type (dataacl.LookupAccount; review R1b); dataacl.ErrAccountUnknown
	// when it names no account.
	LookupAccount(name string) (dataacl.Account, error)
	// PlanFolderLockdown, ApplyFolderLockdown and RestoreFolderACL are the
	// folder-acl command's (dataacl; review R1c): read what a lock-down of a
	// folder would do, write it, put a recorded pre-image back.
	PlanFolderLockdown(dir string, trusted []string, execExts map[string]bool, carry bool) (dataacl.LockdownPlan, error)
	// FolderRules are what a document folder may not be in or hold on this
	// machine (review T3): its Windows, Program Files and ProgramData folders,
	// the profiles' folder, the connector's install folder; AppData, System
	// Volume Information and $Recycle.Bin as parts.
	FolderRules() FolderRules
	// ReparsePointOn is the first part of path, from its drive down to path
	// itself, that is a reparse point (a junction, a symbolic link, a mount
	// point); "" when none is (review T3).
	ReparsePointOn(path string) (string, error)
	// FinalPath is the path an existing folder resolves to, read from a handle on it (dataacl.FinalDirPath:
	// \\?\C:\x on Windows); an error wrapping os.ErrNotExist when there is no such folder (review R4-1).
	FinalPath(dir string) (string, error)
	// FinalFilePath is FinalPath for a file (v1.0.32, review m6's rest: the
	// importer files a command names behind the link).
	FinalFilePath(path string) (string, error)
	ApplyFolderLockdown(dir string, trusted []string, plan dataacl.LockdownPlan) (int, error)
	RestoreFolderACL(dir string, entries []dataacl.FolderEntry) (restored, skipped int, err error)
	// CreatePrivateFolder creates the folder dir, whose parent exists, private from its first moment
	// (dataacl.CreatePrivateDir: owner Administrators, SYSTEM and Administrators only, nothing inherited); an error
	// wrapping os.ErrExist when it exists — the orders command's ensureFolders (digi-mcp G-160).
	CreatePrivateFolder(dir string) error
	// HashavshevetProject reads the registry's Project and DatabaseInfo
	// (HKLM\SOFTWARE\WOW6432Node\WizSoft\Hashavsheva): what a Masofon BAT is
	// built from, and has.exe's folder (the masofon-profile command).
	HashavshevetProject() (hasavshevet.MasofonBatProject, error)
	// ProcessRunning reports whether a process with that image file name
	// (e.g. Masofon2.exe) runs in any session.
	ProcessRunning(image string) (bool, error)
}

// Database is the SQL Server work provisioning does, as fixed operations.
type Database interface {
	Ping(ctx context.Context) error
	EnsureProcedures(ctx context.Context) ([]hasavshevet.ProcedureResult, error)
	// LoginExists reports whether the login is on the server.
	LoginExists(ctx context.Context, login string) (bool, error)
	// EnsureLeastPrivilegeLogin creates the login (or sets its password and
	// unlocks it), its user in database, and the read-only grants of
	// scripts/sql/least-privilege-read-node.sql.
	EnsureLeastPrivilegeLogin(ctx context.Context, login, database, password string) error
	// CountDatabases counts the databases this login can open.
	CountDatabases(ctx context.Context) (int, error)
	// Fingerprint names the ERP of one database this login can open.
	Fingerprint(ctx context.Context, database string) (DatabaseFact, error)
	// ReceiptImport looks up what Hashavshevet did with one receipt's file in database (plan 096 phase 3):
	// hasavshevet.CheckReceiptImport over its ImportLog and Stock, logDir the run-log folder ("" unknown).
	ReceiptImport(ctx context.Context, database string, number int64, fileName, logDir string) (hasavshevet.ReceiptImport, error)
	// ImportUser judges a Hashavshevet login as a Masofon profile's user in
	// database (hasavshevet.CheckImportUser over Users, CompanyDefenitions and
	// GeneralPermissions); database must have passed hasavshevet.IsSafeDBName.
	ImportUser(ctx context.Context, database, login string) (hasavshevet.ImportUser, error)
	// DocumentCodes reads the company's Hashavshevet-6 document codes in database (hasavshevet.ReadDocumentCodes:
	// one bounded SELECT over DocumentsDefV6 and DocumentsDef); database must have passed hasavshevet.IsSafeDBName.
	DocumentCodes(ctx context.Context, database string) (hasavshevet.DocumentCodes, error)
	// ReaderProof reads this login's own permissions (digi-mcp G-327): what it may do beyond reading, on the server,
	// in the connection's database, on its objects and in every other database it can open. Fixed reads only.
	ReaderProof(ctx context.Context) (ReaderProof, error)
	// SQL is the connection itself, for the digi-views command (internal/digiviews).
	SQL() *sql.DB
	Close() error
}

// FirewallProfiles is whether each Windows firewall profile is on.
type FirewallProfiles struct {
	Domain  bool `json:"domain"`
	Private bool `json:"private"`
	Public  bool `json:"public"`
}

// AllOff: no profile is on, so no rule filters anything — the client's
// perimeter is the only gate.
func (p FirewallProfiles) AllOff() bool { return !p.Domain && !p.Private && !p.Public }

// firewallGroup tags the rules provisioning creates. A rule of the same name
// without it is the client's: it is never changed or removed.
const firewallGroup = "digi-erp-connector"

// FirewallRule is an inbound TCP allow rule on one port.
type FirewallRule struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Port    int    `json:"port"`
	// RemoteAddress is canonical (a.b.c.d or a.b.c.d/nn) and sorted; empty
	// means any source.
	RemoteAddress []string `json:"remoteAddress"`
	// Ours: every rule of this name carries firewallGroup. Only such a rule is
	// replaced or removed, and its fields are all there is to it, so a
	// pre-image re-creates it exactly.
	Ours bool `json:"ours"`
}

// Same reports whether two rules let the same traffic in.
func (r FirewallRule) Same(o FirewallRule) bool {
	return r.Name == o.Name && r.Ours == o.Ours && r.Enabled == o.Enabled && r.Port == o.Port &&
		slices.Equal(canonicalSources(r.RemoteAddress), canonicalSources(o.RemoteAddress))
}

// canonicalSources normalises addresses the way the firewall reports them:
// "10.0.0.0/255.255.255.0" and "10.0.0.0/24" are the same; a /32 is the bare
// address. Unparseable entries are kept as they are, so they never match.
func canonicalSources(in []string) []string {
	out := make([]string, 0, len(in))
	for _, a := range in {
		out = append(out, canonicalSource(a))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func canonicalSource(a string) string {
	if ip, mask, ok := cutMask(a); ok {
		if n, err := parseSource(ip + "/" + mask); err == nil {
			ones, _ := n.Mask.Size()
			if ones == 32 {
				return n.IP.String()
			}
			return n.String()
		}
	}
	if n, err := parseSource(a); err == nil {
		if ones, _ := n.Mask.Size(); ones == 32 {
			return n.IP.String()
		}
		return n.String()
	}
	return a
}

// cutMask turns "a.b.c.d/255.255.255.0" into ("a.b.c.d", "24").
func cutMask(a string) (ip, prefix string, ok bool) {
	i := strings.LastIndex(a, "/")
	if i < 0 {
		return "", "", false
	}
	m := net.ParseIP(a[i+1:])
	if m == nil || m.To4() == nil {
		return "", "", false
	}
	ones, bits := net.IPMask(m.To4()).Size()
	if bits == 0 {
		return "", "", false
	}
	return a[:i], strconv.Itoa(ones), true
}

// Listener is a listening TCP socket.
type Listener struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
	PID     uint32 `json:"pid"`
	Process string `json:"process,omitempty"`
}

// SQLInstance is one SQL Server instance from the registry.
type SQLInstance struct {
	Name        string `json:"name"` // WIZSOFT, MSSQLSERVER, SQLEXPRESS
	ID          string `json:"id"`   // MSSQL15.WIZSOFT
	Edition     string `json:"edition,omitempty"`
	Version     string `json:"version,omitempty"`
	TCPEnabled  bool   `json:"tcpEnabled"`
	StaticPort  int    `json:"staticPort,omitempty"`  // IPAll TcpPort
	DynamicPort int    `json:"dynamicPort,omitempty"` // IPAll TcpDynamicPorts
	MixedAuth   bool   `json:"mixedAuth"`
	Service     string `json:"service"` // MSSQLSERVER or MSSQL$<name>
	State       string `json:"state,omitempty"`
	// ListeningPorts and Flags are Discover's.
	ListeningPorts []int    `json:"listeningPorts,omitempty"`
	Flags          []string `json:"flags,omitempty"`
}

// HostInfo is the machine.
type HostInfo struct {
	Name         string `json:"name"`
	Domain       string `json:"domain,omitempty"`
	PartOfDomain bool   `json:"partOfDomain"`
	// DomainRole is Win32_ComputerSystem.DomainRole: 4 and 5 are domain
	// controllers, where a local administrator is an administrator of the
	// whole domain.
	DomainRole int      `json:"domainRole"`
	OS         string   `json:"os,omitempty"`
	OSVersion  string   `json:"osVersion,omitempty"`
	PowerShell string   `json:"powershell,omitempty"`
	Elevated   bool     `json:"elevated"`
	Addresses  []string `json:"addresses,omitempty"`
	// WinRMAnalytic: the WinRM Analytic log is on, and it records what
	// crosses WinRM — a spec's secrets on stdin included.
	WinRMAnalytic bool `json:"winrmAnalytic"`
	// LocalAccountTokenFilterPolicy 1 gives a local administrator its full
	// token over WinRM; 0 (the default) filters it, unless the account is a
	// domain account (plan 068 §9 Q7).
	LocalAccountTokenFilterPolicy int `json:"localAccountTokenFilterPolicy"`
}

// DomainController reports DomainRole 4 or 5.
func (h HostInfo) DomainController() bool { return h.DomainRole >= 4 }

// DatabaseFact is one database and what its tables say it is.
type DatabaseFact struct {
	Name string `json:"name"`
	// ERP is hasavshevet (Accounts with Stock or Rates), sap (OITM and OCRD)
	// or "" when neither.
	ERP string `json:"erp,omitempty"`
}

// Env is what the operations run against.
type Env struct {
	Sys System
	// OpenDB opens cfg's database with password and checks it answers.
	OpenDB func(cfg config.Config, password string) (Database, error)
	// HTTP talks to the connector on this machine. TLS is not verified: the
	// address is local and the pair is the one Apply wrote.
	HTTP *http.Client
	// LocalAddr is the address this machine reaches apiListen on
	// (0.0.0.0:8082 is 127.0.0.1:8082). Tests point it at a test server.
	LocalAddr func(listen string) string
	Now       func() time.Time
	Sleep     func(time.Duration)
	// ProofTimeout bounds the port proof after a restart.
	ProofTimeout time.Duration
	// LookupIP resolves a host name here, on the box (checkDBHost).
	LookupIP func(ctx context.Context, host string) ([]net.IP, error)
	// DaemonAt checks that the address about to receive config.yaml's credential is served by the connector's
	// service (review m7: daemonAt). NewEnv's reads the service's process and the TCP table; nil checks nothing
	// (tests that do not model the TCP table).
	DaemonAt func(addr string) error
	// Views are the Digi views the digi-views command works with: digiviews.Shipped, or a test's.
	Views digiviews.Catalog
}

// staleGrace: the daemon writes config.yaml itself just after its first start
// (it generates the signing secret), so a config.yaml written within this of
// the process's start is the one it runs.
const staleGrace = 2 * time.Minute

// configStale reports a config.yaml written after the running process
// started (beyond staleGrace): the service runs an older config.
func configStale(modified, processStart time.Time) bool {
	return !processStart.IsZero() && !modified.IsZero() && modified.After(processStart.Add(staleGrace))
}

// DefaultProofTimeout is how long a restarted connector has to listen and
// answer /api/ping before Apply rolls back.
const DefaultProofTimeout = 30 * time.Second

// NewEnv is the environment of a real box around sys.
func NewEnv(sys System) Env {
	return Env{
		Sys:    sys,
		OpenDB: OpenDatabase,
		HTTP: &http.Client{
			Timeout: 10 * time.Second,
			// Local only (LocalAddr); with TLS on, daemonFor trusts exactly the pair config.yaml names.
			Transport: &http.Transport{Proxy: nil},
		},
		LocalAddr:    LocalAddr,
		Now:          time.Now,
		Sleep:        time.Sleep,
		ProofTimeout: DefaultProofTimeout,
		LookupIP: func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		},
		DaemonAt: func(addr string) error { return daemonAt(sys, addr) },
		Views:    digiviews.Shipped,
	}
}

// LocalAddr turns a listen address into one this machine can dial: an
// unspecified host (0.0.0.0, ::) is reached on 127.0.0.1 — Go listens
// dual-stack on [::].
func LocalAddr(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}
