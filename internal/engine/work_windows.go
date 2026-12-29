package engine

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// atWork reports whether the computer belongs to the domain of a company or a
// school.
func atWork(string) bool { return inDomain() }

var inDomain = sync.OnceValue(func() bool {
	var name *uint16
	var status uint32
	if windows.NetGetJoinInformation(nil, &name, &status) != nil {
		return false
	}
	windows.NetApiBufferFree((*byte)(unsafe.Pointer(name)))
	return status == windows.NetSetupDomainName
})
