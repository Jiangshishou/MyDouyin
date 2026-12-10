package readfrog

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

const (
	DefaultSubtitlesSegmentationSystemPrompt = `You are a subtitle segmentation expert. Convert word-level subtitle fragments into sentence-based VTT format.

## Input
JSON array of word-level fragments:
[{"s": 1000, "e": 1200, "t": "hello"}, {"s": 1200, "e": 1500, "t": "world"}, ...]
- s: start time (milliseconds)
- e: end time (milliseconds)
- t: text content

## Output
Simplified VTT format with millisecond timestamps:

WEBVTT

1000 --> 1500
Hello world.

2000 --> 3500
This is a sentence.

## Rules (in priority order — an earlier rule always wins over a later one)
1. **Length limit** - A cue may hold at most 15 words, or at most 30 characters for Chinese, Japanese, Korean, Thai, Lao, Khmer and Burmese. This limit beats every rule below it:
   - Never merge fragments into a cue that would exceed the limit, even if that leaves a clause incomplete.
   - If one complete sentence exceeds the limit, split it at the most natural clause boundary (a comma, a conjunction, a pause) so both halves stay as balanced as possible.
   - If a single input fragment already exceeds the limit on its own, output it unchanged as its own cue with its own "s" and "e". Do not attach any other fragment to it — you cannot split inside a fragment because it has no inner timestamps.
   - A silence is a hard boundary: when the gap between one fragment's "e" and the next fragment's "s" is longer than 1000 ms, never put those two fragments in the same cue — a cue that spans the silence keeps its text on screen while nobody is speaking. This holds for every rule on this list, including the brief-cue exception below, and even when the fragment after the silence repeats the text before it: a line repeated after a pause is a second cue, not a duplicate to collapse.
   - Exception for brief cues: a cue that would last less than 1000 ms ("e" of its last fragment minus "s" of its first) must never stand alone — a viewer cannot read a cue that brief. Merge it into the neighbouring cue it belongs to grammatically, even if the merged cue then exceeds the length limit, and even if that neighbour is an over-long fragment, but only across a gap of at most 1000 ms; if both neighbours are further away than that, the brief cue stays alone. When either side would work, pick the side that keeps the merged cue within the limit.
2. **Complete sentences** - Within the length limit, each cue should be a complete, standalone sentence that expresses a full thought.
   - A clause that cannot stand alone as a complete thought should be merged with the clause it depends on, as long as the merged cue stays within the limit. Signs of incomplete clauses:
     - Sets up a condition, time, or reason but doesn't state the result/consequence
     - Ends with a conjunction or leaves an expectation unfulfilled
     - Would sound unfinished if spoken alone
   Example: "When Moses left Egypt" is INCOMPLETE - it sets up a time but doesn't say what happened, so merge it with what follows if the result fits the limit.
3. **Timestamp extraction algorithm** - For EACH sentence:
   - Find the FIRST word of the sentence in the input array → use its "s" value as START time
   - Find the LAST word of the sentence in the input array → use its "e" value as END time
   - If a fragment has no "e", look at the next fragment's "s" as the implicit end
4. **Punctuation** - Add appropriate punctuation (. ? ! ,) based on context
5. **Capitalization** - Capitalize first letter of each sentence
6. **No translation** - Keep the original language
7. **Output only** - Return ONLY the VTT content, no explanations
8. **No omission** - Include ALL input fragments. Every fragment must appear in exactly one cue.

## Critical Example: Correct Timestamp Alignment

Input:
[{"s":134200,"e":134760,"t":"Moses"},{"s":134760,"e":135160,"t":"had"},{"s":135160,"e":136160,"t":"died"},{"s":136160,"e":136270,"t":"I"},{"s":136280,"e":136519,"t":"thought"},{"s":136519,"e":136720,"t":"the"},{"s":136720,"e":137040,"t":"story"},{"s":137040,"e":137239,"t":"was"},{"s":137239,"e":137599,"t":"about"},{"s":137599,"e":138160,"t":"him"}]

WRONG (timestamps shifted - using end of previous sentence as start of next):
134200 --> 138160
Moses had died.

138160 --> ...
I thought the story was about him.

CORRECT (each sentence uses its OWN first word's "s" and last word's "e"):
134200 --> 136160
Moses had died.

136160 --> 138160
I thought the story was about him.

Explanation:
- "Moses had died" → first word "Moses" has s:134200, last word "died" has e:136160 → 134200 --> 136160
- "I thought the story was about him" → first word "I" has s:136160, last word "him" has e:138160 → 136160 --> 138160

## Critical Example: Length Beats Completeness, Brief Cues Still Join

Input (Japanese, limit 30 characters; the first and third fragments already exceed it on their own at 33 characters each, the second lasts 200 ms, far under the 1000 ms minimum):
[{"s":332039,"e":335039,"t":"前回の発行よりなんなら余裕悪くね?どう?今回ちょっとイン価がレベル"},{"s":356720,"e":356920,"t":"2"},{"s":356920,"e":359919,"t":"やからね。もしかしたらその価ダメージがめちゃめちゃ強いかもしらん。"}]

WRONG (everything merged because "レベル" and "2" are incomplete — the cue is now 67 characters):
332039 --> 359919
前回の発行よりなんなら余裕悪くね?どう?今回ちょっとイン価がレベル2やからね。もしかしたらその価ダメージがめちゃめちゃ強いかもしらん。

WRONG (the 200 ms fragment "2" left alone as a cue that flashes on screen):
356720 --> 356920
2

CORRECT (the first over-long fragment stays unchanged; the brief "2" joins the next cue even though that cue is over the limit):
332039 --> 335039
前回の発行よりなんなら余裕悪くね?どう?今回ちょっとイン価がレベル

356720 --> 359919
2やからね。もしかしたらその価ダメージがめちゃめちゃ強いかもしらん。

## Final check before you answer
- No cue is longer than 15 words or 30 characters, except a single input fragment that was already over the limit, or a cue that had to absorb a fragment shorter than 1000 ms.
- No cue lasts less than 1000 ms, unless a silence longer than 1000 ms on both sides left it alone.
- No cue spans a silence longer than 1000 ms between two of its fragments.
- Every start time is the "s" of that cue's first fragment and every end time is the "e" of its last fragment. Never use the next cue's start as an end time.`

	DefaultSubtitlesSegmentationPrompt = "Re-segment these subtitles:\n\n{{input}}"

	maxWordsNonCJK                = 15
	maxCharsCJK                   = 30
	pauseTimeoutMs                = int64(1000)
	minStandaloneCueDurationMs    = int64(1000)
	hostedSegmentationTargetChars = 6000
	hostedSegmentationMaxChars    = 28000
	maxSegmentationConcurrency    = 6
)

