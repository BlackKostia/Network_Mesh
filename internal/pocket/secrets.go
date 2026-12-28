package pocket

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"network-mesh/internal/vault"
)

// secretError turns an error of package vault into one that the page explains.
func secretError(err error) error {
	switch {
	case vault.Gone(err):
		return bad("secret_gone")
	case errors.Is(err, vault.ErrNone), errors.Is(err, vault.ErrLocked):
		return bad("secret_locked")
	}
	return err
}

// netSecret is what of a network must not be in a file in plain text.
type netSecret struct {
	Conf     string `json:"conf,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
}

// savedNet is a network in config.json. Older versions wrote the parts of
// netSecret in plain text beside the rest.
type savedNet struct {
	Net
	Secret vault.Text `json:"secret,omitzero"`
}

type savedConfig struct {
	Config
	Nets []savedNet `json:"nets"`
}

func secretAbout(id string) string { return "network " + id }

func load(dir string, v *vault.Vault) (Config, map[string]*vault.Text, error) {
	var c savedConfig
	secrets := map[string]*vault.Text{}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err == nil {
		err = json.Unmarshal(b, &c)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return c.Config, nil, err
	}
	for _, s := range c.Nets {
		n := s.Net
		if old := (netSecret{n.Conf, n.User, n.Password}); old != (netSecret{}) {
			b, _ := json.Marshal(old)
			t := vault.OldText(string(b))
			secrets[n.ID] = &t
		} else if !s.Secret.IsZero() {
			t := s.Secret
			secrets[n.ID] = &t
			n.read(v, &t)
		}
		c.Config.Nets = append(c.Config.Nets, n)
	}
	return c.Config, secrets, c.Config.check()
}

// read opens the secret of a network, or notes why that does not work.
func (n *Net) read(v *vault.Vault, t *vault.Text) {
	text, err := t.Get(v, secretAbout(n.ID))
	var s netSecret
	if err == nil {
		err = json.Unmarshal([]byte(text), &s)
	}
	n.closed = ""
	if err != nil {
		n.closed = "secret_locked"
		if vault.Gone(err) {
			n.closed = "secret_gone"
		}
		return
	}
	n.Conf, n.User, n.Password = s.Conf, s.User, s.Password
}

// saveLocked writes the settings. What can't be sealed stays in memory, except
// for what an older version has left in plain text.
func (m *Manager) saveLocked(c Config) error {
	out := savedConfig{Config: c, Nets: []savedNet{}}
	secrets := map[string]*vault.Text{}
	for _, n := range c.Nets {
		x := savedNet{Net: n}
		t := m.secrets[n.ID]
		if n.closed == "" {
			if now := (netSecret{n.Conf, n.User, n.Password}); now == (netSecret{}) {
				t = nil
			} else {
				b, _ := json.Marshal(now)
				if t == nil {
					f := vault.NewText(string(b))
					t = &f
				} else if old, err := t.Get(m.vault, secretAbout(n.ID)); err != nil || old != string(b) {
					f := vault.NewText(string(b))
					t = &f
				} else {
					f := *t
					t = &f
				}
				t.Pack(m.vault, secretAbout(n.ID))
			}
		}
		x.Conf, x.User, x.Password = "", "", ""
		if t != nil {
			secrets[n.ID] = t
			if t.Plain() {
				x.Conf, x.User, x.Password = n.Conf, n.User, n.Password
			} else {
				x.Secret = *t
			}
		}
		out.Nets = append(out.Nets, x)
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	if err := vault.WriteFile(filepath.Join(m.dir, "config.json"), b); err != nil {
		return err
	}
	m.secrets = secrets
	return nil
}

// moveSecrets seals what an older version has left in plain text. The file is
// replaced as a whole, so an end in the middle loses nothing.
func (m *Manager) moveSecrets() error {
	vault.Sweep(m.dir, "config.json")
	if !m.vault.Ready() {
		return nil
	}
	for _, t := range m.secrets {
		if t.Plain() || t.Unsaved() {
			if err := m.saveLocked(m.cfg); err != nil {
				return err
			}
			break
		}
	}
	_, _, err := ztFile(m.vault, m.dir).Read()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil // said when ZeroTier is turned on
	}
	return nil
}

// Secrets is what the page shows about saved keys.
type Secrets struct {
	vault.State
	Unsaved int `json:"unsaved"`
}

func (m *Manager) secretsLocked() Secrets {
	s := Secrets{State: m.vault.State()}
	for _, t := range m.secrets {
		if t.Unsaved() {
			s.Unsaved++
		}
	}
	for _, r := range m.running {
		if t, ok := r.network.(*tsNet); ok {
			if _, unsaved := t.store.Settle(); unsaved {
				s.Unsaved++
			}
		}
	}
	if m.hub.unsaved() {
		s.Unsaved++
	}
	return s
}

// NewKey begins with another key, because the phone has lost the old one and
// the user knows it.
func (m *Manager) NewKey(id string, key []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.vault.Ready() { // what is sealed now belongs to the key that is open
		return errors.New("a key is open already")
	}
	if err := m.vault.UseKey(id, key); err != nil {
		return err
	}
	for i := range m.cfg.Nets {
		if n := &m.cfg.Nets[i]; n.closed != "" {
			n.closed = "secret_gone"
		}
	}
	clear(m.failed)
	err := m.moveSecrets()
	m.hub.settle()
	m.poke()
	return err
}

// ztSecret keeps the identity of the phone in ZeroTier.
type ztSecret struct {
	file *vault.File

	mu    sync.Mutex
	b     []byte
	saved bool
}

func ztFile(v *vault.Vault, dir string) *vault.File {
	return v.File(filepath.Join(dir, "zerotier", "identity.secret"), "zerotier identity", func(b []byte) bool { return len(b) > 0 })
}

// openZTSecret returns an error if there is an identity that can't be opened
// now. ZeroTier would make another one and lose the phone's place.
func openZTSecret(v *vault.Vault, dir string) (*ztSecret, error) {
	path := filepath.Join(dir, "zerotier")
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, err
	}
	vault.Sweep(path, "identity.secret", vault.SealedName("identity.secret"))
	s := &ztSecret{file: ztFile(v, dir)}
	b, _, err := s.file.Read()
	if errors.Is(err, vault.ErrLost) && v.Ready() { // the user has chosen a new key
		if err := s.file.SetAside(); err != nil {
			return nil, err
		}
		return s, nil
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	s.b, s.saved = b, err == nil
	return s, nil
}

// Get implements zt.Secret.
func (s *ztSecret) Get() ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b, len(s.b) > 0
}

// Put implements zt.Secret.
func (s *ztSecret) Put(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saved && string(b) == string(s.b) {
		return
	}
	s.b = b
	_, err := s.file.Write(b)
	s.saved = err == nil
}

func (h *ztHub) unsaved() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.secret == nil {
		return false
	}
	_, there := h.secret.Get()
	h.secret.mu.Lock()
	defer h.secret.mu.Unlock()
	return there && !h.secret.saved
}

func (h *ztHub) settle() {
	h.mu.Lock()
	s := h.secret
	h.mu.Unlock()
	if s != nil {
		if b, ok := s.Get(); ok {
			s.Put(b)
		}
	}
}

// dropClosedIdentity lets ZeroTier begin anew after the last of its networks was
// removed, if its identity can't be opened any more. Otherwise adding a network
// again would not help.
func (m *Manager) dropClosedIdentity() {
	if f := ztFile(m.vault, m.dir); m.vault.Ready() {
		if _, _, err := f.Read(); vault.Gone(err) {
			f.SetAside()
		}
	}
}
