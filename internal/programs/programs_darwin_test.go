package programs

import "testing"

func TestApps(t *testing.T) {
	// Every Mac has this one.
	const app = "/System/Applications/Utilities/Terminal.app"
	if got, err := executable(app); err != nil || got != app+"/Contents/MacOS/Terminal" {
		t.Errorf("got %q, %v", got, err)
	}
	for name, want := range map[string]command.Family{"Google Chrome": command.Chromium, "Microsoft Edge": command.Chromium, "Brave Browser": command.Chromium, "firefox": command.Firefox, "Terminal": command.Other} {
		if got := command.FamilyOf(plainName("/Applications/X.app/Contents/MacOS/" + name)); got != want {
			t.Errorf("%s: got %v", name, got)
		}
	}
	t.Log(Installed(""))
}
