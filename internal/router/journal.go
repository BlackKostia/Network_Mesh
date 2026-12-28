package router

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"network-mesh/internal/sites"
)

// Visit is a site that a device has asked the router for. The router knows the
// device by one of the two addresses.
type Visit struct {
	MAC, IP, Site string
	Time          time.Time // by this computer's clock
}

// Journal is a router that keeps the names of the sites that devices open.
type Journal interface {
	// JournalState says how it is before anything changes. undo is for
	// EndJournal. If it is on already, StartJournal is not needed.
	JournalState(ctx context.Context) (undo string, on bool, err error)
	StartJournal(ctx context.Context) error
	EndJournal(ctx context.Context, undo string) error
	// Visits reads what the router still has. macs are the devices that matter.
	Visits(ctx context.Context, macs []string) ([]Visit, error)
}

// ErrHistory is an ASUS router whose own history of sites is off. Turning it
// on means agreeing to the terms of Trend Micro, which only the user can do.
var ErrHistory = &Error{Code: "rt_history"}

// The name server of OpenWrt writes the questions into the log of the system,
// which is in memory and drops its oldest lines.
const wrtJournal = "dhcp.@dnsmasq[0].logqueries"

func (r *openwrt) JournalState(context.Context) (string, bool, error) {
	s, err := r.run("uci -q get "+wrtJournal+"; true", "")
	s = strings.TrimSpace(s)
	return s, s == "1", err
}

func (r *openwrt) StartJournal(context.Context) error {
	_, err := r.run("set -e; uci set "+wrtJournal+"=1; uci commit dhcp; /etc/init.d/dnsmasq restart", "")
	return err
}

func (r *openwrt) EndJournal(_ context.Context, undo string) error {
	if undo == "1" { // the user had it on before
		return nil
	}
	_, err := r.run("uci -q delete "+wrtJournal+"; uci commit dhcp && /etc/init.d/dnsmasq restart", "")
	return err
}

var (
	wrtAsked  = regexp.MustCompile(`^(.{24}) \S+ dnsmasq\[\d+\]: .*\bquery\[(?:A|AAAA|HTTPS|type=65)\] (\S+) from (\S+)$`)
	wrtLogged = "Mon Jan _2 15:04:05 2006"
)

func (r *openwrt) Visits(context.Context, []string) ([]Visit, error) {
	s, err := r.run(`date '+%a %b %e %H:%M:%S %Y'; logread -e 'query\['; true`, "")
	if err != nil {
		return nil, err
	}
	return wrtVisits(s, time.Now())
}

// wrtVisits reads the log, whose first line is the router's clock.
func wrtVisits(s string, now time.Time) (out []Visit, err error) {
	head, rest, _ := strings.Cut(s, "\n")
	clock, err := time.Parse(wrtLogged, strings.TrimSpace(head))
	if err != nil {
		return nil, odd("clock")
	}
	for line := range strings.Lines(rest) {
		m := wrtAsked.FindStringSubmatch(strings.TrimRight(line, "\r\n"))
		if m == nil {
			continue
		}
		at, err := time.Parse(wrtLogged, m[1])
		if site := sites.Clean(m[2]); err == nil && site != "" && validIP(m[3]) != "" {
			out = append(out, Visit{IP: m[3], Site: site, Time: past(now, clock.Sub(at))})
		}
	}
	return out, nil
}

// past keeps a clock that was set in between from giving a time to come.
func past(now time.Time, ago time.Duration) time.Time { return now.Add(-max(ago, 0)) }

const tikJournal = "netmost"

type tikLogging struct {
	ID     string `json:".id"`
	Prefix string `json:"prefix"`
}

func (r *mikrotik) logging(ctx context.Context) (ids []string, err error) {
	var list []tikLogging
	if err := r.call(ctx, "GET", "system/logging", nil, &list); err != nil {
		return nil, err
	}
	for _, x := range list {
		if x.Prefix == tikJournal {
			ids = append(ids, x.ID)
		}
	}
	return ids, nil
}

func (r *mikrotik) JournalState(ctx context.Context) (string, bool, error) {
	ids, err := r.logging(ctx)
	return "", len(ids) > 0, err // ours from before, which has to go too
}

