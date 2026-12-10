package app

import (
	"fmt"
	"math"
	"strings"
	"time"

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
	{label: "思源黑体", value: "noto-sans"},
	{label: "思源宋体", value: "noto-serif"},
	{label: "Roboto", value: "roboto"},
}

const rfCustomFontLabel = "自定义本地字体"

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
	{label: "细体", weight: 300},
	{label: "常规", weight: 400},
	{label: "中等", weight: 500},
	{label: "半粗", weight: 600},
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

var rfPromptPresetChoices = []struct {
	label string
	value string
}{
	{label: "默认翻译", value: readfrog.PromptDefault},
	{label: "精翻重构", value: readfrog.PromptPrecisionRewrite},
	{label: "自定义提示词", value: readfrog.PromptCustom},
}

var rfPlatformModeChoices = []struct {
	label string
	value string
}{
	{label: "自动开启", value: readfrog.PlatformAuto},
	{label: "手动开启", value: readfrog.PlatformManual},
	{label: "关闭", value: readfrog.PlatformOff},
}

var rfLookAheadChoices = []struct {
	label string
	sec   int
}{
	{label: "30 秒", sec: 30},
	{label: "60 秒", sec: 60},
	{label: "120 秒", sec: 120},
}

var rfTimeoutChoices = []struct {
	label string
	sec   int
}{
	{label: "20 秒", sec: 20},
	{label: "30 秒", sec: 30},
	{label: "60 秒", sec: 60},
}

var rfProtocolChoices = []struct {
	label string
	value string
}{
	{label: "OpenAI 兼容", value: readfrog.ProtocolOpenAICompat},
	{label: "Anthropic", value: readfrog.ProtocolAnthropic},
	{label: "Google Gemini", value: readfrog.ProtocolGoogle},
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

func rfProtocolLabel(proto string) string {
	for _, ch := range rfProtocolChoices {
		if ch.value == proto {
			return ch.label
		}
	}
	return "OpenAI 兼容"
}

func rfParseHexColor(hex string, fallback ui.Color) ui.Color {
	if r, g, b, ok := readfrog.ParseHexColor(hex); ok {
		return ui.RGB(r, g, b)
	}
	return fallback
}

func rfRemainingPercent(used float64) int {
	rem := int(math.Round(100.0 - used))
	if rem < 0 {
		return 0
	}
	if rem > 100 {
		return 100
	}
	return rem
}

func rfFormatQuotaTimestamp(raw string, withClock bool) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			lt := t.Local()
			if withClock {
				return lt.Format("2006/01/02 15:04")
			}
			return lt.Format("2006/01/02")
		}
	}
	return s
}

