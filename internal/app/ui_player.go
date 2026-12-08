package app

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mygo-music/internal/music"
	"mygo-music/internal/player"
)

// scrubState is a progress bar's own: the value dragged, while it is, and
// the levels of the music its smoke follows.
type scrubState struct {
	v *ui.Signal[float64]
	// held is set while the pointer pressed on the bar is down, wherever
	// it has gone since: Pressed is false off the bar, which is thin.
	held   *ui.Signal[bool]
	active bool // dragged since press, to seek once let go
	level  barState
}

func (st *scrubState) init() {
	if st.v == nil {
		st.v = ui.NewSignal(0.0)
	}
	if st.held == nil {
		st.held = ui.NewSignal(false)
	}
}

func secs(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// scrubber shows how far the track is, and seeks where it is dragged or
// clicked: the bar thickens under the pointer, and its knob shows. With a
// smoke color, the bar is a comet while music plays: what has played is a
// streak brightening to the playhead, which glows and trails smoke that
// rises and fades, thicker as the music is louder.
func (a *app) scrubber(st *scrubState, track, fill style.Color, height float32, smokeFn func() style.Color) ui.Element {
	st.init()
	pl := a.pl
	hovered := ui.NewSignal(false)

	durFn := func() float64 {
		a.ps.dur.Get()
		return max(pl.Duration().Seconds(), 1)
	}

	// Keep st.v synced to playback position when not dragging.
	ui.Watch(func() time.Duration {
		return a.ps.pos.Get()
	}, func(pos, _ time.Duration) {
		if !st.active && !st.held.Peek() {
			st.v.Set(pos.Seconds())
		}
	})

	s := ui.SliderBase(st.v, 0, durFn).Style(style.Height(height), style.Cursor(style.CursorPointer)).FocusRing(false).Label(T("Progress"))
	s.OnHover(func(in bool) { hovered.Set(in) })
	s.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				st.held.Set(true)
				st.active = true
			}
		case ui.PointerRelease, ui.PointerCancel:
			if st.held.Peek() {
				st.held.Set(false)
			}
			if st.active {
				st.active = false
				dur := pl.Duration().Seconds()
				pl.Seek(secs(min(st.v.Peek(), max(0, dur-1))))
			}
		}
	})
	s.OnChange(func() {
		if !st.active && !st.held.Peek() {
			dur := pl.Duration().Seconds()
			pl.Seek(secs(min(st.v.Peek(), max(0, dur-1))))
		}
		s.Repaint()
	})

	hot := ui.NewMemo(func() bool { return hovered.Get() || st.held.Get() })
	thick := ui.AnimateTo(func() float32 {
		if hot.Get() {
			return 6
		}
		return 4
	}, ui.Snappy)
	knob := ui.AnimateTo(func() float32 {
		if hot.Get() {
			return 1
		}
		return 0
	}, ui.Snappy)
	smoking := ui.AnimateTo(func() float32 {
		a.settingsRev.Get()
		var smoke style.Color
		if smokeFn != nil {
			smoke = smokeFn()
		}
		if smoke.IsSet() && smoke.A > 0 && a.settings.Smoke && a.ps.playing.Get() && !a.ps.loading.Get() && !st.held.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 600 * time.Millisecond})

	// Repaint when animations or playback state change.
	ui.Effect(func() {
		thick.Get()
		knob.Get()
		smoking.Get()
		if smokeFn != nil {
			smokeFn()
		}
		st.v.Get()
		a.ps.seekRev.Get()
		a.ps.dur.Get()
		a.ps.playing.Get()
		a.ps.loading.Get()
		s.Repaint()
	})

	s.Draw(func(p *ui.Painter, r ui.Rect) {
		dur := pl.Duration().Seconds()
		at := st.v.Peek()
		if !st.active {
			at = pl.Position().Seconds()
		}
		frac := float32(0)
		if dur > 0 {
			frac = float32(min(1, max(0, at/dur)))
		}
		th := thick.Peek()
		kn := knob.Peek()
		sm := smoking.Peek()
		trColor := p.Theme().Resolve(track)
		flColor := p.Theme().Resolve(fill)
		var smoke style.Color
		if smokeFn != nil {
			smoke = ui.Untrack(smokeFn)
		}
		smColor := p.Theme().Resolve(smoke)

		y := r.Y + (r.H-th)/2
		head, cy := r.X+r.W*frac, r.Y+r.H/2
		p.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: th}, trColor, th/2)
		// What has downloaded, a shade lighter.
		if got, ok := pl.Downloaded(); ok && float32(got) < 1 {
			p.Fill(ui.Rect{X: r.X, Y: y, W: r.W * float32(got), H: th}, trColor, th/2)
		}
		played := ui.Rect{X: r.X, Y: y, W: max(th, head-r.X), H: th}
		if sm > 0.01 {
			// A streak of light, brightest at the head.
			p.FillGradient(played, ui.LinearGradient{Angle: 90, Oklab: true,
				From: flColor.Mix(smColor, sm).Alpha(0.3), To: flColor.Mix(smColor, 0.8*sm)}, th/2)
			lv, live := pl.Levels()
			st.level.step(p.Now(), lv, live)
			bass := st.level.group(0, 6)
			drawSmoke(p, head, cy, p.Now(), bass, smColor, sm)
			// The glow of the head, swelling with the bass, and its core.
			glow := 9 + 8*bass
			p.Shadow(ui.Rect{X: head, Y: cy}, 0, 0, 0, glow, 2.5+2.5*bass, smColor.Alpha(0.95*sm))
			core := th * (1 + 0.25*bass)
			p.Fill(ui.Rect{X: head - core/2, Y: cy - core/2, W: core, H: core}, white.Mix(smColor, 0.15).Alpha(sm), core/2)
		} else {
			p.Fill(played, flColor, th/2)
		}
		if kn > 0.01 {
			k := 12 * kn
			p.Shadow(ui.Rect{X: head - k/2, Y: r.Y + (r.H-k)/2, W: k, H: k}, k/2, 0, 1, 3, 0, style.RGBA(0, 0, 0, 0.3))
			p.Fill(ui.Rect{X: head - k/2, Y: r.Y + (r.H-k)/2, W: k, H: k}, flColor, k/2)
		}
		switch {
		case sm > 0.01 && (pl.Playing() || sm < 1):
			// The smoke drifts slowly, under a point a frame at 30 frames
			// a second, which show it smooth for a quarter of what a 120 Hz
			// display would draw.
			p.RepaintAfter(time.Second / 30)
		case pl.Playing() && !st.active && dur > 0:
			// Again when the fill has moved a pixel of the screen, which
			// takes a good part of a second, rather than every frame.
			perPixel := dur / float64(r.W*p.Scale())
			p.RepaintAfter(max(16*time.Millisecond, secs(perPixel)))
		}
	})
	return s
}

