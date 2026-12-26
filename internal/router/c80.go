package router

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// c80 is the protocol of Archer C64, C80, C24 and others. All goes to one
// address, as numbered blocks of text.
type c80 struct {
	w     *web
	aes   aesKey
	sign  rsaKey
	seq   int
	token string
	plain bool // the router takes no encrypted requests
	model string
}

// Both are in the page of every such router.
const (
	c80Letters = "yLwVl0zKqws7LgKPRQ84Mdt708T1qQ3Ha7xv3H7NyU84p21BriUWBU43odz3iP4rBL3cD02KZciXTysVXiV8" +
		"ngg6vL48rPJyAUw0HurW20xqxv9aYb4M9wK1Ae0wlro510qXeU07kV57fQMc8L6aLgMLwygtc0F10a0Dg70T" +
		"OoouyFhdysuRMO51yY5ZlOZZLEal1h0t9YQW0Ko7oBwmCAHoic4HYbUyVeU3sfQ1xtXcPcf1aT303wAQhv66qzW"
	c80Key = "RDpbLfCPsJZ7fiv"
)

func c80Mix(text, key, letters string) string {
	at := func(s string, i int) int {
		if r := []rune(s); i < len(r) {
			return int(r[i])
		}
		return 187
	}
	out := make([]byte, max(len([]rune(text)), len(key)))
	for i := range out {
		out[i] = letters[(at(text, i)^at(key, i))%len(letters)]
	}
	return string(out)
}

func (r *c80) send(ctx context.Context, code, asyn int, token bool, data string) (*answer, error) {
	u := "/?code=" + strconv.Itoa(code) + "&asyn=" + strconv.Itoa(asyn)
	if token {
		u += "&id=" + r.token
	}
	return r.w.do(ctx, "POST", u, []byte(data))
}

func isC80(ctx context.Context, w *web) bool {
	a, err := (&c80{w: w}).send(ctx, 2, 1, false, "0|1,0,0")
	return err == nil && a.status == http.StatusOK && strings.HasPrefix(string(a.body), "00000")
}

func c80Lines(b []byte) []string {
	return strings.Split(strings.ReplaceAll(strings.TrimRight(string(b), "\r\n"), "\r\n", "\n"), "\n")
}

func openC80(ctx context.Context, w *web, l *Login) (Router, error) {
	r := &c80{w: w, aes: newAES()}
	a, err := r.send(ctx, 2, 1, false, "")
	if err != nil {
		return nil, err
	}
	s := c80Lines(a.body)
	if len(s) < 5 || s[4] == "" {
		return nil, odd("no challenge")
	}
	token := url.QueryEscape(c80Mix(c80Mix(l.Password, c80Key, c80Letters), s[3], s[4]))
	r.token = strings.NewReplacer("+", "%20", "%21", "!", "%28", "(", "%29", ")", "%2A", "*").Replace(token)
	if a, err = r.send(ctx, 16, 0, false, "get"); err != nil {
		return nil, err
	}
	if s = c80Lines(a.body); len(s) < 4 {
		return nil, odd("no key")
	}
	var ok bool
	if r.sign, ok = parseRSA(s[2], s[1]); !ok {
		return nil, odd("a bad key")
	}
	if r.seq, err = strconv.Atoi(s[3]); err != nil {
		return nil, odd("a bad number")
	}
	key, err := r.sign.v15([]byte(r.aes.String()))
	if err != nil {
		return nil, err
	}
	for _, step := range []struct {
		code int
		data string
	}{{16, "set " + key}, {7, ""}} {
		if a, err = r.send(ctx, step.code, 0, true, step.data); err != nil {
			return nil, err
		}
		if a.status == http.StatusUnauthorized || a.status == http.StatusForbidden {
			return nil, ErrPassword
		} else if a.status != http.StatusOK {
			return nil, odd("sign in")
		}
	}
	info, err := r.blocks(ctx, "0|1,0,0")
	if err != nil {
		return nil, err
	}
	for _, line := range info["0|1,0,0"] {
		if v, ok := strings.CutPrefix(line, "modelName "); ok {
			r.model, _ = url.PathUnescape(v)
			r.model = named(r.model)
		}
	}
	return r, nil
}

func (r *c80) data(ctx context.Context, code, asyn int, text string) (string, error) {
	body := text
	if !r.plain {
		data, sign := r.aes.seal(text), ""
		for _, p := range chunks(r.aes.String()+"&s="+strconv.Itoa(r.seq+len(data)), 53) {
			x, err := r.sign.v15([]byte(p))
			if err != nil {
				return "", err
			}
			sign += x
		}
		body = "sign=" + sign + "\r\ndata=" + data
	}
	a, err := r.send(ctx, code, asyn, true, body)
	if err != nil {
		return "", err
	}
	s := string(a.body)
	switch {
	case a.status == http.StatusUnauthorized || a.status == http.StatusForbidden:
		return "", ErrPassword
	case a.status != http.StatusOK:
		return "", odd("status " + strconv.Itoa(a.status))
	case strings.HasPrefix(s, "00006") && !r.plain:
		r.plain = true
		return r.data(ctx, code, asyn, text)
	case strings.HasPrefix(s, "0000"):
		return s, nil
	}
	b, err := r.aes.open(s)
	return string(b), err
}

