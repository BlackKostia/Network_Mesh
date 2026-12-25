package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"network-mesh/internal/config"
)

func trust(t *testing.T) ed25519.PrivateKey {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	old := trusted
	trusted = []string{base64.StdEncoding.EncodeToString(pub)}
	t.Cleanup(func() { trusted = old })
	return key
}

func sumOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(h[:])
}

func TestTrustedKeys(t *testing.T) {
	for _, k := range trusted {
		b, err := base64.StdEncoding.DecodeString(k)
		if err == nil && len(b) != ed25519.PublicKeySize {
			_, err = x509.ParsePKIXPublicKey(b)
		}
		if err != nil {
			t.Errorf("bad key %q", k)
		}
	}
}

// Without a key nobody asks for signatures.
func TestNoKey(t *testing.T) {
	old := trusted
	trusted = nil
	defer func() { trusted = old }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file" {
			w.Write([]byte("package"))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"tag_name": "v9.1.0", "assets": []map[string]any{
			{"name": installerName("9.1.0"), "browser_download_url": "http://" + r.Host + "/file", "digest": sumOf("package")}}})
	}))
	defer srv.Close()
	oldURL := latestURL
	latestURL = srv.URL
	defer func() { latestURL = oldURL }()
	r, err := Check(t.Context(), "9.0.0", "")
	if err != nil {
		t.Fatal(err)
	}
	r.CanInstall = true
	path, err := r.Download(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := takeOver(t.TempDir(), "x", path, proofArg(r.proof), "9.0.0"); err != nil {
		t.Error(err)
	}
}

func TestRSA(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := PublicKey(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	b, err := Signed{"9.1.0", map[string]string{"a": sumOf("x")}}.Sign(key)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := Verify(b, []string{pub}); err != nil || s.Sums["a"] != sumOf("x") {
		t.Error(s, err)
	}
	b[len(b)-2]++
	if _, err := Verify(b, []string{pub}); err == nil {
		t.Error("took a changed file")
	}
}

func TestSignature(t *testing.T) {
	key := trust(t)
	_, other, _ := ed25519.GenerateKey(nil)
	sign := func(key ed25519.PrivateKey, version string) []byte {
		b, err := Signed{version, map[string]string{installerName(version): sumOf("package"), "other.exe": sumOf("x")}}.Sign(key)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	good := sign(key, "9.1.0")
	if d, err := digestOf(good, "9.0.0"); err != nil || d != sumOf("package") {
		t.Fatal(d, err)
	}
	empty, _ := Signed{"9.1.0", map[string]string{"other.exe": sumOf("x")}}.Sign(key)
	for name, proof := range map[string][]byte{
		"by somebody else": sign(other, "9.1.0"), "an old version": sign(key, "8.9.0"), "the same version": sign(key, "9.0.0"),
		"changed": []byte(strings.Replace(string(good), "9.1.0", "9.2.0", 1)), "for no file of this system": empty,
		"only the digest": []byte(sumOf("package")), "nothing": nil,
	} {
		if d, err := digestOf(proof, "9.0.0"); err == nil {
			t.Errorf("%s: took %s", name, d)
		}
	}
	for _, s := range []Signed{{"9.1", map[string]string{"a": sumOf("")}}, {"9.1.0", nil}, {"9.1.0", map[string]string{"../a": sumOf("")}}, {"9.1.0", map[string]string{"a": "sha256:1"}}} {
		if _, err := s.Sign(key); err == nil {
			t.Errorf("signed %+v", s)
		}
	}
}

func TestSignedRelease(t *testing.T) {
	key := trust(t)
	_, other, _ := ed25519.GenerateKey(nil)
	sig := func(key ed25519.PrivateKey, version, file string) []byte {
		b, _ := Signed{version, map[string]string{installerName("9.1.0"): sumOf(file)}}.Sign(key)
		return b
	}
	var signature []byte
	file := "package"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file":
			w.Write([]byte(file))
		case "/sig":
			w.Write(signature)
		default:
			// GitHub vouches for whatever file is there.
			assets := []map[string]any{{"name": installerName("9.1.0"), "browser_download_url": srv.URL + "/file", "digest": sumOf(file)}}
			if signature != nil {
				assets = append(assets, map[string]any{"name": SignatureName("9.1.0"), "browser_download_url": srv.URL + "/sig"})
			}
			json.NewEncoder(w).Encode(map[string]any{"tag_name": "v9.1.0", "assets": assets})
		}
	}))
	defer srv.Close()
	old := latestURL
	latestURL = srv.URL
	defer func() { latestURL = old }()
	for _, tt := range []struct {
		name, want string
		sig        []byte
	}{
		{"unsigned", "update_unsigned", nil}, {"by somebody else", "update_forged", sig(other, "9.1.0", file)},
		{"of another version", "update_forged", sig(key, "9.0.5", file)}, {"rubbish", "update_forged", []byte("x")},
	} {
		signature = tt.sig
		_, err := Check(t.Context(), "9.0.0", "")
		var ce *config.Error
		if !errors.As(err, &ce) || ce.Code != tt.want {
			t.Errorf("%s: %v, want %s", tt.name, err, tt.want)
		}
	}
	signature = sig(key, "9.1.0", file)
	r, err := Check(t.Context(), "9.0.0", "")
	if err != nil {
		t.Fatal(err)
	}
	r.CanInstall = true
	path, err := r.Download(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The administrator's part takes only this file.
	if _, err := takeOver(t.TempDir(), "x", path, proofArg(r.proof), "9.0.0"); err != nil {
		t.Error(err)
	}
	os.WriteFile(path, []byte("exchanged"), 0o600)
	dir := t.TempDir()
	if _, err := takeOver(dir, "x", path, proofArg(r.proof), "9.0.0"); err == nil {
		t.Error("took an exchanged file")
	}
	if _, err := os.Stat(filepath.Join(dir, "x")); err == nil {
		t.Error("kept an exchanged file")
	}
	// Somebody exchanges the file on GitHub, digest and all.
	file = "malware"
	if r, err = Check(t.Context(), "9.0.0", ""); err != nil {
		t.Fatal(err)
	}
	r.CanInstall = true
	if _, err := r.Download(t.Context(), t.TempDir()); err == nil {
		t.Error("took a file that is not signed")
	}
}
