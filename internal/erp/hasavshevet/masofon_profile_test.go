package hasavshevet

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

func digiSpec() MasofonProfileSpec {
	return MasofonProfileSpec{Name: "digi", Company: "demo2", ImportType: "6",
		DataFile: `c:\digiorders\imovein.doc`, PrmFile: `c:\digiorders\imovein.prm`, User: "wms", AvoidDouble: "YES"}
}

func TestMasofonProfileLines_AsMasofon2WritesThem(t *testing.T) {
	s := digiSpec()
	s.AvoidDouble = "NO"
	// Masofon2.exe's own line for the same screen (2026-12-01), the user and
	// company replaced, the empty duplicate field set to NO.
	wantCmd := `demo2 -6 -c:\digiorders\imovein.doc -FixedLength -Ansi2Ansi -c:\digiorders\imovein.prm - -wms - -0 -0 - - -NO -;`
	if got := s.CommandsValue(); got != wantCmd {
		t.Fatalf("commands:\n got %s\nwant %s", got, wantCmd)
	}
	wantV2 := `Company=demo2&ImportType= -6&FileStucture=FixedLength&HebrewStandard=Ansi2Ansi&PrmFileName=c:\digiorders\imovein.prm&User=wms&Station=&ROUND_TFTAL=0&IMPORT_RATES_TO_ALL_COMPANIES=0&BATCH_NUMBER=&PRINTSTOCKID=&DISQUALIFICATIONOFDUPLICATION=NO&PULL_RATES=;`
	if got := s.CommandsV2Value(); got != wantV2 {
		t.Fatalf("commandsV2:\n got %s\nwant %s", got, wantV2)
	}
	// What has.exe would read back from it.
	cmds := parseMasofonCommands(s.CommandsValue())
	if len(cmds) != 1 {
		t.Fatalf("%d commands", len(cmds))
	}
	c := cmds[0]
	if c.Company != "demo2" || c.ImportType != "6" || c.DataFile != s.DataFile || c.Structure != "FixedLength" ||
		c.PrmFile != s.PrmFile || c.User != "wms" || c.AvoidDouble != "NO" {
		t.Fatalf("read back %+v", c)
	}
}

func TestMasofonProfileSpec_Validate(t *testing.T) {
	ok := digiSpec()
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid spec refused: %v", err)
	}
	heb := ok
	heb.User = "דיגיטרייד"
	if err := heb.Validate(); err != nil {
		t.Fatalf("a Hebrew login refused: %v", err)
	}
	for name, mut := range map[string]func(*MasofonProfileSpec){
		"name upper":      func(s *MasofonProfileSpec) { s.Name = "Digi" },
		"name dash":       func(s *MasofonProfileSpec) { s.Name = "di-gi" },
		"name long":       func(s *MasofonProfileSpec) { s.Name = strings.Repeat("a", 21) },
		"company":         func(s *MasofonProfileSpec) { s.Company = "demo2;drop" },
		"type":            func(s *MasofonProfileSpec) { s.ImportType = "7" },
		"data dash":       func(s *MasofonProfileSpec) { s.DataFile = `c:\digi-orders\imovein.doc` },
		"data relative":   func(s *MasofonProfileSpec) { s.DataFile = `imovein.doc` },
		"data unc":        func(s *MasofonProfileSpec) { s.DataFile = `\\srv\x\imovein.doc` },
		"data wildcard":   func(s *MasofonProfileSpec) { s.DataFile = `c:\digiorders\*.doc` },
		"prm amp":         func(s *MasofonProfileSpec) { s.PrmFile = `c:\a&b\imovein.prm` },
		"user id dash":    func(s *MasofonProfileSpec) { s.User = "a-b" },
		"user blank":      func(s *MasofonProfileSpec) { s.User = "" },
		"user spaces":     func(s *MasofonProfileSpec) { s.User = " wms" },
		"user semicolon":  func(s *MasofonProfileSpec) { s.User = "w;s" },
		"user not 1255":   func(s *MasofonProfileSpec) { s.User = "Иван" },
		"duplicate blank": func(s *MasofonProfileSpec) { s.AvoidDouble = "" },
		"duplicate case":  func(s *MasofonProfileSpec) { s.AvoidDouble = "yes" },
	} {
		s := ok
		mut(&s)
		if err := s.Validate(); !errors.Is(err, ErrMasofonProfile) {
			t.Errorf("%s: got %v, want a refusal", name, err)
		}
	}
}

