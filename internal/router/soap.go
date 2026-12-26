package router

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// fields reads all elements of an answer that hold only text.
func fields(b []byte) map[string]string {
	out := map[string]string{}
	d := xml.NewDecoder(strings.NewReader(string(b)))
	d.Strict = false
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	name, text := "", ""
	for {
		t, err := d.Token()
		if err != nil {
			return out
		}
		switch t := t.(type) {
		case xml.StartElement:
			name, text = t.Name.Local, ""
		case xml.CharData:
			text += string(t)
		case xml.EndElement:
			if t.Name.Local == name {
				out[name] = strings.TrimSpace(text)
			}
			name = ""
		}
	}
}

func escape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func soapArgs(args []string) string {
	var b strings.Builder
	for i := 0; i+1 < len(args); i += 2 {
		b.WriteString("<" + args[i] + ">" + escape(args[i+1]) + "</" + args[i] + ">")
	}
	return b.String()
}

// netgear speaks SOAP as the library pynetgear does.
type netgear struct {
	w      *web
	cookie string
	model  string
}

const netgearSession = "A7D88AE69687E58D9A00"

func (r *netgear) call(ctx context.Context, service, method string, args ...string) (map[string]string, error) {
	body := `<?xml version="1.0" encoding="utf-8" standalone="no"?>
<SOAP-ENV:Envelope xmlns:SOAPSDK1="http://www.w3.org/2001/XMLSchema" xmlns:SOAPSDK2="http://www.w3.org/2001/XMLSchema-instance" xmlns:SOAPSDK3="http://schemas.xmlsoap.org/soap/encoding/" xmlns:SOAP-ENV="http://schemas.xmlsoap.org/soap/envelope/">
<SOAP-ENV:Header><SessionID>` + netgearSession + `</SessionID></SOAP-ENV:Header>
<SOAP-ENV:Body><M1:` + method + ` xmlns:M1="urn:NETGEAR-ROUTER:service:` + service + `:1">` + soapArgs(args) + `</M1:` + method + `></SOAP-ENV:Body></SOAP-ENV:Envelope>`
	a, err := r.w.do(ctx, "POST", "/soap/server_sa/", []byte(body), "SOAPAction", "urn:NETGEAR-ROUTER:service:"+service+":1#"+method, "Content-Type", "multipart/form-data", "Cookie", r.cookie)
	if err != nil {
		return nil, err
	}
	if c := a.header.Get("Set-Cookie"); c != "" {
		r.cookie, _, _ = strings.Cut(c, ";")
	}
	v := fields(a.body)
	n, err := strconv.Atoi(v["ResponseCode"])
	if a.status == http.StatusUnauthorized || n == 401 {
		return nil, ErrPassword
	}
	if a.status != http.StatusOK || err != nil || n > 3 {
		return nil, odd(method)
	}
	return v, nil
}

func detectNetgear(ctx context.Context, w *web, _ Login) bool {
	for _, base := range netgearPorts(w.host) {
		a, err := w.do(ctx, "GET", base+"/currentsetting.htm", nil)
		if err == nil && a.status == http.StatusOK && strings.Contains(string(a.body), "Firmware=") {
			return true
		}
	}
	return false
}

func netgearPorts(host string) []string {
	return []string{"http://" + host, "https://" + host, "http://" + port(host, "5000"), "https://" + port(host, "5555")}
}

