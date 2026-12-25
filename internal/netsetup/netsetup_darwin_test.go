package netsetup

import (
	"fmt"
	"testing"
)

func TestParseDNS(t *testing.T) {
	const text = `DNS configuration

resolver #1
  nameserver[0] : 192.168.1.1
  if_index : 11 (en0)
  flags    : Request A records

DNS configuration (for scoped queries)

resolver #1
  nameserver[0] : 192.168.1.1
  nameserver[1] : fe80::1%en0
  if_index : 11 (en0)

resolver #2
  nameserver[0] : 10.9.0.1
  if_index : 20 (utun4)
`
	if got := fmt.Sprint(parseDNS(text, "utun4"), parseDNS(text, "en0"), parseDNS(text, "en1")); got != "[10.9.0.1] [192.168.1.1 fe80::1%en0] []" {
		t.Error(got)
	}
}

func TestParsePorts(t *testing.T) {
	got := parsePorts("\nHardware Port: Wi-Fi\nDevice: en0\nEthernet Address: a\n\nHardware Port: Thunderbolt Bridge\nDevice: bridge0\n")
	if got["en0"] != "Wi-Fi" || len(got) != 2 {
		t.Error(got)
	}
}
