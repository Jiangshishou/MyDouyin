package app

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/readfrog"
)

func (a *app) rfCloseSummaryDialog() {
	if a.rf.summaryCancel != nil {
		a.rf.summaryCancel()
		a.rf.summaryCancel = nil
	}
	a.rf.summaryLoading = false
	a.rf.summaryOpen = false
}

func (a *app) rfOpenVideoSummary(platform, videoID, title string, cues []readfrog.RawCue) {
	if !a.rfPluginEnabled() {
		a.toast = "Read Frog 插件已停用"
		return
	}
	if !a.rfHasTranslationEngine() {
		a.toast = "请先登录 Read Frog 账号或配置自定义 API"
		a.openReadFrogSettings()
		return
	}
	if len(cues) == 0 {
		a.toast = "当前视频暂无可用于总结的字幕"
		return
	}
	if a.rf.summaryCancel != nil {
		a.rf.summaryCancel()
		a.rf.summaryCancel = nil
	}

	targetLang := a.rfTargetLang()
	engineID, model, reasoning := a.rfEngineIdentity()
	sumKey := readfrog.SummaryCacheKey(platform, videoID, targetLang, engineID, model, reasoning, cues)

	a.rf.summaryOpen = true
	a.rf.summaryTitle = strings.TrimSpace(title)
	if a.rf.summaryTitle == "" {
		a.rf.summaryTitle = videoID
	}
	a.rf.summaryErr = ""
	a.rf.summaryKey = sumKey
	a.rf.summaryPlatform = platform
	a.rf.summaryTargetLang = targetLang
	a.rf.summaryCues = append([]readfrog.RawCue(nil), cues...)

	if cached, ok := readfrog.LoadCachedSummary(a.rfProfileDir(), sumKey); ok {
		a.rf.summaryLoading = false
		a.rf.summaryText = cached
		return
	}

	a.rfRunSummaryGeneration(false)
}

func (a *app) rfRunSummaryGeneration(forceRefresh bool) {
	if a.rf.summaryCancel != nil {
		a.rf.summaryCancel()
		a.rf.summaryCancel = nil
	}
	if !forceRefresh {
		if cached, ok := readfrog.LoadCachedSummary(a.rfProfileDir(), a.rf.summaryKey); ok {
			a.rf.summaryLoading = false
			a.rf.summaryText = cached
			a.rf.summaryErr = ""
			return
		}
	}

	a.rf.summaryGen++
	gen := a.rf.summaryGen
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	a.rf.summaryCancel = cancel
	a.rf.summaryLoading = true
	a.rf.summaryText = ""
	a.rf.summaryErr = ""

	cl := a.rfSubClient()
	opts := a.rfStreamOptions()
	targetLang := a.rf.summaryTargetLang
	cues := append([]readfrog.RawCue(nil), a.rf.summaryCues...)
	sumKey := a.rf.summaryKey
	profileDir := a.rfProfileDir()

	go func() {
		defer cancel()
		summary, err := cl.GenerateFullVideoSummary(ctx, opts, targetLang, cues)
		a.post(func() {
			if a.rf.summaryGen != gen {
				return
			}
			a.rf.summaryLoading = false
			a.rf.summaryCancel = nil
			if err != nil {
				a.rf.summaryErr = err.Error()
				return
			}
			a.rf.summaryText = summary
			if profileDir != "" && sumKey != "" {
				_ = readfrog.SaveCachedSummary(profileDir, sumKey, summary)
			}
		})
	}()
}