// Smoke from the playhead: wisps shed one after another, each drifting
// back along the bar and rising, growing and fading over its life. Where a
// wisp is follows from the time alone, so nothing is kept between frames.
const (
	smokeLife  = 1.4 // seconds
	smokeWisps = 24  // alive at once, at most
)

// drawSmoke draws the smoke of a playhead at (x, y) at now, thicker as
// loud (0 to 1) is higher, at opacity shown.
func drawSmoke(p *ui.Painter, x, y float32, now time.Time, loud float32, color style.Color, shown float32) {
	t := float64(now.UnixMilli()) / 1000
	interval := smokeLife / smokeWisps
	first := math.Floor(t / interval)
	for j := range smokeWisps {
		k := first - float64(j)
		age := float32(t - k*interval)
		if age < 0 || age > smokeLife {
			continue
		}
		// A wisp of its own: how fast it drifts and rises, how it curls,
		// how large it grows. Quiet music sheds fewer of them.
		r := func(o float64) float32 { return lineRandom(k, o) }
		if r(5) > 0.6+0.4*loud {
			continue
		}
		f := age / smokeLife
		wx := x - age*(12+22*r(1))
		wy := y - age*(12+18*r(2)) + float32(math.Sin(float64(age)*(2.5+2*float64(r(3)))+float64(r(4))*2*math.Pi))*6*f
		size := 3 + f*(12+10*r(4))
		alpha := 0.5 * float32(math.Pow(float64(1-f), 1.4)) * shown * (0.75 + 0.5*loud)
		if alpha < 0.01 {
			continue
		}
		p.Shadow(ui.Rect{X: wx, Y: wy}, 0, 0, 0, size, size*0.45, color.Alpha(alpha))
	}
}