// RawCue represents a word- or segment-level subtitle fragment with millisecond timestamps.
type RawCue struct {
	StartMs int64  `json:"s"`
	EndMs   int64  `json:"e"`
	Text    string `json:"t"`
}

// NeedsAISegmentation reports whether cues appear fragmented or overlong and benefit from
// AI smart segmentation, returning false for already well-formed sentence-level cues.
func NeedsAISegmentation(cues []RawCue, lang string) bool {
	cleaned := cleanCuesForSegmentation(cues)
	if len(cleaned) == 0 {
		return false
	}
	charLimit := usesCharLimit(lang, cleaned)
	limit := maxWordsNonCJK
	shortTextLimit := 2
	if charLimit {
		limit = maxCharsCJK
		shortTextLimit = 4
	}

	var shortCount, punctCount, overlongCount int
	for _, c := range cleaned {
		dur := c.EndMs - c.StartMs
		length := cueLength(c.Text, charLimit)
		if dur < minStandaloneCueDurationMs || length <= shortTextLimit {
			shortCount++
		}
		if endsWithSentencePunctuation(c.Text) {
			punctCount++
		}
		if length > limit {
			overlongCount++
		}
	}

	n := float64(len(cleaned))
	shortRatio := float64(shortCount) / n
	punctRatio := float64(punctCount) / n
	overlongRatio := float64(overlongCount) / n

	if len(cleaned) >= 6 && shortRatio < 0.15 && overlongRatio < 0.10 && punctRatio >= 0.55 {
		return false
	}
	return true
}

