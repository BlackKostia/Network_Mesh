// Package vault keeps passwords, tokens and keys of the program encrypted on
// the disk. Each data directory has one random key. The system itself holds
// that key: DPAPI in Windows, the Keychain in macOS, the Secret Service in
// Linux and the Keystore in Android.
//
// Where nothing can hold the key, nothing new is written: a secret stays in
// memory and the window says so. What an older version has left in plain text
// stays until it can be moved, so that nothing is lost.
package vault

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"golang.org/x/crypto/chacha20poly1305"
)

var (
	// ErrNone means that nothing on this computer can hold the key.
	ErrNone = errors.New("vault: this system has no place for the key")
	// ErrLocked means that the key is there, but not now.
	ErrLocked = errors.New("vault: the system does not give the key now")
	// ErrLost means that the system has no such key, for example because the
	// folder was copied from another computer.
	ErrLost = errors.New("vault: the key of the saved passwords is not on this computer")
	// ErrDamaged means that a secret does not open with the key.
	ErrDamaged = errors.New("vault: a saved password is damaged")
	// ErrForgotten means that a secret was not saved.
	ErrForgotten = errors.New("vault: the password was not saved")
	// ErrDeclined means that the user has closed the question of the system.
	ErrDeclined = errors.New("vault: not allowed")
)

// Holder is a place of the system for the key.
type Holder interface {
	Name() string
	// Get returns ErrNone, ErrLocked or ErrLost if there is no key. Only with
	// ask may the system show a question.
	Get(id string, m *Meta, ask bool) ([]byte, error)
	Put(id string, key []byte, m *Meta, ask bool) error
}

// Meta is vault.json. It has nothing secret: the blobs are what Windows has
// encrypted.
type Meta struct {
	ID    string            `json:"id"`
	Check string            `json:"check"` // tells whether a key is the right one
	Blobs map[string][]byte `json:"blobs,omitempty"`
}

// Vault is the key of one data directory.
type Vault struct {
	dir     string
	holders []Holder
	// service is set in the background service, which works before anybody
	// signs in. It must not move plain secrets to where it could not read them
	// after the next start.
	service bool

	busy  sync.Mutex // while the system is asked, which can wait for the user
	tried time.Time

	mu sync.Mutex // for a moment only
	found
}

// found is what the last try has brought: a key or an error.
type found struct {
	id     string
	key    []byte
	by     string
	booted bool // the key is also there before anybody signs in
	used   bool // without a key: something in the directory was sealed with it
	err    error
}

// Holders returns the places of this system for the key. Tests replace it.
var Holders = systemHolders

// Open looks for the key and makes one if there is none yet. A failure is not
// an error: State tells it, and Ready tries again.
func Open(dir string, service bool) *Vault {
	v := &Vault{dir: dir, service: service, holders: Holders(service)}
	v.busy.Lock()
	defer v.busy.Unlock()
	v.try(false)
	return v
}

// With is a vault whose key the caller holds, as in Android. Without a key,
// err says why.
func With(dir, id string, key []byte, err error) *Vault {
	v := &Vault{dir: dir, found: found{id: id, key: key, by: "keystore", booted: true, err: err}}
	if len(key) != chacha20poly1305.KeySize || !idRE.MatchString(id) {
		v.key = nil
		if v.err == nil {
			v.err = ErrNone
		}
		v.used = v.usedID() != ""
	}
	return v
}

// UseKey gives a vault of With another key, after the user has decided so. What
// the old one has sealed stays closed.
func (v *Vault) UseKey(id string, key []byte) error {
	if len(key) != chacha20poly1305.KeySize || !idRE.MatchString(id) {
		return ErrNone
	}
	v.set(found{id: id, key: key, by: "keystore", booted: true})
	return nil
}

func (v *Vault) now() found {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.found
}

func (v *Vault) set(f found) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.found = f
}

func metaFile(dir string) string { return filepath.Join(dir, "vault.json") }

var (
	idRE    = regexp.MustCompile(`^[0-9a-f]{16}$`)
	valueRE = regexp.MustCompile(`v1:([0-9a-f]{16}):`)
)

const checkText = "netmost"

