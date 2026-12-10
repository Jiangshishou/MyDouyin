package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/readfrog"
)

type rfLangChoice struct {
	label string
	value string
}

var rfTargetLangChoices = []rfLangChoice{
	{label: "简体中文", value: "zh-CN"},
	{label: "繁體中文", value: "zh-TW"},
	{label: "English", value: "en"},
	{label: "日本語", value: "ja"},
	{label: "한국어", value: "ko"},
}

type rfFontChoice struct {
	label string
	value string
}

var rfFontChoices = []rfFontChoice{
	{label: "系统默认", value: "system"},
	{label: "Roboto", value: "roboto"},
	{label: "思源黑体", value: "noto-sans"},
	{label: "思源宋体", value: "noto-serif"},
}

type rfColorPreset struct {
	hex       string
	trLabel   string
	mainLabel string
}

var rfColorPresets = []rfColorPreset{
	{hex: "#FFFFFF", trLabel: "译文颜色：纯白", mainLabel: "原文颜色：纯白"},
	{hex: "#FDE047", trLabel: "译文颜色：暖黄", mainLabel: "原文颜色：暖黄"},
	{hex: "#7DD3FC", trLabel: "译文颜色：天蓝", mainLabel: "原文颜色：天蓝"},
	{hex: "#86EFAC", trLabel: "译文颜色：薄荷绿", mainLabel: "原文颜色：薄荷绿"},
	{hex: "#F9A8D4", trLabel: "译文颜色：柔粉", mainLabel: "原文颜色：柔粉"},
}

var rfBatchChoices = []struct {
	label string
	count int
}{
	{label: "4 条", count: 4},
	{label: "8 条", count: 8},
	{label: "12 条", count: 12},
	{label: "20 条", count: 20},
}

var rfWeightChoices = []struct {
	label  string
	weight int
}{
	{label: "常规", weight: 400},
	{label: "中等", weight: 500},
	{label: "粗体", weight: 700},
}

var rfBottomChoices = []struct {
	label   string
	percent int
}{
	{label: "低 (5%)", percent: 5},
	{label: "标准 (10%)", percent: 10},
	{label: "偏高 (18%)", percent: 18},
	{label: "高位 (28%)", percent: 28},
}

func rfThinkingChoiceLabel(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "none":
		return "关闭思考"
	case "minimal":
		return "极简"
	case "low":
		return "低"
	case "medium":
		return "中"
	case "high":
		return "高"
	case "xhigh":
		return "极高"
	default:
		return "跟随模型默认"
	}
}

func rfParseHexColor(hex string, fallback ui.Color) ui.Color {
	if r, g, b, ok := readfrog.ParseHexColor(hex); ok {
		return ui.RGB(r, g, b)
	}
	return fallback
}

