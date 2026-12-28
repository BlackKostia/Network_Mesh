//go:build linux && !android

package vault

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// quietBoot says whether the place for the time before sign-in is there without
// a question. Here it takes the administrator's password.
const quietBoot = false

func systemHolders(bool) []Holder {
	h := []Holder{keyring{}}
	if canCreds() {
		h = append(h, creds{})
	}
	return h
}

// keyring is the Secret Service of the desktop: GNOME Keyring, KWallet or
// KeePassXC.
type keyring struct{}

func (keyring) Name() string { return "keyring" }

const (
	ssName   = "org.freedesktop.secrets"
	ssPath   = "/org/freedesktop/secrets"
	ssIface  = "org.freedesktop.Secret."
	ssPrompt = 3 * time.Minute // for the user
)

type ssSecret struct {
	Session     dbus.ObjectPath
	Params      []byte
	Value       []byte
	ContentType string
}

type ssConn struct {
	bus     *dbus.Conn
	session dbus.ObjectPath
	key     []byte
	cancel  context.CancelFunc
}

func connectKeyring(ask bool) (*ssConn, error) {
	// The library would start a bus of its own if there is none.
	addr := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if addr == "" {
		sock := fmt.Sprintf("/run/user/%d/bus", os.Getuid())
		if _, err := os.Stat(sock); err != nil {
			return nil, ErrNone
		}
		addr = "unix:path=" + sock
	}
	// A keyring that hangs must not hold the program up. The end of the context
	// closes the connection, which ends every call.
	limit := 10 * time.Second
	if ask {
		limit = ssPrompt + 30*time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	bus, err := dbus.Connect(addr, dbus.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, ErrNone
	}
	c := &ssConn{bus: bus, cancel: cancel}
	if err := c.open(ask); err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}

func (c *ssConn) open(ask bool) error {
	const busName = "org.freedesktop.DBus"
	var owned bool
	if err := c.bus.BusObject().Call(busName+".NameHasOwner", 0, ssName).Store(&owned); err != nil {
		return ErrLocked
	}
	if !owned {
		var names []string
		c.bus.BusObject().Call(busName+".ListActivatableNames", 0).Store(&names)
		if !slices.Contains(names, ssName) {
			return ErrNone
		}
		// Before anybody signs in, a keyring that is started only gets in the
		// way of the sign-in that would unlock it.
		if !ask && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return ErrLocked
		}
	}
	// The bus is private to the user, but some tools write down what passes it.
	private, public, err := dhPair()
	if err != nil {
		return err
	}
	var out dbus.Variant
	if err := c.root().Call(ssIface+"Service.OpenSession", 0, "dh-ietf1024-sha256-aes128-cbc-pkcs7", dbus.MakeVariant(public)).Store(&out, &c.session); err != nil {
		var e dbus.Error
		if errors.As(err, &e) && e.Name == "org.freedesktop.DBus.Error.ServiceUnknown" {
			return ErrNone
		}
		return fmt.Errorf("the keyring does not answer: %w", err)
	}
	theirs, _ := out.Value().([]byte)
	c.key, err = dhKey(private, theirs)
	return err
}

func (c *ssConn) close() { c.bus.Close(); c.cancel() }

func (c *ssConn) root() dbus.BusObject { return c.bus.Object(ssName, ssPath) }

// The second group of Oakley, which the Secret Service prescribes.
var dhPrime, _ = new(big.Int).SetString("FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD129024E088A67CC74020BBEA63B139B22514A08798E3404DDEF9519B3CD3A431B302B0A6DF25F14374FE1356D6D51C245E485B576625E7EC6F44C42E9A637ED6B0BFF5CB6F406B7EDEE386BFB5A899FA5AE9F24117C4B1FE649286651ECE65381FFFFFFFFFFFFFFFF", 16)

func dhPair() (*big.Int, []byte, error) {
	x, err := rand.Int(rand.Reader, dhPrime)
	if err != nil {
		return nil, nil, err
	}
	return x, new(big.Int).Exp(big.NewInt(2), x, dhPrime).Bytes(), nil
}

