//go:build zerotier && cgo

package zt

/*
#cgo LDFLAGS: -lztcore
#include <stdbool.h>
#include <stdint.h>
#include <sys/socket.h>
#include <netinet/in.h>
#include <ZeroTierOne.h>

int nmNew(void **node, uintptr_t handle, int64_t now);
int nmPacket(ZT_Node *node, int64_t now, int64_t sock, const struct sockaddr_storage *from, const void *b, unsigned int n, int64_t *next);
int nmFrame(ZT_Node *node, int64_t now, uint64_t nwid, uint64_t src, uint64_t dst, unsigned int type, const void *b, unsigned int n, int64_t *next);
int nmTasks(ZT_Node *node, int64_t now, int64_t *next);
*/
import "C"

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime/cgo"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// Supported reports whether this build can do ZeroTier.
const Supported = true

// Node is this device in the ZeroTier world. It can be in many networks.
type Node struct {
	dir    string
	listen int
	last   [2]int // the ports of the last sockets
	logf   func(string, ...any)
	node   unsafe.Pointer
	handle cgo.Handle
	next   atomic.Int64 // when the background tasks are due, in milliseconds
	wake   chan struct{}
	quit   chan struct{}
	wg     sync.WaitGroup
	mu     sync.RWMutex // held for reading in every call into the node
	closed bool
	online atomic.Bool
	socks  [2]atomic.Pointer[net.UDPConn] // IPv4 and IPv6
	netMu  sync.Mutex
	nets   map[uint64]Port
	secret Secret
}

// Secret keeps the private identity of the node, which would otherwise be in a
// plain file.
type Secret interface {
	Get() ([]byte, bool)
	Put([]byte)
}

func now() C.int64_t { return C.int64_t(time.Now().UnixMilli()) }

// New starts a node that keeps its identity in dir.
func New(dir string, secret Secret, logf func(string, ...any)) (*Node, error) {
	return NewOn(dir, 0, secret, logf)
}

// NewOn is New with a fixed UDP port, which root servers need.
func NewOn(dir string, port uint16, secret Secret, logf func(string, ...any)) (*Node, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	n := &Node{dir: dir, listen: int(port), logf: logf, secret: secret, wake: make(chan struct{}, 1), quit: make(chan struct{}), nets: map[uint64]Port{}}
	if err := n.bind(); err != nil {
		return nil, err
	}
	n.handle = cgo.NewHandle(n)
	if code := C.nmNew(&n.node, C.uintptr_t(n.handle), now()); code != 0 {
		n.handle.Delete()
		n.unbind()
		return nil, fmt.Errorf("ZeroTier does not start: %d", code)
	}
	n.wg.Go(n.loop)
	return n, nil
}

func (n *Node) bind() error {
	ok := false
	for i, network := range []string{"udp4", "udp6"} {
		// The same port again: others keep sending to the last one they know, for
		// up to 20 seconds.
		c, err := net.ListenUDP(network, &net.UDPAddr{Port: cmp.Or(n.listen, n.last[i])})
		if err != nil && n.listen == 0 {
			c, err = net.ListenUDP(network, nil)
		}
		if err != nil {
			continue
		}
		c.SetReadBuffer(1 << 20)
		c.SetWriteBuffer(1 << 20)
		ok = true
		n.last[i] = c.LocalAddr().(*net.UDPAddr).Port
		n.socks[i].Store(c)
		n.wg.Go(func() { n.receive(c, i) })
	}
	if !ok {
		return errors.New("no UDP socket")
	}
	return nil
}

func (n *Node) unbind() {
	for i := range n.socks {
		if c := n.socks[i].Swap(nil); c != nil {
			c.Close()
		}
	}
}

// Moved takes new sockets after a change of the phone's connection. local are
// its addresses now, which devices in the same Wi-Fi can use directly.
func (n *Node) Moved(local []netip.Addr) {
	n.call(func() {
		n.unbind()
		if err := n.bind(); err != nil {
			n.logf("%v", err)
		}
		C.ZT_Node_clearLocalInterfaceAddresses(n.node)
		for _, ip := range local {
			i := 0
			if ip.Is6() {
				i = 1
			}
			if c := n.socks[i].Load(); c != nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
				ss := toC(netip.AddrPortFrom(ip, uint16(c.LocalAddr().(*net.UDPAddr).Port)))
				C.ZT_Node_addLocalInterfaceAddress(n.node, &ss)
			}
		}
	})
}

