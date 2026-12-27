package programs

import (
	"bytes"
	"image"
	"image/png"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32       = windows.NewLazySystemDLL("user32.dll")
	gdi32        = windows.NewLazySystemDLL("gdi32.dll")
	extractIcons = user32.NewProc("PrivateExtractIconsW")
	getIconInfo  = user32.NewProc("GetIconInfo")
	destroyIcon  = user32.NewProc("DestroyIcon")
	getDC        = user32.NewProc("GetDC")
	releaseDC    = user32.NewProc("ReleaseDC")
	getDIBits    = gdi32.NewProc("GetDIBits")
	deleteObject = gdi32.NewProc("DeleteObject")
)

const iconSize = 48

// iconReader returns what reads an icon, given as a file and a number in it.
func iconReader() func(string) (string, []byte) {
	return func(icon string) (string, []byte) {
		i := strings.LastIndexByte(icon, ',')
		n, err := strconv.Atoi(icon[i+1:])
		if i < 0 || err != nil {
			return "", nil
		}
		img := readIcon(icon[:i], n)
		var b bytes.Buffer
		if img == nil || png.Encode(&b, img) != nil {
			return "", nil
		}
		return "image/png", b.Bytes()
	}
}

func readIcon(file string, n int) image.Image {
	path, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return nil
	}
	var icon windows.Handle
	var id uint32
	// The number of icons, or all bits set if the file cannot be read.
	got, _, _ := extractIcons.Call(uintptr(unsafe.Pointer(path)), uintptr(n), iconSize, iconSize, uintptr(unsafe.Pointer(&icon)), uintptr(unsafe.Pointer(&id)), 1, 0)
	if uint32(got) != 1 || icon == 0 {
		return nil
	}
	defer destroyIcon.Call(uintptr(icon))
	var info struct { // ICONINFO
		icon, x, y  uint32
		mask, color windows.Handle
	}
	if ok, _, _ := getIconInfo.Call(uintptr(icon), uintptr(unsafe.Pointer(&info))); ok == 0 {
		return nil
	}
	defer deleteObject.Call(uintptr(info.mask))
	if info.color == 0 { // black and white, from another age
		return nil
	}
	defer deleteObject.Call(uintptr(info.color))
	color, mask := bits(info.color), bits(info.mask)
	if color == nil || mask == nil {
		return nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, iconSize, iconSize))
	alpha := false
	for i := 0; i < len(color); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = color[i+2], color[i+1], color[i], color[i+3]
		alpha = alpha || color[i+3] != 0
	}
	if !alpha { // an older icon, whose mask says what to see
		for i := 0; i < len(mask); i += 4 {
			if mask[i] == 0 {
				img.Pix[i+3] = 255
			}
		}
	}
	return img
}

// bits returns the points of a bitmap, four bytes each, from the top.
func bits(bitmap windows.Handle) []byte {
	dc, _, _ := getDC.Call(0)
	if dc == 0 {
		return nil
	}
	defer releaseDC.Call(0, dc)
	info := struct { // BITMAPINFO
		size             uint32
		width, height    int32
		planes, bitCount uint16
		rest             [6]uint32
		colors           [256]uint32
	}{size: 40, width: iconSize, height: -iconSize, planes: 1, bitCount: 32}
	out := make([]byte, iconSize*iconSize*4)
	lines, _, _ := getDIBits.Call(dc, uintptr(bitmap), 0, iconSize, uintptr(unsafe.Pointer(&out[0])), uintptr(unsafe.Pointer(&info)), 0)
	runtime.KeepAlive(out)
	if lines != iconSize {
		return nil
	}
	return out
}
