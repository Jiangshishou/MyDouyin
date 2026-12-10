package app

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/readfrog"
)

var (
	rfPopText     = ui.RGBA(255, 255, 255, 0.90)
	rfPopMuted    = ui.RGBA(255, 255, 255, 0.58)
	rfPopHover    = ui.RGBA(255, 255, 255, 0.08)
	rfPopHairline = ui.RGBA(255, 255, 255, 0.08)
	rfPopCardBg   = ui.RGBA(255, 255, 255, 0.04)
	rfPopCardBd   = ui.RGBA(255, 255, 255, 0.08)
	rfPopPillBg   = ui.RGBA(255, 255, 255, 0.07)
	rfPopPillBd   = ui.RGBA(255, 255, 255, 0.12)
	rfPopTrackBg  = ui.RGBA(255, 255, 255, 0.06)
	rfPopTrackFil = ui.RGBA(255, 255, 255, 0.14)
	rfPopCursor   = ui.RGBA(255, 255, 255, 0.45)
)

type rfPopoverTrack struct {
	label  string
	active bool
	onPick func()
}

type rfPlayerPopoverOpts struct {
	key              string
	platform         string // "youtube" | "bilibili" | "tiktok"
	subtitlesOn      bool
	canTranscribe    bool
	transcribeActive bool
	hasCues          bool
	needLogin        bool
	tracks           []rfPopoverTrack
	closeMenu        func()
	onToggleSub      func(on bool)
	onTranscribe     func()
	onRetranslate    func()
	onSummary        func()
	onExportSRT      func(mode string)
	onBiliLogin      func()
}

func (a *app) rfShouldUseLayeredPopover(platform string) bool {
	if a == nil {
		return false
	}
	return a.rfPluginEnabled() &&
		a.rfConfig().PlatformMode(platform) != readfrog.PlatformOff &&
		(a.rfHasTranslationEngine() || a.rfLoggedIn())
}

func (a *app) rfPopoverWidth() float32 {
	if a == nil {
		return 248
	}
	switch a.rf.popPage {
	case rfPopStyle:
		return 286
	case rfPopSettings:
		return 272
	default:
		return 248
	}
}

func (a *app) rfBarPopover(c *ui.Context, key string, anchor ui.Element, open *bool, width float32, items func()) ui.Element {
	return ui.PopoverBase(c.Key(key), anchor, open, func(panel ui.Element) {
		panel.AttachTo(anchor, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 8, 0).Padding(8).Gap(4).Width(width).
			Radius(10).Background(ui.Hex("#2b2b2e")).Border(0.5, ui.RGBA(255, 255, 255, 0.14)).Shadow(0, 8, 24, -4, ui.RGBA(0, 0, 0, 0.4)).
			Role(ui.RoleMenu).FocusGroup(ui.Vertical)
		panel.Children(items)
	})
}

func (a *app) rfDrawPlayerPopover(c *ui.Context, opt rfPlayerPopoverOpts) {
	if a == nil {
		return
	}
	if a.rf.popOpenKey != opt.key {
		a.rfResetPopover(opt.key)
	}
	switch a.rf.popPage {
	case rfPopDownload:
		a.rfDrawPopDownload(c, opt)
	case rfPopSettings:
		a.rfDrawPopSettings(c, opt)
	case rfPopTracks:
		a.rfDrawPopTracks(c, opt)
	case rfPopStyle:
		a.rfDrawPopStyle(c, opt)
	default:
		a.rfDrawPopMain(c, opt)
	}
}

