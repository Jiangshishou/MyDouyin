package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/aisub"
	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/media"
	"douyin/internal/readfrog"
	"douyin/internal/tiktok"
	"douyin/internal/yt"
)

func setRFTestClient(t *testing.T, a *app, cl *readfrog.Client) {
	t.Helper()
	rfTTMu.Lock()
	rfTestClients[a] = cl
	rfTTMu.Unlock()
	t.Cleanup(func() {
		rfTTMu.Lock()
		delete(rfTestClients, a)
		rfTTMu.Unlock()
	})
}

func rfDrainPostedUntil(t *testing.T, a *app, tt *ui.Tester, timeout time.Duration, pred func() bool) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		tt.Frame()
		if pred() {
			return
		}
		select {
		case fn := <-a.posted:
			if fn != nil {
				fn()
			}
		case <-deadline:
			t.Fatalf("timed out after %v waiting for condition", timeout)
		}
	}
}

func TestReadFrogSettingsRoundTripAndSessionSync(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sf := filepath.Join(dir, "settings.json")

	a := &app{settingsFile: sf}
	if err := readfrog.SaveSession(dir, readfrog.SessionData{
		SessionToken:   "better-auth.session_token=rf_tok_123",
		UserID:         "u1",
		Name:           "FrogUser",
		Email:          "frog@example.com",
		SelectedModel:  "gpt-6-luna",
		ModelTier:      "normal",
		ModelReasoning: map[string]string{"gpt-6-luna": "high"},
	}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	a.rf.session, _ = readfrog.LoadSession(dir)
	a.rf.cfg = readfrog.SubtitleConfig{
		AutoTranslate:   true,
		CloudTranscribe: true,
		AISegmentation:  true,
		ContextAware:    true,
		TargetLang:      "ja",
		BatchMaxItems:   8,
		BatchMaxChars:   1000,
		Style: readfrog.SubtitleStyle{
			DisplayMode:         readfrog.DisplayBilingual,
			TranslationPosition: readfrog.PosAbove,
			BlurTranslation:     true,
			DimOriginal:         true,
			Main: readfrog.TextStyle{
				FontFamily: "noto-sans",
				FontScale:  90,
				FontWeight: 500,
				Color:      "#E5E7EB",
			},
			Translation: readfrog.TextStyle{
				FontFamily: "noto-serif",
				FontScale:  120,
				FontWeight: 700,
				Color:      "#FACC15",
			},
			BgOpacity:     60,
			BottomPercent: 18,
		},
	}
	a.rfTouchConfig()
	a.aiSub.cfg.BaseURL = "http://127.0.0.1:8080/v1"
	a.aiSub.cfg.TranslateMode = aisub.TranslateReadFrog
	a.rfSyncAISubFields()
	if err := a.aiSub.cfg.Validate(); err != nil {
		t.Fatalf("aiSub cfg with Read Frog token should validate: %v", err)
	}
	if err := a.flushSettings(); err != nil {
		t.Fatalf("flushSettings: %v", err)
	}

	next := &app{settingsFile: sf}
	next.loadSettings(sf)
	next.rf.session, _ = readfrog.LoadSession(dir)
	next.rfSyncAISubFields()
	got := next.rfConfig()
	if !got.AutoTranslate || !got.CloudTranscribe || !got.AISegmentation || !got.ContextAware ||
		got.TargetLang != "ja" || got.BatchMaxItems != 8 {
		t.Fatalf("readfrog config did not round-trip: %+v", got)
	}
	if got.Style.TranslationPosition != readfrog.PosAbove ||
		!got.Style.BlurTranslation || !got.Style.DimOriginal ||
		got.Style.Translation.Color != "#FACC15" || got.Style.Translation.FontScale != 120 ||
		got.Style.Main.FontFamily != "noto-sans" || got.Style.BgOpacity != 60 || got.Style.BottomPercent != 18 {
		t.Fatalf("readfrog style did not round-trip: %+v", got.Style)
	}
	opts := next.rfStreamOptions()
	if opts.Model != "gpt-6-luna" || opts.Reasoning != "high" {
		t.Fatalf("rfStreamOptions = %+v, want gpt-6-luna + high", opts)
	}
	if next.aiSub.cfg.TranslateMode != aisub.TranslateReadFrog ||
		next.aiSub.cfg.ReadFrogToken != "rf_tok_123" ||
		next.aiSub.cfg.ReadFrogModel != "gpt-6-luna" ||
		next.aiSub.cfg.ReadFrogReasoning != "high" {
		t.Fatalf("aiSub Read Frog sync failed: %+v", next.aiSub.cfg)
	}
}

func TestReadFrogStandaloneSettingsTabNavigation(t *testing.T) {
	t.Parallel()
	sf := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, settingsFile: sf})
	a.initReadFrog()
	tt := newTester(a)
	tt.Frame()

	if readFrogLogo == nil {
		t.Fatal("expected embedded readFrogLogo bitmap to be decoded")
	}

	a.openReadFrogSettings()
	tt.Frame()
	if !a.settingsOpen || a.settingsPage != settingsReadFrog {
		t.Fatalf("expected settingsReadFrog open, open=%v page=%v", a.settingsOpen, a.settingsPage)
	}
	for _, want := range []string{"账号与额度", "视频翻译设置", "字幕样式设置", "实时效果预览"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in Read Frog settings page, texts=%q", want, tt.Texts())
		}
	}

	// Watch settings stays focused on general playback & AI real-time subtitles without Read Frog account rows.
	a.openAISubSettings()
	tt.Frame()
	if a.settingsPage != settingsWatch || !a.settingsAISubOpen {
		t.Fatalf("expected settingsWatch with AI sub open, page=%v aiSubOpen=%v", a.settingsPage, a.settingsAISubOpen)
	}
	if tt.HasText("Read Frog 翻译自带字幕") {
		t.Fatalf("unexpected legacy Read Frog rows inside settingsWatch: %q", tt.Texts())
	}
}

