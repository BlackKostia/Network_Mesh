package engine

import (
	"encoding/json"
	"net/netip"
	"testing"
	"time"

	"network-mesh/internal/netbird"
)

func TestVirtualHardware(t *testing.T) {
	at := func(iface, ip string, mac byte) neighbor {
		return neighbor{iface, netip.MustParseAddr(ip), [6]byte{0xda, 5: mac}}
	}
	n := &nearby{seen: []neighbor{
		at("ztabcdef12", "10.147.20.31", 1), at("ZeroTier One [abc]", "10.147.20.32", 2),
		{"ztabcdef12", netip.MustParseAddr("10.147.20.33"), [6]byte{}},
		at("ztabcdef12", "224.0.0.251", 3), at("tap0", "10.8.0.2", 4), at("docker0", "172.17.0.2", 5),
	}}
	got := n.virtual()
	if len(got) != 2 || got["if:ztabcdef12 10.147.20.31"] != "da:00:00:00:00:01" || got["if:ZeroTier One [abc] 10.147.20.32"] != "da:00:00:00:00:02" {
		t.Errorf("%v", got)
	}
}

func TestLanAddr(t *testing.T) {
	for endpoint, want := range map[string]string{
		"192.168.1.5:41641": "192.168.1.5", "[::ffff:10.0.0.7]:1": "10.0.0.7",
		"203.0.113.5:41641": "", "[fe80::1]:41641": "", "": "", "192.168.1.5": "",
	} {
		got := lanAddr(endpoint)
		if got.IsValid() != (want != "") || want != "" && got.String() != want {
			t.Errorf("%q: %v", endpoint, got)
		}
	}
}

func TestPeerHardware(t *testing.T) {
	peer := func(id, at string) Peer { return Peer{ID: id, at: lanAddr(at)} }
	near := []Nearby{
		{IP: "192.168.1.1", MAC: "aa:00:00:00:00:01", Gateway: true},
		{IP: "192.168.1.5", MAC: "aa:00:00:00:00:05"},
		{IP: "192.168.1.6", MAC: "aa:00:00:00:00:06", Last: 1},
		{IP: "192.168.1.7", MAC: "aa:00:00:00:00:07"}, {IP: "192.168.1.7", MAC: "aa:00:00:00:00:08"},
		{IP: "26.1.2.3", MAC: "aa:00:00:00:00:09", Virtual: true},
	}
	m := &Manager{}
	s := &State{Nearby: near,
		Profiles: []ProfileState{{Peers: []Peer{peer("home", "192.168.1.5:1"), peer("router", "192.168.1.1:1"), peer("gone", "192.168.1.6:1"), peer("two", "192.168.1.7:1"), peer("far", "203.0.113.5:1"), peer("relay", "")}}},
		System:   []SystemNet{{Name: "eth0"}, {Name: "wt0", Official: &Official{Peers: []Peer{peer("nas", "192.168.1.5:2")}}}}}
	got := m.hardwareLocked(map[string]string{}, s)
	if len(got) != 2 || got["home"] != "aa:00:00:00:00:05" || got["nas"] != got["home"] {
		t.Errorf("%v", got)
	}
	// Later nothing goes there, so there is no direct way.
	got = m.hardwareLocked(map[string]string{}, &State{Profiles: []ProfileState{{Peers: []Peer{peer("home", "")}}}})
	if len(got) != 1 || got["home"] == "" {
		t.Errorf("forgotten: %v", got)
	}
}

func TestNetBirdLan(t *testing.T) {
	s := &netbird.Status{State: "Connected", IP: "100.92.0.1/16"}
	if err := json.Unmarshal([]byte(`[
		{"publicKey": "a", "netbirdIp": "100.92.0.2", "iceCandidateType": {"local": "host", "remote": "host"}, "iceCandidateEndpoint": {"local": "192.168.1.2:51820", "remote": "192.168.1.5:51820"}},
		{"publicKey": "b", "netbirdIp": "100.92.0.3", "iceCandidateType": {"local": "host", "remote": "prflx"}, "iceCandidateEndpoint": {"local": "192.168.1.2:51820", "remote": "192.168.1.6:51820"}}]`), &s.Peers.Details); err != nil {
		t.Fatal(err)
	}
	for _, p := range netBirdOf(s).Peers {
		if p.at.IsValid() != (p.ID == "a") {
			t.Errorf("%+v", p)
		}
	}
}

// TestNearbyHardware checks that a repeater's address is not shown as that of
// the devices behind it.
func TestNearbyHardware(t *testing.T) {
	n := &nearby{at: time.Now()}
	add := func(ip string, last byte, k known) {
		x := neighbor{"nm-test0", netip.MustParseAddr(ip), [6]byte{0x50, 0xc7, 0xbf, 1, 2, last}}
		k.mac = x.mac
		*n.of(x), n.seen = k, append(n.seen, x)
	}
	router := told{title: "Repeater"}
	router.add(kRouter, sure, byItself)
	add("192.168.0.7", 0x10, known{told: router, asked: true})
	add("192.168.0.101", 0x11, known{asked: true})
	add("192.168.0.104", 0x11, known{asked: true, told: told{title: "Printer"}})
	add("192.168.0.105", 0x80, known{asked: true})
	add("192.168.0.106", 0x90, known{asked: true})
	n.seen[4].mac = [6]byte{}
	n.known[n.seen[4].ip].mac = [6]byte{}
	want := map[string]string{"192.168.0.7": "50:c7:bf:01:02:10", "192.168.0.105": "50:c7:bf:01:02:80"}
	for _, d := range n.list() {
		if d.MAC != want[d.IP] {
			t.Errorf("%s: %q, not %q", d.IP, d.MAC, want[d.IP])
		}
	}
}
