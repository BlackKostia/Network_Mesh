// Command gen turns Wireshark's copy of the lists of IEEE (epan/manuf-data.c)
// on its input into makers.gz.
package main

import (
	"compress/gzip"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
)

var (
	entry = regexp.MustCompile(`^\s*\{ \{ ((?:0x[0-9A-F]{2}(?:, )?)+) \}, "(?:[^"\\]|\\.)*",\s*"((?:[^"\\]|\\.)*)" \}`)
	// legal are the words after a name that tell nothing.
	legal = regexp.MustCompile(`(?i)[\s,，.]+(\(?(co|company|corp|corporate|corporation|inc|incorporated|ltd|limited|llc|l\.l\.c|gmbh|ag|kg|s\.?a|s\.?p\.?a|s\.?r\.?l|b\.?v|a\.?b|a/s|oy|plc|pty|pte|sdn|bhd|sa de cv|international|technologies|technology|electronics|m/s)\)?|& co)[\s,，.]*$`)
)

// brands are makers that people know by another name.
var brands = []struct {
	is   *regexp.Regexp
	name string
}{
	{regexp.MustCompile(`Hikvision`), "Hikvision"},
	{regexp.MustCompile(`Zhejiang Dahua`), "Dahua"},
	{regexp.MustCompile(`^ASUSTek`), "ASUS"},
	{regexp.MustCompile(`^Seiko Epson`), "Epson"},
	{regexp.MustCompile(`Xiaomi`), "Xiaomi"},
	{regexp.MustCompile(`^Samsung`), "Samsung"},
	{regexp.MustCompile(`^LG Electronics`), "LG"},
	{regexp.MustCompile(`(?i)^TP-Link`), "TP-Link"},
	{regexp.MustCompile(`^Routerboard`), "MikroTik"},
	{regexp.MustCompile(`^Raspberry Pi`), "Raspberry Pi"},
	{regexp.MustCompile(`^Espressif`), "Espressif"},
	{regexp.MustCompile(`(?i)^Brother Industries`), "Brother"},
	{regexp.MustCompile(`^(Hewlett Packard|HP Inc.?)$`), "HP"},
	{regexp.MustCompile(`^(Philips Lighting|Signify)`), "Philips Hue"},
	{regexp.MustCompile(`^(TCL |Shenzhen TCL)`), "TCL"},
	{regexp.MustCompile(`Hisense`), "Hisense"},
	{regexp.MustCompile(`Reolink`), "Reolink"},
	{regexp.MustCompile(`Synology`), "Synology"},
	{regexp.MustCompile(`^QNAP`), "QNAP"},
	{regexp.MustCompile(`^(Allterco|Shelly)`), "Shelly"},
	{regexp.MustCompile(`^Tuya`), "Tuya"},
	{regexp.MustCompile(`(?i)ezviz`), "EZVIZ"},
	{regexp.MustCompile(`^Axis Communications`), "Axis"},
	{regexp.MustCompile(`^Canon$`), "Canon"},
	{regexp.MustCompile(`^Huawei Technologies|^HUAWEI$`), "Huawei"},
}

func main() {
	text, err := io.ReadAll(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	var out []string
	for line := range strings.Lines(string(text)) {
		m := entry.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		digits := strings.NewReplacer("0x", "", ", ", "").Replace(m[1])
		switch len(digits) {
		case 8:
			digits = digits[:7]
		case 10:
			digits = digits[:9]
		}
		name := strings.Join(strings.Fields(strings.NewReplacer(`\"`, `"`, `\\`, `\`, "，", ", ").Replace(m[2])), " ")
		for {
			short := legal.ReplaceAllString(name, "")
			if short == name || len(short) < 2 {
				break
			}
			name = short
		}
		for _, b := range brands {
			if b.is.MatchString(name) {
				name = b.name
				break
			}
		}
		out = append(out, digits+"\t"+name)
	}
	if len(out) < 50000 {
		log.Fatalf("only %d makers: the format may have changed", len(out))
	}
	slices.Sort(out)
	z, _ := gzip.NewWriterLevel(os.Stdout, gzip.BestCompression)
	fmt.Fprintln(z, strings.Join(slices.Compact(out), "\n"))
	if err := z.Close(); err != nil {
		log.Fatal(err)
	}
}
