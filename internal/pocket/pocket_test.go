package pocket

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	ovpn "github.com/sagernet/sing-openvpn"
	"golang.org/x/crypto/curve25519"
	"golang.org/x/net/dns/dnsmessage"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"network-mesh/internal/vault"
	"tailscale.com/net/netns"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

// labIP is where the test servers are. For the check on a phone, see lab_test.go,
// it is an address that the phone reaches.
var labIP = cmp.Or(os.Getenv("LAB_IP"), "127.0.0.1")

func init() { official = func(s string) bool { return true } } // the test servers give names in ts.net

// wire is a TUN device whose other end is an ordinary stack: the programs of
// the phone.
type wire struct {
	apps   *ustack
	closed chan struct{}
	in     chan []byte
	once   sync.Once
}

func (w *wire) Read(b []byte) (int, error) {
	select {
	case p := <-w.in:
		return copy(b, p), nil
	case <-w.closed:
		return 0, io.EOF
	}
}

func (w *wire) Write(b []byte) (int, error) {
	w.apps.injectIP(bytes.Clone(b))
	return len(b), nil
}

func (w *wire) Close() error { w.once.Do(func() { close(w.closed) }); return nil }

// phoneApps turns the VPN of m on and returns the stack that programs use.
func phoneApps(t *testing.T, m *Manager) *ustack {
	u, err := newUstack(tunMTU, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(u.shut)
	all := []route{{dst: netip.MustParsePrefix("0.0.0.0/0")}, {dst: netip.MustParsePrefix("::/0")}}
	if err := u.setup([]netip.Prefix{netip.PrefixFrom(selfAddr, 30), netip.PrefixFrom(self6, 128)}, all); err != nil {
		t.Fatal(err)
	}
	in := make(chan []byte, 1024)
	go func() {
		for {
			b := u.next()
			if b == nil {
				return
			}
			in <- b
		}
	}()
	m.SetTUN(&wire{apps: u, closed: make(chan struct{}), in: in})
	return u
}

// host is a computer in a test network: it says who it is on port 80, repeats
// UDP packets on port 7 and answers DNS questions about names in zone.
func host(t *testing.T, u *ustack, ip, who, zone string) {
	addr := tcpip.FullAddress{NIC: nic, Addr: tcpip.AddrFromSlice(netip.MustParseAddr(ip).AsSlice())}
	u.AddProtocolAddress(nic, tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: addr.Addr.WithPrefix()}, stack.AddressProperties{})
	addr.Port = 80
	ln, err := gonet.ListenTCP(u.Stack, addr, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	go serve(ln, who)
	addr.Port = 7
	pc, err := gonet.DialUDP(u.Stack, &addr, nil, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		b := make([]byte, 2000)
		for {
			n, a, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			pc.WriteTo(append([]byte(who+" "), b[:n]...), a)
		}
	}()
	addr.Port = 53
	dc, err := gonet.DialUDP(u.Stack, &addr, nil, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		b := make([]byte, 2000)
		for {
			n, a, err := dc.ReadFrom(b)
			if err != nil {
				return
			}
			var q dnsmessage.Message
			if q.Unpack(b[:n]) != nil {
				continue
			}
			q.Response = true
			if name := normalize(q.Questions[0].Name.String()); !within(name, zone) {
				q.RCode = dnsmessage.RCodeNameError
			} else if q.Questions[0].Type == dnsmessage.TypeA {
				q.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Questions[0].Name, Class: dnsmessage.ClassINET, TTL: 1}, Body: &dnsmessage.AResource{A: netip.MustParseAddr(ip).As4()}}}
			}
			out, _ := q.Pack()
			dc.WriteTo(out, a)
		}
	}()
}

func serve(ln net.Listener, who string) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			sc := bufio.NewScanner(c)
			for sc.Scan() {
				fmt.Fprintf(c, "%s %s\n", who, sc.Text())
			}
		}()
	}
}

func eventually(t *testing.T, what string, f func() error) {
	t.Helper()
	var err error
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if err = f(); err == nil {
			return
		}
	}
	t.Fatalf("%s: %v", what, err)
}

