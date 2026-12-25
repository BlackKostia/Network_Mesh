// Check signs updates for the checks of this repository, which install a build
// that trusts a key of its own and throw both away. See build.sh.
//
//	check key FILE        make a key, print its public part
//	check sign FILE X...  print for installer X what "install-update" wants
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"network-mesh/internal/update"
)

// The installers are signed as this version, so that they count as newer.
const version = "999.0.0"

func main() {
	if len(os.Args) == 3 && os.Args[1] == "key" {
		pub, key, err := ed25519.GenerateKey(rand.Reader)
		if err == nil {
			err = os.WriteFile(os.Args[2], key, 0o600)
		}
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
		return
	}
	if len(os.Args) < 4 || os.Args[1] != "sign" {
		log.Fatal("see the comment in main.go")
	}
	key, err := os.ReadFile(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	own, err := os.ReadFile("wails.json")
	if err != nil {
		log.Fatal(err)
	}
	_, now, _ := strings.Cut(string(own), `"productVersion": "`)
	now, _, _ = strings.Cut(now, `"`)
	s := update.Signed{Version: version, Sums: map[string]string{}}
	for _, f := range os.Args[3:] {
		b, err := os.ReadFile(f)
		if err != nil {
			log.Fatal(err)
		}
		sum := sha256.Sum256(b)
		s.Sums[strings.Replace(filepath.Base(f), now, version, 1)] = "sha256:" + hex.EncodeToString(sum[:])
	}
	b, err := s.Sign(ed25519.PrivateKey(key))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(hex.EncodeToString(b))
}