func (a *app) rfDrawPopMain(c *ui.Context, opt rfPlayerPopoverOpts) {
	ui.Column(c.Key(opt.key + "-page-main")).FillWidth().Gap(2).Children(func() {
		if opt.canTranscribe && opt.onTranscribe != nil {
			if rfPopMenuItem(c, opt.key+"-transcribe", "请求 AI 字幕", opt.transcribeActive, false) {
				if opt.closeMenu != nil {
					opt.closeMenu()
				}
				opt.onTranscribe()
			}
		}
		if rfPopSwitchRow(c, opt.key+"-toggle-sub", "Read Frog 视频字幕", opt.subtitlesOn) {
			if opt.onToggleSub != nil {
				opt.onToggleSub(!opt.subtitlesOn)
			}
		}
		if opt.hasCues && opt.onSummary != nil && a.rfHasTranslationEngine() {
			if rfPopMenuItem(c, opt.key+"-summary", "AI 视频总结", false, false) {
				if opt.closeMenu != nil {
					opt.closeMenu()
				}
				opt.onSummary()
			}
		}
		if rfPopMenuItem(c, opt.key+"-download", "下载字幕", false, true) {
			a.rf.popPage = rfPopDownload
		}
		if rfPopMenuItem(c, opt.key+"-settings", "字幕设置", false, true) {
			a.rf.popPage = rfPopSettings
		}
	})
}

func (a *app) rfDrawPopDownload(c *ui.Context, opt rfPlayerPopoverOpts) {
	ui.Column(c.Key(opt.key + "-page-dl")).FillWidth().Gap(2).Children(func() {
		if rfPopHeader(c, opt.key+"-dl-back", "下载字幕", "返回主菜单") {
			a.rf.popPage = rfPopMain
		}
		rfPopDivider(c)
		items := []struct {
			id    string
			label string
			mode  string
		}{
			{"orig", "下载原字幕", readfrog.SRTModeOriginal},
			{"tr", "下载翻译字幕", readfrog.SRTModeTranslated},
			{"bi", "下载双语字幕", readfrog.SRTModeBilingual},
		}
		for _, it := range items {
			if rfPopMenuItem(c, opt.key+"-dl-"+it.id, it.label, false, false) {
				if opt.closeMenu != nil {
					opt.closeMenu()
				}
				if opt.onExportSRT != nil {
					opt.onExportSRT(it.mode)
				}
			}
		}
	})
}

func (a *app) rfDrawPopSettings(c *ui.Context, opt rfPlayerPopoverOpts) {
	cfg := a.rfConfig()
	ui.Column(c.Key(opt.key + "-page-set")).FillWidth().Gap(4).Children(func() {
		if rfPopHeader(c, opt.key+"-set-back", "字幕设置", "返回主菜单") {
			a.rf.popPage = rfPopMain
		}
		rfPopDivider(c)

		// Display mode cycle pill
		modeLabel := "双语字幕"
		nextMode := readfrog.DisplayTranslationOnly
		switch cfg.Style.DisplayMode {
		case readfrog.DisplayTranslationOnly:
			modeLabel = "仅译文"
			nextMode = readfrog.DisplayOriginalOnly
		case readfrog.DisplayOriginalOnly:
			modeLabel = "仅原文"
			nextMode = readfrog.DisplayBilingual
		}
		if rfPopPillRow(c, opt.key+"-display-mode", "字幕显示类型", modeLabel) {
			a.rfEnsureConfig()
			a.rf.cfg.Style.DisplayMode = nextMode
			a.rfTouchConfig()
		}

		// Translation position cycle pill
		posLabel := onOff(cfg.Style.TranslationPosition == readfrog.PosAbove, "原文上方", "原文下方")
		if rfPopPillRow(c, opt.key+"-tr-pos", "译文位置", posLabel) {
			a.rfEnsureConfig()
			a.rf.cfg.Style.TranslationPosition = onOff(cfg.Style.TranslationPosition == readfrog.PosAbove, readfrog.PosBelow, readfrog.PosAbove)
			a.rfTouchConfig()
		}

		// Platform auto-enable switch
		autoTitle := rfPlatformAutoLabel(opt.platform)
		autoOn := cfg.PlatformMode(opt.platform) == readfrog.PlatformAuto
		if rfPopSwitchRow(c, opt.key+"-auto-platform", autoTitle, autoOn) {
			a.rfEnsureConfig()
			next := onOff(autoOn, readfrog.PlatformManual, readfrog.PlatformAuto)
			switch strings.ToLower(strings.TrimSpace(opt.platform)) {
			case "youtube", "yt":
				a.rf.cfg.Platforms.YouTube = next
			case "bilibili", "bili":
				a.rf.cfg.Platforms.Bilibili = next
			case "tiktok", "douyin", "tt":
				a.rf.cfg.Platforms.TikTok = next
			}
			a.rfTouchConfig()
		}

		// Blur translation switch
		blurOn := cfg.Style.BlurTranslation
		if rfPopSwitchRow(c, opt.key+"-blur-tr", "模糊译文", blurOn) {
			a.rfEnsureConfig()
			a.rf.cfg.Style.BlurTranslation = !blurOn
			a.rfTouchConfig()
		}

		if rfPopMenuItem(c, opt.key+"-style-entry", "字幕样式", false, true) {
			a.rf.popPage = rfPopStyle
		}

		rfPopDivider(c)

		if len(opt.tracks) > 0 || opt.needLogin {
			if rfPopMenuItem(c, opt.key+"-tracks-entry", "字幕轨道", false, true) {
				a.rf.popPage = rfPopTracks
			}
		}
		if rfPopMenuItem(c, opt.key+"-more-settings", "更多设置…", false, false) {
			if opt.closeMenu != nil {
				opt.closeMenu()
			}
			a.openReadFrogSettings()
		}
	})
}

