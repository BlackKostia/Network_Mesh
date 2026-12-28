package engine

import (
	"net"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"network-mesh/internal/maker"
	"network-mesh/internal/router"
)

// The kinds of devices. The window has a word for each.
const (
	kRouter   = "router"
	kPhone    = "phone"
	kTablet   = "tablet"
	kComputer = "computer"
	kPrinter  = "printer"
	kCamera   = "camera"
	kTV       = "tv"
	kAudio    = "audio"
	kStorage  = "storage"
	kConsole  = "console"
	kHome     = "home"
)

// What a kind was taken from.
const (
	byItself = "itself" // the device said it
	byName   = "name"
	byMaker  = "maker"
	byPorts  = "ports" // the services that it offers
	byHiding = "hiding"
	byRouter = "router" // it is behind another router, see through
)

// sure is the weight of a clue that leaves no doubt.
const sure = 10

type clue struct {
	kind   string
	weight int
	by     string
}

// told is what a device answered.
type told struct {
	title string // the name that its owner or maker gave it
	host  string // its name in the network
	maker string
	model string
	clues []clue
}

func (t *told) add(kind string, weight int, by string) {
	if c := (clue{kind, weight, by}); !slices.Contains(t.clues, c) {
		t.clues = append(t.clues, c)
	}
}

// set keeps the first good text.
func set(to *string, text string) {
	if text = clean(text); *to == "" && text != "" {
		*to = text
	}
}

// clean makes a text of a stranger fit for a list.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		s = strings.TrimSpace(string(r[:60])) + "…"
	}
	return s
}

// meaningless are names such as "a1b2c3d4e5f6" or an address.
var meaningless = regexp.MustCompile(`(?i)^(uuid:)?[0-9a-f:._-]{8,}$|^(localhost|unknown|none|null|default)$`)

// describe fills in what is known about a device.
func describe(d *Nearby, k *known) {
	for _, name := range []string{k.told.title, k.told.host, k.name} {
		if name != "" && !meaningless.MatchString(name) {
			d.Name = name
			break
		}
	}
	mac := net.HardwareAddr(k.mac[:])
	d.MAC = router.MAC(mac.String())
	d.Hidden = maker.Hidden(mac)
	by := maker.Of(mac)
	if chips.MatchString(by) {
		d.Chip = by
	} else {
		d.Maker = by
	}
	if d.Maker == "" && k.told.maker != "" {
		d.Maker, d.Chip = k.told.maker, ""
	}
	if !strings.EqualFold(k.told.model, d.Name) {
		d.Model = k.told.model
	}

	clues := slices.Clone(k.told.clues)
	if d.Gateway {
		clues = append(clues, clue{kRouter, 3 * sure, byItself})
	}
	for _, m := range makerKinds {
		if m.is.MatchString(by) {
			clues = append(clues, clue{m.kind, m.weight, byMaker})
		}
	}
	for _, name := range []string{k.told.title, k.told.host, k.name, k.told.model} {
		if kind := kindOfName(name); kind != "" {
			clues = append(clues, clue{kind, 6, byName})
			break
		}
	}
	// Phones make up their address and answer to nothing. So do few others.
	if k.asked && d.Hidden && len(clues) == 0 && !virtualMAC(k.mac) {
		clues = append(clues, clue{kPhone, 1, byHiding})
	}
	// The televisions and gadgets of these makers tell what they are.
	if k.asked && len(clues) == 0 && phoneMakers.MatchString(by) {
		clues = append(clues, clue{kPhone, 1, byMaker})
	}
	d.Kind, d.Sure, d.By = judge(clues)
}

// virtualMAC reports whether an address is of the kind that QEMU or Docker
// give to virtual computers.
func virtualMAC(mac [6]byte) bool {
	return mac[0] == 0x52 && mac[1] == 0x54 || mac[0] == 0x02 && mac[1] == 0x42
}

// judge weighs the clues. It is sure only if a device told its kind and
// nothing as good says otherwise.
func judge(clues []clue) (kind string, isSure bool, by string) {
	sum, best := map[string]int{}, 0
	for _, c := range clues {
		sum[c.kind] += c.weight
	}
	for _, c := range clues { // in their order, for the same answer each time
		if sum[c.kind] > sum[kind] {
			kind = c.kind
		}
	}
	for _, c := range clues {
		if c.kind == kind && c.weight > best {
			best, by = c.weight, c.by
		}
	}
	isSure = best >= sure && !slices.ContainsFunc(clues, func(c clue) bool { return c.kind != kind && c.weight >= best })
	return kind, isSure, by
}

