package app

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/aisub"
	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/hub"
	"douyin/internal/media"
	"douyin/internal/plugin"
	"douyin/internal/readfrog"
	"douyin/internal/tiktok"
	"douyin/internal/yt"
)

func installRFPluginForTest(t *testing.T, a *app) {
	t.Helper()
	if strings.TrimSpace(a.settingsFile) == "" {
		a.settingsFile = filepath.Join(t.TempDir(), "Douyin", "settings.json")
	}
	reg := a.ensurePluginRegistry()
	if reg == nil {
		t.Fatal("ensurePluginRegistry returned nil")
	}
	if _, ok := reg.Manifest("readfrog"); !ok {
		bundle, ok := plugin.BuiltinBundle("readfrog")
		if !ok {
			t.Fatal("BuiltinBundle(readfrog) missing")
		}
		if _, err := reg.Install(bundle); err != nil {
			t.Fatalf("Install(readfrog): %v", err)
		}
	}
	t.Cleanup(func() {
		_ = reg.Close()
	})
}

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
	installRFPluginForTest(t, a)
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
	installRFPluginForTest(t, a)
	a.switchMode(modeTikTok)
	a.pages = []*page{p}
	tt := newTester(a)
	tt.Frame()

	// Signed out: native button label and native menu (no Read Frog menu items).
	if err := tt.Click("字幕：中文字幕"); err != nil {
		t.Fatalf("signed-out subtitle click failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("自动译为中文") || !tt.HasText("关闭字幕") {
		t.Fatalf("expected native menu items when signed out: %q", tt.Texts())
	}
	if tt.HasText("Read Frog 视频字幕") || tt.HasText("下载字幕") || tt.HasText("字幕设置") {
		t.Fatalf("unexpected Read Frog menu items when signed out: %q", tt.Texts())
	}
	a.subtitleOpen = false

	// Signed in & plugin enabled: clicking subtitle opens Read Frog 3-tier main menu without "学习".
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
	for _, want := range []string{"Read Frog 视频字幕", "AI 视频总结", "下载字幕", "字幕设置"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in signed-in TikTok Read Frog main menu, texts=%q", want, tt.Texts())
		}
	}
	if tt.HasText("学习") {
		t.Fatalf("forbidden menu item 学习 found in Read Frog popover: %q", tt.Texts())
	}

	// Clicking 字幕设置 → 更多设置… opens settingsReadFrog.
	if err := tt.Click("字幕设置"); err != nil {
		t.Fatalf("click 字幕设置: %v", err)
	}
	tt.Frame()
	if err := tt.Click("更多设置…"); err != nil {
		t.Fatalf("click 更多设置…: %v", err)
	}
	tt.Frame()
	if !a.settingsOpen || a.settingsPage != settingsReadFrog {
		t.Fatalf("expected Read Frog settings tab to open, open=%v page=%v", a.settingsOpen, a.settingsPage)
	}
	a.settingsOpen = false
	a.subtitleOpen = false

	// Plugin disabled: 100% falls back to native menu even while signed in.
	a.setRFPluginEnabled(false)
	tt.Frame()
	if err := tt.Click("字幕：中文字幕"); err != nil {
		t.Fatalf("disabled-plugin subtitle click failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("自动译为中文") || !tt.HasText("关闭字幕") {
		t.Fatalf("expected native menu fallback when plugin disabled, texts=%q", tt.Texts())
	}
	if tt.HasText("Read Frog 视频字幕") || tt.HasText("下载字幕") || tt.HasText("字幕设置") {
		t.Fatalf("unexpected Read Frog menu items when plugin disabled: %q", tt.Texts())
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
	installRFPluginForTest(t, a)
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
	installRFPluginForTest(t, ytApp)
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
	installRFPluginForTest(t, biliApp)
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
	installRFPluginForTest(t, a)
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
	installRFPluginForTest(t, a)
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

func TestReadFrogPluginToggle(t *testing.T) {
	t.Parallel()
	sf := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{
		pages:        []*page{stub("推荐", 1)},
		posted:       make(chan func(), 16),
		settingsFile: sf,
	})
	a.loadSettings(sf)
	installRFPluginForTest(t, a)
	a.initReadFrog()
	tt := newTester(a)
	tt.Frame()

	// 1. Enabled by default once installed: settingsReadFrog sidebar tab & AI sub Read Frog mode are visible.
	a.openAISubSettings()
	tt.Frame()
	if !tt.HasText("Read Frog") {
		t.Fatalf("expected Read Frog sidebar tab when plugin enabled, texts=%q", tt.Texts())
	}
	tvClickScrolled(t, a, tt, "字幕翻译方式")
	tt.Frame()
	if !tt.HasText("Read Frog 账号翻译") {
		t.Fatalf("expected Read Frog 账号翻译 option when plugin enabled, texts=%q", tt.Texts())
	}
	if err := tt.Click("Read Frog 账号翻译"); err != nil {
		t.Fatalf("select Read Frog 账号翻译: %v", err)
	}
	tt.Frame()
	if a.aiSub.cfg.TranslateMode != aisub.TranslateReadFrog {
		t.Fatalf("expected TranslateReadFrog, got %q", a.aiSub.cfg.TranslateMode)
	}

	// 2. Disable via switch on Read Frog settings page: redirects to settingsPlugins, reverts TranslateMode, hides tab & option.
	a.openReadFrogSettings()
	tt.Frame()
	tvClickScrolled(t, a, tt, "启用 Read Frog 插件开关")
	tt.Frame()
	if a.rfPluginEnabled() {
		t.Fatal("expected Read Frog plugin disabled after toggling switch")
	}
	if a.settingsPage != settingsPlugins {
		t.Fatalf("expected redirect from settingsReadFrog to settingsPlugins, got %v", a.settingsPage)
	}
	if a.aiSub.cfg.TranslateMode != aisub.TranslateFree {
		t.Fatalf("expected TranslateMode reset to TranslateFree when plugin disabled, got %q", a.aiSub.cfg.TranslateMode)
	}

	a.openAISubSettings()
	tt.Frame()
	if slices.Contains(tt.Texts(), "Read Frog") {
		t.Fatalf("unexpected Read Frog sidebar tab when plugin disabled: %q", tt.Texts())
	}
	tvClickScrolled(t, a, tt, "字幕翻译方式")
	tt.Frame()
	if tt.HasText("Read Frog 账号翻译") {
		t.Fatalf("unexpected Read Frog 账号翻译 option when plugin disabled: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 3. Re-enable: restores sidebar tab and AI sub option.
	a.setRFPluginEnabled(true)
	tt.Frame()
	if !a.rfPluginEnabled() {
		t.Fatal("expected Read Frog plugin re-enabled")
	}
	a.openAISubSettings()
	tt.Frame()
	if !tt.HasText("Read Frog") {
		t.Fatalf("expected Read Frog sidebar tab restored, texts=%q", tt.Texts())
	}
	tvClickScrolled(t, a, tt, "字幕翻译方式")
	tt.Frame()
	if !tt.HasText("Read Frog 账号翻译") {
		t.Fatalf("expected Read Frog 账号翻译 restored, texts=%q", tt.Texts())
	}
}

func TestReadFrogCustomProviderBYOKAndCRUD(t *testing.T) {
	t.Parallel()
	var (
		mu       sync.Mutex
		authSeen []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		authSeen = append(authSeen, r.Header.Get("Authorization"))
		mu.Unlock()
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		sys := ""
		user := ""
		for _, m := range body.Messages {
			if m.Role == "system" {
				sys = m.Content
			} else if m.Role == "user" {
				user = m.Content
			}
		}
		var reply string
		switch {
		case strings.Contains(sys, "processes a video"):
			reply = "# 标题\n\n这是 BYOK 生成的 AI 视频总结第一段。\n\n第二段要点。"
		case strings.TrimSpace(user) == "OK":
			reply = "OK"
		default:
			reply = "[1]\n自定义接口译文一\n[2]\n自定义接口译文二"
		}
		b, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": reply}}},
		})
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	dir := t.TempDir()
	sf := filepath.Join(dir, "settings.json")
	s := &slot{
		v: dy.Video{
			ID:       "tt-byok-1",
			Desc:     "BYOK Subtitle Demo",
			PlayURL:  "https://example.com/byok.mp4",
			Duration: 40 * time.Second,
			Subtitles: []dy.SubtitleTrack{
				{Lang: "en", Label: "English", URL: "https://example.com/byok.vtt"},
			},
		},
		resume: 500 * time.Millisecond,
		subRawCues: []tiktok.SubtitleCue{
			{Start: 0, End: 2 * time.Second, Text: "Hello BYOK."},
			{Start: 2 * time.Second, End: 4 * time.Second, Text: "Second line."},
		},
		subLoadedURL: "https://example.com/byok.vtt",
		subTrack:     0,
		subPicked:    true,
	}
	p := &page{title: "For You", list: []*slot{s}, done: true}
	a := withRoots(&app{
		pages:        []*page{p},
		posted:       make(chan func(), 32),
		settingsFile: sf,
	})
	a.loadSettings(sf)
	installRFPluginForTest(t, a)
	a.initReadFrog()
	a.switchMode(modeTikTok)
	a.pages = []*page{p}
	// Signed out of Read Frog account: must work solely via BYOK provider.
	a.rf.session = readfrog.SessionData{}
	a.rf.cfg.AISegmentation = false
	a.rf.cfg.ContextAware = false
	a.rf.cfg.Platforms.TikTok = readfrog.PlatformAuto
	a.rfTouchConfig()

	tt := newTester(a)
	a.openReadFrogSettings()
	tt.Frame()

	// Add Provider via UI form & test connection.
	tvClickScrolled(t, a, tt, "添加自定义 API")
	tt.Frame()
	if !a.rf.provFormOpen {
		t.Fatal("expected custom provider form to open")
	}
	a.rf.provNameDraft = "MyBYOK"
	a.rf.provProtoDraft = readfrog.ProtocolOpenAICompat
	a.rf.provURLDraft = srv.URL + "/v1"
	a.rf.provKeyDraft = "sk-byok-1"
	a.rf.provModelDraft = "gpt-4o-mini"

	tvClickScrolled(t, a, tt, "测试连接")
	rfDrainPostedUntil(t, a, tt, 5*time.Second, func() bool {
		return !a.rf.provTesting && a.rf.provTestOK
	})
	if !strings.Contains(a.rf.provTestMsg, "OK") {
		t.Fatalf("unexpected test provider msg: %q", a.rf.provTestMsg)
	}

	tvClickScrolled(t, a, tt, "保存并启用")
	tt.Frame()
	if a.rf.provFormOpen || len(a.rf.providers) != 1 {
		t.Fatalf("expected 1 saved provider and form closed, open=%v provs=%+v", a.rf.provFormOpen, a.rf.providers)
	}
	p1ID := a.rf.providers[0].ID
	if a.rfConfig().ActiveProviderID != p1ID || !a.rfHasTranslationEngine() {
		t.Fatalf("expected p1 active without hosted login: active=%q hasEngine=%v", a.rfConfig().ActiveProviderID, a.rfHasTranslationEngine())
	}

	// Edit provider 1 (scroll back up since the provider row sits above the collapsed form).
	tt.Scroll(550, 200, 0, -600)
	tt.Frame()
	tvClickScrolled(t, a, tt, "编辑")
	tt.Frame()
	if a.rf.provEditID != p1ID {
		t.Fatalf("expected edit ID %q, got %q", p1ID, a.rf.provEditID)
	}
	a.rf.provNameDraft = "MyBYOK-v2"
	a.rf.provKeyDraft = "sk-byok-2"
	a.rf.provModelDraft = "gpt-4o"
	tvClickScrolled(t, a, tt, "保存并启用")
	tt.Frame()
	if a.rf.providers[0].Name != "MyBYOK-v2" || a.rf.providers[0].Model != "gpt-4o" {
		t.Fatalf("provider edit did not persist: %+v", a.rf.providers[0])
	}

	// Add second provider & switch between p2 and p1.
	a.rfBeginNewCustomProvider()
	a.rf.provNameDraft = "SecondBYOK"
	a.rf.provURLDraft = srv.URL + "/v1"
	a.rf.provKeyDraft = "sk-second"
	a.rf.provModelDraft = "deepseek-chat"
	if !a.rfSaveCustomProvider(true) {
		t.Fatal("failed saving second custom provider")
	}
	if len(a.rf.providers) != 2 || a.rfConfig().ActiveProviderID != a.rf.providers[1].ID {
		t.Fatalf("expected second provider active, got %q / %+v", a.rfConfig().ActiveProviderID, a.rf.providers)
	}
	p2ID := a.rf.providers[1].ID
	a.rfSelectProvider(p1ID)
	if cp := a.rfActiveCustomProvider(); cp == nil || cp.ID != p1ID || cp.APIKey != "sk-byok-2" {
		t.Fatalf("expected switched back to p1, got %+v", cp)
	}

	// Translate TikTok subtitles & generate AI video summary without Read Frog login.
	a.settingsOpen = false
	a.rfTranslateTTCues(s, s.subLoadedURL, s.subRawCues, "en", true)
	rfDrainPostedUntil(t, a, tt, 5*time.Second, func() bool {
		return !s.subTranslating && len(s.subTransCues) == 2 && s.subTransCues[1].Text == "自定义接口译文二"
	})
	if !tt.HasText("自定义接口译文一") {
		t.Fatalf("expected BYOK translated cue rendered, texts=%q", tt.Texts())
	}

	a.rfOpenVideoSummary("tiktok", s.v.ID, s.v.Desc, ttCuesToRaw(s.subRawCues))
	rfDrainPostedUntil(t, a, tt, 5*time.Second, func() bool {
		return !a.rf.summaryLoading && strings.Contains(a.rf.summaryText, "第一段")
	})
	if !tt.HasText("这是 BYOK 生成的 AI 视频总结第一段。") || tt.HasText("# 标题") {
		t.Fatalf("unexpected BYOK video summary UI text: %q", tt.Texts())
	}
	a.rfCloseSummaryDialog()

	mu.Lock()
	sawAuth := append([]string(nil), authSeen...)
	mu.Unlock()
	foundUpdatedKey := false
	for _, h := range sawAuth {
		if h == "Bearer sk-byok-2" {
			foundUpdatedKey = true
			break
		}
	}
	if !foundUpdatedKey {
		t.Fatalf("expected mock server to receive Bearer sk-byok-2, saw=%v", sawAuth)
	}

	// Delete both providers and verify disk persistence & fallback to no active engine.
	a.rfDeleteCustomProvider(p1ID)
	if a.rfConfig().ActiveProviderID != "" || a.rfHasTranslationEngine() {
		t.Fatalf("expected active provider cleared when deleted, active=%q hasEngine=%v", a.rfConfig().ActiveProviderID, a.rfHasTranslationEngine())
	}
	a.rfDeleteCustomProvider(p2ID)
	loadedProvs, err := readfrog.LoadProviders(dir)
	if err != nil || len(loadedProvs) != 0 {
		t.Fatalf("expected 0 providers persisted after deletion, got %+v, %v", loadedProvs, err)
	}
}

func TestReadFrogFullConfigPersistenceRoundTrip(t *testing.T) {
	t.Parallel()
	sf := filepath.Join(t.TempDir(), "settings.json")
	falseVal := false

	a := &app{settingsFile: sf}
	a.rf.cfg = readfrog.SubtitleConfig{
		PluginEnabled:      &falseVal,
		ActiveProviderID:   "custom-oai-1",
		AutoTranslate:      true,
		CloudTranscribe:    false,
		AISegmentation:     true,
		ContextAware:       true,
		FilterNoise:        &falseVal,
		TargetLang:         "ja",
		PromptPreset:       readfrog.PromptPrecisionRewrite,
		CustomSystemPrompt: "Custom Sys {{targetLanguage}}",
		CustomUserPrompt:   "Custom User {{webTitle}} {{videoSummary}} {{input}}",
		GlossaryEnabled:    true,
		Glossary: []readfrog.GlossaryTerm{
			{Source: "Read Frog", KeepOriginal: true},
			{Source: "Transformer", Target: "变换器"},
		},
		Platforms: readfrog.PlatformModes{
			YouTube:  readfrog.PlatformAuto,
			Bilibili: readfrog.PlatformOff,
			TikTok:   readfrog.PlatformManual,
		},
		BatchMaxItems:     12,
		BatchMaxChars:     2400,
		Concurrency:       5,
		RequestRate:       12,
		RequestTimeoutSec: 60,
		LookAheadSec:      120,
		Style:             readfrog.DefaultSubtitleConfig().Style,
	}
	a.rfTouchConfig()
	if err := a.flushSettings(); err != nil {
		t.Fatalf("flushSettings(precision-rewrite): %v", err)
	}

	b := &app{}
	b.loadSettings(sf)
	got := b.rfConfig()
	if got.IsPluginEnabled() {
		t.Fatal("expected PluginEnabled=false to round-trip")
	}
	if got.IsFilterNoise() {
		t.Fatal("expected FilterNoise=false to round-trip")
	}
	if got.ActiveProviderID != "custom-oai-1" || got.PromptPreset != readfrog.PromptPrecisionRewrite {
		t.Fatalf("ActiveProviderID/PromptPreset mismatch: %+v", got)
	}
	if !got.GlossaryEnabled || len(got.Glossary) != 2 || !got.Glossary[0].KeepOriginal || got.Glossary[1].Target != "变换器" {
		t.Fatalf("Glossary mismatch: %+v", got.Glossary)
	}
	if got.Platforms.YouTube != readfrog.PlatformAuto || got.Platforms.Bilibili != readfrog.PlatformOff || got.Platforms.TikTok != readfrog.PlatformManual {
		t.Fatalf("Platforms mismatch: %+v", got.Platforms)
	}
	if got.Concurrency != 5 || got.RequestRate != 12 || got.RequestTimeoutSec != 60 || got.LookAheadSec != 120 || got.BatchMaxItems != 12 || got.BatchMaxChars != 2400 {
		t.Fatalf("Scheduler/batch params mismatch: %+v", got)
	}
	if got.CustomSystemPrompt != "Custom Sys {{targetLanguage}}" || got.CustomUserPrompt != "Custom User {{webTitle}} {{videoSummary}} {{input}}" {
		t.Fatalf("Custom prompt fields mismatch: %q / %q", got.CustomSystemPrompt, got.CustomUserPrompt)
	}

	// Verify PromptCustom + PluginEnabled=true round-trip as well.
	trueVal := true
	b.rf.cfg.PluginEnabled = &trueVal
	b.rf.cfg.PromptPreset = readfrog.PromptCustom
	b.rfTouchConfig()
	b.settingsFile = sf
	if err := b.flushSettings(); err != nil {
		t.Fatalf("flushSettings(custom): %v", err)
	}
	c := &app{}
	c.loadSettings(sf)
	got2 := c.rfConfig()
	if !got2.IsPluginEnabled() || got2.PromptPreset != readfrog.PromptCustom {
		t.Fatalf("expected PluginEnabled=true + PromptCustom, got enabled=%v preset=%q", got2.IsPluginEnabled(), got2.PromptPreset)
	}
}

func TestReadFrogDiskCacheHitAndClear(t *testing.T) {
	t.Parallel()
	var rpcCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rpcCalls.Add(1)
		b, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "[1]\n缓存第一句\n[2]\n缓存第二句"}}},
		})
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	dir := t.TempDir()
	sf := filepath.Join(dir, "settings.json")
	prov := readfrog.CustomProvider{
		ID:       "cache-oai",
		Name:     "CacheOAI",
		Protocol: readfrog.ProtocolOpenAICompat,
		BaseURL:  srv.URL + "/v1",
		APIKey:   "sk-cache",
		Model:    "gpt-4o-mini",
	}

	makeApp := func() (*app, *slot, *ui.Tester) {
		s := &slot{
			v: dy.Video{
				ID:       "tt-cache-1",
				Desc:     "Cache Demo",
				PlayURL:  "https://example.com/cache.mp4",
				Duration: 30 * time.Second,
				Subtitles: []dy.SubtitleTrack{
					{Lang: "en", Label: "English", URL: "https://example.com/cache.vtt"},
				},
			},
			subRawCues: []tiktok.SubtitleCue{
				{Start: 0, End: 2 * time.Second, Text: "Cache line one."},
				{Start: 2 * time.Second, End: 4 * time.Second, Text: "Cache line two."},
			},
			subLoadedURL: "https://example.com/cache.vtt",
			subTrack:     0,
			subPicked:    true,
		}
		p := &page{title: "For You", list: []*slot{s}, done: true}
		a := withRoots(&app{
			pages:        []*page{p},
			posted:       make(chan func(), 32),
			settingsFile: sf,
		})
		installRFPluginForTest(t, a)
		a.switchMode(modeTikTok)
		a.pages = []*page{p}
		a.rf.providers = []readfrog.CustomProvider{prov}
		a.rf.cfg = readfrog.DefaultSubtitleConfig()
		a.rf.cfg.ActiveProviderID = prov.ID
		a.rf.cfg.AISegmentation = false
		a.rf.cfg.ContextAware = false
		a.rf.cfg.Platforms.TikTok = readfrog.PlatformAuto
		a.rfTouchConfig()
		return a, s, newTester(a)
	}

	// 1. First translation writes disk cache under <profileDir>/readfrog-cache.
	a1, s1, tt1 := makeApp()
	a1.rfTranslateTTCues(s1, s1.subLoadedURL, s1.subRawCues, "en", true)
	rfDrainPostedUntil(t, a1, tt1, 5*time.Second, func() bool {
		return !s1.subTranslating && len(s1.subTransCues) == 2 && s1.subTransCues[1].Text == "缓存第二句"
	})
	if rpcCalls.Load() != 1 {
		t.Fatalf("expected 1 RPC call on cold cache, got %d", rpcCalls.Load())
	}
	cacheDir := filepath.Join(dir, "readfrog-cache")
	if fi, err := os.Stat(cacheDir); err != nil || !fi.IsDir() {
		t.Fatalf("expected %s directory created: %v", cacheDir, err)
	}
	if cnt, sz := readfrog.CacheStats(dir); cnt != 1 || sz <= 0 {
		t.Fatalf("expected 1 disk cache file, got cnt=%d size=%d", cnt, sz)
	}

	// 2. Second translation on a fresh app (no in-memory cache) hits disk cache with 0 RPC calls.
	rpcCalls.Store(0)
	a2, s2, tt2 := makeApp()
	a2.rfTranslateTTCues(s2, s2.subLoadedURL, s2.subRawCues, "en", true)
	rfDrainPostedUntil(t, a2, tt2, 5*time.Second, func() bool {
		return !s2.subTranslating && len(s2.subTransCues) == 2 && s2.subTransCues[1].Text == "缓存第二句"
	})
	if rpcCalls.Load() != 0 {
		t.Fatalf("expected 0 RPC calls on disk cache hit, got %d", rpcCalls.Load())
	}

	// 3. Clearing disk cache empties <profileDir>/readfrog-cache.
	a2.rfClearDiskCache()
	if cnt, sz := readfrog.CacheStats(dir); cnt != 0 || sz != 0 {
		t.Fatalf("expected empty cache after rfClearDiskCache, got cnt=%d size=%d", cnt, sz)
	}
	if _, err := os.Stat(cacheDir); !os.IsNotExist(err) {
		t.Fatalf("expected cache directory removed, stat err=%v", err)
	}
}

