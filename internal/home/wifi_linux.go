package home

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"time"

	"network-mesh/internal/netsetup"

	"github.com/godbus/dbus/v5"
)

// The network is a connection of NetworkManager, which gives out the addresses
// and starts it again with the system. The password is only there.
const (
	nmName = "org.freedesktop.NetworkManager"
	nmPath = "/org/freedesktop/NetworkManager"
	nmWiFi = "a7e4c0de-6e65-4d65-8073-686f6d650001" // the ID of the connection
)

type nm struct{ bus *dbus.Conn }

func (n nm) at(p dbus.ObjectPath) dbus.BusObject { return n.bus.Object(nmName, p) }

func prop[T any](n nm, p dbus.ObjectPath, name string) (v T) {
	if x, err := n.at(p).GetProperty(nmName + "." + name); err == nil {
		v, _ = x.Value().(T)
	}
	return v
}

type settings = map[string]map[string]dbus.Variant

// saved returns the connection, if there is one.
func (n nm) saved() (o dbus.BusObject, s settings) {
	var p dbus.ObjectPath
	if n.at(nmPath+"/Settings").Call(nmName+".Settings.GetConnectionByUuid", 0, nmWiFi).Store(&p) != nil {
		return nil, nil
	}
	o = n.at(p)
	o.Call(nmName+".Settings.Connection.GetSettings", 0).Store(&s)
	return o, s
}

// card chooses the adapter for the network.
func (n nm) card() (w WiFi, dev dbus.ObjectPath) {
	w.State = WiFiNone
	var devs []dbus.ObjectPath
	n.at(nmPath).Call(nmName+".GetDevices", 0).Store(&devs)
	used := map[string]bool{}
	for _, l := range lans() {
		used[l.Iface] = true
	}
	if len(used) > 1 { // by cable as well, so the Wi-Fi is not needed
		first := lans()[0].Iface
		used = map[string]bool{first: true}
	}
	order := []string{WiFiNone, WiFiWeak, WiFiBusy, WiFiReady}
	for _, d := range devs {
		if prop[uint32](n, d, "Device.DeviceType") != 2 { // NM_DEVICE_TYPE_WIFI
			continue
		}
		state, iface := WiFiReady, prop[string](n, d, "Device.Interface")
		switch {
		case prop[uint32](n, d, "Device.Wireless.WirelessCapabilities")&0x40 == 0 || !deviceRE.MatchString(iface): // NM_WIFI_DEVICE_CAP_AP
			state = WiFiWeak
		case used[iface]:
			state = WiFiBusy
		}
		if slices.Index(order, state) > slices.Index(order, w.State) {
			w.State, w.iface, dev = state, iface, d
			if w.Card = prop[string](n, d, "Device.Product"); w.Card == "" {
				w.Card = iface
			}
		}
	}
	if w.State != WiFiNone && w.State != WiFiWeak && !(prop[bool](n, nmPath, "WirelessEnabled") && prop[bool](n, nmPath, "WirelessHardwareEnabled")) {
		w.State = WiFiOff
	}
	if w.State == WiFiReady && !has("dnsmasq") {
		w.State = WiFiPart // NetworkManager gives out addresses with it
	}
	return w, dev
}

func has(tool string) bool {
	return slices.ContainsFunc([]string{tool, "/usr/sbin/" + tool, "/usr/bin/" + tool, "/sbin/" + tool}, func(p string) bool { _, err := exec.LookPath(p); return err == nil })
}

// LookWiFi says what this computer can do.
func LookWiFi() (*WiFi, error) {
	bus, err := dbus.SystemBus()
	if err != nil {
		return &WiFi{State: WiFiPart}, nil
	}
	n := nm{bus}
	if v, err := n.at(nmPath).GetProperty(nmName + ".Version"); err != nil || v.Value() == nil {
		return &WiFi{State: WiFiPart}, nil // another program looks after the networks
	}
	w, _ := n.card()
	w.Name, w.Password = "Network_Mesh VPN", newPassword()
	if o, s := n.saved(); o != nil {
		name, _ := s["802-11-wireless"]["ssid"].Value().([]byte)
		var secret settings
		o.Call(nmName+".Settings.Connection.GetSecrets", askUser, "802-11-wireless-security").Store(&secret)
		if psk, _ := secret["802-11-wireless-security"]["psk"].Value().(string); psk != "" && len(name) > 0 {
			w.Name, w.Password = string(name), psk
		}
		if iface := n.active(); iface != "" {
			w.State, w.Made, w.iface = WiFiReady, true, iface
			w.QR = w.picture()
		}
	}
	return &w, nil
}

