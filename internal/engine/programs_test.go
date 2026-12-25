//go:build linux

package engine

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	xproxy "golang.org/x/net/proxy"

	"network-mesh/internal/config"
)

// TestProgram starts real programs in networks of their own.
func TestProgram(t *testing.T) {
	if exec.Command("unshare", "-Urn", "true").Run() != nil {
		t.Skip("no user namespaces here")
	}
	if _, err := os.Stat("/dev/net/tun"); err != nil {
		t.Skip(err)
	}
	exe := filepath.Join(t.TempDir(), "network-mesh")
	if out, err := exec.Command("go", "build", "-tags", "headless", "-o", exe, "../..").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	l := newLab(t)
	dir := t.TempDir()
	m := newManager(t, l, dir)
	waitOn(t, m, 2, "w", "h")
	update(t, m, func(c *config.Config) {
		c.Programs = []config.Program{{ID: "p", Name: "Work db", Command: "sh -c 'echo started'", Net: "w"}, {ID: "d", Name: "d", Command: "true", Net: "w", Direct: true}, {ID: "s", Name: "s", Command: "true", Net: "if:lo"}}
	})
	run := func(id string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, exe, append([]string{"-dir", dir, "run", id}, args...)...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	sh := func(id, script string) string {
		t.Helper()
		out, err := run(id, "bash", "-c", script)
		if err != nil {
			t.Errorf("%s: %v %s", script, err, out)
		}
		return out
	}
	if out, err := run("work DB"); out != "started" {
		t.Fatalf("the command of the rule: %q %v", out, err)
	}
	const get = "curl -sS -m 8 "
	hello := func(host string) string {
		return "exec 3<>/dev/tcp/" + host + "/80; echo hi >&3; read -t 8 x <&3; echo $x"
	}
	for _, addr := range []string{"server", "server.work-net.ts.net", "server.work.tsm"} {
		if out := sh("p", hello(addr)); out != "work-server hi" {
			t.Errorf("%s: %q", addr, out)
		}
	}
	// What is not in the network stays closed, also by address.
	outside := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "outside") }))
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	outside.Listener = ln
	outside.Start()
	defer outside.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	own := ""
	for _, a := range systemAddrs() {
		if a.prefix.Addr().Is4() {
			own = a.prefix.Addr().String()
			break
		}
	}
	if own != "" {
		if out, err := run("p", "curl", "-sS", "-m", "8", "http://"+own+":"+port); err == nil {
			t.Errorf("an address outside the network opened: %q", out)
		}
		if out := sh("d", get+"http://"+own+":"+port); out != "outside" {
			t.Errorf("the usual way: %q", out)
		}
	}
	if out := sh("d", hello("server")); out != "work-server hi" {
		t.Errorf("in the network with the usual way: %q", out)
	}
	if out := sh("p", "id -u; grep CapEff /proc/self/status; ls /sys/class/net 2>/dev/null | wc -l"); os.Getuid() != 0 && !strings.Contains(out, "0000000000000000") {
		t.Errorf("rights are left: %s", out)
	}
	if out, _ := run("p", "sh", "-c", "exit 7"); out != "" {
		t.Errorf("exit code: %q", out)
	}
	// What the program leaves running keeps its network.
	file := filepath.Join(t.TempDir(), "late")
	sh("p", "(sleep 2; "+hello("server")+" > "+file+") >/dev/null 2>&1 &")
	eventually(t, "a program in the background", func() error {
		if b, _ := os.ReadFile(file); string(b) != "work-server hi\n" {
			return io.ErrUnexpectedEOF
		}
		return nil
	})
	eventually(t, "the end is noticed", func() error {
		m.mu.Lock()
		defer m.mu.Unlock()
		if s := m.programsLocked()[0]; s.Running != 0 || s.Bytes == 0 || s.State != "on" {
			return io.ErrNoProgress
		}
		return nil
	})
	// The proxy follows the same rule.
	proxy, err := m.proxyFor("p")
	if err != nil {
		t.Fatal(err)
	}
	d, _ := xproxy.SOCKS5("tcp", proxy, nil, nil)
	expect(t, "proxy", "work-server hi", func() (string, error) { return ask(d.Dial("tcp", "server:80")) })
	if exec.Command("curl", "-sS", "-f", "-m", "8", "-x", "socks5h://"+proxy, "http://"+own+":"+port).Run() == nil {
		t.Error("the proxy opened an address outside the network")
	}
	update(t, m, func(c *config.Config) { c.Programs = nil })
	if out, err := run("p"); err == nil {
		t.Errorf("a deleted rule: %q", out)
	}
}
