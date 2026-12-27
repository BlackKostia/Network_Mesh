package pocket

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

type wgPeer struct {
	public, shared, endpoint string // keys in hex
	allowed                  []netip.Prefix
	keepalive                int
}

type wgConf struct {
	private string
	addrs   []netip.Prefix
	dns     []netip.AddrPort
	search  []string
	mtu     int
	peers   []wgPeer
}

func wgKey(s string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != 32 {
		return "", bad("wg_key")
	}
	return hex.EncodeToString(b), nil
}

func parsePrefix(s string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return netip.PrefixFrom(p.Addr().Unmap(), p.Bits()), nil
	}
	ip, err := netip.ParseAddr(s)
	return netip.PrefixFrom(ip, ip.BitLen()), err
}

// parseWireGuard reads the file that every WireGuard server gives out. What
// only makes sense on a computer, such as PostUp, is passed over.
func parseWireGuard(text string) (c wgConf, err error) {
	section := ""
	list := func(v string) (out []string) {
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(strings.Trim(line, "[]"))
			if section == "peer" {
				c.peers = append(c.peers, wgPeer{})
			} else if section != "interface" {
				return c, bad("wg_line", line)
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		if !ok || section == "" {
			return c, bad("not_wireguard")
		}
		if section == "interface" {
			switch k {
			case "privatekey":
				c.private, err = wgKey(v)
			case "address":
				for _, s := range list(v) {
					p, err := parsePrefix(s)
					if err != nil {
						return c, bad("wg_line", line)
					}
					c.addrs = append(c.addrs, p)
				}
			case "dns":
				for _, s := range list(v) {
					if ip, err := netip.ParseAddr(s); err == nil {
						c.dns = append(c.dns, netip.AddrPortFrom(ip.Unmap(), 53))
					} else if d := normalize(s); validDomain(d) {
						c.search = append(c.search, d)
					}
				}
			case "mtu":
				if c.mtu, err = strconv.Atoi(v); err != nil || c.mtu < 576 || c.mtu > 9000 {
					return c, bad("wg_line", line)
				}
			case "jc", "jmin", "jmax", "s1", "s2", "s3", "s4", "h1", "h2", "h3", "h4", "i1":
				// AmneziaWG looks the same and talks to its own servers only.
				return c, bad("wg_amnezia")
			}
		} else {
			p := &c.peers[len(c.peers)-1]
			switch k {
			case "publickey":
				p.public, err = wgKey(v)
			case "presharedkey":
				p.shared, err = wgKey(v)
			case "endpoint":
				host, port, serr := net.SplitHostPort(v)
				if n, perr := strconv.ParseUint(port, 10, 16); serr != nil || perr != nil || n == 0 || !validHost(normalize(host)) {
					return c, bad("wg_line", line)
				}
				p.endpoint = v
			case "allowedips":
				for _, s := range list(v) {
					n, err := parsePrefix(s)
					if err != nil {
						return c, bad("wg_line", line)
					}
					p.allowed = append(p.allowed, n.Masked())
				}
			case "persistentkeepalive":
				if v != "off" {
					if p.keepalive, err = strconv.Atoi(v); err != nil || p.keepalive < 0 || p.keepalive > 65535 {
						return c, bad("wg_line", line)
					}
				}
			}
		}
		if err != nil {
			return c, err
		}
	}
	if c.private == "" || len(c.addrs) == 0 || len(c.peers) == 0 {
		return c, bad("not_wireguard")
	}
	for _, p := range c.peers {
		if p.public == "" {
			return c, bad("not_wireguard")
		}
	}
	if c.mtu == 0 {
		c.mtu = 1280 // fits into every mobile network
	}
	return c, nil
}

// wgNet is a running WireGuard network.
type wgNet struct {
	tunnel
	conf    wgConf
	changed func()
	dev     atomic.Pointer[device.Device]
	cancel  context.CancelFunc
	kick    chan struct{}
	done    chan struct{}

	smu     sync.Mutex
	state   string
	errText string
	started time.Time // of the current attempt to reach the server
	rx, tx  int64
	asked   bool
	since   time.Time // of the first packet without an answer
	from    int64     // tx before it
}

func startWireGuard(n Net, changed func()) (*wgNet, error) {
	conf, err := parseWireGuard(n.Conf)
	if err != nil {
		return nil, err
	}
	u, err := newUstack(conf.mtu, nil)
	if err != nil {
		return nil, err
	}
	w := &wgNet{tunnel: tunnel{u: u}, conf: conf, changed: changed, state: stStarting, started: time.Now(), kick: make(chan struct{}, 1), done: make(chan struct{})}
	var nets []netip.Prefix
	var routes []route
	for _, p := range conf.peers {
		nets = append(nets, p.allowed...)
		for _, a := range p.allowed {
			routes = append(routes, route{dst: a})
		}
	}
	if err := w.apply(conf.addrs, nets, routes, conf.dns, conf.search); err != nil {
		u.shut()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	go w.run(ctx)
	return w, nil
}

func (w *wgNet) set(state, text string) {
	w.smu.Lock()
	same := w.state == state && w.errText == text
	w.state, w.errText = state, text
	w.smu.Unlock()
	if !same {
		if text != "" {
			state += ": " + text
		}
		w.logf("%s", state)
		w.changed()
	}
}

func (w *wgNet) status() Status {
	w.smu.Lock()
	defer w.smu.Unlock()
	return Status{State: w.state, Error: w.errText, IPs: w.ips(), Peers: []Peer{}}
}

// endpoints says where the servers are now. Their names are asked again after
// every change of the connection, for servers with a changing address.
func (w *wgNet) endpoints(ctx context.Context) (conf string, err error) {
	var b strings.Builder
	for _, p := range w.conf.peers {
		if p.endpoint == "" {
			continue
		}
		host, port, _ := net.SplitHostPort(p.endpoint)
		ips, lerr := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if lerr != nil || len(ips) == 0 {
			err = fmt.Errorf("%s: %w", host, errNoName)
			continue
		}
		ip := ips[0]
		if !hasIPv6() { // the phone may still get an address of that kind
			for _, i := range ips {
				if i.Unmap().Is4() {
					ip = i
					break
				}
			}
		}
		n, _ := strconv.Atoi(port)
		fmt.Fprintf(&b, "public_key=%s\nupdate_only=true\nendpoint=%s\n", p.public, netip.AddrPortFrom(ip.Unmap(), uint16(n)))
	}
	return b.String(), err
}

func (w *wgNet) run(ctx context.Context) {
	defer close(w.done)
	logger := &device.Logger{Verbosef: device.DiscardLogf, Errorf: w.logf}
	dev := device.NewDevice(newWgTun(w.u, w.conf.mtu), conn.NewDefaultBind(), logger)
	defer dev.Close()
	w.dev.Store(dev)
	var b strings.Builder
	fmt.Fprintf(&b, "private_key=%s\n", w.conf.private)
	for _, p := range w.conf.peers {
		fmt.Fprintf(&b, "public_key=%s\nreplace_allowed_ips=true\npersistent_keepalive_interval=%d\n", p.public, p.keepalive)
		if p.shared != "" {
			fmt.Fprintf(&b, "preshared_key=%s\n", p.shared)
		}
		for _, a := range p.allowed {
			fmt.Fprintf(&b, "allowed_ip=%s\n", a)
		}
	}
	err := dev.IpcSet(b.String())
	if err == nil {
		err = dev.Up()
	}
	if err != nil {
		w.set(stError, err.Error())
		<-ctx.Done()
		return
	}
	resolve := func() bool {
		lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		conf, err := w.endpoints(lctx)
		if conf != "" {
			dev.IpcSet(conf)
		}
		if err != nil && ctx.Err() == nil {
			w.logf("%v", err)
		}
		return err == nil
	}
	known, resolved := resolve(), time.Now()
	probed := time.Time{}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		shook, asked, mute := w.look(dev)
		// The server has two minutes for a new handshake once the phone wants
		// something. Without traffic there is none, which is no fault.
		quiet := mute || time.Since(shook) > 180*time.Second
		w.smu.Lock()
		since := time.Since(w.started)
		w.smu.Unlock()
		switch {
		case !quiet:
			w.set(stOn, "")
		case asked || shook.IsZero():
			if since > 12*time.Second {
				w.set(stNoAnswer, "")
			}
		}
		if (!known || quiet) && time.Since(resolved) > time.Minute {
			known, resolved = resolve(), time.Now()
		}
		// A quiet network is asked from time to time, so that the state on the
		// screen is true. Between that WireGuard sleeps and saves the battery.
		pause := 5 * time.Minute
		if since < 30*time.Second {
			pause = 5 * time.Second
		} else if shook.IsZero() || w.now() != stOn {
			pause = 30 * time.Second
		}
		if quiet && time.Since(probed) > pause {
			probed = time.Now()
			go w.knock(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-w.kick:
			w.smu.Lock()
			w.started = time.Now()
			w.smu.Unlock()
			// It keeps its port, which another program may have taken by now. The
			// second try takes any port; without it nothing would go out anymore.
			if err := dev.BindUpdate(); err != nil {
				w.logf("%v", err)
				if err = dev.BindUpdate(); err != nil {
					w.logf("%v", err)
				}
			}
			known, resolved, probed = resolve(), time.Now(), time.Time{}
			go w.knock(ctx)
		}
	}
}

func (w *wgNet) now() string {
	w.smu.Lock()
	defer w.smu.Unlock()
	return w.state
}

// knock sends something into the network, which makes WireGuard shake hands.
func (w *wgNet) knock(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for _, p := range w.conf.peers {
		for _, a := range p.allowed {
			ip := a.Addr()
			if a.Bits() == 0 {
				ip = w.conf.addrs[0].Masked().Addr().Next()
			} else if !a.IsSingleIP() {
				ip = ip.Next()
			}
			if ip == w.conf.addrs[0].Addr() {
				ip = ip.Next()
			}
			w.u.ping(ctx, ip) // whether somebody answers does not matter
			break
		}
	}
}

// look returns the time of the last handshake with any server, and whether the
// phone has sent something since the last answer. mute is a server that should
// have answered by now: it gets much more than keepalives, which need no answer,
// and WireGuard's own confirmation takes 10 seconds at most.
func (w *wgNet) look(dev *device.Device) (last time.Time, asked, mute bool) {
	text, err := dev.IpcGet()
	if err != nil {
		return
	}
	var rx, tx int64
	s := bufio.NewScanner(strings.NewReader(text))
	for s.Scan() {
		k, v, _ := strings.Cut(s.Text(), "=")
		n, _ := strconv.ParseInt(v, 10, 64)
		switch k {
		case "last_handshake_time_sec":
			if t := time.Unix(n, 0); n > 0 && t.After(last) {
				last = t
			}
		case "rx_bytes":
			rx += n
		case "tx_bytes":
			tx += n
		}
	}
	w.smu.Lock()
	defer w.smu.Unlock()
	if rx != w.rx {
		w.asked = false
	} else if tx > w.tx && !w.asked {
		w.asked, w.since, w.from = true, time.Now(), w.tx
	}
	w.rx, w.tx = rx, tx
	return last, w.asked, w.asked && tx-w.from >= 500 && time.Since(w.since) > 20*time.Second
}

func (w *wgNet) moved() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

func (w *wgNet) close() {
	w.cancel()
	<-w.done
	w.u.shut()
}

// wgTun is the inner side of WireGuard: packets to and from the stack.
type wgTun struct {
	u      *ustack
	mtu    int
	events chan tun.Event
	once   sync.Once
}

func newWgTun(u *ustack, mtu int) *wgTun {
	t := &wgTun{u: u, mtu: mtu, events: make(chan tun.Event, 1)}
	t.events <- tun.EventUp
	return t
}

func (t *wgTun) File() *os.File           { return nil }
func (t *wgTun) MTU() (int, error)        { return t.mtu, nil }
func (t *wgTun) Name() (string, error)    { return "pocket", nil }
func (t *wgTun) Events() <-chan tun.Event { return t.events }
func (t *wgTun) BatchSize() int           { return 1 }

func (t *wgTun) Close() error {
	t.once.Do(func() { t.u.shut(); close(t.events) })
	return nil
}

func (t *wgTun) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	b := t.u.next()
	if b == nil {
		return 0, os.ErrClosed
	}
	sizes[0] = copy(bufs[0][offset:], b)
	return 1, nil
}

func (t *wgTun) Write(bufs [][]byte, offset int) (int, error) {
	for _, b := range bufs {
		// The stack keeps what it gets, and WireGuard uses its buffers again.
		t.u.injectIP(append([]byte(nil), b[offset:]...))
	}
	return len(bufs), nil
}
