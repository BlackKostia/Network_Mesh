package netsetup

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Without systemd-resolved, Linux cannot ask one name server about some domains
// and another about the rest. The app then does not touch the computer's name
// servers. The names that it knows go into /etc/hosts, which every program
// reads first. Only root may write there, so systemd starts a small service as
// soon as the app asks for it. The service takes the names out again when the
// app is gone, however it ended.

const (
	namesUnit = "network-mesh-names"
	unitDir   = "/etc/systemd/system/"

	// What NamesWhy reports.
	whySystemd = "systemd"
	whyInstall = "install"
	whyHosts   = "hosts"
)

// These are for the tests to replace.
var (
	etcHosts    = "/etc/hosts"
	namesSocket = "/run/network-mesh-names.sock"
)

// CanOrderNames tells whether OrderNames can work on this system.
const CanOrderNames = true

// OnlyHosts reports that the system surely cannot ask the app about names, so
// that there is no reason to wait for it.
func OnlyHosts() bool {
	_, err := os.Stat("/run/systemd/resolve/resolv.conf")
	return errors.Is(err, os.ErrNotExist)
}

// Tunnel is the adapter with the way to the service for names.
type Tunnel struct {
	*os.File
	mu    sync.Mutex
	names net.Conn
}

// Close gives both back.
func (t *Tunnel) Close() error {
	t.mu.Lock()
	t.drop()
	t.mu.Unlock()
	return t.File.Close()
}

func (t *Tunnel) drop() {
	if t.names != nil {
		t.names.Close()
		t.names = nil
	}
}

// OrderNames passes an order to the service. It is false if the names could not
// be written. Again has no meaning here: systemd-resolved keeps its settings.
func OrderNames(adapter io.Writer, o NamesOrder) bool {
	t, ok := adapter.(*Tunnel)
	if !ok {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(o.Hosts) == 0 && t.names == nil {
		return true
	}
	b, err := json.Marshal(o)
	if err != nil {
		return false
	}
	b = append(b, '\n')
	for range 2 { // the service may have been replaced by an update
		if t.names == nil {
			if t.names, err = net.DialTimeout("unix", namesSocket, 2*time.Second); err != nil {
				t.names = nil
				return false
			}
		}
		t.names.SetDeadline(time.Now().Add(5 * time.Second))
		answer := make([]byte, 16)
		n := 0
		if _, err = t.names.Write(b); err == nil {
			n, err = t.names.Read(answer)
		}
		if err == nil {
			if len(o.Hosts) == 0 {
				t.drop()
			}
			return string(answer[:n]) == "ok\n"
		}
		t.drop()
		if len(o.Hosts) == 0 {
			return true // without the app the service removes them
		}
	}
	return false
}

// NamesWhy says why names cannot go into the hosts file here, or nothing.
func NamesWhy() string {
	if !hasSystemd() {
		return whySystemd
	}
	if exe, err := os.Executable(); err != nil || !Protected(exe) {
		return whyInstall
	}
	if fi, err := os.Lstat(etcHosts); err == nil && !fi.Mode().IsRegular() {
		return whyHosts // another program or the system itself makes this file
	}
	return ""
}

// Guards lists programs that protect the computer and may keep names away.
func Guards() []string { return nil }

func hasSystemd() bool {
	fi, err := os.Stat("/run/systemd/system")
	return err == nil && fi.IsDir()
}

// Protected reports whether only root can replace a file, and the folders above.
func Protected(path string) bool {
	for {
		fi, err := os.Lstat(path)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return false
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); !ok || st.Uid != 0 || fi.Mode().Perm()&0o022 != 0 {
			return false
		}
		if path == "/" {
			return true
		}
		path = filepath.Dir(path)
	}
}

func namesUnits(exe string, uid int) map[string]string {
	return map[string]string{
		// Cleaning first: the power may have failed while names were there.
		namesUnit + ".socket": fmt.Sprintf(`[Unit]
Description=Network_Mesh: names of devices

[Socket]
Environment=HOME=/root
ExecStartPre=-%s namesservice clean
ListenStream=%s
SocketUser=%d
SocketMode=0600
RemoveOnStop=yes

[Install]
WantedBy=sockets.target
`, exe, namesSocket, uid),
		namesUnit + ".service": fmt.Sprintf(`[Unit]
Description=Network_Mesh: names of devices in /etc/hosts

[Service]
Environment=HOME=/root
ExecStart=%s namesservice
ExecStopPost=-%s namesservice clean
ProtectSystem=strict
ReadWritePaths=/etc
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
NoNewPrivileges=yes
CapabilityBoundingSet=
RestrictAddressFamilies=AF_UNIX
`, exe, exe),
	}
}

