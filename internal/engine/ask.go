package engine

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/textproto"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

// asker asks the devices of one network what they are, in the four ways that
// home and office devices know: mDNS (Apple, printers, Chromecast), UPnP
// (televisions, routers), WS-Discovery (cameras, Windows) and NetBIOS.
type asker struct {
	iface  string
	prefix netip.Prefix
	pc     net.PacketConn
	stop   func() bool
	done   sync.WaitGroup
	once   sync.Once

	mu    sync.Mutex
	told  map[netip.Addr]*told
	pages map[string]bool // UPnP descriptions already asked for
}

var (
	groupMDNS = netip.MustParseAddrPort("224.0.0.251:5353")
	groupUPnP = netip.MustParseAddrPort("239.255.255.250:1900")
	groupWSD  = netip.MustParseAddrPort("239.255.255.250:3702")
)

func newAsker(a sysAddr) (*asker, error) {
	pc, err := net.ListenPacket("udp4", netip.AddrPortFrom(a.prefix.Addr(), 0).String())
	if err != nil {
		return nil, err
	}
	if i, err := net.InterfaceByName(a.iface); err == nil {
		p := ipv4.NewPacketConn(pc)
		p.SetMulticastInterface(i)
		p.SetMulticastLoopback(false)
	}
	q := &asker{iface: a.iface, prefix: a.prefix, pc: pc, told: map[netip.Addr]*told{}, pages: map[string]bool{}}
	q.done.Go(q.listen)
	return q, nil
}

func (q *asker) close() {
	q.once.Do(func() { q.pc.Close() })
	q.done.Wait()
}

func (q *asker) send(to netip.AddrPort, b []byte) {
	q.pc.WriteTo(b, net.UDPAddrFromAddrPort(to))
}

// wake sends an empty packet to every address of the network. The system then
// has to ask who is there, and remembers the answers.
func (q *asker) wake(except map[netip.Addr]bool) {
	for ip := q.prefix.Masked().Addr().Next(); q.prefix.Contains(ip); ip = ip.Next() {
		if except[ip] {
			continue
		}
		q.send(netip.AddrPortFrom(ip, 9), nil)
		if ip.As4()[3]%32 == 0 {
			time.Sleep(20 * time.Millisecond) // the system keeps few questions at once
		}
	}
}

// all asks everybody at once.
func (q *asker) all() {
	q.send(groupMDNS, mdnsQuestion(allServices))
	for _, s := range services {
		q.send(groupMDNS, mdnsQuestion(s))
	}
	q.send(groupUPnP, upnpSearch)
	for _, b := range wsdProbes() {
		q.send(groupWSD, b)
	}
}

// one asks a single device. Its answer also gets through a firewall that
// drops answers to a question for everybody.
func (q *asker) one(ip netip.Addr) {
	b := ip.As4()
	q.send(netip.AddrPortFrom(ip, 5353), mdnsQuestion(fmt.Sprintf("%d.%d.%d.%d.in-addr.arpa.", b[3], b[2], b[1], b[0])))
	for _, s := range append([]string{allServices}, services...) { // one by one, as an answer to many would not fit
		q.send(netip.AddrPortFrom(ip, 5353), mdnsQuestion(s))
	}
	q.send(netip.AddrPortFrom(ip, 1900), upnpSearch)
	for _, b := range wsdProbes() {
		q.send(netip.AddrPortFrom(ip, 3702), b)
	}
	q.send(netip.AddrPortFrom(ip, 137), netbiosQuestion)
	q.send(netip.AddrPortFrom(ip, 54321), miioHello)
}

// ports looks for a few services that only some kinds of devices offer. No
// data is sent to them.
func (q *asker) ports(ctx context.Context, ip netip.Addr) {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	var wg sync.WaitGroup
	d := net.Dialer{LocalAddr: net.TCPAddrFromAddrPort(netip.AddrPortFrom(q.prefix.Addr(), 0))}
	for port, c := range portKinds {
		wg.Go(func() {
			conn, err := d.DialContext(ctx, "tcp4", netip.AddrPortFrom(ip, port).String())
			if err != nil {
				return
			}
			conn.Close()
			q.note(ip, func(t *told) { t.add(c.kind, c.weight, byPorts) })
		})
	}
	wg.Wait()
}

