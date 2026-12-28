package router

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Routers for the tests. They decode what the real ones would and answer as
// the open libraries for them expect; see TestLibraries.

const (
	fakeUser = "admin"
	fakePass = "pa ss+w&rd1"
	phone    = "02:11:22:33:44:55"
	tablet   = "02:aa:bb:cc:dd:ee"
)

// fake is the part that all share.
type fake struct {
	sync.Mutex
	blocked []string // in the order of the router's list
	on      bool     // whether the router looks at its list
	white   bool
	wrong   int // tries to sign in with a wrong password
	log     []string
}

func (f *fake) set(mac string, block bool) {
	i := slices.Index(f.blocked, mac)
	if block && i < 0 {
		f.blocked = append(f.blocked, mac)
	} else if !block && i >= 0 {
		f.blocked = slices.Delete(f.blocked, i, i+1)
	}
}

func body(r *http.Request) string { b, _ := io.ReadAll(r.Body); return string(b) }

func reply(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }

type private struct {
	rsaKey
	d *big.Int
}

func newPrivate(bits int) private {
	for {
		p, _ := rand.Prime(rand.Reader, bits/2)
		q, _ := rand.Prime(rand.Reader, bits/2)
		n, one := new(big.Int).Mul(p, q), big.NewInt(1)
		phi := new(big.Int).Mul(p.Sub(p, one), q.Sub(q, one))
		e := big.NewInt(65537)
		if d := new(big.Int).ModInverse(e, phi); d != nil && n.BitLen() == bits {
			return private{rsaKey{n, e, bits / 8}, d}
		}
	}
}

func (k private) pair() []string { return []string{fmt.Sprintf("%X", k.n), fmt.Sprintf("%06X", k.e)} }

// open decrypts blocks one after another.
func (k private) open(s string, oaep bool) string {
	b, err := hex.DecodeString(s)
	if err != nil || len(b)%k.size != 0 {
		return "?"
	}
	out := ""
	for c := range slices.Chunk(b, k.size) {
		m := new(big.Int).Exp(new(big.Int).SetBytes(c), k.d, k.n).FillBytes(make([]byte, k.size))
		if oaep {
			seed, db := m[1:21], m[21:]
			mask(seed, db)
			mask(db, seed)
			h := sha1.Sum(nil)
			if m[0] != 0 || string(db[:20]) != string(h[:]) {
				return "?"
			}
			_, text, _ := strings.Cut(string(db[20:]), "\x01")
			out += text
			continue
		}
		if m[0] != 0 || m[1] != 2 {
			return "?"
		}
		_, text, _ := strings.Cut(string(m[2:]), "\x00")
		out += text
	}
	return out
}

func parts(s string) map[string]string {
	out := map[string]string{}
	for _, p := range strings.Split(s, "&") {
		k, v, _ := strings.Cut(p, "=")
		out[k] = v
	}
	return out
}

// fakeTPLink is a router with LuCI.
type fakeTPLink struct {
	fake
	variant   string
	pwd, sign private
	seq       int
	aes       aesKey
	in        bool
}

func newTPLink(variant string) *fakeTPLink {
	f := &fakeTPLink{variant: variant, seq: 648511, pwd: newPrivate(1024), sign: newPrivate(512)}
	if variant == "plain" {
		f.pwd = newPrivate(2048)
	}
	f.sign = newPrivate(map[string]int{"sg": 512, "form": 512, "ax72": 512, "classic": 1024, "plain": 512}[variant])
	return f
}

func (f *fakeTPLink) hash() string {
	if f.variant == "classic" {
		h := md5.Sum([]byte(fakeUser + fakePass))
		return hex.EncodeToString(h[:])
	}
	return sha256Hex(fakeUser + fakePass)
}

