package app

import (
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mygo-music/internal/i18n"
	"mygo-music/internal/local"
	"mygo-music/internal/music"
	"mygo-music/internal/plugin"
)

// openSettings shows the settings window, opening it the first time.
func (a *app) openSettings() {
	if a.win == nil {
		return // no app to show a window in, as in tests
	}
	if a.settingsWin != nil {
		a.settingsWin.Show()
		a.settingsWin.Focus()
		a.measureCache()
		return
	}
	a.measureCache()
	a.settingsWin = mygo.NewWindow(mygo.WindowOptions{
		Title:     T("Settings"),
		Width:     780,
		Height:    640,
		MinWidth:  640,
		MinHeight: 420,
		// Its sidebar reaches up under the window buttons, as the main window's does.
		TitleBarStyle:        mygo.TitleBarHidden,
		TitleBarHeight:       buttonsHeight,
		TrafficLightPosition: &mygo.Point{X: 20, Y: 20},
		// A new key: the size kept for the old, narrower window doesn't fit this.
		StateKey:        "settings-pages",
		DisableMaximize: true,
		DisableMinimize: true,
		// The app's menu has nothing for this window: on Linux and
		// Windows it stays out of sight until Alt shows it.
		AutoHideMenuBar: true,
		BackgroundColor: "light-dark(#f4f4f6, #1c1c1f)",
		Content:         ui.View(a.settingsView),
	})
	a.settingsWin.OnClosed(func() {
		a.settingsWin = nil
		a.syncDock()
	})
	a.syncDock()
}

// openPlugins shows the Plugins page in the main window, on its Installed tab,
// where plugins are set up.
func (a *app) openPlugins() {
	a.showMain()
	a.open(route{page: pagePlugins})
}

// changed applies the settings everywhere and keeps them.
func (a *app) changed() {
	a.settings.save()
	a.settings.applyAppearance()
	if a.notch != nil {
		a.notch.setEnabled(a.settings.Notch)
	}
	bump(a.settingsRev)
}

// systemLanguages are the languages the system prefers; tests replace it.
var systemLanguages = func() []string { return mygo.App.PreferredLanguages() }

// setLanguage speaks another language from now on: the views say it as they
// redraw; the menus, and what the sources wrote out in it, are made anew.
func (a *app) setLanguage(code string) {
	a.settings.Language = code
	i18n.SetLanguage(i18n.Resolve(code, systemLanguages()))
	a.changed()
	if a.win != nil {
		a.setMenu()
		a.refreshTray()
	}
	if a.settingsWin != nil {
		a.settingsWin.SetTitle(T("Settings"))
	}
	if lib := a.libOf(local.ID); lib != nil {
		a.libraryChanged(lib)
	}
	// A plugin's pages are in the language it was asked in.
	if lib := a.library; pluginOf(lib) != nil {
		a.libraryChanged(lib)
	}
}

// choice is a select of labels, to translate, calling onChange with the index
// chosen when the user picks another option.
func choice(key, label string, labels []string, at func() int, onChange func(int)) {
	names := make([]string, len(labels))
	for i, l := range labels {
		names[i] = T(l)
	}
	chosen := ui.NewSignal(names[max(ui.Untrack(at), 0)])
	ui.Watch(at, func(i, _ int) {
		chosen.Set(names[max(i, 0)])
	})
	ui.Select(chosen, names).Key(key).Label(label).Style(style.Width(170)).OnChange(func() {
		v := chosen.Peek()
		for i, n := range names {
			if n == v {
				onChange(i)
				return
			}
		}
	})
}

// settingsSwitch is a toggle switch kept in sync with get and calling onChange
// when toggled by the listener.
func settingsSwitch(key, label string, get func() bool, disabled func() bool, onChange func(bool)) {
	on := ui.NewSignal(ui.Untrack(get))
	ui.Watch(get, func(v, _ bool) { on.Set(v) })
	sw := ui.Switch(on, "").Key(key).Label(label).OnChange(func() {
		onChange(on.Peek())
	})
	if disabled != nil {
		sw.Disabled(disabled)
	}
}

