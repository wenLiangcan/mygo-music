package app

import (
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mygo-music/internal/lyrics"
	"mygo-music/internal/music"
)

var white = style.RGB(255, 255, 255)

// npSpring is how Now Playing comes and goes, sliding or growing out of the
// player bar's cover and shrinking back into it, and how it springs back
// from a pull too short to close it.
var npSpring = ui.SpringOptions{Duration: 340 * time.Millisecond}

// npFade is how Now Playing comes and goes while the desktop asks for less
// motion: it fades, in place.
var npFade = ui.Animation{Duration: 200 * time.Millisecond, NonMotion: true}

// syncNPButtons keeps the window buttons light over Now Playing's dark
// backdrop, and as the theme over the pages (Windows).
func (a *app) syncNPButtons(open bool) {
	if open == a.npOpen {
		return
	}
	a.npOpen = open
	if a.win != nil {
		buttons := mygo.ThemeSystem
		if open {
			buttons = mygo.ThemeDark
		}
		a.win.SetWindowButtonsTheme(buttons)
	}
}

// npAtRest reports whether Now Playing showed at rest: all open, with
// nothing pulling on it, or all gone.
func (a *app) npAtRest(open bool) bool {
	if open {
		return a.npT.Get() >= 1 && a.npShift.Get() == 0 && !a.npHeld.Get()
	}
	return a.npT.Get() <= 0
}

type pullSample struct {
	at time.Time
	y  float32
}

// nowPlayingLayer holds Now Playing over the whole window. It slides up
// from below the window as it opens, as it is, and back down out of it as
// it closes; with less motion, it only fades. Growing out of the cover, an
// experiment the listener turns on, it grows out of the cover in the
// player bar as it opens, a card that takes the window, the cover flying
// out of the bar to its place, and shrinks back into it as it closes.
// Pulled down, it follows the pointer, growing out of the cover smaller and
// rounder the farther it goes, and let go far or fast enough it falls the
// rest of the way; otherwise it springs back. The layer stays on top all
// the way, rather than leaving as an exit transition would, under the rest
// of the window: that would show it going over the sidebar's material
// while the page above it hid it at once.
func (a *app) nowPlayingLayer(npOpen *ui.Memo[bool]) {
	c := ui.Current()
	size := c.Size()

	initT := float32(0)
	if npOpen.Peek() {
		initT = 1
	}
	openAnim := ui.NewAnimated(initT, ui.Animation{Spring: npSpring})
	pullAnim := ui.NewAnimated(0, ui.Animation{Spring: npSpring})

	// Mirror animated values into app signals for npMorph/npRise/bar cover.
	ui.Watch(openAnim.Get, func(v, _ float32) { a.npT.Set(v) })
	ui.Watch(pullAnim.Get, func(v, _ float32) { a.npShift.Set(v) })

	stillMemo := ui.NewMemo(func() bool {
		a.settingsRev.Get()
		return c.Preferences().ReduceMotion || !a.settings.GrowFromCover
	})
	ui.Watch(stillMemo.Get, func(v, _ bool) { a.npStill.Set(v) })

	var customClose bool
	ui.Watch(npOpen.Get, func(open, prev bool) {
		if open == prev {
			return
		}
		if !open && customClose {
			customClose = false
			return
		}
		target := float32(0)
		if open {
			target = 1
		}
		if c.Preferences().ReduceMotion {
			openAnim.Animate(target, npFade)
		} else {
			openAnim.Animate(target, ui.Animation{Spring: npSpring})
		}
		if !open {
			a.npHeld.Set(false)
			a.npPull = 0
			pullAnim.Animate(0, ui.Animation{Spring: npSpring})
		}
	})

	visible := ui.NewMemo(func() bool {
		if a.ps.track.Get() == nil {
			return false
		}
		return npOpen.Get() || openAnim.Get() > 0 || !openAnim.Settled()
	})
	ui.Watch(visible.Get, func(vis, _ bool) {
		if !vis {
			a.queueAt, a.wallState.track = -1, ""
			a.backdropCache.canvas = nil
			a.backdropCache.before = nil
			a.backdropCache.art = nil
		}
	})

	// Pull-down gesture state on the layer.
	var (
		pressing bool
		startY   float32
		samples  [8]pullSample
		nsamp    int
	)
	record := func(now time.Time, y float32) {
		if nsamp < len(samples) {
			samples[nsamp] = pullSample{now, y}
			nsamp++
			return
		}
		copy(samples[:], samples[1:])
		samples[len(samples)-1] = pullSample{now, y}
	}
	velocity := func(now time.Time) float32 {
		if nsamp < 2 {
			return 0
		}
		last := samples[nsamp-1]
		if now.Sub(last.at) > 100*time.Millisecond {
			return 0
		}
		first := samples[0]
		for i := nsamp - 2; i >= 0; i-- {
			first = samples[i]
			if last.at.Sub(first.at) >= 60*time.Millisecond {
				break
			}
		}
		dt := last.at.Sub(first.at).Seconds()
		if dt <= 0.001 {
			return 0
		}
		return (last.y - first.y) / float32(dt)
	}

	layer := ui.Box().Key("now-playing-layer").Style(
		style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
		style.Invisible(func() bool { return !visible.Get() }),
		style.ClipInset(func() style.Inset {
			if stillMemo.Get() {
				return style.Inset{}
			}
			t, shift := openAnim.Get(), pullAnim.Get()
			k := 1 - clamp01(t)
			if k == 0 && shift == 0 {
				return style.Inset{}
			}
			sz := size.Get()
			w, h := sz.Width, sz.Height
			from := a.npFromRect(w, h)
			radius := npFromRadius*k + 28*clamp01(shift/120)
			return style.Inset{
				Top:    from.Y * k,
				Right:  (w - from.X - from.W) * k,
				Bottom: (h - from.Y - from.H) * k,
				Left:   from.X * k,
				Radius: radius,
			}
		}),
		ui.LiveOpacity(func() float32 {
			if c.Preferences().ReduceMotion {
				if t := openAnim.Get(); t < 1 {
					return max(t, 0)
				}
			}
			return 1
		}),
		ui.LivePose(func() style.Transform {
			t, shift := openAnim.Get(), pullAnim.Get()
			reduce := c.Preferences().ReduceMotion
			still := stillMemo.Get()
			h := max(1, size.Get().Height)
			if still && !reduce {
				// Slide up/down and follow pull down.
				if k := 1 - clamp01(t); k > 0 || shift != 0 {
					return style.Transform{Y: h*k + shift}
				}
				return style.Transform{}
			}
			if !still && shift != 0 {
				pulled := clamp01(shift / h)
				sc := 1 - 0.12*pulled
				return style.Transform{
					OriginX: style.Frac(0.5),
					OriginY: style.Frac(0),
					Scale:   sc,
					Y:       shift,
				}
			}
			return style.Transform{}
		}),
	).PassThrough(func() bool {
		return !npOpen.Get()
	})

	layer.OnPointer(func(ev ui.PointerEvent) {
		h := max(1, size.Get().Height)
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 || !npOpen.Peek() {
				return
			}
			pressing = true
			startY = ev.Window.Y
			nsamp = 0
			record(c.Now(), ev.Window.Y)
		case ui.PointerMove:
			if !pressing || !npOpen.Peek() {
				return
			}
			dy := ev.Window.Y - startY
			if !a.npHeld.Peek() && math.Abs(float64(dy)) < 3 {
				return
			}
			a.npHeld.Set(true)
			a.npPull = dy
			record(c.Now(), ev.Window.Y)
			// Pulled up, it gives less and less.
			pullAnim.Jump(ui.Rubberband(dy, 0, h, h))
		case ui.PointerRelease, ui.PointerCancel:
			if !pressing {
				return
			}
			pressing = false
			held := a.npHeld.Peek()
			pull := a.npPull
			a.npHeld.Set(false)
			a.npPull = 0
			if held && npOpen.Peek() {
				vy := velocity(c.Now())
				if pull > h*0.2 || (pull > 24 && vy > 700) {
					// Let go far enough, or thrown: it falls the rest of the way
					// as fast as it was thrown.
					sp := npSpring
					sp.Velocity = -max(vy, 0) / h
					customClose = true
					a.nowPlaying.Set(false)
					if c.Preferences().ReduceMotion {
						openAnim.Animate(0, npFade)
					} else {
						openAnim.Animate(0, ui.Animation{Spring: sp})
					}
				}
			}
			pullAnim.Animate(0, ui.Animation{Spring: npSpring})
		}
	})

	layer.Children(func() {
		ui.Show(visible.Get, func() {
			a.nowPlayingView()
		})
	})
}

