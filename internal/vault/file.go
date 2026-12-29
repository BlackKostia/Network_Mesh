package vault

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io/fs"
	"log"
	"os"
	"sync"
	"time"
)

// File is a file that is a secret as a whole. An older version has written it
// in plain text under its name; the sealed one has another name beside it.
type File struct {
	v     *Vault
	name  string
	about string
	valid func([]byte) bool

	mu   sync.Mutex
	from [32]byte // the plain file that the sealed one was made of
}

// File returns the file with this path. valid tells whether a plain one is
// whole; only then is it moved.
func (v *Vault) File(name, about string, valid func([]byte) bool) *File {
	return &File{v: v, name: name, about: about, valid: valid}
}

// SealedName is where the sealed form of a file is.
func SealedName(name string) string { return name + ".sealed" }

// Read returns the content, fs.ErrNotExist or an error of this package. It
// moves a plain file if it can. plain says that this was not possible.
func (f *File) Read() (b []byte, plain bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.read()
}

func (f *File) read() ([]byte, bool, error) {
	open, oerr := os.ReadFile(f.name)
	if oerr != nil && !errors.Is(oerr, fs.ErrNotExist) {
		return nil, false, oerr
	}
	there := oerr == nil && len(open) > 0
	text, err := os.ReadFile(SealedName(f.name))
	if errors.Is(err, fs.ErrNotExist) {
		if !there {
			return nil, false, fs.ErrNotExist
		}
		return open, !f.move(open), nil
	} else if err != nil {
		return nil, false, err
	}
	b, err := f.v.Unseal(f.about, string(text))
	if err == nil && len(b) < len(f.from) {
		err = ErrDamaged
	}
	if err != nil {
		if !there || !f.newer() && !Gone(err) {
			return nil, false, err
		}
		// Made by an older version, or a power cut has taken the new key.
		if !f.v.Ready() {
			return open, true, nil
		}
		f.aside()
		return open, !f.move(open), nil
	}
	f.from = [32]byte(b[:32])
	b = b[32:]
	if there {
		if sha256.Sum256(open) != f.from && f.newer() {
			// An older version of the program has run since and began anew. Its
			// file is the one that counts. The other stays, as nobody knows.
			f.aside()
			return open, !f.move(open), nil
		}
		f.drop()
	}
	return b, false, nil
}

func (f *File) newer() bool {
	a, err := os.Stat(f.name)
	b, berr := os.Stat(SealedName(f.name))
	return err == nil && berr == nil && a.ModTime().After(b.ModTime())
}

// move seals the plain file. It goes only after the sealed one was read back
// from the disk, so an end in the middle loses nothing.
func (f *File) move(open []byte) bool {
	if !f.valid(open) || !f.v.MayMove() {
		return false
	}
	f.from = sha256.Sum256(open)
	if err := f.write(open); err != nil {
		log.Printf("vault: %s could not be moved: %v", f.about, err)
		return false
	}
	text, err := os.ReadFile(SealedName(f.name))
	if err == nil {
		var b []byte
		if b, err = f.v.Unseal(f.about, string(text)); err == nil && !bytes.Equal(b[32:], open) {
			err = ErrDamaged
		}
	}
	if err != nil {
		log.Printf("vault: %s could not be read back: %v", f.about, err)
		os.Remove(SealedName(f.name))
		return false
	}
	return f.drop()
}

// drop deletes the plain file. If something holds it, the next start tries
// again.
func (f *File) drop() bool {
	err := os.Remove(f.name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("vault: the plain file of %s is still there: %v", f.about, err)
		return false
	}
	return true
}

func (f *File) write(b []byte) error {
	s, err := f.v.Seal(f.about, append(f.from[:len(f.from):len(f.from)], b...))
	if err != nil {
		return err
	}
	return WriteFile(SealedName(f.name), []byte(s))
}

// Write saves the content. Without a key it returns an error of this package
// and writes nothing, except that a plain file that is still there stays a
// plain one.
func (f *File) Write(b []byte) (plain bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := os.Stat(SealedName(f.name)); errors.Is(err, fs.ErrNotExist) {
		if i, err := os.Stat(f.name); err == nil && i.Size() > 0 {
			if err := WriteFile(f.name, b); err != nil {
				return true, err
			}
			return !f.move(b), nil
		}
	}
	if err := f.write(b); err != nil {
		return false, err
	}
	f.drop()
	return false, nil
}

// Remove deletes both forms.
func (f *File) Remove() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out error
	for _, n := range []string{f.name, SealedName(f.name)} {
		if err := os.Remove(n); err != nil && !errors.Is(err, fs.ErrNotExist) {
			out = errors.Join(out, err)
		}
	}
	return out
}

// SetAside moves a sealed file away that can't be opened any more. The user has
// decided to begin anew.
func (f *File) SetAside() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	err := f.aside()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (f *File) aside() error {
	return os.Rename(SealedName(f.name), SealedName(f.name)+"-"+time.Now().Format("2006-01-02-150405.000"))
}