// readMeta returns nil if the directory has no key yet.
func (v *Vault) readMeta() (*Meta, error) {
	b, err := os.ReadFile(metaFile(v.dir))
	m := &Meta{}
	if err == nil && json.Unmarshal(b, m) == nil && idRE.MatchString(m.ID) {
		return m, nil
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	// Without the file, sealed values still name their key. Another one must
	// not take its place.
	if id := v.usedID(); id != "" {
		return &Meta{ID: id}, nil
	} else if err == nil {
		return nil, ErrLost
	}
	return nil, nil
}

func (v *Vault) usedID() string {
	for _, pattern := range []string{"*.json", "*.sealed", filepath.Join("networks", "*", "*.sealed"), filepath.Join("zerotier", "*.sealed")} {
		l, _ := filepath.Glob(filepath.Join(quoteGlob(v.dir), pattern))
		for _, name := range l {
			if strings.HasPrefix(filepath.Base(name), "vault.") {
				continue
			}
			if b, err := os.ReadFile(name); err == nil {
				if x := valueRE.FindSubmatch(b); x != nil {
					return string(x[1])
				}
			}
		}
	}
	return ""
}

func (v *Vault) writeMeta(m *Meta) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(metaFile(v.dir), b)
}

// hold keeps other processes with the same directory, such as the window next
// to the service, from making another key meanwhile.
func (v *Vault) hold() (release func(), err error) {
	if err := os.MkdirAll(v.dir, 0o700); err != nil {
		return nil, err
	}
	l := flock.New(filepath.Join(v.dir, "vault.lock"))
	if err := l.Lock(); err != nil {
		return nil, err
	}
	return func() { l.Unlock() }, nil
}

// try needs busy.
func (v *Vault) try(ask bool) {
	if len(v.holders) == 0 {
		if f := v.now(); f.err == nil && f.key == nil {
			v.set(found{err: ErrNone})
		}
		return
	}
	v.set(v.look(ask))
	v.tried = time.Now()
}

func (v *Vault) look(ask bool) found {
	release, err := v.hold()
	if err != nil {
		return found{err: err}
	}
	defer release()
	m, err := v.readMeta()
	if err != nil {
		return found{err: err, used: true}
	}
	if m == nil {
		return v.create(ask)
	}
	return v.load(m, ask)
}

// load asks every holder. Of several failures, the one counts that leaves the
// most hope.
func (v *Vault) load(m *Meta, ask bool) found {
	failed := ErrNone
	for _, h := range v.holders {
		key, err := h.Get(m.ID, m, ask)
		if err == nil && !fits(m, key) {
			err = ErrLost
		}
		if err == nil {
			f := found{id: m.ID, key: key, by: h.Name()}
			v.spread(m, f)
			f.booted = v.hasBoot(m)
			return f
		}
		switch {
		case errors.Is(err, ErrNone):
		case errors.Is(err, ErrLost):
			if failed == ErrNone {
				failed = ErrLost
			}
		case errors.Is(err, ErrDeclined):
			failed = ErrDeclined
		default:
			if !errors.Is(err, ErrLocked) {
				log.Printf("vault: %s: %v", h.Name(), err)
			}
			if failed != ErrDeclined {
				failed = ErrLocked
			}
		}
	}
	return found{err: failed, used: v.usedID() != ""}
}

// spread gives the key to the places that lack it, where that takes no
// question. So a service that is removed leaves nothing locked behind.
func (v *Vault) spread(m *Meta, f found) {
	changed := false
	if m.Check == "" {
		m.Check, changed = seal(f.id, f.key, "check", []byte(checkText)), true
	}
	for _, h := range v.holders {
		if h.Name() == f.by || h.Name() == bootName && !quietBoot {
			continue
		}
		if _, err := h.Get(f.id, m, false); errors.Is(err, ErrLost) || h.Name() == bootName && errors.Is(err, ErrLocked) {
			changed = h.Put(f.id, f.key, m, false) == nil || changed
		}
	}
	if changed {
		if err := v.writeMeta(m); err != nil {
			log.Printf("vault: %v", err)
		}
	}
}

func newKey() (*Meta, []byte) {
	b, key := make([]byte, 8), make([]byte, chacha20poly1305.KeySize)
	rand.Read(b) // never fails
	rand.Read(key)
	id := hex.EncodeToString(b)
	return &Meta{ID: id, Check: seal(id, key, "check", []byte(checkText))}, key
}

// give puts the key into a holder and takes it out again. Only then it counts.
func give(h Holder, m *Meta, key []byte, ask bool) error {
	if err := h.Put(m.ID, key, m, ask); err != nil {
		return err
	}
	back, err := h.Get(m.ID, m, ask)
	if err == nil && !bytes.Equal(back, key) {
		err = errors.New("the system gave another key back")
	}
	if err == nil {
		// The place of the key must outlast a power cut before plain secrets go.
		syncDisks()
	}
	return err
}

