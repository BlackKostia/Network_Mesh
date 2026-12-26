package router

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// keenetic uses RCI, the commands of the router's own line as JSON.
type keenetic struct {
	w     *web
	model string
}

func detectKeenetic(ctx context.Context, w *web, _ Login) bool {
	a, err := w.do(ctx, "GET", "/auth", nil)
	return err == nil && a.header.Get("X-NDM-Realm") != ""
}

func openKeenetic(ctx context.Context, w *web, l *Login) (Router, error) {
	a, err := w.do(ctx, "GET", "/auth", nil)
	if err != nil {
		return nil, err
	}
	if a.status == http.StatusUnauthorized {
		h := md5.Sum([]byte(l.User + ":" + a.header.Get("X-NDM-Realm") + ":" + l.Password))
		b, _ := json.Marshal(map[string]string{"login": l.User, "password": sha256Hex(a.header.Get("X-NDM-Challenge") + hex.EncodeToString(h[:]))})
		if a, err = w.do(ctx, "POST", "/auth", b, "Content-Type", jsonType); err != nil {
			return nil, err
		}
		if a.status == http.StatusUnauthorized || a.status == http.StatusForbidden {
			return nil, ErrPassword
		}
	}
	if a.status != http.StatusOK {
		return nil, odd("sign in")
	}
	r := &keenetic{w: w}
	var v struct {
		Model  string `json:"model"`
		Vendor string `json:"vendor"`
	}
	if err := r.get(ctx, "show/version", &v); err != nil {
		return nil, err
	}
	r.model = named(strings.TrimSpace(v.Vendor+" "+v.Model), v.Model)
	return r, nil
}

func (r *keenetic) get(ctx context.Context, path string, out any) error {
	a, err := r.w.do(ctx, "GET", "/rci/"+path, nil)
	if err != nil {
		return err
	}
	if a.status != http.StatusOK {
		return odd(path)
	}
	return a.json(out)
}

// run gives commands. The router answers 200 even if one failed.
func (r *keenetic) run(ctx context.Context, commands ...any) error {
	b, _ := json.Marshal(commands)
	a, err := r.w.do(ctx, "POST", "/rci/", b, "Content-Type", jsonType)
	if err != nil {
		return err
	}
	var v any
	if a.status != http.StatusOK || a.json(&v) != nil || refused(v) {
		return odd("a command")
	}
	return nil
}

func refused(v any) bool {
	switch v := v.(type) {
	case []any:
		for _, x := range v {
			if refused(x) {
				return true
			}
		}
	case map[string]any:
		if v["status"] == "error" {
			return true
		}
		for _, x := range v {
			if refused(x) {
				return true
			}
		}
	}
	return false
}

func (r *keenetic) Model() string { return r.model }
func (r *keenetic) Close()        { r.w.close() }

type obj = map[string]any

type keeneticHost struct {
	MAC        string `json:"mac"`
	IP         string `json:"ip"`
	Hostname   string `json:"hostname"`
	Name       string `json:"name"`
	Registered bool   `json:"registered"`
	Access     string `json:"access"`
	Active     bool   `json:"active"`
}

func (r *keenetic) hosts(ctx context.Context) ([]keeneticHost, error) {
	var v struct {
		Host []keeneticHost `json:"host"`
	}
	return v.Host, r.get(ctx, "show/ip/hotspot", &v)
}

func (r *keenetic) Clients(ctx context.Context) ([]Client, error) {
	hosts, err := r.hosts(ctx)
	if err != nil {
		return nil, err
	}
	var out []Client
	for _, h := range hosts {
		if mac := MAC(h.MAC); mac != "" {
			out = append(out, Client{MAC: mac, IP: validIP(h.IP), Name: named(h.Name, h.Hostname), Online: h.Active, Blocked: h.Access == "deny"})
		}
	}
	return out, nil
}

func (r *keenetic) Block(ctx context.Context, c Client, _ time.Time) (string, error) {
	hosts, err := r.hosts(ctx)
	if err != nil {
		return "", err
	}
	for _, h := range hosts {
		if MAC(h.MAC) != c.MAC {
			continue
		}
		var all []any
		if !h.Registered { // only such a device can have a rule
			all = append(all, obj{"known": obj{"host": obj{"name": named(c.Name, h.Hostname, c.MAC), "mac": c.MAC}}})
		}
		return "", r.run(ctx, append(all, obj{"ip": obj{"hotspot": obj{"host": obj{"mac": c.MAC, "deny": true}}}}, obj{"system": obj{"configuration": obj{"save": true}}})...)
	}
	return "", ErrUnknown
}

func (r *keenetic) Unblock(ctx context.Context, c Client, _ string) error {
	return r.run(ctx, obj{"ip": obj{"hotspot": obj{"host": obj{"mac": c.MAC, "permit": true}}}}, obj{"system": obj{"configuration": obj{"save": true}}})
}
