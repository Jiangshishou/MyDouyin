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
	"sync"
	"sync/atomic"
	"testing"
	"time"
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
	if !zeroNorm.Equal(def) {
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
			singleAttempts.Add(1)
			reply := "line-other"
			if strings.Contains(body.JSON.Prompt, "One") {
				reply = "译文-One"
			} else if strings.Contains(body.JSON.Prompt, "Two") {
				reply = "译文-Two"
			}
			fmt.Fprintf(w, "data: {\"json\":{\"type\":\"text-delta\",\"text\":%q}}\n\n", reply)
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
	if !slices.Equal(got, []string{"译文-One", "译文-Two"}) {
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

func TestGlossaryNoiseFilterAndSRT(t *testing.T) {
	// 1. Glossary word boundary & KEEP ORIGINAL & empty match.
	terms := []GlossaryTerm{
		{Source: "AI", Target: "人工智能"},
		{Source: "Read Frog", KeepOriginal: true},
		{Source: "量子纠缠", Target: "Quantum Entanglement"},
	}
	if got := MatchGlossaryTerms("WAIT a second, no match here.", terms); len(got) != 0 {
		t.Fatalf("expected no match for AI inside WAIT, got %+v", got)
	}
	if block := RenderGlossaryPromptBlock(nil); block != "" {
		t.Fatalf("expected empty block when no terms matched, got %q", block)
	}
	matched := MatchGlossaryTerms("Use Read Frog and AI for 量子纠缠.", terms)
	if len(matched) != 3 {
		t.Fatalf("expected 3 matched terms, got %+v", matched)
	}
	block := RenderGlossaryPromptBlock(matched)
	if !strings.Contains(block, "AI => 人工智能") ||
		!strings.Contains(block, "Read Frog => "+GlossaryKeepMarker) ||
		strings.Contains(block, "### Input:") {
		t.Fatalf("unexpected glossary block: %q", block)
	}

	// 2. Subtitle noise filter.
	rawCues := []RawCue{
		{StartMs: 0, EndMs: 1000, Text: "[Music]"},
		{StartMs: 1000, EndMs: 2000, Text: "♪ 🎵 ♪"},
		{StartMs: 2000, EndMs: 3500, Text: "[Speaker 1] Hello (Laughs) world"},
		{StartMs: 3500, EndMs: 5000, Text: "♪ Sing along ♪"},
	}
	cleaned := FilterNoiseCues(rawCues)
	if len(cleaned) != 2 || cleaned[0].Text != "Hello world" || cleaned[1].Text != "♪ Sing along ♪" {
		t.Fatalf("unexpected noise filtered cues: %+v", cleaned)
	}

	// 3. SRT builder & filename sanitization.
	srtCues := []SRTCue{
		{Start: 500 * time.Millisecond, End: 2500 * time.Millisecond, Text: "Hello", Translated: "你好"},
		{Start: 3 * time.Second, End: 5 * time.Second, Text: "World", Translated: "世界"},
	}
	biSRT := BuildSRT(srtCues, true, true)
	if !strings.Contains(biSRT, "00:00:00,500 --> 00:00:02,500\n你好\nHello") {
		t.Fatalf("unexpected bilingual SRT: %q", biSRT)
	}
	trSRT := BuildSRT(srtCues, false, false)
	if strings.Contains(trSRT, "Hello") || !strings.Contains(trSRT, "你好") {
		t.Fatalf("unexpected translation-only SRT: %q", trSRT)
	}
	if fn := SanitizeSRTFilename("Test: Video/Name?", "vid1", "zh-CN"); strings.ContainsAny(fn, ":/?") || !strings.HasSuffix(fn, ".srt") {
		t.Fatalf("unsafe filename: %q", fn)
	}
}

func TestBuildSRTWithMode(t *testing.T) {
	cues := []SRTCue{
		{Start: 500 * time.Millisecond, End: 2500 * time.Millisecond, Text: "Hello", Translated: "你好"},
		{Start: 3 * time.Second, End: 5 * time.Second, Text: "Untranslated line", Translated: ""},
		{Start: 5 * time.Second, End: 6 * time.Second, Text: "SameText", Translated: "SameText"},
		{Start: 6 * time.Second, End: 7 * time.Second, Text: "   ", Translated: "  "},
	}

	// 1. Original-only mode: ignores translations completely.
	orig := BuildSRTWithMode(cues, SRTModeOriginal, false)
	wantOrig := "1\n00:00:00,500 --> 00:00:02,500\nHello\n\n2\n00:00:03,000 --> 00:00:05,000\nUntranslated line\n\n3\n00:00:05,000 --> 00:00:06,000\nSameText\n"
	if orig != wantOrig {
		t.Fatalf("SRTModeOriginal mismatch:\ngot:\n%q\nwant:\n%q", orig, wantOrig)
	}

	// 2. Translated-only mode: prefers translation, falls back to original when empty.
	tr := BuildSRTWithMode(cues, SRTModeTranslated, false)
	wantTr := "1\n00:00:00,500 --> 00:00:02,500\n你好\n\n2\n00:00:03,000 --> 00:00:05,000\nUntranslated line\n\n3\n00:00:05,000 --> 00:00:06,000\nSameText\n"
	if tr != wantTr {
		t.Fatalf("SRTModeTranslated mismatch:\ngot:\n%q\nwant:\n%q", tr, wantTr)
	}

	// 3. Bilingual mode with translationAbove=false (original above translation), deduplicates identical/empty.
	biBelow := BuildSRTWithMode(cues, SRTModeBilingual, false)
	wantBiBelow := "1\n00:00:00,500 --> 00:00:02,500\nHello\n你好\n\n2\n00:00:03,000 --> 00:00:05,000\nUntranslated line\n\n3\n00:00:05,000 --> 00:00:06,000\nSameText\n"
	if biBelow != wantBiBelow {
		t.Fatalf("SRTModeBilingual (below) mismatch:\ngot:\n%q\nwant:\n%q", biBelow, wantBiBelow)
	}

	// 4. Bilingual mode with translationAbove=true (translation above original).
	biAbove := BuildSRTWithMode(cues, SRTModeBilingual, true)
	wantBiAbove := "1\n00:00:00,500 --> 00:00:02,500\n你好\nHello\n\n2\n00:00:03,000 --> 00:00:05,000\nUntranslated line\n\n3\n00:00:05,000 --> 00:00:06,000\nSameText\n"
	if biAbove != wantBiAbove {
		t.Fatalf("SRTModeBilingual (above) mismatch:\ngot:\n%q\nwant:\n%q", biAbove, wantBiAbove)
	}
}

func TestCustomProviderTransportsStoreAndPrompts(t *testing.T) {
	var openAIAuth, anthropicKey, googleKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/chat/completions":
			openAIAuth = r.Header.Get("Authorization")
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			msgs := body["messages"].([]any)
			sys := msgs[0].(map[string]any)["content"].(string)
			user := msgs[1].(map[string]any)["content"].(string)
			if strings.Contains(user, "OK") && !strings.Contains(user, "[1]") {
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}]}`))
				return
			}
			if !strings.Contains(sys, "Translation as Rewriting") || !strings.Contains(user, "Read Frog => KEEP ORIGINAL") {
				http.Error(w, "missing precision-rewrite or glossary", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"<think>check</think>[1]\n用 Read Frog 真棒。\n[2]\n第二句。"}}]}`))
		case r.URL.Path == "/v1/messages":
			anthropicKey = r.Header.Get("x-api-key")
			_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"Anthropic 摘要文本"}]}`))
		case strings.HasPrefix(r.URL.Path, "/v1beta/models/") && strings.HasSuffix(r.URL.Path, ":generateContent"):
			googleKey = r.Header.Get("x-goog-api-key")
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"thought":true,"text":"hidden"},{"text":"# Leading Heading\n\nFirst paragraph.\n\nSecond paragraph."}]}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	saved := []CustomProvider{
		{ID: "p-oai", Name: "MyOpenAI", Protocol: ProtocolOpenAICompat, BaseURL: srv.URL + "/v1", APIKey: "sk-oai", Model: "gpt-4o-mini", Reasoning: "medium"},
		{ID: "p-ant", Name: "MyClaude", Protocol: ProtocolAnthropic, BaseURL: srv.URL, APIKey: "sk-ant", Model: "claude-sonnet-4-5", Reasoning: "low"},
		{ID: "p-gem", Name: "MyGemini", Protocol: ProtocolGoogle, BaseURL: srv.URL, APIKey: "sk-gem", Model: "gemini-2.5-flash", Reasoning: "low"},
	}
	if err := SaveProviders(dir, saved); err != nil {
		t.Fatalf("SaveProviders: %v", err)
	}
	loaded, err := LoadProviders(dir)
	if err != nil || len(loaded) != 3 || loaded[0].APIKey != "sk-oai" {
		t.Fatalf("LoadProviders = %+v, %v", loaded, err)
	}

	// OpenAI-compatible + precision-rewrite + glossary
	oaiClient := NewCustomClient(loaded[0], srv.Client())
	if ping, err := oaiClient.TestCustomProvider(context.Background(), loaded[0]); err != nil || !strings.Contains(ping, "OK") {
		t.Fatalf("TestCustomProvider failed: %q, %v", ping, err)
	}
	cfg := DefaultSubtitleConfig()
	cfg.PromptPreset = PromptPrecisionRewrite
	cfg.GlossaryEnabled = true
	cfg.Glossary = []GlossaryTerm{{Source: "Read Frog", KeepOriginal: true}}
	tr, err := oaiClient.TranslateVideoSubtitles(context.Background(), "zh-CN", StreamOptions{Model: loaded[0].Model, Reasoning: "medium"}, VideoContext{Title: "Demo"}, []string{"Use Read Frog now.", "Second line."}, cfg, nil)
	if err != nil || openAIAuth != "Bearer sk-oai" || len(tr) != 2 || tr[0] != "用 Read Frog 真棒。" || tr[1] != "第二句。" {
		t.Fatalf("OpenAI custom translation failed: auth=%q tr=%v err=%v", openAIAuth, tr, err)
	}

	// Anthropic transport
	antClient := NewCustomClient(loaded[1], srv.Client())
	sum, err := antClient.GenerateVideoSummary(context.Background(), StreamOptions{Model: loaded[1].Model, Reasoning: "low"}, VideoContext{Title: "T"}, []RawCue{{Text: "Hello"}})
	if err != nil || anthropicKey != "sk-ant" || sum != "Anthropic 摘要文本" {
		t.Fatalf("Anthropic custom call failed: key=%q sum=%q err=%v", anthropicKey, sum, err)
	}

	// Google Gemini transport + GenerateFullVideoSummary + StripLeadingHeading
	gemClient := NewCustomClient(loaded[2], srv.Client())
	fullSum, err := gemClient.GenerateFullVideoSummary(context.Background(), StreamOptions{Model: loaded[2].Model, Reasoning: "low"}, "zh-CN", []RawCue{{Text: "Topic 1"}, {Text: "Topic 2"}})
	if err != nil || googleKey != "sk-gem" || strings.HasPrefix(fullSum, "#") || !strings.Contains(fullSum, "First paragraph.") {
		t.Fatalf("Gemini full summary failed: key=%q fullSum=%q err=%v", googleKey, fullSum, err)
	}
}

func TestLookAheadSchedulerAndDiskCache(t *testing.T) {
	if got := EffectiveLookAheadMs(60_000, 2.0); got != 120_000 {
		t.Fatalf("EffectiveLookAheadMs(60s, 2x) = %d", got)
	}
	if got := EffectiveLookAheadMs(60_000, 10.0); got != 240_000 {
		t.Fatalf("EffectiveLookAheadMs clamped = %d", got)
	}

	var mu sync.Mutex
	var requestedPrompts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		msgs := body["messages"].([]any)
		user := msgs[1].(map[string]any)["content"].(string)
		mu.Lock()
		requestedPrompts = append(requestedPrompts, user)
		mu.Unlock()
		var reply string
		switch {
		case strings.Contains(user, "Line 0"):
			reply = "第0行"
		case strings.Contains(user, "Line 1"):
			reply = "第1行"
		case strings.Contains(user, "Line 5"):
			reply = "第5行"
		default:
			reply = "未预期"
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": reply}}}})
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	cl := NewCustomClient(CustomProvider{ID: "s", Name: "S", Protocol: ProtocolOpenAICompat, BaseURL: srv.URL, Model: "m"}, srv.Client())
	cues := []RawCue{
		{StartMs: 0, EndMs: 2000, Text: "Line 0"},
		{StartMs: 2000, EndMs: 4000, Text: "Line 1"},
		{StartMs: 200_000, EndMs: 202_000, Text: "Far line 2"},
		{StartMs: 210_000, EndMs: 212_000, Text: "Far line 3"},
		{StartMs: 220_000, EndMs: 222_000, Text: "Far line 4"},
		{StartMs: 500_000, EndMs: 502_000, Text: "Line 5"},
	}
	cfg := DefaultSubtitleConfig()
	cfg.BatchMaxItems = 1
	cfg.LookAheadSec = 30
	cfg.Concurrency = 2
	cfg.RequestRate = 20

	var batchCount atomic.Int32
	sched := NewSubtitleScheduler(cl, StreamOptions{Model: "m"}, "zh-CN", VideoContext{Title: "Sched"}, cues, nil, cfg, func(_ []int, _ []string) {
		batchCount.Add(1)
	}, func(err error) {
		t.Errorf("scheduler error: %v", err)
	})
	sched.Start(context.Background())

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if batchCount.Load() >= 2 && sched.PendingInWindow() == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	snap := sched.TranslationsSnapshot()
	if snap[0] != "第0行" || snap[1] != "第1行" || snap[2] != "" {
		t.Fatalf("expected only near cues 0..1 translated inside 30s look-ahead window, got %+v", snap)
	}

	// Seek to 495s -> Line 5 should now translate while middle cues 2..4 remain untouched.
	sched.UpdatePlayhead(495_000, 1.0)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sched.TranslationsSnapshot()[5] == "第5行" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	snap = sched.TranslationsSnapshot()
	if snap[5] != "第5行" || snap[2] != "" || snap[3] != "" {
		t.Fatalf("expected seek to 495s to translate Line 5 without translating skipped cues, got %+v", snap)
	}
	sched.Close()

	// Disk cache persistence & stats & clear.
	dir := t.TempDir()
	key := TranslationCacheKey("youtube", "v1", "en", "zh-CN", "", "m", "", cfg, cues)
	if err := SaveCachedTranslation(dir, key, cues, snap); err != nil {
		t.Fatalf("SaveCachedTranslation: %v", err)
	}
	loadedTr, ok := LoadCachedTranslation(dir, key)
	if !ok || len(loadedTr.Translations) != len(cues) || loadedTr.Translations[5] != "第5行" {
		t.Fatalf("LoadCachedTranslation = %+v, %v", loadedTr, ok)
	}
	cnt, bytes := CacheStats(dir)
	if cnt != 1 || bytes <= 0 {
		t.Fatalf("CacheStats = %d, %d", cnt, bytes)
	}
	if err := ClearCache(dir); err != nil {
		t.Fatalf("ClearCache: %v", err)
	}
	if cnt2, _ := CacheStats(dir); cnt2 != 0 {
		t.Fatalf("expected empty cache after clear, got %d", cnt2)
	}
}

func TestSegmentCuesParallelChunksAndNeedsAISegmentation(t *testing.T) {
	// 1. NeedsAISegmentation heuristics.
	if NeedsAISegmentation(nil, "en") {
		t.Fatal("empty cues should not need AI segmentation")
	}
	regular := []RawCue{
		{StartMs: 0, EndMs: 2500, Text: "This is the first complete sentence."},
		{StartMs: 2600, EndMs: 5000, Text: "Here is another well-formed sentence."},
		{StartMs: 5100, EndMs: 7500, Text: "Subtitles already have proper punctuation."},
		{StartMs: 7600, EndMs: 10000, Text: "Each cue lasts more than one second."},
		{StartMs: 10100, EndMs: 12500, Text: "Nothing here is fragmented at all!"},
		{StartMs: 12600, EndMs: 15000, Text: "Should AI segmentation run? No."},
	}
	if NeedsAISegmentation(regular, "en") {
		t.Fatal("regular sentence-level English cues should skip AI segmentation")
	}
	fragmented := []RawCue{
		{StartMs: 0, EndMs: 400, Text: "Hello"},
		{StartMs: 400, EndMs: 800, Text: "world"},
		{StartMs: 800, EndMs: 1200, Text: "this"},
		{StartMs: 1200, EndMs: 1600, Text: "is"},
		{StartMs: 1600, EndMs: 2000, Text: "a"},
		{StartMs: 2000, EndMs: 2400, Text: "test"},
	}
	if !NeedsAISegmentation(fragmented, "en") {
		t.Fatal("word-level fragmented cues should require AI segmentation")
	}
	overlongZH := []RawCue{
		{StartMs: 0, EndMs: 4000, Text: "这是一句没有任何标点并且故意写得非常非常长远远超过三十个汉字上限的字幕内容"},
		{StartMs: 4100, EndMs: 8000, Text: "第二句同样没有任何标点并且故意写得非常非常长远远超过三十个汉字上限的字幕内容"},
		{StartMs: 8100, EndMs: 12000, Text: "第三句同样没有任何标点并且故意写得非常非常长远远超过三十个汉字上限的字幕内容"},
		{StartMs: 12100, EndMs: 16000, Text: "第四句同样没有任何标点并且故意写得非常非常长远远超过三十个汉字上限的字幕内容"},
		{StartMs: 16100, EndMs: 20000, Text: "第五句同样没有任何标点并且故意写得非常非常长远远超过三十个汉字上限的字幕内容"},
		{StartMs: 20100, EndMs: 24000, Text: "第六句同样没有任何标点并且故意写得非常非常长远远超过三十个汉字上限的字幕内容"},
	}
	if !NeedsAISegmentation(overlongZH, "zh") {
		t.Fatal("overlong CJK cues without punctuation should require AI segmentation")
	}

	// 2. splitCuesForSegmentation prefers silence gap (>1000ms) inside 70%-100% window.
	splitIn := []RawCue{
		{StartMs: 0, EndMs: 1000, Text: "one two three four"},
		{StartMs: 1100, EndMs: 2000, Text: "five six seven."},
		{StartMs: 3600, EndMs: 4500, Text: "after silence pause."},
		{StartMs: 4600, EndMs: 5500, Text: "tail fragment one"},
	}
	chunks := splitCuesForSegmentation(splitIn, 120)
	if len(chunks) < 2 || len(chunks[0]) != 2 || chunks[0][1].Text != "five six seven." {
		t.Fatalf("expected silence-boundary split after cue 1, got %+v", chunks)
	}

	// 3. Parallel multi-chunk SegmentCues with single-chunk error fallback.
	var segCalls, inFlight, maxInFlight atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)

		var body struct {
			JSON struct {
				Prompt string `json:"prompt"`
			} `json:"json"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		rawJSON := strings.TrimPrefix(body.JSON.Prompt, "Re-segment these subtitles:\n\n")
		var chunk []RawCue
		_ = json.Unmarshal([]byte(rawJSON), &chunk)
		callNo := segCalls.Add(1)
		time.Sleep(40 * time.Millisecond)

		// Fail chunk containing fragment #0000 to verify per-chunk fallback while other chunks succeed.
		if len(chunk) > 0 && strings.Contains(chunk[0].Text, "frag0000") {
			http.Error(w, "chunk 0 failed", http.StatusBadGateway)
			return
		}
		vtt := fmt.Sprintf("WEBVTT\n\n%d --> %d\nAI chunk %d (%d items).\n", chunk[0].StartMs, chunk[len(chunk)-1].EndMs, callNo, len(chunk))
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"json\":{\"type\":\"text-delta\",\"text\":%q}}\n\n", vtt)
	}))
	defer srv.Close()

	// Build ~220 cues (> 12KB JSON) so splitCuesForSegmentation produces >= 2 chunks.
	var many []RawCue
	for i := 0; i < 220; i++ {
		many = append(many, RawCue{
			StartMs: int64(i * 1500),
			EndMs:   int64(i*1500 + 1200),
			Text:    fmt.Sprintf("frag%04d word piece padding text", i),
		})
	}
	var statusCount atomic.Int32
	cl := NewClient(srv.URL, "tok", srv.Client())
	out, err := cl.SegmentCues(context.Background(), StreamOptions{Model: "gpt-6-luna"}, "en", many, func(string) {
		statusCount.Add(1)
	})
	if err != nil {
		t.Fatalf("SegmentCues parallel: %v", err)
	}
	if segCalls.Load() < 2 || maxInFlight.Load() < 2 {
		t.Fatalf("expected parallel chunk calls (>=2 in-flight), calls=%d maxInFlight=%d", segCalls.Load(), maxInFlight.Load())
	}
	if statusCount.Load() != 1 {
		t.Fatalf("expected single status callback in SegmentCues, got %d", statusCount.Load())
	}
	// Chunk 0 fell back to OptimizeSubtitles (contains frag0000), while later chunks returned AI VTT cues.
	if len(out) < 2 || !strings.Contains(out[0].Text, "frag0000") || !strings.Contains(out[len(out)-1].Text, "AI chunk") {
		t.Fatalf("expected chunk 0 fallback + AI chunk output, got first=%+v last=%+v", out[0], out[len(out)-1])
	}
}