func (a *app) rfDrawPopTracks(c *ui.Context, opt rfPlayerPopoverOpts) {
	ui.Column(c.Key(opt.key + "-page-tracks")).FillWidth().Gap(3).Children(func() {
		if rfPopHeader(c, opt.key+"-tracks-back", "字幕轨道", "返回字幕设置") {
			a.rf.popPage = rfPopSettings
		}
		rfPopDivider(c)
		if opt.needLogin && opt.onBiliLogin != nil {
			if rfPopMenuItem(c, opt.key+"-bili-login", "扫码登录解锁 B 站字幕", false, false) {
				if opt.closeMenu != nil {
					opt.closeMenu()
				}
				opt.onBiliLogin()
			}
		}
		if len(opt.tracks) > 0 && a.rfHasTranslationEngine() && opt.onRetranslate != nil {
			if rfPopMenuItem(c, opt.key+"-retranslate", "重新翻译当前字幕", false, false) {
				if opt.closeMenu != nil {
					opt.closeMenu()
				}
				opt.onRetranslate()
			}
		}
		tracks := opt.tracks
		if len(tracks) > 10 {
			tracks = tracks[:10]
		}
		if len(tracks) > 0 {
			renderTracks := func() {
				for i, tr := range tracks {
					b := ui.ButtonBase(c.Key(fmt.Sprintf("%s-tr-%d", opt.key, i))).
						FillWidth().Height(30).PaddingX(8).Radius(7).Gap(6).
						Justify(ui.Start).AlignItems(ui.Center).FocusRing(false).Label(rawStr(tr.label))
					if b.Hovered() || b.FocusVisible() {
						b.Background(rfPopHover)
					}
					b.Children(func() {
						ui.Text(c, rawStr(tr.label)).FontSize(12.5).FontWeight(onOff(tr.active, 600, 400)).
							TextColor(onOff(tr.active, pal.accent, rfPopText)).Grow(1).MinWidth(0).SingleLine()
						if tr.active {
							ui.Icon(c, iconCheck).Size(13, 13).TextColor(pal.accent)
						}
					})
					if b.Clicked() && tr.onPick != nil {
						if opt.closeMenu != nil {
							opt.closeMenu()
						}
						tr.onPick()
					}
				}
			}
			if len(tracks) > 6 {
				ui.Scroll(c.Key(opt.key + "-tracks-scroll")).MaxHeight(210).Shrink(0).FillWidth().Gap(2).Children(renderTracks)
			} else {
				ui.Column(c.Key(opt.key + "-tracks-list")).FillWidth().Shrink(0).Gap(2).Children(renderTracks)
			}
		}
	})
}