var portKinds = map[uint16]clue{
	22:    {kind: kComputer, weight: 1},
	445:   {kind: kComputer, weight: 3},
	554:   {kind: kCamera, weight: 4},
	631:   {kind: kPrinter, weight: 4},
	3389:  {kind: kComputer, weight: 5},
	8009:  {kind: kTV, weight: 4},
	62078: {kind: kPhone, weight: 7}, // iPhone and iPad
}

func (q *asker) note(ip netip.Addr, f func(*told)) {
	if !q.prefix.Contains(ip) || ip == q.prefix.Addr() {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	t := q.told[ip]
	if t == nil {
		t = &told{}
		q.told[ip] = t
	}
	f(t)
}

func (q *asker) listen() {
	buf := make([]byte, 9000)
	for {
		n, from, err := q.pc.ReadFrom(buf)
		if n == 0 && err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(time.Millisecond) // Windows reports refused packets here
			continue
		}
		u, ok := from.(*net.UDPAddr)
		if !ok {
			continue
		}
		at := u.AddrPort()
		ip, b := at.Addr().Unmap(), buf[:n]
		switch {
		case bytes.HasPrefix(b, []byte("HTTP/1.")):
			if page := upnpAnswer(b, ip); page != "" {
				q.mu.Lock()
				ask := !q.pages[page] && len(q.pages) < 200 && q.prefix.Contains(ip)
				q.pages[page] = q.pages[page] || ask
				q.mu.Unlock()
				if ask {
					q.done.Go(func() { q.describeUPnP(page, ip) })
				}
			}
		case bytes.Contains(b, []byte("Envelope")):
			q.note(ip, func(t *told) { wsdAnswer(b, t) })
		case at.Port() == 54321:
			if len(b) >= 32 && b[0] == 0x21 && b[1] == 0x31 {
				q.note(ip, func(t *told) { t.add(kHome, sure, byItself) })
			}
		case at.Port() == 137:
			q.note(ip, func(t *told) { netbiosAnswer(b, t) })
		default:
			if a, ok := mdnsAnswer(b, ip); ok {
				q.note(a, func(t *told) { mdnsRecords(b, t) })
			}
		}
	}
}

/* mDNS */

const allServices = "_services._dns-sd._udp.local."

// services are asked for by name, because not everybody answers for all.
var services = []string{
	"_ipp._tcp.local.", "_pdl-datastream._tcp.local.", "_googlecast._tcp.local.", "_androidtvremote2._tcp.local.",
	"_airplay._tcp.local.", "_raop._tcp.local.", "_hap._tcp.local.", "_axis-video._tcp.local.", "_rtsp._tcp.local.",
	"_workstation._tcp.local.", "_smb._tcp.local.", "_device-info._tcp.local.", "_sonos._tcp.local.", "_amzn-wplay._tcp.local.",
	"_shelly._tcp.local.", "_esphomelib._tcp.local.", "_hue._tcp.local.", "_miio._udp.local.", "_apple-mobdev2._tcp.local.",
}

// mdnsQuestion asks for the answer to be sent to us alone.
func mdnsQuestion(name string) []byte {
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{})
	b.StartQuestions()
	b.Question(dnsmessage.Question{Name: dnsmessage.MustNewName(name), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET | 1<<15})
	msg, _ := b.Finish()
	return msg
}

func records(b []byte) (out []dnsmessage.Resource) {
	var p dnsmessage.Parser
	h, err := p.Start(b)
	if err != nil || !h.Response || p.SkipAllQuestions() != nil {
		return nil
	}
	for _, next := range []func() (dnsmessage.Resource, error){p.Answer, p.Authority, p.Additional} {
		for len(out) < 500 {
			r, err := next()
			if err == dnsmessage.ErrSectionDone {
				break
			}
			if err != nil {
				return out
			}
			out = append(out, r)
		}
	}
	return out
}

