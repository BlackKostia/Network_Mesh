package programs

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
)

// maxIcon is more than a picture of this size needs.
const maxIcon = 200 << 10

// Icons returns pictures of the installed programs by their commands, as
// addresses for a page. That takes longer than the list, which does not wait.
func Icons(lang string) map[string]string {
	out := map[string]string{}
	read := iconReader()
	for _, a := range Installed(lang) {
		if a.icon == "" || out[a.Command] != "" {
			continue
		}
		if kind, b := read(a.icon); len(b) > 0 && len(b) <= maxIcon {
			out[a.Command] = "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(b)
		}
	}
	return out
}

// pngOf returns a picture out of an .icns file of macOS, the best size first.
// The kinds that hold no PNG are older and small.
func pngOf(icns []byte) []byte {
	if len(icns) < 8 || string(icns[:4]) != "icns" {
		return nil
	}
	found := map[string][]byte{}
	for b := icns[8:]; len(b) >= 8; {
		n := binary.BigEndian.Uint32(b[4:])
		if n < 8 || uint64(n) > uint64(len(b)) {
			break
		}
		if data := b[8:n]; bytes.HasPrefix(data, []byte("\x89PNG")) && len(data) <= maxIcon {
			found[string(b[:4])] = data
		}
		b = b[n:]
	}
	for _, kind := range []string{"ic12", "ic07", "ic08", "ic13", "ic11", "ic09", "icp6", "icp5"} {
		if found[kind] != nil {
			return found[kind]
		}
	}
	return nil
}
