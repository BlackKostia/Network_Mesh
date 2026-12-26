package engine

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"tailscale.com/ipn/ipnlocal"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg/nodecap"
	"tailscale.com/tailcfg/peercap"

	"network-mesh/internal/config"
)

// Files go from device to device the way Tailscale's own programs send them
// (Taildrop), so phones and computers without this program take part. The
// package feature/taildrop is not used, because on Windows it removes the menu
// entry of Tailscale's own program.

// Transfer is a file on its way, or one that has arrived.
type Transfer struct {
	ID     string `json:"id"`
	Net    string `json:"net"`
	Device string `json:"device"`
	Name   string `json:"name"`
	In     bool   `json:"in"`
	Size   int64  `json:"size"` // -1 if the sender does not say
	Done   int64  `json:"done"`
	// State is going, done or error.
	State string    `json:"state"`
	Error string    `json:"error,omitempty"`
	Path  string    `json:"path,omitempty"` // of a file that has arrived
	Time  time.Time `json:"time"`
}

type transfer struct {
	Transfer
	done   atomic.Int64
	cancel context.CancelFunc
}

func (t *transfer) Write(b []byte) (int, error) { t.done.Add(int64(len(b))); return len(b), nil }

const (
	maxTransfers = 50 // remembered until the program ends
	maxReceiving = 8  // at the same time
)

type files struct {
	mu   sync.Mutex
	list []*transfer // newest first
}

func (f *files) begin(t Transfer, cancel context.CancelFunc) *transfer {
	t.ID, t.State, t.Time = config.NewID(), "going", time.Now()
	x := &transfer{Transfer: t, cancel: cancel}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = append([]*transfer{x}, f.list...)
	for i := len(f.list) - 1; i > 0 && len(f.list) > maxTransfers; i-- {
		if f.list[i].State != "going" {
			f.list = slices.Delete(f.list, i, i+1)
		}
	}
	return x
}

func (f *files) end(t *transfer, path string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t.State, t.Path, t.Time = "done", path, time.Now()
	if err != nil {
		t.State, t.Error = "error", err.Error()
		var ce *config.Error
		if errors.As(err, &ce) {
			t.Error = ce.Code
		}
	}
}

func (f *files) all() []Transfer {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []Transfer{}
	for _, t := range f.list {
		c := t.Transfer
		c.Done = t.done.Load()
		out = append(out, c)
	}
	return out
}

func (f *files) receiving() (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range f.list {
		if t.In && t.State == "going" {
			n++
		}
	}
	return n
}

// Forget takes a file out of the list, or stops it if it is on its way. The
// file itself stays.
func (m *Manager) ForgetFile(id string) error {
	f := &m.files
	f.mu.Lock()
	defer f.mu.Unlock()
	i := slices.IndexFunc(f.list, func(t *transfer) bool { return t.ID == id })
	if i < 0 {
		return &config.Error{Code: "not_found"}
	}
	if f.list[i].State == "going" {
		f.list[i].cancel()
		return nil
	}
	f.list = slices.Delete(f.list, i, i+1)
	return nil
}

// takesFiles reports whether p accepts files from this computer directly: it
// belongs to the same person, or the rules of the network permit it.
func takesFiles(st *ipnstate.Status, p *ipnstate.PeerStatus) bool {
	if st.Self == nil || !st.Self.HasCap(nodecap.FileSharing) || !p.Online || len(p.PeerAPIURL) == 0 || p.OS == "tvOS" {
		return false
	}
	return p.UserID == st.Self.UserID && p.Tags == nil && st.Self.Tags == nil
}

// SendFile sends size bytes from r to a device. It returns when the device has
// all of them.
func (m *Manager) SendFile(ctx context.Context, network, host, name string, size int64, r io.Reader) error {
	c := m.conn(network)
	if c == nil {
		return &config.Error{Code: "unknown_network"}
	}
	st, ok := c.running()
	if !ok {
		return &config.Error{Code: "site_offline", Detail: c.profile.Name}
	}
	ip, err := c.resolve(ctx, host)
	if err != nil {
		return err
	}
	peer := peerByIP(st, ip)
	if peer == nil || !takesFiles(st, peer) {
		return &config.Error{Code: "file_no", Detail: host}
	}
	device, _, _ := strings.Cut(normalizeHost(peer.DNSName), ".")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-c.done: // the network is turned off
			cancel()
		case <-ctx.Done():
		}
	}()
	t := m.files.begin(Transfer{Net: network, Device: device, Name: name, Size: size}, cancel)
	err = put(ctx, c, peer, name, size, io.TeeReader(r, t))
	if err != nil && ctx.Err() != nil {
		err = &config.Error{Code: "file_stopped"}
	}
	m.files.end(t, "", err)
	return err
}