func TestReadFrogPlayerIconOverrideAndMenu(t *testing.T) {
	t.Parallel()
	v := dy.Video{
		ID:       "tt-menu-1",
		Desc:     "Read Frog player menu test",
		PlayURL:  "https://example.com/v.mp4",
		Duration: 90 * time.Second,
		Subtitles: []dy.SubtitleTrack{
			{Lang: "en", Label: "English", URL: "https://example.com/en.vtt", Format: "webvtt"},
		},
	}
	s := &slot{
		v: v,
		subRawCues: []tiktok.SubtitleCue{
			{Start: 0, End: 5 * time.Second, Text: "Hello Read Frog"},
		},
		subLoadedURL: "https://example.com/en.vtt",
		subTrack:     0,
		subPicked:    true,
	}
	p := &page{title: "For You", list: []*slot{s}, done: true}
	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 16)})
	a.switchMode(modeTikTok)
	a.pages = []*page{p}
	tt := newTester(a)
	tt.Frame()

	// Signed out: native button label and no Read Frog menu redirect.
	if err := tt.Click("字幕：中文字幕"); err != nil {
		t.Fatalf("signed-out subtitle click failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("Read Frog 翻译当前字幕") || tt.HasText("Read Frog 设置…") {
		t.Fatalf("unexpected Read Frog menu items when signed out: %q", tt.Texts())
	}
	a.subtitleOpen = false

	// Signed in: Read Frog menu controls appear and Read Frog 设置… opens standalone tab.
	a.rf.session = readfrog.SessionData{
		SessionToken: "tok_player_1",
		Name:         "FrogUser",
	}
	a.rfEnableDefaultsOnLogin()
	tt.Frame()
	if err := tt.Click("字幕：中文字幕"); err != nil {
		t.Fatalf("signed-in subtitle click failed: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"Read Frog 翻译当前字幕", "Read Frog 设置…", "双语", "仅译文", "仅原文"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in signed-in TikTok subtitle menu, texts=%q", want, tt.Texts())
		}
	}
	if err := tt.Click("Read Frog 设置…"); err != nil {
		t.Fatalf("click Read Frog 设置…: %v", err)
	}
	tt.Frame()
	if !a.settingsOpen || a.settingsPage != settingsReadFrog {
		t.Fatalf("expected Read Frog settings tab to open, open=%v page=%v", a.settingsOpen, a.settingsPage)
	}
}