// create makes a key for a directory without one.
func (v *Vault) create(ask bool) found {
	m, key := newKey()
	failed := ErrNone
	for _, h := range v.holders {
		if h.Name() == bootName && !quietBoot {
			continue
		}
		err := give(h, m, key, ask)
		if err == nil {
			err = v.writeMeta(m)
		}
		if err == nil {
			f := found{id: m.ID, key: key, by: h.Name()}
			v.spread(m, f)
			f.booted = v.hasBoot(m)
			return f
		}
		if errors.Is(err, ErrNone) {
			continue
		}
		if !errors.Is(err, ErrLocked) && !errors.Is(err, ErrDeclined) {
			log.Printf("vault: %s: %v", h.Name(), err)
		}
		if failed = ErrLocked; errors.Is(err, ErrDeclined) {
			failed = ErrDeclined
		}
	}
	return found{err: failed}
}

func (v *Vault) boot() Holder {
	for _, h := range v.holders {
		if h.Name() == bootName {
			return h
		}
	}
	return nil
}

func (v *Vault) hasBoot(m *Meta) bool {
	h := v.boot()
	if h == nil {
		return false
	}
	key, err := h.Get(m.ID, m, false)
	return err == nil && fits(m, key)
}

func fits(m *Meta, key []byte) bool {
	if len(key) != chacha20poly1305.KeySize {
		return false
	}
	if m.Check == "" { // vault.json was lost; the holder knows keys by their ID
		return true
	}
	b, err := unseal(m.ID, key, "check", m.Check)
	return err == nil && string(b) == checkText
}

// Ready reports whether secrets can be sealed and opened now. While they can't,
// it tries again from time to time.
func (v *Vault) Ready() bool {
	if v.now().key != nil {
		return true
	}
	if len(v.holders) > 0 && v.busy.TryLock() {
		if time.Since(v.tried) > 4*time.Second {
			v.try(false)
		}
		v.busy.Unlock()
	}
	return v.now().key != nil
}

// MayMove reports whether plain secrets of an older version can be sealed now.
func (v *Vault) MayMove() bool {
	return v.Ready() && (!v.service || v.now().booted)
}

// Refresh looks whether the key has also come to the place for the time before
// sign-in, which another process of the program may have done.
func (v *Vault) Refresh() {
	if !v.Ready() || v.now().booted || v.boot() == nil || !v.busy.TryLock() {
		return
	}
	defer v.busy.Unlock()
	release, err := v.hold()
	if err != nil {
		return
	}
	defer release()
	if m, err := v.readMeta(); err == nil && m != nil && m.ID == v.now().id && v.hasBoot(m) {
		f := v.now()
		f.booted = true
		v.set(f)
	}
}

// Look tries again at once, after the user or another process of the program
// has changed something.
func (v *Vault) Look() {
	if len(v.holders) == 0 || v.now().key != nil {
		return
	}
	v.busy.Lock()
	defer v.busy.Unlock()
	if v.now().key == nil {
		v.try(false)
	}
}

// Unlock lets the system ask the user.
func (v *Vault) Unlock() error {
	v.busy.Lock()
	defer v.busy.Unlock()
	if v.now().key == nil {
		v.try(true)
	}
	return v.Err()
}

// Protect also gives the key to the part of the system that is there before
// anybody signs in. The administrator may have to allow that. If there is no
// key yet, it makes one, so this also helps where no other place is.
func (v *Vault) Protect() error {
	v.busy.Lock()
	defer v.busy.Unlock()
	f, h := v.now(), v.boot()
	if f.booted {
		return nil
	} else if h == nil {
		return ErrNone
	}
	release, err := v.hold()
	if err != nil {
		return err
	}
	defer release()
	m, err := v.readMeta()
	if err != nil {
		return err
	}
	if m != nil && f.key == nil {
		if f = v.load(m, true); f.key == nil {
			return f.err
		} else if f.booted {
			v.set(f)
			return nil
		}
	}
	if m == nil {
		m, f.key = newKey()
		f.id, f.by = m.ID, bootName
	}
	if err := give(h, m, f.key, true); err != nil {
		return err
	}
	if err := v.writeMeta(m); err != nil {
		return err
	}
	f.booted, f.err = true, nil
	v.set(f)
	return nil
}

