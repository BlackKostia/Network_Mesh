package update

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"network-mesh/internal/config"
)

// Each release carries a signature, and installed copies take only what one of
// their keys has signed. release.yml signs with the key of the apt and dnf
// repositories, which is a secret of the GitHub repository. That stops files
// that somebody exchanges on the way or in a release, but not a person who
// takes over the GitHub account. For that a key has to stay on the developer's
// own computer: packaging/sign makes such a key and signs with it.

// trusted holds the public keys in base64: the 32 bytes of an Ed25519 key, or
// an RSA key as PKIX. While there is none, the digest that GitHub names has to
// do. To replace a key, publish a version with both that is signed with the
// old one, and sign with the new one from then on.
var trusted = []string{
	// SIGNING_KEY of the repository, C97D C87C F1B1 CBD2 1AE8 F542 0157 7769 AAA0 B03E.
	"MIICIjANBgkqhkiG9w0BAQEFAAOCAg8AMIICCgKCAgEAsV2a8+Wee9ftFd2O7rz/LOpCEeDPfgdzoqjZ0IytHO0JsXrj9lPm4xndlKUWZkQpVPRuzW3hrmoqJPHR3Ntb7W+deYOiWwlARH6b36f84fhZBklTAjgBpZNcWrsPpQA5aA+QIavEqu2dKBxWg8m+wQ98z2QHTTm+y6i2lP5/wJQzRHWbOjK04L9RiLgJnkk83bMXrStWvUPZy7bTPMrNL4+f2qFEzPpQZKRKfBefCFhDOv1Va/+uJuCAz18LN4RMY0HCshDkwnDKNZDmp3/NMnjs+MOjmQb89zRNbI69aekwJl4lJ/Ym56xl1+LhIvL6qYL26k2eyN/vDrgmRdRGmgMCSELj8+D3f0/AaOsf5eRMJIHDCRJuUqdwp3DTi//ip/VdY6jNKsuC+qQSoIWWbaPEEyooQBOqPxogCtmR0dGaM+V9JmnCWqVw+GzTDoHvEzAV+2ynCkT+qber43wPNRLVi/UNpKG/+NBDcKli9H1z4c8wSuI+1supFX0tWH5VAYZ62G0ucPYDBYAJvAaHFTTiI16SerDyCPJZxda8NwrVSgPg9eRfkZXUSCOsV2QnJJMq0e22VKN1SORTWaO2jo1W27IMvnAV5KgGxRbxCSJohIeJmSxkhfHkM+CC6Ld8X2rP1SWUyJ2qZOZPG9LrIuZVACLbNRyeAuU+ZaXeF2UCAwEAAQ==",
}

// checkKey is one more such key. Only build.sh sets it, for builds that the
// checks of the repository install and throw away. No release has it.
var checkKey string

func init() {
	if checkKey != "" {
		trusted = append(trusted, checkKey)
	}
}

// Signed says which files belong to a version.
type Signed struct {
	Version string
	Sums    map[string]string // digests by name of the file, as GitHub writes them
}

// SignatureName is the file of a release that holds the signature.
func SignatureName(version string) string { return "network-mesh-" + version + ".sig" }

// The first line keeps a signature from meaning anything else.
const signedHead = "network-mesh release 1"

const maxSignature = 8 << 10 // it has to fit into a command line

