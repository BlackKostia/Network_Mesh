package router

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// asus is AsusWRT, also with Merlin. The requests follow the Python library
// asusrouter by Vadim Vaskivskyi (Apache 2.0). A device is cut off by a rule
// of the parental control.
type asus struct {
	w     *web
	token string
	model string
}

const asusAgent = "asusrouter-Android-DUTUtil-1.0.0.201"

func detectASUS(ctx context.Context, w *web, _ Login) bool {
	a, err := w.do(ctx, "GET", "/Main_Login.asp", nil)
	return err == nil && a.status == http.StatusOK && strings.Contains(strings.ToLower(string(a.body)), "asus")
}

func openASUS(ctx context.Context, w *web, l *Login) (Router, error) {
	r := &asus{w: w}
	w.prefer(ctx, func(base string) bool {
		a, err := w.do(ctx, "GET", base+"/Main_Login.asp", nil)
		return err == nil && a.status == http.StatusOK && strings.Contains(strings.ToLower(string(a.body)), "asus")
	}, "https://"+port(w.host, "8443"), "https://"+w.host)
	body := "login_authorization=" + base64.StdEncoding.EncodeToString([]byte(l.User+":"+l.Password))
	a, err := w.do(ctx, "POST", "/login.cgi", []byte(quote(body)), "User-Agent", asusAgent, "Content-Type", formType)
	if err != nil {
		return nil, err
	}
	var v struct {
		Token  string `json:"asus_token"`
		Status string `json:"error_status"`
	}
	if err := a.json(&v); err != nil {
		return nil, err
	}
	if v.Token == "" {
		return nil, ErrPassword
	}
	r.token = v.Token
	nv, err := r.nvram(ctx, "productid")
	if err != nil {
		return nil, err
	}
	if r.model = nv["productid"]; r.model != "" && !strings.HasPrefix(r.model, "ASUS") {
		r.model = "ASUS " + r.model
	}
	return r, nil
}

// quote escapes the whole body, with its "=" too. The router expects that.
func quote(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

func (r *asus) post(ctx context.Context, path, body string) (*answer, error) {
	a, err := r.w.do(ctx, "POST", path, []byte(quote(body)), "User-Agent", asusAgent, "Content-Type", formType, "Cookie", "asus_token="+r.token)
	if err == nil && (a.status != http.StatusOK || strings.Contains(string(a.body), `"error_status"`)) {
		return nil, odd(path)
	}
	return a, err
}

func (r *asus) nvram(ctx context.Context, names ...string) (map[string]string, error) {
	hook := ""
	for _, n := range names {
		hook += "nvram_get(" + n + ");"
	}
	a, err := r.post(ctx, "/appGet.cgi", "hook="+hook)
	if err != nil {
		return nil, err
	}
	raw := map[string]string{}
	if err := a.json(&raw); err != nil {
		return nil, err
	}
	for _, n := range names {
		v, ok := raw[n]
		if !ok {
			return nil, odd("no " + n)
		}
		raw[n] = html.UnescapeString(strings.NewReplacer("&#60;", "<", "&#62;", ">", "&#60", "<", "&#62", ">").Replace(v))
	}
	return raw, nil
}

func (r *asus) Model() string { return r.model }

func (r *asus) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r.post(ctx, "/Logout.asp", "")
	r.w.close()
}

// The rules are lists side by side in these settings.
var asusLists = []string{"MULTIFILTER_MAC", "MULTIFILTER_DEVICENAME", "MULTIFILTER_ENABLE", "MULTIFILTER_MACFILTER_DAYTIME_V2"}

const (
	asusAlways = "2"
	asusOff    = "0"
	asusWeek   = "W03E21000700<W04122000800" // what the router's own page gives to a new rule
)

type asusRule [4]string // in the order of asusLists