func (a *app) rfDrawPopStyle(c *ui.Context, opt rfPlayerPopoverOpts) {
	cfg := a.rfConfig()
	defStyle := readfrog.DefaultSubtitleConfig().Style
	if rfPopHeader(c, opt.key+"-style-back", "字幕样式", "返回字幕设置") {
		a.rf.popPage = rfPopSettings
	}
	rfPopDivider(c)
	ui.Scroll(c.Key(opt.key+"-style-scroll")).MaxHeight(360).Shrink(0).Gap(8).Margin(2, 0, 0, 0).Children(func() {
		// General settings card
		rfPopCard(c, opt.key+"-card-general", "通用设置", "重置通用设置", func() {
			a.rfEnsureConfig()
			a.rf.cfg.Style.BgOpacity = defStyle.BgOpacity
			a.rfTouchConfig()
		}, func() {
			rfPopSlider(c, opt.key+"-bg-opacity", "背景透明度", cfg.Style.BgOpacity, 0, 100, 5, "%", func(v int) {
				a.rfEnsureConfig()
				a.rf.cfg.Style.BgOpacity = v
				a.rfTouchConfig()
			})
		})

		// Main subtitle card
		rfPopTextStyleCard(c, opt.key+"-card-main", "主字幕", "重置主字幕样式", false, cfg.Style.Main, defStyle.Main, func(next readfrog.TextStyle) {
			a.rfEnsureConfig()
			a.rf.cfg.Style.Main = next
			a.rfTouchConfig()
		})

		// Translation subtitle card
		rfPopTextStyleCard(c, opt.key+"-card-tr", "翻译字幕", "重置翻译字幕样式", true, cfg.Style.Translation, defStyle.Translation, func(next readfrog.TextStyle) {
			a.rfEnsureConfig()
			a.rf.cfg.Style.Translation = next
			a.rfTouchConfig()
		})
	})
}

func rfPlatformAutoLabel(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "youtube", "yt":
		return "在 YouTube 上自动开启"
	case "bilibili", "bili":
		return "在 B 站上自动开启"
	default:
		return "在 TikTok 上自动开启"
	}
}

func rfPopDivider(c *ui.Context) {
	ui.Box(c).FillWidth().Height(1).Margin(2, 0, 2, 0).Background(rfPopHairline)
}

func rfPopHeader(c *ui.Context, key, title, backLabel string) bool {
	b := ui.ButtonBase(c.Key(key)).FillWidth().Height(30).PaddingX(6).Radius(7).Gap(6).
		Justify(ui.Start).AlignItems(ui.Center).FocusRing(false).Label(tl(backLabel))
	if b.Hovered() || b.FocusVisible() {
		b.Background(rfPopHover)
	}
	b.Children(func() {
		ui.Icon(c, iconBack).Size(14, 14).TextColor(rfPopMuted)
		ui.Text(c, tl(title)).FontSize(13).FontWeight(600).TextColor(rfPopText).SingleLine()
	})
	return b.Clicked()
}

func rfPopMenuItem(c *ui.Context, key, label string, active, chevron bool) bool {
	b := ui.ButtonBase(c.Key(key)).FillWidth().Height(32).PaddingX(8).Radius(7).Gap(8).
		Justify(ui.Start).AlignItems(ui.Center).FocusRing(false).Label(tl(label))
	if b.Hovered() || b.FocusVisible() {
		b.Background(rfPopHover)
	}
	b.Children(func() {
		ui.Text(c, tl(label)).FontSize(12.5).FontWeight(onOff(active, 600, 500)).
			TextColor(onOff(active, pal.accent, rfPopText)).Grow(1).MinWidth(0).SingleLine()
		if chevron {
			ui.Icon(c, iconNext).Size(13, 13).TextColor(rfPopMuted)
		}
	})
	return b.Clicked()
}

