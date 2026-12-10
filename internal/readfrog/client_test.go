package readfrog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestExtractSessionToken(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain token", "tok_abc.123", "tok_abc.123"},
		{"bearer prefix", "Bearer tok_abc.123", "tok_abc.123"},
		{"cookie header", "other=1; better-auth.session_token=tok_xyz%2B99; Path=/", "tok_xyz+99"},
		{"secure cookie", "__Secure-better-auth.session_token=sec_val; HttpOnly", "sec_val"},
		{"empty", "   ", ""},
	}
	for _, tc := range cases {
		if got := ExtractSessionToken(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCanonicalURLs(t *testing.T) {
	if got := CanonicalYouTubeURL("dQw4w9WgXcQ"); got != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
		t.Fatalf("youtube url = %q", got)
	}
	if got := CanonicalBilibiliURL("BV1xx411c7mD", 1); got != "https://www.bilibili.com/video/BV1xx411c7mD/" {
		t.Fatalf("bilibili p1 url = %q", got)
	}
	if got := CanonicalBilibiliURL("BV1xx411c7mD", 3); got != "https://www.bilibili.com/video/BV1xx411c7mD/?p=3" {
		t.Fatalf("bilibili p3 url = %q", got)
	}
}

func TestSubtitleConfigAndHelpers(t *testing.T) {
	def := DefaultSubtitleConfig()
	if def.TargetLang != "zh-CN" || def.BatchMaxItems != 4 || def.BatchMaxChars != 1000 {
		t.Fatalf("unexpected defaults: %+v", def)
	}
	if def.Style.DisplayMode != DisplayBilingual || def.Style.TranslationPosition != PosBelow {
		t.Fatalf("unexpected default style: %+v", def.Style)
	}
	if def.Style.BgOpacity != 75 || def.Style.BottomPercent != 10 {
		t.Fatalf("unexpected default opacity/bottom: %+v", def.Style)
	}
	if def.Style.Main.FontFamily != "system" || def.Style.Main.FontScale != 100 || def.Style.Main.FontWeight != 400 || def.Style.Main.Color != "#FFFFFF" {
		t.Fatalf("unexpected default main style: %+v", def.Style.Main)
	}

	// Zero struct should receive full defaults.
	zeroNorm := (SubtitleConfig{}).Normalized()
	if zeroNorm != def {
		t.Fatalf("zero Normalized() = %+v, want %+v", zeroNorm, def)
	}

	// Out-of-range values clamp properly, and explicit 0 BgOpacity on initialized style is kept.
	custom := SubtitleConfig{
		TargetLang: " ja ",
		Style: SubtitleStyle{
			DisplayMode:         DisplayTranslationOnly,
			TranslationPosition: PosAbove,
			BgOpacity:           0,
			BottomPercent:       99,
			Main: TextStyle{
				FontFamily: "  LXGW WenKai  ",
				FontScale:  10,
				FontWeight: 999,
				Color:      "00ffaa",
			},
			Translation: TextStyle{
				FontFamily: "Roboto",
				FontScale:  200,
				FontWeight: 100,
				Color:      "invalid",
			},
		},
	}.Normalized()
	if custom.TargetLang != "ja" || custom.Style.DisplayMode != DisplayTranslationOnly || custom.Style.TranslationPosition != PosAbove {
		t.Fatalf("unexpected normalized style: %+v", custom)
	}
	if custom.Style.BgOpacity != 0 || custom.Style.BottomPercent != 40 {
		t.Fatalf("unexpected clamped BgOpacity/BottomPercent: %d / %d", custom.Style.BgOpacity, custom.Style.BottomPercent)
	}
	if custom.Style.Main.FontFamily != "LXGW WenKai" || custom.Style.Main.FontScale != 30 || custom.Style.Main.FontWeight != 700 || custom.Style.Main.Color != "#00FFAA" {
		t.Fatalf("unexpected clamped main style: %+v", custom.Style.Main)
	}
	if custom.Style.Translation.FontFamily != "roboto" || custom.Style.Translation.FontScale != 150 || custom.Style.Translation.FontWeight != 300 || custom.Style.Translation.Color != "#FFFFFF" {
		t.Fatalf("unexpected clamped translation style: %+v", custom.Style.Translation)
	}
	if got := normalizeFontFamily(" \t "); got != "system" {
		t.Fatalf("normalizeFontFamily(blank) = %q, want system", got)
	}

	if r, g, b, ok := ParseHexColor("#abc"); !ok || r != 0xaa || g != 0xbb || b != 0xcc {
		t.Fatalf("ParseHexColor(#abc) = %d,%d,%d,%v", r, g, b, ok)
	}
	if _, _, _, ok := ParseHexColor("#12345"); ok {
		t.Fatal("expected invalid hex color")
	}

	for _, effort := range ValidThinkingEfforts {
		if ThinkingLabel(effort) == "" {
			t.Fatalf("empty ThinkingLabel for %q", effort)
		}
	}
}

func TestSessionAndHostedStatusWithReasoning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer secret-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case AuthBasePath + "/get-session":
			_, _ = w.Write([]byte(`{"session":{"expiresAt":"2026-12-31T00:00:00Z"},"user":{"id":"u1","name":"Frog","email":"frog@example.com"}}`))
		case ORPCPrefix + "/hostedAi/status":
			if r.Header.Get("x-orpc-source") != "extension" {
				http.Error(w, "missing source", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"json":{"featureStatus":{"videoSubtitles":{"normal":{"accessAllowed":true,"available":true},"advance":{"accessAllowed":false,"available":false,"unavailableReason":"ultra_required","upgradeTo":"ultra"}}},"models":[{"id":"gpt-6-luna","name":"GPT-6 Luna","vendor":"openai","tier":"normal","reasoning":{"levels":["none","low","medium","high","xhigh"],"default":"none"},"available":true}],"creditPools":[{"periodKind":"weekly","usedPercent":25,"features":["videoSubtitles"]}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "secret-tok", srv.Client())
	info, err := c.GetSession(context.Background())
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if info.Email != "frog@example.com" || info.DisplayName() != "Frog" {
		t.Fatalf("unexpected account info: %+v", info)
	}

	st, err := c.HostedStatus(context.Background())
	if err != nil {
		t.Fatalf("HostedStatus: %v", err)
	}
	if !st.VideoSubtitles.Normal.Available || len(st.Models) != 1 || st.Models[0].ID != "gpt-6-luna" {
		t.Fatalf("unexpected hosted status: %+v", st)
	}
	if st.Models[0].Reasoning == nil || st.Models[0].Reasoning.Default != "none" || len(st.Models[0].Reasoning.Levels) != 5 {
		t.Fatalf("unexpected model reasoning capability: %+v", st.Models[0].Reasoning)
	}
	if len(st.Pools) != 1 || st.Pools[0].UsedPercent != 25 {
		t.Fatalf("unexpected pools: %+v", st.Pools)
	}
}

func TestStreamVideoSubtitleTextWithOptsAndReasoning(t *testing.T) {
	var seen []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != ORPCPrefix+"/hostedAi/videoSubtitles/streamText" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			JSON map[string]any `json:"json"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		seen = append(seen, body.JSON)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"reasoning-start\"}}\n\n")
		fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"reasoning-delta\",\"text\":\"thinking...\"}}\n\n")
		fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"reasoning-end\"}}\n\n")
		fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"text-delta\",\"text\":\"ok\"}}\n\n")
		fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"finish\"}}\n\n")
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok", srv.Client())
	out, err := c.StreamVideoSubtitleTextWithOpts(context.Background(), StreamOptions{
		Model:        "gpt-6-luna",
		ModelTier:    "normal",
		Reasoning:    "high",
		Instructions: []string{"instr-1", "instr-2"},
	}, "hello")
	if err != nil || out != "ok" {
		t.Fatalf("StreamVideoSubtitleTextWithOpts = %q, %v", out, err)
	}
	if seen[0]["reasoning"] != "high" || seen[0]["modelTier"] != "normal" || seen[0]["model"] != "gpt-6-luna" {
		t.Fatalf("unexpected payload: %+v", seen[0])
	}
	if _, ok := seen[0]["requestId"].(string); !ok {
		t.Fatalf("missing requestId: %+v", seen[0])
	}
	if instrs, ok := seen[0]["instructions"].([]any); !ok || len(instrs) != 2 {
		t.Fatalf("expected 2-part instructions array, got %#v", seen[0]["instructions"])
	}

	// "default" or "" must omit reasoning from payload.
	_, err = c.StreamVideoSubtitleTextWithOpts(context.Background(), StreamOptions{
		Model:        "gpt-6-luna",
		Reasoning:    "default",
		Instructions: []string{"instr-1"},
	}, "hello")
	if err != nil {
		t.Fatalf("StreamVideoSubtitleTextWithOpts default: %v", err)
	}
	if _, exists := seen[1]["reasoning"]; exists {
		t.Fatalf("expected reasoning omitted for 'default', got %+v", seen[1])
	}
}

func TestTranslateLinesSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != ORPCPrefix+"/hostedAi/videoSubtitles/streamText" {
			http.NotFound(w, r)
			return
		}
		var reqBody struct {
			JSON struct {
				Model        string   `json:"model"`
				Instructions []string `json:"instructions"`
				Prompt       string   `json:"prompt"`
			} `json:"json"`
		}
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if reqBody.JSON.Model != "gpt-6-luna" {
			t.Fatalf("model = %q, want gpt-6-luna", reqBody.JSON.Model)
		}
		if len(reqBody.JSON.Instructions) != 2 ||
			!strings.Contains(reqBody.JSON.Instructions[0], "Simplified Chinese") ||
			!strings.Contains(reqBody.JSON.Instructions[0], "## Multi-segment Translation Rules") ||
			!strings.Contains(reqBody.JSON.Instructions[1], "Video title: No title available") {
			t.Fatalf("unexpected instructions: %#v", reqBody.JSON.Instructions)
		}
		if !strings.Contains(reqBody.JSON.Prompt, "[1]\nHello\n[2]\nWorld") {
			t.Fatalf("unexpected numbered prompt: %q", reqBody.JSON.Prompt)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"text-delta\",\"text\":\"[1]\\n你好\\n\"}}\n\n")
		fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"text-delta\",\"text\":\"[2]\\n世界\"}}\n\n")
		fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"finish\"}}\n\n")
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok", srv.Client())
	got, err := c.TranslateLines(context.Background(), "zh-CN", "gpt-6-luna", nil, []string{"Hello", "World"})
	if err != nil {
		t.Fatalf("TranslateLines: %v", err)
	}
	if len(got) != 2 || got[0] != "你好" || got[1] != "世界" {
		t.Fatalf("got = %#v", got)
	}
}

func TestParseNumberedBatchRetryAndSingleFallback(t *testing.T) {
	// Unit tests for ParseNumberedBatchResult variants.
	parsed, err := ParseNumberedBatchResult("<think>hmm</think>\n[1]\n第一行\n第二行\n%%\n[2]\n第三行", 2)
	if err != nil || len(parsed) != 2 || parsed[0] != "第一行\n第二行" || parsed[1] != "第三行" {
		t.Fatalf("ParseNumberedBatchResult multiline = %#v, %v", parsed, err)
	}
	parsedInline, err := ParseNumberedBatchResult("[1] Alpha\n[2] Beta", 2)
	if err != nil || len(parsedInline) != 2 || parsedInline[0] != "Alpha" || parsedInline[1] != "Beta" {
		t.Fatalf("ParseNumberedBatchResult inline = %#v, %v", parsedInline, err)
	}
	if _, err := ParseNumberedBatchResult("[1]\nOnly one", 2); err == nil {
		t.Fatal("expected mismatch error")
	}

	var batchAttempts, singleAttempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			JSON struct {
				Instructions []string `json:"instructions"`
				Prompt       string   `json:"prompt"`
			} `json:"json"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		if len(body.JSON.Instructions) > 0 && strings.Contains(body.JSON.Instructions[0], "## Multi-segment Translation Rules") {
			batchAttempts.Add(1)
			// Return malformed count every time to force retries -> single-line fallback.
			fmt.Fprint(w, "data: {\"json\":{\"type\":\"text-delta\",\"text\":\"[1]\\nmerged\"}}\n\n")
		} else {
			n := singleAttempts.Add(1)
			fmt.Fprintf(w, "data: {\"json\":{\"type\":\"text-delta\",\"text\":\"line-%d\"}}\n\n", n)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok", srv.Client())
	got, err := c.TranslateVideoSubtitles(
		context.Background(),
		"zh-CN",
		StreamOptions{Model: "gpt-6-luna"},
		VideoContext{},
		[]string{"One", "Two"},
		DefaultSubtitleConfig(),
		nil,
	)
	if err != nil {
		t.Fatalf("TranslateVideoSubtitles fallback: %v", err)
	}
	if batchAttempts.Load() != maxBatchAttempts || singleAttempts.Load() != 2 {
		t.Fatalf("expected %d batch attempts + 2 single fallbacks, got %d / %d", maxBatchAttempts, batchAttempts.Load(), singleAttempts.Load())
	}
	if !slices.Equal(got, []string{"line-1", "line-2"}) {
		t.Fatalf("unexpected fallback output: %#v", got)
	}
}

func TestContextAwareSummaryAndIncrementalBatches(t *testing.T) {
	var summaryCalls, translateCalls atomic.Int32
	var seenMeta []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			JSON struct {
				Instructions []string `json:"instructions"`
				Prompt       string   `json:"prompt"`
			} `json:"json"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		if len(body.JSON.Instructions) == 1 && body.JSON.Instructions[0] == ArticleSummarySystemPrompt {
			summaryCalls.Add(1)
			fmt.Fprint(w, "data: {\"json\":{\"type\":\"text-delta\",\"text\":\"This talk explains Go concurrency.\"}}\n\n")
			return
		}
		call := translateCalls.Add(1)
		if len(body.JSON.Instructions) >= 2 {
			seenMeta = append(seenMeta, body.JSON.Instructions[1])
		}
		if call == 1 {
			fmt.Fprint(w, "data: {\"json\":{\"type\":\"text-delta\",\"text\":\"[1]\\n第一句\\n[2]\\n第二句\"}}\n\n")
		} else {
			fmt.Fprint(w, "data: {\"json\":{\"type\":\"text-delta\",\"text\":\"第三句\"}}\n\n")
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok", srv.Client())
	cfg := DefaultSubtitleConfig()
	cfg.ContextAware = true
	cfg.BatchMaxItems = 2
	cfg.BatchMaxChars = 1000

	type batchRecord struct {
		start, end int
		lines      []string
	}
	var batches []batchRecord
	got, err := c.TranslateVideoSubtitles(
		context.Background(),
		"zh-CN",
		StreamOptions{Model: "gpt-6-luna"},
		VideoContext{Title: "Go Talk", Lang: "en"},
		[]string{"First line", "Second line", "Third line"},
		cfg,
		func(startIdx, endIdx int, translated []string) {
			batches = append(batches, batchRecord{startIdx, endIdx, translated})
		},
	)
	if err != nil {
		t.Fatalf("TranslateVideoSubtitles: %v", err)
	}
	if summaryCalls.Load() != 1 || translateCalls.Load() != 2 {
		t.Fatalf("unexpected call counts: summary=%d translate=%d", summaryCalls.Load(), translateCalls.Load())
	}
	if len(batches) != 2 || batches[0].start != 0 || batches[0].end != 2 || batches[1].start != 2 || batches[1].end != 3 {
		t.Fatalf("unexpected incremental callbacks: %+v", batches)
	}
	if !slices.Equal(got, []string{"第一句", "第二句", "第三句"}) {
		t.Fatalf("unexpected translations: %#v", got)
	}
	for _, meta := range seenMeta {
		if !strings.Contains(meta, "Video title: Go Talk") || !strings.Contains(meta, "Video summary: This talk explains Go concurrency.") {
			t.Fatalf("metadata instruction missing generated summary: %q", meta)
		}
	}

	// Summary failure degrades gracefully and falls back to Description.
	failSumSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			JSON struct {
				Instructions []string `json:"instructions"`
			} `json:"json"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.JSON.Instructions) == 1 && body.JSON.Instructions[0] == ArticleSummarySystemPrompt {
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}
		if len(body.JSON.Instructions) < 2 || !strings.Contains(body.JSON.Instructions[1], "Video summary: Fallback desc") {
			t.Fatalf("expected fallback description in metadata, got %#v", body.JSON.Instructions)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"json\":{\"type\":\"text-delta\",\"text\":\"翻译结果\"}}\n\n")
	}))
	defer failSumSrv.Close()

	c2 := NewClient(failSumSrv.URL, "tok", failSumSrv.Client())
	got2, err := c2.TranslateVideoSubtitles(
		context.Background(),
		"zh-CN",
		StreamOptions{Model: "gpt-6-luna"},
		VideoContext{Title: "Demo", Description: "Fallback desc"},
		[]string{"Hello"},
		cfg,
		nil,
	)
	if err != nil || !slices.Equal(got2, []string{"翻译结果"}) {
		t.Fatalf("graceful summary failure = %#v, %v", got2, err)
	}
}