// npFromRect is the player bar's cover, in a window w by h, that Now
// Playing grows out of: where the bar last showed it, or where the bar
// would, before it has.
func (a *app) npFromRect(w, h float32) ui.Rect {
	if a.npFrom.W > 0 {
		return a.npFrom
	}
	return ui.Rect{X: sidebarWidth + 21, Y: h - (playerBarHeight+48)/2, W: 48, H: 48}
}

// npMorph moves e, a cover of Now Playing, out of the player bar's cover
// to its place as Now Playing opens, and back into it as it closes: the
// song in the bar grows into the view.
func (a *app) npMorph(e ui.Element) ui.Element {
	c := ui.Current()
	size := c.Size()
	return e.Style(ui.LivePose(func() style.Transform {
		t := a.npT.Get()
		if t >= 1 || a.npStill.Get() {
			return style.Transform{}
		}
		b := e.LayoutBounds()
		if b.W <= 0 {
			return style.Transform{}
		}
		sz := size.Get()
		from := a.npFromRect(sz.Width, sz.Height)
		k := 1 - t
		s := 1 + (from.W/b.W-1)*k
		return style.Transform{
			OriginX: style.Frac(0),
			OriginY: style.Frac(0),
			X:       (from.X - b.X) * k,
			Y:       (from.Y - b.Y) * k,
			Scale:   s,
		}
	}))
}

// npRadius is the corner radius, r at rest, of a cover size across that
// npMorph moves: its corners, shrinking with it, stay as round on screen
// as they are on its way to the bar's cover's, and are that round as it
// gets there, rather than going sharp and rounding at once as the bar's
// cover takes its place.
func (a *app) npRadius(r, size float32) float32 {
	c := ui.Current()
	t := a.npT.Get()
	if t >= 1 || a.npStill.Get() {
		return r
	}
	sz := c.Size().Get()
	k := 1 - clamp01(t)
	s := 1 + (a.npFromRect(sz.Width, sz.Height).W/max(1, size)-1)*k // as npMorph scales it
	return min(lerp(r, npFromRadius, k)/max(0.01, s), size/2)
}

// npFromRadius is the corner radius of the player bar's cover.
const npFromRadius = 8

// npRise fades e in and lifts it into place as Now Playing opens, once the
// cover is on its way: the nth of the things that do, one after another,
// going again the other way as it closes.
func (a *app) npRise(e ui.Element, n int) ui.Element {
	from := 0.3 + 0.07*float32(n)
	return e.Style(
		ui.LiveOpacity(func() float32 {
			t := a.npT.Get()
			if t >= 1 || a.npStill.Get() {
				return 1
			}
			return smoothstep(from, from+0.4, t)
		}),
		ui.LivePose(func() style.Transform {
			t := a.npT.Get()
			if t >= 1 || a.npStill.Get() {
				return style.Transform{}
			}
			k := smoothstep(from, from+0.4, t)
			return style.Transform{Y: 24 * (1 - k)}
		}),
	)
}