func TestReadFrogOrdinaryTranslationPipelineAndIncrementalBatch(t *testing.T) {
	t.Parallel()

	var (
		mu          sync.Mutex
		segCalls    int
		summaryCall int
		transCalls  int
		sawModel    string
		sawReason   string
		sawMetaCtx  string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			JSON struct {
				Instructions json.RawMessage `json:"instructions"`
				Prompt       string          `json:"prompt"`
				Model        string          `json:"model"`
				Reasoning    string          `json:"reasoning"`
			} `json:"json"`
		}
		if err := json.NewDecoder(r.Body).Decode(&env); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		writeDelta := func(txt string) {
			payload, _ := json.Marshal(map[string]any{
				"json": map[string]any{"type": "text-delta", "text": txt},
			})
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload)
			fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"finish\",\"finishReason\":\"stop\"}}\n\n")
		}

		switch r.URL.Path {
		case readfrog.ORPCPrefix + "/hostedAi/videoSubtitles/streamSegmentation":
			mu.Lock()
			segCalls++
			mu.Unlock()
			writeDelta("WEBVTT\n\n0 --> 1200\nHello world.\n\n1500 --> 2500\nContext matters.\n\n2600 --> 4000\nSecond batch.\n")
		case readfrog.ORPCPrefix + "/hostedAi/videoSubtitles/streamText":
			var instrs []string
			_ = json.Unmarshal(env.JSON.Instructions, &instrs)
			joinedInstr := strings.Join(instrs, "\n")
			if strings.Contains(joinedInstr, "Summarize the following article") {
				mu.Lock()
				summaryCall++
				mu.Unlock()
				writeDelta("A video demonstrating context-aware subtitle translation.")
				return
			}
			mu.Lock()
			transCalls++
			sawModel = env.JSON.Model
			sawReason = env.JSON.Reasoning
			if len(instrs) > 1 {
				sawMetaCtx = instrs[1]
			}
			mu.Unlock()
			if strings.Contains(joinedInstr, "Multi-segment Translation Rules") {
				writeDelta("[1]\n你好世界。\n[2]\n上下文很重要。")
			} else if strings.Contains(env.JSON.Prompt, "Second batch.") {
				writeDelta("第二批。")
			} else if strings.Contains(env.JSON.Prompt, "Context matters.") {
				writeDelta("上下文很重要。")
			} else {
				writeDelta("你好世界。")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. TikTok pipeline: AI Smart Segmentation + Context-Aware summary + incremental batches (BatchMaxItems=1).
	v := dy.Video{
		ID:       "tt-rf-pipe-1",
		Desc:     "Demo context video",
		PlayURL:  "https://example.com/demo.mp4",
		Duration: 30 * time.Second,
		Subtitles: []dy.SubtitleTrack{
			{Lang: "en", Label: "English", URL: "https://example.com/en.vtt", Format: "webvtt"},
		},
	}
	s := &slot{
		v:      v,
		resume: 500 * time.Millisecond,
		subRawCues: []tiktok.SubtitleCue{
			{Start: 0, End: 500 * time.Millisecond, Text: "Hello"},
			{Start: 500 * time.Millisecond, End: 1200 * time.Millisecond, Text: "world."},
			{Start: 1500 * time.Millisecond, End: 3500 * time.Millisecond, Text: "Context matters."},
		},
		subLoadedURL: "https://example.com/en.vtt",
		subTrack:     0,
		subPicked:    true,
	}
	p := &page{title: "For You", list: []*slot{s}, done: true}
	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 32)})
	a.switchMode(modeTikTok)
	a.pages = []*page{p}
	a.rf.session = readfrog.SessionData{
		SessionToken:   "tok_pipe",
		SelectedModel:  "gpt-6-luna",
		ModelReasoning: map[string]string{"gpt-6-luna": "medium"},
	}
	a.rf.cfg = readfrog.SubtitleConfig{
		AutoTranslate:  true,
		AISegmentation: true,
		ContextAware:   true,
		TargetLang:     "zh-CN",
		BatchMaxItems:  2,
		BatchMaxChars:  1000,
		Style:          readfrog.DefaultSubtitleConfig().Style,
	}
	a.rfTouchConfig()
	setRFTestClient(t, a, readfrog.NewClient(srv.URL, "tok_pipe", srv.Client()))

	tt := newTester(a)
	tt.Frame()
	rfDrainPostedUntil(t, a, tt, 5*time.Second, func() bool {
		return !s.subTranslating && len(s.subTransCues) == 3 && s.subTransCues[2].Text == "第二批。"
	})
	if len(s.subRawCues) != 3 || s.subRawCues[0].Text != "Hello world." {
		t.Fatalf("expected AI segmentation to produce 3 cues, got %+v", s.subRawCues)
	}
	if s.subTransCues[0].Text != "你好世界。" || s.subTransCues[1].Text != "上下文很重要。" || s.subTransCues[2].Text != "第二批。" {
		t.Fatalf("unexpected TikTok translated cues: %+v", s.subTransCues)
	}
	if !tt.HasText("Hello world.") || !tt.HasText("你好世界。") {
		t.Fatalf("expected bilingual TikTok cues rendered, texts=%q", tt.Texts())
	}

	mu.Lock()
	gotSeg, gotSum, gotTrans := segCalls, summaryCall, transCalls
	gotModel, gotReason, gotMeta := sawModel, sawReason, sawMetaCtx
	mu.Unlock()
	if gotSeg != 1 || gotSum != 1 || gotTrans != 2 {
		t.Fatalf("unexpected RPC call counts: seg=%d summary=%d trans=%d", gotSeg, gotSum, gotTrans)
	}
	if gotModel != "gpt-6-luna" || gotReason != "medium" {
		t.Fatalf("expected model=gpt-6-luna reasoning=medium, got model=%q reason=%q", gotModel, gotReason)
	}
	if !strings.Contains(gotMeta, "Demo context video") || !strings.Contains(gotMeta, "A video demonstrating context-aware subtitle translation.") {
		t.Fatalf("expected video title and summary in instructions[1], got %q", gotMeta)
	}

	// 2. YouTube & Bilibili async pipelines with the same Read Frog server.
	ytSvc := &stubYTService{
		watchFn: func(_ context.Context, videoID string) (*yt.WatchSession, error) {
			return &yt.WatchSession{
				Formats: []yt.Format{
					{Itag: 137, MimeType: "video/mp4", Codecs: "avc1.640028", Height: 1080, Width: 1920, FPS: 30, Bitrate: 2500000, IsVideo: true},
					{Itag: 140, MimeType: "audio/mp4", Codecs: "mp4a.40.2", Bitrate: 128000, AudioChannels: 2, IsAudio: true},
				},
				Detail: yt.VideoDetail{
					Video:           yt.Video{ID: videoID, Title: "YT Context Demo", DurationSec: 120},
					FullDescription: "Desc",
				},
				Subtitles: []yt.SubtitleTrack{
					{Lang: "en", Name: "English", BaseURL: "https://example.com/yt.vtt"},
				},
			}, nil
		},
		fetchSubFn: func(_ context.Context, _ yt.SubtitleTrack) ([]yt.SubtitleCue, error) {
			return []yt.SubtitleCue{
				{Start: 0, End: 500 * time.Millisecond, Text: "Hello"},
				{Start: 500 * time.Millisecond, End: 1200 * time.Millisecond, Text: "world."},
				{Start: 1500 * time.Millisecond, End: 3500 * time.Millisecond, Text: "Context matters."},
			}, nil
		},
	}
	ytApp := withRoots(&app{
		pages:        []*page{stub("推荐", 1)},
		posted:       make(chan func(), 64),
		settingsFile: filepath.Join(t.TempDir(), "settings.json"),
		volume:       1,
		newYTService: func(yt.Config) yt.Service { return ytSvc },
		openYTStream: func(_ context.Context, rawURL string, opts media.StreamOptions, _ bool) (players, error) {
			return players{vp: &fakeHGVideoPlayer{url: rawURL, opts: opts, dur: 2 * time.Minute, volume: 1, speed: 1}}, nil
		},
	})
	t.Cleanup(func() { ytApp.ytClose() })
	ytTester := newTester(ytApp)
	ytApp.rf.session = readfrog.SessionData{SessionToken: "tok_yt"}
	ytApp.rf.cfg = a.rf.cfg
	ytApp.rfTouchConfig()
	setRFTestClient(t, ytApp, readfrog.NewClient(srv.URL, "tok_yt", srv.Client()))
	ytApp.switchMode(modeYouTube)
	ytTester.Frame()
	ytApp.ytSearch("https://youtu.be/M7lc1UVf-VE")
	waitYTPost(t, ytApp, ytTester, func() bool {
		yp := ytApp.yt.player
		return yp != nil && len(yp.subCues) == 3 && yp.subCues[0].Translated == "你好世界。" && yp.subCues[1].Translated == "上下文很重要。" && yp.subCues[2].Translated == "第二批。"
	})

	biliSvc := &stubBiliService{
		detailFn: func(_ context.Context, bvid string) (bili.VideoDetail, error) {
			return bili.VideoDetail{
				Video: bili.Video{BVID: bvid, CID: 901, Title: "Bili Context Demo", Desc: "Bili Desc", Duration: 120},
				Pages: []bili.Page{{CID: 901, Index: 1, Part: "P1", Duration: 120}},
			}, nil
		},
		playURLFn: func(_ context.Context, _ string, _ int64, _ int) (bili.Playback, error) {
			return bili.Playback{URL: "https://example.com/bili.mp4"}, nil
		},
		playerInfoFn: func(_ context.Context, _ string, _ int64) (bili.PlayerInfo, error) {
			return bili.PlayerInfo{
				Subtitles: []bili.SubtitleTrack{{ID: 1, Lang: "en", Label: "English", URL: "https://example.com/bili.json"}},
			}, nil
		},
		fetchSubtitleFn: func(_ context.Context, _ string) ([]bili.SubtitleCue, error) {
			return []bili.SubtitleCue{
				{From: 0, To: 500 * time.Millisecond, Text: "Hello"},
				{From: 500 * time.Millisecond, To: 1200 * time.Millisecond, Text: "world."},
				{From: 1500 * time.Millisecond, To: 3500 * time.Millisecond, Text: "Context matters."},
			}, nil
		},
	}
	biliApp, biliTester, _ := newBiliTestApp(t, biliSvc)
	biliApp.rf.session = readfrog.SessionData{SessionToken: "tok_bili"}
	biliApp.rf.cfg = a.rf.cfg
	biliApp.rfTouchConfig()
	setRFTestClient(t, biliApp, readfrog.NewClient(srv.URL, "tok_bili", srv.Client()))
	biliApp.switchMode(modeBili)
	biliApp.biliOpenVideo(bili.Video{BVID: "BV1rfTest001", CID: 901, Title: "Bili Context Demo", Duration: 120})
	waitUntil(t, biliApp, biliTester, "bili player info loaded", func() bool {
		return biliApp.bili.player != nil && biliApp.bili.player.infoLoaded
	})
	biliApp.biliSelectSubtitle(biliApp.bili.player, 0)
	waitUntil(t, biliApp, biliTester, "bili Read Frog translation complete", func() bool {
		bp := biliApp.bili.player
		return bp != nil && len(bp.subCues) == 3 && len(bp.subTrans) == 3 &&
			bp.subTrans[0] == "你好世界。" && bp.subTrans[1] == "上下文很重要。" && bp.subTrans[2] == "第二批。"
	})
}

