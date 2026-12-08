// Package installer holds only this test: nothing in CI compiles the Inno
// Setup script before a release (iscc runs only in release-windows on main), so
// its structure is checked here, where `go test ./...` runs on every push.
package installer

import (
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/features"
)

const issPath = "digi-erp-connector.iss"

func issLines(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(issPath)
	if err != nil {
		t.Fatalf("read %s: %v", issPath, err)
	}
	for i, c := range b {
		if c > 0x7f {
			t.Fatalf("%s has a non-ASCII byte at offset %d", issPath, i)
		}
	}
	if !strings.Contains(string(b), "\r\n") || strings.Count(string(b), "\n") != strings.Count(string(b), "\r\n") {
		t.Errorf("%s must be CRLF throughout (.gitattributes pins *.iss to eol=crlf)", issPath)
	}
	return strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
}

var sectionHeader = regexp.MustCompile(`^\[([A-Za-z]+)\]\s*$`)

// The script's sections are all there, [Code] is one of them, and the Pascal
// the installer depends on sits inside it. A rewrite once dropped the [Code]
// line, leaving PrepareToInstall inside [Run]: iscc would refuse the script,
// and nothing before the release workflow would have noticed.
func TestInstallerScriptStructure(t *testing.T) {
	lines := issLines(t)

	at := map[string]int{}
	var order []string
	for i, l := range lines {
		if m := sectionHeader.FindStringSubmatch(l); m != nil {
			if _, dup := at[m[1]]; dup {
				t.Errorf("section [%s] appears twice", m[1])
			}
			at[m[1]] = i
			order = append(order, m[1])
		}
	}
	for _, want := range []string{"Setup", "Files", "Icons", "Run", "Code"} {
		if _, ok := at[want]; !ok {
			t.Errorf("section [%s] is missing; sections found: %v", want, order)
		}
	}
	code, ok := at["Code"]
	if !ok {
		return
	}
	if order[len(order)-1] != "Code" {
		t.Errorf("[Code] must be the last section; order is %v", order)
	}

	pascal := regexp.MustCompile(`^\s*(function|procedure|begin|end;|const|var|//)`)
	for i, l := range lines[:code] {
		if pascal.MatchString(l) {
			t.Errorf("line %d is Pascal outside [Code]: %q", i+1, l)
		}
	}
	for _, fn := range []string{"function PrepareToInstall(", "procedure CurUninstallStepChanged(", "function StopServiceAndWait("} {
		found := false
		for _, l := range lines[code:] {
			if strings.HasPrefix(strings.TrimSpace(l), fn) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s… is not declared inside [Code]", fn)
		}
	}
	// The uninstall order lives in [Code] now; an [UninstallRun] "sc delete"
	// would run before the stop has finished.
	if _, ok := at["UninstallRun"]; ok {
		t.Error("[UninstallRun] is back; stop/wait/delete belongs to CurUninstallStepChanged")
	}
}

// R4-2b: `sc failure` restarts the service after every failure — 1 min,
// 5 min, then every 30 min — and failureflag makes a non-zero exit (the data
// directory refused) count as one. An empty or "none" action would leave the
// node down after the second failure.
func TestInstallerSetsRestartOnFailure(t *testing.T) {
	// Both services: the daemon and, since plan 083, the link.
	for _, svc := range []string{"{#ServiceName}", "{#LinkService}"} {
		var failure, flag string
		for _, l := range issLines(t) {
			if strings.Contains(l, "sc.exe failure "+svc+" ") {
				failure = l
			}
			if strings.Contains(l, "sc.exe failureflag "+svc+" ") {
				flag = l
			}
		}
		m := regexp.MustCompile(`reset= (\d+) actions= (\S+?) >nul`).FindStringSubmatch(failure)
		if m == nil {
			t.Fatalf("%s: no parseable sc failure line: %q", svc, failure)
		}
		if m[1] != "86400" {
			t.Errorf("%s: reset= %s; want 86400", svc, m[1])
		}
		want := []string{"restart", "60000", "restart", "300000", "restart", "1800000"}
		if m[2] != strings.Join(want, "/") {
			t.Errorf("%s: actions= %s; want %s", svc, m[2], strings.Join(want, "/"))
		}
		if !strings.Contains(flag, "failureflag "+svc+" 1 ") {
			t.Errorf("%s: failureflag line %q; want the flag set to 1", svc, flag)
		}
	}
}