var (
	versionRE = regexp.MustCompile(`^\d{1,5}\.\d{1,5}\.\d{1,5}$`)
	fileRE    = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	digestRE  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// Sign returns the contents of the signature file: the signature in the first
// line, and below it what it is about.
func (s Signed) Sign(key crypto.Signer) ([]byte, error) {
	text := signedHead + "\nversion " + s.Version + "\n"
	names := make([]string, 0, len(s.Sums))
	for n := range s.Sums {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		text += s.Sums[n] + " " + n + "\n"
	}
	if _, err := parseSigned(text); err != nil {
		return nil, err
	}
	msg, opts := []byte(text), crypto.SignerOpts(crypto.Hash(0))
	if _, ok := key.Public().(*rsa.PublicKey); ok {
		sum := sha256.Sum256(msg)
		msg, opts = sum[:], pss
	}
	sig, err := key.Sign(rand.Reader, msg, opts)
	if err != nil {
		return nil, err
	}
	return []byte(base64.StdEncoding.EncodeToString(sig) + "\n" + text), nil
}

func parseSigned(text string) (s Signed, err error) {
	bad := errors.New("the signature file is damaged")
	lines := strings.Split(text, "\n")
	if len(lines) < 4 || lines[0] != signedHead || lines[len(lines)-1] != "" {
		return s, bad
	}
	var ok bool
	if s.Version, ok = strings.CutPrefix(lines[1], "version "); !ok || !versionRE.MatchString(s.Version) {
		return s, bad
	}
	s.Sums = map[string]string{}
	for _, l := range lines[2 : len(lines)-1] {
		sum, name, _ := strings.Cut(l, " ")
		if !digestRE.MatchString(sum) || !fileRE.MatchString(name) || s.Sums[name] != "" {
			return s, bad
		}
		s.Sums[name] = sum
	}
	return s, nil
}

var pss = &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: crypto.SHA256}

func signedBy(key string, text, sig []byte) bool {
	b, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return false
	}
	if len(b) == ed25519.PublicKeySize {
		return ed25519.Verify(b, text, sig)
	}
	pub, err := x509.ParsePKIXPublicKey(b)
	if err != nil {
		return false
	}
	k, ok := pub.(*rsa.PublicKey)
	sum := sha256.Sum256(text)
	return ok && rsa.VerifyPSS(k, crypto.SHA256, sum[:], sig, pss) == nil
}

// PublicKey writes a key as trusted wants it.
func PublicKey(key crypto.PublicKey) (string, error) {
	if k, ok := key.(ed25519.PublicKey); ok {
		return base64.StdEncoding.EncodeToString(k), nil
	}
	b, err := x509.MarshalPKIXPublicKey(key)
	return base64.StdEncoding.EncodeToString(b), err
}

// Accepted reports whether installed copies would take this signature file.
func Accepted(b []byte) error {
	if len(trusted) == 0 {
		return nil
	}
	_, err := Verify(b, trusted)
	return err
}

// Verify reads a signature file if one of the keys has signed it.
func Verify(b []byte, keys []string) (Signed, error) {
	line, text, _ := bytes.Cut(b, []byte("\n"))
	sig, err := base64.StdEncoding.DecodeString(string(line))
	if err != nil {
		return Signed{}, &config.Error{Code: "update_forged"}
	}
	for _, k := range keys {
		if signedBy(k, text, sig) {
			return parseSigned(string(text))
		}
	}
	return Signed{}, &config.Error{Code: "update_forged"}
}

// digestOf returns what the installer of this system must have as its digest.
// proof is a signature file, or the digest itself while no key is trusted.
func digestOf(proof []byte, current string) (string, error) {
	if len(trusted) == 0 {
		if !digestRE.Match(proof) {
			return "", errors.New("bad digest")
		}
		return string(proof), nil
	}
	s, err := Verify(proof, trusted)
	if err != nil {
		return "", err
	}
	if !newer(s.Version, current) { // an old version may have known holes
		return "", fmt.Errorf("version %s is not newer than %s", s.Version, current)
	}
	d := s.Sums[installerName(s.Version)]
	if d == "" {
		return "", fmt.Errorf("no installer for this system in version %s", s.Version)
	}
	return d, nil
}

// proofArg and proofOf pass a proof through a command line.
func proofArg(b []byte) string { return hex.EncodeToString(b) }

func proofOf(arg string) ([]byte, error) {
	b, err := hex.DecodeString(arg)
	if err != nil || len(b) > maxSignature {
		return nil, errors.New("bad proof")
	}
	return b, nil
}
