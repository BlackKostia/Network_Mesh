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

// tpRpm is the oldest family of TP-Link, with pages in /userRpm: TL-WR740N,
// WR741ND, WR841N to V11, WR940N, WR1043ND and others up to about 2016. The
// commands are those of the pages in the firmware of TL-WR740N V6 and TL-WR841N
// V11. The lists come inside the pages, as arrays of JavaScript.
//
// A device is cut off by a rule of Access Control for its MAC address. In the
// firmware of TL-WR740N V6 the rules come before the one that lets known
// connections through, so open ones end too, but they are for IPv4 only.
type tpRpm struct {
	w       *web
	variant string // md5 or cookie, as the login page wants it, or basic
	auth    string
	path    string // the session, a part of the address
	model   string
}

var (
	rpmSession = regexp.MustCompile(`/([A-Z]{8,32})/userRpm/Index\.htm`)
	rpmFlags   = regexp.MustCompile(`httpAutErrorArray = new Array\(\s*\d+\s*,\s*(\d)`)
	rpmModel   = regexp.MustCompile(`\b(?:TL-[A-Z]{1,3}|W[A-Z]{1,3})\d{3,4}[A-Z]*\b`)
)

const rpmPages = 32 // of 8 lines each, so that a wrong answer can't go on for ever

func isTPRpm(a *answer) (basic, ok bool) {
	if a.status == http.StatusUnauthorized {
		return true, strings.Contains(strings.ToUpper(a.header.Get("WWW-Authenticate")), "TP-LINK")
	}
	return false, a.status == http.StatusOK && strings.Contains(string(a.body), "/userRpm/LoginRpm.htm")
}

func detectTPRpm(ctx context.Context, w *web, _ Login) bool {
	a, err := w.do(ctx, "GET", "/", nil)
	if err != nil {
		return false
	}
	_, ok := isTPRpm(a)
	return ok
}

func openTPRpm(ctx context.Context, w *web, l *Login) (Router, error) {
	w.prefer(ctx, func(base string) bool {
		a, err := w.do(ctx, "GET", base+"/", nil)
		if err != nil {
			return false
		}
		_, ok := isTPRpm(a)
		return ok
	}, "https://"+w.host)
	a, err := w.do(ctx, "GET", "/", nil)
	if err != nil {
		return nil, err
	}
	basic, ok := isTPRpm(a)
	if !ok {
		return nil, odd("no login page")
	}
	r := &tpRpm{w: w, variant: "cookie"}
	pass := l.Password
	if m := rpmFlags.FindSubmatch(a.body); basic {
		r.variant = "basic"
	} else if m != nil && m[1][0] == '1' {
		r.variant = "md5"
		h := md5.Sum([]byte(pass))
		pass = hex.EncodeToString(h[:])
	}
	if l.Variant == "md5" && r.variant != "md5" {
		return nil, &Error{Code: "rt_secure"}
	}
	r.auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(l.User+":"+pass))
	if m := rpmModel.FindString(a.header.Get("WWW-Authenticate") + " " + string(a.body)); m != "" {
		r.model = "TP-Link TL-" + strings.TrimPrefix(m, "TL-")
	} else {
		r.model = "TP-Link"
	}
	if basic {
		_, _, err = r.lists(ctx, "AccessCtrlAccessRulesRpm.htm", "access_rules", 8)
	} else {
		var in *answer
		if in, err = r.get(ctx, "LoginRpm.htm?Save=Save"); err == nil {
			m := rpmSession.FindSubmatch(in.body)
			if m == nil {
				return nil, ErrPassword
			}
			r.path = "/" + string(m[1])
		}
	}
	if err != nil {
		return nil, err
	}
	l.Variant = r.variant
	return r, nil
}

func (r *tpRpm) get(ctx context.Context, page string) (*answer, error) {
	h := []string{"Referer", r.w.base + r.path + "/userRpm/MenuRpm.htm"}
	if r.variant == "basic" {
		h = append(h, "Authorization", r.auth)
	} else {
		h = append(h, "Cookie", "Authorization="+strings.NewReplacer(" ", "%20", "=", "%3D").Replace(r.auth))
	}
	a, err := r.w.do(ctx, "GET", r.path+"/userRpm/"+page, nil, h...)
	if err != nil {
		return nil, err
	}
	switch a.status {
	case http.StatusOK:
		return a, nil
	case http.StatusUnauthorized:
		return nil, ErrPassword
	case http.StatusNotFound:
		return nil, &Error{Code: "rt_no_block"}
	}
	return nil, odd("status " + strconv.Itoa(a.status))
}

