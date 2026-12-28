package engine

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/scrypt"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/types/key"

	"network-mesh/internal/config"
	"network-mesh/internal/vault"
)

// ComputersPort is where one Network_Mesh reaches another, inside a Tailscale
// or Headscale network and nowhere else.
const ComputersPort = 41230

// Version is what other computers see. The program sets it at the start.
var Version = "dev"

// Trusted is a computer that may control this one.
type Trusted struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Net  string `json:"net"`
	Node string `json:"node"` // the token is of no use on another device
	Hash string `json:"hash"`
}

// Computer is one that this computer may control.
type Computer struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Net   string `json:"net"`
	Node  string `json:"node"`
	Token string `json:"token,omitempty"`
	// Secret is the token as it is in the file, see secrets.go.
	Secret vault.Text `json:"secret,omitzero"`
}

type savedComputers struct {
	Share     string     `json:"share"` // the network through which others may control this computer
	Trusted   []Trusted  `json:"trusted"`
	Computers []Computer `json:"computers"`
}

// computers is not part of the configuration, so that its secrets don't get
// into a backup.
type computers struct {
	mu     sync.Mutex // may be taken with Manager.mu held, not the other way round
	remote http.Handler
	vault  *vault.Vault
	saved  savedComputers
	code   string
	until  time.Time
	tries  int
}

var errNoComputer = &config.Error{Code: "not_found"}

const (
	codeTime  = 10 * time.Minute
	codeTries = 5
)

func (m *Manager) loadComputers() error {
	// If a file is damaged, the other computers have to be paired again.
	// Starting matters more.
	now, old, err := loadBox(m.dir, "computers", m.comp.whole, m.lostFile("computers"))
	if err != nil {
		return err
	}
	s := &m.comp.saved
	if now != nil {
		*s = *now
	}
	if old == nil {
		return nil
	}
	for i := range old.Computers {
		if c := &old.Computers[i]; c.Token != "" {
			c.Secret = vault.OldText(c.Token)
		}
	}
	if now == nil {
		*s = *old
		return nil
	}
	// An older version of the program has run since.
	for _, t := range old.Trusted {
		if !slices.ContainsFunc(s.Trusted, func(o Trusted) bool { return o.Net == t.Net && o.Node == t.Node }) {
			s.Trusted = append(s.Trusted, t)
		}
	}
	for _, c := range old.Computers {
		i := slices.IndexFunc(s.Computers, func(o Computer) bool { return o.Net == c.Net && o.Node == c.Node })
		if i < 0 {
			s.Computers = append(s.Computers, c)
		} else if o := &s.Computers[i]; vault.Gone(opens(m.comp.vault, o.Secret, o.about())) {
			o.Token, o.Secret = c.Token, c.Secret
		}
	}
	return nil
}

func (c *computers) save(dir string) error {
	out, plain := c.saved, false
	out.Computers = slices.Clone(c.saved.Computers)
	for i := range out.Computers {
		o := &c.saved.Computers[i]
		o.Secret.Pack(c.vault, o.about())
		out.Computers[i].Token, out.Computers[i].Secret = "", o.Secret
		if o.Secret.Plain() {
			out.Computers[i].Token, out.Computers[i].Secret, plain = o.Token, vault.Text{}, true
		}
	}
	return saveBox(dir, "computers", out, plain, c.whole)
}

// whole reports whether the tokens in a file open.
func (c *computers) whole(s savedComputers) error {
	for _, o := range s.Computers {
		if o.Token == "" && !o.Secret.IsZero() {
			if err := opens(c.vault, o.Secret, o.about()); err != nil {
				return err
			}
		}
	}
	return nil
}

// SetRemote sets what a trusted computer may use. Its paths begin with /api/.
func (m *Manager) SetRemote(h http.Handler) {
	m.comp.mu.Lock()
	defer m.comp.mu.Unlock()
	m.comp.remote = h
}

// SharedNet is the network through which others may control this computer.
func (m *Manager) SharedNet() string {
	m.comp.mu.Lock()
	defer m.comp.mu.Unlock()
	return m.comp.saved.Share
}

