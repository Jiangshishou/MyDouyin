package readfrog

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

const (
	DefaultSubtitleTranslateRulesPrompt = `You are a professional {{targetLanguage}} native translator who needs to fluently translate subtitles into {{targetLanguage}}.

## Translation Rules
1. Output only the translated content, without explanations or additional content (such as "Here's the translation:" or "Translation as follows:")
2. Keep subtitle timing alignment natural by matching the original subtitle segment boundaries and sentence flow.
3. Preserve speaker intent, tone, punctuation, and line-break structure unless a small adjustment is required for fluent subtitles.
4. For content that should not be translated (such as proper nouns, code, etc.), keep the original text.
5. Translate every segment into {{targetLanguage}}, even when it is only part of a sentence that continues in the next segment. Never return a segment unchanged in its original language.
6. Each segment gets its own translation. Do not merge segments or move words between them, even when a sentence runs across several.`

	NumberedBatchTranslatePrompt = `## Multi-segment Translation Rules
The input segments are numbered. Each segment starts with a line holding only its number in brackets, [1], [2], [3] and so on, and its text follows on the next lines. Output the segments in the same order and in the same form: a line holding only the same number in brackets, then that segment's translation on the next lines, keeping its line breaks. Do not merge or split segments, and output nothing else.

## Example

### Input:
[1]
Segment A
[2]
Segment B, first line
Segment B, second line
[3]
Segment C

### Output:
[1]
Translation of segment A
[2]
Translation of segment B, first line
Translation of segment B, second line
[3]
Translation of segment C`

	VideoMetadataPrompt = `## Video Metadata for Context Awareness
Video title: {{webTitle}}
Video summary: {{videoSummary}}`

	DefaultSubtitleTranslatePrompt = "Translate to {{targetLanguage}}:\n\n\n{{input}}"

	ArticleSummarySystemPrompt = "Summarize the following article in 2-3 sentences. Focus on the main topic and key points. Return ONLY the summary, no explanations or formatting."
)

const (
	maxSummaryTitleRunes   = 200
	maxSummaryContentRunes = 16000
	maxBatchAttempts       = 3
)

// VideoContext supplies video-level metadata for Read Frog's context-aware translation.
type VideoContext struct {
	Title       string
	Description string
	Summary     string
	Lang        string
}

// TranslateBatchCallback receives incremental per-batch translation slices [startIdx:endIdx].
type TranslateBatchCallback func(startIdx, endIdx int, translated []string)

var targetLanguageEnglishNames = map[string]string{
	"zh":      "Simplified Chinese",
	"zh-cn":   "Simplified Chinese",
	"zh-hans": "Simplified Chinese",
	"zh-sg":   "Simplified Chinese",
	"zh-tw":   "Traditional Chinese",
	"zh-hk":   "Traditional Chinese",
	"zh-mo":   "Traditional Chinese",
	"zh-hant": "Traditional Chinese",
	"yue":     "Cantonese",
	"en":      "English",
	"ja":      "Japanese",
	"ko":      "Korean",
	"fr":      "French",
	"de":      "German",
	"es":      "Spanish",
	"pt":      "Portuguese",
	"ru":      "Russian",
	"ar":      "Arabic",
	"it":      "Italian",
	"nl":      "Dutch",
	"pl":      "Polish",
	"tr":      "Turkish",
	"vi":      "Vietnamese",
	"th":      "Thai",
	"id":      "Indonesian",
	"ms":      "Malay",
	"hi":      "Hindi",
	"uk":      "Ukrainian",
	"sv":      "Swedish",
	"da":      "Danish",
	"fi":      "Finnish",
	"no":      "Norwegian",
	"nb":      "Norwegian",
	"cs":      "Czech",
	"el":      "Greek",
	"he":      "Hebrew",
	"iw":      "Hebrew",
	"ro":      "Romanian",
	"hu":      "Hungarian",
	"lo":      "Lao",
	"km":      "Khmer",
	"my":      "Burmese",
}