func TestSchedulerNonBlockingSummaryAndAdaptiveBatching(t *testing.T) {
	var (
		mu             sync.Mutex
		batchSizes     []int
		summariesSeen  []string
		batchCallTimes []time.Time
		sumFinishTime  time.Time
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		msgs := body["messages"].([]any)
		sys := msgs[0].(map[string]any)["content"].(string)
		user := msgs[1].(map[string]any)["content"].(string)

		if strings.Contains(sys, "Summarize the following article") {
			time.Sleep(160 * time.Millisecond)
			mu.Lock()
			sumFinishTime = time.Now()
			mu.Unlock()
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "Hot-injected context summary."}}}})
			_, _ = w.Write(b)
			return
		}

		// Count numbered lines in user prompt.
		lines := strings.Split(user, "\n")
		count := 0
		var replyLines []string
		for _, ln := range lines {
			if strings.HasPrefix(ln, "[") && strings.HasSuffix(ln, "]") {
				count++
				replyLines = append(replyLines, ln, fmt.Sprintf("译-%d", count))
			}
		}
		reply := strings.Join(replyLines, "\n")
		if count == 0 {
			count = 1
			reply = "译-单行"
		}
		mu.Lock()
		batchSizes = append(batchSizes, count)
		summariesSeen = append(summariesSeen, sys+user)
		batchCallTimes = append(batchCallTimes, time.Now())
		mu.Unlock()

		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": reply}}}})
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	// 20 cues: cues[0..15] within first 60s window, cues[16..19] far away at 400s (so seek happens after summary arrives).
	cues := make([]RawCue, 20)
	for i := 0; i < 16; i++ {
		cues[i] = RawCue{StartMs: int64(i * 1500), EndMs: int64(i*1500 + 1200), Text: fmt.Sprintf("Cue %d", i)}
	}
	for i := 16; i < 20; i++ {
		cues[i] = RawCue{StartMs: int64(400_000 + (i-16)*1500), EndMs: int64(400_000 + (i-16)*1500 + 1200), Text: fmt.Sprintf("Far cue %d", i)}
	}

	cfg := DefaultSubtitleConfig() // BatchMaxItems=4, BatchMaxChars=1000 -> adaptive 4 then 12
	cfg.ContextAware = true
	cfg.LookAheadSec = 60

	cl := NewCustomClient(CustomProvider{ID: "adap", Protocol: ProtocolOpenAICompat, BaseURL: srv.URL, Model: "m"}, srv.Client())
	var summaryGot atomic.Value
	sched := NewSubtitleScheduler(cl, StreamOptions{Model: "m"}, "zh-CN", VideoContext{Title: "Adaptive"}, cues, nil, cfg, nil, func(err error) {
		t.Errorf("unexpected scheduler error: %v", err)
	})
	sched.SummaryWarmup = 35 * time.Millisecond
	sched.OnSummaryReady = func(sum string) {
		summaryGot.Store(sum)
	}
	sched.Start(context.Background())

	// Wait until near cues[0..15] finish (before waiting for slow summary!).
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap := sched.TranslationsSnapshot()
		if snap[0] != "" && snap[15] != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Verify summary finished AFTER first batch already started (non-blocking warmup).
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if v, _ := summaryGot.Load().(string); v != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if v, _ := summaryGot.Load().(string); v != "Hot-injected context summary." {
		t.Fatalf("expected OnSummaryReady callback, got %q", v)
	}

	// Seek to 400s so remaining batch(es) pick up the hot-injected summary.
	sched.UpdatePlayhead(395_000, 1.0)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sched.TranslationsSnapshot()[19] != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	sched.Close()

	mu.Lock()
	sizes := append([]int(nil), batchSizes...)
	seen := append([]string(nil), summariesSeen...)
	earliestBatchAt := batchCallTimes[0]
	for _, ts := range batchCallTimes[1:] {
		if ts.Before(earliestBatchAt) {
			earliestBatchAt = ts
		}
	}
	sumDoneAt := sumFinishTime
	mu.Unlock()

	if !earliestBatchAt.Before(sumDoneAt) {
		t.Fatalf("expected initial batch (%v) to run before slow summary finished (%v)", earliestBatchAt, sumDoneAt)
	}
	// Adaptive batching over 20 cues: first-screen 4 + second batch 12 (concurrent), then seek batch 4.
	if len(sizes) != 3 || !((sizes[0] == 4 && sizes[1] == 12) || (sizes[0] == 12 && sizes[1] == 4)) || sizes[2] != 4 {
		t.Fatalf("expected adaptive batch sizes {4, 12} then 4, got %v", sizes)
	}
	if !strings.Contains(seen[len(seen)-1], "Hot-injected context summary.") {
		t.Fatalf("expected later batch after seek to receive hot-injected summary, got %q", seen[len(seen)-1])
	}
}

