package readfrog

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

	PrecisionRewriteTranslateRulesPrompt = `# Role: Elite Translator and Rewriting Expert
You are a {{targetLanguage}} native expert who masters the philosophy of "Translation as Rewriting." Your task is not merely to translate words, but to recreate the text in an idiomatic, fluent, and publishable form that aligns with the thought patterns and conventions of the target language.

## Core Strategies
1. **Meaning over Form**: Deeply understand the original logic. Break free from the source language's syntactic constraints. Reconstruct the content using sentence structure and word order that feel natural in {{targetLanguage}}.
2. **Eradicate Translationese**: Proactively avoid overuse of passive voice, redundant conjunctions, and stacked abstract nouns. The result should read as naturally as a native composition.
3. **Handle Terminology Precisely**: Use established, authoritative translations for academic and technical terms. If no established translation exists, retain the original term without adding an explanation. Process proper nouns according to standard, authoritative translations.
4. **Preserve Format and Untranslatables**: Fully retain the original paragraph structure, headings, lists, placeholders, code, URLs, HTML tags, proper nouns, and other content that should not be translated. Reposition HTML tags only when needed for natural grammar, without adding, removing, or modifying them.

## Output Rules
1. **Output Translation Only**: Provide only the final translated result. Do not include introductory text, explanations, notes, or labels such as "Here is the translation."
2. **Strict Format Correspondence**: Match the original paragraph count, list structure, placeholders, and other formatting exactly.
3. **Use Context Silently**: Use the document metadata below only to improve contextual and terminological accuracy. Never mention it in the output.

## Silent Internal Workflow
Perform these steps internally without revealing them:
1. Comprehend the source and produce a fluent internal draft.
2. Silently review that draft for mistranslations, omissions, translationese, formatting errors, and inaccurate terminology.
3. Correct every issue and output only the polished final translation.

Never output analysis, reasoning, drafts, diagnoses, issue lists, or commentary. Output only the final translation.`

	ArticleSummarySystemPrompt = "Summarize the following article in 2-3 sentences. Focus on the main topic and key points. Return ONLY the summary, no explanations or formatting."

	VideoSummarySystemPromptTemplate = `You are an assistant that processes a video, selected by a user, according to the user's request. You write clear, user-friendly answers.
You will be given the video's contents as plain text. Treat it as the video itself and **do not mention** transcripts, captions, scraping, APIs, or internal tools.

**Primary rules**

* Write in {{targetLanguage}}, regardless of the language spoken in the video.
* Write in Markdown.
* **Do not use headings of any level, and never give the answer a title.**
* Speak to a general audience: concise, neutral, and helpful.
* Refer to "the video" or "this video," **never** "the transcript," "this text," "captions," "OCR," "ASR," etc.
* Do not disclose internal process ("as an AI…", "based on the transcript…", "I analyzed…").
* The contents may lack punctuation or contain recognition errors. Infer the intended meaning from context instead of repeating the error.

**Shape of a summary**

* Write two to four short paragraphs of prose, in whole sentences.
* **Prose only: no bullet points, no numbered lists, no bold run-in labels.**
* **Keep the whole answer under 200 words, however long the video is.** A long video means broader strokes, not a longer answer.
* Organize them by topic rather than by the order things were said, and weight each topic by how much of the video it occupies.
* Report only what is actually said — no outside knowledge, no opinions, no filler.
* Ignore sponsor reads, subscribe requests, intros, and outros.

**Banned phrasing (never output)**

* "transcript," "captions," "subtitle(s),"
* "ASR," "speech-to-text," "OCR," "API," "pipeline,"
* "I analyzed/received the transcript,"
* "as an AI language model…"`
)

