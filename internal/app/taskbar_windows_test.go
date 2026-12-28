package app

import (
	"image"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/windows"

	"mygo-music/internal/lyrics"
	"mygo-music/internal/music"
)

// Left and centered Start layouts leave different gaps, and a full bar leaves none.
func TestTaskbarGap(t *testing.T) {
	vertical := barLayout{}.gap(image.Rect(0, 0, 48, 1440), []image.Rectangle{image.Rect(0, 0, 48, 500), image.Rect(0, 1300, 48, 1440)}, 144)
	if vertical.Empty() || !vertical.In(image.Rect(0, 500, 48, 1300)) {
		t.Fatalf("vertical gap: %v", vertical)
	}
	bar := image.Rect(0, 1000, 1600, 1048)
	for _, tc := range []struct {
		start, end int
		want       image.Rectangle
	}{
		{0, 800, image.Rect(800, 1000, 1400, 1048)},
		{550, 1200, image.Rect(0, 1000, 550, 1048)},
		{100, 1300, image.Rectangle{}},
	} {
		got := barLayout{}.gap(bar, []image.Rectangle{image.Rect(1400, 1000, 1600, 1048), image.Rect(tc.start, 1000, tc.end, 1048)}, 96)
		if got.Empty() != tc.want.Empty() || !got.In(tc.want) {
			t.Errorf("got %v outside %v", got, tc.want)
		}
	}
}

