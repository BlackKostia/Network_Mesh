package owner

import (
	"encoding/binary"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// mine reports whether the program that has connected from from to to runs in
// this session of Windows, or is a service, for example the one that gets the
// proxy settings for programs. Each person who is signed in has an own session.
func mine(from, to netip.AddrPort) bool {
	var own uint32
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &own) != nil || own == 0 {
		return true // for whom a service works is unknown
	}
	table, err := connections()
	if err != nil {
		return true
	}
	pid, ok := find(table, from, to)
	if !ok {
		return false
	}
	session, ok, err := sessionOf(pid)
	return err != nil || ok && (session == own || session == 0)
}

// connections returns a MIB_TCPTABLE_OWNER_PID. It has the connections of IPv6
// sockets to IPv4 addresses too.
func connections() ([]byte, error) {
	const allRows = 5 // TCP_TABLE_OWNER_PID_ALL
	size := uint32(64 << 10)
	for {
		b := make([]byte, size)
		r, _, _ := getExtendedTCPTable.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, allRows, 0)
		switch err := windows.Errno(r); err {
		case 0:
			return b, nil
		case windows.ERROR_INSUFFICIENT_BUFFER:
			size += 4 << 10 // it can grow until the next call
		default:
			return nil, err
		}
	}
}

func find(table []byte, from, to netip.AddrPort) (pid uint32, ok bool) {
	const row = 24 // state, own address and port, the other's, process
	n := int(binary.LittleEndian.Uint32(table))
	for i := range n {
		b := table[4+i*row:]
		if len(b) < row {
			break
		}
		at := func(o int) netip.AddrPort {
			return netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[o:])), binary.BigEndian.Uint16(b[o+4:]))
		}
		if at(4) == from && at(12) == to {
			return binary.LittleEndian.Uint32(b[20:]), true
		}
	}
	return 0, false
}

// sessionOf looks into the list of all processes, because an ordinary user may
// not open those of others.
func sessionOf(pid uint32) (session uint32, ok bool, err error) {
	size := uint32(512 << 10)
	for {
		buf := make([]uint64, size/8) // for its alignment
		var need uint32
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(&buf[0]), size, &need)
		if err == windows.STATUS_INFO_LENGTH_MISMATCH {
			size = (max(size, need) + 64<<10) &^ 7
			continue
		}
		if err != nil {
			return 0, false, err
		}
		for p := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&buf[0])); ; p = (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Add(unsafe.Pointer(p), p.NextEntryOffset)) {
			if uint32(p.UniqueProcessID) == pid {
				return p.SessionID, true, nil
			}
			if p.NextEntryOffset == 0 {
				return 0, false, nil
			}
		}
	}
}
