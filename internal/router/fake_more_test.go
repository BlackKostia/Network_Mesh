package router

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// fakeTPRpm answers as the firmware of TL-WR740N V6 does.
type fakeTPRpm struct {
	fake
	variant string
	session string
	count   int
	hosts   [][]string
	rules   [][]string
	only    bool
}

func newTPRpm(variant string) *fakeTPRpm { return &fakeTPRpm{variant: variant} }

func (f *fakeTPRpm) login(w http.ResponseWriter, code int) {
	how := 0
	if f.variant == "md5" {
		how = 1
	}
	fmt.Fprintf(w, `<HTML><HEAD><TITLE>TL-WR740N/TL-WR741ND</TITLE><SCRIPT>
var httpAutErrorArray = new Array(
%d, %d, "http://192.168.0.1", 0,0 );
</SCRIPT><script src="../login/encrypt.js" /></script><form action="/userRpm/LoginRpm.htm">`, code, how)
}

func page(rows [][]string, n, size, fields int, name string) string {
	from := min((n-1)*size, len(rows))
	to, more := min(from+size, len(rows)), 0
	if to < len(rows) {
		more = 1
	}
	var b strings.Builder
	b.WriteString("var " + name + "_data_param = new Array(\n")
	for _, r := range rows[from:to] {
		for _, v := range r {
			if _, err := strconv.Atoi(v); err != nil {
				v = `"` + strings.ReplaceAll(v, `"`, `\"`) + `"`
			}
			b.WriteString(v + ", ")
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "0,0 );\nvar %s_page_param = new Array(\n%d, %d, %d, %d, %d, \n0,0 );\n", name, n, more, to-from, fields, len(rows))
	return b.String()
}

func (f *fakeTPRpm) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	pass := fakePass
	if f.variant == "md5" {
		h := md5.Sum([]byte(pass))
		pass = hex.EncodeToString(h[:])
	}
	want, path := "Basic "+base64.StdEncoding.EncodeToString([]byte(fakeUser+":"+pass)), r.URL.Path
	if f.variant == "basic" {
		if got := r.Header.Get("Authorization"); got != want {
			if got != "" {
				f.wrong++
			}
			w.Header().Set("WWW-Authenticate", `Basic realm="TP-LINK Wireless N Router WR841N"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	} else {
		got, _ := url.PathUnescape(strings.TrimPrefix(r.Header.Get("Cookie"), "Authorization="))
		switch {
		case path == "/":
			f.login(w, 0)
			return
		case path == "/userRpm/LoginRpm.htm":
			if got != want {
				f.wrong++
				f.login(w, 2)
				return
			}
			f.count++
			f.session = "/ABCDEFGHIJKLMNO" + string(rune('A'+f.count%26))
			fmt.Fprintf(w, `<body><script>window.parent.location.href = "http://192.168.0.1%s/userRpm/Index.htm";</script></body></html>`, f.session)
			return
		case got != want || f.session == "" || !strings.HasPrefix(path, f.session+"/") || r.Header.Get("Referer") == "":
			f.login(w, 0)
			return
		}
		path = strings.TrimPrefix(path, f.session)
	}
	q := r.URL.Query()
	n := max(1, atoi(q.Get("Page")))
	del := func(rows [][]string) [][]string {
		if i := (n-1)*8 + atoi(q.Get("Del")); q.Has("Del") && i < len(rows) {
			return slices.Delete(rows, i, i+1)
		}
		return rows
	}
	switch strings.TrimPrefix(path, "/userRpm/") {
	case "LogoutRpm.htm":
		f.session = ""
	case "AssignedIpAddrListRpm.htm":
		fmt.Fprintf(w, "<SCRIPT>\nvar DHCPDynList = new Array(\n\"Pho\\\"ne\", %q, \"192.168.0.100\", \"02:00:00\", \n\"tablet\", %q, \"192.168.0.101\", \"01:00:00\", \n0,0 );\nvar DHCPDynPara = new Array(\n2,\n4,\n0,0 );\n", dashed(phone), dashed(tablet))
	case "AccessCtrlHostsListsRpm.htm":
		if used := q.Get("Del"); used != "" && slices.ContainsFunc(f.rules, func(x []string) bool { return x[1] == strconv.Itoa((n-1)*8+atoi(used)) }) {
			f.login(w, 0) // still in a rule
			return
		} else if used != "" {
			i := (n-1)*8 + atoi(used)
			f.hosts = del(f.hosts)
			for _, x := range f.rules {
				if at := atoi(x[1]); at > i {
					x[1] = strconv.Itoa(at - 1)
				}
			}
		}
		if q.Has("Save") {
			f.hosts = append(f.hosts, []string{q.Get("addr_type"), q.Get("hosts_lists_name"), "", "", q.Get("mac_addr")})
		}
		io.WriteString(w, page(f.hosts, n, 8, 5, "hosts_lists"))
	case "AccessCtrlAccessRulesRpm.htm":
		f.rules = del(f.rules)
		if q.Has("Save") {
			f.rules = append(f.rules, []string{q.Get("rule_name"), q.Get("hosts_lists"), q.Get("targets_lists"), q.Get("scheds_lists"), "", "NA", "NA", q.Get("enable")})
		}
		if q.Has("enableCtrl") {
			f.on, f.only = q.Get("enableCtrl") == "1", q.Get("defRule") == "1"
		}
		b := map[bool]int{true: 1}
		io.WriteString(w, page(f.rules, n, 8, 8, "access_rules")+fmt.Sprintf("var access_global_cfg_dyn_array = new Array(\n%d,\n%d,\n0,0 );\n", b[f.on], b[f.only]))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

type fakeUniFi struct {
	fake
	in   bool
	code bool // the account has a second step
}

func (f *fakeUniFi) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	if r.TLS == nil {
		http.Redirect(w, r, "https://"+r.Host+r.URL.Path, http.StatusMovedPermanently)
		return
	}
	var in map[string]any
	json.Unmarshal([]byte(body(r)), &in)
	if r.URL.Path == "/" {
		io.WriteString(w, `<title>UniFi OS</title>`)
		return
	}
	if r.URL.Path == "/api/auth/login" {
		switch {
		case in["username"] != fakeUser || in["password"] != fakePass:
			f.wrong++
			w.WriteHeader(http.StatusForbidden)
		case f.code:
			w.WriteHeader(499)
		default:
			f.in = true
			http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: "t1", Path: "/", Secure: true, HttpOnly: true})
			w.Header().Set("X-CSRF-Token", "c1")
			reply(w, map[string]any{})
		}
		return
	}
	if c, err := r.Cookie("TOKEN"); !f.in || err != nil || c.Value != "t1" || r.Method == "POST" && r.Header.Get("X-CSRF-Token") != "c1" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var data []any
	switch r.URL.Path {
	case "/api/auth/logout":
		f.in = false
	case "/api/system":
		reply(w, map[string]any{"hardware": map[string]any{"shortname": "UDR"}})
		return
	case unifiSite + "/rest/user":
		for _, m := range []string{phone, tablet, "02:00:00:00:00:77"} {
			data = append(data, map[string]any{"mac": m, "hostname": "known", "blocked": slices.Contains(f.blocked, m)})
		}
	case unifiSite + "/stat/sta":
		for _, m := range []string{phone, tablet} {
			if !slices.Contains(f.blocked, m) {
				data = append(data, map[string]any{"mac": m, "ip": "192.168.1.20", "name": "Phone"})
			}
		}
	case unifiSite + "/cmd/stamgr":
		f.set(in["mac"].(string), in["cmd"] == "block-sta")
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	reply(w, map[string]any{"meta": map[string]string{"rc": "ok"}, "data": data})
}

type fakeLinksys struct {
	fake
	rules []json.RawMessage
}

func (f *fakeLinksys) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	text := body(r)
	if r.Method != "POST" || r.URL.Path != "/JNAP/" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	do := strings.TrimPrefix(r.Header.Get("X-JNAP-Action"), jnap)
	if do != "core/GetDeviceInfo" && r.Header.Get("X-JNAP-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(fakeUser+":"+fakePass)) {
		f.wrong++
		reply(w, map[string]string{"result": "_ErrorUnauthorized"})
		return
	}
	var out any = map[string]any{}
	switch do {
	case "core/GetDeviceInfo":
		out = map[string]any{"manufacturer": "Linksys", "modelNumber": "WHW03"}
	case "parentalcontrol/GetParentalControlSettings":
		out = map[string]any{"isParentalControlEnabled": f.on, "rules": f.rules, "maxRuleBlockedURLs": 10}
	case "parentalcontrol/SetParentalControlSettings":
		var v linksysRules
		if json.Unmarshal([]byte(text), &v) != nil || v.Rules == nil {
			reply(w, map[string]string{"result": "_ErrorInvalidInput"})
			return
		}
		f.on, f.rules = v.On, v.Rules
	case "devicelist/GetDevices":
		dev := func(name, mac, ip string) any {
			d := map[string]any{"friendlyName": name, "knownInterfaces": []any{map[string]any{"macAddress": strings.ToUpper(mac)}}, "connections": []any{}}
			if ip != "" {
				d["connections"] = []any{map[string]any{"macAddress": strings.ToUpper(mac), "ipAddress": ip}}
			}
			return d
		}
		node := map[string]any{"nodeType": "Master", "friendlyName": "Router", "knownInterfaces": []any{map[string]any{"macAddress": "02:00:00:00:00:01"}}}
		out = map[string]any{"devices": []any{node, dev("Phone", phone, "192.168.1.30"), dev("Tablet", tablet, "")}}
	default:
		reply(w, map[string]string{"result": "_ErrorUnknownAction"})
		return
	}
	reply(w, map[string]any{"result": "OK", "output": out})
}
