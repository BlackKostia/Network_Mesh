package steer

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/sys/windows/registry"
)

func TestLabAsked(t *testing.T) {
	if os.Getenv("NM_LAB") == "" {
		t.Skip()
	}
	self, _ := os.Executable()
	image, _ := os.ReadFile(self)
	dir := `C:\asked`
	os.MkdirAll(dir, 0o755)
	run := func(who, do string) string {
		f := filepath.Join(dir, who+".exe")
		if _, err := os.Stat(f); err != nil {
			os.WriteFile(f, image, 0o755)
		}
		c := exec.Command(f)
		c.Env = append(os.Environ(), "NM_STEER_DO="+do)
		s := time.Now()
		out, err := c.CombinedOutput()
		return fmt.Sprint(strings.TrimSpace(string(out)), " ", err, " ", time.Since(s).Round(time.Millisecond))
	}
	t.Log(ps(t, "Get-DnsClientServerAddress | Out-String; ipconfig /all | Out-String; Get-DnsClientNrptPolicy -Effective | Out-String"))
	local := func(when string) {
		t.Helper()
		t.Log(when, ps(t, `pktmon filter remove | Out-Null; pktmon filter add -p 5355 | Out-Null; pktmon filter add -p 5353 | Out-Null; pktmon filter add -p 137 | Out-Null
pktmon start --capture --pkt-size 0 --file-name C:\asked\p.etl | Out-Null
foreach ($n in 'nmprinter','nmprinter.local','nmnas.lan') { $s = Get-Date; ping -n 1 -w 100 $n | Out-String; "$n took $((Get-Date) - $s)" }
pktmon stop | Out-Null; pktmon etl2txt C:\asked\p.etl -o C:\asked\p.txt -v 3 | Out-Null
Select-String -Path C:\asked\p.txt -Pattern '5355|5353|\.137' | ForEach-Object { ($_.Line.Trim() -replace '^.*(IP6? )','$1') } | Sort-Object | Group-Object | ForEach-Object { "$($_.Count) $($_.Name)" } | Select-Object -First 25 | Out-String`))
	}
	local("BEFORE")
	const at = "127.99.77.53"
	pc, err := net.ListenPacket("udp4", at+":53")
	if err != nil {
		t.Fatal(err)
	}
	a, err := Ask()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var up string
	out := ps(t, "(Get-DnsClientServerAddress -AddressFamily IPv4 | Where-Object ServerAddresses | Select-Object -First 1).ServerAddresses[0]")
	up = strings.TrimSpace(out)
	t.Log("usual server", up, netip.MustParseAddr(up))
	var mu sync.Mutex
	var log []string
	var took []time.Duration
	unknown := 0
	rcode := dnsmessage.RCode(0)
	serve := func() {
		b := make([]byte, 4096)
		for {
			n, from, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			q := slices.Clone(b[:n])
			go func() {
				var m dnsmessage.Message
				if m.Unpack(q) != nil {
					return
				}
				s := time.Now()
				name := m.Questions[0].Name.String()
				who, ok := a.Who(name, 500*time.Millisecond)
				d := time.Since(s)
				var l []string
				for _, w := range who {
					l = append(l, filepath.Base(w.Path))
				}
				slices.Sort(l)
				mu.Lock()
				took = append(took, d)
				if len(l) == 0 {
					unknown++
				}
				if len(log) < 400 {
					log = append(log, fmt.Sprint(name, " ", m.Questions[0].Type, " ", slices.Compact(l), " ", ok, " ", d))
				}
				code := rcode
				mu.Unlock()
				if code != 0 || strings.Contains(name, "nmprinter") || strings.Contains(name, "nmnas") {
					m.Header.Response, m.Header.RCode = true, max(code, dnsmessage.RCodeNameError)
					m.Additionals = nil
					r, _ := m.Pack()
					pc.WriteTo(r, from)
					return
				}
				c, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(context.Background(), "udp", up+":53")
				if err != nil {
					return
				}
				defer c.Close()
				c.SetDeadline(time.Now().Add(3 * time.Second))
				c.Write(q)
				r := make([]byte, 4096)
				if n, err := c.Read(r); err == nil {
					pc.WriteTo(r[:n], from)
				}
			}()
		}
	}
	go serve()
	show := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		slices.Sort(took)
		if len(took) > 0 {
			t.Logf("%s: %d questions, %d of nobody, telling took %v median %v most", what, len(took), unknown, took[len(took)/2], took[len(took)-1])
		}
		for _, l := range log[:min(40, len(log))] {
			t.Log("   ", l)
		}
		log, took, unknown = nil, nil, 0
	}
	times := func(what string) {
		s := time.Now()
		var wg sync.WaitGroup
		for _, who := range []string{"a", "b"} {
			wg.Go(func() {
				var l []string
				for i := range 60 {
					l = append(l, fmt.Sprintf("name %s-%s-%d.github.io", what, who, i))
				}
				o := run(who, strings.Join(l, ";"))
				t.Log(what, who, strings.Count(o, "error"), "errors")
			})
		}
		wg.Wait()
		t.Log(what, "120 names", time.Since(s))
	}
	times("plain")
	const base = `SYSTEM\CurrentControlSet\Services\Dnscache\Parameters\DnsPolicyConfig`
	const id = `\{6f1d4a52-90c3-4b7e-a15c-2e770b93d9aa}`
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, base+id, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	k.SetDWordValue("Version", 1)
	k.SetStringsValue("Name", []string{"."})
	k.SetStringValue("GenericDNSServers", at)
	k.SetDWordValue("ConfigOptions", 8)
	k.Close()
	again := func() {
		t.Log(ps(t, "sc.exe control Dnscache paramchange | Select-Object -Last 3 | Out-String; ipconfig /flushdns | Out-Null; Start-Sleep 2; Get-DnsClientNrptPolicy -Effective | Format-List Namespace,NameServers | Out-String"))
	}
	again()
	defer func() { registry.DeleteKey(registry.LOCAL_MACHINE, base+id); again() }()
	time.Sleep(time.Second)
	t.Log(run("a", "name example.com"), run("b", "name example.org"), run("other", "name one.one.one.one"))
	show("first")
	times("ruled")
	show("many")
	t.Log(ps(t, "curl.exe -sS -o NUL -w '%{http_code}' https://www.wikipedia.org; (Invoke-WebRequest -UseBasicParsing https://www.kernel.org).StatusCode; nslookup example.net 2>&1 | Out-String; (Resolve-DnsName -Type MX github.com | Out-String); (New-Object Net.WebClient).DownloadString('http://neverssl.com').Length"))
	t.Log(ps(t, "& 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe' --headless=new --no-first-run --user-data-dir=C:\\asked\\chrome --dump-dom https://www.python.org | Measure-Object -Character | Out-String"))
	show("programs of Windows, and Chrome")
	local("AFTER")
	show("local names")
	time.Sleep(5 * time.Second)
	mu.Lock()
	rcode = dnsmessage.RCodeServerFailure
	mu.Unlock()
	t.Log("refused by us:", run("a", "name fail1.example.com"))
	mu.Lock()
	rcode = dnsmessage.RCodeRefused
	mu.Unlock()
	t.Log("refused:", run("a", "name fail2.example.com"))
	show("refused")
	pc.Close()
	t.Log("nobody answers at ours:", run("a", "name example.edu"))
}
