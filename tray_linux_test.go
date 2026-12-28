//go:build !headless

package main

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"
)

func TestTrayPixels(t *testing.T) {
	b := pngLook(trayIcon, lookOff, false)
	m, _ := png.Decode(bytes.NewReader(b))
	p, err := trayPixelsOf(b)
	if err != nil || len(p) != 1 || len(p[0].Pix) != p[0].W*p[0].H*4 {
		t.Fatal(err, len(p))
	}
	half := 0
	for i := range p[0].W * p[0].H {
		got, want := p[0].Pix[4*i:][:4], color.NRGBAModel.Convert(m.At(i%p[0].W, i/p[0].W)).(color.NRGBA)
		if !bytes.Equal(got, []byte{want.A, want.R, want.G, want.B}) {
			t.Fatalf("pixel %d: %v, want %v", i, got, want)
		}
		if got[0] > 0 && got[0] < 255 {
			half++
		}
	}
	if half == 0 {
		t.Error("nothing is half-transparent")
	}
}

func TestTrayListed(t *testing.T) {
	for item, want := range map[string]bool{
		":1.50/StatusNotifierItem": true, ":1.50@/StatusNotifierItem": true, ":1.50": true,
		"org.kde.StatusNotifierItem-7-1/StatusNotifierItem": true,
		":1.5/StatusNotifierItem":                           false, ":1.501/StatusNotifierItem": false, "org.kde.StatusNotifierItem-77-1": false,
	} {
		if trayListed([]string{":1.9/other", item}, ":1.50", 7) != want {
			t.Errorf("%s: want %v", item, want)
		}
	}
}