func (r *mikrotik) StartJournal(ctx context.Context) error {
	if ids, err := r.logging(ctx); err != nil || len(ids) > 0 {
		return err
	}
	return r.call(ctx, "PUT", "system/logging", obj{"topics": "dns,!packet", "action": "memory", "prefix": tikJournal}, nil)
}

func (r *mikrotik) EndJournal(ctx context.Context, _ string) error {
	ids, err := r.logging(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := r.call(ctx, "DELETE", "system/logging/"+url.PathEscape(id), nil, nil); err != nil {
			return err
		}
	}
	return nil
}

// Such as "netmost: query from 192.168.88.10: #62620 www.example.com. A".
var tikAsked = regexp.MustCompile(`^netmost: query from ([0-9a-fA-F.:]+?)(?:#\d+)?: #\d+ (\S+) (?:A|AAAA|HTTPS|TYPE65|type65)\b`)

func (r *mikrotik) Visits(ctx context.Context, _ []string) (out []Visit, err error) {
	var clock struct {
		Date string `json:"date"`
		Time string `json:"time"`
	}
	if err := r.call(ctx, "GET", "system/clock", nil, &clock); err != nil {
		return nil, err
	}
	var list []struct {
		Time    string `json:"time"`
		Message string `json:"message"`
	}
	if err := r.call(ctx, "GET", "log?.proplist="+url.QueryEscape("time,message"), nil, &list); err != nil {
		return nil, err
	}
	now := time.Now()
	then, ok := tikTime(clock.Date + " " + clock.Time)
	if !ok {
		return nil, odd("clock")
	}
	for _, x := range list {
		m := tikAsked.FindStringSubmatch(x.Message)
		if m == nil {
			continue
		}
		s := x.Time
		if !strings.Contains(s, " ") { // today
			s = clock.Date + " " + s
		}
		at, ok := tikTime(s)
		if !ok {
			continue
		}
		if at.Year() == 0 { // such as dec/27 20:15:00
			if at = at.AddDate(then.Year(), 0, 0); at.After(then.Add(24 * time.Hour)) {
				at = at.AddDate(-1, 0, 0)
			}
		}
		if site := sites.Clean(m[2]); site != "" && validIP(m[1]) != "" {
			out = append(out, Visit{IP: m[1], Site: site, Time: past(now, then.Sub(at))})
		}
	}
	return out, nil
}

func tikTime(s string) (time.Time, bool) {
	for _, layout := range []string{"2006-01-02 15:04:05", "Jan/02/2006 15:04:05", "Jan/02 15:04:05", "01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// ASUS has a page of its own for this, "Web History". The requests are those of
// that page in Asuswrt-Merlin (AdaptiveQoS_WebHistory.asp).
func (r *asus) JournalState(ctx context.Context) (string, bool, error) {
	nv, err := r.nvram(ctx, "bwdpi_wh_enable", "TM_EULA")
	if err == nil && (nv["bwdpi_wh_enable"] != "1" || nv["TM_EULA"] != "1") {
		err = ErrHistory
	}
	return "", err == nil, err
}

func (r *asus) StartJournal(context.Context) error { return nil }

// EndJournal leaves the history as the user has set it.
func (r *asus) EndJournal(context.Context, string) error { return nil }

func (r *asus) Visits(ctx context.Context, macs []string) (out []Visit, err error) {
	now := time.Now()
	for _, mac := range macs {
		if MAC(mac) == "" {
			continue
		}
		for page := 1; page <= 4; page++ { // the newest come first, 50 on a page
			// The router reads the device and the page from the address.
			a, err := r.post(ctx, "/appGet.cgi?hook="+url.QueryEscape("bwdpi_history()")+"&client="+url.QueryEscape(strings.ToUpper(mac))+"&page="+strconv.Itoa(page), "")
			if err != nil {
				return nil, err
			}
			var v struct {
				List [][]string `json:"bwdpi_history"`
			}
			if err := a.json(&v); err != nil {
				return nil, err
			}
			for _, x := range v.List {
				if len(x) < 3 || MAC(x[0]) != MAC(mac) {
					continue
				}
				sec, err := strconv.ParseInt(x[1], 10, 64)
				if site := sites.Clean(x[2]); err == nil && site != "" {
					at := time.Unix(sec, 0)
					if at.After(now) {
						at = now
					}
					out = append(out, Visit{MAC: MAC(mac), Site: site, Time: at})
				}
			}
			if len(v.List) < 50 {
				break
			}
		}
	}
	return out, nil
}
