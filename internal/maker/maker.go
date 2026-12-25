// Package maker tells who made a network adapter, from the first digits of its
// hardware address. IEEE gives these numbers out. The list is made by gen
// from the one of Wireshark (GPL-2.0-or-later).
package maker

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/hex"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
)

//go:generate sh -c "curl -fsSL https://gitlab.com/wireshark/wireshark/-/raw/master/epan/manuf-data.c | go run ./gen > makers.gz"

//go:embed makers.gz
var packed []byte

// list has sorted lines such as "001BC5000\tConverging Systems".
var list = sync.OnceValue(func() []string {
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil
	}
	text, err := io.ReadAll(z)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(text)), "\n")
})

// Hidden reports whether a device made its address up. Phones and new versions
// of Windows do so in every Wi-Fi, so that nobody can follow them.
func Hidden(mac net.HardwareAddr) bool { return len(mac) == 6 && mac[0]&2 != 0 }

// Of returns the maker, or nothing if it is not known.
func Of(mac net.HardwareAddr) string {
	if len(mac) != 6 || Hidden(mac) || [6]byte(mac) == [6]byte{} {
		return ""
	}
	digits := strings.ToUpper(hex.EncodeToString(mac))
	for _, n := range []int{9, 7, 6} { // small makers share a longer number
		key := digits[:n] + "\t"
		i, _ := slices.BinarySearch(list(), key)
		if i < len(list()) {
			if name, ok := strings.CutPrefix(list()[i], key); ok {
				return name
			}
		}
	}
	return ""
}
