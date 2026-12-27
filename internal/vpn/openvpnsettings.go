package vpn

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"network-mesh/internal/config"
	"network-mesh/internal/ovpn"
)

// These functions show the file of an OpenVPN connection as settings and put
// changed settings back into it. What the settings do not know stays as it is.

// ovItem is one line of a file, or a block such as <ca> with its lines.
type ovItem struct {
	raw   string
	w     []string
	block string
}

func ovItems(conf string) (out []ovItem) {
	block := ""
	for l := range strings.Lines(conf) {
		if block != "" {
			last := &out[len(out)-1]
			last.raw += l
			if strings.HasPrefix(strings.TrimSpace(l), "</"+block+">") {
				block = ""
			}
			continue
		}
		w := ovpn.Words(l)
		it := ovItem{raw: l, w: w}
		if len(w) == 1 && strings.HasPrefix(w[0], "<") && strings.HasSuffix(w[0], ">") {
			block = strings.Trim(w[0], "<>")
			it.block, it.w = block, nil
		}
		out = append(out, it)
	}
	return out
}

// is reports whether a line begins with these words.
func (i ovItem) is(words ...string) bool {
	return len(i.w) >= len(words) && slices.Equal(i.w[:len(words)], words)
}

// What a server sends and what the user can refuse. route-gateway is needed for
// all other routes, so the space after route matters.
var (
	pushedRoutes = []string{"route ", "route-ipv6 ", "redirect-"}
	pushedNames  = []string{"dhcp-option DNS", "dhcp-option DOMAIN", "dns "}
)

func (i ovItem) refuses(what []string) bool {
	return len(i.w) == 3 && i.w[0] == "pull-filter" && i.w[1] == "ignore" && slices.Contains(what, i.w[2])
}

// route reads a line such as "route 10.1.0.0 255.255.0.0". One with a name or a
// metric in it is left alone.
func (i ovItem) route() (string, bool) {
	if len(i.w) < 2 || len(i.w) > 4 {
		return "", false
	}
	var p netip.Prefix
	var err error
	via := ""
	switch i.w[0] {
	case "route":
		mask := "255.255.255.255"
		if len(i.w) > 2 {
			mask = i.w[2]
		}
		m, merr := netip.ParseAddr(mask)
		if merr != nil || !m.Is4() {
			return "", false
		}
		bits, b := 0, m.As4()
		n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
		for ; bits < 32 && n&(1<<31) != 0; bits++ {
			n <<= 1
		}
		if n != 0 {
			return "", false
		}
		p, err = netip.ParsePrefix(i.w[1] + "/" + strconv.Itoa(bits))
		if len(i.w) > 3 {
			via = i.w[3]
		}
	case "route-ipv6":
		p, err = netip.ParsePrefix(i.w[1])
		if len(i.w) > 3 {
			return "", false
		}
		if len(i.w) > 2 {
			via = i.w[2]
		}
	default:
		return "", false
	}
	if err != nil {
		return "", false
	}
	if via == "" {
		return p.String(), true
	}
	if _, err := netip.ParseAddr(via); err != nil {
		return "", false
	}
	return p.String() + " via " + via, true
}

func routeLine(s string) (string, error) {
	dest, via, _ := strings.Cut(s, " via ")
	p, err := prefix(dest)
	if err != nil {
		return "", err
	}
	if via != "" {
		via = " " + via
	}
	if p.Addr().Is6() {
		return "route-ipv6 " + p.Masked().String() + via + "\n", nil
	}
	m := ^uint32(0) << (32 - p.Bits())
	if p.Bits() == 0 {
		m = 0
	}
	mask := netip.AddrFrom4([4]byte{byte(m >> 24), byte(m >> 16), byte(m >> 8), byte(m)})
	return "route " + p.Masked().Addr().String() + " " + mask.String() + via + "\n", nil
}

// remotes joins the servers as "host:port:proto, ...".
func remotes(items []ovItem) string {
	var out []string
	add := func(w []string) {
		host := w[1]
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		out = append(out, strings.Join(append([]string{host}, w[2:]...), ":"))
	}
	for _, i := range items {
		if i.block == "connection" {
			for l := range strings.Lines(i.raw) {
				if x := (ovItem{w: ovpn.Words(l)}); x.is("remote") && len(x.w) > 1 {
					add(x.w)
				}
			}
		} else if i.is("remote") && len(i.w) > 1 {
			add(i.w)
		}
	}
	return strings.Join(out, ", ")
}

func remoteLines(s string) (string, error) {
	var out strings.Builder
	for _, one := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' }) {
		one = strings.TrimSpace(one)
		if one == "" {
			continue
		}
		host, rest := one, ""
		if h, r, ok := strings.Cut(strings.TrimPrefix(one, "["), "]"); ok && strings.HasPrefix(one, "[") {
			host, rest = h, strings.TrimPrefix(r, ":")
		} else if strings.Count(one, ":") <= 2 {
			host, rest, _ = strings.Cut(one, ":")
		}
		port, proto, _ := strings.Cut(rest, ":")
		if _, ok := server(host, "1194", ""); !ok {
			return "", bad("endpoint", one)
		}
		line := "remote " + host
		if port != "" {
			if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
				return "", bad("endpoint", one)
			}
			line += " " + port
		}
		if proto != "" {
			if !slices.Contains([]string{"udp", "udp4", "udp6", "tcp", "tcp4", "tcp6", "tcp-client", "tcp4-client", "tcp6-client"}, proto) {
				return "", bad("endpoint", one)
			}
			line += " " + proto
		}
		out.WriteString(line + "\n")
	}
	if out.Len() == 0 {
		return "", bad("endpoint", "")
	}
	return out.String(), nil
}