func rfPopSwitchRow(c *ui.Context, key, label string, on bool) bool {
	b := ui.ButtonBase(c.Key(key)).Role(ui.RoleSwitch).Checked(on).FillWidth().Height(32).PaddingX(8).Radius(7).Gap(8).
		Justify(ui.Start).AlignItems(ui.Center).FocusRing(false).Label(tl(label))
	if b.Hovered() || b.FocusVisible() {
		b.Background(rfPopHover)
	}
	b.Children(func() {
		ui.Text(c, tl(label)).FontSize(12.5).FontWeight(500).TextColor(rfPopText).Grow(1).MinWidth(0).SingleLine()
		trackBg := ui.RGBA(255, 255, 255, 0.16)
		if on {
			trackBg = pal.accent
		}
		ui.Box(c).Size(32, 18).Radius(9).Background(trackBg).Children(func() {
			knobLeft := float32(2)
			if on {
				knobLeft = 16
			}
			ui.Box(c).Absolute().Left(knobLeft).Top(2).Size(14, 14).Radius(7).Background(white)
		})
	})
	return b.Clicked()
}

func rfPopPillRow(c *ui.Context, key, label, value string) bool {
	var clicked bool
	ui.Row(c.Key(key + "-row")).FillWidth().Height(32).PaddingX(8).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, tl(label)).FontSize(12.5).FontWeight(500).TextColor(rfPopText).Grow(1).MinWidth(0).SingleLine()
		b := ui.ButtonBase(c.Key(key)).Height(24).PaddingX(9).Radius(12).Center().FocusRing(false).
			Background(rfPopPillBg).Border(1, rfPopPillBd).Label(tl(value))
		if b.Hovered() || b.FocusVisible() {
			b.Background(ui.RGBA(255, 255, 255, 0.13))
		}
		b.Children(func() {
			ui.Text(c, tl(value)).FontSize(11.5).FontWeight(500).TextColor(rfPopText).SingleLine()
		})
		clicked = b.Clicked()
	})
	return clicked
}

func rfPopCard(c *ui.Context, key, title, resetLabel string, onReset, body func()) {
	ui.Column(c.Key(key)).FillWidth().Padding(9).Gap(8).Radius(8).
		Background(rfPopCardBg).Border(1, rfPopCardBd).Children(func() {
		ui.Row(c.Key(key + "-head")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, tl(title)).FontSize(12).FontWeight(600).TextColor(rfPopMuted).Grow(1).SingleLine()
			rb := ui.ButtonBase(c.Key(key+"-reset")).Height(20).PaddingX(7).Radius(5).Center().FocusRing(false).
				Background(rfPopPillBg).Border(1, rfPopPillBd).Label(tl(resetLabel))
			if rb.Hovered() || rb.FocusVisible() {
				rb.Background(ui.RGBA(255, 255, 255, 0.13))
			}
			rb.Children(func() {
				ui.Text(c, tl("重置")).FontSize(11).FontWeight(500).TextColor(rfPopMuted).SingleLine()
			})
			if rb.Clicked() && onReset != nil {
				onReset()
			}
		})
		if body != nil {
			body()
		}
	})
}

