//go:build !headless

package main

import (
	"bytes"
	"image/png"
	"os"
	"testing"

	"network-mesh/internal/engine"
)

func TestTrayLooks(t *testing.T) {
	for _, name := range []string{"tray.png", "menubar.png"} {
		b, _ := os.ReadFile("icons/" + name)
		seen := map[string]bool{}
		for _, look := range []string{lookOn, lookOff, lookTodo} {
			out := pngLook(b, look, name == "menubar.png")
			m, err := png.Decode(bytes.NewReader(out))
			if err != nil || m.Bounds().Dx() < 32 || seen[string(out)] {
				t.Errorf("%s %s: %v", name, look, err)
			}
			seen[string(out)] = true
			if d := os.Getenv("LOOKS"); d != "" {
				os.WriteFile(d+"/"+look+"-"+name, out, 0o600)
			}
		}
	}
	ico, _ := os.ReadFile("icons/tray.ico")
	for _, look := range []string{lookOff, lookTodo} {
		out := icoLook(ico, look)
		if len(out) != len(ico) || bytes.Equal(out, ico) || !bytes.Equal(out[:86], ico[:86]) {
			t.Errorf("ico %s: %d bytes of %d", look, len(out), len(ico))
		}
		if d := os.Getenv("LOOKS"); d != "" {
			os.WriteFile(d+"/"+look+".ico", out, 0o600)
		}
	}
	on := engine.ProfileState{State: "on"}
	for want, l := range map[string][]engine.ProfileState{lookOff: {{State: "off"}}, lookOn: {on, {State: "starting"}}, lookTodo: {on, {State: "login"}}} {
		if got := trayLook(engine.State{Profiles: l}, false); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
	if trayLook(engine.State{}, true) != lookOn {
		t.Error("a VPN of the system is not seen")
	}
}
