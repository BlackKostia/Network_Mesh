package home

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"unicode/utf8"

	qrcode "github.com/skip2/go-qrcode"
)

// What WiFi.State can be.
const (
	WiFiReady = "ready"
	WiFiBusy  = "busy" // the computer gets its own internet through it, or it cannot do both
	WiFiOff   = "off"  // switched off
	WiFiWeak  = "weak" // the adapter cannot make a network
	WiFiNone  = "none" // there is no adapter
	WiFiPart  = "part" // a program of the system is missing
)

// WiFi says whether this computer can make a Wi-Fi network of its own.
type WiFi struct {
	State string `json:"state"`
	Card  string `json:"card,omitempty"` // the name of the adapter
	// Name and Password are those of the network that it has made, or a
	// proposal.
	Name     string `json:"name"`
	Password string `json:"password"`
	Made     bool   `json:"made"`
	QR       string `json:"qr,omitempty"` // for the camera of a phone, a picture as a link

	iface string
}

var (
	ErrWiFiName     = errors.New("the name of the Wi-Fi network must have 1 to 32 bytes")
	ErrWiFiPassword = errors.New("the password of the Wi-Fi network must have 8 to 63 characters")
)

// picture is the code that phones read.
func (w WiFi) picture() string {
	esc := strings.NewReplacer(`\`, `\\`, `;`, `\;`, `,`, `\,`, `:`, `\:`, `"`, `\"`).Replace
	b, err := qrcode.Encode("WIFI:T:WPA;S:"+esc(w.Name)+";P:"+esc(w.Password)+";;", qrcode.Medium, 480)
	if err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b)
}

func checkWiFi(name, password string) error {
	if name == "" || len(name) > 32 || !utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' }) {
		return ErrWiFiName
	}
	if len(password) < 8 || len(password) > 63 || strings.ContainsFunc(password, func(r rune) bool { return r < ' ' || r > '~' }) {
		return ErrWiFiPassword // a television takes no other letters
	}
	return nil
}

// newPassword has only characters that are easy to tell apart and to type with
// a remote control.
func newPassword() string {
	const from = "abcdefghjkmnpqrstuvwxyz23456789" // 31 of them
	var b []byte
	x := make([]byte, 1)
	for len(b) < 12 {
		rand.Read(x)
		if x[0] < 248 {
			b = append(b, from[x[0]%31])
		}
	}
	return string(b)
}
