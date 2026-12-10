package readfrog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const providersFileName = "readfrog-providers.json"

type providersFile struct {
	Providers []CustomProvider `json:"providers,omitempty"`
}

// LoadProviders loads user-configured custom API providers from <dir>/readfrog-providers.json.
func LoadProviders(dir string) ([]CustomProvider, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, providersFileName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var pf providersFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		return nil, err
	}
	out := make([]CustomProvider, 0, len(pf.Providers))
	for _, p := range pf.Providers {
		norm := p.Normalized()
		if norm.ID != "" && norm.BaseURL != "" && norm.Model != "" {
			out = append(out, norm)
		}
	}
	return out, nil
}

// SaveProviders persists custom API providers with 0600 permissions so keys stay private locally.
func SaveProviders(dir string, providers []CustomProvider) error {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	clean := make([]CustomProvider, 0, len(providers))
	for _, p := range providers {
		norm := p.Normalized()
		if norm.ID != "" && norm.BaseURL != "" && norm.Model != "" {
			clean = append(clean, norm)
		}
	}
	data, err := json.MarshalIndent(providersFile{Providers: clean}, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, providersFileName), data, 0o600)
}

// NewCustomClient creates a Read Frog Client configured to route LLM/subtitle calls
// through a user-supplied custom API provider instead of Read Frog's hosted backend.
func NewCustomClient(p CustomProvider, hc *http.Client) *Client {
	norm := p.Normalized()
	cl := NewClient("", "", hc)
	cl.Provider = &norm
	return cl
}

func (c *Client) streamCustomProvider(ctx context.Context, opts StreamOptions, prompt string) (string, error) {
	if c == nil || c.Provider == nil {
		return "", errors.New("未配置自定义 API 提供商")
	}
	p := c.Provider.Normalized()
	model := strings.TrimSpace(opts.Model)
	if model == "" {
		model = p.Model
	}
	if model == "" {
		return "", errors.New("自定义 API 未填写模型名称")
	}
	reasoning := strings.ToLower(strings.TrimSpace(opts.Reasoning))
	if reasoning == "" {
		reasoning = p.Reasoning
	}
	systemPrompt := strings.Join(normalizeInstructions(opts.Instructions), "\n\n")
	userPrompt := strings.TrimSpace(prompt)

	switch p.Protocol {
	case ProtocolAnthropic:
		return c.callAnthropicMessages(ctx, p, model, reasoning, systemPrompt, userPrompt)
	case ProtocolGoogle:
		return c.callGoogleGenerateContent(ctx, p, model, reasoning, systemPrompt, userPrompt)
	default:
		return c.callOpenAIChatCompletions(ctx, p, model, reasoning, systemPrompt, userPrompt)
	}
}

