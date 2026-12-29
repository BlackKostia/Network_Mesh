package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/vault"
	"network-mesh/internal/vault/tsstate"
	"network-mesh/internal/vpn"
)

// InService says that this is the background service, which starts before
// anybody signs in. The program sets it at the start.
var InService bool

// Secrets is what the window shows about saved passwords and keys.
type Secrets struct {
	vault.State
	// Open is how many an older version has left in plain text, and Unsaved how
	// many are only in memory.
	Open    int `json:"open"`
	Unsaved int `json:"unsaved"`
	// Damaged are files that could not be read at the start, so that their
	// content has to be entered again: routers, computers or invites.
	Damaged []string `json:"damaged"`
}

type keeper struct {
	vault *vault.Vault

	mu    sync.Mutex
	last  Secrets
	may   bool
	ready bool
	swept bool
	// invites keeps the tokens in the form of the file, by the invitation's ID.
	invites map[string]*vault.Text
	// held are invitations whose token can't be opened now.
	held []savedInvite
	// damaged is written only at the start.
	damaged []string
}

// lostFile notes that a file was damaged.
func (m *Manager) lostFile(name string) func() {
	return func() { m.secrets.damaged = append(m.secrets.damaged, name) }
}

// secretError turns an error of package vault into one that the UI explains.
func secretError(err error) error {
	switch {
	case vault.Gone(err):
		return &config.Error{Code: "secret_gone"}
	case errors.Is(err, vault.ErrNone), errors.Is(err, vault.ErrLocked), errors.Is(err, vault.ErrDeclined):
		return &config.Error{Code: "secret_locked"}
	}
	return err
}

// A file with secrets has another name than in versions that wrote them in
// plain text. An old version would take a sealed password for an empty one and
// then save that. So it finds nothing and leaves the new file alone.
type sealedBox[T any] struct {
	// From is the hash of the plain file that this one was made of. It tells
	// an interrupted move from a file that an older version has made since.
	From string `json:"from,omitempty"`
	Data T      `json:"data"`
}

func plainFile(dir, base string) string  { return filepath.Join(dir, base+".json") }
func sealedFile(dir, base string) string { return filepath.Join(dir, base+".sealed.json") }