func say(u *ustack, network, addr string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := u.dial(ctx, network, netip.MustParseAddrPort(addr))
	if err != nil {
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	fmt.Fprintln(c, "hi")
	line, err := bufio.NewReader(c).ReadString('\n')
	return strings.TrimSpace(line), err
}

func expect(t *testing.T, u *ustack, network, addr, want string) {
	t.Helper()
	eventually(t, network+" "+addr, func() error {
		got, err := say(u, network, addr)
		if err == nil && got != want {
			err = fmt.Errorf("got %q, want %q", got, want)
		}
		return err
	})
}

// name asks the phone's name server, as every program does.
func name(u *ustack, host string, kind dnsmessage.Type) (string, dnsmessage.RCode, error) {
	n := dnsmessage.MustNewName(host + ".")
	q, _ := (&dnsmessage.Message{Header: dnsmessage.Header{ID: 77, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: n, Type: kind, Class: dnsmessage.ClassINET}}}).Pack()
	out := exchange(context.Background(), []netip.AddrPort{netip.AddrPortFrom(dnsAddr, 53)}, u.dial, q, false)
	var m dnsmessage.Message
	if err := m.Unpack(out); err != nil {
		return "", 0, err
	}
	for _, a := range m.Answers {
		if b, ok := a.Body.(*dnsmessage.AResource); ok {
			return netip.AddrFrom4(b.A).String(), 0, nil
		}
	}
	return "", m.RCode, nil
}

func waitName(t *testing.T, u *ustack, host string) (ip string) {
	t.Helper()
	eventually(t, "name "+host, func() (err error) {
		var code dnsmessage.RCode
		if ip, code, err = name(u, host, dnsmessage.TypeA); err == nil && ip == "" {
			err = fmt.Errorf("no address, %v", code)
		}
		return err
	})
	return ip
}

func call(t *testing.T, m *Manager, method string, args any) json.RawMessage {
	t.Helper()
	b, _ := json.Marshal(args)
	var out struct {
		OK    json.RawMessage `json:"ok"`
		Error *Error          `json:"error"`
	}
	if err := json.Unmarshal([]byte(m.Call(method, string(b))), &out); err != nil {
		t.Fatal(err)
	}
	if out.Error != nil {
		t.Fatalf("%s: %v", method, out.Error)
	}
	return out.OK
}

var testID, testKey = "0123456789abcdef", bytes.Repeat([]byte{7}, 32)

func newManager(t *testing.T, dir string) *Manager {
	m, err := New(dir, vault.With(dir, testID, testKey, nil))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func add(t *testing.T, m *Manager, n Net) string {
	t.Helper()
	var id string
	json.Unmarshal(call(t, m, "saveNet", n), &id)
	return id
}

func waitOn(t *testing.T, m *Manager, ids ...string) {
	t.Helper()
	eventually(t, "networks", func() error {
		for _, n := range m.State().Nets {
			for _, id := range ids {
				if n.ID == id && n.State != stOn {
					return fmt.Errorf("%s: %s %s %s", n.Name, n.State, n.Code, n.Error)
				}
			}
		}
		return nil
	})
}

func wgKeys() (private, public []byte) {
	private = make([]byte, 32)
	rand.Read(private)
	public, _ = curve25519.X25519(private, curve25519.Basepoint)
	return
}

// newWireGuard runs a WireGuard server and returns its stack and the file for
// the phone.
func newWireGuard(t *testing.T, addr, allowed, dns string) (*ustack, string, *device.Device) {
	sk, pk := wgKeys()
	csk, cpk := wgKeys()
	u, err := newUstack(1420, nil)
	if err != nil {
		t.Fatal(err)
	}
	u.setup(nil, []route{{dst: netip.MustParsePrefix("0.0.0.0/0")}})
	dev := device.NewDevice(newWgTun(u, 1420), conn.NewDefaultBind(), &device.Logger{Verbosef: device.DiscardLogf, Errorf: device.DiscardLogf})
	t.Cleanup(dev.Close)
	if err := dev.IpcSet(fmt.Sprintf("private_key=%s\npublic_key=%s\nallowed_ip=%s/32\n", hex.EncodeToString(sk), hex.EncodeToString(cpk), addr)); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	// It tells no port of its own choice without IPv6, and one that is free for
	// IPv4 may be taken for IPv6.
	port := 0
	for try := 0; ; try++ {
		free, err := net.ListenPacket("udp", labIP+":0")
		if err != nil {
			t.Fatal(err)
		}
		port = free.LocalAddr().(*net.UDPAddr).Port
		free.Close()
		if err = dev.IpcSet(fmt.Sprintf("listen_port=%d\n", port)); err == nil {
			break
		}
		if try == 9 {
			t.Fatal(err)
		}
	}
	b64 := base64.StdEncoding.EncodeToString
	return u, fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = %s/24\nDNS = %s\n\n[Peer] # office\nPublicKey = %s\nAllowedIPs = %s\nEndpoint = %s:%d\n", b64(csk), addr, dns, b64(pk), allowed, labIP, port), dev
}

func pemOf(kind string, b []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}))
}