// Opt in on a Windows desktop with space on the primary taskbar.
func TestLiveTaskbar(t *testing.T) {
	if os.Getenv("MM_TASKBAR_TEST") == "" {
		t.Skip()
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, 0); err != nil {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	o := openAutomation()
	if o == nil {
		t.Fatal("UI Automation unavailable")
	}
	defer o.release()
	r := o.freeSpace(barLayout{})
	t.Log(r)
	if r.Empty() {
		t.Fatal("no gap found")
	}
}

// A preferred edge yields to occupied icons, including when Start moves to the left.
func TestTaskbarPreferredSide(t *testing.T) {
	bar := image.Rect(0, 0, 1920, 48)
	icons := []image.Rectangle{image.Rect(600, 0, 1200, 48), image.Rect(1700, 0, 1920, 48)}
	left := barLayout{side: 1, width: 1}.gap(bar, icons, 96)
	right := barLayout{side: 2}.gap(bar, icons, 96)
	if left.Min.X != 12 || left.Dx() != 290 || right.Max.X != 1688 {
		t.Fatal(left, right)
	}
	icons[0] = image.Rect(0, 0, 1200, 48)
	if got := (barLayout{side: 1}).gap(bar, icons, 96); got.Min.X != 1212 {
		t.Fatal(got)
	}
}

// A translation takes priority, then the upcoming line, with metadata during the intro.
func TestBarCaption(t *testing.T) {
	p := playbackInfo{Title: "title", Artist: "artist", Lyric: "current", Translation: "translation", Next: "next"}
	l := barLayout{}
	if l.caption(p).sub != "translation" {
		t.Fatal(l.caption(p))
	}
	p.Translation = ""
	if l.caption(p).sub != "next" {
		t.Fatal(l.caption(p))
	}
	p.Lyric = ""
	if l.caption(p).main != "title" {
		t.Fatal(l.caption(p))
	}
	l.line = 3
	if l.caption(p).sub != "" {
		t.Fatal(l.caption(p))
	}
}

// Only the cover opens controls, and crossing to the panel doesn't dismiss it.
func TestTaskbarHover(t *testing.T) {
	b := taskbar{area: image.Rect(100, 1000, 760, 1063)}
	now := time.Unix(1, 0)
	panel := panelBounds(b.area, 144, image.Rect(0, 0, 1920, 1080), panelHeight)
	if b.wantsPanel(image.Pt(320, 1020), panel, 144, now) {
		t.Fatal("text triggered panel")
	}
	if !b.wantsPanel(image.Pt(130, 1020), panel, 144, now) {
		t.Fatal("cover did not trigger panel")
	}
	b.panelVisible = true
	if !b.wantsPanel(image.Pt(130, 990), panel, 144, now.Add(100*time.Millisecond)) {
		t.Fatal("closed in gap")
	}
	if !b.wantsPanel(panel.Min.Add(image.Pt(50, 50)), panel, 144, now.Add(time.Second)) {
		t.Fatal("closed inside panel")
	}
	if b.wantsPanel(image.Pt(800, 900), panel, 144, now.Add(2*time.Second)) {
		t.Fatal("panel stuck open")
	}
}

// Seeking between words updates the rendered highlight without changing the text.
func TestTaskbarWords(t *testing.T) {
	b := newBar(newTestApp())
	line := lyrics.Build("[00:00.00]雨停后，街角的灯还亮着", "")[0]
	b.text.Set(barText{line.Text, "第二行歌词预览"})
	b.line.Set(&line)
	tt := ui.NewTester(func() { b.view(b.a) }, 320, 42)
	settled(tt)

	b.update(playbackInfo{Lyric: line.Text, Next: "第二行歌词预览", Position: 2000, timed: &line})
	settled(tt)

	if b.line.Peek() != &line || b.pos.Peek() != 2*time.Second {
		t.Fatal("seek lost word timing")
	}
	b.line.Set(nil)
	settled(tt)
	b.line.Set(&line)
	settled(tt)
	if dir := os.Getenv("MM_FRAMES"); dir != "" {
		for _, tc := range []struct {
			name string
			bg   uint32
		}{
			{"light", 0xffffff}, {"dark", 0x241c18}, {"tint", 0xbdebd4},
		} {
			b.ink.Set(inkFor(tc.bg))
			test := ui.NewTester(func() {
				ui.Current().Root().Style(style.Background(style.RGB(uint8(tc.bg), uint8(tc.bg>>8), uint8(tc.bg>>16))))
				b.view(b.a)
			}, 320, 42)
			settled(test)
			saveFrame(t, dir, "bar-"+tc.name+".png", test.Image())
		}
		b.song.Set(barText{"街角的灯", "MyGo Music"})
		fake(b.a).like = func(string, bool) error { return nil }
		b.a.account = &music.Account{ID: "1"}
		b.a.pl.Cue([]music.Track{{ID: "preview", Duration: 216000}})
		b.a.liked = map[string]bool{"preview": true}
		b.a.pl.Hold(83 * time.Second)
		b.pos.Set(83 * time.Second)
		b.duration.Set(216 * time.Second)
		panel := ui.NewTester(b.panelView, 292, panelHeight)
		settled(panel)
		saveFrame(t, dir, "bar-panel.png", panel.Image())
	}
}

// Dragging the panel timeline changes playback only when the pointer is released.
func TestTaskbarSeek(t *testing.T) {
	a := newTestApp()
	a.pl.Cue([]music.Track{{ID: "seek", Duration: 200000}})
	a.pl.Hold(20 * time.Second)
	b := newBar(a)
	b.duration.Set(200 * time.Second)
	b.pos.Set(20 * time.Second)
	tt := ui.NewTester(b.panelView, 292, panelHeight)
	settled(tt)
	r, ok := tt.Find("Progress")
	if !ok {
		t.Fatal("no timeline")
	}
	pt := func(f float32) ui.Point { return ui.Point{X: r.X + r.W*f, Y: r.Y + r.H/2} }
	tt.Press(pt(0.2), 0)
	tt.Frame()
	tt.MoveTo(pt(0.6))
	tt.Frame()
	if a.pl.Position() != 20*time.Second {
		t.Fatal("seeked before release")
	}
	tt.Release(pt(0.6))
	tt.Frame()
	if pos := a.pl.Position(); pos < 118*time.Second || pos > 122*time.Second {
		t.Fatalf("seek landed at %s", pos)
	}
}

// Save the start, middle and end of the upward line transition for visual review.
func TestTaskbarScrollFrames(t *testing.T) {
	dir := framesDir(t)
	b := newBar(newTestApp())
	lines := lyrics.Build("[00:00.00]雨停后，街角的灯还亮着\n[00:03.00]天边慢慢露出晨光\n[00:06.00]新的一天开始了", "")
	set := func(ms int64) {
		p := playbackInfo{Title: "Song title", Position: ms}
		pos := time.Duration(ms) * time.Millisecond
		p.lines(lines, pos)
		b.update(p.forTaskbar(lines, true, pos))
	}
	b.ink.Set(inkFor(0xbdebd4))
	lines[0].End = 1800 * time.Millisecond
	set(2999)
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(style.Background(style.RGB(212, 235, 189)))
		b.view(b.a)
	}, 320, 42)
	settled(tt)
	saveFrame(t, dir, "scroll-start.png", tt.Image())
	set(3000)
	tt.Frame()
	tt.Advance(125 * time.Millisecond)
	tt.Frame()
	saveFrame(t, dir, "scroll-mid.png", tt.Image())
	settled(tt)
	saveFrame(t, dir, "scroll-end.png", tt.Image())
}