// call runs f unless the node is gone. Calls run side by side: the node has its
// own locks.
func (n *Node) call(f func()) bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.closed {
		return false
	}
	f()
	return true
}

func (n *Node) due(next C.int64_t) {
	n.next.Store(int64(next))
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

func (n *Node) loop() {
	for {
		var next C.int64_t
		if !n.call(func() { C.nmTasks(n.node, now(), &next) }) {
			return
		}
		n.next.Store(int64(next))
		for {
			wait := time.Until(time.UnixMilli(n.next.Load()))
			if wait = min(max(wait, 20*time.Millisecond), time.Minute); wait <= 20*time.Millisecond {
				time.Sleep(wait)
				break
			}
			t := time.NewTimer(wait)
			select {
			case <-n.quit:
				t.Stop()
				return
			case <-n.wake: // the time may have changed
				t.Stop()
				continue
			case <-t.C:
			}
			break
		}
	}
}

func (n *Node) receive(c *net.UDPConn, i int) {
	b := make([]byte, 16384)
	for {
		k, from, err := c.ReadFromUDPAddrPort(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(10 * time.Millisecond) // for example, no way to the last address
			continue
		}
		if k == 0 {
			continue
		}
		ss := toC(netip.AddrPortFrom(from.Addr().Unmap(), from.Port()))
		next := C.int64_t(n.next.Load())
		if !n.call(func() {
			C.nmPacket(n.node, now(), C.int64_t(i+1), &ss, unsafe.Pointer(&b[0]), C.uint(k), &next)
		}) {
			return
		}
		if int64(next) != n.next.Load() {
			n.due(next)
		}
	}
}

// Join enters a network. The port hears about it until Leave.
func (n *Node) Join(id uint64, p Port) error {
	n.netMu.Lock()
	n.nets[id] = p
	n.netMu.Unlock()
	code := C.enum_ZT_ResultCode(0)
	if !n.call(func() { code = C.ZT_Node_join(n.node, C.uint64_t(id), nil, nil) }) {
		return net.ErrClosed
	}
	if code != 0 {
		return fmt.Errorf("ZeroTier: %d", code)
	}
	return nil
}

// Leave leaves a network.
func (n *Node) Leave(id uint64) {
	n.netMu.Lock()
	delete(n.nets, id)
	n.netMu.Unlock()
	n.call(func() { C.ZT_Node_leave(n.node, C.uint64_t(id), nil, nil) })
}

// Subscribe asks for the frames of a multicast group.
func (n *Node) Subscribe(id, group uint64, adi uint32) {
	n.call(func() {
		C.ZT_Node_multicastSubscribe(n.node, nil, C.uint64_t(id), C.uint64_t(group), C.ulong(adi))
	})
}

// Send puts a frame into a network.
func (n *Node) Send(id, src, dst uint64, kind uint16, data []byte) {
	if len(data) == 0 {
		return
	}
	next := C.int64_t(n.next.Load())
	n.call(func() {
		C.nmFrame(n.node, now(), C.uint64_t(id), C.uint64_t(src), C.uint64_t(dst), C.uint(kind), unsafe.Pointer(&data[0]), C.uint(len(data)), &next)
	})
	if int64(next) != n.next.Load() {
		n.due(next)
	}
}

// Address is how the phone is called in ZeroTier.
func (n *Node) Address() (s string) {
	n.call(func() { s = fmt.Sprintf("%010x", uint64(C.ZT_Node_address(n.node))) })
	return s
}

// Online reports whether the node reaches the ZeroTier world.
func (n *Node) Online() bool { return n.online.Load() }

// Close stops the node. No port hears anything after it.
func (n *Node) Close() {
	n.netMu.Lock()
	clear(n.nets)
	n.netMu.Unlock()
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return
	}
	n.closed = true
	close(n.quit)
	n.mu.Unlock()
	n.unbind()
	n.wg.Wait()
	C.ZT_Node_delete(n.node)
	n.handle.Delete()
}