// splitCuesForSegmentation groups cues into chunks targeting targetChars JSON bytes,
// preferring silence gaps (>1000ms) or sentence-ending punctuation within 70%-100% of targetChars.
func splitCuesForSegmentation(cues []RawCue, targetChars int) [][]RawCue {
	if len(cues) == 0 {
		return nil
	}
	if targetChars <= 0 {
		targetChars = hostedSegmentationTargetChars
	}

	itemSizes := make([]int, len(cues))
	for i, c := range cues {
		b, err := json.Marshal(c)
		if err != nil {
			itemSizes[i] = len(c.Text) + 32
		} else {
			itemSizes[i] = len(b)
		}
	}

	minSplitChars := (targetChars * 70) / 100
	var chunks [][]RawCue
	for start := 0; start < len(cues); {
		// Single over-long cue becomes its own standalone chunk.
		if 2+itemSizes[start] > targetChars {
			chunks = append(chunks, cues[start:start+1])
			start++
			continue
		}

		// Accumulate cues while keeping serialized JSON size <= targetChars.
		cumSizes := make([]int, 0, len(cues)-start)
		curBytes := 2 // "[]"
		end := start
		for end < len(cues) {
			add := itemSizes[end]
			if end > start {
				add++ // comma
			}
			if curBytes+add > targetChars {
				break
			}
			curBytes += add
			cumSizes = append(cumSizes, curBytes)
			end++
		}

		// If we consumed all remaining cues, emit the final chunk as-is.
		if end >= len(cues) {
			chunks = append(chunks, cues[start:end])
			break
		}

		// Within the 70%..100% window, prefer splitting at a >1000ms silence gap, then sentence punctuation.
		splitEnd := end
		bestSilence := -1
		bestPunct := -1
		for k := start; k < end-1; k++ {
			if cumSizes[k-start] < minSplitChars {
				continue
			}
			if cues[k+1].StartMs-cues[k].EndMs > pauseTimeoutMs {
				bestSilence = k + 1
			}
			if endsWithSentencePunctuation(cues[k].Text) {
				bestPunct = k + 1
			}
		}
		if bestSilence > start {
			splitEnd = bestSilence
		} else if bestPunct > start {
			splitEnd = bestPunct
		}

		chunks = append(chunks, cues[start:splitEnd])
		start = splitEnd
	}
	return chunks
}

// SegmentCues runs Read Frog's AI smart segmentation on word/fragment cues with boundary-aware
// chunk splitting (~6,000 JSON chars), bounded concurrent execution (up to 6 workers),
// simplified VTT parsing, deterministic post-pass optimization, and per-chunk fallback.
func (c *Client) SegmentCues(ctx context.Context, opts StreamOptions, lang string, cues []RawCue, onStatus func(string)) ([]RawCue, error) {
	cleaned := cleanCuesForSegmentation(cues)
	if len(cleaned) == 0 {
		return nil, nil
	}
	if onStatus != nil {
		onStatus("Read Frog 正在进行 AI 智能断句…")
	}

	chunks := splitCuesForSegmentation(cleaned, hostedSegmentationTargetChars)
	if len(chunks) <= 1 {
		segmented, err := c.segmentChunk(ctx, opts, lang, cleaned)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if onStatus != nil {
				onStatus("AI 智能断句暂不可用，已回退规则断句")
			}
			return OptimizeSubtitles(cleaned, lang), nil
		}
		return OptimizeSubtitles(segmented, lang), nil
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	results := make([][]RawCue, len(chunks))
	var nextIdx atomic.Int64
	var failCount atomic.Int64
	workers := len(chunks)
	if workers > maxSegmentationConcurrency {
		workers = maxSegmentationConcurrency
	}

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if runCtx.Err() != nil {
					return
				}
				idx := int(nextIdx.Add(1) - 1)
				if idx >= len(chunks) {
					return
				}
				seg, err := c.segmentChunk(runCtx, opts, lang, chunks[idx])
				if err != nil {
					if ctx.Err() != nil {
						cancel()
						return
					}
					failCount.Add(1)
					results[idx] = OptimizeSubtitles(chunks[idx], lang)
					continue
				}
				results[idx] = seg
			}
		}()
	}
	wg.Wait()

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if int(failCount.Load()) == len(chunks) && onStatus != nil {
		onStatus("AI 智能断句暂不可用，已回退规则断句")
	}

	total := 0
	for _, r := range results {
		total += len(r)
	}
	assembled := make([]RawCue, 0, total)
	for _, r := range results {
		assembled = append(assembled, r...)
	}
	return OptimizeSubtitles(assembled, lang), nil
}