func TestReadFrogSubtitleStyleDisplayModes(t *testing.T) {
	t.Parallel()
	s := &slot{
		v: dy.Video{
			ID:       "tt-style-1",
			PlayURL:  "https://example.com/style.mp4",
			Duration: 30 * time.Second,
			Subtitles: []dy.SubtitleTrack{
				{Lang: "en", Label: "English", URL: "https://example.com/style.vtt"},
			},
		},
		resume: 2 * time.Second,
		subRawCues: []tiktok.SubtitleCue{
			{Start: 0, End: 5 * time.Second, Text: "Original Line"},
		},
		subTransCues: []tiktok.SubtitleCue{
			{Start: 0, End: 5 * time.Second, Text: "译文内容"},
		},
		subLoadedURL: "https://example.com/style.vtt",
		subTrack:     0,
		subPicked:    true,
	}
	p := &page{title: "For You", list: []*slot{s}, done: true}
	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 8)})
	a.switchMode(modeTikTok)
	a.pages = []*page{p}
	a.rf.session = readfrog.SessionData{SessionToken: "tok_style"}
	a.rfTouchConfig()
	tt := newTester(a)

	// 1. Bilingual (both below and above) renders both original and translation.
	a.rf.cfg.Style.DisplayMode = readfrog.DisplayBilingual
	a.rf.cfg.Style.TranslationPosition = readfrog.PosBelow
	a.rf.cfg.Style.DimOriginal = true
	a.rf.cfg.Style.BlurTranslation = true
	a.rf.cfg.Style.Translation.Color = "#38BDF8"
	tt.Frame()
	if !tt.HasText("Original Line") || !tt.HasText("译文内容") {
		t.Fatalf("bilingual below expected both lines, got %q", tt.Texts())
	}

	a.rf.cfg.Style.TranslationPosition = readfrog.PosAbove
	tt.Frame()
	if !tt.HasText("Original Line") || !tt.HasText("译文内容") {
		t.Fatalf("bilingual above expected both lines, got %q", tt.Texts())
	}

	// 2. TranslationOnly hides original line.
	a.rf.cfg.Style.DisplayMode = readfrog.DisplayTranslationOnly
	tt.Frame()
	if tt.HasText("Original Line") || !tt.HasText("译文内容") {
		t.Fatalf("translationOnly expected only translation, got %q", tt.Texts())
	}

	// 3. OriginalOnly hides translated line.
	a.rf.cfg.Style.DisplayMode = readfrog.DisplayOriginalOnly
	tt.Frame()
	if !tt.HasText("Original Line") || tt.HasText("译文内容") {
		t.Fatalf("originalOnly expected only original, got %q", tt.Texts())
	}
}

