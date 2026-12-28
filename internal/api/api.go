// Package api is the JSON interface between the UI and the engine. The desktop
// window calls it in-process; "serve" mode exposes it on localhost behind a
// token.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/desktop"
	"network-mesh/internal/engine"
	"network-mesh/internal/home"
	"network-mesh/internal/lock"
	"network-mesh/internal/notices"
	"network-mesh/internal/ovpn"
	"network-mesh/internal/programs"
	"network-mesh/internal/update"
	"network-mesh/internal/vpn"
	"network-mesh/internal/watch"
)

// Info says what the surrounding application can do.
type Info struct {
	Window   bool      `json:"window"`   // the UI is in a desktop window
	OS       string    `json:"os"`       // as Go calls it
	Tray     bool      `json:"tray"`     // the desktop shows a tray icon
	Mini     bool      `json:"mini"`     // the window is the small one by the clock
	Dark     *bool     `json:"dark"`     // the system is dark; nil if only the web view knows
	Round    bool      `json:"round"`    // the program has rounded the corners of its window
	CanServ  bool      `json:"canServe"` // the system can run the program as a service
	Login    bool      `json:"login"`    // starts at login
	Service  bool      `json:"service"`  // installed as a service
	Asks     *bool     `json:"asks"`     // Windows asks before each change; nil if there is no choice
	CanProxy bool      `json:"canProxy"` // the program can change the system's proxy settings
	Browser  bool      `json:"browser"`  // browsers get the proxy from the system
	VPN      *vpn.List `json:"vpn"`      // other VPNs of the computer
	Lock     *Lock     `json:"lock"`     // no internet without a VPN; nil if the system cannot do it
	// Home is a VPN shared with devices at home; nil if the system cannot do it.
	Home *home.State `json:"home"`
	// Watch tells about VPNs that have broken off or gone silent, and Returns
	// whether one is turned on again after that. Those that cannot be are missing.
	Watch   map[string]watch.State `json:"watch,omitempty"`
	Returns map[string]bool        `json:"returns,omitempty"`
	// Ahead is the latest time that the clock of the computer has shown, if it
	// has been put back since. See watch.Clock.
	Ahead  *time.Time `json:"ahead,omitempty"`
	Update *Update    `json:"update"`
	// Programs says how rules for single programs work here.
	Programs *Programs `json:"programs"`
}

// Lock is the state of the protection for the whole computer.
type Lock struct {
	lock.State
	// Whole are the VPNs that bring the whole internet now. Another one that is
	// chosen would leave the computer without sites.
	Whole []string `json:"whole"`
	// NoNames means that the chosen VPN leaves names to the router, which must
	// not hear them.
	NoNames bool `json:"noNames"`
}

// Programs says how rules for single programs work on this system.
type Programs struct {
	Full bool `json:"full"` // they cover every connection, not only a proxy's
	Menu bool `json:"menu"` // a rule can be in the application menu
	// Shortcuts are the rules that are in the menu.
	Shortcuts []string `json:"shortcuts"`
}

// HomeHost shares a VPN with other devices at home.
type HomeHost struct {
	Look func() (*home.Numbers, error)
	Set  func(vpn string) error
	// WiFi says whether this computer can make a Wi-Fi network, with a proposal
	// for its name, and SetWiFi shares a VPN with one. Both are nil where the
	// program can't do that.
	// Names has the names of the sites read that some devices open. It is nil
	// where the engine does that itself.
	Names   func(macs []string) error
	WiFi    func() (*home.WiFi, error)
	SetWiFi func(ctx context.Context, vpn, name, password string) error
	Free    func(on bool) error
}

// ProgramsHost starts programs that have a network of their own.
type ProgramsHost struct {
	Start    func(id string, force bool) error
	List     func(lang string) []programs.App
	Icons    func(lang string) map[string]string // by command
	Shortcut func(id, name string, on bool) error
	Forget   func(id string) error
}

// Update says which version runs and which one there is.
type Update struct {
	Version string          `json:"version"`
	New     *update.Release `json:"new"`
	Busy    bool            `json:"busy"` // being installed
}

// Host is what the surrounding application does for the UI. Only Quit is
// always there; the rest is nil if the UI is in a browser.
// SendFiles says where files go: to a device, or into a link if Via is set.
type SendFiles struct {
	Net     string    `json:"net"`
	Host    string    `json:"host"`
	Via     string    `json:"via"`
	Once    bool      `json:"once"`
	Expires time.Time `json:"expires"`
}

