package pocket

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	ovpn "github.com/sagernet/sing-openvpn"
)

type ovConf struct {
	options ovpn.ClientOptions
	// login means that the server wants a name and a password.
	login bool
}

// ovFiles are the directives that take a file, or its text between tags.
var ovFiles = []string{"ca", "cert", "key", "tls-auth", "tls-crypt", "tls-crypt-v2", "auth-user-pass", "crl-verify", "peer-fingerprint", "extra-certs", "dh", "secret", "pkcs12", "connection"}

// words splits a line as OpenVPN does: with quotes and comments.
func words(line string) (out []string) {
	var cur strings.Builder
	var quote rune
	in, escaped := false, false
	for _, r := range line {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped, in = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, in = r, true
		case r == ' ' || r == '\t' || r == '\r' || r == '\n':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		case (r == '#' || r == ';') && !in:
			return out
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}

func ovProto(p string) (string, error) {
	switch strings.ToLower(p) {
	case "udp", "udp4", "udp6":
		return "udp", nil
	case "tcp", "tcp4", "tcp6", "tcp-client", "tcp4-client", "tcp6-client":
		return "tcp", nil
	}
	return "", bad("ovpn_line", "proto "+p)
}

func maskBits(m string) (int, bool) {
	ip := net.ParseIP(m).To4()
	if ip == nil {
		return 0, false
	}
	ones, bits := net.IPMask(ip).Size()
	return ones, bits == 32
}

// parseOpenVPN reads an .ovpn file. It must hold its certificates, because a
// phone gives the app only the one file that the user picks. Directives that
// a phone has no use for are passed over.
func parseOpenVPN(text string) (c ovConf, err error) {
	blocks := map[string]string{}
	var lines [][]string
	tag, body := "", strings.Builder{}
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		trimmed := strings.TrimSpace(line)
		if tag != "" {
			if trimmed == "</"+tag+">" {
				if tag == "connection" {
					// Each block is one more server; what else it says is rare.
					for l := range strings.Lines(body.String()) {
						if w := words(l); len(w) > 1 && w[0] == "remote" {
							lines = append(lines, w)
						}
					}
				} else {
					blocks[tag] = body.String()
				}
				tag = ""
				body.Reset()
				continue
			}
			body.WriteString(strings.TrimRight(line, "\r\n") + "\n")
			continue
		}
		if name, ok := strings.CutPrefix(trimmed, "<"); ok && strings.HasSuffix(name, ">") {
			tag = strings.TrimSuffix(name, ">")
			if !slices.Contains(ovFiles, tag) {
				return c, bad("ovpn_line", trimmed)
			}
			continue
		}
		if w := words(line); len(w) > 0 {
			w[0] = strings.TrimPrefix(w[0], "--")
			lines = append(lines, w)
		}
	}
	if tag != "" {
		return c, bad("ovpn_line", "<"+tag+">")
	}
	o := &c.options
	o.KeyDirection = -1
	o.Tunnel.DevType = "tun"
	o.Transport.Protocol = "udp" // each server has its own
	proto, port := "udp", uint16(1194)
	type remote struct {
		host, port, proto string
	}
	var remotes []remote
	client := false
	for _, w := range lines {
		arg := func(i int) string {
			if i < len(w) {
				return w[i]
			}
			return ""
		}
		seconds := func(i int) (time.Duration, error) {
			n, err := strconv.ParseUint(arg(i), 10, 31)
			if err != nil {
				return 0, bad("ovpn_line", strings.Join(w, " "))
			}
			return time.Duration(n) * time.Second, nil
		}
		number := func(i int) (uint32, error) {
			n, err := strconv.ParseUint(arg(i), 10, 32)
			if err != nil {
				return 0, bad("ovpn_line", strings.Join(w, " "))
			}
			return uint32(n), nil
		}
		switch w[0] {
		case "client", "tls-client", "pull":
			client = true
		case "server", "mode":
			return c, bad("ovpn_server")
		case "dev", "dev-type":
			if strings.HasPrefix(arg(1), "tap") {
				return c, bad("ovpn_tap")
			}
		case "proto":
			proto, err = ovProto(arg(1))
		case "port", "rport":
			var n uint64
			if n, err = strconv.ParseUint(arg(1), 10, 16); err != nil || n == 0 {
				return c, bad("ovpn_line", strings.Join(w, " "))
			}
			port = uint16(n)
		case "remote":
			remotes = append(remotes, remote{arg(1), arg(2), arg(3)})
		case "remote-random":
			o.Transport.RemoteRandom = true
		case "explicit-exit-notify":
			o.Transport.ExplicitExitNotify = 1
		case "ca", "cert", "key", "tls-auth", "tls-crypt", "tls-crypt-v2", "crl-verify", "secret":
			if w[0] == "tls-auth" && arg(2) != "" {
				o.KeyDirection, err = strconv.Atoi(arg(2))
			}
			if blocks[w[0]] == "" && arg(1) != "[inline]" {
				return c, bad("ovpn_files", arg(1))
			}
		case "pkcs12":
			return c, bad("ovpn_pkcs12")
		case "key-direction":
			if o.KeyDirection, err = strconv.Atoi(arg(1)); err != nil || o.KeyDirection < 0 || o.KeyDirection > 1 {
				return c, bad("ovpn_line", strings.Join(w, " "))
			}
		case "auth-user-pass":
			c.login = true // a file with them does not exist on the phone
		case "auth-retry":
			// The app asks the user itself.
		case "static-challenge":
			o.Authentication.StaticChallenge, o.Authentication.StaticChallengeEcho = arg(1), arg(2) == "1"
		case "cipher":
			o.DataChannel.Cipher = arg(1)
		case "data-ciphers", "ncp-ciphers":
			for _, s := range strings.Split(arg(1), ":") {
				if s = strings.TrimPrefix(s, "?"); s != "" && s != "DEFAULT" {
					o.DataChannel.Ciphers = append(o.DataChannel.Ciphers, s)
				}
			}
		case "data-ciphers-fallback":
			o.DataChannel.FallbackCipher = arg(1)
		case "auth":
			o.DataChannel.Auth = arg(1)
		case "comp-lzo":
			if o.DataChannel.CompressionLZO = arg(1); arg(1) == "" {
				o.DataChannel.CompressionLZO = "adaptive"
			}
		case "compress":
			if o.DataChannel.Compression = arg(1); arg(1) == "" {
				o.DataChannel.Compression = "stub"
			}
		case "allow-compression":
			o.DataChannel.AllowCompression = arg(1)
		case "tun-mtu":
			o.DataChannel.MTU, err = number(1)
		case "fragment":
			o.DataChannel.Fragment, err = number(1)
		case "mssfix":
			if arg(1) == "" {
				break
			}
			if o.DataChannel.MSSFix, err = number(1); o.DataChannel.MSSFix == 0 {
				o.DataChannel.MSSFixDisabled = true
			} else {
				o.DataChannel.MSSFixMode = arg(2)
			}
		case "verify-x509-name":
			o.TLS.VerifyX509Name, o.TLS.VerifyX509Type = arg(1), arg(2)
			if arg(2) == "" {
				o.TLS.VerifyX509Type = "subject"
			}
		case "remote-cert-tls":
			o.TLS.RemoteCertificateTLS = arg(1)
		case "remote-cert-ku":
			o.TLS.RemoteCertificateKU = w[1:]
		case "remote-cert-eku":
			o.TLS.RemoteCertificateEKU = arg(1)
		case "ns-cert-type":
			o.TLS.NSCertificateType = arg(1)
		case "peer-fingerprint":
			if arg(1) != "[inline]" && arg(1) != "" {
				o.TLS.PeerFingerprint = append(o.TLS.PeerFingerprint, arg(1))
			}
		case "tls-version-min":
			o.TLS.VersionMin = arg(1)
		case "tls-version-max":
			o.TLS.VersionMax = arg(1)
		case "tls-cert-profile":
			o.TLS.CertificateProfile = arg(1)
		case "tls-cipher":
			o.TLS.Cipher = arg(1)
		case "tls-groups":
			o.TLS.Groups = arg(1)
		case "reneg-sec":
			if o.Timing.RenegotiationInterval, err = seconds(1); o.Timing.RenegotiationInterval == 0 {
				o.Timing.RenegotiationDisabled = true
			}
		case "ping":
			o.Timing.PingInterval, err = seconds(1)
		case "ping-restart":
			if o.Timing.PingRestart, err = seconds(1); o.Timing.PingRestart == 0 {
				o.Timing.PingRestartDisabled = true
			}
		case "keepalive":
			if o.Timing.PingInterval, err = seconds(1); err == nil {
				o.Timing.PingRestart, err = seconds(2)
			}
		case "route-nopull":
			o.Pull.RouteNoPull = true
		case "pull-filter":
			o.Pull.Filters = append(o.Pull.Filters, ovpn.PullFilter{Action: arg(1), Text: arg(2)})
		case "redirect-gateway":
			o.Tunnel.RedirectGateway, o.Tunnel.RedirectGatewayFlags = true, w[1:]
		case "route":
			bits, ok := 32, true
			if arg(2) != "" && arg(2) != "default" {
				bits, ok = maskBits(arg(2))
			}
			ip, perr := netip.ParseAddr(arg(1))
			if !ok || perr != nil {
				return c, bad("ovpn_line", strings.Join(w, " "))
			}
			o.Tunnel.Routes = append(o.Tunnel.Routes, ovpn.TunnelRoute{Prefix: netip.PrefixFrom(ip, bits).Masked()})
		case "route-ipv6":
			p, perr := netip.ParsePrefix(arg(1))
			if perr != nil {
				return c, bad("ovpn_line", strings.Join(w, " "))
			}
			o.Tunnel.Routes = append(o.Tunnel.Routes, ovpn.TunnelRoute{Prefix: p.Masked()})
		case "dhcp-option":
			o.Tunnel.DHCPOptions = append(o.Tunnel.DHCPOptions, strings.Join(w[1:], " "))
		case "ifconfig":
			ip, perr := netip.ParseAddr(arg(1))
			if perr != nil {
				return c, bad("ovpn_line", strings.Join(w, " "))
			}
			bits, ok := maskBits(arg(2))
			if !ok { // the other end of a line between two computers
				bits = 32
				if gw, gerr := netip.ParseAddr(arg(2)); gerr == nil {
					o.Tunnel.VPNGateway = gw
				}
			}
			o.Tunnel.LocalAddress = append(o.Tunnel.LocalAddress, netip.PrefixFrom(ip, bits))
		case "topology":
			o.Tunnel.Topology = arg(1)
		case "socks-proxy", "http-proxy":
			return c, bad("ovpn_proxy")
		}
		if err != nil {
			var e *Error
			if !errors.As(err, &e) {
				err = bad("ovpn_line", strings.Join(w, " "))
			}
			return c, err
		}
	}
	if len(remotes) == 0 || !client && blocks["secret"] == "" {
		return c, bad("not_openvpn")
	}
	for _, r := range remotes {
		m := ovpn.Remote{Host: normalize(r.host), Port: port, Protocol: proto}
		if !validHost(m.Host) {
			return c, bad("ovpn_line", "remote "+r.host)
		}
		if r.port != "" {
			n, err := strconv.ParseUint(r.port, 10, 16)
			if err != nil || n == 0 {
				return c, bad("ovpn_line", "remote "+r.host+" "+r.port)
			}
			m.Port = uint16(n)
		}
		if r.proto != "" {
			if m.Protocol, err = ovProto(r.proto); err != nil {
				return c, err
			}
		}
		o.Transport.Remotes = append(o.Transport.Remotes, m)
	}
	set := func(m *ovpn.Material, name string) {
		if blocks[name] != "" {
			m.Content = []byte(blocks[name])
		}
	}
	if strings.Contains(blocks["key"], "ENCRYPTED") {
		return c, bad("ovpn_key_password")
	}
	if blocks["pkcs12"] != "" {
		return c, bad("ovpn_pkcs12")
	}
	if blocks["secret"] != "" {
		o.Mode = ovpn.ModeStaticKey
		set(&o.StaticKey, "secret")
		return c, nil
	}
	o.Mode, o.Pull.Enabled = ovpn.ModeTLS, true
	set(&o.TLS.CertificateAuthority, "ca")
	set(&o.TLS.Certificate, "cert")
	set(&o.TLS.Key, "key")
	set(&o.TLS.Auth, "tls-auth")
	set(&o.TLS.Crypt, "tls-crypt")
	set(&o.TLS.CryptV2, "tls-crypt-v2")
	for _, f := range strings.Fields(blocks["peer-fingerprint"]) {
		o.TLS.PeerFingerprint = append(o.TLS.PeerFingerprint, f)
	}
	if u := strings.Fields(blocks["auth-user-pass"]); len(u) > 1 {
		c.login = true
		o.Authentication.Username, o.Authentication.Password = u[0], u[1]
	}
	// Newer servers choose from a list; older files name only one cipher.
	if o.DataChannel.Cipher != "" {
		if len(o.DataChannel.Ciphers) == 0 {
			o.DataChannel.Ciphers = []string{"AES-256-GCM", "AES-128-GCM", "CHACHA20-POLY1305"}
		}
		if !slices.Contains(o.DataChannel.Ciphers, o.DataChannel.Cipher) {
			o.DataChannel.Ciphers = append(o.DataChannel.Ciphers, o.DataChannel.Cipher)
		}
		if o.DataChannel.FallbackCipher == "" {
			o.DataChannel.FallbackCipher = o.DataChannel.Cipher
		}
		o.DataChannel.Cipher = ""
	}
	return c, nil
}

