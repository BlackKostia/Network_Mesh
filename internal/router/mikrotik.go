package router

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// mikrotik uses the REST API of RouterOS 7. A device is cut off by a rule in
// the firewall, and a task of the router's scheduler removes the rule in time.
type mikrotik struct {
	w     *web
	auth  string
	model string
}

func detectMikroTik(ctx context.Context, w *web, _ Login) bool {
	for _, base := range []string{"http://", "https://"} {
		a, err := w.do(ctx, "GET", base+w.host+"/rest/system/resource", nil)
		if err == nil && a.status == http.StatusUnauthorized {
			return true
		}
		if a, err = w.do(ctx, "GET", base+w.host+"/", nil); err == nil && strings.Contains(string(a.body), "RouterOS") {
			return true
		}
	}
	return false
}

func openMikroTik(ctx context.Context, w *web, l *Login) (Router, error) {
	r := &mikrotik{w: w, auth: "Basic " + base64.StdEncoding.EncodeToString([]byte(l.User+":"+l.Password))}
	var v struct {
		Board string `json:"board-name"`
	}
	// HTTPS works only on routers that have a certificate.
	w.prefer(ctx, func(base string) bool {
		a, err := w.do(ctx, "GET", base+"/rest/system/resource", nil)
		return err == nil && a.status == http.StatusUnauthorized
	}, "https://"+w.host)
	err := r.call(ctx, "GET", "system/resource", nil, &v)
	if e, ok := err.(*Error); ok && e.Code == "rt_answer" {
		return nil, &Error{Code: "rt_mikrotik"} // RouterOS 6, or the service is off
	}
	if err != nil {
		return nil, err
	}
	r.model = "MikroTik " + v.Board
	return r, nil
}

func (r *mikrotik) call(ctx context.Context, method, path string, in, out any) error {
	var b []byte
	if in != nil {
		b, _ = json.Marshal(in)
	}
	a, err := r.w.do(ctx, method, "/rest/"+path, b, "Content-Type", jsonType, "Authorization", r.auth)
	if err != nil {
		return err
	}
	switch {
	case a.status == http.StatusUnauthorized:
		return ErrPassword
	case a.status >= 300:
		var v struct {
			Detail string `json:"detail"`
		}
		a.json(&v)
		return odd(named(v.Detail, path))
	case out == nil:
		return nil
	}
	return a.json(out)
}

func (r *mikrotik) Model() string { return r.model }
func (r *mikrotik) Close()        { r.w.close() }

func mark(mac string) string { return "network-mesh " + mac }

type tikRule struct {
	ID      string `json:".id"`
	MAC     string `json:"src-mac-address"`
	Comment string `json:"comment"`
	Off     string `json:"disabled"`
	Dynamic string `json:"dynamic"`
}

// rules reads the firewall for IPv4 ("ip") or IPv6 ("ipv6").
func (r *mikrotik) rules(ctx context.Context, family string) (out []tikRule, err error) {
	return out, r.call(ctx, "GET", family+"/firewall/filter", nil, &out)
}

func (r *mikrotik) Clients(ctx context.Context) ([]Client, error) {
	var leases []struct {
		MAC     string `json:"mac-address"`
		IP      string `json:"address"`
		Name    string `json:"host-name"`
		Comment string `json:"comment"`
		Status  string `json:"status"`
	}
	if err := r.call(ctx, "GET", "ip/dhcp-server/lease", nil, &leases); err != nil {
		return nil, err
	}
	rules, err := r.rules(ctx, "ip")
	if err != nil {
		return nil, err
	}
	blocked := map[string]bool{}
	for _, x := range rules {
		if mac := MAC(x.MAC); mac != "" && x.Comment == mark(mac) && x.Off != "true" {
			blocked[mac] = true
		}
	}
	var out []Client
	for _, l := range leases {
		mac := MAC(l.MAC)
		if _, ok := find(out, mac); mac == "" || ok {
			continue
		}
		out = append(out, Client{MAC: mac, IP: validIP(l.IP), Name: named(l.Comment, l.Name), Online: l.Status == "bound", Blocked: blocked[mac]})
	}
	return out, nil
}

