package router

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestOpenWrt runs against a real OpenWrt (22.03 or later), such as its rootfs
// in a network namespace. OPENWRT_LAB is its address, OPENWRT_CLIENT the
// hardware address of a device behind it, and OPENWRT_PROBE a command that
// succeeds while that device has internet.
func TestOpenWrt(t *testing.T) {
	host := os.Getenv("OPENWRT_LAB")
	if host == "" {
		t.Skip("OPENWRT_LAB is not set")
	}
	online := func() bool { return exec.Command("sh", "-c", os.Getenv("OPENWRT_PROBE")).Run() == nil }
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	if _, err := Open(ctx, &Login{Kind: "openwrt", Host: host, Password: "wrong"}); err != ErrPassword {
		t.Fatalf("wrong password: %v", err)
	}
	l := &Login{Kind: "openwrt", Host: host, Password: os.Getenv("OPENWRT_PASSWORD")}
	r, err := Open(ctx, l)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := Open(ctx, &Login{Kind: "openwrt", Host: host, Password: l.Password, HostKey: "SHA256:other"}); err != errHostKey {
		t.Fatalf("another key: %v", err)
	}
	mac := MAC(os.Getenv("OPENWRT_CLIENT"))
	client := func() Client {
		t.Helper()
		list, err := r.Clients(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c, ok := find(list, mac)
		if !ok {
			t.Fatalf("%s is not in %+v", mac, list)
		}
		return c
	}
	if !online() {
		t.Fatal("no internet at the start")
	}
	c := client()
	t.Logf("%s: %+v", r.Model(), c)
	if c.Blocked || !c.Online || c.IP == "" {
		t.Fatalf("%+v", c)
	}
	step := func(name string, err error, want bool) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if online() != want || client().Blocked == want {
			t.Fatalf("%s: internet %v, %+v", name, online(), client())
		}
	}
	_, err = r.Block(ctx, c, time.Time{})
	step("for ever", err, false)
	step("on again", r.Unblock(ctx, c, ""), true)
	_, err = r.Block(ctx, c, time.Now().Add(6*time.Second))
	step("for 6 seconds", err, false)
	time.Sleep(7 * time.Second)
	step("by itself", nil, true)

	// A file that the firewall refuses must not stay.
	w := r.(*openwrt)
	if err := w.save([]wrtRule{{mac: "not an address"}}); err == nil {
		t.Fatal("a wrong rule was taken")
	}
	if s, _ := w.run("cat "+wrtFile+"; true", ""); strings.Contains(s, "not an") {
		t.Fatal("the wrong file stayed: " + s)
	}
	step("after a wrong rule", nil, true)
	step("nothing left", r.Unblock(ctx, c, ""), true)
}