// normalizePane returns a valid Now Playing pane for tr.
func (a *app) normalizePane(tr *music.Track, pane int) int {
	if tr == nil {
		return pane
	}
	switch episode := tr.ShowID != ""; {
	case episode && pane == paneWall:
		pane = paneQueue
	case episode && (pane == paneLyrics || pane == paneStage):
		pane = paneShow
		if a.captionsOn() {
			pane = paneCaptions
		}
	case episode && pane == paneCaptions && !a.captionsShown():
		pane = paneShow
	case !episode && (pane == paneShow || pane == paneCaptions):
		pane = a.lyricsPaneChosen()
	}
	if pane == paneComments && !a.trackLib(tr).can("comments") {
		pane = paneQueue
	}
	return pane
}

// nowPlayingView fills the window with what plays: its cover over a slow
// drift of its own colors, the controls, and lyrics that follow the song.
func (a *app) nowPlayingView() {
	c := ui.Current()
	size := c.Size()

	// Keep comments loaded and npPane valid whenever track/pane/captions change.
	type paneSync struct {
		tr     *music.Track
		pane   int
		capRev int
		setRev int
	}
	ui.Watch(func() paneSync {
		capRev := 0
		if a.captions.rev != nil {
			capRev = a.captions.rev.Get()
		}
		return paneSync{
			tr:     a.ps.track.Get(),
			pane:   a.npPane.Get(),
			capRev: capRev,
			setRev: a.settingsRev.Get(),
		}
	}, func(st, _ paneSync) {
		if st.tr == nil {
			return
		}
		a.commentsFor(st.tr)
		pane := a.normalizePane(st.tr, st.pane)
		if pane != st.pane {
			a.npPane.Set(pane)
		}
		if pane != paneQueue {
			a.queueAt = -1
		}
		if pane != paneWall {
			a.wallState.track = ""
		}
	})

	artMemo := ui.NewMemo(func() *artwork {
		tr := a.ps.track.Get()
		if tr == nil {
			return nil
		}
		return a.art.watch(sized(tr.Album.ImageURL, 600), true)
	})
	shownArt := ui.NewMemo(func() *artwork {
		tr := a.ps.track.Get()
		art := artMemo.Get()
		// The colors stay the last song's while its cover loads, rather than
		// going gray between the two.
		shown := art
		if art == nil && tr != nil && tr.Album.ImageURL != "" {
			shown = a.npArt
		}
		a.npArt = shown
		return shown
	})
	tintMemo := ui.NewMemo(func() style.Color {
		if shown := shownArt.Get(); shown != nil && !shown.failed {
			return shown.tint
		}
		return style.RGB(120, 120, 130)
	})
	accentFn := func() style.Color { return tintMemo.Get().Mix(white, 0.45) }

	pointerIn := ui.NewSignal(false)
	root := ui.Box().Key("now-playing").Style(
		style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
		style.Background(func() style.Color {
			// Near the bar, the card is only its cover, the rest gone clear.
			bg := style.Hex("#0b0b0d")
			if t := a.npT.Get(); t < 1 && !a.npStill.Get() {
				return bg.Alpha(smoothstep(0, 0.35, t))
			}
			return bg
		}),
		style.TextColor(white),
	).OnHover(func(in bool) { pointerIn.Set(in) })

	root.Children(func() {
		// Its colors bloom out of the bar's cover as it opens.
		bloom := ui.Box().Key("bloom").Style(
			style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
			ui.LiveOpacity(func() float32 {
				if t := a.npT.Get(); t < 1 && !a.npStill.Get() {
					return smoothstep(0.05, 0.55, t)
				}
				return 1
			}),
			ui.LivePose(func() style.Transform {
				if t := a.npT.Get(); t < 1 && !a.npStill.Get() {
					sz := size.Get()
					w, h := max(1, sz.Width), max(1, sz.Height)
					from := a.npFromRect(w, h)
					sc := 1 + 0.3*(1-clamp01(t))
					return style.Transform{
						OriginX: style.Frac((from.X + from.W/2) / w),
						OriginY: style.Frac((from.Y + from.H/2) / h),
						Scale:   sc,
					}
				}
				return style.Transform{}
			}),
		).PassThrough(true)
		bloom.Children(func() { a.backdrop(shownArt.Get, tintMemo.Get) })

		// Over the backdrop, which is positioned too: positioned elements
		// paint over those in the flow.
		ui.Column().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).Children(func() {
			a.nowPlayingBody(artMemo.Get, tintMemo.Get, accentFn, pointerIn)
		})
	})
}