// settingsRow is a setting of the settings window: what it is, what it means,
// and its control. It shows if a search finds it.
type settingsRow func(label, desc string, control func())

// settingsBlock is anything else in the settings, which a search finds by text.
type settingsBlock func(text string, draw func())

// settingsSection is a page of the settings. Its build only says what it has
// through row and block, for a search to go through them without drawing.
type settingsSection struct {
	id, title string
	icon      *ui.SVG
	build     func(row settingsRow, block settingsBlock)
}

// settingsMatch reports whether a search, lower case, finds any of the texts.
func settingsMatch(query string, texts ...string) bool {
	for _, t := range texts {
		if strings.Contains(strings.ToLower(t), query) {
			return true
		}
	}
	return false
}

func (a *app) settingsView() {
	c := ui.Current()
	c.SetThemes(appThemes())
	p := a.pal
	c.Root().Style(style.Background(p.bg))
	ui.Shortcut(ui.Cmd, ui.KeyW, func() {
		if a.settingsWin != nil {
			a.settingsWin.Close()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyF, func() { a.settingsSearchBox.Focus() })

	queryMemo := ui.NewMemo(func() string {
		return strings.ToLower(strings.TrimSpace(a.settingsQuery.Get()))
	})
	langMemo := ui.NewMemo(func() string {
		a.settingsRev.Get()
		return a.settings.Language
	})

	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
		// Under the window buttons where they sit over the sidebar. Where nothing
		// takes the press, it moves the window, as the title bar it reaches into would.
		ui.Column().Style(
			style.Width(settingsSidebarWidth), style.NoShrink(true),
			style.Padding(14, 12, 14, 12),
			style.PaddingTop(func() float32 {
				if c.TitleBar().Get().Left > 0 {
					return topBar() + 4
				}
				return 14
			}),
			style.Gap(2), style.Background(p.sidebar),
		).DragWindow().Children(func() {
			a.settingsSearch(p)
			type navKey struct {
				lang    string
				libsRev int
			}
			nk := ui.NewMemo(func() navKey {
				return navKey{lang: langMemo.Get(), libsRev: a.libsRev.Get()}
			})
			ui.DynamicOn(nk.Get, func(_ navKey) {
				sections := a.settingsSections(p)
				for _, sec := range sections {
					s := sec
					selected := ui.NewMemo(func() bool {
						if queryMemo.Get() != "" {
							return false
						}
						cur := sections[0].id
						page := a.settingsPage.Get()
						for _, x := range sections {
							if x.id == page {
								cur = x.id
								break
							}
						}
						return s.id == cur
					})
					a.settingsNavItem(p, s, selected)
				}
			})
		})
		ui.Box().Style(style.Width(1), style.NoShrink(true), style.Background(p.hairline))

		// The page's title is in the header, the strip the window buttons leave. What
		// scrolls goes under a hard edge there, showing only once there's something under it.
		pad := max(24, topBar()+6)
		headerHovered := ui.NewSignal(false)
		underTop := ui.NewMemo(func() bool {
			return a.settingsScroll.Y() > 0.5
		})
		ui.Watch(underTop.Get, func(u, _ bool) { a.settingsUnderTop = u })

		ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			type contentKey struct {
				page       string
				query      string
				lang       string
				libsRev    int
				cacheUsed  int64
				capRev     int
				updaterRev int
			}
			ck := ui.NewMemo(func() contentKey {
				capRev := 0
				if a.captions.rev != nil {
					capRev = a.captions.rev.Get()
				}
				return contentKey{
					page:       a.settingsPage.Get(),
					query:      queryMemo.Get(),
					lang:       langMemo.Get(),
					libsRev:    a.libsRev.Get(),
					cacheUsed:  a.cacheUsed.Get(),
					capRev:     capRev,
					updaterRev: a.updaterRev.Get(),
				}
			})
			ui.DynamicOn(ck.Get, func(k contentKey) {
				sections := a.settingsSections(p)
				current := sections[0]
				for _, sec := range sections {
					if sec.id == k.page {
						current = sec
					}
				}
				a.settingsScroll.ScrollTo(0, 0)
				ui.ScrollView().Key(current.id+"\x00"+k.query).TrackScroll(a.settingsScroll).Style(
					style.Width(style.Fill), style.Height(style.Fill), style.Padding(pad, 28, 32, 28), style.Gap(8),
				).Children(func() {
					if k.query == "" {
						a.settingsGroup(p, current, "", "")
						return
					}
					found := false
					for _, sec := range sections {
						if a.settingsFinds(sec, k.query) {
							found = true
							a.settingsGroup(p, sec, sec.title, k.query)
						}
					}
					if !found {
						ui.Text(T("No settings found")).Style(style.FontSize(13.5), style.TextColor(p.muted), style.Margin(8, 4, 0, 4))
					}
				})
			})

			edge := ui.Box().Key("top-edge").Style(
				style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(topBar()),
				ui.LiveOpacity(edgeShown(func() bool { return underTop.Get() || headerHovered.Get() })),
			).DragWindow().Material(glass.ScrollEdge{Hard: true, Background: p.bg})
			_ = edge

			// The + keeps clear of the window buttons where they sit at the
			// right (Linux, Windows).
			header := ui.Row().Key("header").Style(
				style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(topBar()),
				style.Padding(0, 32, 0, 32),
				style.PaddingRight(func() float32 { return max(32, c.TitleBar().Get().Right+12) }),
				style.Align(style.Center),
			).DragWindow().OnHover(func(in bool) { headerHovered.Set(in) })
			header.Children(func() {
				ui.Text(func() string {
					langMemo.Get()
					a.libsRev.Get()
					if queryMemo.Get() != "" {
						return T("Search Results")
					}
					sections := a.settingsSections(p)
					page := a.settingsPage.Get()
					for _, sec := range sections {
						if sec.id == page {
							return sec.title
						}
					}
					return sections[0].title
				}).Style(style.FontSize(15), style.FontWeight(700), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
			})
		})
	})
}

