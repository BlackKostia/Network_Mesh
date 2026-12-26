package router

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// linksys is a router of Linksys with JNAP: Velop and the "Smart Wi-Fi" models
// (EA, WRT AC, MR). The requests were written after
// what the Python library pyvelop by uvjim sends. A device is cut off by a rule of the parental control that
// leaves it no hour of the week.
type linksys struct {
	w     *web
	auth  string
	model string
}

const jnap = "http://linksys.com/jnap/"

func detectLinksys(ctx context.Context, w *web, _ Login) bool {
	_, err := (&linksys{w: w}).info(ctx, "")
	return err == nil
}

// info needs no password.
func (r *linksys) info(ctx context.Context, base string) (string, error) {
	var v struct {
		Maker string `json:"manufacturer"`
		Model string `json:"modelNumber"`
	}
	if err := r.ask(ctx, base, "core/GetDeviceInfo", struct{}{}, &v); err != nil {
		return "", err
	}
	if v.Model == "" {
		return "", odd("no model")
	}
	return "Linksys " + short(v.Model), nil
}

func openLinksys(ctx context.Context, w *web, l *Login) (Router, error) {
	r := &linksys{w: w}
	w.prefer(ctx, func(base string) bool { _, err := r.info(ctx, base); return err == nil }, "https://"+w.host)
	var err error
	if r.model, err = r.info(ctx, ""); err != nil {
		return nil, err
	}
	r.auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(l.User+":"+l.Password))
	if _, err := r.rules(ctx); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *linksys) ask(ctx context.Context, base, action string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return odd("a bad request")
	}
	h := []string{"X-JNAP-Action", jnap + action, "Content-Type", jsonType}
	if r.auth != "" {
		h = append(h, "X-JNAP-Authorization", r.auth)
	}
	a, err := r.w.do(ctx, "POST", base+"/JNAP/", b, h...)
	if err != nil {
		return err
	}
	if a.status != http.StatusOK {
		return odd("status " + strconv.Itoa(a.status))
	}
	var v struct {
		Result string          `json:"result"`
		Output json.RawMessage `json:"output"`
	}
	if err := a.json(&v); err != nil {
		return err
	}
	switch v.Result {
	case "OK":
	case "_ErrorUnauthorized", "_ErrorInvalidAdminPassword", "ErrorInvalidAdminPassword", "ErrorAdminAccountLocked":
		return ErrPassword
	case "_ErrorUnknownAction":
		return &Error{Code: "rt_no_block"}
	default:
		return odd("an error of JNAP")
	}
	if out != nil && json.Unmarshal(v.Output, out) != nil {
		return odd("no JSON")
	}
	return nil
}

type linksysRules struct {
	On    bool              `json:"isParentalControlEnabled"`
	Rules []json.RawMessage `json:"rules"`
}

type linksysRule struct {
	Blocked     []string          `json:"blockedURLs"`
	Description string            `json:"description"`
	On          bool              `json:"isEnabled"`
	MACs        []string          `json:"macAddresses"`
	Hours       map[string]string `json:"wanSchedule"` // 48 half hours a day, 1 is allowed
}

func (r *linksys) rules(ctx context.Context) (v linksysRules, err error) {
	return v, r.ask(ctx, "", "parentalcontrol/GetParentalControlSettings", struct{}{}, &v)
}

// The description of our rules. The second one also remembers that the control
// was off before, so that the last pause to end turns it off again.
const linksysMark, linksysWasOff = "Network_Mesh", "Network_Mesh (off)"

func (v linksysRules) wasOff() bool {
	return slices.ContainsFunc(v.Rules, func(raw json.RawMessage) bool {
		var x linksysRule
		return json.Unmarshal(raw, &x) == nil && x.Description == linksysWasOff
	})
}

func linksysNever() map[string]string {
	h := map[string]string{}
	for d := time.Sunday; d <= time.Saturday; d++ {
		h[strings.ToLower(d.String())] = strings.Repeat("0", 48)
	}
	return h
}

// of finds the rule for a device: its place, or -1.
func (v linksysRules) of(mac string) (int, linksysRule, error) {
	for i, raw := range v.Rules {
		var x linksysRule
		if json.Unmarshal(raw, &x) != nil {
			return -1, x, odd("a bad rule")
		}
		if slices.ContainsFunc(x.MACs, func(m string) bool { return MAC(m) == mac }) {
			return i, x, nil
		}
	}
	return -1, linksysRule{}, nil
}

