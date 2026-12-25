package netsetup

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/tailscale/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"golang.zx2c4.com/wintun"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
	pinned "tailscale.com/tsconst/wintun"

	"network-mesh/internal/elevate"
)

// Only the administrator can open an adapter in Windows. So a small service
// holds it and passes its packets to the app through a named pipe that only
// this user can open. The service decides nothing: it reads its plan from a
// part of the registry that only administrators can write.
const (
	serviceName = "NetworkMeshNet"
	pipeName    = `\\.\pipe\NetworkMeshNet`
	planKey     = `SOFTWARE\Network_Mesh`
	planValue   = "Net"
	mtu         = 1500
)

type applied struct {
	SID  string `json:"sid"` // who may use the adapter
	Plan Plan   `json:"plan"`
}

func readApplied() (a applied, err error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, planKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return a, err
	}
	defer k.Close()
	s, _, err := k.GetStringValue(planValue)
	if err == nil {
		err = json.Unmarshal([]byte(s), &a)
	}
	return a, err
}

func mySID() string {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return ""
	}
	return u.User.Sid.String()
}

// serviceSID is the account of a service, which Windows makes from its name.
func serviceSID(name string) string {
	var b []byte
	for _, c := range utf16.Encode([]rune(strings.ToUpper(name))) {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	sum := sha1.Sum(b)
	out := "S-1-5-80"
	for i := 0; i < len(sum); i += 4 {
		out += fmt.Sprintf("-%d", binary.LittleEndian.Uint32(sum[i:]))
	}
	return out
}

// appService runs the app itself in the background, if the user wants that.
var appService = serviceSID("TailscaleMany")

// Supported reports whether this system can carry out plans.
func Supported() bool { return true }

// Applied returns the plan that is in effect for this user.
func Applied() Plan {
	a, err := readApplied()
	if me := mySID(); err != nil || a.SID != me && me != appService {
		return Plan{}
	}
	return a.Plan
}

// NeedsRedirect is about low ports, which anybody may open in Windows.
func NeedsRedirect(uint16) bool { return false }

func validIface(name string) bool {
	return name != "" && len(name) <= 256 && !strings.ContainsFunc(name, func(r rune) bool { return r < ' ' })
}

// protected reports whether only administrators can replace exe.
func protected(exe string) bool {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	return err == nil && strings.HasPrefix(strings.ToLower(filepath.Clean(exe)), strings.ToLower(dir)+`\`)
}

// Request asks for the administrator's confirmation and applies the plan.
func Request(exe string, plan Plan) error {
	if !protected(exe) {
		return ErrNotInstalled
	}
	b, err := json.Marshal(applied{mySID(), plan})
	if err != nil {
		return err
	}
	_, err = elevate.Run(exe, "helper", "net", base64.StdEncoding.EncodeToString(b))
	return err
}

// RequestSudo is Request for a terminal.
func RequestSudo(exe string, plan Plan) error { return Request(exe, plan) }

// HelperArg replaces the plan in effect. It runs as administrator.
func HelperArg(arg string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if !protected(exe) {
		return ErrNotInstalled
	}
	var a applied
	if arg != "remove" { // which the uninstaller says
		b, err := base64.StdEncoding.DecodeString(arg)
		if err != nil {
			return err
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&a); err != nil {
			return err
		}
		if _, err := windows.StringToSid(a.SID); err != nil {
			return err
		}
		if err := a.Plan.Check(); err != nil {
			return err
		}
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if err := removeService(m); err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, planKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	if a.Plan.Empty() {
		if err := k.DeleteValue(planValue); !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := fetchDriver(filepath.Join(filepath.Dir(exe), "wintun.dll")); err != nil {
		return fmt.Errorf("network driver: %w", err)
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := k.SetStringValue(planValue, string(b)); err != nil {
		return err
	}
	s, err := m.CreateService(serviceName, exe, mgr.Config{
		DisplayName: "Network_Mesh adapter",
		Description: "Virtual network adapter for the bridges of Network_Mesh",
		StartType:   mgr.StartAutomatic,
	}, "netservice")
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 5 * time.Second}}, 86400); err != nil {
		return err
	}
	if err := s.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
		return err
	}
	if err := s.Start(); err != nil {
		return err
	}
	// The plan is in effect once the adapter is there.
	for range 60 {
		time.Sleep(250 * time.Millisecond)
		if _, err := net.InterfaceByName(Device); err == nil {
			return nil
		}
	}
	k.DeleteValue(planValue)
	return errors.Join(errors.New("the network adapter did not appear"), removeService(m))
}

func removeService(m *mgr.Mgr) error {
	s, err := m.OpenService(serviceName)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if err != nil {
		return err
	}
	s.Control(svc.Stop)
	for range 60 {
		if st, err := s.Query(); err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	err = s.Delete()
	s.Close()
	// Deletion completes when the last handle is closed.
	for range 40 {
		s, oerr := m.OpenService(serviceName)
		if oerr != nil {
			break
		}
		s.Close()
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// fetchDriver gets the signed driver from its author, unless it is there. Its
// checksum is part of this program.
func fetchDriver(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", pinned.URL, nil)
	if err != nil {
		return err
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != pinned.SHA256 {
		return fmt.Errorf("the file from %s is not the expected one (%s)", pinned.URL, r.Status)
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return err
	}
	f, err := z.Open(pinned.DLLZipPath(runtime.GOARCH))
	if err != nil {
		return err
	}
	defer f.Close()
	if b, err = io.ReadAll(f); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// OpenAdapter connects this process to the adapter.
func OpenAdapter() (io.ReadWriteCloser, error) {
	wait := 3 * time.Second
	c, err := winio.DialPipe(pipeName, &wait)
	if err != nil {
		return nil, err
	}
	return newFrames(c), nil
}

// RunService holds the adapter until Windows stops the service.
func RunService() error { return svc.Run(serviceName, handler{}) }

type handler struct{}

func (handler) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.StartPending, WaitHint: 30000}
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() { done <- hold(stop) }()
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case err := <-done:
			return err != nil, 1
		case r := <-req:
			switch r.Cmd {
			case svc.Interrogate:
				st <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				st <- svc.Status{State: svc.StopPending, WaitHint: 10000}
				close(stop)
				<-done
				return false, 0
			}
		}
	}
}

// adapterID stays the same, so that Windows recognizes the adapter.
var adapterID = windows.GUID{Data1: 0x6f1d4a52, Data2: 0x90c3, Data3: 0x4b7e, Data4: [8]byte{0xa1, 0x5c, 0x2e, 0x77, 0x0b, 0x93, 0xd8, 0x46}}

func hold(stop <-chan struct{}) error {
	a, err := readApplied()
	if err != nil {
		return err
	}
	if err := a.Plan.Check(); err != nil {
		return err
	}
	ad, err := wintun.CreateAdapter(Device, "Network_Mesh", &adapterID)
	if err != nil {
		return err
	}
	defer ad.Close()
	luid := winipcfg.LUID(ad.LUID())
	addr, err := netip.ParsePrefix(a.Plan.Addr)
	if err != nil {
		return err
	}
	if err := luid.SetIPAddressesForFamily(windows.AF_INET, []netip.Prefix{addr}); err != nil {
		return err
	}
	if err := retry(func() error { return setInterface(luid, len(a.Plan.Forward) > 0) }); err != nil {
		return err
	}
	defer forward(a.Plan.Forward)()
	session, err := ad.StartSession(1 << 22)
	if err != nil {
		return err
	}
	defer session.End()

	// Only the user's account and that of the app's own service.
	ln, err := winio.ListenPipe(pipeName, &winio.PipeConfig{
		SecurityDescriptor: fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GRGW;;;%s)(A;;GRGW;;;%s)", a.SID, appService),
		InputBufferSize:    1 << 17, OutputBufferSize: 1 << 17,
	})
	if err != nil {
		return err
	}
	allowed := []netip.Prefix{addr.Masked()}
	var routes []netip.Prefix
	for _, r := range a.Plan.Routes {
		p, err := netip.ParsePrefix(r)
		if err != nil {
			return err
		}
		routes = append(routes, p)
	}
	h := &hub{session: session, allowed: append(allowed, routes...)}
	quit := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() { h.fromSystem(quit) })
	wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			h.serve(c, luid, routes)
		}
	})
	<-stop
	close(quit)
	ln.Close()
	h.drop()
	wg.Wait()
	return nil
}

func retry(f func() error) (err error) {
	for range 20 {
		if err = f(); err == nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond) // a new interface takes a moment
	}
	return err
}

func setInterface(luid winipcfg.LUID, forwarding bool) error {
	row, err := luid.IPInterface(windows.AF_INET)
	if err != nil {
		return err
	}
	row.NLMTU = mtu
	row.ForwardingEnabled = forwarding
	row.UseAutomaticMetric = false
	row.Metric = 5
	row.SitePrefixLength = 0 // Windows refuses its own value
	return row.Set()
}

// forward lets devices of other networks reach the adapter, and returns what
// undoes that.
func forward(names []string) (undo func()) {
	var changed []winipcfg.LUID
	set := func(luid winipcfg.LUID, on bool) bool {
		row, err := luid.IPInterface(windows.AF_INET)
		if err != nil || row.ForwardingEnabled == on {
			return false
		}
		row.ForwardingEnabled = on
		row.SitePrefixLength = 0
		return row.Set() == nil
	}
	for _, n := range names {
		i, err := net.InterfaceByName(n)
		if err != nil {
			continue // down now
		}
		luid, err := winipcfg.LUIDFromIndex(uint32(i.Index))
		if err == nil && set(luid, true) {
			changed = append(changed, luid)
		}
	}
	return func() {
		for _, l := range changed {
			set(l, false)
		}
	}
}

// hub passes packets between the adapter and the app.
type hub struct {
	session wintun.Session
	allowed []netip.Prefix // where packets of the app may claim to come from

	mu     sync.Mutex
	client *frames
}

func (h *hub) drop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.client != nil {
		h.client.Close()
	}
}

// fromSystem passes on what programs send to the adapter.
func (h *hub) fromSystem(quit <-chan struct{}) {
	for {
		select {
		case <-quit:
			return
		default:
		}
		p, err := h.session.ReceivePacket()
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			windows.WaitForSingleObject(h.session.ReadWaitEvent(), 250)
			continue
		}
		if err != nil {
			return
		}
		h.mu.Lock()
		c := h.client
		h.mu.Unlock()
		if c != nil {
			c.Write(p)
		}
		h.session.ReleaseReceivePacket(p)
	}
}

// serve handles the app until it goes away. The routes exist only meanwhile,
// so that a closed app does not swallow the traffic.
func (h *hub) serve(c net.Conn, luid winipcfg.LUID, routes []netip.Prefix) {
	f := newFrames(c)
	h.mu.Lock()
	h.client = f
	h.mu.Unlock()
	for _, r := range routes {
		luid.AddRoute(r, netip.IPv4Unspecified(), 0)
	}
	buf := make([]byte, 0xffff)
	for {
		n, err := f.Read(buf)
		if err != nil {
			break
		}
		if n < 20 || n > mtu || buf[0]>>4 != 4 {
			continue
		}
		src := netip.AddrFrom4([4]byte(buf[12:16]))
		if !slices.ContainsFunc(h.allowed, func(p netip.Prefix) bool { return p.Contains(src) }) {
			continue
		}
		if p, err := h.session.AllocateSendPacket(n); err == nil { // else it is full
			copy(p, buf[:n])
			h.session.SendPacket(p)
		}
	}
	f.Close()
	h.mu.Lock()
	h.client = nil
	h.mu.Unlock()
	for _, r := range routes {
		luid.DeleteRoute(r, netip.IPv4Unspecified())
	}
}

// Helper is for systems that can pass the plan as input.
func Helper(io.Reader) error { return errors.New("not used on this system") }
