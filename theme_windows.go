//go:build !headless

package main

import (
	"context"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// systemDark is nil, because WebView2 follows the system by itself.
func systemDark() *bool { return nil }

// applyTheme colors the title bar.
func applyTheme(ctx context.Context, chosen string, _ bool) {
	switch chosen {
	case "dark":
		runtime.WindowSetDarkTheme(ctx)
	case "light":
		runtime.WindowSetLightTheme(ctx)
	default:
		runtime.WindowSetSystemDefaultTheme(ctx)
	}
}