func (v linksysRules) blocked(mac string) bool {
	i, x, err := v.of(mac)
	if err != nil || i < 0 || !v.On || !x.On || len(x.Hours) != 7 {
		return false
	}
	for _, h := range x.Hours {
		if h == "" || strings.Trim(h, "0") != "" {
			return false
		}
	}
	return true
}

func (r *linksys) save(ctx context.Context, v linksysRules) error {
	if v.Rules == nil {
		v.Rules = []json.RawMessage{}
	}
	return r.ask(ctx, "", "parentalcontrol/SetParentalControlSettings", v, nil)
}

func (r *linksys) Model() string { return r.model }
func (r *linksys) Close()        { r.w.close() } // it has no session

func (r *linksys) Clients(ctx context.Context) ([]Client, error) {
	v, err := r.rules(ctx)
	if err != nil {
		return nil, err
	}
	var list struct {
		Devices []struct {
			Name  string  `json:"friendlyName"`
			Node  *string `json:"nodeType"` // of the router and its satellites
			Known []struct {
				MAC string `json:"macAddress"`
			} `json:"knownInterfaces"`
			Now []struct {
				MAC string `json:"macAddress"`
				IP  string `json:"ipAddress"`
			} `json:"connections"`
			Properties []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"properties"`
		} `json:"devices"`
	}
	if err := r.ask(ctx, "", "devicelist/GetDevices", map[string]int{"sinceRevision": 0}, &list); err != nil {
		return nil, err
	}
	var out []Client
	for _, d := range list.Devices {
		if d.Node != nil {
			continue
		}
		own := ""
		for _, p := range d.Properties {
			if p.Name == "userDeviceName" {
				own = p.Value
			}
		}
		add := func(m, ip string, online bool) {
			mac := MAC(m)
			if _, ok := find(out, mac); mac != "" && !ok {
				out = append(out, Client{MAC: mac, IP: validIP(ip), Name: named(own, d.Name), Online: online, Blocked: v.blocked(mac)})
			}
		}
		for _, c := range d.Now {
			add(c.MAC, c.IP, true)
		}
		for _, k := range d.Known {
			add(k.MAC, "", false)
		}
	}
	return out, nil
}

// Block returns the rule that the device had.
func (r *linksys) Block(ctx context.Context, c Client, _ time.Time) (string, error) {
	v, err := r.rules(ctx)
	if err != nil || v.blocked(c.MAC) {
		return "", err
	}
	i, old, err := v.of(c.MAC)
	if err != nil {
		return "", err
	}
	if i >= 0 && len(old.MACs) > 1 {
		return "", ErrRules // the others in the rule would lose their internet too
	}
	if !v.On { // turning the control on must not wake other rules
		for j, raw := range v.Rules {
			var x linksysRule
			if json.Unmarshal(raw, &x) != nil || x.On && j != i {
				return "", ErrRules
			}
		}
	}
	mark := linksysMark
	if !v.On || v.wasOff() {
		mark = linksysWasOff
	}
	undo, x := "", linksysRule{Blocked: []string{}, Description: mark, On: true, MACs: []string{strings.ToUpper(c.MAC)}, Hours: linksysNever()}
	if i >= 0 {
		undo = string(v.Rules[i])
		if old.Blocked != nil {
			x.Blocked = old.Blocked
		}
		v.Rules = slices.Delete(v.Rules, i, i+1)
	}
	raw, _ := json.Marshal(x)
	v.On, v.Rules = true, append(v.Rules, raw)
	if err := r.save(ctx, v); err != nil {
		return "", err
	}
	// If only this look fails, the pause is there, and undo must not get lost.
	if v, err = r.rules(ctx); err == nil && !v.blocked(c.MAC) {
		return "", ErrIgnored
	}
	return undo, nil
}

func (r *linksys) Unblock(ctx context.Context, c Client, undo string) error {
	v, err := r.rules(ctx)
	if err != nil || !v.blocked(c.MAC) {
		return err
	}
	i, x, err := v.of(c.MAC)
	if err != nil {
		return err
	}
	if len(x.MACs) > 1 {
		return ErrRules
	}
	v.Rules = slices.Delete(v.Rules, i, i+1)
	if undo != "" && json.Valid([]byte(undo)) {
		v.Rules = append(v.Rules, json.RawMessage(undo))
	}
	v.On = x.Description != linksysWasOff || v.wasOff()
	if err := r.save(ctx, v); err != nil {
		return err
	}
	if v, err = r.rules(ctx); err == nil && v.blocked(c.MAC) {
		return ErrIgnored
	}
	return err
}
