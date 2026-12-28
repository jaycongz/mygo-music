package app

import (
	"image"
	"math"
	"time"
	"unsafe"

	"github.com/egoist/mygo/style"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	parentOf    = shellUser.NewProc("GetAncestor")
	setParent   = shellUser.NewProc("SetParent")
	windowStyle = shellUser.NewProc("GetWindowLongW")
	writeStyle  = shellUser.NewProc("SetWindowLongW")
	clientPoint = shellUser.NewProc("ScreenToClient")
	getSibling  = shellUser.NewProc("GetWindow")
	className   = shellUser.NewProc("GetClassNameW")
	cursorPos   = shellUser.NewProc("GetCursorPos")
	screenDC    = shellUser.NewProc("GetDC")
	releaseDC   = shellUser.NewProc("ReleaseDC")
	readPixel   = windows.NewLazySystemDLL("gdi32.dll").NewProc("GetPixel")
)

const (
	styleIndex    = ^uintptr(15)
	extendedIndex = ^uintptr(19)
	childStyle    = 0x40000000
	popupStyle    = 0x80000000
	noActivate    = 0x0010
	noChanging    = 0x0400
)

type shellPoint struct{ X, Y int32 }

func taskbarHost() uintptr {
	name, _ := windows.UTF16PtrFromString("Shell_TrayWnd")
	h, _, _ := findShell.Call(uintptr(unsafe.Pointer(name)), 0)
	return h
}

func nativeParent(h uintptr) uintptr {
	parent, _, _ := parentOf.Call(h, 1)
	return parent
}

// A taskbar child is clipped and stacked by Explorer. Keep the app's original
// styles for detachment and never promote Explorer itself to topmost.
func (b *taskbar) attach(host uintptr) bool {
	h := b.win.NativeHandle()
	if h == 0 || host == 0 {
		return false
	}
	if b.host != 0 {
		return b.host == host && nativeParent(h) == host
	}
	b.style, _, _ = windowStyle.Call(h, styleIndex)
	b.exStyle, _, _ = windowStyle.Call(h, extendedIndex)
	setParent.Call(h, host)
	if nativeParent(h) != host {
		return false
	}
	b.host = host
	writeStyle.Call(h, styleIndex, (b.style&^(popupStyle|0x00cf0000))|childStyle)
	writeStyle.Call(h, extendedIndex, (b.exStyle&^(0x80|8))|0x08000000)
	return true
}
func (b *taskbar) detach() {
	if b.host == 0 || b.win.IsDestroyed() {
		return
	}
	h := b.win.NativeHandle()
	b.win.Hide()
	setParent.Call(h, 0)
	writeStyle.Call(h, styleIndex, b.style&^0x10000000)
	writeStyle.Call(h, extendedIndex, b.exStyle)
	b.host = 0
}