// active is the adapter on which the network works.
func (n nm) active() string {
	for _, a := range prop[[]dbus.ObjectPath](n, nmPath, "ActiveConnections") {
		if prop[string](n, a, "Connection.Active.Uuid") != nmWiFi || prop[uint32](n, a, "Connection.Active.State") != 2 {
			continue
		}
		for _, d := range prop[[]dbus.ObjectPath](n, a, "Connection.Active.Devices") {
			return prop[string](n, d, "Device.Interface")
		}
	}
	return ""
}

// freeNet finds addresses that no network of the computer uses.
func freeNet() netip.Prefix {
	var used []netip.Prefix
	for _, r := range ip("-4", "route", "show", "table", "all") {
		if p, err := netip.ParsePrefix(r.Dst); err == nil && p.Bits() > 1 {
			used = append(used, p)
		} else if a, err := netip.ParseAddr(r.Dst); err == nil {
			used = append(used, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	for i := range 200 {
		p := netip.PrefixFrom(netip.AddrFrom4([4]byte{192, 168, byte(177 + i%70), 1}), 24)
		if !slices.ContainsFunc(used, p.Overlaps) {
			return p
		}
	}
	return netip.MustParsePrefix("10.177.177.1/24")
}

const askUser = dbus.FlagAllowInteractiveAuthorization

// PrepareWiFi writes the network down and returns its adapter. It does not start
// before Set has closed the way past the VPN. The system may ask the user for
// confirmation.
func PrepareWiFi(ctx context.Context, name, password string) (string, error) {
	if err := checkWiFi(name, password); err != nil {
		return "", err
	}
	bus, err := dbus.SystemBus()
	if err != nil {
		return "", err
	}
	n := nm{bus}
	was := n.active()
	w, _ := n.card()
	if was != "" {
		w.iface = was
	} else if w.State != WiFiReady {
		return "", ErrNoWiFi
	}
	v := func(x any) dbus.Variant { return dbus.MakeVariant(x) }
	home := freeNet()
	if l, ok := made(w.iface); ok && was != "" {
		home = l.Prefix
	}
	s := settings{
		"connection":      {"id": v("Network_Mesh Wi-Fi"), "uuid": v(nmWiFi), "type": v("802-11-wireless"), "interface-name": v(w.iface), "autoconnect": v(was != "" && Get().WiFi), "autoconnect-priority": v(int32(10))},
		"802-11-wireless": {"ssid": v([]byte(name)), "mode": v("ap"), "band": v("bg"), "security": v("802-11-wireless-security")},
		"802-11-wireless-security": {"key-mgmt": v("wpa-psk"), "psk": v(password), "proto": v([]string{"rsn"}), "pairwise": v([]string{"ccmp"}),
			"group": v([]string{"ccmp"}), "pmf": v(int32(1))}, // some televisions cannot do protected management frames
		"ipv4": {"method": v("shared"), "address-data": v([]map[string]dbus.Variant{{"address": v(home.Addr().String()), "prefix": v(uint32(home.Bits()))}})},
		"ipv6": {"method": v("disabled")}, // it would lead past the VPN
	}
	if o, _ := n.saved(); o != nil {
		err = o.CallWithContext(ctx, nmName+".Settings.Connection.Update", askUser, s).Err
	} else {
		err = n.at(nmPath+"/Settings").CallWithContext(ctx, nmName+".Settings.AddConnection", askUser, s).Err
	}
	return w.iface, err
}

// wireless reports whether an adapter is one for Wi-Fi.
var wireless = func(iface string) bool {
	_, err := os.Stat("/sys/class/net/" + iface + "/phy80211")
	return err == nil && deviceRE.MatchString(iface)
}

// prepared is the network that PrepareWiFi has written down. Its settings come
// from the user, so root looks at what matters for the way of the devices.
func (n nm) prepared(iface string) (lan, error) {
	_, s := n.saved()
	word := func(part, name string) string { x, _ := s[part][name].Value().(string); return x }
	list, _ := s["ipv4"]["address-data"].Value().([]map[string]dbus.Variant)
	if !wireless(iface) || word("connection", "interface-name") != iface || word("802-11-wireless", "mode") != "ap" || word("802-11-wireless-security", "key-mgmt") != "wpa-psk" ||
		word("ipv4", "method") != "shared" || word("ipv6", "method") != "disabled" || len(list) != 1 {
		return lan{}, ErrNoWiFi
	}
	text, _ := list[0]["address"].Value().(string)
	bits, _ := list[0]["prefix"].Value().(uint32)
	a, err := netip.ParseAddr(text)
	p := netip.PrefixFrom(a, int(bits))
	if err != nil || !usable(p) {
		return lan{}, ErrNoWiFi
	}
	for _, r := range ip("-4", "route", "show", "table", "all") {
		if q, err := netip.ParsePrefix(r.Dst); err == nil && r.Dev != iface && q.Bits() > 1 && q.Overlaps(p) {
			return lan{}, ErrNoWiFi
		}
	}
	return lan{Iface: iface, Prefix: p}, nil
}

// raise starts the network, now and with the system.
func (n nm) raise(l lan) error {
	o, s := n.saved()
	var dev, active dbus.ObjectPath
	if o == nil {
		return ErrNoWiFi
	}
	if err := n.at(nmPath).Call(nmName+".GetDeviceByIpIface", 0, l.Iface).Store(&dev); err != nil {
		return err
	}
	if err := n.at(nmPath).Call(nmName+".ActivateConnection", 0, o.Path(), dev, dbus.ObjectPath("/")).Store(&active); err != nil {
		return err
	}
	for i := 0; ; i++ {
		if x, ok := made(l.Iface); ok && x.Prefix == l.Prefix && n.active() == l.Iface {
			break
		}
		if i == 60 || prop[uint32](n, active, "Connection.Active.State") == 4 { // it has given up
			return ErrNoWiFi
		}
		time.Sleep(500 * time.Millisecond)
	}
	// Update takes the whole connection, and one without its password would
	// lose it.
	var secret settings
	if err := o.Call(nmName+".Settings.Connection.GetSecrets", 0, "802-11-wireless-security").Store(&secret); err != nil {
		return err
	}
	for name, x := range secret["802-11-wireless-security"] {
		s["802-11-wireless-security"][name] = x
	}
	s["connection"]["autoconnect"] = dbus.MakeVariant(true)
	for _, part := range []string{"ipv4", "ipv6"} { // old names of address-data and route-data
		delete(s[part], "addresses")
		delete(s[part], "routes")
	}
	return o.Call(nmName+".Settings.Connection.Update", 0, s).Err
}

// others reports whether NetworkManager shares another connection.
func (n nm) others() bool {
	for _, a := range prop[[]dbus.ObjectPath](n, nmPath, "ActiveConnections") {
		var s settings
		n.at(prop[dbus.ObjectPath](n, a, "Connection.Active.Connection")).Call(nmName+".Settings.Connection.GetSettings", 0).Store(&s)
		if m, _ := s["ipv4"]["method"].Value().(string); m == "shared" && prop[string](n, a, "Connection.Active.Uuid") != nmWiFi {
			return true
		}
	}
	return false
}

// RemoveWiFi forgets the network. NetworkManager then connects the adapter to a
// usual one again.
func RemoveWiFi() error {
	bus, err := dbus.SystemBus()
	if err != nil {
		return nil
	}
	o, _ := nm{bus}.saved()
	if o == nil {
		return nil
	}
	return o.Call(nmName+".Settings.Connection.Delete", askUser).Err
}

// endWiFi forgets the network, while its rules are still in force. It also
// turns off what NetworkManager has turned on for it: a computer that passes
// packets on between all its networks.
func endWiFi(s saved) error {
	if !s.WiFi {
		return nil
	}
	if err := RemoveWiFi(); err != nil {
		return err
	}
	for range 20 { // it has to be gone before its rules are
		if x, ok := made(s.LAN.Iface); !ok || x.Prefix != s.LAN.Prefix {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if s.Routed || !netsetup.Routing() || len(ip("link", "show", "type", "bridge")) > 0 { // such as Docker's
		return nil
	}
	if bus, err := dbus.SystemBus(); err == nil && (nm{bus}).others() {
		return nil
	}
	err := os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("0"), 0o644)
	// This has turned it off on each adapter too.
	l, _ := net.Interfaces()
	for _, i := range l {
		if i.Name == netsetup.Device || netsetup.Forwards(i.Name) {
			err = errors.Join(err, sysctl(i.Name, "forwarding", "1"))
		}
	}
	return err
}
