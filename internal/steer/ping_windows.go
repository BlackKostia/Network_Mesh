package steer

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	icmpCreate  = iphlpapi.NewProc("IcmpCreateFile")
	icmp6Create = iphlpapi.NewProc("Icmp6CreateFile")
	icmpClose   = iphlpapi.NewProc("IcmpCloseHandle")
	icmpSend    = iphlpapi.NewProc("IcmpSendEcho2Ex")
	icmp6Send   = iphlpapi.NewProc("Icmp6SendEcho2")
)

var errNoAnswer = errors.New("no answer")

// SendPing asks Windows to send an echo request from an address of this
// computer, which also decides about the adapter.
func SendPing(src, dst netip.Addr, data []byte, hops uint8) (from netip.Addr, passed bool, err error) {
	const wait = 4000 // milliseconds
	const expired = 11013
	create := icmpCreate
	if dst.Is6() {
		create = icmp6Create
	}
	h, _, err := create.Call()
	if windows.Handle(h) == windows.InvalidHandle {
		return from, false, err
	}
	defer icmpClose.Call(h)
	options := struct {
		ttl, tos, flags, size uint8
		data                  uintptr
	}{ttl: hops}
	var pin runtime.Pinner
	defer pin.Unpin()
	var body *byte
	if len(data) > 0 {
		body = &data[0]
		pin.Pin(body)
	}
	out := make([]byte, 256+len(data))
	if dst.Is6() {
		at := func(a netip.Addr) *windows.RawSockaddrInet6 {
			return &windows.RawSockaddrInet6{Family: windows.AF_INET6, Addr: a.As16()}
		}
		n, _, _ := icmp6Send.Call(h, 0, 0, 0, uintptr(unsafe.Pointer(at(src))), uintptr(unsafe.Pointer(at(dst))), uintptr(unsafe.Pointer(body)), uintptr(len(data)), uintptr(unsafe.Pointer(&options)), uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)), wait)
		// The answer has a packed address of 26 bytes, then the status.
		if n == 0 || binary.NativeEndian.Uint32(out[28:]) != 0 {
			return from, false, errNoAnswer
		}
		return dst, false, nil
	}
	s, d := src.As4(), dst.As4()
	n, _, _ := icmpSend.Call(h, 0, 0, 0, uintptr(binary.NativeEndian.Uint32(s[:])), uintptr(binary.NativeEndian.Uint32(d[:])), uintptr(unsafe.Pointer(body)), uintptr(len(data)), uintptr(unsafe.Pointer(&options)), uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)), wait)
	if n == 0 {
		return from, false, errNoAnswer
	}
	from = netip.AddrFrom4([4]byte(out[:4]))
	switch binary.NativeEndian.Uint32(out[4:]) {
	case 0:
		return from, false, nil
	case expired:
		return from, true, nil
	}
	return from, false, errNoAnswer
}