// volumeButton is the speaker, which opens the volume in a popover above
// it, as an AppKit popover: a native slider standing up, the volume in
// percent over it. The wheel over the speaker turns it up and down
// without opening it.
func (a *app) volumeButton(color style.Color) {
	b := iconButtonDyn(
		func() *ui.SVG { return volumeIcon(a.volume.Get()) },
		16,
		func() style.Color { return color },
		func() string { return T("Volume") },
	).Key("volume-button")
	b.OnClick(func() {
		a.volumeOpen.Set(!a.volumeOpen.Peek())
	})
	b.OnScroll(a.scrollVolume)
	const arrow = 7
	ui.PopoverBase(b, a.volumeOpen, func(panel ui.Element) {
		panel.Key("volume-popover").Style(
			style.Width(52), style.Padding(11, 0, 12, 0),
			style.Radius(12), style.Background(popColors.fill),
			style.BorderWidth(0.5), style.BorderColor(popColors.edge),
			style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: -4, Color: style.RGBA(0, 0, 0, 0.2)}),
			style.Align(style.Center), style.Gap(8),
		).Label(T("Volume"))
		panel.Draw(func(p *ui.Painter, r ui.Rect) {
			// The arrow pointing at the speaker, its sides edged as the
			// panel is, over the panel's border.
			cx, foot := r.X+r.W/2, r.Y+r.H
			tip := (&ui.Path{}).MoveTo(cx-arrow-1, foot-0.75).LineTo(cx-1.2, foot+arrow-1.2).
				QuadTo(cx, foot+arrow, cx+1.2, foot+arrow-1.2).LineTo(cx+arrow+1, foot-0.75).Close()
			p.FillPath(tip, p.Theme().Resolve(popColors.fill))
			edge := (&ui.Path{}).MoveTo(cx-arrow-1, foot).LineTo(cx-1.2, foot+arrow-1.2).
				QuadTo(cx, foot+arrow, cx+1.2, foot+arrow-1.2).LineTo(cx+arrow+1, foot)
			p.StrokePath(edge, 0.5, p.Theme().Resolve(popColors.edge))
		})
		ui.Text(func() string {
			return fmt.Sprintf("%d%%", int(a.volume.Get()*100+0.5))
		}).Style(style.FontSize(11), style.FontWeight(500), style.FontFeatures("tnum"), style.TextColor(a.pal.muted))
		a.nativeVolumeSlider()
	}, ui.Placement{Side: ui.SideTop, Offset: arrow + 3})
}

// popover holds the colors of a popover as AppKit draws them.
type popover struct {
	fill, edge, track, knob style.Color
}

var popColors = popover{
	fill:  style.LightDark(style.Hex("#f6f6f6"), style.Hex("#2b2b2e")),
	edge:  style.LightDark(style.RGBA(0, 0, 0, 0.12), style.RGBA(255, 255, 255, 0.14)),
	track: style.LightDark(style.RGBA(0, 0, 0, 0.12), style.RGBA(255, 255, 255, 0.16)),
	knob:  style.LightDark(style.Hex("#ffffff"), style.Hex("#ececec")),
}

var popKnobPressed = style.LightDark(
	style.Hex("#ffffff").Mix(style.RGB(0, 0, 0), 0.06),
	style.Hex("#ececec").Mix(style.RGB(0, 0, 0), 0.06),
)

func popoverColors(dark bool) popover {
	if dark {
		return popover{fill: style.Hex("#2b2b2e"), edge: style.RGBA(255, 255, 255, 0.14), track: style.RGBA(255, 255, 255, 0.16), knob: style.Hex("#ececec")}
	}
	return popover{fill: style.Hex("#f6f6f6"), edge: style.RGBA(0, 0, 0, 0.12), track: style.RGBA(0, 0, 0, 0.12), knob: style.Hex("#ffffff")}
}