func (a *app) nowPlayingBody(artFn func() *artwork, tintFn, accentFn func() style.Color, pointerIn *ui.Signal[bool]) {
	c := ui.Current()
	size := c.Size()
	wFn := func() float32 { return size.Get().Width }
	hFn := func() float32 { return size.Get().Height }

	// The top strip drags the window; the chevron closes the view,
	// showing only while the pointer is in the window, as the pane tabs do.
	a.npRise(ui.Row().Style(style.Height(topBar()), style.Justify(style.Center), style.Align(style.Center)).DragWindow(), 0).Children(func() {
		reveal(ui.Box().Key("close-reveal"), pointerIn).Children(func() {
			iconButton(iconDown, 22, white.Alpha(0.7), T("Close")).Key("np-close").OnClick(func() {
				a.nowPlaying.Set(false)
			})
		})
	})

	effectivePane := ui.NewMemo(func() int {
		a.settingsRev.Get()
		if a.captions.rev != nil {
			a.captions.rev.Get()
		}
		return a.normalizePane(a.ps.track.Get(), a.npPane.Get())
	})

	// Layout mode: 0 = standard split (lyrics/queue/comments/show/captions), 1 = stage, 2 = wall.
	layoutMode := ui.NewMemo(func() int {
		switch effectivePane.Get() {
		case paneStage:
			return 1
		case paneWall:
			return 2
		default:
			return 0
		}
	})

	ui.DynamicOn(layoutMode.Get, func(mode int) {
		switch mode {
		case 1:
			// The stage takes the whole view: the lyrics are the show, the
			// controls a slim bar at the foot.
			a.npRise(reveal(npTabsRow(wFn), pointerIn), 0).Children(func() {
				a.paneTabs()
				a.stageStyleButton()
			})
			ui.DynamicOn(func() *music.Track { return a.ps.track.Get() }, func(tr *music.Track) {
				if tr == nil {
					return
				}
				a.stage(tr, accentFn)
				a.stageBar(tr, artFn, accentFn)
			})
		case 2:
			// The wall takes the whole view too, under the song playing.
			a.wallPane(artFn, accentFn, pointerIn)
		default:
			coverSizeFn := func() float32 {
				side := float32(math.Min(float64(wFn())*0.36, 440))
				// The cover leaves room above it for the tabs, starting as far
				// under them as the wall's song does.
				return min(side, hFn()-436)
			}
			// The column is as wide as the cover, for the cover, what plays
			// and the tabs over it to start at one edge, but wide enough for
			// the controls.
			sideFn := func() float32 { return max(coverSizeFn(), 280) }

			a.npRise(reveal(npTabsRow(wFn), pointerIn), 0).Children(func() { a.paneTabs() })

			ui.Row().Style(
				style.Grow(1),
				style.PaddingTop(0),
				style.PaddingBottom(44),
				style.PaddingLeft(func() float32 { return npSideX(wFn()) }),
				style.PaddingRight(func() float32 { return npSideX(wFn()) }),
				style.Gap(72),
				style.Align(style.Stretch),
			).Children(func() {
				ui.Column().Style(
					style.Width(func() style.Length { return style.Length(sideFn()) }),
					style.Gap(0),
				).Children(func() {
					// The column sits in the middle of its room, but never
					// closer to the tabs than npCoverTop: what shows only at
					// times, such as the radio's chip over the title, would
					// lift the cover up against them, so it pushes the
					// controls down into the room under them instead.
					ui.Box().Key("over-cover").Style(style.Grow(1), style.Basis(0), style.MinHeight(npCoverTop))
					// The cover flies out of the bar's as Now Playing opens.
					a.npMorph(ui.Box().Key("cover-morph").Style(
						style.Width(func() style.Length { return style.Length(coverSizeFn()) }),
						style.Height(func() style.Length { return style.Length(coverSizeFn()) }),
						style.AlignSelf(style.Start),
					)).Children(func() {
						a.npCover(artFn, coverSizeFn, tintFn)
					})

					a.npRise(ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Margin(36, 0, 18, 0)), 1).Children(func() {
						ui.DynamicOn(func() *music.Track { return a.ps.track.Get() }, func(tr *music.Track) {
							if tr == nil {
								return
							}
							ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(4)).Children(func() {
								ui.Show(func() bool { return a.ps.radio.Get() != "" }, func() {
									a.radioChip(a.ps.radio.Get)
								})
								ui.Text(tr.Name).Style(style.FontSize(22), style.FontWeight(700), style.LetterSpacing(-0.3), style.SingleLine(true))
								a.artistLinks(tr, white.Alpha(0.6), white, true).Style(style.FontSize(15), style.SingleLine(true))
							})
							a.likeButton(tr, 22, white.Alpha(0.7)).Key("np-like")
							a.songMenu(tr, 22, white.Alpha(0.7)).Key("np-menu").Style(style.Margin(0, -8, 0, 0))
						})
					})

					a.npRise(a.scrubber(&a.npScrub, white.Alpha(0.18), white.Alpha(0.9), 16, func() style.Color {
						return accentFn().Mix(white, 0.35)
					}), 2)

					// As tall with the quality's badge as without it: the badge goes
					// while the next song loads, and the column would move with it.
					a.npRise(ui.Row().Style(style.Height(16), style.Align(style.Center)), 2).Children(func() {
						ui.Text(func() string { return clock(a.ps.pos.Get()) }).Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(white.Alpha(0.5)))
						ui.Spacer()
						ui.Show(func() bool { return isLossless(a.ps.stream.Get()) }, func() {
							qualityBadge()
						})
						ui.Spacer()
						ui.Text(func() string {
							if a.ps.loading.Get() {
								return T("Buffering…")
							}
							return "-" + clock(a.ps.dur.Get()-a.ps.pos.Get())
						}).Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(white.Alpha(0.5)))
					})
					a.npRise(ui.Box().Style(style.Margin(14, 0, 18, 0)), 3).Children(func() {
						a.transportDyn(white, white.Alpha(0.45), accentFn, 28)
					})
					a.npRise(ui.Row().Style(style.Justify(style.Center)), 4).Children(func() {
						a.vocalControl(white.Alpha(0.7))
						a.volumeSlider(white.Alpha(0.7), white.Alpha(0.18), 180)
					})
					ui.Box().Key("under-controls").Style(style.Grow(1), style.Basis(0))
				})

				pane := ui.Column().Key("pane").Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
				a.npRise(pane, 2)
				pane.Children(func() {
					// The pane starts where the cover does as tall as its room,
					// below the tabs, which start level with the pane's top: they
					// come and go with the pointer, so they sit out of the flow,
					// never over it. In a tall window, where the cover sinks into
					// the middle of its column, the pane stays up there: level
					// with the cover, it left the top of the window empty, cutting
					// off the lines before the one sung.
					ui.Box().Style(style.Height(npCoverTop))
					type paneKey struct {
						pane    int
						trackID string
					}
					pk := ui.NewMemo(func() paneKey {
						p := effectivePane.Get()
						if p == paneQueue {
							// Keep the queue list mounted across track changes.
							return paneKey{pane: p}
						}
						id := ""
						if tr := a.ps.track.Get(); tr != nil {
							id = tr.Source + "\x00" + tr.ID
						}
						return paneKey{pane: p, trackID: id}
					})
					ui.DynamicOn(pk.Get, func(k paneKey) {
						tr := a.ps.track.Peek()
						if tr == nil {
							return
						}
						switch k.pane {
						case paneLyrics:
							a.lyricsPane(tr)
						case paneComments:
							a.commentsPane(tr)
						case paneShow:
							a.showPane(tr)
						case paneCaptions:
							a.captionsPane(tr)
						default:
							a.queuePane()
						}
					})
				})
			})
		}
	})
}

