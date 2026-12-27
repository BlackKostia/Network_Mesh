package vpn

import (
	"encoding/base64"
	"net"
	"net/netip"
	"slices"
	"strconv"

	"golang.zx2c4.com/wireguard/windows/conf"
)

// settingsOf shows what the file of a WireGuard connection says, without its
// secrets.
func settingsOf(name, text string) (Settings, error) {
	c, err := conf.FromWgQuick(text, name)
	if err != nil {
		return Settings{}, err
	}
	w := &WireGuard{Port: uint32(c.Interface.ListenPort), MTU: uint32(c.Interface.MTU), PeerRoutes: !c.Interface.TableOff}
	for _, a := range c.Interface.Addresses {
		w.Addresses = append(w.Addresses, a.String())
	}
	for _, p := range c.Peers {
		key := p.PublicKey.String()
		x := Peer{Was: key, PublicKey: key, KeepAlive: uint32(p.PersistentKeepalive)}
		if !p.Endpoint.IsEmpty() {
			x.Endpoint = p.Endpoint.String()
		}
		for _, a := range p.AllowedIPs {
			x.AllowedIPs = append(x.AllowedIPs, a.String())
		}
		w.Peers = append(w.Peers, x)
	}
	s := Settings{ID: "wg:" + name, Kind: "WireGuard", Name: name, Basic: true, Search: c.Interface.DNSSearch, Metric: -1, WireGuard: w}
	for _, d := range c.Interface.DNS {
		s.DNS = append(s.DNS, d.String())
	}
	return s, nil
}

func keysOf(name, text string) (Keys, error) {
	c, err := conf.FromWgQuick(text, name)
	if err != nil {
		return Keys{}, err
	}
	k := Keys{Private: c.Interface.PrivateKey.String(), Shared: map[string]string{}}
	k.Public = publicOf(k.Private)
	for _, p := range c.Peers {
		if !p.PresharedKey.IsZero() {
			k.Shared[p.PublicKey.String()] = p.PresharedKey.String()
		}
	}
	return k, nil
}

// textOf writes a file without the comments of the old one. The library keeps
// them, and writes the line below a comment even if it has no value any more,
// which it cannot read afterwards.
func textOf(c *conf.Config) string {
	c.Interface.Comments, c.TrailingComments = conf.SectionComments{}, nil
	for i := range c.Peers {
		c.Peers[i].Comments = conf.SectionComments{}
	}
	return c.ToWgQuick()
}

// withoutCommands drops the commands for the start and the end of a connection.
// They are for other systems as a rule, and the file may come from anybody.
func withoutCommands(name, text string) (string, error) {
	c, err := conf.FromWgQuick(text, name)
	if err != nil {
		return "", err
	}
	i := &c.Interface
	i.PreUp, i.PostUp, i.PreDown, i.PostDown = "", "", "", ""
	return textOf(c), nil
}

func keyOf(text string) (k conf.Key) {
	b, _ := base64.StdEncoding.DecodeString(text) // Settings.check has seen it
	copy(k[:], b)
	return k
}

func prefixesOf(texts []string) (out []netip.Prefix, err error) {
	for _, t := range texts {
		p, err := prefix(t)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// changed puts new settings into the text of a connection. What the settings do
// not mention stays, above all the commands that WireGuard may run.
func changed(name, text string, s Settings) (string, error) {
	s.Basic = true
	if s.Name = name; s.WireGuard == nil {
		return "", errUnknown
	}
	if err := s.check(); err != nil {
		return "", err
	}
	c, err := conf.FromWgQuick(text, name)
	if err != nil {
		return "", err
	}
	w := s.WireGuard
	if w.Port > 65535 {
		return "", bad("option", "ListenPort")
	}
	if w.MTU != 0 && (w.MTU < 576 || w.MTU > 65535) {
		return "", bad("option", "MTU")
	}
	i := &c.Interface
	i.ListenPort, i.MTU = uint16(w.Port), uint16(w.MTU)
	if i.Addresses, err = prefixesOf(w.Addresses); err != nil {
		return "", err
	}
	i.DNS = nil
	for _, d := range s.DNS {
		i.DNS = append(i.DNS, netip.MustParseAddr(d)) // as above
	}
	i.DNSSearch = slices.Clone(s.Search)
	if w.PrivateKey != "" {
		i.PrivateKey = keyOf(w.PrivateKey)
	}
	old := map[string]conf.Peer{}
	for _, p := range c.Peers {
		old[p.PublicKey.String()] = p
	}
	c.Peers = nil
	for _, x := range w.Peers {
		if x.KeepAlive > 65535 {
			return "", bad("option", "PersistentKeepalive")
		}
		p := conf.Peer{PublicKey: keyOf(x.PublicKey), PresharedKey: old[x.Was].PresharedKey, PersistentKeepalive: uint16(x.KeepAlive)}
		if x.SharedKey != "" {
			p.PresharedKey = keyOf(x.SharedKey)
		}
		if p.AllowedIPs, err = prefixesOf(x.AllowedIPs); err != nil {
			return "", err
		}
		if x.Endpoint != "" {
			host, port, _ := net.SplitHostPort(x.Endpoint)
			n, _ := strconv.ParseUint(port, 10, 16)
			p.Endpoint = conf.Endpoint{Host: host, Port: uint16(n)}
		}
		c.Peers = append(c.Peers, p)
	}
	out := textOf(c)
	if err := checkWireGuard(name, out); err != nil {
		return "", err
	}
	// Whatever got past the checks above: no command comes in this way.
	now, err := conf.FromWgQuick(out, name)
	if err != nil {
		return "", err
	}
	if n := now.Interface; n.PreUp != i.PreUp || n.PostUp != i.PostUp || n.PreDown != i.PreDown || n.PostDown != i.PostDown || n.TableOff != i.TableOff {
		return "", bad("option", "PostUp")
	}
	return out, nil
}