func put(ctx context.Context, c *conn, peer *ipnstate.PeerStatus, name string, size int64, r io.Reader) error {
	// The addresses are of IPv4 and IPv6. One of them is enough.
	base := peer.PeerAPIURL[0]
	req, err := http.NewRequestWithContext(ctx, "PUT", base+putPath+url.PathEscape(name), r)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Expect", "100-continue") // a refusal comes before the file
	tr := &http.Transport{
		DisableKeepAlives: true, ExpectContinueTimeout: 10 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, dialTimeout)
			defer cancel()
			return c.srv.Dial(ctx, network, addr)
		},
	}
	res, err := tr.RoundTrip(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
	switch res.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusForbidden, http.StatusNotFound:
		return &config.Error{Code: "file_no", Detail: name}
	}
	return fmt.Errorf("%s: %s", res.Status, strings.TrimSpace(string(b)))
}

// managers are those of this process. The library has one handler for the
// files of all networks.
var managers sync.Map // *Manager: true

// putPath is where Taildrop puts files. Tests have another one, because their
// tools bring the package feature/taildrop along.
var putPath = "/v0/put/"

var registerFiles = sync.OnceFunc(func() { ipnlocal.RegisterPeerAPIHandler(putPath, receive) })

func receive(h ipnlocal.PeerAPIHandler, w http.ResponseWriter, r *http.Request) {
	allowed := !h.Peer().UnsignedPeerAPIOnly() && (h.IsSelfUntagged() || h.PeerCaps().HasCapability(peercap.FileSharingSend)) &&
		h.Self().CapMap().Contains(nodecap.FileSharing)
	if !allowed {
		http.Error(w, "Taildrop disabled", http.StatusForbidden)
		return
	}
	var m *Manager
	var c *conn
	managers.Range(func(k, _ any) bool {
		x := k.(*Manager)
		x.mu.Lock()
		defer x.mu.Unlock()
		for _, o := range x.conns {
			if st, _ := o.snapshot(); st != nil && st.Self != nil && st.Self.PublicKey == h.Self().Key() {
				m, c = x, o
				return false
			}
		}
		return true
	})
	if m == nil || m.Config().Settings.NoFiles {
		http.Error(w, "Taildrop disabled", http.StatusForbidden)
		return
	}
	name, err := url.PathUnescape(strings.TrimPrefix(r.URL.EscapedPath(), putPath))
	switch {
	case err != nil:
		http.Error(w, "invalid filename", http.StatusBadRequest)
		return
	case r.Method == "GET":
		return // nothing here to go on with, so the sender begins at the start
	case r.Method != "PUT":
		http.Error(w, "expected method GET or PUT", http.StatusMethodNotAllowed)
		return
	case r.Header.Get("Range") != "" && r.Header.Get("Range") != "bytes=0-":
		http.Error(w, "nothing to go on with", http.StatusRequestedRangeNotSatisfiable)
		return
	case m.files.receiving() >= maxReceiving:
		http.Error(w, "too many files at once", http.StatusTooManyRequests)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	body := r.Body
	stop := context.AfterFunc(ctx, func() { body.Close() })
	defer stop()
	device, _, _ := strings.Cut(normalizeHost(h.Peer().Name()), ".")
	t := m.files.begin(Transfer{Net: c.profile.ID, Device: device, Name: safeName(name), In: true, Size: r.ContentLength}, cancel)
	path, err := save(m.FilesDir(), t.Name, r.ContentLength, io.TeeReader(body, t))
	if err != nil && ctx.Err() != nil {
		err = &config.Error{Code: "file_stopped"}
	}
	if err == nil {
		markForeign(path)
	}
	m.files.end(t, path, err)
	if err != nil {
		log.Printf("a file did not arrive: %v", err)
		http.Error(w, "the file could not be saved", http.StatusInternalServerError)
		return
	}
	io.WriteString(w, "{}\n")
}

var (
	badInName = regexp.MustCompile(`[\x00-\x1f\x7f<>:"/\\|?*\x{202a}-\x{202e}\x{2066}-\x{2069}]`)
	reserved  = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com\d|lpt\d)(\.|$)`)
)

// safeName makes a name from another device one that every system can have,
// and that shows its true ending.
func safeName(name string) string {
	name = strings.Trim(badInName.ReplaceAllString(strings.ToValidUTF8(name, "_"), "_"), " .")
	if name == "" {
		return "file"
	}
	if reserved.MatchString(name) {
		name = "_" + name
	}
	if ext := filepath.Ext(name); len(name) > 200 {
		if len(ext) > 20 {
			ext = ""
		}
		name = strings.ToValidUTF8(name[:200-len(ext)], "") + ext
	}
	return name
}

// save writes a file into dir. It has another name until it is complete, and it
// never replaces one that is there.
func save(dir, name string, size int64, r io.Reader) (path string, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".network-mesh-*.part")
	if err != nil {
		return "", err
	}
	defer func() {
		f.Close()
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	n, err := io.Copy(f, r)
	if err != nil {
		return "", err
	}
	if size >= 0 && n != size {
		return "", io.ErrUnexpectedEOF
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	for i := range 1000 {
		path = filepath.Join(dir, name)
		if i > 0 {
			path = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext))
		}
		// Takes the name, so that two files with the same one do not meet.
		own, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		} else if err != nil {
			return "", err
		}
		own.Close()
		if err := os.Rename(f.Name(), path); err != nil {
			os.Remove(path)
			return "", err
		}
		return path, nil
	}
	return "", os.ErrExist
}

// ShareFile keeps a copy of a file and makes a link to it, for devices that
// take no files directly. It ends like every invitation, and the copy with it.
func (m *Manager) ShareFile(v config.Invite, size int64, r io.Reader) (string, error) {
	v.ID, v.Kind, v.Net, v.Host, v.Port = "", config.InviteFile, config.SystemAny, "localhost", 80
	v.Name, v.File = safeName(v.Name), config.NewID()
	path, err := save(m.outbox(), v.File, size, r)
	if err != nil {
		return "", err
	}
	id, err := m.Invite(v)
	if err != nil {
		os.Remove(path)
	}
	return id, err
}

func (m *Manager) outbox() string { return filepath.Join(m.dir, "outbox") }

// tidyOutbox deletes the copies that no link leads to any more.
func (m *Manager) tidyOutbox() {
	list, _ := os.ReadDir(m.outbox())
	for _, e := range list {
		i, err := e.Info()
		if err != nil || time.Since(i.ModTime()) < time.Minute {
			continue // still on its way in
		}
		if !slices.ContainsFunc(m.Config().Invites, func(v config.Invite) bool { return v.File == e.Name() && time.Now().Before(v.Expires) }) {
			os.Remove(filepath.Join(m.outbox(), e.Name()))
		}
	}
}

// FilesDir is where files from other devices arrive.
func (m *Manager) FilesDir() string {
	return cmp.Or(m.Config().Settings.FilesDir, downloads(), filepath.Join(m.dir, "files"))
}

// downloads is the user's folder for downloads, or empty if the program works
// as a service that has none.
func downloads() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.Contains(strings.ToLower(home), `\windows\`) {
		return ""
	}
	dir := cmp.Or(knownDownloads(), filepath.Join(home, "Downloads"))
	if runtime.GOOS == "linux" {
		conf := cmp.Or(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config"))
		if f, err := os.Open(filepath.Join(conf, "user-dirs.dirs")); err == nil {
			defer f.Close()
			for s := bufio.NewScanner(f); s.Scan(); {
				if v, ok := strings.CutPrefix(strings.TrimSpace(s.Text()), "XDG_DOWNLOAD_DIR="); ok {
					v = strings.Replace(strings.Trim(v, `"`), "$HOME", home, 1)
					if filepath.IsAbs(v) && filepath.Clean(v) != filepath.Clean(home) {
						dir = v
					}
				}
			}
		}
	}
	if i, err := os.Stat(dir); err != nil || !i.IsDir() {
		return ""
	}
	return dir
}
