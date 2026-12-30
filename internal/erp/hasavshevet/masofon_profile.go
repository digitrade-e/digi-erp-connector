package hasavshevet

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/text/encoding/charmap"
)

// A Masofon import profile written without Masofon2.exe (digi-brain
// erp/hashavshevet/masofon-profile.md; evidence in
// reverse-engineering/hashavshevet/masofon-profile.md). Masofon2's profile
// screen writes three things, reproduced here byte for byte where it matters:
//   - masofon.ini [commands] <name>.bat=<positional command>; — what has.exe runs
//   - masofon.ini [commandsV2] <name>.bat=Company=…&…; — what Masofon2's editor shows
//   - <has.exe folder>\<name>.bat — fixed text from the registry's Project and
//     DatabaseInfo and the BAT's own name (Masofon2.exe FUN_0042ed70).
//
// The file is Windows-1255 with CRLF. The user is a Hashavshevet LoginName:
// the import looks it up by login (Users.hds GetUserID_Param), never by
// UseFID.

// MasofonProfileSpec is one stock-document profile reading the connector's
// fixed-length IMOVEIN file.
type MasofonProfileSpec struct {
	Name        string // the BAT's name without ".bat": [a-z0-9_], at most 20
	Company     string // the company's database (Companies.Company_File_Name)
	ImportType  string // "6" (issued) or "118" (drafts)
	DataFile    string // absolute: <sendOrderDir>\IMOVEIN.doc
	PrmFile     string // absolute: <sendOrderDir>\IMOVEIN.prm
	User        string // the Hashavshevet LoginName
	AvoidDouble string // DISQUALIFICATIONOFDUPLICATION: "YES" or "NO" (a tenant decision, never defaulted)
}

var profileNameRe = regexp.MustCompile(`^[a-z0-9_]{1,20}$`)

// maxLoginLen bounds a login name: Hashavshevet's own logins are short; this
// only stops a value that cannot be one.
const maxLoginLen = 40

// ErrMasofonProfile is wrapped by every refusal of a profile's values.
var ErrMasofonProfile = errors.New("masofon profile")

func profileErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrMasofonProfile, fmt.Sprintf(format, args...))
}

// ValidImportLogin checks a Hashavshevet login name as a profile carries it:
// not blank, no edge spaces, encodable in Windows-1255, and none of the
// characters the profile line is split or joined on ('-' arguments, ';'
// commands, '&' and '=' [commandsV2] keys), nor a quote or a control.
func ValidImportLogin(login string) error {
	if login == "" || strings.TrimSpace(login) != login {
		return profileErr("the login is blank or has spaces at its ends")
	}
	if len([]rune(login)) > maxLoginLen {
		return profileErr("the login is longer than %d characters", maxLoginLen)
	}
	if strings.ContainsAny(login, "-;&=\"'%") || hasControlRune(login) {
		return profileErr("the login contains one of - ; & = \" ' %% or a control character: the profile line is split on them")
	}
	if _, err := charmap.Windows1255.NewEncoder().String(login); err != nil {
		return profileErr("the login has a character Windows-1255 cannot write")
	}
	return nil
}

