package readfrog

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const (
	DisplayBilingual       = "bilingual"
	DisplayOriginalOnly    = "originalOnly"
	DisplayTranslationOnly = "translationOnly"

	PosBelow = "below"
	PosAbove = "above"

	ThinkingDefault = ""

	PromptDefault          = "default"
	PromptPrecisionRewrite = "precision-rewrite"
	PromptCustom           = "custom"

	PlatformAuto   = "auto"
	PlatformManual = "manual"
	PlatformOff    = "off"

	ProviderHostedID     = ""
	ProtocolOpenAICompat = "openai-compatible"
	ProtocolAnthropic    = "anthropic"
	ProtocolGoogle       = "google"
)

var (
	ValidThinkingEfforts = []string{"", "none", "minimal", "low", "medium", "high", "xhigh"}
	ValidFontFamilies    = []string{"system", "roboto", "noto-sans", "noto-serif"}
)

// TextStyle configures typography and color for either the original or translated subtitle line.
type TextStyle struct {
	FontFamily string `json:"fontFamily,omitempty"` // preset (system|roboto|noto-sans|noto-serif) or local family name/list
	FontScale  int    `json:"fontScale,omitempty"`  // 30..150 (default 100)
	FontWeight int    `json:"fontWeight,omitempty"` // 300..700 (default 400)
	Color      string `json:"color,omitempty"`      // hex e.g. "#FFFFFF"
}

// SubtitleStyle configures subtitle layout, typography, and container styling.
type SubtitleStyle struct {
	DisplayMode         string    `json:"displayMode,omitempty"`         // bilingual|originalOnly|translationOnly
	TranslationPosition string    `json:"translationPosition,omitempty"` // below|above
	BlurTranslation     bool      `json:"blurTranslation,omitempty"`
	DimOriginal         bool      `json:"dimOriginal,omitempty"`
	Main                TextStyle `json:"main,omitempty"`
	Translation         TextStyle `json:"translation,omitempty"`
	BgOpacity           int       `json:"bgOpacity,omitempty"`     // 0..100 (default 75)
	BottomPercent       int       `json:"bottomPercent,omitempty"` // 0..40 (default 10)
}

// GlossaryTerm maps a source phrase to an exact target translation or preserves the original verbatim.
type GlossaryTerm struct {
	Source       string `json:"source"`
	Target       string `json:"target,omitempty"`
	KeepOriginal bool   `json:"keepOriginal,omitempty"`
}

// PlatformModes configures per-platform Read Frog activation policy (auto | manual | off).
type PlatformModes struct {
	YouTube  string `json:"youtube,omitempty"`
	Bilibili string `json:"bilibili,omitempty"`
	TikTok   string `json:"tiktok,omitempty"`
}

// CustomProvider configures a user-supplied LLM endpoint (BYOK) compatible with Read Frog.
type CustomProvider struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Protocol  string `json:"protocol"` // openai-compatible | anthropic | google
	BaseURL   string `json:"baseUrl"`
	APIKey    string `json:"apiKey,omitempty"`
	Model     string `json:"model"`
	Reasoning string `json:"reasoning,omitempty"`
}

// Normalized returns a clean copy of CustomProvider with defaults applied.
func (p CustomProvider) Normalized() CustomProvider {
	out := CustomProvider{
		ID:        strings.TrimSpace(p.ID),
		Name:      strings.TrimSpace(p.Name),
		Protocol:  strings.ToLower(strings.TrimSpace(p.Protocol)),
		BaseURL:   strings.TrimRight(strings.TrimSpace(p.BaseURL), "/"),
		APIKey:    strings.TrimSpace(p.APIKey),
		Model:     strings.TrimSpace(p.Model),
		Reasoning: normalizeReasoningEffort(p.Reasoning),
	}
	switch out.Protocol {
	case ProtocolOpenAICompat, ProtocolAnthropic, ProtocolGoogle:
	default:
		out.Protocol = ProtocolOpenAICompat
	}
	return out
}

// DisplayName returns a user-friendly provider name.
func (p CustomProvider) DisplayName() string {
	if s := strings.TrimSpace(p.Name); s != "" {
		return s
	}
	if s := strings.TrimSpace(p.Model); s != "" {
		return s
	}
	return p.ID
}

// ProviderPreset defines a one-click template for popular LLM APIs.
type ProviderPreset struct {
	Name     string
	Protocol string
	BaseURL  string
	Model    string
}

