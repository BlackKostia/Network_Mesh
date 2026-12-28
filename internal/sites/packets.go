package sites

import (
	"encoding/binary"
	"net/netip"
	"time"
)

const (
	maxFlows = 4096
	flowTime = 15 * time.Second
)

// Tap reads names from copies of the packets that devices send.
type Tap struct {
	flows map[flowKey]*tapFlow
}

type flowKey struct {
	udp      bool
	src, dst netip.AddrPort
}

type tapFlow struct {
	hello Hello
	next  uint32
	begun bool
	done  bool
	at    time.Time
}

// Packet takes one packet of IPv4, and returns the site that it names.
func (t *Tap) Packet(b []byte, now time.Time) string {
	if len(b) < 20 || b[0]>>4 != 4 {
		return ""
	}
	head, size := int(b[0]&15)*4, int(binary.BigEndian.Uint16(b[2:]))
	if size == 0 || size > len(b) { // the card joins packets, or it is cut off
		size = len(b)
	}
	if head < 20 || size < head+8 || binary.BigEndian.Uint16(b[6:])&0x3fff != 0 {
		return ""
	}
	src, _ := netip.AddrFromSlice(b[12:16])
	dst, _ := netip.AddrFromSlice(b[16:20])
	p := b[head:size]
	k := flowKey{b[9] == 17, netip.AddrPortFrom(src, binary.BigEndian.Uint16(p)), netip.AddrPortFrom(dst, binary.BigEndian.Uint16(p[2:]))}
	switch b[9] {
	case 17:
		if k.dst.Port() == 53 {
			return Question(p[8:])
		}
		if f := t.flow(k, now, len(p) > 8 && p[8]&0xc0 == 0xc0); f != nil {
			name, done := f.hello.QUIC(p[8:])
			f.end(done)
			return name
		}
	case 6:
		if len(p) < 20 || len(p) < int(p[12]>>4)*4 {
			return ""
		}
		data, seq := p[int(p[12]>>4)*4:], binary.BigEndian.Uint32(p[4:])
		if len(data) == 0 {
			return ""
		}
		f := t.flow(k, now, data[0] == 22)
		if f == nil || f.begun && f.next != seq { // sent again, or in another order
			return ""
		}
		f.begun, f.next = true, seq+uint32(len(data))
		name, done := f.hello.TCP(data)
		f.end(done)
		return name
	}
	return ""
}

func (f *tapFlow) end(done bool) {
	if done { // the rest is not looked at
		f.done, f.hello = true, Hello{}
	}
}

// flow returns nil for a connection that has been read. begins means that the
// packet can be the first one.
func (t *Tap) flow(k flowKey, now time.Time, begins bool) *tapFlow {
	f := t.flows[k]
	if f != nil && now.Sub(f.at) > flowTime && begins { // the same port once more
		f = nil
	}
	if f == nil {
		if !begins {
			return nil
		}
		if len(t.flows) >= maxFlows {
			for k, f := range t.flows {
				if now.Sub(f.at) > flowTime {
					delete(t.flows, k)
				}
			}
			if len(t.flows) >= maxFlows {
				clear(t.flows)
			}
		}
		if t.flows == nil {
			t.flows = map[flowKey]*tapFlow{}
		}
		f = &tapFlow{at: now}
		t.flows[k] = f
	}
	if f.done {
		return nil
	}
	return f
}