type Host struct {
	Quit    func()
	OpenURL func(string)
	Info    func() Info
	// Mini hides the small window or, with full, makes it the usual one.
	Mini func(full bool)
	// Stay is the answer to the question before the end: the program goes on,
	// with hide without its window.
	Theme      func(chosen string, dark bool) // how the page looks now
	Stay       func(hide bool)
	SetLogin   func(bool) error
	SetService func(bool) error
	SetAsks    func(bool) error // whether Windows asks before each change
	SetBrowser func(bool) error
	// SaveFile and PickFile show the system's file dialog. An empty name or
	// text means that the user closed it.
	SaveFile func(name, text string) (string, error)
	PickFile func() (string, error)
	// SendFiles lets the user choose files and sends them. For a link it
	// returns the ID of the invitation.
	SendFiles func(SendFiles) (id string, n int, err error)
	// PickFolder returns an empty path if the user closed the dialog.
	PickFolder    func() (string, error)
	OpenFolder    func(string) error
	Connect       func(Remote) error
	CheckUpdate   func() error
	InstallUpdate func() error
	VPN           *VPNHost
	Programs      *ProgramsHost
	Home          *HomeHost
	Desktop       *DesktopHost // nil if this is not Windows
	// Changes are the texts of CHANGELOG.md, by language.
	Changes map[string]string
	// Permit asks for the administrator's password and sets up the network.
	// With force, it does so again although nothing seems to be missing.
	Permit func(force bool) error
	// Vault gets the key of the saved passwords: unlock, protect or renew. The
	// system can ask the user only in the process of the window.
	Vault func(action string) error
}

// DesktopHost looks after the access to the Windows desktop of this computer.
type DesktopHost struct {
	Look func() (desktop.State, error)
	Set  func(on bool) error
}

// VPNHost controls the other VPNs of the computer.
type VPNHost struct {
	Set    func(id string, on bool) error
	Leave  func(id string) error          // leaves one off that has broken off
	Return func(id string, on bool) error // turns it on again whenever it breaks off, or not
	Only   func(id string, on bool) error // leaves it to chosen programs
	// Alone ends the second one of a connection that runs twice.
	Alone func(id string) error
	// Answer gives a connection what its server asks for, and Forget drops the
	// login that it remembers.
	Answer func(id string, a ovpn.Answer) error
	Forget func(id string) error
	Lock   func(ids []string) error // no internet without these; none turns that off
	Free   func(on bool) error      // lets everything through for a while
	Scan   func() error             // asks the administrator to look for more
	// Import adds a configuration and returns its ID. Without a text, the user
	// chooses a file. A key means the one of NewKey, which the text lacks.
	Import   func(name, text, key string) (string, error)
	NewKey   func(fresh bool) (string, error) // the public part of a key for a new connection
	Remove   func(id string) error
	Log      func(id string) ([]string, error)
	Mode     func(id string) error // turns a mode on, with its VPNs
	Get      func(id string) (vpn.Settings, error)
	Secrets  func(id string) (vpn.Keys, error)
	Save     func(vpn.Settings) error
	Confirm  func(id string, keep bool) error // ends the trial of a change
	Open     func(id string) error            // shows the settings in another window
	ZeroTier func(args []string) ([]vpn.ZTNetwork, error)
	NetBird  func(server, key string) error // connects for the first time
	Provide  func(kind string) error        // installs or starts the program for a kind of network
	Again    func() (string, error)         // Import of the file that lacked its program
}

// Remote is a device to open in a remote access program.
type Remote struct {
	Kind    string `json:"kind"` // ssh or rdp
	Profile string `json:"profile"`
	Host    string `json:"host"`
	User    string `json:"user"`
	Port    uint16 `json:"port"`
	// Force opens a desktop although the device does not answer.
	Force bool `json:"force"`
}

// Session is the request for a temporary local port.
type Session struct {
	Profile string `json:"profile"`
	Host    string `json:"host"`
	Port    uint16 `json:"port"`
	User    string `json:"user"`
}

type profileInput struct {
	config.Profile
	AuthKey string `json:"authKey"`
}

const backupFormat = "network-mesh-backup-1"

type backup struct {
	Format string        `json:"format"`
	Config config.Config `json:"config"`
}

type idInput struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	IP      string `json:"ip"`
	URL     string `json:"url"`
}

var errNotFound = &config.Error{Code: "not_found"}

