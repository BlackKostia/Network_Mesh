package engine

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

var workKnown struct {
	sync.Mutex
	at  time.Time
	ids string // the active connections
	is  map[string]bool
}

// atWork reports whether an adapter is in a Wi-Fi network where everybody has
// an account of their own, as in companies and schools.
func atWork(iface string) bool {
	k := &workKnown
	k.Lock()
	defer k.Unlock()
	if time.Since(k.at) > 30*time.Second {
		k.at = time.Now()
		if ids := nmcli("-g", "UUID,TYPE,DEVICE", "connection", "show", "--active"); ids != k.ids || k.is == nil {
			k.ids, k.is = ids, map[string]bool{}
			for line := range strings.Lines(ids) {
				if f := strings.SplitN(strings.TrimSpace(line), ":", 3); len(f) == 3 && f[1] == "802-11-wireless" {
					k.is[f[2]] = strings.Contains(nmcli("-g", "802-11-wireless-security.key-mgmt", "connection", "show", "uuid", f[0]), "eap")
				}
			}
		}
	}
	return k.is[iface]
}

func nmcli(args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "nmcli", args...).Output()
	return string(out)
}