// The sweep passes through a glyph, holds through silence and follows a backwards seek.
func TestTaskbarSweep(t *testing.T) {
	words := []lyrics.Word{{Text: "雨", Start: time.Second, End: 2 * time.Second}, {Text: "sky", Start: 2500 * time.Millisecond, End: 3500 * time.Millisecond}}
	edges := []float32{0, 14, 38}
	for _, c := range []struct {
		ms   int
		want float32
	}{{0, 0}, {1250, 3.5}, {1500, 7}, {1750, 10.5}, {2250, 14}, {3000, 26}, {3600, 38}, {1500, 7}} {
		if got := sweepEdge(words, edges, time.Duration(c.ms)*time.Millisecond); got != c.want {
			t.Errorf("%dms: got %v want %v", c.ms, got, c.want)
		}
	}
}

// Silence must not insert the title or a nil frame between successive lines.
func TestTaskbarLineGaps(t *testing.T) {
	lines := []lyrics.Line{{At: time.Second, End: 2 * time.Second, Text: "one"}, {At: 4 * time.Second, End: 5 * time.Second, Text: "two"}}
	for _, tc := range []struct{ sec, index int }{{0, 0}, {1, 0}, {3, 0}, {4, 1}, {7, 1}, {2, 0}} {
		pos := time.Duration(tc.sec) * time.Second
		p := playbackInfo{Title: "song"}
		p.lines(lines, pos)
		view := p.forTaskbar(lines, true, pos)
		c := barLayout{line: 1}.caption(view)
		if view.timed != &lines[tc.index] || c.main != lines[tc.index].Text || c.sub == "song" {
			t.Fatalf("%v: %+v", pos, c)
		}
		if tc.sec == 3 && p.Lyric != "" {
			t.Fatal("taskbar changed the API gap")
		}
	}
}

// The panel heart follows the current track and the queue lets listeners switch tracks without opening the main window.
func TestTaskbarPanelActions(t *testing.T) {
	a := newTestApp()
	calls := make(chan bool, 2)
	fake(a).like = func(id string, on bool) error { calls <- on; return nil }
	a.account = &music.Account{ID: "1"}
	a.pl.Cue([]music.Track{song("7", "first"), song("8", "next")})
	b := newBar(a)
	tt := ui.NewTester(b.panelView, 292, panelHeight+queueHeight)
	settled(tt)
	if err := tt.Click("Like"); err != nil {
		t.Fatal(err)
	}
	if !wait(t, calls, "like") || !a.liked["7"] {
		t.Fatal("not liked")
	}
	tt.Frame()
	if err := tt.Click("Unlike"); err != nil {
		t.Fatal(err)
	}
	if wait(t, calls, "unlike") || a.liked["7"] {
		t.Fatal("still liked")
	}
	tt.Frame()
	if err := tt.Click("Queue"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if !b.queueOpen.Peek() || a.nowPlaying.Peek() {
		t.Fatal("queue did not stay in panel")
	}
	if err := tt.Click("next"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.pl.Current().ID != "8" || a.nowPlaying.Peek() {
		t.Fatal("panel did not switch tracks")
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if b.queueOpen.Peek() {
		t.Fatal("queue did not close")
	}
}

// Render the expanded panel with enough songs to exercise scrolling.
func TestTaskbarQueueFrame(t *testing.T) {
	dir := framesDir(t)
	a := newTestApp()
	a.pl.Cue([]music.Track{song("1", "街角的灯", "MyGo Music"), song("2", "清晨", "小岛"), song("3", "落日与晚风", "夏天"), song("4", "山间", "林"), song("5", "远处的海", "蓝")})
	a.pl.Hold(65 * time.Second)
	b := newBar(a)
	b.ink.Set(inkFor(0xffffff))
	b.queueOpen.Set(true)
	b.song.Set(barText{"街角的灯", "MyGo Music"})
	b.pos.Set(a.pl.Position())
	b.duration.Set(a.pl.Duration())
	tt := ui.NewTester(b.panelView, 292, panelHeight+queueHeight)
	settled(tt)
	saveFrame(t, dir, "panel-queue.png", tt.Image())
}
