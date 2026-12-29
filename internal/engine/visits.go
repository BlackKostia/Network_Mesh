package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"network-mesh/internal/config"
	"network-mesh/internal/home"
	"network-mesh/internal/lang"
	"network-mesh/internal/router"
	"network-mesh/internal/sites"
)

// The list of sites that devices at home open. It is never kept in secret: a
// page tells everybody at home about it, and without that page nothing is
// written down.

// VisitsHome is the source of names when the devices go through this computer.
// Otherwise it is the ID of a router.
const VisitsHome = "home"

// VisitDevice is one whose sites are written down, since a time.
type VisitDevice struct {
	MAC   string    `json:"mac"`
	Name  string    `json:"name"`
	Since time.Time `json:"since"`
}

// savedVisits is what visits.json holds. It is in no backup.
type savedVisits struct {
	From    string        `json:"from"` // empty while it is off
	Since   time.Time     `json:"since"`
	Devices []VisitDevice `json:"devices"`
	Days    int           `json:"days"` // after which the names are deleted
	Port    uint16        `json:"port"` // of the page for the family
	Book    sites.Book    `json:"book"`
}

type visits struct {
	mu    sync.Mutex
	file  string
	saved savedVisits
	dirty bool
	wrote time.Time
	read  time.Time // when the source last answered
	err   error     // of the source
	macs  map[netip.Addr]string
	page  *visitsPage
	pages sync.Mutex // held while the page comes or goes
	work  map[string]bool
	// addr is for tests.
	addr func() (netip.Prefix, bool)
}

type visitsPage struct {
	at     netip.AddrPort
	listen *tracked
	// up is since when it has been there without a break, and beat when that
	// was last true: a computer that sleeps shows nothing.
	up, beat time.Time
	gone     chan struct{}
}

// pageBreak is how long a page can go without a beat.
const pageBreak = 20 * time.Second

// watch keeps the beat of a page.
func (v *visits) watch(p *visitsPage) {
	tick := time.NewTicker(pageBreak / 4)
	defer tick.Stop()
	for {
		select {
		case <-p.gone:
			return
		case <-tick.C:
			v.mu.Lock()
			p.touch(time.Now().Round(0))
			v.mu.Unlock()
		}
	}
}

func (p *visitsPage) touch(now time.Time) {
	if !p.seen(now) {
		p.up = now
	}
	p.beat = now
}

func (p *visitsPage) seen(now time.Time) bool {
	gap := now.Sub(p.beat)
	return gap >= -pageBreak && gap <= pageBreak
}

// VisitsState is what the window shows.
type VisitsState struct {
	From    string        `json:"from"` // empty: off
	Since   *time.Time    `json:"since,omitempty"`
	Devices []VisitDevice `json:"devices"`
	Days    int           `json:"days"`
	// State is on, wait, away, permit, page or error.
	State  string     `json:"state"`
	Err    string     `json:"err,omitempty"`
	Detail string     `json:"detail,omitempty"`
	Read   *time.Time `json:"read,omitempty"`
	URL    string     `json:"url,omitempty"` // of the page for the family
	// Home are the hardware addresses of the devices that go through this
	// computer, by address.
	Home map[string]string `json:"home"`
	// Work are networks that belong to an employer or a school.
	Work []string `json:"work"`
}

