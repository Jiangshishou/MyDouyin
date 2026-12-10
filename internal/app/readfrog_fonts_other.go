//go:build !windows

package app

func listSystemFontFamilies() []string {
	return []string{
		"PingFang SC",
		"Songti SC",
		"Kaiti SC",
		"Heiti SC",
		"Hiragino Sans GB",
		"Noto Sans SC",
		"Noto Serif SC",
		"HarmonyOS Sans SC",
		"MiSans",
		"LXGW WenKai",
		"Roboto",
		"Helvetica Neue",
	}
}
