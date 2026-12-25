package update

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{{"0.10.0", "0.9.9", true}, {"0.7.0", "0.7.0", false}, {"0.6.9", "0.7.0", false}, {"1.0", "0.9.5", true}, {"x", "0.1.0", false}} {
		if newer(tt.a, tt.b) != tt.want {
			t.Errorf("newer(%s, %s)", tt.a, tt.b)
		}
	}
}

func TestCheckAndDownload(t *testing.T) {
	old := trusted
	trusted = nil
	defer func() { trusted = old }()
	file := []byte("package")
	sum := sha256.Sum256(file)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file" {
			w.Write(file)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"tag_name": "v9.1.0", "body": "News", "html_url": "https://x",
			"assets": []map[string]any{{"name": installerName("9.1.0"), "browser_download_url": srv.URL + "/file", "digest": digest}}})
	}))
	defer srv.Close()
	latestURL = srv.URL
	if r, err := Check(t.Context(), "9.1.0", ""); r != nil || err != nil {
		t.Fatal(r, err)
	}
	r, err := Check(t.Context(), "9.0.0", "")
	if err != nil || r.Version != "9.1.0" || r.CanInstall {
		t.Fatal(r, err)
	}
	r.CanInstall = true
	path, err := r.Download(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "package" {
		t.Error("wrong file")
	}
	file = []byte("changed on the way")
	dir := t.TempDir()
	if _, err := r.Download(t.Context(), dir); err == nil {
		t.Error("took a damaged file")
	}
	if e, _ := os.ReadDir(dir); len(e) != 0 {
		t.Error("kept a damaged file")
	}
	latestURL = srv.URL + "/none"
}

func TestCopyChecked(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	sum := sha256.Sum256([]byte("package"))
	digest := "sha256:" + hex.EncodeToString(sum[:])
	os.WriteFile(from, []byte("exchanged"), 0o600)
	if err := copyChecked(to, from, digest); err == nil {
		t.Error("took a file that has changed since the download")
	}
	if _, err := os.Stat(to); err == nil {
		t.Error("kept it")
	}
	os.WriteFile(from, []byte("package"), 0o600)
	if err := copyChecked(to, from, digest); err != nil {
		t.Error(err)
	}
}