// settingsSidebarWidth is the width of the list of the settings' pages.
const settingsSidebarWidth = 200

// settingsSearch is the field that finds settings across all the pages.
func (a *app) settingsSearch(p palette) {
	focused := ui.NewSignal(false)
	field := ui.Row().Style(
		style.Height(30), style.Radius(8), style.Align(style.Stretch), style.Margin(0, 0, 10, 0),
		style.BorderWidth(1),
		style.Dynamic(func() style.Attr {
			if focused.Get() {
				return style.Of(
					style.Background(p.bg),
					style.Shadow(style.BoxShadow{Spread: 3, Color: p.accent.Alpha(0.25)}),
					style.BorderColor(p.accent),
				)
			}
			return style.Of(
				style.Background(p.hover),
				style.BorderColor(p.hairline),
			)
		}),
	)
	field.Children(func() {
		// The input fills the field, under its icon, so a click anywhere on
		// the field focuses it.
		ui.TextInputBase(a.settingsQuery).
			Placeholder(func() string { a.settingsRev.Get(); return T("Search") }).
			Key("search").
			Ref(&a.settingsSearchBox).
			Style(style.Grow(1), style.MinWidth(0), style.PaddingStart(29), style.PaddingEnd(9), style.FontSize(13)).
			Label(func() string { a.settingsRev.Get(); return T("Search Settings") }).
			OnFocus(func(f bool) { focused.Set(f) })
		ui.Icon(iconSearch).Style(style.Width(13), style.Height(13), style.TextColor(p.muted), style.Position(style.Absolute), style.Left(9), style.Top(7.5)).IgnoreInput(true)
	})
}