func rfPopTextStyleCard(
	c *ui.Context,
	key, title, resetLabel string,
	isTrans bool,
	ts, def readfrog.TextStyle,
	onChange func(readfrog.TextStyle),
) {
	rfPopCard(c, key, title, resetLabel, func() {
		onChange(def)
	}, func() {
		scale := ts.FontScale
		if scale <= 0 {
			scale = 100
		}
		scale = max(70, min(150, scale))
		rfPopSlider(c, key+"-scale", "字体大小", scale, 70, 150, 5, "%", func(v int) {
			next := ts
			next.FontScale = v
			onChange(next)
		})

		// 5 color preset dots
		ui.Row(c.Key(key + "-colors")).FillWidth().Height(24).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, tl("颜色")).FontSize(12).TextColor(rfPopMuted).Grow(1).SingleLine()
			ui.Row(c.Key(key + "-color-dots")).Gap(7).AlignItems(ui.Center).Children(func() {
				for _, p := range rfColorPresets {
					active := strings.EqualFold(strings.TrimSpace(ts.Color), p.hex)
					swatch := rfParseHexColor(p.hex, white)
					lbl := onOff(isTrans, p.trLabel, p.mainLabel)
					b := ui.ButtonBase(c.Key(key+"-col-"+p.hex)).Size(16, 16).Radius(8).FocusRing(false).
						Background(swatch).
						Border(onOff(active, float32(2), float32(1)), onOff(active, pal.accent, ui.RGBA(255, 255, 255, 0.22))).
						Label(tl(lbl))
					if b.Clicked() {
						next := ts
						next.Color = p.hex
						onChange(next)
					}
				}
			})
		})

		// Font family cycle pill
		curFam := strings.TrimSpace(ts.FontFamily)
		if curFam == "" {
			curFam = "system"
		}
		fontIdx := -1
		for i, ch := range rfFontChoices {
			if strings.EqualFold(ch.value, curFam) {
				fontIdx = i
				break
			}
		}
		ui.Row(c.Key(key + "-font-row")).FillWidth().Height(26).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, tl("字体")).FontSize(12).TextColor(rfPopMuted).Grow(1).SingleLine()
			nextIdx := 0
			if fontIdx >= 0 {
				nextIdx = (fontIdx + 1) % len(rfFontChoices)
			}
			b := ui.ButtonBase(c.Key(key+"-font")).Height(24).PaddingX(9).Radius(12).Center().FocusRing(false).
				Background(rfPopPillBg).Border(1, rfPopPillBd).Label(tl("字体"))
			if b.Hovered() || b.FocusVisible() {
				b.Background(ui.RGBA(255, 255, 255, 0.13))
			}
			b.Children(func() {
				if fontIdx >= 0 {
					ui.Text(c, tl(rfFontChoices[fontIdx].label)).FontSize(11.5).FontWeight(500).TextColor(rfPopText).MaxWidth(140).SingleLine()
				} else {
					ui.Text(c, rawStr(curFam)).FontSize(11.5).FontWeight(500).TextColor(rfPopText).MaxWidth(140).SingleLine()
				}
			})
			if b.Clicked() {
				next := ts
				next.FontFamily = rfFontChoices[nextIdx].value
				onChange(next)
			}
		})

		// Font weight slider (300..700 step 100)
		weight := ts.FontWeight
		if weight <= 0 {
			weight = 400
		}
		weight = max(300, min(700, weight))
		rfPopSlider(c, key+"-weight", "字体粗细", weight, 300, 700, 100, "", func(v int) {
			next := ts
			next.FontWeight = v
			onChange(next)
		})
	})
}

func rfPopSlider(c *ui.Context, key, label string, cur, lo, hi, step int, unit string, onSet func(int)) {
	val := float64(cur)
	valText := fmt.Sprintf("%d%s", cur, unit)
	ui.Column(c.Key(key + "-wrap")).FillWidth().Gap(4).Children(func() {
		ui.Row(c.Key(key + "-head")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, tl(label)).FontSize(12).TextColor(rfPopMuted).Grow(1).SingleLine()
			ui.Text(c, rawStr(valText)).FontSize(11.5).FontWeight(500).TextColor(rfPopText).SingleLine()
		})
		sl := ui.SliderBase(c.Key(key), &val, float64(lo), float64(hi)).
			FillWidth().Height(18).Step(float64(step)).FocusRing(false).Label(tl(label))
		if sl.Changed() && onSet != nil {
			v := int(math.Round(val))
			v = max(lo, min(hi, v))
			onSet(v)
		}
		sl.Draw(func(p *ui.Painter, r ui.Rect) {
			frac := float32(0)
			if hi > lo {
				frac = float32((val - float64(lo)) / float64(hi-lo))
			}
			if frac < 0 {
				frac = 0
			} else if frac > 1 {
				frac = 1
			}
			p.Fill(r, rfPopTrackBg, 5)
			fillW := r.W * frac
			if fillW > 0 {
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: fillW, H: r.H}, rfPopTrackFil, 5)
			}
			cursorX := r.X + fillW - 1
			if cursorX < r.X+2 {
				cursorX = r.X + 2
			} else if cursorX > r.X+r.W-4 {
				cursorX = r.X + r.W - 4
			}
			p.Fill(ui.Rect{X: cursorX, Y: r.Y + 3, W: 2, H: r.H - 6}, rfPopCursor, 1)
		})
	})
}