func hasControlRune(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// validProfilePath: absolute on a drive (X:\…), Windows-1255, and none of the
// characters that split the line or would be read by cmd.exe.
func validProfilePath(field, p string) error {
	if len(p) < 4 || p[1] != ':' || p[2] != '\\' || !((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) {
		return profileErr("%s %q is not an absolute path on a drive", field, p)
	}
	if strings.ContainsAny(p, "-;&=\"%*?<>|^/") || hasControlRune(p) || strings.Contains(p, `\\`) || strings.TrimSpace(p) != p {
		return profileErr("%s %q contains a character the profile line or cmd.exe would misread (- ; & = \" %% * ? < > | ^ /)", field, p)
	}
	if _, err := charmap.Windows1255.NewEncoder().String(p); err != nil {
		return profileErr("%s has a character Windows-1255 cannot write", field)
	}
	return nil
}

// Validate refuses a profile Masofon would misread.
func (s MasofonProfileSpec) Validate() error {
	if !profileNameRe.MatchString(s.Name) {
		return profileErr("the name %q is not 1-20 of a-z, 0-9 and _", s.Name)
	}
	if !IsSafeDBName(s.Company) {
		return profileErr("the company %q is not a plain database name", s.Company)
	}
	if s.ImportType != "6" && s.ImportType != "118" {
		return profileErr("the import type %q is neither 6 (issued) nor 118 (drafts)", s.ImportType)
	}
	if err := validProfilePath("the data file", s.DataFile); err != nil {
		return err
	}
	if err := validProfilePath("the PRM file", s.PrmFile); err != nil {
		return err
	}
	if err := ValidImportLogin(s.User); err != nil {
		return err
	}
	if s.AvoidDouble != "YES" && s.AvoidDouble != "NO" {
		return profileErr("the duplicate check %q is neither YES nor NO", s.AvoidDouble)
	}
	return nil
}

// BatName is the profile's key and BAT file name.
func (s MasofonProfileSpec) BatName() string { return s.Name + ".bat" }

// CommandsValue is the [commands] value, positional as has.exe splits it on
// '-' (masofon.go): 1 company, 2 type, 3 data, 4 FixedLength, 5 Ansi2Ansi,
// 6 PRM, 7 -, 8 user, 9 station, 10 round 0, 11 rates 0, 12 batch, 13 print,
// 14 duplicates, 15 pull rates — as Masofon2 writes them.
func (s MasofonProfileSpec) CommandsValue() string {
	return fmt.Sprintf("%s -%s -%s -FixedLength -Ansi2Ansi -%s - -%s - -0 -0 - - -%s -;",
		s.Company, s.ImportType, s.DataFile, s.PrmFile, s.User, s.AvoidDouble)
}

// CommandsV2Value is the [commandsV2] value Masofon2's editor reads (it holds
// no data file: the editor takes it from [commands]).
func (s MasofonProfileSpec) CommandsV2Value() string {
	return "Company=" + s.Company + "&ImportType= -" + s.ImportType + "&FileStucture=FixedLength&HebrewStandard=Ansi2Ansi" +
		"&PrmFileName=" + s.PrmFile + "&User=" + s.User + "&Station=&ROUND_TFTAL=0&IMPORT_RATES_TO_ALL_COMPANIES=0" +
		"&BATCH_NUMBER=&PRINTSTOCKID=&DISQUALIFICATIONOFDUPLICATION=" + s.AvoidDouble + "&PULL_RATES=;"
}

// MasofonProfileEdit is what SetMasofonProfile did.
type MasofonProfileEdit struct {
	// Before are the values the two lines held ("" when absent), decoded.
	CommandsBefore   string
	CommandsV2Before string
	Unchanged        bool // both lines already held exactly these values
}

// Profile-edit refusals.
var (
	// ErrProfileDuplicateKey: a section holds the name twice; which one wins is the reader's.
	ErrProfileDuplicateKey = errors.New("the profile's name is in a section more than once")
	// ErrINIUnreadable: masofon.ini is not Windows-1255 text.
	ErrINIUnreadable = errors.New("masofon.ini does not decode as Windows-1255")
)

// SetMasofonProfile returns raw (masofon.ini's bytes) with the [commands] and
// [commandsV2] lines of spec set. Every other byte is kept as it was; a line
// that exists is replaced in place, a new one goes after the section's last
// key line, a missing section is added at the end. New lines end CRLF (LF
// when the file has no CRLF at all). spec must have passed Validate.
func SetMasofonProfile(raw []byte, spec MasofonProfileSpec) ([]byte, MasofonProfileEdit, error) {
	var edit MasofonProfileEdit
	if _, err := charmap.Windows1255.NewDecoder().Bytes(raw); err != nil {
		return nil, edit, ErrINIUnreadable
	}
	eol := []byte("\r\n")
	if len(raw) > 0 && !bytes.Contains(raw, []byte("\r\n")) && bytes.Contains(raw, []byte("\n")) {
		eol = []byte("\n")
	}
	key := spec.BatName()
	out := raw
	var err error
	var b1, b2 string
	if out, b1, err = setINIKey(out, "commands", key, spec.CommandsValue(), eol); err != nil {
		return nil, edit, err
	}
	if out, b2, err = setINIKey(out, "commandsV2", key, spec.CommandsV2Value(), eol); err != nil {
		return nil, edit, err
	}
	edit.CommandsBefore, edit.CommandsV2Before = b1, b2
	edit.Unchanged = bytes.Equal(out, raw)
	return out, edit, nil
}

// iniLine is one line of the file: its bytes without the line end, and the end.
type iniLine struct {
	text []byte
	end  []byte
}

func splitINILines(raw []byte) []iniLine {
	var lines []iniLine
	for len(raw) > 0 {
		i := bytes.IndexByte(raw, '\n')
		if i < 0 {
			lines = append(lines, iniLine{text: raw})
			break
		}
		// A line's end is its run of CRs and the LF (Masofon2 leaves "\r\r\n").
		j := i
		for j > 0 && raw[j-1] == '\r' {
			j--
		}
		lines = append(lines, iniLine{text: raw[:j], end: raw[j : i+1]})
		raw = raw[i+1:]
	}
	return lines
}

func joinINILines(lines []iniLine) []byte {
	var b bytes.Buffer
	for _, l := range lines {
		b.Write(l.text)
		b.Write(l.end)
	}
	return b.Bytes()
}

// sectionOf returns the lower-cased section a line opens, if it does.
func sectionOf(text []byte) (string, bool) {
	t := strings.TrimSpace(string(text))
	if len(t) >= 2 && t[0] == '[' && t[len(t)-1] == ']' {
		return strings.ToLower(strings.TrimSpace(t[1 : len(t)-1])), true
	}
	return "", false
}

// keyOf returns a line's key (trimmed) if it is a key line.
func keyOf(text []byte) (string, bool) {
	t := strings.TrimSpace(string(text))
	if t == "" || t[0] == ';' {
		return "", false
	}
	k, _, ok := strings.Cut(t, "=")
	return strings.TrimSpace(k), ok
}

// setINIKey sets key=value (value ASCII or Windows-1255-encodable, as
// Validate guarantees) in section, returning the old value decoded.
func setINIKey(raw []byte, section, key, value string, eol []byte) ([]byte, string, error) {
	enc, err := charmap.Windows1255.NewEncoder().String(key + "=" + value)
	if err != nil {
		return nil, "", profileErr("the line has a character Windows-1255 cannot write")
	}
	newText := []byte(enc)
	lines := splitINILines(raw)
	want := strings.ToLower(section)
	in, found, lastKey, start := false, -1, -1, -1
	for i, l := range lines {
		if s, ok := sectionOf(l.text); ok {
			if in {
				break
			}
			if s == want {
				in, start = true, i
			}
			continue
		}
		if !in {
			continue
		}
		if k, ok := keyOf(l.text); ok {
			lastKey = i
			if strings.EqualFold(k, key) {
				if found >= 0 {
					return nil, "", fmt.Errorf("%w: %s in [%s]", ErrProfileDuplicateKey, key, section)
				}
				found = i
			}
		}
	}
	switch {
	case found >= 0:
		_, old, _ := strings.Cut(string(lines[found].text), "=")
		oldDec, _ := charmap.Windows1255.NewDecoder().String(strings.TrimSpace(old))
		if bytes.Equal(lines[found].text, newText) {
			return raw, oldDec, nil
		}
		end := lines[found].end
		if len(end) == 0 || !bytes.Equal(bytes.TrimLeft(end, "\r"), []byte("\n")) || len(end) > len(eol) {
			end = eol // a missing or doubled CR ("\r\r\n") is not kept
		}
		lines[found] = iniLine{text: newText, end: end}
		return joinINILines(lines), oldDec, nil
	case start >= 0:
		after := start
		if lastKey > start {
			after = lastKey
		}
		if len(lines[after].end) == 0 {
			lines[after].end = eol // the file ended without a line end
		}
		lines = append(lines[:after+1], append([]iniLine{{text: newText, end: eol}}, lines[after+1:]...)...)
		return joinINILines(lines), "", nil
	default:
		out := append([]byte(nil), raw...)
		if len(out) > 0 && out[len(out)-1] != '\n' {
			out = append(out, eol...)
		}
		out = append(out, []byte("["+section+"]")...)
		out = append(out, eol...)
		out = append(out, newText...)
		out = append(out, eol...)
		return out, "", nil
	}
}

// MasofonBatProject is what a Masofon BAT is built from: the registry's
// HKLM\SOFTWARE\WOW6432Node\WizSoft\Hashavsheva Project (the company
// project, e.g. C:\Hash7\wizsql.prj) and DatabaseInfo (the SQL Server,
// e.g. 127.0.0.1\WIZSOFT).
type MasofonBatProject struct {
	Project      string
	DatabaseInfo string
}

// databaseInfoRe is a server name, its instance and port. A dash is part of many Windows host names; not first, where
// has.exe could read it as an option.
var databaseInfoRe = regexp.MustCompile(`^[A-Za-z0-9._\\][A-Za-z0-9._\\-]{0,127}(,[0-9]{1,5})?$`)

// ErrNotSQLServerProject: the install's project is not wizsql.prj (Access or
// Oracle installs are not supported).
var ErrNotSQLServerProject = errors.New("the Hashavshevet project is not SQL Server's wizsql.prj")

// HasExeDir is the folder of has.exe and masofon.ini: the project's.
func (p MasofonBatProject) HasExeDir() string { return filepath.Dir(strings.TrimSpace(p.Project)) }

// BuildMasofonBat returns the BAT Masofon2 writes for batName (e.g.
// digi.bat), CRLF: chcp 1255, the commented pre-step, the has.exe call, the
// commented error-log and mail hooks, EXIT. Only a SQL Server project is
// supported; the folder and server must hold nothing cmd.exe would read.
func BuildMasofonBat(p MasofonBatProject, batName string) ([]byte, error) {
	proj := strings.ToLower(strings.TrimSpace(p.Project))
	if !strings.HasSuffix(proj, `\wizsql.prj`) {
		return nil, ErrNotSQLServerProject
	}
	if err := validProfilePath("the Hashavshevet project", proj); err != nil {
		return nil, err
	}
	server := strings.TrimSpace(p.DatabaseInfo)
	if !databaseInfoRe.MatchString(server) {
		return nil, profileErr("the registry's DatabaseInfo %q is not a plain server name", server)
	}
	if !profileNameRe.MatchString(strings.TrimSuffix(batName, ".bat")) || !strings.HasSuffix(batName, ".bat") {
		return nil, profileErr("the BAT name %q is not <name>.bat", batName)
	}
	exe := strings.Replace(proj, "wizsql.prj", "has.exe", 1)
	prj := strings.Replace(proj, "wizsql.prj", "importsql.prj -batch  ", 1)
	const nl3 = "\r\n\r\n\r\n"
	var b strings.Builder
	b.WriteString("chcp 1255" + nl3)
	b.WriteString("rem call Pre_" + batName + nl3)
	b.WriteString(` call "` + exe + `" /"` + prj + `" /` + server + ` -p"` + batName + `"` + nl3)
	b.WriteString("rem powershell.exe -executionpolicy remotesigned -File MasofonEditLastError.ps1 " + nl3 + nl3)
	b.WriteString("rem powershell.exe -executionpolicy remotesigned -File MasofonSmtpConfiguration.ps1 > MasofonSendMail.log" + nl3 + nl3)
	b.WriteString("EXIT" + nl3)
	return []byte(b.String()), nil
}