// settingsNavItem opens a page of the settings, leaving a search.
func (a *app) settingsNavItem(p palette, sec settingsSection, selected *ui.Memo[bool]) {
	b := ui.ButtonBase().Key(sec.id).Style(
		style.Height(32), style.Padding(0, 9, 0, 9), style.Gap(9), style.Radius(8), style.Align(style.Center), style.Justify(style.Start),
		style.Dynamic(func() style.Attr {
			if selected.Get() {
				return style.Of(
					style.Background(p.press),
					style.Hover(style.Background(p.press)),
				)
			}
			return style.Of(
				style.Background(style.Transparent),
				style.Hover(style.Background(p.hover)),
			)
		}),
	).FocusRing(false).Label(sec.title)
	b.Children(func() {
		ui.Icon(sec.icon).Style(style.Width(15), style.Height(15), style.TextColor(func() style.Color {
			if selected.Get() {
				return p.accent
			}
			return p.muted
		}))
		ui.Text(sec.title).Style(style.FontSize(13), style.FontWeight(500), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
	})
	b.OnClick(func() {
		a.settingsPage.Set(sec.id)
		a.settingsQuery.Set("")
	})
}

// settingsFinds reports whether a search finds anything in a section: all of it,
// if it's what the section is called.
func (a *app) settingsFinds(sec settingsSection, query string) bool {
	if settingsMatch(query, sec.title) {
		return true
	}
	found := false
	sec.build(func(label, desc string, _ func()) {
		found = found || settingsMatch(query, label, desc)
	}, func(text string, _ func()) {
		found = found || settingsMatch(query, text)
	})
	return found
}

// settingsGroup draws a section's rows, those a search finds if there is one,
// under its title if it has one.
func (a *app) settingsGroup(p palette, sec settingsSection, title, query string) {
	if title != "" {
		ui.Text(title).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.muted), style.Margin(14, 4, 4, 4))
	}
	all := query == "" || settingsMatch(query, sec.title)
	ui.Column().Key(sec.id).Style(style.Radius(12), style.Background(p.bg), style.BorderWidth(1), style.BorderColor(p.hairline)).Dividers(style.Rule{Width: 1, Color: p.hairline}).Children(func() {
		sec.build(func(label, desc string, control func()) {
			if all || settingsMatch(query, label, desc) {
				settingsRowView(p, label, desc, control)
			}
		}, func(text string, draw func()) {
			if all || settingsMatch(query, text) {
				draw()
			}
		})
	})
}

// settingsRowView is a row of the settings: what it is, said under it, and its
// control at the end.
func settingsRowView(p palette, label, desc string, control func()) {
	ui.Row().Style(style.Padding(12, 16), style.Gap(16), style.Align(style.Center), style.MinHeight(48)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(label).Style(style.FontSize(13.5), style.FontWeight(500))
			if desc != "" {
				ui.Text(desc).Style(style.FontSize(12), style.TextColor(p.muted), style.LineHeight(1.4))
			}
		})
		control()
	})
}