// mdnsAnswer returns the device that an answer is about. Some devices answer
// for others that sleep.
func mdnsAnswer(b []byte, from netip.Addr) (netip.Addr, bool) {
	other := netip.Addr{}
	list := records(b)
	for _, r := range list {
		if a, ok := r.Body.(*dnsmessage.AResource); ok {
			ip := netip.AddrFrom4(a.A)
			if ip == from {
				return from, true
			}
			if other.IsValid() && other != ip {
				return from, true
			}
			other = ip
		}
	}
	if other.IsValid() {
		return other, true
	}
	return from, len(list) > 0
}

func mdnsRecords(b []byte, t *told) {
	for _, r := range records(b) {
		name := r.Header.Name.String()
		switch v := r.Body.(type) {
		case *dnsmessage.AResource:
			set(&t.host, strings.TrimSuffix(name, ".local."))
		case *dnsmessage.PTRResource:
			to := v.PTR.String()
			if strings.HasSuffix(name, ".in-addr.arpa.") {
				set(&t.host, strings.TrimSuffix(strings.TrimSuffix(to, "."), ".local"))
			} else if name == allServices {
				service(t, "", serviceOf(to))
			} else {
				kind := serviceOf(name)
				service(t, strings.TrimSuffix(to, "."+name), kind)
			}
		case *dnsmessage.TXTResource:
			i := strings.Index(name, "._")
			if i < 0 {
				continue
			}
			details(t, serviceOf(name[i+1:]), v.TXT)
		}
	}
}

func serviceOf(name string) string { s, _, _ := strings.Cut(name, "."); return s }

// service takes the kind from a service and the name of it, if any.
func service(t *told, name, kind string) {
	name = strings.NewReplacer(`\ `, " ", `\.`, ".").Replace(name)
	if c, ok := serviceKinds[kind]; ok {
		if strings.Contains(name, " @ ") { // a computer shares its printer
			t.add(kComputer, 5, byItself)
			return
		}
		t.add(c.kind, c.weight, byItself)
	}
	switch kind {
	case "_ipp", "_pdl-datastream", "_airplay", "_hap", "_axis-video", "_smb":
		set(&t.title, name)
	}
}

var serviceKinds = map[string]clue{
	"_ipp":              {kind: kPrinter, weight: 9},
	"_ipps":             {kind: kPrinter, weight: 9},
	"_printer":          {kind: kPrinter, weight: 9},
	"_pdl-datastream":   {kind: kPrinter, weight: sure},
	"_androidtvremote2": {kind: kTV, weight: sure},
	"_amzn-wplay":       {kind: kTV, weight: 6},
	"_googlecast":       {kind: kTV, weight: 5},
	"_airplay":          {kind: kTV, weight: 4},
	"_axis-video":       {kind: kCamera, weight: sure},
	"_rtsp":             {kind: kCamera, weight: 7},
	"_sonos":            {kind: kAudio, weight: sure},
	"_workstation":      {kind: kComputer, weight: 6},
	"_rfb":              {kind: kComputer, weight: 6},
	"_smb":              {kind: kComputer, weight: 2},
	"_ssh":              {kind: kComputer, weight: 2},
	"_adisk":            {kind: kStorage, weight: 5},
	"_hap":              {kind: kHome, weight: 4},
	"_matter":           {kind: kHome, weight: 4},
	"_shelly":           {kind: kHome, weight: sure},
	"_esphomelib":       {kind: kHome, weight: sure},
	"_hue":              {kind: kHome, weight: sure},
	"_miio":             {kind: kHome, weight: 8},
	"_apple-mobdev2":    {kind: kPhone, weight: 6},
}

