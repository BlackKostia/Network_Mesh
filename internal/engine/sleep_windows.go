package engine

import (
	"log"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	powrprof              = windows.NewLazySystemDLL("powrprof.dll")
	registerSuspendResume = powrprof.NewProc("PowerRegisterSuspendResumeNotification")
	unregisterSuspend     = powrprof.NewProc("PowerUnregisterSuspendResumeNotification")
	kernel32Power         = windows.NewLazySystemDLL("kernel32.dll")
	powerCreateRequest    = kernel32Power.NewProc("PowerCreateRequest")
	powerSetRequest       = kernel32Power.NewProc("PowerSetRequest")
	powerClearRequest     = kernel32Power.NewProc("PowerClearRequest")
)

// sleepers are told about the sleep of Windows. The callback is made once,
// because Go never frees one.
var sleepers sync.Map // *Manager to true

var sleepCallback = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(_ uintptr, kind uint32, _ uintptr) uintptr {
		sleepers.Range(func(m, _ any) bool {
			switch kind {
			case 4: // PBT_APMSUSPEND
				m.(*Manager).fallAsleep(1800 * time.Millisecond) // Windows waits for 2 seconds
			case 7, 18: // PBT_APMRESUMESUSPEND, PBT_APMRESUMEAUTOMATIC
				m.(*Manager).wakeUp()
			}
			return true
		})
		return 0
	})
})

// watchSleep gives the devices back to the router before the computer sleeps.
// Windows leaves little time for that, so the computer does not fall asleep by
// itself while a router sends devices here.
func (m *Manager) watchSleep() {
	sleepers.Store(m, true)
	defer sleepers.Delete(m)
	params := struct{ callback, context uintptr }{callback: sleepCallback()}
	var handle uintptr
	if r, _, _ := registerSuspendResume.Call(2, uintptr(unsafe.Pointer(&params)), uintptr(unsafe.Pointer(&handle))); r != 0 { // DEVICE_NOTIFY_CALLBACK
		log.Printf("sleep: %v", windows.Errno(r))
	} else {
		defer unregisterSuspend.Call(handle)
	}
	var request windows.Handle
	defer func() {
		if request != 0 {
			windows.CloseHandle(request)
		}
	}()
	awake := false
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
		}
		on := m.sendsDevices()
		if on == awake {
			continue
		}
		if request == 0 {
			reason := struct {
				version, flags uint32
				text           *uint16
				_              [2]uintptr // the rest of the union
			}{flags: 1, text: windows.StringToUTF16Ptr("Devices at home use the internet through this computer")} // POWER_REQUEST_CONTEXT_SIMPLE_STRING
			h, _, err := powerCreateRequest.Call(uintptr(unsafe.Pointer(&reason)))
			if windows.Handle(h) == windows.InvalidHandle {
				log.Printf("sleep: %v", err)
				awake = on
				continue
			}
			request = windows.Handle(h)
		}
		if on {
			powerSetRequest.Call(uintptr(request), 1) // PowerRequestSystemRequired
		} else {
			powerClearRequest.Call(uintptr(request), 1)
		}
		awake = on
	}
}
