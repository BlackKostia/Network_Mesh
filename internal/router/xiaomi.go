package router

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// xiaomi is MiWiFi, the system of Xiaomi and Redmi routers. Its interface is
// not documented; this follows https://github.com/RACErace/MiWiFi-API.
type xiaomi struct {
	w     *web
	stok  string
	model string
}

var (
	miKey    = regexp.MustCompile(`key:\s*['"]([0-9a-f]{16,64})['"]`)
	miDevice = regexp.MustCompile(`deviceId\s*[=:]\s*['"]([0-9a-fA-F:]{12,17})['"]`)
)

type miInfo struct {
	Hardware string `json:"hardware"`
	Name     string `json:"routername"`
	New      int    `json:"newEncryptMode"`
	Inited   any    `json:"inited"`
	ID       string `json:"routerId"`
}

func (r *xiaomi) info(ctx context.Context) (v miInfo, ok bool) {
	a, err := r.w.do(ctx, "GET", "/cgi-bin/luci/api/xqsystem/init_info", nil)
	return v, err == nil && a.json(&v) == nil && v.Hardware != ""
}

func detectXiaomi(ctx context.Context, w *web, _ Login) bool {
	_, ok := (&xiaomi{w: w}).info(ctx)
	return ok
}

func openXiaomi(ctx context.Context, w *web, l *Login) (Router, error) {
	r := &xiaomi{w: w}
	info, _ := r.info(ctx)
	a, err := w.do(ctx, "GET", "/cgi-bin/luci/web", nil)
	if err != nil {
		return nil, err
	}
	key := miKey.FindSubmatch(a.body)
	if key == nil {
		return nil, odd("no key")
	}
	device := "00:00:00:00:00:00"
	if m := miDevice.FindSubmatch(a.body); m != nil {
		device = string(m[1])
	}
	hash := func(s string) string { h := sha1.Sum([]byte(s)); return hex.EncodeToString(h[:]) }
	if info.New == 1 {
		hash = sha256Hex
	}
	nonce := fmt.Sprintf("0_%s_%d_%d", device, time.Now().Unix(), rand.IntN(10000))
	form := url.Values{"username": {"admin"}, "logtype": {"2"}, "nonce": {nonce}, "password": {hash(nonce + hash(l.Password+string(key[1])))}}
	if a, err = w.do(ctx, "POST", "/cgi-bin/luci/api/xqsystem/login", []byte(form.Encode()), "Content-Type", formType); err != nil {
		return nil, err
	}
	var v struct {
		Code  int    `json:"code"`
		Token string `json:"token"`
	}
	if err := a.json(&v); err != nil {
		return nil, err
	}
	if v.Code != 0 || v.Token == "" {
		return nil, ErrPassword
	}
	r.stok = v.Token
	r.model = strings.TrimSpace("Xiaomi " + info.Hardware)
	return r, nil
}

func (r *xiaomi) get(ctx context.Context, path string, out any) error {
	a, err := r.w.do(ctx, "GET", "/cgi-bin/luci/;stok="+r.stok+"/api/"+path, nil)
	if err != nil {
		return err
	}
	var v struct {
		Code *int `json:"code"`
	}
	if a.json(&v) != nil || v.Code == nil || *v.Code != 0 {
		return odd(strings.SplitN(path, "?", 2)[0])
	}
	if out == nil {
		return nil
	}
	return a.json(out)
}

func (r *xiaomi) Model() string { return r.model }

func (r *xiaomi) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r.w.do(ctx, "GET", "/cgi-bin/luci/;stok="+r.stok+"/web/logout", nil)
	r.w.close()
}

func (r *xiaomi) Clients(ctx context.Context) ([]Client, error) {
	var v struct {
		List []struct {
			MAC    string          `json:"mac"`
			Name   string          `json:"name"`
			Oname  string          `json:"oname"`
			Online any             `json:"online"`
			IP     json.RawMessage `json:"ip"`
			Rights struct {
				WAN any `json:"wan"`
			} `json:"authority"`
		} `json:"list"`
	}
	if err := r.get(ctx, "misystem/devicelist", &v); err != nil {
		return nil, err
	}
	var out []Client
	for _, d := range v.List {
		c := Client{MAC: MAC(d.MAC), Name: named(d.Name, d.Oname), Online: fmt.Sprint(d.Online) == "1", Blocked: fmt.Sprint(d.Rights.WAN) == "0"}
		var ips []struct {
			IP string `json:"ip"`
		}
		if json.Unmarshal(d.IP, &ips); len(ips) > 0 {
			c.IP = validIP(ips[0].IP)
		}
		if c.MAC != "" {
			out = append(out, c)
		}
	}
	return out, nil
}

func (r *xiaomi) allow(ctx context.Context, mac, wan string) error {
	return r.get(ctx, "xqsystem/set_mac_filter?mac="+url.QueryEscape(strings.ToUpper(mac))+"&wan="+wan, nil)
}

func (r *xiaomi) Block(ctx context.Context, c Client, _ time.Time) (string, error) {
	return "", r.allow(ctx, c.MAC, "0")
}

func (r *xiaomi) Unblock(ctx context.Context, c Client, _ string) error {
	return r.allow(ctx, c.MAC, "1")
}
