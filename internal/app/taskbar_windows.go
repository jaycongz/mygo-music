package app

import (
	"image"
	"runtime"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/windows"

	"mygo-music/internal/lyrics"
	"mygo-music/internal/music"
)

const panelHeight = 140
const queueHeight = 218

type barLayout struct {
	side, width, line int
	controls          bool
}
type barText struct{ main, sub string }
type taskbar struct {
	win                  *mygo.Window
	layout               barLayout
	text                 *ui.Signal[barText]
	vertical             *ui.Signal[bool]
	a                    *app
	host, style, exStyle uintptr
	panel                *mygo.Window
	panelVisible         bool
	queueOpen            *ui.Signal[bool]
	panelDPI             int
	lastHover            time.Time
	ink                  *ui.Signal[barInk]
	line                 *ui.Signal[*lyrics.Line]
	pos                  *ui.Signal[time.Duration]
	duration             *ui.Signal[time.Duration]
	scrub                scrubState
	song                 *ui.Signal[barText]
	done                 chan struct{}
	area                 image.Rectangle
	visible              bool
}

func (l barLayout) caption(p playbackInfo) barText {
	main, sub := p.Lyric, p.Translation
	if sub == "" || l.line == 1 {
		sub = p.Next
	}
	if l.line == 2 {
		sub = p.Title
		if p.Artist != "" && sub != "" {
			sub += " · "
		}
		sub += p.Artist
	}
	if main == "" {
		main, sub = p.Title, p.Artist
		if p.Next != "" && l.line != 2 {
			sub = p.Next
		}
	}
	if sub == main || l.line == 3 {
		sub = ""
	}
	return barText{main, sub}
}

func newBar(a *app) *taskbar {
	s := a.settings
	return &taskbar{a: a, queueOpen: ui.NewSignal(false), layout: barLayout{s.TaskbarSide, s.TaskbarWidth, s.TaskbarLine, !s.HideTaskbarPanel},
		vertical: ui.NewSignal(false), ink: ui.NewSignal(inkFor(0)), line: ui.NewSignal[*lyrics.Line](nil),
		pos: ui.NewSignal(time.Duration(0)), duration: ui.NewSignal(time.Duration(0)), song: ui.NewSignal(barText{}), text: ui.NewSignal(barText{}), done: make(chan struct{})}
}
func init() {
	newTaskbar = func(a *app) taskbarDisplay {
		b := newBar(a)
		b.makeWindow()
		go b.watch(a)
		return b
	}
}
func (b *taskbar) makeWindow() {
	b.win = mygo.NewWindow(mygo.WindowOptions{
		Title: "MyGo Lyrics", Width: 320, Height: 42, Hidden: true, DisableFocus: true, DisableShadow: true,
		Frameless: true, SkipTaskbar: true, Transparent: true,
		Content: ui.View(func() {
			ui.Current().Root().Style(style.Background(style.Transparent))
			b.view(b.a)
		}),
	})
	b.win.SetIgnoreMouseEvents(true)
}
func (b *taskbar) art(a *app, size float32) {
	ui.DynamicOn(func() string {
		if tr := a.ps.track.Get(); tr != nil {
			return tr.Album.ImageURL
		}
		return ""
	}, func(url string) {
		if url != "" {
			a.cover(url, 120, size, 7).Style(style.NoShrink(true))
			return
		}
		ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(7), style.Background(style.Transparent), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Icon(iconNote).Style(style.Width(size/2), style.Height(size/2), style.TextColor(func() style.Color { return b.ink.Get().main }))
		})
	})
}

