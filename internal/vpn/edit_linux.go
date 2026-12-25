package vpn

import (
	"crypto/ecdh"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/netip"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
)

// NetworkManager is asked over D-Bus here, because nmcli can neither change the
// peers of WireGuard nor take a secret without showing it to other users.
const nmName = "org.freedesktop.NetworkManager"

// profile is a connection the way NetworkManager describes it.
type profile map[string]map[string]dbus.Variant

func (p profile) clone() profile {
	out := profile{}
	for k, v := range p {
		out[k] = maps.Clone(v)
	}
	return out
}

func get[T any](p profile, section, key string) (out T) {
	out, _ = p[section][key].Value().(T)
	return out
}

func (p profile) set(section, key string, value any) {
	if p[section] == nil {
		p[section] = map[string]dbus.Variant{}
	}
	p[section][key] = dbus.MakeVariant(value)
}

func nmObject(uuid string) (dbus.BusObject, error) {
	bus, err := dbus.SystemBus()
	if err != nil {
		return nil, err
	}
	var path dbus.ObjectPath
	err = bus.Object(nmName, "/org/freedesktop/NetworkManager/Settings").Call(nmName+".Settings.GetConnectionByUuid", 0, uuid).Store(&path)
	return bus.Object(nmName, path), err
}

func load(uuid string) (dbus.BusObject, profile, error) {
	o, err := nmObject(uuid)
	if err != nil {
		return nil, nil, err
	}
	var p profile
	err = o.Call(nmName+".Settings.Connection.GetSettings", 0).Store(&p)
	for _, ip := range []string{"ipv4", "ipv6"} {
		// The same as "address-data" and "route-data" in an older form.
		delete(p[ip], "addresses")
		delete(p[ip], "routes")
	}
	return o, p, err
}

// store saves a connection. If it has no secrets at all, the old ones stay.
func store(o dbus.BusObject, p profile) error {
	return o.Call(nmName+".Settings.Connection.Update", dbus.FlagAllowInteractiveAuthorization, p).Err
}

// addSecrets puts the secrets of a section where they belong in p.
func addSecrets(o dbus.BusObject, p profile, section string) error {
	var s profile
	if err := o.Call(nmName+".Settings.Connection.GetSecrets", dbus.FlagAllowInteractiveAuthorization, section).Store(&s); err != nil {
		return err
	}
	for k, v := range s[section] {
		if k != "peers" {
			p.set(section, k, v.Value())
			continue
		}
		shared := map[any]dbus.Variant{}
		for _, peer := range get[[]map[string]dbus.Variant](s, section, k) {
			if psk, ok := peer["preshared-key"]; ok {
				shared[peer["public-key"].Value()] = psk
			}
		}
		var peers []map[string]dbus.Variant
		for _, peer := range get[[]map[string]dbus.Variant](p, section, k) {
			peer = maps.Clone(peer)
			if psk, ok := shared[peer["public-key"].Value()]; ok {
				peer["preshared-key"] = psk
			}
			peers = append(peers, peer)
		}
		if peers != nil {
			p.set(section, k, peers)
		}
	}
	return nil
}

// data returns the values of a list such as "address-data", as text.
func (p profile) data(section, key string) (texts []string, items []map[string]dbus.Variant) {
	items = get[[]map[string]dbus.Variant](p, section, key)
	for _, m := range items {
		addr := m["address"]
		if key == "route-data" {
			addr = m["dest"]
		}
		s := fmt.Sprintf("%v/%v", addr.Value(), m["prefix"].Value())
		if via, ok := m["next-hop"]; ok {
			s += fmt.Sprintf(" via %v", via.Value())
		}
		texts = append(texts, s)
	}
	return
}

func (p profile) dns() (out []string) {
	for _, n := range get[[]uint32](p, "ipv4", "dns") {
		out = append(out, netip.AddrFrom4([4]byte(binary.NativeEndian.AppendUint32(nil, n))).String())
	}
	for _, b := range get[[][]byte](p, "ipv6", "dns") {
		if a, ok := netip.AddrFromSlice(b); ok {
			out = append(out, a.String())
		}
	}
	return out
}