// BuiltinProviderPresets returns curated custom API presets matching Read Frog's provider catalog.
var BuiltinProviderPresets = []ProviderPreset{
	{Name: "OpenAI", Protocol: ProtocolOpenAICompat, BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini"},
	{Name: "DeepSeek", Protocol: ProtocolOpenAICompat, BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-chat"},
	{Name: "OpenRouter", Protocol: ProtocolOpenAICompat, BaseURL: "https://openrouter.ai/api/v1", Model: "openai/gpt-4o-mini"},
	{Name: "Gemini", Protocol: ProtocolGoogle, BaseURL: "https://generativelanguage.googleapis.com", Model: "gemini-2.5-flash"},
	{Name: "Anthropic", Protocol: ProtocolAnthropic, BaseURL: "https://api.anthropic.com", Model: "claude-sonnet-4-5"},
	{Name: "SiliconFlow", Protocol: ProtocolOpenAICompat, BaseURL: "https://api.siliconflow.cn/v1", Model: "Qwen/Qwen2.5-7B-Instruct"},
	{Name: "Ollama", Protocol: ProtocolOpenAICompat, BaseURL: "http://127.0.0.1:11434/v1", Model: "qwen2.5:7b"},
}

// SubtitleConfig holds Read Frog video subtitle feature flags, prompts, glossary, scheduler, and styles.
type SubtitleConfig struct {
	PluginEnabled      *bool          `json:"pluginEnabled,omitempty"`
	ActiveProviderID   string         `json:"activeProviderId,omitempty"`
	AutoTranslate      bool           `json:"autoTranslate,omitempty"`
	CloudTranscribe    bool           `json:"cloudTranscribe,omitempty"`
	AISegmentation     bool           `json:"aiSegmentation,omitempty"`
	ContextAware       bool           `json:"contextAware,omitempty"`
	FilterNoise        *bool          `json:"filterNoise,omitempty"`
	TargetLang         string         `json:"targetLang,omitempty"`   // e.g. "zh-CN", "zh-TW", "en", "ja", "ko"
	PromptPreset       string         `json:"promptPreset,omitempty"` // default | precision-rewrite | custom
	CustomSystemPrompt string         `json:"customSystemPrompt,omitempty"`
	CustomUserPrompt   string         `json:"customUserPrompt,omitempty"`
	GlossaryEnabled    bool           `json:"glossaryEnabled,omitempty"`
	Glossary           []GlossaryTerm `json:"glossary,omitempty"`
	Platforms          PlatformModes  `json:"platforms,omitempty"`
	BatchMaxItems      int            `json:"batchMaxItems,omitempty"`     // default 4
	BatchMaxChars      int            `json:"batchMaxChars,omitempty"`     // default 1000
	Concurrency        int            `json:"concurrency,omitempty"`       // default 6 (1..12)
	RequestRate        int            `json:"requestRate,omitempty"`       // default 15 req/s (1..30)
	RequestTimeoutSec  int            `json:"requestTimeoutSec,omitempty"` // default 30 (10..120)
	LookAheadSec       int            `json:"lookAheadSec,omitempty"`      // default 60 (20..300)
	Style              SubtitleStyle  `json:"style,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

func normalizeReasoningEffort(raw string) string {
	r := strings.ToLower(strings.TrimSpace(raw))
	switch r {
	case "", "default", "provider-default":
		return ThinkingDefault
	case "none", "minimal", "low", "medium", "high", "xhigh":
		return r
	default:
		return ThinkingDefault
	}
}

func normalizePlatformMode(raw string, autoFallback bool) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case PlatformAuto:
		return PlatformAuto
	case PlatformManual:
		return PlatformManual
	case PlatformOff:
		return PlatformOff
	default:
		if autoFallback {
			return PlatformAuto
		}
		return PlatformManual
	}
}

func defaultTextStyle() TextStyle {
	return TextStyle{
		FontFamily: "system",
		FontScale:  100,
		FontWeight: 400,
		Color:      "#FFFFFF",
	}
}

// DefaultSubtitleConfig returns Read Frog's default subtitle settings and styles.
func DefaultSubtitleConfig() SubtitleConfig {
	return SubtitleConfig{
		PluginEnabled:     boolPtr(true),
		FilterNoise:       boolPtr(true),
		TargetLang:        "zh-CN",
		PromptPreset:      PromptDefault,
		BatchMaxItems:     4,
		BatchMaxChars:     1000,
		Concurrency:       6,
		RequestRate:       15,
		RequestTimeoutSec: 30,
		LookAheadSec:      60,
		Platforms: PlatformModes{
			YouTube:  PlatformManual,
			Bilibili: PlatformManual,
			TikTok:   PlatformManual,
		},
		Style: SubtitleStyle{
			DisplayMode:         DisplayBilingual,
			TranslationPosition: PosBelow,
			Main:                defaultTextStyle(),
			Translation:         defaultTextStyle(),
			BgOpacity:           75,
			BottomPercent:       10,
		},
	}
}

// IsPluginEnabled reports whether the Read Frog built-in plugin is enabled.
func (c SubtitleConfig) IsPluginEnabled() bool {
	return c.PluginEnabled == nil || *c.PluginEnabled
}

// IsFilterNoise reports whether non-speech subtitle tags ([Music], (Laughs), lone ♪) are stripped.
func (c SubtitleConfig) IsFilterNoise() bool {
	return c.FilterNoise == nil || *c.FilterNoise
}

// PlatformMode returns the normalized policy (auto | manual | off) for youtube, bilibili, or tiktok.
func (c SubtitleConfig) PlatformMode(platform string) string {
	autoFallback := c.AutoTranslate
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "youtube", "yt":
		return normalizePlatformMode(c.Platforms.YouTube, autoFallback)
	case "bilibili", "bili":
		return normalizePlatformMode(c.Platforms.Bilibili, autoFallback)
	case "tiktok", "douyin", "tt":
		return normalizePlatformMode(c.Platforms.TikTok, autoFallback)
	default:
		if autoFallback {
			return PlatformAuto
		}
		return PlatformManual
	}
}

func normalizeFontFamily(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "system"
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "system"
		}
	}
	low := strings.ToLower(s)
	if slices.Contains(ValidFontFamilies, low) {
		return low
	}
	if runes := []rune(s); len(runes) > 120 {
		return strings.TrimSpace(string(runes[:120]))
	}
	return s
}

func normalizeTextStyle(t TextStyle) TextStyle {
	ff := normalizeFontFamily(t.FontFamily)
	scale := t.FontScale
	if scale <= 0 {
		scale = 100
	} else {
		scale = clampInt(scale, 30, 150)
	}
	weight := t.FontWeight
	if weight <= 0 {
		weight = 400
	} else {
		weight = clampInt(weight, 300, 700)
	}
	color := "#FFFFFF"
	if r, g, b, ok := ParseHexColor(t.Color); ok {
		color = fmt.Sprintf("#%02X%02X%02X", r, g, b)
	}
	return TextStyle{
		FontFamily: ff,
		FontScale:  scale,
		FontWeight: weight,
		Color:      color,
	}
}

// Clone returns a deep copy of SubtitleConfig with independent slices and pointer fields.
func (c SubtitleConfig) Clone() SubtitleConfig {
	out := c
	out.PluginEnabled = boolPtr(c.IsPluginEnabled())
	out.FilterNoise = boolPtr(c.IsFilterNoise())
	if len(c.Glossary) > 0 {
		out.Glossary = append([]GlossaryTerm(nil), c.Glossary...)
	} else {
		out.Glossary = nil
	}
	return out
}

// Equal reports semantic equality between two SubtitleConfig values.
func (c SubtitleConfig) Equal(other SubtitleConfig) bool {
	a := c.Normalized()
	b := other.Normalized()
	if a.IsPluginEnabled() != b.IsPluginEnabled() ||
		a.IsFilterNoise() != b.IsFilterNoise() ||
		a.ActiveProviderID != b.ActiveProviderID ||
		a.AutoTranslate != b.AutoTranslate ||
		a.CloudTranscribe != b.CloudTranscribe ||
		a.AISegmentation != b.AISegmentation ||
		a.ContextAware != b.ContextAware ||
		a.TargetLang != b.TargetLang ||
		a.PromptPreset != b.PromptPreset ||
		a.CustomSystemPrompt != b.CustomSystemPrompt ||
		a.CustomUserPrompt != b.CustomUserPrompt ||
		a.GlossaryEnabled != b.GlossaryEnabled ||
		a.Platforms != b.Platforms ||
		a.BatchMaxItems != b.BatchMaxItems ||
		a.BatchMaxChars != b.BatchMaxChars ||
		a.Concurrency != b.Concurrency ||
		a.RequestRate != b.RequestRate ||
		a.RequestTimeoutSec != b.RequestTimeoutSec ||
		a.LookAheadSec != b.LookAheadSec ||
		a.Style != b.Style {
		return false
	}
	return slices.Equal(a.Glossary, b.Glossary)
}

// Normalized returns a copy of SubtitleConfig with defaults and valid bounds applied.
func (c SubtitleConfig) Normalized() SubtitleConfig {
	out := c.Clone()
	out.ActiveProviderID = strings.TrimSpace(out.ActiveProviderID)
	out.TargetLang = strings.TrimSpace(out.TargetLang)
	if out.TargetLang == "" {
		out.TargetLang = "zh-CN"
	}
	switch strings.ToLower(strings.TrimSpace(out.PromptPreset)) {
	case PromptPrecisionRewrite:
		out.PromptPreset = PromptPrecisionRewrite
	case PromptCustom:
		out.PromptPreset = PromptCustom
	default:
		out.PromptPreset = PromptDefault
	}
	out.CustomSystemPrompt = strings.TrimSpace(out.CustomSystemPrompt)
	out.CustomUserPrompt = strings.TrimSpace(out.CustomUserPrompt)

	if len(out.Glossary) > 0 {
		cleanGlossary := make([]GlossaryTerm, 0, len(out.Glossary))
		seen := make(map[string]bool, len(out.Glossary))
		for _, g := range out.Glossary {
			src := strings.TrimSpace(g.Source)
			tgt := strings.TrimSpace(g.Target)
			if src == "" || (!g.KeepOriginal && tgt == "") {
				continue
			}
			key := strings.ToLower(src)
			if seen[key] {
				continue
			}
			seen[key] = true
			if g.KeepOriginal {
				tgt = ""
			}
			cleanGlossary = append(cleanGlossary, GlossaryTerm{
				Source:       src,
				Target:       tgt,
				KeepOriginal: g.KeepOriginal,
			})
		}
		out.Glossary = cleanGlossary
	}

	out.Platforms = PlatformModes{
		YouTube:  normalizePlatformMode(out.Platforms.YouTube, out.AutoTranslate),
		Bilibili: normalizePlatformMode(out.Platforms.Bilibili, out.AutoTranslate),
		TikTok:   normalizePlatformMode(out.Platforms.TikTok, out.AutoTranslate),
	}

	if out.BatchMaxItems <= 0 {
		out.BatchMaxItems = 4
	} else {
		out.BatchMaxItems = clampInt(out.BatchMaxItems, 1, 30)
	}
	if out.BatchMaxChars <= 0 {
		out.BatchMaxChars = 1000
	} else {
		out.BatchMaxChars = clampInt(out.BatchMaxChars, 200, 8000)
	}
	if out.Concurrency <= 0 {
		out.Concurrency = 6
	} else {
		out.Concurrency = clampInt(out.Concurrency, 1, 12)
	}
	if out.RequestRate <= 0 {
		out.RequestRate = 15
	} else {
		out.RequestRate = clampInt(out.RequestRate, 1, 30)
	}
	if out.RequestTimeoutSec <= 0 {
		out.RequestTimeoutSec = 30
	} else {
		out.RequestTimeoutSec = clampInt(out.RequestTimeoutSec, 10, 120)
	}
	if out.LookAheadSec <= 0 {
		out.LookAheadSec = 60
	} else {
		out.LookAheadSec = clampInt(out.LookAheadSec, 20, 300)
	}

	styleUninitialized := out.Style.DisplayMode == "" &&
		out.Style.TranslationPosition == "" &&
		out.Style.Main == (TextStyle{}) &&
		out.Style.Translation == (TextStyle{}) &&
		out.Style.BgOpacity == 0 &&
		out.Style.BottomPercent == 0

	switch strings.TrimSpace(out.Style.DisplayMode) {
	case DisplayBilingual, DisplayOriginalOnly, DisplayTranslationOnly:
		out.Style.DisplayMode = strings.TrimSpace(out.Style.DisplayMode)
	default:
		out.Style.DisplayMode = DisplayBilingual
	}

	switch strings.TrimSpace(out.Style.TranslationPosition) {
	case PosBelow, PosAbove:
		out.Style.TranslationPosition = strings.TrimSpace(out.Style.TranslationPosition)
	default:
		out.Style.TranslationPosition = PosBelow
	}

	out.Style.Main = normalizeTextStyle(out.Style.Main)
	out.Style.Translation = normalizeTextStyle(out.Style.Translation)

	if styleUninitialized {
		out.Style.BgOpacity = 75
		out.Style.BottomPercent = 10
	} else {
		out.Style.BgOpacity = clampInt(out.Style.BgOpacity, 0, 100)
		out.Style.BottomPercent = clampInt(out.Style.BottomPercent, 0, 40)
	}
	return out
}

// ThinkingLabel returns a localized display label for a Read Frog reasoning effort setting.
func ThinkingLabel(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "", "default", "provider-default":
		return "默认"
	case "none":
		return "关闭"
	case "minimal":
		return "极低"
	case "low":
		return "低"
	case "medium":
		return "中"
	case "high":
		return "高"
	case "xhigh":
		return "极高"
	default:
		return strings.TrimSpace(effort)
	}
}

// ParseHexColor parses a #RRGGBB, RRGGBB, #RGB, or RGB hex color string into RGB bytes.
func ParseHexColor(hex string) (r, g, b uint8, ok bool) {
	s := strings.TrimSpace(hex)
	s = strings.TrimPrefix(s, "#")
	switch len(s) {
	case 3:
		expanded := []byte{s[0], s[0], s[1], s[1], s[2], s[2]}
		s = string(expanded)
	case 6:
	default:
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(s, 16, 24)
	if err != nil {
		return 0, 0, 0, false
	}
	return uint8(v >> 16), uint8((v >> 8) & 0xff), uint8(v & 0xff), true
}

func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}