func (b *taskbar) view(a *app) {
	fg := func() style.Color { return b.ink.Get().main }
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Transparent)).Children(func() {
		ui.DynamicOn(b.vertical.Get, func(vertical bool) {
			if vertical {
				ui.Text(func() string { return b.text.Get().main }).Style(style.TextColor(fg), style.FontSize(14), style.MaxLines(14), style.Shrink(1))
				return
			}
			ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0, 8), style.Align(style.Center), style.Gap(11)).Children(func() {
				b.art(a, 34)
				// Keep the cover fixed while the previous, current and upcoming lines move together.
				lift := ui.NewAnimated(0, ui.Animation{Duration: 560 * time.Millisecond, Ease: ui.CubicBezier(0.22, 0.72, 0.24, 1)})
				outgoing := ui.NewSignal("")
				ui.Watch(b.line.Get, func(next, prev *lyrics.Line) {
					if prev == nil || next == nil || next.At <= prev.At {
						lift.Jump(0)
						outgoing.Set("")
						return
					}
					outgoing.Set(prev.Text)
					lift.Jump(17)
					lift.Set(0)
				})
				ui.Box().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(34), style.Overflow(style.Clip)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Height(34), style.Justify(style.Center),
						ui.LivePose(func() style.Transform { return style.Transform{Y: lift.Get()} })).Children(func() {
						ui.Text(outgoing.Get).Style(style.Position(style.Absolute), style.Top(-17), style.Left(0), style.Right(0),
							style.FontSize(14), style.FontWeight(650), style.LineHeight(1.2), style.MaxLines(1),
							style.TextColor(func() style.Color { return b.ink.Get().highlight }),
							ui.LiveOpacity(func() float32 { return lift.Get() / 17 }))
						ui.DynamicOn(b.line.Get, func(l *lyrics.Line) {
							if l == nil || len(l.Words) == 0 {
								ui.Text(func() string { return b.text.Get().main }).Style(style.FontSize(14), style.FontWeight(650), style.LineHeight(1.2), style.TextColor(fg), style.MaxLines(1))
								return
							}
							b.sweep(l)
						})
						ui.Show(func() bool { return b.text.Get().sub != "" }, func() {
							ui.Text(func() string { return b.text.Get().sub }).Style(style.FontSize(12.5), style.FontWeight(550), style.LineHeight(1.2), style.TextColor(func() style.Color { return b.ink.Get().sub }), style.MaxLines(1))
						})
					})
				})
			})
		})
	})
}

func (b *taskbar) panelView() {
	ui.Current().Root().Style(style.Background(style.Transparent))
	a := b.a
	fg := style.RGB(251, 252, 255)
	bg := style.RGB(30, 34, 43)
	muted := style.RGB(187, 196, 210)
	if b.ink.Peek().light {
		fg = style.RGB(29, 36, 44)
		muted = style.RGB(74, 87, 99)
		bg = style.RGB(246, 248, 251)
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(16), style.Padding(10, 18), style.Gap(5), style.Background(bg)).Children(func() {
		ui.Show(b.queueOpen.Get, func() { b.queueView(fg, muted) })
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
			b.art(a, 48)
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Text(func() string { return b.song.Get().main }).Style(style.FontSize(15), style.FontWeight(650), style.TextColor(fg), style.MaxLines(1))
				ui.Text(func() string { return b.song.Get().sub }).Style(style.FontSize(12), style.TextColor(muted), style.MaxLines(1))
			})
		})
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(9)).Children(func() {
			label := func(value func() time.Duration) {
				ui.Text(func() string { return clock(value()) }).Style(style.FontSize(11), style.TextColor(muted), style.FontFeatures("tnum"), style.NoShrink(true))
			}
			b.scrub.init()
			label(func() time.Duration {
				if b.scrub.held.Get() {
					return secs(b.scrub.v.Get())
				}
				return b.pos.Get()
			})
			a.scrubber(&b.scrub, fg.Alpha(0.18), fg, 18, nil).Style(style.Grow(1), style.MinWidth(0))
			label(b.duration.Get)
		})
		ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center), style.Gap(18)).Children(func() {
			ui.Box().Style(style.Width(33), style.Height(33), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.DynamicOn(a.ps.track.Get, func(tr *music.Track) {
					if tr != nil && a.trackLib(tr).canLike(tr) {
						a.likeButton(tr, 17, fg)
						return
					}
					iconButton(iconHeart, 17, muted.Alpha(0.45), T("Like")).Disabled(true)
				})
			})
			iconButton(iconPrev, 17, fg, T("Previous")).Key("bar-prev").OnClick(func() { a.pl.Prev() })
			playButton(a.ps.playing.Get, 25, fg).Key("bar-play").OnClick(func() { a.pl.TogglePlay() })
			iconButton(iconNext, 17, fg, T("Next")).Key("bar-next").OnClick(func() { a.pl.Next() })
			iconButton(iconQueue, 17, fg, T("Queue")).Key("taskbar-queue").OnClick(func() {
				if a.pl.Current() == nil {
					return
				}
				b.toggleQueue()
			})
		})
	})
}