// chips are makers whose adapters are inside the devices of others.
var chips = regexp.MustCompile(`(?i)^(Intel|InPro Comm|Espressif|Realtek|Murata|AzureWave|Lite-?on|Hon Hai|Broadcom|MediaTek|Qualcomm|Universal Global|Chongqing Fugui|Cloud Network|Texas Instruments|Wistron|Quanta|Compal|Pegatron|Bilian|Shenzhen Bilian|Fn-Link|Hui Zhou Gaoshengda|AMPAK|Sichuan AI-Link|Rivet|Silicon Lab)`)

var phoneMakers = regexp.MustCompile(`^(Xiaomi|Samsung)$`)

var makerKinds = []struct {
	is     *regexp.Regexp
	kind   string
	weight int
}{
	{regexp.MustCompile(`(?i)^(Hikvision|Dahua|Reolink|EZVIZ|Axis|Amcrest|Hanwha Vision|Mobotix|Uniview|Zhejiang Uniview|Vivotek|Foscam|Shenzhen Foscam)`), kCamera, 5},
	{regexp.MustCompile(`(?i)^(Brother$|Epson$|Canon$|Kyocera|Lexmark|Ricoh|Xerox|Oki Electric|Pantum|Zhuhai Pantum|Zebra Tech)`), kPrinter, 5},
	{regexp.MustCompile(`^(Synology|QNAP)$`), kStorage, 2 * sure},
	{regexp.MustCompile(`^(Nintendo|Sony Interactive)`), kConsole, 7},
	{regexp.MustCompile(`^(Sonos|Bose)`), kAudio, 7},
	{regexp.MustCompile(`^Roku`), kTV, 5},
	{regexp.MustCompile(`(?i)^(Espressif|Tuya|Shelly|Philips Hue|Yeelight|Beijing Roborock|iRobot|Nuki|Sonoff|ITEAD)`), kHome, 4},
	{regexp.MustCompile(`(?i)^(Huawei Device|OnePlus|vivo Mobile|Guangdong Oppo|Motorola Mobility|HMD Global|Honor Device|Realme|Fairphone)`), kPhone, 4},
	{regexp.MustCompile(`^InPro Comm`), kPhone, 4}, // now MediaTek; its number is in many cheaper phones
	{regexp.MustCompile(`^(Raspberry Pi|Intel|Dell|Giga-Byte|Micro-Star|ASRock|Framework|LCFC|Elitegroup|PC Engines)`), kComputer, 3},
}

// nameKinds go by whole words, so that "camila-pc" is not a camera.
var nameKinds = []struct {
	is   *regexp.Regexp
	kind string
}{
	{word(`iphone\d*|android|pixel|redmi|poco|oneplus|galaxy|smartphone|phone|honor|moto|motorola|realme|rmx\d{4}|cph\d{4}|sm-[aefgmns]\d{3}\w*|телефон|смартфон|айфон`), kPhone},
	{word(`ipad\d*|tablet|tab|sm-[tx]\d{3}\w*|планшет|айпад`), kTablet},
	{word(`macbook(pro|air)?|imac|macmini|mac|desktop|laptop|notebook|thinkpad|ideapad|pc|workstation|raspberrypi|ubuntu|debian|ноутбук|ноут|комп|комп['’]ютер`), kComputer},
	{word(`printer|laserjet|officejet|deskjet|envy|ecotank|pixma|mfp|npi[0-9a-f]{6}|brn[0-9a-f]{12}|brw[0-9a-f]{12}|epson[0-9a-f]{6}|принтер`), kPrinter},
	{word(`camera|cam\d*|ipcam|ipc|webcam|doorbell|nvr|dvr|камера`), kCamera},
	{word(`tv|bravia|webostv|chromecast|appletv|roku|firetv|smarttv|телевізор|тв`), kTV},
	{word(`speaker|soundbar|homepod|sonos|echo`), kAudio},
	{word(`nas|diskstation|synology|qnap|truenas|openmediavault`), kStorage},
	{word(`playstation|ps[345]|xbox|nintendo|приставка`), kConsole},
	{word(`router|gateway|openwrt|keenetic|mikrotik|fritz|archer`), kRouter},
	{word(`esp|shelly\w*|tasmota\w*|sonoff|roborock|vacuum|bulb|thermostat|hue`), kHome},
}

func word(s string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(^|[^\pL\d])(` + s + `)($|[^\pL\d])`)
}

func kindOfName(name string) string {
	for _, n := range nameKinds {
		if n.is.MatchString(name) {
			return n.kind
		}
	}
	return ""
}