var c80Head = regexp.MustCompile(`(?m)^id (\d+\|\d+,\d+,\d+)\r?$`)

// blocks reads numbered blocks. Their lines are "name value" or, in a list,
// "name row value".
func (r *c80) blocks(ctx context.Context, ids ...string) (map[string][]string, error) {
	s, err := r.data(ctx, 2, 1, strings.Join(ids, "#"))
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	at := c80Head.FindAllStringSubmatchIndex(s, -1)
	for i, m := range at {
		end := len(s)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		out[s[m[2]:m[3]]] = c80Lines([]byte(strings.TrimLeft(s[m[1]:end], "\r\n")))
	}
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			return nil, odd("no block " + id)
		}
	}
	return out, nil
}

func c80Rows(lines []string) (out []map[string]string) {
	rows := map[int]map[string]string{}
	for _, line := range lines {
		f := strings.SplitN(line, " ", 3)
		if len(f) < 2 {
			continue
		}
		i, err := strconv.Atoi(f[1])
		if err != nil {
			continue
		}
		if rows[i] == nil {
			rows[i] = map[string]string{}
		}
		if len(f) == 3 {
			rows[i][f[0]] = f[2]
		}
	}
	n := []int{}
	for i := range rows {
		n = append(n, i)
	}
	slices.Sort(n)
	for _, i := range n {
		out = append(out, rows[i])
	}
	return out
}

const (
	c80Devices = "13|1,0,0"
	c80Leases  = "9|1,0,0" // models that have no 13
	c80Switch  = "58|1,0,0"
	c80Black   = "73|1,0,0"
)

func (r *c80) Model() string { return r.model }

func (r *c80) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r.send(ctx, 11, 0, true, "")
	r.w.close()
}

func (r *c80) control(ctx context.Context) (on, black bool, listed []Client, err error) {
	b, err := r.blocks(ctx, c80Switch, c80Black)
	if err != nil {
		return false, false, nil, &Error{Code: "rt_no_block"}
	}
	known := false
	black = true
	for _, line := range b[c80Switch] {
		name, v, _ := strings.Cut(line, " ")
		switch name {
		case "ctrlEnable":
			known, on = true, v == "1"
		case "isWhiteList":
			black = v != "1"
		}
	}
	if !known {
		return false, false, nil, &Error{Code: "rt_no_block"}
	}
	for _, row := range c80Rows(b[c80Black]) {
		if mac := MAC(row["mac"]); mac != "" {
			name, _ := url.PathUnescape(row["devName"])
			listed = append(listed, Client{MAC: mac, Name: named(name), Blocked: on && black})
		}
	}
	return on, black, listed, nil
}

func (r *c80) Clients(ctx context.Context) ([]Client, error) {
	b, err := r.blocks(ctx, c80Devices)
	id := c80Devices
	if err != nil {
		id = c80Leases
		if b, err = r.blocks(ctx, id); err != nil {
			return nil, err
		}
	}
	var out []Client
	for _, row := range c80Rows(b[id]) {
		mac, ip := MAC(row["mac"]), validIP(row["ip"])
		if mac == "" || ip == "" {
			continue
		}
		name, _ := url.PathUnescape(named(row["name"], row["hostName"]))
		out = append(out, Client{MAC: mac, IP: ip, Name: named(name), Online: id == c80Leases || row["online"] == "1"})
	}
	_, _, listed, err := r.control(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range listed {
		if i := slices.IndexFunc(out, func(o Client) bool { return o.MAC == c.MAC }); i >= 0 {
			out[i].Blocked = c.Blocked
		} else {
			out = append(out, c)
		}
	}
	return out, nil
}

func (r *c80) order(ctx context.Context, text string) error {
	s, err := r.data(ctx, 0, 0, text)
	if err == nil && !strings.HasPrefix(s, "00000") {
		err = odd(cut(s, 5))
	}
	return err
}

func (r *c80) Block(ctx context.Context, c Client, _ time.Time) (string, error) {
	on, black, rows, err := r.control(ctx)
	if err != nil {
		return "", err
	}
	_, listed := find(rows, c.MAC)
	if on && !black || !on && (len(rows) > 1 || len(rows) == 1 && !listed) {
		return "", ErrRules
	}
	if !listed {
		name := strings.ReplaceAll(url.QueryEscape(cut(named(c.Name, dashed(c.MAC)), 30)), "+", "%20")
		if err := r.order(ctx, "advanced bm -add list:black name:"+name+" mac:"+dashed(c.MAC)); err != nil {
			return "", err
		}
	}
	if !on {
		if err := r.order(ctx, "advanced bm -enable"); err != nil {
			return "", err
		}
		if !black {
			return "", r.order(ctx, "advanced bm -list black")
		}
	}
	return "", nil
}

func (r *c80) Unblock(ctx context.Context, c Client, _ string) error {
	_, _, rows, err := r.control(ctx)
	if err != nil {
		return err
	}
	if _, ok := find(rows, c.MAC); !ok {
		return nil
	}
	return r.order(ctx, "advanced bm rule -del list:black mac:"+dashed(c.MAC))
}