func (m *Manager) loadVisits() error {
	v := &m.visits
	v.file = filepath.Join(m.dir, "visits.json")
	v.addr = m.familyNet
	m.hear()
	b, err := os.ReadFile(v.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if json.Unmarshal(b, &v.saved) != nil {
		v.saved = savedVisits{}
		log.Print("the list of sites was damaged, so it is gone")
		return os.Remove(v.file)
	}
	return nil
}

func (v *visits) saveLocked() error {
	v.dirty, v.wrote = false, time.Now()
	if v.saved.From == "" {
		if err := os.Remove(v.file); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(v.saved)
	if err != nil {
		return err
	}
	return config.WriteFile(v.file, b)
}

func (v *visits) close() {
	v.closePage()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.dirty {
		if err := v.saveLocked(); err != nil {
			log.Printf("sites: %v", err)
		}
	}
}

// of returns the devices that a source should tell about, or nil.
func (v *visits) of(from string) []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.saved.From != from || from == "" {
		return nil
	}
	macs := []string{}
	for _, d := range v.saved.Devices {
		macs = append(macs, d.MAC)
	}
	return macs
}

// add writes a site down if that is wanted, and the family could see that when
// it was opened.
func (v *visits) add(mac, site string, at time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	i := slices.IndexFunc(v.saved.Devices, func(d VisitDevice) bool { return d.MAC == mac })
	if i < 0 || v.saved.From == "" || v.page == nil || !v.page.seen(time.Now().Round(0)) || at.Before(v.page.up) || !at.After(v.saved.Devices[i].Since) { // the clock of Windows takes steps
		return
	}
	if v.saved.Book == nil {
		v.saved.Book = sites.Book{}
	}
	if v.saved.Book.Add(mac, site, at) {
		v.dirty = true
	}
}

// listener returns what takes the names of a device whose packets go through
// this program, or nil if nobody wants them.
func (v *visits) listener(ip netip.Addr) func(site string) {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	mac := v.macs[ip]
	if mac == "" || v.saved.From != VisitsHome || !slices.ContainsFunc(v.saved.Devices, func(d VisitDevice) bool { return d.MAC == mac }) {
		return nil
	}
	return func(site string) { v.add(mac, site, time.Now()) }
}

// listens tells the part that reads the names that they are wanted now. Without
// that it stops by itself.
func (v *visits) listens() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.page != nil && v.saved.From == VisitsHome {
		homeListens()
	}
}

// wanted are the addresses of the devices whose sites are written down now.
func (v *visits) wanted() (out []netip.Addr) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.page == nil || v.saved.From != VisitsHome {
		return nil
	}
	for ip, mac := range v.macs {
		if slices.ContainsFunc(v.saved.Devices, func(d VisitDevice) bool { return d.MAC == mac }) {
			out = append(out, ip)
		}
	}
	return out
}

// leave turns the list off if it comes from a router that is removed.
func (v *visits) leave(from string) {
	v.mu.Lock()
	if v.saved.From == from {
		v.saved = savedVisits{}
		v.saveLocked()
	}
	v.mu.Unlock()
}

// VisitsInput is what the user chooses.
type VisitsInput struct {
	From    string        `json:"from"`
	Devices []VisitDevice `json:"devices"`
	Days    int           `json:"days"`
	// Agreed means that it is the user's own network at home, and that the
	// people whose devices these are know about it.
	Agreed bool `json:"agreed"`
}