// post registers a handler that takes and returns JSON.
func post[In any](mux *http.ServeMux, path string, f func(r *http.Request, in In) (any, error)) {
	mux.HandleFunc("POST /api/"+path, func(w http.ResponseWriter, r *http.Request) {
		var in In
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			reply(w, nil, err)
			return
		}
		out, err := f(r, in)
		reply(w, out, err)
	})
}

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		out := map[string]string{"error": err.Error()}
		var ce *config.Error
		if errors.As(err, &ce) {
			out["code"], out["detail"] = ce.Code, ce.Detail
		}
		json.NewEncoder(w).Encode(out)
		return
	}
	if v == nil {
		v = struct{}{}
	}
	json.NewEncoder(w).Encode(v)
}

// upsert replaces the element with the same ID, or appends v if it has none.
func upsert[T any](list []T, v T, id func(*T) *string) ([]T, error) {
	if *id(&v) == "" {
		*id(&v) = config.NewID()
		return append(list, v), nil
	}
	i := slices.IndexFunc(list, func(o T) bool { return *id(&o) == *id(&v) })
	if i < 0 {
		return nil, errNotFound
	}
	list[i] = v
	return list, nil
}

// Shell serves the UI files and what the surrounding application does. All
// other API requests go to eng.
func Shell(eng http.Handler, ui fs.FS, host Host) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(ui))
	mux.Handle("/api/", eng)
	mux.HandleFunc("GET /api/host", func(w http.ResponseWriter, r *http.Request) {
		var i Info
		if host.Info != nil {
			i = host.Info()
		}
		reply(w, i, nil)
	})
	mux.HandleFunc("GET /api/changes", func(w http.ResponseWriter, r *http.Request) { reply(w, host.Changes, nil) })
	set := func(f func(bool) error) func(r *http.Request, in idInput) (any, error) {
		return func(r *http.Request, in idInput) (any, error) {
			if f == nil {
				return nil, errNotFound
			}
			return nil, f(in.Enabled)
		}
	}
	post(mux, "host/login", set(host.SetLogin))
	post(mux, "host/service", set(host.SetService))
	post(mux, "host/asks", set(host.SetAsks))
	post(mux, "host/browser", set(host.SetBrowser))
	post(mux, "host/connect", func(r *http.Request, in Remote) (any, error) {
		if host.Connect == nil {
			return nil, errNotFound
		}
		return nil, host.Connect(in)
	})
	if d := host.Desktop; d != nil {
		post(mux, "host/desktop", func(r *http.Request, in struct{}) (any, error) { return d.Look() })
		post(mux, "host/desktopset", set(d.Set))
	}
	if s := host.Home; s != nil {
		post(mux, "host/homelook", func(r *http.Request, in struct{}) (any, error) { return s.Look() })
		post(mux, "host/home", func(r *http.Request, in idInput) (any, error) { return nil, s.Set(in.ID) })
		if s.Names != nil {
			post(mux, "host/homenames", func(r *http.Request, in struct{ MACs []string }) (any, error) { return nil, s.Names(in.MACs) })
		}
		if s.WiFi != nil {
			post(mux, "host/homewifi", func(r *http.Request, in struct{}) (any, error) { return s.WiFi() })
			post(mux, "host/homewifiset", func(r *http.Request, in struct{ ID, Name, Password string }) (any, error) {
				return nil, s.SetWiFi(r.Context(), in.ID, in.Name, in.Password)
			})
		}
		post(mux, "host/homefree", func(r *http.Request, in idInput) (any, error) { return nil, s.Free(in.Enabled) })
	}
	if p := host.Programs; p != nil {
		type input struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
			Force   bool   `json:"force"`
		}
		post(mux, "host/program", func(r *http.Request, in input) (any, error) { return nil, p.Start(in.ID, in.Force) })
		post(mux, "host/apps", func(r *http.Request, in input) (any, error) { return p.List(in.Name), nil })
		post(mux, "host/appicons", func(r *http.Request, in input) (any, error) { return p.Icons(in.Name), nil })
		post(mux, "host/shortcut", func(r *http.Request, in input) (any, error) { return nil, p.Shortcut(in.ID, in.Name, in.Enabled) })
		post(mux, "host/forget", func(r *http.Request, in input) (any, error) { return nil, p.Forget(in.ID) })
	}
	if v := host.VPN; v != nil {
		post(mux, "host/vpn", func(r *http.Request, in idInput) (any, error) { return nil, v.Set(in.ID, in.Enabled) })
		post(mux, "host/vpnreturn", func(r *http.Request, in idInput) (any, error) { return nil, v.Return(in.ID, in.Enabled) })
		post(mux, "host/vpnleave", func(r *http.Request, in idInput) (any, error) { return nil, v.Leave(in.ID) })
		post(mux, "host/vpnonly", func(r *http.Request, in idInput) (any, error) { return nil, v.Only(in.ID, in.Enabled) })
		post(mux, "host/vpnalone", func(r *http.Request, in idInput) (any, error) { return nil, v.Alone(in.ID) })
		post(mux, "host/vpnanswer", func(r *http.Request, in struct {
			ID string
			ovpn.Answer
		}) (any, error) {
			return nil, v.Answer(in.ID, in.Answer)
		})
		post(mux, "host/vpnforget", func(r *http.Request, in idInput) (any, error) { return nil, v.Forget(in.ID) })
		post(mux, "host/lock", func(r *http.Request, in struct{ VPNs []string }) (any, error) { return nil, v.Lock(in.VPNs) })
		post(mux, "host/lockfree", func(r *http.Request, in idInput) (any, error) { return nil, v.Free(in.Enabled) })
		post(mux, "host/vpnscan", func(r *http.Request, in struct{}) (any, error) { return nil, v.Scan() })
		post(mux, "host/vpnimport", func(r *http.Request, in struct{ Name, Text, Key string }) (any, error) {
			id, err := v.Import(in.Name, in.Text, in.Key)
			return idInput{ID: id}, err
		})
		post(mux, "host/vpnagain", func(r *http.Request, in struct{}) (any, error) {
			id, err := v.Again()
			return idInput{ID: id}, err
		})
		post(mux, "host/vpnprovide", func(r *http.Request, in struct{ Kind string }) (any, error) { return nil, v.Provide(in.Kind) })
		post(mux, "host/vpnnewkey", func(r *http.Request, in struct{ Fresh bool }) (any, error) {
			key, err := v.NewKey(in.Fresh)
			return map[string]string{"public": key}, err
		})
		post(mux, "host/vpnremove", func(r *http.Request, in idInput) (any, error) { return nil, v.Remove(in.ID) })
		post(mux, "host/vpnlog", func(r *http.Request, in idInput) (any, error) {
			lines, err := v.Log(in.ID)
			return map[string][]string{"lines": lines}, err
		})
		post(mux, "host/mode", func(r *http.Request, in idInput) (any, error) { return nil, v.Mode(in.ID) })
		post(mux, "host/vpnget", func(r *http.Request, in idInput) (any, error) { return v.Get(in.ID) })
		post(mux, "host/vpnkeys", func(r *http.Request, in idInput) (any, error) { return v.Secrets(in.ID) })
		post(mux, "host/vpnsave", func(r *http.Request, in vpn.Settings) (any, error) { return nil, v.Save(in) })
		post(mux, "host/vpnconfirm", func(r *http.Request, in idInput) (any, error) { return nil, v.Confirm(in.ID, in.Enabled) })
		post(mux, "host/vpnopen", func(r *http.Request, in idInput) (any, error) { return nil, v.Open(in.ID) })
		post(mux, "host/vpnzt", func(r *http.Request, in struct{ Args []string }) (any, error) { return v.ZeroTier(in.Args) })
		post(mux, "host/vpnnetbird", func(r *http.Request, in struct{ Server, Key string }) (any, error) {
			return nil, v.NetBird(strings.TrimSpace(in.Server), strings.TrimSpace(in.Key))
		})
	}
	post(mux, "host/update", func(r *http.Request, in struct{ Install bool }) (any, error) {
		f := host.CheckUpdate
		if in.Install {
			f = host.InstallUpdate
		}
		if f == nil {
			return nil, errNotFound
		}
		return nil, f()
	})
	post(mux, "host/save", func(r *http.Request, in struct{ Name, Text string }) (any, error) {
		if host.SaveFile == nil {
			return nil, errNotFound
		}
		path, err := host.SaveFile(in.Name, in.Text)
		return map[string]string{"path": path}, err
	})
	post(mux, "host/pick", func(r *http.Request, in struct{}) (any, error) {
		if host.PickFile == nil {
			return nil, errNotFound
		}
		text, err := host.PickFile()
		return map[string]string{"text": text}, err
	})
	post(mux, "host/mini", func(r *http.Request, in struct{ Full bool }) (any, error) {
		if host.Mini == nil {
			return nil, errNotFound
		}
		host.Mini(in.Full)
		return nil, nil
	})
	post(mux, "host/theme", func(r *http.Request, in struct {
		Theme string
		Dark  bool
	}) (any, error) {
		if host.Theme == nil {
			return nil, errNotFound
		}
		host.Theme(in.Theme, in.Dark)
		return nil, nil
	})
	post(mux, "host/stay", func(r *http.Request, in struct{ Hide bool }) (any, error) {
		if host.Stay == nil {
			return nil, errNotFound
		}
		host.Stay(in.Hide)
		return nil, nil
	})
	post(mux, "host/send", func(r *http.Request, in SendFiles) (any, error) {
		if host.SendFiles == nil {
			return nil, errNotFound
		}
		id, n, err := host.SendFiles(in)
		return map[string]any{"id": id, "count": n}, err
	})
	post(mux, "host/folder", func(r *http.Request, in struct{ Open string }) (any, error) {
		if host.PickFolder == nil {
			return nil, errNotFound
		}
		if in.Open != "" {
			return nil, host.OpenFolder(in.Open)
		}
		path, err := host.PickFolder()
		return map[string]string{"path": path}, err
	})
	post(mux, "host/vault", func(r *http.Request, in struct{ Action string }) (any, error) {
		if host.Vault == nil {
			return nil, errNotFound
		}
		return nil, host.Vault(in.Action)
	})
	post(mux, "host/permit", func(r *http.Request, in struct{ Force bool }) (any, error) {
		if host.Permit == nil {
			return nil, errNotFound
		}
		return nil, host.Permit(in.Force)
	})
	post(mux, "open", func(r *http.Request, in idInput) (any, error) {
		// Login pages come from the server, so check what is being opened.
		u, err := url.Parse(in.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return nil, &config.Error{Code: "bad_url"}
		}
		if host.OpenURL == nil {
			return nil, errNotFound
		}
		host.OpenURL(u.String())
		return nil, nil
	})
	post(mux, "quit", func(r *http.Request, in struct{}) (any, error) {
		go host.Quit()
		return nil, nil
	})
	return mux
}

