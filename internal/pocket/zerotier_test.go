//go:build zerotier && cgo

package pocket

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"network-mesh/internal/zt"
)

// planet writes the list of ZeroTier's root servers, here with one of our own.
// The node takes the first planet that it finds as it is.
func planet(public string, at netip.AddrPort) []byte {
	id := strings.Split(strings.TrimSpace(public), ":")
	addr, _ := hex.DecodeString(id[0])
	pub, _ := hex.DecodeString(id[2])
	var b bytes.Buffer
	b.WriteByte(1) // a planet
	binary.Write(&b, binary.BigEndian, uint64(4242))
	binary.Write(&b, binary.BigEndian, uint64(1767225600000))
	b.Write(make([]byte, 64+96)) // the key for updates and the signature
	b.WriteByte(1)
	b.Write(addr)
	b.WriteByte(0)
	b.Write(pub)
	b.WriteByte(0) // no secret key
	b.WriteByte(1)
	b.WriteByte(4)
	ip := at.Addr().As4()
	b.Write(ip[:])
	binary.Write(&b, binary.BigEndian, at.Port())
	return b.Bytes()
}

// Two nodes find each other through a root server of their own and talk in a
// network that needs no controller.
func TestZeroTier(t *testing.T) {
	var self netip.Addr
	for _, p := range hostPrefixes(t) {
		if p.Addr().Is4() {
			self = p.Addr()
		}
	}
	if !self.IsValid() {
		t.Skip("no address but loopback, which ZeroTier does not use")
	}
	logf := func(string, ...any) {}
	rootDir, dir := t.TempDir(), t.TempDir()
	root, err := zt.New(rootDir, logf) // makes its identity
	if err != nil {
		t.Fatal(err)
	}
	address := root.Address()
	root.Close()
	public, err := os.ReadFile(filepath.Join(rootDir, "identity.public"))
	if err != nil {
		t.Fatal(err)
	}
	free, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(free.LocalAddr().(*net.UDPAddr).Port)
	free.Close()
	os.MkdirAll(filepath.Join(dir, "zerotier"), 0o700)
	for _, d := range []string{rootDir, filepath.Join(dir, "zerotier")} {
		if err := os.WriteFile(filepath.Join(d, "planet"), planet(string(public), netip.AddrPortFrom(self, port)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	network := "ff0a" + address + "01" // 10.0.0.0/8 with the root as its center
	hub := &ztHub{dir: rootDir}
	if hub.node, err = zt.NewOn(rootDir, port, logf); err != nil {
		t.Fatal(err)
	}
	hub.uses = 1
	far, err := startZeroTier(Net{NetworkID: network}, hub, func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { far.close(); hub.put() })
	eventually(t, "the other node", func() error {
		if len(far.ips()) == 0 {
			return fmt.Errorf("no address")
		}
		return nil
	})
	ip := ""
	for _, a := range far.ips() {
		if strings.HasPrefix(a, "10.") {
			ip = a
		}
	}
	host(t, far.u, ip, "zerotier", "")

	m := newManager(t, dir)
	apps := phoneApps(t, m)
	id := add(t, m, Net{Name: "Друзі", Kind: KindZeroTier, NetworkID: network})
	call(t, m, "saveDevice", Device{Name: "Сервер", Net: id, Host: ip})
	call(t, m, "power", map[string]any{"on": true})
	waitOn(t, m, id)
	expect(t, apps, "tcp", ip+":80", "zerotier hi")
	expect(t, apps, "udp", ip+":7", "zerotier hi")
	expect(t, apps, "tcp", waitName(t, apps, "server.druzi.tsm")+":80", "zerotier hi")
	call(t, m, "ping", map[string]any{"net": id, "host": ip})
	m.Moved()
	expect(t, apps, "tcp", ip+":80", "zerotier hi")
	for _, on := range []bool{false, true} { // the node starts again with the same identity
		call(t, m, "setNet", map[string]any{"id": id, "on": on})
	}
	waitOn(t, m, id)
	expect(t, apps, "tcp", ip+":80", "zerotier hi")
}