// nativeVolumeSlider is a vertical slider as AppKit draws one: a thin
// track, filled with the accent from the foot to a round knob.
func (a *app) nativeVolumeSlider() {
	const knob, track = 20, 4
	s := ui.SliderBase(a.volume, 0, 1, ui.SliderOptions{Orientation: ui.Vertical, Step: 0.01}).
		Key("volume").
		Style(style.Width(knob+8), style.Height(124), style.Padding(knob/2, 0, knob/2, 0)).
		AutoFocus().FocusRing(false).Label(T("Volume"))
	s.OnChange(func() {
		a.pl.SetVolume(a.volume.Peek())
	})
	s.OnScroll(a.scrollVolume)
	accent := a.pal.accent
	ui.Effect(func() {
		a.volume.Get()
		s.Repaint()
	})
	s.Draw(func(p *ui.Painter, r ui.Rect) {
		v := float32(a.volume.Peek())
		top, foot := r.Y+knob/2, r.Y+r.H-knob/2
		x := r.X + (r.W-track)/2
		y := foot - (foot-top)*v
		p.Fill(ui.Rect{X: x, Y: top - track/2, W: track, H: foot - top + track}, p.Theme().Resolve(popColors.track), track/2)
		p.Fill(ui.Rect{X: x, Y: y, W: track, H: foot - y + track/2}, p.Theme().Resolve(accent), track/2)
		k := ui.Rect{X: r.X + (r.W-knob)/2, Y: y - knob/2, W: knob, H: knob}
		p.Shadow(k, knob/2, 0, 0.5, 1.5, 0, style.RGBA(0, 0, 0, 0.3))
		p.Shadow(k, knob/2, 0, 1, 4, 0, style.RGBA(0, 0, 0, 0.12))
		fill := popColors.knob
		if p.Pressed() {
			fill = popKnobPressed
		}
		p.Fill(k, p.Theme().Resolve(fill), knob/2)
		p.Border(k, style.RGBA(0, 0, 0, 0.08), 0.5, knob/2)
	})
}

// wheelVolumeStep is how much one mouse-wheel event turns the volume.
const wheelVolumeStep = 0.03

// scrollVolume turns the volume up as the wheel or the fingers scroll up.
// Fingers on a touchpad turn it as far as they scroll; a mouse wheel turns
// it a fixed step per event, as how far a notch scrolls depends on the
// system's lines-per-notch setting, so a notch was a third of the volume
// on some machines.
func (a *app) scrollVolume(ev ui.ScrollEvent) bool {
	v := min(1, max(0, a.volume.Peek()-volumeScroll(ev)))
	a.volume.Set(v)
	a.pl.SetVolume(v)
	return true
}

// volumeScroll is how much a scroll turns the volume down.
func volumeScroll(ev ui.ScrollEvent) float64 {
	if ev.Precise {
		return float64(ev.DY) / 400
	}
	switch {
	case ev.DY > 0:
		return wheelVolumeStep
	case ev.DY < 0:
		return -wheelVolumeStep
	}
	return 0
}

// volumeIcon is the speaker for volume v: silent, or with one or two waves.
func volumeIcon(v float64) *ui.SVG {
	switch {
	case v == 0:
		return iconMute
	case v < 0.4:
		return iconVolumeLow
	default:
		return iconVolume
	}
}

// muteButton is the speaker, which mutes and unmutes.
func (a *app) muteButton(color style.Color) {
	iconButtonDyn(
		func() *ui.SVG {
			if a.volume.Get() == 0 {
				return iconMute
			}
			return iconVolume
		},
		16,
		func() style.Color { return color },
		func() string { return T("Mute") },
	).Key("mute").OnClick(func() {
		v := a.volume.Peek()
		if v > 0 {
			a.mutedFrom = v
			v = 0
		} else {
			v = max(a.mutedFrom, 0.5)
		}
		a.volume.Set(v)
		a.pl.SetVolume(v)
	})
}

// volumeSlider is a slim slider with the speaker before it, which mutes.
func (a *app) volumeSlider(color, track style.Color, width float32) {
	ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
		a.muteButton(color)
		hovered := ui.NewSignal(false)
		pressed := ui.NewSignal(false)
		s := ui.SliderBase(a.volume, 0, 1).Key("volume").Style(style.Width(width), style.Height(16)).FocusRing(false).Label(T("Volume"))
		s.OnChange(func() {
			a.pl.SetVolume(a.volume.Peek())
		})
		s.OnHover(func(in bool) { hovered.Set(in) })
		s.OnPress(func(down bool) { pressed.Set(down) })
		thick := ui.AnimateTo(func() float32 {
			if hovered.Get() || pressed.Get() {
				return 5
			}
			return 4
		}, ui.Snappy)
		ui.Effect(func() {
			thick.Get()
			a.volume.Get()
			s.Repaint()
		})
		s.Draw(func(p *ui.Painter, r ui.Rect) {
			th := thick.Peek()
			v := float32(a.volume.Peek())
			y := r.Y + (r.H-th)/2
			p.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: th}, p.Theme().Resolve(track), th/2)
			p.Fill(ui.Rect{X: r.X, Y: y, W: max(th, r.W*v), H: th}, p.Theme().Resolve(color), th/2)
		})
	})
}

// transport is the row of controls: shuffle, previous, play, next, repeat.
func (a *app) transport(color, dim, on style.Color, size float32) {
	a.transportDyn(color, dim, func() style.Color { return on }, size)
}