func dhKey(x *big.Int, theirs []byte) ([]byte, error) {
	y := new(big.Int).SetBytes(theirs)
	if y.Cmp(big.NewInt(1)) <= 0 || y.Cmp(new(big.Int).Sub(dhPrime, big.NewInt(1))) >= 0 {
		return nil, errors.New("the keyring gave a wrong key for the session")
	}
	shared := new(big.Int).Exp(y, x, dhPrime).FillBytes(make([]byte, 128))
	return hkdf.Key(sha256.New, shared, nil, "", 16)
}

func (c *ssConn) encrypt(b []byte) (ssSecret, error) {
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return ssSecret{}, err
	}
	n := aes.BlockSize - len(b)%aes.BlockSize
	b = append(bytes.Clone(b), bytes.Repeat([]byte{byte(n)}, n)...)
	iv := make([]byte, aes.BlockSize)
	rand.Read(iv)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(b, b)
	return ssSecret{c.session, iv, b, "text/plain; charset=utf8"}, nil
}

func (c *ssConn) decrypt(s ssSecret) ([]byte, error) {
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return nil, err
	}
	if len(s.Params) != aes.BlockSize || len(s.Value) == 0 || len(s.Value)%aes.BlockSize != 0 {
		return nil, ErrDamaged
	}
	b := bytes.Clone(s.Value)
	cipher.NewCBCDecrypter(block, s.Params).CryptBlocks(b, b)
	n := int(b[len(b)-1])
	if n == 0 || n > aes.BlockSize {
		return nil, ErrDamaged
	}
	return b[:len(b)-n], nil
}

// prompt lets the keyring ask the user, for example for its password.
func (c *ssConn) prompt(path dbus.ObjectPath, ask bool) error {
	if path == "/" || path == "" {
		return nil
	}
	o := c.bus.Object(ssName, path)
	if !ask {
		o.Call(ssIface+"Prompt.Dismiss", 0)
		return ErrLocked
	}
	if err := c.bus.AddMatchSignal(dbus.WithMatchObjectPath(path), dbus.WithMatchInterface(ssIface+"Prompt")); err != nil {
		return err
	}
	ch := make(chan *dbus.Signal, 4)
	c.bus.Signal(ch)
	defer c.bus.RemoveSignal(ch)
	if err := o.Call(ssIface+"Prompt.Prompt", 0, "").Err; err != nil {
		return err
	}
	late := time.After(ssPrompt)
	for {
		select {
		case s, ok := <-ch:
			if !ok {
				return ErrLocked
			}
			if s.Path != path || s.Name != ssIface+"Prompt.Completed" || len(s.Body) == 0 {
				continue
			}
			if dismissed, _ := s.Body[0].(bool); dismissed {
				return ErrDeclined
			}
			return nil
		case <-late:
			o.Call(ssIface+"Prompt.Dismiss", 0)
			return ErrDeclined
		}
	}
}

func (c *ssConn) unlock(path dbus.ObjectPath, ask bool) error {
	var done []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := c.root().Call(ssIface+"Service.Unlock", 0, []dbus.ObjectPath{path}).Store(&done, &prompt); err != nil {
		return err
	}
	return c.prompt(prompt, ask)
}

func attributes(id string) map[string]string {
	return map[string]string{"application": "netmost", "key": id}
}

func (k keyring) Get(id string, _ *Meta, ask bool) ([]byte, error) {
	c, err := connectKeyring(ask)
	if err != nil {
		return nil, err
	}
	defer c.close()
	var open, locked []dbus.ObjectPath
	if err := c.root().Call(ssIface+"Service.SearchItems", 0, attributes(id)).Store(&open, &locked); err != nil {
		return nil, err
	}
	if len(open) == 0 && len(locked) > 0 {
		if err := c.unlock(locked[0], ask); err != nil {
			return nil, err
		}
		open = locked
	}
	if len(open) == 0 {
		// A locked keyring may not tell what it has.
		if p, err := c.collection(); err != nil || c.isLocked(p) {
			if err == nil && ask {
				if err = c.unlock(p, true); err == nil {
					return k.Get(id, nil, false)
				}
				return nil, err
			}
			return nil, ErrLocked
		}
		return nil, ErrLost
	}
	var s ssSecret
	if err := c.bus.Object(ssName, open[0]).Call(ssIface+"Item.GetSecret", 0, c.session).Store(&s); err != nil {
		var e dbus.Error
		if errors.As(err, &e) && e.Name == ssIface+"Error.IsLocked" {
			return nil, ErrLocked
		}
		return nil, err
	}
	b, err := c.decrypt(s)
	if err != nil {
		return nil, err
	}
	return parseKey(b)
}