func (p profile) settings(id string) Settings {
	auto, ok := p["connection"]["autoconnect"].Value().(bool)
	s := Settings{ID: id, Kind: "VPN", Name: get[string](p, "connection", "id"), Auto: auto || !ok, DNS: p.dns(), Metric: -1}
	if m, ok := p["ipv4"]["route-metric"].Value().(int64); ok {
		s.Metric = m
	}
	for _, ip := range []string{"ipv4", "ipv6"} {
		texts, _ := p.data(ip, "route-data")
		s.Routes = append(s.Routes, texts...)
		for _, d := range get[[]string](p, ip, "dns-search") {
			if !slices.Contains(s.Search, d) {
				s.Search = append(s.Search, d)
			}
		}
	}
	if get[string](p, "connection", "type") == "wireguard" {
		s.Kind = "WireGuard"
		w := &WireGuard{Port: get[uint32](p, "wireguard", "listen-port"), MTU: get[uint32](p, "wireguard", "mtu"),
			FwMark: get[uint32](p, "wireguard", "fwmark"), Interface: get[string](p, "connection", "interface-name")}
		routes, ok := p["wireguard"]["peer-routes"].Value().(bool)
		w.PeerRoutes = routes || !ok
		for _, ip := range []string{"ipv4", "ipv6"} {
			texts, _ := p.data(ip, "address-data")
			w.Addresses = append(w.Addresses, texts...)
		}
		for _, m := range get[[]map[string]dbus.Variant](p, "wireguard", "peers") {
			var peer Peer
			peer.PublicKey, _ = m["public-key"].Value().(string)
			peer.Was = peer.PublicKey
			peer.Endpoint, _ = m["endpoint"].Value().(string)
			peer.AllowedIPs, _ = m["allowed-ips"].Value().([]string)
			peer.KeepAlive, _ = m["persistent-keepalive"].Value().(uint32)
			w.Peers = append(w.Peers, peer)
		}
		s.WireGuard = w
		return s
	}
	s.Default = !get[bool](p, "ipv4", "never-default")
	s.IgnoreDNS = get[bool](p, "ipv4", "ignore-auto-dns")
	s.IgnoreRoutes = get[bool](p, "ipv4", "ignore-auto-routes")
	if strings.HasSuffix(get[string](p, "vpn", "service-type"), ".openvpn") {
		s.Kind = "OpenVPN"
		s.Options = maps.Clone(get[map[string]string](p, "vpn", "data"))
		s.Remote, s.User = s.Options["remote"], s.Options["username"]
		delete(s.Options, "remote")
		delete(s.Options, "username")
	}
	return s
}

// setData replaces a list and keeps what is not shown about the items that stay.
func (p profile) setData(key string, texts []string) {
	addr := "address"
	if key == "route-data" {
		addr = "dest"
	}
	for _, ip := range []string{"ipv4", "ipv6"} {
		had, items := p.data(ip, key)
		list := []map[string]dbus.Variant{}
		for _, t := range texts {
			dest, via, hop := strings.Cut(t, " via ")
			px, err := prefix(dest)
			if err != nil || px.Addr().Is4() != (ip == "ipv4") {
				continue
			}
			t = strings.Replace(t, dest, px.String(), 1)
			if i := slices.Index(had, t); i >= 0 {
				list = append(list, items[i])
				continue
			}
			m := map[string]dbus.Variant{addr: dbus.MakeVariant(px.Addr().String()), "prefix": dbus.MakeVariant(uint32(px.Bits()))}
			if hop {
				m["next-hop"] = dbus.MakeVariant(via)
			}
			list = append(list, m)
		}
		if len(had)+len(list) == 0 {
			continue
		}
		p.set(ip, key, list)
		if key != "address-data" {
			continue
		}
		if len(list) > 0 {
			p.set(ip, "method", "manual")
		} else {
			p.set(ip, "method", "disabled")
			delete(p[ip], "gateway")
		}
	}
}

func (p profile) setDNS(list []string) {
	four, six := []uint32{}, [][]byte{}
	for _, s := range list {
		if a, err := netip.ParseAddr(s); err == nil && a.Is4() {
			four = append(four, binary.NativeEndian.Uint32(a.AsSlice()))
		} else if err == nil {
			six = append(six, a.AsSlice())
		}
	}
	p.set("ipv4", "dns", four)
	p.set("ipv6", "dns", six)
	delete(p["ipv4"], "dns-data") // the same in a newer form
	delete(p["ipv6"], "dns-data")
}

