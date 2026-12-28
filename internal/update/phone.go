package update

import (
	"context"
	"runtime"
	"strings"
)

// repoAPI and repoFiles are where the versions of the program are.
const (
	repoAPI   = "https://api.github.com/repos/BlackKostia/Network_Mesh/"
	repoFiles = "https://github.com/BlackKostia/Network_Mesh/releases/download/"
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

// URL is where the browser gets the file. The signature does not cover the
// address in GitHub's answer, so that one counts only in tests. Otherwise a
// changed answer could bring an app with another name, which Android would
// install without comparing keys.
func (r *Release) URL() string {
	if strings.HasPrefix(latestURL, repoAPI) {
		return repoFiles + "v" + r.Version + "/" + r.asset.Name
	}
	return r.asset.URL
}

// Size is how many bytes that is.
func (r *Release) Size() int64 { return r.asset.Size }
