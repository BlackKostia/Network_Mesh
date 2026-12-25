package netsetup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var full = Plan{
	Addr: "10.213.77.1/24", Routes: []string{"192.168.50.0/24"}, Forward: []string{"docker0"},
	Ports: []Port{{Proto: "tcp", Port: 80, To: 42080}, {Iface: "eth0", Proto: "udp", Port: 53, To: 42053}},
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
		"option":          func(p *Plan) { p.Forward = []string{"-i"} },
		"high port":       func(p *Plan) { p.Ports = []Port{{Proto: "tcp", Port: 8080, To: 42000}} },
		"no adapter":      func(p *Plan) { p.Addr = "" },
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
	text, err := unit(full, 1000)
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