func (a *app) readFrogSummaryDialog(c *ui.Context) {
	if !a.rf.summaryOpen {
		return
	}
	open := a.rf.summaryOpen
	panelW, panelH, _ := dialogSafeSize(c, 580, 520, 32, 48)
	ui.DialogBase(c.Key("rf-summary-dialog"), &open, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.52))
		panel.Width(panelW).Height(panelH).Radius(14).Clip().Background(pal.popover).
			Border(1, pal.popoverBd).Shadow(0, 20, 52, -10, pal.cardShadow).Label(tl("AI 视频总结"))
		dlgTheme := *c.Theme()
		dlgTheme.Background = pal.popover
		ui.Themed(c, &dlgTheme).Fill().Background(ui.Transparent).Children(func() {
			ui.Column(c).Fill().Children(func() {
				ui.Row(c.Key("rf-sum-head")).Height(48).PaddingX(16).Gap(10).AlignItems(ui.Center).Children(func() {
					if readFrogLogo != nil {
						ui.Image(c, readFrogLogo).Size(18, 18).Radius(4)
					}
					ui.Text(c, tl("AI 视频总结")).FontSize(14.5).FontWeight(600).TextColor(pal.strong)
					if a.rf.summaryTitle != "" {
						ui.Text(c, rawStr(a.rf.summaryTitle)).FontSize(12).TextColor(pal.muted).Grow(1).Shrink(1).MinWidth(0).SingleLine()
					} else {
						ui.Spacer(c)
					}
					if iconButton(c.Key("rf-sum-close"), iconClose, 15, pal.muted, "关闭").Clicked() {
						a.rfCloseSummaryDialog()
					}
				})
				ui.Box(c).Height(1).Background(pal.hairline)

				ui.Scroll(c.Key("rf-sum-scroll")).Grow(1).MinHeight(0).Padding(16, 20, 16, 20).Children(func() {
					switch {
					case a.rf.summaryLoading:
						ui.Column(c).FillWidth().Padding(32, 16, 32, 16).Center().Gap(8).Children(func() {
							ui.Text(c, tl("正在结合全片字幕生成 AI 视频总结…")).FontSize(13).FontWeight(500).TextColor(pal.strong)
							ui.Text(c, tl("已自动对全片字幕均匀采样，提炼核心主题与要点")).FontSize(12).TextColor(pal.muted)
						})
					case a.rf.summaryErr != "":
						ui.Column(c).FillWidth().Padding(20, 16, 20, 16).Gap(10).Center().Children(func() {
							ui.Text(c, tl("生成视频总结失败")).FontSize(13.5).FontWeight(600).TextColor(pal.accent)
							ui.Text(c, rawStr(a.rf.summaryErr)).FontSize(12.5).TextColor(pal.muted).TextAlign(ui.Center)
						})
					case strings.TrimSpace(a.rf.summaryText) != "":
						paras := strings.Split(strings.TrimSpace(a.rf.summaryText), "\n\n")
						ui.Column(c).FillWidth().Gap(12).Children(func() {
							for _, p := range paras {
								para := strings.TrimSpace(p)
								if para == "" {
									continue
								}
								ui.Text(c, rawStr(para)).FontSize(13.5).LineHeight(1.65).TextColor(pal.text)
							}
						})
					default:
						ui.Text(c, tl("暂无视频总结内容")).FontSize(13).TextColor(pal.muted)
					}
				})

				ui.Box(c).Height(1).Background(pal.hairline)
				ui.Row(c.Key("rf-sum-foot")).Height(48).PaddingX(16).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, tl("由 Read Frog 8 窗口采样摘要驱动")).FontSize(11.5).TextColor(pal.faint).Grow(1).SingleLine()
					if strings.TrimSpace(a.rf.summaryText) != "" && !a.rf.summaryLoading {
						if ui.Button(c.Key("rf-sum-copy"), tl("复制总结")).Clicked() {
							if err := copyText(a.rf.summaryText); err == nil {
								a.toast = "已复制视频总结到剪贴板"
							}
						}
					}
					regenBtn := ui.Button(c.Key("rf-sum-regen"), tl("重新生成"))
					if a.rf.summaryLoading {
						regenBtn.Disabled(true)
					} else if regenBtn.Clicked() {
						a.rfRunSummaryGeneration(true)
					}
					if ui.Button(c.Key("rf-sum-done"), tl("关闭")).Clicked() {
						a.rfCloseSummaryDialog()
					}
				})
			})
		})
	})
	if !open && a.rf.summaryOpen {
		a.rfCloseSummaryDialog()
	}
}
