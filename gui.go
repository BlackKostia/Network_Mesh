//go:build !headless

package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"network-mesh/internal/api"
	"network-mesh/internal/autostart"
	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
	"network-mesh/internal/engine"
	"network-mesh/internal/journal"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/programs"
	"network-mesh/internal/sysproxy"
	"network-mesh/internal/update"
	"network-mesh/internal/vault"
	"network-mesh/internal/vpn"
)

const appID = "tailscale-many-5f0c1d"

// window ties the desktop window and the tray icon to the engine. The engine
// runs in this process, or in the service if that is installed.
type window struct {
	// mini is set while the window is the small one by the clock. miniLeft is
	// when it was hidden, in milliseconds.
	mini     atomic.Bool
	miniLeft atomic.Int64
	// miniChange is held while the window becomes the small or the usual one.
	miniChange sync.Mutex
	// maximise is set while the hidden window has to be maximised when shown.
	maximise atomic.Bool
	target   autostart.Target
	ctx      context.Context
	shell    http.Handler
	quitting atomic.Bool
	asked    atomic.Int64 // when the page was told to ask before the end, or 0
	canServe bool
	canProxy bool

	backend  atomic.Pointer[backend]
	mu       sync.Mutex // held while the backend is being replaced
	closed   bool
	browser  atomic.Bool // the system uses our proxy settings
	sizeMu   sync.Mutex  // held while window.json changes
	proxyMu  sync.Mutex  // held while the proxy settings of the system change
	vpns     atomic.Pointer[vpn.List]
	locked   atomic.Pointer[api.Lock]
	care     *care
	leaving  sync.Mutex                     // held while the file of leaveFile changes
	waiting  atomic.Value                   // the file of a connection whose program is missing
	provides sync.Mutex                     // held while such a program is being installed
	release  atomic.Pointer[update.Release] // a newer version
	updating atomic.Bool
	updated  bool // an older service has been replaced
}

type backend struct {
	handler http.Handler
	remote  *remote // nil if the engine is in this process
	close   func()
}

func localBackend(m *engine.Manager, closeAll func()) *backend {
	return &backend{handler: api.Engine(m), close: closeAll}
}

func remoteBackend(r remote) *backend {
	return &backend{handler: r.handler(), remote: &r, close: func() {}}
}