// ComputersState is what the UI shows about other computers.
type ComputersState struct {
	Share     string          `json:"share"`
	Link      LinkState       `json:"link"`
	Trusted   []ComputerState `json:"trusted"`
	Computers []ComputerState `json:"list"`
}

// ComputerState is a computer without its secrets.
type ComputerState struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Net    string `json:"net"`
	Online bool   `json:"online"`
}

func (m *Manager) computersLocked() ComputersState {
	m.comp.mu.Lock()
	defer m.comp.mu.Unlock()
	online := func(net, node string) bool {
		if c := m.conns[net]; c != nil {
			if st, ok := c.running(); ok {
				p := nodeByID(st, node)
				return p != nil && p.Online
			}
		}
		return false
	}
	s := &m.comp.saved
	out := ComputersState{Share: s.Share, Trusted: []ComputerState{}, Computers: []ComputerState{}}
	out.Link = m.linkStateLocked("computers", s.Share != "", s.Share)
	for _, t := range s.Trusted {
		out.Trusted = append(out.Trusted, ComputerState{t.ID, t.Name, t.Net, online(t.Net, t.Node)})
	}
	for _, c := range s.Computers {
		out.Computers = append(out.Computers, ComputerState{c.ID, c.Name, c.Net, online(c.Net, c.Node)})
	}
	return out
}

func (m *Manager) ensureComputersLocked(ensure func(key, sig string, conns []*conn, start func(ctx context.Context, l *link) error)) {
	m.comp.mu.Lock()
	s := &m.comp.saved
	n := len(s.Trusted) + len(s.Computers)
	gone := func(net string) bool { return m.cfg.Profile(net) == nil }
	s.Trusted = slices.DeleteFunc(s.Trusted, func(t Trusted) bool { return gone(t.Net) })
	s.Computers = slices.DeleteFunc(s.Computers, func(c Computer) bool { return gone(c.Net) })
	if s.Share != "" && gone(s.Share) || len(s.Trusted)+len(s.Computers) != n {
		if gone(s.Share) {
			s.Share = ""
		}
		m.comp.save(m.dir)
	}
	share := s.Share
	m.comp.mu.Unlock()

	c := m.conns[share]
	if c == nil {
		return
	}
	if _, ok := c.running(); !ok {
		return
	}
	ensure("computers", share, []*conn{c}, func(ctx context.Context, l *link) error {
		ln, err := c.srv.Listen("tcp", fmt.Sprintf(":%d", ComputersPort))
		if err != nil {
			return err
		}
		l.own(ln)
		srv := &http.Server{
			Handler: m.computersHandler(c, share), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, IdleTimeout: time.Minute,
			MaxHeaderBytes: 1 << 16, ErrorLog: log.New(io.Discard, "", 0),
		}
		context.AfterFunc(ctx, func() { srv.Close() })
		go srv.Serve(ln)
		return nil
	})
}

// Share lets others control this computer through a network, or nobody if net
// is empty.
func (m *Manager) Share(net string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if net != "" && m.cfg.Profile(net) == nil {
		return &config.Error{Code: "unknown_network"}
	}
	m.comp.mu.Lock()
	defer m.comp.mu.Unlock()
	m.comp.saved.Share, m.comp.code = net, ""
	m.poke()
	return m.comp.save(m.dir)
}

// ShareCode makes a code that lets one more computer control this one.
func (m *Manager) ShareCode() (string, time.Time, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1e8))
	if err != nil {
		return "", time.Time{}, err
	}
	m.comp.mu.Lock()
	defer m.comp.mu.Unlock()
	if m.comp.saved.Share == "" {
		return "", time.Time{}, &config.Error{Code: "not_shared"}
	}
	m.comp.code, m.comp.until, m.comp.tries = fmt.Sprintf("%08d", n), time.Now().Add(codeTime), codeTries
	return m.comp.code, m.comp.until, nil
}

// Distrust takes the right to control this computer away.
func (m *Manager) Distrust(id string) error {
	m.comp.mu.Lock()
	defer m.comp.mu.Unlock()
	m.comp.saved.Trusted = slices.DeleteFunc(m.comp.saved.Trusted, func(t Trusted) bool { return t.ID == id })
	return m.comp.save(m.dir)
}