// npMaxWidth is how wide the cover and the pane beside it go, at most.
const npMaxWidth = 1280

// npSideX is how far in from the sides of a view w wide the cover and the
// pane beside it are: in a wide window they keep together in the middle,
// rather than the pane taking all the width the cover leaves.
func npSideX(w float32) float32 {
	return max(72, (w-npMaxWidth)/2)
}

// npTabsHeight is how tall the row of Now Playing's tabs is, for what is
// under it to start below it.
const npTabsHeight = 28

// npCoverTop is how far under the strip along the top Now Playing's cover
// starts, at the least, and the pane beside it: clear of the tabs over
// them. It is where the cover starts as tall as its room.
const npCoverTop = npTabsHeight + 22

// npTabsRow is the row of Now Playing's tabs, in the same place for every
// pane, so that they stay put going from one to another: at the top, level
// with the cover's left. They start from the left, so that only the last,
// the comments, moves as its count changes.
func npTabsRow(wFn func() float32) ui.Element {
	return ui.Row().Key("tabs").Style(
		style.Position(style.Absolute),
		style.Top(topBar()),
		style.Left(func() style.Length { return style.Length(npSideX(wFn())) }),
		style.Height(npTabsHeight),
		style.Gap(6),
		style.Align(style.Center),
	)
}

// reveal fades e in while the pointer is in the window, and out when it
// leaves.
func reveal(e ui.Element, shown *ui.Signal[bool]) ui.Element {
	op := ui.AnimateTo(func() float32 {
		if shown.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 200 * time.Millisecond, NonMotion: true})
	return e.Style(ui.LiveOpacity(op))
}

// lyricsPaneChosen is the pane of lyrics the listener chose last: what
// the app starts on, before the player is made. Now Playing shows what an
// episode is about in place of either.
func (a *app) lyricsPaneChosen() int {
	if a.settings.LyricsStage {
		return paneStage
	}
	return paneLyrics
}

// The panes of Now Playing.
const (
	paneLyrics = iota
	paneQueue
	paneStage
	paneComments
	paneShow
	paneCaptions
	paneWall
)

// npTab is a tab of Now Playing: its pane, and what it says.
type npTab struct {
	pane  int
	label string
}

// npTabs returns the tabs of Now Playing, in order, for what plays: ⌘1
// chooses the first, ⌘2 the second, and on.
func (a *app) npTabs() []npTab {
	tr := a.pl.Current()
	var tabs []npTab
	if tr != nil && tr.ShowID != "" {
		tabs = []npTab{{paneShow, T("About")}}
		if a.captionsShown() {
			tabs = append(tabs, npTab{paneCaptions, T("Captions")})
		}
		tabs = append(tabs, npTab{paneQueue, T("Up Next")})
	} else {
		tabs = []npTab{{paneLyrics, T("Lyrics")}, {paneStage, T("Stage")}, {paneQueue, T("Up Next")}, {paneWall, T("Wall")}}
	}
	if tr != nil && a.trackLib(tr).can("comments") {
		tabs = append(tabs, npTab{paneComments, T("Comments")})
	}
	return tabs
}

func (a *app) paneTabs() {
	tabs := ui.NewMemoFunc(func() []npTab {
		a.ps.track.Get()
		return a.npTabs()
	}, slices.Equal)
	ui.For(tabs, func(t npTab) int { return t.pane }, func(t npTab) {
		a.paneTab(t.pane, t.label)
	})
}

// choosePane shows pane i in Now Playing, remembering lyrics or the stage,
// whichever was chosen, for the next song.
func (a *app) choosePane(i int) {
	a.npPane.Set(i)
	if (i == paneLyrics || i == paneStage) && a.settings.LyricsStage != (i == paneStage) {
		a.settings.LyricsStage = i == paneStage
		a.settings.save()
		bump(a.settingsRev)
	}
}

// radioChip says which radio plays, over the title: a click on it, or on
// its cross, leaves the radio, playing on the song.
func (a *app) radioChip(nameFn func() string) {
	hovered := ui.NewSignal(false)
	bg := ui.AnimateColorTo(func() style.Color {
		if hovered.Get() {
			return white.Alpha(0.12)
		}
		return style.Transparent
	}, ui.Animation{Duration: 120 * time.Millisecond})
	exitFn := func() string { return Tf("Leave %s", radioLabel(nameFn())) }
	chip := ui.ButtonBase().Key("radio-chip").Style(
		style.Gap(5), style.Padding(3, 6, 3, 8), style.Margin(0, 0, 4, -8), style.Radius(999),
		style.Align(style.Center), style.AlignSelf(style.Start),
		style.Background(bg.Get),
		style.TextColor(func() style.Color {
			if hovered.Get() {
				return white.Alpha(0.85)
			}
			return white.Alpha(0.6)
		}),
	).FocusRing(false).Label(exitFn).Tooltip(exitFn).OnHover(func(in bool) { hovered.Set(in) })
	chip.Children(func() {
		ui.Icon(iconRadio).Style(style.Width(12), style.Height(12))
		ui.Text(func() string { return radioLabel(nameFn()) }).Style(style.FontSize(11.5), style.FontWeight(700), style.LetterSpacing(0.3))
		ui.Icon(iconX).Style(style.Width(11), style.Height(11), style.Opacity(func() float32 {
			if hovered.Get() {
				return 1
			}
			return 0.5
		}))
	})
	chip.OnClick(func() {
		a.exitRadio()
	})
}

