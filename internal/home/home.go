// Package home gives a VPN of this computer to other devices at home, such as a
// TV. Those use the computer as their gateway. The rules belong to the system,
// so they hold without the app, while the VPN is off, and after a restart.
package home

import (
	"errors"
	"net/netip"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
)

// What State.Status can be.
const (
	Works   = "works"
	Down    = "down"    // the VPN is off, so the devices have no internet
	Open    = "open"    // the VPN is off, and they may go without it for a while
	Away    = "away"    // the computer is in another network now
	NoWiFi  = "nowifi"  // the computer does not make its Wi-Fi network now
	Stopped = "stopped" // nobody looks after the rules
	Failed  = "failed"  // see State.Error
	Greedy  = "greedy"  // the VPN closes every other adapter
	Rules   = "rules"   // programs have VPNs of their own, so there is no way without one
)

// Direct in the place of a VPN means that the devices go through this computer
// and then on without a VPN.
const Direct = config.HomeDirect

// OpenTime is how long the devices may go without the VPN.
const OpenTime = time.Hour

// PublicDNS answers questions if the VPN brings no name server. The questions
// go through the VPN.
var PublicDNS = netip.AddrFrom4([4]byte{9, 9, 9, 9})

// State is what the window shows.
type State struct {
	Supported bool   `json:"supported"`
	On        bool   `json:"on"`
	VPN       string `json:"vpn,omitempty"` // its ID, or Direct
	Status    string `json:"status,omitempty"`
	Error     string `json:"error,omitempty"`
	// Open is until when the devices may go without the VPN, in Unix seconds.
	Open int64 `json:"open,omitempty"`
	// WiFi means that the devices are in a Wi-Fi network of this computer.
	WiFi bool `json:"wifi,omitempty"`
	// Numbers are what is typed into a device.
	Numbers *Numbers `json:"numbers,omitempty"`
	// Moved means that the computer has another address than the one that was
	// typed into the devices.
	Moved bool `json:"moved,omitempty"`
	// Was is that earlier address.
	Was     string   `json:"was,omitempty"`
	Devices []Device `json:"devices"`
	// Names are the hardware addresses of the devices whose sites are read.
	Names []string `json:"names,omitempty"`
}

// Device is one that has used the computer as its gateway in the last minutes.
type Device struct {
	IP string `json:"ip"`
	// Works means that it also got answers through the VPN.
	Works bool `json:"works"`
}

// Numbers are what is typed into a device.
type Numbers struct {
	Mask    string `json:"mask"`
	Gateway string `json:"gateway"` // this computer
	DNS     string `json:"dns"`
	// IP is an address that nobody answered at. Only Look finds one.
	IP string `json:"ip,omitempty"`
	// V6 means that the home network also has the new kind of internet
	// addresses, with which a device can go past the computer.
	V6 bool `json:"v6,omitempty"`
}

var (
	errRequest = errors.New("bad request")
	// ErrNoLAN means that the computer is not in a home network now.
	ErrNoLAN = errors.New("the computer is not in a home network")
	// ErrOff means that the VPN must be on to be shared.
	ErrOff = errors.New("this VPN is not connected")
	// ErrNoWiFi means that the computer does not make the Wi-Fi network.
	ErrNoWiFi = errors.New("the Wi-Fi network of the computer does not work")
)

// lan is the home network of the computer.
type lan struct {
	Iface  string       `json:"iface"`
	Prefix netip.Prefix `json:"prefix"` // the computer's own address in it
	Router netip.Addr   `json:"router"`
	MAC    string       `json:"mac"` // of the router, to tell networks apart that use the same addresses
}

// LAN is for the engine, which does the work on Windows.
type LAN = lan

// Same reports whether l is the network that was chosen, maybe on another
// adapter or with another address of the computer.
func (l lan) Same(was lan) bool {
	return l.Prefix.Masked() == was.Prefix.Masked() && (l.MAC == was.MAC || was.MAC == "")
}

// Numbers says what to type into a device in this network.
func (l lan) Numbers(dns netip.Addr) *Numbers {
	m := uint32(0xffffffff) << (32 - l.Prefix.Bits())
	mask := netip.AddrFrom4([4]byte{byte(m >> 24), byte(m >> 16), byte(m >> 8), byte(m)})
	return &Numbers{Mask: mask.String(), Gateway: l.Prefix.Addr().String(), DNS: dns.String()}
}

// spare lists addresses to try for a device, from the end of the network, where
// routers seldom give out addresses themselves.
func (l lan) spare() (out []netip.Addr) {
	net := l.Prefix.Masked()
	b := net.Addr().As4()
	base := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	size := uint32(1) << (32 - net.Bits())
	for n := size - 5; n > size/2 && len(out) < 60; n-- {
		x := base + n
		ip := netip.AddrFrom4([4]byte{byte(x >> 24), byte(x >> 16), byte(x >> 8), byte(x)})
		if ip != l.Prefix.Addr() && ip != l.Router {
			out = append(out, ip)
		}
	}
	return out
}

// usable reports whether devices can live in the network.
func usable(p netip.Prefix) bool {
	return p.Addr().Is4() && p.Addr().IsPrivate() && p.Bits() >= 16 && p.Bits() <= 28
}

// Set shares a VPN, or stops sharing if vpn is empty. It asks for the
// administrator's confirmation.
// With an adapter in wifi, it is shared with the Wi-Fi network that the
// computer makes there, and not with the home network.
func Set(exe, vpn, wifi string) error {
	args := []string{"helper", "home", "off"}
	if vpn != "" {
		args = []string{"helper", "home", "set", vpn}
		if wifi != "" {
			args = append(args, wifi)
		}
	}
	_, err := elevate.Run(exe, args...)
	return err
}

// Free lets the devices go without the VPN for a while.
func Free(exe string, on bool) error {
	_, err := elevate.Run(exe, "helper", "home", map[bool]string{true: "open", false: "close"}[on])
	return err
}

// Helper does the administrator's part.
func Helper(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "set":
		return install(args[1], "")
	case len(args) == 3 && args[0] == "set" && args[2] != "":
		return install(args[1], args[2])
	case len(args) > 0 && args[0] == "names":
		return names(args[1:])
	case len(args) != 1:
		return errRequest
	case args[0] == "off":
		return remove()
	case args[0] == "open":
		return open(time.Now().Add(OpenTime))
	case args[0] == "close":
		return open(time.Time{})
	}
	return errRequest
}

// SetNames has the names of the sites read that some devices open, given by
// their hardware addresses. None ends that. It asks for the administrator's
// confirmation.
func SetNames(exe string, macs []string) error {
	_, err := elevate.Run(exe, append([]string{"helper", "home", "names"}, macs...)...)
	return err
}

// Name is a site that a device has opened.
type Name struct {
	Time time.Time
	MAC  string
	Site string
}
