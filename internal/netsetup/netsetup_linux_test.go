package netsetup

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var full = Plan{
	Addr: "10.213.77.1/24", Routes: []string{"192.168.50.0/24"}, Forward: []string{"docker0"},
	Ports: []Port{{Proto: "tcp", Port: 80, To: 42080}, {Iface: "eth0", Proto: "udp", Port: 53, To: 42053}},
	DNS:   "10.213.77.254", Domains: []string{"ts.net", "18.198.in-addr.arpa", "tsm"}, Short: "tsm",
}

func TestCheck(t *testing.T) {
	if err := full.Check(); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(p *Plan){
		"default route":   func(p *Plan) { p.Routes = []string{"0.0.0.0/0"} },
		"huge route":      func(p *Plan) { p.Routes = []string{"0.0.0.0/1"} },
		"injected route":  func(p *Plan) { p.Routes = []string{"10.0.0.0/8 via 1.2.3.4"} },
		"unmasked route":  func(p *Plan) { p.Routes = []string{"10.1.0.0/8"} },
		"loopback":        func(p *Plan) { p.Addr = "127.0.0.1/8" },
		"injected device": func(p *Plan) { p.Forward = []string{"eth0 -j ACCEPT"} },
		"device path":     func(p *Plan) { p.Forward = []string{"../all"} },
		"every device":    func(p *Plan) { p.Forward = []string{"all"} },
		"option":          func(p *Plan) { p.Forward = []string{"-i"} },
		"high port":       func(p *Plan) { p.Ports = []Port{{Proto: "tcp", Port: 8080, To: 42000}} },
		"no adapter":      func(p *Plan) { p.Addr = "" },
		"foreign DNS":     func(p *Plan) { p.DNS = "8.8.8.8" },
		"all names":       func(p *Plan) { p.Domains = []string{"."} },
		"injected domain": func(p *Plan) { p.Domains = []string{"a.b c"} },
		"option domain":   func(p *Plan) { p.Domains = []string{"-x"} },
	} {
		p := full
		edit(&p)
		if p.Check() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestUnit(t *testing.T) {
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		t.Skip("no systemd-analyze")
	}
	for _, c := range []string{"ip", "iptables", "sysctl"} {
		if _, err := exec.LookPath(c); err != nil {
			t.Skip("no", c)
		}
	}
	text, err := unit(full, 1000, true)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), unitName)
	os.WriteFile(p, []byte(text), 0o644)
	out, _ := exec.Command("systemd-analyze", "verify", p).CombinedOutput()
	if strings.Contains(string(out), unitName) {
		t.Errorf("%s\n%s", out, text)
	}
}

func TestParseRoutes(t *testing.T) {
	got := parseRoutes(`default via 192.168.1.1 dev wlan0 proto dhcp metric 600
10.8.0.0/24 dev tun0 proto kernel scope link src 10.8.0.2
100.64.0.7 dev tailscale0 table 52
198.18.0.0/16 dev tsmany0 scope link
broadcast 192.168.1.255 dev wlan0 table local
unreachable 10.0.0.0/8
192.168.1.0/24 via 10.8.0.1 dev tun0
`)
	if s := fmt.Sprint(got); s != "[{tun0 10.8.0.0/24} {tailscale0 100.64.0.7/32} {tun0 192.168.1.0/24}]" {
		t.Error(s)
	}
}

// A bridge made while the computer has a Wi-Fi network of its own keeps its
// guards, although Linux passes packets on between all networks then.
func TestRoutesWithWiFi(t *testing.T) {
	old := homeFile
	t.Cleanup(func() { homeFile = old })
	homeFile = filepath.Join(t.TempDir(), "home.json")
	for text, want := range map[string]bool{
		`{"wifi":true}`:               false,
		`{"wifi":true,"routed":true}`: Passes(),
		`{"wifi":false}`:              Passes(),
		`{`:                           Passes(),
	} {
		if err := os.WriteFile(homeFile, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if got := routes(); got != want {
			t.Errorf("%s: routes %v, not %v", text, got, want)
		}
	}
}