func isLossless(st *music.Stream) bool {
	return st != nil && (st.Quality == "lossless" || st.Type == "flac" || st.Type == "wav")
}

// qualityBadge marks a lossless stream, as it plays.
func qualityBadge() {
	ui.Text(T("Lossless")).Style(
		style.FontSize(9.5), style.FontWeight(800), style.LetterSpacing(0.6),
		style.TextColor(style.Hex("#f5d58a")), style.Padding(1, 6), style.Radius(4),
		style.BorderWidth(1), style.BorderColor(style.Hex("#f5d58a").Alpha(0.55)),
	)
}

// stageBar is the slim bar along the foot of the stage: what plays, where
// it is, and the controls.
func (a *app) stageBar(tr *music.Track, artFn func() *artwork, accentFn func() style.Color) {
	ui.Column().Style(style.Padding(0, 48, 28, 48), style.Gap(10)).Children(func() {
		a.npRise(a.scrubber(&a.npScrub, white.Alpha(0.18), white.Alpha(0.9), 14, func() style.Color {
			return accentFn().Mix(white, 0.35)
		}), 2)
		ui.Row().Style(style.Gap(14), style.Align(style.Center)).Children(func() {
			ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(12), style.Align(style.Center)).Children(func() {
				bmpMemo := ui.NewMemo(func() *ui.Bitmap { return bitmap(artFn()) })
				ui.Show(func() bool { return bmpMemo.Get() != nil }, func() {
					cov := a.npMorph(ui.Box().Key(tr.ID).Style(style.Width(44), style.Height(44)))
					cov.Children(func() {
						ui.Image(func() ui.ImageSource { return bmpMemo.Get() }).Fit(ui.Cover).Style(
							style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
							style.Radius(func() float32 { return a.npRadius(8, 44) }),
						)
					})
				})
				// All but the cover, which flies to the bar's, fade as the
				// rest of Now Playing does.
				a.npRise(ui.Row().Style(style.Shrink(1), style.MinWidth(0), style.Gap(12), style.Align(style.Center)), 3).Children(func() {
					ui.Column().Style(style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(tr.Name).Style(style.FontSize(14), style.FontWeight(700), style.SingleLine(true))
						a.artistLinks(tr, white.Alpha(0.55), white).Style(style.FontSize(12), style.SingleLine(true))
					})
					a.likeButton(tr, 17, white.Alpha(0.6)).Key("stage-like")
					a.songMenu(tr, 17, white.Alpha(0.6)).Key("stage-menu").Style(style.Margin(0, 0, 0, -10))
				})
			})
			a.npRise(ui.Row(), 3).Children(func() { a.transport(white, white.Alpha(0.45), white, 22) })
			a.npRise(ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Justify(style.End)), 4).Children(func() {
				ui.Text(func() string {
					return clock(a.ps.pos.Get()) + " / " + clock(a.ps.dur.Get())
				}).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(white.Alpha(0.5)))
			})
		})
	})
}

func (a *app) paneTab(i int, label string) {
	hovered := ui.NewSignal(false)
	active := ui.NewMemo(func() bool { return a.npPane.Get() == i })
	bg := ui.AnimateColorTo(func() style.Color {
		if active.Get() {
			return white.Alpha(0.14)
		}
		if hovered.Get() {
			return white.Alpha(0.06)
		}
		return style.Transparent
	}, ui.Animation{Duration: 120 * time.Millisecond})
	fg := func() style.Color {
		if active.Get() {
			return white
		}
		return white.Alpha(0.55)
	}
	b := ui.ButtonBase().Key(i).Style(
		style.Padding(6, 14), style.Radius(999),
		style.Background(bg.Get),
	).FocusRing(false).Label(label).OnHover(func(in bool) { hovered.Set(in) })
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(fg))
		if i == paneComments {
			a.rollCount(fg)
		}
	})
	b.OnClick(func() {
		a.choosePane(i)
	})
}

// watchTimedIndex tracks the active line index of linesFn, waking only when
// playback reaches the next line (or on seek/play changes).
func (a *app) watchTimedIndex(linesFn func() []lyrics.Line, adjust func(lines []lyrics.Line, pos time.Duration, i int) int) *ui.Signal[int] {
	c := ui.Current()
	pl := a.pl
	eval := func(lines []lyrics.Line, pos time.Duration) (int, int) {
		raw := lyrics.Index(lines, pos)
		shown := raw
		if adjust != nil {
			shown = adjust(lines, pos, raw)
		}
		return raw, shown
	}
	_, initShown := eval(ui.Untrack(linesFn), pl.Position())
	cur := ui.NewSignal(initShown).OwnedWrite()
	tick := ui.NewSignal(0).OwnedWrite()

	type snap struct {
		n       int
		playing bool
		seek    int
		tick    int
	}
	ui.Watch(func() snap {
		lines := linesFn()
		return snap{
			n:       len(lines),
			playing: a.ps.playing.Get(),
			seek:    a.ps.seekRev.Get(),
			tick:    tick.Get(),
		}
	}, func(st, _ snap) {
		lines := ui.Untrack(linesFn)
		pos := pl.Position()
		raw, shown := eval(lines, pos)
		cur.Set(shown)
		if st.playing && raw+1 < len(lines) {
			wait := max(time.Millisecond, lines[raw+1].At-pos+20*time.Millisecond)
			cancel := c.After(wait, func() {
				tick.Set(tick.Peek() + 1)
			})
			ui.OnCleanup(cancel)
		}
	})
	return cur
}

// wordNextWait returns how long until a word in words changes brightness:
// 50ms while a word is actively lighting up, the wait until the next word
// starts, or -1 once all words have finished lighting.
func wordNextWait(words []lyrics.Word, pos time.Duration) time.Duration {
	next := time.Duration(-1)
	for _, w := range words {
		end := max(w.End, w.Start+50*time.Millisecond)
		if pos >= w.Start && pos < end {
			return 50 * time.Millisecond
		}
		if pos < w.Start {
			d := w.Start - pos
			if next < 0 || d < next {
				next = d
			}
		}
	}
	return next
}