// settingsSections are the pages of the settings, those that apply here.
func (a *app) settingsSections(p palette) []settingsSection {
	s := &a.settings
	var sections []settingsSection
	add := func(id, title string, icon *ui.SVG, build func(row settingsRow, block settingsBlock)) {
		sections = append(sections, settingsSection{id, title, icon, build})
	}

	add("general", T("General"), iconSettings, func(row settingsRow, block settingsBlock) {
		row(T("Language"), "", func() {
			follow := T("Follow System")
			names := []string{follow}
			nameOf := func(code string) string {
				for _, l := range i18n.Languages {
					if l.Code == code {
						return l.Name
					}
				}
				return follow
			}
			for _, l := range i18n.Languages {
				names = append(names, l.Name)
			}
			chosen := ui.NewSignal(nameOf(s.Language))
			ui.Watch(func() string { a.settingsRev.Get(); return nameOf(s.Language) }, func(v, _ string) { chosen.Set(v) })
			ui.Select(chosen, names).Key("language").Label(T("Language")).Style(style.Width(170)).OnChange(func() {
				v := chosen.Peek()
				code := i18n.System
				for _, l := range i18n.Languages {
					if l.Name == v {
						code = l.Code
						break
					}
				}
				a.setLanguage(code)
			})
		})
		row(T("Appearance"), "", func() {
			modes := []string{"system", "light", "dark"}
			idxOf := func() int {
				a.settingsRev.Get()
				for k, m := range modes {
					if m == s.Appearance {
						return k
					}
				}
				return 0
			}
			sel := ui.NewSignal(ui.Untrack(idxOf))
			ui.Watch(idxOf, func(i, _ int) { sel.Set(i) })
			segmented(sel, func(i int) {
				s.Appearance = modes[i]
				a.changed()
			}, T("System"), T("Light"), T("Dark"))
		})
		row(T("Now Playing Style"), T("Show the song playing as its cover, or as a record or a cassette turning as it plays"), func() {
			labels := make([]string, len(playerStyles))
			for i, ps := range playerStyles {
				labels[i] = ps.label
			}
			choice("player-style", T("Now Playing Style"), labels, func() int {
				a.settingsRev.Get()
				for i, ps := range playerStyles {
					if ps.id == s.PlayerStyle {
						return i
					}
				}
				return 0
			}, func(i int) {
				s.PlayerStyle = playerStyles[i].id
				a.changed()
				switch s.PlayerStyle {
				case "vinyl":
					go vinylBitmaps() // rendered before Now Playing shows it
				case "cassette":
					go cassetteBitmaps()
				}
			})
		})
		// Only on macOS: elsewhere the icon is always in the notification
		// area.
		if runtime.GOOS == "darwin" {
			row(T("App Icon"), T("Shown in the menu bar, it opens the window again after you close it"), func() {
				labels := make([]string, len(appIcons))
				for i, ic := range appIcons {
					labels[i] = ic.label
				}
				choice("app-icon", T("App Icon"), labels, func() int {
					a.settingsRev.Get()
					for i, ic := range appIcons {
						if ic.id == s.AppIcon {
							return i
						}
					}
					return 0
				}, func(i int) {
					s.AppIcon = appIcons[i].id
					a.changed()
					a.changeAppIcon()
				})
			})
		}
	})

	// Only on macOS, the one with a notch player.
	if a.notch != nil {
		add("notch", T("Notch Player"), iconLaptop, func(row settingsRow, block settingsBlock) {
			row(T("Show the Notch Player"), T("A small player at the notch on top of the screen, which opens as the pointer rests on it"), func() {
				settingsSwitch("notch", T("Show the Notch Player"),
					func() bool { a.settingsRev.Get(); return s.Notch },
					nil,
					func(v bool) { s.Notch = v; a.changed() })
			})
			row(T("Show Activity While Playing"), T("The cover and levels beside the notch, which can cover menu bar icons there"), func() {
				settingsSwitch("activity", T("Show Activity While Playing"),
					func() bool { a.settingsRev.Get(); return s.NotchActivity },
					func() bool { a.settingsRev.Get(); return !s.Notch },
					func(v bool) { s.NotchActivity = v; a.changed() })
			})
			row(T("Keep It Showing Without a Notch"), T("When off, move the pointer to the top center of the screen to bring it up, without covering the menu bar"), func() {
				settingsSwitch("virtual", T("Keep It Showing Without a Notch"),
					func() bool { a.settingsRev.Get(); return s.NotchVirtual },
					func() bool { a.settingsRev.Get(); return !s.Notch },
					func(v bool) { s.NotchVirtual = v; a.changed() })
			})
		})
	}

	add("playback", T("Playback"), iconVolume, func(row settingsRow, block settingsBlock) {
		row(T("Quality"), T("What's asked of plugins that have a choice, from the next song on"), func() {
			labels := make([]string, len(qualityLevels))
			for i, q := range qualityLevels {
				labels[i] = q.label
			}
			choice("quality", T("Quality"), labels, func() int {
				a.settingsRev.Get()
				for i, q := range qualityLevels {
					if q.level == s.Quality {
						return i
					}
				}
				return 1
			}, func(i int) {
				s.Quality = qualityLevels[i].level
				a.changed()
			})
		})
		if a.anyCan("comments") {
			row(T("Top Comments in Quiet Parts"), T("In intros, breaks and outros, a song's top comments show in place of the lyrics"), func() {
				settingsSwitch("hot-comments", T("Top Comments in Quiet Parts"),
					func() bool { a.settingsRev.Get(); return s.HotComments },
					nil,
					func(v bool) { s.HotComments = v; a.changed() })
			})
		}
		row(T("Even Out Loudness"), T("Adjust each song's volume by what its plugin measured of it, for them to sound as loud as each other"), func() {
			settingsSwitch("normalize", T("Even Out Loudness"),
				func() bool { a.settingsRev.Get(); return s.Normalize },
				nil,
				func(v bool) {
					s.Normalize = v
					a.pl.SetVolume(a.volume.Peek())
					a.changed()
				})
		})
	})

	add("cache", T("Cache"), iconDatabase, func(row settingsRow, block settingsBlock) {
		row(T("Song Cache"), Tf("Songs from elsewhere are kept here to play again at once, without the network. %s", a.cacheUsage()), func() {
			labels := make([]string, len(cacheLimits))
			for i, l := range cacheLimits {
				labels[i] = l.label
			}
			choice("cache", T("Song Cache"), labels, func() int {
				a.settingsRev.Get()
				for i, l := range cacheLimits {
					if l.mb == s.CacheMB {
						return i
					}
				}
				return 2
			}, func(i int) {
				s.CacheMB = cacheLimits[i].mb
				a.changed()
				a.applyCacheLimit()
			})
		})
		row(T("Clear the Cache"), T("Delete all the songs kept here"), func() {
			ui.Button(T("Clear")).Key("clear-cache").Disabled(func() bool { return a.cacheUsed.Get() <= 0 }).OnClick(func() {
				a.clearCache()
			})
		})
	})

	if a.captionsShown() && a.anyCan("shows") {
		add("podcasts", T("Podcasts"), iconPodcast, func(row settingsRow, block settingsBlock) { a.captionSettings(row) })
	}

	add("experiments", T("Experiments"), iconFlask, func(row settingsRow, block settingsBlock) {
		row(T("Smoke on the Progress Bar"), T("The progress bar turns into a light trailing smoke, moving with the music. Uses a little more power."), func() {
			settingsSwitch("smoke", T("Smoke on the Progress Bar"),
				func() bool { a.settingsRev.Get(); return s.Smoke },
				nil,
				func(v bool) { s.Smoke = v; a.changed() })
		})
		row(T("Fog Backdrop"), T("Now Playing's backdrop turns into fog in the cover's colors, rising with the bass. Still being polished; uses a little more power."), func() {
			settingsSwitch("fog", T("Fog Backdrop"),
				func() bool { a.settingsRev.Get(); return s.Fog },
				nil,
				func(v bool) { s.Fog = v; a.changed() })
		})
		row(T("Grow From the Cover"), T("Now Playing opens out of the cover in the player bar and shrinks back into it, rather than sliding up from the bottom"), func() {
			settingsSwitch("grow-from-cover", T("Grow From the Cover"),
				func() bool { a.settingsRev.Get(); return s.GrowFromCover },
				nil,
				func(v bool) { s.GrowFromCover = v; a.changed() })
		})
	})

	if a.updates {
		add("updates", T("Updates"), iconRefresh, func(row settingsRow, block settingsBlock) {
			desc := T("Check for a new version once a day")
			if t := lastUpdateCheck(); !t.IsZero() {
				desc = Tf("Check for a new version once a day. Last checked: %s", i18n.Ago(t, time.Now()))
			}
			row(T("Check for Updates Automatically"), desc, func() {
				settingsSwitch("update-checks", T("Check for Updates Automatically"),
					func() bool { a.updaterRev.Get(); return updateChecks() },
					nil,
					func(v bool) { setUpdateChecks(v); bump(a.updaterRev) })
			})
			row(T("Download and Install Automatically"), T("Download new versions in the background, to take effect the next time the app opens"), func() {
				settingsSwitch("update-downloads", T("Download and Install Automatically"),
					func() bool { a.updaterRev.Get(); return updateDownloads() },
					func() bool { a.updaterRev.Get(); return !updateChecks() },
					func(v bool) { setUpdateDownloads(v); bump(a.updaterRev) })
			})
			row(Tf("Current Version %s", mygo.App.Version()), "", func() {
				ui.Button(T("Check for Updates")).Key("check-updates").OnClick(func() {
					checkForUpdates()
				})
			})
		})
	}
	return sections
}

