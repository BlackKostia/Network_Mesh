package router

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// tpCGI is the older family of TP-Link: TL-WR840N, WR841N, WR845N, Archer C20,
// C50 and others whose pages ask for objects by name at /cgi. Newer versions of
// their software encrypt that and answer at /cgi_gdpr. The protocol is the one
// of the pages in the firmware of TL-WR845N V4 (3.16 and 3.19); the older kind
// of signature follows tplinkrouterc6u, as in tplink.go.
//
// A device is cut off by a rule of Access Control for its MAC address.
type tpCGI struct {
	w       *web
	variant string // plain, gdpr, or raw: gdpr with RSA without padding
	auth    string // the cookie of plain
	hash    string
	aes     aesKey
	rsa     rsaKey
	seq     int
	model   string
}

const (
	tpGet  = 1
	tpSet  = 2
	tpAdd  = 3
	tpDel  = 4
	tpList = 5
	tpRun  = 8

	tpTop = "0,0,0,0,0,0"
)

type tpAct struct {
	do    int
	what  string
	at    string // which one, tpTop if there is only one
	attrs []string
}

// tpItem is an object that the router returned.
type tpItem struct {
	at   string
	attr map[string]string
}

func detectTPCGI(ctx context.Context, w *web, _ Login) bool {
	return isTPCGI(w.do(ctx, "GET", "/", nil))
}

func isTPCGI(a *answer, err error) bool {
	return err == nil && a.status == http.StatusOK && strings.Contains(string(a.body), "oid_str.js")
}

var (
	tpParm    = regexp.MustCompile(`var (nn|ee|seq)="([0-9A-Fa-f]+)"`)
	tpPadding = regexp.MustCompile(`512,\s*([01])\)`)
	tpRet     = regexp.MustCompile(`\$\.ret=(\d+)`)
)

func (r *tpCGI) headers() []string {
	h := []string{"Content-Type", "text/plain", "Referer", r.w.base + "/", "Connection", "close"}
	if r.auth != "" {
		h = append(h, "Cookie", "Authorization="+r.auth)
	}
	return h
}

func openTPCGI(ctx context.Context, w *web, l *Login) (Router, error) {
	r := &tpCGI{w: w, variant: l.Variant}
	w.prefer(ctx, func(base string) bool { return isTPCGI(w.do(ctx, "GET", base+"/", nil)) }, "https://"+w.host)
	// Without this the router has no session to sign in to.
	if _, err := w.do(ctx, "GET", "/", nil); err != nil {
		return nil, err
	}
	a, err := w.do(ctx, "POST", "/cgi/getParm", nil, r.headers()...)
	if err != nil {
		return nil, err
	}
	parm := map[string]string{}
	for _, m := range tpParm.FindAllStringSubmatch(string(a.body), -1) {
		parm[m[1]] = m[2]
	}
	if parm["nn"] == "" {
		// A saved login that was encrypted must not go in the clear.
		if l.Variant != "" && l.Variant != "plain" {
			return nil, &Error{Code: "rt_secure"}
		}
		r.variant = "plain"
		r.auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(l.User+":"+l.Password))
	} else {
		if r.variant == "" || r.variant == "plain" {
			r.variant = "gdpr"
			// The page says how it encrypts, so no try is wasted.
			js, err := w.do(ctx, "GET", "/js/tpEncrypt.js", nil, r.headers()...)
			if err != nil {
				return nil, err
			}
			if m := tpPadding.FindSubmatch(js.body); m != nil && m[1][0] == '0' {
				r.variant = "raw"
			}
		}
		if err := r.signIn(ctx, l, parm); err != nil {
			return nil, err
		}
	}
	// The model is told to anybody, the list of devices is not.
	info, err := r.call(ctx, tpAct{tpGet, "IGD_DEV_INFO", tpTop, []string{"modelName"}}, tpHosts)
	if err != nil {
		if r.variant != "plain" {
			r.Close() // a session must not stay open
		}
		return nil, err
	}
	if len(info[0]) > 0 {
		if m := info[0][0].attr["modelName"]; m != "" {
			r.model = "TP-Link " + short(m)
		}
	}
	l.Variant = r.variant
	return r, nil
}

func (r *tpCGI) signIn(ctx context.Context, l *Login, parm map[string]string) (err error) {
	var ok bool
	if r.rsa, ok = parseRSA(parm["nn"], parm["ee"]); !ok {
		return odd("a bad key")
	}
	if r.seq, err = strconv.Atoi(parm["seq"]); err != nil {
		return odd("a bad number")
	}
	h := md5.Sum([]byte(l.User + l.Password))
	r.hash, r.aes = hex.EncodeToString(h[:]), newAES()
	out, err := r.send(ctx, true, tpAct{tpRun, "/cgi/login", tpTop, []string{"username=" + l.User, "password=" + l.Password}})
	if err == errNoHeader { // so TL-WR845N 3.19 refuses a password
		return ErrPassword
	}
	if err != nil {
		return err
	}
	switch m := tpRet.FindStringSubmatch(out); {
	case m == nil:
		return odd("login")
	case m[1] != "0":
		return ErrPassword
	}
	// The router lets in the device whose cookie came with an earlier request
	// of the same connection, so the page is asked for twice without closing it.
	for range 2 {
		if _, err = r.w.do(ctx, "GET", "/", nil, "Referer", r.w.base+"/"); err != nil {
			r.Close()
			return err
		}
	}
	return nil
}

