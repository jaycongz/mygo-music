package app

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The floating bar shields page actions in its padding but leaves the page above interactive.
func TestPlayerBarBlocksPage(t *testing.T) {
	a := newTestApp()
	clicks := 0
	tt := ui.NewTester(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.ButtonBase().Style(style.Width(style.Fill), style.Height(style.Fill)).OnClick(func() { clicks++ })
			a.playerBar()
		})
	}, 980, 480)
	settled(tt)
	tt.ClickAt(ui.Point{X: 8, Y: 470})
	tt.ClickAt(ui.Point{X: 976, Y: 405})
	tt.ClickAt(ui.Point{X: 490, Y: 398})
	if clicks != 0 {
		t.Fatalf("%d clicks reached content behind bar", clicks)
	}
	tt.ClickAt(ui.Point{X: 8, Y: 380})
	if clicks != 1 {
		t.Fatal("page above bar did not receive click")
	}
}
