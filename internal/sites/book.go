package sites

import (
	"slices"
	"strings"
	"time"
)

const (
	// again is how long a site must be quiet before it counts as opened anew.
	again = 10 * time.Minute
	// maxSites keeps a device that asks for random names from filling the disk.
	maxSites = 3000
	day      = "2006-01-02"
)

// Seen is one site of a device on one day.
type Seen struct {
	Last  time.Time `json:"last"`
	Times int       `json:"times"`
}

// Book is the list: by device, then day, then site.
type Book map[string]map[string]map[string]*Seen

// Add notes that a device has opened a site.
func (b Book) Add(device, site string, at time.Time) bool {
	if device == "" || site == "" {
		return false
	}
	if b[device] == nil {
		b[device] = map[string]map[string]*Seen{}
	}
	d := at.Format(day)
	if b[device][d] == nil {
		b[device][d] = map[string]*Seen{}
	}
	list := b[device][d]
	s := list[site]
	switch {
	case s == nil && len(list) >= maxSites:
		return false
	case s == nil:
		list[site] = &Seen{at, 1}
	default:
		if at.Sub(s.Last) >= again {
			s.Times++
		}
		if at.After(s.Last) {
			s.Last = at
		}
	}
	return true
}

// Expire deletes what is older than a number of days, today being the first,
// and devices that are not in the list.
func (b Book) Expire(now time.Time, days int, devices []string) (changed bool) {
	y, m, d := now.Date()
	first := time.Date(y, m, d-days+1, 12, 0, 0, 0, now.Location()).Format(day)
	for dev, list := range b {
		if !slices.Contains(devices, dev) {
			delete(b, dev)
			changed = true
			continue
		}
		for d := range list {
			if d < first {
				delete(list, d)
				changed = true
			}
		}
	}
	return changed
}

// Row is a line for the window.
type Row struct {
	Site    string    `json:"site"`
	Last    time.Time `json:"last"`
	Times   int       `json:"times"`
	Service bool      `json:"service,omitempty"` // opened by programs, not by people
}

// Rows lists the sites of a device on a day, the most opened first.
func (b Book) Rows(device, d string) []Row {
	out := []Row{}
	for site, s := range b[device][d] {
		out = append(out, Row{site, s.Last, s.Times, Service(site)})
	}
	slices.SortFunc(out, func(a, b Row) int {
		if a.Times != b.Times {
			return b.Times - a.Times
		}
		if c := b.Last.Compare(a.Last); c != 0 {
			return c
		}
		return strings.Compare(a.Site, b.Site)
	})
	return out
}

// Days lists the days of a device, the last first.
func (b Book) Days(device string) []string {
	out := []string{}
	for d := range b[device] {
		out = append(out, d)
	}
	slices.Sort(out)
	slices.Reverse(out)
	return out
}

// services are domains that programs and pages use by themselves, for pictures,
// advertising, statistics and updates.
var services = []string{
	"googlevideo.com", "gstatic.com", "googleapis.com", "googleusercontent.com", "ggpht.com", "ytimg.com", "doubleclick.net", "googlesyndication.com",
	"googletagmanager.com", "google-analytics.com", "googleadservices.com", "app-measurement.com", "crashlytics.com", "firebaseio.com", "gvt1.com", "gvt2.com", "1e100.net",
	"akamai.net", "akamaiedge.net", "akamaized.net", "akamaihd.net", "cloudfront.net", "fastly.net", "fastlylb.net", "edgekey.net", "edgesuite.net", "cdn77.org", "jsdelivr.net", "cloudflare.com", "cloudflareinsights.com",
	"fbcdn.net", "facebook.net", "cdninstagram.com", "tiktokcdn.com", "tiktokv.com", "ttwstatic.com", "ibytedtos.com", "byteoversea.com", "rbxcdn.com", "twimg.com", "scdn.co", "nflxvideo.net", "nflximg.net",
	"apple-dns.net", "aaplimg.com", "mzstatic.com", "push.apple.com", "ls.apple.com", "msftconnecttest.com", "msftncsi.com", "windowsupdate.com", "events.data.microsoft.com", "trafficmanager.net", "azureedge.net",
	"amazonaws.com", "adjust.com", "appsflyer.com", "branch.io", "sentry.io", "unity3d.com", "applovin.com", "criteo.com", "scorecardresearch.com", "ntp.org", "playstation.net", "samsungcloudsolution.com",
	"connectivitycheck.gstatic.com", "clients.google.com", "clients1.google.com", "clients2.google.com", "clients3.google.com", "clients4.google.com", "play.googleapis.com", "mtalk.google.com",
}

// Service reports whether a site is usually opened by a program itself.
func Service(site string) bool {
	return slices.ContainsFunc(services, func(s string) bool { return site == s || strings.HasSuffix(site, "."+s) })
}