func (f *fakeTPLink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	stok, form, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/cgi-bin/luci/;stok="), "/")
	if !ok || !strings.HasPrefix(r.URL.Path, "/cgi-bin/luci/;stok=") || r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	form += "?form=" + r.URL.Query().Get("form")
	text := body(r)
	sealed := func(v any) {
		b, _ := json.Marshal(v)
		if f.variant == "plain" || f.variant == "form" {
			w.Write(b)
			return
		}
		reply(w, obj{"data": f.aes.seal(string(b))})
	}
	good := func(data any) { sealed(obj{"success": true, "data": data, "others": obj{"max_rules": 64}}) }
	bad := func(code string) { sealed(obj{"success": false, "errorcode": code, "data": obj{}}) }
	switch form {
	case "login?form=keys":
		reply(w, obj{"success": true, "data": obj{"password": f.pwd.pair(), "mode": "router", "username": ""}})
		return
	case "login?form=auth":
		reply(w, obj{"success": true, "data": obj{"key": f.sign.pair(), "seq": f.seq}})
		return
	case "device_config?form=config":
		if f.variant == "sg" || f.variant == "form" {
			reply(w, obj{"success": true, "data": obj{"certification": []string{"SG CLS L1 STAGE2"}}})
		} else {
			w.WriteHeader(http.StatusForbidden)
		}
		return
	}
	login := form == "login?form=login"
	if !login && (stok != "f00d" || !f.in || !strings.Contains(r.Header.Get("Cookie"), "sysauth=cafe")) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	q, _ := url.ParseQuery(text)
	if f.variant == "form" && q.Has("sign") {
		bad("no such callback")
		return
	}
	if f.variant != "plain" && f.variant != "form" {
		data, sign := q.Get("data"), q.Get("sign")
		if login {
			p := parts(f.sign.open(sign, f.variant != "classic"))
			if p["s"] != strconv.Itoa(f.seq+len(data)) || p["h"] != f.hash() {
				f.wrong++
				w.WriteHeader(http.StatusForbidden)
				return
			}
			f.aes = aesKey{p["k"], p["i"]}
		} else if f.variant == "sg" {
			want := ""
			for _, c := range chunks("h="+sha256Hex(data)+"&s="+strconv.Itoa(f.seq+len(data)), 53) {
				m := hmac.New(sha256.New, []byte(f.aes.String()))
				m.Write([]byte(c))
				want += hex.EncodeToString(m.Sum(nil))
			}
			if sign != want {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		} else if p := parts(f.sign.open(sign, f.variant == "ax72")); p["h"] != f.hash() || p["s"] != strconv.Itoa(f.seq+len(data)) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		b, err := f.aes.open(data)
		if err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		text = string(b)
		q, _ = url.ParseQuery(text)
	}
	if login {
		if q.Get("operation") != "login" || f.pwd.open(q.Get("password"), false) != fakePass {
			f.wrong++
			bad("login failed")
			return
		}
		f.in = true
		w.Header().Set("Set-Cookie", "sysauth=cafe;path=/cgi-bin/luci")
		good(obj{"stok": "f00d"})
		return
	}
	// Older models read the address or JSON, newer ones a form.
	m := map[string]string{}
	if json.Unmarshal([]byte(text), &m) != nil {
		for k := range q {
			m[k] = q.Get(k)
		}
		for k := range r.URL.Query() { // a name in both places is refused
			if m[k] != "" {
				bad("invalid args")
				return
			}
			m[k] = r.URL.Query().Get(k)
		}
	}
	f.log = append(f.log, form+" "+m["operation"])
	onoff := map[bool]string{true: "on", false: "off"}
	mode := map[bool]string{true: "white", false: "black"}
	switch strings.TrimPrefix(form, "admin/") + " " + m["operation"] {
	case "status?form=all read":
		dev := func(mac, ip, name string) obj {
			return obj{"macaddr": dashed(mac), "ipaddr": ip, "hostname": name, "wire_type": "2.4G"}
		}
		good(obj{"access_devices_wired": obj{}, "access_devices_wireless_host": []obj{dev(phone, "192.168.0.10", "Phone")},
			"access_devices_wireless_guest": []obj{dev(tablet, "192.168.0.11", "")}, "lan_macaddr": "02-00-00-00-00-01",
			"wan_macaddr": "02-00-00-00-00-02", "lan_ipv4_ipaddr": "192.168.0.1"})
	case "firmware?form=upgrade read":
		good(obj{"model": "Archer Test", "hardware_version": "Archer Test v1.0", "firmware_version": "1"})
	case "access_control?form=enable read":
		good(obj{"enable": onoff[f.on]})
	case "access_control?form=enable write":
		f.on = m["enable"] == "on"
		good(m)
	case "access_control?form=mode read":
		good(obj{"access_mode": mode[f.white]})
	case "access_control?form=mode write":
		f.white = m["access_mode"] == "white"
		good(m)
	case "access_control?form=black_list load":
		if len(f.blocked) == 0 {
			good(obj{})
			return
		}
		rows := []obj{}
		for _, mac := range f.blocked {
			rows = append(rows, obj{"mac": dashed(mac), "name": "x"})
		}
		good(rows)
	case "access_control?form=black_list insert":
		var row luciRow
		if json.Unmarshal([]byte(m["new"]), &row) != nil || dashed(MAC(row.MAC)) != row.MAC {
			bad("invalid args")
			return
		}
		f.set(MAC(row.MAC), true)
		good(row)
	case "access_control?form=black_list remove":
		i, err := strconv.Atoi(m["index"])
		if err != nil || i >= len(f.blocked) || dashed(f.blocked[i]) != strings.ToUpper(m["key"]) {
			bad("invalid args")
			return
		}
		f.set(f.blocked[i], false)
		good(obj{})
	case "system?form=logout write":
		good(obj{})
		f.in = false
	default:
		bad("no such callback")
	}
}

// fakeC80 is an Archer C80.
type fakeC80 struct {
	fake
	key private
	seq int
	aes aesKey
	in  bool
}

func newC80() *fakeC80 { return &fakeC80{key: newPrivate(1024), seq: 123456} }

func (f *fakeC80) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	q, text := r.URL.Query(), body(r)
	if r.URL.Path != "/" || q.Get("code") == "" {
		http.NotFound(w, r)
		return
	}
	code := q.Get("code")
	const near, letters = "abcdefgh12345678", "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghij0123456789"
	if q.Get("id") == "" {
		switch {
		case code == "2" && text == "0|1,0,0":
			io.WriteString(w, "00000\r\nid 0|1,0,0\r\n")
		case code == "2":
			io.WriteString(w, "00007\r\n00004\r\n00000\r\n"+near+"\r\n"+letters+"\r\n")
		case code == "16" && text == "get":
			p := f.key.pair()
			io.WriteString(w, "00000\r\n"+p[1]+"\r\n"+p[0]+"\r\n"+strconv.Itoa(f.seq)+"\r\n")
		}
		return
	}
	if q.Get("id") != c80Mix(c80Mix(fakePass, c80Key, c80Letters), near, letters) {
		f.wrong++
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch code {
	case "16":
		p := parts(f.key.open(strings.TrimPrefix(text, "set "), false))
		f.aes = aesKey{p["k"], p["i"]}
		io.WriteString(w, "00000\r\n")
		return
	case "7":
		f.in = true
		io.WriteString(w, "00000\r\n")
		return
	case "11":
		f.in = false
		return
	}
	sign, data, _ := strings.Cut(strings.TrimPrefix(text, "sign="), "\r\ndata=")
	p := parts(f.key.open(sign, false))
	if !f.in || p["s"] != strconv.Itoa(f.seq+len(data)) || p["k"] != f.aes.key {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	b, _ := f.aes.open(data)
	text = string(b)
	f.log = append(f.log, text)
	bit := map[bool]string{true: "1", false: "0"}
	out := "00000"
	if code == "2" {
		for _, id := range strings.Split(text, "#") {
			out += "\r\nid " + id
			switch id {
			case "0|1,0,0":
				out += "\r\nmodelName Archer%20C80\r\nhardVer 1\r\nsoftVer 1"
			case "1|1,0,0":
				out += "\r\nmac 0 02-00-00-00-00-01\r\nmac 1 02-00-00-00-00-02"
			case "4|1,0,0":
				out += "\r\nip 192.168.0.1"
			case "23|1,0,0":
				out += "\r\nip 10.0.0.2\r\ngateway 10.0.0.1\r\nupTime 100\r\nstatus 1"
			case c80Devices:
				for i, mac := range []string{phone, tablet} {
					n := strconv.Itoa(i)
					out += "\r\nip " + n + " 192.168.0.1" + n + "\r\nmac " + n + " " + dashed(mac) + "\r\nname " + n + " Kid%20" + n + "\r\nonline " + n + " 1\r\ntype " + n + " 1\r\nup " + n + " 0\r\ndown " + n + " 0"
				}
				out += "\r\nip 2 0.0.0.0\r\nmac 2 00-00-00-00-00-00"
			case c80Switch:
				out += "\r\nctrlEnable " + bit[f.on] + "\r\nisWhiteList " + bit[f.white]
			case c80Black:
				for i, mac := range f.blocked {
					n := strconv.Itoa(i)
					out += "\r\ndevName " + n + " x\r\nmac " + n + " " + dashed(mac)
				}
				out += "\r\ndevName 9\r\nmac 9 00-00-00-00-00-00"
			}
		}
		out += "\r\n"
	} else {
		mac := MAC(text[max(0, len(text)-17):])
		switch {
		case text == "advanced bm -enable":
			f.on = true
		case text == "advanced bm -list black":
			f.white = false
		case strings.HasPrefix(text, "advanced bm -add list:black name:") && mac != "":
			f.set(mac, true)
		case strings.HasPrefix(text, "advanced bm rule -del list:black mac:"):
			f.set(mac, false)
		default:
			out = "00005"
		}
		out += "\r\n"
	}
	io.WriteString(w, f.aes.seal(out))
}

type fakeXiaomi struct {
	fake
	old bool // SHA-1
}

func (f *fakeXiaomi) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	const key = "a2ffa5c9be07488bbb04a3a47d3c5f6a"
	hash := sha256Hex
	if f.old {
		hash = func(s string) string { h := sha1.Sum([]byte(s)); return hex.EncodeToString(h[:]) }
	}
	path := strings.TrimPrefix(r.URL.Path, "/cgi-bin/luci/")
	if in, ok := strings.CutPrefix(path, ";stok=f00d/"); ok {
		path = "in/" + in
	}
	switch path {
	case "api/xqsystem/init_info":
		v := obj{"code": 0, "hardware": "RD03", "routername": "home", "inited": 1}
		if !f.old {
			v["newEncryptMode"] = 1
		}
		reply(w, v)
	case "web":
		io.WriteString(w, "<script>var Encrypt = { key: '"+key+"', iv: '64175472480004614961023454661220' }; var deviceId = '02:00:00:00:00:01';</script>")
	case "api/xqsystem/login":
		q, _ := url.ParseQuery(body(r))
		if q.Get("password") != hash(q.Get("nonce")+hash(fakePass+key)) || len(strings.Split(q.Get("nonce"), "_")) != 4 {
			f.wrong++
			reply(w, obj{"code": 401, "msg": "not auth"})
			return
		}
		reply(w, obj{"code": 0, "token": "f00d", "url": "/cgi-bin/luci/;stok=f00d/web/home"})
	case "in/api/misystem/devicelist":
		wan := func(mac string) int {
			if slices.Contains(f.blocked, mac) {
				return 0
			}
			return 1
		}
		reply(w, obj{"code": 0, "mac": "", "list": []obj{
			{"mac": strings.ToUpper(phone), "name": "Phone", "oname": "x", "online": 1, "ip": []obj{{"ip": "192.168.31.5"}}, "authority": obj{"wan": wan(phone), "lan": 1}},
			{"mac": strings.ToUpper(tablet), "name": "Tablet", "online": 0, "ip": []obj{}, "authority": obj{"wan": wan(tablet)}}}})
	case "in/api/xqsystem/set_mac_filter":
		f.set(MAC(r.FormValue("mac")), r.FormValue("wan") == "0")
		reply(w, obj{"code": 0})
	default:
		reply(w, obj{"code": 401, "msg": "Invalid token"})
	}
}

type fakeASUS struct {
	fake
	nv map[string]string
}

func newASUS() *fakeASUS {
	return &fakeASUS{nv: map[string]string{"productid": "RT-AX58U", "MULTIFILTER_ALL": "0", "MULTIFILTER_MAC": "", "MULTIFILTER_DEVICENAME": "",
		"MULTIFILTER_ENABLE": "", "MULTIFILTER_MACFILTER_DAYTIME_V2": ""}}
}

func (f *fakeASUS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	text, _ := url.PathUnescape(body(r))
	if r.URL.Path == "/Main_Login.asp" {
		io.WriteString(w, "<title>ASUS Login</title>")
		return
	}
	if r.URL.Path == "/login.cgi" {
		b, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(text, "login_authorization="))
		if string(b) != fakeUser+":"+fakePass {
			f.wrong++
			reply(w, obj{"error_status": "3"})
			return
		}
		w.Header().Set("Set-Cookie", "asus_token=cafe; HttpOnly;")
		reply(w, obj{"asus_token": "cafe"})
		return
	}
	if !strings.Contains(r.Header.Get("Cookie"), "asus_token=cafe") {
		reply(w, obj{"error_status": "2"})
		return
	}
	switch r.URL.Path {
	case "/appGet.cgi":
		out := obj{}
		if r.URL.Query().Get("hook") == "bwdpi_history()" {
			list := [][]string{}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			for i := (page - 1) * 50; i < page*50 && i < 70; i++ {
				list = append(list, []string{r.URL.Query().Get("client"), strconv.FormatInt(time.Now().Unix()-int64(i)*60, 10), fmt.Sprintf("www.site%d.com", i)})
			}
			reply(w, obj{"bwdpi_history": list})
			return
		}
		for _, h := range strings.Split(strings.TrimPrefix(text, "hook="), ";") {
			if name, ok := strings.CutPrefix(h, "nvram_get("); ok {
				name = strings.TrimSuffix(name, ")")
				out[name] = strings.NewReplacer("<", "&#60", ">", "&#62").Replace(f.nv[name])
			} else if h == "get_clientlist()" {
				dev := func(mac, ip, name, nick string) obj {
					return obj{"mac": strings.ToUpper(mac), "ip": ip, "name": name, "nickName": nick, "isOnline": "1", "isWL": "1"}
				}
				out["get_clientlist"] = obj{"maclist": []string{phone, tablet}, "ClientAPILevel": "5",
					strings.ToUpper(phone): dev(phone, "192.168.50.5", "android", "Phone"), strings.ToUpper(tablet): dev(tablet, "192.168.50.6", "Tablet", "")}
			}
		}
		reply(w, out)
	case "/applyapp.cgi":
		m := map[string]string{}
		if json.Unmarshal([]byte(text), &m) != nil || m["action_mode"] != "apply" || m["rc_service"] != "restart_firewall" {
			reply(w, obj{})
			return
		}
		for k, v := range m {
			if strings.HasPrefix(k, "MULTIFILTER") {
				f.nv[k] = v
			}
		}
		reply(w, obj{"modify": "1", "run_service": "restart_firewall"})
	}
}