// holdNames lets systemd start the service for this user.
func holdNames(uid int) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if !hasSystemd() || !Protected(exe) {
		return dropNames() // of an installed copy that is gone
	}
	changed := false
	units := namesUnits(exe, uid)
	for name, text := range units {
		if old, err := os.ReadFile(unitDir + name); err != nil || string(old) != text {
			changed = true
		}
	}
	if !changed && exec.Command("systemctl", "is-active", "--quiet", namesUnit+".socket").Run() == nil {
		return nil
	}
	for name, text := range units {
		if err := write(unitDir+name, []byte(text)); err != nil {
			return err
		}
	}
	return run([]command{
		cmd("systemctl daemon-reload"),
		cmd("systemctl stop %s.socket %s.service", namesUnit, namesUnit).tolerant(),
		cmd("systemctl enable %s.socket", namesUnit),
		cmd("systemctl start %s.socket", namesUnit),
	})
}

// dropNames removes the service and its names.
func dropNames() error {
	if _, err := os.Lstat(unitDir + namesUnit + ".socket"); err == nil {
		run([]command{cmd("systemctl disable --now %s.socket", namesUnit).tolerant(), cmd("systemctl stop %s.service", namesUnit).tolerant()})
		os.Remove(unitDir + namesUnit + ".socket")
		os.Remove(unitDir + namesUnit + ".service")
		run([]command{cmd("systemctl daemon-reload").tolerant()})
	}
	return setHosts(nil)
}

// NamesService writes names for the app while it is connected.
func NamesService(clean bool) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	if clean {
		return setHosts(nil)
	}
	if os.Getenv("LISTEN_FDS") != "1" {
		return errors.New("only systemd starts this")
	}
	l, err := net.FileListener(os.NewFile(3, "socket"))
	if err != nil {
		return err
	}
	return serveNames(l, 3*time.Second, func() Plan { a, _ := readApplied(); return a.Plan })
}

// serveNames ends when nobody has been connected for a while.
func serveNames(l net.Listener, idle time.Duration, plan func() Plan) error {
	defer setHosts(nil)
	var mu sync.Mutex
	clients := map[net.Conn]map[string]string{} // two copies of the app may run
	quit := time.AfterFunc(idle, func() { l.Close() })
	// update writes the names of all clients.
	update := func() error {
		all := map[string]string{}
		for _, hosts := range clients {
			maps.Copy(all, hosts)
		}
		return setHosts(allowedHosts(plan(), all))
	}
	for {
		c, err := l.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return err
		}
		mu.Lock()
		if len(clients) >= 8 {
			mu.Unlock()
			c.Close()
			continue
		}
		clients[c] = nil
		quit.Stop()
		mu.Unlock()
		go func() {
			defer func() {
				c.Close()
				mu.Lock()
				defer mu.Unlock()
				delete(clients, c)
				if err := update(); err != nil {
					fmt.Fprintln(os.Stderr, err)
				}
				if len(clients) == 0 {
					quit.Reset(idle)
				}
			}()
			lines := bufio.NewScanner(c)
			lines.Buffer(nil, 1<<20)
			for lines.Scan() {
				var o NamesOrder
				if json.Unmarshal(lines.Bytes(), &o) != nil {
					return
				}
				mu.Lock()
				clients[c] = o.Hosts
				err := update()
				mu.Unlock()
				answer := "ok\n"
				if err != nil {
					fmt.Fprintln(os.Stderr, err)
					answer = "failed\n"
				}
				c.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if _, err := io.WriteString(c, answer); err != nil {
					return
				}
			}
		}()
	}
}

func unixLines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// setHosts replaces our part of the hosts file. The file itself stays, with its
// rights and labels, because containers hold on to it. Our part is its end, so
// what others have written there is not written again.
func setHosts(hosts map[string]string) error {
	f, err := os.OpenFile(etcHosts, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		if len(hosts) == 0 {
			return nil
		}
		f, err = os.OpenFile(etcHosts, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	}
	if err != nil {
		if len(hosts) == 0 { // nothing of ours is there, or it cannot be changed
			if b, rerr := os.ReadFile(etcHosts); rerr == nil && !bytes.Contains(b, []byte(unixLines(hostsBegin))) {
				return nil
			}
		}
		return err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() > 16<<20 {
		return fmt.Errorf("%s is not a usual file", etcHosts)
	}
	old, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	b, err := withPart(old, hosts, unixLines(hostsBegin), unixLines(hostsEnd))
	if err != nil || bytes.Equal(b, old) {
		return err
	}
	same := 0
	for same < min(len(old), len(b)) && old[same] == b[same] {
		same++
	}
	put := func(b []byte) error {
		if _, err := f.WriteAt(b[same:], int64(same)); err != nil {
			return err
		}
		return f.Truncate(int64(len(b)))
	}
	if err := put(b); err != nil {
		return errors.Join(err, put(old))
	}
	return f.Sync()
}
