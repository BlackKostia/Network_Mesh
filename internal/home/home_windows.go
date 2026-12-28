package home

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// On Windows the engine carries the connections of the devices on, see
// engine.homeState, so the administrator's part is in the package netsetup.

var errUnsupported = errors.New("not used on this system")

// Get is not used: the engine knows the state.
func Get() State { return State{Devices: []Device{}} }

// RunService is only for Linux.
func RunService() error { return errUnsupported }

// Reapply is only for Linux.
func Reapply() error { return nil }

func install(_, _ string) error { return errUnsupported }
func remove() error             { return nil }
func open(time.Time) error      { return errUnsupported }

var sendARP = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("SendARP")

// MACOf asks for the hardware address of a device in a network of this
// computer. It waits for seconds if there is none.
func MACOf(ip netip.Addr) string {
	a := ip.As4()
	var mac [8]byte
	size := uint32(len(mac))
	r, _, _ := sendARP.Call(uintptr(*(*uint32)(unsafe.Pointer(&a))), 0, uintptr(unsafe.Pointer(&mac)), uintptr(unsafe.Pointer(&size)))
	if r != 0 || size != 6 {
		return ""
	}
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5])
}

// Find returns the home network of the computer.
func Find() (LAN, error) {
	table, err := winipcfg.GetIPForwardTable2(windows.AF_INET)
	if err != nil {
		return LAN{}, err
	}
	slices.SortStableFunc(table, func(a, b winipcfg.MibIPforwardRow2) int { return int(int64(a.Metric) - int64(b.Metric)) })
	for i := range table {
		r := &table[i]
		router := r.NextHop.Addr()
		if p := r.DestinationPrefix.Prefix(); !p.IsValid() || p.Bits() != 0 || !router.IsPrivate() {
			continue
		}
		row, err := r.InterfaceLUID.Interface()
		// A cable or Wi-Fi, also if Hyper-V has put its switch in between.
		if err != nil || row.OperStatus != winipcfg.IfOperStatusUp ||
			row.InterfaceAndOperStatusFlags&winipcfg.IAOSFHardwareInterface == 0 && !strings.HasPrefix(row.Description(), "Hyper-V Virtual Ethernet") {
			continue
		}
		card, err := net.InterfaceByIndex(int(r.InterfaceIndex))
		if err != nil {
			continue
		}
		addrs, _ := card.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && usable(p) && p.Contains(router) {
				return LAN{card.Name, p, router, MACOf(router)}, nil
			}
		}
	}
	return LAN{}, ErrNoLAN
}

// Look finds the numbers for a device before anything is changed.
func Look() (*Numbers, error) {
	l, err := Find()
	if err != nil {
		return nil, err
	}
	n := l.Numbers(PublicDNS)
	n.V6 = Sixth(l.Iface)
	list := l.spare()
	for some := range slices.Chunk(list, 12) {
		taken := make([]bool, len(some))
		var wg sync.WaitGroup
		for i, ip := range some {
			wg.Go(func() { taken[i] = MACOf(ip) != "" })
		}
		wg.Wait()
		if i := slices.Index(taken, false); i >= 0 {
			n.IP = some[i].String()
			break
		}
	}
	return n, nil
}

// Sixth reports whether a network leads to the internet with IPv6 too.
func Sixth(iface string) bool {
	i, err := net.InterfaceByName(iface)
	if err != nil {
		return false
	}
	table, err := winipcfg.GetIPForwardTable2(windows.AF_INET6)
	return err == nil && slices.ContainsFunc(table, func(r winipcfg.MibIPforwardRow2) bool {
		p := r.DestinationPrefix.Prefix()
		return int(r.InterfaceIndex) == i.Index && p.IsValid() && p.Bits() == 0
	})
}

func names([]string) error { return errUnsupported }

// Names is only for Linux.
func Names() []Name { return nil }
