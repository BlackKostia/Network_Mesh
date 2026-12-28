package watch

import (
	"context"
	_ "embed"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"network-mesh/internal/vpn"
)

//go:embed testdata/lab.sh
var labScript []byte

// TestRealReturn breaks a real OpenVPN connection of a real NetworkManager in
// the ways it can break. It needs root, NetworkManager with its OpenVPN module,
// and RETURN_TEST=1.
func TestRealReturn(t *testing.T) {
	if os.Getenv("RETURN_TEST") == "" {
		t.Skip("RETURN_TEST is not set")
	}
	dir := os.Getenv("RETURN_LAB")
	if dir == "" { // this process only prepares, the one inside tests
		dir, err := os.MkdirTemp("", "nmlab")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(dir)
		lab := dir + "/lab.sh"
		if err := os.WriteFile(lab, labScript, 0o600); err != nil {
			t.Fatal(err)
		}
		defer exec.Command("bash", lab, dir, "down").Run()
		out, err := os.Create(dir + "/lab.log") // a pipe would wait for NetworkManager
		if err != nil {
			t.Fatal(err)
		}
		up := exec.Command("bash", lab, dir, "up")
		up.Stdout, up.Stderr = out, out
		show := func(name string) {
			b, _ := os.ReadFile(dir + "/" + name)
			t.Logf("%s:\n%s", name, b[max(0, len(b)-6000):])
		}
		if err := up.Run(); err != nil {
			show("lab.log")
			show("nm.log")
			t.Fatal(err)
		}
		in := exec.Command("ip", "netns", "exec", "nmcli", os.Args[0], "-test.run", "^TestRealReturn$", "-test.v", "-test.timeout", "8m")
		in.Env = append(os.Environ(), "RETURN_LAB="+dir, "RETURN_SCRIPT="+lab, "DBUS_SYSTEM_BUS_ADDRESS=unix:path="+dir+"/bus")
		text, err := in.CombinedOutput()
		t.Logf("%s", text)
		if err != nil {
			show("nm.log")
			t.Fatal(err)
		}
		return
	}

	run := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v %s", name, args, err, out)
		}
	}
	g := New()
	e := &Eyes{Ping: func(ctx context.Context, dev string, ip netip.Addr) error {
		return exec.CommandContext(ctx, "ping", "-c", "1", "-W", "3", "-I", dev, ip.String()).Run()
	}}
	go vpn.WatchEnds()
	time.Sleep(time.Second)
	on, start := false, time.Now()
	var news []string
	look := func() {
		now := time.Now()
		seen, online := e.See(vpn.Find(nil), nil, now)
		on = slices.ContainsFunc(seen, func(s Seen) bool { return s.Name == "lab" && s.On })
		l, again := g.Look(now, seen, online)
		for _, n := range l {
			news = append(news, n.Kind)
			t.Logf("%.0f s: %s", time.Since(start).Seconds(), n.Kind)
		}
		for _, id := range again {
			t.Logf("%.0f s: turning on again", time.Since(start).Seconds())
			go func() {
				if err := vpn.Return("", id); err != nil {
					fmt.Println("Return:", err)
				}
			}()
		}
		time.Sleep(time.Second)
	}
	until := func(what string, limit int, ok func() bool) {
		t.Helper()
		began := time.Now()
		for !ok() {
			if time.Since(began) > time.Duration(limit)*time.Second {
				t.Fatalf("no %s after %d s; news: %v", what, limit, news)
			}
			look()
		}
		t.Logf("%s after %.0f s", what, time.Since(began).Seconds())
	}
	stays := func(what string, seconds int, ok func() bool) {
		t.Helper()
		for range seconds {
			if look(); !ok() {
				t.Fatalf("%s did not last; news: %v", what, news)
			}
		}
	}
	isOn, isOff := func() bool { return on }, func() bool { return !on }
	quiet := func() {
		t.Helper()
		if len(news) > 0 {
			t.Errorf("news: %v", news)
		}
		news = nil
	}

	until("connection", 20, isOn)
	look()
	run("pkill", "-KILL", "-f", "openvpn --remote 10.9.0.1") // the client
	until("end", 20, isOff)
	until("return after a crash", 30, isOn)
	quiet()

	run("nmcli", "networking", "off") // as before sleep
	until("end without a network", 20, isOff)
	stays("being off", 25, isOff)
	run("nmcli", "networking", "on")
	until("return with the network", 40, isOn)
	quiet()

	run("nmcli", "connection", "down", "lab") // by the user, in the system's menu
	until("end by the user", 20, isOff)
	stays("being off", 40, isOff)
	quiet()
	run("nmcli", "connection", "up", "lab")
	until("connection by the user", 20, isOn)

	server := func(what string) { run("bash", os.Getenv("RETURN_SCRIPT"), os.Getenv("RETURN_LAB"), what) }
	stays("the connection", 25, isOn) // the server has to answer a ping first
	server("noserver")
	until("news of the silence", 180, func() bool { return strings.Join(news, " ") == "silent" })
	server("server")
	// The client carries on or, if that fails, it is turned on again.
	until("news of the answer", 90, func() bool { return on && len(news) == 2 && (news[1] == "answers" || news[1] == "back") })
}
