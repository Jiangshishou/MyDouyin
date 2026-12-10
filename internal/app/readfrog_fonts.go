package app

import (
	"slices"
	"sort"
	"strings"
	"sync"
)

var (
	rfSysFontsOnce sync.Once
	rfSysFontsList []string
)

// rfPreferredLocalFonts lists popular readable CJK/UI fonts in priority order so
// users can spot common multi-weight local fonts immediately at the top of the list.
var rfPreferredLocalFonts = []string{
	"Microsoft YaHei UI",
	"Microsoft YaHei",
	"HarmonyOS Sans SC",
	"MiSans",
	"LXGW WenKai",
	"Noto Sans SC",
	"Noto Serif SC",
	"Source Han Sans SC",
	"Source Han Serif SC",
	"PingFang SC",
	"SimSun",
	"SimHei",
	"KaiTi",
	"FangSong",
	"DengXian",
	"Sarasa Gothic SC",
	"Segoe UI",
	"Roboto",
	"Arial",
	"Consolas",
}

// resolveRFSubtitleFont turns a Read Frog subtitle font choice (preset key or
// local/custom family name) into a full MyGo font fallback stack so DirectWrite/UI
// renders both Latin and CJK glyphs cleanly. Returns "" for system default.
func resolveRFSubtitleFont(family string) string {
	s := strings.TrimSpace(family)
	if s == "" || strings.EqualFold(s, "system") {
		return ""
	}
	switch strings.ToLower(s) {
	case "roboto":
		return appendFontFallback("Roboto, Segoe UI, Helvetica Neue, Arial, sans-serif", appFont)
	case "noto-sans":
		return appendFontFallback("Noto Sans SC, Source Han Sans SC, Noto Sans, Microsoft YaHei UI, PingFang SC, sans-serif", appFont)
	case "noto-serif":
		return appendFontFallback("Noto Serif SC, Source Han Serif SC, Noto Serif, SimSun, Songti SC, Georgia, serif", appFont)
	}
	return resolveUIFont(s)
}

func rfSystemFonts() []string {
	rfSysFontsOnce.Do(func() {
		rfSysFontsList = normalizeSystemFontList(listSystemFontFamilies())
	})
	return rfSysFontsList
}

func normalizeSystemFontList(raw []string) []string {
	seen := make(map[string]string, len(raw))
	for _, f := range raw {
		name := strings.TrimSpace(f)
		if name == "" || strings.HasPrefix(name, "@") {
			continue
		}
		key := strings.ToLower(name)
		if _, ok := seen[key]; !ok {
			seen[key] = name
		}
	}

	var out []string
	used := make(map[string]bool, len(seen))
	for _, pref := range rfPreferredLocalFonts {
		if actual, ok := seen[strings.ToLower(pref)]; ok {
			out = append(out, actual)
			used[strings.ToLower(actual)] = true
		}
	}

	var rest []string
	for key, actual := range seen {
		if !used[key] {
			rest = append(rest, actual)
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		li, lj := strings.ToLower(rest[i]), strings.ToLower(rest[j])
		if li != lj {
			return li < lj
		}
		return rest[i] < rest[j]
	})
	return append(out, rest...)
}

func rfIsPresetFamily(v string) bool {
	low := strings.ToLower(strings.TrimSpace(v))
	return slices.Contains([]string{"", "system", "roboto", "noto-sans", "noto-serif"}, low)
}
