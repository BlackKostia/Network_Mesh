package steer

import (
	"encoding/binary"
	"net/netip"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapi = windows.NewLazySystemDLL("iphlpapi.dll")
	tcpTable = iphlpapi.NewProc("GetExtendedTcpTable")
	udpTable = iphlpapi.NewProc("GetExtendedUdpTable")
)

const (
	tcpOwnerPIDAll = 5 // TCP_TABLE_OWNER_PID_ALL
	udpOwnerPID    = 1 // UDP_TABLE_OWNER_PID
)

func table(proc *windows.LazyProc, family, class uintptr) []byte {
	size := uint32(64 << 10)
	for range 5 {
		b := make([]byte, size)
		r, _, _ := proc.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size)), 0, family, class, 0)
		switch windows.Errno(r) {
		case 0:
			return b
		case windows.ERROR_INSUFFICIENT_BUFFER:
			size += 16 << 10
		default:
			return nil
		}
	}
	return nil
}

// Owner returns the process that has the local end of a connection, or 0.
func Owner(network string, src, dst netip.AddrPort) uint32 {
	v4 := src.Addr().Is4()
	family := uintptr(windows.AF_INET6)
	if v4 {
		family = windows.AF_INET
	}
	// Where the fields of a row are. Ports are in network byte order.
	type layout struct{ row, addr, port, raddr, rport, pid int }
	var l layout
	var b []byte
	tcp := network == "tcp"
	switch {
	case tcp && v4:
		l, b = layout{24, 4, 8, 12, 16, 20}, table(tcpTable, family, tcpOwnerPIDAll)
	case tcp:
		l, b = layout{56, 0, 20, 24, 44, 52}, table(tcpTable, family, tcpOwnerPIDAll)
	case v4:
		l, b = layout{12, 0, 4, 0, 0, 8}, table(udpTable, family, udpOwnerPID)
	default:
		l, b = layout{28, 0, 20, 0, 0, 24}, table(udpTable, family, udpOwnerPID)
	}
	if len(b) < 4 {
		return 0
	}
	n, ip, any := int(binary.NativeEndian.Uint32(b)), src.Addr().AsSlice(), uint32(0)
	for i := range n {
		at := 4 + i*l.row
		if at+l.row > len(b) {
			break
		}
		r := b[at : at+l.row]
		if binary.BigEndian.Uint16(r[l.port:]) != src.Port() {
			continue
		}
		pid := binary.NativeEndian.Uint32(r[l.pid:])
		local := string(r[l.addr : l.addr+len(ip)])
		if tcp {
			if local == string(ip) && binary.BigEndian.Uint16(r[l.rport:]) == dst.Port() && string(r[l.raddr:l.raddr+len(ip)]) == string(dst.Addr().AsSlice()) {
				return pid
			}
			continue
		}
		if local == string(ip) {
			return pid
		}
		if strings.Trim(local, "\x00") == "" {
			any = pid
		}
	}
	if any == 0 && !tcp && v4 {
		// A socket for both families is only in the other table.
		return ownerOfBoth(src.Port())
	}
	return any
}

func ownerOfBoth(port uint16) uint32 {
	b := table(udpTable, windows.AF_INET6, udpOwnerPID)
	if len(b) < 4 {
		return 0
	}
	for i := range int(binary.NativeEndian.Uint32(b)) {
		at := 4 + i*28
		if at+28 > len(b) {
			break
		}
		if r := b[at:]; binary.BigEndian.Uint16(r[20:]) == port && strings.Trim(string(r[:16]), "\x00") == "" {
			return binary.NativeEndian.Uint32(r[24:])
		}
	}
	return 0
}

// Path returns the .exe file of a process as Real does.
func Path(pid uint32) string {
	if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid); err == nil {
		defer windows.CloseHandle(h)
		b := make([]uint16, 1<<15)
		n := uint32(len(b))
		if windows.QueryFullProcessImageName(h, 0, &b[0], &n) == nil {
			return Real(windows.UTF16ToString(b[:n]))
		}
	}
	return pathOfOther(pid)
}

// pathOfOther also knows programs of the administrator and of other accounts,
// which this one may not open.
func pathOfOther(pid uint32) string {
	b := make([]uint16, 1<<15-1)
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&b[0])
	q := struct {
		pid  uintptr
		name windows.NTUnicodeString
	}{uintptr(pid), windows.NTUnicodeString{MaximumLength: uint16(len(b) * 2), Buffer: &b[0]}}
	if windows.NtQuerySystemInformation(windows.SystemProcessIdInformation, unsafe.Pointer(&q), uint32(unsafe.Sizeof(q)), nil) != nil || q.name.Length == 0 {
		return ""
	}
	return Real(`\\?\GLOBALROOT` + windows.UTF16ToString(b[:q.name.Length/2]))
}