// ovNet is a running OpenVPN network.
type ovNet struct {
	tunnel
	changed func()
	client  *ovpn.Client
	ctx     context.Context
	cancel  context.CancelFunc

	smu     sync.Mutex
	state   string
	code    string
	errText string
	since   time.Time
}

func startOpenVPN(n Net, changed func()) (*ovNet, error) {
	conf, err := parseOpenVPN(n.Conf)
	if err != nil {
		return nil, err
	}
	o := conf.options
	if n.User != "" {
		o.Authentication.Username, o.Authentication.Password = n.User, n.Password
	}
	if conf.login && o.Authentication.Username == "" {
		return nil, bad("ovpn_login")
	}
	u, err := newUstack(1500, nil)
	if err != nil {
		return nil, err
	}
	v := &ovNet{tunnel: tunnel{u: u}, changed: changed, state: stStarting, since: time.Now()}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	o.Context, o.Logger = v.ctx, ovLog{&v.journal}
	o.Transport.DialContext = (&net.Dialer{Timeout: 15 * time.Second}).DialContext
	o.OnTunnelConfiguration = func(e ovpn.TunnelConfigurationEvent) error { return v.configure(e.Configuration) }
	if v.client, err = ovpn.NewClient(o); err == nil {
		err = v.client.Start()
	}
	if err != nil {
		v.cancel()
		u.shut()
		return nil, err
	}
	go v.read()
	go v.write()
	go v.watch()
	return v, nil
}

