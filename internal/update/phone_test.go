package update

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestPhone(t *testing.T) {
	key := trust(t)
	name, file, signed := PhoneApp("9.1.0"), "app", ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		at := "http://" + r.Host
		switch r.URL.Path {
		case "/sig":
			b, _ := Signed{"9.1.0", map[string]string{signed: sumOf("app")}}.Sign(key)
			w.Write(b)
		case "/file":
			w.Write([]byte(file))
		default:
			json.NewEncoder(w).Encode(map[string]any{"tag_name": "v9.1.0", "body": "news", "assets": []map[string]any{
				{"name": SignatureName("9.1.0"), "browser_download_url": at + "/sig"}, {"name": name, "browser_download_url": at + "/file", "size": 3}}})
		}
	}))
	defer srv.Close()
	old := latestURL
	latestURL = srv.URL
	defer func() { latestURL = old }()

	signed = name
	if r, err := CheckPhone(t.Context(), "9.1.0"); r != nil || err != nil {
		t.Error("offers the same version", r, err)
	}
	r, err := CheckPhone(t.Context(), "9.0.9")
	if err != nil || r == nil || r.Version != "9.1.0" || r.Size() != 3 || r.URL() != srv.URL+"/file" {
		t.Fatal(r, err)
	}
	latestURL = old
	if got, want := r.URL(), "https://github.com/BlackKostia/Network_Mesh/releases/download/v9.1.0/"+PhoneApp("9.1.0"); got != want {
		t.Errorf("the browser gets %s, not %s", got, want)
	}
	latestURL = srv.URL
	path, err := r.Download(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "app" {
		t.Errorf("%q", b)
	}
	file = "bad"
	if _, err := r.Download(t.Context(), t.TempDir()); err == nil {
		t.Error("took another file than the signed one")
	}
	signed = "other.apk"
	if r, err := CheckPhone(t.Context(), "9.0.9"); r != nil || err != nil {
		t.Error("offers a file that nobody signed", r, err)
	}
	signed, name = "x.deb", "x.deb"
	if r, err := CheckPhone(t.Context(), "9.0.9"); r != nil || err != nil {
		t.Error("offers a version without a file for phones", r, err)
	}
}