// details reads what a service says about itself, as "key=value".
func details(t *told, kind string, txt []string) {
	v := map[string]string{}
	for _, s := range txt {
		if key, val, ok := strings.Cut(s, "="); ok && v[strings.ToLower(key)] == "" {
			v[strings.ToLower(key)] = val
		}
	}
	switch kind {
	case "_googlecast":
		if v["fn"] != "" {
			t.title = clean(v["fn"])
		}
		set(&t.model, v["md"])
		if speaker.MatchString(v["md"]) {
			t.add(kAudio, sure, byItself)
		} else if screen.MatchString(v["md"]) {
			t.add(kTV, sure, byItself)
		}
	case "_ipp", "_ipps", "_printer", "_pdl-datastream":
		if v["ty"] != "" && !slices.ContainsFunc(t.clues, func(c clue) bool { return c.kind == kComputer }) {
			set(&t.model, v["ty"])
		}
	case "_hap":
		set(&t.model, v["md"])
		switch v["ci"] {
		case "17", "18":
			t.add(kCamera, sure, byItself)
		case "26":
			t.add(kAudio, sure, byItself)
		case "31", "35", "36":
			t.add(kTV, sure, byItself)
		case "33":
			t.add(kRouter, sure, byItself)
		case "", "1", "2", "32": // a bridge can be a program on a computer
		default:
			t.add(kHome, sure, byItself)
		}
	case "_airplay", "_raop", "_device-info":
		model := v["model"]
		if model == "" {
			model = v["am"]
		}
		set(&t.model, model)
		for _, a := range appleKinds {
			if strings.HasPrefix(model, a.start) {
				t.add(a.kind, a.weight, byItself)
				break
			}
		}
	}
}

var (
	speaker = regexp.MustCompile(`(?i)\b(home|nest (mini|audio|wifi)|audio|speaker|soundbar)\b`)
	screen  = regexp.MustCompile(`(?i)\b(chromecast|tv|bravia|shield|nest hub)\b`)
)

var appleKinds = []struct {
	start, kind string
	weight      int
}{
	{"iPhone", kPhone, sure}, {"iPad", kTablet, sure}, {"AppleTV", kTV, sure}, {"AudioAccessory", kAudio, sure},
	{"AirPort", kRouter, sure}, {"TimeCapsule", kStorage, 5}, {"Xserve", kStorage, 5}, {"RackMac", kStorage, 5}, // Samba says these
	{"MacBook", kComputer, sure}, {"iMac", kComputer, sure}, {"Macmini", kComputer, 8}, {"Mac", kComputer, sure},
}

/* UPnP */

var upnpSearch = []byte("M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: upnp:rootdevice\r\n\r\n")

// upnpAnswer returns the address of the device's description. It has to be on
// the device itself, so that nobody can send us elsewhere.
func upnpAnswer(b []byte, from netip.Addr) string {
	r := textproto.NewReader(bufio.NewReader(bytes.NewReader(b)))
	r.ReadLine()
	h, _ := r.ReadMIMEHeader()
	u, err := url.Parse(h.Get("Location"))
	if err != nil || u.Scheme != "http" || u.Hostname() != from.String() {
		return ""
	}
	return u.String()
}

func (q *asker) describeUPnP(page string, ip netip.Addr) {
	d := net.Dialer{LocalAddr: net.TCPAddrFromAddrPort(netip.AddrPortFrom(q.prefix.Addr(), 0))}
	tr := &http.Transport{DialContext: d.DialContext, DisableKeepAlives: true}
	c := http.Client{Timeout: 2 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := c.Get(page)
	if err != nil {
		return
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, 256<<10))
	if r.StatusCode == http.StatusOK {
		q.note(ip, func(t *told) { upnpDescription(b, t) })
	}
}

func upnpDescription(b []byte, t *told) {
	var x struct {
		Device struct {
			Type  string `xml:"deviceType"`
			Name  string `xml:"friendlyName"`
			Maker string `xml:"manufacturer"`
			Model string `xml:"modelName"`
			About string `xml:"modelDescription"`
		} `xml:"device"`
	}
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	if dec.Decode(&x) != nil {
		return
	}
	d := x.Device
	all := d.Name + " " + d.Maker + " " + d.Model + " " + d.About
	switch kind := strings.ToLower(d.Type); {
	case strings.Contains(kind, ":internetgatewaydevice:"), strings.Contains(kind, ":wlanaccesspointdevice:"), strings.Contains(kind, ":wfadevice:"):
		t.add(kRouter, sure, byItself)
	case strings.Contains(kind, ":printer:"):
		t.add(kPrinter, sure, byItself)
	case strings.Contains(kind, ":digitalsecuritycamera:"):
		t.add(kCamera, sure, byItself)
	case strings.Contains(kind, ":zoneplayer:"):
		t.add(kAudio, sure, byItself)
	case strings.Contains(all, "Windows Media Player"), strings.Contains(all, "Windows Digital Media"):
		t.add(kComputer, 8, byItself) // a service of a computer, not its name
		return
	case strings.Contains(kind, ":mediarenderer:"), strings.Contains(kind, ":dial"):
		t.add(kTV, 5, byItself)
	case strings.Contains(all, "Philips hue"), strings.Contains(all, "Hue Bridge"):
		t.add(kHome, sure, byItself)
	case strings.Contains(kind, ":mediaserver:"):
		return // a program, on any device
	}
	set(&t.title, strings.TrimSpace(d.Name))
	set(&t.maker, d.Maker)
	set(&t.model, d.Model)
}

