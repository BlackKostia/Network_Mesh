package home

import (
	"context"
	"fmt"
	"net/netip"
	"os/exec"
	"slices"
	"time"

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
		o.Call(nmName+".Settings.Connection.GetSecrets", dbus.FlagAllowInteractiveAuthorization, "802-11-wireless-security").Store(&secret)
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

// MakeWiFi makes the network and returns its adapter. The system may ask the
// user for confirmation.
func MakeWiFi(ctx context.Context, name, password string) (string, error) {
	if err := checkWiFi(name, password); err != nil {
		return "", err
	}
	bus, err := dbus.SystemBus()
	if err != nil {
		return "", err
	}
	n := nm{bus}
	was := n.active()
	w, dev := n.card()
	if was != "" {
		var p dbus.ObjectPath
		if err := n.at(nmPath).Call(nmName+".GetDeviceByIpIface", 0, was).Store(&p); err != nil {
			return "", err
		}
		w.iface, dev = was, p
	} else if w.State != WiFiReady {
		return "", ErrNoWiFi
	}
	v := func(x any) dbus.Variant { return dbus.MakeVariant(x) }
	home := freeNet()
	if l, ok := made(w.iface); ok && was != "" {
		home = l.Prefix
	}
	s := settings{
		"connection":      {"id": v("Network_Mesh Wi-Fi"), "uuid": v(nmWiFi), "type": v("802-11-wireless"), "interface-name": v(w.iface), "autoconnect": v(true), "autoconnect-priority": v(int32(10))},
		"802-11-wireless": {"ssid": v([]byte(name)), "mode": v("ap"), "band": v("bg"), "security": v("802-11-wireless-security")},
		"802-11-wireless-security": {"key-mgmt": v("wpa-psk"), "psk": v(password), "proto": v([]string{"rsn"}), "pairwise": v([]string{"ccmp"}),
			"group": v([]string{"ccmp"}), "pmf": v(int32(1))}, // some televisions cannot do protected management frames
		"ipv4": {"method": v("shared"), "address-data": v([]map[string]dbus.Variant{{"address": v(home.Addr().String()), "prefix": v(uint32(home.Bits()))}})},
		"ipv6": {"method": v("disabled")}, // it would lead past the VPN
	}
	const ask = dbus.FlagAllowInteractiveAuthorization
	o, _ := n.saved()
	path := dbus.ObjectPath("")
	if o != nil {
		path, err = o.Path(), o.CallWithContext(ctx, nmName+".Settings.Connection.Update", ask, s).Err
	} else {
		err = n.at(nmPath+"/Settings").CallWithContext(ctx, nmName+".Settings.AddConnection", ask, s).Store(&path)
	}
	if err != nil {
		return "", err
	}
	var active dbus.ObjectPath
	if err := n.at(nmPath).CallWithContext(ctx, nmName+".ActivateConnection", ask, path, dev, dbus.ObjectPath("/")).Store(&active); err != nil {
		return "", err
	}
	for range 60 {
		if n.active() == w.iface {
			if _, ok := made(w.iface); ok {
				return w.iface, nil
			}
		}
		if prop[uint32](n, active, "Connection.Active.State") == 4 { // it has given up
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	RemoveWiFi()
	return "", fmt.Errorf("%w: %s", ErrNoWiFi, w.Card)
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
	return o.Call(nmName+".Settings.Connection.Delete", dbus.FlagAllowInteractiveAuthorization).Err
}