func (b *taskbar) showPanel(dpi int) {
	if b.panel == nil || b.panel.IsDestroyed() {
		b.panel = mygo.NewWindow(mygo.WindowOptions{Title: "MyGo Music Controls", Width: 292, Height: panelHeight, Hidden: true, DisableFocus: true, DisableShadow: true, Frameless: true, AlwaysOnTop: true, SkipTaskbar: true, Transparent: true, Content: ui.View(b.panelView)})
	}
	b.panelDPI = dpi
	b.positionPanel()
	b.panel.ShowInactive()
	b.panelVisible = true
}

func (b *taskbar) toggleQueue() {
	b.queueOpen.Set(!b.queueOpen.Peek())
	if b.panelVisible {
		b.positionPanel()
	}
}

func (b *taskbar) positionPanel() {
	dpi := b.panelDPI
	metrics := shellUser.NewProc("GetSystemMetrics")
	w, _, _ := metrics.Call(0)
	h, _, _ := metrics.Call(1)
	height := panelHeight
	if b.queueOpen.Peek() {
		height += queueHeight
	}
	r := panelBounds(b.area, dpi, image.Rect(0, 0, int(w), int(h)), height)
	setPos.Call(b.panel.NativeHandle(), ^uintptr(0), uintptr(r.Min.X), uintptr(r.Min.Y), uintptr(r.Dx()), uintptr(r.Dy()), noChanging|noActivate)
}

func (b *taskbar) close() {
	close(b.done)
	if b.panel != nil && !b.panel.IsDestroyed() {
		b.panel.Destroy()
	}
	b.detach()
	if !b.win.IsDestroyed() {
		b.win.Destroy()
	}
}
func (b *taskbar) update(p playbackInfo) {
	b.text.Set(b.layout.caption(p))
	b.song.Set(barText{p.Title, p.Artist})
	b.line.Set(p.timed)
	b.pos.Set(time.Duration(p.Position) * time.Millisecond)
	b.duration.Set(time.Duration(p.Duration) * time.Millisecond)
	if !b.visible || b.text.Peek().main == "" || b.win.IsDestroyed() {
		b.refresh()
	}
	if b.visible && !b.win.IsDestroyed() {
		restoreChildOrder(b.win.NativeHandle(), b.area)
	}
	b.checkPanel()
}
func (b *taskbar) refresh() {
	if b.area.Empty() || b.text.Peek().main == "" {
		if b.visible {
			b.hidePanel()
			if !b.win.IsDestroyed() {
				b.win.Hide()
			}
			b.visible = false
		}
		return
	}
	if b.win.IsDestroyed() || b.host != 0 && (b.host != taskbarHost() || nativeParent(b.win.NativeHandle()) != b.host) {
		b.hidePanel()
		b.detach()
		if !b.win.IsDestroyed() {
			b.win.Destroy()
		}
		b.visible = false
		b.host = 0
		b.makeWindow()
	}
	if !b.place() {
		return
	}
	if !b.visible {
		b.win.ShowInactive()
		b.visible = true
	}
}