func TestOptimizeSubtitlesDeterministicRules(t *testing.T) {
	// 1. Read Frog Japanese brief-cue critical example:
	//    Over-long cue (33 chars), 21s gap, 200ms brief cue "2", 0ms gap, 33-char cue.
	jaCues := []RawCue{
		{StartMs: 332039, EndMs: 335039, Text: "前回の発行よりなんなら余裕悪くね?どう?今回ちょっとイン価がレベル"},
		{StartMs: 356720, EndMs: 356920, Text: "2"},
		{StartMs: 356920, EndMs: 359919, Text: "やからね。もしかしたらその価ダメージがめちゃめちゃ強いかもしらん。"},
	}
	optJa := OptimizeSubtitles(jaCues, "ja")
	if len(optJa) != 2 {
		t.Fatalf("expected 2 optimized Japanese cues, got %d: %+v", len(optJa), optJa)
	}
	if optJa[0].StartMs != 332039 || optJa[0].EndMs != 335039 {
		t.Fatalf("unexpected cue 0 timestamps: %+v", optJa[0])
	}
	if optJa[1].StartMs != 356720 || optJa[1].EndMs != 359919 || !strings.HasPrefix(optJa[1].Text, "2やからね") {
		t.Fatalf("expected brief '2' merged into cue 2, got %+v", optJa[1])
	}

	// 2. Silence gap > 1000ms never merges even for brief cues.
	isolated := []RawCue{
		{StartMs: 0, EndMs: 2000, Text: "First sentence."},
		{StartMs: 4000, EndMs: 4400, Text: "Hi"},
		{StartMs: 6000, EndMs: 8000, Text: "Second sentence."},
	}
	optIso := OptimizeSubtitles(isolated, "en")
	if len(optIso) != 3 {
		t.Fatalf("expected isolated brief cue to stay separate across >1000ms gaps, got %+v", optIso)
	}

	// 3. Word-level English fragments merge up to MAX_WORDS=15.
	var words []RawCue
	for i := 0; i < 18; i++ {
		words = append(words, RawCue{
			StartMs: int64(i * 400),
			EndMs:   int64((i + 1) * 400),
			Text:    fmt.Sprintf("w%d", i+1),
		})
	}
	optWords := OptimizeSubtitles(words, "en")
	if len(optWords) != 2 || len(strings.Fields(optWords[0].Text)) != 15 || len(strings.Fields(optWords[1].Text)) != 3 {
		t.Fatalf("expected 15 + 3 words, got %+v", optWords)
	}
}

