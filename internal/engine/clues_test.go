package engine

import (
	"net"
	"net/netip"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func mac(s string) [6]byte { return parseMAC(s) }

func TestDescribe(t *testing.T) {
	for _, c := range []struct {
		about string
		k     known
		gate  bool
		want  Nearby
	}{
		{"a gateway", known{mac: mac("48:8f:5a:1:2:3"), name: "router.lan"}, true, Nearby{Name: "router.lan", Kind: kRouter, Sure: true, By: byItself, Maker: "MikroTik"}},
		{"a phone by its name only", known{mac: mac("da:a1:19:0:0:1"), name: "Galaxy-S21.lan"}, false, Nearby{Name: "Galaxy-S21.lan", Kind: kPhone, By: byName, Hidden: true}},
		{"hides everything, not asked yet", known{mac: mac("da:a1:19:0:0:1")}, false, Nearby{Hidden: true}},
		{"a phone that hides everything", known{mac: mac("da:a1:19:0:0:1"), asked: true}, false, Nearby{Hidden: true, Kind: kPhone, By: byHiding}},
		{"a phone with the number of its chip", known{mac: mac("00:08:22:0:0:1")}, false, Nearby{Kind: kPhone, By: byMaker, Chip: "InPro Comm"}},
		{"a silent device of a maker of phones", known{mac: mac("00:9e:c8:0:0:1"), asked: true}, false, Nearby{Kind: kPhone, By: byMaker, Maker: "Xiaomi"}},
		{"the same, not asked yet", known{mac: mac("00:9e:c8:0:0:1")}, false, Nearby{Maker: "Xiaomi"}},
		{"a virtual computer", known{mac: mac("52:54:0:0:0:1"), asked: true}, false, Nearby{Hidden: true}},
		{"a phone by its model", known{mac: mac("da:a1:19:0:0:1"), name: "SM-A525F"}, false, Nearby{Name: "SM-A525F", Kind: kPhone, By: byName, Hidden: true}},
		{"a storage by its maker", known{mac: mac("00:11:32:1:2:3"), told: told{host: "files", clues: []clue{{kComputer, sure, byItself}, {kComputer, 3, byPorts}}}}, false, Nearby{Name: "files", Kind: kStorage, Sure: true, By: byMaker, Maker: "Synology"}},
		{"a laptop: the maker is that of its Wi-Fi", known{mac: mac("8c:55:4a:1:2:3"), told: told{host: "DESKTOP-1", clues: []clue{{kComputer, 9, byItself}}}}, false, Nearby{Name: "DESKTOP-1", Kind: kComputer, By: byItself, Chip: "Intel"}},
		{"not a camera", known{name: "camila-pc.lan"}, false, Nearby{Name: "camila-pc.lan", Kind: kComputer, By: byName}},
		{"two that say different things", known{told: told{clues: []clue{{kTV, sure, byItself}, {kPrinter, sure, byItself}}}}, false, Nearby{Kind: kTV, By: byItself}},
		{"a name that tells nothing", known{name: "a1b2c3d4e5f6"}, false, Nearby{}},
	} {
		d := Nearby{Gateway: c.gate}
		describe(&d, &c.k)
		c.want.Gateway = c.gate
		if c.k.mac != [6]byte{} {
			c.want.MAC = net.HardwareAddr(c.k.mac[:]).String()
		}
		if d != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.about, d, c.want)
		}
	}
}