func (a *app) lyricsPane(tr *music.Track) {
	c := ui.Current()
	size := c.Size()
	pl := a.pl
	linesFn := func() ([]lyrics.Line, bool) {
		a.ps.lyricsRev.Get()
		return pl.Lyrics()
	}
	q := a.quietShown(tr, linesFn)

	mode := ui.NewMemo(func() int {
		lines, loaded := linesFn()
		if len(lines) > 0 {
			return 2
		}
		if loaded {
			return 1
		}
		return 0
	})

	ui.DynamicOn(mode.Get, func(m int) {
		if m < 2 {
			col := ui.Column().Style(style.Grow(1))
			if m == 1 {
				col.Style(style.Align(style.Center), style.Justify(style.Center))
			}
			quietUnder(col, q.dim)
			col.Children(func() {
				if m == 0 {
					lyricsSkeleton(npShimmer())
					return
				}
				ui.Text(T("No lyrics. Enjoy the music.")).Style(style.FontSize(24), style.FontWeight(700), style.TextColor(white.Alpha(0.4)))
			})
			return
		}
		if key := tr.Source + "\x00" + tr.ID; a.lyricTrack != key {
			a.lyricTrack, a.lyricAt = key, -2
			a.lyricScroll.ScrollTo(0, 0)
		}
		onlyLines := func() []lyrics.Line {
			l, _ := linesFn()
			return l
		}
		cur := a.watchTimedIndex(onlyLines, nil)
		scroll := ui.ScrollView().Key("lyrics").Style(
			style.Grow(1),
			style.PaddingTop(0),
			style.PaddingRight(8),
			style.PaddingLeft(0),
			style.PaddingBottom(func() float32 { return size.Get().Height * 0.5 }),
			style.Invisible(func() bool { return q.dim.Get() > 0.98 }),
		).TrackScroll(a.lyricScroll)
		a.timedLines(scroll, onlyLines, cur.Get, linesStyle{size: 30, weight: 800, lineHeight: 1.25}, q.quiet.Get, nil)
	})
	a.quietCard(q, func() style.Length { return style.Length(size.Get().Height * 0.18) })
}

// linesStyle is how timedLines sets its lines: the size, weight and
// leading of their type.
type linesStyle struct {
	size       float32
	weight     int
	lineHeight float32
}

// timedLines fills scroll with lines that follow the track playing:
// the line at cur lit, and brought to a third of the way down once it
// changes, but none with cur -1 before the first; a click on one seeks
// to it. foot, if set, follows the lines.
func (a *app) timedLines(scroll ui.Element, linesFn func() []lyrics.Line, curFn func() int, st linesStyle, quietFn func() bool, foot func()) {
	c := ui.Current()
	pl := a.pl
	lineEls := map[int]ui.Element{}

	indices := ui.NewMemoFunc(func() []int {
		n := len(linesFn())
		out := make([]int, n)
		for i := range n {
			out[i] = i
		}
		return out
	}, slices.Equal)

	// Scroll active line to a third of the way down when cur changes.
	scrollToCur := func(cur int) bool {
		box := scroll.Bounds()
		if box.H <= 0 {
			return false
		}
		target := float32(0)
		if cur >= 0 {
			el, ok := lineEls[cur]
			if !ok || !el.Valid() {
				return false
			}
			lb := el.LayoutBounds()
			if lb.H <= 0 {
				return false
			}
			y := ui.Untrack(a.lyricScroll.Y)
			target = lb.Y - box.Y + y - box.H*0.3
		}
		maxY := ui.Untrack(a.lyricScroll.MaxY)
		target = min(max(0, target), maxY)
		a.lyricAt = cur
		a.lyricScroll.ScrollTo(0, target, ui.Smooth)
		return true
	}

	retry := ui.NewSignal(0).OwnedWrite()
	ui.Watch(func() struct {
		cur   int
		n     int
		retry int
	} {
		return struct {
			cur   int
			n     int
			retry int
		}{curFn(), len(linesFn()), retry.Get()}
	}, func(s, _ struct {
		cur   int
		n     int
		retry int
	}) {
		if s.cur == a.lyricAt && a.lyricAt != -2 {
			return
		}
		if !scrollToCur(s.cur) {
			// Not laid out yet: try again on the next frame.
			loop := ui.OnFrame(func(f ui.Frame) bool {
				if scrollToCur(s.cur) {
					return false
				}
				return true
			})
			ui.OnCleanup(loop.Stop)
		}
	})

	scroll.Children(func() {
		ui.Column().Style(style.Gap(6)).Children(func() {
			ui.For(indices, func(i int) int { return i }, func(i int) {
				lines := ui.Untrack(linesFn)
				if i >= len(lines) {
					return
				}
				l := lines[i]
				lang := lyrics.Lang(lines)
				hovered := ui.NewSignal(false)
				on := ui.NewMemo(func() bool { return curFn() == i })

				scale := ui.AnimateTo(func() float32 {
					if on.Get() {
						return 1
					}
					return 0.94
				}, ui.Animation{Spring: ui.SpringOptions{Duration: 600 * time.Millisecond, Bounce: 0.1}})

				alpha := ui.AnimateTo(func() float32 {
					al := float32(0.28)
					if on.Get() {
						al = 1
					} else if hovered.Get() {
						al = 0.55
					}
					if quietFn != nil && quietFn() {
						// Nearly gone under a hot comment.
						al *= quietFaded
					}
					return al
				}, ui.Animation{Duration: 380 * time.Millisecond, NonMotion: true})

				line := ui.ButtonBase().Key(i).Style(
					style.Direction(style.Vertical), style.Align(style.Start),
					style.Padding(10, 12), style.Radius(12), style.Gap(6),
					style.Hover(style.Background(white.Alpha(0.06))),
					style.Origin(0, 0.5),
					ui.LivePose(ui.AnimatedPose{Scale: scale}),
				).FocusRing(false).Label(l.Text).OnHover(func(in bool) { hovered.Set(in) })
				lineEls[i] = line
				ui.OnCleanup(func() { delete(lineEls, i) })

				line.Children(func() {
					// The line fades at paint time without rebuilding styles.
					text := ui.Column().Style(
						style.Align(style.Start), style.Gap(6),
						ui.LiveOpacity(alpha),
					)
					text.Children(func() {
						if len(l.Words) > 0 {
							ui.Show(on.Get, func() {
								// The line sung lights up word by word as it is sung.
								wpos := ui.NewSignal(pl.Position()).OwnedWrite()
								wtick := ui.NewSignal(0).OwnedWrite()
								type wordWatch struct {
									playing bool
									quiet   bool
									seek    int
									tick    int
								}
								ui.Watch(func() wordWatch {
									return wordWatch{
										playing: a.ps.playing.Get(),
										quiet:   quietFn != nil && quietFn(),
										seek:    a.ps.seekRev.Get(),
										tick:    wtick.Get(),
									}
								}, func(ws, _ wordWatch) {
									pos := pl.Position()
									wpos.Set(pos)
									if !ws.playing || ws.quiet {
										return
									}
									wait := wordNextWait(l.Words, pos)
									if wait < 0 {
										return
									}
									cancel := c.After(wait+5*time.Millisecond, func() {
										wtick.Set(wtick.Peek() + 1)
									})
									ui.OnCleanup(cancel)
								})
								ui.RichText(func() {
									for wi, wd := range l.Words {
										w := wd
										step := ui.NewMemo(func() int {
											lit := clamp01(float32((wpos.Get() - w.Start).Seconds() / max(0.05, (w.End-w.Start).Seconds())))
											return int(lit*20 + 0.5)
										})
										ui.Text(w.Text).Key(wi).Style(style.TextColor(func() style.Color {
											return white.Alpha(0.38 + 0.62*float32(step.Get())/20)
										}))
									}
								}).Key("words").Lang(lang).Style(style.FontSize(st.size), style.FontWeight(style.Weight(st.weight)), style.LineHeight(st.lineHeight), style.LetterSpacing(-0.4))
							}, func() {
								ui.Text(l.Text).Lang(lang).Style(style.FontSize(st.size), style.FontWeight(style.Weight(st.weight)), style.LineHeight(st.lineHeight), style.LetterSpacing(-0.4), style.TextColor(white))
							})
						} else {
							ui.Text(l.Text).Lang(lang).Style(style.FontSize(st.size), style.FontWeight(style.Weight(st.weight)), style.LineHeight(st.lineHeight), style.LetterSpacing(-0.4), style.TextColor(white))
						}
						if l.Translation != "" {
							ui.Text(l.Translation).Style(style.FontSize(17), style.FontWeight(600), style.TextColor(white.Alpha(0.7)))
						}
					})
				})
				line.OnClick(func() {
					pl.Seek(l.At)
				})
			})
		})
		if foot != nil {
			foot()
		}
	})
}

