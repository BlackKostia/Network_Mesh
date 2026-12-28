//go:build !headless

package main

import "testing"

func TestTrayListed(t *testing.T) {
	for item, want := range map[string]bool{
		":1.50/StatusNotifierItem": true, ":1.50@/StatusNotifierItem": true, ":1.50": true,
		"org.kde.StatusNotifierItem-7-1/StatusNotifierItem": true,
		":1.5/StatusNotifierItem":                           false, ":1.501/StatusNotifierItem": false, "org.kde.StatusNotifierItem-77-1": false,
	} {
		if trayListed([]string{":1.9/other", item}, ":1.50", 7) != want {
			t.Errorf("%s: want %v", item, want)
		}
	}
}