// SetVisits begins to write down sites, or changes for whom.
func (m *Manager) SetVisits(ctx context.Context, in VisitsInput) error {
	if !in.Agreed {
		return &config.Error{Code: "visits_agree"}
	}
	if !slices.Contains([]int{1, 7, 30}, in.Days) {
		return errors.New("bad number of days")
	}
	if len(in.Devices) == 0 || len(in.Devices) > 200 {
		return &config.Error{Code: "rt_nobody"}
	}
	iface := ""
	if in.From == VisitsHome {
		st := m.sharedHome()
		if !st.On || st.Numbers == nil && !st.WiFi {
			return &config.Error{Code: "visits_home"}
		}
	} else {
		r := &m.routers
		r.mu.Lock()
		s, _, err := r.getLocked(in.From)
		if err != nil {
			r.mu.Unlock()
			return err
		}
		t, _ := router.TraitsOf(s.Login.Kind)
		iface, _ = config.SystemInterface(s.Net)
		r.mu.Unlock()
		if !t.Sites {
			return &config.Error{Code: "visits_router"}
		}
	}
	v := &m.visits
	now := time.Now()
	v.mu.Lock()
	old := v.saved
	next := savedVisits{From: in.From, Since: now, Days: in.Days, Port: old.Port, Book: old.Book}
	if old.From != "" {
		next.Since = old.Since
	}
	for _, d := range in.Devices {
		mac := router.MAC(d.MAC)
		if mac == "" {
			v.mu.Unlock()
			return errors.New("bad hardware address")
		}
		x := VisitDevice{MAC: mac, Name: cmp.Or(clean(d.Name), mac), Since: now}
		if i := slices.IndexFunc(old.Devices, func(o VisitDevice) bool { return o.MAC == mac }); i >= 0 {
			x.Since = old.Devices[i].Since
		}
		if !slices.ContainsFunc(next.Devices, func(o VisitDevice) bool { return o.MAC == mac }) {
			next.Devices = append(next.Devices, x)
		}
	}
	v.saved, v.err, v.read = next, nil, time.Time{}
	v.mu.Unlock()
	back := func(err error) error {
		v.mu.Lock()
		v.saved = old
		v.mu.Unlock()
		m.familyPage()
		return err
	}
	if p, ok := v.addr(); ok {
		iface = cmp.Or(ifaceOf(p.Addr()), iface)
	}
	if atWork(iface) {
		return back(&config.Error{Code: "visits_work"})
	}
	if err := m.familyPage(); err != nil {
		return back(err)
	}
	if in.From == VisitsHome {
		v.listens()
	} else {
		if err := m.tendJournal(ctx, in.From, true); err != nil {
			err = back(err)
			if old.From != in.From { // it may have begun
				go m.tendJournal(m.ctx, in.From, true)
			}
			return err
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.saved.Book != nil {
		v.saved.Book.Expire(now, next.Days, macsOf(next.Devices))
	}
	return v.saveLocked()
}

func macsOf(l []VisitDevice) (out []string) {
	for _, d := range l {
		out = append(out, d.MAC)
	}
	return out
}

// EndVisits turns it off and deletes the list.
func (m *Manager) EndVisits() error {
	v := &m.visits
	v.mu.Lock()
	from := v.saved.From
	v.saved, v.err, v.read = savedVisits{Port: v.saved.Port}, nil, time.Time{}
	err := v.saveLocked()
	v.mu.Unlock()
	m.familyPage()
	if from != "" && from != VisitsHome {
		go m.tendJournal(m.ctx, from, true) // or the clock does it later
	}
	return err
}

// ClearVisits deletes what is written about a device, or everything.
func (m *Manager) ClearVisits(mac string) error {
	v := &m.visits
	v.mu.Lock()
	defer v.mu.Unlock()
	for i := range v.saved.Devices {
		// What the source still remembers must not come back.
		if d := &v.saved.Devices[i]; mac == "" || d.MAC == mac {
			d.Since = time.Now()
			delete(v.saved.Book, d.MAC)
		}
	}
	return v.saveLocked()
}

// VisitList is a day of a device.
type VisitList struct {
	Days []string    `json:"days"`
	Rows []sites.Row `json:"rows"`
}

func (m *Manager) Visits(mac, day string) VisitList {
	v := &m.visits
	v.mu.Lock()
	defer v.mu.Unlock()
	return VisitList{v.saved.Book.Days(mac), v.saved.Book.Rows(mac, day)}
}

func (m *Manager) visitsState() VisitsState {
	v := &m.visits
	v.mu.Lock()
	defer v.mu.Unlock()
	s := VisitsState{From: v.saved.From, Devices: append([]VisitDevice{}, v.saved.Devices...), Days: v.saved.Days, Home: map[string]string{}, Work: []string{}}
	for ip, mac := range v.macs {
		s.Home[ip.String()] = mac
	}
	for iface, is := range v.work {
		if is {
			s.Work = append(s.Work, config.SystemPrefix+iface)
		}
	}
	slices.Sort(s.Work)
	if s.From == "" {
		s.State = "off"
		return s
	}
	since := v.saved.Since
	s.Since = &since
	if !v.read.IsZero() {
		read := v.read
		s.Read = &read
	}
	if v.page != nil {
		s.URL = v.page.url()
	}
	var e *config.Error
	switch {
	case errors.As(v.err, &e) && (e.Code == "rt_away" || e.Code == "visits_away"):
		s.State = "away"
	case errors.As(v.err, &e) && e.Code == "visits_permit":
		s.State = "permit"
	case v.page == nil:
		s.State = "page"
	case v.err != nil:
		s.State, s.Err, s.Detail = "error", "rt_answer", v.err.Error()
		if e != nil {
			s.Err, s.Detail = e.Code, e.Detail
		}
	case v.read.IsZero():
		s.State = "wait"
	default:
		s.State = "on"
	}
	return s
}

func (m *Manager) watchVisits() {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		m.tendVisits()
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// tendVisits reads the names of devices that go through this computer, keeps
// the page up, and deletes what is old.
func (m *Manager) tendVisits() {
	v := &m.visits
	st := m.sharedHome()
	macs := map[netip.Addr]string{}
	if len(st.Devices) > 0 {
		near, _ := m.routers.macs()
		for _, d := range st.Devices {
			if ip, err := netip.ParseAddr(d.IP); err == nil {
				if mac := hardwareOf(ip, near); mac != "" {
					macs[ip] = mac
				}
			}
		}
	}
	work := map[string]bool{}
	for _, a := range systemAddrs() {
		if _, known := work[a.iface]; !known {
			work[a.iface] = atWork(a.iface)
		}
	}
	v.mu.Lock()
	v.macs, v.work = macs, work
	from, devices := v.saved.From, slices.Clone(v.saved.Devices)
	v.mu.Unlock()
	m.familyPage()
	m.copyFrom(v.wanted())
	if from == "" {
		return
	}
	if from == VisitsHome {
		v.listens()
		var err error
		switch {
		case !st.On || st.Status != home.Works && st.Status != home.Open && st.Status != home.Down && st.Status != "":
			err = &config.Error{Code: "visits_away"}
		case !hearing(st, devices):
			err = &config.Error{Code: "visits_permit"}
		default:
			for _, n := range homeNames() {
				v.add(n.MAC, n.Site, n.Time)
			}
		}
		v.mu.Lock()
		if v.err = err; err == nil {
			v.read = time.Now()
		}
		v.mu.Unlock()
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.saved.Book.Expire(time.Now(), v.saved.Days, macsOf(v.saved.Devices)) {
		v.dirty, v.wrote = true, time.Time{}
	}
	if v.dirty && time.Since(v.wrote) > 30*time.Second {
		if err := v.saveLocked(); err != nil {
			log.Printf("sites: %v", err)
		}
	}
}

// journalEvery is how often a router is asked. ASUS signs its owner out each
// time, and it remembers much more.
func journalEvery(kind string) time.Duration {
	if kind == "asus" {
		return 5 * time.Minute
	}
	return 30 * time.Second
}

// tendJournal reads the sites from a router, or has it end its journal once
// nobody wants that. The user waits for it (by), or it is the clock.
func (m *Manager) tendJournal(ctx context.Context, id string, by bool) error {
	r, v := &m.routers, &m.visits
	macs := v.of(id)
	r.mu.Lock()
	s, l, err := r.getLocked(id)
	if err != nil || macs == nil && s.Journal == nil || !by && r.now().Before(l.journal) {
		r.mu.Unlock()
		return err
	}
	r.mu.Unlock()
	if by {
		l.busy.Lock()
	} else if !l.busy.TryLock() {
		return nil
	}
	defer l.busy.Unlock()
	macs = v.of(id) // it may have changed while another one was busy
	ctx, cancel := context.WithTimeout(ctx, routerTime)
	defer cancel()
	err = m.readJournal(ctx, s, macs)
	if err != nil {
		err = routerError(err)
	}
	r.mu.Lock()
	l.journal = r.now().Add(journalEvery(s.Login.Kind))
	if err != nil {
		l.journal = r.now().Add(2 * time.Minute)
	}
	r.mu.Unlock()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.saved.From == id {
		if v.err = err; err == nil {
			v.read = time.Now()
		}
	}
	return err
}

func (m *Manager) readJournal(ctx context.Context, s *savedRouter, macs []string) error {
	r := &m.routers
	c, err := m.signIn(ctx, s)
	if err != nil {
		return err
	}
	defer c.Close()
	j, ok := c.(router.Journal)
	if !ok {
		return &config.Error{Code: "visits_router"}
	}
	r.mu.Lock()
	begun, on := s.Journal, s.JournalOn
	r.mu.Unlock()
	keep := func(undo *string, on bool) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		s.Journal, s.JournalOn = undo, on
		return m.saveRoutersLocked()
	}
	if macs == nil {
		if begun == nil {
			return nil
		}
		if err := j.EndJournal(ctx, *begun); err != nil {
			return err
		}
		return keep(nil, false)
	}
	if begun == nil {
		undo, already, err := j.JournalState(ctx)
		if err != nil {
			return err
		}
		// Before anything changes, or nobody would know how it was.
		if err := keep(&undo, already); err != nil {
			return err
		}
		begun, on = &undo, already
	}
	if !on {
		if err := j.StartJournal(ctx); err != nil {
			// It may have begun although the answer got lost.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), routerTime)
			defer cancel()
			if j.EndJournal(ctx, *begun) == nil {
				keep(nil, false)
			}
			return err
		}
		if err := keep(begun, true); err != nil {
			return err
		}
	}
	clients, err := c.Clients(ctx)
	if err != nil {
		return err
	}
	byIP := map[string]string{}
	for _, c := range clients {
		if c.IP != "" {
			byIP[c.IP] = c.MAC
		}
	}
	list, err := j.Visits(ctx, macs)
	if err != nil {
		return err
	}
	slices.SortStableFunc(list, func(a, b router.Visit) int { return a.Time.Compare(b.Time) })
	for _, x := range list {
		m.visits.add(cmp.Or(x.MAC, byIP[x.IP]), x.Site, x.Time)
	}
	return nil
}

// familyNet finds the computer's address in the network of the devices.
func (m *Manager) familyNet() (netip.Prefix, bool) {
	var ips []string
	switch from := m.visits.source(); from {
	case "":
		return netip.Prefix{}, false
	case VisitsHome:
		st := m.sharedHome()
		if st.Numbers != nil {
			ips = append(ips, st.Numbers.Gateway)
		}
		for _, d := range st.Devices {
			ips = append(ips, d.IP)
		}
	default:
		r := &m.routers
		r.mu.Lock()
		if s, _, err := r.getLocked(from); err == nil {
			if ip, ok := hostIP(s.Login.Host); ok {
				ips = append(ips, ip.String())
			}
		}
		r.mu.Unlock()
	}
	list := systemAddrs()
	for _, s := range ips {
		if ip, err := netip.ParseAddr(s); err == nil {
			for _, a := range list {
				if a.prefix.Contains(ip) && a.prefix.Addr().IsPrivate() {
					return a.prefix, true
				}
			}
		}
	}
	return netip.Prefix{}, false
}

func (v *visits) source() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.saved.From
}

func ifaceOf(ip netip.Addr) string {
	for _, a := range systemAddrs() {
		if a.prefix.Addr() == ip {
			return a.iface
		}
	}
	return ""
}

func (p *visitsPage) url() string { return "http://" + p.at.String() + "/" }

func (v *visits) closePage() {
	v.pages.Lock()
	defer v.pages.Unlock()
	v.dropPage()
}

func (v *visits) dropPage() {
	v.mu.Lock()
	p := v.page
	v.page = nil
	v.mu.Unlock()
	if p != nil {
		close(p.gone)
		p.listen.Close()
		p.listen.closeAll()
	}
}

// familyPage has the page for the family where it should be.
func (m *Manager) familyPage() error {
	v := &m.visits
	v.pages.Lock()
	defer v.pages.Unlock()
	at, ok := v.addr()
	v.mu.Lock()
	page, on, port := v.page, v.saved.From != "", v.saved.Port
	v.mu.Unlock()
	if page != nil && on && ok && page.at.Addr() == at.Addr() {
		return nil
	}
	v.dropPage()
	if !on || m.ctx.Err() != nil {
		return nil
	}
	if !ok {
		return &config.Error{Code: "visits_away"}
	}
	var ln net.Listener
	err := errors.New("no port")
	for try := 0; try < 20 && err != nil; try++ {
		if port == 0 || try > 2 { // the old one is better: people have its address
			port = 20000 + uint16(mrand.IntN(20000))
		}
		ln, err = net.Listen("tcp", netip.AddrPortFrom(at.Addr(), port).String())
	}
	if err != nil {
		return &config.Error{Code: "visits_page", Detail: err.Error()}
	}
	t := &tracked{Listener: ln, open: map[net.Conn]bool{}}
	srv := &http.Server{Handler: v.family(at.Masked(), netip.AddrPortFrom(at.Addr(), port).String()), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	go srv.Serve(t)
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now().Round(0)
	v.page = &visitsPage{at: netip.AddrPortFrom(at.Addr(), port), listen: t, up: now, beat: now, gone: make(chan struct{})}
	go v.watch(v.page)
	if v.saved.Port != port {
		v.saved.Port, v.dirty = port, true
	}
	return nil
}

// VisitsQR is the address of the page as a picture.
func (m *Manager) VisitsQR() (string, error) {
	url := m.visitsState().URL
	if url == "" {
		return "", &config.Error{Code: "not_found"}
	}
	b, err := qrcode.Encode(url, qrcode.Medium, 480)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b), nil
}

//go:embed visits.html
var visitsHTML string

var visitsTemplate = template.Must(template.New("").Parse(visitsHTML))

var visitsScriptHash = func() string {
	_, rest, _ := strings.Cut(visitsHTML, "<script>")
	script, _, _ := strings.Cut(rest, "</script>")
	sum := sha256.Sum256([]byte(script))
	return base64.StdEncoding.EncodeToString(sum[:])
}()

var visitsText = map[string]map[string]string{
	"uk": {
		"title": "У цій домашній мережі ввімкнено спостереження", "which": "Записуються назви сайтів, які відкривають ці пристрої:",
		"seen": "Видно:", "seen_t": "назву сайту, наприклад youtube.com, і час.",
		"unseen": "Не видно:", "unseen_t": "що саме ви дивилися, шукали чи писали, і паролів.",
		"where1": "Записи лежать на комп'ютері «%s» і стираються того самого дня.", "where": "Записи лежать на комп'ютері «%s» і стираються через %d днів.",
		"router": "Щоб отримати ці назви, роутер веде власний журнал, і в ньому є сайти всіх пристроїв удома. Програма бере з нього лише пристрої з цього списку.",
		"since":  "Увімкнено", "ask": "Якщо маєте питання, зверніться до того, хто керує цим комп'ютером.",
	},
	"en": {
		"title": "Site history is on in this home network", "which": "The names of the sites that these devices open are written down:",
		"seen": "Visible:", "seen_t": "the name of the site, such as youtube.com, and the time.",
		"unseen": "Not visible:", "unseen_t": "what exactly you watched, searched for or wrote, and passwords.",
		"where1": "The list is on the computer “%s” and is deleted the same day.", "where": "The list is on the computer “%s” and is deleted after %d days.",
		"router": "To get these names, the router keeps a journal of its own, which has the sites of all devices at home. The program takes only the devices in this list from it.",
		"since":  "Turned on", "ask": "If you have questions, ask the person who looks after that computer.",
	},
}

// family tells everybody in the home network that sites are written down, but
// not which ones. Other sites must not read it through a name of their own that
// leads here, so host is the only one that it answers to.
func (v *visits) family(from netip.Prefix, host string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !from.Contains(who.Addr().Unmap()) || r.Host != host || r.Method != "GET" && r.Method != "HEAD" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		language := lang.Accepted(r.Header.Get("Accept-Language"))
		d := struct {
			Lang, Where string
			T           map[string]string
			Devices     []string
			Since       int64
			Router      bool
		}{Lang: language, T: visitsText[language]}
		v.mu.Lock()
		for _, x := range v.saved.Devices {
			d.Devices = append(d.Devices, x.Name)
		}
		if d.Where = fmt.Sprintf(d.T["where"], computerName(), v.saved.Days); v.saved.Days == 1 {
			d.Where = fmt.Sprintf(d.T["where1"], computerName())
		}
		d.Since = v.saved.Since.UnixMilli()
		d.Router = v.saved.From != VisitsHome
		v.mu.Unlock()
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'sha256-"+visitsScriptHash+"'; frame-ancestors 'none'; base-uri 'none'")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex")
		visitsTemplate.Execute(w, d)
	})
}
