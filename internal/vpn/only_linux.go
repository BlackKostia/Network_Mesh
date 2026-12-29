package vpn

import (
	"cmp"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"

	"network-mesh/internal/config"
)

// Two WireGuard connections that take the whole internet send their packets
// into each other, and nothing leaves the computer. So all but one have to be
// left to chosen programs. These reach the adapter by its name and need no
// route, see engine.dialThrough. What they share, such as the same own address,
// does not matter then.

// onlyPriority is the priority of the name servers of such a connection: far
// behind those of the usual way, which have 100. It is also the mark by which it
// is known again, with the bits below for what was set before. A mark of its own
// would get lost: Ubuntu keeps connections in files of netplan, which drop it.
const onlyPriority = 1200

const (
	wasAllDNS       = 1 << iota // all names were asked through this VPN
	wasNeverDefault             // it did not take the internet
	wasNoPeerRoutes
	wasEnd
)

// ownMark is on the encrypted packets of these connections and of the one with
// the whole internet. NetworkManager sends packets with the mark of the latter
// past it. Without that, a VPN for programs would run inside the other one, and
// stop with it.
const ownMark = 0x4e4d

var bothIP = []string{"ipv4", "ipv6"}

func (p profile) isWireGuard() bool { return get[string](p, "connection", "type") == "wireguard" }

func (p profile) mark() uint32 { return get[uint32](p, "wireguard", "fwmark") }

// setMark changes a mark that the user has not chosen.
func (p profile) setMark(mark uint32) bool {
	if now := p.mark(); now == mark || now != 0 && now != ownMark {
		return false
	}
	p.set("wireguard", "fwmark", mark)
	return true
}

func (p profile) only() bool {
	n := get[int32](p, "ipv4", "dns-priority")
	return n >= onlyPriority && n < onlyPriority+wasEnd && get[bool](p, "ipv4", "never-default")
}

// peerRoutes reports whether the networks of the peers become routes.
func (p profile) peerRoutes() bool {
	routes, ok := p["wireguard"]["peer-routes"].Value().(bool)
	return routes || !ok
}

// tunnel is the name of the adapter that an OpenVPN connection asks for, if any.
func (p profile) tunnel() string {
	if dev := get[map[string]string](p, "vpn", "data")["dev"]; dev != "tun" && dev != "tap" {
		return dev
	}
	return ""
}

// nameTunnel gives an OpenVPN connection an adapter with a name of its own.
// NetworkManager does not tell which adapter is whose, and two servers may give
// the same address. The lock knows OpenVPN by the beginning of the name.
func (p profile) nameTunnel() {
	data := get[map[string]string](p, "vpn", "data")
	if !strings.HasSuffix(get[string](p, "vpn", "service-type"), ".openvpn") || p.tunnel() != "" {
		return
	}
	kind := "tun"
	if data["dev"] == "tap" || data["dev-type"] == "tap" || data["tap-dev"] == "yes" {
		kind = "tap"
	}
	data = maps.Clone(data)
	if data == nil {
		data = map[string]string{}
	}
	id, _, _ := strings.Cut(get[string](p, "connection", "uuid"), "-")
	data["dev"] = kind + "-0" + id
	p.set("vpn", "data", data)
}

// setOnly changes the settings, and reports whether anything had to change.
func (p profile) setOnly(on bool) bool {
	if p.only() == on {
		return false
	}
	if on {
		was := int32(0)
		for _, ip := range bothIP {
			if l := get[[]string](p, ip, "dns-search"); slices.Contains(l, "~") {
				was |= wasAllDNS
				p.set(ip, "dns-search", slices.DeleteFunc(slices.Clone(l), func(s string) bool { return s == "~" }))
			}
		}
		if get[bool](p, "ipv4", "never-default") {
			was |= wasNeverDefault
		}
		if p.isWireGuard() {
			if !p.peerRoutes() {
				was |= wasNoPeerRoutes
			}
			p.set("wireguard", "peer-routes", false)
			p.set("wireguard", "ip4-auto-default-route", int32(0))
			p.set("wireguard", "ip6-auto-default-route", int32(0))
			p.setMark(ownMark)
		} else {
			p.nameTunnel()
		}
		for _, ip := range bothIP {
			p.set(ip, "never-default", true)
			p.set(ip, "dns-priority", onlyPriority+was)
		}
		return true
	}
	was := get[int32](p, "ipv4", "dns-priority") - onlyPriority
	for _, ip := range bothIP {
		p.set(ip, "never-default", was&wasNeverDefault != 0)
		p.set(ip, "dns-priority", int32(0))
	}
	if was&wasAllDNS != 0 {
		p.set("ipv4", "dns-search", append([]string{"~"}, get[[]string](p, "ipv4", "dns-search")...))
	}
	if p.isWireGuard() {
		p.set("wireguard", "peer-routes", was&wasNoPeerRoutes == 0)
		p.set("wireguard", "ip4-auto-default-route", int32(-1))
		p.set("wireguard", "ip6-auto-default-route", int32(-1))
	}
	return true
}