type fakeKeenetic struct {
	fake
	registered []string
}

func (f *fakeKeenetic) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	c, _ := r.Cookie("sid")
	in := c != nil && c.Value == "in"
	if r.URL.Path == "/auth" && r.Method == "POST" {
		var v struct{ Login, Password string }
		json.Unmarshal([]byte(body(r)), &v)
		h := md5.Sum([]byte(fakeUser + ":Keenetic Test:" + fakePass))
		if c == nil || v.Login != fakeUser || v.Password != sha256Hex("CHALLENGE"+hex.EncodeToString(h[:])) {
			f.wrong++
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "in", Path: "/"})
		return
	}
	if !in {
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: "out", Path: "/"})
		w.Header().Set("X-NDM-Realm", "Keenetic Test")
		w.Header().Set("X-NDM-Challenge", "CHALLENGE")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/rci/show/version":
		reply(w, obj{"vendor": "Keenetic", "model": "Giga (KN-1012)", "title": "4.2"})
	case "/rci/show/ip/hotspot":
		var out []obj
		for i, mac := range []string{phone, tablet} {
			access := "permit"
			if slices.Contains(f.blocked, mac) {
				access = "deny"
			}
			out = append(out, obj{"mac": mac, "ip": "192.168.1.3" + strconv.Itoa(i), "hostname": "Kid", "name": "", "registered": slices.Contains(f.registered, mac), "access": access, "active": true})
		}
		reply(w, obj{"host": out})
	case "/rci/":
		var in []struct {
			Known struct{ Host struct{ Name, MAC string } }
			IP    struct {
				Hotspot struct {
					Host struct {
						MAC          string
						Deny, Permit bool
					}
				}
			}
			System any
		}
		json.Unmarshal([]byte(body(r)), &in)
		out := []obj{}
		for _, x := range in {
			state := "message"
			if m := x.Known.Host.MAC; m != "" {
				f.registered = append(f.registered, m)
			}
			if h := x.IP.Hotspot.Host; h.MAC != "" {
				if slices.Contains(f.registered, h.MAC) && h.Deny != h.Permit {
					f.set(h.MAC, h.Deny)
				} else {
					state = "error"
				}
			}
			out = append(out, obj{"status": []obj{{"status": state, "code": "1"}}})
		}
		reply(w, out)
	default:
		http.NotFound(w, r)
	}
}