// runGUI opens the window. The UI talks to the engine through the window's
// in-process request handler, so nothing listens on the network for it.
func runGUI(dir string, ui fs.FS, hidden bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := journal.Open(dir, "window"); err != nil {
		log.Printf("no log file: %v", err)
	}
	size := loadSize(dir)
	w := &window{care: newCare(dir), target: autostart.Target{Exe: exe, Dir: dir}, canServe: autostart.ServiceSupported(), canProxy: sysproxy.Supported()}
	w.shell = api.Shell(http.HandlerFunc(w.serveEngine), ui, api.Host{
		Quit:    w.quit,
		Changes: changes,
		OpenURL: func(u string) { runtime.BrowserOpenURL(w.ctx, u) },
		Info: func() api.Info {
			return api.Info{
				Window: true, OS: goruntime.GOOS, Tray: trayVisible(), Mini: w.mini.Load(), Dark: systemDark(), Round: ownCorners(), CanServ: w.canServe,
				Login: autostart.Login(w.target), Service: autostart.ServiceInstalled(w.target),
				Asks: asks(), CanProxy: w.canProxy, Browser: w.browser.Load(),
				VPN: w.vpnList(), Lock: w.locked.Load(), Watch: w.care.guard.States(), Ahead: w.care.clock.Ahead(time.Now()), Returns: w.returns(), Home: w.homeState(), Update: w.updateInfo(), Programs: w.programsInfo(),
			}
		},
		Mini: func(full bool) {
			if full {
				w.show()
			} else {
				w.hideMini()
			}
		},
		Theme: w.setTheme,
		Stay: func(hide bool) {
			w.asked.Store(0)
			if hide {
				w.saveSize()
				runtime.WindowHide(w.ctx)
			}
		},
		SetLogin:   func(on bool) error { return autostart.SetLogin(w.target, on) },
		SetService: w.setService,
		SetAsks:    func(on bool) error { return declined(elevate.SetAsks(w.target.Exe, on)) },
		SetBrowser: w.setBrowser,
		Connect:    w.connectTo,
		SaveFile:   w.saveFile,
		PickFile:   w.pickFile,
		SendFiles:  w.sendFiles,
		PickFolder: func() (string, error) { return runtime.OpenDirectoryDialog(w.ctx, runtime.OpenDialogOptions{}) },
		OpenFolder: openFolder,
		Desktop:    w.desktopHost(),
		VPN: &api.VPNHost{
			Set: w.setVPN, Return: w.returnVPN, Leave: w.leaveVPN, Only: w.onlyVPN, Alone: w.aloneVPN, Answer: w.answerVPN, Forget: w.forgetVPN, Lock: w.lockVPNs, Free: w.freeInternet, Scan: w.scanVPNs, Import: func(name, text, key string) (string, error) { return w.importVPN(dir, name, text, key) },
			NewKey: func(fresh bool) (string, error) { return vpn.NewKey(vault.Open(dir, false), dir, fresh) }, Remove: w.removeVPN, Log: vpn.Log, Mode: w.applyMode,
			Get: getVPN, Secrets: vpnSecrets, Save: w.saveVPN, Confirm: w.confirmVPN, Open: vpn.Open, ZeroTier: w.zeroTier, NetBird: w.netBird,
			Provide: w.provideVPN, Again: func() (string, error) { return w.importFile(w.waitingFile()) },
		},
		Home: w.homeHost(),
		Programs: &api.ProgramsHost{
			Start: func(id string, force bool) error { return programs.Start(exe, dir, id, force) }, List: programs.Installed, Icons: programs.Icons,
			Shortcut: func(id, name string, on bool) error { return programs.Shortcut(exe, dir, id, name, on) },
			Forget: func(id string) error {
				programs.Shortcut(exe, dir, id, "", false)
				return programs.Forget(dir, id)
			},
		},
		CheckUpdate:   w.checkUpdate,
		InstallUpdate: w.installUpdate,
		Permit:        w.permit,
		Vault:         w.askVault,
	})
	nameWindows()
	roundCorners(size.Dark)
	err = wails.Run(&options.App{
		Title:             "Netmost",
		Width:             size.Width,
		Height:            size.Height,
		MinWidth:          minWidth,
		MinHeight:         minHeight,
		StartHidden:       hidden,
		WindowStartState:  size.state(),
		HideWindowOnClose: closeHides,
		BackgroundColour:  paper(size.Dark),
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               appID,
			OnSecondInstanceLaunch: func(options.SecondInstanceData) { w.show() },
		},
		AssetServer: &assetserver.Options{Handler: w.shell},
		// This runs only after the single-instance check has passed.
		OnStartup: func(ctx context.Context) {
			w.ctx = ctx
			applyTheme(ctx, size.Theme, size.Dark)
			go w.supervise()
			if w.canProxy {
				go w.syncBrowser()
			}
			go runTray(w)
			go w.notifications()
			go w.watchUpdates()
			go vpn.WatchEnds()
			go w.watchVPNs()
			if err := integrate(w.target); err != nil {
				log.Printf("desktop integration: %v", err)
			}
			setWindowIcons(w.target)
			go func() {
				// Without this, hiding instead of closing would also ignore a
				// system shutdown.
				ch := make(chan os.Signal, 1)
				signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
				<-ch
				w.quit()
			}()
		},
		OnBeforeClose: w.beforeClose,
		Linux: &linux.Options{
			Icon:             appIcon,
			ProgramName:      "network-mesh",              // the name of the menu entry
			WebviewGpuPolicy: linux.WebviewGpuPolicyNever, // avoids blank windows with some drivers
		},
	})
	vpn.UndoAll()
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	w.drop()
	return err
}

// drop closes the current backend, if there is one.
func (w *window) drop() {
	if b := w.backend.Swap(nil); b != nil {
		b.close()
	}
}

// supervise keeps a backend available: the service if it answers, otherwise
// an engine in this process.
func (w *window) supervise() {
	var missing time.Time // since when there is no backend
	failures := 0
	for ; ; time.Sleep(time.Second) {
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			return
		}
		b := w.backend.Load()
		switch {
		case b != nil && b.remote == nil:
		case b != nil:
			if b.remote.check() == nil {
				failures = 0
			} else if failures++; failures >= 3 {
				w.backend.Store(nil)
			}
		default:
			failures = 0
			if missing.IsZero() {
				missing = time.Now()
			}
			if err := w.connect(time.Since(missing) > 15*time.Second); err != nil {
				w.mu.Unlock()
				runtime.MessageDialog(w.ctx, runtime.MessageDialogOptions{
					Type: runtime.ErrorDialog, Title: "Netmost", Message: err.Error(),
				})
				w.quit()
				return
			}
		}
		if w.backend.Load() != nil {
			missing = time.Time{}
		}
		w.mu.Unlock()
	}
}