func (a *app) readFrogSettingsBody(s *settingsUI) {
	c := s.c
	a.rfEnsureConfig()

	s.group("账号与额度", func() {
		s.row("Read Frog 账号", a.rfStatusSummary(), func() {
			ui.Row(c.Key("rf-acct-actions")).Wrap().Gap(6).Justify(ui.End).MaxWidth(260).Children(func() {
				loginLbl := onOff(a.rfLoggedIn(), "切换账号", "登录 Read Frog")
				if ui.Button(c.Key("rf-login-btn"), tl(loginLbl)).Clicked() {
					a.rfOpenLoginDialog()
				}
				if a.rfLoggedIn() {
					refLbl := onOff(a.rf.checking, "刷新中…", "刷新额度")
					b := ui.Button(c.Key("rf-refresh-btn"), tl(refLbl))
					if a.rf.checking {
						b.Disabled(true)
					} else if b.Clicked() {
						a.refreshReadFrogStatus(true)
					}
					if ui.Button(c.Key("rf-logout-btn"), tl("退出")).Clicked() {
						a.rfLogout()
					}
				}
			})
		})
		if a.rfLoggedIn() {
			s.row("额度与通道状态", a.rfQuotaDetailText(), func() {
				statusPill := onOff(a.rfHasAvailableCredit(), "可用", "受限")
				bg := onOff(a.rfHasAvailableCredit(), tvOKColor.Alpha(0.14), pal.press)
				fg := onOff(a.rfHasAvailableCredit(), tvOKColor, pal.muted)
				ui.Box(c.Key("rf-quota-pill")).Height(24).PaddingX(10).Radius(12).Center().Background(bg).Children(func() {
					ui.Text(c, tl(statusPill)).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
				})
			})
		}
	})

	s.group("模型与思考设置", func() {
		type rfModelOpt struct {
			id        string
			tier      string
			label     string
			reasoning *readfrog.ReasoningCapability
		}
		opts := []rfModelOpt{{id: "", label: "账号默认模型"}}
		if a.rf.hosted != nil {
			for _, m := range a.rf.hosted.Models {
				if !m.Available {
					continue
				}
				lbl := m.Name
				if m.Tier == "advance" {
					lbl = fmt.Sprintf("%s (高级)", m.Name)
				}
				opts = append(opts, rfModelOpt{
					id:        m.ID,
					tier:      m.Tier,
					label:     lbl,
					reasoning: m.Reasoning,
				})
			}
		}
		if len(opts) == 1 && a.rf.session.SelectedModel != "" {
			opts = append(opts, rfModelOpt{id: a.rf.session.SelectedModel, label: a.rf.session.SelectedModel})
		}
		labels := make([]string, len(opts))
		curOpt := opts[0]
		for i, o := range opts {
			labels[i] = o.label
			if o.id == a.rf.session.SelectedModel {
				curOpt = o
			}
		}
		curLabel := curOpt.label
		s.row("托管模型", "选择用于字幕翻译与智能断句的 Read Frog 托管模型", func() {
			if trSelect(c.Key("rf-model"), &curLabel, labels).Width(190).Label(tl("Read Frog 托管模型")).Changed() {
				for _, o := range opts {
					if o.label == curLabel {
						a.rf.session.SelectedModel = o.id
						a.rf.session.ModelTier = o.tier
						_ = readfrog.SaveSession(a.rfProfileDir(), a.rf.session)
						a.rfSyncAISubFields()
						break
					}
				}
			}
		})

		type rfReasonOpt struct {
			effort string
			label  string
		}
		reasonOpts := []rfReasonOpt{{effort: "", label: "跟随模型默认"}}
		var rawLevels []string
		defLevel := ""
		if curOpt.reasoning != nil && len(curOpt.reasoning.Levels) > 0 {
			rawLevels = curOpt.reasoning.Levels
			defLevel = strings.TrimSpace(curOpt.reasoning.Default)
		} else {
			for _, e := range readfrog.ValidThinkingEfforts {
				if e != "" {
					rawLevels = append(rawLevels, e)
				}
			}
		}
		for _, lv := range rawLevels {
			lv = strings.TrimSpace(lv)
			if lv == "" {
				continue
			}
			lbl := rfThinkingChoiceLabel(lv)
			if defLevel != "" && lv == defLevel {
				lbl = fmt.Sprintf("%s (默认)", lbl)
			}
			reasonOpts = append(reasonOpts, rfReasonOpt{effort: lv, label: lbl})
		}
		reasonLabels := make([]string, len(reasonOpts))
		curReason := a.rfSelectedReasoning(curOpt.id)
		curReasonLabel := reasonOpts[0].label
		for i, ro := range reasonOpts {
			reasonLabels[i] = ro.label
			if ro.effort == curReason {
				curReasonLabel = ro.label
			}
		}
		s.row("思考程度", "调节模型推理深度，按所选模型独立保存设置", func() {
			if len(rawLevels) <= 1 && curOpt.reasoning != nil {
				ui.Text(c, tl("当前模型不支持调节")).FontSize(12).TextColor(pal.muted).SingleLine()
				return
			}
			if trSelect(c.Key("rf-reasoning"), &curReasonLabel, reasonLabels).Width(170).Label(tl("思考程度选择")).Changed() {
				for _, ro := range reasonOpts {
					if ro.label == curReasonLabel {
						a.rfSetModelReasoning(curOpt.id, ro.effort)
						break
					}
				}
			}
		})
	})

	cfg := a.rfConfig()
	s.group("视频翻译设置", func() {
		s.row("自动翻译视频字幕", "在 YouTube、B 站与 TikTok 自动使用 Read Frog 翻译非目标语言字幕", func() {
			on := cfg.AutoTranslate
			if ui.Switch(c.Key("rf-auto-tr"), &on).Label(tl("自动翻译视频字幕开关")).Changed() {
				a.rf.cfg.AutoTranslate = on
				a.rfTouchConfig()
			}
		})
		s.row("AI 智能断句", "将碎片化或逐词字幕智能合并为完整自然语句并重对齐时间戳", func() {
			on := cfg.AISegmentation
			if ui.Switch(c.Key("rf-ai-seg"), &on).Label(tl("AI 智能断句开关")).Changed() {
				a.rf.cfg.AISegmentation = on
				a.rfTouchConfig()
			}
		})
		s.row("上下文感知翻译", "自动提炼视频摘要并结合视频标题作为提示词上下文，提升术语一致性", func() {
			on := cfg.ContextAware
			if ui.Switch(c.Key("rf-ctx-aware"), &on).Label(tl("上下文感知翻译开关")).Changed() {
				a.rf.cfg.ContextAware = on
				a.rfTouchConfig()
			}
		})
		s.row("无字幕云端音频转录", "当 YouTube / B 站视频没有自带字幕时，自动云端转录音频并生成双语字幕", func() {
			on := cfg.CloudTranscribe
			if ui.Switch(c.Key("rf-cloud-asr"), &on).Label(tl("无字幕云端音频转录开关")).Changed() {
				a.rf.cfg.CloudTranscribe = on
				a.rfTouchConfig()
			}
		})
		s.row("目标翻译语言", "将外语字幕翻译为此目标语言", func() {
			labels := make([]string, len(rfTargetLangChoices))
			cur := rfTargetLangChoices[0].label
			for i, ch := range rfTargetLangChoices {
				labels[i] = ch.label
				if ch.value == cfg.TargetLang {
					cur = ch.label
				}
			}
			if trSelect(c.Key("rf-target-lang"), &cur, labels).Width(150).Label(tl("目标翻译语言选择")).Changed() {
				for _, ch := range rfTargetLangChoices {
					if ch.label == cur {
						a.rf.cfg.TargetLang = ch.value
						a.rfTouchConfig()
						break
					}
				}
			}
		})
		s.row("每批翻译条数", "单次请求发送给模型的字幕条数（官方默认为 4 条）", func() {
			labels := make([]string, len(rfBatchChoices))
			cur := rfBatchChoices[0].label
			for i, ch := range rfBatchChoices {
				labels[i] = ch.label
				if ch.count == cfg.BatchMaxItems {
					cur = ch.label
				}
			}
			s.seg("rf-batch-size", "每批翻译条数选择", cur, labels, func(v string) {
				for _, ch := range rfBatchChoices {
					if ch.label == v {
						a.rf.cfg.BatchMaxItems = ch.count
						a.rfTouchConfig()
						break
					}
				}
			})
		})
	})

	s.group("字幕样式设置", func() {
		if !s.searching() {
			a.rfStylePreviewCard(c, cfg.Style)
		}
		s.row("显示模式", "选择双语同时显示、仅显示译文或仅显示原文", func() {
			cur := "双语显示"
			switch cfg.Style.DisplayMode {
			case readfrog.DisplayTranslationOnly:
				cur = "仅显示译文"
			case readfrog.DisplayOriginalOnly:
				cur = "仅显示原文"
			}
			s.seg("rf-display-mode", "字幕显示模式选择", cur, []string{"双语显示", "仅显示译文", "仅显示原文"}, func(v string) {
				switch v {
				case "仅显示译文":
					a.rf.cfg.Style.DisplayMode = readfrog.DisplayTranslationOnly
				case "仅显示原文":
					a.rf.cfg.Style.DisplayMode = readfrog.DisplayOriginalOnly
				default:
					a.rf.cfg.Style.DisplayMode = readfrog.DisplayBilingual
				}
				a.rfTouchConfig()
			})
		})
		s.row("译文位置", "双语显示时译文相对原文的上下顺序", func() {
			cur := onOff(cfg.Style.TranslationPosition == readfrog.PosAbove, "译文在上方", "译文在下方")
			s.seg("rf-tr-pos", "译文位置选择", cur, []string{"译文在下方", "译文在上方"}, func(v string) {
				a.rf.cfg.Style.TranslationPosition = onOff(v == "译文在上方", readfrog.PosAbove, readfrog.PosBelow)
				a.rfTouchConfig()
			})
		})
		s.row("译文字号缩放", "调节译文相对基础字幕大小的比例（70% - 150%）", func() {
			val := float64(clampRFScale(cfg.Style.Translation.FontScale))
			ui.Row(c.Key("rf-tr-scale-row")).Gap(10).AlignItems(ui.Center).Children(func() {
				if ui.Slider(c.Key("rf-tr-scale"), &val, 70, 150).Step(10).Width(140).Label(tl("译文字号缩放")).Changed() {
					a.rf.cfg.Style.Translation.FontScale = int(val)
					a.rfTouchConfig()
				}
				ui.Text(c, fmt.Sprintf("%d%%", int(val))).FontSize(12.5).TextColor(pal.muted).Width(38)
			})
		})
		s.row("原文字号缩放", "调节原文相对基础字幕大小的比例（70% - 150%）", func() {
			val := float64(clampRFScale(cfg.Style.Main.FontScale))
			ui.Row(c.Key("rf-main-scale-row")).Gap(10).AlignItems(ui.Center).Children(func() {
				if ui.Slider(c.Key("rf-main-scale"), &val, 70, 150).Step(10).Width(140).Label(tl("原文字号缩放")).Changed() {
					a.rf.cfg.Style.Main.FontScale = int(val)
					a.rfTouchConfig()
				}
				ui.Text(c, fmt.Sprintf("%d%%", int(val))).FontSize(12.5).TextColor(pal.muted).Width(38)
			})
		})
		s.row("译文字重", "设置译文字体粗细", func() {
			labels := make([]string, len(rfWeightChoices))
			cur := rfWeightChoices[0].label
			for i, ch := range rfWeightChoices {
				labels[i] = ch.label
				if ch.weight == cfg.Style.Translation.FontWeight {
					cur = ch.label
				}
			}
			s.seg("rf-tr-weight", "译文字重选择", cur, labels, func(v string) {
				for _, ch := range rfWeightChoices {
					if ch.label == v {
						a.rf.cfg.Style.Translation.FontWeight = ch.weight
						a.rfTouchConfig()
						break
					}
				}
			})
		})
		s.row("原文字重", "设置原文字体粗细", func() {
			labels := make([]string, len(rfWeightChoices))
			cur := rfWeightChoices[0].label
			for i, ch := range rfWeightChoices {
				labels[i] = ch.label
				if ch.weight == cfg.Style.Main.FontWeight {
					cur = ch.label
				}
			}
			s.seg("rf-main-weight", "原文字重选择", cur, labels, func(v string) {
				for _, ch := range rfWeightChoices {
					if ch.label == v {
						a.rf.cfg.Style.Main.FontWeight = ch.weight
						a.rfTouchConfig()
						break
					}
				}
			})
		})
		s.row("字幕字体", "选择中文字幕与外文字幕的字体风格", func() {
			labels := make([]string, len(rfFontChoices))
			cur := rfFontChoices[0].label
			for i, ch := range rfFontChoices {
				labels[i] = ch.label
				if ch.value == cfg.Style.Translation.FontFamily {
					cur = ch.label
				}
			}
			if trSelect(c.Key("rf-font-family"), &cur, labels).Width(150).Label(tl("字幕字体选择")).Changed() {
				for _, ch := range rfFontChoices {
					if ch.label == cur {
						a.rf.cfg.Style.Translation.FontFamily = ch.value
						a.rf.cfg.Style.Main.FontFamily = ch.value
						a.rfTouchConfig()
						break
					}
				}
			}
		})
		s.row("译文颜色", "选择译文字幕颜色", func() {
			a.rfColorRow(c, "rf-tr-color", true, cfg.Style.Translation.Color, func(hex string) {
				a.rf.cfg.Style.Translation.Color = hex
				a.rfTouchConfig()
			})
		})
		s.row("原文颜色", "选择原文字幕颜色", func() {
			a.rfColorRow(c, "rf-main-color", false, cfg.Style.Main.Color, func(hex string) {
				a.rf.cfg.Style.Main.Color = hex
				a.rfTouchConfig()
			})
		})
		s.row("淡化原文", "降低原文亮度以突出译文阅读（适合双语模式）", func() {
			on := cfg.Style.DimOriginal
			if ui.Switch(c.Key("rf-dim-orig"), &on).Label(tl("淡化原文开关")).Changed() {
				a.rf.cfg.Style.DimOriginal = on
				a.rfTouchConfig()
			}
		})
		s.row("模糊译文（悬停显示）", "默认轻度遮蔽译文以便盲听练习，鼠标悬停在字幕上时清晰显示", func() {
			on := cfg.Style.BlurTranslation
			if ui.Switch(c.Key("rf-blur-tr"), &on).Label(tl("模糊译文开关")).Changed() {
				a.rf.cfg.Style.BlurTranslation = on
				a.rfTouchConfig()
			}
		})
		s.row("背景不透明度", "调节字幕胶囊背景的黑色遮罩不透明度（0% - 100%）", func() {
			val := float64(cfg.Style.BgOpacity)
			ui.Row(c.Key("rf-bg-opacity-row")).Gap(10).AlignItems(ui.Center).Children(func() {
				if ui.Slider(c.Key("rf-bg-opacity"), &val, 0, 100).Step(5).Width(140).Label(tl("字幕背景不透明度")).Changed() {
					a.rf.cfg.Style.BgOpacity = int(val)
					a.rfTouchConfig()
				}
				ui.Text(c, fmt.Sprintf("%d%%", int(val))).FontSize(12.5).TextColor(pal.muted).Width(38)
			})
		})
		s.row("底部边距", "调节字幕距离播放器画面底部的高度", func() {
			labels := make([]string, len(rfBottomChoices))
			cur := rfBottomChoices[1].label
			bestDiff := 999
			for i, ch := range rfBottomChoices {
				labels[i] = ch.label
				diff := cfg.Style.BottomPercent - ch.percent
				if diff < 0 {
					diff = -diff
				}
				if diff < bestDiff {
					bestDiff = diff
					cur = ch.label
				}
			}
			s.seg("rf-bottom-pct", "字幕底部边距选择", cur, labels, func(v string) {
				for _, ch := range rfBottomChoices {
					if ch.label == v {
						a.rf.cfg.Style.BottomPercent = ch.percent
						a.rfTouchConfig()
						break
					}
				}
			})
		})
		s.row("恢复默认样式", "将字幕显示模式、字号、颜色与背景恢复为 Read Frog 默认值", func() {
			defStyle := readfrog.DefaultSubtitleConfig().Style
			b := ui.Button(c.Key("rf-style-reset"), tl("恢复默认样式"))
			if cfg.Style == defStyle {
				b.Disabled(true)
			} else if b.Clicked() {
				a.rf.cfg.Style = defStyle
				a.rfTouchConfig()
			}
		})
	})
}

