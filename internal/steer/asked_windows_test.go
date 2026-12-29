package steer

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestMarksOfOthers(t *testing.T) {
	a := &Asked{turn: make(chan struct{})}
	n := uint32(1 << 30)
	r := &eventRecord{provider: askedMarks, process: windows.GetCurrentProcessId() + 4, length: 4, data: unsafe.Pointer(&n)}
	if a.event(r); a.seen != 0 {
		t.Error("a mark of another program counts")
	}
	r.process = windows.GetCurrentProcessId()
	if a.event(r); a.seen != n {
		t.Error("a mark of this program does not count")
	}
}