// apply changes only what differs, so that nothing else can break. It reports
// whether a running connection must start again.
func (p profile) apply(s Settings) (reconnect bool) {
	was := p.settings(s.ID)
	if s.Name = strings.TrimSpace(s.Name); s.Name != was.Name {
		p.set("connection", "id", s.Name)
	}
	if s.Auto != was.Auto {
		p.set("connection", "autoconnect", s.Auto)
	}
	if !slices.Equal(s.DNS, was.DNS) {
		p.setDNS(s.DNS)
		reconnect = true
	}
	if !slices.Equal(s.Search, was.Search) {
		p.set("ipv4", "dns-search", append([]string{}, s.Search...))
		if _, ok := p["ipv6"]["dns-search"]; ok {
			p.set("ipv6", "dns-search", append([]string{}, s.Search...))
		}
		reconnect = true
	}
	if !slices.Equal(s.Routes, was.Routes) {
		p.setData("route-data", s.Routes)
		reconnect = true
	}
	both := func(key string, value any) {
		p.set("ipv4", key, value)
		p.set("ipv6", key, value)
		reconnect = true
	}
	if s.Metric != was.Metric {
		both("route-metric", max(s.Metric, -1))
	}
	if w := s.WireGuard; w != nil && was.WireGuard != nil {
		return p.applyWireGuard(*w, *was.WireGuard) || reconnect
	}
	if s.Default != was.Default {
		both("never-default", !s.Default)
	}
	if s.IgnoreDNS != was.IgnoreDNS {
		both("ignore-auto-dns", s.IgnoreDNS)
	}
	if s.IgnoreRoutes != was.IgnoreRoutes {
		both("ignore-auto-routes", s.IgnoreRoutes)
	}
	if was.Kind != "OpenVPN" || s.Remote == was.Remote && s.User == was.User && s.Password == "" && s.CertPassword == "" && maps.Equal(s.Options, was.Options) {
		return reconnect
	}
	data := map[string]string{}
	maps.Copy(data, s.Options)
	data["remote"], data["username"] = s.Remote, s.User
	secrets := map[string]string{}
	maps.Copy(secrets, get[map[string]string](p, "vpn", "secrets"))
	for key, value := range map[string]string{"password": s.Password, "cert-pass": s.CertPassword} {
		if value != "" {
			secrets[key] = value
			data[key+"-flags"] = "0" // the system keeps it
		}
	}
	maps.DeleteFunc(data, func(_, v string) bool { return v == "" })
	p.set("vpn", "data", data)
	if len(secrets) > 0 {
		p.set("vpn", "secrets", secrets)
	}
	return true
}

func (p profile) applyWireGuard(w, was WireGuard) (reconnect bool) {
	if !slices.Equal(w.Addresses, was.Addresses) {
		p.setData("address-data", w.Addresses)
		reconnect = true
	}
	if w.Port != was.Port {
		p.set("wireguard", "listen-port", w.Port)
		reconnect = true
	}
	if w.Interface != was.Interface {
		p.set("connection", "interface-name", w.Interface)
		reconnect = true
	}
	if w.FwMark != was.FwMark {
		p.set("wireguard", "fwmark", w.FwMark)
		reconnect = true
	}
	if w.PeerRoutes != was.PeerRoutes {
		p.set("wireguard", "peer-routes", w.PeerRoutes)
		reconnect = true
	}
	if w.MTU != was.MTU {
		p.set("wireguard", "mtu", w.MTU)
		reconnect = true
	}
	if w.PrivateKey != "" {
		p.set("wireguard", "private-key", w.PrivateKey)
		p.set("wireguard", "private-key-flags", uint32(0))
		reconnect = true
	}
	same := slices.EqualFunc(w.Peers, was.Peers, func(a, b Peer) bool {
		return a.SharedKey == "" && a.PublicKey == b.PublicKey && a.Endpoint == b.Endpoint && a.KeepAlive == b.KeepAlive && slices.Equal(a.AllowedIPs, b.AllowedIPs)
	})
	if same {
		return reconnect
	}
	old := map[string]map[string]dbus.Variant{}
	for _, m := range get[[]map[string]dbus.Variant](p, "wireguard", "peers") {
		key, _ := m["public-key"].Value().(string)
		old[key] = m
	}
	peers := []map[string]dbus.Variant{}
	for _, x := range w.Peers {
		m := maps.Clone(old[x.Was])
		if m == nil {
			m = map[string]dbus.Variant{}
		}
		m["public-key"] = dbus.MakeVariant(x.PublicKey)
		m["allowed-ips"] = dbus.MakeVariant(append([]string{}, x.AllowedIPs...))
		m["persistent-keepalive"] = dbus.MakeVariant(x.KeepAlive)
		if m["endpoint"] = dbus.MakeVariant(x.Endpoint); x.Endpoint == "" {
			delete(m, "endpoint")
		}
		if x.SharedKey != "" {
			m["preshared-key"] = dbus.MakeVariant(x.SharedKey)
			m["preshared-key-flags"] = dbus.MakeVariant(uint32(0))
		}
		peers = append(peers, m)
	}
	p.set("wireguard", "peers", peers)
	return true
}