var (
	shellUser = windows.NewLazySystemDLL("user32.dll")
	findShell = shellUser.NewProc("FindWindowW")
	rectFor   = shellUser.NewProc("GetWindowRect")
	setPos    = shellUser.NewProc("SetWindowPos")
	dpiFor    = shellUser.NewProc("GetDpiForWindow")

	createCOM = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
)

// UIAutomationClient.h interfaces use IUnknown's first three slots.
// Keep every interface on the querying thread and release each enumeration.
type automationObject struct{ vtable *[64]uintptr }

//go:uintptrescapes
func (o *automationObject) call(slot int, args ...uintptr) bool {
	hr, _, _ := syscall.SyscallN(o.vtable[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	runtime.KeepAlive(o)
	return int32(hr) >= 0
}
func (o *automationObject) release() { o.call(2) }

func (b *taskbar) watch(a *app) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, 0); err != nil {
		return
	}
	defer windows.CoUninitialize()
	automation := openAutomation()
	if automation == nil {
		return
	}
	defer automation.release()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		r := automation.freeSpace(b.layout)
		var ink barInk
		if !r.Empty() {
			ink = taskbarInk(r)
		}
		a.post(func() {
			select {
			case <-b.done:
				return
			default:
			}
			if b.area != r {
				b.hidePanel()
			}
			b.area = r
			b.vertical.Set(r.Dy() > r.Dx())
			if !r.Empty() {
				if b.ink.Peek().light != ink.light && b.panel != nil {
					b.hidePanel()
					if !b.panel.IsDestroyed() {
						b.panel.Destroy()
					}
					b.panel = nil
				}
				b.ink.Set(ink)
			}
			b.refresh()
		})
		select {
		case <-b.done:
			return
		case <-tick.C:
		}
	}
}

func openAutomation() *automationObject {
	cls, _ := windows.GUIDFromString("{FF48DBA4-60EF-4201-AA87-54103EEF594E}")
	iid, _ := windows.GUIDFromString("{30CBE57D-D9D0-452A-AB13-7AC5AC4825EE}")
	var obj *automationObject
	createCOM.Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&obj)))
	return obj
}

func screenRect(h uintptr) image.Rectangle {
	var r windows.Rect
	rectFor.Call(h, uintptr(unsafe.Pointer(&r)))
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}

func (o *automationObject) freeSpace(layout barLayout) image.Rectangle {
	empty := image.Rectangle{}
	ctx := shellUser.NewProc("SetThreadDpiAwarenessContext")
	prev, _, _ := ctx.Call(^uintptr(3))
	defer ctx.Call(prev)
	h := taskbarHost()
	if h == 0 {
		return empty
	}
	// Clip to the primary display so a retracted auto-hide bar has no usable area.
	metrics := shellUser.NewProc("GetSystemMetrics")
	width, _, _ := metrics.Call(0)
	height, _, _ := metrics.Call(1)
	bar := screenRect(h).Intersect(image.Rect(0, 0, int(width), int(height)))
	if bar.Empty() {
		return empty
	}
	dpi, _, _ := dpiFor.Call(h)
	if dpi == 0 {
		return empty
	}
	// ElementFromHandle (6), RawViewWalker (16). Traverse containers to find
	// actionable buttons, excluding full-width layout panes.
	var root, walker *automationObject
	if !o.call(6, h, uintptr(unsafe.Pointer(&root))) || root == nil {
		return empty
	}
	defer root.release()
	if !o.call(16, uintptr(unsafe.Pointer(&walker))) || walker == nil {
		return empty
	}
	defer walker.release()
	var occupied []image.Rectangle
	var walk func(*automationObject, int)
	walk = func(parent *automationObject, depth int) {
		if depth > 7 {
			return
		}
		var el *automationObject
		// GetFirstChildElement (4), GetNextSiblingElement (6).
		walker.call(4, uintptr(unsafe.Pointer(parent)), uintptr(unsafe.Pointer(&el)))
		for el != nil {
			var r windows.Rect
			var typ int32
			// CurrentControlType (21), CurrentBoundingRectangle (43).
			el.call(21, uintptr(unsafe.Pointer(&typ)))
			el.call(43, uintptr(unsafe.Pointer(&r)))

			var process int32
			el.call(20, uintptr(unsafe.Pointer(&process)))
			if uint32(process) != windows.GetCurrentProcessId() {
				switch typ {
				case 50000, 50002, 50004, 50005, 50007, 50011, 50019, 50029, 50031:
					occupied = append(occupied, image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom)))
				default:
					walk(el, depth+1)
				}
			}
			var next *automationObject
			walker.call(6, uintptr(unsafe.Pointer(el)), uintptr(unsafe.Pointer(&next)))
			el.release()
			el = next
		}
	}
	walk(root, 0)
	return layout.gap(bar, occupied, int(dpi))
}

