package sysproxy

import (
	"errors"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const settingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// Supported reports whether this package can change the system's settings.
func Supported() bool { return true }

func current() (addr string, other bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, settingsKey, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	addr, _, _ = k.GetStringValue("AutoConfigURL")
	on, _, _ := k.GetIntegerValue("ProxyEnable")
	return addr, on != 0
}

func set(addr string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, settingsKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if addr != "" {
		err = k.SetStringValue("AutoConfigURL", addr)
	} else if err = k.DeleteValue("AutoConfigURL"); errors.Is(err, registry.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return err
	}
	// Tell running programs. They would otherwise notice after a restart.
	const settingsChanged, refresh = 39, 37
	setOption := windows.NewLazySystemDLL("wininet.dll").NewProc("InternetSetOptionW")
	if setOption.Find() == nil {
		setOption.Call(0, settingsChanged, 0, 0)
		setOption.Call(0, refresh, 0, 0)
	}
	return nil
}
