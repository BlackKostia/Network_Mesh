// Netmost keeps several Tailscale networks connected at once, manages the
// other VPNs of the computer and builds bridges between all of them.
package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gofrs/flock"
	xproxy "golang.org/x/net/proxy"

	"network-mesh/internal/api"
	"network-mesh/internal/autostart"
	"network-mesh/internal/config"
	"network-mesh/internal/desktop"
	"network-mesh/internal/elevate"
	"network-mesh/internal/engine"
	"network-mesh/internal/home"
	"network-mesh/internal/journal"
	"network-mesh/internal/lock"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/notices"
	"network-mesh/internal/programs"
	"network-mesh/internal/update"
	"network-mesh/internal/vault"
	"network-mesh/internal/vpn"
)

//go:embed ui
var uiFiles embed.FS

//go:embed CHANGELOG.md
var changesUK string

//go:embed CHANGELOG.en.md
var changesEN string

// changes is what the window shows as "What's new".
var changes = map[string]string{"uk": changesUK, "en": changesEN}

var version = "0.29.0"

const usage = `Netmost %s

  network-mesh                      open the window
  network-mesh serve [-port 11080]  run without a window, control from a browser
  network-mesh nc HOST PORT         connect stdin/stdout to a device, for example
                                      ssh -o ProxyCommand="network-mesh nc %%h %%p" HOST

  network-mesh run NAME [COMMAND]   start a program through its network, see the
                                      page "Apps and sites". COMMAND replaces
                                      the program, for example psql -h db
  network-mesh service install      run in the background from system start
  network-mesh service remove       stop doing that
  network-mesh permit               set up the network for bridges that need
                                      administrator rights (asks for sudo)
  network-mesh protect             let the system keep the key of the saved
                                      passwords, also for the time before
                                      sign-in (asks for sudo)
  network-mesh share NETWORK        let another computer control this one through
                                      a Tailscale network; prints the code for it
  network-mesh url                  print the address of a running "serve" or service
  network-mesh licenses             print the licenses of the works of others in it

  -hidden   start in the tray
  -dir DIR  data directory (before the command), default %s
`

func main() {
	if len(os.Args) > 1 {
		console()
	}
	defDir, err := config.DefaultDir()
	if err != nil {
		fatal(err)
	}
	dir := flag.String("dir", cmp.Or(os.Getenv("NETWORK_MESH_DIR"), os.Getenv("TAILSCALE_MANY_DIR"), defDir), "data directory")
	engine.Version = version
	hidden := flag.Bool("hidden", false, "start in the tray")
	flag.Bool("Embedding", false, "") // Windows adds it after a click on an old notification
	flag.Usage = func() { fmt.Fprintf(os.Stderr, usage, version, defDir) }
	flag.Parse()
	ui, _ := fs.Sub(uiFiles, "ui")
	if *dir, err = filepath.Abs(*dir); err != nil {
		fatal(err)
	}

	switch flag.Arg(0) {
	case "":
		err = runGUI(*dir, ui, *hidden)
	case "serve":
		fl := flag.NewFlagSet("serve", flag.ExitOnError)
		port := fl.Int("port", 11080, "port on 127.0.0.1")
		fl.Parse(flag.Args()[1:])
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err = serve(ctx, stop, *dir, ui, *port)
	case "service":
		err = service(*dir, ui, flag.Arg(1))
		if flag.Arg(1) != "run" {
			elevate.Report(err)
		}
	case "permit":
		err = permit(*dir)
	case "protect":
		err = protect(*dir)
	case "helper": // started as root by the password prompt
		switch flag.Arg(1) {
		case "vpn":
			err = vpn.Helper(flag.Args()[2:], elevate.Output)
		case "program": // in a network of its own, started by "run"
			if flag.NArg() < 4 {
				os.Exit(2)
			}
			programs.Inside(*dir, flag.Arg(2), flag.Args()[3:])
			os.Exit(1) // it has reported the error
		case "desktop":
			err = desktop.Helper(flag.Args()[2:])
		case "net":
			err = netsetup.HelperArg(flag.Arg(2))
		case "reapply":
			err = errors.Join(netsetup.Reapply(), lock.Reapply(), home.Reapply())
		case "vault":
			err = vault.Helper(flag.Args()[2:], os.Stdin)
		case "lock":
			err = lock.Helper(flag.Args()[2:])
		case "home":
			err = home.Helper(flag.Args()[2:])
		case "quiet": // in Windows, see elevate.Quiet
			var exe string
			if exe, err = os.Executable(); err == nil {
				err = elevate.Setup(exe, flag.Arg(2))
			}
		default:
			err = netsetup.Helper(os.Stdin)
		}
		elevate.Report(err)
	case "install-update": // started as root by the password prompt
		err = update.InstallAsRoot(flag.Arg(1), flag.Arg(2), version)
		elevate.Report(err)
	case "netservice": // started by Windows, holds the network adapter
		err = netsetup.RunService()
	case "namesservice": // started by systemd, see netsetup.NamesService
		err = netsetup.NamesService(flag.Arg(1) == "clean")
	case "lockservice": // started by the system, see lock.Set
		err = lock.RunService()
	case "homeservice": // started by the system, see home.Set
		err = home.RunService()
	case "quietservice": // started by Windows, see elevate.Quiet
		err = elevate.RunService()
	case "vpnservice": // for a moment, see vpn.SetOnly and vpn.Get
		err = vpn.RunService(flag.Args()[1:])
	case "vpntunnel": // started by Windows, one WireGuard connection
		err = vpn.RunTunnel(flag.Arg(1))
	case "vpnlead": // started by Windows, one OpenVPN connection
		err = vpn.RunOpenVPN(flag.Arg(1))
	case "run":
		err = runProgram(*dir, flag.Args()[1:])
	case "url":
		var r remote
		if r, err = findRemote(*dir); err == nil {
			fmt.Println(r.openURL())
		}
	case "licenses":
		err = notices.Print(os.Stdout)
	case "share":
		err = share(*dir, flag.Arg(1))
	case "nc":
		if flag.NArg() != 3 {
			flag.Usage()
			os.Exit(2)
		}
		err = netcat(*dir, flag.Arg(1), flag.Arg(2))
	case "version":
		fmt.Println(version)
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "network-mesh:", err)
	// The window waits for a helper and shows the error itself. A service has
	// nobody to show it to.
	if a := flag.Arg(0); a != "helper" && a != "install-update" && a != "service" && a != "netservice" && a != "namesservice" && a != "vpnservice" && a != "lockservice" && a != "homeservice" && a != "quietservice" && a != "vpntunnel" && a != "vpnlead" {
		showError(err.Error())
	}
	os.Exit(1)
}