// Plan 083: the link is its own service, created, started and removed with the
// connector; setup stops it before the daemon; a pairing code is taken on a page
// or as /PAIRCODE=; setup never opens a port or turns WinRM on.
func TestInstallerShipsTheLink(t *testing.T) {
	src := strings.Join(issLines(t), "\n")
	for _, want := range []string{
		`#define LinkExe "digi-erp-connector-link.exe"`,
		`#define LinkService "digi-erp-connector-link"`,
		`Source: "{#BuildDir}\{#LinkExe}"; DestDir: "{app}"`,
		`sc.exe create {#LinkService} binPath= ""{app}\{#LinkExe}"" start= auto`,
		`sc.exe start {#LinkService}`,
		`sc.exe delete {#LinkService}`,
		`New-EventLog -LogName Application -Source '{#LinkService}'`,
		`{param:PAIRCODE|}`,
		`'" pair ' + Token`,
		`if not ValidPairToken(Token) then`,
		// The preflight: before anything is installed, from a temporary copy; a STOP asks, never aborts silently.
		`ExtractTemporaryFile('{#LinkExe}');`,
		`ExpandConstant('{tmp}\{#LinkExe}') + '" preflight' + RelayArg + ' > "'`,
		`if (PairPage = nil) or (CurPageID <> PairPage.ID) then`,
		`if (PairToken() <> '') and (not ValidPairToken(PairToken())) and (not WizardSilent()) then`,
		`'Install anyway?',`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("the installer lacks %q", want)
		}
	}
	link := strings.Index(src, "StopServiceAndWait('{#LinkService}')")
	daemon := strings.Index(src, "StopServiceAndWait('{#ServiceName}')")
	if link < 0 || daemon < 0 || link > daemon {
		t.Errorf("setup must stop the link before the daemon (link at %d, daemon at %d)", link, daemon)
	}
	for _, l := range issLines(t) {
		code := strings.TrimSpace(l)
		if strings.HasPrefix(code, ";") || strings.HasPrefix(code, "//") {
			continue // comments may name WinRM (plan 068's provision tool)
		}
		for _, never := range []string{"netsh", "New-NetFirewallRule", "winrm", "Enable-PSRemoting"} {
			if strings.Contains(strings.ToLower(code), strings.ToLower(never)) {
				t.Errorf("the installer runs %q: setup never opens a port or turns WinRM on\n%s", never, l)
			}
		}
	}
	// The link is created before it is started. Setup runs [Run] before CurStepChanged(ssPostInstall),
	// so the link is already running when the pairing code is stored.
	if strings.Index(src, "sc.exe start {#LinkService}") < strings.Index(src, "sc.exe create {#LinkService}") {
		t.Error("the link service starts before it is created")
	}
}

// routineBody is the Pascal function or procedure whose declaration line starts with decl,
// from that line to its first line that is exactly "end;": the routine's own end, since
// every inner one is indented.
func routineBody(t *testing.T, lines []string, decl string) string {
	t.Helper()
	for i, l := range lines {
		if !strings.HasPrefix(l, decl) {
			continue
		}
		for j := i; j < len(lines); j++ {
			if lines[j] == "end;" {
				return strings.Join(lines[i:j+1], "\n")
			}
		}
		t.Fatalf("%s… has no closing end; line", decl)
	}
	t.Fatalf("%s… is not in the installer", decl)
	return ""
}

