// Package update finds new versions of the program on GitHub and installs
// them.
package update

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"network-mesh/internal/config"
)

// Tests replace it, and so do builds of the Android app that its checks throw
// away. No release does.
var latestURL = "https://api.github.com/repos/BlackKostia/Network_Mesh/releases/latest"

const maxSize = 300 << 20

// Release is a newer version.
type Release struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	Page    string `json:"page"`
	// CanInstall is false if this copy was not installed, or the version has no
	// installer for this system.
	CanInstall bool `json:"canInstall"`

	asset asset
	// Got is called with every downloaded piece, if it is set.
	Got func(n int) `json:"-"`

	// proof is what the administrator's part checks the installer against, see
	// digestOf.
	proof []byte
}

type asset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Network_Mesh")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if r.StatusCode != http.StatusOK {
		r.Body.Close()
		return nil, &statusError{r.StatusCode, r.Status}
	}
	return r, nil
}

type statusError struct {
	code int
	text string
}

func (e *statusError) Error() string { return "server says " + e.text }

// newer reports whether version a comes after b.
func newer(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range 3 {
		var n, m int
		if i < len(x) {
			n, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			m, _ = strconv.Atoi(y[i])
		}
		if c := cmp.Compare(n, m); c != 0 {
			return c > 0
		}
	}
	return false
}

// Check returns the latest release if it is newer than current, else nil.
func Check(ctx context.Context, current, exe string) (*Release, error) {
	r, err := find(ctx, current, installerName)
	if r != nil {
		r.CanInstall = r.CanInstall && installed(exe)
	}
	return r, err
}

// find looks for a newer version. CanInstall says that it has the file that name
// returns, and that this file is signed.
func find(ctx context.Context, current string, name func(version string) string) (*Release, error) {
	r, err := get(ctx, latestURL)
	var se *statusError
	if errors.As(err, &se) && se.code == http.StatusNotFound {
		return nil, nil // nothing has been published
	}
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	var in struct {
		Tag    string  `json:"tag_name"`
		Body   string  `json:"body"`
		Page   string  `json:"html_url"`
		Assets []asset `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&in); err != nil {
		return nil, err
	}
	v := strings.TrimPrefix(in.Tag, "v")
	if !newer(v, current) {
		return nil, nil
	}
	out := &Release{Version: v, Notes: in.Body, Page: in.Page}
	var sum string
	if len(trusted) > 0 {
		s, proof, err := signature(ctx, v, in.Assets)
		if err != nil {
			return nil, err
		}
		sum, out.proof = s.Sums[name(v)], proof
	}
	for _, a := range in.Assets {
		if a.Name != name(v) {
			continue
		}
		if len(trusted) == 0 {
			sum, out.proof = a.Digest, []byte(a.Digest)
		}
		if digestRE.MatchString(sum) {
			a.Digest = sum
			out.asset, out.CanInstall = a, true
		}
	}
	return out, nil
}

// signature gets the signature of version v and checks it.
func signature(ctx context.Context, v string, assets []asset) (Signed, []byte, error) {
	i := slices.IndexFunc(assets, func(a asset) bool { return a.Name == SignatureName(v) })
	if i < 0 {
		// The developer signs a little later than GitHub publishes.
		return Signed{}, nil, &config.Error{Code: "update_unsigned", Detail: v}
	}
	r, err := get(ctx, assets[i].URL)
	if err != nil {
		return Signed{}, nil, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, maxSignature))
	if err != nil {
		return Signed{}, nil, err
	}
	s, err := Verify(b, trusted)
	if err == nil && s.Version != v {
		err = &config.Error{Code: "update_forged"}
	}
	return s, b, err
}

// Download fetches the installer into dir, checks it and returns its path.
func (r *Release) Download(ctx context.Context, dir string) (string, error) {
	if !r.CanInstall {
		return "", errors.New("no installer for this copy")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// Installers of earlier updates are of no use any more.
	old, _ := filepath.Glob(filepath.Join(dir, "network-mesh*"))
	for _, f := range old {
		os.Remove(f)
	}
	res, err := get(ctx, r.asset.URL)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	path := filepath.Join(dir, r.asset.Name)
	return path, saveChecked(path, &counted{res.Body, r.Got}, r.asset.Digest)
}

type counted struct {
	io.Reader
	got func(n int)
}

func (c *counted) Read(b []byte) (int, error) {
	n, err := c.Reader.Read(b)
	if c.got != nil {
		c.got(n)
	}
	return n, err
}

// saveChecked writes a new file and keeps it only if it has the digest.
func saveChecked(path string, from io.Reader, digest string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, sum), io.LimitReader(from, maxSize))
	err = errors.Join(err, f.Close())
	if got := "sha256:" + hex.EncodeToString(sum.Sum(nil)); err == nil && got != digest {
		err = fmt.Errorf("the downloaded file is damaged (%s instead of %s)", got, digest)
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

// takeOver copies the installer at path into dir, which only the administrator
// can change, if arg proves that it is a newer version than current. Before
// that, it is in a folder of the user, where any program of the user can change
// it until the last moment.
func takeOver(dir, name, path, arg, current string) (string, error) {
	proof, err := proofOf(arg)
	if err != nil {
		return "", err
	}
	digest, err := digestOf(proof, current)
	if err != nil {
		return "", err
	}
	file := filepath.Join(dir, name)
	return file, copyChecked(file, path, digest)
}

func copyChecked(to, from, digest string) error {
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	return saveChecked(to, f, digest)
}