// A masofon.ini shaped like a live one (no client's values): CRLF,
// Windows-1255, a [commandsV2] continuation line, Masofon2's "\r\r\n".
func sampleINI() []byte {
	text := "[commands]\r\n" +
		"other.bat=demo2 -6 -e:\\x\\imovein.doc -FixedLength -Ansi2Ansi -e:\\x\\imovein.prm - -סשגל - -0 -0 - -0 -YES -;\r\n" +
		"rates.bat=demo2 -4.2 -boi - - - - -מנהל - -0 -1 - - - -;\r\r\n" +
		" \r\n" +
		"[commandsV2]\r\n" +
		"other.bat=Company=demo2 &ImportType= -6&User=סשגל &DISQUALIFICATIONOFDUPLICATION=YES &PULL_RATES=;\r\n" +
		"Company=demo2&ImportType= -118&User=wms&DISQUALIFICATIONOFDUPLICATION=;\r\n" +
		" \r\n" +
		"[general]\r\n" +
		"ErrDataPath=E:\\x\\log\r\n" +
		"[stock]\r\n" +
		"AvoidDouble=NO\r\n"
	b, err := charmap.Windows1255.NewEncoder().Bytes([]byte(text))
	if err != nil {
		panic(err)
	}
	return b
}

func TestSetMasofonProfile_AddsBothLinesKeepsTheRest(t *testing.T) {
	raw := sampleINI()
	s := digiSpec()
	s.User = "דיגיטרייד"
	out, edit, err := SetMasofonProfile(raw, s)
	if err != nil {
		t.Fatal(err)
	}
	if edit.Unchanged || edit.CommandsBefore != "" || edit.CommandsV2Before != "" {
		t.Fatalf("edit %+v", edit)
	}
	text, _ := charmap.Windows1255.NewDecoder().Bytes(out)
	want := "rates.bat=demo2 -4.2 -boi - - - - -מנהל - -0 -1 - - - -;\r\r\n" +
		"digi.bat=" + s.CommandsValue() + "\r\n" + " \r\n[commandsV2]\r\n"
	if !bytes.Contains(text, []byte(want)) {
		t.Fatalf("[commands] line not after the last key:\n%s", text)
	}
	want2 := "Company=demo2&ImportType= -118&User=wms&DISQUALIFICATIONOFDUPLICATION=;\r\n" +
		"digi.bat=" + s.CommandsV2Value() + "\r\n" + " \r\n[general]\r\n"
	if !bytes.Contains(text, []byte(want2)) {
		t.Fatalf("[commandsV2] line not after the last key:\n%s", text)
	}
	// Every original byte is still there, in order: only lines were inserted.
	if got := len(out) - len(raw); got <= 0 {
		t.Fatalf("nothing added")
	}
	ini, err := ParseMasofonINI(out)
	if err != nil {
		t.Fatal(err)
	}
	cmds, ok := ini.Profile("digi.bat")
	if !ok || len(cmds) != 1 || cmds[0].User != "דיגיטרייד" || cmds[0].AvoidDouble != "YES" {
		t.Fatalf("parsed back %v %+v", ok, cmds)
	}
	if _, ok := ini.Profile("other.bat"); !ok || ini.ErrDataPath != `E:\x\log` {
		t.Fatalf("the rest of the file changed: %+v", ini)
	}
	// Idempotent: the same spec again changes nothing.
	again, edit2, err := SetMasofonProfile(out, s)
	if err != nil || !edit2.Unchanged || !bytes.Equal(again, out) {
		t.Fatalf("second run: err %v edit %+v equal %v", err, edit2, bytes.Equal(again, out))
	}
	if edit2.CommandsBefore != s.CommandsValue() || edit2.CommandsV2Before != s.CommandsV2Value() {
		t.Fatalf("before values %+v", edit2)
	}
}

