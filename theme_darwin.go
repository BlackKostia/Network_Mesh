//go:build !headless

package main

/*
void macTheme(int);
*/
import "C"

import "context"

// systemDark is nil, because the web view follows the system by itself.
func systemDark() *bool { return nil }

// applyTheme colors the title bar and the system's dialogs.
func applyTheme(_ context.Context, chosen string, _ bool) {
	C.macTheme(map[string]C.int{"light": 1, "dark": 2}[chosen])
}
