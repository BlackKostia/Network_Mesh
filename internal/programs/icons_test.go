package programs

import (
	"encoding/binary"
	"testing"
)

func TestPngOf(t *testing.T) {
	entry := func(kind, data string) []byte {
		return append(binary.BigEndian.AppendUint32([]byte(kind), uint32(8+len(data))), data...)
	}
	file := []byte("icns\x00\x00\x00\x00")
	for _, e := range [][]byte{entry("ic09", "\x89PNG large"), entry("ic07", "\x89PNG good"), entry("ic12", "jpeg 2000"), entry("TOC ", "")} {
		file = append(file, e...)
	}
	if got := string(pngOf(file)); got != "\x89PNG good" {
		t.Errorf("got %q", got)
	}
	for n := range file { // a file that is cut off anywhere
		pngOf(file[:n])
	}
	if got := pngOf([]byte("icns\x00\x00\x00\x00ic07\xff\xff\xff\xff\x89PNG")); got != nil {
		t.Errorf("got %q", got)
	}
}