// Plan 103: a pairing code may name its relay (CODE@<relay host>). Setup checks the token's
// characters, asks the link whether the host is a relay's (preflight --relay, exit 2 when
// it is not) and hands the token to pair as it was typed. The page's code runs on every
// silent fleet upgrade (setup /VERYSILENT, no /PAIRCODE=), so in silent mode it returns
// before anything can show a dialog or say False, and with no host the preflight command
// line is the one every upgrade ran before.
func TestInstallerPairsAtTheRelayTheCodeNames(t *testing.T) {
	lines := issLines(t)
	src := strings.Join(lines, "\n")
	for _, want := range []string{
		`function PairToken(): String;`,
		`function ValidPairHostChars(const Host: String): Boolean;`,
		`Result := (Length(Host) >= 1) and (Length(Host) <= 89);`,
		`function ValidPairToken(const Token: String): Boolean;`,
		`Result := ValidPairCode(Copy(Token, 1, P - 1)) and ValidPairHostChars(Copy(Token, P + 1, Length(Token)));`,
		`if (P > 0) and ValidPairToken(Token) then`,
		`RelayArg := ' --relay ' + Host;`,
		`Result := RunPreflight(PairHost(PairToken()));`,
		`ABCDE-FGHJK@l-name.relay.digitrade-admin.org`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("the installer lacks %q", want)
		}
	}
	for _, never := range []string{
		`'" pair ' + Code`,
		`'" preflight > "'`,
		`function PairCode(): String;`,
	} {
		if strings.Contains(src, never) {
			t.Errorf("the installer still has %q", never)
		}
	}
	// The token is checked before it is put on pair's command line.
	guard, call := strings.Index(src, "if not ValidPairToken(Token) then"), strings.Index(src, `'" pair ' + Token`)
	if guard < 0 || call < 0 || guard > call {
		t.Errorf("the token must be checked before the pair call (check at %d, call at %d)", guard, call)
	}

	// RunPreflight: the log line, then the silent exit, and only then the dialogs and the
	// one place that keeps the person on the page.
	preflight := routineBody(t, lines, "function RunPreflight(")
	at := -1
	for _, step := range []string{
		"Log('link preflight: exit '",
		"if WizardSilent() then",
		"case ResultCode of",
		"Result := False;",
	} {
		i := strings.Index(preflight, step)
		if i < 0 {
			t.Fatalf("RunPreflight lacks %q", step)
		}
		if i <= at {
			t.Errorf("RunPreflight: %q comes too early (at %d, the step before it at %d)", step, i, at)
		}
		at = i
	}
	silent := strings.Index(preflight, "if WizardSilent() then")
	if !strings.HasPrefix(preflight[silent:], "if WizardSilent() then\n    Exit;\n") {
		t.Error("RunPreflight: a silent install must Exit right after the log line")
	}
	if box := strings.Index(preflight, "MsgBox("); box >= 0 && box < silent {
		t.Error("RunPreflight shows a dialog before the silent exit")
	}
	// Exit 2 keeps the person on the page only when --relay was asked: with no host it is
	// the link failing some other way, and they are asked "Install anyway?" as before.
	if g := strings.Index(preflight, "if (ResultCode = 2) and (Host = '') then"); g < silent || g > strings.Index(preflight, "case ResultCode of") {
		t.Errorf("RunPreflight: an exit 2 with no host must be re-read between the silent exit and the case (at %d)", g)
	}
	// No host, no argument: the command line of every upgrade.
	empty, named := strings.Index(preflight, "RelayArg := '';"), strings.Index(preflight, "if Host <> '' then")
	if empty < 0 || named < 0 || empty > named || named > strings.Index(preflight, "RelayArg := ' --relay ' + Host;") {
		t.Errorf("RunPreflight: RelayArg must start empty and take --relay only for a host (empty at %d, the host check at %d)", empty, named)
	}

	// NextButtonClick: its one False is the retype message, which a silent install never reaches.
	next := routineBody(t, lines, "function NextButtonClick(")
	if n := strings.Count(next, "Result := False;"); n != 1 {
		t.Errorf("NextButtonClick sets Result to False %d times; want once, behind (not WizardSilent())", n)
	}
	if attended := strings.Index(next, "(not WizardSilent()) then"); attended < 0 || attended > strings.Index(next, "Result := False;") {
		t.Error("NextButtonClick: Result := False must sit behind (not WizardSilent())")
	}
}

