package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"time"

	"salesflow/internal/retry"
)

const (
	DefaultProvider = "google"
	DefaultModel    = "gemini-2.0-flash"
)

// Client calls LLM providers (Google Gemini, OpenAI, Anthropic) over HTTP.
type Client struct {
	HTTPClient *http.Client
	Provider   string
}

// NewClient creates an LLM client. Provider is read from the argument or defaults to "google".
func NewClient(provider string) *Client {
	if provider == "" {
		provider = DefaultProvider
	}
	return &Client{
		HTTPClient: &http.Client{Timeout: 120 * time.Second},
		Provider:   provider,
	}
}

// Invoke sends a system prompt and user message to the specified model and returns the text response.
func (c *Client) Invoke(ctx context.Context, systemPrompt, userMessage, model string) (string, error) {
	if model == "" {
		model = DefaultModel
	}

	var result string
	err := retry.Do(ctx, retry.DefaultMaxRetries, func() error {
		var invokeErr error
		switch c.Provider {
		case "google", "":
			result, invokeErr = c.invokeGemini(ctx, systemPrompt, userMessage, model, nil)
		case "openai":
			result, invokeErr = c.invokeOpenAI(ctx, systemPrompt, userMessage, model, false)
		case "anthropic":
			result, invokeErr = c.invokeAnthropic(ctx, systemPrompt, userMessage, model)
		default:
			return fmt.Errorf("unsupported LLM provider: %s", c.Provider)
		}
		return invokeErr
	})
	return result, err
}

// InvokeStructured sends a prompt expecting a JSON object matching T and unmarshals it into T.
func InvokeStructured[T any](ctx context.Context, c *Client, systemPrompt, userMessage, model string) (T, error) {
	var zero T
	if model == "" {
		model = DefaultModel
	}

	var raw string
	err := retry.Do(ctx, retry.DefaultMaxRetries, func() error {
		var invokeErr error
		switch c.Provider {
		case "google", "":
			schema := schemaForType(reflect.TypeOf(zero))
			raw, invokeErr = c.invokeGemini(ctx, systemPrompt, userMessage, model, schema)
		case "openai":
			raw, invokeErr = c.invokeOpenAI(ctx, systemPrompt, userMessage, model, true)
		case "anthropic":
			raw, invokeErr = c.invokeAnthropic(ctx, systemPrompt+"\nReturn ONLY valid JSON matching the requested fields.", userMessage, model)
		default:
			return fmt.Errorf("unsupported LLM provider: %s", c.Provider)
		}
		return invokeErr
	})
	if err != nil {
		return zero, err
	}

	cleaned := stripJSONFences(raw)
	if err := json.Unmarshal([]byte(cleaned), &zero); err != nil {
		return zero, fmt.Errorf("unmarshal structured output: %w (raw: %s)", err, raw)
	}
	return zero, nil
}

