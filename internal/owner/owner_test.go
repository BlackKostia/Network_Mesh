package owner

import (
	"bufio"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

// Run as another account, the test binary only connects.
func TestMain(m *testing.M) {
	if a := os.Getenv("OWNER_CONNECT"); a != "" {
		os.Stdout.WriteString(greeting(a))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func greeting(addr string) string {
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return err.Error()
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	s, _ := bufio.NewReader(c).ReadString('\n')
	return s
}

func serve(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for own := Only(ln); ; {
			c, err := own.Accept()
			if err != nil {
				return
			}
			io.WriteString(c, "hello\n")
			c.Close()
		}
	}()
	return ln.Addr().String()
}

func TestOwn(t *testing.T) {
	a := serve(t)
	_, port, _ := net.SplitHostPort(a)
	for _, a := range []string{a, "[::ffff:127.0.0.1]:" + port} {
		for range 20 {
			if s := greeting(a); s != "hello\n" {
				t.Fatalf("%s: %q", a, s)
			}
		}
	}
	// The tables must really have named the socket.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if uid := os.Getuid(); uid != 0 && !mine(addr(c.LocalAddr()), addr(c.RemoteAddr())) {
		t.Error("does not know its own socket")
	}
	if f := addr(c.LocalAddr()); os.Getuid() > 0 && mine(f, f) {
		t.Error("takes a connection that does not exist")
	}
}

// Another account asks, with the help of sudo as on the machines of GitHub.
func TestStranger(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 || exec.Command("sudo", "-n", "true").Run() != nil {
		t.Skip("needs an ordinary user who may use sudo")
	}
	a := serve(t)
	bin, err := os.CreateTemp("/tmp", "owner") // others cannot open the folder of the tests
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(bin.Name())
	src, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if _, err := io.Copy(bin, src); err != nil {
		t.Fatal(err)
	}
	bin.Close()
	os.Chmod(bin.Name(), 0o755)
	for user, want := range map[string]string{"#0": "hello\n", "#4242": ""} {
		cmd := exec.Command("sudo", "-n", "-u", user, "env", "OWNER_CONNECT="+a, bin.Name())
		if user != "#0" {
			// sudo refuses numbers without an account.
			cmd = exec.Command("sudo", "-n", "perl", "-e", `$) = "4242 4242"; $( = 4242; $< = $> = 4242; $ENV{OWNER_CONNECT} = shift; exec @ARGV`, a, bin.Name())
		}
		out, err := cmd.Output()
		if err != nil || string(out) != want {
			t.Errorf("%s: %q %v, want %q", user, out, err, want)
		}
	}
}