// Never assume which end Start, pinned apps, widgets or notifications use.
func (l barLayout) gap(bar image.Rectangle, items []image.Rectangle, dpi int) image.Rectangle {
	px := func(n int) int { return n * dpi / 96 }
	if bar.Dx() < bar.Dy() {
		// Stack the text down a vertical taskbar, keeping it within its bounds.
		swapped := make([]image.Rectangle, len(items))
		for i, r := range items {
			swapped[i] = image.Rect(r.Min.Y, r.Min.X, r.Max.Y, r.Max.X)
		}
		gap := l.gap(image.Rect(bar.Min.Y, bar.Min.X, bar.Max.Y, bar.Max.X), swapped, dpi)
		return image.Rect(gap.Min.Y, gap.Min.X, gap.Max.Y, gap.Max.X)
	}
	if bar.Dy() < px(24) {
		return image.Rectangle{}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Min.X < items[j].Min.X })
	start := bar.Min.X
	var best image.Rectangle
	gap := func(end int) {
		if end-start < px(196) {
			return
		}
		if best.Empty() || l.side == 2 || l.side != 1 && end-start > best.Dx() {
			best = image.Rect(start, bar.Min.Y, end, bar.Max.Y)
		}
	}
	seen := false
	for _, r := range items {
		r = r.Intersect(bar)
		if r.Empty() {
			continue
		}
		seen = true
		gap(r.Min.X)
		start = max(start, r.Max.X)
	}
	gap(bar.Max.X)
	if !seen || best.Dx() < px(196) {
		return image.Rectangle{}
	}
	width := 440
	switch l.width {
	case 1:
		width = 290
	case 2:
		width = 600
	}
	height := 42
	if l.line == 3 {
		height = 34
	}
	w, h := min(best.Dx()-px(24), px(width)), min(bar.Dy()-px(4), px(height))
	x, y := best.Min.X+(best.Dx()-w)/2, bar.Min.Y+(bar.Dy()-h)/2
	if l.side == 1 {
		x = best.Min.X + px(12)
	} else if l.side == 2 {
		x = best.Max.X - px(12) - w
	}
	return image.Rect(x, y, x+w, y+h)
}