// Engine serves the part of the API that belongs to the engine.
func Engine(m *engine.Manager) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		reply(w, m.State(), nil)
	})

	post(mux, "stats", func(r *http.Request, in struct {
		Period, ID string
		Names      map[string]string
	}) (any, error) {
		return m.Stats(in.Period, in.ID, in.Names), nil
	})
	post(mux, "stats/saved", func(r *http.Request, in struct{}) (any, error) {
		return m.SavedStats()
	})
	post(mux, "stats/clear", func(r *http.Request, in struct{}) (any, error) {
		m.ClearStats()
		return nil, nil
	})
	post(mux, "secrets/look", func(r *http.Request, in struct{}) (any, error) {
		m.LookForKey()
		return nil, nil
	})
	post(mux, "refresh", func(r *http.Request, in struct{}) (any, error) {
		m.Refresh()
		return nil, nil
	})
	post(mux, "profile/save", func(r *http.Request, in profileInput) (any, error) {
		id := in.ID
		if id == "" {
			id = config.NewID()
			in.ID = id
			if in.AuthKey != "" {
				m.SetAuthKey(id, in.AuthKey) // before the network first starts
			}
			err := m.Update(func(c *config.Config) error {
				c.Profiles = append(c.Profiles, in.Profile)
				return nil
			})
			return idInput{ID: id}, err
		}
		err := m.Update(func(c *config.Config) error {
			p := c.Profile(id)
			if p == nil {
				return errNotFound
			}
			in.LastSuffix, in.Enabled = p.LastSuffix, p.Enabled
			*p = in.Profile
			return nil
		})
		if err == nil && in.AuthKey != "" {
			m.SetAuthKey(id, in.AuthKey)
		}
		return idInput{ID: id}, err
	})
	post(mux, "profile/enable", func(r *http.Request, in idInput) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			p := c.Profile(in.ID)
			if p == nil {
				return errNotFound
			}
			p.Enabled = in.Enabled
			return nil
		})
	})
	post(mux, "profile/order", func(r *http.Request, ids []string) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			slices.SortStableFunc(c.Profiles, func(a, b config.Profile) int {
				return slices.Index(ids, a.ID) - slices.Index(ids, b.ID)
			})
			return nil
		})
	})
	post(mux, "profile/logout", func(r *http.Request, in idInput) (any, error) {
		return nil, m.Logout(r.Context(), in.ID)
	})
	post(mux, "profile/remove", func(r *http.Request, in idInput) (any, error) {
		return nil, m.RemoveProfile(r.Context(), in.ID)
	})
	post(mux, "profile/logs", func(r *http.Request, in idInput) (any, error) {
		return map[string][]string{"lines": m.Logs(in.ID)}, nil
	})
	post(mux, "profile/ping", func(r *http.Request, in idInput) (any, error) {
		return m.Ping(r.Context(), in.ID, in.IP)
	})

	post(mux, "bridge/save", func(r *http.Request, in config.Bridge) (any, error) {
		id := in.ID
		err := m.Update(func(c *config.Config) (err error) {
			for _, b := range c.Bridges {
				if b.ID == in.ID {
					in.VirtualIP = b.VirtualIP
				}
			}
			c.Bridges, err = upsert(c.Bridges, in, func(b *config.Bridge) *string { return &b.ID })
			if err == nil && id == "" {
				id = c.Bridges[len(c.Bridges)-1].ID
			}
			return err
		})
		return map[string]string{"id": id}, err
	})
	post(mux, "bridge/remove", func(r *http.Request, in idInput) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			c.Bridges = slices.DeleteFunc(c.Bridges, func(b config.Bridge) bool { return b.ID == in.ID })
			return nil
		})
	})
	post(mux, "forward/save", func(r *http.Request, in config.Forward) (any, error) {
		return nil, m.Update(func(c *config.Config) (err error) {
			c.Forwards, err = upsert(c.Forwards, in, func(f *config.Forward) *string { return &f.ID })
			return err
		})
	})
	post(mux, "forward/remove", func(r *http.Request, in idInput) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			c.Forwards = slices.DeleteFunc(c.Forwards, func(f config.Forward) bool { return f.ID == in.ID })
			return nil
		})
	})
	post(mux, "site/save", func(r *http.Request, in config.Site) (any, error) {
		return nil, m.Update(func(c *config.Config) (err error) {
			c.Sites, err = upsert(c.Sites, in, func(s *config.Site) *string { return &s.ID })
			return err
		})
	})
	post(mux, "site/remove", func(r *http.Request, in idInput) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			c.Sites = slices.DeleteFunc(c.Sites, func(s config.Site) bool { return s.ID == in.ID })
			return nil
		})
	})
	post(mux, "invite/save", func(r *http.Request, in config.Invite) (any, error) {
		id, err := m.Invite(in)
		return idInput{ID: id}, err
	})
	post(mux, "invite/remove", func(r *http.Request, in idInput) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			c.Invites = slices.DeleteFunc(c.Invites, func(v config.Invite) bool { return v.ID == in.ID })
			return nil
		})
	})
	post(mux, "invite/qr", func(r *http.Request, in idInput) (any, error) {
		img, err := m.InviteQR(in.ID)
		return map[string]string{"image": img}, err
	})
	mux.HandleFunc("GET /api/home", func(w http.ResponseWriter, r *http.Request) { reply(w, m.Home(), nil) })
	post(mux, "home/set", func(r *http.Request, in struct{ Home *config.Home }) (any, error) {
		var was *config.Home
		err := m.Update(func(c *config.Config) error { was, c.Home = c.Home, in.Home; return nil })
		return map[string]*config.Home{"was": was}, err
	})
	post(mux, "visits/set", func(r *http.Request, in engine.VisitsInput) (any, error) { return nil, m.SetVisits(r.Context(), in) })
	post(mux, "visits/off", func(r *http.Request, in struct{}) (any, error) { return nil, m.EndVisits() })
	post(mux, "visits/clear", func(r *http.Request, in struct{ MAC string }) (any, error) { return nil, m.ClearVisits(in.MAC) })
	post(mux, "visits/list", func(r *http.Request, in struct{ MAC, Day string }) (any, error) { return m.Visits(in.MAC, in.Day), nil })
	post(mux, "visits/qr", func(r *http.Request, in struct{}) (any, error) {
		img, err := m.VisitsQR()
		return map[string]string{"image": img}, err
	})
	post(mux, "home/free", func(r *http.Request, in idInput) (any, error) { m.FreeHome(in.Enabled); return nil, nil })
	post(mux, "program/save", func(r *http.Request, in config.Program) (any, error) {
		if in.ID == "" {
			in.ID = config.NewID()
			return idInput{ID: in.ID}, m.Update(func(c *config.Config) error {
				c.Programs = append(c.Programs, in)
				return nil
			})
		}
		return idInput{ID: in.ID}, m.Update(func(c *config.Config) (err error) {
			c.Programs, err = upsert(c.Programs, in, func(p *config.Program) *string { return &p.ID })
			return err
		})
	})
	post(mux, "program/remove", func(r *http.Request, in idInput) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			c.Programs = slices.DeleteFunc(c.Programs, func(p config.Program) bool { return p.ID == in.ID })
			return nil
		})
	})
	post(mux, "device/save", func(r *http.Request, in config.Device) (any, error) {
		return nil, m.Update(func(c *config.Config) (err error) {
			c.Devices, err = upsert(c.Devices, in, func(d *config.Device) *string { return &d.ID })
			return err
		})
	})
	post(mux, "watch/save", func(r *http.Request, in config.Watch) (any, error) {
		return nil, m.Update(func(c *config.Config) (err error) {
			c.Watches, err = upsert(c.Watches, in, func(w *config.Watch) *string { return &w.ID })
			return err
		})
	})
	post(mux, "watch/remove", func(r *http.Request, in idInput) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			c.Watches = slices.DeleteFunc(c.Watches, func(w config.Watch) bool { return w.ID == in.ID })
			return nil
		})
	})
	post(mux, "watch/check", func(r *http.Request, in idInput) (any, error) {
		m.WatchNow(in.ID)
		return nil, nil
	})
	post(mux, "device/remove", func(r *http.Request, in idInput) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			c.Devices = slices.DeleteFunc(c.Devices, func(d config.Device) bool { return d.ID == in.ID })
			return nil
		})
	})
	post(mux, "pin", func(r *http.Request, in struct {
		config.Pin
		On bool
	}) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			c.Pins = slices.DeleteFunc(c.Pins, func(p config.Pin) bool { return p.Net == in.Net && p.Host == in.Host })
			if in.On {
				c.Pins = append(c.Pins, in.Pin)
			}
			return nil
		})
	})
	// The body is the file itself.
	mux.HandleFunc("POST /api/file/send", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		reply(w, nil, m.SendFile(r.Context(), q.Get("net"), q.Get("host"), q.Get("name"), r.ContentLength, r.Body))
	})
	mux.HandleFunc("POST /api/file/link", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		expires, err := time.Parse(time.RFC3339, q.Get("expires"))
		if err != nil {
			reply(w, nil, err)
			return
		}
		id, err := m.ShareFile(config.Invite{Name: q.Get("name"), Via: q.Get("via"), Once: q.Get("once") == "true", Expires: expires}, r.ContentLength, r.Body)
		reply(w, idInput{ID: id}, err)
	})
	post(mux, "file/forget", func(r *http.Request, in idInput) (any, error) { return nil, m.ForgetFile(in.ID) })
	mux.HandleFunc("GET /api/report", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]string{"text": m.Report()}, nil)
	})
	mux.HandleFunc("GET /api/notices", func(w http.ResponseWriter, r *http.Request) {
		l, err := notices.Here()
		reply(w, l, err)
	})
	post(mux, "recovery/seen", func(r *http.Request, in struct{}) (any, error) {
		m.RecoverySeen()
		return nil, nil
	})
	post(mux, "news/seen", func(r *http.Request, in struct{}) (any, error) { return nil, m.NewsSeen() })
	post(mux, "device/seek", func(r *http.Request, in struct {
		IP string `json:"ip"`
	}) (any, error) {
		return m.SeekNearby(r.Context(), in.IP)
	})
	post(mux, "device/look", func(r *http.Request, in struct{}) (any, error) {
		m.LookNearby(r.Context())
		return nil, nil
	})
	routers(mux, m)
	post(mux, "network/forget", func(r *http.Request, in idInput) (any, error) {
		return nil, m.ForgetNetwork(in.ID)
	})
	post(mux, "conflict/ignore", func(r *http.Request, in idInput) (any, error) {
		return nil, m.IgnoreConflict(in.ID, in.Enabled)
	})
	post(mux, "reserve/save", func(r *http.Request, in config.Reserve) (any, error) {
		return nil, m.Update(func(c *config.Config) (err error) {
			c.Reserves, err = upsert(c.Reserves, in, func(v *config.Reserve) *string { return &v.ID })
			return err
		})
	})
	post(mux, "reserve/remove", func(r *http.Request, in idInput) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			c.Reserves = slices.DeleteFunc(c.Reserves, func(v config.Reserve) bool { return v.ID == in.ID })
			return nil
		})
	})
	post(mux, "check", func(r *http.Request, in struct{ Kind, ID string }) (any, error) {
		return m.Check(r.Context(), in.Kind, in.ID)
	})
	post(mux, "check/all", func(r *http.Request, in struct{}) (any, error) {
		return m.CheckAll(r.Context()), nil
	})
	post(mux, "check/device", func(r *http.Request, in Session) (any, error) {
		return m.CheckDevice(r.Context(), in.Profile, in.Host, in.Port), nil
	})
	post(mux, "why", func(r *http.Request, in struct{ Address, Net string }) (any, error) {
		return m.Why(r.Context(), in.Address, in.Net)
	})
	post(mux, "bridge/log", func(r *http.Request, in idInput) (any, error) {
		return m.BridgeLog(in.ID), nil
	})
	post(mux, "session", func(r *http.Request, in Session) (any, error) {
		addr, err := m.OpenSession(in.Profile, in.Host, in.Port)
		if err != nil {
			return nil, err
		}
		if in.User != "" {
			err = m.Update(func(c *config.Config) error {
				c.Users[in.Profile+"/"+in.Host] = in.User
				return nil
			})
		}
		return map[string]string{"addr": addr}, err
	})

	post(mux, "mode/save", func(r *http.Request, in config.Mode) (any, error) {
		return nil, m.Update(func(c *config.Config) (err error) {
			c.Modes, err = upsert(c.Modes, in, func(v *config.Mode) *string { return &v.ID })
			return err
		})
	})
	post(mux, "mode/remove", func(r *http.Request, in idInput) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			c.Modes = slices.DeleteFunc(c.Modes, func(v config.Mode) bool { return v.ID == in.ID })
			return nil
		})
	})
	post(mux, "mode/apply", func(r *http.Request, in idInput) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			for _, v := range c.Modes {
				if v.ID == in.ID {
					c.Apply(v)
					return nil
				}
			}
			return errNotFound
		})
	})

	// A backup holds the settings, but no identity: two computers must not
	// share one.
	mux.HandleFunc("GET /api/backup", func(w http.ResponseWriter, r *http.Request) {
		c := m.Config()
		c.Invites = []config.Invite{} // they are for this computer and soon over
		reply(w, backup{backupFormat, c}, nil)
	})
	post(mux, "backup/import", func(r *http.Request, in struct {
		Text string
		// Open turns on at once what lets others in.
		Open bool
	}) (any, error) {
		b := backup{Config: config.Default()}
		if err := json.Unmarshal([]byte(in.Text), &b); err != nil || b.Format != backupFormat {
			return nil, &config.Error{Code: "bad_backup"}
		}
		return nil, m.Update(func(c *config.Config) error {
			c.Merge(b.Config, in.Open)
			return nil
		})
	})
	post(mux, "allapps", func(r *http.Request, in struct{ Enabled, Remove bool }) (any, error) {
		return nil, m.SetAllApps(in.Enabled, in.Remove)
	})
	post(mux, "settings", func(r *http.Request, in config.Settings) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			// These are not for the UI to change here.
			in.VirtualNet, in.PoolNet, in.AllApps = c.Settings.VirtualNet, c.Settings.PoolNet, c.Settings.AllApps
			c.Settings = in
			return nil
		})
	})
	computers(mux, m)
	return mux
}

// TokenHeader carries the token of RequireToken.
const TokenHeader = "Network-Mesh-Token"

// Authorize adds the token to a request. Versions up to 0.14.0, which may still
// be serving, look for it in a cookie.
func Authorize(r *http.Request, token string) {
	r.Header.Set(TokenHeader, token)
	r.AddCookie(&http.Cookie{Name: "tsmany_token", Value: token})
}

// RequireToken protects a handler that listens on localhost. Other programs
// and web pages can reach that port too, so requests to the API need the token
// and must name a loopback host, which stops DNS rebinding. The pages
// themselves are the same for everybody. They take the token from the address,
// from the part after # that a browser does not send, and put it into a header:
// a cookie would also go to the servers on all other ports of localhost.
func RequireToken(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if ip := net.ParseIP(strings.Trim(host, "[]")); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(path.Clean("/"+r.URL.Path)+"/", "/api/") {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get(TokenHeader)), []byte(token)) != 1 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				json.NewEncoder(w).Encode(map[string]string{"code": "no_token", "error": "the token is missing or wrong, see network-mesh url"})
				return
			}
			if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}
