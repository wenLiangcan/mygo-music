package app

import (
	"os"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The live vocal slider and mute button share a level and restore the last selection.
func TestLiveVocalControls(t *testing.T) {
	a := newTestApp()
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.End), style.Padding(20)).Children(func() { a.vocalControl(a.pal.text) })
	}, 360, 240)
	tt.Frame()
	if _, ok := tt.Find("Vocal mix"); ok {
		t.Fatal("control shown without a separator")
	}
	a.ps.vocalsAvailable.Set(true)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("Vocal mix")
	click("Restore vocals")
	if a.vocalPercent.Peek() != 100 {
		t.Fatal("restoring from initial mute should play original vocals")
	}
	r, ok := tt.Find("Vocal level")
	if !ok {
		t.Fatal("missing vocal slider")
	}
	x, y := r.X+r.W*.45, r.Y+r.H/2
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.Release(ui.Point{X: x, Y: y})
	tt.Frame()
	level := a.vocalPercent.Peek()
	if level < 30 || level > 60 {
		t.Fatalf("slider selected %v", level)
	}
	click("Mute vocals")
	if a.vocalPercent.Peek() != 0 {
		t.Fatal("vocals still active")
	}
	click("Restore vocals")
	if a.vocalPercent.Peek() != level {
		t.Fatal("lost guide level")
	}
	if dir := os.Getenv("MM_FRAMES"); dir != "" {
		saveFrame(t, dir, "live-vocal-mix.png", tt.Image())
	}
}