// fakeMikroTik keeps the tables that the program uses. Its IDs are as in
// RouterOS.
type fakeMikroTik struct {
	fake
	n     int
	table map[string][]map[string]string
}

func newMikroTik() *fakeMikroTik {
	return &fakeMikroTik{table: map[string][]map[string]string{
		"ip/firewall/filter":     {{".id": "*0", "chain": "forward", "action": "passthrough", "dynamic": "true"}, {".id": "*1", "chain": "forward", "action": "accept", "dynamic": "false"}},
		"ip/firewall/connection": {{".id": "*a", "src-address": "192.168.88.5:1000"}, {".id": "*b", "src-address": "192.168.88.55:1000"}},
		"ip/dhcp-server/lease": {{".id": "*1", "mac-address": strings.ToUpper(phone), "address": "192.168.88.5", "host-name": "Phone", "status": "bound"},
			{".id": "*2", "mac-address": strings.ToUpper(tablet), "address": "192.168.88.6", "status": "waiting"}},
		"system/logging": {{".id": "*1", "topics": "info", "action": "memory", "prefix": ""}},
		"log": {
			{".id": "*1", "time": "2026-12-25 23:59:30", "message": "netmost: query from 192.168.88.5: #1 www.youtube.com. A"},
			{".id": "*2", "time": "23:58:30", "message": "netmost: query from 192.168.88.6: #2 roblox.com. AAAA"},
			{".id": "*3", "time": "23:58:31", "message": "netmost: done query: #2 roblox.com 1.2.3.4"},
			{".id": "*4", "time": "23:58:32", "message": "user admin logged in"},
			{".id": "*5", "time": "23:58:33", "message": "login failure for user query from 192.168.88.5: #1 forged.com. A"},
		},
		"ipv6/neighbor":            {{".id": "*1", "address": "2001:db8::5", "mac-address": strings.ToUpper(phone)}, {".id": "*2", "address": "2001:db8::55", "mac-address": strings.ToUpper(tablet)}},
		"ipv6/firewall/connection": {{".id": "*a", "src-address": "2001:db8::5"}, {".id": "*b", "src-address": "[2001:db8::5]:1000"}, {".id": "*c", "src-address": "2001:db8::55"}},
		"ipv6/firewall/filter":     {}, "system/scheduler": {},
	}}
}