/* WS-Discovery */

// wsdProbes asks for everything, and for the kinds that some devices want to
// hear; the prefix is the one of Windows, as wsdd compares it. Everybody answers a message only once, so each has its own number.
func wsdProbes() (out [][]byte) {
	for _, types := range []string{"", "<d:Types>wsdp:Device</d:Types>", "<d:Types>n:NetworkVideoTransmitter</d:Types>"} {
		id := make([]byte, 16)
		rand.Read(id)
		out = append(out, fmt.Appendf(nil, `<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:a="http://schemas.xmlsoap.org/ws/2004/08/addressing" xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery" xmlns:wsdp="http://schemas.xmlsoap.org/ws/2006/02/devprof" xmlns:n="http://www.onvif.org/ver10/network/wsdl"><s:Header><a:Action>http://schemas.xmlsoap.org/ws/2005/04/discovery/Probe</a:Action><a:MessageID>urn:uuid:%x-%x-%x-%x-%x</a:MessageID><a:To>urn:schemas-xmlsoap-org:ws:2005:04:discovery</a:To></s:Header><s:Body><d:Probe>%s</d:Probe></s:Body></s:Envelope>`,
			id[:4], id[4:6], id[6:8], id[8:10], id[10:], types))
	}
	return out
}

func wsdAnswer(b []byte, t *told) {
	dec := xml.NewDecoder(bytes.NewReader(b))
	in := ""
	for {
		tok, err := dec.Token()
		if err != nil {
			return
		}
		switch v := tok.(type) {
		case xml.StartElement:
			in = v.Name.Local
		case xml.EndElement:
			in = ""
		case xml.CharData:
			switch text := string(v); in {
			case "Types":
				if strings.Contains(text, "NetworkVideoTransmitter") {
					t.add(kCamera, sure, byItself)
				}
				if strings.Contains(text, "PrintDeviceType") || strings.Contains(text, "PrinterServiceType") {
					t.add(kPrinter, sure, byItself)
				}
				if strings.Contains(text, ":Computer") {
					t.add(kComputer, sure, byItself)
				}
			case "Scopes":
				for s := range strings.FieldsSeq(text) {
					if name, ok := strings.CutPrefix(s, "onvif://www.onvif.org/name/"); ok {
						name, _ = url.PathUnescape(name)
						set(&t.title, name)
					}
					if model, ok := strings.CutPrefix(s, "onvif://www.onvif.org/hardware/"); ok {
						model, _ = url.PathUnescape(model)
						set(&t.model, model)
					}
				}
			}
		}
	}
}

/* The smart home of Xiaomi */

// miioHello asks for the number of a device. Phones do not know it.
var miioHello = append([]byte{0x21, 0x31, 0, 0x20}, bytes.Repeat([]byte{0xff}, 28)...)

/* NetBIOS */

// netbiosQuestion asks for all names of a computer (RFC 1002, 4.2.17).
var netbiosQuestion = []byte("NM\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x20CKAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\x00\x00\x21\x00\x01")

func netbiosAnswer(b []byte, t *told) {
	const head = 12 + 34 + 10 // the header, the name, and the type to the length
	if len(b) < head+1 || b[2]&0x80 == 0 {
		return
	}
	n := int(b[head])
	b = b[head+1:]
	for ; n > 0 && len(b) >= 18; n, b = n-1, b[18:] {
		if group := binary.BigEndian.Uint16(b[16:])&0x8000 != 0; !group && b[15] == 0 {
			set(&t.host, strings.TrimRight(string(b[:15]), " \x00"))
			t.add(kComputer, 3, byItself)
			return
		}
	}
}
