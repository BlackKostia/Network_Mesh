package pocket

import (
	"net"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"network-mesh/internal/vpn"
)

func programFor(string) {}

// loginFor has NetworkManager know the password, which it does not read from the file.
func loginFor(t *testing.T, id string) {
	out, err := exec.Command("nmcli", "connection", "modify", strings.TrimPrefix(id, "nm:"), "+vpn.data", "username=kostia", "+vpn.data", "password-flags=0",
		"vpn.secrets", "password=secret word").CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func bindTo(fd uintptr, _ bool, i *net.Interface) error {
	return unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, i.Name)
}

func stateOf([]string, func(string) vpn.VPN) string {
	out, _ := exec.Command("sh", "-c", "ip addr; ip rule; ip route show table all; nmcli connection show; tail -60 /tmp/nm.log").CombinedOutput()
	return string(out)
}