// Renew begins with another key if the old one can't be had. What it has
// sealed stays closed, so only the user may decide this.
func (v *Vault) Renew() error {
	v.busy.Lock()
	defer v.busy.Unlock()
	if v.now().key != nil {
		return nil
	}
	release, err := v.hold()
	if err != nil {
		return err
	}
	// Kept under another name, because the old key may turn up again.
	kept := filepath.Join(v.dir, "vault.lost-"+time.Now().Format("2006-01-02-150405.000")+".json")
	err = os.Rename(metaFile(v.dir), kept)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		release()
		return err
	}
	f := v.create(true)
	if h := v.boot(); errors.Is(f.err, ErrNone) && h != nil { // the only place there is
		m, key := newKey()
		err := give(h, m, key, true)
		if err == nil {
			err = v.writeMeta(m)
		}
		if f = (found{err: err}); err == nil {
			f = found{id: m.ID, key: key, by: bootName, booted: true}
		}
	}
	if f.key == nil {
		f.used = true
		if err == nil {
			os.Rename(kept, metaFile(v.dir)) // nothing has changed
		}
	}
	release()
	v.set(f)
	return f.err
}

// State is what the window shows.
type State struct {
	// Kind is empty if all is well, or none, locked or lost.
	Kind string `json:"kind"`
	By   string `json:"by"`   // the place that holds the key
	Boot bool   `json:"boot"` // also before anybody signs in
	// CanBoot says that Protect may work here.
	CanBoot bool `json:"canBoot"`
	// Used says that without the key something saved can't be opened.
	Used    bool `json:"used"`
	Service bool `json:"service"`
}

// State tells how things are, without trying again.
func (v *Vault) State() State {
	f := v.now()
	s := State{By: f.by, Boot: f.booted, Service: v.service, Used: f.key == nil && f.used}
	s.CanBoot = !s.Boot && !quietBoot && v.boot() != nil
	if f.key == nil {
		switch {
		case errors.Is(f.err, ErrNone):
			s.Kind = "none"
		case errors.Is(f.err, ErrLost):
			s.Kind = "lost"
		default:
			s.Kind = "locked"
		}
	}
	return s
}

// Err says why there is no key.
func (v *Vault) Err() error {
	if f := v.now(); f.key == nil {
		return f.err
	}
	return nil
}

const prefix = "v1:"

// seal binds the text to its purpose, so that it can't be put in another place.
func seal(id string, key []byte, about string, plain []byte) string {
	a, _ := chacha20poly1305.NewX(key) // the size is right
	nonce := make([]byte, a.NonceSize(), a.NonceSize()+len(plain)+a.Overhead())
	rand.Read(nonce)
	return prefix + id + ":" + base64.StdEncoding.EncodeToString(a.Seal(nonce, nonce, plain, []byte(prefix+id+":"+about)))
}

func unseal(id string, key []byte, about, sealed string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, prefix+id+":"))
	a, _ := chacha20poly1305.NewX(key)
	if err != nil || len(b) < a.NonceSize() {
		return nil, ErrDamaged
	}
	out, err := a.Open(nil, b[:a.NonceSize()], b[a.NonceSize():], []byte(prefix+id+":"+about))
	if err != nil {
		return nil, ErrDamaged
	}
	return out, nil
}

// Seal encrypts a secret. about says what it is and whose.
func (v *Vault) Seal(about string, plain []byte) (string, error) {
	if !v.Ready() {
		return "", v.Err()
	}
	f := v.now()
	return seal(f.id, f.key, about, plain), nil
}

// Unseal is the reverse of Seal.
func (v *Vault) Unseal(about, sealed string) ([]byte, error) {
	rest, ok := strings.CutPrefix(sealed, prefix)
	id, _, ok2 := strings.Cut(rest, ":")
	if !ok || !ok2 {
		return nil, ErrDamaged
	}
	if !v.Ready() {
		return nil, v.Err()
	}
	f := v.now()
	if id != f.id {
		return nil, ErrLost
	}
	return unseal(f.id, f.key, about, sealed)
}

// WriteFile replaces a file as a whole, so that it is never half written. Only
// the user can read it.
func WriteFile(name string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(name), "."+filepath.Base(name)+"-*.tmp") // created with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), name); err != nil {
		return err
	}
	syncDir(filepath.Dir(name))
	return nil
}

// syncDir makes a new name in a directory last, where a system needs that.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync() // Windows refuses, and does not need it
		d.Close()
	}
}

// Sweep deletes what a write of these files has left half done, because it can
// hold secrets. Nobody may write them meanwhile.
func Sweep(dir string, names ...string) {
	for _, n := range names {
		for _, pattern := range []string{"." + n + "-*.tmp", n + ".tmp*"} {
			l, _ := filepath.Glob(filepath.Join(quoteGlob(dir), pattern))
			for _, f := range l {
				os.Remove(f)
			}
		}
	}
}

func quoteGlob(s string) string {
	if filepath.Separator == '\\' {
		return s // Windows has no way to quote, and few folders with a bracket
	}
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(s)
}

// Terminal makes the question for the administrator's password appear in the
// terminal instead of a window.
var Terminal bool
