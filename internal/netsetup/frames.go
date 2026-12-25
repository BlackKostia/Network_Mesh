package netsetup

import (
	"bufio"
	"encoding/binary"
	"io"
	"sync"
)

// frames carries packets over a stream: two bytes of length, then the packet.
type frames struct {
	io.Closer
	r *bufio.Reader

	mu sync.Mutex
	w  io.Writer
	b  []byte
}

func newFrames(c io.ReadWriteCloser) *frames {
	return &frames{Closer: c, r: bufio.NewReaderSize(c, 1<<17), w: c}
}

// Read reads one packet. What does not fit into p is lost.
func (f *frames) Read(p []byte) (int, error) {
	var head [2]byte
	if _, err := io.ReadFull(f.r, head[:]); err != nil {
		return 0, err
	}
	size := int(binary.BigEndian.Uint16(head[:]))
	n, err := io.ReadFull(f.r, p[:min(size, len(p))])
	if err == nil && n < size {
		_, err = f.r.Discard(size - n)
	}
	return n, err
}

// Write writes p as one packet.
func (f *frames) Write(p []byte) (int, error) {
	if len(p) > 0xffff {
		return 0, io.ErrShortWrite
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.b = append(binary.BigEndian.AppendUint16(f.b[:0], uint16(len(p))), p...)
	if _, err := f.w.Write(f.b); err != nil {
		return 0, err
	}
	return len(p), nil
}
