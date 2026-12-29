package netsetup

import (
	"net/netip"
	"slices"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

const (
	sioRcvAll = 0x98000001
	// ipLevel is what the card gives to Windows, not what others send to each
	// other.
	ipLevel      = 3
	soRcvTimeout = 0x1006
	devicesEvery = 10 * time.Second // how often a device is told about
	lookFor      = 2 * time.Second  // how long it takes to see who is there,
	lookEvery    = 15 * time.Second // and how often, if no names are wanted
	copiesBuffer = 4 << 20
	copiedAtMost = 4096
)

// copier listens at the card of the home network while Windows passes on what
// devices send.
type copier struct {
	home *Home
	send func([]byte) // to the app

	mu    sync.Mutex
	names []netip.Addr // whose packets are copied
	quit  chan struct{}
}

// lead starts or stops that. It does not wait.
func (c *copier) lead(on bool, names []netip.Addr) {
	if c.home == nil {
		return
	}
	home := netip.MustParsePrefix(c.home.Prefix)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.names = wantedCopies(names, home)
	switch {
	case on && c.quit == nil:
		c.quit = make(chan struct{})
		go c.run(home, c.quit)
	case !on && c.quit != nil:
		close(c.quit)
		c.quit = nil
	}
}

func (c *copier) wanted() []netip.Addr {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.names
}

func (c *copier) run(home netip.Prefix, quit chan struct{}) {
	told := map[netip.Addr]time.Time{}
	for {
		wait := time.Second
		if self, ok := addressIn(c.home.Iface, home); ok {
			if s, err := listenAll(self); err == nil {
				c.listen(s, home, self, told, quit)
				windows.Closesocket(s)
				if len(c.wanted()) == 0 {
					wait = lookEvery
				}
			}
		}
		for end := time.Now().Add(wait); time.Now().Before(end); {
			select {
			case <-quit:
				return
			case <-time.After(time.Second):
			}
			if wait == lookEvery && len(c.wanted()) > 0 {
				break
			}
		}
	}
}

// listen returns when there is nothing more to hear for now.
func (c *copier) listen(s windows.Handle, home netip.Prefix, self netip.Addr, told map[netip.Addr]time.Time, quit chan struct{}) {
	buf := make([]byte, 0xffff)
	names, looked, began := c.wanted(), time.Now(), time.Now()
	for {
		n, _, err := windows.Recvfrom(s, buf, 0)
		now := time.Now()
		if now.Sub(looked) > 500*time.Millisecond || now.Before(looked) {
			select {
			case <-quit:
				return
			default:
			}
			if names, looked = c.wanted(), now; len(names) == 0 && now.Sub(began) > lookFor {
				return
			}
			if a, ok := addressIn(c.home.Iface, home); !ok || a != self {
				return
			}
		}
		if err != nil {
			if err == windows.WSAETIMEDOUT || err == windows.WSAEMSGSIZE {
				continue
			}
			return
		}
		src, answered, name := passing(buf[:n], home, self)
		if !src.IsValid() {
			continue
		}
		// Whether somebody answers is a message of its own, or it could come late.
		key := src
		if answered {
			key = netip.AddrFrom16(src.As16())
		}
		if t, ok := told[key]; !ok || now.Sub(t) > devicesEvery || now.Before(t) {
			if len(told) > 1024 {
				clear(told)
			}
			told[key] = now
			c.send(deviceMessage(src, answered))
		}
		if name && slices.Contains(names, src) {
			c.send(append([]byte{copyMark}, buf[:min(n, copiedAtMost)]...))
		}
	}
}

var sockets = sync.OnceValue(func() error {
	var d windows.WSAData
	return windows.WSAStartup(0x202, &d)
})

// listenAll hears what the card with this address gets for others too.
func listenAll(self netip.Addr) (windows.Handle, error) {
	if err := sockets(); err != nil {
		return 0, err
	}
	s, err := windows.Socket(windows.AF_INET, windows.SOCK_RAW, windows.IPPROTO_IP)
	if err != nil {
		return 0, err
	}
	windows.SetsockoptInt(s, windows.SOL_SOCKET, windows.SO_RCVBUF, copiesBuffer)
	err = windows.SetsockoptInt(s, windows.SOL_SOCKET, soRcvTimeout, 500)
	if err == nil {
		err = windows.Bind(s, &windows.SockaddrInet4{Addr: self.As4()})
	}
	if err == nil {
		how, n := uint32(ipLevel), uint32(0)
		err = windows.WSAIoctl(s, sioRcvAll, (*byte)(unsafe.Pointer(&how)), 4, nil, 0, &n, nil, 0)
	}
	if err != nil {
		windows.Closesocket(s)
		return 0, err
	}
	return s, nil
}

// addressIn is the address that an adapter has in a network.
func addressIn(name string, in netip.Prefix) (netip.Addr, bool) {
	luid, _, ok := adapter(name)
	if !ok {
		return netip.Addr{}, false
	}
	table, err := winipcfg.GetUnicastIPAddressTable(windows.AF_INET)
	if err != nil {
		return netip.Addr{}, false
	}
	for i := range table {
		if a := table[i].Address.Addr(); table[i].InterfaceLUID == luid && in.Contains(a) {
			return a, true
		}
	}
	return netip.Addr{}, false
}
