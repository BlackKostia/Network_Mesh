package router

import (
	"testing"
	"time"
)

func TestWrtVisits(t *testing.T) {
	now := time.Date(2026, 12, 28, 22, 0, 0, 0, time.UTC)
	// The router's clock is an hour behind.
	l, err := wrtVisits(`Mon Dec 28 21:00:00 2026
Mon Dec 28 20:58:00 2026 daemon.info dnsmasq[1]: 1 192.168.1.5/41820 query[A] www.youtube.com from 192.168.1.5
Mon Dec  7 20:58:00 2026 daemon.info dnsmasq[1]: query[type=65] roblox.com from 192.168.1.6
Mon Dec 28 20:58:00 2026 daemon.info dnsmasq[1]: 2 192.168.1.5/41820 query[PTR] 1.1.168.192.in-addr.arpa from 192.168.1.5
Mon Dec 28 20:58:00 2026 daemon.info dnsmasq[1]: 2 192.168.1.5/41820 reply www.youtube.com is 1.2.3.4
Mon Dec 28 21:30:00 2026 daemon.info dnsmasq[1]: 3 192.168.1.5/41820 query[AAAA] later.com from 192.168.1.5
`, now)
	if err != nil || len(l) != 3 {
		t.Fatalf("%+v %v", l, err)
	}
	if l[0] != (Visit{IP: "192.168.1.5", Site: "youtube.com", Time: now.Add(-2 * time.Minute)}) || l[1].Site != "roblox.com" || l[1].Time.Day() != 7 || !l[2].Time.Equal(now) {
		t.Errorf("%+v", l)
	}
	if _, err := wrtVisits("", now); err == nil {
		t.Error("no clock, no error")
	}
}

func TestMikroTikJournal(t *testing.T) {
	f := newMikroTik()
	r := openFake(t, "mikrotik", f).(Journal)
	for range 2 { // the second changes nothing
		if err := r.StartJournal(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if _, on, err := r.JournalState(t.Context()); err != nil || !on {
		t.Error(on, err)
	}
	if n := len(f.table["system/logging"]); n != 2 {
		t.Error(n)
	}
	l, err := r.Visits(t.Context(), nil)
	if err != nil || len(l) != 2 {
		t.Fatalf("%+v %v", l, err)
	}
	if ago := time.Since(l[0].Time); l[0].Site != "youtube.com" || l[0].IP != "192.168.88.5" || ago < 24*time.Hour || ago > 25*time.Hour {
		t.Errorf("%+v", l[0])
	}
	if ago := time.Since(l[1].Time); l[1].Site != "roblox.com" || ago < time.Minute || ago > 2*time.Minute {
		t.Errorf("%+v", l[1])
	}
	if err := r.EndJournal(t.Context(), ""); err != nil || len(f.table["system/logging"]) != 1 {
		t.Error(err, f.table["system/logging"])
	}
}

func TestASUSJournal(t *testing.T) {
	f := newASUS()
	f.nv["bwdpi_wh_enable"], f.nv["TM_EULA"] = "0", "1"
	r := openFake(t, "asus", f).(Journal)
	if _, on, err := r.JournalState(t.Context()); on || err != ErrHistory {
		t.Error(err)
	}
	f.nv["bwdpi_wh_enable"] = "1"
	if _, on, err := r.JournalState(t.Context()); !on || err != nil {
		t.Error(err)
	}
	l, err := r.Visits(t.Context(), []string{phone})
	if err != nil || len(l) != 70 || l[0].MAC != phone || l[0].Site != "site0.com" {
		t.Errorf("%d %v", len(l), err)
	}
}

func TestJournalTraits(t *testing.T) {
	for _, k := range Kinds() {
		x, _ := TraitsOf(k)
		if x.Sites != (k == "openwrt" || k == "mikrotik" || k == "asus") {
			t.Error(k)
		}
	}
}