// Get reads the settings of a connection.
func Get(id string) (Settings, error) {
	m, uuid := split(id)
	if m != "nm" {
		return Settings{}, errUnknown
	}
	_, p, err := load(uuid)
	if err != nil {
		return Settings{}, err
	}
	return p.settings(id), nil
}

// Secrets reads the keys of a WireGuard connection.
func Secrets(id string) (Keys, error) {
	m, uuid := split(id)
	if m != "nm" {
		return Keys{}, errUnknown
	}
	o, p, err := load(uuid)
	if err == nil {
		err = addSecrets(o, p, "wireguard")
	}
	if err != nil {
		return Keys{}, err
	}
	k := Keys{Private: get[string](p, "wireguard", "private-key"), Shared: map[string]string{}}
	if b, err := base64.StdEncoding.DecodeString(k.Private); err == nil {
		if key, err := ecdh.X25519().NewPrivateKey(b); err == nil {
			k.Public = base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
		}
	}
	for _, peer := range get[[]map[string]dbus.Variant](p, "wireguard", "peers") {
		if psk, _ := peer["preshared-key"].Value().(string); psk != "" {
			k.Shared[peer["public-key"].Value().(string)] = psk
		}
	}
	return k, nil
}

// trial is a change of a running connection that the user has not confirmed.
// Without that word the old settings return, because a wrong change can cut the
// user off.
type trial struct {
	before profile
	ends   time.Time
	timer  *time.Timer
	off    bool // the user has turned the connection off meanwhile
}

var (
	editMu  sync.Mutex // held while a connection changes
	trialMu sync.Mutex
	trials  = map[string]*trial{}
)

func takeTrial(id string) *trial {
	trialMu.Lock()
	defer trialMu.Unlock()
	t := trials[id]
	if t != nil {
		t.timer.Stop()
		delete(trials, id)
	}
	return t
}

// Trial returns the seconds that are left to confirm a change, or 0.
func Trial(id string) int {
	trialMu.Lock()
	defer trialMu.Unlock()
	if t := trials[id]; t != nil {
		return max(1, int(time.Until(t.ends).Seconds()))
	}
	return 0
}

// switched tells a trial that the user has turned the connection on or off.
func switched(id string, on bool) {
	trialMu.Lock()
	defer trialMu.Unlock()
	if t := trials[id]; t != nil {
		t.off = !on
	}
}

// restart turns a connection on with its present settings.
func restart(uuid string) error {
	system("nmcli", "--wait", "20", "connection", "down", "uuid", uuid) // or a VPN is "already active"
	_, err := system("nmcli", "--wait", "40", "connection", "up", "uuid", uuid)
	return err
}