func TestReadFrogSummaryDialogAndDiskCache(t *testing.T) {
	t.Parallel()
	var sumCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := sumCalls.Add(1)
		b, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": fmt.Sprintf("# Ignored\n\n第 %d 次摘要第一段。\n\n核心要点第二段。", n)}}},
		})
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	sf := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{
		pages:        []*page{stub("推荐", 1)},
		posted:       make(chan func(), 16),
		settingsFile: sf,
	})
	installRFPluginForTest(t, a)
	a.rf.providers = []readfrog.CustomProvider{{
		ID:       "sum-oai",
		Name:     "SumOAI",
		Protocol: readfrog.ProtocolOpenAICompat,
		BaseURL:  srv.URL + "/v1",
		APIKey:   "sk-sum",
		Model:    "gpt-4o-mini",
	}}
	a.rf.cfg = readfrog.DefaultSubtitleConfig()
	a.rf.cfg.ActiveProviderID = "sum-oai"
	a.rfTouchConfig()

	tt := newTester(a)
	cues := []readfrog.RawCue{
		{StartMs: 0, EndMs: 2000, Text: "Introduction to Go."},
		{StartMs: 2000, EndMs: 5000, Text: "Concurrency primitives."},
	}

	// First open triggers async summary generation and persists to disk cache.
	a.rfOpenVideoSummary("youtube", "vid-sum-1", "Go Concurrency", cues)
	tt.Frame()
	if !a.rf.summaryOpen || !tt.HasText("AI 视频总结") || !tt.HasText("正在结合全片字幕生成 AI 视频总结…") {
		t.Fatalf("expected summary loading dialog, open=%v texts=%q", a.rf.summaryOpen, tt.Texts())
	}
	rfDrainPostedUntil(t, a, tt, 5*time.Second, func() bool {
		return !a.rf.summaryLoading && strings.Contains(a.rf.summaryText, "第 1 次摘要第一段。")
	})
	if !tt.HasText("第 1 次摘要第一段。") || !tt.HasText("核心要点第二段。") {
		t.Fatalf("expected summary text rendered, texts=%q", tt.Texts())
	}
	if sumCalls.Load() != 1 {
		t.Fatalf("expected 1 summary API call, got %d", sumCalls.Load())
	}

	// Close & reopen hits disk cache without a new API request.
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("click close summary dialog: %v", err)
	}
	tt.Frame()
	if a.rf.summaryOpen {
		t.Fatal("expected summary dialog closed")
	}

	a.rfOpenVideoSummary("youtube", "vid-sum-1", "Go Concurrency", cues)
	tt.Frame()
	if a.rf.summaryLoading || !tt.HasText("第 1 次摘要第一段。") {
		t.Fatalf("expected instant disk-cached summary on reopen, loading=%v texts=%q", a.rf.summaryLoading, tt.Texts())
	}
	if sumCalls.Load() != 1 {
		t.Fatalf("expected summary disk cache hit (1 call total), got %d", sumCalls.Load())
	}

	// Regenerate button forces a fresh API request.
	if err := tt.Click("重新生成"); err != nil {
		t.Fatalf("click 重新生成: %v", err)
	}
	rfDrainPostedUntil(t, a, tt, 5*time.Second, func() bool {
		return !a.rf.summaryLoading && strings.Contains(a.rf.summaryText, "第 2 次摘要第一段。")
	})
	if sumCalls.Load() != 2 || !tt.HasText("第 2 次摘要第一段。") {
		t.Fatalf("expected regenerated summary (2 calls), calls=%d texts=%q", sumCalls.Load(), tt.Texts())
	}
}

