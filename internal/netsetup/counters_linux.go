package netsetup

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var netClass = "/sys/class/net" // tests use another folder

// Counters reads the traffic of the named adapters.
func Counters(names []string) (out []Counter) {
	for _, name := range names {
		dir := filepath.Join(netClass, name)
		read := func(file string) (int64, error) {
			b, err := os.ReadFile(filepath.Join(dir, "statistics", file))
			if err != nil {
				return 0, err
			}
			return strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		}
		in, err1 := read("rx_bytes")
		sent, err2 := read("tx_bytes")
		if err1 != nil || err2 != nil {
			continue
		}
		_, err := os.Stat(filepath.Join(dir, "tun_flags"))
		event, _ := os.ReadFile(filepath.Join(dir, "uevent"))
		out = append(out, Counter{name, err == nil || strings.Contains(string(event), "DEVTYPE=wireguard") || strings.HasPrefix(name, "ppp"), in, sent})
	}
	return out
}
