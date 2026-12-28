package vpn

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	wgconn "golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/windows/conf"
	"golang.zx2c4.com/wireguard/windows/ringlogger"
	"golang.zx2c4.com/wireguard/windows/tunnel/firewall"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"network-mesh/internal/netsetup"
)

// exitBoth is how the service of a tunnel ends that would take the whole
// internet while another WireGuard network has it: with both, nothing works.
const exitBoth = 0x4e4d0001

// clash is what a connection shares with others that are turned on.
type clash struct {
	addrs []netip.Addr // own addresses
	port  bool
}

func (c clash) any() bool { return len(c.addrs) > 0 || c.port }

// clashes compares a connection with the adapters that are there and with the
// other connections. When the computer starts they all come at once, so who gives
// way is settled beforehand: one for chosen programs always does, also if the other
// is off now, and else the later one by name. With its real address, one for
// programs would also draw that network's devices to itself.
func clashes(name string, c *conf.Config) (out clash) {
	taken := map[netip.Addr]bool{}
	for a, adapter := range addressesOfAdapters() {
		taken[a] = !strings.EqualFold(adapter, name)
	}
	ports := false
	beside := func(other string) {
		text, err := readWireGuard(other)
		if err != nil {
			return
		}
		o, err := conf.FromWgQuick(text, other)
		if err != nil {
			return
		}
		for _, a := range o.Interface.Addresses {
			taken[a.Addr()] = true
		}
		ports = ports || o.Interface.ListenPort == c.Interface.ListenPort
	}
	names, only := owned()
	mine := slices.Contains(only, name)
	for _, other := range names {
		if strings.EqualFold(other, name) {
			continue
		}
		on, _ := state(ownService + other)
		if mine || on && !slices.Contains(only, other) && strings.ToLower(other) < strings.ToLower(name) {
			beside(other)
		}
	}
	// WireGuard's own program cannot give way.
	eachService(wgService, func(s string) error {
		if other := strings.TrimPrefix(s, wgService); !isOwned(other) {
			beside(other)
		}
		return nil
	})
	for _, a := range c.Interface.Addresses {
		if taken[a.Addr()] {
			out.addrs = append(out.addrs, a.Addr())
		}
	}
	if p := c.Interface.ListenPort; p != 0 && callsAll(c) {
		out.port = ports || !freePort(p)
	}
	return out
}

// callsAll reports whether this computer calls all peers, so that nobody has to
// know its port.
func callsAll(c *conf.Config) bool {
	for i := range c.Peers {
		if c.Peers[i].Endpoint.IsEmpty() {
			return false
		}
	}
	return true
}

func freePort(p uint16) bool {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{Port: int(p)})
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// addressesOfAdapters lists the addresses of all adapters that are on, with the
// names of the adapters.
func addressesOfAdapters() map[netip.Addr]string {
	out := map[netip.Addr]string{}
	l, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, winipcfg.GAAFlagDefault)
	if err != nil {
		return out
	}
	for _, i := range l {
		if i.OperStatus != winipcfg.IfOperStatusUp {
			continue
		}
		for a := i.FirstUnicastAddress; a != nil; a = a.Next {
			if ip, ok := netip.AddrFromSlice(a.Address.IP()); ok {
				out[ip.Unmap()] = i.FriendlyName()
			}
		}
	}
	return out
}

// closesAll reports whether a connection closes all other ways, by the same rule
// as WireGuard for Windows.
func closesAll(c *conf.Config) bool {
	if c.Interface.TableOff || len(c.Peers) != 1 {
		return false
	}
	for _, p := range c.Peers[0].AllowedIPs {
		if p.Bits() == 0 {
			return true
		}
	}
	return false
}

// takesAll reports whether a connection takes the whole internet, also as two
// halves.
func takesAll(c *conf.Config) bool {
	for i := range c.Peers {
		for _, p := range c.Peers[i].AllowedIPs {
			if p.Bits() <= 1 && p.Addr().Is4() {
				return !c.Interface.TableOff
			}
		}
	}
	return false
}