// EmbedText generates an embedding vector for text using Gemini text-embedding-004.
func (c *Client) EmbedText(ctx context.Context, text string) ([]float64, error) {
	apiKey := firstNonEmpty(os.Getenv("GEMINI_API_KEY"), os.Getenv("GOOGLE_API_KEY"))
	if apiKey == "" {
		return nil, fmt.Errorf("GEMINI_API_KEY or GOOGLE_API_KEY is not set")
	}

	url := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/text-embedding-004:embedContent?key=%s", apiKey)
	payload := map[string]any{
		"model": "models/text-embedding-004",
		"content": map[string]any{
			"parts": []map[string]string{{"text": text}},
		},
	}

	body, err := c.doJSON(ctx, http.MethodPost, url, nil, payload)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Embedding struct {
			Values []float64 `json:"values"`
		} `json:"embedding"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode embedding response: %w", err)
	}
	if len(resp.Embedding.Values) == 0 {
		return nil, fmt.Errorf("empty embedding returned")
	}
	return resp.Embedding.Values, nil
}

func (c *Client) invokeGemini(ctx context.Context, systemPrompt, userMessage, model string, responseSchema map[string]any) (string, error) {
	apiKey := firstNonEmpty(os.Getenv("GEMINI_API_KEY"), os.Getenv("GOOGLE_API_KEY"))
	if apiKey == "" {
		return "", fmt.Errorf("GEMINI_API_KEY or GOOGLE_API_KEY is not set")
	}

	endpoint := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", model, apiKey)
	genConfig := map[string]any{
		"temperature": 0.1,
	}
	if responseSchema != nil {
		genConfig["responseMimeType"] = "application/json"
		genConfig["responseSchema"] = responseSchema
	}

	payload := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]string{{"text": userMessage}},
			},
		},
		"generationConfig": genConfig,
	}

	body, err := c.doJSON(ctx, http.MethodPost, endpoint, nil, payload)
	if err != nil {
		return "", err
	}

	var resp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("decode gemini response: %w", err)
	}
	if len(resp.Candidates) == 0 || len(resp.Candidates[0].Content.Parts) == 0 {
		return "", fmt.Errorf("empty response from gemini")
	}
	var out strings.Builder
	for _, p := range resp.Candidates[0].Content.Parts {
		out.WriteString(p.Text)
	}
	return out.String(), nil
}

func (c *Client) invokeOpenAI(ctx context.Context, systemPrompt, userMessage, model string, jsonMode bool) (string, error) {
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		return "", fmt.Errorf("OPENAI_API_KEY is not set")
	}

	payload := map[string]any{
		"model":       model,
		"temperature": 0.1,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userMessage},
		},
	}
	if jsonMode {
		payload["response_format"] = map[string]string{"type": "json_object"}
	}

	headers := map[string]string{
		"Authorization": "Bearer " + apiKey,
	}
	body, err := c.doJSON(ctx, http.MethodPost, "https://api.openai.com/v1/chat/completions", headers, payload)
	if err != nil {
		return "", err
	}

	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("decode openai response: %w", err)
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("empty response from openai")
	}
	return resp.Choices[0].Message.Content, nil
}

func (c *Client) invokeAnthropic(ctx context.Context, systemPrompt, userMessage, model string) (string, error) {
	apiKey := os.Getenv("ANTHROPIC_API_KEY")
	if apiKey == "" {
		return "", fmt.Errorf("ANTHROPIC_API_KEY is not set")
	}

	payload := map[string]any{
		"model":       model,
		"max_tokens":  4096,
		"temperature": 0.1,
		"system":      systemPrompt,
		"messages": []map[string]string{
			{"role": "user", "content": userMessage},
		},
	}
	headers := map[string]string{
		"x-api-key":         apiKey,
		"anthropic-version": "2023-06-01",
	}
	body, err := c.doJSON(ctx, http.MethodPost, "https://api.anthropic.com/v1/messages", headers, payload)
	if err != nil {
		return "", err
	}

	var resp struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("decode anthropic response: %w", err)
	}
	if len(resp.Content) == 0 {
		return "", fmt.Errorf("empty response from anthropic")
	}
	return resp.Content[0].Text, nil
}

// redactURL removes query parameters to avoid leaking API keys in error messages.
func redactURL(rawURL string) string {
	if idx := strings.IndexByte(rawURL, '?'); idx >= 0 {
		return rawURL[:idx] + "?<redacted>"
	}
	return rawURL
}

func (c *Client) doJSON(ctx context.Context, method, url string, headers map[string]string, payload any) ([]byte, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, redactURL(url), string(body))
	}
	return body, nil
}

func schemaForType(t reflect.Type) map[string]any {
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return map[string]any{"type": "OBJECT"}
	}
	props := make(map[string]any)
	required := make([]string, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name := f.Tag.Get("json")
		if name == "" || name == "-" {
			continue
		}
		name = strings.Split(name, ",")[0]
		props[name] = map[string]any{"type": "STRING"}
		required = append(required, name)
	}
	return map[string]any{
		"type":       "OBJECT",
		"properties": props,
		"required":   required,
	}
}

func stripJSONFences(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```json") {
		s = strings.TrimPrefix(s, "```json")
		s = strings.TrimSuffix(s, "```")
	} else if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```")
		s = strings.TrimSuffix(s, "```")
	}
	return strings.TrimSpace(s)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