func TestMDNS(t *testing.T) {
	name := dnsmessage.MustNewName
	from := netip.MustParseAddr("192.168.1.5")
	h := func(s string) dnsmessage.ResourceHeader {
		return dnsmessage.ResourceHeader{Name: name(s), Class: dnsmessage.ClassINET}
	}
	answer := func(res ...dnsmessage.Resource) []byte {
		b, err := (&dnsmessage.Message{Header: dnsmessage.Header{Response: true}, Answers: res}).Pack()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	ptr := func(at, to string) dnsmessage.Resource {
		return dnsmessage.Resource{Header: h(at), Body: &dnsmessage.PTRResource{PTR: name(to)}}
	}
	txt := func(at string, v ...string) dnsmessage.Resource {
		return dnsmessage.Resource{Header: h(at), Body: &dnsmessage.TXTResource{TXT: v}}
	}
	a := func(at string, ip [4]byte) dnsmessage.Resource {
		return dnsmessage.Resource{Header: h(at), Body: &dnsmessage.AResource{A: ip}}
	}
	for _, c := range []struct {
		about string
		msg   []byte
		want  Nearby
	}{
		{"a printer", answer(ptr("_pdl-datastream._tcp.local.", "HP LaserJet M28w._pdl-datastream._tcp.local."), a("NPI0A1B2C.local.", from.As4())), Nearby{Name: "HP LaserJet M28w", Kind: kPrinter, Sure: true, By: byItself}},
		{"a computer that shares a printer", answer(ptr("_ipp._tcp.local.", "HP @ office._ipp._tcp.local."), txt("HP @ office._ipp._tcp.local.", "ty=HP"), a("office.local.", from.As4())), Nearby{Name: "office", Kind: kComputer, By: byItself}},
		{"a television", answer(ptr("_googlecast._tcp.local.", "Chromecast-abc._googlecast._tcp.local."), txt("Chromecast-abc._googlecast._tcp.local.", "fn=Living room", "md=Chromecast")), Nearby{Name: "Living room", Kind: kTV, Sure: true, By: byItself, Model: "Chromecast"}},
		{"a speaker", answer(txt("x._googlecast._tcp.local.", "fn=Kitchen", "md=Google Home Mini"), ptr("_googlecast._tcp.local.", "x._googlecast._tcp.local.")), Nearby{Name: "Kitchen", Kind: kAudio, Sure: true, By: byItself, Model: "Google Home Mini"}},
		{"a phone by its name", answer(ptr("5.1.168.192.in-addr.arpa.", "iPhone.local.")), Nearby{Name: "iPhone", Kind: kPhone, By: byName}},
	} {
		if ip, ok := mdnsAnswer(c.msg, from); !ok || ip != from {
			t.Errorf("%s: about %v %v", c.about, ip, ok)
		}
		k := &known{}
		mdnsRecords(c.msg, &k.told)
		var d Nearby
		if describe(&d, k); d != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.about, d, c.want)
		}
	}
	if ip, _ := mdnsAnswer(answer(a("sleeper.local.", [4]byte{192, 168, 1, 9})), from); ip.String() != "192.168.1.9" {
		t.Errorf("an answer for another device is about %v", ip)
	}
	if _, ok := mdnsAnswer([]byte("rubbish"), from); ok {
		t.Error("rubbish is an answer")
	}
}

func TestAnswers(t *testing.T) {
	from := netip.MustParseAddr("192.168.1.5")
	head := "HTTP/1.1 200 OK\r\nLOCATION: "
	if got := upnpAnswer([]byte(head+"http://192.168.1.5:80/d.xml\r\n\r\n"), from); got != "http://192.168.1.5:80/d.xml" {
		t.Error(got)
	}
	for _, bad := range []string{"http://192.168.1.1/d.xml", "https://192.168.1.5/", "http://192.168.1.5@example.com/", "file:///etc/passwd"} {
		if got := upnpAnswer([]byte(head+bad+"\r\n\r\n"), from); got != "" {
			t.Errorf("a device sends us to %s", got)
		}
	}
	see := func(read func(*told)) (d Nearby) {
		k := &known{}
		read(&k.told)
		describe(&d, k)
		return d
	}
	got := see(func(k *told) {
		upnpDescription([]byte(`<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device><deviceType>urn:schemas-upnp-org:device:InternetGatewayDevice:1</deviceType><friendlyName>Archer`+"\x01"+`</friendlyName></device></root>`), k)
	})
	if got != (Nearby{}) {
		t.Errorf("broken text: %+v", got)
	}
	got = see(func(k *told) {
		upnpDescription([]byte(`<root xmlns="urn:schemas-upnp-org:device-1-0"><device><deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType><friendlyName>[TV] Bedroom</friendlyName><manufacturer>Samsung Electronics</manufacturer><modelName>QE55</modelName></device></root>`), k)
	})
	if want := (Nearby{Name: "[TV] Bedroom", Kind: kTV, By: byName, Maker: "Samsung Electronics", Model: "QE55"}); got != want {
		t.Errorf("television: %+v", got)
	}
	got = see(func(k *told) {
		wsdAnswer([]byte(`<e:Envelope xmlns:e="e" xmlns:d="d"><e:Body><d:Types>dn:NetworkVideoTransmitter</d:Types><d:Scopes>onvif://www.onvif.org/name/Front%20door onvif://www.onvif.org/hardware/DS-2CD</d:Scopes></e:Body></e:Envelope>`), k)
	})
	if want := (Nearby{Name: "Front door", Kind: kCamera, Sure: true, By: byItself, Model: "DS-2CD"}); got != want {
		t.Errorf("camera: %+v", got)
	}
	nb := append(make([]byte, 56), 2)
	nb[2] = 0x84
	nb = append(nb, "WORKGROUP      \x00\x84\x00"+"OFFICE-7       \x00\x04\x00"...)
	got = see(func(k *told) { netbiosAnswer(nb, k) })
	if want := (Nearby{Name: "OFFICE-7", Kind: kComputer, By: byName}); got != want && got.Name != want.Name {
		t.Errorf("netbios: %+v", got)
	}
	for n := range nb { // cut anywhere
		see(func(k *told) { netbiosAnswer(nb[:n], k) })
	}
	if len(netbiosQuestion) != 50 {
		t.Errorf("the question has %d bytes", len(netbiosQuestion))
	}
	if got := clean(strings.Repeat("я", 100) + "\x1b[31m"); len([]rune(got)) != 61 {
		t.Error(got)
	}
}