// connect tries once to get a backend. The service gets some time to come up
// before this process takes the data directory for itself.
func (w *window) connect(serviceLate bool) error {
	if r, err := findRemote(w.target.Dir); err == nil {
		// After an update the service can still have the settings of the old
		// version, with its name and place.
		outdated := autostart.ServiceExists(w.target) && !autostart.ServiceInstalled(w.target)
		if r.Version == version && (!outdated || w.updated) {
			w.backend.Store(remoteBackend(r))
			// The key goes where only the user has it, or a service of Windows
			// that made it would take it along when it is removed.
			go vault.Open(w.target.Dir, false)
			return nil
		}
		if w.updated || !autostart.ServiceExists(w.target) {
			return fmt.Errorf("version %q of the program is still running without a window; stop it first", r.Version)
		}
		w.updated = true
		err := autostart.InstallService(w.target) // the program was updated
		if err != nil && r.Version == version {
			log.Printf("updating the service: %v", err) // it works as it is
			return nil
		}
		return err
	}
	if !serviceLate && autostart.ServiceInstalled(w.target) {
		return nil
	}
	m, closeAll, err := open(w.target.Dir)
	if errors.Is(err, errRunning) {
		return nil // a copy that is closing, or a "serve" that is starting
	}
	if err != nil {
		return err
	}
	w.backend.Store(localBackend(m, closeAll))
	return nil
}

// setService moves the engine into the service or back.
func (w *window) setService(on bool) error {
	w.mu.Lock() // keeps supervise away until the move is over
	defer w.mu.Unlock()
	if !on {
		if err := autostart.RemoveService(w.target); err != nil {
			return err
		}
		w.backend.Store(nil)
		return w.connect(true)
	}
	if err := protectService(w.target.Dir); err != nil {
		return err
	}
	w.drop()
	err := autostart.InstallService(w.target)
	if err != nil {
		return errors.Join(err, w.connect(true))
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		if r, err := findRemote(w.target.Dir); err == nil && r.Version == version {
			w.backend.Store(remoteBackend(r))
			return nil
		}
	}
	return errors.Join(errors.New("the service did not start"), autostart.RemoveService(w.target), w.connect(true))
}

// asks is nil where there is nothing to choose.
func asks() *bool {
	if on, can := elevate.Asks(); can {
		return &on
	}
	return nil
}

func proxyFile(s engine.State) string {
	return fmt.Sprintf("http://127.0.0.1:%d/proxy.pac?v=%s", s.Settings.ProxyPort, s.PAC)
}

// setBrowser makes the system's browsers open sites and devices through their
// networks, or stops that.
func (w *window) setBrowser(on bool) error {
	w.proxyMu.Lock()
	defer w.proxyMu.Unlock()
	if !on {
		err := sysproxy.Disable()
		w.browser.Store(err != nil)
		return err
	}
	var s engine.State
	if err := w.call("GET", "state", nil, &s); err != nil {
		return err
	}
	if !s.Settings.ProxyEnabled {
		s.Settings.ProxyEnabled = true
		var out any
		if err := w.call("POST", "settings", s.Settings, &out); err != nil {
			return err
		}
	}
	err := sysproxy.Enable(proxyFile(s))
	w.browser.Store(err == nil)
	return err
}

// syncBrowser gives browsers the new proxy file whenever it changes. They keep
// the old one for as long as its address stays the same.
func (w *window) syncBrowser() {
	step := func() error {
		w.proxyMu.Lock()
		defer w.proxyMu.Unlock()
		have, on := sysproxy.Enabled()
		w.browser.Store(on)
		var s engine.State
		if !on || w.call("GET", "state", nil, &s) != nil {
			return nil
		}
		if want := proxyFile(s); want != have {
			return sysproxy.Enable(want)
		}
		return nil
	}
	for ; ; time.Sleep(3 * time.Second) {
		if err := step(); err != nil {
			log.Printf("system proxy: %v", err)
		}
	}
}

// permit has the administrator set up what the app needs in the system.
func (w *window) permit(force bool) error {
	var s engine.State
	if err := w.call("GET", "state", nil, &s); err != nil {
		return err
	}
	if !s.Net.Pending && !force {
		return nil
	}
	if err := netsetup.Request(w.target.Exe, s.Net.Plan); err != nil {
		if errors.Is(err, netsetup.ErrDeclined) {
			return &config.Error{Code: "declined"}
		}
		if errors.Is(err, netsetup.ErrNotInstalled) {
			return &config.Error{Code: "not_installed"}
		}
		return err
	}
	var out struct{}
	return w.call("POST", "refresh", struct{}{}, &out)
}