// jsArray reads "var name = new Array(1, "a", …);" from a page.
func jsArray(page, name string) ([]string, bool) {
	_, s, ok := strings.Cut(page, "var "+name+" = new Array(")
	if !ok {
		return nil, false
	}
	var out []string
	for {
		s = strings.TrimLeft(s, " \t\r\n,")
		switch {
		case s == "":
			return nil, false
		case s[0] == ')':
			return out, true
		case s[0] == '"':
			var v strings.Builder
			i := 1
			for ; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) {
					i++
				}
				v.WriteByte(s[i])
			}
			if i == len(s) {
				return nil, false
			}
			out, s = append(out, v.String()), s[i+1:]
		default:
			i := strings.IndexAny(s, ",) \t\r\n")
			if i < 1 {
				return nil, false
			}
			out, s = append(out, s[:i]), s[i:]
		}
	}
}

// lists reads all pages of a list. Its lines have at least so many fields.
func (r *tpRpm) lists(ctx context.Context, page, name string, fields int) (lines [][]string, last *answer, err error) {
	for n := 1; n <= rpmPages; n++ {
		if last, err = r.get(ctx, page+"?Page="+strconv.Itoa(n)); err != nil {
			return nil, nil, err
		}
		data, ok := jsArray(string(last.body), name+"_data_param")
		of, ok2 := jsArray(string(last.body), name+"_page_param")
		if !ok || !ok2 || len(of) < 4 {
			return nil, nil, odd("no " + name)
		}
		count, _ := strconv.Atoi(of[2])
		size, _ := strconv.Atoi(of[3])
		if size < fields || count < 0 || count > len(data)/size {
			return nil, nil, odd("a bad list of " + name)
		}
		for i := range count {
			lines = append(lines, data[i*size:(i+1)*size])
		}
		if of[1] != "1" {
			return lines, last, nil
		}
	}
	return nil, nil, odd("a long list of " + name)
}

type rpmHost struct{ name, mac string } // no MAC if it is about IP addresses

type rpmRule struct {
	name  string
	host  int  // its place in the list
	whole bool // everything, always
	on    bool
}

type rpmRules struct {
	on, only bool // only: the rules name what is allowed
	hosts    []rpmHost
	rules    []rpmRule
}

func (r *tpRpm) access(ctx context.Context) (v rpmRules, err error) {
	hosts, _, err := r.lists(ctx, "AccessCtrlHostsListsRpm.htm", "hosts_lists", 5)
	if err != nil {
		return v, err
	}
	rules, last, err := r.lists(ctx, "AccessCtrlAccessRulesRpm.htm", "access_rules", 8)
	if err != nil {
		return v, err
	}
	how, ok := jsArray(string(last.body), "access_global_cfg_dyn_array")
	if !ok || len(how) < 2 {
		return v, odd("no access_global_cfg")
	}
	v.on, v.only = how[0] == "1", how[1] == "1"
	for _, x := range hosts {
		h := rpmHost{name: x[1]}
		if x[0] == "0" {
			h.mac = MAC(x[4])
		}
		v.hosts = append(v.hosts, h)
	}
	for _, x := range rules {
		n, err := strconv.Atoi(x[1])
		if err != nil {
			return v, odd("a bad rule")
		}
		v.rules = append(v.rules, rpmRule{x[0], n, x[5] == "NA" && x[6] == "NA", x[7] == "1"})
	}
	return v, nil
}

func (v rpmRules) blocked(mac string) bool {
	return v.on && !v.only && slices.ContainsFunc(v.rules, func(x rpmRule) bool {
		return x.on && x.whole && x.host >= 0 && x.host < len(v.hosts) && v.hosts[x.host].mac == mac
	})
}

func (r *tpRpm) Model() string { return r.model }

// Close signs out, because the router lets only one in at a time.
func (r *tpRpm) Close() {
	if r.variant != "basic" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.get(ctx, "LogoutRpm.htm")
	}
	r.w.close()
}