func openNetgear(ctx context.Context, w *web, l *Login) (Router, error) {
	r := &netgear{w: w}
	w.prefer(ctx, func(base string) bool {
		a, err := w.do(ctx, "GET", base+"/currentsetting.htm", nil)
		return err == nil && a.status == http.StatusOK && strings.Contains(string(a.body), "Firmware=")
	}, "https://"+port(l.Host, "5555"), "https://"+l.Host)
	bases := []string{"http://" + l.Host, "http://" + port(l.Host, "5000")}
	if w.secure {
		bases = []string{w.base}
	}
	var err error
	for _, base := range bases {
		w.base = base
		if _, err = r.call(ctx, "DeviceConfig", "SOAPLogin", "Username", l.User, "Password", l.Password); err == nil || err == ErrPassword {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	if r.cookie == "" {
		return nil, ErrPassword
	}
	v, err := r.call(ctx, "DeviceInfo", "GetInfo")
	if err != nil {
		return nil, err
	}
	r.model = "Netgear " + v["ModelName"]
	return r, nil
}

func (r *netgear) Model() string { return strings.TrimSpace(r.model) }
func (r *netgear) Close()        { r.w.close() }

func (r *netgear) Clients(ctx context.Context) ([]Client, error) {
	v, err := r.call(ctx, "DeviceInfo", "GetAttachDevice")
	if err != nil {
		return nil, err
	}
	var out []Client
	// "2@1;192.168.1.2;Phone;AA:BB:…;wireless;72;98;Allow@2;…"
	for _, e := range strings.Split(strings.ReplaceAll(v["NewAttachDevice"], "&lt;unknown&gt;", "unknown"), "@")[1:] {
		if f := strings.Split(e, ";"); len(f) >= 4 && MAC(f[3]) != "" {
			out = append(out, Client{MAC: MAC(f[3]), IP: validIP(f[1]), Name: named(strings.Trim(f[2], "<>")), Online: true, Blocked: len(f) > 7 && f[7] == "Block"})
		}
	}
	return out, nil
}

func (r *netgear) set(ctx context.Context, mac, how string) error {
	// Without this switch the router ignores the list. Turning it on could wake
	// rules that the user has forgotten.
	v, err := r.call(ctx, "DeviceConfig", "GetBlockDeviceEnableStatus")
	if err != nil {
		return &Error{Code: "rt_no_block"}
	}
	if v["NewBlockDeviceEnable"] != "1" {
		return &Error{Code: "rt_netgear"}
	}
	if _, err := r.call(ctx, "DeviceConfig", "ConfigurationStarted", "NewSessionID", netgearSession); err != nil {
		return err
	}
	_, err = r.call(ctx, "DeviceConfig", "SetBlockDeviceByMAC", "NewAllowOrBlock", how, "NewMACAddress", strings.ToUpper(mac))
	if _, e := r.call(ctx, "DeviceConfig", "ConfigurationFinished", "NewStatus", "ChangesApplied"); err == nil {
		err = e
	}
	return err
}

func (r *netgear) Block(ctx context.Context, c Client, _ time.Time) (string, error) {
	return "", r.set(ctx, c.MAC, "Block")
}
func (r *netgear) Unblock(ctx context.Context, c Client, _ string) error {
	return r.set(ctx, c.MAC, "Allow")
}

// fritz speaks TR-064, the documented interface of the FRITZ!Box.
type fritz struct {
	w          *web
	user, pass string
	model      string
}

func fritzBase(host string) string { return "http://" + port(host, "49000") }

func detectFritz(ctx context.Context, w *web, _ Login) bool {
	a, err := w.do(ctx, "GET", fritzBase(w.host)+"/tr64desc.xml", nil)
	return err == nil && a.status == http.StatusOK && strings.Contains(string(a.body), "<device>")
}

func openFritz(ctx context.Context, w *web, l *Login) (Router, error) {
	w.base = fritzBase(l.Host)
	r := &fritz{w: w, user: l.User, pass: l.Password}
	v, err := r.call(ctx, "deviceinfo", "dslforum-org", "DeviceInfo", "GetInfo")
	if err != nil {
		return nil, err
	}
	r.model = named(v["NewModelName"], "FRITZ!Box")
	return r, nil
}

var digestPart = regexp.MustCompile(`(\w+)="?([^",]*)"?`)

// call signs in with every request, by the digest that the router asks for.
func (r *fritz) call(ctx context.Context, path, org, service, method string, args ...string) (map[string]string, error) {
	path = "/upnp/control/" + path
	urn := "urn:" + org + ":service:" + service + ":1"
	body := []byte(`<?xml version="1.0" encoding="utf-8"?><s:Envelope s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/" xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:` +
		method + ` xmlns:u="` + urn + `">` + soapArgs(args) + `</u:` + method + `></s:Body></s:Envelope>`)
	head := []string{"Content-Type", `text/xml; charset="utf-8"`, "SOAPAction", urn + "#" + method}
	a, err := r.w.do(ctx, "POST", path, body, head...)
	if err != nil {
		return nil, err
	}
	if a.status == http.StatusUnauthorized {
		p := map[string]string{}
		for _, m := range digestPart.FindAllStringSubmatch(a.header.Get("WWW-Authenticate"), -1) {
			p[strings.ToLower(m[1])] = m[2]
		}
		if p["nonce"] == "" {
			return nil, odd("no challenge")
		}
		h := func(s string) string { x := md5.Sum([]byte(s)); return hex.EncodeToString(x[:]) }
		c := make([]byte, 8)
		rand.Read(c)
		cnonce := hex.EncodeToString(c)
		sum := h(h(r.user+":"+p["realm"]+":"+r.pass) + ":" + p["nonce"] + ":00000001:" + cnonce + ":auth:" + h("POST:"+path))
		user := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(r.user)
		auth := `Digest username="` + user + `", realm="` + p["realm"] + `", nonce="` + p["nonce"] + `", uri="` + path + `", response="` + sum + `", algorithm=MD5, qop=auth, nc=00000001, cnonce="` + cnonce + `"`
		if a, err = r.w.do(ctx, "POST", path, body, append(head, "Authorization", auth)...); err != nil {
			return nil, err
		}
		if a.status == http.StatusUnauthorized {
			return nil, ErrPassword
		}
	}
	v := fields(a.body)
	if a.status != http.StatusOK {
		return nil, odd(named(v["errorDescription"], method))
	}
	return v, nil
}

func (r *fritz) Model() string { return r.model }
func (r *fritz) Close()        { r.w.close() }

func (r *fritz) filter(ctx context.Context, method string, args ...string) (map[string]string, error) {
	return r.call(ctx, "x_hostfilter", "dslforum-org", "X_AVM-DE_HostFilter", method, args...)
}

func (r *fritz) Clients(ctx context.Context) ([]Client, error) {
	v, err := r.call(ctx, "hosts", "dslforum-org", "Hosts", "GetHostNumberOfEntries")
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(v["NewHostNumberOfEntries"])
	if err != nil {
		return nil, odd("hosts")
	}
	var out []Client
	for i := range min(n, 256) {
		h, err := r.call(ctx, "hosts", "dslforum-org", "Hosts", "GetGenericHostEntry", "NewIndex", strconv.Itoa(i))
		if err != nil {
			return nil, err
		}
		c := Client{MAC: MAC(h["NewMACAddress"]), IP: validIP(h["NewIPAddress"]), Name: named(h["NewHostName"]), Online: h["NewActive"] == "1"}
		if c.MAC == "" {
			continue
		}
		if c.IP != "" {
			if f, err := r.filter(ctx, "GetWANAccessByIP", "NewIPv4Address", c.IP); err == nil {
				c.Blocked = f["NewDisallow"] == "1"
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// set works by address, so it asks which one the device has now.
func (r *fritz) set(ctx context.Context, c Client, disallow string) error {
	h, err := r.call(ctx, "hosts", "dslforum-org", "Hosts", "GetSpecificHostEntry", "NewMACAddress", strings.ToUpper(c.MAC))
	ip := validIP(h["NewIPAddress"])
	if err != nil || ip == "" {
		return ErrUnknown
	}
	_, err = r.filter(ctx, "DisallowWANAccessByIP", "NewIPv4Address", ip, "NewDisallow", disallow)
	return err
}

func (r *fritz) Block(ctx context.Context, c Client, _ time.Time) (string, error) {
	return "", r.set(ctx, c, "1")
}
func (r *fritz) Unblock(ctx context.Context, c Client, _ string) error { return r.set(ctx, c, "0") }
