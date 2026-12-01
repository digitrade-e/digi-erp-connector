package provision

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/erp/hasavshevet"
	"github.com/digitrade-e/digi-erp-connector/internal/platform/atomicfile"
)

// The masofon-profile command (digi-brain erp/hashavshevet/masofon-profile.md):
// what Masofon2.exe's profile screen does, without the screen. It writes the
// profile's [commands] and [commandsV2] lines into masofon.ini and the BAT
// beside has.exe, for the connector's own order file — nothing else.
//
//   - digi-mcp sends only a name, the import type, the Hashavshevet login and
//     the duplicate choice. Every path is decided here: has.exe's folder from
//     the registry's Project, the data and PRM files from config.yaml's
//     sendOrderDir, the company from db.database. LocalSystem writes them.
//   - The login is checked in the company database first (a run looks it up
//     by LoginName and refuses the file otherwise); no password is involved.
//   - --check writes nothing and returns both lines, the BAT and masofon.ini's
//     sha256; apply refuses unless the file still has that sha256, keeps a
//     pre-image (DataDir\masofon-profile\<changeSet>\, what restore puts back)
//     and Masofon2's own masofon.ini.bak, and refuses while Masofon2.exe runs
//     (its save would put back what it loaded).
//   - It never sets config.yaml: the orders command points the connector at
//     the BAT afterwards.

// MasofonProfileInput is the masofon-profile command's stdin.
type MasofonProfileInput struct {
	Version   int    `json:"version"` // 1
	ChangeSet string `json:"changeSet"`
	// Name is the BAT's name without .bat: 1-20 of a-z, 0-9 and _.
	Name string `json:"name"`
	// ImportType is "6" (documents issued) or "118" (drafts).
	ImportType string `json:"importType"`
	// User is the Hashavshevet LoginName the import runs as (never the UseFID).
	User string `json:"user"`
	// AvoidDouble is DISQUALIFICATIONOFDUPLICATION, "YES" or "NO": a tenant decision, never defaulted.
	AvoidDouble string `json:"avoidDouble"`
	// Replace allows changing a profile line or a BAT of that name that holds something else (shown by --check).
	Replace bool `json:"replace,omitempty"`
	// ExpectINISHA256 is masofon.ini's sha256 as --check saw it; apply requires it.
	ExpectINISHA256 string `json:"expectIniSha256,omitempty"`
}

// MasofonProfileResult is what masofon-profile answers.
type MasofonProfileResult struct {
	ChangeSet string `json:"changeSet"`
	Check     bool   `json:"check"`
	// INI and Bat are the files written (or, with --check, that would be).
	INI              string `json:"ini,omitempty"`
	INISHA256        string `json:"iniSha256,omitempty"`      // before
	INISHA256After   string `json:"iniSha256After,omitempty"` // after (with --check: what apply would leave)
	Bat              string `json:"bat,omitempty"`
	BatExisted       bool   `json:"batExisted"`
	BatSHA256After   string `json:"batSha256After,omitempty"`
	Company          string `json:"company,omitempty"`
	DataFile         string `json:"dataFile,omitempty"`
	PrmFile          string `json:"prmFile,omitempty"`
	Commands         string `json:"commands,omitempty"`
	CommandsV2       string `json:"commandsV2,omitempty"`
	CommandsBefore   string `json:"commandsBefore,omitempty"`
	CommandsV2Before string `json:"commandsV2Before,omitempty"`
	BatText          string `json:"batText,omitempty"`
	// Unchanged: the lines and the BAT already are exactly these; apply writes nothing.
	Unchanged bool `json:"unchanged"`
	Written   bool `json:"written"`
	// PreimageCaptured: this run kept the change set's pre-image (its first run that wrote): restore <changeSet> undoes it.
	PreimageCaptured bool `json:"preimageCaptured"`
	// User is the login's check in the company database.
	User *hasavshevet.ImportUser `json:"user,omitempty"`
	// Findings are discover's profile checks on the file as it would be (non-defects; a defect refuses).
	Findings []MasofonFindingOut `json:"findings,omitempty"`
	Warnings []string            `json:"warnings,omitempty"`
}