func TestReadFrogShortcutAltC(t *testing.T) {
	t.Parallel()
	s := &slot{
		v: dy.Video{
			ID:       "tt-altc-1",
			PlayURL:  "https://example.com/altc.mp4",
			Duration: 30 * time.Second,
			Subtitles: []dy.SubtitleTrack{
				{Lang: "en", Label: "English", URL: "https://example.com/altc.vtt"},
			},
		},
		resume: 1 * time.Second,
		subRawCues: []tiktok.SubtitleCue{
			{Start: 0, End: 5 * time.Second, Text: "Shortcut toggle cue"},
		},
		subLoadedURL: "https://example.com/altc.vtt",
		subTrack:     0,
		subPicked:    true,
	}
	p := &page{title: "For You", list: []*slot{s}, done: true}
	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 16)})
	installRFPluginForTest(t, a)
	a.switchMode(modeTikTok)
	a.pages = []*page{p}
	a.rfTouchConfig()

	tt := newTester(a)
	tt.Frame()
	if a.subtitlesOff || !tt.HasText("Shortcut toggle cue") {
		t.Fatalf("expected initial subtitle visible, subtitlesOff=%v texts=%q", a.subtitlesOff, tt.Texts())
	}

	// Alt+C hides current subtitles.
	tt.Key(ui.Alt, ui.KeyC)
	tt.Frame()
	if !a.subtitlesOff || tt.HasText("Shortcut toggle cue") {
		t.Fatalf("expected Alt+C to hide subtitles, subtitlesOff=%v texts=%q", a.subtitlesOff, tt.Texts())
	}

	// Second Alt+C restores subtitles.
	tt.Key(ui.Alt, ui.KeyC)
	tt.Frame()
	if a.subtitlesOff || !tt.HasText("Shortcut toggle cue") {
		t.Fatalf("expected second Alt+C to restore subtitles, subtitlesOff=%v texts=%q", a.subtitlesOff, tt.Texts())
	}

	// When Read Frog plugin is disabled, Alt+C is inactive.
	a.setRFPluginEnabled(false)
	tt.Key(ui.Alt, ui.KeyC)
	tt.Frame()
	if a.subtitlesOff {
		t.Fatal("expected Alt+C ignored when Read Frog plugin is disabled")
	}
}