func TestReadFrogLocalFontsWeightsAndQuotaDisplay(t *testing.T) {
	t.Parallel()
	if got := resolveRFSubtitleFont("system"); got != "" {
		t.Fatalf("resolveRFSubtitleFont(system) = %q, want empty", got)
	}
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"roboto", "Roboto"},
		{"noto-sans", "Noto Sans SC"},
		{"noto-serif", "Noto Serif SC"},
		{"LXGW WenKai", "LXGW WenKai, 霞鹜文楷, LXGW WenKai Screen"},
		{"SimSun", "SimSun"},
	} {
		got := resolveRFSubtitleFont(tc.in)
		if !strings.HasPrefix(got, tc.want) || !strings.Contains(got, "system-ui") {
			t.Fatalf("resolveRFSubtitleFont(%q) = %q, want prefix %q + fallback", tc.in, got, tc.want)
		}
	}

	sysFonts := rfSystemFonts()
	if len(sysFonts) == 0 {
		t.Fatal("rfSystemFonts() returned empty list")
	}

	sf := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{
		pages:        []*page{stub("推荐", 1)},
		posted:       make(chan func(), 16),
		settingsFile: sf,
	})
	a.loadSettings(sf)
	a.rf.session = readfrog.SessionData{
		SessionToken: "tok_quota_ui",
		Name:         "禍威獸",
		Email:        "kaiju@example.com",
	}
	a.rf.account = &readfrog.AccountInfo{Name: "禍威獸", Email: "kaiju@example.com"}
	a.rf.hosted = &readfrog.HostedStatus{
		VideoSubtitles: readfrog.FeatureStatus{
			Normal:  readfrog.TierStatus{Available: true},
			Advance: readfrog.TierStatus{Available: true},
		},
		Pools: []readfrog.CreditPool{
			{
				PeriodKind:  "weekly",
				UsedPercent: 13,
				ResetAt:     "2026-12-12T00:57:00+08:00",
				Features:    []string{"pageTranslation", "customAction", "noteSuggestion", "selectionTranslation", "videoSubtitles", "inputTranslation", "chat"},
			},
			{
				PeriodKind:  "once",
				UsedPercent: 0,
				ExpiresAt:   "2027-01-02T00:00:00+08:00",
				Features:    []string{"pageTranslation", "customAction", "noteSuggestion", "selectionTranslation", "videoSubtitles", "inputTranslation", "chat"},
			},
		},
	}
	a.rf.usage = &readfrog.TranscriptUsage{
		UsedMinutes:      64,
		LimitMinutes:     300,
		RemainingMinutes: 236,
		Plan:             "pro",
		Pools: []readfrog.TranscriptUsagePool{
			{
				ID:               "subscription",
				UsedMinutes:      64,
				LimitMinutes:     300,
				RemainingMinutes: 236,
				ResetAt:          "2026-12-28T00:00:00+08:00",
			},
		},
	}

	tt := newTester(a)
	a.openReadFrogSettings()
	tt.Frame()

	for _, want := range []string{
		"PRO",
		"内置 AI 额度",
		"支持 7 项功能",
		"剩余 87%",
		"每周额度",
		"剩余 100%",
		"赠送额度",
		"AI 字幕额度",
		"每月额度",
		"剩余 236 / 300 分钟",
		"已用 64 分钟",
		"细体",
		"中等",
		"半粗",
	} {
		if !tt.HasText(want) {
			t.Fatalf("Read Frog settings missing %q; got=%q", want, tt.Texts())
		}
	}

	// Custom local font & 500/600 weights round-trip through settings.json.
	a.applyCustomRFFont("SimSun")
	a.rf.cfg.Style.Main.FontWeight = 500
	a.rf.cfg.Style.Translation.FontWeight = 600
	a.rfTouchConfig()
	if err := a.flushSettings(); err != nil {
		t.Fatalf("flushSettings: %v", err)
	}

	next := &app{}
	next.loadSettings(sf)
	got := next.rfConfig()
	if got.Style.Main.FontFamily != "SimSun" || got.Style.Translation.FontFamily != "SimSun" {
		t.Fatalf("custom local font did not round-trip: %+v", got.Style)
	}
	if got.Style.Main.FontWeight != 500 || got.Style.Translation.FontWeight != 600 {
		t.Fatalf("weights 500/600 did not round-trip: %+v", got.Style)
	}
}