// What can reach cmd.exe: the one-character literals in the checks are the whole
// alphabet. The code part is letters, digits and dashes; the relay's name adds the dot;
// @ only splits the two. Nothing cmd.exe reads as syntax is among them.
func TestInstallerTokenWhitelist(t *testing.T) {
	lines := issLines(t)
	oneChar := regexp.MustCompile(`'(.)'`)
	for _, c := range []struct{ decl, want string }{
		{"function ValidPairCode(", "-09AZaz"},
		{"function ValidPairHostChars(", "-.09AZaz"},
		{"function ValidPairToken(", "@"},
		{"function PairHost(", "@"},
	} {
		seen := map[string]bool{}
		for _, m := range oneChar.FindAllStringSubmatch(routineBody(t, lines, c.decl), -1) {
			seen[m[1]] = true
		}
		var got []string
		for ch := range seen {
			got = append(got, ch)
		}
		sort.Strings(got)
		if strings.Join(got, "") != c.want {
			t.Errorf("%s…: the one-character literals are %q; want exactly %q", c.decl, strings.Join(got, ""), c.want)
		}
	}
}

// Plan 068: digi-mcp runs digi-erp-connector-provision.exe from the install
// folder over WinRM, so the installer must put it there next to the daemon.
func TestInstallerShipsTheProvisionTool(t *testing.T) {
	var define, file bool
	for _, l := range issLines(t) {
		if strings.TrimSpace(l) == `#define ProvisionExe "digi-erp-connector-provision.exe"` {
			define = true
		}
		if strings.HasPrefix(l, `Source: "{#BuildDir}\{#ProvisionExe}"; DestDir: "{app}"`) {
			file = true
		}
	}
	if !define || !file {
		t.Errorf("the provision tool is not installed: define %v, [Files] line %v", define, file)
	}
}

// Plan 103: the feature name pair_relay is what digi-mcp reads to hand a CODE@host token to a build. A build that
// lists it must have a setup that does what the name says: the token reaches pair, and the relay it names reaches
// preflight.
func TestThePairRelayFeatureIsWhatSetupDoes(t *testing.T) {
	names := features.Names()
	if names[len(names)-1] != "pair_relay" { // drop this assertion, not the entry, when a later feature is added
		t.Errorf("the last feature is %q; want pair_relay", names[len(names)-1])
	}
	if !slices.Contains(names, "pair_relay") {
		return
	}
	script, err := os.ReadFile(issPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`'" pair ' + Token`, `'" preflight' + RelayArg + ' > "'`} {
		if !strings.Contains(string(script), want) {
			t.Errorf("pair_relay is listed, but setup's script lacks %s", want)
		}
	}
}

// firstStatement is the first statement of a routine's body: the first line after its own begin (the one at the
// start of a line) that is neither empty nor a comment.
func firstStatement(body string) string {
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		if l != "begin" {
			continue
		}
		for _, s := range lines[i+1:] {
			if s = strings.TrimSpace(s); s != "" && !strings.HasPrefix(s, "//") {
				return s
			}
		}
	}
	return ""
}

// withoutLineIn is lines without the first line that equals drop after the line that starts with decl.
func withoutLineIn(t *testing.T, lines []string, decl, drop string) []string {
	t.Helper()
	from := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, decl) })
	if from < 0 {
		t.Fatalf("%s… is not in the installer", decl)
	}
	at := slices.Index(lines[from:], drop)
	if at < 0 {
		t.Fatalf("%s… has no line %q", decl, drop)
	}
	return slices.Delete(slices.Clone(lines), from+at, from+at+1)
}

// The pairing page's code runs on every silent fleet upgrade (setup /VERYSILENT, no /PAIRCODE=), and a Pascal function
// that leaves without setting Result returns False: the page says "stay", and the upgrade stops. RunPreflight leaves
// early in silent mode and NextButtonClick on every other page, so both say True before anything else.
func TestInstallerPageRoutinesSayTrueFirst(t *testing.T) {
	lines := issLines(t)
	for _, decl := range []string{"function RunPreflight(", "function NextButtonClick("} {
		if got := firstStatement(routineBody(t, lines, decl)); got != "Result := True;" {
			t.Errorf("%s…: the first statement is %q; want Result := True; (without it every silent upgrade stops)", decl, got)
			continue
		}
		// The pin itself: the script without that line does not pass.
		without := withoutLineIn(t, lines, decl, "  Result := True;")
		if got := firstStatement(routineBody(t, without, decl)); got == "Result := True;" {
			t.Errorf("%s…: with its Result := True; line deleted the first statement still reads %q: the pin sees nothing", decl, got)
		}
	}
}

