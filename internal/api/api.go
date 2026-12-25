// Package api is the JSON interface between the UI and the engine. The desktop
// window calls it in-process; "serve" mode exposes it on localhost behind a
// token.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"tailscale-many/internal/config"
	"tailscale-many/internal/engine"
)

// Info says what the surrounding application can do.
type Info struct {
	Window   bool `json:"window"`   // the UI is in a desktop window
	Tray     bool `json:"tray"`     // the desktop shows a tray icon
	CanServ  bool `json:"canServe"` // the system can run the program as a service
	Login    bool `json:"login"`    // starts at login
	Service  bool `json:"service"`  // installed as a service
	CanProxy bool `json:"canProxy"` // the program can change the system's proxy settings
	Browser  bool `json:"browser"`  // browsers get the proxy from the system
}

// Host is what the surrounding application does for the UI. Only Quit is
// always there; the rest is nil if the UI is in a browser.
type Host struct {
	Quit       func()
	OpenURL    func(string)
	Info       func() Info
	SetLogin   func(bool) error
	SetService func(bool) error
	SetBrowser func(bool) error
	Permit     func() error // asks for the administrator's password and sets up the network
}

type profileInput struct {
	config.Profile
	AuthKey string `json:"authKey"`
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
	post(mux, "host/browser", set(host.SetBrowser))
	post(mux, "host/permit", func(r *http.Request, in struct{}) (any, error) {
		if host.Permit == nil {
			return nil, errNotFound
		}
		return nil, host.Permit()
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
	post(mux, "site/check", func(r *http.Request, in idInput) (any, error) {
		return m.CheckSite(r.Context(), in.ID)
	})
	post(mux, "settings", func(r *http.Request, in config.Settings) (any, error) {
		return nil, m.Update(func(c *config.Config) error {
			in.VirtualNet = c.Settings.VirtualNet // not for the UI to change
			c.Settings = in
			return nil
		})
	})
	return mux
}

// CookieName is the cookie that carries the token of RequireToken.
const CookieName = "tsmany_token"

// RequireToken protects a handler that listens on localhost. Other programs
// and web pages can reach that port too, so requests need the token and must
// name a loopback host, which stops DNS rebinding.
func RequireToken(token string, next http.Handler) http.Handler {
	ok := func(s string) bool { return subtle.ConstantTimeCompare([]byte(s), []byte(token)) == 1 }
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if ip := net.ParseIP(strings.Trim(host, "[]")); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/" && ok(r.URL.Query().Get("token")) {
			http.SetCookie(w, &http.Cookie{
				Name: CookieName, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
			})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		if c, err := r.Cookie(CookieName); err != nil || !ok(c.Value) {
			http.Error(w, "Open the address with the token that the program printed.", http.StatusUnauthorized)
			return
		}
		// Every other localhost port is the same site to a browser, so the
		// cookie alone does not prove that our own page made the request.
		if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