func (r *mikrotik) Block(ctx context.Context, c Client, until time.Time) (string, error) {
	// The new time replaces the old one.
	if err := r.clearTask(ctx, c.MAC); err != nil {
		return "", err
	}
	for _, family := range []string{"ip", "ipv6"} {
		rules, err := r.rules(ctx, family)
		if err != nil {
			if family == "ipv6" { // it can be off
				continue
			}
			return "", err
		}
		first, have := "", false
		for _, x := range rules {
			have = have || x.Comment == mark(c.MAC)
			if first == "" && x.Dynamic != "true" {
				first = x.ID
			}
		}
		if have {
			continue
		}
		rule := obj{"chain": "forward", "action": "drop", "src-mac-address": strings.ToUpper(c.MAC), "comment": mark(c.MAC)}
		if first != "" {
			rule["place-before"] = first // or an earlier rule would let it through
		}
		if err := r.call(ctx, "PUT", family+"/firewall/filter", rule, nil); err != nil {
			return "", err
		}
	}
	r.hangUp(ctx, c)
	if !until.IsZero() {
		return "", r.setTask(ctx, c.MAC, time.Until(until))
	}
	return "", nil
}

// hangUp ends the connections that are open, because fast ones no longer go
// through the firewall ("FastTrack", for IPv6 since RouterOS 7.18). The
// manual asks for this order: first the rule that drops, then the removal.
func (r *mikrotik) hangUp(ctx context.Context, c Client) {
	v4, v6 := []string{c.IP}, []string{}
	var near []struct {
		IP  string `json:"address"`
		MAC string `json:"mac-address"`
	}
	r.call(ctx, "GET", "ipv6/neighbor", nil, &near) // fails if IPv6 is off
	for _, n := range near {
		if MAC(n.MAC) == c.MAC {
			v6 = append(v6, n.IP)
		}
	}
	for family, ips := range map[string][]string{"ip": v4, "ipv6": v6} {
		ips = slices.DeleteFunc(ips, func(ip string) bool { return ip == "" })
		if len(ips) == 0 {
			continue
		}
		var list []struct {
			ID  string `json:".id"`
			Src string `json:"src-address"`
		}
		r.call(ctx, "GET", family+"/firewall/connection?.proplist="+url.QueryEscape(".id,src-address"), nil, &list)
		for _, x := range list {
			host := x.Src
			if a, err := netip.ParseAddrPort(x.Src); err == nil { // older ones write the port too
				host = a.Addr().String()
			}
			if slices.Contains(ips, host) {
				r.call(ctx, "DELETE", family+"/firewall/connection/"+url.PathEscape(x.ID), nil, nil)
			}
		}
	}
}

// setTask makes the router end the pause by its own clock, which can differ
// from ours.
func (r *mikrotik) setTask(ctx context.Context, mac string, in time.Duration) error {
	var c struct {
		Date string `json:"date"`
		Time string `json:"time"`
	}
	if err := r.call(ctx, "GET", "system/clock", nil, &c); err != nil {
		return err
	}
	layout := "2006-01-02"
	now, err := time.Parse(layout+" 15:04:05", c.Date+" "+c.Time)
	if err != nil { // before RouterOS 7.10, such as dec/26/2025
		layout = "Jan/02/2006"
		if now, err = time.Parse(layout+" 15:04:05", c.Date+" "+c.Time); err != nil {
			return odd("clock")
		}
	}
	at := now.Add(max(in, time.Minute))
	find := `[find comment="` + mark(mac) + `"]`
	return r.call(ctx, "PUT", "system/scheduler", obj{
		"name": mark(mac), "start-date": strings.ToLower(at.Format(layout)), "start-time": at.Format("15:04:05"), "interval": "1m",
		"on-event": `/ip firewall filter remove ` + find + `; :do {/ipv6 firewall filter remove ` + find + `} on-error={}; /system scheduler remove [find name="` + mark(mac) + `"]`,
	}, nil)
}

func (r *mikrotik) clearTask(ctx context.Context, mac string) error {
	var list []struct {
		ID   string `json:".id"`
		Name string `json:"name"`
	}
	if err := r.call(ctx, "GET", "system/scheduler", nil, &list); err != nil {
		return err
	}
	for _, x := range list {
		if x.Name == mark(mac) {
			if err := r.call(ctx, "DELETE", "system/scheduler/"+url.PathEscape(x.ID), nil, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *mikrotik) Unblock(ctx context.Context, c Client, _ string) error {
	for _, family := range []string{"ip", "ipv6"} {
		rules, err := r.rules(ctx, family)
		if err != nil && family == "ip" {
			return err
		}
		for _, x := range rules {
			if x.Comment == mark(c.MAC) {
				if err := r.call(ctx, "DELETE", family+"/firewall/filter/"+url.PathEscape(x.ID), nil, nil); err != nil {
					return err
				}
			}
		}
	}
	return r.clearTask(ctx, c.MAC)
}

func port(host, usual string) string {
	if i := strings.LastIndexByte(host, ':'); i > 0 {
		if _, err := strconv.ParseUint(host[i+1:], 10, 16); err == nil {
			return host
		}
	}
	return host + ":" + usual
}