// configure applies what the server has pushed.
func (v *ovNet) configure(c ovpn.TunnelConfiguration) error {
	addrs := append(slices.Clone(c.LocalIPv4), c.LocalIPv6...)
	var nets []netip.Prefix
	var routes []route
	add := func(p netip.Prefix) {
		nets = append(nets, p)
		routes = append(routes, route{dst: p})
	}
	for _, a := range addrs {
		if !a.IsSingleIP() {
			add(a.Masked())
		}
	}
	if c.VPNGateway.IsValid() {
		add(netip.PrefixFrom(c.VPNGateway, c.VPNGateway.BitLen()))
	}
	for _, r := range append(slices.Clone(c.IPv4Routes), c.IPv6Routes...) {
		add(r.Prefix.Masked())
	}
	if c.RedirectGateway {
		add(netip.MustParsePrefix("0.0.0.0/0"))
		if len(c.LocalIPv6) > 0 && slices.Contains(c.RedirectGatewayFlags, "ipv6") {
			add(netip.MustParsePrefix("::/0"))
		}
	}
	var dns []netip.AddrPort
	for _, s := range c.DNSServers {
		dns = append(dns, s.Addresses...)
	}
	for _, ip := range c.DNS {
		dns = append(dns, netip.AddrPortFrom(ip, 53))
	}
	for i, a := range dns {
		if a.Port() == 0 {
			dns[i] = netip.AddrPortFrom(a.Addr(), 53)
		}
	}
	var names []string
	for _, d := range append(slices.Clone(c.SearchDomains), c.DNSRoutes...) {
		if d = normalize(d); validDomain(d) && !slices.Contains(names, d) {
			names = append(names, d)
		}
	}
	v.logf("addresses %v, networks %v", addrs, nets)
	err := v.apply(addrs, nets, routes, dns, names)
	v.changed()
	return err
}

