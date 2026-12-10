package readfrog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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

func TestSessionAndHostedStatus(t *testing.T) {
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
			_, _ = w.Write([]byte(`{"json":{"featureStatus":{"videoSubtitles":{"normal":{"accessAllowed":true,"available":true},"advance":{"accessAllowed":false,"available":false,"unavailableReason":"ultra_required","upgradeTo":"ultra"}}},"models":[{"id":"gpt-6-luna","name":"GPT-6 Luna","vendor":"openai","tier":"normal","available":true}],"creditPools":[{"periodKind":"weekly","usedPercent":25,"features":["videoSubtitles"]}]}}`))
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
	if len(st.Pools) != 1 || st.Pools[0].UsedPercent != 25 {
		t.Fatalf("unexpected pools: %+v", st.Pools)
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
				Model        string `json:"model"`
				Instructions string `json:"instructions"`
				Prompt       string `json:"prompt"`
			} `json:"json"`
		}
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if reqBody.JSON.Model != "gpt-6-luna" {
			t.Fatalf("model = %q, want gpt-6-luna", reqBody.JSON.Model)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"text-delta\",\"text\":\"```json\\n[\\\"你好\\\"\"}}\n\n")
		fmt.Fprint(w, "event: message\ndata: {\"json\":{\"type\":\"text-delta\",\"text\":\",\\\"世界\\\"]\\n```\"}}\n\n")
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
		SessionToken:  "better-auth.session_token=tok_store_1",
		Email:         "u@example.com",
		Name:          "User",
		SelectedModel: "gpt-6-luna",
	}
	if err := SaveSession(dir, in); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	got, err := LoadSession(dir)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if got.SessionToken != "tok_store_1" || got.SelectedModel != "gpt-6-luna" || got.Email != "u@example.com" {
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
