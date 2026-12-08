// Command digi-erp-connector-link is the connector's outbound link to
// Digitrade's relay (plan 083). As a Windows service it keeps the box
// connected; from a console it pairs the box and reports its state. The logic
// is internal/link.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/digitrade-e/digi-erp-connector/internal/buildinfo"
	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/internal/link"
	"github.com/digitrade-e/digi-erp-connector/internal/platform/paths"
	"github.com/digitrade-e/digi-erp-connector/internal/secrets"
)

const usage = `digi-erp-connector-link — the connector's outbound link to Digitrade

  digi-erp-connector-link pair <CODE>[@<relay>]   store a pairing code from Digitrade, exactly as they sent it; prints the fingerprint to read back to them
  digi-erp-connector-link fingerprint   print this server's key fingerprint
  digi-erp-connector-link status        print the relay, the box id and whether commands are on
  digi-erp-connector-link shell on [--domain-controller] [--unless-decided]|off|status   the remote shell (plan 094): off unless an administrator here turns it on (setup does on a first install)
  digi-erp-connector-link version       print the build
  digi-erp-connector-link preflight [--relay <name>]   check this server can reach Digitrade, the way the service will (setup runs it); --relay checks that relay instead of link.yaml's
  digi-erp-connector-link run           run in the foreground (the service does this itself)
  digi-erp-connector-link upgrade-run <ticket>   the upgrade runner the link starts itself (plan 086); not for a person

link.yaml in the data directory holds the state; "admin: false" there turns remote commands off, "autoUpgrade: false"
the managed auto-update (plan 088). link\shell.yaml holds the remote shell's opt-in: only "shell on" here writes it,
never a command from Digitrade. With it on, Digitrade's shell key can run any PowerShell script on this server as
LocalSystem, logged in link\shell.log and the Application event log; it is refused on a domain controller.`

func main() {
	if runAsService() {
		return
	}
	m := machine(nil)
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if args[0] == "upgrade-run" && len(args) == 2 {
		// The detached upgrade runner (plan 086 C8): a copy of this executable in DataDir\upgrade\<ticket>\, started
		// by the link's upgrade command. It writes DataDir\results\upgrade-<ticket>.json.
		os.Exit(link.RunUpgrade(paths.DataDir(), args[1]))
	}
	switch args[0] {
	case "fingerprint", "pair", "status", "shell": // they make or read the box's state: the data directory is protected first
		exitOn(m.Protect())
	}
	switch args[0] {
	case "version":
		fmt.Println(buildinfo.Version)
	case "fingerprint":
		k, err := m.Keys()
		exitOn(err)
		fmt.Println(k.Public().Fingerprint())
	case "pair":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, usage)
			os.Exit(2)
		}
		p, err := m.Pair(args[1])
		exitOn(err)
		fmt.Print(pairMessage(p))
	case "status":
		st, err := m.Store().LoadState()
		exitOn(err)
		k, err := m.Keys()
		exitOn(err)
		box := st.Box
		switch {
		case box == "" && st.PairCode != "":
			box = "(a pairing code is waiting to be redeemed)"
		case box == "":
			box = "(not paired)"
		}
		fmt.Printf("relay:       %s\nbox:         %s\ncommands:    %s\nauto-update: %s\nfingerprint: %s\n", st.RelayURL(), box, onOff(st.AdminOn()),
			autoOnOff(st.AutoUpgradeOn()), k.Public().Fingerprint())
	case "shell":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, usage)
			os.Exit(2)
		}
		exitOn(shellCommand(m.Store(), args[1], args[2:]...))
	case "preflight":
		// Writes nothing: no keys, no link.yaml. Exit 0 ready, 3 with warnings, 1 a STOP, 2 the arguments are wrong.
		env, code, err := preflightEnv(m, args[1:])
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(code)
		}
		cs := link.Preflight(context.Background(), env)
		fmt.Print(link.FormatChecks(cs))
		os.Exit(link.PreflightExit(cs))
	case "run":
		exitOn(m.Protect())
		log, err := link.OpenFileLog(filepath.Join(paths.DataDir(), "link.log"))
		exitOn(err)
		app := &link.App{Machine: machine(log), Log: log}
		exitOn(app.Start())
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		<-ctx.Done()
		app.Stop(context.Background())
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
}

func machine(log link.Logger) link.Machine {
	exe, _ := os.Executable()
	return link.Machine{
		DataDir: paths.DataDir(), InstallDir: filepath.Dir(exe), Secrets: secretStore{}, LoadDaemon: config.Load,
		Build: buildinfo.Version, Log: log, HostFacts: link.MachineFacts,
	}
}

// secretStore adapts internal/secrets (DPAPI on Windows) to link.Secrets.
type secretStore struct{}

func (secretStore) Get(k string) ([]byte, error) {
	b, err := secrets.Get(k)
	if errors.Is(err, secrets.ErrNotFound) {
		return nil, link.ErrNoSecret
	}
	return b, err
}

func (secretStore) Set(k string, v []byte) error { return secrets.Set(k, v) }

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off (link.yaml admin: false)"
}

func autoOnOff(b bool) string {
	if b {
		return "on (it follows the upgrade policies Digitrade approves, in their maintenance window)"
	}
	return "off (link.yaml autoUpgrade: false)"
}