// anyCan reports whether any source does what's named.
func (a *app) anyCan(what string) bool {
	for _, lib := range a.libs {
		if lib.can(what) {
			return true
		}
	}
	return false
}

// revealFolder shows a folder in the file manager, making it if need be;
// tests replace it.
var revealFolder = func(dir string) {
	os.MkdirAll(dir, 0o755)
	mygo.Shell.OpenPath(dir)
}

// setupNotice says what a plugin that needs setting up wants: what it said, or
// else the settings still empty, or else only that it does. A plugin may need
// something no field holds, such as a program installed or allowed, so the
// fields alone aren't the answer.
func setupNotice(lib *library, info music.Info) string {
	if lib.setupReason != "" {
		return lib.setupReason
	}
	var empty []string
	for _, st := range info.Settings {
		if strings.TrimSpace(lib.src.Setting(st.Key)) == "" {
			empty = append(empty, st.Label)
		}
	}
	if len(empty) > 0 {
		return Tf("Fill in %s for it to work", strings.Join(empty, ", "))
	}
	return Tf("%s needs setting up first", lib.name())
}

// pluginEnabled reports whether a plugin is on.
func (a *app) pluginEnabled(lib *library) bool {
	if lib.src.Info().Playback == music.PlaybackEffect {
		return !slices.Contains(a.settings.DisabledPlugins, lib.id)
	}
	return slices.Contains(a.libs, lib)
}

