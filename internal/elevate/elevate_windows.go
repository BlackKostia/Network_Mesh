package elevate

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// shellExecuteInfo is SHELLEXECUTEINFOW.
type shellExecuteInfo struct {
	size      uint32
	mask      uint32
	hwnd      uintptr
	verb      *uint16
	file      *uint16
	params    *uint16
	directory *uint16
	show      int32
	instApp   uintptr
	idList    uintptr
	class     *uint16
	keyClass  uintptr
	hotKey    uint32
	iconOrMon uintptr
	hProcess  windows.Handle
}

var shellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// Windows passes on nothing but a number from the administrator's part, so its
// error goes through a value that everybody can read.
const (
	reportKey   = `SOFTWARE\Network_Mesh`
	reportValue = "Error"
)

// Report leaves the result of the administrator's part for Run.
func Report(err error) {
	k, _, kerr := registry.CreateKey(registry.LOCAL_MACHINE, reportKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if kerr != nil {
		return
	}
	defer k.Close()
	if err == nil {
		k.DeleteValue(reportValue)
		return
	}
	k.SetStringValue(reportValue, err.Error())
}

// Run runs exe as administrator and waits for it. Windows does not pass on what
// it prints, so the string is always empty.
func Run(exe string, args ...string) (string, error) {
	const seeMaskNoCloseProcess = 0x40
	params := windows.ComposeCommandLine(args)
	info := shellExecuteInfo{
		mask:   seeMaskNoCloseProcess,
		verb:   windows.StringToUTF16Ptr("runas"),
		file:   windows.StringToUTF16Ptr(exe),
		params: windows.StringToUTF16Ptr(params),
		show:   windows.SW_HIDE,
	}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, err := shellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return "", ErrDeclined
		}
		return "", err
	}
	defer windows.CloseHandle(info.hProcess)
	if _, err := windows.WaitForSingleObject(info.hProcess, windows.INFINITE); err != nil {
		return "", err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.hProcess, &code); err != nil {
		return "", err
	}
	if code != 0 {
		if k, err := registry.OpenKey(registry.LOCAL_MACHINE, reportKey, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
			defer k.Close()
			if msg, _, err := k.GetStringValue(reportValue); err == nil && msg != "" {
				return "", errors.New(msg)
			}
		}
		return "", fmt.Errorf("the administrator's part failed (exit code %d)", code)
	}
	return "", nil
}