func (c *Client) callOpenAIChatCompletions(ctx context.Context, p CustomProvider, model, reasoning, systemPrompt, userPrompt string) (string, error) {
	base := strings.TrimRight(p.BaseURL, "/")
	endpoint := base + "/chat/completions"
	if strings.HasSuffix(strings.ToLower(base), "/chat/completions") {
		endpoint = base
	}

	messages := make([]map[string]string, 0, 2)
	if systemPrompt != "" {
		messages = append(messages, map[string]string{"role": "system", "content": systemPrompt})
	}
	messages = append(messages, map[string]string{"role": "user", "content": userPrompt})

	payload := map[string]any{
		"model":    model,
		"messages": messages,
	}
	if reasoning != "" && reasoning != "default" && reasoning != "provider-default" {
		payload["reasoning_effort"] = reasoning
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", formatCustomAPIError("OpenAI 兼容接口", resp.StatusCode, body)
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("解析自定义 API 响应失败: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", errors.New("自定义 API 未返回有效内容")
	}
	return stripThinkingAndArtifacts(parsed.Choices[0].Message.Content), nil
}

func (c *Client) callAnthropicMessages(ctx context.Context, p CustomProvider, model, reasoning, systemPrompt, userPrompt string) (string, error) {
	base := strings.TrimRight(p.BaseURL, "/")
	endpoint := base + "/v1/messages"
	if strings.HasSuffix(strings.ToLower(base), "/messages") {
		endpoint = base
	} else if strings.HasSuffix(strings.ToLower(base), "/v1") {
		endpoint = base + "/messages"
	}

	payload := map[string]any{
		"model":      model,
		"max_tokens": 4096,
		"messages":   []map[string]string{{"role": "user", "content": userPrompt}},
	}
	if systemPrompt != "" {
		payload["system"] = systemPrompt
	}
	if budget := anthropicThinkingBudget(reasoning); budget > 0 {
		payload["thinking"] = map[string]any{
			"type":          "enabled",
			"budget_tokens": budget,
		}
		if budget >= 4096 {
			payload["max_tokens"] = budget + 4096
		}
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	if p.APIKey != "" {
		req.Header.Set("x-api-key", p.APIKey)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", formatCustomAPIError("Anthropic 接口", resp.StatusCode, body)
	}

	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("解析 Anthropic 响应失败: %w", err)
	}
	var out strings.Builder
	for _, block := range parsed.Content {
		if block.Type == "text" || block.Type == "" {
			out.WriteString(block.Text)
		}
	}
	if out.Len() == 0 {
		return "", errors.New("Anthropic 接口未返回文本内容")
	}
	return stripThinkingAndArtifacts(out.String()), nil
}

func anthropicThinkingBudget(reasoning string) int {
	switch reasoning {
	case "minimal":
		return 1024
	case "low":
		return 2048
	case "medium":
		return 4096
	case "high":
		return 8192
	case "xhigh":
		return 16384
	default:
		return 0
	}
}

func (c *Client) callGoogleGenerateContent(ctx context.Context, p CustomProvider, model, reasoning, systemPrompt, userPrompt string) (string, error) {
	base := strings.TrimRight(p.BaseURL, "/")
	endpoint := base
	if !strings.Contains(strings.ToLower(base), ":generatecontent") {
		modelPath := strings.TrimPrefix(model, "models/")
		if strings.HasSuffix(strings.ToLower(base), "/v1beta") || strings.HasSuffix(strings.ToLower(base), "/v1") {
			endpoint = base + "/models/" + url.PathEscape(modelPath) + ":generateContent"
		} else {
			endpoint = base + "/v1beta/models/" + url.PathEscape(modelPath) + ":generateContent"
		}
	}

	payload := map[string]any{
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]string{{"text": userPrompt}},
			},
		},
	}
	if systemPrompt != "" {
		payload["systemInstruction"] = map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		}
	}
	if budget, hasBudget := googleThinkingBudget(reasoning); hasBudget {
		payload["generationConfig"] = map[string]any{
			"thinkingConfig": map[string]any{
				"thinkingBudget": budget,
			},
		}
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.APIKey != "" {
		req.Header.Set("x-goog-api-key", p.APIKey)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", formatCustomAPIError("Gemini 接口", resp.StatusCode, body)
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text    string `json:"text"`
					Thought bool   `json:"thought"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("解析 Gemini 响应失败: %w", err)
	}
	var out strings.Builder
	for _, cand := range parsed.Candidates {
		for _, part := range cand.Content.Parts {
			if !part.Thought && part.Text != "" {
				out.WriteString(part.Text)
			}
		}
		if out.Len() > 0 {
			break
		}
	}
	if out.Len() == 0 {
		return "", errors.New("Gemini 接口未返回有效文本")
	}
	return stripThinkingAndArtifacts(out.String()), nil
}

func googleThinkingBudget(reasoning string) (int, bool) {
	switch reasoning {
	case "none":
		return 0, true
	case "minimal":
		return 512, true
	case "low":
		return 1024, true
	case "medium":
		return 4096, true
	case "high":
		return 8192, true
	case "xhigh":
		return 16384, true
	default:
		return 0, false
	}
}

func formatCustomAPIError(label string, statusCode int, body []byte) error {
	var errWrap struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &errWrap)
	msg := strings.TrimSpace(errWrap.Message)
	if errWrap.Error != nil && strings.TrimSpace(errWrap.Error.Message) != "" {
		msg = strings.TrimSpace(errWrap.Error.Message)
	}
	if msg == "" {
		msg = strings.TrimSpace(string(body))
		if len(msg) > 240 {
			msg = msg[:240]
		}
	}
	if msg == "" {
		return fmt.Errorf("%s请求失败 (%d)", label, statusCode)
	}
	return fmt.Errorf("%s错误 (%d): %s", label, statusCode, msg)
}

// TestCustomProvider sends a tiny ping request to validate endpoint, key, and model.
func (c *Client) TestCustomProvider(ctx context.Context, p CustomProvider) (string, error) {
	norm := p.Normalized()
	if norm.BaseURL == "" {
		return "", errors.New("请填写 API 接口地址")
	}
	if norm.Model == "" {
		return "", errors.New("请填写模型名称")
	}
	testCl := NewCustomClient(norm, c.httpClient())
	res, err := testCl.StreamVideoSubtitleTextWithOpts(ctx, StreamOptions{
		Model:        norm.Model,
		Reasoning:    norm.Reasoning,
		Instructions: []string{"Reply with OK only."},
	}, "OK")
	if err != nil {
		return "", err
	}
	res = strings.TrimSpace(res)
	if res == "" {
		res = "OK"
	}
	if len([]rune(res)) > 48 {
		res = truncateRunes(res, 48)
	}
	return fmt.Sprintf("%s (%s): %s", norm.DisplayName(), norm.Model, res), nil
}
