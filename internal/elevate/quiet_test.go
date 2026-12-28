package elevate

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestQuiet(t *testing.T) {
	const me = "S-1-5-21-1-2-3-1001"
	plan := func(sid string) string {
		return base64.StdEncoding.EncodeToString([]byte(`{"sid":"` + sid + `","plan":{}}`))
	}
	guard := func(path string) string {
		b, _ := json.Marshal(map[string]any{"sid": me, "plan": map[string]any{"programs": []any{map[string]any{"path": path, "guard": true}}}})
		return base64.StdEncoding.EncodeToString(b)
	}
	for _, c := range []struct {
		want bool
		args []string
	}{
		{true, []string{"helper", "vpn", "up", "wg:home"}},
		{true, []string{"helper", "vpn", "add", `C:\Users\a\home.conf`}},
		{true, []string{"helper", "vpn", "edit", "wg:home", "00"}},
		{true, []string{"helper", "vpn", "zt"}},
		{true, []string{"helper", "vpn", "zt", "join", "0000000000000001"}},
		{true, []string{"helper", "lock", "set"}},
		{true, []string{"helper", "net", plan(me)}},
		{true, []string{"helper", "net", guard(`C:\Program Files\Game\game.exe`)}},
		{false, []string{"helper", "net", guard(`c:\programdata\Microsoft\Windows Defender\MsMpEng.exe`)}},
		{true, []string{"helper", "net", guard(`D:\Мої ігри\v1.2\a b.exe`)}},
		{false, []string{"helper", "net", guard(`C:\Windows.\x.exe`)}},
		{false, []string{"helper", "net", guard(`C:\ProgramData \x.exe`)}},
		{false, []string{"helper", "net", guard(`C:\a\x.exe:y`)}},
		{false, []string{"helper", "net", guard(`C:\PROGRA~3\x.exe`)}},
		{false, []string{"helper", "net", guard(`\\?\C:\Windows\System32\svchost.exe`)}},
		{true, []string{"install-update", "file", "proof"}},

		{false, nil},
		{false, []string{"helper"}},
		{false, []string{"helper", "vpn"}},
		{false, []string{"helper", "vpn", "keys", "wg:home", "00"}},
		{false, []string{"helper", "vpn", "editall", "wg:home", "00"}},
		{true, []string{"helper", "vpn", "remove", "wg:home"}},
		{false, []string{"helper", "vpn", "removeother", "wg:home"}},
		{false, []string{"helper", "vpn", "alone", "wg:home"}},
		{false, []string{"helper", "vpn", "clear"}},
		{false, []string{"helper", "vpn", "pause"}},
		{false, []string{"helper", "net", "remove"}},
		{false, []string{"helper", "net", plan("S-1-5-21-1-2-3-1002")}},
		{false, []string{"helper", "net", plan("")}},
		{false, []string{"helper", "desktop", "on"}},
		{false, []string{"helper", "quiet", "install"}},
		{false, []string{"helper", "program", "x", "cmd.exe"}},
		{false, []string{"-dir", `C:\Windows`, "service", "install"}},
		{false, []string{"service", "install", "x"}},
	} {
		if got := Quiet(c.args, me); got != c.want {
			t.Errorf("Quiet(%q) = %v", c.args, got)
		}
	}
	if Quiet([]string{"helper", "net", plan("")}, "") {
		t.Error("a plan for nobody")
	}
}

func TestBaseOf(t *testing.T) {
	for path, want := range map[string]string{`C:\Users\a\my home.conf`: "my home.conf", `C:/x/y.conf`: "y.conf", `C:\x\..`: "", `C:\x\y.conf:z`: "", `C:\x\`: ""} {
		if got := baseOf(path); got != want {
			t.Errorf("%s: %q", path, got)
		}
	}
}