// Not parallel: setDownloadDir mutates process-wide custom download directory.
func TestReadFrogExportSRTThreeModes(t *testing.T) {
	dlDir := t.TempDir()
	setDownloadDir(dlDir)
	t.Cleanup(func() { setDownloadDir("") })

	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 8)})
	installRFPluginForTest(t, a)
	a.rf.cfg = readfrog.DefaultSubtitleConfig()
	a.rf.cfg.Style.TranslationPosition = readfrog.PosAbove
	a.rfTouchConfig()

	cues := []readfrog.SRTCue{
		{Start: 0, End: 2 * time.Second, Text: "Hello Read Frog", Translated: "你好陪读蛙"},
		{Start: 2 * time.Second, End: 4 * time.Second, Text: "Second line", Translated: "第二行"},
	}

	origPath := a.rfExportSRTMode("Demo/Video?", "vid-srt-1", cues, readfrog.SRTModeOriginal)
	if !strings.HasSuffix(origPath, "-original.srt") || filepath.Dir(origPath) != dlDir {
		t.Fatalf("unexpected original SRT path: %q", origPath)
	}
	origBytes, err := os.ReadFile(origPath)
	if err != nil {
		t.Fatalf("read original SRT: %v", err)
	}
	if !strings.Contains(string(origBytes), "Hello Read Frog") || strings.Contains(string(origBytes), "你好陪读蛙") {
		t.Fatalf("unexpected original SRT content: %q", string(origBytes))
	}

	trPath := a.rfExportSRTMode("Demo/Video?", "vid-srt-1", cues, readfrog.SRTModeTranslated)
	if !strings.HasSuffix(trPath, "-translated.srt") || filepath.Dir(trPath) != dlDir {
		t.Fatalf("unexpected translated SRT path: %q", trPath)
	}
	trBytes, err := os.ReadFile(trPath)
	if err != nil {
		t.Fatalf("read translated SRT: %v", err)
	}
	if !strings.Contains(string(trBytes), "你好陪读蛙") || strings.Contains(string(trBytes), "Hello Read Frog") {
		t.Fatalf("unexpected translated SRT content: %q", string(trBytes))
	}

	biPath := a.rfExportSRTMode("Demo/Video?", "vid-srt-1", cues, readfrog.SRTModeBilingual)
	if !strings.HasSuffix(biPath, "-bilingual.srt") || filepath.Dir(biPath) != dlDir {
		t.Fatalf("unexpected bilingual SRT path: %q", biPath)
	}
	biBytes, err := os.ReadFile(biPath)
	if err != nil {
		t.Fatalf("read bilingual SRT: %v", err)
	}
	if !strings.Contains(string(biBytes), "你好陪读蛙\nHello Read Frog") {
		t.Fatalf("expected bilingual SRT with translationAbove=true, got: %q", string(biBytes))
	}
}

