package steer

import (
	"encoding/binary"
	"errors"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/net/idna"
	"golang.org/x/sys/windows"
)

// Programs do not ask for names themselves: a service of Windows does it for all
// of them, so the question does not show whose it is. But the part of Windows that
// passes it to that service, inside each program, leaves a note in the event
// tracing of the system before it does so. Asked reads those notes.

var (
	advapi32        = windows.NewLazySystemDLL("advapi32.dll")
	startTrace      = advapi32.NewProc("StartTraceW")
	controlTrace    = advapi32.NewProc("ControlTraceW")
	enableTrace     = advapi32.NewProc("EnableTraceEx2")
	openTrace       = advapi32.NewProc("OpenTraceW")
	processTrace    = advapi32.NewProc("ProcessTrace")
	closeTrace      = advapi32.NewProc("CloseTrace")
	eventRegister   = advapi32.NewProc("EventRegister")
	eventUnregister = advapi32.NewProc("EventUnregister")
	eventWrite      = advapi32.NewProc("EventWrite")
	dnsClient       = windows.GUID{Data1: 0x1c95126e, Data2: 0x7eea, Data3: 0x49a9, Data4: [8]byte{0xa3, 0xfe, 0xa3, 0x78, 0xb0, 0x3d, 0xdb, 0x4d}}
	askedMarks      = windows.GUID{Data1: 0x6f1d4a52, Data2: 0x90c3, Data3: 0x4b7e, Data4: [8]byte{0xa1, 0x5c, 0x2e, 0x77, 0x0b, 0x93, 0xd9, 0x11}}
	askedSession    = windows.GUID{Data1: 0x6f1d4a52, Data2: 0x90c3, Data3: 0x4b7e, Data4: [8]byte{0xa1, 0x5c, 0x2e, 0x77, 0x0b, 0x93, 0xd9, 0x12}}
	askedCallbacks  sync.Map // context number to *Asked
)

const (
	askedName    = "Network_Mesh names"
	queryCalled  = 3006 // "DNS query is called for the name"
	askedKept    = 30 * time.Second
	askedMost    = 4096
	invalidTrace = ^uintptr(0)
	// To this program at once, one buffer for all processors, and the time to empty
	// it in milliseconds. Without the last two Windows holds notes back for half a
	// second and more.
	askedMode = 0x100 | 0x10000000 | 0x10
)

type traceProperties struct {
	size, provider uint32
	context        uint64
	stamp          int64
	guid           windows.GUID
	clock, flags   uint32

	bufferKB, minBuffers, maxBuffers, maxFile uint32
	mode, flush, enable                       uint32
	age                                       int32
	buffers, free, lost, written              uint32
	lostBuffers, lostReal                     uint32
	thread                                    uintptr
	fileOffset, nameOffset                    uint32
	name                                      [128]uint16
}

type traceLogfile struct {
	file, session *uint16
	time          int64
	read, mode    uint32
	event         [88]byte
	header        [280]byte
	buffer        uintptr
	size, filled  uint32
	lost, _       uint32
	record        uintptr
	kernel, _     uint32
	context       uintptr
}

type eventRecord struct {
	size, kind, flags, property uint16
	thread, process             uint32
	stamp                       int64
	provider                    windows.GUID
	id                          uint16
	version, channel            uint8
	level, opcode               uint8
	task                        uint16
	keyword                     uint64
	times                       uint64
	activity                    windows.GUID
	cpu                         uint32
	extended, length            uint16
	extra                       uintptr
	data                        unsafe.Pointer
	context                     uintptr
}

// Question is what a program has asked for.
type Question struct {
	Name string // as Plain writes it
	PID  uint32
	Path string // of the program, as Path gives it
	At   time.Time
}

// Asked knows who has asked for names lately.
type Asked struct {
	session, trace uintptr
	marks          uint64
	gone           chan struct{}

	flushing sync.Mutex
	sent     uint32

	mu   sync.Mutex
	seen uint32 // the last mark
	turn chan struct{}
	list []Question
}

func properties() *traceProperties {
	p := &traceProperties{guid: askedSession, clock: 1, flags: 0x20000, bufferKB: 16, minBuffers: 8, maxBuffers: 64, mode: askedMode, flush: 1}
	p.size = uint32(unsafe.Sizeof(*p))
	p.nameOffset = uint32(unsafe.Offsetof(p.name))
	return p
}

func failed(r uintptr) error {
	if r == 0 {
		return nil
	}
	return windows.Errno(r)
}

var askedCallback = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(r *eventRecord) uintptr {
		if a, ok := askedCallbacks.Load(r.context); ok {
			a.(*Asked).event(r)
		}
		return 0
	})
})