// Save changes a connection. If it is running, it starts again, and the change
// becomes a trial.
func Save(s Settings) error {
	m, uuid := split(s.ID)
	if m != "nm" {
		return errUnknown
	}
	if err := s.check(); err != nil {
		return err
	}
	editMu.Lock()
	defer editMu.Unlock()
	o, before, err := load(uuid)
	if err != nil {
		return err
	}
	if s.WireGuard != nil {
		// A new list of peers would lose their secrets.
		if err := addSecrets(o, before, "wireguard"); err != nil {
			return err
		}
	} else if s.Password != "" || s.CertPassword != "" {
		addSecrets(o, before, "vpn") // there may be none
	}
	after := before.clone()
	reconnect := after.apply(s)
	state, _ := system("nmcli", "-g", "GENERAL.STATE", "connection", "show", uuid)
	if err := store(o, after); err != nil {
		return err
	}
	if !reconnect || strings.TrimSpace(state) != "activated" {
		return nil
	}
	if t := takeTrial(s.ID); t != nil {
		before = t.before // the last settings that surely worked
	}
	if err := restart(uuid); err != nil {
		return &config.Error{Code: "vpn_reverted", Detail: errors.Join(err, restore(o, uuid, before)).Error()}
	}
	t := &trial{before: before, ends: time.Now().Add(TrialSeconds * time.Second)}
	trialMu.Lock()
	t.timer = time.AfterFunc(TrialSeconds*time.Second, func() {
		if err := Undo(s.ID); err != nil {
			log.Printf("undoing a change of a VPN: %v", err)
		}
	})
	trials[s.ID] = t
	trialMu.Unlock()
	return nil
}

func restore(o dbus.BusObject, uuid string, before profile) error {
	if err := store(o, before); err != nil {
		return err
	}
	return restart(uuid)
}

// Keep confirms a change.
func Keep(id string) { takeTrial(id) }

// Undo brings back the settings from before a change that is not confirmed.
func Undo(id string) error {
	editMu.Lock()
	defer editMu.Unlock()
	trialMu.Lock()
	t := trials[id]
	trialMu.Unlock()
	if t == nil {
		return nil
	}
	defer takeTrial(id) // it lasts until the old settings are back
	_, uuid := split(id)
	o, err := nmObject(uuid)
	if err != nil {
		return err
	}
	if t.off {
		return store(o, t.before)
	}
	return restore(o, uuid, t.before)
}

// UndoAll is for the end of the program, when nobody can confirm any more.
func UndoAll() {
	trialMu.Lock()
	ids := slices.Collect(maps.Keys(trials))
	trialMu.Unlock()
	for _, id := range ids {
		Undo(id)
	}
}

var editor = "nm-connection-editor" // tests use another name

// Open shows all settings of a connection in the desktop's own window.
func Open(id string) error {
	m, uuid := split(id)
	if m != "nm" {
		return errUnknown
	}
	c := exec.Command(editor, "--edit="+uuid)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

var ztID = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ZeroTier lists the networks of ZeroTier. Before that it can "join" or "leave"
// one, or set an option such as "allowDefault" to "0" or "1". ZeroTier obeys
// only the administrator.
func ZeroTier(exe string, args ...string) ([]ZTNetwork, error) {
	if err := ztCheck(args); err != nil {
		return nil, err
	}
	out, err := elevate.Run(exe, append([]string{"helper", "vpn", "zt"}, args...)...)
	if err != nil {
		return nil, err
	}
	list := []ZTNetwork{}
	err = json.Unmarshal([]byte(out), &list)
	return list, err
}

func ztCheck(args []string) error {
	if len(args) == 0 {
		return nil
	}
	ok := len(args) == 2 && (args[0] == "join" || args[0] == "leave") ||
		len(args) == 3 && slices.Contains([]string{"allowManaged", "allowGlobal", "allowDefault", "allowDNS"}, args[0]) && (args[2] == "0" || args[2] == "1")
	if !ok {
		return errors.New("bad request")
	}
	if !ztID.MatchString(args[1]) {
		return bad("zt", args[1])
	}
	return nil
}

func ztHelper(args []string, out io.Writer) error {
	if err := ztCheck(args); err != nil {
		return err
	}
	var err error
	switch len(args) {
	case 2:
		_, err = system("zerotier-cli", args...)
	case 3:
		_, err = system("zerotier-cli", "set", args[1], args[0]+"="+args[2])
	}
	if err != nil {
		return err
	}
	text, err := system("zerotier-cli", "-j", "listnetworks")
	if err != nil {
		return err
	}
	list := []ZTNetwork{}
	if err := json.Unmarshal([]byte(text), &list); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(list)
}