// otherWhole returns a running WireGuard network that has the whole internet.
func otherWhole(name string) string {
	for _, n := range netsetup.Whole() {
		if !strings.EqualFold(n, name) {
			return n
		}
	}
	return ""
}

// arrange prepares a connection for those that are left to chosen programs. One
// that has the whole internet must not close the others' ways then, and may do
// so again when they are gone.
func arrange(name string) error {
	if isOnly(name) {
		return nil
	}
	opened := slices.Contains(registered(openedValue), name)
	if besideOnly(name) == opened || !opened && slices.Contains(registered(sharedValue), name) {
		return nil
	}
	if opened {
		return errors.Join(asSystem(name, "unshare"), register(openedValue, name, false))
	}
	if err := asSystem(name, "share"); err != nil {
		return err
	}
	if !slices.Contains(registered(sharedValue), name) {
		return nil // it takes less, so nothing was changed
	}
	return register(openedValue, name, true)
}

// besideOnly reports whether another connection is on that is left to chosen
// programs.
func besideOnly(name string) (yes bool) {
	eachService("", func(s string) error {
		for _, prefix := range []string{ownService, wgService} {
			if other, ok := strings.CutPrefix(s, prefix); ok && !strings.EqualFold(other, name) && isOnly(other) {
				yes = true
			}
		}
		return nil
	})
	return yes
}

// makeWay starts those again that close the way of a connection which has just
// been turned on for chosen programs. See arrange.
func makeWay(name string) (err error) {
	if !isOnly(name) {
		return nil
	}
	for _, other := range netsetup.Greedy() {
		if !strings.EqualFold(other, name) && nameRE.MatchString(other) && wireguardFile(other) != "" {
			err = errors.Join(err, restartWireGuard(other))
		}
	}
	return err
}

// refusal ends the service at once with a code.
type refusal uint32

func (r refusal) Execute([]string, <-chan svc.ChangeRequest, chan<- svc.Status) (bool, uint32) {
	return true, uint32(r)
}

// cell runs a connection without WireGuard's driver, in this program: its
// adapter has stand-ins for the addresses that another one has. Its keys stay in
// this service, as with the driver.
type cell struct {
	name   string
	conf   *conf.Config
	shares clash
}

func (s *cell) Execute(_ []string, asked <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.StartPending}
	if file, err := conf.LogFile(true); err == nil { // where WireGuard's own library writes, too
		ringlogger.InitGlobalLogger(file, "CELL")
	}
	log.SetPrefix("[" + s.name + "] ")
	end, err := s.start()
	defer func() {
		st <- svc.Status{State: svc.StopPending}
		if end != nil {
			end()
		}
	}()
	if err != nil {
		log.Print(err)
		var no windows.Errno
		if errors.As(err, &no) && no != 0 {
			return false, uint32(no)
		}
		return false, uint32(windows.ERROR_GEN_FAILURE)
	}
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for c := range asked {
		switch c.Cmd {
		case svc.Stop, svc.Shutdown:
			return false, 0
		case svc.Interrogate:
			st <- c.CurrentStatus
		}
	}
	return false, 0
}