// queuePane lists the whole queue in play order, the track playing marked
// among the others: a click plays one there, and the list stays as it is.
func (a *app) queuePane() {
	pl := a.pl
	orderMemo := ui.NewMemoFunc(func() []int {
		a.ps.queueRev.Get()
		order, _ := pl.PlayOrder()
		return slices.Clone(order)
	}, slices.Equal)
	atMemo := ui.NewMemo(func() int {
		a.ps.queueRev.Get()
		a.ps.track.Get()
		_, at := pl.PlayOrder()
		return at
	})

	list := ui.List(orderMemo, func(i int) int { return i }, func(i int, r ui.ListRow) {
		q := pl.Queue()
		if i < 0 || i >= len(q) {
			return
		}
		tr := &q[i]
		playing := ui.NewMemo(func() bool {
			at := atMemo.Get()
			order := orderMemo.Get()
			return at >= 0 && at < len(order) && order[at] == i
		})
		row := ui.ButtonBase().Key(i).Style(
			style.Height(58), style.Padding(0, 10, 0, 10), style.Gap(14), style.Radius(12), style.Align(style.Center),
			style.Dynamic(func() style.Attr {
				if playing.Get() {
					return style.Of(
						style.Background(white.Alpha(0.12)),
						style.Hover(style.Background(white.Alpha(0.12))),
					)
				}
				return style.Of(
					style.Background(style.Transparent),
					style.Hover(style.Background(white.Alpha(0.08))),
				)
			}),
		).FocusRing(false).Label(tr.Name).ContextMenu(a.songItems(tr, ""))
		if tr.Unavailable {
			row.Style(style.Opacity(0.4))
		}
		row.Children(func() {
			a.cover(tr.Album.ImageURL, 96, 42, 7)
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Text(tr.Name).Style(style.FontSize(14), style.FontWeight(600), style.SingleLine(true))
				a.artistLinks(tr, white.Alpha(0.55), white).Style(style.FontSize(12.5), style.SingleLine(true))
			})
			ui.Text(clock(tr.Length())).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(white.Alpha(0.4)))
		})
		row.OnClick(func() {
			if !tr.Unavailable && !playing.Peek() {
				pl.Jump(i)
			}
		})
	}).RowHeight(60).Style(style.Grow(1), style.Padding(8, 0, 40, 0), style.Gap(2))
	list.Element.Key("queue")

	// Opened, it shows the track playing at its top; after, it follows it
	// as little as keeps it in view.
	ui.Watch(atMemo.Get, func(at, _ int) {
		if at < 0 || at == a.queueAt {
			return
		}
		if a.queueAt < 0 {
			list.ScrollTo(at, style.Start)
		} else {
			list.Reveal(at, 0, 58)
		}
		a.queueAt = at
	})
}