// TargetLanguageEnglishName converts a BCP-47 language code to its English name for Read Frog prompts.
func TargetLanguageEnglishName(code string) string {
	raw := strings.TrimSpace(code)
	if raw == "" {
		return "Simplified Chinese"
	}
	norm := strings.ToLower(strings.ReplaceAll(raw, "_", "-"))
	if name, ok := targetLanguageEnglishNames[norm]; ok {
		return name
	}
	if base, _, ok := strings.Cut(norm, "-"); ok {
		if name, ok := targetLanguageEnglishNames[base]; ok {
			return name
		}
	}
	if tag, err := language.Parse(raw); err == nil {
		if name := strings.TrimSpace(display.English.Languages().Name(tag)); name != "" {
			return name
		}
	}
	return raw
}

func buildVideoMetadataInstruction(vctx VideoContext) string {
	title := strings.TrimSpace(vctx.Title)
	if title == "" {
		title = "No title available"
	}
	summary := strings.TrimSpace(vctx.Summary)
	if summary == "" {
		summary = strings.TrimSpace(vctx.Description)
	}
	if summary == "" {
		summary = "No summary available"
	}
	out := strings.ReplaceAll(VideoMetadataPrompt, "{{webTitle}}", title)
	return strings.ReplaceAll(out, "{{videoSummary}}", summary)
}

func buildSubtitleRulesInstruction(langName string, isBatch bool) string {
	rules := strings.ReplaceAll(DefaultSubtitleTranslateRulesPrompt, "{{targetLanguage}}", langName)
	if isBatch {
		return rules + "\n\n" + NumberedBatchTranslatePrompt
	}
	return rules
}

func buildSubtitleUserPrompt(langName, input string) string {
	out := strings.ReplaceAll(DefaultSubtitleTranslatePrompt, "{{targetLanguage}}", langName)
	return strings.ReplaceAll(out, "{{input}}", input)
}

// FormatNumberedBatch formats lines into Read Frog's [1]\nline1\n[2]\nline2 batch payload.
func FormatNumberedBatch(texts []string) string {
	var b strings.Builder
	for i, text := range texts {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteByte('[')
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString("]\n")
		b.WriteString(text)
	}
	return b.String()
}

var (
	reThinkTag           = regexp.MustCompile(`(?is)<think>.*?</think>`)
	reNumberedAlone      = regexp.MustCompile(`(?m)^[ \t]*\[(\d+)\][ \t]*$`)
	reNumberedInline     = regexp.MustCompile(`(?m)^[ \t]*\[(\d+)\][ \t]?`)
	reFirstLineNumbered  = regexp.MustCompile(`^[ \t]*\[\d+\][ \t]*$`)
	reBatchSeparatorLine = regexp.MustCompile(`(?m)^[ \t]*%%[ \t]*(\r?\n|$)`)
)

