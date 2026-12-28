package router

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"
)

// TestOpenWrtJournal uses the lab of TestOpenWrt. OPENWRT_ASK is a command that
// asks the router for www.youtube.com from a device, whose address it prints.
func TestOpenWrtJournal(t *testing.T) {
	host, ask := os.Getenv("OPENWRT_LAB"), os.Getenv("OPENWRT_ASK")
	if host == "" || ask == "" {
		t.Skip("OPENWRT_LAB or OPENWRT_ASK is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	x, err := Open(ctx, &Login{Kind: "openwrt", Host: host, Password: os.Getenv("OPENWRT_PASSWORD")})
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	r := x.(*openwrt)
	before, _ := r.run("cat /etc/config/dhcp", "")
	visits := func() (string, []Visit) {
		t.Helper()
		out, err := exec.Command("sh", "-c", ask).Output()
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		l, err := r.Visits(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(out[:len(out)-1]), l
	}
	if _, l := visits(); len(l) > 0 {
		t.Fatalf("the journal is off, but has %+v", l)
	}
	undo, on, err := r.JournalState(ctx)
	if err != nil || on {
		t.Fatal(on, err)
	}
	if err := r.StartJournal(ctx); err != nil {
		t.Fatal(err)
	}
	ip, l := visits()
	i := slices.IndexFunc(l, func(v Visit) bool { return v.Site == "youtube.com" && v.IP == ip })
	if i < 0 {
		t.Fatalf("no visit of %s in %+v", ip, l)
	}
	if ago := time.Since(l[i].Time); ago < 0 || ago > 10*time.Second {
		t.Errorf("%v ago", ago)
	}
	if again, on, err := r.JournalState(ctx); err != nil || !on {
		t.Errorf("%q %v", again, err)
	}
	if err := r.EndJournal(ctx, undo); err != nil {
		t.Fatal(err)
	}
	if after, _ := r.run("cat /etc/config/dhcp", ""); after != before {
		t.Errorf("before:\n%s\nafter:\n%s", before, after)
	}
	n := len(l)
	if _, l := visits(); len(l) > n {
		t.Errorf("it still writes: %+v", l)
	}
}
