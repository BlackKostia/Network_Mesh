package router

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The protocols of TP-Link and Mercusys routers follow the Python library
// tplinkrouterc6u by Alexandr Erohin and others (GPL v3),
// https://github.com/AlexandrErohin/TP-Link-Archer-C6U.
//
// Most models have a page made with LuCI. Its versions differ in how they sign
// in and encrypt:
//
//	plain    the password with RSA, nothing else
//	classic  AES, signed with MD5 and RSA (Archer C6, AX23, AX55)
//	sg       AES, signed with SHA-256, OAEP and HMAC (Archer BE220, BE230)
//	ax72     classic, but the login is signed with SHA-256 and OAEP
//	form     sg over HTTPS: a plain form, only the password with RSA
//
// Archer C64, C80 and some cheaper ones speak a protocol of their own, "c80".
type luci struct {
	w       *web
	variant string
	aes     aesKey
	hash    string // of the user and the password
	seq     int
	sign    rsaKey
	stok    string
	auth    string // the cookie sysauth
	model   string
}

type luciReply struct {
	Success   bool            `json:"success"`
	Errorcode any             `json:"errorcode"`
	Data      json.RawMessage `json:"data"`
	Others    struct {
		Max any `json:"max_rules"`
	} `json:"others"`
}

const luciPath = "/cgi-bin/luci/;stok="

func (r *luci) keys(ctx context.Context, form, field string) (k rsaKey, seq int, err error) {
	a, err := r.w.do(ctx, "POST", luciPath+"/login?form="+form+"&operation=read", nil, "Content-Type", formType, "Referer", r.w.base+"/webpages/index.html")
	if err != nil {
		return k, 0, err
	}
	var v struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	var pair []string
	if a.json(&v) != nil || json.Unmarshal(v.Data[field], &pair) != nil || len(pair) < 2 {
		return k, 0, odd("no key")
	}
	k, ok := parseRSA(pair[0], pair[1])
	if !ok {
		return k, 0, odd("a bad key")
	}
	if s := strings.Trim(string(v.Data["seq"]), `"`); s != "" {
		if seq, err = strconv.Atoi(s); err != nil {
			return k, 0, odd("a bad number")
		}
	}
	return k, seq, nil
}

func detectTPLink(ctx context.Context, w *web, _ Login) bool {
	if _, _, err := (&luci{w: w}).keys(ctx, "keys", "password"); err == nil {
		return true
	}
	return isC80(ctx, w)
}

func openTPLink(ctx context.Context, w *web, l *Login) (Router, error) {
	if l.Variant == "c80" || l.Variant == "" && isC80(ctx, w) {
		r, err := openC80(ctx, w, l)
		if err == nil {
			l.Variant = "c80"
		}
		return r, err
	}
	try := []string{l.Variant}
	if l.Variant == "" {
		var err error
		if try, err = luciVariants(ctx, w); err != nil {
			return nil, err
		}
	}
	var err error
	for i, v := range try {
		r := &luci{w: w, variant: v}
		if err = r.login(ctx, l); err == nil {
			// The login of one variant may suit another whose requests differ.
			if e := r.readModel(ctx); e != nil && i+1 < len(try) {
				continue
			}
			l.Variant = r.variant
			return r, nil
		}
		if !errors.Is(err, ErrPassword) { // the router did not understand it or is away
			var e *Error
			if errors.As(err, &e) && e.Code == "rt_silent" {
				return nil, err
			}
		}
	}
	return nil, err
}

// luciVariants tells from the keys how to sign in. Every wrong try counts as a
// wrong password, so there are at most two.
func luciVariants(ctx context.Context, w *web) ([]string, error) {
	r := &luci{w: w}
	pwd, _, err := r.keys(ctx, "keys", "password")
	if err != nil {
		return nil, err
	}
	var v struct {
		Data struct {
			Certification []string `json:"certification"`
		} `json:"data"`
	}
	a, err := w.do(ctx, "POST", luciPath+"/device_config?form=config", []byte("operation=read"), "Content-Type", formType, "Referer", w.base+"/webpages/index.html")
	if err == nil && a.json(&v) == nil && slices.ContainsFunc(v.Data.Certification, func(c string) bool { return c == "SG CLS L1 STAGE2" || c == "EU CE RED" }) {
		return []string{"sg"}, nil
	}
	if pwd.size >= 256 {
		return []string{"plain"}, nil
	}
	sign, _, err := r.keys(ctx, "auth", "key")
	if err != nil {
		return nil, err
	}
	if sign.size == 64 {
		return []string{"sg", "ax72"}, nil
	}
	return []string{"classic"}, nil
}

