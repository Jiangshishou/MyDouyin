package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/aisub"
	"douyin/internal/bili"
	"douyin/internal/readfrog"
	"douyin/internal/yt"
)

func TestReadFrogSettingsRoundTripAndSessionSync(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sf := filepath.Join(dir, "settings.json")

	a := &app{settingsFile: sf}
	if err := readfrog.SaveSession(dir, readfrog.SessionData{
		SessionToken:  "better-auth.session_token=rf_tok_123",
		UserID:        "u1",
		Name:          "FrogUser",
		Email:         "frog@example.com",
		SelectedModel: "gpt-6-luna",
	}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	a.rf.session, _ = readfrog.LoadSession(dir)
	a.rf.subTranslate = true
	a.rf.cloudTranscribe = true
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
	if !next.rf.subTranslate || !next.rf.cloudTranscribe {
		t.Fatalf("readfrog settings did not round-trip: subTranslate=%v cloud=%v", next.rf.subTranslate, next.rf.cloudTranscribe)
	}
	if next.aiSub.cfg.TranslateMode != aisub.TranslateReadFrog || next.aiSub.cfg.ReadFrogToken != "rf_tok_123" || next.aiSub.cfg.ReadFrogModel != "gpt-6-luna" {
		t.Fatalf("aiSub Read Frog sync failed: %+v", next.aiSub.cfg)
	}
}

func TestReadFrogTranslateYTCuesAndBiliCues(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != readfrog.ORPCPrefix+"/hostedAi/videoSubtitles/streamText" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok_xyz" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"text-delta\",\"text\":\"[\\\"你好\\\",\\\"世界\\\"]\"}}\n\n")
		fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"finish\"}}\n\n")
	}))
	defer srv.Close()

	cl := readfrog.NewClient(srv.URL, "tok_xyz", srv.Client())

	ytCues := []yt.SubtitleCue{
		{Start: 0, End: 2 * time.Second, Text: "Hello"},
		{Start: 2 * time.Second, End: 4 * time.Second, Text: "World"},
	}
	gotYT, err := cl.TranslateLines(context.Background(), "zh-CN", "", nil, []string{ytCues[0].Text, ytCues[1].Text})
	if err != nil || len(gotYT) != 2 || gotYT[0] != "你好" || gotYT[1] != "世界" {
		t.Fatalf("TranslateLines YT = %#v, %v", gotYT, err)
	}

	biliCues := []bili.SubtitleCue{
		{From: 0, To: 2 * time.Second, Text: "Hello"},
		{From: 2 * time.Second, To: 4 * time.Second, Text: "World"},
	}
	for i, tr := range gotYT {
		biliCues[i].Text = tr + "\n" + biliCues[i].Text
	}
	if !strings.Contains(biliCues[0].Text, "你好\nHello") {
		t.Fatalf("unexpected bili bilingual cue: %q", biliCues[0].Text)
	}
}

func TestReadFrogLoginDialogPasteModeWithoutWindow(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	a.rfOpenLoginDialog()
	if !a.rf.loginOpen || !a.rf.pasteOpen {
		t.Fatalf("expected login dialog in paste mode without window, got open=%v paste=%v", a.rf.loginOpen, a.rf.pasteOpen)
	}
	tt := newTester(a)
	tt.Frame()
	if !tt.HasText("登录 Read Frog 账号") || !tt.HasText("确认登录") {
		t.Fatalf("login dialog missing expected controls: %q", tt.Texts())
	}
}