func sumOf(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// loadBox reads both files. old is the content of a plain one that counts, or
// nil.
//
// After an interrupted move, whole tells whether the new file opens. If its key
// is gone, for example after a power cut, the plain one counts as well.
func loadBox[T any](dir, base string, whole func(T) error, lost func()) (now, old *T, err error) {
	vault.Sweep(dir, base+".json", base+".sealed.json")
	var x sealedBox[T]
	b, err := os.ReadFile(sealedFile(dir, base))
	if err == nil {
		if json.Unmarshal(b, &x) == nil {
			now = &x.Data
		} else if err := os.Rename(sealedFile(dir, base), filepath.Join(dir, base+".broken-"+time.Now().Format("2006-01-02-150405")+".sealed")); err != nil {
			return nil, nil, err
		} else {
			log.Printf("%s: the file was damaged", base)
			lost()
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	b, err = os.ReadFile(plainFile(dir, base))
	if errors.Is(err, fs.ErrNotExist) {
		return now, nil, nil
	} else if err != nil {
		return nil, nil, err
	}
	if now != nil && x.From == sumOf(b) { // the move was interrupted at its end
		if err := whole(*now); err == nil {
			return now, nil, os.Remove(plainFile(dir, base))
		} else if !vault.Gone(err) {
			return now, nil, nil // later, see saveBox
		}
	}
	old = new(T)
	if json.Unmarshal(b, old) != nil {
		// No copy: the file has passwords.
		log.Printf("%s: the file was damaged, so it is gone", base)
		lost()
		return now, nil, os.Remove(plainFile(dir, base))
	}
	return now, old, nil
}

// saveBox writes the data. While some of it can't be sealed and there is only
// the plain file, that one stays. Otherwise the plain one goes, once whole says
// that everything opens from what is on the disk.
func saveBox[T any](dir, base string, data T, plain bool, whole func(T) error) error {
	old, oerr := os.ReadFile(plainFile(dir, base))
	_, serr := os.Stat(sealedFile(dir, base))
	if plain && oerr == nil && errors.Is(serr, fs.ErrNotExist) {
		b, err := json.MarshalIndent(data, "", "  ")
		if err != nil {
			return err
		}
		return config.WriteFile(plainFile(dir, base), b)
	}
	x := sealedBox[T]{Data: data}
	if oerr == nil {
		x.From = sumOf(old)
	}
	b, err := json.MarshalIndent(x, "", "  ")
	if err != nil {
		return err
	}
	if err := config.WriteFile(sealedFile(dir, base), b); err != nil || oerr != nil {
		return err
	}
	b, err = os.ReadFile(sealedFile(dir, base))
	var back sealedBox[T]
	if err == nil {
		err = json.Unmarshal(b, &back)
	}
	if err == nil {
		err = whole(back.Data)
	}
	if err != nil {
		log.Printf("%s: the sealed file could not be read back, so the plain one stays: %v", base, err)
		if errors.Is(serr, fs.ErrNotExist) {
			os.Remove(sealedFile(dir, base))
		}
		return nil
	}
	if err := os.Remove(plainFile(dir, base)); err != nil {
		log.Printf("%s: %v", base, err) // the next start tries again
	}
	return nil
}

// opens checks one secret of a file that was read back.
func opens(v *vault.Vault, t vault.Text, about string) error {
	if _, err := t.Get(v, about); !errors.Is(err, vault.ErrForgotten) {
		return err
	}
	return nil
}

// Routers

func (s *savedRouter) about() string {
	return "router password " + s.ID + " " + s.Login.Kind + " " + s.Login.Host
}

// openLocked makes the password of a router known, if that is possible now.
func (s *savedRouter) openLocked(v *vault.Vault) error {
	if s.Login.Password != "" || s.Secret.IsZero() {
		return nil
	}
	p, err := s.Secret.Get(v, s.about())
	if err != nil {
		return secretError(err)
	}
	s.Login.Password = p
	return nil
}

// packRouters returns the list for the file, without a password that is not
// sealed. plain tells that it has some of an older version.
func packRouters(v *vault.Vault, list []*savedRouter) (out []*savedRouter, plain bool) {
	out = []*savedRouter{}
	for _, s := range list {
		s.Secret.Pack(v, s.about())
		x := *s
		x.Login.Password = ""
		if x.Secret.Plain() {
			x.Login.Password, x.Secret, plain = s.Login.Password, vault.Text{}, true
		}
		out = append(out, &x)
	}
	return out, plain
}

func wholeRouters(v *vault.Vault) func([]*savedRouter) error {
	return func(list []*savedRouter) error {
		for _, s := range list {
			if s.Login.Password == "" && !s.Secret.IsZero() {
				if err := opens(v, s.Secret, s.about()); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

// oldRouters prepares what an older version has saved.
func oldRouters(list []*savedRouter) {
	for _, s := range list {
		if s != nil && s.Login.Password != "" {
			s.Secret = vault.OldText(s.Login.Password)
		}
	}
}

func sameRouter(a, b *savedRouter) bool {
	return a.ID == b.ID || a.MAC == b.MAC && a.Login.Host == b.Login.Host && a.Net == b.Net
}

// takeOld adds what the plain file has and the sealed one lacks.
func (r *routers) takeOld(v *vault.Vault, list []*savedRouter) {
	oldRouters(list)
	for _, s := range list {
		if s == nil {
			continue
		}
		i := slices.IndexFunc(r.saved, func(o *savedRouter) bool { return sameRouter(o, s) })
		if i < 0 {
			r.saved = append(r.saved, s)
		} else if o := r.saved[i]; vault.Gone(opens(v, o.Secret, o.about())) {
			o.Login.Password, o.Secret = s.Login.Password, s.Secret
		}
	}
}

// Computers

func (c *Computer) about() string { return "computer token " + c.ID + " " + c.Net + " " + c.Node }

// Invitations

// savedInvite is an invitation in a file of its own. The configuration goes
// into copies and is read by older versions, which would not accept one
// without its token.
type savedInvite struct {
	config.Invite
	Secret vault.Text `json:"secret,omitzero"`
}

func (s *savedInvite) about() string { return "invitation token " + s.ID }

func (m *Manager) loadInvites() error {
	x := &m.secrets
	x.invites = map[string]*vault.Text{}
	now, _, err := loadBox(m.dir, "invites", func([]savedInvite) error { return nil }, m.lostFile("invites"))
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, v := range m.cfg.Invites { // of an older version
		t := vault.OldText(v.Token)
		x.invites[v.ID], have[v.ID] = &t, true
	}
	if now == nil {
		return nil
	}
	for _, s := range *now {
		if have[s.ID] {
			continue // the configuration still has it, which comes last
		}
		x.held = append(x.held, s)
	}
	m.takeHeldLocked()
	return nil
}

// takeHeldLocked puts invitations into effect whose token can be opened now.
func (m *Manager) takeHeldLocked() (changed bool) {
	x := &m.secrets
	x.held = slices.DeleteFunc(x.held, func(s savedInvite) bool {
		token, err := s.Secret.Get(x.vault, s.about())
		if err != nil {
			return vault.Gone(err) || time.Now().After(s.Expires)
		}
		s.Token = token
		next := m.cfg.Clone()
		next.Invites = append(next.Invites, s.Invite)
		if next.Validate() != nil { // its network is gone
			return true
		}
		m.cfg, changed = next, true
		x.invites[s.ID] = &s.Secret
		return true
	})
	return changed
}

// saveConfigLocked writes the configuration and the invitations beside it.
func (m *Manager) saveConfigLocked(c config.Config) error {
	x := &m.secrets
	c = c.Clone()
	list, old := slices.Clone(x.held), []config.Invite{}
	keep := map[string]*vault.Text{}
	for _, v := range c.Invites {
		t := x.invites[v.ID]
		if t == nil {
			n := vault.NewText(v.Token)
			t = &n
		}
		s := savedInvite{v, *t}
		s.Secret.Pack(x.vault, s.about())
		*t = s.Secret
		keep[v.ID] = t
		if t.Plain() {
			old = append(old, v)
			continue
		}
		s.Token = ""
		list = append(list, s)
	}
	if _, err := os.Stat(sealedFile(m.dir, "invites")); len(list) > 0 || err == nil {
		if err := saveBox(m.dir, "invites", list, false, func([]savedInvite) error { return nil }); err != nil {
			return err
		}
	}
	c.Invites = old
	if err := config.Save(m.dir, c); err != nil {
		return err
	}
	x.invites = keep
	return nil
}

// settleSecrets moves what an older version has left in plain text and saves
// what was only in memory, as soon as the system gives the key.
func (m *Manager) settleSecrets() {
	x := &m.secrets
	x.vault.Refresh()
	ready, may := x.vault.Ready(), x.vault.MayMove()
	x.mu.Lock()
	idle := ready == x.ready && may == x.may && x.swept == may && x.last.Open+x.last.Unsaved == 0 && x.last.By != ""
	woke := ready && !x.ready
	x.mu.Unlock()
	now := Secrets{Damaged: x.damaged}
	if !idle {
		now.Open, now.Unsaved = m.moveSecrets(woke)
	}
	now.State = x.vault.State()
	x.mu.Lock()
	x.last, x.ready, x.may = now, ready, may
	sweep := may && !x.swept
	x.swept = may
	x.mu.Unlock()
	if sweep {
		sweepSecrets(x.vault, m.dir)
	}
}

func (m *Manager) moveSecrets(woke bool) (open, unsaved int) {
	v := m.secrets.vault
	count := func(t vault.Text) {
		if t.Plain() {
			open++
		} else if t.Unsaved() {
			unsaved++
		}
	}

	r := &m.routers
	r.mu.Lock()
	if slices.ContainsFunc(r.saved, func(s *savedRouter) bool { return s.Secret.Plain() || s.Secret.Unsaved() }) {
		if err := m.saveRoutersLocked(); err != nil {
			log.Printf("router: %v", err)
		}
	}
	for _, s := range r.saved {
		count(s.Secret)
		if l := r.live[s.ID]; woke && l != nil && l.err == "secret_locked" {
			l.next, l.stopped = time.Time{}, false
		}
	}
	r.mu.Unlock()

	c := &m.comp
	c.mu.Lock()
	if slices.ContainsFunc(c.saved.Computers, func(o Computer) bool { return o.Secret.Plain() || o.Secret.Unsaved() }) {
		if err := c.save(m.dir); err != nil {
			log.Printf("computers: %v", err)
		}
	}
	for _, o := range c.saved.Computers {
		count(o.Secret)
	}
	c.mu.Unlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	again := m.takeHeldLocked()
	for _, v := range m.cfg.Invites {
		t := m.secrets.invites[v.ID]
		again = again || t == nil || t.Plain() || t.Unsaved()
	}
	if again {
		if err := m.saveConfigLocked(m.cfg); err != nil {
			log.Printf("settings: %v", err)
		}
	}
	for _, t := range m.secrets.invites {
		count(*t)
	}
	for _, p := range m.cfg.Profiles {
		conn := m.conns[p.ID]
		if conn != nil && woke && conn.waitsForKey() {
			m.stopConnLocked(p.ID) // starts again at once
			continue
		}
		plain, memory := false, false
		if s := conn.identity(); s != nil {
			plain, memory = s.Settle()
		} else if conn == nil && m.closing[p.ID] == nil {
			plain = tsstate.Move(v, profileDir(m.dir, p.ID), p.ID)
		}
		if plain {
			open++
		} else if memory {
			unsaved++
		}
	}
	if vpn.MoveKey(v, m.dir) {
		open++
	}
	return open, unsaved
}

var tokenRE = regexp.MustCompile(`("token":\s*")[^"]*"`)

// sweepSecrets removes copies that older versions have left. What may still
// help the user stays, without the secrets in it.
func sweepSecrets(v *vault.Vault, dir string) {
	os.Remove(filepath.Join(dir, "computers.broken.json")) // it could not be read
	vault.Sweep(dir, "config.json", "config.last-good.json", "wireguard-key")
	l, _ := os.ReadDir(dir)
	for _, e := range l {
		name := filepath.Join(dir, e.Name())
		if ok, _ := filepath.Match("config.broken-*.json", e.Name()); ok && e.Type().IsRegular() {
			if b, err := os.ReadFile(name); err == nil {
				if clean := tokenRE.ReplaceAll(b, []byte(`$1"`)); string(clean) != string(b) {
					config.WriteFile(name, clean)
				}
			}
		}
		if ok, _ := filepath.Match("networks.saved-*", e.Name()); ok && e.IsDir() {
			nets, _ := os.ReadDir(name)
			for _, n := range nets {
				tsstate.Move(v, filepath.Join(name, n.Name()), n.Name())
			}
		}
	}
}

func (m *Manager) secretsState() Secrets {
	m.secrets.mu.Lock()
	defer m.secrets.mu.Unlock()
	return m.secrets.last
}

// LookForKey tries at once to get the key, after the user has unlocked it.
func (m *Manager) LookForKey() {
	m.secrets.vault.Look()
	m.settleSecrets()
	m.poke()
}