// collection is the user's own keyring, never the one that lasts only until the
// user signs out.
func (c *ssConn) collection() (dbus.ObjectPath, error) {
	var p, session dbus.ObjectPath
	if err := c.root().Call(ssIface+"Service.ReadAlias", 0, "default").Store(&p); err != nil {
		return "", err
	}
	c.root().Call(ssIface+"Service.ReadAlias", 0, "session").Store(&session)
	if p == "" || p == "/" || p == session || strings.HasSuffix(string(p), "/collection/session") {
		return "/", nil
	}
	return p, nil
}

func (c *ssConn) isLocked(p dbus.ObjectPath) bool {
	if p == "/" {
		return true
	}
	v, err := c.bus.Object(ssName, p).GetProperty(ssIface + "Collection.Locked")
	locked, ok := v.Value().(bool)
	return err != nil || !ok || locked
}

func (keyring) Put(id string, key []byte, _ *Meta, ask bool) error {
	c, err := connectKeyring(ask)
	if err != nil {
		return err
	}
	defer c.close()
	p, err := c.collection()
	if err != nil {
		return err
	}
	if p == "/" { // the user has none yet; making one asks for its password
		if !ask {
			return ErrLocked
		}
		var prompt dbus.ObjectPath
		if err := c.root().Call(ssIface+"Service.CreateCollection", 0, map[string]dbus.Variant{ssIface + "Collection.Label": dbus.MakeVariant("Login")}, "default").Store(&p, &prompt); err != nil {
			return err
		}
		if err := c.prompt(prompt, true); err != nil {
			return err
		}
		if p, err = c.collection(); err != nil || p == "/" {
			return errors.Join(err, ErrLocked)
		}
	}
	if c.isLocked(p) {
		if err := c.unlock(p, ask); err != nil {
			return err
		}
	}
	s, err := c.encrypt([]byte(hex.EncodeToString(key)))
	if err != nil {
		return err
	}
	var item, prompt dbus.ObjectPath
	if err := c.bus.Object(ssName, p).Call(ssIface+"Collection.CreateItem", 0, map[string]dbus.Variant{
		ssIface + "Item.Label":      dbus.MakeVariant("Netmost: the key of saved passwords"),
		ssIface + "Item.Attributes": dbus.MakeVariant(attributes(id)),
	}, s, true).Store(&item, &prompt); err != nil {
		return err
	}
	return c.prompt(prompt, ask)
}

func parseKey(b []byte) ([]byte, error) {
	key, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(key) != 32 {
		return nil, ErrDamaged
	}
	return key, nil
}

// creds lets systemd keep the key: encrypted with a key of this computer that
// only root can read. A small unit of the system opens it at the start and
// shows it to the user in memory that is never swapped to the disk.
type creds struct{}

const bootName = "boot"

func (creds) Name() string { return bootName }

const (
	credName  = "netmost-key"
	storeDir  = "/etc/credstore.encrypted"
	unitDir   = "/etc/systemd/system"
	credsTool = "/usr/bin/systemd-creds"
)

func unitName(id string) string { return credName + "-" + id + ".service" }

// canCreds needs systemd 250, which has brought the tool.
func canCreds() bool {
	_, err := os.Stat(credsTool)
	_, err2 := os.Stat("/run/systemd/system")
	return err == nil && err2 == nil
}

func (creds) Get(id string, _ *Meta, _ bool) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join("/run/credentials", unitName(id), credName))
	if err == nil {
		return parseKey(b)
	}
	if _, serr := os.Stat(filepath.Join(unitDir, unitName(id))); serr == nil {
		return nil, ErrLocked // it is about to come, or failed
	}
	return nil, ErrLost
}

