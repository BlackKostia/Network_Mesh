package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"slices"
	"time"

	"network-mesh/internal/owner"

	"tailscale.com/net/proxymux"
	"tailscale.com/net/socks5"
	"tailscale.com/types/logger"
)

// proxy is the local SOCKS5 and HTTP proxy. Both share one port, and each
// connection goes to the network that owns its destination.
type proxy struct {
	port   uint16
	ln     net.Listener
	http   *http.Server
	cancel context.CancelFunc
}

func startProxy(m *Manager, port uint16) (*proxy, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(m.ctx)
	socksLn, httpLn := proxymux.SplitSOCKSAndHTTP(owner.Only(ln))
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, dialTimeout)
		defer cancel()
		return m.Dial(ctx, network, addr)
	}
	ss := &socks5.Server{Logf: logger.Discard, Dialer: dial}
	hs := &http.Server{
		Handler:           httpProxy(ctx, m, port, dial),
		ReadHeaderTimeout: 30 * time.Second,
	}
	go ss.Serve(socksLn)
	go hs.Serve(httpLn)
	return &proxy{port: port, ln: ln, http: hs, cancel: cancel}, nil
}

func (p *proxy) close() {
	p.cancel()
	p.ln.Close()
	p.http.Close()
}

func httpProxy(ctx context.Context, m *Manager, port uint16, dial func(context.Context, string, string) (net.Conn, error)) http.Handler {
	rp := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.Header.Del("Proxy-Connection")
			r.Out.Header.Del("Proxy-Authorization")
		},
		// Without keep-alives every request is routed anew, so a kept connection
		// cannot outlive a change of the networks or of the settings.
		Transport: &http.Transport{DialContext: dial, DisableKeepAlives: true},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "Network_Mesh: "+err.Error(), http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodConnect:
			out, err := dial(r.Context(), "tcp", r.RequestURI)
			if err != nil {
				http.Error(w, "Network_Mesh: "+err.Error(), http.StatusBadGateway)
				return
			}
			in, buf, err := http.NewResponseController(w).Hijack()
			if err != nil {
				out.Close()
				return
			}
			in.SetDeadline(time.Time{})
			fmt.Fprint(in, "HTTP/1.1 200 OK\r\n\r\n")
			// The client may already have sent data after its request.
			if n := buf.Reader.Buffered(); n > 0 {
				b, _ := buf.Reader.Peek(n)
				out.Write(b)
			}
			relayTCP(ctx, in, func(context.Context) (net.Conn, error) { return out, nil }, &counters{})
		case r.URL.IsAbs():
			rp.ServeHTTP(w, r)
		case m != nil && r.URL.Path == "/proxy.pac":
			// The file names the user's devices. A web page could load it as a
			// script, but then the browser labels the request.
			if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "none" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
			w.Header().Set("Cache-Control", "no-store")
			fmt.Fprint(w, m.pac(port))
		default:
			http.NotFound(w, r)
		}
	})
}

// pac returns a proxy auto-configuration file that sends only addresses of the
// connected networks to the proxy.
func (m *Manager) pac(port uint16) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pacLocked(port)
}

// pacVersionLocked identifies the contents of the PAC file. Browsers reload
// the file only when its address changes, so the version goes into the address.
func (m *Manager) pacVersionLocked() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(m.pacLocked(m.cfg.Settings.ProxyPort))))[:12]
}

func (m *Manager) pacLocked(port uint16) string {
	suffixes := []string{"." + AliasZone}
	ips := map[string]bool{}
	names := map[string]bool{}
	nets := [][2]string{}
	for _, s := range m.cfg.Sites {
		if !s.Enabled {
			continue
		}
		if _, err := netip.ParseAddr(s.Host); err == nil {
			ips[s.Host] = true
		} else {
			names[s.Host] = true
			suffixes = append(suffixes, "."+s.Host)
		}
	}
	for _, p := range m.cfg.Profiles {
		if p.LastSuffix != "" {
			suffixes = append(suffixes, "."+p.LastSuffix)
		}
		c := m.conns[p.ID]
		if c == nil {
			continue
		}
		st, ok := c.running()
		if !ok {
			continue
		}
		for _, ps := range st.Peer {
			for _, ip := range ps.TailscaleIPs {
				if ownsIP(ip) {
					ips[ip.String()] = true
				}
			}
			if n := normalizeHost(ps.DNSName); n != "" && speaksFor(p, n) {
				names[n] = true
			}
			if !p.AcceptRoutes || ps.PrimaryRoutes == nil {
				continue
			}
			for _, r := range ps.PrimaryRoutes.All() {
				if r.Addr().Is4() && r.Bits() > 0 {
					mask := net.IP(net.CIDRMask(r.Bits(), 32)).String()
					nets = append(nets, [2]string{r.Addr().String(), mask})
				}
			}
		}
	}
	// The same networks must give the same file, see pacVersionLocked.
	slices.SortFunc(nets, func(a, b [2]string) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
	nets = slices.Compact(nets)
	js := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	return fmt.Sprintf(`var suffixes = %s, ips = %s, names = %s, nets = %s;
function FindProxyForURL(url, host) {
  host = host.toLowerCase().replace(/^\[|\]$/g, "");
  var proxy = "PROXY %s";
  if (ips[host] || names[host]) return proxy;
  for (var i = 0; i < suffixes.length; i++)
    if (host.slice(-suffixes[i].length) === suffixes[i]) return proxy;
  if (/^\d+\.\d+\.\d+\.\d+$/.test(host))
    for (var j = 0; j < nets.length; j++)
      if (isInNet(host, nets[j][0], nets[j][1])) return proxy;
  return "DIRECT";
}
`, js(suffixes), js(ips), js(names), js(nets), netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), port))
}
