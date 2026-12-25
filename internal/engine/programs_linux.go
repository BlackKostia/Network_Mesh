package engine

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// readAsk reads one line and the file descriptor that may come with it.
func readAsk(c *net.UnixConn) (line []byte, tun io.ReadWriteCloser, err error) {
	b, oob := make([]byte, 4096), make([]byte, unix.CmsgSpace(4))
	for {
		n, on, _, _, err := c.ReadMsgUnix(b, oob)
		if err != nil || n == 0 {
			if tun != nil {
				tun.Close()
			}
			return nil, nil, io.EOF
		}
		if msgs, err := unix.ParseSocketControlMessage(oob[:on]); err == nil {
			for _, msg := range msgs {
				fds, _ := unix.ParseUnixRights(&msg)
				for _, fd := range fds {
					unix.CloseOnExec(fd)
					unix.SetNonblock(fd, true)
					if tun != nil {
						tun.Close()
					}
					tun = os.NewFile(uintptr(fd), "adapter")
				}
			}
		}
		line = append(line, b[:n]...)
		if bytes.HasSuffix(line, []byte("\n")) || len(line) > 1<<16 {
			return line, tun, nil
		}
	}
}

// watchProgram closes the adapter after the last process that has it. The open
// adapter keeps the network alive, so its end shows only in the processes.
func watchProgram(ctx context.Context, tun io.ReadWriteCloser, done func()) {
	f, ok := tun.(*os.File)
	if !ok {
		return
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return
	}
	var want unix.Stat_t
	rc.Control(func(fd uintptr) {
		var ns int
		if ns, err = unix.IoctlRetInt(int(fd), unix.TUNGETDEVNETNS); err == nil {
			err = unix.Fstat(ns, &want)
			unix.Close(ns)
		}
	})
	if err != nil {
		return
	}
	go func() {
		empty := 0
		for tick := time.NewTicker(3 * time.Second); empty < 2; empty++ {
			select {
			case <-ctx.Done():
				tick.Stop()
				return
			case <-tick.C:
			}
			links, _ := filepath.Glob("/proc/[0-9]*/ns/net")
			for _, l := range links {
				var st unix.Stat_t
				if unix.Stat(l, &st) == nil && st.Ino == want.Ino && st.Dev == want.Dev {
					empty = -1
					break
				}
			}
		}
		done()
	}()
}

// dialThrough connects through one adapter whatever the routes say. The system
// refuses if the adapter is gone, so nothing leaves another way.
func dialThrough(ctx context.Context, iface, network string, dst netip.AddrPort) (net.Conn, error) {
	d := net.Dialer{Control: func(_, _ string, rc syscall.RawConn) (err error) {
		cerr := rc.Control(func(fd uintptr) { err = unix.BindToDevice(int(fd), iface) })
		if cerr != nil {
			return cerr
		}
		return os.NewSyscallError(iface, err)
	}}
	return d.DialContext(ctx, network, dst.String())
}