var errRunning = errors.New("another copy is already running with this data directory")

// open starts the engine. Two processes must not share a data directory,
// because each saved identity can only be used once at a time.
func open(dir string) (*engine.Manager, func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	held := flock.New(filepath.Join(dir, "lock"))
	if ok, err := held.TryLock(); err != nil {
		return nil, nil, err
	} else if !ok {
		return nil, nil, errRunning
	}
	m, err := engine.New(dir)
	if err != nil {
		held.Unlock()
		return nil, nil, err
	}
	return m, func() { m.Close(); held.Unlock() }, nil
}

// openWait is open for a program that takes over from a copy that is closing.
func openWait(ctx context.Context, dir string) (*engine.Manager, func(), error) {
	for i := 0; ; i++ {
		m, closeAll, err := open(dir)
		if !errors.Is(err, errRunning) || i == 24 {
			return m, closeAll, err
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func serve(ctx context.Context, stop func(), dir string, ui fs.FS, port int) error {
	defer stop()
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	defer ln.Close()
	if err := journal.Open(dir, "service"); err != nil {
		log.Printf("no log file: %v", err)
	}
	m, closeAll, err := openWait(ctx, dir)
	if err != nil {
		return err
	}
	defer closeAll()
	r := remote{Addr: ln.Addr().String(), Token: rand.Text(), Version: version}
	shell := api.Shell(api.Engine(m), ui, api.Host{Quit: stop, Changes: changes})
	srv := &http.Server{Handler: api.RequireToken(r.Token, shell)}
	go srv.Serve(ln)
	forget, err := r.save(dir)
	if err != nil {
		return err
	}
	defer forget()
	if port != 0 { // a service must not write its token to the system log
		fmt.Println("Open", r.openURL())
	}
	<-ctx.Done()
	return srv.Close()
}

func service(dir string, ui fs.FS, action string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	t := autostart.Target{Exe: exe, Dir: dir}
	switch action {
	case "install":
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		vault.Terminal = true
		if err := protectService(dir); err != nil {
			fmt.Fprintln(os.Stderr, "Saved passwords can only be opened after sign-in:", err)
			fmt.Fprintln(os.Stderr, "Run \"network-mesh protect\" to change that.")
		}
		return autostart.InstallService(t)
	case "update": // used by the Windows installer
		return autostart.UpdateService(exe)
	case "remove":
		if err := autostart.RemoveService(t); err != nil {
			return err
		}
		return vault.ForgetService(dir)
	case "run":
		engine.InService = true
		return autostart.RunService(func(stop <-chan struct{}) error {
			ctx, cancel := context.WithCancel(context.Background())
			go func() { <-stop; cancel() }()
			return serve(ctx, cancel, dir, ui, 0)
		})
	}
	return errors.New("use: service install or service remove")
}

// runProgram starts a program that has a network of its own.
func runProgram(dir string, args []string) error {
	fl := flag.NewFlagSet("run", flag.ExitOnError)
	force := fl.Bool("force", false, "start even if the program already runs")
	report := fl.Bool("report", false, "for the window")
	menu := fl.Bool("menu", false, "for the application menu")
	fl.Parse(args)
	if fl.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	ready, failed := func() {}, func(error) {}
	if *report {
		ready, failed = programs.Reporter()
	}
	o := programs.Options{Args: fl.Args()[1:], Check: (*report || *menu) && !*force}
	code, err := programs.Run(dir, fl.Arg(0), o, ready)
	if *menu {
		code, err = fromMenu(dir, fl.Arg(0), o, code, err)
	}
	if err != nil {
		failed(err)
		return err
	}
	os.Exit(code)
	return nil
}

// permit does in a terminal what the window does with a password prompt.
func permit(dir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	return netsetup.RequestSudo(exe, engine.Plan(dir, cfg))
}

// netcat connects through the proxy of the running application.
func netcat(dir, host, port string) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	if !cfg.Settings.ProxyEnabled {
		return errors.New("the local proxy is turned off in the settings")
	}
	d, err := xproxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.Settings.ProxyPort), nil, nil)
	if err != nil {
		return err
	}
	c, err := d.Dial("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	defer c.Close()
	go func() {
		io.Copy(c, os.Stdin)
		if cw, ok := c.(interface{ CloseWrite() error }); ok {
			cw.CloseWrite()
		}
	}()
	_, err = io.Copy(os.Stdout, c)
	return err
}
