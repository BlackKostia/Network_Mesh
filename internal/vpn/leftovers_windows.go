package vpn

import (
	"log"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The driver removes the adapter of a tunnel that ends through a program in
// Windows\Sysnative. On ARM, where this program runs as one for x64, Windows
// has no such folder, so each adapter would stay behind, switched off.

const netClass = "{4D36E972-E325-11CE-BFC1-08002BE10318}" // all network adapters

func onARM() bool {
	var process, native uint16
	err := windows.IsWow64Process2(windows.CurrentProcess(), &process, &native)
	return err == nil && native == 0xaa64 // IMAGE_FILE_MACHINE_ARM64
}

// ofTunnel reports whether an adapter has the name of a tunnel. Windows adds a
// number if the name was taken.
func ofTunnel(adapter, tunnel string) bool {
	return regexp.MustCompile(`(?i)^` + regexp.QuoteMeta(tunnel) + `( \d+)?$`).MatchString(adapter)
}

// removeLeftovers removes the adapters that earlier runs of a tunnel have left.
// Another tunnel may be starting now, so those of others stay.
func removeLeftovers(tunnel string) {
	if !onARM() {
		return
	}
	class, err := windows.GUIDFromString(netClass)
	if err != nil {
		return
	}
	set, err := windows.SetupDiGetClassDevsEx(&class, `SWD\WireGuard`, 0, 0, 0, "")
	if err != nil {
		log.Print(err)
		return
	}
	defer set.Close()
	// Windows gives a service half a minute to answer. The next start goes on.
	for i, start := 0, time.Now(); time.Since(start) < 10*time.Second; i++ {
		d, err := set.EnumDeviceInfo(i)
		if err != nil {
			return
		}
		var status, problem uint32
		if windows.CM_Get_DevNode_Status(&status, &problem, d.DevInst, 0) == nil {
			continue // it is there, so some tunnel uses it
		}
		id, err := set.DeviceInstanceID(d)
		if err != nil {
			continue
		}
		// The last part of its ID is the one of the adapter.
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Network\`+netClass+`\`+id[strings.LastIndex(id, `\`)+1:]+`\Connection`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		name, _, err := k.GetStringValue("Name")
		k.Close()
		if err != nil || !ofTunnel(name, tunnel) {
			continue
		}
		if err := run(system32("pnputil.exe"), "/remove-device", id); err != nil {
			log.Printf("the old adapter %s stays: %v", name, err)
		}
	}
}