func clampRFScale(v int) int {
	if v < 70 {
		return 70
	}
	if v > 150 {
		return 150
	}
	return (v / 10) * 10
}

func (a *app) rfColorRow(c *ui.Context, keyPrefix string, isTrans bool, curHex string, onPick func(string)) {
	ui.Row(c.Key(keyPrefix)).Gap(7).AlignItems(ui.Center).Children(func() {
		for _, p := range rfColorPresets {
			active := strings.EqualFold(strings.TrimSpace(curHex), p.hex)
			swatch := rfParseHexColor(p.hex, white)
			lbl := onOff(isTrans, p.trLabel, p.mainLabel)
			b := ui.ButtonBase(c.Key(keyPrefix+"-"+p.hex)).Size(22, 22).Radius(11).Center().FocusRing(false).
				Background(swatch).Border(onOff(active, float32(2), float32(1)), onOff(active, pal.accent, pal.hairline)).
				Label(tl(lbl))
			if b.Clicked() {
				onPick(p.hex)
			}
		}
	})
}

func (a *app) rfStylePreviewCard(c *ui.Context, style readfrog.SubtitleStyle) {
	ui.Column(c.Key("rf-style-preview-card")).FillWidth().Padding(12, 16, 4, 16).Gap(8).Children(func() {
		ui.Row(c.Key("rf-preview-head")).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl("实时效果预览")).FontSize(12).FontWeight(600).TextColor(pal.muted).Grow(1)
			ui.Text(c, tl("效果将同步至 YouTube、B 站与 TikTok")).FontSize(11.5).TextColor(pal.faint)
		})
		ui.Column(c.Key("rf-preview-stage")).FillWidth().Height(96).Radius(10).
			Background(ui.Hex("#141720")).Border(1, pal.hairline).Padding(10, 14, 10, 14).
			Justify(ui.End).AlignItems(ui.Center).Children(func() {
			bgAlpha := float32(style.BgOpacity) / 100.0
			if bgAlpha < 0 {
				bgAlpha = 0
			} else if bgAlpha > 1 {
				bgAlpha = 1
			}
			origText := "Every line flows naturally in context."
			trText := tl("每句字幕都结合上下文自然翻译。")

			origColor := rfParseHexColor(style.Main.Color, white)
			if style.DimOriginal {
				origColor = origColor.Alpha(0.62)
			}
			trColor := rfParseHexColor(style.Translation.Color, white)
			if style.BlurTranslation {
				trColor = trColor.Alpha(0.28)
			}

			baseSize := float32(14)
			origSize := baseSize * float32(style.Main.FontScale) / 100.0
			trSize := baseSize * float32(style.Translation.FontScale) / 100.0

			drawLine := func(txt string, sz float32, weight int, col ui.Color) {
				ui.Text(c, tl(txt)).FontSize(sz).FontWeight(weight).TextColor(col).TextAlign(ui.Center).SingleLine()
			}

			ui.Column(c.Key("rf-preview-pill")).Padding(6, 12, 6, 12).Gap(3).Radius(8).
				AlignItems(ui.Center).Background(ui.RGBA(0, 0, 0, bgAlpha)).Children(func() {
				switch style.DisplayMode {
				case readfrog.DisplayOriginalOnly:
					drawLine(origText, origSize, style.Main.FontWeight, origColor)
				case readfrog.DisplayTranslationOnly:
					drawLine(trText, trSize, style.Translation.FontWeight, trColor)
				default:
					if style.TranslationPosition == readfrog.PosAbove {
						drawLine(trText, trSize, style.Translation.FontWeight, trColor)
						drawLine(origText, origSize, style.Main.FontWeight, origColor)
					} else {
						drawLine(origText, origSize, style.Main.FontWeight, origColor)
						drawLine(trText, trSize, style.Translation.FontWeight, trColor)
					}
				}
			})
		})
	})
}