// start returns what ends the connection, also if it could not start.
func (s *cell) start() (func(), error) {
	var undo []func()
	end := func() {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}
	exe, err := installed()
	if err != nil {
		return end, err
	}
	if err := netsetup.FetchWintun(exe, 40*time.Second); err != nil {
		return end, err
	}
	if err := s.conf.ResolveEndpoints(); err != nil {
		return end, err
	}
	used := addressesOfAdapters()
	list := map[netip.Addr]netip.Addr{}
	addrs := make([]netip.Prefix, len(s.conf.Interface.Addresses))
	copy(addrs, s.conf.Interface.Addresses)
	for _, own := range s.shares.addrs {
		a := standIn(s.name, own, func(a netip.Addr) bool { by, ok := used[a]; return ok && !strings.EqualFold(by, s.name) })
		if !a.IsValid() {
			return end, windows.ERROR_OBJECT_ALREADY_EXISTS
		}
		used[a], list[own] = "", a
		for i, p := range addrs {
			if p.Addr() == own {
				addrs[i] = netip.PrefixFrom(a, a.BitLen())
			}
		}
	}
	mtu := int(s.conf.Interface.MTU)
	if mtu == 0 {
		mtu = 1420
	}
	sum := sha256.Sum256([]byte("Network_Mesh cell " + strings.ToLower(s.name)))
	guid := windows.GUID{Data1: uint32(sum[0])<<24 | uint32(sum[1])<<16 | uint32(sum[2])<<8 | uint32(sum[3]),
		Data2: uint16(sum[4])<<8 | uint16(sum[5]), Data3: uint16(sum[6])<<8 | uint16(sum[7]), Data4: [8]byte(sum[8:16])}
	t, err := tun.CreateTUNWithRequestedGUID(s.name, &guid, mtu)
	if err != nil {
		return end, err
	}
	luid := winipcfg.LUID(t.(*tun.NativeTun).LUID())
	bind := wgconn.NewDefaultBind()
	dev := device.NewDevice(newCelled(t, list), bind, device.NewLogger(device.LogLevelError, s.name+": "))
	undo = append(undo, dev.Close) // and the adapter
	port := s.conf.Interface.ListenPort
	if s.shares.port {
		port = 0
	}
	if err := dev.IpcSet(uapi(s.conf, port)); err != nil {
		return end, err
	}
	// Before anything can go out: what WireGuard for Windows does with one that
	// takes everything.
	if err := firewall.EnableFirewall(uint64(luid), !closesAll(s.conf), s.conf.Interface.DNS); err != nil {
		return end, err
	}
	undo = append(undo, firewall.DisableFirewall)
	if err := dev.Up(); err != nil {
		return end, err
	}
	for _, f := range []winipcfg.AddressFamily{windows.AF_INET, windows.AF_INET6} {
		if err := s.configure(luid, f, addrs, mtu); err != nil {
			return end, err
		}
	}
	stop, err := s.follow(luid, bind)
	undo = append(undo, stop)
	return end, err
}

func (s *cell) configure(luid winipcfg.LUID, f winipcfg.AddressFamily, addrs []netip.Prefix, mtu int) error {
	mine := func(a netip.Addr) bool { return a.Is4() == (f == windows.AF_INET) }
	var own []netip.Prefix
	for _, a := range addrs {
		if mine(a.Addr()) {
			own = append(own, a)
		}
	}
	var routes []*winipcfg.RouteData
	whole := false
	next := netip.IPv4Unspecified()
	if f == windows.AF_INET6 {
		next = netip.IPv6Unspecified()
	}
	seen := map[netip.Prefix]bool{}
	for i := range s.conf.Peers {
		for _, p := range s.conf.Peers[i].AllowedIPs {
			if p = p.Masked(); mine(p.Addr()) && !seen[p] {
				seen[p] = true
				routes = append(routes, &winipcfg.RouteData{Destination: p, NextHop: next})
				whole = whole || p.Bits() == 0
			}
		}
	}
	if len(own) == 0 && len(routes) == 0 {
		return nil
	}
	return retried(func() error {
		if len(own) > 0 {
			if err := luid.SetIPAddressesForFamily(f, own); err != nil {
				return fmt.Errorf("addresses: %w", err)
			}
		}
		if !s.conf.Interface.TableOff && len(routes) > 0 {
			if err := luid.SetRoutesForFamily(f, routes); err != nil {
				return fmt.Errorf("routes: %w", err)
			}
		}
		i, err := luid.IPInterface(f)
		if err != nil {
			return err
		}
		i.RouterDiscoveryBehavior = winipcfg.RouterDiscoveryDisabled
		i.DadTransmits = 0
		i.ManagedAddressConfigurationSupported = false
		i.OtherStatefulConfigurationSupported = false
		i.NLMTU = uint32(mtu)
		if whole {
			i.UseAutomaticMetric, i.Metric = false, 0
		}
		if err := i.Set(); err != nil {
			return fmt.Errorf("adapter: %w", err)
		}
		if err := luid.SetDNS(f, s.conf.Interface.DNS, s.conf.Interface.DNSSearch); err != nil {
			return fmt.Errorf("DNS: %w", err)
		}
		return nil
	})
}