func (w *window) serveEngine(rw http.ResponseWriter, r *http.Request) {
	if b := w.backend.Load(); b != nil {
		b.handler.ServeHTTP(rw, r)
		return
	}
	http.Error(rw, "starting", http.StatusServiceUnavailable) // the UI asks again
}

// call sends a request to the engine for the tray icon.
func (w *window) call(method, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(method, "http://engine/api/"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	rec := &recorder{header: http.Header{}}
	w.serveEngine(rec, req)
	if rec.code != 0 && rec.code != http.StatusOK {
		return errors.New(rec.body.String())
	}
	return json.Unmarshal(rec.body.Bytes(), out)
}

type recorder struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) WriteHeader(c int)           { r.code = cmp.Or(r.code, c) }
func (r *recorder) Write(b []byte) (int, error) { return r.body.Write(b) }

func (w *window) quit() {
	w.quitting.Store(true)
	runtime.Quit(w.ctx)
}

// askQuit has the page say what stops, and whether to go on. The page then
// calls quit or stay. If it is broken and says nothing, a second try ends the
// program at once; a double click is not one.
func (w *window) askQuit() {
	var s engine.State
	if w.quitting.Load() || w.call("GET", "state", nil, &s) != nil || s.Settings.QuietQuit {
		w.quit()
		return
	}
	now := time.Now().UnixMilli()
	if before := w.asked.Load(); before != 0 {
		if now-before > 2000 {
			w.quit()
		}
		return
	}
	w.asked.Store(now)
	w.show()
	runtime.WindowExecJS(w.ctx, "askQuit()")
}

func (w *window) show() {
	if w.ctx != nil {
		w.leaveMini()
		if goruntime.GOOS != "windows" { // there WindowShow does it, and this would also undo maximising
			runtime.WindowUnminimise(w.ctx)
		}
		runtime.Show(w.ctx)
		runtime.WindowShow(w.ctx)
		if w.maximise.Swap(false) {
			runtime.WindowMaximise(w.ctx)
		}
	}
}

// beforeClose hides the window in the tray instead of closing it, or asks
// first. On a Mac it is about quitting, where a refusal would stop a logout.
func (w *window) beforeClose(ctx context.Context) bool {
	if w.mini.Load() && !w.quitting.Load() && !closeHides {
		go w.hideMini() // it waits for the thread of the window, which is this one
		return true
	}
	w.saveSize()
	var s engine.State
	if closeHides || w.quitting.Load() || w.call("GET", "state", nil, &s) != nil {
		return false
	}
	if !s.Settings.KeepRunning {
		if s.Settings.QuietQuit {
			return false
		}
		go w.askQuit() // it waits for the thread of the window, which is this one
		return true
	}
	runtime.WindowHide(ctx)
	return true
}

// windowSize is what the window had when it was last closed.
type windowSize struct {
	Width  int  `json:"width"`
	Height int  `json:"height"`
	Max    bool `json:"max"`
	// How the page looked last, so that the next window opens in these colors.
	Theme string `json:"theme,omitempty"`
	Dark  bool   `json:"dark,omitempty"`
}

func sizeFile(dir string) string { return filepath.Join(dir, "window.json") }

func loadSize(dir string) windowSize {
	s := windowSize{Width: 1120, Height: 740}
	if b, err := os.ReadFile(sizeFile(dir)); err == nil {
		var old windowSize
		if json.Unmarshal(b, &old) == nil && old.Width >= minWidth && old.Height >= minHeight && old.Width < 10000 && old.Height < 10000 {
			s = old
		}
	}
	return s
}

func (s windowSize) state() options.WindowStartState {
	if s.Max {
		return options.Maximised
	}
	return options.Normal
}

func (w *window) saveSize() {
	if w.mini.Load() || w.maximise.Load() {
		return
	}
	w.sizeMu.Lock()
	defer w.sizeMu.Unlock()
	s := loadSize(w.target.Dir)
	switch {
	case runtime.WindowIsMinimised(w.ctx), runtime.WindowIsFullscreen(w.ctx):
		return
	case runtime.WindowIsMaximised(w.ctx):
		s.Max = true // and the size from before
	default:
		s.Max = false
		s.Width, s.Height = runtime.WindowGetSize(w.ctx)
	}
	if b, err := json.Marshal(s); err == nil {
		config.WriteFile(sizeFile(w.target.Dir), b)
	}
}
