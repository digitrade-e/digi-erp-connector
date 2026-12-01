package link

// The masofon-profile commands: a Masofon import profile (masofon.ini's two
// lines and the BAT beside has.exe) for the connector's own order file,
// without Masofon2.exe. Fixed argv, in their own table so other work merges
// without touching these lines. Not sealed: the input names a Hashavshevet
// login, never a password (a Masofon run uses none). A reviewed addition to
// the fixed set (TestTheFixedCommandSet, TestMasofonProfileCommands).
var provisionCommandsMasofon = map[string]func(args []string) ([]string, bool){
	"masofon-profile-check": fixed("masofon-profile", "--check", "--spec", "-"),
	"masofon-profile":       fixed("masofon-profile", "--spec", "-"),
}

func init() {
	for name, f := range provisionCommandsMasofon {
		commands[name] = f
	}
}