func (r *tpCGI) signed(s string) (string, error) {
	size := r.rsa.size - 11
	if r.variant == "raw" {
		size = r.rsa.size
	}
	var out strings.Builder
	for _, c := range chunks(s, size) {
		if r.variant == "raw" {
			b := make([]byte, r.rsa.size)
			copy(b, c)
			out.WriteString(r.rsa.raw(b))
			continue
		}
		x, err := r.rsa.v15([]byte(c))
		if err != nil {
			return "", err
		}
		out.WriteString(x)
	}
	return out.String(), nil
}

func (r *tpCGI) send(ctx context.Context, login bool, acts ...tpAct) (string, error) {
	var kinds []string
	var body strings.Builder
	for i, a := range acts {
		kinds = append(kinds, strconv.Itoa(a.do))
		body.WriteString("[" + a.what + "#" + a.at + "#" + tpTop + "]" + strconv.Itoa(i) + "," + strconv.Itoa(len(a.attrs)) + "\r\n")
		for _, x := range a.attrs {
			body.WriteString(x + "\r\n")
		}
	}
	path, data := "/cgi?"+strings.Join(kinds, "&"), body.String()
	if r.variant != "plain" {
		data = r.aes.seal(strings.Join(kinds, "&") + "\r\n" + data)
		sign := "h=" + r.hash + "&s=" + strconv.Itoa(r.seq+len(data))
		if login {
			sign = "key=" + r.aes.key + "&iv=" + r.aes.iv + "&" + sign
		}
		sign, err := r.signed(sign)
		if err != nil {
			return "", err
		}
		path, data = "/cgi_gdpr", "sign="+sign+"\r\ndata="+data+"\r\n"
	}
	a, err := r.w.do(ctx, "POST", path, []byte(data), r.headers()...)
	if err != nil {
		return "", err
	}
	if a.status != http.StatusOK {
		if r.variant == "plain" && (a.status == http.StatusUnauthorized || a.status == http.StatusForbidden) {
			return "", ErrPassword
		}
		return "", odd("status " + strconv.Itoa(a.status))
	}
	if r.variant == "plain" {
		return string(a.body), nil
	}
	b, err := r.aes.open(string(a.body))
	return string(b), err
}

// call returns the objects for each of the acts.
func (r *tpCGI) call(ctx context.Context, acts ...tpAct) (map[int][]tpItem, error) {
	s, err := r.send(ctx, false, acts...)
	if err != nil {
		return nil, err
	}
	out, now, done := map[int][]tpItem{}, -1, false
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if at, n, ok := strings.Cut(strings.TrimPrefix(line, "["), "]"); ok && strings.HasPrefix(line, "[") {
			i, err := strconv.Atoi(strings.TrimSpace(n))
			if err != nil {
				return nil, odd("a bad answer")
			}
			if at == "error" {
				if i == 71111 && r.variant == "plain" { // so TL-WR845N 3.16 refuses a password
					return nil, ErrPassword
				}
				if i != 0 {
					return nil, odd("error " + n)
				}
				now, done = -1, true
				continue
			}
			now, out[i] = i, append(out[i], tpItem{at, map[string]string{}})
		} else if k, v, ok := strings.Cut(line, "="); ok && now >= 0 {
			out[now][len(out[now])-1].attr[k] = v
		}
	}
	if !done { // the page for signing in, for instance
		return nil, odd("no result")
	}
	return out, nil
}

func (r *tpCGI) Model() string { return r.model }

// Close signs out, because the router lets only one in at a time.
func (r *tpCGI) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r.send(ctx, false, tpAct{tpRun, "/cgi/logout", tpTop, nil})
	r.w.close()
}

type tpRules struct {
	on, deny bool
	rules    []tpItem
	hosts    []tpItem
}

var tpHosts = tpAct{tpList, "LAN_HOST_ENTRY", tpTop, []string{"MACAddress", "IPAddress", "hostName"}}

var tpAccess = []tpAct{
	{tpGet, "FIREWALL", tpTop, []string{"enable", "defaultAction"}},
	{tpList, "RULE", tpTop, nil},
	{tpList, "INTERNAL_HOST", tpTop, nil},
}

func (r *tpCGI) access(ctx context.Context) (v tpRules, err error) {
	m, err := r.call(ctx, tpAccess...)
	if err != nil {
		return v, err
	}
	if len(m[0]) != 1 || m[0][0].attr["enable"] == "" {
		return v, &Error{Code: "rt_no_block"}
	}
	fw := m[0][0].attr
	// The parental control keeps its own entries in the same lists.
	other := func(x tpItem) bool { return x.attr["isParentCtrl"] == "1" }
	return tpRules{fw["enable"] == "1", fw["defaultAction"] == "1", slices.DeleteFunc(m[1], other), slices.DeleteFunc(m[2], other)}, nil
}