func rfFormatBytes(b int64) string {
	switch {
	case b >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(b)/(1024*1024))
	case b >= 1024:
		return fmt.Sprintf("%.1f KB", float64(b)/1024)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func (a *app) rfFontOptions(curFamily string) (opts []rfFontChoice, curLabel string, matched bool) {
	opts = append([]rfFontChoice(nil), rfFontChoices...)
	seenLabels := make(map[string]bool, len(opts)+32)
	seenValues := make(map[string]bool, len(opts)+32)
	for _, o := range opts {
		seenLabels[strings.ToLower(o.label)] = true
		seenValues[strings.ToLower(o.value)] = true
	}
	for _, fam := range rfSystemFonts() {
		low := strings.ToLower(fam)
		if seenLabels[low] || seenValues[low] {
			continue
		}
		seenLabels[low] = true
		seenValues[low] = true
		opts = append(opts, rfFontChoice{label: fam, value: fam})
	}
	opts = append(opts, rfFontChoice{label: rfCustomFontLabel, value: "__custom__"})

	if a.rf.fontCustom {
		return opts, rfCustomFontLabel, false
	}
	trimmed := strings.TrimSpace(curFamily)
	if trimmed == "" {
		trimmed = "system"
	}
	for _, o := range opts[:len(opts)-1] {
		if strings.EqualFold(o.value, trimmed) {
			return opts, o.label, true
		}
	}
	return opts, rfCustomFontLabel, false
}

func (a *app) applyCustomRFFont(raw string) {
	v := strings.TrimSpace(raw)
	if v == "" {
		a.rf.fontCustom = false
		a.rf.fontDraft = ""
		a.rf.cfg.Style.Main.FontFamily = "system"
		a.rf.cfg.Style.Translation.FontFamily = "system"
		a.rfTouchConfig()
		a.toast = "字幕字体已恢复系统默认"
		return
	}
	a.rf.fontCustom = true
	a.rf.fontDraft = v
	a.rf.cfg.Style.Main.FontFamily = v
	a.rf.cfg.Style.Translation.FontFamily = v
	a.rfTouchConfig()
	a.toast = tl("字幕字体已切换：") + v
}

func (a *app) readFrogSettingsBody(s *settingsUI) {
	c := s.c
	a.rfEnsureConfig()
	cfg := a.rfConfig()

	s.group("账号与额度", func() {
		s.row("启用 Read Frog 插件", "开启后用 Read Frog 接管视频字幕翻译、断句、术语表与视频总结；停用即恢复 MyDouyin 原生翻译", func() {
			on := a.rfPluginEnabled()
			if ui.Switch(c.Key("rf-plugin-en"), &on).Label(tl("启用 Read Frog 插件开关")).Changed() {
				a.setRFPluginEnabled(on)
			}
		})
		s.row("Read Frog 账号", a.rfStatusSummary(), func() {
			ui.Row(c.Key("rf-acct-actions")).Wrap().Gap(6).Justify(ui.End).MaxWidth(280).AlignItems(ui.Center).Children(func() {
				if a.rfLoggedIn() && a.rf.usage != nil && strings.TrimSpace(a.rf.usage.Plan) != "" {
					plan := strings.ToUpper(strings.TrimSpace(a.rf.usage.Plan))
					ui.Box(c.Key("rf-plan-badge")).Height(24).PaddingX(8).Radius(6).Center().
						Background(pal.accent.Alpha(0.14)).Children(func() {
						ui.Text(c, rawStr(plan)).FontSize(11).FontWeight(600).TextColor(pal.accent).SingleLine()
					})
				}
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
	})

	if a.rfLoggedIn() {
		s.group("内置 AI 额度", func() {
			if s.collecting {
				s.row("每周额度 / 赠送额度", a.rfQuotaDetailText(), nil)
				return
			}
			a.rfBuiltInQuotaSection(c)
		})

		s.group("AI 字幕额度", func() {
			if s.collecting {
				s.row("每月额度 / 赠送额度", "AI 利用语音转文字技术获取任何视频的准确字幕", nil)
				return
			}
			a.rfTranscriptQuotaSection(c)
		})
	}

	s.group("模型与 API 服务", func() {
		type rfEngineOpt struct {
			id    string
			label string
		}
		engineOpts := []rfEngineOpt{{id: readfrog.ProviderHostedID, label: "Read Frog 账号额度"}}
		for _, p := range a.rf.providers {
			engineOpts = append(engineOpts, rfEngineOpt{
				id:    p.ID,
				label: fmt.Sprintf("%s (%s)", p.DisplayName(), p.Model),
			})
		}
		engineLabels := make([]string, len(engineOpts))
		curEngineID := readfrog.ProviderHostedID
		if cp := a.rfActiveCustomProvider(); cp != nil {
			curEngineID = cp.ID
		}
		curEngineLabel := engineOpts[0].label
		for i, o := range engineOpts {
			engineLabels[i] = o.label
			if o.id == curEngineID {
				curEngineLabel = o.label
			}
		}
		s.row("翻译引擎来源", "可使用 Read Frog 账号额度，或切换为下方添加的自定义 API", func() {
			if trSelect(c.Key("rf-engine-src"), &curEngineLabel, engineLabels).Width(200).Label(tl("翻译引擎来源选择")).Changed() {
				for _, o := range engineOpts {
					if o.label == curEngineLabel {
						a.rfSelectProvider(o.id)
						break
					}
				}
			}
		})

		if curEngineID == readfrog.ProviderHostedID {
			a.rfHostedModelRows(c, s.row)
		}

		s.row("自定义 API 提供商", a.rfCustomProvidersSummary(), func() {
			btnLbl := onOff(a.rf.provFormOpen, "收起表单", "添加自定义 API")
			if ui.Button(c.Key("rf-prov-add-toggle"), tl(btnLbl)).Clicked() {
				if a.rf.provFormOpen {
					a.rf.provFormOpen = false
					a.rf.provEditID = ""
				} else {
					a.rfBeginNewCustomProvider()
				}
			}
		})
		if !s.searching() && a.rf.provFormOpen {
			a.rfCustomProviderForm(c, s.row)
		}
		if !s.searching() && len(a.rf.providers) > 0 {
			for _, p := range a.rf.providers {
				p := p
				isActive := curEngineID == p.ID
				sub := fmt.Sprintf("%s · %s · %s", tl(rfProtocolLabel(p.Protocol)), p.Model, p.BaseURL)
				s.row(p.DisplayName(), sub, func() {
					ui.Row(c.Key("rf-prov-act-" + p.ID)).Gap(6).AlignItems(ui.Center).Children(func() {
						if isActive {
							ui.Box(c).Height(24).PaddingX(8).Radius(6).Center().Background(pal.accent.Alpha(0.14)).Children(func() {
								ui.Text(c, tl("当前使用")).FontSize(11.5).FontWeight(600).TextColor(pal.accent).SingleLine()
							})
						} else if ui.Button(c.Key("rf-prov-use-"+p.ID), tl("使用")).Clicked() {
							a.rfSelectProvider(p.ID)
						}
						if ui.Button(c.Key("rf-prov-edit-"+p.ID), tl("编辑")).Clicked() {
							a.rfBeginEditCustomProvider(p)
						}
						if ui.Button(c.Key("rf-prov-del-"+p.ID), tl("删除")).Clicked() {
							a.rfDeleteCustomProvider(p.ID)
						}
					})
				})
			}
		}
	})

	s.group("视频翻译设置", func() {
		a.rfPlatformModeRow(s, "YouTube 默认行为", "控制 YouTube 播放时的默认字幕翻译行为", "rf-plat-yt", cfg.Platforms.YouTube, func(m string) {
			a.rf.cfg.Platforms.YouTube = m
			a.rfTouchConfig()
		})
		a.rfPlatformModeRow(s, "哔哩哔哩默认行为", "控制 B 站播放时的默认字幕翻译行为", "rf-plat-bili", cfg.Platforms.Bilibili, func(m string) {
			a.rf.cfg.Platforms.Bilibili = m
			a.rfTouchConfig()
		})
		a.rfPlatformModeRow(s, "TikTok 默认行为", "控制 TikTok 播放时的默认字幕翻译行为", "rf-plat-tt", cfg.Platforms.TikTok, func(m string) {
			a.rf.cfg.Platforms.TikTok = m
			a.rfTouchConfig()
		})

		s.row("提示词预设", "默认翻译忠实还原；精翻重构更注重地道语序并去翻译腔；也支持完全自定义", func() {
			labels := make([]string, len(rfPromptPresetChoices))
			cur := rfPromptPresetChoices[0].label
			for i, ch := range rfPromptPresetChoices {
				labels[i] = ch.label
				if ch.value == cfg.PromptPreset {
					cur = ch.label
				}
			}
			s.seg("rf-prompt-preset", "提示词预设选择", cur, labels, func(v string) {
				for _, ch := range rfPromptPresetChoices {
					if ch.label == v {
						a.rf.cfg.PromptPreset = ch.value
						if ch.value == readfrog.PromptCustom && !a.rf.customDraftInit {
							a.rf.customSysDraft = cfg.CustomSystemPrompt
							a.rf.customUserDraft = cfg.CustomUserPrompt
							a.rf.customDraftInit = true
						}
						a.rfTouchConfig()
						break
					}
				}
			})
		})
		if cfg.PromptPreset == readfrog.PromptCustom || s.searching() {
			if !a.rf.customDraftInit {
				a.rf.customSysDraft = cfg.CustomSystemPrompt
				a.rf.customUserDraft = cfg.CustomUserPrompt
				a.rf.customDraftInit = true
			}
			s.row("自定义系统提示词", "支持 {{targetLanguage}} 变量，留空则沿用 Read Frog 默认规则", func() {
				ui.Row(c.Key("rf-cp-sys-wrap")).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c.Key("rf-cp-sys"), &a.rf.customSysDraft).Bind(&a.rf.customSysBox).Width(200).Height(28).
						Placeholder(tl("输入系统规则提示词…")).FontSize(12).Label(tl("自定义系统提示词"))
					if ui.Button(c.Key("rf-cp-sys-apply"), tl("保存")).Clicked() {
						a.rf.cfg.CustomSystemPrompt = a.rf.customSysDraft
						a.rfTouchConfig()
						a.toast = "已保存自定义提示词"
					}
				})
			})
			s.row("自定义用户提示词", "支持 {{targetLanguage}}、{{webTitle}}、{{videoSummary}}、{{input}} 变量", func() {
				ui.Row(c.Key("rf-cp-usr-wrap")).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c.Key("rf-cp-usr"), &a.rf.customUserDraft).Bind(&a.rf.customUserBox).Width(200).Height(28).
						Placeholder("Translate to {{targetLanguage}}:\n\n{{input}}").FontSize(12).Label(tl("自定义用户提示词"))
					if ui.Button(c.Key("rf-cp-usr-apply"), tl("保存")).Clicked() {
						a.rf.cfg.CustomUserPrompt = a.rf.customUserDraft
						a.rfTouchConfig()
						a.toast = "已保存自定义提示词"
					}
				})
			})
		}

		s.row("字幕噪音过滤", "断句与翻译前自动清除 [Music]、(Applause) 与纯音符等非语音标签", func() {
			on := cfg.IsFilterNoise()
			if ui.Switch(c.Key("rf-filter-noise"), &on).Label(tl("字幕噪音过滤开关")).Changed() {
				a.rf.cfg.FilterNoise = &on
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
		s.row("上下文感知翻译", "均匀采样全片字幕提炼摘要，结合视频标题注入上下文缓存，提升术语一致性", func() {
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

	s.group("术语表（Glossary）", func() {
		s.row("启用术语表", "在字幕翻译时强制应用专有名词固定译法或保留原文", func() {
			on := cfg.GlossaryEnabled
			if ui.Switch(c.Key("rf-gloss-en"), &on).Label(tl("启用术语表开关")).Changed() {
				a.rf.cfg.GlossaryEnabled = on
				a.rfTouchConfig()
			}
		})
		if !s.searching() {
			s.row("添加术语", "可指定目标译文，或勾选「保留原文」禁止模型翻译该词", func() {
				ui.Column(c.Key("rf-gloss-add-col")).Gap(6).AlignItems(ui.End).Children(func() {
					ui.Row(c.Key("rf-gloss-inputs")).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.TextInput(c.Key("rf-gloss-src"), &a.rf.glossarySrcDraft).Bind(&a.rf.glossarySrcBox).Width(110).Height(28).
							Placeholder(tl("原文词条")).FontSize(12).Label(tl("术语原文"))
						if !a.rf.glossaryKeepOrig {
							ui.TextInput(c.Key("rf-gloss-tgt"), &a.rf.glossaryTgtDraft).Bind(&a.rf.glossaryTgtBox).Width(110).Height(28).
								Placeholder(tl("指定译文")).FontSize(12).Label(tl("术语译文"))
						}
					})
					ui.Row(c.Key("rf-gloss-act")).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Switch(c.Key("rf-gloss-keep"), &a.rf.glossaryKeepOrig).Label(tl("保留原文开关"))
						ui.Text(c, tl("保留原文")).FontSize(12).TextColor(pal.muted)
						if ui.Button(c.Key("rf-gloss-add"), tl("添加")).Clicked() {
							a.rfAddGlossaryTerm()
						}
					})
				})
			})
			for idx, term := range cfg.Glossary {
				idx := idx
				term := term
				rhs := term.Target
				if term.KeepOriginal {
					rhs = tl("保留原文")
				}
				s.row(term.Source, rhs, func() {
					if ui.Button(c.Key(fmt.Sprintf("rf-gloss-del-%d", idx)), tl("删除")).Clicked() {
						a.rfRemoveGlossaryTerm(idx)
					}
				})
			}
		}
	})

	s.group("性能、调度与缓存", func() {
		s.row("前瞻预加载窗口", "按当前播放位置与倍速优先翻译即将播放的字幕，跳转进度条时自动优先翻译目标位置", func() {
			labels := make([]string, len(rfLookAheadChoices))
			cur := rfLookAheadChoices[1].label
			for i, ch := range rfLookAheadChoices {
				labels[i] = ch.label
				if ch.sec == cfg.LookAheadSec {
					cur = ch.label
				}
			}
			s.seg("rf-lookahead", "前瞻预加载窗口选择", cur, labels, func(v string) {
				for _, ch := range rfLookAheadChoices {
					if ch.label == v {
						a.rf.cfg.LookAheadSec = ch.sec
						a.rfTouchConfig()
						break
					}
				}
			})
		})
		s.row("并发翻译数", "同时并发请求的批次数，提升长视频出字幕速度（建议 2 - 4）", func() {
			opts := []string{"1", "2", "3", "4", "6", "8", "10", "12"}
			cur := fmt.Sprintf("%d", cfg.Concurrency)
			if trSelect(c.Key("rf-concurrency"), &cur, opts).Width(90).Label(tl("并发翻译数选择")).Changed() {
				var n int
				if _, err := fmt.Sscanf(cur, "%d", &n); err == nil && n > 0 {
					a.rf.cfg.Concurrency = n
					a.rfTouchConfig()
				}
			}
		})
		s.row("请求速率限制", "每秒允许发起的最大翻译请求数（建议 10 - 20）", func() {
			opts := []string{"6", "10", "15", "20", "30"}
			cur := fmt.Sprintf("%d", cfg.RequestRate)
			if trSelect(c.Key("rf-req-rate"), &cur, opts).Width(90).Label(tl("请求速率限制选择")).Changed() {
				var n int
				if _, err := fmt.Sscanf(cur, "%d", &n); err == nil && n > 0 {
					a.rf.cfg.RequestRate = n
					a.rfTouchConfig()
				}
			}
		})
		s.row("单批请求超时", "单个字幕批次翻译请求的最大等待时间", func() {
			labels := make([]string, len(rfTimeoutChoices))
			cur := rfTimeoutChoices[1].label
			for i, ch := range rfTimeoutChoices {
				labels[i] = ch.label
				if ch.sec == cfg.RequestTimeoutSec {
					cur = ch.label
				}
			}
			s.seg("rf-req-timeout", "单批请求超时选择", cur, labels, func(v string) {
				for _, ch := range rfTimeoutChoices {
					if ch.label == v {
						a.rf.cfg.RequestTimeoutSec = ch.sec
						a.rfTouchConfig()
						break
					}
				}
			})
		})
		cnt, bytes := readfrog.CacheStats(a.rfProfileDir())
		cacheDesc := fmt.Sprintf("已缓存 %d 条结果（%s），重看同视频自动秒开", cnt, rfFormatBytes(bytes))
		s.row("本地磁盘缓存", cacheDesc, func() {
			b := ui.Button(c.Key("rf-cache-clear"), tl("清空缓存"))
			if cnt == 0 {
				b.Disabled(true)
			} else if b.Clicked() {
				a.rfClearDiskCache()
			}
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
		s.row("译文字重", "设置译文字体粗细（微软雅黑仅含细体/常规/粗体，切换多字重本地字体可区分全部档位）", func() {
			labels := make([]string, len(rfWeightChoices))
			for i, ch := range rfWeightChoices {
				labels[i] = ch.label
			}
			cur := rfClosestWeightLabel(cfg.Style.Translation.FontWeight)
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
		s.row("原文字重", "设置原文字体粗细（微软雅黑仅含细体/常规/粗体，切换多字重本地字体可区分全部档位）", func() {
			labels := make([]string, len(rfWeightChoices))
			for i, ch := range rfWeightChoices {
				labels[i] = ch.label
			}
			cur := rfClosestWeightLabel(cfg.Style.Main.FontWeight)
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

		fontOpts, curFontLabel, matchedFont := a.rfFontOptions(cfg.Style.Translation.FontFamily)
		fontLabels := make([]string, len(fontOpts))
		for i, o := range fontOpts {
			fontLabels[i] = o.label
		}
		s.row("字幕字体", "支持预设风格与本机已安装字体，实时同步到播放器与预览条", func() {
			if trSelect(c.Key("rf-font-family"), &curFontLabel, fontLabels).Width(190).Label(tl("字幕字体选择")).Changed() {
				if curFontLabel == rfCustomFontLabel {
					a.rf.fontCustom = true
					if strings.TrimSpace(a.rf.fontDraft) == "" && !rfIsPresetFamily(cfg.Style.Translation.FontFamily) {
						a.rf.fontDraft = strings.TrimSpace(cfg.Style.Translation.FontFamily)
					}
				} else {
					for _, o := range fontOpts {
						if o.label == curFontLabel {
							a.rf.fontCustom = false
							a.rf.fontDraft = o.value
							a.rf.cfg.Style.Translation.FontFamily = o.value
							a.rf.cfg.Style.Main.FontFamily = o.value
							a.rfTouchConfig()
							break
						}
					}
				}
			}
		})
		if a.rf.fontCustom || (!matchedFont && !rfIsPresetFamily(cfg.Style.Translation.FontFamily)) || s.searching() {
			if !a.rf.fontCustom && strings.TrimSpace(a.rf.fontDraft) == "" && !rfIsPresetFamily(cfg.Style.Translation.FontFamily) {
				a.rf.fontDraft = cfg.Style.Translation.FontFamily
			}
			s.row("自定义本地字体", "输入本机已安装字体名称（可用逗号分隔多个回退字体），留空恢复默认", func() {
				ui.Row(c.Key("rf-font-custom-wrap")).Gap(8).AlignItems(ui.Center).Children(func() {
					in := ui.TextInput(c.Key("rf-font-custom-in"), &a.rf.fontDraft).Bind(&a.rf.fontBox).Width(176).Height(28).
						Placeholder(tl("如 LXGW WenKai")).FontSize(12.5).Label(tl("自定义字幕字体输入"))
					if in.Submitted() {
						a.applyCustomRFFont(a.rf.fontDraft)
					}
					if ui.Button(c.Key("rf-font-custom-apply"), tl("应用")).Clicked() {
						a.applyCustomRFFont(a.rf.fontDraft)
					}
				})
			})
		}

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
				a.rf.fontCustom = false
				a.rf.fontDraft = ""
				a.rf.cfg.Style = defStyle
				a.rfTouchConfig()
			}
		})
	})
}

func (a *app) rfHostedModelRows(c *ui.Context, row func(string, string, func())) {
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
	row("托管模型", "选择用于字幕翻译与智能断句的 Read Frog 托管模型", func() {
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
	row("思考程度", "调节模型推理深度，按所选模型独立保存设置", func() {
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
}

func (a *app) rfCustomProvidersSummary() string {
	n := len(a.rf.providers)
	if n == 0 {
		return "尚未添加自定义 API；支持 OpenAI 兼容、Anthropic 与 Google Gemini"
	}
	return fmt.Sprintf("已配置 %d 个自定义 API（仅保存在本机，可与账号额度自由切换）", n)
}

func (a *app) rfCustomProviderForm(c *ui.Context, row func(string, string, func())) {
	textField := func(key string, box *ui.Handle, val *string, placeholder, label string, secret bool, show *bool) {
		ui.Row(c.Key(key+"-wrap")).Width(220).Height(32).PaddingX(10).Gap(6).Radius(8).AlignItems(ui.Center).
			Background(pal.searchTint).Border(1, onOff(c.Focused(*box), pal.focusBorder, pal.searchBorder)).Children(func() {
			in := ui.TextInputBase(c.Key(key), val).Bind(box).Grow(1).Placeholder(tl(placeholder)).FontSize(12.5).Label(tl(label))
			if secret && (show == nil || !*show) {
				in.Password()
			}
			if secret && show != nil {
				toggleLabel := onOff(*show, "隐藏", "显示")
				b := ui.ButtonBase(c.Key(key + "-vis")).Height(22).PaddingX(6).Radius(5).Center().FocusRing(false).Label(tl(label + toggleLabel))
				if b.Hovered() || b.FocusVisible() {
					b.Background(pal.hover)
				}
				b.Children(func() {
					ui.Text(c, tl(toggleLabel)).FontSize(11.5).TextColor(pal.muted).SingleLine()
				})
				if b.Clicked() {
					*show = !*show
				}
			}
		})
	}

	row("常用预设", "一键填入接口地址与推荐模型（API Key 仅保存在本机）", func() {
		ui.Row(c.Key("rf-prov-presets")).Wrap().Gap(6).Justify(ui.End).MaxWidth(280).Children(func() {
			for _, p := range readfrog.BuiltinProviderPresets {
				p := p
				active := strings.EqualFold(strings.TrimRight(strings.TrimSpace(a.rf.provURLDraft), "/"), p.BaseURL)
				b := ui.ButtonBase(c.Key("rf-prov-pre-"+p.Name)).Height(24).PaddingX(9).Radius(12).Center().FocusRing(false).
					Label(rawStr(p.Name)).Border(1, onOff(active, pal.accent, pal.hairline))
				b.Background(onOff(active, pal.accent.Alpha(0.14), onOff(b.Hovered() || b.FocusVisible(), pal.press, pal.pillBg)))
				b.Children(func() {
					ui.Text(c, rawStr(p.Name)).FontSize(11.5).FontWeight(onOff(active, 600, 400)).TextColor(onOff(active, pal.accent, pal.text)).SingleLine()
				})
				if b.Clicked() {
					a.rfApplyProviderPreset(p)
				}
			}
		})
	})
	row("配置名称", "用于在引擎列表中识别该 API", func() {
		textField("rf-prov-name", &a.rf.provNameBox, &a.rf.provNameDraft, "例如 DeepSeek 官方", "自定义 API 名称", false, nil)
	})
	row("接口协议", "选择该 API 使用的请求协议", func() {
		labels := make([]string, len(rfProtocolChoices))
		cur := rfProtocolLabel(a.rf.provProtoDraft)
		for i, ch := range rfProtocolChoices {
			labels[i] = ch.label
		}
		if trSelect(c.Key("rf-prov-proto"), &cur, labels).Width(170).Label(tl("自定义 API 协议选择")).Changed() {
			for _, ch := range rfProtocolChoices {
				if ch.label == cur {
					a.rf.provProtoDraft = ch.value
					break
				}
			}
		}
	})
	row("接口地址", "如 https://api.openai.com/v1 或 http://127.0.0.1:11434/v1", func() {
		textField("rf-prov-url", &a.rf.provURLBox, &a.rf.provURLDraft, "https://api.openai.com/v1", "自定义 API 接口地址", false, nil)
	})
	row("API Key", "仅保存在本机 readfrog-providers.json；本机 Ollama 可留空", func() {
		textField("rf-prov-key", &a.rf.provKeyBox, &a.rf.provKeyDraft, "sk-...", "自定义 API Key", true, &a.rf.provShowKey)
	})
	row("模型名称", "如 gpt-4o-mini、deepseek-chat、gemini-2.5-flash", func() {
		textField("rf-prov-model", &a.rf.provModelBox, &a.rf.provModelDraft, "gpt-4o-mini", "自定义 API 模型名称", false, nil)
	})
	row("思考程度", "部分推理模型支持调节 reasoning_effort / thinking", func() {
		opts := make([]string, 0, len(readfrog.ValidThinkingEfforts))
		cur := rfThinkingChoiceLabel(a.rf.provReasonDraft)
		for _, e := range readfrog.ValidThinkingEfforts {
			opts = append(opts, rfThinkingChoiceLabel(e))
		}
		if trSelect(c.Key("rf-prov-reason"), &cur, opts).Width(170).Label(tl("自定义 API 思考程度选择")).Changed() {
			for _, e := range readfrog.ValidThinkingEfforts {
				if rfThinkingChoiceLabel(e) == cur {
					a.rf.provReasonDraft = e
					break
				}
			}
		}
	})

	testNote := "点击验证自定义 API 接口连通性与模型响应"
	if a.rf.provTestMsg != "" {
		if a.rf.provTesting {
			testNote = a.rf.provTestMsg
		} else if a.rf.provTestOK {
			testNote = tl("可用：") + a.rf.provTestMsg
		} else {
			testNote = tl("失败：") + a.rf.provTestMsg
		}
	}
	row("保存与测试", testNote, func() {
		ui.Row(c.Key("rf-prov-save-row")).Wrap().Gap(6).Justify(ui.End).Children(func() {
			tb := ui.Button(c.Key("rf-prov-test-btn"), tl(onOff(a.rf.provTesting, "测试中…", "测试连接")))
			if a.rf.provTesting {
				tb.Disabled(true)
			} else if tb.Clicked() {
				a.rfTestCustomProviderDraft()
			}
			if ui.Button(c.Key("rf-prov-save-use"), tl("保存并启用")).Clicked() {
				a.rfSaveCustomProvider(true)
			}
			if ui.Button(c.Key("rf-prov-save"), tl("仅保存")).Clicked() {
				a.rfSaveCustomProvider(false)
			}
		})
	})
}

func (a *app) rfPlatformModeRow(s *settingsUI, title, note, key, curVal string, onPick func(string)) {
	s.row(title, note, func() {
		labels := make([]string, len(rfPlatformModeChoices))
		cur := rfPlatformModeChoices[1].label
		for i, ch := range rfPlatformModeChoices {
			labels[i] = ch.label
			if ch.value == curVal {
				cur = ch.label
			}
		}
		s.seg(key, title, cur, labels, func(v string) {
			for _, ch := range rfPlatformModeChoices {
				if ch.label == v {
					onPick(ch.value)
					break
				}
			}
		})
	})
}

func rfClosestWeightLabel(w int) string {
	if w <= 0 {
		w = 400
	}
	best := rfWeightChoices[1]
	bestDiff := 9999
	for _, ch := range rfWeightChoices {
		diff := w - ch.weight
		if diff < 0 {
			diff = -diff
		}
		if diff < bestDiff {
			bestDiff = diff
			best = ch
		}
	}
	return best.label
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

func (a *app) rfBuiltInQuotaSection(c *ui.Context) {
	ui.Column(c.Key("rf-builtin-quota")).FillWidth().Padding(12, 16, 14, 16).Gap(12).Children(func() {
		if a.rf.hosted == nil {
			msg := "点击「刷新额度」获取最新每周与赠送额度"
			if a.rf.checking {
				msg = "正在刷新账号与额度信息…"
			}
			ui.Text(c, tl(msg)).FontSize(12.5).TextColor(pal.muted)
			return
		}
		if len(a.rf.hosted.Pools) == 0 {
			ui.Text(c, rawStr(a.rfQuotaDetailText())).FontSize(12.5).TextColor(pal.muted)
			return
		}
		for i, pool := range a.rf.hosted.Pools {
			if i > 0 {
				ui.Box(c).FillWidth().Height(1).Background(pal.hairline)
			}
			remPct := rfRemainingPercent(pool.UsedPercent)
			kindLbl := "AI 额度"
			switch pool.PeriodKind {
			case "weekly":
				kindLbl = "每周额度"
			case "daily":
				kindLbl = "每日额度"
			case "once":
				kindLbl = "赠送额度"
			}
			timeLbl := ""
			if t := rfFormatQuotaTimestamp(pool.ResetAt, true); t != "" {
				timeLbl = tl(fmt.Sprintf("%s 重置", t))
			} else if t := rfFormatQuotaTimestamp(pool.ExpiresAt, true); t != "" {
				timeLbl = tl(fmt.Sprintf("%s 过期", t))
			}
			topLeft := tl("内置 AI 额度")
			if len(pool.Features) > 0 {
				topLeft = tl(fmt.Sprintf("支持 %d 项功能", len(pool.Features)))
			}
			rfUsagePoolBar(c, fmt.Sprintf("rf-pool-ai-%d", i), topLeft, tl(fmt.Sprintf("剩余 %d%%", remPct)), tl(kindLbl), timeLbl, float32(remPct), remPct <= 10)
		}
	})
}

func (a *app) rfTranscriptQuotaSection(c *ui.Context) {
	ui.Column(c.Key("rf-transcript-quota")).FillWidth().Padding(12, 16, 14, 16).Gap(10).Children(func() {
		ui.Text(c, tl("AI 利用语音转文字技术获取任何视频的准确字幕")).FontSize(12).TextColor(pal.muted)
		if a.rf.usage == nil {
			msg := "点击「刷新额度」获取云端 AI 字幕额度"
			if a.rf.checking {
				msg = "正在刷新账号与额度信息…"
			}
			ui.Text(c, tl(msg)).FontSize(12.5).TextColor(pal.muted)
			return
		}
		pools := a.rf.usage.EffectivePools()
		if len(pools) == 0 {
			if strings.EqualFold(strings.TrimSpace(a.rf.usage.Plan), "free") {
				ui.Text(c, tl("当前为免费方案，升级订阅后可使用 AI 云端字幕额度")).FontSize(12.5).TextColor(pal.muted)
			} else {
				ui.Text(c, tl("暂无可用的 AI 云端字幕分钟数")).FontSize(12.5).TextColor(pal.muted)
			}
			return
		}
		for i, pool := range pools {
			if i > 0 {
				ui.Box(c).FillWidth().Height(1).Background(pal.hairline)
			}
			title := "每月额度"
			if pool.ID == "launchBonus" {
				title = "赠送额度"
			}
			remPct := float32(0)
			if pool.LimitMinutes > 0 {
				remPct = float32(pool.RemainingMinutes) * 100.0 / float32(pool.LimitMinutes)
				if remPct < 0 {
					remPct = 0
				} else if remPct > 100 {
					remPct = 100
				}
			}
			timeLbl := ""
			if t := rfFormatQuotaTimestamp(pool.ResetAt, false); t != "" {
				timeLbl = tl(fmt.Sprintf("%s 重置", t))
			} else if t := rfFormatQuotaTimestamp(pool.ExpiresAt, false); t != "" {
				timeLbl = tl(fmt.Sprintf("%s 过期", t))
			}
			rfUsagePoolBar(
				c,
				fmt.Sprintf("rf-pool-sub-%d", i),
				tl(title),
				tl(fmt.Sprintf("剩余 %d / %d 分钟", pool.RemainingMinutes, pool.LimitMinutes)),
				tl(fmt.Sprintf("已用 %d 分钟", pool.UsedMinutes)),
				timeLbl,
				remPct,
				remPct <= 10,
			)
		}
	})
}

func rfUsagePoolBar(c *ui.Context, key, topLeft, topRight, botLeft, botRight string, pct float32, nearLimit bool) {
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	fillColor := pal.strong
	if nearLimit {
		fillColor = ui.Hex("#ef4444")
	}
	ui.Column(c.Key(key)).FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, rawStr(topLeft)).FontSize(13).FontWeight(600).TextColor(pal.strong).Grow(1).SingleLine()
			ui.Text(c, rawStr(topRight)).FontSize(12.5).FontWeight(500).TextColor(pal.muted).SingleLine()
		})
		ui.Box(c).FillWidth().Height(6).Radius(3).Background(pal.press).Clip().Children(func() {
			if pct > 0 {
				ui.Box(c).WidthPercent(pct).Height(6).Radius(3).Background(fillColor)
			}
		})
		if botLeft != "" || botRight != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, rawStr(botLeft)).FontSize(11.5).TextColor(pal.faint).Grow(1).SingleLine()
				if botRight != "" {
					ui.Text(c, rawStr(botRight)).FontSize(11.5).TextColor(pal.faint).SingleLine()
				}
			})
		}
	})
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
			trText := "每句字幕都结合上下文自然翻译。"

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

			drawLine := func(txt, fontFam string, sz float32, weight int, col ui.Color) {
				el := ui.Text(c, tl(txt)).FontSize(sz).FontWeight(weight).TextColor(col).TextAlign(ui.Center).SingleLine()
				if fam := resolveRFSubtitleFont(fontFam); fam != "" {
					el.Font(fam)
				}
			}

			ui.Column(c.Key("rf-preview-pill")).Padding(6, 12, 6, 12).Gap(3).Radius(8).
				AlignItems(ui.Center).Background(ui.RGBA(0, 0, 0, bgAlpha)).Children(func() {
				switch style.DisplayMode {
				case readfrog.DisplayOriginalOnly:
					drawLine(origText, style.Main.FontFamily, origSize, style.Main.FontWeight, origColor)
				case readfrog.DisplayTranslationOnly:
					drawLine(trText, style.Translation.FontFamily, trSize, style.Translation.FontWeight, trColor)
				default:
					if style.TranslationPosition == readfrog.PosAbove {
						drawLine(trText, style.Translation.FontFamily, trSize, style.Translation.FontWeight, trColor)
						drawLine(origText, style.Main.FontFamily, origSize, style.Main.FontWeight, origColor)
					} else {
						drawLine(origText, style.Main.FontFamily, origSize, style.Main.FontWeight, origColor)
						drawLine(trText, style.Translation.FontFamily, trSize, style.Translation.FontWeight, trColor)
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
		for _, p := range a.rf.hosted.Pools {
			if p.UsedPercent < 100 {
				return true
			}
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
		for _, p := range a.rf.hosted.Pools {
			rem := rfRemainingPercent(p.UsedPercent)
			switch p.PeriodKind {
			case "weekly":
				parts = append(parts, tl(fmt.Sprintf("每周额度剩余 %d%%", rem)))
			case "daily":
				parts = append(parts, tl(fmt.Sprintf("每日额度剩余 %d%%", rem)))
			case "once":
				parts = append(parts, tl(fmt.Sprintf("赠送额度剩余 %d%%", rem)))
			}
		}
		if len(parts) == 0 {
			vs := a.rf.hosted.VideoSubtitles
			if vs.Normal.Available {
				parts = append(parts, tl("标准通道可用"))
			} else {
				parts = append(parts, tl("标准通道不可用"))
			}
			if vs.Advance.Available {
				parts = append(parts, tl("高级通道可用"))
			} else {
				parts = append(parts, tl("高级通道不可用"))
			}
		}
	}
	if a.rf.usage != nil && a.rf.usage.LimitMinutes > 0 {
		parts = append(parts, tl(fmt.Sprintf("云端转录剩余 %d/%d 分钟", a.rf.usage.RemainingMinutes, a.rf.usage.LimitMinutes)))
	}
	if len(parts) == 0 {
		if a.rf.checking {
			return tl("正在刷新账号与额度信息…")
		}
		return tl("点击右侧「刷新额度」获取最新通道与云端转录余量")
	}
	return strings.Join(parts, " · ")
}
