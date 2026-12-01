package provision

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/erp/hasavshevet"
	"golang.org/x/text/encoding/charmap"
)

// masofonBox is a hand-installed connector beside a Hashavshevet folder (has.exe, masofon.ini with another
// integration's profile) whose registry Project points at it, and a company user "דיגיטרייד" who may import.
func hashProfileBox(t *testing.T) (*fakeSys, *fakeDB, string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("masofon-profile writes Windows paths (X:\\…)")
	}
	sys, fdb, _ := handInstallBox(t)
	cfg, _ := readConfig(t, sys.dir)
	cfg.SendOrderDir = `C:\digiorders`
	writeConfig(t, sys.dir, cfg)
	hash := filepath.Join(longTempDir(t), "Hash7")
	if strings.Contains(hash, "-") {
		t.Skipf("the temp folder %s has a '-', which a profile cannot name", hash)
	}
	if err := os.MkdirAll(hash, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"has.exe": "MZ",
		"masofon.ini": "[commands]\r\nother.bat=erp_db -6 -e:\\x\\imovein.doc -FixedLength -Ansi2Ansi -e:\\x\\imovein.prm - -סשגל - -0 -0 - -0 -YES -;\r\n \r\n" +
			"[commandsV2]\r\nother.bat=Company=erp_db &ImportType= -6&User=סשגל &DISQUALIFICATIONOFDUPLICATION=YES &PULL_RATES=;\r\n \r\n" +
			"[general]\r\nErrDataPath=E:\\x\\log\r\n[stock]\r\nAvoidDouble=NO\r\n",
	} {
		b, _ := charmap.Windows1255.NewEncoder().Bytes([]byte(text))
		if err := os.WriteFile(filepath.Join(hash, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sys.project = hasavshevet.MasofonBatProject{Project: hash + `\wizsql.prj`, DatabaseInfo: `127.0.0.1\WIZSOFT`}
	fdb.importUsers = map[string]hasavshevet.ImportUser{
		"דיגיטרייד": {Result: hasavshevet.ImportUserOK, UseFID: 59, Matches: 1, Active: true, SameUserKind: true, CanImport: true},
	}
	return sys, fdb, hash
}

func profileInput() MasofonProfileInput {
	return MasofonProfileInput{Version: 1, ChangeSet: "cs-masofon-0001", Name: "digi", ImportType: "6", User: "דיגיטרייד", AvoidDouble: "YES"}
}

func refusalCode(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	return ""
}

func TestMasofonProfile_CheckWritesNothingThenApplyWritesBoth(t *testing.T) {
	sys, fdb, hash := hashProfileBox(t)
	env := testEnv(sys, fdb)
	iniPath, batPath := filepath.Join(hash, "masofon.ini"), filepath.Join(hash, "digi.bat")
	before, _ := os.ReadFile(iniPath)

	chk, err := ApplyMasofonProfile(context.Background(), env, profileInput(), true)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if after, _ := os.ReadFile(iniPath); !bytes.Equal(after, before) {
		t.Fatal("--check changed masofon.ini")
	}
	if _, err := os.Stat(batPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("--check wrote the BAT")
	}
	wantCmd := `erp_db -6 -C:\digiorders\IMOVEIN.doc -FixedLength -Ansi2Ansi -C:\digiorders\IMOVEIN.prm - -דיגיטרייד - -0 -0 - - -YES -;`
	if chk.Commands != wantCmd || chk.Company != "erp_db" || chk.User == nil || chk.User.UseFID != 59 || chk.Written {
		t.Fatalf("check result %+v", chk)
	}
	if len(fdb.userAsked) != 1 || fdb.userAsked[0] != "erp_db|דיגיטרייד" {
		t.Fatalf("user asked %v", fdb.userAsked)
	}

	// Apply needs the hash the check saw.
	in := profileInput()
	if _, err := ApplyMasofonProfile(context.Background(), env, in, false); refusalCode(err) != CodeSpecInvalid {
		t.Fatalf("apply without expectIniSha256: %v", err)
	}
	in.ExpectINISHA256 = chk.INISHA256
	res, err := ApplyMasofonProfile(context.Background(), env, in, false)
	if err != nil || !res.Written || !res.PreimageCaptured {
		t.Fatalf("apply: %+v %v", res, err)
	}
	if got := masofonPreimages(sys.dir); len(got) != 1 || got[0] != in.ChangeSet {
		t.Fatalf("discover's pre-images %v", got)
	}
	ini, _, err := hasavshevet.ReadMasofonINI(hash)
	if err != nil {
		t.Fatal(err)
	}
	cmds, ok := ini.Profile("digi.bat")
	if !ok || len(cmds) != 1 || cmds[0].User != "דיגיטרייד" || cmds[0].DataFile != `C:\digiorders\IMOVEIN.doc` {
		t.Fatalf("profile read back %v %+v", ok, cmds)
	}
	if _, ok := ini.Profile("other.bat"); !ok {
		t.Fatal("the other profile is gone")
	}
	bat, err := os.ReadFile(batPath)
	if err != nil || !strings.Contains(string(bat), `-p"digi.bat"`) || !strings.Contains(string(bat), `\has.exe" /"`) {
		t.Fatalf("bat %q %v", bat, err)
	}
	if bak, _ := os.ReadFile(iniPath + ".bak"); !bytes.Equal(bak, before) {
		t.Fatal("masofon.ini.bak is not the file before")
	}

	// Again: nothing to write.
	in.ExpectINISHA256 = res.INISHA256After
	again, err := ApplyMasofonProfile(context.Background(), env, in, false)
	if err != nil || !again.Unchanged || again.Written {
		t.Fatalf("re-run: %+v %v", again, err)
	}

	// Restore puts both back.
	if _, err := Restore(context.Background(), env, RestoreInput{ChangeSet: in.ChangeSet}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if now, _ := os.ReadFile(iniPath); !bytes.Equal(now, before) {
		t.Fatal("restore did not put masofon.ini back")
	}
	if _, err := os.Stat(batPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("restore left the BAT it did not find")
	}
}

func TestMasofonProfile_Refusals(t *testing.T) {
	cases := map[string]struct {
		edit func(*fakeSys, *fakeDB, string, *MasofonProfileInput)
		code string
	}{
		"masofon2 open": {func(s *fakeSys, _ *fakeDB, _ string, _ *MasofonProfileInput) {
			s.running = map[string]bool{"masofon2.exe": true}
		}, CodeMasofon2Running},
		"user unknown (an id typed)": {func(_ *fakeSys, _ *fakeDB, _ string, in *MasofonProfileInput) { in.User = "59" }, CodeImportUserRefused},
		"user may not import": {func(_ *fakeSys, d *fakeDB, _ string, _ *MasofonProfileInput) {
			d.importUsers["דיגיטרייד"] = hasavshevet.ImportUser{Result: hasavshevet.ImportUserRefused, Reasons: []string{"no DataImport"}}
		}, CodeImportUserRefused},
		"no registry": {func(s *fakeSys, _ *fakeDB, _ string, _ *MasofonProfileInput) {
			s.projectErr = errors.New("not found")
		}, CodeHashavshevetNotFound},
		"no has.exe": {func(_ *fakeSys, _ *fakeDB, h string, _ *MasofonProfileInput) {
			_ = os.Remove(filepath.Join(h, "has.exe"))
		}, CodeHashavshevetNotFound},
		"no masofon.ini": {func(_ *fakeSys, _ *fakeDB, h string, _ *MasofonProfileInput) {
			_ = os.Remove(filepath.Join(h, "masofon.ini"))
		}, CodeMasofonINIMissing},
		"name taken by another line": {func(_ *fakeSys, _ *fakeDB, _ string, in *MasofonProfileInput) { in.Name = "other" }, CodeMasofonProfileExists},
		"a BAT of that name": {func(_ *fakeSys, _ *fakeDB, h string, _ *MasofonProfileInput) {
			_ = os.WriteFile(filepath.Join(h, "digi.bat"), []byte("echo theirs\r\n"), 0o600)
		}, CodeMasofonProfileExists},
		"bad name":         {func(_ *fakeSys, _ *fakeDB, _ string, in *MasofonProfileInput) { in.Name = "Digi" }, CodeSpecInvalid},
		"no duplicate say": {func(_ *fakeSys, _ *fakeDB, _ string, in *MasofonProfileInput) { in.AvoidDouble = "" }, CodeSpecInvalid},
		"reparse": {func(s *fakeSys, _ *fakeDB, h string, _ *MasofonProfileInput) {
			s.reparse = map[string]string{h: h}
		}, CodeFolderReparse},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			sys, fdb, hash := hashProfileBox(t)
			in := profileInput()
			tc.edit(sys, fdb, hash, &in)
			before, _ := os.ReadFile(filepath.Join(hash, "masofon.ini"))
			_, err := ApplyMasofonProfile(context.Background(), testEnv(sys, fdb), in, true)
			if refusalCode(err) != tc.code {
				t.Fatalf("got %v, want %s", err, tc.code)
			}
			if after, _ := os.ReadFile(filepath.Join(hash, "masofon.ini")); !bytes.Equal(after, before) {
				t.Fatal("a refused check changed masofon.ini")
			}
		})
	}
}

// Masofon2 (or anyone) saved masofon.ini between the check and the apply: refused, nothing written.
func TestMasofonProfile_ApplyRefusesAChangedINI(t *testing.T) {
	sys, fdb, hash := hashProfileBox(t)
	env := testEnv(sys, fdb)
	chk, err := ApplyMasofonProfile(context.Background(), env, profileInput(), true)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(filepath.Join(hash, "masofon.ini"), os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("[x]\r\n")
	f.Close()
	in := profileInput()
	in.ExpectINISHA256 = chk.INISHA256
	if _, err := ApplyMasofonProfile(context.Background(), env, in, false); refusalCode(err) != CodeMasofonINIChanged {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(hash, "digi.bat")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the BAT was written")
	}
	if hasMasofonPreimage(sys.dir, in.ChangeSet) {
		t.Fatal("a pre-image was kept for a refused apply")
	}
}

// A restore never overwrites what someone changed after the change set.
func TestMasofonProfile_RestoreRefusesALaterEdit(t *testing.T) {
	sys, fdb, hash := hashProfileBox(t)
	env := testEnv(sys, fdb)
	chk, _ := ApplyMasofonProfile(context.Background(), env, profileInput(), true)
	in := profileInput()
	in.ExpectINISHA256 = chk.INISHA256
	if _, err := ApplyMasofonProfile(context.Background(), env, in, false); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(filepath.Join(hash, "masofon.ini"), os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("[later]\r\n")
	f.Close()
	if _, err := Restore(context.Background(), env, RestoreInput{ChangeSet: in.ChangeSet}); refusalCode(err) != CodeMasofonINIChanged {
		t.Fatalf("got %v", err)
	}
}

// The provision command line and its JSON envelope.
func TestMasofonProfile_RunEnvelope(t *testing.T) {
	sys, fdb, _ := hashProfileBox(t)
	stdin := `{"version":1,"changeSet":"cs-masofon-0002","name":"digi","importType":"6","user":"דיגיטרייד","avoidDouble":"NO"}`
	out, code := Run(context.Background(), testEnv(sys, fdb), []string{"masofon-profile", "--check", "--spec", "-"}, strings.NewReader(stdin))
	if code != ExitOK || !strings.Contains(string(out), `"commands": "erp_db -6 -C:\\digiorders\\IMOVEIN.doc`) {
		t.Fatalf("exit %d: %s", code, out)
	}
	out, code = Run(context.Background(), testEnv(sys, fdb), []string{"masofon-profile", "--check", "--spec", "-"},
		strings.NewReader(`{"version":1,"changeSet":"cs-masofon-0002","name":"digi","path":"C:\\x"}`))
	if code != ExitRefused || !strings.Contains(string(out), CodeSpecInvalid) {
		t.Fatalf("an unknown field: exit %d: %s", code, out)
	}
}