// openvpnSettings shows what a file says.
func openvpnSettings(name, conf string, login ovpn.Login) Settings {
	items := ovItems(onlyOpenVPN(conf, false))
	s := Settings{ID: "ovpn:" + name, Kind: "OpenVPN", Name: name, Basic: true, Metric: -1, Remote: remotes(items), User: login.User}
	var rest strings.Builder
	for _, i := range items {
		r, isRoute := i.route()
		switch {
		case i.block != "", len(i.w) == 0, i.is("remote"), i.is("auth-user-pass"), i.is("allow-deprecated-insecure-static-crypto"):
		case i.is("redirect-gateway"):
			s.Default = true
		case i.refuses(pushedRoutes):
			s.IgnoreRoutes = true
		case i.refuses(pushedNames):
			s.IgnoreDNS = true
		case isRoute:
			s.Routes = append(s.Routes, r)
		case len(i.w) == 3 && (i.is("dhcp-option", "DNS") || i.is("dhcp-option", "DNS6")):
			s.DNS = append(s.DNS, i.w[2])
		case len(i.w) == 3 && (i.is("dhcp-option", "DOMAIN") || i.is("dhcp-option", "DOMAIN-SEARCH")):
			s.Search = append(s.Search, i.w[2])
		default:
			rest.WriteString(i.raw)
		}
	}
	s.Text = rest.String()
	return s
}

func plainLines(text string) string { return strings.TrimSpace(strings.ReplaceAll(text, "\r", "")) }

// openvpnChanged puts changed settings into a file and its login. there reports
// whether a file stands beside it. As in a new file, nothing gets in that runs a
// program.
func openvpnChanged(name, conf string, login ovpn.Login, s Settings, there func(file string) bool) (string, ovpn.Login, error) {
	s.Name = name
	if err := s.check(); err != nil {
		return "", login, err
	}
	only := isOnlyOpenVPN(conf)
	items := ovItems(onlyOpenVPN(conf, false))
	was := openvpnSettings(name, conf, login)
	var out strings.Builder
	newRemote := strings.TrimSpace(s.Remote) != was.Remote
	asks := false
	for _, i := range items {
		asks = asks || i.is("auth-user-pass")
		switch {
		case i.block == "connection" || i.is("remote"):
			if !newRemote {
				out.WriteString(i.raw)
			}
		case i.block != "", i.is("auth-user-pass"), i.is("redirect-gateway") && s.Default: // which may have flags
			out.WriteString(i.raw)
		}
	}
	if newRemote {
		l, err := remoteLines(s.Remote)
		if err != nil {
			return "", login, err
		}
		out.WriteString(l)
	}
	if s.Default && !was.Default {
		out.WriteString("redirect-gateway def1\n")
	}
	for _, x := range []struct {
		on   bool
		what []string
	}{{s.IgnoreRoutes, pushedRoutes}, {s.IgnoreDNS, pushedNames}} {
		for _, w := range x.what {
			if x.on {
				out.WriteString(`pull-filter ignore "` + w + "\"\n")
			}
		}
	}
	for _, r := range s.Routes {
		l, err := routeLine(r)
		if err != nil {
			return "", login, err
		}
		out.WriteString(l)
	}
	for _, d := range s.DNS {
		out.WriteString("dhcp-option DNS " + d + "\n")
	}
	for _, d := range s.Search {
		out.WriteString("dhcp-option DOMAIN " + strings.TrimPrefix(d, "~") + "\n")
	}
	// Whoever may change where the connection leads, or how the server proves who
	// it is, must not get the saved passwords in this way.
	if newRemote || s.User != login.User || plainLines(s.Text) != plainLines(was.Text) {
		login.Password, login.Key = "", ""
	}
	if s.User != login.User || s.Password != "" {
		login.User = s.User
		if s.Password != "" || s.User == "" {
			login.Password = s.Password
		}
		if s.User != "" && !asks {
			out.WriteString("auth-user-pass\n")
		}
	}
	if s.CertPassword != "" {
		login.Key = s.CertPassword
	}
	for _, i := range ovItems(strings.ReplaceAll(s.Text, "\r", "")) {
		if i.block != "" {
			return "", login, bad("option", strings.TrimSpace(strings.SplitN(i.raw, "\n", 2)[0]))
		}
		out.WriteString(strings.TrimRight(i.raw, "\n") + "\n")
	}
	f, err := ovpn.Prepare(out.String(), func(file string) ([]byte, error) {
		if !ovpn.Plain(file) || !there(file) {
			return nil, &ovpn.MissingError{Name: file}
		}
		return nil, nil
	})
	if err != nil {
		return "", login, &config.Error{Code: "vpn_ovpn_file", Detail: err.Error()}
	}
	return onlyOpenVPN(f.Conf, only), login, nil
}