// openvpnCerts makes the certificates of a server and a client.
func openvpnCerts() (ca1, cert, key, ccert, ckey string) {
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ca"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, _ := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	issue := func(cn string, use x509.ExtKeyUsage) (string, string) {
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{use}}
		der, _ := x509.CreateCertificate(rand.Reader, c, ca, &k.PublicKey, caKey)
		kb, _ := x509.MarshalPKCS8PrivateKey(k)
		return pemOf("CERTIFICATE", der), pemOf("PRIVATE KEY", kb)
	}
	ca1 = pemOf("CERTIFICATE", caDER)
	cert, key = issue("server", x509.ExtKeyUsageServerAuth)
	ccert, ckey = issue("phone", x509.ExtKeyUsageClientAuth)
	return
}

// newOpenVPN runs an OpenVPN server that asks for a password too.
func newOpenVPN(t *testing.T, push []netip.Prefix, domain string) (*ustack, string) {
	return newOpenVPNAt(t, "10.8.0", push, domain)
}

// newOpenVPNAt does so in another range of addresses.
func newOpenVPNAt(t *testing.T, at string, push []netip.Prefix, domain string) (*ustack, string) {
	caPEM, cert, key, ccert, ckey := openvpnCerts()
	secret := make([]byte, 256)
	rand.Read(secret)
	static := "-----BEGIN OpenVPN Static key V1-----\n"
	for i := 0; i < 256; i += 16 {
		static += hex.EncodeToString(secret[i:i+16]) + "\n"
	}
	static += "-----END OpenVPN Static key V1-----\n"
	pc, err := net.ListenPacket("udp", labIP+":0")
	if err != nil {
		t.Fatal(err)
	}
	gw := netip.MustParseAddr(at + ".1")
	s, err := ovpn.NewServer(ovpn.ServerOptions{
		Mode:        ovpn.ModeTLS,
		Transport:   ovpn.ServerTransportOptions{PacketConn: pc, Protocol: "udp"},
		DataChannel: ovpn.ServerDataChannelOptions{Ciphers: []string{"AES-256-GCM"}},
		TLS: ovpn.ServerTLSOptions{CertificateAuthority: ovpn.Material{Content: []byte(caPEM)}, Certificate: ovpn.Material{Content: []byte(cert)},
			Key: ovpn.Material{Content: []byte(key)}, Crypt: ovpn.Material{Content: []byte(static)}},
		Authentication: ovpn.ServerAuthenticationOptions{Authenticator: func(_ context.Context, u, p string) error {
			if u != "kostia" || p != "secret word" {
				return ovpn.ErrAuthenticationFailed
			}
			return nil
		}},
		Tunnel: ovpn.ServerTunnelOptions{AddressPools: []netip.Prefix{netip.MustParsePrefix(at + ".0/24")}, Topology: "subnet", LocalAddress: []netip.Prefix{netip.PrefixFrom(gw, 24)}, VPNGateway: gw},
		Push:   ovpn.ServerPushOptions{Routes: push, DNS: []netip.Addr{gw}, SearchDomains: []string{domain}},
		Logger: ovLog{&journal{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	u, err := newUstack(1500, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(u.shut)
	u.setup(nil, []route{{dst: netip.MustParsePrefix("0.0.0.0/0")}})
	go func() {
		for {
			p, err := s.ReadDataPacket(u.ctx)
			if err != nil {
				return
			}
			u.injectIP(p.Payload)
		}
	}()
	go func() {
		for b := u.next(); b != nil; b = u.next() {
			s.WriteDataPacketByDestination(b)
		}
	}()
	return u, fmt.Sprintf(`# a comment
client
dev tun
proto udp
remote %s %d
resolv-retry infinite
nobind
persist-key
remote-cert-tls server
cipher AES-256-GCM
auth-user-pass
verb 3
<ca>
%s</ca>
<cert>
%s</cert>
<key>
%s</key>
<tls-crypt>
%s</tls-crypt>
`, labIP, pc.LocalAddr().(*net.UDPAddr).Port, caPEM, ccert, ckey, static)
}

func newTailnet(t *testing.T, derp *tailcfg.DERPMap, domain string) string {
	c := &testcontrol.Server{DERPMap: derp, MagicDNSDomain: domain, Logf: logger.Discard, AllOnline: true, DNSConfig: &tailcfg.DNSConfig{Proxied: true}}
	ln, err := net.Listen("tcp", labIP+":0")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTPTestServer = httptest.NewUnstartedServer(c)
	c.HTTPTestServer.Listener.Close()
	c.HTTPTestServer.Listener = ln
	c.HTTPTestServer.Start()
	t.Cleanup(c.HTTPTestServer.Close)
	return c.HTTPTestServer.URL
}

func tailDevice(t *testing.T, server, name, who string) string {
	s := &tsnet.Server{Dir: t.TempDir(), Hostname: name, ControlURL: server, UserLogf: logger.Discard}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	if _, err := s.Up(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ln, err := s.Listen("tcp", ":80")
	if err != nil {
		t.Fatal(err)
	}
	go serve(ln, who)
	ip, _ := s.TailscaleIPs()
	return ip.String()
}

// All kinds at once, with the same addresses in two tailnets and in WireGuard
// and OpenVPN.
func TestAllAtOnce(t *testing.T) {
	netns.SetEnabled(false)
	derp := integration.RunDERPAndSTUN(t, logger.Discard, labIP)
	work, home := newTailnet(t, derp, "work-net.ts.net"), newTailnet(t, derp, "home-net.ts.net")
	tailDevice(t, work, "server", "ts work")
	tailDevice(t, home, "server", "ts home")
	wgU, wgFile, _ := newWireGuard(t, "10.50.0.2", "10.50.0.0/24", "10.50.0.5, office.example")
	host(t, wgU, "10.50.0.5", "wireguard", "office.example")
	ovU, ovFile := newOpenVPN(t, []netip.Prefix{netip.MustParsePrefix("10.50.0.0/24"), netip.MustParsePrefix("10.60.0.0/24")}, "plant.example")
	host(t, ovU, "10.8.0.1", "openvpn gateway", "plant.example")
	host(t, ovU, "10.50.0.5", "openvpn", "")
	host(t, ovU, "10.60.0.5", "openvpn 60", "")

	dir := t.TempDir()
	m := newManager(t, dir)
	apps := phoneApps(t, m)
	w := add(t, m, Net{Name: "Робота", Kind: KindTailscale, Server: work, Subnets: true})
	h := add(t, m, Net{Name: "Дім", Kind: KindTailscale, Server: home, Subnets: true})
	g := add(t, m, Net{Name: "Офіс", Kind: KindWireGuard, Conf: wgFile})
	o := add(t, m, Net{Name: "Завод", Kind: KindOpenVPN, Conf: ovFile, User: "kostia", Password: "secret word"})
	for _, x := range []struct{ net, host string }{{g, "10.50.0.5"}, {o, "10.50.0.5"}} {
		call(t, m, "saveDevice", Device{Name: "NAS", Net: x.net, Host: x.host})
	}
	call(t, m, "power", map[string]any{"on": true})
	waitOn(t, m, w, h, g, o)

	t.Run("by name", func(t *testing.T) {
		for host, want := range map[string]string{
			"server.work-net.ts.net": "ts work", "server.home-net.ts.net": "ts home",
			"server.robota.tsm": "ts work", "server.dim.tsm": "ts home", "server.tsm": "ts work",
			"nas.ofis.tsm": "wireguard", "nas.zavod.tsm": "openvpn", "nas.tsm": "wireguard",
			"10.50.0.5.zavod.tsm": "openvpn", "files.office.example": "wireguard", "files.plant.example": "openvpn gateway",
		} {
			ip := waitName(t, apps, host)
			if !pool.Contains(netip.MustParseAddr(ip)) {
				t.Errorf("%s has the address %s", host, ip)
			}
			expect(t, apps, "tcp", ip+":80", want+" hi")
		}
	})
	t.Run("by address", func(t *testing.T) {
		expect(t, apps, "tcp", "10.50.0.5:80", "wireguard hi") // the first one in the list
		expect(t, apps, "tcp", "10.60.0.5:80", "openvpn 60 hi")
		expect(t, apps, "udp", "10.60.0.5:7", "openvpn 60 hi")
		expect(t, apps, "udp", waitName(t, apps, "nas.ofis.tsm")+":7", "wireguard hi")
		call(t, m, "order", map[string]any{"ids": []string{o, g, w, h}})
		expect(t, apps, "tcp", "10.50.0.5:80", "openvpn hi")
		if c := m.State().Conflicts; len(c) != 1 || c[0].First != o || c[0].Second != g {
			t.Errorf("conflicts: %+v", c)
		}
	})
	t.Run("ping", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if err := apps.ping(ctx, netip.MustParseAddr("10.60.0.5")); err != nil {
			t.Error(err)
		}
		if err := apps.ping(ctx, netip.MustParseAddr(waitName(t, apps, "server.dim.tsm"))); err != nil {
			t.Error("tailscale:", err)
		}
		short, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if apps.ping(short, netip.MustParseAddr("198.18.200.200")) == nil {
			t.Error("a device that is not there answers")
		}
		call(t, m, "ping", map[string]any{"net": g, "host": "10.50.0.5"})
	})
	t.Run("nothing leaves another way", func(t *testing.T) {
		for _, a := range []string{"100.99.98.97:80", "8.8.8.8:53", "127.0.0.1:80", "198.18.200.200:80", "198.19.0.1:80", "192.168.55.5:80"} {
			if got, err := say(apps, "tcp", a); err == nil {
				t.Errorf("%s answers %q", a, got)
			}
		}
		if _, code, err := name(apps, "ghost.dim.tsm", dnsmessage.TypeA); err != nil || code != dnsmessage.RCodeNameError {
			t.Error(code, err)
		}
		call(t, m, "setNet", map[string]any{"id": o, "on": false})
		// The other network with the same addresses takes them only now.
		expect(t, apps, "tcp", "10.50.0.5:80", "wireguard hi")
		if _, err := say(apps, "tcp", "10.60.0.5:80"); err == nil {
			t.Error("a network that is off answers")
		}
		call(t, m, "setNet", map[string]any{"id": o, "on": true})
		waitOn(t, m, o)
	})
	t.Run("a long connection", func(t *testing.T) {
		c, err := apps.dial(t.Context(), "tcp", netip.MustParseAddrPort(waitName(t, apps, "nas.ofis.tsm")+":80"))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		r := bufio.NewReader(c)
		fmt.Fprintln(c, "one")
		r.ReadString('\n')
		m.Moved() // from Wi-Fi to the mobile network
		c.SetDeadline(time.Now().Add(20 * time.Second))
		fmt.Fprintln(c, "two")
		if line, err := r.ReadString('\n'); line != "wireguard two\n" {
			t.Errorf("after a move: %q, %v", line, err)
			// It happens on busy Macs, and nobody knows yet why.
			got, err := say(apps, "tcp", waitName(t, apps, "nas.ofis.tsm")+":80")
			t.Logf("a new connection: %q, %v", got, err)
			m.mu.Lock()
			w := m.running[g].network.(*wgNet)
			m.mu.Unlock()
			text, _ := w.dev.Load().IpcGet()
			for l := range strings.Lines(text) {
				if !strings.Contains(l, "key=") {
					t.Log(strings.TrimSpace(l))
				}
			}
			t.Log(w.logLines())
		}
		waitOn(t, m, w, h, g, o)
		expect(t, apps, "tcp", waitName(t, apps, "nas.zavod.tsm")+":80", "openvpn hi")
		call(t, m, "setNet", map[string]any{"id": g, "on": false})
		if _, err := r.ReadString('\n'); err == nil || errIsTimeout(err) {
			t.Errorf("a connection of a network that is off: %v", err)
		}
	})
	text, _ := os.ReadFile(dir + "/config.json")
	if !bytes.Contains(text, []byte("work-net.ts.net")) {
		t.Error("the names of a network are not remembered")
	}
}

func errIsTimeout(err error) bool {
	ne, ok := err.(net.Error)
	return ok && ne.Timeout()
}

// Everything goes through one network, and nothing past it while it is away.
func TestInternet(t *testing.T) {
	netns.SetEnabled(false)
	u, file, dev := newWireGuard(t, "10.50.0.2", "0.0.0.0/0", "10.50.0.1")
	host(t, u, "10.50.0.1", "router", "example.com")
	host(t, u, "93.184.216.34", "site", "")
	m := newManager(t, t.TempDir())
	apps := phoneApps(t, m)
	id := add(t, m, Net{Name: "VPN", Kind: KindWireGuard, Conf: file})
	call(t, m, "power", map[string]any{"on": true})
	waitOn(t, m, id)
	if _, err := say(apps, "tcp", "93.184.216.34:80"); err == nil {
		t.Error("the internet goes through a network that nobody has chosen for it")
	}
	call(t, m, "lockdown", map[string]any{"on": true})
	eventually(t, "everything comes here", func() error {
		if p, _ := m.WaitPlan(0); !slices.Contains(p.Routes, "0.0.0.0/0") {
			return fmt.Errorf("%v", p.Routes)
		}
		return nil
	})
	if w, err := m.pick(owner{}, netip.MustParseAddr("93.184.216.34")); err != nil || w.ctx != m.direct {
		t.Error("the usual way is closed:", err)
	}
	call(t, m, "internet", map[string]any{"id": id})
	expect(t, apps, "tcp", "93.184.216.34:80", "site hi")
	if ip := waitName(t, apps, "www.example.com"); ip != "10.50.0.1" {
		t.Error(ip)
	}
	if ip, code, err := name(apps, "www.example.com", dnsmessage.TypeAAAA); ip != "" || code != 0 || err != nil {
		t.Error("IPv6:", ip, code, err)
	}
	p, _ := m.WaitPlan(0)
	if s := strings.Join(p.Routes, " "); !strings.Contains(s, "0.0.0.0/0") || !strings.Contains(s, "::/0") {
		t.Error("routes:", s)
	}
	call(t, m, "setNet", map[string]any{"id": id, "on": false})
	eventually(t, "off", func() error {
		if s := m.State().Nets[0].State; s != stOff {
			return fmt.Errorf("%s", s)
		}
		return nil
	})
	if _, err := say(apps, "tcp", "93.184.216.34:80"); err == nil {
		t.Error("the internet goes past the VPN")
	}
	p, _ = m.WaitPlan(0)
	if s := strings.Join(p.Routes, " "); !strings.Contains(s, "0.0.0.0/0") {
		t.Error("the phone would go past the VPN:", s)
	}
	dev.Close()
	call(t, m, "setNet", map[string]any{"id": id, "on": true})
	eventually(t, "no answer", func() error {
		if s := m.State().Nets[0].State; s != stNoAnswer {
			return fmt.Errorf("%s", s)
		}
		return nil
	})
}

func TestWrongPassword(t *testing.T) {
	_, file := newOpenVPN(t, nil, "plant.example")
	m := newManager(t, t.TempDir())
	id := add(t, m, Net{Name: "Завод", Kind: KindOpenVPN, Conf: file})
	call(t, m, "power", map[string]any{"on": true})
	code := func(want string) {
		t.Helper()
		eventually(t, want, func() error {
			if n := m.State().Nets[0]; n.State != stError || n.Code != want {
				return fmt.Errorf("%s %s %s", n.State, n.Code, n.Error)
			}
			return nil
		})
	}
	code("ovpn_login")
	call(t, m, "saveNet", Net{ID: id, On: true, Name: "Завод", Kind: KindOpenVPN, Conf: file, User: "kostia", Password: "wrong"})
	code("ovpn_password")
	call(t, m, "saveNet", Net{ID: id, On: true, Name: "Завод", Kind: KindOpenVPN, Conf: file, User: "kostia", Password: "secret word"})
	waitOn(t, m, id)
}

// hostPrefixes are the addresses of the computer that runs the test.
func hostPrefixes(t *testing.T) (out []netip.Prefix) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().IsGlobalUnicast() {
			out = append(out, p)
		}
	}
	return out
}