func toC(a netip.AddrPort) (ss C.struct_sockaddr_storage) {
	b := (*[128]byte)(unsafe.Pointer(&ss))
	if a.Addr().Is4() {
		binary.NativeEndian.PutUint16(b[:], uint16(C.AF_INET))
		binary.BigEndian.PutUint16(b[2:], a.Port())
		ip := a.Addr().As4()
		copy(b[4:], ip[:])
		return ss
	}
	binary.NativeEndian.PutUint16(b[:], uint16(C.AF_INET6))
	binary.BigEndian.PutUint16(b[2:], a.Port())
	ip := a.Addr().As16()
	copy(b[8:], ip[:])
	return ss
}

func fromC(ss *C.struct_sockaddr_storage) netip.AddrPort {
	b := (*[128]byte)(unsafe.Pointer(ss))
	port := binary.BigEndian.Uint16(b[2:])
	switch binary.NativeEndian.Uint16(b[:]) {
	case uint16(C.AF_INET):
		return netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[4:8])), port)
	case uint16(C.AF_INET6):
		return netip.AddrPortFrom(netip.AddrFrom16([16]byte(b[8:24])), port)
	}
	return netip.AddrPort{}
}

func (n *Node) port(id uint64) (Port, bool) {
	n.netMu.Lock()
	defer n.netMu.Unlock()
	p, ok := n.nets[id]
	return p, ok
}

// file is where a piece of the node's state is, or empty if it is not kept.
func (n *Node) file(kind C.enum_ZT_StateObjectType, id *C.uint64_t) string {
	switch kind {
	case C.ZT_STATE_OBJECT_IDENTITY_PUBLIC:
		return filepath.Join(n.dir, "identity.public")
	case C.ZT_STATE_OBJECT_IDENTITY_SECRET:
		return filepath.Join(n.dir, "identity.secret")
	case C.ZT_STATE_OBJECT_PLANET:
		return filepath.Join(n.dir, "planet")
	case C.ZT_STATE_OBJECT_PEER:
		return filepath.Join(n.dir, "peers.d", fmt.Sprintf("%010x.peer", uint64(*id)))
	case C.ZT_STATE_OBJECT_NETWORK_CONFIG:
		return filepath.Join(n.dir, "networks.d", fmt.Sprintf("%016x.conf", uint64(*id)))
	}
	return ""
}

//export nmGoPut
func nmGoPut(h C.uintptr_t, kind C.enum_ZT_StateObjectType, id *C.uint64_t, data unsafe.Pointer, size C.int) {
	n := cgo.Handle(h).Value().(*Node)
	path := n.file(kind, id)
	if path == "" {
		return
	}
	if n.secret != nil && kind == C.ZT_STATE_OBJECT_IDENTITY_SECRET {
		if size > 0 {
			n.secret.Put(C.GoBytes(data, size))
		}
		return
	}
	if size < 0 {
		os.Remove(path)
		return
	}
	os.MkdirAll(filepath.Dir(path), 0o700)
	tmp := path + ".tmp"
	if os.WriteFile(tmp, C.GoBytes(data, size), 0o600) == nil {
		os.Rename(tmp, path)
	}
}

//export nmGoGet
func nmGoGet(h C.uintptr_t, kind C.enum_ZT_StateObjectType, id *C.uint64_t, data unsafe.Pointer, size C.uint) C.int {
	n := cgo.Handle(h).Value().(*Node)
	path := n.file(kind, id)
	if path == "" {
		return -1
	}
	var b []byte
	var err error
	if n.secret != nil && kind == C.ZT_STATE_OBJECT_IDENTITY_SECRET {
		var ok bool
		if b, ok = n.secret.Get(); !ok {
			return -1
		}
	} else {
		b, err = os.ReadFile(path)
	}
	if err != nil || len(b) > int(size) {
		return -1
	}
	return C.int(copy(unsafe.Slice((*byte)(data), int(size)), b))
}

