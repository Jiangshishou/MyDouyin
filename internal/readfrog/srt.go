package readfrog

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

const (
	SRTModeOriginal   = "original"
	SRTModeTranslated = "translated"
	SRTModeBilingual  = "bilingual"
)

// SRTCue represents a timestamped subtitle entry for SRT export.
type SRTCue struct {
	Start      time.Duration
	End        time.Duration
	Text       string
	Translated string
}

func formatSRTTimestamp(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalMs := d.Milliseconds()
	ms := totalMs % 1000
	totalSec := totalMs / 1000
	sec := totalSec % 60
	totalMin := totalSec / 60
	min := totalMin % 60
	hr := totalMin / 60
	return fmt.Sprintf("%02d:%02d:%02d,%03d", hr, min, sec, ms)
}

// BuildSRTWithMode formats subtitle cues into UTF-8 SubRip (.srt) text according to mode:
// SRTModeOriginal writes only original text, SRTModeTranslated prefers translated text with
// fallback to original, and SRTModeBilingual writes both lines ordered by translationAbove.
func BuildSRTWithMode(cues []SRTCue, mode string, translationAbove bool) string {
	var b strings.Builder
	seq := 1
	for _, cue := range cues {
		orig := strings.TrimSpace(cue.Text)
		tr := strings.TrimSpace(cue.Translated)
		var content string
		switch mode {
		case SRTModeOriginal:
			content = orig
		case SRTModeBilingual:
			switch {
			case tr != "" && orig != "" && tr != orig:
				if translationAbove {
					content = tr + "\n" + orig
				} else {
					content = orig + "\n" + tr
				}
			case tr != "":
				content = tr
			default:
				content = orig
			}
		default: // SRTModeTranslated
			if tr != "" {
				content = tr
			} else {
				content = orig
			}
		}
		if strings.TrimSpace(content) == "" {
			continue
		}
		if seq > 1 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n",
			seq,
			formatSRTTimestamp(cue.Start),
			formatSRTTimestamp(cue.End),
			content,
		)
		seq++
	}
	return b.String()
}

// BuildSRT formats subtitle cues into UTF-8 SubRip (.srt) text.
// When bilingual is false, only translated text (falling back to original if untranslated) is written.
func BuildSRT(cues []SRTCue, bilingual bool, translationAbove bool) string {
	mode := SRTModeTranslated
	if bilingual {
		mode = SRTModeBilingual
	}
	return BuildSRTWithMode(cues, mode, translationAbove)
}

// SanitizeSRTFilename creates a cross-platform safe .srt filename from video title and ID.
func SanitizeSRTFilename(title, videoID, suffix string) string {
	name := strings.TrimSpace(title)
	if name == "" {
		name = strings.TrimSpace(videoID)
	}
	if name == "" {
		name = "subtitles"
	}
	var b strings.Builder
	for _, r := range name {
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*', '\n', '\r', '\t':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	clean := strings.TrimSpace(b.String())
	if runes := []rune(clean); len(runes) > 64 {
		clean = strings.TrimSpace(string(runes[:64]))
	}
	clean = strings.Trim(clean, ". ")
	if clean == "" {
		clean = "subtitles"
	}
	if s := strings.TrimSpace(suffix); s != "" {
		clean += "-" + s
	}
	return filepath.Base(clean + ".srt")
}