var (
	logCall       = regexp.MustCompile(`(?i)\blog\s*\(`)
	pascalLiteral = regexp.MustCompile(`'[^']*'`)
	// The token's names in the script: the variable, the function, the page's field. \b keeps StopToken or a word
	// inside a longer name out.
	pairCodeName = regexp.MustCompile(`(?i)\b(token|pairtoken|pairpage\s*\.\s*values)\b`)
)

// logCalls is every Log( call in the script's Pascal, whole: from Log to its closing parenthesis, over as many lines
// as it takes. Comment lines are skipped, and a parenthesis inside a string literal is not one.
func logCalls(lines []string) []string {
	var code []string
	inCode := false
	for _, l := range lines {
		if m := sectionHeader.FindStringSubmatch(l); m != nil {
			inCode = m[1] == "Code"
			continue
		}
		if inCode && !strings.HasPrefix(strings.TrimSpace(l), "//") {
			code = append(code, l)
		}
	}
	src := strings.Join(code, "\n")
	var calls []string
	for _, at := range logCall.FindAllStringIndex(src, -1) {
		i, depth, literal := at[1], 1, false
		for ; i < len(src) && depth > 0; i++ {
			switch c := src[i]; {
			case c == '\'': // a doubled quote inside a literal toggles twice: still inside
				literal = !literal
			case literal:
			case c == '(':
				depth++
			case c == ')':
				depth--
			}
		}
		calls = append(calls, src[at[0]:i])
	}
	return calls
}

// logsThePairingCode says whether a Log( call names the pairing token: by one of its names outside the call's string
// literals (a message may say "token"), or as the /PAIRCODE= parameter itself, which is read through a literal.
func logsThePairingCode(call string) bool {
	return pairCodeName.MatchString(pascalLiteral.ReplaceAllString(call, "''")) ||
		strings.Contains(strings.ToUpper(call), "{PARAM:PAIRCODE")
}

// The pairing code is never logged. Setup's log stays on the client's server and is sent along when something goes
// wrong, and a code is all it takes to pair a server. Setup logs the relay's name (after the character check) and
// the link's own output, which never repeats the code.
func TestInstallerNeverLogsThePairingCode(t *testing.T) {
	lines := issLines(t)
	calls := logCalls(lines)
	for _, want := range []string{"Log('link preflight: exit '", "Log('link pair: exit '", "Log('link pair: the pairing code has"} {
		if !slices.ContainsFunc(calls, func(c string) bool { return strings.HasPrefix(c, want) }) {
			t.Fatalf("the search for Log( calls did not find %s…: it found %d calls", want, len(calls))
		}
	}
	// caught is the Log( calls of the script, with more lines added at its end, that name the code.
	caught := func(more ...string) (calls []string) {
		for _, c := range logCalls(append(slices.Clone(lines), more...)) {
			if logsThePairingCode(c) {
				calls = append(calls, c)
			}
		}
		return calls
	}
	if calls := caught(); len(calls) != 0 {
		t.Fatalf("setup logs the pairing code:\n%s", strings.Join(calls, "\n"))
	}

	// The pin itself: a planted line of each kind is caught, and a message that only says the word is not.
	for _, planted := range []string{
		"  Log('link pair: ' + Token);",
		"  Log('link pair: (' + PairToken() + ')');",
		"  log('link pair: it''s ' +\n    PairPage.Values[0]);",
		"  Log(ExpandConstant('{param:PAIRCODE|}'));",
	} {
		if len(caught(strings.Split(planted, "\n")...)) != 1 {
			t.Errorf("a planted line that logs the pairing code is not caught:\n%s", planted)
		}
	}
	for _, harmless := range []string{
		"  Log('link pair: the token (it''s single use) was not stored; PairPage.Values was empty');",
		"  Log('link preflight: ' + Host + IntToStr(StopToken));",
		"  // Log('link pair: ' + Token);",
	} {
		if len(caught(harmless)) != 0 {
			t.Errorf("a line that does not log the pairing code is caught:\n%s", harmless)
		}
	}
}