// retried goes on for a while: Windows needs a moment for a new adapter.
func retried(f func() error) (err error) {
	for range 15 {
		if err = f(); !errors.Is(err, windows.ERROR_NOT_FOUND) {
			return err
		}
		time.Sleep(time.Second)
	}
	return err
}

// follow keeps the encrypted packets out of this connection's own adapter, and
// on the way that leads to the server now.
func (s *cell) follow(luid winipcfg.LUID, bind wgconn.Bind) (func(), error) {
	b, ok := bind.(wgconn.BindSocketToInterface)
	if !ok {
		return func() {}, windows.ERROR_NOT_SUPPORTED
	}
	row, err := luid.Interface()
	if err != nil {
		return func() {}, err
	}
	var servers [2]netip.Addr // for IPv4 and IPv6
	for i := range s.conf.Peers {
		if a, err := netip.ParseAddr(s.conf.Peers[i].Endpoint.Host); err == nil {
			if a.Is4() && !servers[0].IsValid() {
				servers[0] = a
			} else if a.Is6() && !servers[1].IsValid() {
				servers[1] = a
			}
		}
	}
	var last [2]uint32
	// The way is not inside another VPN either: with that one, this one would stop.
	way := func(server netip.Addr) uint32 {
		avoid := []uint32{row.InterfaceIndex}
		for _, n := range netsetup.Whole() {
			if i, err := net.InterfaceByName(n); err == nil {
				avoid = append(avoid, uint32(i.Index))
			}
		}
		return netsetup.UsualBut(server, avoid...)
	}
	look := func() error {
		if servers[0].IsValid() {
			// 0 is no way at all: rather nothing than into this adapter.
			if i := way(servers[0]); i != last[0] {
				if err := b.BindSocketToInterface4(i, i == 0); err != nil {
					return err
				}
				last[0] = i
			}
		}
		if servers[1].IsValid() {
			if i := way(servers[1]); i != last[1] {
				if err := b.BindSocketToInterface6(i, i == 0); err != nil {
					return err
				}
				last[1] = i
			}
		}
		return nil
	}
	if err := look(); err != nil {
		return func() {}, err
	}
	changed, done := make(chan struct{}, 1), make(chan struct{})
	poke := func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	routes, err := winipcfg.RegisterRouteChangeCallback(func(winipcfg.MibNotificationType, *winipcfg.MibIPforwardRow2) { poke() })
	if err != nil {
		return func() {}, err
	}
	adapters, err := winipcfg.RegisterInterfaceChangeCallback(func(winipcfg.MibNotificationType, *winipcfg.MibIPInterfaceRow) { poke() })
	if err != nil {
		routes.Unregister()
		return func() {}, err
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-done:
				return
			case <-changed:
			}
			select {
			case <-done:
				return
			case <-time.After(1200 * time.Millisecond): // changes come in crowds
			}
			if err := look(); err != nil {
				log.Print(err)
			}
		}
	})
	return func() {
		routes.Unregister()
		adapters.Unregister()
		close(done)
		wg.Wait()
	}, nil
}

// uapi writes a connection in the language of WireGuard's engine.
func uapi(c *conf.Config, port uint16) string {
	var b bytes.Buffer
	fmt.Fprintf(&b, "private_key=%s\nlisten_port=%d\nreplace_peers=true\n", hex.EncodeToString(c.Interface.PrivateKey[:]), port)
	for i := range c.Peers {
		p := &c.Peers[i]
		fmt.Fprintf(&b, "public_key=%s\n", hex.EncodeToString(p.PublicKey[:]))
		if !p.PresharedKey.IsZero() {
			fmt.Fprintf(&b, "preshared_key=%s\n", hex.EncodeToString(p.PresharedKey[:]))
		}
		if !p.Endpoint.IsEmpty() {
			fmt.Fprintf(&b, "endpoint=%s\n", p.Endpoint.String())
		}
		fmt.Fprintf(&b, "persistent_keepalive_interval=%d\nreplace_allowed_ips=true\n", p.PersistentKeepalive)
		for _, a := range p.AllowedIPs {
			fmt.Fprintf(&b, "allowed_ip=%s\n", a.Masked())
		}
	}
	return b.String()
}