func exitOn(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// shellCommand turns the remote shell (plan 094) on or off for this server, or says whether it is on. It is the only
// writer of link\shell.yaml: a person at the server, as an administrator (the data directory admits no one else), or
// setup run by one. "on" takes --domain-controller (also on a domain controller: the owner's decision, 2026-12-03)
// and --unless-decided (only when no on/off is recorded yet: setup on a first install, never over a client's off).
func shellCommand(store *link.Store, op string, flags ...string) error {
	dc, unlessDecided := false, false
	for _, f := range flags {
		switch {
		case op == "on" && f == "--domain-controller":
			dc = true
		case op == "on" && f == "--unless-decided":
			unlessDecided = true
		default:
			return fmt.Errorf("shell %s does not take %q (on takes --domain-controller and --unless-decided)", op, f)
		}
	}
	switch op {
	case "status":
		if st, err := store.LoadState(); err == nil && st.Box != "" && store.ShellLockedLocally(st.Box) {
			fmt.Println("shell: LOCKED ON by Digitrade (DIG-1760) - stays on across restarts; only Digitrade can remove the lock")
			return nil
		}
		o, err := store.LoadShellOptIn()
		if err != nil {
			fmt.Printf("shell: off (link\\shell.yaml does not parse: %v)\n", err)
			return nil
		}
		if !o.Enabled {
			fmt.Println("shell: off")
			return nil
		}
		dcNote := ""
		if o.DomainController {
			dcNote = ", also on a domain controller"
		}
		fmt.Printf("shell: ON since %s, turned on by %s%s\n", o.EnabledAt, o.EnabledBy, dcNote)
		return nil
	case "on":
		if unlessDecided && store.ShellOptInRecorded() {
			fmt.Println("shell: left as it is (on or off was already decided on this server)")
			return nil
		}
		who := "unknown"
		if u, err := user.Current(); err == nil {
			who = u.Username
		}
		if err := store.SaveShellOptIn(link.ShellOptIn{Enabled: true, EnabledBy: who, EnabledAt: time.Now().UTC().Format(time.RFC3339), DomainController: dc}); err != nil {
			return err
		}
		where := "never on a domain controller"
		if dc {
			where = "also if this server is a domain controller, where LocalSystem is the whole domain"
		}
		fmt.Printf("shell: ON, turned on by %s. Digitrade's shell key can now run any PowerShell script on this server as\n"+
			"LocalSystem (%s); every run is logged in link\\shell.log. Turn it off with: shell off\n", who, where)
		return nil
	case "off":
		if st, err := store.LoadState(); err == nil && st.Box != "" && store.ShellLockedLocally(st.Box) {
			return fmt.Errorf("the remote shell is locked on by Digitrade (DIG-1760) and cannot be turned off here; " +
				"ask Digitrade to remove the lock")
		}
		if err := store.SaveShellOptIn(link.ShellOptIn{Enabled: false}); err != nil {
			return err
		}
		fmt.Println("shell: off")
		return nil
	}
	return fmt.Errorf("shell takes on, off or status, not %q", op)
}

// pairMessage is what pair prints, and setup shows through an AnsiString: ASCII, the relay by its host, never the code.
func pairMessage(p link.Paired) string {
	relay := link.RelayHost(p.Relay)
	msg := fmt.Sprintf("Pairing code stored. The link redeems it at %s (outbound HTTPS, port 443).\n", relay)
	if p.Replaced != "" {
		msg += fmt.Sprintf("link.yaml named %s before; it now names %s.\n", link.RelayHost(p.Replaced), relay)
	}
	return msg + fmt.Sprintf("Read this fingerprint to Digitrade:\n\n    %s\n\n", p.Fingerprint)
}

// preflightRelay is the relay preflight is told to check. args is what follows "preflight": nothing ("": link.yaml's
// relay, else the default), --relay <v> or --relay=<v>, v a relay's own name or wss://<name>/link. Anything else is an
// error, in the words the person at the server reads; it does not repeat the argument.
func preflightRelay(args []string) (string, error) {
	v := ""
	switch {
	case len(args) == 0:
		return "", nil
	case len(args) == 2 && args[0] == "--relay":
		v = args[1]
	case len(args) == 1 && strings.HasPrefix(args[0], "--relay="):
		v = strings.TrimPrefix(args[0], "--relay=")
	}
	if v == "" {
		return "", errors.New("preflight takes no argument, or --relay <a Digitrade relay's name>; nothing was checked")
	}
	relay, err := link.RelayArg(v)
	if err != nil {
		return "", errors.New("--relay does not name a Digitrade relay (" + link.HubRelayHost + ", or one name under " +
			link.ClientRelayZone + "); nothing was checked")
	}
	return relay, nil
}

// preflightEnv is what preflight checks: link.yaml's state, the relay --relay names, and the proxy and the connector
// as the service finds them. With err, code is the exit code: 2 the arguments are wrong, and then link.yaml was not
// read; 1 link.yaml does not parse. It dials nothing and writes nothing.
func preflightEnv(m link.Machine, args []string) (env link.PreflightEnv, code int, err error) {
	relay, err := preflightRelay(args)
	if err != nil {
		return env, 2, err
	}
	st, err := m.Store().LoadState()
	if err != nil {
		return env, 1, err
	}
	env = link.PreflightEnv{State: st, PairRelay: relay, Proxy: &link.ProxyFinder{Explicit: st.Proxy}, UserProxy: link.UserProxy,
		Daemon: func() (string, error) { c, err := config.Load(); return c.APIListen, err }}
	link.PlatformPreflight(&env)
	return env, 0, nil
}