func (r *luci) login(ctx context.Context, l *Login) error {
	pwd, _, err := r.keys(ctx, "keys", "password")
	if err != nil {
		return err
	}
	secret, err := pwd.v15([]byte(l.Password))
	if err != nil {
		return err
	}
	body := "operation=login&password=" + secret
	if r.sealed() {
		if r.sign, r.seq, err = r.keys(ctx, "auth", "key"); err != nil {
			return err
		}
		r.aes = newAES()
		if r.variant == "classic" {
			h := md5.Sum([]byte(l.User + l.Password))
			r.hash = hex.EncodeToString(h[:])
		} else {
			r.hash = sha256Hex(l.User + l.Password)
		}
		if r.variant != "ax72" {
			body += "&confirm=true"
		}
		data := r.aes.seal(body)
		sign, err := r.signLogin(r.aes.String() + "&h=" + r.hash + "&s=" + strconv.Itoa(r.seq+len(data)))
		if err != nil {
			return err
		}
		body = "sign=" + sign + "&data=" + url.QueryEscape(data)
	}
	a, err := r.w.do(ctx, "POST", luciPath+"/login?form=login", []byte(body), "Content-Type", formType, "Referer", r.w.base+"/webpages/index.html")
	if err != nil {
		return err
	}
	if a.status == http.StatusForbidden {
		return ErrPassword
	}
	v, err := r.decode(a)
	if err != nil {
		return err
	}
	var d struct {
		Stok  string `json:"stok"`
		Code  any    `json:"errorcode"`
		Tries any    `json:"attemptsAllowed"`
	}
	json.Unmarshal(v.Data, &d)
	if !v.Success || d.Stok == "" {
		code, _ := v.Errorcode.(string)
		if c, _ := d.Code.(string); code == "" {
			code = c
		}
		if code == "no such callback" {
			if r.variant == "sg" && strings.HasPrefix(r.w.base, "https:") {
				r.variant = "form"
				return r.login(ctx, l)
			}
			return odd(code)
		}
		return ErrPassword
	}
	r.stok = d.Stok
	for _, c := range (&http.Response{Header: a.header}).Cookies() {
		if c.Name == "sysauth" {
			r.auth = c.Value
		}
	}
	return nil
}

func (r *luci) sealed() bool { return r.variant != "plain" && r.variant != "form" }

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func (r *luci) signLogin(s string) (string, error) {
	out, fits := "", min(53, r.sign.size-oaepExtra)
	add := func(part string, f func([]byte) (string, error)) error {
		x, err := f([]byte(part))
		out += x
		return err
	}
	switch r.variant {
	case "classic":
		for _, p := range chunks(s, 53) {
			if err := add(p, r.sign.v15); err != nil {
				return "", err
			}
		}
	case "sg":
		for _, p := range chunks(s, fits) {
			if err := add(p, r.sign.oaep); err != nil {
				return "", err
			}
		}
	default: // ax72 splits the parts of the classic way once more
		for _, p := range chunks(s, 53) {
			for _, q := range chunks(p, fits) {
				if err := add(q, r.sign.oaep); err != nil {
					return "", err
				}
			}
		}
	}
	return out, nil
}

func (r *luci) decode(a *answer) (*luciReply, error) {
	var v luciReply
	if err := a.json(&v); err != nil {
		return nil, err
	}
	var sealed string
	if r.sealed() && json.Unmarshal(v.Data, &sealed) == nil && sealed != "" {
		b, err := r.aes.open(sealed)
		if err != nil {
			return nil, err
		}
		v = luciReply{}
		if json.Unmarshal([]byte(strings.ToValidUTF8(string(b), "")), &v) != nil {
			return nil, odd("no JSON inside")
		}
	}
	return &v, nil
}