// Shape once so the faint and sung text share kerning, ligatures and baselines.
func (b *taskbar) sweep(line *lyrics.Line) {
	var words strings.Builder
	for _, word := range line.Words {
		words.WriteString(word.Text)
	}
	layout := ui.ShapeText(words.String(), style.Of(style.FontSize(14), style.FontWeight(650), style.LineHeight(1.2)), 0)
	edges := make([]float32, len(line.Words)+1)
	index := 0
	for i, w := range line.Words {
		index += utf8.RuneCountInString(w.Text)
		x, _, _ := layout.Caret(index)
		edges[i+1] = max(edges[i], x)
	}
	edges[len(line.Words)] = layout.Width
	box := ui.Box().Style(style.Width(style.Fill), style.Height(17), style.NoShrink(true))
	ui.Effect(func() {
		b.pos.Get()
		b.ink.Get()
		b.a.ps.playing.Get()
		box.Repaint()
	})
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		pos := b.pos.Peek()
		playing := b.a.pl.Playing()
		if playing {
			pos = b.a.pl.Position()
		}
		x := sweepEdge(line.Words, edges, pos)
		ink := b.ink.Peek()
		// Follow a long line only when the highlight approaches the right edge.
		left := r.X - min(max(0, layout.Width-r.W), max(0, x-r.W*0.72))
		top := r.Y + (r.H-layout.Height)/2
		p.Clip(r, 0, func() {
			p.Text(layout, left, top, ink.main)
			if x > 0 {
				p.Clip(ui.Rect{X: left, Y: r.Y, W: x, H: r.H}, 0, func() { p.Text(layout, left, top, ink.highlight) })
			}
		})
		if playing && x < layout.Width {
			p.AnimationFrameRate(60)
			p.RepaintNext()
		}
	})
}

// Each timestamp anchors one boundary. A gap holds the last painted edge.
func sweepEdge(words []lyrics.Word, edges []float32, pos time.Duration) float32 {
	i := sort.Search(len(words), func(i int) bool { return words[i].Start > pos }) - 1
	if i < 0 {
		return 0
	}
	start, end := words[i].Start, words[i].End
	if i+1 < len(words) && (end <= start || end > words[i+1].Start) {
		end = words[i+1].Start
	}
	if pos >= end {
		return edges[i+1]
	}
	t := float32(pos-start) / float32(end-start)
	return edges[i] + (edges[i+1]-edges[i])*t
}

// The taskbar owns its list and scroll position independently of Now Playing.
func (b *taskbar) queueView(fg, muted style.Color) {
	a := b.a
	ui.Column().Style(style.Height(queueHeight-5), style.Width(style.Fill), style.NoShrink(true), style.Gap(3)).Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			ui.Text(T("Queue")).Style(style.FontSize(14), style.FontWeight(650), style.TextColor(fg), style.Grow(1))
			iconButton(iconX, 13, muted, T("Close")).OnClick(b.toggleQueue)
		})
		ui.DynamicOn(a.ps.queueRev.Get, func(_ int) {
			order, at := a.pl.PlayOrder()
			rows := ui.NewMemoFunc(func() []int { return order }, slices.Equal)
			list := ui.List(rows, func(i int) int { return i }, func(i int, _ ui.ListRow) {
				tracks := a.pl.Queue()
				if i < 0 || i >= len(tracks) {
					return
				}
				tr := tracks[i]
				current := at >= 0 && at < len(order) && order[at] == i
				bg := style.Transparent
				if current {
					bg = fg.Alpha(0.11)
				}
				row := ui.ButtonBase().Key(i).Label(tr.Name).Disabled(tr.Unavailable).Style(style.Height(44), style.Align(style.Center), style.Padding(0, 8), style.Gap(8), style.Radius(7), style.Background(bg), style.Hover(style.Background(fg.Alpha(0.15))))
				if tr.Unavailable {
					row.Style(style.Opacity(0.45))
				}
				row.Children(func() {
					if current {
						ui.Icon(iconNote).Style(style.Width(14), style.Height(14), style.TextColor(fg))
					}
					ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
						ui.Text(tr.Name).Style(style.TextColor(fg), style.FontWeight(600), style.FontSize(13), style.MaxLines(1))
						ui.Text(tr.ArtistNames()).Style(style.TextColor(muted), style.FontSize(11), style.MaxLines(1))
					})
					ui.Text(clock(tr.Length())).Style(style.FontSize(11), style.TextColor(muted))
				})
				row.OnClick(func() {
					if !current && !tr.Unavailable {
						a.pl.Jump(i)
					}
				})
			}).RowHeight(44).Style(style.Grow(1), style.MinHeight(0))
			if at >= 0 && at < len(order) {
				list.ScrollTo(at, style.Center)
			}
		})
	})
}
