package vpn

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	key1 = "xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg="
	key2 = "TrMvSoP4jYQlY6RIzBgbssQqY3vxI2Pi+y71lOWWXX0="
)

func TestCheck(t *testing.T) {
	good := Settings{Name: "a", DNS: []string{"10.0.0.1", "fd00::1"}, Routes: []string{"10.1.0.0/16 via 10.0.0.1", "10.2.0.1"},
		WireGuard: &WireGuard{Interface: "wg-0", Addresses: []string{"10.9.0.2/24"}, Peers: []Peer{{PublicKey: key1, Endpoint: "vpn.example.com:51820", AllowedIPs: []string{"0.0.0.0/0"}}}}}
	if err := good.check(); err != nil {
		t.Fatal(err)
	}
	for want, s := range map[string]Settings{
		"vpn_name":      {},
		"vpn_address":   {Name: "a", DNS: []string{"dns"}},
		"vpn_endpoint":  {Name: "a", WireGuard: &WireGuard{Interface: "wg0", Peers: []Peer{{PublicKey: key1, Endpoint: "host"}}}},
		"vpn_key":       {Name: "a", WireGuard: &WireGuard{Interface: "wg0", Peers: []Peer{{PublicKey: "short"}}}},
		"vpn_interface": {Name: "a", WireGuard: &WireGuard{Interface: "much-too-long-name"}},
		"vpn_option":    {Name: "a", Options: map[string]string{"up script": "x"}},
		"vpn_twice":     {Name: "a", WireGuard: &WireGuard{Interface: "wg0", Peers: []Peer{{PublicKey: key1}, {PublicKey: key1}}}},
	} {
		if err := s.check(); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestZeroTierArguments(t *testing.T) {
	const id = "8056c2e21c000001"
	for _, a := range [][]string{{}, {"join", id}, {"leave", id}, {"allowDNS", id, "1"}} {
		if err := ztCheck(a); err != nil {
			t.Error(a, err)
		}
	}
	for _, a := range [][]string{{"join", "../x"}, {"join"}, {"allowDNS", id, "2"}, {"dump", id}, {"set", id, "1"}} {
		if ztCheck(a) == nil {
			t.Error(a, "passed")
		}
	}
}

func TestTaken(t *testing.T) {
	p := profile{}
	p.set("vpn", "data", map[string]string{"ca": "/home/a/.cert/nm-openvpn/x-ca.pem", "key": "/home/a/.cert/nm-openvpn/x-key.pem", "remote": "vpn.example.net",
		"cert": "/home/a/keys/own.pem", "ta": "/home/b/.cert/nm-openvpn/y-tls-auth.pem", "crl-verify-file": "/home/a/.cert/nm-openvpn/../../own.pem"})
	got := p.taken("/home/a")
	slices.Sort(got)
	if want := []string{"/home/a/.cert/nm-openvpn/x-ca.pem", "/home/a/.cert/nm-openvpn/x-key.pem"}; !slices.Equal(got, want) {
		t.Error(got)
	}
}

// TestRemoveKeys needs a NetworkManager that may be played with, and a file
// with the keys inside, as providers give it.
func TestRemoveKeys(t *testing.T) {
	file := os.Getenv("NM_TEST_FILE")
	if file == "" {
		t.Skip("NM_TEST_FILE is not set")
	}
	var ids []string
	for range 2 { // both use the same files
		id, err := Import(file)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	_, p, err := load(strings.TrimPrefix(ids[0], "nm:"))
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	files := p.taken(home)
	if len(files) == 0 {
		t.Fatal("no files")
	}
	for i, id := range ids {
		if err := Remove(id); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if _, err := os.Stat(f); (err == nil) != (i == 0) {
				t.Errorf("%s after %d: %v", f, i+1, err)
			}
		}
	}
}

// TestNetworkManager needs a NetworkManager that may be played with: a WireGuard
// connection that is off, and a running OpenVPN connection with a password.
func TestNetworkManager(t *testing.T) {
	wg, ovpn := os.Getenv("NM_TEST_WG"), os.Getenv("NM_TEST_OVPN")
	if wg == "" || ovpn == "" {
		t.Skip("NM_TEST_WG and NM_TEST_OVPN are not set")
	}
	secret := func(uuid, field string) string {
		out, err := system("nmcli", "-s", "-g", field, "connection", "show", uuid)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(id string) Settings {
		t.Helper()
		s, err := Get(id)
		must(err)
		return s
	}
	same := func(a, b Settings) {
		t.Helper()
		if x, _ := json.Marshal(a); true {
			if y, _ := json.Marshal(b); string(x) != string(y) {
				t.Errorf("got  %s\nwant %s", x, y)
			}
		}
	}
	id := "nm:" + wg
	start := read(id)
	private := secret(wg, "wireguard.private-key")
	keys := func() Keys {
		k, err := Secrets(id)
		must(err)
		return k
	}
	had := keys()
	if private == "" || had.Private != private || had.Shared[key1] == "" || checkKey(had.Public) != nil {
		t.Fatal("no secrets to begin with")
	}
	s := read(id)
	s.Name, s.Auto, s.DNS = "Нова назва", !s.Auto, []string{"10.9.0.9", "1.1.1.1"}
	must(Save(s))
	same(read(id), s)
	s.WireGuard.Addresses = []string{"10.9.0.3/24", "fd00::3/64"}
	s.WireGuard.MTU, s.WireGuard.Port = 1380, 4444
	s.WireGuard.Interface, s.WireGuard.FwMark, s.WireGuard.PeerRoutes = "wg-new", 51820, false
	s.Search, s.Routes, s.Metric = []string{"corp.example"}, []string{"10.30.0.0/16"}, 70
	s.WireGuard.Peers[0].Endpoint, s.WireGuard.Peers[0].KeepAlive = "vpn.example.com:1", 25
	s.WireGuard.Peers = append(s.WireGuard.Peers, Peer{PublicKey: key2, AllowedIPs: []string{"10.20.0.0/16"}})
	must(Save(s))
	s.WireGuard.Peers[1].Was = key2
	same(read(id), s)
	if !reflect.DeepEqual(keys(), had) {
		t.Error("the keys have changed")
	}
	s.WireGuard.Peers[1].SharedKey = key1
	must(Save(s))
	if k := keys(); k.Shared[key1] != had.Shared[key1] || k.Shared[key2] != key1 {
		t.Error("a new shared key is wrong")
	}
	must(Save(start))
	same(read(id), start)

	id = "nm:" + ovpn
	start = read(id)
	password := secret(ovpn, "vpn.secrets")
	active := func() string { return secret(ovpn, "GENERAL.STATE") }
	if active() != "activated" {
		t.Fatal("OpenVPN does not run")
	}
	s = read(id)
	s.Name = "Офіс"
	must(Save(s))
	if Trial(id) != 0 {
		t.Error("a new name needs no trial")
	}
	s.Routes, s.DNS, s.Default = []string{"10.77.0.0/16"}, []string{"10.8.0.1"}, false
	s.Search, s.Metric, s.IgnoreDNS, s.IgnoreRoutes = []string{"corp.example"}, 77, true, true
	s.Options["mssfix"] = "1300"
	must(Save(s))
	same(read(id), s)
	if n := Trial(id); n < 50 || active() != "activated" {
		t.Error("trial:", n, active())
	}
	if r, _ := system("ip", "route", "show", "10.77.0.0/16"); r == "" {
		t.Error("the route is not there")
	}
	s.Routes = []string{"10.78.0.0/16"}
	must(Save(s)) // a second change belongs to the same trial
	must(Undo(id))
	same(read(id), func() Settings { x := start; x.Name = "Офіс"; return x }())
	if active() != "activated" || secret(ovpn, "vpn.secrets") != password {
		t.Error("not restored:", active(), secret(ovpn, "vpn.secrets"))
	}
	// Settings that cannot work return at once.
	for _, change := range []func(*Settings){
		func(s *Settings) { s.Remote = "127.0.0.1:9" },
		func(s *Settings) { s.Password = "wrong" },
	} {
		s = read(id)
		was := s
		change(&s)
		begin := time.Now()
		err := Save(s)
		if err == nil || !strings.HasPrefix(err.Error(), "vpn_reverted") {
			t.Error("a broken change:", err)
		}
		t.Log(time.Since(begin), err)
		same(read(id), was)
		if active() != "activated" || secret(ovpn, "vpn.secrets") != password || Trial(id) != 0 {
			t.Error("not restored:", active(), Trial(id))
		}
	}
	s = read(id)
	s.Password = "good"
	must(Save(s))
	Keep(id)
	if Trial(id) != 0 || active() != "activated" {
		t.Error("not kept")
	}
	must(Save(start))
}