// call uses a form of the settings page, such as "access_control?form=mode".
func (r *luci) call(ctx context.Context, form string, args ...string) (*luciReply, error) {
	q := url.Values{}
	fields := map[string]string{}
	for i := 0; i+1 < len(args); i += 2 {
		q.Set(args[i], args[i+1])
		fields[args[i]] = args[i+1]
	}
	path, body, kind := luciPath+r.stok+"/admin/"+form, "", jsonType
	if r.variant == "form" {
		body, kind = q.Encode(), formType
	} else if r.variant == "sg" {
		data := r.aes.seal(q.Encode())
		s := "h=" + sha256Hex(data) + "&s=" + strconv.Itoa(r.seq+len(data))
		sign := ""
		for _, p := range chunks(s, 53) {
			m := hmac.New(sha256.New, []byte(r.aes.String()))
			m.Write([]byte(p))
			sign += hex.EncodeToString(m.Sum(nil))
		}
		body, kind = "sign="+sign+"&data="+url.QueryEscape(data), formType
	} else {
		path += "&" + strings.ReplaceAll(q.Encode(), "+", "%20")
		b, _ := json.Marshal(fields)
		body = string(b)
		if r.sealed() {
			data := r.aes.seal(body)
			sign := ""
			for _, p := range chunks("h="+r.hash+"&s="+strconv.Itoa(r.seq+len(data)), 53) {
				var x string
				var err error
				if r.variant == "ax72" { // all its requests are signed as the login is
					x, err = r.signLogin(r.aes.String() + "&h=" + r.hash + "&s=" + strconv.Itoa(r.seq+len(data)))
					sign = x
					if err != nil {
						return nil, err
					}
					break
				}
				if x, err = r.sign.v15([]byte(p)); err != nil {
					return nil, err
				}
				sign += x
			}
			body = "sign=" + sign + "&data=" + url.QueryEscape(data)
		}
	}
	a, err := r.w.do(ctx, "POST", path, []byte(body), "Content-Type", kind,
		"Referer", r.w.base+"/webpages/index.html", "Origin", r.w.base, "Cookie", "sysauth="+r.auth)
	if err != nil {
		return nil, err
	}
	v, err := r.decode(a)
	if err != nil {
		return nil, err
	}
	if !v.Success {
		return nil, odd(form)
	}
	return v, nil
}

func (r *luci) readModel(ctx context.Context) error {
	var d struct {
		Model    string `json:"model"`
		Hardware string `json:"hardware_version"`
	}
	v, err := r.call(ctx, "firmware?form=upgrade", "operation", "read")
	if err == nil {
		json.Unmarshal(v.Data, &d)
	}
	r.model = named(d.Model, d.Hardware)
	return err
}

func (r *luci) Model() string { return r.model }

// Close signs out, because the router lets in only one at a time.
func (r *luci) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r.call(ctx, "system?form=logout", "operation", "write")
	r.w.close()
}

type luciRow struct {
	Name string `json:"name"`
	MAC  string `json:"mac"`
}

// blacklist returns the rows in their order, because one is removed by its
// number. An empty list may come as {}.
func (r *luci) blacklist(ctx context.Context) (rows []luciRow, max int, err error) {
	v, err := r.call(ctx, "access_control?form=black_list", "operation", "load")
	if err != nil {
		return nil, 0, err
	}
	if json.Unmarshal(v.Data, &rows) != nil {
		var o struct {
			List []luciRow `json:"list"`
		}
		if json.Unmarshal(v.Data, &o) != nil {
			return nil, 0, odd("black_list")
		}
		rows = o.List
	}
	switch m := v.Others.Max.(type) {
	case float64:
		max = int(m)
	case string:
		max, _ = strconv.Atoi(m)
	}
	return rows, max, nil
}