//export nmGoSend
func nmGoSend(h C.uintptr_t, sock C.int64_t, to *C.struct_sockaddr_storage, data unsafe.Pointer, size C.uint) C.int {
	n := cgo.Handle(h).Value().(*Node)
	a := fromC(to)
	i := 0
	if a.Addr().Is6() {
		i = 1
	}
	c := n.socks[i].Load()
	if c == nil || !a.IsValid() || sock > 0 && int(sock) != i+1 {
		return -1
	}
	if _, err := c.WriteToUDPAddrPort(unsafe.Slice((*byte)(data), int(size)), a); err != nil {
		return -1
	}
	return 0
}

//export nmGoFrame
func nmGoFrame(h C.uintptr_t, id, src, dst C.uint64_t, kind C.uint, data unsafe.Pointer, size C.uint) {
	n := cgo.Handle(h).Value().(*Node)
	if p, ok := n.port(uint64(id)); ok {
		p.Frame(uint64(src), uint64(dst), uint16(kind), C.GoBytes(data, C.int(size)))
	}
}

var statuses = map[C.enum_ZT_VirtualNetworkStatus]string{
	C.ZT_NETWORK_STATUS_REQUESTING_CONFIGURATION: "requesting", C.ZT_NETWORK_STATUS_OK: "ok",
	C.ZT_NETWORK_STATUS_ACCESS_DENIED: "denied", C.ZT_NETWORK_STATUS_NOT_FOUND: "notfound",
	C.ZT_NETWORK_STATUS_CLIENT_TOO_OLD: "old", C.ZT_NETWORK_STATUS_AUTHENTICATION_REQUIRED: "sso",
}

//export nmGoConfig
func nmGoConfig(h C.uintptr_t, id C.uint64_t, op C.enum_ZT_VirtualNetworkConfigOperation, c *C.ZT_VirtualNetworkConfig) {
	n := cgo.Handle(h).Value().(*Node)
	p, ok := n.port(uint64(id))
	if !ok || c == nil || op != C.ZT_VIRTUAL_NETWORK_CONFIG_OPERATION_UP && op != C.ZT_VIRTUAL_NETWORK_CONFIG_OPERATION_CONFIG_UPDATE {
		return
	}
	out := Config{Status: statuses[c.status], Name: C.GoString(&c.name[0]), MAC: uint64(c.mac), MTU: int(c.mtu), Domain: C.GoString(&c.dns.domain[0])}
	if out.Status == "" {
		out.Status = "error"
	}
	for i := range min(int(c.assignedAddressCount), len(c.assignedAddresses)) {
		if a := fromC(&c.assignedAddresses[i]); a.IsValid() { // the port is the length of the prefix
			out.Addrs = append(out.Addrs, netip.PrefixFrom(a.Addr(), int(a.Port())))
		}
	}
	for i := range min(int(c.routeCount), len(c.routes)) {
		if a := fromC(&c.routes[i].target); a.IsValid() {
			out.Routes = append(out.Routes, Route{netip.PrefixFrom(a.Addr(), int(a.Port())), fromC(&c.routes[i].via).Addr()})
		}
	}
	for i := range c.dns.server_addr {
		if a := fromC(&c.dns.server_addr[i]); a.IsValid() && !a.Addr().IsUnspecified() {
			out.DNS = append(out.DNS, a.Addr())
		}
	}
	p.Config(out)
}

//export nmGoEvent
func nmGoEvent(h C.uintptr_t, event C.enum_ZT_Event) {
	n := cgo.Handle(h).Value().(*Node)
	switch event {
	case C.ZT_EVENT_ONLINE:
		n.online.Store(true)
		n.logf("ZeroTier is online")
	case C.ZT_EVENT_OFFLINE, C.ZT_EVENT_DOWN:
		n.online.Store(false)
	case C.ZT_EVENT_FATAL_ERROR_IDENTITY_COLLISION:
		n.logf("another device has the same ZeroTier identity")
	}
}