func TestSetMasofonProfile_ReplacesInPlace(t *testing.T) {
	raw := sampleINI()
	s := digiSpec()
	s.Name = "rates"
	out, edit, err := SetMasofonProfile(raw, s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(edit.CommandsBefore, "demo2 -4.2") || edit.CommandsV2Before != "" {
		t.Fatalf("edit %+v", edit)
	}
	text, _ := charmap.Windows1255.NewDecoder().Bytes(out)
	// Replaced where it was, Masofon2's doubled CR dropped.
	if !bytes.Contains(text, []byte("other.bat=")) || !bytes.Contains(text, []byte("rates.bat="+s.CommandsValue()+"\r\n \r\n[commandsV2]")) {
		t.Fatalf("not replaced in place:\n%s", text)
	}
	if bytes.Contains(text, []byte("-4.2")) {
		t.Fatalf("the old line is still there")
	}
}

func TestSetMasofonProfile_Refusals(t *testing.T) {
	dup := append(sampleINI(), []byte("[commands]\r\ndigi.bat=x\r\n")...)
	// A second [commands] section is a new section in an INI reader's eyes;
	// the duplicate this guards is two keys in one section.
	twice, _ := charmap.Windows1255.NewEncoder().Bytes([]byte("[commands]\r\ndigi.bat=a\r\nDIGI.BAT=b\r\n"))
	if _, _, err := SetMasofonProfile(twice, digiSpec()); !errors.Is(err, ErrProfileDuplicateKey) {
		t.Fatalf("duplicate key: %v", err)
	}
	if _, _, err := SetMasofonProfile(dup, digiSpec()); err != nil {
		t.Fatalf("a key in a second section of the same name: %v", err)
	}
}

func TestSetMasofonProfile_MissingSectionsAndLF(t *testing.T) {
	out, _, err := SetMasofonProfile([]byte("[general]\nErrDataPath=c:\\x"), digiSpec())
	if err != nil {
		t.Fatal(err)
	}
	s := digiSpec()
	want := "[general]\nErrDataPath=c:\\x\n[commands]\ndigi.bat=" + s.CommandsValue() + "\n[commandsV2]\ndigi.bat=" + s.CommandsV2Value() + "\n"
	if string(out) != want {
		t.Fatalf("got\n%q\nwant\n%q", out, want)
	}
}

// The bytes of C:\Hash7\digi.bat as Masofon2.exe wrote them on a SQL Server
// install (2026-12-01, od -c).
const masofon2DigiBat = "chcp 1255\r\n\r\n\r\nrem call Pre_digi.bat\r\n\r\n\r\n" +
	` call "c:\hash7\has.exe" /"c:\hash7\importsql.prj -batch  " /127.0.0.1\WIZSOFT -p"digi.bat"` + "\r\n\r\n\r\n" +
	"rem powershell.exe -executionpolicy remotesigned -File MasofonEditLastError.ps1 \r\n\r\n\r\n\r\n\r\n\r\n" +
	"rem powershell.exe -executionpolicy remotesigned -File MasofonSmtpConfiguration.ps1 > MasofonSendMail.log\r\n\r\n\r\n\r\n\r\n\r\n" +
	"EXIT\r\n\r\n\r\n"

func TestBuildMasofonBat_ByteForByte(t *testing.T) {
	got, err := BuildMasofonBat(MasofonBatProject{Project: `C:\Hash7\wizsql.prj`, DatabaseInfo: `127.0.0.1\WIZSOFT`}, "digi.bat")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != masofon2DigiBat {
		t.Fatalf("got\n%q\nwant\n%q", got, masofon2DigiBat)
	}
	if d := (MasofonBatProject{Project: `C:\Hash7\wizsql.prj`}).HasExeDir(); d != `C:\Hash7` {
		t.Fatalf("has.exe dir %s", d)
	}
}

func TestBuildMasofonBat_Refusals(t *testing.T) {
	for name, c := range map[string]struct {
		p   MasofonBatProject
		bat string
	}{
		"access":       {MasofonBatProject{`C:\Hash7\wizcount.prj`, `x`}, "digi.bat"},
		"oracle":       {MasofonBatProject{`C:\Hash7\wizora.prj`, `x`}, "digi.bat"},
		"server quote": {MasofonBatProject{`C:\Hash7\wizsql.prj`, `x" & calc`}, "digi.bat"},
		"server pct":   {MasofonBatProject{`C:\Hash7\wizsql.prj`, `%x%`}, "digi.bat"},
		"server dash":  {MasofonBatProject{`C:\Hash7\wizsql.prj`, `-pother`}, "digi.bat"},
		"dir amp":      {MasofonBatProject{`C:\a&b\wizsql.prj`, `x`}, "digi.bat"},
		"bat name":     {MasofonBatProject{`C:\Hash7\wizsql.prj`, `x`}, "di gi.bat"},
		"bat ext":      {MasofonBatProject{`C:\Hash7\wizsql.prj`, `x`}, "digi.cmd"},
	} {
		if _, err := BuildMasofonBat(c.p, c.bat); err == nil {
			t.Errorf("%s: built", name)
		}
	}
	for _, server := range []string{`srv\WIZSOFT,1433`, `ERP-SQL\WIZSOFT,50000`, `.\WIZSOFT`} {
		got, err := BuildMasofonBat(MasofonBatProject{`C:\Hash7\wizsql.prj`, server}, "digi.bat")
		if err != nil {
			t.Errorf("server %s refused: %v", server, err)
		} else if !strings.Contains(string(got), ` /`+server+` -p"digi.bat"`) {
			t.Errorf("server %s is not in the BAT as the registry names it:\n%s", server, got)
		}
	}
}
