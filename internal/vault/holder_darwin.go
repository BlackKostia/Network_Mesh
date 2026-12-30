package vault

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"network-mesh/internal/elevate"
	"network-mesh/internal/launchd"
)

// quietBoot says whether the place for the time before sign-in is there without
// a question. Here it takes the administrator's password.
const quietBoot = false

const (
	bootName = "boot"
	// Apple's own tool. The Keychain ties an entry to the program that has made
	// it, by its signature. Ours has none from Apple, so after each update
	// macOS would take it for a stranger.
	tool        = "/usr/bin/security"
	itemName    = "Netmost"
	systemChain = "/Library/Keychains/System.keychain"
	pipeDir     = "/var/run/netmost-key"
	shareDir    = "/var/db/netmost-key" // only root reads it
)

func systemHolders(service bool) []Holder {
	if service {
		return []Holder{pipe{}} // the user's Keychain opens only with a sign-in
	}
	return []Holder{keychain{}, pipe{}}
}

// security runs the tool with a command as input, because everybody can see
// arguments.
func security(ask bool, commands string, args ...string) (string, error) {
	limit := 20 * time.Second
	if ask {
		limit = 3 * time.Minute // macOS may ask for the password of the Keychain
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c := exec.CommandContext(ctx, tool, args...)
	var out, msg bytes.Buffer
	c.Stdin, c.Stdout, c.Stderr = strings.NewReader(commands), &out, &msg
	err := c.Run()
	if ctx.Err() != nil {
		return "", ErrLocked
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		switch ee.ExitCode() {
		case 44: // errSecItemNotFound
			return "", ErrLost
		case 36, 51: // no question is possible, or the Keychain is locked
			return "", ErrLocked
		case 128: // the user has pressed Cancel
			return "", ErrDeclined
		}
		return "", fmt.Errorf("security: %w: %s", err, strings.TrimSpace(msg.String()))
	}
	if err == nil && strings.Contains(msg.String(), "returned -") { // a command from the input that failed
		return "", fmt.Errorf("security: %s", strings.TrimSpace(msg.String()))
	}
	return out.String(), err
}

// keychain is the login Keychain of the user.
type keychain struct{}

func (keychain) Name() string { return "keychain" }

func (keychain) Get(id string, _ *Meta, ask bool) ([]byte, error) {
	out, err := security(ask, "", "find-generic-password", "-s", itemName, "-a", id, "-w")
	if err != nil {
		return nil, err
	}
	return parseKey([]byte(out))
}

func (keychain) Put(id string, key []byte, _ *Meta, ask bool) error {
	_, err := security(ask, addCommand(id, key, ""), "-i")
	return err
}

func addCommand(id string, key []byte, chain string) string {
	return "add-generic-password -U -s " + itemName + " -a " + id + " -D \"key of saved passwords\" -w " + hex.EncodeToString(key) + " " + chain + "\n"
}

func parseKey(b []byte) ([]byte, error) {
	key, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(key) != 32 {
		return nil, ErrDamaged
	}
	return key, nil
}

// pipe is for the service, which starts before anybody signs in. The System
// Keychain has one half of the key and a file of root the other: any account may
// ask Apple's tool for an entry of the System Keychain that this tool has made.
// Neither half says anything about the key. A small job of the system hands both
// to the user through a pipe.
type pipe struct{}

func (pipe) Name() string { return bootName }

func jobLabel(id string) string { return launchd.BundleID + ".key." + id }

func (pipe) Get(id string, _ *Meta, _ bool) ([]byte, error) {
	if _, err := os.Stat(launchd.DaemonFile(jobLabel(id))); err != nil {
		return nil, ErrLost
	}
	// Without waiting for the other side, which may never come.
	name := filepath.Join(pipeDir, id)
	fd, err := unix.Open(name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrLocked
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFIFO {
		return nil, ErrLocked
	}
	var got []byte
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); {
		b := make([]byte, 200)
		n, err := unix.Read(fd, b)
		if n > 0 {
			got = append(got, b[:n]...)
			// Another process of the user may read at the same time and take a part.
			if line, _, ok := strings.Cut(string(got), "\n"); ok {
				if key, err := joinHalves(line); err == nil {
					return key, nil
				}
				got = nil
			}
			continue
		}
		if err != nil && !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.EINTR) {
			return nil, err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil, ErrLocked
}

func (pipe) Put(id string, key []byte, _ *Meta, ask bool) error {
	if !ask {
		return ErrLocked
	}
	exe, err := program()
	if err != nil {
		return err
	}
	text := hex.EncodeToString(key) + "\n"
	if Terminal && os.Geteuid() != 0 {
		c := exec.Command("/usr/bin/sudo", exe, "helper", "vault", "add", id)
		c.Stdin, c.Stdout, c.Stderr = strings.NewReader(text), os.Stdout, os.Stderr
		return c.Run()
	}
	// The question of macOS passes no input on, so the key goes through a pipe.
	dir, err := os.MkdirTemp("", "netmost-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "key")
	if err := unix.Mkfifo(name, 0o600); err != nil {
		return err
	}
	// Open for both directions, so that this side never waits.
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		return err
	}
	_, err = elevate.Run(exe, "helper", "vault", "add", id, name)
	if errors.Is(err, elevate.ErrDeclined) {
		return ErrDeclined
	}
	return err
}

// Helper is the administrator's part. The last argument is a pipe with the
// key; without it the key is the input.
func Helper(args []string, in io.Reader) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	if len(args) == 1 && args[0] == "clear" { // the program is being removed
		l, _ := os.ReadDir(shareDir)
		var err error
		for _, e := range l {
			if idRE.MatchString(e.Name()) {
				err = errors.Join(err, removeKey(e.Name()))
			}
		}
		return errors.Join(err, os.RemoveAll(shareDir), os.RemoveAll(pipeDir))
	}
	if len(args) < 2 || !idRE.MatchString(args[1]) {
		return errors.New("wrong arguments")
	}
	id := args[1]
	switch args[0] {
	case "add":
		uid := os.Getenv("SUDO_UID")
		if len(args) > 2 {
			fd, err := unix.Open(args[2], unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				return err
			}
			f := os.NewFile(uintptr(fd), "key")
			defer f.Close()
			var st unix.Stat_t
			if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFIFO {
				return errors.New("not a pipe")
			}
			in, uid = f, strconv.Itoa(int(st.Uid)) // the key belongs to whoever has made the pipe
		}
		b := make([]byte, 65)
		if _, err := io.ReadFull(in, b); err != nil {
			return err
		}
		key, err := parseKey(b)
		if err != nil {
			return err
		}
		if _, err := user.LookupId(uid); err != nil {
			return err
		}
		half := make([]byte, len(key))
		rand.Read(half) // never fails
		if err := os.MkdirAll(shareDir, 0o700); err != nil {
			return err
		}
		share := filepath.Join(shareDir, id)
		before, _ := os.ReadFile(share)
		if err := WriteFile(share, []byte(hex.EncodeToString(half)+"\n")); err != nil {
			return err
		}
		subtle.XORBytes(key, key, half)
		if _, err := security(false, addCommand(id, key, systemChain), "-i"); err != nil {
			// The entry that was there needs its own half.
			if before == nil {
				return errors.Join(err, os.Remove(share))
			}
			return errors.Join(err, WriteFile(share, before))
		}
		job := launchd.Job{Label: jobLabel(id), Keep: "always", Args: []string{"/bin/sh", "-c", jobScript(id, uid)}}
		if err := launchd.Stop(job.Label); err != nil {
			return err
		}
		os.Remove(filepath.Join(pipeDir, id)) // nobody writes into the old one any more
		if err := job.Install(); err != nil {
			return errors.Join(err, launchd.Remove(job.Label))
		}
		for range 50 { // until the pipe is there
			if _, err := os.Stat(filepath.Join(pipeDir, id)); err == nil {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
		return errors.New("the job for the key does not start")
	case "remove":
		return removeKey(id)
	}
	return errors.New("wrong arguments")
}

func removeKey(id string) error {
	err := launchd.Remove(jobLabel(id))
	os.Remove(filepath.Join(pipeDir, id))
	os.Remove(filepath.Join(shareDir, id))
	security(false, "", "delete-generic-password", "-s", itemName, "-a", id, systemChain)
	return err
}

func joinHalves(line string) ([]byte, error) {
	b, err := hex.DecodeString(strings.TrimSpace(line))
	if err != nil || len(b) != 64 {
		return nil, ErrDamaged
	}
	key := make([]byte, 32)
	subtle.XORBytes(key, b[:32], b[32:])
	return key, nil
}

// jobScript has only Apple's tools, so nobody but root can change what runs.
// The shell waits at the pipe until somebody reads. The pipe gets its name only
// once it belongs to the user, who may look for it at any moment.
func jobScript(id, uid string) string {
	p := pipeDir + "/" + id
	made := p + ".new"
	return "umask 077; /bin/mkdir -p " + pipeDir + " && /bin/chmod 711 " + pipeDir + " && /bin/rm -f " + made + " && /usr/bin/mkfifo -m 400 " + made + " && /usr/sbin/chown " + uid + " " + made + " && /bin/mv -f " + made + " " + p +
		" || exit 1; while :; do printf '%s%s\\n' \"$(" + tool + " find-generic-password -s " + itemName + " -a " + id + " -w " + systemChain + ")\" \"$(/bin/cat " + shareDir + "/" + id + ")\" > " + p + "; /bin/sleep 0.2; done"
}
