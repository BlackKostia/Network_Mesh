package netsetup

import (
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"network-mesh/internal/steer"
)

// Only names that exist in the internet come here: a rule for all names would
// also stop the questions to devices around (mDNS, LLMNR, NetBIOS), so there is
// one for each ending instead. The list is that of publicsuffix.org.
//
//go:embed tlds.txt
var endings string

const (
	namingID = `{6f1d4a52-90c3-4b7e-a15c-2e770b93da%02x}`
	// namingAddr is in this computer, and nobody else's.
	namingAddr = "127.99.77.53"
	// justNow is how long a question may be on its way, with all repetitions.
	justNow = 15 * time.Second
	// stuck is when an app that answers nothing counts as one that hangs.
	stuck = 7 * time.Second
	pause = time.Minute // after something has failed
	// The reading of Windows' notes counts as broken after so many questions in a
	// row whose origin it did not tell, over so long a time: a page asks for dozens
	// of names in one moment.
	blind    = 5
	blindFor = 5 * time.Second
	// dohAlways is set for a server with "autoupgrade=yes" in netsh.
	dohAlways = 8
)

// freeNaming takes the rules away. They also go by themselves when Windows
// starts, so nothing can be left without names for good.
func freeNaming() {
	gone := false
	for i := range maxRules {
		if registry.DeleteKey(registry.LOCAL_MACHINE, rulesLocal+`\`+fmt.Sprintf(namingID, i)) == nil {
			gone = true
		}
	}
	if gone {
		rereadNames()
		FlushNames()
	}
}

var createKeyEx = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegCreateKeyExW")

// passingKey creates a key that is gone after a restart of Windows.
func passingKey(path string) (registry.Key, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	const volatile = 1
	var k windows.Handle
	r, _, _ := createKeyEx.Call(uintptr(registry.LOCAL_MACHINE), uintptr(unsafe.Pointer(p)), 0, 0, volatile, registry.SET_VALUE, 0, uintptr(unsafe.Pointer(&k)), 0)
	if r != 0 {
		return 0, windows.Errno(r)
	}
	return registry.Key(k), nil
}

func ruleNaming(others []string) error {
	parent, _, err := registry.CreateKey(registry.LOCAL_MACHINE, rulesLocal, registry.SET_VALUE) // this one stays
	if err != nil {
		return err
	}
	parent.Close()
	i := 0
	for some := range slices.Chunk(freeNames(strings.Fields(endings), others), 50) {
		k, err := passingKey(rulesLocal + `\` + fmt.Sprintf(namingID, i))
		if err != nil {
			return err
		}
		i++
		k.SetDWordValue("Version", 1)
		k.SetStringsValue("Name", some)
		k.SetStringValue("GenericDNSServers", namingAddr)
		err = k.SetDWordValue("ConfigOptions", 8)
		k.Close()
		if err != nil {
			return err
		}
	}
	rereadNames()
	FlushNames()
	return nil
}

// whyNot says why questions must stay as they are.
func whyNot(others []string) string {
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, rulesPolicy, registry.READ); err == nil {
		ids, _ := k.ReadSubKeyNames(1)
		k.Close()
		if len(ids) > 0 {
			return NamesPolicy // Windows ignores ours then
		}
	}
	// A rule for one of the endings would let its names go past us as well.
	if slices.Contains(others, ".") || len(freeNames(strings.Fields(endings), others)) < len(strings.Fields(endings)) {
		return NamesOthers
	}
	if encryptedNames() {
		return NamesEncrypted
	}
	return ""
}

// encryptedNames reports whether Windows has been told to ask with encryption.
// The app could only ask without.
func encryptedNames() bool {
	const base = `SYSTEM\CurrentControlSet\Services\Dnscache\`
	value := func(path, name string) (n uint64, there bool) {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
		if err != nil {
			return 0, false
		}
		defer k.Close()
		n, _, _ = k.GetIntegerValue(name)
		return n, true
	}
	// 2 allows encryption with every server that is known for it, and 3, which
	// only a policy can say, forbids everything else.
	policy, _ := value(`SOFTWARE\Policies\Microsoft\Windows NT\DNSClient`, "DoHPolicy")
	if policy == 3 {
		return true
	}
	auto, _ := value(base+"Parameters", "EnableAutoDoh")
	list, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, winipcfg.GAAFlagIncludeGateways)
	if err != nil {
		return false
	}
	for _, a := range list {
		if a.OperStatus != winipcfg.IfOperStatusUp || Ours(a.FriendlyName()) {
			continue
		}
		for d := a.FirstDNSServerAddress; d != nil; d = d.Next {
			ip, ok := netip.AddrFromSlice(d.Address.IP())
			if !ok {
				continue
			}
			kind := "Doh"
			if ip = ip.Unmap(); ip.Is6() {
				kind = "Doh6"
			}
			here, _ := value(base+`InterfaceSpecificParameters\`+a.AdapterName()+`\DohInterfaceSettings\`+kind+`\`+ip.String(), "DohFlags")
			always, known := value(base+`Parameters\DohWellKnownServers\`+ip.String(), "Flags")
			if here != 0 || always&dohAlways != 0 || known && (auto == 2 || policy == 2) {
				return true
			}
		}
	}
	return false
}

// naming is the part of the service that passes questions on.
type naming struct {
	send func([]byte)
	news chan []byte // the last state, for the app

	// Only lead uses these.
	udp    net.PacketConn
	tcp    net.Listener
	asked  *steer.Asked
	others []string
	told   string
	toldAt time.Time
	failed time.Time

	mu      sync.Mutex
	next    uint32
	pending map[uint32]pendingName
	heard   time.Time // the last answer
	unknown int       // questions in a row of unknown origin
	since   time.Time // the first of them
}

// origin tells which programs have asked for a name. It is false if that could
// not be found out.
type origin func(name string) ([]steer.Question, bool)

type pendingName struct {
	at time.Time
	to chan []byte
}

func newNaming(send func([]byte)) *naming {
	n := &naming{send: send, news: make(chan []byte, 1), pending: map[uint32]pendingName{}}
	go func() {
		for b := range n.news {
			send(b)
		}
	}()
	return n
}

// close comes after the last lead.
func (n *naming) close() { close(n.news) }

// tell never waits for the app: lead also looks after the routes, and an app that
// hangs may take nothing any more.
func (n *naming) tell(state string) {
	if state != n.told || time.Since(n.toldAt) > 30*time.Second {
		n.told, n.toldAt = state, time.Now()
		select {
		case <-n.news: // out of date
		default:
		}
		n.news <- askingMessage{State: state}.pack()
	}
}

// lead starts or ends it. The caller repeats that every few seconds.
func (n *naming) lead(on bool) {
	if !on {
		n.stop()
		n.told = ""
		return
	}
	if time.Since(n.failed) < pause {
		return
	}
	others := othersNames()
	if why := whyNot(others); why != "" {
		n.stop()
		n.tell(why)
		return
	}
	fail := func(err error) {
		n.stop()
		n.failed = time.Now()
		n.tell("error: " + err.Error())
	}
	if n.asked != nil {
		select {
		case <-n.asked.Done():
			n.stop()
		default:
		}
	}
	if n.asked != nil && n.hangs() {
		fail(errors.New("the app does not answer"))
		return
	}
	if n.asked != nil && n.blinded() {
		fail(errors.New("Windows does not tell who asks for names"))
		return
	}
	if n.asked == nil {
		if err := n.start(); err != nil {
			fail(err)
			return
		}
		n.others = nil
	}
	if n.others == nil || !slices.Equal(n.others, others) {
		freeNaming()
		if err := ruleNaming(others); err != nil {
			fail(err)
			return
		}
		if n.others = others; others == nil {
			n.others = []string{}
		}
	}
	n.tell(NamesOn)
}

func (n *naming) start() (err error) {
	// Nobody else may take the same address beside us.
	alone := net.ListenConfig{Control: func(_, _ string, rc syscall.RawConn) (err error) {
		const exclusive = ^4 // SO_EXCLUSIVEADDRUSE
		cerr := rc.Control(func(fd uintptr) {
			err = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, exclusive, 1)
		})
		return errors.Join(cerr, err)
	}}
	if n.udp, err = alone.ListenPacket(context.Background(), "udp4", namingAddr+":53"); err != nil {
		return err
	}
	if n.tcp, err = alone.Listen(context.Background(), "tcp4", namingAddr+":53"); err != nil {
		return err
	}
	n.known(true)
	if n.asked, err = steer.Ask(); err != nil {
		return err
	}
	a := n.asked
	who := func(name string) ([]steer.Question, bool) { return a.Who(name, justNow, 300*time.Millisecond) }
	go n.serveUDP(n.udp, who)
	go n.serveTCP(n.tcp, who)
	return nil
}

func (n *naming) stop() {
	if n.udp == nil {
		return
	}
	freeNaming() // first, so that nobody asks in vain
	n.udp.Close()
	if n.tcp != nil {
		n.tcp.Close()
	}
	if n.asked != nil {
		n.asked.Close()
	}
	n.udp, n.tcp, n.asked, n.others = nil, nil, nil, nil
	n.mu.Lock()
	clear(n.pending)
	n.mu.Unlock()
}

// known counts the questions whose origin was not told.
func (n *naming) known(ok bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if ok {
		n.unknown = 0
		return
	}
	if n.unknown++; n.unknown == 1 {
		n.since = time.Now()
	}
}

func (n *naming) blinded() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.unknown >= blind && time.Since(n.since) > blindFor
}

// hangs reports whether a question waits and nothing at all has come since.
func (n *naming) hangs() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, p := range n.pending {
		if time.Since(p.at) > stuck && n.heard.Before(p.at) {
			return true
		}
	}
	return false
}

func (n *naming) serveUDP(c net.PacketConn, who origin) {
	busy := make(chan struct{}, maxAsking)
	b := make([]byte, 1<<16)
	for {
		size, from, err := c.ReadFrom(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue // Windows reports closed ports of others here
		}
		q := slices.Clone(b[:size])
		select {
		case busy <- struct{}{}:
		default:
			continue
		}
		go func() {
			defer func() { <-busy }()
			if out := n.ask(q, false, who); out != nil {
				c.WriteTo(out, from)
			}
		}()
	}
}

func (n *naming) serveTCP(l net.Listener, who origin) {
	busy := make(chan struct{}, 32)
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		busy <- struct{}{}
		go func() {
			defer func() { c.Close(); <-busy }()
			for {
				c.SetDeadline(time.Now().Add(justNow))
				var head [2]byte
				if _, err := io.ReadFull(c, head[:]); err != nil {
					return
				}
				q := make([]byte, binary.BigEndian.Uint16(head[:]))
				if _, err := io.ReadFull(c, q); err != nil {
					return
				}
				out := n.ask(q, true, who)
				if out == nil {
					return
				}
				if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(out))), out...)); err != nil {
					return
				}
			}
		}()
	}
}

// ask passes one question to the app and waits for the answer.
func (n *naming) ask(q []byte, tcp bool, origin origin) []byte {
	var p dnsmessage.Parser
	if head, err := p.Start(q); err != nil || head.Response {
		return nil
	}
	first, err := p.Question()
	if err != nil {
		return nil
	}
	who, ok := origin(first.Name.String())
	if !ok {
		// It may be of a program with a rule. Windows asks again.
		n.known(false)
		return nil
	}
	n.known(true)
	x := pendingName{time.Now(), make(chan []byte, 1)}
	n.mu.Lock()
	n.next++
	id := n.next
	n.pending[id] = x
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.pending, id)
		n.mu.Unlock()
	}()
	m := askingMessage{Asking: Asking{ID: id, Query: q, TCP: tcp}}
	for _, w := range who {
		// Each once, where it has asked last.
		m.Who = append(slices.DeleteFunc(m.Who, func(p string) bool { return p == w.Path }), w.Path)
	}
	b := m.pack()
	if b == nil {
		return nil
	}
	n.send(b)
	select {
	case out := <-x.to:
		return out
	case <-time.After(justNow):
		return nil
	}
}

// answer takes one from the app.
func (n *naming) answer(b []byte) {
	var m askingMessage
	if json.Unmarshal(b, &m) != nil {
		return
	}
	n.mu.Lock()
	n.heard = time.Now()
	p, ok := n.pending[m.ID]
	n.mu.Unlock()
	if ok {
		select {
		case p.to <- m.Answer:
		default:
		}
	}
}

// Server is a name server and the adapter that it belongs to.
type Server struct {
	Index uint32
	Name  string // of the adapter
	Addrs []netip.Addr
}

// ServersInOrder are the name servers of all adapters in the order in which
// Windows prefers them.
func ServersInOrder() []Server {
	list, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, winipcfg.GAAFlagIncludeGateways)
	if err != nil {
		return nil
	}
	type entry struct {
		Server
		metric uint32
	}
	var all []entry
	for _, a := range list {
		if a.OperStatus != winipcfg.IfOperStatusUp || Ours(a.FriendlyName()) {
			continue
		}
		e := entry{Server{Index: a.IfIndex, Name: a.FriendlyName()}, a.Ipv4Metric}
		if e.Index == 0 {
			e.Index, e.metric = a.IPv6IfIndex, a.Ipv6Metric
		}
		for d := a.FirstDNSServerAddress; d != nil; d = d.Next {
			ip, ok := netip.AddrFromSlice(d.Address.IP())
			if ip = ip.Unmap(); !ok || strings.HasPrefix(ip.String(), "fec0:") || slices.Contains(e.Addrs, ip) || ip.String() == namingAddr {
				continue
			}
			if ip.Is6() && ip.IsLinkLocalUnicast() {
				ip = ip.WithZone(strconv.Itoa(int(a.IPv6IfIndex)))
			}
			e.Addrs = append(e.Addrs, ip)
		}
		if len(e.Addrs) > 0 {
			all = append(all, e)
		}
	}
	slices.SortStableFunc(all, func(a, b entry) int { return int(a.metric) - int(b.metric) })
	var out []Server
	for _, e := range all {
		out = append(out, e.Server)
	}
	return out
}
