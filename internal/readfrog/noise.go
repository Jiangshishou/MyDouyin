package readfrog

import (
	"regexp"
	"strings"
)

var (
	reSquareNoise  = regexp.MustCompile(`\[.*?\]`)
	reParenNoise   = regexp.MustCompile(`\(.*?\)`)
	reMultiSpaces  = regexp.MustCompile(`\s{2,}`)
	reMusicNotesRe = regexp.MustCompile(`[♪🎵🎶]`)
)

// FilterNoiseText strips subtitle non-speech annotations like [Music], [Applause], (Laughs)
// matching mengxi-ream/read-frog's noise-filter.ts.
func FilterNoiseText(text string) string {
	s := reSquareNoise.ReplaceAllString(text, "")
	s = reParenNoise.ReplaceAllString(s, "")
	s = reMultiSpaces.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func hasSpeechText(text string) bool {
	stripped := reMusicNotesRe.ReplaceAllString(text, "")
	return strings.TrimSpace(stripped) != ""
}

// FilterNoiseCues removes pure noise annotations and note-only cues while preserving lyric lines.
func FilterNoiseCues(cues []RawCue) []RawCue {
	if len(cues) == 0 {
		return nil
	}
	out := make([]RawCue, 0, len(cues))
	for _, cue := range cues {
		cleaned := FilterNoiseText(cue.Text)
		if !hasSpeechText(cleaned) {
			continue
		}
		cue.Text = cleaned
		out = append(out, cue)
	}
	return out
}