func TestSegmentCuesVTTParsingRecursiveSplitAndFallback(t *testing.T) {
	var segCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != ORPCPrefix+"/hostedAi/videoSubtitles/streamSegmentation" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			JSON struct {
				Instructions []string `json:"instructions"`
				Prompt       string   `json:"prompt"`
				Reasoning    string   `json:"reasoning"`
			} `json:"json"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if len(body.JSON.Instructions) != 1 || body.JSON.Instructions[0] != DefaultSubtitlesSegmentationSystemPrompt {
			t.Fatalf("unexpected segmentation system prompt")
		}
		if body.JSON.Reasoning != "low" {
			t.Fatalf("expected reasoning=low, got %q", body.JSON.Reasoning)
		}
		segCalls.Add(1)

		rawJSON := strings.TrimPrefix(body.JSON.Prompt, "Re-segment these subtitles:\n\n")
		var chunk []RawCue
		if err := json.Unmarshal([]byte(rawJSON), &chunk); err != nil {
			t.Fatalf("unmarshal chunk: %v", err)
		}
		first := chunk[0]
		last := chunk[len(chunk)-1]
		vtt := fmt.Sprintf("<think>reasoning</think>\n```vtt\nWEBVTT\n\n%d --> %d\nSegment %d.\n```", first.StartMs, last.EndMs, len(chunk))
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"json\":{\"type\":\"text-delta\",\"text\":%q}}\n\n", vtt)
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok", srv.Client())
	// Create enough cues to exceed 28,000 JSON chars so recursive splitting runs.
	var bigCues []RawCue
	for i := 0; i < 650; i++ {
		bigCues = append(bigCues, RawCue{
			StartMs: int64(i * 1500),
			EndMs:   int64(i*1500 + 1200),
			Text:    fmt.Sprintf("fragment number %04d with enough padding text", i),
		})
	}
	var statuses []string
	out, err := c.SegmentCues(context.Background(), StreamOptions{Model: "gpt-6-luna", Reasoning: "low"}, "en", bigCues, func(s string) {
		statuses = append(statuses, s)
	})
	if err != nil {
		t.Fatalf("SegmentCues: %v", err)
	}
	if segCalls.Load() < 2 {
		t.Fatalf("expected recursive split (>=2 calls), got %d", segCalls.Load())
	}
	if len(out) < 2 || len(statuses) == 0 {
		t.Fatalf("unexpected SegmentCues output=%d statuses=%v", len(out), statuses)
	}

	// On AI segmentation error, SegmentCues falls back cleanly to OptimizeSubtitles.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream down", http.StatusServiceUnavailable)
	}))
	defer errSrv.Close()
	cErr := NewClient(errSrv.URL, "tok", errSrv.Client())
	fb, err := cErr.SegmentCues(context.Background(), StreamOptions{Model: "gpt-6-luna"}, "en", []RawCue{
		{StartMs: 0, EndMs: 500, Text: "Hello"},
		{StartMs: 500, EndMs: 1200, Text: "world"},
	}, nil)
	if err != nil {
		t.Fatalf("expected graceful fallback, got err: %v", err)
	}
	if len(fb) != 1 || fb[0].Text != "Hello world" || fb[0].StartMs != 0 || fb[0].EndMs != 1200 {
		t.Fatalf("unexpected fallback result: %+v", fb)
	}
}

func TestStreamErrorMapping(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"json":{"code":"HOSTED_AI_QUOTA_EXHAUSTED","message":"quota exhausted"}}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok", srv.Client())
	_, err := c.TranslateLines(context.Background(), "zh-CN", "", nil, []string{"Hi"})
	if !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("err = %v, want ErrQuotaExhausted", err)
	}
}

func TestRequestVideoSubtitlesPollingAndCancel(t *testing.T) {
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case ORPCPrefix + "/videoTranscript/create":
			_, _ = w.Write([]byte(`{"json":{"id":"job-1","status":"pending","detectedLanguage":null}}`))
		case ORPCPrefix + "/videoTranscript/get":
			n := polls.Add(1)
			status := "processing"
			if n >= 2 {
				status = "completed"
			}
			_, _ = fmt.Fprintf(w, `{"json":{"id":"job-1","status":%q,"detectedLanguage":"en"}}`, status)
		case ORPCPrefix + "/videoTranscript/getSubtitles":
			_, _ = w.Write([]byte(`{"json":{"id":"job-1","detectedLanguage":"en","segments":[{"start":0.5,"end":2.5,"text":"Hello there"}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok", srv.Client())
	var states []string
	subs, err := c.RequestVideoSubtitles(context.Background(), CanonicalYouTubeURL("abc"), 30, "", func(s string) {
		states = append(states, s)
	})
	if err != nil {
		t.Fatalf("RequestVideoSubtitles: %v", err)
	}
	if len(subs.Segments) != 1 || subs.Segments[0].Text != "Hello there" || len(states) < 2 {
		t.Fatalf("unexpected subs/states: %+v / %v", subs, states)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.RequestVideoSubtitles(ctx, CanonicalYouTubeURL("abc"), 30, "", nil); err == nil {
		t.Fatal("expected canceled error")
	}
}

func TestSessionStore(t *testing.T) {
	dir := t.TempDir()
	in := SessionData{
		SessionToken:   "better-auth.session_token=tok_store_1",
		Email:          "u@example.com",
		Name:           "User",
		SelectedModel:  "gpt-6-luna",
		ModelTier:      "normal",
		ModelReasoning: map[string]string{"gpt-6-luna": "HIGH"},
	}
	if err := SaveSession(dir, in); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	got, err := LoadSession(dir)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if got.SessionToken != "tok_store_1" || got.SelectedModel != "gpt-6-luna" || got.Email != "u@example.com" ||
		got.ModelTier != "normal" || got.ModelReasoning["gpt-6-luna"] != "high" {
		t.Fatalf("unexpected loaded session: %+v", got)
	}
	if err := ClearSession(dir); err != nil {
		t.Fatalf("ClearSession: %v", err)
	}
	empty, err := LoadSession(dir)
	if err != nil || !strings.EqualFold(empty.SessionToken, "") {
		t.Fatalf("expected empty after clear: %+v, %v", empty, err)
	}
}

func TestCreditPoolsAndTranscriptUsagePools(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case ORPCPrefix + "/hostedAi/status":
			_, _ = w.Write([]byte(`{
				"json": {
					"featureStatus": {"videoSubtitles": {"normal": {"available": true}, "advance": {"available": true}}},
					"creditPools": [
						{"periodKind":"weekly","usedPercent":13,"resetAt":"2026-12-12T00:57:00+08:00","features":["pageTranslation","videoSubtitles","chat"]},
						{"periodKind":"once","usedPercent":0,"expiresAt":"2027-01-02T00:00:00+08:00","features":["pageTranslation","videoSubtitles"]}
					]
				}
			}`))
		case ORPCPrefix + "/videoTranscript/getUsage":
			_, _ = w.Write([]byte(`{
				"json": {
					"usedMinutes": 64,
					"limitMinutes": 300,
					"remainingMinutes": 236,
					"plan": "pro",
					"pools": [
						{"id":"subscription","usedMinutes":64,"limitMinutes":300,"remainingMinutes":236,"resetAt":"2026-12-28T00:00:00+08:00"},
						{"id":"launchBonus","usedMinutes":0,"limitMinutes":60,"remainingMinutes":60,"expiresAt":"2027-01-05T00:00:00+08:00"}
					]
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cl := NewClient(srv.URL, "tok", srv.Client())
	st, err := cl.HostedStatus(context.Background())
	if err != nil {
		t.Fatalf("HostedStatus: %v", err)
	}
	if len(st.Pools) != 2 || st.Pools[0].PeriodKind != "weekly" || st.Pools[0].UsedPercent != 13 || len(st.Pools[0].Features) != 3 || st.Pools[1].PeriodKind != "once" {
		t.Fatalf("unexpected credit pools: %+v", st.Pools)
	}
	usage, err := cl.VideoTranscriptUsage(context.Background())
	if err != nil {
		t.Fatalf("VideoTranscriptUsage: %v", err)
	}
	pools := usage.EffectivePools()
	if usage.Plan != "pro" || len(pools) != 2 || pools[0].RemainingMinutes != 236 || pools[0].LimitMinutes != 300 || pools[1].ID != "launchBonus" {
		t.Fatalf("unexpected usage pools: %+v / %+v", usage, pools)
	}

	legacy := &TranscriptUsage{UsedMinutes: 12, LimitMinutes: 100, RemainingMinutes: 88, Plan: "pro"}
	lp := legacy.EffectivePools()
	if len(lp) != 1 || lp[0].ID != "subscription" || lp[0].RemainingMinutes != 88 {
		t.Fatalf("unexpected legacy EffectivePools: %+v", lp)
	}
}