// pluginSwitch turns a plugin on or off; the last one on stays.
func (a *app) pluginSwitch(lib *library) {
	settingsSwitch("enabled", Tf("Enable %s", lib.name()),
		func() bool { a.libsRev.Get(); return a.pluginEnabled(lib) },
		func() bool { a.libsRev.Get(); return len(a.libs) == 1 && a.libs[0] == lib },
		func(v bool) { a.setPluginEnabled(lib, v) })
}

// guarded is a source with permissions: a plugin.
type guarded interface {
	Permissions() plugin.Permissions
	Granted() bool
	Grant(on bool) error
}

// programsWarning says which programs a plugin wants to start, before the
// listener lets it.
func programsWarning(programs plugin.Programs) string {
	if programs.Any() {
		return T("This plugin wants to start programs, which can do anything you can. Only allow it if you trust it.")
	}
	return Tf("This plugin wants to start %s, which can do anything you can. Only allow it if you trust it.", strings.Join(programs, ", "))
}

// grantPrograms changes the choice off the main thread, as the plugin starts
// over for it, and has the source load again with what it can do now.
func (a *app) grantPrograms(lib *library, g guarded, on bool) {
	go func() {
		err := g.Grant(on)
		a.post(func() {
			if err != nil {
				a.actionFailed(lib, err, T("Couldn't change that"))
				return
			}
			// Starting programs may be what it needed setting up for.
			lib.needsSetup, lib.askedSetup, lib.setupReason = false, false, ""
			a.libraryChanged(lib)
			bump(a.libsRev)
		})
	}()
}

