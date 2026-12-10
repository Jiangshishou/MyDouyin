package readfrog

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultAPIURL     = "https://api.readfrog.app"
	DefaultWebsiteURL = "https://www.readfrog.app"
	DefaultLoginURL   = "https://www.readfrog.app/log-in"
	AuthBasePath      = "/api/identity"
	ORPCPrefix        = "/api/rpc"

	defaultPollInterval = 2 * time.Second
	maxErrorBodyBytes   = 4096
)

var (
	ErrUnauthorized   = errors.New("Read Frog 未登录或登录已过期，请重新登录")
	ErrQuotaExhausted = errors.New("Read Frog 额度已用尽")
	ErrTierRestricted = errors.New("当前 Read Frog 账号等级不支持该功能或模型，请升级方案或更换模型")
)

// AccountInfo describes the signed-in Read Frog user returned by /api/identity/get-session.
type AccountInfo struct {
	UserID    string `json:"userId"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

func (a AccountInfo) DisplayName() string {
	if s := strings.TrimSpace(a.Name); s != "" {
		return s
	}
	if s := strings.TrimSpace(a.Email); s != "" {
		return s
	}
	return strings.TrimSpace(a.UserID)
}

type TierStatus struct {
	AccessAllowed     bool   `json:"accessAllowed"`
	Available         bool   `json:"available"`
	UnavailableReason string `json:"unavailableReason"`
	UpgradeTo         string `json:"upgradeTo"`
}

type FeatureStatus struct {
	Normal  TierStatus `json:"normal"`
	Advance TierStatus `json:"advance"`
}

type ReasoningCapability struct {
	Levels  []string `json:"levels"`
	Default string   `json:"default"`
}

type HostedModel struct {
	ID        string               `json:"id"`
	Name      string               `json:"name"`
	Vendor    string               `json:"vendor"`
	Tier      string               `json:"tier"`
	Reasoning *ReasoningCapability `json:"reasoning,omitempty"`
	Available bool                 `json:"available"`
}

// StreamOptions configures model selection, reasoning effort, and prompt cache instructions
// for Read Frog Hosted AI streaming endpoints.
type StreamOptions struct {
	Model        string
	ModelTier    string
	Reasoning    string
	Instructions []string
}

type CreditPool struct {
	PeriodKind  string   `json:"periodKind"`
	UsedPercent float64  `json:"usedPercent"`
	ResetAt     string   `json:"resetAt,omitempty"`
	ExpiresAt   string   `json:"expiresAt,omitempty"`
	Features    []string `json:"features"`
}

type HostedStatus struct {
	VideoSubtitles FeatureStatus
	Models         []HostedModel
	Pools          []CreditPool
}

// TranscriptUsagePool represents one quota pool (monthly subscription or one-time bonus)
// returned by /api/rpc/videoTranscript/getUsage.
type TranscriptUsagePool struct {
	ID               string `json:"id"` // "subscription" | "launchBonus"
	UsedMinutes      int    `json:"usedMinutes"`
	LimitMinutes     int    `json:"limitMinutes"`
	RemainingMinutes int    `json:"remainingMinutes"`
	ResetAt          string `json:"resetAt,omitempty"`
	ExpiresAt        string `json:"expiresAt,omitempty"`
}

type TranscriptUsage struct {
	UsedMinutes      int                   `json:"usedMinutes"`
	LimitMinutes     int                   `json:"limitMinutes"`
	RemainingMinutes int                   `json:"remainingMinutes"`
	Plan             string                `json:"plan"`
	ResetAt          string                `json:"resetAt,omitempty"`
	ExpiresAt        string                `json:"expiresAt,omitempty"`
	Pools            []TranscriptUsagePool `json:"pools,omitempty"`
}

// EffectivePools returns per-pool quotas when present, or synthesizes a single
// monthly subscription pool from top-level usage totals for older responses.
func (u *TranscriptUsage) EffectivePools() []TranscriptUsagePool {
	if u == nil {
		return nil
	}
	if len(u.Pools) > 0 {
		out := make([]TranscriptUsagePool, len(u.Pools))
		copy(out, u.Pools)
		return out
	}
	if u.LimitMinutes <= 0 {
		return nil
	}
	return []TranscriptUsagePool{{
		ID:               "subscription",
		UsedMinutes:      u.UsedMinutes,
		LimitMinutes:     u.LimitMinutes,
		RemainingMinutes: u.RemainingMinutes,
		ResetAt:          u.ResetAt,
		ExpiresAt:        u.ExpiresAt,
	}}
}

type TranscriptSegment struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

type TranscriptSubtitles struct {
	ID               string              `json:"id"`
	DetectedLanguage string              `json:"detectedLanguage"`
	Segments         []TranscriptSegment `json:"segments"`
}

// Client talks to Read Frog's Better Auth and oRPC endpoints using the user's session token,
// or routes requests to a user-configured CustomProvider when Provider is non-nil.
type Client struct {
	APIURL   string
	Token    string
	HTTP     *http.Client
	Provider *CustomProvider
}

func NewClient(apiURL, token string, hc *http.Client) *Client {
	base := strings.TrimRight(strings.TrimSpace(apiURL), "/")
	if base == "" {
		base = DefaultAPIURL
	}
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	return &Client{
		APIURL: base,
		Token:  ExtractSessionToken(token),
		HTTP:   hc,
	}
}

// ExtractSessionToken normalizes either a raw session token or a Cookie header
// string (containing e.g. better-auth.session_token=...) into the token value.
func ExtractSessionToken(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "bearer ") {
		s = strings.TrimSpace(s[7:])
	}
	if strings.Contains(s, "=") {
		parts := strings.Split(s, ";")
		var fallback string
		for _, part := range parts {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			if strings.HasSuffix(strings.ToLower(k), ".session_token") {
				if unescaped, err := url.QueryUnescape(v); err == nil && unescaped != "" {
					return unescaped
				}
				return v
			}
			if fallback == "" && strings.Contains(strings.ToLower(k), "session_token") {
				fallback = v
			}
		}
		if fallback != "" {
			if unescaped, err := url.QueryUnescape(fallback); err == nil && unescaped != "" {
				return unescaped
			}
			return fallback
		}
	}
	if strings.Contains(s, "%") {
		if unescaped, err := url.QueryUnescape(s); err == nil && unescaped != "" {
			return unescaped
		}
	}
	return s
}

func CanonicalYouTubeURL(videoID string) string {
	id := strings.TrimSpace(videoID)
	if id == "" {
		return ""
	}
	return "https://www.youtube.com/watch?v=" + url.QueryEscape(id)
}

func CanonicalBilibiliURL(bvid string, part int) string {
	id := strings.TrimSpace(bvid)
	if id == "" {
		return ""
	}
	base := "https://www.bilibili.com/video/" + url.PathEscape(id) + "/"
	if part > 1 {
		return base + "?p=" + strconv.Itoa(part)
	}
	return base
}

func (c *Client) httpClient() *http.Client {
	if c != nil && c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) apiBase() string {
	if c == nil || strings.TrimSpace(c.APIURL) == "" {
		return DefaultAPIURL
	}
	return strings.TrimRight(strings.TrimSpace(c.APIURL), "/")
}

func (c *Client) newRequest(ctx context.Context, method, path string, body io.Reader, isORPC bool) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.apiBase()+path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c != nil && strings.TrimSpace(c.Token) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.Token))
	}
	if isORPC {
		req.Header.Set("x-orpc-source", "extension")
	}
	return req, nil
}

func (c *Client) GetSession(ctx context.Context) (*AccountInfo, error) {
	if strings.TrimSpace(c.Token) == "" {
		return nil, ErrUnauthorized
	}
	req, err := c.newRequest(ctx, http.MethodGet, AuthBasePath+"/get-session", nil, false)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Read Frog 会话校验失败 (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, ErrUnauthorized
	}
	var payload struct {
		Session *struct {
			ExpiresAt string `json:"expiresAt"`
		} `json:"session"`
		User *struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Email string `json:"email"`
		} `json:"user"`
	}
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return nil, fmt.Errorf("解析 Read Frog 会话响应失败: %w", err)
	}
	if payload.Session == nil || payload.User == nil {
		return nil, ErrUnauthorized
	}
	return &AccountInfo{
		UserID:    payload.User.ID,
		Name:      payload.User.Name,
		Email:     payload.User.Email,
		ExpiresAt: payload.Session.ExpiresAt,
	}, nil
}

func (c *Client) SignOut(ctx context.Context) error {
	if strings.TrimSpace(c.Token) == "" {
		return nil
	}
	req, err := c.newRequest(ctx, http.MethodPost, AuthBasePath+"/sign-out", bytes.NewReader([]byte(`{}`)), false)
	if err != nil {
		return err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16384))
	return nil
}

func (c *Client) callORPC(ctx context.Context, proc string, input any, out any) error {
	payload := struct {
		JSON any `json:"json"`
	}{JSON: input}
	if input == nil {
		payload.JSON = struct{}{}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := c.newRequest(ctx, http.MethodPost, ORPCPrefix+"/"+strings.TrimLeft(proc, "/"), bytes.NewReader(body), true)
	if err != nil {
		return err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseORPCError(resp.StatusCode, raw)
	}
	if out == nil {
		return nil
	}
	var envelope struct {
		JSON json.RawMessage `json:"json"`
	}
	if err := json.Unmarshal(raw, &envelope); err == nil && len(envelope.JSON) > 0 {
		return json.Unmarshal(envelope.JSON, out)
	}
	return json.Unmarshal(raw, out)
}

func (c *Client) HostedStatus(ctx context.Context) (*HostedStatus, error) {
	var raw struct {
		Features *struct {
			VideoSubtitles FeatureStatus `json:"videoSubtitles"`
		} `json:"features"`
		FeatureStatus *struct {
			VideoSubtitles FeatureStatus `json:"videoSubtitles"`
		} `json:"featureStatus"`
		Models      []HostedModel `json:"models"`
		Pools       []CreditPool  `json:"pools"`
		CreditPools []CreditPool  `json:"creditPools"`
	}
	if err := c.callORPC(ctx, "hostedAi/status", struct{}{}, &raw); err != nil {
		return nil, err
	}
	st := &HostedStatus{
		Models: raw.Models,
		Pools:  raw.Pools,
	}
	if len(st.Pools) == 0 {
		st.Pools = raw.CreditPools
	}
	if raw.Features != nil {
		st.VideoSubtitles = raw.Features.VideoSubtitles
	} else if raw.FeatureStatus != nil {
		st.VideoSubtitles = raw.FeatureStatus.VideoSubtitles
	}
	return st, nil
}

func (c *Client) VideoTranscriptUsage(ctx context.Context) (*TranscriptUsage, error) {
	var usage TranscriptUsage
	if err := c.callORPC(ctx, "videoTranscript/getUsage", struct{}{}, &usage); err != nil {
		return nil, err
	}
	return &usage, nil
}

func (c *Client) StreamVideoSubtitleText(ctx context.Context, modelID, instructions, prompt string) (string, error) {
	var instrs []string
	if s := strings.TrimSpace(instructions); s != "" {
		instrs = []string{s}
	}
	return c.StreamVideoSubtitleTextWithOpts(ctx, StreamOptions{
		Model:        modelID,
		Instructions: instrs,
	}, prompt)
}

// StreamVideoSubtitleTextWithOpts streams text from /api/rpc/hostedAi/videoSubtitles/streamText
// with structured instruction parts (for prompt caching), model tier, and reasoning effort.
func (c *Client) StreamVideoSubtitleTextWithOpts(ctx context.Context, opts StreamOptions, prompt string) (string, error) {
	if c != nil && c.Provider != nil {
		return c.streamCustomProvider(ctx, opts, prompt)
	}
	return c.streamHostedAI(ctx, "hostedAi/videoSubtitles/streamText", opts, prompt)
}

// StreamVideoSegmentation streams VTT segmentation from /api/rpc/hostedAi/videoSubtitles/streamSegmentation.
func (c *Client) StreamVideoSegmentation(ctx context.Context, opts StreamOptions, prompt string) (string, error) {
	if c != nil && c.Provider != nil {
		return c.streamCustomProvider(ctx, opts, prompt)
	}
	return c.streamHostedAI(ctx, "hostedAi/videoSubtitles/streamSegmentation", opts, prompt)
}

func (c *Client) streamHostedAI(ctx context.Context, proc string, opts StreamOptions, prompt string) (string, error) {
	if strings.TrimSpace(c.Token) == "" {
		return "", ErrUnauthorized
	}
	instrs := normalizeInstructions(opts.Instructions)
	input := map[string]any{
		"instructions": instrs,
		"prompt":       strings.TrimSpace(prompt),
		"requestId":    newRequestID(),
	}
	if m := strings.TrimSpace(opts.Model); m != "" {
		input["model"] = m
	}
	if tier := strings.TrimSpace(opts.ModelTier); tier != "" {
		input["modelTier"] = tier
	}
	if r := strings.ToLower(strings.TrimSpace(opts.Reasoning)); r != "" && r != "default" && r != "provider-default" {
		input["reasoning"] = r
	}
	body, err := json.Marshal(map[string]any{"json": input})
	if err != nil {
		return "", err
	}
	req, err := c.newRequest(ctx, http.MethodPost, ORPCPrefix+"/"+strings.TrimLeft(proc, "/"), bytes.NewReader(body), true)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "text/event-stream")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errRaw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		return "", parseORPCError(resp.StatusCode, errRaw)
	}

	var out strings.Builder
	var eventName string
	var dataLines []string

	flushEvent := func() error {
		if len(dataLines) == 0 {
			eventName = ""
			return nil
		}
		payload := strings.TrimSpace(strings.Join(dataLines, "\n"))
		curEvent := eventName
		eventName = ""
		dataLines = dataLines[:0]
		if payload == "" || payload == "[DONE]" {
			return nil
		}
		if curEvent == "error" {
			return parseORPCError(resp.StatusCode, []byte(payload))
		}
		part, err := unwrapSSEJSON(payload)
		if err != nil {
			return nil
		}
		partType, _ := part["type"].(string)
		switch partType {
		case "text-delta":
			if txt, ok := part["text"].(string); ok {
				out.WriteString(txt)
			} else if delta, ok := part["delta"].(string); ok {
				out.WriteString(delta)
			}
		case "reasoning-start", "reasoning-delta", "reasoning-end", "reasoning-file", "finish":
			// Reasoning trace and completion events do not contribute to final output text.
		case "error":
			return parseORPCError(resp.StatusCode, []byte(payload))
		default:
			// oRPC error event may omit event header and put code/message directly.
			if _, hasCode := part["code"]; hasCode && partType == "" {
				return parseORPCError(resp.StatusCode, []byte(payload))
			}
		}
		return nil
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			if err := flushEvent(); err != nil {
				return "", err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if after, ok := strings.CutPrefix(line, "event:"); ok {
			eventName = strings.TrimSpace(after)
			continue
		}
		if after, ok := strings.CutPrefix(line, "data:"); ok {
			dataLines = append(dataLines, strings.TrimSpace(after))
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	if err := flushEvent(); err != nil {
		return "", err
	}
	return out.String(), nil
}

func normalizeInstructions(parts []string) []string {
	var out []string
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	// Hosted AI contract allows 1..3 non-empty instruction parts.
	if len(out) > 3 {
		out[2] = strings.Join(out[2:], "\n\n")
		out = out[:3]
	}
	return out
}

func unwrapSSEJSON(payload string) (map[string]any, error) {
	var top map[string]any
	if err := json.Unmarshal([]byte(payload), &top); err != nil {
		return nil, err
	}
	if inner, ok := top["json"].(map[string]any); ok {
		return inner, nil
	}
	return top, nil
}

func (c *Client) TranslateLines(ctx context.Context, targetLang, modelID string, preceding, lines []string) ([]string, error) {
	if len(lines) == 0 {
		return nil, nil
	}
	var vctx VideoContext
	if len(preceding) > 0 {
		vctx.Description = strings.Join(preceding, " ")
	}
	cfg := DefaultSubtitleConfig()
	if strings.TrimSpace(targetLang) != "" {
		cfg.TargetLang = targetLang
	}
	return c.TranslateVideoSubtitles(ctx, targetLang, StreamOptions{Model: modelID}, vctx, lines, cfg, nil)
}

func parseTranslatedArray(raw string, want int) ([]string, error) {
	text := strings.TrimSpace(raw)
	if strings.HasPrefix(text, "```") {
		if _, rest, ok := strings.Cut(text, "\n"); ok {
			text = strings.TrimSpace(rest)
		}
		if idx := strings.LastIndex(text, "```"); idx >= 0 {
			text = strings.TrimSpace(text[:idx])
		}
	}
	var translated []string
	if json.Unmarshal([]byte(text), &translated) == nil && len(translated) == want {
		return translated, nil
	}
	start := strings.IndexByte(text, '[')
	end := strings.LastIndexByte(text, ']')
	if start >= 0 && end > start {
		if json.Unmarshal([]byte(text[start:end+1]), &translated) == nil && len(translated) == want {
			return translated, nil
		}
	}
	return nil, errors.New("Read Frog 翻译返回格式与原字幕行数不匹配")
}