func (f *fakeMikroTik) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	path, ok := strings.CutPrefix(r.URL.Path, "/rest/")
	if !ok {
		io.WriteString(w, "<title>RouterOS</title>")
		return
	}
	fail := func(code int, s string) { w.WriteHeader(code); reply(w, obj{"error": code, "detail": s}) }
	if u, p, _ := r.BasicAuth(); u != fakeUser || p != fakePass {
		f.wrong++
		fail(http.StatusUnauthorized, "")
		return
	}
	switch path {
	case "system/resource":
		reply(w, obj{"board-name": "hAP ax3", "version": "7.16"})
		return
	case "system/clock":
		reply(w, obj{"date": "2026-12-26", "time": "23:59:30"})
		return
	}
	id := ""
	rows, ok := f.table[path]
	if !ok {
		i := strings.LastIndexByte(path, '/')
		if i < 0 {
			fail(400, "no such command")
			return
		}
		path, id = path[:i], path[i+1:]
		rows = f.table[path]
	}
	at := func(id string) int {
		return slices.IndexFunc(rows, func(m map[string]string) bool { return m[".id"] == id })
	}
	switch r.Method {
	case "GET":
		reply(w, rows)
	case "DELETE":
		i := at(id)
		if i < 0 {
			fail(404, "no such item")
			return
		}
		f.table[path] = slices.Delete(rows, i, i+1)
		w.WriteHeader(http.StatusNoContent)
	case "PUT":
		m := map[string]string{}
		if json.Unmarshal([]byte(body(r)), &m) != nil {
			fail(400, "bad")
			return
		}
		i := len(rows)
		if b := m["place-before"]; b != "" {
			if i = at(b); i < 0 || rows[i]["dynamic"] == "true" {
				fail(400, "no such item")
				return
			}
			delete(m, "place-before")
		}
		f.n++
		m[".id"] = "*C" + strconv.Itoa(f.n)
		f.table[path] = slices.Insert(rows, i, m)
		w.WriteHeader(http.StatusCreated)
		reply(w, m)
	}
}