// sourceSetting draws the control a source asks for, falling back to a text
// field saved on submission or blur for legacy or unsupported metadata.
func (a *app) sourceSetting(lib *library, st music.Setting, p palette) {
	if a.typedSourceSetting(lib, st, p) {
		return
	}
	key := lib.id + "\x00" + st.Key
	if a.settingText == nil {
		a.settingText = map[string]*ui.Signal[string]{}
	}
	text := a.settingText[key]
	if text == nil {
		text = ui.NewSignal(lib.src.Setting(st.Key))
		a.settingText[key] = text
	}
	ui.Column().Key(st.Key).Style(style.Gap(4)).Children(func() {
		ui.Text(st.Label).Style(style.FontSize(12.5), style.FontWeight(500))
		save := func() {
			if v := text.Peek(); v != a.pendingSetting(lib, st.Key) {
				a.keepSetting(lib, st.Key, v)
			}
		}
		in := ui.TextInput(text).OnSubmit(save)
		in.Key("value").Style(style.AlignSelf(style.Start), style.Width(320), style.MaxWidth(style.Percent(100)), style.FontSize(13)).Label(st.Label).OnFocus(func(focused bool) {
			if !focused {
				save()
			}
		})
		if st.Help != "" {
			ui.Text(st.Help).Style(style.FontSize(11.5), style.TextColor(p.muted), style.LineHeight(1.4))
		}
		if st.Link != "" {
			ui.RichText(func() { ui.Link(st.Link, st.Link) }).Style(style.FontSize(11.5))
		}
	})
}

// keepSetting gives a source a setting, off the main thread, and loads anew
// what it may now be able to show.
func (a *app) keepSetting(lib *library, key, value string) {
	a.saveSetting(lib, key, value, nil)
}

type settingWrite struct{ value string }

// pendingSetting includes a queued edit, even before the source starts saving it.
func (a *app) pendingSetting(lib *library, key string) string {
	if pending := a.settingPending[lib.id+"\x00"+key]; pending != nil {
		return pending.value
	}
	return lib.src.Setting(key)
}

// saveSetting runs completion on the main thread. Typed controls suppress
// duplicate writes themselves and must be able to retry a failed persistence
// or plugin callback even if SetSetting already changed the in-memory value.
func (a *app) saveSetting(lib *library, key, value string, done func(error)) {
	if done == nil && a.pendingSetting(lib, key) == value {
		return
	}
	if a.settingPending == nil {
		a.settingPending = map[string]*settingWrite{}
	}
	pendingKey := lib.id + "\x00" + key
	pending := &settingWrite{value: value}
	a.settingPending[pendingKey] = pending
	// SetSetting persists the whole source map. Keep UI writes in initiation
	// order so controls cannot race the same settings.json temporary file.
	if a.settingSaves == nil {
		a.settingSaves = map[*library]<-chan struct{}{}
	}
	previous := a.settingSaves[lib]
	finished := make(chan struct{})
	a.settingSaves[lib] = finished
	go func() {
		if previous != nil {
			<-previous
		}
		err := lib.src.SetSetting(key, value)
		close(finished)
		a.post(func() {
			if a.settingSaves[lib] == finished {
				delete(a.settingSaves, lib)
			}
			if a.settingPending[pendingKey] == pending {
				delete(a.settingPending, pendingKey)
			}
			if done != nil {
				done(err)
			}
			if err != nil {
				a.toast.Set(Tf("Couldn't keep the setting: %s", err.Error()))
				return
			}
			lib.needsSetup, lib.askedSetup, lib.setupReason = false, false, ""
			a.libraryChanged(lib)
			a.loadAccount(lib)
			bump(a.libsRev)
		})
	}()
}
