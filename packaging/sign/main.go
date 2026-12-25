// Sign makes the key that installed copies trust, and signs releases with it.
// It runs on the developer's own computer. The key never goes to GitHub: that
// is what protects the users if somebody takes over the account there.
//
//	network-mesh-sign key       make the key, once
//	network-mesh-sign 0.15.0    sign a published release
package main

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/crypto/nacl/secretbox"
	"golang.org/x/crypto/scrypt"
	"golang.org/x/term"

	"network-mesh/internal/update"
)

const (
	repo = "BlackKostia/Network_Mesh"
	head = "network-mesh signing key 1"
)

// Tests replace it.
var api = "https://api.github.com/repos/" + repo

func main() {
	arg := ""
	if len(os.Args) == 2 {
		arg = os.Args[1]
	}
	dir, err := os.UserConfigDir()
	path := filepath.Join(dir, "network-mesh-release", "key.txt")
	switch {
	case err != nil:
	case arg == "key":
		err = makeKey(path)
	case regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(arg):
		err = signRelease(path, arg)
	default:
		err = errors.New("напишіть так:\n  network-mesh-sign key       створити ключ, один раз\n  network-mesh-sign 0.15.0    підписати випущену версію")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Не вийшло:", err)
		os.Exit(1)
	}
}

var input = bufio.NewReader(os.Stdin)

func ask(question string) (string, error) {
	fmt.Print(question)
	s, err := input.ReadString('\n')
	return strings.TrimSpace(s), err
}

func askPassword(question string) (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return ask(question)
	}
	fmt.Print(question)
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	return string(b), err
}

// box returns what encrypts the key. It is slow, so that guessing the password
// of a stolen file takes long.
func box(password string, salt []byte) (*[32]byte, error) {
	b, err := scrypt.Key([]byte(password), salt, 1<<17, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	return (*[32]byte)(b), nil
}

const saltLen, nonceLen = 16, 24

func seal(key ed25519.PrivateKey, password string) (string, error) {
	b := make([]byte, saltLen+nonceLen)
	rand.Read(b)
	k, err := box(password, b[:saltLen])
	if err != nil {
		return "", err
	}
	b = secretbox.Seal(b, key.Seed(), (*[nonceLen]byte)(b[saltLen:]), k)
	return head + "\n" + base64.StdEncoding.EncodeToString(b) + "\n", nil
}

func open(text, password string) (ed25519.PrivateKey, error) {
	line, rest, _ := strings.Cut(strings.TrimSpace(text), "\n")
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rest))
	if strings.TrimSpace(line) != head || err != nil || len(b) < saltLen+nonceLen {
		return nil, errors.New("файл ключа пошкоджено")
	}
	k, err := box(password, b[:saltLen])
	if err != nil {
		return nil, err
	}
	seed, ok := secretbox.Open(nil, b[saltLen+nonceLen:], (*[nonceLen]byte)(b[saltLen:]), k)
	if !ok || len(seed) != ed25519.SeedSize {
		return nil, errors.New("неправильний пароль")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func public(key ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
}

func makeKey(path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("ключ уже є: %s", path)
	}
	password, err := askPassword("Придумайте пароль для ключа (від 10 символів): ")
	if err != nil {
		return err
	}
	if len([]rune(password)) < 10 {
		return errors.New("пароль закороткий")
	}
	if again, err := askPassword("Ще раз той самий пароль: "); err != nil || again != password {
		return errors.Join(errors.New("паролі різні"), err)
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	text, err := seal(key, password)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.WriteString(text); err != nil {
		f.Close()
		return err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	fmt.Printf(`
Готово. Таємний ключ: %s

1. Скопіюйте цей файл на флешку. Без нього (і без пароля) ви не зможете
   випускати оновлення для вже встановлених копій. Нікому його не надсилайте
   і не кладіть на GitHub.
2. Надішліть у чат лише цей рядок. Це відкрита частина, вона не таємна:

   %s
`, path, public(key))
	return nil
}

type asset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type release struct {
	Published string  `json:"published_at"`
	Assets    []asset `json:"assets"`
}

func get(url string) (*http.Response, error) {
	req, err := http.NewRequest("GET", url, nil)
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
		return nil, fmt.Errorf("GitHub відповів %s", r.Status)
	}
	return r, nil
}

// signRelease signs what GitHub offers now. It says plainly what that is,
// because nobody else can notice a release that the developer has not made.
func signRelease(path, version string) error {
	file, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("немає ключа %s. Поверніть його з флешки", path)
	} else if err != nil {
		return err
	}
	res, err := get(api + "/releases/tags/v" + version)
	if err != nil {
		return fmt.Errorf("версія %s: %w", version, err)
	}
	var r release
	err = json.NewDecoder(res.Body).Decode(&r)
	res.Body.Close()
	if err != nil {
		return err
	}
	fmt.Printf("Версія %s, випущена %s\n", version, cmp.Or(r.Published, "?"))
	s := update.Signed{Version: version, Sums: map[string]string{}}
	mac := false
	for _, a := range r.Assets {
		if strings.HasSuffix(a.Name, ".sig") {
			continue
		}
		fmt.Printf("  %s, %.0f МБ… ", a.Name, float64(a.Size)/1e6)
		sum, err := digest(a.URL)
		if err != nil {
			return err
		}
		if a.Digest != "" && a.Digest != sum {
			return fmt.Errorf("файл %s не такий, як каже GitHub", a.Name)
		}
		fmt.Println("завантажено")
		s.Sums[a.Name] = sum
		mac = mac || strings.HasSuffix(a.Name, ".pkg")
	}
	if len(s.Sums) == 0 {
		return errors.New("у цьому випуску немає файлів")
	}
	if !mac {
		fmt.Println("Увага: файлу для macOS ще немає. Якщо він має бути, зачекайте й підпишіть пізніше.")
	}
	yes, err := ask("\nЦю версію випустили саме ви й щойно? Якщо ні, хтось міг зайти у ваш GitHub. (так/ні) ")
	if err != nil {
		return err
	}
	if y := strings.ToLower(yes); y != "так" && y != "yes" && y != "y" {
		return errors.New("не підписано")
	}
	password, err := askPassword("Пароль ключа: ")
	if err != nil {
		return err
	}
	key, err := open(string(file), password)
	if err != nil {
		return err
	}
	b, err := s.Sign(key)
	if err != nil {
		return err
	}
	if got, err := update.Verify(b, []string{public(key)}); err != nil || got.Version != version {
		return errors.Join(errors.New("підпис не пройшов перевірку"), err)
	}
	out := update.SignatureName(version)
	if old, err := os.ReadFile(out); err == nil && !bytes.Equal(old, b) {
		fmt.Println("Попередній файл підпису замінено.")
	}
	if err := os.WriteFile(out, b, 0o644); err != nil {
		return err
	}
	abs, _ := filepath.Abs(out)
	fmt.Printf(`
Готово: %s

Відкрийте https://github.com/%s/releases/edit/v%s
перетягніть цей файл до інших і натисніть «Update release».
`, abs, repo, version)
	return nil
}

func digest(url string) (string, error) {
	r, err := get(url)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	h := sha256.New()
	if _, err := io.Copy(h, r.Body); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}