func (a *app) transportDyn(color, dim style.Color, on func() style.Color, size float32) {
	pl := a.pl
	ui.Row().Style(style.Gap(size*0.5), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		iconButtonDyn(
			func() *ui.SVG { return iconShuffle },
			size*0.62,
			func() style.Color {
				if a.ps.shuffle.Get() {
					return on()
				}
				return dim
			},
			func() string { return T("Shuffle") },
		).Key("shuffle").OnClick(func() {
			pl.ToggleShuffle()
		})
		iconButton(iconPrev, size*0.85, color, T("Previous")).Key("prev").OnClick(func() {
			pl.Prev()
		})
		playButton(a.ps.playing.Get, size*1.25, color).Key("play").OnClick(func() {
			pl.TogglePlay()
		})
		iconButton(iconNext, size*0.85, color, T("Next")).Key("next").OnClick(func() {
			pl.Next()
		})
		iconButtonDyn(
			func() *ui.SVG {
				if a.ps.repeat.Get() == player.RepeatOne {
					return iconRepeat1
				}
				return iconRepeat
			},
			size*0.62,
			func() style.Color {
				if a.ps.repeat.Get() != player.RepeatOff {
					return on()
				}
				return dim
			},
			func() string { return T("Repeat") },
		).Key("repeat").OnClick(func() {
			pl.CycleRepeat()
		})
	})
}

// playerBar runs along the foot of the content: what plays, its controls
// and its progress, and the volume.
func (a *app) playerBar() {
	p := a.pal
	pl := a.pl
	// Over the foot of the page: while content is under it, its edge frosts
	// it, with a hairline along the top.
	shown := edgeShown(a.underBottom.Get)
	ui.Box().Key("bottom-edge").Style(
		style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(playerBarHeight),
		ui.LiveOpacity(shown),
	).Material(glass.ScrollEdge{Hard: true, Bottom: true, Background: p.bg})

	// The controls keep the middle, between sides that share what is left:
	// narrower, the middle gives up to 140 DIPs, and what plays keeps room
	// for its cover, some of its title and its heart.
	const controls = 3*32 + 2*4 // lyrics, queue and the speaker
	ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(playerBarHeight), style.Padding(0, 20, 0, 20), style.Gap(20), style.Align(style.Center)).Children(func() {
		// What plays.
		ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(150)).Children(func() {
			ui.DynamicOn(a.ps.track.Get, func(tr *music.Track) {
				if tr == nil {
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						ui.Box().Style(style.Width(48), style.Height(48), style.Radius(8), style.Background(p.hover), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
							ui.Icon(iconNote).Style(style.Width(18), style.Height(18), style.TextColor(p.faint))
						})
						ui.Text(T("Not Playing")).Style(style.FontSize(13), style.TextColor(p.muted))
					})
					return
				}
				hovered := ui.NewSignal(false)
				info := ui.ButtonBase().Key("info").Style(style.Gap(12), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).FocusRing(false).Label(T("Open Now Playing"))
				info.OnHover(func(in bool) { hovered.Set(in) })
				info.Children(func() {
					// Now Playing grows out of the cover, which is gone from the
					// bar while it shows.
					mini := ui.Box().Key("mini-cover").Style(
						style.Width(48), style.Height(48), style.NoShrink(true),
						ui.LiveOpacity(func() float32 {
							if a.npT.Get() > 0 && !a.npStill.Get() {
								return 0
							}
							return 1
						}),
					)
					// Capture the mini-cover's layout box for Now Playing's grow-from-cover morph.
					ui.Effect(func() {
						mini.Size().Get()
						if b := mini.LayoutBounds(); b.W > 0 {
							a.npFrom = b
						}
					})
					mini.Children(func() {
						a.cover(tr.Album.ImageURL, 120, 48, npFromRadius).Style(style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: p.cardShade}))
						ui.Show(hovered, func() {
							ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Radius(8), style.Align(style.Center), style.Justify(style.Center), style.Background(style.RGBA(0, 0, 0, 0.35)), style.TextColor(style.RGB(255, 255, 255))).Children(func() {
								ui.Icon(iconDown).Style(style.Width(18), style.Height(18), style.Rotate(180))
							})
						})
					})
					ui.Column().Style(style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Text(tr.Name).Style(style.FontSize(13.5), style.FontWeight(600), style.SingleLine(true))
						// What it is waiting on shows in place of the artists.
						ui.Dynamic(func() {
							var sub string
							color := p.muted
							switch {
							case a.ps.loading.Get():
								sub = T("Buffering…")
							case a.ps.err.Get() != "":
								sub, color = a.ps.err.Get(), p.accent
							}
							if sub == "" {
								a.artistLinks(tr, p.muted, p.text).Style(style.FontSize(12), style.SingleLine(true))
							} else {
								ui.Text(sub).Style(style.FontSize(12), style.TextColor(color), style.SingleLine(true))
							}
						})
					})
				})
				info.OnClick(func() {
					a.nowPlaying.Set(true)
				})
				a.likeButton(tr, 16, p.muted).Key("bar-like").Style(style.Margin(0, 0, 0, 4), style.NoShrink(true))
			})
		})

		// Controls over the progress.
		ui.Column().Style(style.Width(440), style.Shrink(1), style.MinWidth(300), style.Gap(0), style.Align(style.Stretch)).Children(func() {
			a.transport(p.text, p.muted, p.accent, 18)
			ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Margin(-4, 0, 0, 0)).Children(func() {
				ui.Text(func() string {
					return clock(a.ps.pos.Get())
				}).Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(p.faint), style.Width(34), style.TextAlign(style.End))
				a.scrubber(&a.barScrub, p.press, p.text.Alpha(0.75), 14, func() style.Color { return p.accent }).Key("bar-scrub").Style(style.Grow(1))
				ui.Text(func() string {
					return clock(a.ps.dur.Get())
				}).Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(p.faint), style.Width(34))
			})
		})

		// Lyrics and volume.
		ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(controls), style.Justify(style.End), style.Align(style.Center), style.Gap(4)).Children(func() {
			iconButtonDyn(
				func() *ui.SVG { return iconLyrics },
				16,
				func() style.Color {
					if a.nowPlaying.Get() {
						return p.accent
					}
					return p.muted
				},
				func() string {
					if tr := a.ps.track.Get(); tr != nil && tr.ShowID != "" {
						return T("About This Episode")
					}
					return T("Lyrics")
				},
			).Key("bar-lyrics").OnClick(func() {
				if pl.Current() != nil {
					a.npPane.Set(a.lyricsPaneChosen())
					a.nowPlaying.Set(true)
				}
			})
			iconButton(iconQueue, 16, p.muted, T("Queue")).Key("bar-queue").OnClick(func() {
				if pl.Current() != nil {
					a.npPane.Set(paneQueue)
					a.nowPlaying.Set(true)
				}
			})
			a.vocalControl(p.muted)
			a.volumeButton(p.text.Alpha(0.75))
		})
	})
}

