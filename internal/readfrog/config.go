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

// SubtitleConfig holds Read Frog video subtitle feature flags, batching, and visual styles.
type SubtitleConfig struct {
	AutoTranslate   bool          `json:"autoTranslate,omitempty"`
	CloudTranscribe bool          `json:"cloudTranscribe,omitempty"`
	AISegmentation  bool          `json:"aiSegmentation,omitempty"`
	ContextAware    bool          `json:"contextAware,omitempty"`
	TargetLang      string        `json:"targetLang,omitempty"`    // e.g. "zh-CN", "zh-TW", "en", "ja", "ko"
	BatchMaxItems   int           `json:"batchMaxItems,omitempty"` // default 4
	BatchMaxChars   int           `json:"batchMaxChars,omitempty"` // default 1000
	Style           SubtitleStyle `json:"style,omitempty"`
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
		TargetLang:    "zh-CN",
		BatchMaxItems: 4,
		BatchMaxChars: 1000,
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

// Normalized returns a copy of SubtitleConfig with defaults and valid bounds applied.
func (c SubtitleConfig) Normalized() SubtitleConfig {
	out := c
	out.TargetLang = strings.TrimSpace(out.TargetLang)
	if out.TargetLang == "" {
		out.TargetLang = "zh-CN"
	}
	if out.BatchMaxItems <= 0 {
		out.BatchMaxItems = 4
	}
	if out.BatchMaxChars <= 0 {
		out.BatchMaxChars = 1000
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