func (a *app) rfHasAvailableCredit() bool {
	if !a.rfLoggedIn() {
		return false
	}
	if a.rf.hosted != nil {
		vs := a.rf.hosted.VideoSubtitles
		if vs.Normal.Available || vs.Advance.Available {
			return true
		}
	}
	if a.rf.usage != nil && a.rf.usage.RemainingMinutes > 0 {
		return true
	}
	return a.rf.hosted == nil && a.rf.usage == nil
}

func (a *app) rfQuotaDetailText() string {
	var parts []string
	if a.rf.hosted != nil {
		vs := a.rf.hosted.VideoSubtitles
		if vs.Normal.Available {
			parts = append(parts, "标准通道可用")
		} else {
			parts = append(parts, "标准通道不可用")
		}
		if vs.Advance.Available {
			parts = append(parts, "高级通道可用")
		} else {
			parts = append(parts, "高级通道不可用")
		}
	}
	if a.rf.usage != nil && a.rf.usage.LimitMinutes > 0 {
		parts = append(parts, fmt.Sprintf("云端转录剩余 %d/%d 分钟", a.rf.usage.RemainingMinutes, a.rf.usage.LimitMinutes))
	}
	if len(parts) == 0 {
		if a.rf.checking {
			return "正在刷新账号与额度信息…"
		}
		return "点击右侧「刷新额度」获取最新通道与云端转录余量"
	}
	// Translate each fragment so mixed status lines render cleanly in English too.
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = tl(p)
	}
	return strings.Join(out, " · ")
}