// MasofonFindingOut is one profile finding as answered.
type MasofonFindingOut struct {
	Code    string `json:"code"`
	Defect  bool   `json:"defect"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

// masofon-profile refusals.
const (
	CodeHashavshevetNotFound = "hashavshevet_not_found"
	CodeMasofon2Running      = "masofon2_running"
	CodeMasofonINIMissing    = "masofon_ini_missing"
	CodeMasofonINIChanged    = "masofon_ini_changed"
	CodeMasofonProfileExists = "masofon_profile_exists"
	CodeMasofonProfileDefect = "masofon_profile_defect"
	CodeImportUserRefused    = "import_user_refused"
	CodeImportUserUnchecked  = "import_user_unchecked"
	CodeOrdersNotModelB      = "orders_not_model_b"
)

// masofonProfileDir is where a change set's pre-image of masofon.ini and the BAT is kept.
func masofonProfileDir(dataDir, changeSet string) string {
	return filepath.Join(dataDir, "masofon-profile", changeSet)
}

// masofonManifest records what a masofon-profile run replaced, for restore.
type masofonManifest struct {
	ChangeSet  string    `json:"changeSet"`
	Created    time.Time `json:"created"`
	INI        string    `json:"ini"`
	INIBefore  string    `json:"iniSha256Before"`
	INIAfter   string    `json:"iniSha256After"`
	Bat        string    `json:"bat"`
	BatPresent bool      `json:"batPresent"`
	BatBefore  string    `json:"batSha256Before,omitempty"`
	BatAfter   string    `json:"batSha256After"`
}

const (
	masofonManifestFile = "manifest.json"
	masofonINIBefore    = "masofon.ini.before"
	masofonBatBefore    = "bat.before"
)

// DecodeMasofonProfile reads one JSON input, strictly like DecodeSpec.
func DecodeMasofonProfile(r io.Reader) (MasofonProfileInput, *Refusal) {
	var in MasofonProfileInput
	if err := decodeStrict(r, &in); err != nil {
		return MasofonProfileInput{}, refuse(CodeSpecInvalid, "send one JSON object with only the documented fields", "the masofon-profile input does not decode: %v", err)
	}
	return in, nil
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// ApplyMasofonProfile is the masofon-profile command: with check, it reads and
// answers; without, it writes.
func ApplyMasofonProfile(ctx context.Context, env Env, in MasofonProfileInput, check bool) (*MasofonProfileResult, error) {
	res := &MasofonProfileResult{ChangeSet: in.ChangeSet, Check: check}
	if r := validateHeader(in.Version, in.ChangeSet, nil); r != nil {
		return res, r
	}
	if !check && strings.TrimSpace(in.ExpectINISHA256) == "" {
		return res, refuse(CodeSpecInvalid, "send expectIniSha256: masofon.ini's sha256 from --check", "apply needs expectIniSha256")
	}
	dataDir := env.Sys.DataDir()
	unlock, err := lockRuns(dataDir)
	if err != nil {
		return res, err
	}
	defer unlock()

	// config.yaml: the company and the order file.
	raw, err := os.ReadFile(filepath.Join(dataDir, configFile))
	if err != nil {
		return res, refuse(CodeConfigRefused, "configure the connector first (apply)", "config.yaml cannot be read: %v", err)
	}
	cfg, err := config.Parse(raw)
	if err != nil {
		return res, refuse(CodeConfigRefused, "fix config.yaml first", "config.yaml does not parse: %v", err)
	}
	if cfg.ERP != config.ERPHasavshevet {
		return res, refuse(CodeSpecInvalid, "run it on a Hashavshevet box", "this box's ERP is %q", cfg.ERP)
	}
	orderDir := strings.TrimRight(strings.TrimSpace(cfg.SendOrderDir), `\`)
	if orderDir == "" || cfg.OrdersPickup() {
		return res, refuse(CodeOrdersNotModelB, "set sendOrderDir (the orders command) — a pickup install (model (a)) runs no BAT",
			"the connector writes no IMOVEIN.doc for a Masofon BAT here (sendOrderDir empty or a pickup folder set)")
	}
	spec := hasavshevet.MasofonProfileSpec{Name: in.Name, Company: strings.TrimSpace(cfg.DB.Database), ImportType: in.ImportType,
		DataFile: orderDir + `\IMOVEIN.doc`, PrmFile: orderDir + `\IMOVEIN.prm`, User: in.User, AvoidDouble: in.AvoidDouble}
	res.Company, res.DataFile, res.PrmFile = spec.Company, spec.DataFile, spec.PrmFile
	if err := spec.Validate(); err != nil {
		return res, refuse(CodeSpecInvalid, "use a name of a-z, 0-9 and _, type 6 or 118, the user's LoginName, YES or NO; and folders without '-'", "%v", err)
	}

	// Where has.exe and masofon.ini are, and what the BAT says.
	project, err := env.Sys.HashavshevetProject()
	if err != nil {
		return res, refuse(CodeHashavshevetNotFound, "run it on the machine Hashavshevet is installed on", "the registry's Hashavshevet Project / DatabaseInfo cannot be read: %v", err)
	}
	batName := spec.BatName()
	batText, err := hasavshevet.BuildMasofonBat(project, batName)
	if err != nil {
		return res, refuse(CodeHashavshevetNotFound, "only a SQL Server install with a plain folder and server name is supported", "%v", err)
	}
	res.BatText = string(batText)
	hashDir := project.HasExeDir()
	if at, err := env.Sys.ReparsePointOn(hashDir); err != nil || at != "" {
		return res, refuse(CodeFolderReparse, "the Hashavshevet folder must be a real folder: no junction, link or mount point", "%s: %s (%v)", hashDir, at, err)
	}
	if fi, err := os.Stat(filepath.Join(hashDir, "has.exe")); err != nil || !fi.Mode().IsRegular() {
		return res, refuse(CodeHashavshevetNotFound, "check the registry's Project points at the Hashavshevet folder", "there is no has.exe in %s", hashDir)
	}
	iniPath := filepath.Join(hashDir, hasavshevet.MasofonININame)
	batPath := filepath.Join(hashDir, batName)
	res.INI, res.Bat = iniPath, batPath

	if running, err := env.Sys.ProcessRunning("Masofon2.exe"); err != nil {
		return res, refuse(CodeMasofon2Running, "run it elevated (as an administrator)", "cannot tell whether Masofon2.exe runs: %v", err)
	} else if running {
		return res, refuse(CodeMasofon2Running, "close Masofon2.exe (every session) and run it again: its save would put back the profiles it loaded",
			"Masofon2.exe is running")
	}

	iniRaw, err := readRegular(iniPath)
	if err != nil {
		return res, refuse(CodeMasofonINIMissing, "open Masofon2.exe once and save its general settings, so masofon.ini exists", "%s: %v", iniPath, err)
	}
	res.INISHA256 = sha256Hex(iniRaw)
	if !check && !strings.EqualFold(in.ExpectINISHA256, res.INISHA256) {
		return res, refuse(CodeMasofonINIChanged, "run --check again and approve what it shows now",
			"masofon.ini changed since the check (sha256 %s, expected %s)", res.INISHA256, in.ExpectINISHA256)
	}

	// The login, in the company database the profile imports into.
	conn, _, detail := companyDB(env, &cfg)
	if conn == nil {
		return res, refuse(CodeImportUserUnchecked, "fix the connector's database access first (discover)", "the user cannot be checked: %s", detail)
	}
	uctx, cancel := context.WithTimeout(ctx, importUserTimeout)
	user, _ := conn.ImportUser(uctx, spec.Company, spec.User)
	cancel()
	conn.Close()
	res.User = &user
	switch user.Result {
	case hasavshevet.ImportUserOK:
	case hasavshevet.ImportUserUnchecked:
		return res, refuse(CodeImportUserUnchecked, "check the connector's database login (discover)", "the user cannot be checked: %s", user.Detail)
	default:
		return res, refuse(CodeImportUserRefused, "ask the client to create the user, give it import rights, and send its LoginName (not its id)",
			"a Masofon run would refuse %q: %s", spec.User, strings.Join(append([]string{user.Result}, user.Reasons...), "; "))
	}

	// The two lines.
	newINI, edit, err := hasavshevet.SetMasofonProfile(iniRaw, spec)
	if err != nil {
		return res, refuse(CodeMasofonProfileDefect, "fix masofon.ini by hand (Masofon2.exe)", "%v", err)
	}
	res.Commands, res.CommandsV2 = spec.CommandsValue(), spec.CommandsV2Value()
	res.CommandsBefore, res.CommandsV2Before = edit.CommandsBefore, edit.CommandsV2Before
	res.INISHA256After = sha256Hex(newINI)
	if !in.Replace && ((edit.CommandsBefore != "" && edit.CommandsBefore != res.Commands) ||
		(edit.CommandsV2Before != "" && edit.CommandsV2Before != res.CommandsV2)) {
		return res, refuse(CodeMasofonProfileExists, "choose another name, or send replace: true once a human checked commandsBefore",
			"masofon.ini already has a profile %s with other values", batName)
	}

	// The BAT.
	batOld, batErr := readRegular(batPath)
	switch {
	case batErr == nil:
		res.BatExisted = true
		if !bytes.Equal(batOld, batText) && !in.Replace {
			return res, refuse(CodeMasofonProfileExists, "choose another name, or send replace: true once a human checked the BAT",
				"%s already exists with other content", batPath)
		}
	case !errors.Is(batErr, os.ErrNotExist):
		return res, refuse(CodeMasofonProfileDefect, "check the file by hand", "%s: %v", batPath, batErr)
	}
	res.BatSHA256After = sha256Hex(batText)

	// Discover's checks on the file as it would be: a defect refuses.
	after, err := hasavshevet.ParseMasofonINI(newINI)
	if err != nil {
		return res, refuse(CodeMasofonProfileDefect, "fix masofon.ini by hand", "masofon.ini would not read back: %v", err)
	}
	for _, f := range hasavshevet.CheckMasofonProfile(after, batName, spec.DataFile, spec.PrmFile) {
		out := MasofonFindingOut{Code: f.Code, Defect: f.Defect, Message: f.Message, Fix: f.Fix}
		// A general setting for every profile, not this one's: reported, not refused.
		if f.Code == hasavshevet.MasofonPartialImportOn {
			out.Defect = false
		}
		if out.Defect {
			return res, refuse(CodeMasofonProfileDefect, f.Fix, "%s", f.Message)
		}
		res.Findings = append(res.Findings, out)
	}
	if writers, err := env.Sys.FolderWriters(hashDir); err == nil && len(writers) > 0 {
		names := make([]string, 0, len(writers))
		for _, w := range writers {
			names = append(names, w.Name)
		}
		res.Warnings = append(res.Warnings, "accounts besides the administrators can change "+hashDir+" ("+strings.Join(names, ", ")+
			"): the orders command refuses a BAT they can change (importer_writable)")
	}

	res.Unchanged = edit.Unchanged && res.BatExisted && bytes.Equal(batOld, batText)
	if check || res.Unchanged {
		return res, nil
	}

	// Apply: the pre-image first (the first run's, never replaced), then Masofon2's .bak, then the files.
	captured, err := keepMasofonPreimage(dataDir, in.ChangeSet, masofonManifest{ChangeSet: in.ChangeSet, Created: env.Now().UTC(),
		INI: iniPath, INIBefore: res.INISHA256, INIAfter: res.INISHA256After,
		Bat: batPath, BatPresent: res.BatExisted, BatBefore: hashIf(res.BatExisted, batOld), BatAfter: res.BatSHA256After}, iniRaw, batOld)
	if err != nil {
		return res, refuse(CodeWriteFailed, "run it elevated (as an administrator)", "the pre-image could not be kept, so nothing was written: %v", err)
	}
	res.PreimageCaptured = captured
	if err := atomicfile.Write(iniPath+".bak", iniRaw, 0o644); err != nil {
		return res, refuse(CodeWriteFailed, "run it elevated (as an administrator)", "masofon.ini.bak could not be written, so nothing was changed: %v", err)
	}
	if !edit.Unchanged {
		if err := atomicfile.Write(iniPath, newINI, 0o644); err != nil {
			return res, refuse(CodeWriteFailed, "run it elevated; nothing was changed", "masofon.ini could not be written: %v", err)
		}
	}
	if !res.BatExisted || !bytes.Equal(batOld, batText) {
		if err := atomicfile.Write(batPath, batText, 0o644); err != nil {
			return res, refuse(CodeWriteFailed, "restore "+in.ChangeSet+" to take masofon.ini back, or write the BAT by hand",
				"masofon.ini was written but the BAT could not be: %v", err)
		}
	}
	res.Written = true
	// Proof: the file reads back with the profile.
	if b, err := os.ReadFile(iniPath); err != nil || sha256Hex(b) != res.INISHA256After {
		res.Warnings = append(res.Warnings, "masofon.ini does not read back as written: check it (discover)")
	}
	return res, nil
}

func hashIf(ok bool, b []byte) string {
	if !ok {
		return ""
	}
	return sha256Hex(b)
}

// readRegular reads a regular file (no directory, link or device).
func readRegular(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	return os.ReadFile(path)
}

// keepMasofonPreimage writes the change set's pre-image once (captured true): a re-run keeps the first run's.
func keepMasofonPreimage(dataDir, changeSet string, m masofonManifest, ini, bat []byte) (bool, error) {
	dir := masofonProfileDir(dataDir, changeSet)
	if _, err := os.Stat(filepath.Join(dir, masofonManifestFile)); err == nil {
		return false, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	if err := atomicfile.Write(filepath.Join(dir, masofonINIBefore), ini, 0o600); err != nil {
		return false, err
	}
	if m.BatPresent {
		if err := atomicfile.Write(filepath.Join(dir, masofonBatBefore), bat, 0o600); err != nil {
			return false, err
		}
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return false, err
	}
	// last: a manifest means a whole pre-image
	return true, atomicfile.Write(filepath.Join(dir, masofonManifestFile), b, 0o600)
}

// masofonPreimages lists the masofon-profile change sets whose pre-image is whole (a manifest), for discover's
// preimages: restore <changeSet> takes them like any other.
func masofonPreimages(dataDir string) []string {
	entries, err := os.ReadDir(filepath.Join(dataDir, "masofon-profile"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && changeSetRe.MatchString(e.Name()) && hasMasofonPreimage(dataDir, e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out
}

// hasMasofonPreimage reports whether changeSet is a masofon-profile change set on this box.
func hasMasofonPreimage(dataDir, changeSet string) bool {
	_, err := os.Stat(filepath.Join(masofonProfileDir(dataDir, changeSet), masofonManifestFile))
	return err == nil
}

// restoreMasofonProfile puts masofon.ini and the BAT back as they were before
// the change set's first run — only if they are still what it wrote (anything
// since, e.g. a Masofon2 save, is a human's and is not overwritten).
func restoreMasofonProfile(env Env, changeSet string) (*ApplyResult, error) {
	res := &ApplyResult{ChangeSet: changeSet, Steps: []Step{}}
	dataDir := env.Sys.DataDir()
	dir := masofonProfileDir(dataDir, changeSet)
	b, err := os.ReadFile(filepath.Join(dir, masofonManifestFile))
	if err != nil {
		return res, refuse(CodePreimageMissing, "restore by hand from the folder", "%v", err)
	}
	var m masofonManifest
	if err := json.Unmarshal(b, &m); err != nil || m.ChangeSet != changeSet || !filepath.IsAbs(m.INI) || !filepath.IsAbs(m.Bat) ||
		!strings.EqualFold(filepath.Base(m.INI), hasavshevet.MasofonININame) || !strings.EqualFold(filepath.Ext(m.Bat), ".bat") ||
		!strings.EqualFold(filepath.Dir(m.INI), filepath.Dir(m.Bat)) {
		return res, refuse(CodePreimageMissing, "restore by hand from the folder", "the masofon-profile pre-image of %s does not read", changeSet)
	}
	unlock, err := lockRuns(dataDir)
	if err != nil {
		return res, err
	}
	defer unlock()
	if running, err := env.Sys.ProcessRunning("Masofon2.exe"); err != nil || running {
		return res, refuse(CodeMasofon2Running, "close Masofon2.exe (every session) and run it again", "Masofon2.exe is running, or cannot be told (%v)", err)
	}
	curINI, err := readRegular(m.INI)
	if err != nil {
		return res, refuse(CodeMasofonINIMissing, "restore by hand from "+dir, "%s: %v", m.INI, err)
	}
	curBat, batErr := readRegular(m.Bat)
	iniNow, batNow := sha256Hex(curINI), ""
	if batErr == nil {
		batNow = sha256Hex(curBat)
	} else if !errors.Is(batErr, os.ErrNotExist) {
		return res, refuse(CodeWriteFailed, "restore by hand from "+dir, "%s: %v", m.Bat, batErr)
	}
	if iniNow != m.INIAfter && iniNow != m.INIBefore {
		return res, refuse(CodeMasofonINIChanged, "masofon.ini was changed since (Masofon2?): restore the profile lines by hand from "+dir,
			"masofon.ini is neither what %s wrote nor what was there before", changeSet)
	}
	if batNow != m.BatAfter && batNow != m.BatBefore {
		return res, refuse(CodeMasofonINIChanged, "the BAT was changed since: restore it by hand from "+dir,
			"%s is neither what %s wrote nor what was there before", m.Bat, changeSet)
	}
	if iniNow != m.INIBefore {
		before, err := os.ReadFile(filepath.Join(dir, masofonINIBefore))
		if err != nil || sha256Hex(before) != m.INIBefore {
			return res, refuse(CodePreimageMissing, "restore by hand", "the pre-image's masofon.ini is missing or altered")
		}
		if err := atomicfile.Write(m.INI, before, 0o644); err != nil {
			return res, refuse(CodeWriteFailed, "run it elevated (as an administrator)", "masofon.ini could not be put back: %v", err)
		}
	}
	res.Steps = append(res.Steps, Step{Name: "masofon.ini", Changed: iniNow != m.INIBefore})
	batChanged := batNow != m.BatBefore
	switch {
	case !batChanged:
	case !m.BatPresent:
		if err := os.Remove(m.Bat); err != nil && !errors.Is(err, os.ErrNotExist) {
			return res, refuse(CodeWriteFailed, "remove "+m.Bat+" by hand", "the BAT could not be removed: %v", err)
		}
	default:
		before, err := os.ReadFile(filepath.Join(dir, masofonBatBefore))
		if err != nil || sha256Hex(before) != m.BatBefore {
			return res, refuse(CodePreimageMissing, "restore the BAT by hand", "the pre-image's BAT is missing or altered")
		}
		if err := atomicfile.Write(m.Bat, before, 0o644); err != nil {
			return res, refuse(CodeWriteFailed, "run it elevated (as an administrator)", "the BAT could not be put back: %v", err)
		}
	}
	res.Steps = append(res.Steps, Step{Name: "bat", Changed: batChanged})
	return res, nil
}