func (creds) Put(id string, key []byte, _ *Meta, ask bool) error {
	if !ask {
		return ErrLocked
	}
	exe, err := program()
	if err != nil {
		return err
	}
	args := []string{exe, "helper", "vault", "add", id}
	var out bytes.Buffer
	c := exec.Command(args[0], args[1:]...)
	if os.Geteuid() != 0 {
		tool := "pkexec"
		if Terminal {
			tool = "sudo"
		}
		if _, err := exec.LookPath(tool); err != nil {
			return ErrNone
		}
		c = exec.Command(tool, args...)
	}
	c.Stdin, c.Stderr = strings.NewReader(hex.EncodeToString(key)+"\n"), &out
	if Terminal {
		c.Stderr = io.MultiWriter(&out, os.Stderr) // sudo asks there
	}
	err = c.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) && (ee.ExitCode() == 126 || ee.ExitCode() == 127) && !Terminal {
		if strings.Contains(out.String(), "agent") {
			return ErrNone // this desktop has no password prompt
		}
		return ErrDeclined
	}
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(out.String()))
	}
	return nil
}

// Helper is the administrator's part. It gets the key as input, never as an
// argument, because everybody can see arguments.
func Helper(args []string, in io.Reader) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	if len(args) != 2 || !idRE.MatchString(args[1]) {
		return errors.New("wrong arguments")
	}
	id := args[1]
	uid, err := caller()
	if err != nil {
		return err
	}
	store, unit := filepath.Join(storeDir, credName+"-"+id), filepath.Join(unitDir, unitName(id))
	if b, err := os.ReadFile(unit); err == nil && !strings.Contains(string(b), "\nUser="+uid+"\n") {
		return errors.New("this key belongs to another user")
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	switch args[0] {
	case "add":
		b, err := io.ReadAll(io.LimitReader(in, 1000))
		if err != nil {
			return err
		}
		if _, err := parseKey(b); err != nil {
			return err
		}
		if err := os.MkdirAll(storeDir, 0o700); err != nil {
			return err
		}
		c := exec.Command(credsTool, "encrypt", "--with-key=host", "--name="+credName, "-", "-")
		c.Stdin = bytes.NewReader(bytes.TrimSpace(b))
		var out, msg bytes.Buffer
		c.Stdout, c.Stderr = &out, &msg
		if err := c.Run(); err != nil {
			return fmt.Errorf("systemd-creds: %w: %s", err, strings.TrimSpace(msg.String()))
		}
		if err := WriteFile(store, out.Bytes()); err != nil {
			return err
		}
		if err := WriteFile(unit, []byte(unitText(id, uid))); err != nil {
			return err
		}
		if err := os.Chmod(unit, 0o644); err != nil {
			return err
		}
		if err := errors.Join(systemctl("daemon-reload"), systemctl("enable", unitName(id)), systemctl("restart", unitName(id))); err != nil {
			systemctl("disable", unitName(id))
			return errors.Join(err, os.Remove(unit), os.Remove(store), systemctl("daemon-reload"))
		}
		return nil
	case "remove":
		systemctl("disable", "--now", unitName(id))
		err := errors.Join(gone(os.Remove(unit)), gone(os.Remove(store)))
		return errors.Join(err, systemctl("daemon-reload"))
	}
	return errors.New("wrong arguments")
}

func gone(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// caller is the user who has asked for the administrator's rights. pkexec and
// sudo tell that themselves.
func caller() (string, error) {
	for _, name := range []string{"PKEXEC_UID", "SUDO_UID"} {
		if s := os.Getenv(name); s != "" {
			if _, err := strconv.ParseUint(s, 10, 32); err != nil {
				return "", err
			}
			if _, err := user.LookupId(s); err != nil {
				return "", err
			}
			return s, nil
		}
	}
	return "0", nil
}

func unitText(id, uid string) string {
	return `[Unit]
Description=Netmost: the key of saved passwords
Before=systemd-user-sessions.service

[Service]
Type=oneshot
RemainAfterExit=yes
User=` + uid + `
LoadCredentialEncrypted=` + credName + `:` + filepath.Join(storeDir, credName+"-"+id) + `
ExecStart=/bin/true

[Install]
WantedBy=multi-user.target
`
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %w: %s", args[0], err, bytes.TrimSpace(out))
	}
	return nil
}
