package vpn

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// fakeService answers with the states of one start after another.
type fakeService struct {
	starts [][]svc.Status
	n      int
}

func (f *fakeService) Start(...string) error { f.n++; return nil }

func (f *fakeService) Query() (svc.Status, error) {
	s := f.starts[min(f.n, len(f.starts))-1]
	if len(s) > 1 {
		f.starts[min(f.n, len(f.starts))-1] = s[1:]
	}
	return s[0], nil
}

func TestBegin(t *testing.T) {
	up := svc.Status{State: svc.Running}
	ending := svc.Status{State: svc.StopPending}
	ended := func(code windows.Errno) svc.Status {
		return svc.Status{State: svc.Stopped, Win32ExitCode: uint32(code)}
	}
	for _, c := range []struct {
		name   string
		starts [][]svc.Status
		want   error
		n      int
	}{
		{"stays", [][]svc.Status{{{State: svc.StartPending}, up}}, nil, 1},
		{"falls right after it was up", [][]svc.Status{{up, ending, ended(windows.ERROR_OBJECT_ALREADY_EXISTS)}, {up}}, nil, 2},
		{"gets an adapter without routes", [][]svc.Status{{{State: svc.StartPending}, ended(windows.ERROR_NOT_FOUND)}, {up}}, nil, 2},
		{"does not start twice", [][]svc.Status{{{State: svc.StartPending}, ended(windows.ERROR_BAD_LENGTH)}, {ended(windows.ERROR_FILE_NOT_FOUND)}, {up}}, nil, 3},
		{"falls for another reason", [][]svc.Status{{up, ended(windows.ERROR_ACCESS_DENIED)}, {up}}, windows.ERROR_ACCESS_DENIED, 1},
	} {
		f := &fakeService{starts: c.starts}
		if err := begin(f); !errors.Is(err, c.want) || f.n != c.n {
			t.Errorf("%s: %v after %d starts, want %v after %d", c.name, err, f.n, c.want, c.n)
		}
	}
}

func TestOfTunnel(t *testing.T) {
	for adapter, want := range map[string]bool{"home": true, "Home": true, "home 2": true, "home 2 3": false, "home2": false, "my home": false, "hxme": false} {
		if got := ofTunnel(adapter, "home"); got != want {
			t.Errorf("%s: %v", adapter, got)
		}
	}
}
