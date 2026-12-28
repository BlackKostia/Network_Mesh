package elevate

import (
	"bytes"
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
// error and what it prints go through values that everybody can read.
const (
	reportKey   = `SOFTWARE\Network_Mesh`
	reportValue = "Error"
	outputValue = "Output"
)

// Output takes what the administrator's part has for Run. It must not be secret.
var Output = &bytes.Buffer{}

// Report leaves the result of the administrator's part for Run.
func Report(err error) {
	k, _, kerr := registry.CreateKey(registry.LOCAL_MACHINE, reportKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if kerr != nil {
		return
	}
	defer k.Close()
	k.DeleteValue(outputValue)
	if err == nil {
		k.DeleteValue(reportValue)
		if Output.Len() > 0 {
			k.SetStringValue(outputValue, Output.String())
		}
		return
	}
	k.SetStringValue(reportValue, err.Error())
}

// Run runs exe as administrator, waits for it and returns what it has written to
// Output. Windows asks the user first, unless the installed program may do this
// without a question, see Quiet.
func Run(exe string, args ...string) (string, error) {
	if out, done, err := Quietly(args...); done {
		return out, err
	}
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
	return await(info.hProcess)
}

// await waits for the administrator's part and returns its result.
func await(process windows.Handle) (string, error) {
	if _, err := windows.WaitForSingleObject(process, windows.INFINITE); err != nil {
		return "", err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(process, &code); err != nil {
		return "", err
	}
	read := func(name string) string {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, reportKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
		if err != nil {
			return ""
		}
		defer k.Close()
		s, _, _ := k.GetStringValue(name)
		return s
	}
	if code == 0 {
		return read(outputValue), nil
	}
	if msg := read(reportValue); msg != "" {
		return "", errors.New(msg)
	}
	return "", fmt.Errorf("the administrator's part failed (exit code %d)", code)
}