func (r *luci) Clients(ctx context.Context) ([]Client, error) {
	v, err := r.call(ctx, "status?form=all", "operation", "read")
	if err != nil {
		return nil, err
	}
	type dev struct {
		MAC  string `json:"macaddr"`
		IP   string `json:"ipaddr"`
		Name string `json:"hostname"`
	}
	var s struct {
		Wired []dev `json:"access_devices_wired"`
		Wifi  []dev `json:"access_devices_wireless_host"`
		Guest []dev `json:"access_devices_wireless_guest"`
	}
	// An empty list may come as {} here too, so a part that does not fit is left out.
	parts := map[string]json.RawMessage{}
	if json.Unmarshal(v.Data, &parts) != nil {
		return nil, odd("status")
	}
	json.Unmarshal(parts["access_devices_wired"], &s.Wired)
	json.Unmarshal(parts["access_devices_wireless_host"], &s.Wifi)
	json.Unmarshal(parts["access_devices_wireless_guest"], &s.Guest)
	var out []Client
	add := func(c Client) {
		if _, ok := find(out, c.MAC); c.MAC != "" && !ok {
			out = append(out, c)
		}
	}
	for _, d := range slices.Concat(s.Wired, s.Wifi, s.Guest) {
		add(Client{MAC: MAC(d.MAC), IP: validIP(d.IP), Name: named(d.Name), Online: true})
	}
	// Newer models tell more here, older ones do not know it.
	if v, err := r.call(ctx, "smart_network?form=game_accelerator", "operation", "loadDevice"); err == nil {
		var more []struct {
			MAC    string `json:"mac"`
			IP     string `json:"ip"`
			Name   string `json:"deviceName"`
			Online any    `json:"onlineTime"`
		}
		json.Unmarshal(v.Data, &more)
		for _, d := range more {
			gone := d.Online == "0" || d.Online == 0.0
			mac := MAC(d.MAC)
			if i := slices.IndexFunc(out, func(c Client) bool { return c.MAC == mac }); i >= 0 {
				out[i].Name, out[i].Online = named(d.Name, out[i].Name), !gone
			} else {
				add(Client{MAC: mac, IP: validIP(d.IP), Name: named(d.Name), Online: !gone})
			}
		}
	}
	rows, _, err := r.blacklist(ctx)
	if err != nil {
		return nil, &Error{Code: "rt_no_block"}
	}
	on, black, err := r.control(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		mac := MAC(row.MAC)
		add(Client{MAC: mac, Name: named(row.Name)})
		if i := slices.IndexFunc(out, func(c Client) bool { return c.MAC == mac }); i >= 0 {
			out[i].Blocked = on && black
		}
	}
	return out, nil
}

// control reads whether the router uses a list, and whether it is the one of
// blocked devices.
func (r *luci) control(ctx context.Context) (on, black bool, err error) {
	var e struct {
		Enable any `json:"enable"`
	}
	var m struct {
		Mode string `json:"access_mode"`
	}
	v, err := r.call(ctx, "access_control?form=enable", "operation", "read")
	if err != nil {
		return false, false, err
	}
	json.Unmarshal(v.Data, &e)
	if v, err = r.call(ctx, "access_control?form=mode", "operation", "read"); err != nil {
		return false, false, err
	}
	json.Unmarshal(v.Data, &m)
	if m.Mode != "black" && m.Mode != "white" {
		return false, false, odd("access_mode")
	}
	return e.Enable == "on" || e.Enable == true || e.Enable == "1", m.Mode == "black", nil
}

func (r *luci) Block(ctx context.Context, c Client, _ time.Time) (string, error) {
	on, black, err := r.control(ctx)
	if err != nil {
		return "", err
	}
	rows, max, err := r.blacklist(ctx)
	if err != nil {
		return "", err
	}
	listed := slices.ContainsFunc(rows, func(x luciRow) bool { return MAC(x.MAC) == c.MAC })
	if on && !black || !on && (len(rows) > 1 || len(rows) == 1 && !listed) {
		return "", ErrRules
	}
	if !listed {
		if max > 0 && len(rows) >= max {
			return "", errFull
		}
		row, _ := json.Marshal(luciRow{cut(named(c.Name, dashed(c.MAC)), 64), dashed(c.MAC)})
		if _, err := r.call(ctx, "access_control?form=black_list", "operation", "insert", "new", string(row), "index", "0"); err != nil {
			return "", err
		}
	}
	if !on {
		if _, err := r.call(ctx, "access_control?form=enable", "operation", "write", "enable", "on"); err != nil {
			return "", err
		}
		if !black {
			if _, err := r.call(ctx, "access_control?form=mode", "operation", "write", "access_mode", "black"); err != nil {
				return "", err
			}
		}
	}
	return "", nil
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func (r *luci) Unblock(ctx context.Context, c Client, _ string) error {
	rows, _, err := r.blacklist(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(rows, func(x luciRow) bool { return MAC(x.MAC) == c.MAC })
	if i < 0 {
		return nil
	}
	_, err = r.call(ctx, "access_control?form=black_list", "operation", "remove", "key", rows[i].MAC, "index", strconv.Itoa(i))
	return err
}