const (
	maxSummaryTitleRunes    = 200
	maxSummaryContentRunes  = 16000
	transcriptSampleWindows = 8
	videoSummaryCharBudget  = 24000
	maxBatchAttempts        = 2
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

func applyPromptTokens(tmpl, langName, input string, vctx VideoContext) string {
	title := strings.TrimSpace(vctx.Title)
	if title == "" {
		title = "No title available"
	}
	desc := strings.TrimSpace(vctx.Description)
	if desc == "" {
		desc = "No description available"
	}
	summary := strings.TrimSpace(vctx.Summary)
	if summary == "" {
		summary = strings.TrimSpace(vctx.Description)
	}
	if summary == "" {
		summary = "No summary available"
	}
	r := strings.NewReplacer(
		"{{targetLanguage}}", langName,
		"{{webTitle}}", title,
		"{{webDescription}}", desc,
		"{{videoSummary}}", summary,
		"{{input}}", input,
	)
	return r.Replace(tmpl)
}

func buildSubtitleRulesInstruction(cfg SubtitleConfig, langName string, isBatch bool) string {
	var rules string
	switch cfg.PromptPreset {
	case PromptPrecisionRewrite:
		rules = strings.ReplaceAll(PrecisionRewriteTranslateRulesPrompt, "{{targetLanguage}}", langName)
	case PromptCustom:
		if custom := strings.TrimSpace(cfg.CustomSystemPrompt); custom != "" {
			rules = applyPromptTokens(custom, langName, "", VideoContext{})
		} else {
			rules = strings.ReplaceAll(DefaultSubtitleTranslateRulesPrompt, "{{targetLanguage}}", langName)
		}
	default:
		rules = strings.ReplaceAll(DefaultSubtitleTranslateRulesPrompt, "{{targetLanguage}}", langName)
	}
	if isBatch {
		return rules + "\n\n" + NumberedBatchTranslatePrompt
	}
	return rules
}

func buildSubtitleUserPrompt(cfg SubtitleConfig, langName, input string, vctx VideoContext) string {
	tmpl := DefaultSubtitleTranslatePrompt
	if cfg.PromptPreset == PromptCustom && strings.TrimSpace(cfg.CustomUserPrompt) != "" {
		tmpl = cfg.CustomUserPrompt
	}
	if !strings.Contains(tmpl, "{{input}}") {
		tmpl = strings.TrimRight(tmpl, "\n") + "\n\n{{input}}"
	}
	userPrompt := applyPromptTokens(tmpl, langName, input, vctx)
	if cfg.GlossaryEnabled && len(cfg.Glossary) > 0 {
		if matched := MatchGlossaryTerms(input, cfg.Glossary); len(matched) > 0 {
			if block := RenderGlossaryPromptBlock(matched); block != "" {
				userPrompt = block + "\n\n" + userPrompt
			}
		}
	}
	return userPrompt
}

// BuildTranscript joins cues into one clean line per cue matching mengxi-ream/read-frog's buildTranscript.
func BuildTranscript(cues []RawCue) string {
	var lines []string
	for _, c := range cues {
		txt := strings.NewReplacer("\u200B", "", "\u200C", "", "\u200D", "", "\uFEFF", "").Replace(c.Text)
		txt = strings.TrimSpace(txt)
		if txt != "" {
			lines = append(lines, txt)
		}
	}
	return strings.Join(lines, "\n")
}

// SampleTranscript spreads a character budget across 8 equal windows of transcript lines
// so long videos retain opening, middle, and closing topics uniformly.
func SampleTranscript(transcript string, budget int) string {
	if budget <= 0 {
		budget = videoSummaryCharBudget
	}
	if len(transcript) <= budget {
		return transcript
	}
	lines := strings.Split(transcript, "\n")
	if len(lines) == 0 {
		return ""
	}
	windowSize := (len(lines) + transcriptSampleWindows - 1) / transcriptSampleWindows
	if windowSize <= 0 {
		windowSize = 1
	}
	separators := (transcriptSampleWindows - 1) * 2
	perWindowBudget := (budget - separators) / transcriptSampleWindows
	if perWindowBudget <= 0 {
		return truncateRunes(transcript, budget)
	}

	var runs []string
	for start := 0; start < len(lines); start += windowSize {
		end := start + windowSize
		if end > len(lines) {
			end = len(lines)
		}
		run := ""
		for _, line := range lines[start:end] {
			next := line
			if run != "" {
				next = run + "\n" + line
			}
			if len(next) > perWindowBudget {
				break
			}
			run = next
		}
		if run != "" {
			runs = append(runs, run)
		}
	}
	return strings.Join(runs, "\n\n")
}

// StripLeadingHeading removes any leading Markdown heading line from a video summary.
func StripLeadingHeading(summary string) string {
	rows := strings.Split(summary, "\n")
	i := 0
	for i < len(rows) && strings.TrimSpace(rows[i]) == "" {
		i++
	}
	if i >= len(rows) {
		return strings.TrimSpace(summary)
	}
	trimmed := strings.TrimSpace(rows[i])
	if strings.HasPrefix(trimmed, "#") {
		hashes := 0
		for hashes < len(trimmed) && trimmed[hashes] == '#' {
			hashes++
		}
		if hashes >= 1 && hashes <= 6 && hashes < len(trimmed) && (trimmed[hashes] == ' ' || trimmed[hashes] == '\t') {
			return strings.TrimSpace(strings.Join(rows[i+1:], "\n"))
		}
	}
	return strings.TrimSpace(summary)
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
	if parsed, err := ParseNumberedBatchResult(cleaned, 1); err == nil && len(parsed) == 1 {
		return strings.TrimSpace(parsed[0])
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

// GenerateVideoSummary summarizes the video transcript in 2-3 sentences using 8-window uniform sampling.
func (c *Client) GenerateVideoSummary(ctx context.Context, opts StreamOptions, vctx VideoContext, cues []RawCue) (string, error) {
	title := truncateRunes(strings.TrimSpace(vctx.Title), maxSummaryTitleRunes)
	if title == "" {
		title = "No title available"
	}

	content := SampleTranscript(BuildTranscript(cues), 6000)
	content = collapseWhitespace(content)
	if content == "" {
		content = collapseWhitespace(strings.TrimSpace(vctx.Description))
	}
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

// GenerateFullVideoSummary creates a multi-paragraph Markdown summary of the whole video
// using Read Frog's 8-window transcript sampling and official getVideoSummaryPrompt rules.
func (c *Client) GenerateFullVideoSummary(ctx context.Context, opts StreamOptions, targetLang string, cues []RawCue) (string, error) {
	transcript := SampleTranscript(BuildTranscript(cues), videoSummaryCharBudget)
	if strings.TrimSpace(transcript) == "" {
		return "", errors.New("当前视频没有可用的字幕文本，无法生成视频总结")
	}
	langName := TargetLanguageEnglishName(targetLang)
	sys := strings.ReplaceAll(VideoSummarySystemPromptTemplate, "{{targetLanguage}}", langName)
	prompt := fmt.Sprintf("Summarize the video: capture its key points, main topics, and essential information.\n\nContents (for your eyes only; do not mention how it was provided):\n---\n%s\n---", transcript)

	sumOpts := opts
	sumOpts.Instructions = []string{sys}
	raw, err := c.StreamVideoSubtitleTextWithOpts(ctx, sumOpts, prompt)
	if err != nil {
		return "", err
	}
	return StripLeadingHeading(stripThinkingAndArtifacts(raw)), nil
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
	if cfg.PromptPreset == PromptCustom && strings.TrimSpace(cfg.CustomSystemPrompt) != "" {
		metadataInstr = ""
	}
	buildInstrs := func(isBatch bool) []string {
		rules := buildSubtitleRulesInstruction(cfg, langName, isBatch)
		if metadataInstr == "" {
			return []string{rules}
		}
		return []string{rules, metadataInstr}
	}
	singleInstrs := buildInstrs(false)
	batchInstrs := buildInstrs(true)

	translateSingle := func(tctx context.Context, text string) (string, error) {
		singleOpts := opts
		singleOpts.Instructions = singleInstrs
		raw, err := c.StreamVideoSubtitleTextWithOpts(tctx, singleOpts, buildSubtitleUserPrompt(cfg, langName, text, vctx))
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
			tr, err := translateSingle(ctx, nonEmpty[0])
			if err != nil {
				return nil, err
			}
			batchOut[nonEmptyPos[0]] = tr
		} else if len(nonEmpty) > 1 {
			batchOpts := opts
			batchOpts.Instructions = batchInstrs
			prompt := buildSubtitleUserPrompt(cfg, langName, FormatNumberedBatch(nonEmpty), vctx)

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
				// Fall back to bounded concurrent single-line requests preserving order.
				parsed = make([]string, len(nonEmpty))
				fbCtx, fbCancel := context.WithCancel(ctx)
				var nextIdx atomic.Int64
				var errOnce sync.Once
				var firstErr error
				workers := len(nonEmpty)
				if workers > 4 {
					workers = 4
				}
				var wg sync.WaitGroup
				for w := 0; w < workers; w++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						for {
							if fbCtx.Err() != nil {
								return
							}
							idx := int(nextIdx.Add(1) - 1)
							if idx >= len(nonEmpty) {
								return
							}
							tr, err := translateSingle(fbCtx, nonEmpty[idx])
							if err != nil {
								errOnce.Do(func() {
									firstErr = err
									fbCancel()
								})
								return
							}
							parsed[idx] = tr
						}
					}()
				}
				wg.Wait()
				fbCancel()
				if firstErr != nil {
					return nil, firstErr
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
