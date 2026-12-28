package update

import (
	"context"
	"runtime"
)

// PhoneApp is the file of a version for Android phones with this processor.
func PhoneApp(version string) string {
	arch := runtime.GOARCH
	if arch == "arm" {
		arch = "arm32" // so that nobody takes it for the usual one
	}
	return "network-mesh-" + version + "-android-" + arch + ".apk"
}

// CheckPhone is Check for the Android app. A version without a file for this
// phone does not count. Android itself installs the file, and only if it has the
// same key as the installed app.
func CheckPhone(ctx context.Context, current string) (*Release, error) {
	r, err := find(ctx, current, PhoneApp)
	if err != nil || r == nil || !r.CanInstall {
		return nil, err
	}
	return r, nil
}

// URL is where the browser gets the file.
func (r *Release) URL() string { return r.asset.URL }

// Size is how many bytes that is.
func (r *Release) Size() int64 { return r.asset.Size }
