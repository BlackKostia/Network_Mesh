package netsetup

import (
	"os/exec"
	"strings"
	"sync"
	"time"
)

var ports struct {
	sync.Mutex
	kinds map[string]string
	read  time.Time
}

// Kind says what an adapter is. In macOS Wi-Fi and Ethernet are both "en".
func Kind(name string) string {
	if strings.HasPrefix(name, "bridge1") || strings.HasPrefix(name, "vmenet") {
		return "VM"
	}
	if strings.HasPrefix(name, "feth") {
		return "ZeroTier"
	}
	if tunnel(name) {
		return "VPN"
	}
	ports.Lock()
	defer ports.Unlock()
	if _, ok := ports.kinds[name]; !ok && time.Since(ports.read) > time.Minute {
		out, _ := exec.Command("/usr/sbin/networksetup", "-listallhardwareports").Output()
		ports.kinds, ports.read = parsePorts(string(out)), time.Now()
	}
	return ports.kinds[name]
}

func parsePorts(text string) map[string]string {
	out := map[string]string{}
	port := ""
	for line := range strings.Lines(text) {
		if v, ok := strings.CutPrefix(line, "Hardware Port: "); ok {
			port = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(line, "Device: "); ok {
			out[strings.TrimSpace(v)] = port
		}
	}
	return out
}
