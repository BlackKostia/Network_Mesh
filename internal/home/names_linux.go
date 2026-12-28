package home

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"

	"network-mesh/internal/sites"
)

// The service reads the names of sites from copies of packets, so the packets
// themselves are never held up. Only the user who has turned that on may read
// the file with the names.
const (
	namesFile = runDir + "/names"
	readFile  = "/etc/network-mesh/home-names.json"
	namesSize = 512 << 10
	// aliveFile belongs to the user too, whose program touches it for as long as
	// the names are wanted and people in the network can see that.
	aliveFile = runDir + "/names-wanted"
	aliveTime = 20 * time.Second
)

// watched says whose sites are read.
type watched struct {
	Names []string `json:"names"`
	User  int      `json:"user"` // who may see them
}

func reading() (w watched) {
	b, err := os.ReadFile(readFile)
	if err != nil || json.Unmarshal(b, &w) != nil {
		return watched{}
	}
	return w
}

// names is the administrator's part of SetNames. The service looks at the file
// again and again.
func names(macs []string) error {
	if err := prepare(); err != nil {
		return err
	}
	defer os.Remove(namesFile) // the service does that too once it has stopped
	if len(macs) == 0 {
		if err := os.Remove(readFile); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if _, err := load(); err != nil {
		return err
	}
	var w watched
	for _, m := range macs {
		a, err := net.ParseMAC(m)
		if err != nil || len(a) != 6 {
			return errRequest
		}
		w.Names = append(w.Names, a.String())
	}
	var err error
	if w.User, err = strconv.Atoi(cmp.Or(os.Getenv("PKEXEC_UID"), os.Getenv("SUDO_UID"), "0")); err != nil || w.User < 0 {
		return errRequest
	}
	b, err := json.Marshal(w)
	if err != nil {
		return err
	}
	return write(readFile, b, 0o644)
}

// reader follows what the devices send.
type reader struct {
	iface      string
	w          watched
	quit, done chan struct{} // nil while it does not run
}

// alive reports whether the program of the user wants the names now.
func alive(user int) bool {
	i, err := os.Lstat(aliveFile)
	if err != nil {
		// Old enough to say nothing yet.
		if f, err := os.OpenFile(aliveFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600); err == nil {
			f.Close()
			os.Chtimes(aliveFile, time.Unix(0, 0), time.Unix(0, 0))
			os.Lchown(aliveFile, user, -1)
		}
		return false
	}
	if s, ok := i.Sys().(*syscall.Stat_t); ok && int(s.Uid) != user {
		os.Remove(aliveFile) // of another user from before
		return false
	}
	age := time.Since(i.ModTime())
	return age < aliveTime && age > -aliveTime
}

// Listens tells the service that the names are wanted.
func Listens() { os.Chtimes(aliveFile, time.Time{}, time.Now()) }

// look starts reading, or starts anew when something else is wanted.
func (r *reader) look(iface string, w watched) {
	if len(w.Names) == 0 || !alive(w.User) {
		r.stop()
		return
	}
	if r.done != nil {
		select {
		case <-r.done: // the adapter went away
			r.stop()
		default:
			if iface == r.iface && w.User == r.w.User && slices.Equal(w.Names, r.w.Names) {
				return
			}
			r.stop()
		}
	}
	card, err := net.InterfaceByName(iface)
	if err != nil {
		return
	}
	fd, err := listen(card.Index)
	if err != nil {
		fmt.Fprintln(os.Stderr, "names:", err)
		return
	}
	quit, done := make(chan struct{}), make(chan struct{})
	r.iface, r.w, r.quit, r.done = iface, w, quit, done
	go func() {
		defer close(done)
		defer unix.Close(fd)
		read(fd, card, w, quit)
	}()
}

// stop also deletes what the program has not taken.
func (r *reader) stop() {
	if r.done != nil {
		close(r.quit)
		<-r.done // the socket wakes up every second
		r.done = nil
	}
	os.Remove(namesFile)
}

// seen is how much of a packet is copied. Names are at the start.
const seen = 4096

// wanted lets the kernel drop all but questions for names and what a device
// sends to port 443.
func wanted() ([]unix.SockFilter, error) {
	raw, err := bpf.Assemble([]bpf.Instruction{
		bpf.LoadAbsolute{Off: 6, Size: 2}, // parts of packets
		bpf.JumpIf{Cond: bpf.JumpBitsSet, Val: 0x3fff, SkipTrue: 12},
		bpf.LoadMemShift{Off: 0},
		bpf.LoadAbsolute{Off: 9, Size: 1},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: 6, SkipTrue: 4},
		bpf.JumpIf{Cond: bpf.JumpNotEqual, Val: 17, SkipTrue: 8},
		bpf.LoadIndirect{Off: 2, Size: 2},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: 53, SkipTrue: 5},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: 443, SkipTrue: 4, SkipFalse: 5},
		bpf.LoadIndirect{Off: 2, Size: 2},
		bpf.JumpIf{Cond: bpf.JumpNotEqual, Val: 443, SkipTrue: 3},
		bpf.LoadExtension{Num: bpf.ExtLen},
		// Most of what a device sends are bare answers.
		bpf.JumpIf{Cond: bpf.JumpLessOrEqual, Val: 60, SkipTrue: 1},
		bpf.RetConstant{Val: seen},
		bpf.RetConstant{Val: 0},
	})
	if err != nil {
		return nil, err
	}
	out := make([]unix.SockFilter, len(raw))
	for i, x := range raw {
		out[i] = unix.SockFilter{Code: x.Op, Jt: x.Jt, Jf: x.Jf, K: x.K}
	}
	return out, nil
}