func TestSegmentationAndContextSummaryDiskCache(t *testing.T) {
	dir := t.TempDir()
	raw := []RawCue{
		{StartMs: 0, EndMs: 500, Text: "Hello"},
		{StartMs: 500, EndMs: 1200, Text: "world"},
	}
	segOut := []RawCue{
		{StartMs: 0, EndMs: 1200, Text: "Hello world."},
	}

	segKey := SegmentationCacheKey("youtube", "vid-1", "en", "en", raw)
	if !strings.HasPrefix(segKey, "seg-") {
		t.Fatalf("unexpected seg key prefix: %q", segKey)
	}
	if err := SaveCachedSegmentation(dir, segKey, segOut); err != nil {
		t.Fatalf("SaveCachedSegmentation: %v", err)
	}
	loadedSeg, ok := LoadCachedSegmentation(dir, segKey)
	if !ok || !slices.Equal(loadedSeg, segOut) {
		t.Fatalf("LoadCachedSegmentation = %+v, %v", loadedSeg, ok)
	}

	ctxKey := ContextSummaryCacheKey("youtube", "vid-1", "Demo Title", segOut)
	if !strings.HasPrefix(ctxKey, "ctxsum-") {
		t.Fatalf("unexpected ctxsum key prefix: %q", ctxKey)
	}
	if err := SaveCachedContextSummary(dir, ctxKey, "Concise video context."); err != nil {
		t.Fatalf("SaveCachedContextSummary: %v", err)
	}
	loadedCtx, ok := LoadCachedContextSummary(dir, ctxKey)
	if !ok || loadedCtx != "Concise video context." {
		t.Fatalf("LoadCachedContextSummary = %q, %v", loadedCtx, ok)
	}

	cnt, bytes := CacheStats(dir)
	if cnt != 2 || bytes <= 0 {
		t.Fatalf("expected 2 cache entries (seg + ctxsum), got cnt=%d bytes=%d", cnt, bytes)
	}
	if err := ClearCache(dir); err != nil {
		t.Fatalf("ClearCache: %v", err)
	}
	if cntAfter, _ := CacheStats(dir); cntAfter != 0 {
		t.Fatalf("expected 0 cache entries after ClearCache, got %d", cntAfter)
	}
}