func (a *app) setVocals(percent float64) {
	percent = min(100, max(0, math.Round(percent)))
	a.vocalPercent.Set(percent)
	if percent > 0 {
		a.lastVocalPercent = percent
	}
	a.pl.SetVocalPercent(int(percent))
}

func (a *app) vocalControl(color style.Color) {
	ui.Show(a.ps.vocalsAvailable.Get, func() {
		open := ui.NewSignal(false)
		button := iconButton(iconMicrophone, 16, color, T("Vocal mix")).Key("vocal-mix")
		button.OnClick(func() { open.Set(!open.Peek()) })
		ui.PopoverBase(button, open, func(panel ui.Element) {
			panel.Style(style.Width(200), style.Padding(12), style.Gap(9), style.Radius(12),
				style.Background(popColors.fill), style.BorderWidth(1), style.BorderColor(popColors.edge))
			ui.Row().Style(style.Align(style.Center)).Children(func() {
				ui.Text(T("Vocals")).Style(style.TextColor(a.pal.text))
				ui.Spacer()
				ui.Text(func() string { return fmt.Sprintf("%.0f%%", a.vocalPercent.Get()) }).Style(style.TextColor(a.pal.muted), style.FontFeatures("tnum"))
			})
			ui.StepSlider(a.vocalPercent, 0, 100, 1).Key("vocal-level").Label(T("Vocal level")).OnChange(func() { a.setVocals(a.vocalPercent.Peek()) })
			ui.Button(func() string {
				if a.vocalPercent.Get() > 0 {
					return T("Mute vocals")
				}
				return T("Restore vocals")
			}).OnClick(func() {
				if a.vocalPercent.Peek() > 0 {
					a.setVocals(0)
				} else {
					a.setVocals(a.lastVocalPercent)
				}
			})
		}, ui.Placement{Side: ui.SideTop, Offset: 6})
	})
}