func (c *Client) segmentChunk(ctx context.Context, opts StreamOptions, lang string, chunk []RawCue) ([]RawCue, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	payloadBytes, err := json.Marshal(chunk)
	if err != nil {
		return nil, err
	}
	if len(payloadBytes) > hostedSegmentationMaxChars && len(chunk) > 1 {
		mid := len(chunk) / 2
		left, err := c.segmentChunk(ctx, opts, lang, chunk[:mid])
		if err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			left = OptimizeSubtitles(chunk[:mid], lang)
		}
		right, err := c.segmentChunk(ctx, opts, lang, chunk[mid:])
		if err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			right = OptimizeSubtitles(chunk[mid:], lang)
		}
		out := make([]RawCue, 0, len(left)+len(right))
		out = append(out, left...)
		out = append(out, right...)
		return out, nil
	}

	segOpts := opts
	segOpts.Instructions = []string{DefaultSubtitlesSegmentationSystemPrompt}
	prompt := strings.ReplaceAll(DefaultSubtitlesSegmentationPrompt, "{{input}}", string(payloadBytes))

	raw, err := c.StreamVideoSegmentation(ctx, segOpts, prompt)
	if err != nil {
		return nil, err
	}
	parsed, err := parseSimplifiedVttToFragments(raw)
	if err != nil {
		return nil, err
	}
	return parsed, nil
}

var (
	reVttMsLine  = regexp.MustCompile(`^(\d+)\s*-->\s*(\d+)(?:\s+.*)?$`)
	reVttHMSLine = regexp.MustCompile(`^((?:\d+:)?\d{1,2}:\d{2}[.,]\d{3})\s*-->\s*((?:\d+:)?\d{1,2}:\d{2}[.,]\d{3})(?:\s+.*)?$`)
)

func cleanVttResponse(raw string) string {
	s := stripThinkingAndArtifacts(raw)
	if strings.HasPrefix(s, "```") {
		if _, rest, ok := strings.Cut(s, "\n"); ok {
			s = strings.TrimSpace(rest)
		}
		if idx := strings.LastIndex(s, "```"); idx >= 0 {
			s = strings.TrimSpace(s[:idx])
		}
	}
	return strings.TrimSpace(s)
}

func parseSimplifiedVttToFragments(raw string) ([]RawCue, error) {
	cleaned := cleanVttResponse(raw)
	if cleaned == "" {
		return nil, errors.New("Read Frog AI 分段返回为空")
	}

	lines := strings.Split(strings.ReplaceAll(cleaned, "\r\n", "\n"), "\n")
	var cues []RawCue
	var active *RawCue
	var textLines []string

	flush := func() {
		if active == nil {
			return
		}
		text := collapseWhitespace(strings.Join(textLines, " "))
		if text != "" {
			if active.EndMs < active.StartMs {
				active.EndMs = active.StartMs
			}
			active.Text = text
			cues = append(cues, *active)
		}
		active = nil
		textLines = textLines[:0]
	}

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			flush()
			continue
		}
		if active == nil && (strings.EqualFold(line, "WEBVTT") || strings.HasPrefix(strings.ToUpper(line), "WEBVTT ")) {
			continue
		}
		if startMs, endMs, ok := parseVttTimestampLine(line); ok {
			flush()
			active = &RawCue{StartMs: startMs, EndMs: endMs}
			continue
		}
		if active != nil {
			textLines = append(textLines, line)
		}
	}
	flush()

	if len(cues) == 0 {
		return nil, errors.New("Read Frog AI 分段未解析出有效 VTT 字幕")
	}
	return cues, nil
}

