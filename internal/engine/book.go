package engine

import (
	"encoding/json"
	"hash/fnv"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// poolNets are candidates for the addresses of the book. The first two are
// reserved for tests of network devices, so nobody on the internet or in an
// office has them. Tailscale's own 100.64.0.0/10 would not do: every tailnet
// uses it, and so does the official client on this computer.
var poolNets = []string{"198.18.0.0/16", "198.19.0.0/16", "10.214.0.0/16", "10.87.0.0/16", "172.29.0.0/16"}

// target is what an address of the book stands for.
type target struct {
	Net  string `json:"net,omitempty"`  // profile ID; empty for a site, which knows its network itself
	Node string `json:"node,omitempty"` // stable ID of a device
	Host string `json:"host,omitempty"` // any other name in the network, or a site
	// Reserve is the ID of a reserve, for its own name.
	Reserve string `json:"reserve,omitempty"`
}

type entry struct {
	target
	IP   netip.Addr `json:"ip"`
	Used time.Time  `json:"used"`
}

// maxHosts bounds the names that programs may ask for. Devices always get an
// address.
const maxHosts = 8192

// book gives every device an address that no other device of any network has.
// The address comes from a hash of what it stands for, and the next free one
// follows if two hashes meet. The file keeps it the same from then on. A nil
// book is empty.
type book struct {
	net  netip.Prefix
	path string

	mu     sync.Mutex
	byIP   map[netip.Addr]*entry
	byWhat map[target]*entry
	hosts  int
	dirty  bool
}

func openBook(dir string, net netip.Prefix) *book {
	b := &book{net: net.Masked(), path: filepath.Join(dir, "addresses.json"), byIP: map[netip.Addr]*entry{}, byWhat: map[target]*entry{}}
	var saved []*entry
	if text, err := os.ReadFile(b.path); err == nil {
		json.Unmarshal(text, &saved)
	}
	for _, e := range saved {
		if e != nil && b.usable(e.IP) && b.byIP[e.IP] == nil && b.byWhat[e.target] == nil {
			b.put(e)
		}
	}
	return b
}

func (b *book) put(e *entry) {
	b.byIP[e.IP], b.byWhat[e.target] = e, e
	if e.Node == "" {
		b.hosts++
	}
}

func (b *book) drop(e *entry) {
	delete(b.byIP, e.IP)
	delete(b.byWhat, e.target)
	if e.Node == "" {
		b.hosts--
	}
	b.dirty = true
}

// usable leaves out addresses that look like a network or a broadcast.
func (b *book) usable(ip netip.Addr) bool {
	return ip.Is4() && b.net.Contains(ip) && ip.As4()[3] != 0 && ip.As4()[3] != 255
}

func (b *book) nth(n uint32) netip.Addr {
	a := b.net.Addr().As4()
	n += uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])
	return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
}

// address returns the address of t and assigns one first if needed. It is
// invalid only if the whole network is used up.
func (b *book) address(t target) netip.Addr {
	if b == nil {
		return netip.Addr{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := b.byWhat[t]; e != nil {
		// Precise enough to tell what is old, without writing the file often.
		if time.Since(e.Used) > 24*time.Hour {
			e.Used, b.dirty = time.Now(), true
		}
		return e.IP
	}
	if t.Node == "" && b.hosts >= maxHosts {
		var oldest *entry
		for _, e := range b.byIP {
			if e.Node == "" && (oldest == nil || e.Used.Before(oldest.Used)) {
				oldest = e
			}
		}
		b.drop(oldest)
	}
	h := fnv.New32a()
	h.Write([]byte(t.Net + "\x00" + t.Node + "\x00" + t.Host + t.Reserve))
	size := uint32(1) << (32 - b.net.Bits())
	for i := range size {
		if ip := b.nth((h.Sum32()%size + i) % size); b.usable(ip) && b.byIP[ip] == nil {
			b.put(&entry{t, ip, time.Now()})
			b.dirty = true
			return ip
		}
	}
	return netip.Addr{}
}

// find returns the address of t if it has one.
func (b *book) find(t target) (netip.Addr, bool) {
	if b == nil {
		return netip.Addr{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.byWhat[t]
	if e == nil {
		return netip.Addr{}, false
	}
	return e.IP, true
}

// lookup returns what ip stands for.
func (b *book) lookup(ip netip.Addr) (target, bool) {
	if b == nil {
		return target{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.byIP[ip]
	if e == nil {
		return target{}, false
	}
	return e.target, true
}

// tidy forgets networks that are gone, and names that nobody has asked for in
// a month.
func (b *book) tidy(networks []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.byIP {
		if e.Net != "" && !slices.Contains(networks, e.Net) || e.Node == "" && time.Since(e.Used) > 30*24*time.Hour {
			b.drop(e)
		}
	}
}

// save writes the file if something has changed.
func (b *book) save() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.dirty {
		return
	}
	list := make([]*entry, 0, len(b.byIP))
	for _, e := range b.byIP {
		list = append(list, e)
	}
	slices.SortFunc(list, func(x, y *entry) int { return x.IP.Compare(y.IP) })
	text, err := json.Marshal(list)
	if err != nil {
		return
	}
	tmp := b.path + ".tmp"
	if os.WriteFile(tmp, text, 0o600) == nil && os.Rename(tmp, b.path) == nil {
		b.dirty = false
	}
}