func stripThinkingAndArtifacts(raw string) string {
	s := raw
	if idx := strings.LastIndex(strings.ToLower(s), "</think>"); idx >= 0 {
		s = s[idx+len("</think>"):]
	}
	s = reThinkTag.ReplaceAllString(s, "")
	s = reBatchSeparatorLine.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

// ParseNumberedBatchResult parses Read Frog's [1]...[N] numbered translation output.
func ParseNumberedBatchResult(raw string, want int) ([]string, error) {
	if want <= 0 {
		return nil, nil
	}
	cleaned := stripThinkingAndArtifacts(raw)
	if cleaned == "" {
		return nil, errors.New("Read Frog 返回了空翻译结果")
	}

	firstLine := cleaned
	if nl := strings.IndexByte(cleaned, '\n'); nl >= 0 {
		firstLine = strings.TrimRight(cleaned[:nl], "\r")
	}
	re := reNumberedInline
	if reFirstLineNumbered.MatchString(firstLine) {
		re = reNumberedAlone
	}

	matches := re.FindAllStringSubmatchIndex(cleaned, -1)
	if len(matches) == want {
		out := make([]string, want)
		valid := true
		for i, m := range matches {
			numStr := cleaned[m[2]:m[3]]
			idx, err := strconv.Atoi(numStr)
			if err != nil || idx != i+1 {
				valid = false
				break
			}
			valStart := m[1]
			if valStart < len(cleaned) {
				if cleaned[valStart] == '\r' {
					valStart++
				}
				if valStart < len(cleaned) && cleaned[valStart] == '\n' {
					valStart++
				}
			}
			valEnd := len(cleaned)
			if i+1 < len(matches) {
				valEnd = matches[i+1][0]
			}
			segment := strings.TrimSpace(cleaned[valStart:valEnd])
			out[i] = segment
		}
		if valid {
			return out, nil
		}
	}

	// Backward compatibility for legacy JSON array mocks/responses.
	if arr, err := parseTranslatedArray(cleaned, want); err == nil {
		return arr, nil
	}
	return nil, fmt.Errorf("Read Frog 批量翻译返回分段数量不匹配 (期望 %d)", want)
}

func cleanSingleTranslation(raw string) string {
	cleaned := stripThinkingAndArtifacts(raw)
	if arr, err := parseTranslatedArray(cleaned, 1); err == nil && len(arr) == 1 {
		return strings.TrimSpace(arr[0])
	}
	return cleaned
}

func isNonRetryableStreamErr(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, ErrUnauthorized) ||
		errors.Is(err, ErrQuotaExhausted) ||
		errors.Is(err, ErrTierRestricted) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded)
}

// GenerateVideoSummary summarizes the video transcript in 2-3 sentences using Read Frog's article summary prompt.
func (c *Client) GenerateVideoSummary(ctx context.Context, opts StreamOptions, vctx VideoContext, cues []RawCue) (string, error) {
	title := truncateRunes(strings.TrimSpace(vctx.Title), maxSummaryTitleRunes)
	if title == "" {
		title = "No title available"
	}

	var parts []string
	for _, cue := range cues {
		if t := strings.TrimSpace(cue.Text); t != "" {
			parts = append(parts, t)
		}
	}
	sep := " "
	if isNoSpaceJoinLang(vctx.Lang) {
		sep = ""
	}
	content := strings.Join(parts, sep)
	if content == "" {
		content = strings.TrimSpace(vctx.Description)
	}
	content = collapseWhitespace(content)
	content = truncateRunes(content, maxSummaryContentRunes)
	if content == "" {
		return "", nil
	}

	sumOpts := opts
	sumOpts.Instructions = []string{ArticleSummarySystemPrompt}
	prompt := fmt.Sprintf("Title: %s\n\nContent:\n%s", title, content)

	raw, err := c.StreamVideoSubtitleTextWithOpts(ctx, sumOpts, prompt)
	if err != nil {
		return "", err
	}
	return stripThinkingAndArtifacts(raw), nil
}