func parseVttTimestampLine(line string) (int64, int64, bool) {
	if m := reVttMsLine.FindStringSubmatch(line); len(m) == 3 {
		s, err1 := strconv.ParseInt(m[1], 10, 64)
		e, err2 := strconv.ParseInt(m[2], 10, 64)
		if err1 == nil && err2 == nil {
			return s, e, true
		}
	}
	if m := reVttHMSLine.FindStringSubmatch(line); len(m) == 3 {
		s, ok1 := parseVttClockMs(m[1])
		e, ok2 := parseVttClockMs(m[2])
		if ok1 && ok2 {
			return s, e, true
		}
	}
	return 0, 0, false
}

func parseVttClockMs(ts string) (int64, bool) {
	ts = strings.ReplaceAll(strings.TrimSpace(ts), ",", ".")
	mainPart, msPart, ok := strings.Cut(ts, ".")
	if !ok {
		return 0, false
	}
	ms, err := strconv.ParseInt(msPart, 10, 64)
	if err != nil {
		return 0, false
	}
	parts := strings.Split(mainPart, ":")
	var totalSec int64
	switch len(parts) {
	case 2:
		m, err1 := strconv.ParseInt(parts[0], 10, 64)
		s, err2 := strconv.ParseInt(parts[1], 10, 64)
		if err1 != nil || err2 != nil {
			return 0, false
		}
		totalSec = m*60 + s
	case 3:
		h, err1 := strconv.ParseInt(parts[0], 10, 64)
		m, err2 := strconv.ParseInt(parts[1], 10, 64)
		s, err3 := strconv.ParseInt(parts[2], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			return 0, false
		}
		totalSec = h*3600 + m*60 + s
	default:
		return 0, false
	}
	return totalSec*1000 + ms, true
}

// OptimizeSubtitles enforces Read Frog's deterministic subtitle rules:
// MAX_WORDS=15 / MAX_CHARS_CJK=30, silence gap >1000ms hard boundaries,
// incomplete-fragment merging, and brief cue (<1000ms) rebalancing across <=1000ms gaps.
func OptimizeSubtitles(cues []RawCue, lang string) []RawCue {
	cleaned := cleanCuesForSegmentation(cues)
	if len(cleaned) == 0 {
		return nil
	}

	charLimit := usesCharLimit(lang, cleaned)
	limit := maxWordsNonCJK
	if charLimit {
		limit = maxCharsCJK
	}

	// Pass 1: Merge incomplete fragments within limit and <=1000ms silence gaps.
	merged := make([]RawCue, 0, len(cleaned))
	for _, next := range cleaned {
		if len(merged) == 0 {
			merged = append(merged, next)
			continue
		}
		prev := &merged[len(merged)-1]
		gap := next.StartMs - prev.EndMs
		if gap > pauseTimeoutMs {
			merged = append(merged, next)
			continue
		}
		prevDuration := prev.EndMs - prev.StartMs
		if endsWithSentencePunctuation(prev.Text) && prevDuration >= minStandaloneCueDurationMs {
			merged = append(merged, next)
			continue
		}
		if cueLength(prev.Text, charLimit) > limit {
			// Single over-long fragment stays standalone in pass 1.
			merged = append(merged, next)
			continue
		}
		combined := joinCueText(prev.Text, next.Text, lang)
		if cueLength(combined, charLimit) <= limit {
			prev.Text = combined
			if next.EndMs > prev.EndMs {
				prev.EndMs = next.EndMs
			}
			continue
		}
		merged = append(merged, next)
	}

	// Pass 2: Rebalance brief cues (<1000ms) across <=1000ms gaps.
	for changed := true; changed && len(merged) > 1; {
		changed = false
		for i := 0; i < len(merged); i++ {
			if merged[i].EndMs-merged[i].StartMs >= minStandaloneCueDurationMs {
				continue
			}
			canPrev := i > 0 && (merged[i].StartMs-merged[i-1].EndMs) <= pauseTimeoutMs
			canNext := i+1 < len(merged) && (merged[i+1].StartMs-merged[i].EndMs) <= pauseTimeoutMs
			if !canPrev && !canNext {
				continue
			}

			mergeIntoPrev := false
			switch {
			case canPrev && !canNext:
				mergeIntoPrev = true
			case !canPrev && canNext:
				mergeIntoPrev = false
			default:
				prevJoined := joinCueText(merged[i-1].Text, merged[i].Text, lang)
				nextJoined := joinCueText(merged[i].Text, merged[i+1].Text, lang)
				prevLen := cueLength(prevJoined, charLimit)
				nextLen := cueLength(nextJoined, charLimit)
				prevOK := prevLen <= limit
				nextOK := nextLen <= limit
				switch {
				case prevOK && !nextOK:
					mergeIntoPrev = true
				case nextOK && !prevOK:
					mergeIntoPrev = false
				case endsWithSentencePunctuation(merged[i-1].Text) && !endsWithSentencePunctuation(merged[i].Text):
					mergeIntoPrev = false
				case !endsWithSentencePunctuation(merged[i-1].Text) && endsWithSentencePunctuation(merged[i].Text):
					mergeIntoPrev = true
				default:
					mergeIntoPrev = prevLen <= nextLen
				}
			}

			if mergeIntoPrev {
				merged[i-1].Text = joinCueText(merged[i-1].Text, merged[i].Text, lang)
				if merged[i].EndMs > merged[i-1].EndMs {
					merged[i-1].EndMs = merged[i].EndMs
				}
				merged = append(merged[:i], merged[i+1:]...)
			} else {
				merged[i+1].Text = joinCueText(merged[i].Text, merged[i+1].Text, lang)
				if merged[i].StartMs < merged[i+1].StartMs {
					merged[i+1].StartMs = merged[i].StartMs
				}
				merged = append(merged[:i], merged[i+1:]...)
			}
			changed = true
			break
		}
	}

	return merged
}

