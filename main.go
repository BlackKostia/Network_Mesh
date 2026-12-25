// Tailscale Many keeps several Tailscale networks connected at once and builds
// bridges between them.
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
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/gofrs/flock"
	xproxy "golang.org/x/net/proxy"

	"tailscale-many/internal/api"
	"tailscale-many/internal/config"
	"tailscale-many/internal/engine"
)

//go:embed ui
var uiFiles embed.FS

var version = "0.1.0"

const usage = `Tailscale Many %s

  tailscale-many                      open the window
  tailscale-many serve [-port 11080]  run without a window, control from a browser
  tailscale-many nc HOST PORT         connect stdin/stdout to a device, for example
                                      ssh -o ProxyCommand="tailscale-many nc %%h %%p" HOST

  -dir DIR  data directory (before the command), default %s
`

func main() {
	defDir, err := config.DefaultDir()
	if err != nil {
		fatal(err)
	}
	dir := flag.String("dir", cmp.Or(os.Getenv("TAILSCALE_MANY_DIR"), defDir), "data directory")
	flag.Usage = func() { fmt.Fprintf(os.Stderr, usage, version, defDir) }
	flag.Parse()
	ui, _ := fs.Sub(uiFiles, "ui")

	switch flag.Arg(0) {
	case "":
		err = runGUI(*dir, ui)
	case "serve":
		fl := flag.NewFlagSet("serve", flag.ExitOnError)
		port := fl.Int("port", 11080, "port on 127.0.0.1")
		fl.Parse(flag.Args()[1:])
		err = serve(*dir, ui, *port)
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
	fmt.Fprintln(os.Stderr, "tailscale-many:", err)
	showError(err.Error())
	os.Exit(1)
}

var errRunning = errors.New("another copy is already running with this data directory")

// open starts the engine. Two processes must not share a data directory,
// because each saved identity can only be used once at a time.
func open(dir string) (*engine.Manager, func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	lock := flock.New(filepath.Join(dir, "lock"))
	if ok, err := lock.TryLock(); err != nil {
		return nil, nil, err
	} else if !ok {
		return nil, nil, errRunning
	}
	m, err := engine.New(dir)
	if err != nil {
		lock.Unlock()
		return nil, nil, err
	}
	return m, func() { m.Close(); lock.Unlock() }, nil
}

func serve(dir string, ui fs.FS, port int) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	m, closeAll, err := open(dir)
	if err != nil {
		return err
	}
	defer closeAll()
	token := rand.Text()
	srv := &http.Server{Handler: api.RequireToken(token, api.Handler(m, ui, api.Host{Quit: stop}))}
	fmt.Printf("Open http://%s/?token=%s\n", ln.Addr(), token)
	go srv.Serve(ln)
	<-ctx.Done()
	return srv.Close()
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
