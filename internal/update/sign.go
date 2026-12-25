package update

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"network-mesh/internal/config"
)

// The developer signs each release on an own computer, with a key that GitHub
// never sees. So somebody who takes over the GitHub account can still not
// update the installed copies. packaging/sign makes the key and the signatures.

// trusted holds the public keys, in base64. A release needs a signature by one
// of them. While there is none, the digest that GitHub names has to do, and
// nobody asks for a signature. To replace a key, publish a version with both
// that is signed with the old one. The first key stands in the line of the
// variable, because release.yml looks there.
var trusted = []string{}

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
func (s Signed) Sign(key ed25519.PrivateKey) ([]byte, error) {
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
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(text))) + "\n" + text), nil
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

// Verify reads a signature file if one of the keys has signed it.
func Verify(b []byte, keys []string) (Signed, error) {
	line, text, _ := bytes.Cut(b, []byte("\n"))
	sig, err := base64.StdEncoding.DecodeString(string(line))
	if err != nil {
		return Signed{}, &config.Error{Code: "update_forged"}
	}
	for _, k := range keys {
		if pub, err := base64.StdEncoding.DecodeString(k); err == nil && len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, text, sig) {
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