// SetOnly leaves a connection to chosen programs or gives it the whole computer
// again. A running one connects anew.
func SetOnly(_, id string, on bool) error {
	m, uuid := split(id)
	if m != "nm" {
		return errUnknown
	}
	editMu.Lock()
	defer editMu.Unlock()
	takeTrial(id) // this is a decision, too
	o, before, err := load(uuid)
	if err != nil {
		return err
	}
	after := before.clone()
	if !after.setOnly(on) {
		return nil
	}
	if !on && after.isWireGuard() {
		after.setMark(0)
		if running, _, err := runningBeside(uuid); err == nil {
			after.markWith(running) // it changes only this one, since the others are for programs
		}
	}
	if err := store(o, after); err != nil {
		return err
	}
	if state, _ := system("nmcli", "-g", "GENERAL.STATE", "connection", "show", uuid); strings.TrimSpace(state) != "activated" {
		return nil
	}
	if err := restart(uuid); err != nil {
		return &config.Error{Code: "vpn_reverted", Detail: errors.Join(err, restore(o, uuid, before)).Error()}
	}
	return nil
}

// takesAll reports whether a WireGuard connection takes the whole internet.
func (p profile) takesAll() bool {
	if !p.isWireGuard() || !p.peerRoutes() || get[bool](p, "ipv4", "never-default") {
		return false
	}
	return slices.ContainsFunc(p.settings("").WireGuard.Peers, func(x Peer) bool { return slices.Contains(x.AllowedIPs, "0.0.0.0/0") })
}

// port is what a WireGuard connection listens on, 0 if that does not matter.
func (p profile) port() uint32 { return get[uint32](p, "wireguard", "listen-port") }

// calls reports whether this computer turns to all of its peers first. Then
// they learn its port from what arrives, and it can be any.
func (p profile) calls() bool {
	peers := p.settings("").WireGuard.Peers
	return len(peers) > 0 && !slices.ContainsFunc(peers, func(x Peer) bool { return x.Endpoint == "" })
}

// besidesOthers looks at the running WireGuard connections before p joins them.
// It frees the port if that is safe, and says so. Otherwise the user has to decide.
func (p profile) besidesOthers(running map[string]profile) (freed bool, err error) {
	for id, o := range running {
		if p.takesAll() && o.takesAll() {
			return false, &config.Error{Code: "vpn_both", Detail: id}
		}
	}
	for _, o := range running {
		if p.port() == 0 || p.port() != o.port() {
			continue
		}
		if !p.calls() {
			return false, &config.Error{Code: "vpn_port", Detail: get[string](o, "connection", "id")}
		}
		p.set("wireguard", "listen-port", uint32(0))
		return true, nil
	}
	return false, nil
}

// markWith gives p and the running connections the same mark, if it is about one
// with the whole internet and others for programs. again is the running one that
// had to change and has to connect anew.
func (p profile) markWith(running map[string]profile) (changed bool, again string) {
	for id, o := range running {
		switch {
		case p.only() && o.takesAll():
			if o.setMark(cmp.Or(o.mark(), ownMark)) {
				again = id
			}
			return p.setMark(o.mark()), again
		case p.takesAll() && o.only():
			changed = p.setMark(cmp.Or(o.mark(), ownMark)) || changed
		}
	}
	return changed, ""
}

// runningBeside reads the WireGuard connections that are on, but not this one.
func runningBeside(uuid string) (map[string]profile, map[string]dbus.BusObject, error) {
	text, err := system("nmcli", "-t", "-f", "UUID,TYPE", "connection", "show", "--active")
	if err != nil {
		return nil, nil, err
	}
	running, objects := map[string]profile{}, map[string]dbus.BusObject{}
	for line := range strings.Lines(text) {
		f := fields(strings.TrimRight(line, "\n"))
		if len(f) != 2 || f[1] != "wireguard" || f[0] == uuid {
			continue
		}
		if object, other, err := load(f[0]); err == nil {
			running["nm:"+f[0]], objects["nm:"+f[0]] = other, object
		}
	}
	return running, objects, nil
}