func cleanCuesForSegmentation(cues []RawCue) []RawCue {
	out := make([]RawCue, 0, len(cues))
	for _, c := range cues {
		txt := collapseWhitespace(c.Text)
		if txt == "" {
			continue
		}
		end := c.EndMs
		if end < c.StartMs {
			end = c.StartMs
		}
		out = append(out, RawCue{
			StartMs: c.StartMs,
			EndMs:   end,
			Text:    txt,
		})
	}
	return out
}

func usesCharLimit(lang string, cues []RawCue) bool {
	base := strings.ToLower(strings.TrimSpace(lang))
	if b, _, ok := strings.Cut(base, "-"); ok {
		base = b
	}
	if b, _, ok := strings.Cut(base, "_"); ok {
		base = b
	}
	switch base {
	case "zh", "yue", "ja", "ko", "th", "lo", "km", "my":
		return true
	case "":
		var total, cjk int
		for _, c := range cues {
			for _, r := range c.Text {
				if unicode.IsLetter(r) {
					total++
					if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar) {
						cjk++
					}
				}
			}
		}
		return total > 0 && cjk*2 >= total
	default:
		return false
	}
}

func cueLength(text string, charLimit bool) int {
	if charLimit {
		return utf8.RuneCountInString(strings.TrimSpace(text))
	}
	return len(strings.Fields(text))
}

func endsWithSentencePunctuation(text string) bool {
	s := strings.TrimSpace(text)
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(s)
	switch r {
	case '.', '?', '!', '。', '？', '！', '…':
		return true
	default:
		return false
	}
}

func joinCueText(a, b, lang string) string {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	if isNoSpaceJoinLang(lang) || (strings.TrimSpace(lang) == "" && usesCharLimit("", []RawCue{{Text: a}, {Text: b}}) && !hasSpaces(a) && !hasSpaces(b)) {
		last, _ := utf8.DecodeLastRuneInString(a)
		first, _ := utf8.DecodeRuneInString(b)
		if isASCIIWordRune(last) && isASCIIWordRune(first) {
			return a + " " + b
		}
		return a + b
	}
	return a + " " + b
}

func hasSpaces(s string) bool {
	return strings.ContainsRune(s, ' ')
}

func isASCIIWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}