func (v *ovNet) set(state, code, text string) {
	v.smu.Lock()
	same := v.state == state && v.code == code && v.errText == text
	if v.state != state {
		v.since = time.Now()
	}
	v.state, v.code, v.errText = state, code, text
	v.smu.Unlock()
	if !same {
		v.changed()
	}
}

func (v *ovNet) status() Status {
	v.smu.Lock()
	defer v.smu.Unlock()
	return Status{State: v.state, Code: v.code, Error: v.errText, IPs: v.ips(), Peers: []Peer{}}
}

func (v *ovNet) read() {
	for {
		b, err := v.client.ReadDataPacket(v.ctx)
		if err != nil {
			if v.ctx.Err() != nil {
				return
			}
			select { // between two sessions
			case <-v.ctx.Done():
				return
			case <-time.After(200 * time.Millisecond):
			}
			continue
		}
		v.u.injectIP(b)
	}
}

func (v *ovNet) write() {
	for {
		b := v.u.next()
		if b == nil {
			return
		}
		v.client.WriteDataPacket(b) // without a session the packet is lost, as on any network
	}
}

func (v *ovNet) watch() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		if v.client.Ready() {
			v.set(stOn, "", "")
		} else if c := v.client.PendingChallenge(); c != nil {
			switch c.Kind {
			case ovpn.ChallengeOpenURL:
				v.set(stError, "ovpn_page", c.URL)
			case ovpn.ChallengeCredentials:
				v.set(stError, "ovpn_password", c.PreviousError)
			default:
				v.set(stError, "ovpn_question", c.Message)
			}
		} else {
			ctx, cancel := context.WithTimeout(v.ctx, 10*time.Millisecond)
			err := v.client.WaitReady(ctx) // tells whether it has given up
			cancel()
			switch {
			case v.ctx.Err() != nil:
				return
			case errors.Is(err, ovpn.ErrAuthenticationFailed) || isAuthFailure(err):
				v.set(stError, "ovpn_password", "")
			case err != nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ovpn.ErrClientSuspended):
				v.set(stError, "", err.Error())
			default:
				v.smu.Lock()
				state, late := v.state, time.Since(v.since) > 20*time.Second
				v.smu.Unlock()
				if state == stOn || state == stError {
					v.set(stStarting, "", "")
				} else if late {
					v.set(stNoAnswer, "", "")
				}
			}
		}
		select {
		case <-v.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func isAuthFailure(err error) bool {
	var a *ovpn.AuthFailedTerminalError
	var b *ovpn.AuthTokenAuthenticationFailedError
	return errors.As(err, &a) || errors.As(err, &b)
}

func (v *ovNet) moved() { v.client.RestartSession() }

func (v *ovNet) close() {
	v.cancel()
	done := make(chan struct{})
	go func() { v.client.Close(); close(done) }()
	select { // it says goodbye to the server, which may be gone
	case <-done:
	case <-time.After(2 * time.Second):
	}
	v.u.shut()
}

// ovLog keeps what matters to a user. Debug lines may hold secrets.
type ovLog struct{ j *journal }

func (l ovLog) Trace(...any)                             {}
func (l ovLog) Debug(...any)                             {}
func (l ovLog) Info(a ...any)                            { l.j.logf("%s", fmt.Sprint(a...)) }
func (l ovLog) Warn(a ...any)                            { l.Info(a...) }
func (l ovLog) Error(a ...any)                           { l.Info(a...) }
func (l ovLog) Fatal(a ...any)                           { l.Info(a...) }
func (l ovLog) Panic(a ...any)                           { l.Info(a...) }
func (l ovLog) TraceContext(context.Context, ...any)     {}
func (l ovLog) DebugContext(context.Context, ...any)     {}
func (l ovLog) InfoContext(_ context.Context, a ...any)  { l.Info(a...) }
func (l ovLog) WarnContext(_ context.Context, a ...any)  { l.Info(a...) }
func (l ovLog) ErrorContext(_ context.Context, a ...any) { l.Info(a...) }
func (l ovLog) FatalContext(_ context.Context, a ...any) { l.Info(a...) }
func (l ovLog) PanicContext(_ context.Context, a ...any) { l.Info(a...) }