// makeRoom does what besidesOthers and markWith say for a connection that is to
// be turned on. If NetworkManager does not answer, turning it on will say so.
func makeRoom(uuid string) error {
	editMu.Lock()
	defer editMu.Unlock()
	o, p, err := load(uuid)
	if err != nil || !p.isWireGuard() {
		return nil
	}
	running, objects, err := runningBeside(uuid)
	if err != nil {
		return nil
	}
	port := p.port()
	freed, err := p.besidesOthers(running)
	if err != nil {
		return err
	}
	if other := outsider(running); other != "" && (p.takesAll() || p.only() && shares(other, p.settings("").WireGuard.Addresses)) {
		return &config.Error{Code: "vpn_both_file", Detail: other}
	}
	marked, again := p.markWith(running)
	if again != "" {
		if err := store(objects[again], running[again]); err != nil {
			return err
		}
		// Without a pause, if NetworkManager can: during one, everything would go
		// past the VPN.
		if _, err := system("nmcli", "device", "reapply", get[string](running[again], "connection", "interface-name")); err != nil {
			_, uuid := split(again)
			if err := restart(uuid); err != nil {
				return &config.Error{Code: "vpn_fell", Detail: get[string](running[again], "connection", "id")}
			}
		}
	}
	if !freed && !marked {
		return nil
	}
	if err := store(o, p); err != nil {
		return err
	}
	if freed {
		moved.Store("nm:"+uuid, port)
	}
	return nil
}

// wholeAdapter returns the adapter of a running WireGuard connection that takes
// the whole internet: wg-quick and NetworkManager lead everything without its
// mark there.
func wholeAdapter() string {
	rules, _ := system("ip", "-4", "rule")
	for _, m := range regexp.MustCompile(`not from all fwmark \S+ lookup (\S+)`).FindAllStringSubmatch(rules, -1) {
		way, _ := system("ip", "-4", "route", "show", "default", "table", m[1])
		if f := strings.Fields(way); len(f) > 2 && f[1] == "dev" && wireguardUp(f[2]) {
			return f[2]
		}
	}
	return ""
}

// outsider returns that adapter if NetworkManager has not made it. Its
// connection cannot be left to programs.
func outsider(running map[string]profile) string {
	other := wholeAdapter()
	for _, o := range running {
		if o.takesAll() && get[string](o, "connection", "interface-name") == other {
			return ""
		}
	}
	return other
}

// shares reports whether an adapter has one of these addresses. wg-quick lets
// nothing in for its address through another adapter.
func shares(adapter string, addrs []string) bool {
	text, _ := system("ip", "-o", "addr", "show", "dev", adapter)
	return slices.ContainsFunc(addrs, func(a string) bool {
		a, _, _ = strings.Cut(a, "/")
		return a != "" && strings.Contains(text, " "+a+"/")
	})
}

const bothWhole = "another WireGuard network has the whole internet"

// checkFile refuses to start a file of wg-quick that would stop the internet or
// another VPN.
func checkFile(name string) error {
	b, err := os.ReadFile(filepath.Join(root, "etc/wireguard", name+".conf"))
	if err != nil || wireguardUp(name) || !takesMuch(string(b)) || slices.Contains(valuesOf(string(b), "Table"), "off") {
		return nil
	}
	if other := wholeAdapter(); other != "" {
		return errors.New(bothWhole + ": " + other)
	}
	devs, _ := filepath.Glob(filepath.Join(root, "sys/class/net/*"))
	for _, d := range devs {
		if d = filepath.Base(d); wireguardUp(d) && shares(d, valuesOf(string(b), "Address")) {
			return errors.New(bothWhole + ": " + d)
		}
	}
	return nil
}

// valuesOf returns what a file of WireGuard lists for a key.
func valuesOf(text, key string) (out []string) {
	for line := range strings.Lines(text) {
		line, _, _ = strings.Cut(line, "#")
		if k, v, ok := strings.Cut(line, "="); ok && strings.EqualFold(strings.TrimSpace(k), key) {
			for _, x := range strings.Split(v, ",") {
				out = append(out, strings.TrimSpace(x))
			}
		}
	}
	return out
}

// refused finds what checkFile has said in the answer of the administrator's part.
func refused(err error) error {
	if err == nil {
		return nil
	}
	if _, other, ok := strings.Cut(err.Error(), bothWhole+": "); ok {
		return &config.Error{Code: "vpn_both_file", Detail: strings.TrimSpace(other)}
	}
	return err
}

// moved holds the ports that makeRoom has freed, by the connection's ID.
var moved sync.Map