// Explorer can raise the XAML bridge when the user clicks an app icon.
// Reorder only our child and preserve unrelated siblings above the bridge.
func restoreChildOrder(h uintptr, area image.Rectangle) {
	prev := func(w uintptr) uintptr { v, _, _ := getSibling.Call(w, 3); return v }
	var name [128]uint16
	w := prev(h)
	for n := 0; n < 64 && w != 0; n++ {
		size, _, _ := className.Call(w, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
		if windows.UTF16ToString(name[:size]) == "Windows.UI.Composition.DesktopWindowContentBridge" && area.Overlaps(screenRect(w)) {
			setPos.Call(h, prev(w), 0, 0, 0, 0, noActivate|3)
			return
		}
		w = prev(w)
	}
}

func (b *taskbar) place() bool {
	if b.area.Empty() || !b.attach(taskbarHost()) {
		return false
	}
	h := b.win.NativeHandle()
	r := b.area
	if screenRect(h) != r || !b.visible {
		pt := shellPoint{X: int32(r.Min.X), Y: int32(r.Min.Y)}
		ok, _, _ := clientPoint.Call(b.host, uintptr(unsafe.Pointer(&pt)))
		if ok == 0 {
			return false
		}
		ok, _, _ = setPos.Call(h, 0, uintptr(pt.X), uintptr(pt.Y), uintptr(r.Dx()), uintptr(r.Dy()), noChanging|noActivate|0x20)
		if ok == 0 {
			return false
		}
	}
	restoreChildOrder(h, r)
	return true
}

type barInk struct {
	light                bool
	main, sub, highlight style.Color
}

func inkFor(rgb uint32) barInk {
	// GetPixel returns COLORREF, low byte red. Use two opacities of the same ink
	// so the native taskbar tint comes through.
	channel := func(v uint32) float64 {
		c := float64(v&255) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	y := 0.2126*channel(rgb) + 0.7152*channel(rgb>>8) + 0.0722*channel(rgb>>16)
	ink := style.RGB(0, 0, 0)
	light := y > 0.18
	if !light {
		ink = style.RGB(255, 255, 255)
	}
	if light {
		return barInk{true, ink.Alpha(0.45), ink.Alpha(0.42), ink}
	}
	return barInk{false, ink.Alpha(0.58), ink.Alpha(0.52), ink}
}
func taskbarInk(r image.Rectangle) barInk {
	// The margin is transparent even when a song is playing.
	dc, _, _ := screenDC.Call(0)
	if dc != 0 {
		defer releaseDC.Call(0, dc)
		c, _, _ := readPixel.Call(dc, uintptr(r.Min.X+1), uintptr(r.Min.Y+r.Dy()/2))
		if uint32(c) != 0xffffffff {
			return inkFor(uint32(c))
		}
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err == nil {
		defer key.Close()
		if light, _, _ := key.GetIntegerValue("SystemUsesLightTheme"); light == 1 {
			return inkFor(0xffffff)
		}
	}
	return inkFor(0)
}

func panelBounds(r image.Rectangle, dpi int, display image.Rectangle, height int) image.Rectangle {
	scale := func(n int) int { return n * dpi / 96 }
	w, h, g := scale(292), scale(height), scale(10)
	x, y := r.Min.X, r.Min.Y-h-g
	if y < display.Min.Y {
		y = r.Max.Y + g
	}
	x = max(display.Min.X+g, min(x, display.Max.X-w-g))
	return image.Rect(x, y, x+w, y+h)
}

func (b *taskbar) hidePanel() {
	if b.panelVisible {
		b.panel.Hide()
		b.panelVisible = false
		b.queueOpen.Set(false)
	}
	b.lastHover = time.Time{}
}
func (b *taskbar) checkPanel() {
	if !b.layout.controls || !b.visible || b.vertical.Peek() {
		b.hidePanel()
		return
	}
	var pt shellPoint
	if ok, _, _ := cursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return
	}
	point := image.Pt(int(pt.X), int(pt.Y))
	dpi, _, _ := dpiFor.Call(b.host)
	if dpi == 0 {
		return
	}
	var panel image.Rectangle
	if b.panelVisible {
		panel = screenRect(b.panel.NativeHandle())
	}
	if b.wantsPanel(point, panel, int(dpi), time.Now()) {
		if !b.panelVisible {
			b.showPanel(int(dpi))
		}
	} else if b.panelVisible {
		b.hidePanel()
	}
}

// Keep the panel open across the narrow gap between cover and controls.
func (b *taskbar) wantsPanel(pt image.Point, panel image.Rectangle, dpi int, now time.Time) bool {
	if pt.In(coverBounds(b.area, dpi)) || b.panelVisible && (pt.In(panel) || b.scrub.held != nil && b.scrub.held.Peek()) {
		b.lastHover = now
		return true
	}
	return b.panelVisible && now.Sub(b.lastHover) <= 300*time.Millisecond
}
func coverBounds(r image.Rectangle, dpi int) image.Rectangle {
	size := min(34*dpi/96, r.Dy()-4)
	x, y := r.Min.X+8*dpi/96, r.Min.Y+(r.Dy()-size)/2
	return image.Rect(x, y, x+size, y+size)
}