func TestReadFrogLayeredPopoverFullFlow(t *testing.T) {
	t.Parallel()
	s := &slot{
		v: dy.Video{
			ID:       "tt-popover-flow",
			Desc:     "Layered Popover Test",
			PlayURL:  "https://example.com/pop.mp4",
			Duration: 60 * time.Second,
			Subtitles: []dy.SubtitleTrack{
				{Lang: "en", Label: "English", URL: "https://example.com/pop.vtt"},
			},
		},
		resume: 1 * time.Second,
		subRawCues: []tiktok.SubtitleCue{
			{Start: 0, End: 5 * time.Second, Text: "Popover Cue"},
		},
		subTransCues: []tiktok.SubtitleCue{
			{Start: 0, End: 5 * time.Second, Text: "弹窗测试字幕"},
		},
		subLoadedURL: "https://example.com/pop.vtt",
		subTrack:     0,
		subPicked:    true,
	}
	p := &page{title: "For You", list: []*slot{s}, done: true}
	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 16)})
	installRFPluginForTest(t, a)
	a.switchMode(modeTikTok)
	a.pages = []*page{p}
	a.rf.session = readfrog.SessionData{SessionToken: "tok_pop_flow"}
	a.rfEnableDefaultsOnLogin()

	tt := newTester(a)
	tt.Frame()

	// 1. Open main menu & verify no "学习".
	if err := tt.Click("字幕：中文字幕"); err != nil {
		t.Fatalf("open subtitle popover: %v", err)
	}
	tt.Frame()
	if tt.HasText("学习") {
		t.Fatalf("forbidden item 学习 appeared in main menu: %q", tt.Texts())
	}
	for _, want := range []string{"Read Frog 视频字幕", "AI 视频总结", "下载字幕", "字幕设置"} {
		if !tt.HasText(want) {
			t.Fatalf("main menu missing %q: %q", want, tt.Texts())
		}
	}

	// 2. Enter 下载字幕 & return to main menu.
	if err := tt.Click("下载字幕"); err != nil {
		t.Fatalf("enter 下载字幕: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"下载原字幕", "下载翻译字幕", "下载双语字幕"} {
		if !tt.HasText(want) {
			t.Fatalf("download menu missing %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("返回主菜单"); err != nil {
		t.Fatalf("back from download menu: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Read Frog 视频字幕") || !tt.HasText("字幕设置") {
		t.Fatalf("expected back at main menu, texts=%q", tt.Texts())
	}

	// 3. Enter 字幕设置 & toggle display type / translation position / auto-enable / blur translation.
	if err := tt.Click("字幕设置"); err != nil {
		t.Fatalf("enter 字幕设置: %v", err)
	}
	tt.Frame()
	if err := tt.Click("双语字幕"); err != nil {
		t.Fatalf("cycle display mode to translationOnly: %v", err)
	}
	tt.Frame()
	if a.rfConfig().Style.DisplayMode != readfrog.DisplayTranslationOnly {
		t.Fatalf("expected DisplayTranslationOnly, got %q", a.rfConfig().Style.DisplayMode)
	}
	if err := tt.Click("仅译文"); err != nil {
		t.Fatalf("cycle display mode to originalOnly: %v", err)
	}
	tt.Frame()
	if a.rfConfig().Style.DisplayMode != readfrog.DisplayOriginalOnly {
		t.Fatalf("expected DisplayOriginalOnly, got %q", a.rfConfig().Style.DisplayMode)
	}

	if err := tt.Click("原文下方"); err != nil {
		t.Fatalf("toggle translation position: %v", err)
	}
	tt.Frame()
	if a.rfConfig().Style.TranslationPosition != readfrog.PosAbove {
		t.Fatalf("expected PosAbove, got %q", a.rfConfig().Style.TranslationPosition)
	}

	if err := tt.Click("在 TikTok 上自动开启"); err != nil {
		t.Fatalf("toggle TikTok auto-enable: %v", err)
	}
	tt.Frame()
	if a.rfConfig().PlatformMode("tiktok") != readfrog.PlatformManual {
		t.Fatalf("expected PlatformManual after toggle, got %q", a.rfConfig().PlatformMode("tiktok"))
	}

	if err := tt.Click("模糊译文"); err != nil {
		t.Fatalf("toggle blur translation: %v", err)
	}
	tt.Frame()
	if !a.rfConfig().Style.BlurTranslation {
		t.Fatal("expected BlurTranslation enabled")
	}

	// 4. Enter 字幕样式 & adjust bgOpacity / fontSize / color / font / fontWeight and reset.
	if err := tt.Click("字幕样式"); err != nil {
		t.Fatalf("enter 字幕样式: %v", err)
	}
	tt.Frame()

	// Adjust 背景透明度 slider (SliderBase sits Gap(4)+9px below its label row).
	bgLbl, ok := tt.Find("背景透明度")
	if !ok {
		t.Fatalf("missing 背景透明度 slider in style page: %q", tt.Texts())
	}
	tt.ClickAt(bgLbl.X+24, bgLbl.Y+bgLbl.H+12)
	tt.Frame()
	if a.rfConfig().Style.BgOpacity == 75 {
		t.Fatalf("expected BgOpacity changed from 75 via slider click, still %d", a.rfConfig().Style.BgOpacity)
	}
	if err := tt.Click("重置通用设置"); err != nil {
		t.Fatalf("click 重置通用设置: %v", err)
	}
	tt.Frame()
	if a.rfConfig().Style.BgOpacity != 75 {
		t.Fatalf("expected BgOpacity reset to 75, got %d", a.rfConfig().Style.BgOpacity)
	}

	// Helper to scroll within the style card scroll area until the target is inside the visible scroll viewport.
	hdrBox, _ := tt.Find("字幕样式")
	subBtnBox, _ := tt.Find("字幕：中文字幕")
	scrollTop := hdrBox.Y + hdrBox.H + 4
	scrollBottom := subBtnBox.Y - 12
	if scrollBottom <= scrollTop {
		scrollBottom = scrollTop + 320
	}
	scrollStyleTo := func(label string, extraBottom float32) ui.Rect {
		sx, sy := hdrBox.X+60, (scrollTop+scrollBottom)/2
		for range 30 {
			if box, ok := tt.Find(label); ok {
				if box.Y >= scrollTop && box.Y+box.H+extraBottom <= scrollBottom {
					return box
				}
				if box.Y < scrollTop {
					tt.Scroll(sx, sy, 0, -40)
					tt.Frame()
					continue
				}
			}
			tt.Scroll(sx, sy, 0, 40)
			tt.Frame()
		}
		curBox, curOk := tt.Find(label)
		t.Fatalf("could not scroll style widget %q into [%v, %v] (cur=%v/%+v), texts=%q", label, scrollTop, scrollBottom, curOk, curBox, tt.Texts())
		return ui.Rect{}
	}

	// Adjust 主字幕 font size, color, font family, weight, then reset.
	sizeLbl := scrollStyleTo("字体大小", 22)
	tt.ClickAt(sizeLbl.X+200, sizeLbl.Y+sizeLbl.H+12)
	tt.Frame()
	if a.rfConfig().Style.Main.FontScale == 100 {
		t.Fatalf("expected Main.FontScale changed via slider, still %d", a.rfConfig().Style.Main.FontScale)
	}

	_ = scrollStyleTo("原文颜色：暖黄", 4)
	if err := tt.Click("原文颜色：暖黄"); err != nil {
		t.Fatalf("click 原文颜色：暖黄: %v", err)
	}
	tt.Frame()
	if a.rfConfig().Style.Main.Color != "#FDE047" {
		t.Fatalf("expected Main.Color #FDE047, got %q", a.rfConfig().Style.Main.Color)
	}

	_ = scrollStyleTo("系统默认", 0)
	if err := tt.Click("系统默认"); err != nil {
		t.Fatalf("cycle Main.FontFamily: %v", err)
	}
	tt.Frame()
	if a.rfConfig().Style.Main.FontFamily == "system" {
		t.Fatalf("expected Main.FontFamily cycled from system, still %q", a.rfConfig().Style.Main.FontFamily)
	}

	weightLbl := scrollStyleTo("字体粗细", 22)
	tt.ClickAt(weightLbl.X+200, weightLbl.Y+weightLbl.H+12)
	tt.Frame()
	if a.rfConfig().Style.Main.FontWeight == 400 {
		t.Fatalf("expected Main.FontWeight changed from 400, still %d", a.rfConfig().Style.Main.FontWeight)
	}

	// Scroll back up to reset Main subtitle style, then check Translation card reset too.
	_ = scrollStyleTo("重置主字幕样式", 4)
	if err := tt.Click("重置主字幕样式"); err != nil {
		t.Fatalf("click 重置主字幕样式: %v", err)
	}
	tt.Frame()
	defMain := readfrog.DefaultSubtitleConfig().Style.Main
	if a.rfConfig().Style.Main != defMain {
		t.Fatalf("expected Main style reset to default %+v, got %+v", defMain, a.rfConfig().Style.Main)
	}

	// Scroll down to 翻译字幕 color + reset.
	_ = scrollStyleTo("译文颜色：天蓝", 4)
	if err := tt.Click("译文颜色：天蓝"); err != nil {
		t.Fatalf("click 译文颜色：天蓝: %v", err)
	}
	tt.Frame()
	if a.rfConfig().Style.Translation.Color != "#7DD3FC" {
		t.Fatalf("expected Translation.Color #7DD3FC, got %q", a.rfConfig().Style.Translation.Color)
	}
	_ = scrollStyleTo("重置翻译字幕样式", 4)
	if err := tt.Click("重置翻译字幕样式"); err != nil {
		t.Fatalf("click 重置翻译字幕样式: %v", err)
	}
	tt.Frame()
	if a.rfConfig().Style.Translation.Color != "#FFFFFF" {
		t.Fatalf("expected Translation.Color reset to #FFFFFF, got %q", a.rfConfig().Style.Translation.Color)
	}

	// Return from 字幕样式 back to 字幕设置.
	if err := tt.Click("返回字幕设置"); err != nil {
		t.Fatalf("click 返回字幕设置: %v", err)
	}
	tt.Frame()
	if !tt.HasText("字幕显示类型") || !tt.HasText("更多设置…") {
		t.Fatalf("expected back on 字幕设置 page, texts=%q", tt.Texts())
	}
}

func TestReadFrogHTTPClientReuseAndFastRegularSubtitles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sf := filepath.Join(dir, "settings.json")

	// 1. rfHTTPClient reuses shared *http.Client + Transport pool and rebuilds only when proxy changes.
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 32), settingsFile: sf})
	hc1 := a.rfHTTPClient()
	hc2 := a.rfHTTPClient()
	if hc1 == nil || hc1 != hc2 {
		t.Fatalf("expected shared *http.Client reused for identical proxy, got %p vs %p", hc1, hc2)
	}
	if tr, ok := hc1.Transport.(*http.Transport); ok {
		if tr.MaxIdleConns != 64 || tr.MaxIdleConnsPerHost != 16 || tr.MaxConnsPerHost != 16 || !tr.ForceAttemptHTTP2 {
			t.Fatalf("unexpected transport pool config: %+v", tr)
		}
	}
	a.proxyURL = "http://127.0.0.1:7890"
	hc3 := a.rfHTTPClient()
	hc4 := a.rfHTTPClient()
	if hc3 == hc1 || hc3 != hc4 {
		t.Fatalf("expected *http.Client rebuilt on proxy change and then reused, hc1=%p hc3=%p hc4=%p", hc1, hc3, hc4)
	}
	a.proxyURL = ""

	// 2. Regular sentence-level subtitles skip AI segmentation RPC and persist seg/ctxsum/tr caches independently.
	var segCalls, summaryCalls, transCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			JSON struct {
				Instructions []string `json:"instructions"`
				Prompt       string   `json:"prompt"`
			} `json:"json"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		w.Header().Set("Content-Type", "text/event-stream")
		writeDelta := func(txt string) {
			payload, _ := json.Marshal(map[string]any{"json": map[string]any{"type": "text-delta", "text": txt}})
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload)
			fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"finish\"}}\n\n")
		}
		switch r.URL.Path {
		case readfrog.ORPCPrefix + "/hostedAi/videoSubtitles/streamSegmentation":
			segCalls.Add(1)
			writeDelta("WEBVTT\n\n0 --> 2000\nUnexpected.\n")
		case readfrog.ORPCPrefix + "/hostedAi/videoSubtitles/streamText":
			joined := strings.Join(env.JSON.Instructions, "\n")
			if strings.Contains(joined, "Summarize the following article") {
				summaryCalls.Add(1)
				writeDelta("Regular sentence demo summary.")
				return
			}
			transCalls.Add(1)
			var out []string
			for _, ln := range strings.Split(env.JSON.Prompt, "\n") {
				if strings.HasPrefix(ln, "[") && strings.HasSuffix(ln, "]") {
					out = append(out, ln, "译文"+ln)
				}
			}
			if len(out) == 0 {
				writeDelta("单行译文")
			} else {
				writeDelta(strings.Join(out, "\n"))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	regularCues := []tiktok.SubtitleCue{
		{Start: 0, End: 2 * time.Second, Text: "This is sentence one."},
		{Start: 2 * time.Second, End: 4 * time.Second, Text: "This is sentence two."},
		{Start: 4 * time.Second, End: 6 * time.Second, Text: "This is sentence three."},
		{Start: 6 * time.Second, End: 8 * time.Second, Text: "This is sentence four."},
		{Start: 8 * time.Second, End: 10 * time.Second, Text: "This is sentence five."},
		{Start: 10 * time.Second, End: 12 * time.Second, Text: "This is sentence six."},
	}

	s1 := &slot{
		v: dy.Video{
			ID:       "tt-fast-reg-1",
			Desc:     "Fast Regular Subtitles",
			PlayURL:  "https://example.com/reg.mp4",
			Duration: 30 * time.Second,
			Subtitles: []dy.SubtitleTrack{
				{Lang: "en", Label: "English", URL: "https://example.com/reg.vtt"},
			},
		},
		subRawCues:   regularCues,
		subLoadedURL: "https://example.com/reg.vtt",
		subTrack:     0,
		subPicked:    true,
	}
	p1 := &page{title: "For You", list: []*slot{s1}, done: true}
	a1 := withRoots(&app{pages: []*page{p1}, posted: make(chan func(), 32), settingsFile: sf})
	installRFPluginForTest(t, a1)
	a1.switchMode(modeTikTok)
	a1.pages = []*page{p1}
	a1.rf.session = readfrog.SessionData{SessionToken: "tok_fast_reg"}
	a1.rf.cfg = readfrog.DefaultSubtitleConfig()
	a1.rf.cfg.AISegmentation = true
	a1.rf.cfg.ContextAware = true
	a1.rf.cfg.Platforms.TikTok = readfrog.PlatformAuto
	a1.rfTouchConfig()

	setRFTestClient(t, a1, readfrog.NewClient(srv.URL, "tok_fast_reg", srv.Client()))
	tt1 := newTester(a1)
	a1.rfTranslateTTCues(s1, s1.subLoadedURL, s1.subRawCues, "en", true)
	rfDrainPostedUntil(t, a1, tt1, 5*time.Second, func() bool {
		return !s1.subTranslating && len(s1.subTransCues) == 6 && strings.HasPrefix(s1.subTransCues[5].Text, "译文[")
	})
	if segCalls.Load() != 0 {
		t.Fatalf("expected regular cues to skip AI segmentation RPC (0 calls), got %d", segCalls.Load())
	}
	if summaryCalls.Load() != 1 || transCalls.Load() < 1 {
		t.Fatalf("expected 1 summary + >=1 translate calls, got sum=%d tr=%d", summaryCalls.Load(), transCalls.Load())
	}

	// Verify seg-* and ctxsum-* and tr-* cache files exist on disk.
	cacheEntries, err := os.ReadDir(filepath.Join(dir, "readfrog-cache"))
	if err != nil {
		t.Fatalf("ReadDir readfrog-cache: %v", err)
	}
	var hasSeg, hasCtxSum, hasTr bool
	for _, e := range cacheEntries {
		switch {
		case strings.HasPrefix(e.Name(), "seg-"):
			hasSeg = true
		case strings.HasPrefix(e.Name(), "ctxsum-"):
			hasCtxSum = true
		case strings.HasPrefix(e.Name(), "tr-"):
			hasTr = true
			// Delete only tr-* so next run must re-translate while hitting seg-* and ctxsum-*.
			_ = os.Remove(filepath.Join(dir, "readfrog-cache", e.Name()))
		}
	}
	if !hasSeg || !hasCtxSum || !hasTr {
		t.Fatalf("expected seg/ctxsum/tr cache files, got seg=%v ctxsum=%v tr=%v", hasSeg, hasCtxSum, hasTr)
	}

	// Second run on a fresh app with tr-* removed should still skip segmentation AND reuse ctxsum-* (0 summary calls).
	s2 := &slot{
		v:            s1.v,
		subRawCues:   regularCues,
		subLoadedURL: s1.subLoadedURL,
		subTrack:     0,
		subPicked:    true,
	}
	p2 := &page{title: "For You", list: []*slot{s2}, done: true}
	a2 := withRoots(&app{pages: []*page{p2}, posted: make(chan func(), 32), settingsFile: sf})
	installRFPluginForTest(t, a2)
	a2.switchMode(modeTikTok)
	a2.pages = []*page{p2}
	a2.rf.session = readfrog.SessionData{SessionToken: "tok_fast_reg"}
	a2.rf.cfg = a1.rf.cfg
	a2.rfTouchConfig()
	setRFTestClient(t, a2, readfrog.NewClient(srv.URL, "tok_fast_reg", srv.Client()))
	tt2 := newTester(a2)
	a2.rfTranslateTTCues(s2, s2.subLoadedURL, s2.subRawCues, "en", true)
	rfDrainPostedUntil(t, a2, tt2, 5*time.Second, func() bool {
		return !s2.subTranslating && len(s2.subTransCues) == 6 && strings.HasPrefix(s2.subTransCues[5].Text, "译文[")
	})
	if segCalls.Load() != 0 {
		t.Fatalf("expected 0 segmentation calls on seg-* cache hit, got %d", segCalls.Load())
	}
	if summaryCalls.Load() != 1 {
		t.Fatalf("expected ctxsum-* disk cache hit (still 1 summary call total), got %d", summaryCalls.Load())
	}
}

func TestReadFrogPluginMarketInstallAndUninstall(t *testing.T) {
	bundle, ok := plugin.BuiltinBundle("readfrog")
	if !ok {
		t.Fatal("BuiltinBundle(readfrog) missing")
	}
	updManifest := strings.Replace(string(bundle.ManifestJSON), `"version": "1.0.0"`, `"version": "1.0.1"`, 1)
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	for rel, content := range bundle.Files {
		w, err := zw.Create("readfrog/" + rel)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	mw, err := zw.Create("readfrog/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mw.Write([]byte(updManifest)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	mdpBytes := zipBuf.Bytes()
	sum := sha256.Sum256(mdpBytes)
	wantSHA := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readfrog-1.0.1.mdp" {
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(mdpBytes)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	dir := t.TempDir()
	sf := filepath.Join(dir, "Douyin", "settings.json")
	if err := os.MkdirAll(filepath.Dir(sf), 0o700); err != nil {
		t.Fatal(err)
	}
	a := withRoots(&app{
		pages:  []*page{stub("推荐", 1)},
		posted: make(chan func(), 64),
	})
	a.loadSettings(sf)
	t.Cleanup(func() {
		a.pluginsClose()
		if a.pluginReg != nil {
			_ = a.pluginReg.Close()
		}
	})

	// 1. Fresh launch: Read Frog is preinstalled & enabled out-of-the-box and visible in sidebar.
	if !a.rfPluginInstalled() || !a.rfPluginEnabled() {
		t.Fatalf("expected Read Frog preinstalled & enabled initially, installed=%v enabled=%v", a.rfPluginInstalled(), a.rfPluginEnabled())
	}

	tt := newTester(a)
	tt.SetSize(1080, 760)
	a.openSettings(settingsPlugins)
	tt.Frame()
	if !slices.Contains(tt.Texts(), "Read Frog") {
		t.Fatalf("expected Read Frog sidebar tab on fresh launch: %q", tt.Texts())
	}

	// 2. Extension must stay isolated from top-bar media mode switcher and Hub sources.
	for _, m := range a.modes.ordered() {
		if m.isPlugin() && m.pluginID() == "readfrog" {
			t.Fatalf("extension plugin readfrog leaked into modeLayout.ordered()")
		}
	}
	if slices.Contains(a.allHubSources(), hub.Source("readfrog")) {
		t.Fatalf("extension plugin readfrog leaked into allHubSources()")
	}

	// 3. Filter to 功能扩展: 陪读蛙 shows 已安装 with 设置 / 自检 / 卸载 (no 打开).
	if err := tt.Click("功能扩展"); err != nil {
		t.Fatalf("click 功能扩展 filter: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("陪读蛙") || !tt.HasText("已安装") {
		t.Fatalf("expected preinstalled 陪读蛙 card, texts=%q", tt.Texts())
	}
	if !tt.HasText("设置") || !tt.HasText("自检") || !tt.HasText("卸载") || tt.HasText("打开") {
		t.Fatalf("expected extension buttons 设置/自检/卸载 without 打开, texts=%q", tt.Texts())
	}

	// 4. Verify ("自检") runs moejs extensionInfo/verifyExtension hooks cleanly.
	if err := tt.Click("自检"); err != nil {
		t.Fatalf("click 自检: %v", err)
	}
	sawVerifyToast := false
	rfDrainPostedUntil(t, a, tt, 5*time.Second, func() bool {
		if tt.HasText("校验通过") || strings.Contains(a.toast, "校验通过") {
			sawVerifyToast = true
		}
		return !a.pluginVerifying["readfrog"] && sawVerifyToast
	})

	// 5. Clicking 设置 opens Read Frog's dedicated settings tab.
	if err := tt.Click("配置 陪读蛙"); err != nil {
		t.Fatalf("click 设置 on readfrog card: %v", err)
	}
	tt.Frame()
	if a.settingsPage != settingsReadFrog {
		t.Fatalf("expected settingsReadFrog after clicking 设置, got %v", a.settingsPage)
	}

	// 6. Hot-update in Plugin Market: point seed item to v1.0.1 .mdp -> click 更新 -> upgrades live!
	a.openSettings(settingsPlugins)
	tt.Frame()
	a.ensurePluginMarketLoaded()
	for i := range a.pluginMarketItems {
		if a.pluginMarketItems[i].ID == "readfrog" {
			a.pluginMarketItems[i].Version = "1.0.1"
			a.pluginMarketItems[i].DownloadURL = srv.URL + "/readfrog-1.0.1.mdp"
			a.pluginMarketItems[i].SHA256 = wantSHA
		}
	}
	tt.Frame()
	if !tt.HasText("有更新") || !tt.HasText("更新") {
		t.Fatalf("expected 更新 badge/button for v1.0.1, texts=%q", tt.Texts())
	}
	if err := tt.Click("更新"); err != nil {
		t.Fatalf("click 更新 on readfrog: %v", err)
	}
	rfDrainPostedUntil(t, a, tt, 5*time.Second, func() bool {
		m, ok := a.ensurePluginRegistry().Manifest("readfrog")
		return ok && m.Version == "1.0.1" && !a.pluginInstalling["readfrog"]
	})
	if !a.rfPluginEnabled() {
		t.Fatal("expected rfPluginEnabled() true after hot-update")
	}

	// 7. Uninstalling via Plugin Market cleanly stops Read Frog and reverts to native translation.
	a.aiSub.cfg.TranslateMode = aisub.TranslateReadFrog
	if err := tt.Click("卸载"); err != nil {
		t.Fatalf("click 卸载 on readfrog: %v", err)
	}
	tt.Frame()
	if a.rfPluginInstalled() || a.rfPluginEnabled() {
		t.Fatalf("expected Read Frog uninstalled & disabled after 卸载")
	}
	if a.aiSub.cfg.TranslateMode != aisub.TranslateFree {
		t.Fatalf("expected TranslateMode reset to TranslateFree on uninstall, got %q", a.aiSub.cfg.TranslateMode)
	}
	if slices.Contains(tt.Texts(), "Read Frog") {
		t.Fatalf("unexpected Read Frog sidebar tab after uninstall: %q", tt.Texts())
	}
	if !tt.HasText("一键安装") {
		t.Fatalf("expected 一键安装 restored after uninstall: %q", tt.Texts())
	}

	// 8. Clicking 一键安装 re-installs v1.0.1 live from Plugin Market.
	if err := tt.Click("一键安装"); err != nil {
		t.Fatalf("click 一键安装 to reinstall readfrog: %v", err)
	}
	rfDrainPostedUntil(t, a, tt, 5*time.Second, func() bool {
		return a.rfPluginInstalled() && !a.pluginInstalling["readfrog"]
	})
	if !a.rfPluginEnabled() || !slices.Contains(tt.Texts(), "Read Frog") {
		t.Fatalf("expected Read Frog active and visible in sidebar after reinstall, enabled=%v texts=%q", a.rfPluginEnabled(), tt.Texts())
	}
}
