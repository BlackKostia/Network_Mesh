package vpn

import (
	"reflect"
	"testing"
)

func TestServers(t *testing.T) {
	for _, c := range []struct {
		name      string
		got, want []Server
	}{
		{"wireguard", wireguardServers("[Interface]\nPrivateKey = x\n[Peer]\nEndpoint = vpn.example.com:51820 # home\n[Peer]\nendpoint=[2001:db8::1]:443\n[Peer]\nEndpoint = bad;name:1\n"),
			[]Server{{"vpn.example.com", 51820, "udp"}, {"2001:db8::1", 443, "udp"}}},
		{"openvpn", openvpnServers("client\nproto tcp-client\nremote a.example 443\n;remote no.example 1\nremote b.example\nremote 192.0.2.1 1195 udp\nport 444\n"),
			[]Server{{"a.example", 443, "tcp"}, {"b.example", 444, "tcp"}, {"192.0.2.1", 1195, "udp"}}},
		{"NetworkManager", remoteServers("a.example:443:tcp, b.example, 192.0.2.1:1200 [2001:db8::1]:5:udp, 2001:db8::2", "", false),
			[]Server{{"a.example", 443, "tcp"}, {"b.example", 1194, "udp"}, {"192.0.2.1", 1200, "udp"}, {"2001:db8::1", 5, "udp"}, {"2001:db8::2", 1194, "udp"}}},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s: %+v", c.name, c.got)
		}
	}
}