func (c *Client) RequestVideoSubtitles(ctx context.Context, videoURL string, durationSec int, mediaID string, onStatus func(string)) (*TranscriptSubtitles, error) {
	if strings.TrimSpace(c.Token) == "" {
		return nil, ErrUnauthorized
	}
	if strings.TrimSpace(videoURL) == "" || durationSec <= 0 {
		return nil, errors.New("缺少有效的视频链接或时长")
	}
	createInput := map[string]any{
		"url":         videoURL,
		"durationSec": durationSec,
	}
	if mid := strings.TrimSpace(mediaID); mid != "" {
		createInput["mediaId"] = mid
	}

	type transcriptJob struct {
		ID               string `json:"id"`
		Status           string `json:"status"`
		DetectedLanguage string `json:"detectedLanguage"`
		Error            string `json:"error"`
	}
	var job transcriptJob
	if err := c.callORPC(ctx, "videoTranscript/create", createInput, &job); err != nil {
		return nil, err
	}
	if job.ID == "" {
		return nil, errors.New("Read Frog 未返回转录任务 ID")
	}

	for job.Status != "completed" {
		if job.Status == "failed" {
			if strings.TrimSpace(job.Error) != "" {
				return nil, fmt.Errorf("Read Frog 云端转录失败：%s", strings.TrimSpace(job.Error))
			}
			return nil, errors.New("Read Frog 云端音频转录失败")
		}
		if onStatus != nil {
			if job.Status == "processing" {
				onStatus("Read Frog 正在云端识别音频生成字幕…")
			} else {
				onStatus("Read Frog 正在排队生成云端字幕…")
			}
		}
		timer := time.NewTimer(defaultPollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
		getInput := map[string]any{
			"id":          job.ID,
			"durationSec": durationSec,
		}
		if err := c.callORPC(ctx, "videoTranscript/get", getInput, &job); err != nil {
			return nil, err
		}
	}

	var subs TranscriptSubtitles
	getSubInput := map[string]any{
		"id":          job.ID,
		"durationSec": durationSec,
	}
	if err := c.callORPC(ctx, "videoTranscript/getSubtitles", getSubInput, &subs); err != nil {
		return nil, err
	}
	if subs.DetectedLanguage == "" {
		subs.DetectedLanguage = job.DetectedLanguage
	}
	return &subs, nil
}

var reORPCCode = regexp.MustCompile(`"code"\s*:\s*"([A-Z0-9_]+)"`)

func parseORPCError(statusCode int, raw []byte) error {
	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		JSON    *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"json"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &body)

	code := body.Code
	msg := body.Message
	if body.JSON != nil {
		if code == "" {
			code = body.JSON.Code
		}
		if msg == "" {
			msg = body.JSON.Message
		}
	}
	if body.Error != nil {
		if code == "" {
			code = body.Error.Code
		}
		if msg == "" {
			msg = body.Error.Message
		}
	}
	if code == "" {
		if m := reORPCCode.FindSubmatch(raw); len(m) == 2 {
			code = string(m[1])
		}
	}

	switch code {
	case "UNAUTHORIZED":
		return ErrUnauthorized
	case "HOSTED_AI_QUOTA_EXHAUSTED", "VIDEO_TRANSCRIPTION_QUOTA_EXCEEDED":
		return ErrQuotaExhausted
	case "HOSTED_AI_TIER_RESTRICTED", "VIDEO_TRANSCRIPTION_SUBSCRIPTION_REQUIRED", "VIDEO_TRANSCRIPTION_PAYMENT_REQUIRED":
		return ErrTierRestricted
	case "HOSTED_AI_MODEL_UNAVAILABLE":
		return errors.New("所选 Read Frog 模型暂时不可用，请更换模型重试")
	case "VIDEO_TRANSCRIPTION_UNSUPPORTED_LENGTH":
		return errors.New("视频时长超出 Read Frog 云端转录限制")
	case "VIDEO_TRANSCRIPTION_VIDEO_MISMATCH":
		return errors.New("视频信息校验不匹配，无法创建转录任务")
	case "VIDEO_TRANSCRIPT_NOT_READY":
		return errors.New("Read Frog 云端字幕仍在生成中")
	}

	switch statusCode {
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusPaymentRequired:
		return ErrTierRestricted
	case http.StatusTooManyRequests:
		return errors.New("Read Frog 请求过于频繁，请稍后重试")
	}
	if strings.TrimSpace(msg) != "" {
		return fmt.Errorf("Read Frog 接口错误 (%d): %s", statusCode, strings.TrimSpace(msg))
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		return fmt.Errorf("Read Frog 接口错误 (%d): %s", statusCode, strings.TrimSpace(string(raw)))
	}
	return fmt.Errorf("Read Frog 接口请求失败 (%d)", statusCode)
}

func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}