func (r *tpRpm) Clients(ctx context.Context) ([]Client, error) {
	a, err := r.get(ctx, "AssignedIpAddrListRpm.htm")
	if err != nil {
		return nil, err
	}
	list, ok := jsArray(string(a.body), "DHCPDynList")
	of, ok2 := jsArray(string(a.body), "DHCPDynPara")
	if !ok || !ok2 || len(of) < 2 {
		return nil, odd("no DHCPDynList")
	}
	count, _ := strconv.Atoi(of[0])
	size, _ := strconv.Atoi(of[1])
	if size < 3 || count < 0 || count > len(list)/size {
		return nil, odd("a bad DHCPDynList")
	}
	v, err := r.access(ctx)
	if err != nil {
		return nil, err
	}
	var out []Client
	for i := range count {
		x := list[i*size:]
		mac := MAC(x[1])
		if _, ok := find(out, mac); mac != "" && !ok {
			out = append(out, Client{MAC: mac, IP: validIP(x[2]), Name: named(x[0]), Online: true, Blocked: v.blocked(mac)})
		}
	}
	for _, h := range v.hosts { // those away
		if _, ok := find(out, h.mac); h.mac != "" && !ok && v.blocked(h.mac) {
			out = append(out, Client{MAC: h.mac, Blocked: true})
		}
	}
	return out, nil
}

func (r *tpRpm) Block(ctx context.Context, c Client, _ time.Time) (string, error) {
	v, err := r.access(ctx)
	if err != nil || v.blocked(c.MAC) {
		return "", err
	}
	name := tpName(c.MAC)
	// Turning the control on must not wake other rules, and a list of what is
	// allowed is not ours to change.
	if v.on && v.only {
		return "", ErrRules
	}
	if !v.on && slices.ContainsFunc(v.rules, func(x rpmRule) bool { return x.on && !strings.HasPrefix(x.name, "NM") }) {
		return "", ErrRules
	}
	if v, err = r.forget(ctx, v, name); err != nil { // what an interrupted try left
		return "", err
	}
	if _, err := r.get(ctx, "AccessCtrlHostsListsRpm.htm?addr_type=0&hosts_lists_name="+name+"&src_ip_start=&src_ip_end=&mac_addr="+dashed(c.MAC)+
		"&Changed=0&SelIndex=0&fromAdd=0&Page=1&Save=Save"); err != nil {
		return "", err
	}
	if v, err = r.access(ctx); err != nil {
		return "", err
	}
	at := slices.IndexFunc(v.hosts, func(h rpmHost) bool { return h.name == name && h.mac == c.MAC })
	if at < 0 {
		return "", errFull
	}
	steps := []string{"AccessCtrlAccessRulesRpm.htm?rule_name=" + name + "&hosts_lists=" + strconv.Itoa(at) +
		"&targets_lists=255&scheds_lists=255&enable=1&Changed=0&SelIndex=0&Page=1&Save=Save"}
	if !v.on {
		steps = append(steps, "AccessCtrlAccessRulesRpm.htm?enableCtrl=1&defRule=0&Page=1")
	}
	for _, s := range steps {
		if _, err = r.get(ctx, s); err != nil {
			break
		}
	}
	if err == nil {
		if v, err = r.access(ctx); err == nil && !v.blocked(c.MAC) {
			err = ErrIgnored
		}
	}
	if err != nil {
		if v, e := r.access(ctx); e == nil {
			r.forget(ctx, v, name)
		}
	}
	return "", err
}

// forget removes our rule and then the device that it names. The places change
// with every removal, so it looks again.
func (r *tpRpm) forget(ctx context.Context, v rpmRules, name string) (_ rpmRules, err error) {
	for range 8 {
		page, i := "AccessCtrlAccessRulesRpm.htm", slices.IndexFunc(v.rules, func(x rpmRule) bool { return x.name == name })
		if i < 0 {
			page, i = "AccessCtrlHostsListsRpm.htm", slices.IndexFunc(v.hosts, func(h rpmHost) bool { return h.name == name })
		}
		if i < 0 {
			return v, nil
		}
		if _, err = r.get(ctx, page+"?Del="+strconv.Itoa(i%8)+"&Page="+strconv.Itoa(i/8+1)); err != nil {
			return v, err
		}
		if v, err = r.access(ctx); err != nil {
			return v, err
		}
	}
	return v, ErrIgnored
}

func (r *tpRpm) Unblock(ctx context.Context, c Client, _ string) error {
	v, err := r.access(ctx)
	if err != nil {
		return err
	}
	if v, err = r.forget(ctx, v, tpName(c.MAC)); err != nil {
		return err
	}
	if v.blocked(c.MAC) { // by a rule of the user
		return ErrRules
	}
	if v.on && !v.only && len(v.rules) == 0 {
		_, err = r.get(ctx, "AccessCtrlAccessRulesRpm.htm?enableCtrl=0&defRule=0&Page=1")
	}
	return err
}