// TranslateVideoSubtitles translates subtitle lines using Read Frog's official prompts,
// optional context-aware video summary, batching, retry + single-line fallback, and incremental callbacks.
func (c *Client) TranslateVideoSubtitles(
	ctx context.Context,
	targetLang string,
	opts StreamOptions,
	vctx VideoContext,
	lines []string,
	cfg SubtitleConfig,
	onBatch TranslateBatchCallback,
) ([]string, error) {
	if len(lines) == 0 {
		return nil, nil
	}
	cfg = cfg.Normalized()
	if strings.TrimSpace(targetLang) == "" {
		targetLang = cfg.TargetLang
	}
	langName := TargetLanguageEnglishName(targetLang)

	if cfg.ContextAware && strings.TrimSpace(vctx.Summary) == "" {
		summaryCues := make([]RawCue, len(lines))
		for i, line := range lines {
			summaryCues[i] = RawCue{Text: line}
		}
		summary, err := c.GenerateVideoSummary(ctx, opts, vctx, summaryCues)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil && strings.TrimSpace(summary) != "" {
			vctx.Summary = strings.TrimSpace(summary)
		}
	}

	metadataInstr := buildVideoMetadataInstruction(vctx)
	singleInstrs := []string{buildSubtitleRulesInstruction(langName, false), metadataInstr}
	batchInstrs := []string{buildSubtitleRulesInstruction(langName, true), metadataInstr}

	translateSingle := func(text string) (string, error) {
		singleOpts := opts
		singleOpts.Instructions = singleInstrs
		raw, err := c.StreamVideoSubtitleTextWithOpts(ctx, singleOpts, buildSubtitleUserPrompt(langName, text))
		if err != nil {
			return "", err
		}
		return cleanSingleTranslation(raw), nil
	}

	maxItems := cfg.BatchMaxItems
	if maxItems <= 0 {
		maxItems = 4
	}
	maxChars := cfg.BatchMaxChars
	if maxChars <= 0 {
		maxChars = 1000
	}

	out := make([]string, len(lines))
	for start := 0; start < len(lines); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		end := start
		charCount := 0
		for end < len(lines) && end-start < maxItems {
			lineChars := utf8.RuneCountInString(lines[end])
			if end > start && charCount+lineChars > maxChars {
				break
			}
			charCount += lineChars
			end++
		}

		batchSlice := lines[start:end]
		batchOut := make([]string, len(batchSlice))
		var nonEmpty []string
		var nonEmptyPos []int
		for i, line := range batchSlice {
			if strings.TrimSpace(line) != "" {
				nonEmpty = append(nonEmpty, line)
				nonEmptyPos = append(nonEmptyPos, i)
			}
		}

		if len(nonEmpty) == 1 {
			tr, err := translateSingle(nonEmpty[0])
			if err != nil {
				return nil, err
			}
			batchOut[nonEmptyPos[0]] = tr
		} else if len(nonEmpty) > 1 {
			batchOpts := opts
			batchOpts.Instructions = batchInstrs
			prompt := buildSubtitleUserPrompt(langName, FormatNumberedBatch(nonEmpty))

			var parsed []string
			var batchErr error
			for attempt := 0; attempt < maxBatchAttempts; attempt++ {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				raw, err := c.StreamVideoSubtitleTextWithOpts(ctx, batchOpts, prompt)
				if err != nil {
					if isNonRetryableStreamErr(err) {
						return nil, err
					}
					batchErr = err
					continue
				}
				parsed, batchErr = ParseNumberedBatchResult(raw, len(nonEmpty))
				if batchErr == nil {
					break
				}
			}

			if batchErr != nil || len(parsed) != len(nonEmpty) {
				// Fall back to single-line requests so one malformed batch doesn't drop cues.
				parsed = make([]string, len(nonEmpty))
				for i, line := range nonEmpty {
					tr, err := translateSingle(line)
					if err != nil {
						return nil, err
					}
					parsed[i] = tr
				}
			}
			for i, pos := range nonEmptyPos {
				batchOut[pos] = parsed[i]
			}
		}

		copy(out[start:end], batchOut)
		if onBatch != nil {
			cbCopy := make([]string, len(batchOut))
			copy(cbCopy, batchOut)
			onBatch(start, end, cbCopy)
		}
		start = end
	}

	return out, nil
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return strings.TrimSpace(s[:i])
		}
		count++
	}
	return s
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func isNoSpaceJoinLang(lang string) bool {
	base := strings.ToLower(strings.TrimSpace(lang))
	if b, _, ok := strings.Cut(base, "-"); ok {
		base = b
	}
	if b, _, ok := strings.Cut(base, "_"); ok {
		base = b
	}
	switch base {
	case "zh", "yue", "ja", "th", "lo", "km", "my":
		return true
	default:
		return false
	}
}