// Ask starts to read. Only administrators and the system may.
func Ask() (a *Asked, err error) {
	name, _ := windows.UTF16PtrFromString(askedName)
	controlTrace.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(properties())), 1) // left behind by a crash
	a = &Asked{gone: make(chan struct{}), turn: make(chan struct{})}
	if err := failed(first(startTrace.Call(uintptr(unsafe.Pointer(&a.session)), uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(properties()))))); err != nil {
		return nil, err
	}
	if err := failed(first(eventRegister.Call(uintptr(unsafe.Pointer(&askedMarks)), 0, 0, uintptr(unsafe.Pointer(&a.marks))))); err != nil {
		a.stop()
		return nil, err
	}
	// Only this one event, or browsers would write thousands.
	ids := struct {
		in, _ uint8
		count uint16
		id    [1]uint16
	}{1, 0, 1, [1]uint16{queryCalled}}
	filter := struct {
		data       uint64
		size, kind uint32
	}{uint64(uintptr(unsafe.Pointer(&ids))), uint32(unsafe.Sizeof(ids)), 0x80000200}
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&ids)
	pin.Pin(&filter)
	params := struct {
		version, property, control uint32
		source                     windows.GUID
		filter                     unsafe.Pointer
		count                      uint32
	}{version: 2, filter: unsafe.Pointer(&filter), count: 1}
	for _, g := range []*windows.GUID{&askedMarks, &dnsClient} {
		p := uintptr(unsafe.Pointer(&params))
		if g == &askedMarks {
			p = 0
		}
		if err := failed(first(enableTrace.Call(a.session, uintptr(unsafe.Pointer(g)), 1, 5, 0, 0, 0, p))); err != nil {
			a.stop()
			return nil, err
		}
	}
	runtime.KeepAlive(&ids)
	key := a.session
	askedCallbacks.Store(key, a)
	l := &traceLogfile{session: name, mode: 0x100 | 0x10000000, record: askedCallback(), context: key}
	a.trace, _, err = openTrace.Call(uintptr(unsafe.Pointer(l)))
	if a.trace == invalidTrace {
		askedCallbacks.Delete(key)
		a.stop()
		return nil, err
	}
	go func() {
		runtime.LockOSThread()
		h := a.trace
		processTrace.Call(uintptr(unsafe.Pointer(&h)), 1, 0, 0)
		askedCallbacks.Delete(key)
		close(a.gone)
	}()
	if !a.catchUp(5 * time.Second) {
		a.Close()
		return nil, errors.New("Windows does not tell who asks for names")
	}
	return a, nil
}

func first(r, _ uintptr, _ error) uintptr { return r }

func (a *Asked) stop() {
	if a.marks != 0 {
		eventUnregister.Call(uintptr(a.marks))
	}
	controlTrace.Call(a.session, 0, uintptr(unsafe.Pointer(properties())), 1)
}

// Close ends the reading.
func (a *Asked) Close() {
	a.stop()
	closeTrace.Call(a.trace)
	<-a.gone
}

// Done is closed when Windows has ended it, for whatever reason.
func (a *Asked) Done() <-chan struct{} { return a.gone }

func (a *Asked) event(r *eventRecord) {
	b := unsafe.Slice((*byte)(r.data), int(r.length))
	switch {
	case r.provider == askedMarks && r.process == windows.GetCurrentProcessId() && len(b) >= 4: // others could write one too
		a.mu.Lock()
		if n := binary.NativeEndian.Uint32(b); int32(n-a.seen) > 0 {
			a.seen = n
			close(a.turn)
			a.turn = make(chan struct{})
		}
		a.mu.Unlock()
	case r.provider == dnsClient && r.id == queryCalled:
		var u []uint16
		for i := 0; i+1 < len(b); i += 2 {
			c := binary.LittleEndian.Uint16(b[i:])
			if c == 0 {
				break
			}
			u = append(u, c)
		}
		q := Question{Name: Plain(string(utf16.Decode(u))), PID: r.process, Path: Path(r.process), At: time.Now()}
		a.mu.Lock()
		old := 0
		for old < len(a.list) && (time.Since(a.list[old].At) > askedKept || len(a.list)-old >= askedMost) {
			old++
		}
		a.list = append(a.list[old:], q)
		a.mu.Unlock()
	}
}

// catchUp waits until everything is read that was noted before the call.
func (a *Asked) catchUp(wait time.Duration) bool {
	a.flushing.Lock()
	a.sent++
	n := a.sent
	d := struct {
		data     uint64
		size, no uint32
	}{uint64(uintptr(unsafe.Pointer(&n))), 4, 0}
	var pin runtime.Pinner
	pin.Pin(&n)
	about := struct {
		id                              uint16
		version, channel, level, opcode uint8
		task                            uint16
		keyword                         uint64
	}{id: 1, level: 4}
	eventWrite.Call(uintptr(a.marks), uintptr(unsafe.Pointer(&about)), 1, uintptr(unsafe.Pointer(&d)))
	pin.Unpin()
	controlTrace.Call(a.session, 0, uintptr(unsafe.Pointer(properties())), 3)
	a.flushing.Unlock()
	end := time.NewTimer(wait)
	defer end.Stop()
	for {
		a.mu.Lock()
		there, turn := int32(a.seen-n) >= 0, a.turn
		a.mu.Unlock()
		if there {
			return true
		}
		select {
		case <-turn:
		case <-a.gone:
			return false
		case <-end.C:
			return false
		}
	}
}

// Who lists the questions for a name until now and not older than since, the
// newest last. It is false if Windows did not tell in time.
func (a *Asked) Who(name string, since, wait time.Duration) (out []Question, ok bool) {
	ok = a.catchUp(wait)
	name = Plain(name)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, q := range a.list {
		// Windows may add the domain of the computer to what a program has asked for.
		if time.Since(q.At) < since && q.Name != "" && (q.Name == name || strings.HasPrefix(name, q.Name+".")) {
			out = append(out, q)
		}
	}
	return out, ok
}

// Plain writes a name in the one way in which names are compared here.
func Plain(name string) string {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if s, err := idna.Punycode.ToASCII(name); err == nil {
		return s
	}
	return name
}