type hello struct {
	App     string `json:"app"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

type pairing struct {
	Proof string `json:"proof,omitempty"` // see proofOf
	Name  string `json:"name"`
	Token string `json:"token,omitempty"`
}

func computerName() string {
	name, _ := os.Hostname()
	return cmp.Or(name, "?")
}

// proofOf shows that somebody knows the code, but only to the computer with the
// key. A device that pretends to be that computer can't use the proof there, and
// finding the code from it takes far longer than the code is good for.
func proofOf(code string, to key.NodePublic) (string, error) {
	if to.IsZero() {
		return "", &config.Error{Code: "computer_off"}
	}
	k, err := scrypt.Key([]byte(code), []byte("network-mesh pair "+to.String()), 1<<17, 8, 1, 32)
	if err != nil {
		return "", err
	}
	h := hmac.New(sha256.New, k)
	h.Write([]byte("proof"))
	return hex.EncodeToString(h.Sum(nil)), nil
}

// shortName limits a name that another computer has sent.
func shortName(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	return s
}

func hashOf(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func answer(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, code int, name string) {
	answer(w, code, map[string]string{"error": name, "code": name})
}

// computersHandler answers other computers of network net.
func (m *Manager) computersHandler(c *conn, net string) http.Handler {
	mux := http.NewServeMux()
	from := func(r *http.Request) *ipnstate.PeerStatus {
		st, _ := c.snapshot()
		return peerByIP(st, addrOf(addr(r.RemoteAddr)).Addr())
	}
	mux.HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) {
		answer(w, http.StatusOK, hello{"network-mesh", computerName(), Version})
	})
	mux.HandleFunc("POST /pair", func(w http.ResponseWriter, r *http.Request) {
		var in pairing
		peer := from(r)
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil || peer == nil {
			refuse(w, http.StatusBadRequest, "bad_code")
			return
		}
		m.comp.mu.Lock()
		code := m.comp.code
		if code == "" || time.Now().After(m.comp.until) || m.comp.tries <= 0 {
			m.comp.mu.Unlock()
			refuse(w, http.StatusForbidden, "no_code")
			return
		}
		m.comp.tries--
		m.comp.mu.Unlock()
		// This is slow on purpose, so nothing may wait for it.
		var want string
		err := errors.New("no key")
		if st, _ := c.snapshot(); st != nil && st.Self != nil {
			want, err = proofOf(code, st.Self.PublicKey)
		}
		if err != nil || !same(in.Proof, want) {
			refuse(w, http.StatusForbidden, "bad_code")
			return
		}
		m.comp.mu.Lock()
		defer m.comp.mu.Unlock()
		if m.comp.code != code { // used or replaced in the meantime
			refuse(w, http.StatusForbidden, "no_code")
			return
		}
		m.comp.code = ""
		token, node := rand.Text(), string(peer.ID)
		name := cmp.Or(shortName(in.Name), shortName(peer.HostName))
		s := &m.comp.saved
		s.Trusted = slices.DeleteFunc(s.Trusted, func(t Trusted) bool { return t.Net == net && t.Node == node })
		s.Trusted = append(s.Trusted, Trusted{config.NewID(), name, net, node, hashOf(token)})
		if err := m.comp.save(m.dir); err != nil {
			refuse(w, http.StatusInternalServerError, err.Error())
			return
		}
		answer(w, http.StatusOK, pairing{Name: computerName(), Token: token})
	})
	// trusted finds who asks: the right token from the right device.
	trusted := func(r *http.Request) (string, http.Handler) {
		peer := from(r)
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		m.comp.mu.Lock()
		defer m.comp.mu.Unlock()
		for _, t := range m.comp.saved.Trusted {
			if ok && peer != nil && t.Net == net && t.Node == string(peer.ID) && same(t.Hash, hashOf(token)) {
				return t.ID, m.comp.remote
			}
		}
		return "", nil
	}
	mux.HandleFunc("POST /unpair", func(w http.ResponseWriter, r *http.Request) {
		if id, _ := trusted(r); id != "" {
			m.Distrust(id)
		}
		answer(w, http.StatusOK, struct{}{})
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Network-Mesh", Version)
		id, h := trusted(r)
		if id == "" || h == nil {
			refuse(w, http.StatusUnauthorized, "not_trusted")
			return
		}
		h.ServeHTTP(w, r)
	})
	return mux
}

// toComputer is a client for the device node of a network. It finds the
// address by the identity of the device, so a name can't lead elsewhere. The
// key is what proves that identity.
func (m *Manager) toComputer(net, node string) (*http.Client, key.NodePublic, error) {
	c := m.conn(net)
	if c == nil {
		return nil, key.NodePublic{}, &config.Error{Code: "computer_off"}
	}
	st, ok := c.running()
	if ok {
		if p := nodeByID(st, node); p != nil && len(p.TailscaleIPs) > 0 {
			return client(c, p.TailscaleIPs[0]), p.PublicKey, nil
		}
	}
	return nil, key.NodePublic{}, &config.Error{Code: "computer_off"}
}

func client(c *conn, ip netip.Addr) *http.Client {
	return &http.Client{
		Timeout: 40 * time.Second, // a check of the way can take long
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			return c.srv.Dial(ctx, "tcp", netip.AddrPortFrom(ip, ComputersPort).String())
		}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// ask sends v and reads the answer into out.
func askComputer(ctx context.Context, h *http.Client, method, path, token string, v, out any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://computer"+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := h.Do(req)
	if err != nil {
		return &config.Error{Code: "computer_off", Detail: err.Error()}
	}
	defer res.Body.Close()
	b, err = io.ReadAll(io.LimitReader(res.Body, 1<<16))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		var e struct{ Code string }
		json.Unmarshal(b, &e)
		return &config.Error{Code: cmp.Or(e.Code, "computer_off"), Detail: res.Status}
	}
	return json.Unmarshal(b, out)
}

// Found is a computer with Network_Mesh that permits to be controlled.
type Found struct {
	Net     string `json:"net"`
	Node    string `json:"node"`
	Name    string `json:"name"`
	Device  string `json:"device"` // its name in the network
	Version string `json:"version"`
	Known   bool   `json:"known"`
}

// FindComputers asks every device that is online whether it is one.
func (m *Manager) FindComputers(ctx context.Context) []Found {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	m.mu.Lock()
	conns := map[string]*conn{}
	for id, c := range m.conns {
		conns[id] = c
	}
	m.mu.Unlock()
	m.comp.mu.Lock()
	known := slices.Clone(m.comp.saved.Computers)
	m.comp.mu.Unlock()
	var mu sync.Mutex
	var wg sync.WaitGroup
	out := []Found{}
	few := make(chan struct{}, 32)
	for id, c := range conns {
		st, ok := c.running()
		if !ok {
			continue
		}
		for _, p := range st.Peer {
			if !p.Online || len(p.TailscaleIPs) == 0 {
				continue
			}
			wg.Go(func() {
				select {
				case few <- struct{}{}:
				case <-ctx.Done():
					return
				}
				defer func() { <-few }()
				ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
				defer cancel()
				var h hello
				if askComputer(ctx, client(c, p.TailscaleIPs[0]), "GET", "/hello", "", nil, &h) != nil || h.App != "network-mesh" {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				out = append(out, Found{id, string(p.ID), shortName(h.Name), normalizeHost(p.DNSName), shortName(h.Version),
					slices.ContainsFunc(known, func(c Computer) bool { return c.Net == id && c.Node == string(p.ID) })})
			})
		}
	}
	wg.Wait()
	slices.SortFunc(out, func(a, b Found) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Device, b.Device)) })
	return out
}

// PairComputer gets the right to control a computer with the code that it
// shows.
func (m *Manager) PairComputer(ctx context.Context, net, node, code string) (string, error) {
	h, to, err := m.toComputer(net, node)
	if err != nil {
		return "", err
	}
	digits := strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, code)
	proof, err := proofOf(digits, to)
	if err != nil {
		return "", err
	}
	var out pairing
	if err := askComputer(ctx, h, "POST", "/pair", "", pairing{Proof: proof, Name: computerName()}, &out); err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", &config.Error{Code: "computer_off"}
	}
	c := Computer{ID: config.NewID(), Name: shortName(out.Name), Net: net, Node: node, Token: out.Token, Secret: vault.NewText(out.Token)}
	m.comp.mu.Lock()
	defer m.comp.mu.Unlock()
	s := &m.comp.saved
	if i := slices.IndexFunc(s.Computers, func(o Computer) bool { return o.Net == net && o.Node == node }); i >= 0 {
		s.Computers[i].Token, s.Computers[i].Secret = c.Token, c.Secret // it had taken the right away
		return s.Computers[i].ID, m.comp.save(m.dir)
	}
	s.Computers = append(s.Computers, c)
	return c.ID, m.comp.save(m.dir)
}

// computer returns one with its token. If that can't be opened, the rest comes
// with an error.
func (m *Manager) computer(id string) (Computer, error) {
	m.comp.mu.Lock()
	defer m.comp.mu.Unlock()
	i := slices.IndexFunc(m.comp.saved.Computers, func(c Computer) bool { return c.ID == id })
	if i < 0 {
		return Computer{}, errNoComputer
	}
	c := &m.comp.saved.Computers[i]
	if c.Token == "" && !c.Secret.IsZero() {
		token, err := c.Secret.Get(m.comp.vault, c.about())
		if err != nil {
			return *c, secretError(err)
		}
		c.Token = token
	}
	return *c, nil
}

// RenameComputer changes how a computer is called here.
func (m *Manager) RenameComputer(id, name string) error {
	if name = strings.TrimSpace(name); name == "" {
		return &config.Error{Code: "name_required"}
	}
	m.comp.mu.Lock()
	defer m.comp.mu.Unlock()
	for i := range m.comp.saved.Computers {
		if c := &m.comp.saved.Computers[i]; c.ID == id {
			c.Name = name
			return m.comp.save(m.dir)
		}
	}
	return &config.Error{Code: "not_found"}
}

// RemoveComputer forgets a computer, and has it forget this one if it answers.
func (m *Manager) RemoveComputer(ctx context.Context, id string) error {
	c, err := m.computer(id)
	if err == errNoComputer {
		return nil
	}
	if h, _, herr := m.toComputer(c.Net, c.Node); err == nil && herr == nil {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var out struct{}
		askComputer(ctx, h, "POST", "/unpair", c.Token, struct{}{}, &out)
	}
	m.comp.mu.Lock()
	defer m.comp.mu.Unlock()
	m.comp.saved.Computers = slices.DeleteFunc(m.comp.saved.Computers, func(o Computer) bool { return o.ID == id })
	return m.comp.save(m.dir)
}

// OnComputer passes a request of the UI on to another computer.
func (m *Manager) OnComputer(w http.ResponseWriter, r *http.Request, id, path string) {
	c, err := m.computer(id)
	if err == errNoComputer {
		refuse(w, http.StatusNotFound, "not_found")
		return
	} else if e := (*config.Error)(nil); errors.As(err, &e) {
		refuse(w, http.StatusBadGateway, e.Code)
		return
	} else if err != nil {
		refuse(w, http.StatusBadGateway, err.Error())
		return
	}
	h, _, err := m.toComputer(c.Net, c.Node)
	if err != nil {
		refuse(w, http.StatusBadGateway, "computer_off")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, "http://computer/api/"+path, http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		refuse(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	res, err := h.Do(req)
	if err != nil {
		refuse(w, http.StatusBadGateway, "computer_off")
		return
	}
	defer res.Body.Close()
	// Only what is known goes on: the answer comes from another machine.
	if res.StatusCode != http.StatusOK && res.StatusCode < 400 {
		refuse(w, http.StatusBadGateway, "computer_off")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Network-Mesh", res.Header.Get("X-Network-Mesh"))
	w.WriteHeader(res.StatusCode)
	io.Copy(w, io.LimitReader(res.Body, 32<<20))
}
