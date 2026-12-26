package router

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// unifi is a router of Ubiquiti with UniFi OS: Dream Machine, Dream Router,
// Cloud Gateway, UniFi Express. The requests follow the Python library aiounifi
// by Robert Svensson (MIT). Blocking a device keeps it out of the whole network.
type unifi struct {
	w     *web
	csrf  string
	model string
}

const unifiSite = "/proxy/network/api/s/default"

func isUniFi(a *answer, err error) bool {
	return err == nil && a.status == http.StatusOK && strings.Contains(strings.ToLower(string(a.body)), "unifi")
}

func detectUniFi(ctx context.Context, w *web, _ Login) bool {
	return isUniFi(w.do(ctx, "GET", "/", nil))
}

func openUniFi(ctx context.Context, w *web, l *Login) (Router, error) {
	r := &unifi{w: w, model: "UniFi"}
	// It always has HTTPS, so the password never goes without it.
	w.prefer(ctx, func(base string) bool { return isUniFi(w.do(ctx, "GET", base+"/", nil)) }, "https://"+w.host)
	if !strings.HasPrefix(w.base, "https://") {
		return nil, &Error{Code: "rt_silent"}
	}
	w.secure = true
	a, err := r.send(ctx, "POST", "/api/auth/login", map[string]any{"username": l.User, "password": l.Password, "rememberMe": false})
	if err != nil {
		return nil, err
	}
	switch a.status {
	case http.StatusOK:
	case 499:
		return nil, &Error{Code: "rt_two_factor"}
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
		return nil, ErrPassword
	default:
		return nil, odd("status " + strconv.Itoa(a.status))
	}
	if a, err := r.send(ctx, "GET", "/api/system", nil); err == nil && a.status == http.StatusOK {
		var v struct {
			Hardware struct {
				Name string `json:"shortname"`
			} `json:"hardware"`
		}
		if a.json(&v) == nil && v.Hardware.Name != "" {
			r.model = "UniFi " + short(v.Hardware.Name)
		}
	}
	return r, nil
}

func (r *unifi) send(ctx context.Context, method, path string, body any) (*answer, error) {
	var b []byte
	h := []string{"X-CSRF-Token", r.csrf}
	if body != nil {
		b, _ = json.Marshal(body)
		h = append(h, "Content-Type", jsonType)
	}
	a, err := r.w.do(ctx, method, path, b, h...)
	if err != nil {
		return nil, err
	}
	for _, n := range []string{"X-CSRF-Token", "X-Updated-CSRF-Token"} {
		if v := a.header.Get(n); v != "" {
			r.csrf = v
		}
	}
	return a, nil
}

type unifiClient struct {
	MAC      string `json:"mac"`
	IP       string `json:"ip"`
	LastIP   string `json:"last_ip"`
	Name     string `json:"name"`
	Hostname string `json:"hostname"`
	Blocked  bool   `json:"blocked"`
}

func (r *unifi) call(ctx context.Context, method, path string, body any) ([]unifiClient, error) {
	a, err := r.send(ctx, method, unifiSite+path, body)
	if err != nil {
		return nil, err
	}
	switch a.status {
	case http.StatusOK:
	case http.StatusForbidden: // an account that may only look
		return nil, &Error{Code: "rt_no_block"}
	default:
		return nil, odd("status " + strconv.Itoa(a.status))
	}
	var v struct {
		Meta struct {
			RC string `json:"rc"`
		} `json:"meta"`
		Data []unifiClient `json:"data"`
	}
	if err := a.json(&v); err != nil {
		return nil, err
	}
	if v.Meta.RC != "ok" {
		return nil, odd("not ok")
	}
	return v.Data, nil
}

func (r *unifi) Model() string { return r.model }

func (r *unifi) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r.send(ctx, "POST", "/api/auth/logout", map[string]any{})
	r.w.close()
}

func (r *unifi) Clients(ctx context.Context) ([]Client, error) {
	known, err := r.call(ctx, "GET", "/rest/user", nil)
	if err != nil {
		return nil, err
	}
	here, err := r.call(ctx, "GET", "/stat/sta", nil)
	if err != nil {
		return nil, err
	}
	blocked := map[string]bool{}
	for _, c := range known {
		blocked[MAC(c.MAC)] = c.Blocked
	}
	var out []Client
	add := func(c unifiClient, ip string, online bool) {
		mac := MAC(c.MAC)
		if _, ok := find(out, mac); mac != "" && !ok {
			out = append(out, Client{MAC: mac, IP: validIP(ip), Name: named(c.Name, c.Hostname), Online: online, Blocked: blocked[mac]})
		}
	}
	for _, c := range here {
		add(c, c.IP, true)
	}
	for _, c := range known { // everybody who was ever here, so only the blocked ones
		if c.Blocked {
			add(c, c.LastIP, false)
		}
	}
	return out, nil
}

func (r *unifi) set(ctx context.Context, cmd, mac string, want bool) error {
	if _, err := r.call(ctx, "POST", "/cmd/stamgr", map[string]string{"cmd": cmd, "mac": mac}); err != nil {
		return err
	}
	known, err := r.call(ctx, "GET", "/rest/user", nil)
	if err != nil {
		return err
	}
	is := false
	for _, c := range known {
		is = is || MAC(c.MAC) == mac && c.Blocked
	}
	if is != want {
		return ErrIgnored
	}
	return nil
}

func (r *unifi) Block(ctx context.Context, c Client, _ time.Time) (string, error) {
	return "", r.set(ctx, "block-sta", c.MAC, true)
}

func (r *unifi) Unblock(ctx context.Context, c Client, _ string) error {
	return r.set(ctx, "unblock-sta", c.MAC, false)
}