func (r *asus) rules(ctx context.Context) (on bool, rules []asusRule, err error) {
	nv, err := r.nvram(ctx, append([]string{"MULTIFILTER_ALL"}, asusLists...)...)
	if err != nil {
		return false, nil, err
	}
	if nv[asusLists[0]] == "" {
		return nv["MULTIFILTER_ALL"] == "1", nil, nil
	}
	n := strings.Count(nv[asusLists[0]], ">") + 1
	rules = make([]asusRule, n)
	for i, name := range asusLists {
		f := strings.Split(nv[name], ">")
		if len(f) != n {
			return false, nil, &Error{Code: "rt_no_block"} // an older system with another form
		}
		for j := range rules {
			rules[j][i] = f[j]
		}
	}
	return nv["MULTIFILTER_ALL"] == "1", rules, nil
}

func (r *asus) save(ctx context.Context, on bool, rules []asusRule) error {
	v := map[string]string{"action_mode": "apply", "rc_service": "restart_firewall", "MULTIFILTER_ALL": "0"}
	if on {
		v["MULTIFILTER_ALL"] = "1"
	}
	for i, name := range asusLists {
		f := []string{}
		for _, x := range rules {
			f = append(f, x[i])
		}
		v[name] = strings.Join(f, ">")
	}
	b, _ := json.Marshal(v)
	_, err := r.post(ctx, "/applyapp.cgi", string(b))
	return err
}

func (r *asus) Clients(ctx context.Context) ([]Client, error) {
	a, err := r.post(ctx, "/appGet.cgi", "hook=get_clientlist();")
	if err != nil {
		return nil, err
	}
	var v struct {
		List map[string]json.RawMessage `json:"get_clientlist"`
	}
	if err := a.json(&v); err != nil {
		return nil, err
	}
	on, rules, err := r.rules(ctx)
	if err != nil {
		return nil, err
	}
	var out []Client
	for key, raw := range v.List {
		var d struct {
			Name   string `json:"name"`
			Nick   string `json:"nickName"`
			IP     string `json:"ip"`
			Online string `json:"isOnline"`
		}
		if mac := MAC(key); mac != "" && json.Unmarshal(raw, &d) == nil {
			out = append(out, Client{MAC: mac, IP: validIP(d.IP), Name: named(d.Nick, d.Name), Online: d.Online == "1"})
		}
	}
	for _, x := range rules {
		mac := MAC(x[0])
		i := slices.IndexFunc(out, func(c Client) bool { return c.MAC == mac })
		if i < 0 && mac != "" {
			i, out = len(out), append(out, Client{MAC: mac, Name: named(x[1])})
		}
		if i >= 0 {
			out[i].Blocked = on && x[2] == asusAlways
		}
	}
	slices.SortFunc(out, func(a, b Client) int { return strings.Compare(a.MAC, b.MAC) })
	return out, nil
}

func (r *asus) Block(ctx context.Context, c Client, _ time.Time) (undo string, err error) {
	on, rules, err := r.rules(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(rules, func(x asusRule) bool { return MAC(x[0]) == c.MAC })
	if !on && slices.ContainsFunc(rules, func(x asusRule) bool { return x[2] != asusOff && MAC(x[0]) != c.MAC }) {
		return "", ErrRules
	}
	if i >= 0 {
		undo = rules[i][2] // the user's own rule for this device
		if undo == asusAlways && on {
			return "", nil
		}
		rules[i][2] = asusAlways
	} else {
		if len(rules) >= 16 {
			return "", errFull
		}
		name := strings.Map(func(r rune) rune {
			if strings.ContainsRune("<>&\"'", r) {
				return -1
			}
			return r
		}, named(c.Name, c.MAC))
		rules = append(rules, asusRule{strings.ToUpper(c.MAC), cut(name, 30), asusAlways, asusWeek})
	}
	return undo, r.save(ctx, true, rules)
}

func (r *asus) Unblock(ctx context.Context, c Client, undo string) error {
	on, rules, err := r.rules(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(rules, func(x asusRule) bool { return MAC(x[0]) == c.MAC })
	if i < 0 || rules[i][2] != asusAlways {
		return nil
	}
	if _, err := strconv.Atoi(undo); err == nil && undo != asusAlways {
		rules[i][2] = undo
	} else {
		rules = slices.Delete(rules, i, i+1)
	}
	return r.save(ctx, on, rules)
}