type fakeNetgear struct{ fake }

func (f *fakeNetgear) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	if r.URL.Path == "/currentsetting.htm" {
		io.WriteString(w, "Firmware=V1.0\r\nModel=R7000\r\n")
		return
	}
	text := body(r)
	v := fields([]byte(text))
	_, method, _ := strings.Cut(r.Header.Get("SOAPAction"), "#")
	f.log = append(f.log, method)
	out, code := "", "000"
	switch {
	case r.URL.Path != "/soap/server_sa/" && r.URL.Path != "/soap/server_sa":
		http.NotFound(w, r)
		return
	case method == "SOAPLogin":
		if v["Username"] != fakeUser || v["Password"] != fakePass {
			f.wrong++
			code = "401"
			break
		}
		w.Header().Set("Set-Cookie", "sess_id=cafe; Path=/SOAP; HttpOnly")
	case !strings.Contains(r.Header.Get("Cookie"), "sess_id=cafe"):
		code = "401"
	case method == "GetInfo":
		out = "<ModelName>R7000</ModelName><Description>Netgear</Description>"
	case method == "GetBlockDeviceEnableStatus":
		out = "<NewBlockDeviceEnable>" + map[bool]string{true: "1", false: "0"}[f.on] + "</NewBlockDeviceEnable>"
	case method == "GetAttachDevice":
		out = "<NewAttachDevice>2"
		for i, mac := range []string{phone, tablet} {
			how := "Allow"
			if slices.Contains(f.blocked, mac) {
				how = "Block"
			}
			out += fmt.Sprintf("@%d;192.168.1.1%d;Kid %d;%s;wireless;72;98;%s", i+1, i, i, strings.ToUpper(mac), how)
		}
		out += "</NewAttachDevice>"
	case method == "SetBlockDeviceByMAC":
		f.set(MAC(v["NewMACAddress"]), v["NewAllowOrBlock"] == "Block")
	}
	io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><soap-env:Envelope xmlns:soap-env="http://schemas.xmlsoap.org/soap/envelope/"><soap-env:Body><m:`+method+`Response xmlns:m="urn:x">`+out+`</m:`+method+`Response><ResponseCode>`+code+`</ResponseCode></soap-env:Body></soap-env:Envelope>`)
}

type fakeFritz struct{ fake }

func (f *fakeFritz) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	if r.URL.Path == "/tr64desc.xml" {
		io.WriteString(w, `<?xml version="1.0"?><root><device><modelName>FRITZ!Box 7590</modelName></device></root>`)
		return
	}
	text := body(r)
	p := map[string]string{}
	for _, m := range digestPart.FindAllStringSubmatch(r.Header.Get("Authorization"), -1) {
		p[m[1]] = m[2]
	}
	h := func(s string) string { x := md5.Sum([]byte(s)); return hex.EncodeToString(x[:]) }
	want := h(h(fakeUser+":F!Box SOAP-Auth:"+fakePass) + ":ABCDEF:" + p["nc"] + ":" + p["cnonce"] + ":auth:" + h("POST:"+r.URL.Path))
	if p["response"] != want || p["username"] != fakeUser {
		if p["response"] != "" {
			f.wrong++
		}
		w.Header().Set("WWW-Authenticate", `Digest realm="F!Box SOAP-Auth", nonce="ABCDEF", algorithm=MD5, qop="auth"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	v := fields([]byte(text))
	_, method, _ := strings.Cut(strings.Trim(r.Header.Get("SOAPAction"), `"`), "#")
	macs := []string{phone, tablet}
	out := ""
	host := func(i int) string {
		return "<NewIPAddress>192.168.178.2" + strconv.Itoa(i) + "</NewIPAddress><NewMACAddress>" + strings.ToUpper(macs[i]) + "</NewMACAddress><NewActive>1</NewActive><NewHostName>Kid</NewHostName>"
	}
	at := func() int { i, _ := strconv.Atoi(strings.TrimPrefix(v["NewIPv4Address"], "192.168.178.2")); return i }
	switch r.URL.Path + " " + method {
	case "/upnp/control/deviceinfo GetInfo":
		out = "<NewModelName>FRITZ!Box 7590</NewModelName>"
	case "/upnp/control/hosts GetHostNumberOfEntries":
		out = "<NewHostNumberOfEntries>2</NewHostNumberOfEntries>"
	case "/upnp/control/hosts GetGenericHostEntry":
		i, _ := strconv.Atoi(v["NewIndex"])
		out = host(i)
	case "/upnp/control/hosts GetSpecificHostEntry":
		out = host(slices.Index(macs, MAC(v["NewMACAddress"])))
	case "/upnp/control/x_hostfilter GetWANAccessByIP":
		out = "<NewDisallow>" + map[bool]string{true: "1", false: "0"}[slices.Contains(f.blocked, macs[at()])] + "</NewDisallow><NewWANAccess>granted</NewWANAccess>"
	case "/upnp/control/x_hostfilter DisallowWANAccessByIP":
		f.set(macs[at()], v["NewDisallow"] == "1")
	default:
		w.WriteHeader(500)
		return
	}
	io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:`+method+`Response xmlns:u="urn:x">`+out+`</u:`+method+`Response></s:Body></s:Envelope>`)
}

// fakeTPCGI is an older router that answers at /cgi. It is like the software
// of TL-WR845N V4: plain as 3.16, gdpr as 3.19.
type fakeTPCGI struct {
	fake
	variant string
	key     private
	aes     aesKey
	in      bool
	conn    string // the connection that has asked for the page once
	enable  string
	deny    string
	next    int
	rules   []tpItem
	hosts   []tpItem
}

func newTPCGI(variant string) *fakeTPCGI {
	f := &fakeTPCGI{variant: variant, key: newPrivate(512), enable: "0", deny: "0", next: 1}
	// The parental control, which is off, is there from the start.
	f.rules = []tpItem{{"100,0,0,0,0,0", map[string]string{"ruleName": "parentCtrl1", "internalHostRef": "childMac1", "enable": "1", "action": "0", "isParentCtrl": "1"}}}
	f.hosts = []tpItem{{"100,0,0,0,0,0", map[string]string{"entryName": "childMac1", "type": "1", "mac": "", "isParentCtrl": "1"}}}
	return f
}

func (f *fakeTPCGI) sign(s string) map[string]string {
	if f.variant != "raw" {
		return parts(f.key.open(s, false))
	}
	b, _ := hex.DecodeString(s)
	out := ""
	for c := range slices.Chunk(b, f.key.size) {
		m := new(big.Int).Exp(new(big.Int).SetBytes(c), f.key.d, f.key.n)
		out += strings.TrimRight(string(m.FillBytes(make([]byte, f.key.size))), "\x00")
	}
	return parts(out)
}

func (f *fakeTPCGI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	const seq = 777123
	text := body(r)
	if r.URL.Path != "/" && r.Header.Get("Referer") == "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	plain := f.variant == "plain"
	switch {
	case r.URL.Path == "/":
		// 3.19 lets in whoever asks for the page twice on one connection.
		f.in, f.conn = f.in || f.conn == r.RemoteAddr, r.RemoteAddr
		io.WriteString(w, `<script src="../js/oid_str.js" type="text/javascript"></script>`)
	case r.URL.Path == "/js/tpEncrypt.js" && !plain:
		n := "1"
		if f.variant == "raw" {
			n = "0"
		}
		io.WriteString(w, `return rsaEncrypt(plaintText,this.nn||nn,this.ee||ee,512,`+n+`)};`)
	case r.URL.Path == "/cgi/getParm" && !plain:
		p := f.key.pair()
		fmt.Fprintf(w, "[cgi]0\nvar ee=\"%s\";\nvar nn=\"%s\";\nvar seq=\"%d\";\n$.ret=0;\n[error]0\n", p[1], p[0], seq)
	case r.URL.Path == "/cgi" && plain:
		if r.Header.Get("Cookie") != "Authorization=Basic "+base64.StdEncoding.EncodeToString([]byte(fakeUser+":"+fakePass)) {
			f.wrong++
			io.WriteString(w, "[0,0,0,0,0,0]0\nmodelName=TL-WR845N\n[error]71111") // 3.16 tells its model to anybody
			return
		}
		io.WriteString(w, f.act(r.URL.RawQuery, text))
	case r.URL.Path == "/cgi_gdpr" && !plain:
		sign, data, _ := strings.Cut(strings.TrimSuffix(text, "\r\n"), "\r\ndata=")
		s := f.sign(strings.TrimPrefix(sign, "sign="))
		h := md5.Sum([]byte(fakeUser + fakePass))
		key := f.aes
		if s["key"] != "" {
			key = aesKey{s["key"], s["iv"]}
		}
		open, err := key.open(data)
		kinds, rest, _ := strings.Cut(string(open), "\r\n")
		if err != nil || s["s"] != strconv.Itoa(seq+len(data)) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if s["key"] != "" {
			if s["h"] != hex.EncodeToString(h[:]) || !strings.Contains(rest, "password="+fakePass+"\r\n") {
				f.wrong++
				c, _, _ := w.(http.Hijacker).Hijack() // without a header, as 3.19 does
				b := key.seal("$.ret=71233;\n[error]0\n")
				fmt.Fprintf(c, "%x\r\n%s\r\n0\r\n\r\n", len(b), b)
				c.Close()
				return
			}
			f.aes, f.in, f.conn = key, false, ""
			io.WriteString(w, key.seal("[cgi]0\n$.ret=0;\n[error]0"))
			return
		}
		if !f.in || s["h"] != hex.EncodeToString(h[:]) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		io.WriteString(w, key.seal(f.act(kinds, rest)))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeTPCGI) act(kinds, text string) string {
	var out strings.Builder
	lines := strings.Split(text, "\r\n")
	for i, k := range strings.Split(kinds, "&") {
		var attrs []string
		head, tail, ok := strings.Cut(lines[0], "]")
		_, count, _ := strings.Cut(tail, ",")
		n, _ := strconv.Atoi(count)
		if !ok || len(lines) < n+1 {
			return "[error]71014"
		}
		attrs, lines = lines[1:n+1], lines[n+1:]
		p := strings.Split(head[1:], "#")
		set := map[string]string{}
		for _, a := range attrs {
			k, v, _ := strings.Cut(a, "=")
			set[k] = v
		}
		show := func(at string, attr map[string]string) {
			fmt.Fprintf(&out, "[%s]%d\n", at, i)
			for k, v := range attr {
				out.WriteString(k + "=" + v + "\n")
			}
		}
		list := &f.rules
		if p[0] == "INTERNAL_HOST" {
			list = &f.hosts
		}
		switch k + p[0] {
		case "1IGD_DEV_INFO":
			show(tpTop, map[string]string{"modelName": "TL-WR845N"})
		case "5LAN_HOST_ENTRY":
			show("1,1,0,0,0,0", map[string]string{"MACAddress": strings.ToUpper(phone), "IPAddress": "192.168.0.100", "hostName": "Phone"})
			show("1,2,0,0,0,0", map[string]string{"MACAddress": strings.ToUpper(tablet), "IPAddress": "192.168.0.101", "hostName": ""})
		case "1FIREWALL":
			show(tpTop, map[string]string{"enable": f.enable, "defaultAction": f.deny})
		case "2FIREWALL":
			f.enable = set["enable"]
		case "5RULE", "5INTERNAL_HOST":
			for _, x := range *list {
				show(x.at, x.attr)
			}
		case "3RULE", "3INTERNAL_HOST":
			set["isParentCtrl"] = "0"
			at := strconv.Itoa(f.next) + ",0,0,0,0,0"
			f.next++
			*list = append(*list, tpItem{at, set})
			fmt.Fprintf(&out, "[%s]%d\n", at, i)
		case "4RULE", "4INTERNAL_HOST":
			*list = slices.DeleteFunc(*list, func(x tpItem) bool { return x.at == p[1] })
		case "8/cgi/logout":
			f.in = false
			out.WriteString("[cgi]" + strconv.Itoa(i) + "\n$.ret=0;\n")
		default:
			return "[error]71015"
		}
	}
	return out.String() + "[error]0"
}