// whole says that a rule denies everything, always.
func (v tpRules) whole(x tpItem) bool {
	a := x.attr
	return a["enable"] == "1" && a["action"] == "1" && a["externalHostRef"] == "" && a["scheduleRef"] == "" && a["protocol"] == "3"
}

func (v tpRules) blocked(mac string) bool {
	if !v.on {
		return false
	}
	for _, h := range v.hosts {
		if h.attr["type"] != "1" || MAC(h.attr["mac"]) != mac {
			continue
		}
		for _, x := range v.rules {
			if x.attr["internalHostRef"] == h.attr["entryName"] && v.whole(x) {
				return true
			}
		}
	}
	return false
}

func (r *tpCGI) Clients(ctx context.Context) ([]Client, error) {
	m, err := r.call(ctx, tpHosts)
	if err != nil {
		return nil, err
	}
	v, err := r.access(ctx)
	if err != nil {
		return nil, err
	}
	var out []Client
	add := func(c Client) {
		if _, ok := find(out, c.MAC); c.MAC != "" && !ok {
			c.Blocked = v.blocked(c.MAC)
			out = append(out, c)
		}
	}
	for _, x := range m[0] {
		add(Client{MAC: MAC(x.attr["MACAddress"]), IP: validIP(x.attr["IPAddress"]), Name: named(x.attr["hostName"]), Online: true})
	}
	for _, h := range v.hosts { // those away
		if mac := MAC(h.attr["mac"]); h.attr["type"] == "1" && v.blocked(mac) {
			add(Client{MAC: mac})
		}
	}
	return out, nil
}

// tpName is the name of our rule. It may have 15 letters.
func tpName(mac string) string { return "NM" + strings.ToUpper(strings.ReplaceAll(mac, ":", "")) }

// Block does not end connections that are open. TL-WR845N 3.19 sends those past
// its rules (shortcut-fe) while they are in use, and its pages have no command
// that forgets them. Its rules for IPv6 know no hardware addresses.
func (r *tpCGI) Block(ctx context.Context, c Client, _ time.Time) (string, error) {
	v, err := r.access(ctx)
	if err != nil || v.blocked(c.MAC) {
		return "", err
	}
	name := tpName(c.MAC)
	// Turning the control on must not wake other rules, and "deny everything
	// else" is a list of allowed devices.
	if v.on && v.deny {
		return "", ErrRules
	}
	if !v.on {
		for _, x := range v.rules {
			if x.attr["enable"] == "1" && !strings.HasPrefix(x.attr["ruleName"], "NM") {
				return "", ErrRules
			}
		}
	}
	if err := r.forget(ctx, v, name); err != nil { // what an interrupted try left
		return "", err
	}
	if _, err := r.call(ctx, tpAct{tpAdd, "INTERNAL_HOST", tpTop, []string{"type=1", "entryName=" + name, "mac=" + strings.ToUpper(c.MAC)}}); err != nil {
		return "", err
	}
	acts := []tpAct{{tpAdd, "RULE", tpTop, []string{"ruleName=" + name, "internalHostRef=" + name, "externalHostRef=", "scheduleRef=",
		"action=1", "enable=1", "direction=1", "protocol=3"}}}
	if !v.on {
		acts = append(acts, tpAct{tpSet, "FIREWALL", tpTop, []string{"enable=1", "defaultAction=0"}})
	}
	for _, a := range acts {
		if _, err := r.call(ctx, a); err != nil {
			if v, e := r.access(ctx); e == nil {
				r.forget(ctx, v, name)
			}
			return "", err
		}
	}
	if v, err = r.access(ctx); err != nil {
		return "", err
	}
	if !v.blocked(c.MAC) {
		return "", ErrIgnored
	}
	return "", nil
}

// forget removes our rule and then the device that it names.
func (r *tpCGI) forget(ctx context.Context, v tpRules, name string) error {
	for _, x := range v.rules {
		if x.attr["ruleName"] == name {
			if _, err := r.call(ctx, tpAct{tpDel, "RULE", x.at, nil}); err != nil {
				return err
			}
		}
	}
	for _, x := range v.hosts {
		if x.attr["entryName"] == name {
			if _, err := r.call(ctx, tpAct{tpDel, "INTERNAL_HOST", x.at, nil}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *tpCGI) Unblock(ctx context.Context, c Client, _ string) error {
	v, err := r.access(ctx)
	if err != nil {
		return err
	}
	if err := r.forget(ctx, v, tpName(c.MAC)); err != nil {
		return err
	}
	if v, err = r.access(ctx); err != nil {
		return err
	}
	if v.blocked(c.MAC) { // by a rule of the user
		return ErrRules
	}
	if v.on && !v.deny && len(v.rules) == 0 {
		_, err = r.call(ctx, tpAct{tpSet, "FIREWALL", tpTop, []string{"enable=0"}})
	}
	return err
}
