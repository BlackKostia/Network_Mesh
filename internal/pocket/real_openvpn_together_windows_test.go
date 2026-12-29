package pocket

import (
	"net"
	"testing"

	"network-mesh/internal/netsetup"
	"network-mesh/internal/vpn"
)

func programFor(exe string) { vpn.Program = func() (string, error) { return exe, nil } }

func loginFor(*testing.T, string) {}

func bindTo(fd uintptr, v4 bool, i *net.Interface) error {
	return netsetup.Bind(fd, v4, uint32(i.Index))
}

func stateOf(names []string, _ func(string) vpn.VPN) (out string) {
	for _, n := range names {
		out += power("Get-Content -Tail 40 '"+openvpnFolder+`\logs\`+n+`\log.txt'`) + "\n\n"
	}
	return out + power("Get-NetIPAddress -AddressFamily IPv4 | Format-Table InterfaceAlias,IPAddress,PrefixLength,AddressState | Out-String; route print -4")
}
