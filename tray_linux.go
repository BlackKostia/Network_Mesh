//go:build !headless

package main

import (
	"bytes"
	"cmp"
	_ "embed"
	"fmt"
	"image/color"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"fyne.io/systray"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"

	"network-mesh/internal/config"
)

//go:embed icons/tray.png
var trayIcon []byte

// trayVisible reports whether the desktop shows tray icons. GNOME needs the
// AppIndicator extension for that.
func trayVisible() bool {
	conn, err := dbus.SessionBus()
	if err != nil {
		return false
	}
	var has bool
	err = conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.kde.StatusNotifierWatcher").Store(&has)
	return err == nil && has
}

// showTray sets the look first: the panel can ask before ready runs, and gives
// an icon without a picture the sign of a missing one.
func showTray(dir string, look, ready func()) {
	look()
	go keepTray(dir)
	systray.Run(ready, nil)
}

const (
	trayPath = "/StatusNotifierItem"
	trayFace = "org.kde.StatusNotifierItem"
)

// trayFile describes the icon in place of systray, which spoils the colors of
// half-transparent pixels, so that the grey icon looked like the sign of a
// broken picture. Cinnamon gets a file too: it keeps pixels in a temporary one,
// and shows an empty place once that is gone.
var trayFile struct {
	sync.Mutex
	dir, look, tip string
	props          *prop.Properties
}

type trayPixels struct {
	W, H int
	Pix  []byte
}

type trayTip struct {
	Icon   string
	Pixels []trayPixels
	Title  string
	Text   string
}

// serveTray takes over the description of the icon from systray, once that has
// put the icon on the panel.
func serveTray(conn *dbus.Conn, dir string) error {
	trayFile.Lock()
	defer trayFile.Unlock()
	file, pixels, err := trayPicture(dir, cmp.Or(trayFile.look, lookOn))
	if err != nil {
		return err
	}
	fixed := func(v any) *prop.Prop { return &prop.Prop{Value: v, Emit: prop.EmitTrue} }
	props, err := prop.Export(conn, trayPath, prop.Map{trayFace: {
		"Status": fixed("Active"), "Title": fixed("Netmost"), "Id": fixed("Netmost"), "Category": fixed("ApplicationStatus"),
		"IconName": fixed(file), "IconPixmap": fixed(pixels), "IconThemePath": fixed(""), "ItemIsMenu": fixed(false),
		"Menu": fixed(dbus.ObjectPath(trayPath + "/menu")), "ToolTip": fixed(trayTip{Title: trayFile.tip}),
	}})
	if err != nil {
		return err
	}
	trayFile.dir, trayFile.props = dir, props
	return conn.Emit(trayPath, trayFace+".NewIcon")
}

// trayPicture returns the picture of a look, and its file where that is needed.
func trayPicture(dir, look string) (string, []trayPixels, error) {
	b := pngLook(trayIcon, look, false)
	pixels, err := trayPixelsOf(b)
	if err != nil || !onCinnamon() {
		return "", pixels, err
	}
	file := filepath.Join(dir, "tray-"+look+".png")
	if have, err := os.ReadFile(file); err != nil || !bytes.Equal(have, b) {
		if err := config.WriteFile(file, b); err != nil {
			log.Printf("icon: %v", err)
			file = "" // the pixels are enough
		}
	}
	return file, pixels, nil
}

func onCinnamon() bool { return strings.Contains(os.Getenv("XDG_CURRENT_DESKTOP"), "Cinnamon") }

// trayPixelsOf gives the colors as they are, not multiplied by the alpha.
func trayPixelsOf(b []byte) ([]trayPixels, error) {
	m, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	size := m.Bounds()
	p := trayPixels{W: size.Dx(), H: size.Dy()}
	for y := range p.H {
		for x := range p.W {
			c := color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
			p.Pix = append(p.Pix, c.A, c.R, c.G, c.B)
		}
	}
	return []trayPixels{p}, nil
}

// showLook makes the icon show the state of the networks.
func showLook(look string) {
	trayFile.Lock()
	trayFile.look = look
	if trayFile.props != nil {
		if file, pixels, err := trayPicture(trayFile.dir, look); err != nil {
			log.Printf("icon: %v", err)
		} else {
			trayFile.props.SetMust(trayFace, "IconPixmap", pixels)
			trayFile.props.SetMust(trayFace, "IconName", file)
		}
	}
	trayFile.Unlock()
	systray.SetIcon(pngLook(trayIcon, look, false)) // this tells the panel too
}

func showTip(tip string) {
	trayFile.Lock()
	trayFile.tip = tip
	if trayFile.props != nil {
		trayFile.props.SetMust(trayFace, "ToolTip", trayTip{Title: tip})
	}
	trayFile.Unlock()
	systray.SetTooltip(tip)
}

const trayWatcher = "org.kde.StatusNotifierWatcher"

// keepTray puts the icon back on the panel if it is not there. systray tries
// only once at the start and when the panel appears, and misses a panel that
// appears in between, as after logging in.
func keepTray(dir string) {
	served, beat := false, 0
	for wait := time.Second; ; wait = 5 * time.Second {
		time.Sleep(wait)
		conn, err := dbus.SessionBus()
		if err != nil || len(conn.Names()) == 0 {
			continue
		}
		watcher := conn.Object(trayWatcher, "/StatusNotifierWatcher")
		v, err := watcher.GetProperty(trayWatcher + ".RegisteredStatusNotifierItems")
		items, ok := v.Value().([]string)
		if err != nil || !ok {
			continue
		}
		if trayListed(items, conn.Names()[0], os.Getpid()) {
			// If our answer once came too late, Cinnamon stays without the
			// picture until something changes. This makes it ask again.
			if beat++; served && beat%6 == 0 && onCinnamon() {
				conn.Emit(trayPath, trayFace+".NewIcon")
			}
			if !served {
				served = true
				if err := serveTray(conn, dir); err != nil {
					log.Printf("icon: %v", err)
				}
			}
			continue
		}
		watcher.Call(trayWatcher+".RegisterStatusNotifierItem", 0, trayPath)
	}
}

// trayListed looks for our icon among those of the panel. Panels write the name
// on the bus and the path in different ways.
func trayListed(items []string, unique string, pid int) bool {
	return slices.ContainsFunc(items, func(item string) bool {
		name, _, _ := strings.Cut(strings.Replace(item, "@", "/", 1), "/")
		return name == unique || name == fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", pid)
	})
}

// trayTap: a click on the icon opens the small window, the other button the menu.
const trayTap = true