func listen(index int) (int, error) {
	// Without a protocol, nothing arrives before the filter is there.
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	filter, err := wanted()
	if err == nil {
		err = unix.SetsockoptSockFprog(fd, unix.SOL_SOCKET, unix.SO_ATTACH_FILTER, &unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]})
	}
	if err == nil {
		err = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 1})
	}
	if err == nil {
		err = unix.Bind(fd, &unix.SockaddrLinklayer{Protocol: 0x0008, Ifindex: index}) // ETH_P_IP, in the order of the network
	}
	if err != nil {
		unix.Close(fd)
		return 0, err
	}
	return fd, nil
}

func read(fd int, card *net.Interface, w watched, quit chan struct{}) {
	var tap sites.Tap
	last := map[string]time.Time{} // so that the file does not repeat itself
	buf := make([]byte, seen)
	for {
		n, from, err := unix.Recvfrom(fd, buf, 0)
		select {
		case <-quit:
			return
		default:
		}
		if err != nil {
			if now, gone := net.InterfaceByName(card.Name); gone != nil || now.Index != card.Index {
				return
			}
			if !errors.Is(err, unix.EAGAIN) && !errors.Is(err, unix.EINTR) {
				time.Sleep(time.Second) // the adapter is down
			}
			continue
		}
		a, ok := from.(*unix.SockaddrLinklayer)
		if !ok || a.Pkttype != unix.PACKET_HOST || a.Halen != 6 {
			continue
		}
		mac := net.HardwareAddr(a.Addr[:6]).String()
		if !slices.Contains(w.Names, mac) {
			continue
		}
		now := time.Now()
		site := tap.Packet(buf[:n], now)
		if key := mac + site; site != "" && now.Sub(last[key]) > time.Minute {
			if len(last) > 5000 {
				clear(last)
			}
			last[key] = now
			note(Name{now, mac, site}, w.User)
		}
	}
}

// note adds a line for the program of the user.
func note(n Name, user int) {
	if i, err := os.Stat(namesFile); err == nil && i.Size() > namesSize {
		// The program has read it long ago. The user can write to it, so root
		// does not read it.
		os.Remove(namesFile)
	}
	// The folder is root's, so nobody else can have put a link here.
	f, err := os.OpenFile(namesFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	f.Chown(user, -1)
	fmt.Fprintf(f, "%d %s %s\n", n.Time.Unix(), n.MAC, n.Site)
}

// Names reads what the service has found since the computer was started.
func Names() (out []Name) {
	f, err := os.Open(namesFile)
	if err != nil {
		return nil
	}
	defer f.Close()
	in := bufio.NewScanner(io.LimitReader(f, 2*namesSize))
	for in.Scan() {
		p := strings.Fields(in.Text())
		if len(p) != 3 {
			continue
		}
		sec, err := strconv.ParseInt(p[0], 10, 64)
		if site := sites.Clean(p[2]); err == nil && site != "" {
			out = append(out, Name{time.Unix(sec, 0), p[1], site})
		}
	}
	return out
}
