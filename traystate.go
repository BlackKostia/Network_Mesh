//go:build !headless

package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"

	"network-mesh/internal/engine"
)

// The looks of the tray icon.
const (
	lookOn   = "on"
	lookOff  = "off"  // no network is connected
	lookTodo = "todo" // the user has to do something
)

func trayLook(s engine.State, vpnOn bool) string {
	look := lookOff
	if vpnOn {
		look = lookOn
	}
	for _, p := range s.Profiles {
		switch p.State {
		case "login", "approval", "error":
			return lookTodo
		case "on":
			if p.Offline {
				return lookTodo
			}
			look = lookOn
		}
	}
	for _, b := range s.Bridges {
		if b.State == "error" {
			return lookTodo
		}
	}
	if s.Recovery != nil {
		return lookTodo
	}
	return look
}

// drawLook changes the icon for a look. A template has only one color, which
// the system chooses, so its mark is a hole with a dot in it.
func drawLook(src image.Image, look string, template bool) *image.NRGBA {
	b := src.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), src, b.Min, draw.Src)
	size := float64(b.Dx())
	switch look {
	case lookOff:
		for i := 0; i < len(out.Pix); i += 4 {
			p := out.Pix[i : i+4]
			if !template {
				g := color.GrayModel.Convert(color.RGBA{p[0], p[1], p[2], 255}).(color.Gray).Y
				p[0], p[1], p[2] = g, g, g
			}
			p[3] = uint8(int(p[3]) * 55 / 100)
		}
	case lookTodo:
		dot := color.NRGBA{0xe8, 0x8c, 0x0c, 255}
		if template {
			dot = color.NRGBA{0, 0, 0, 255}
		}
		r, c := size*0.2, size*0.79
		for y := range b.Dy() {
			for x := range b.Dx() {
				d := math.Hypot(float64(x)+0.5-c, float64(y)+0.5-c)
				old := out.NRGBAAt(x, y)
				// First the hole around the dot, then the dot, both with soft edges.
				old.A = uint8(float64(old.A) * min(1, max(0, d-r*1.3+0.5)))
				if in := min(1, max(0, r-d+0.5)); in > 0 {
					old = color.NRGBA{dot.R, dot.G, dot.B, uint8(255 * in)}
				}
				out.SetNRGBA(x, y, old)
			}
		}
	}
	return out
}

func pngBytes(m image.Image) []byte {
	var b bytes.Buffer
	png.Encode(&b, m)
	return b.Bytes()
}

// icoLook changes every size in an icon file of Windows. They have 32 bits.
func icoLook(ico []byte, look string) []byte {
	le := binary.LittleEndian
	if len(ico) < 6 {
		return ico
	}
	out := bytes.Clone(ico)
	for i := range int(le.Uint16(ico[4:])) {
		e := ico[6+16*i:]
		size, at := int(le.Uint32(e[8:])), int(le.Uint32(e[12:]))
		pic := out[at : at+size]
		if le.Uint32(pic) != 40 || le.Uint16(pic[14:]) != 32 {
			continue
		}
		w, h := int(le.Uint32(pic[4:])), int(le.Uint32(pic[8:]))/2
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		// The rows go from the bottom up, and the colors are blue first.
		pixel := func(x, y int) []byte { return pic[40+((h-1-y)*w+x)*4:][:4] }
		for y := range h {
			for x := range w {
				p := pixel(x, y)
				m.SetNRGBA(x, y, color.NRGBA{p[2], p[1], p[0], p[3]})
			}
		}
		m = drawLook(m, look, false)
		for y := range h {
			for x := range w {
				p := m.NRGBAAt(x, y)
				copy(pixel(x, y), []byte{p.B, p.G, p.R, p.A})
			}
		}
		clear(pic[40+w*h*4:]) // the old mask; the picture has its own transparency
	}
	return out
}

func pngLook(b []byte, look string, template bool) []byte {
	m, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return b
	}
	return pngBytes(drawLook(m, look, template))
}
