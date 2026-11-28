package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"salesflow/internal/retry"
)

// SearchResult represents an organic search result from Serper.
type SearchResult struct {
	Title   string `json:"title"`
	Link    string `json:"link"`
	Snippet string `json:"snippet"`
}

// GoogleSearch performs a Google search via the Serper API.
func GoogleSearch(ctx context.Context, query string) ([]SearchResult, error) {
	payload, _ := json.Marshal(map[string]string{"q": query})

	var results []SearchResult
	err := retry.Do(ctx, retry.DefaultMaxRetries, func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://google.serper.dev/search", bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("X-API-KEY", os.Getenv("SERPER_API_KEY"))
		req.Header.Set("Content-Type", "application/json")

		client := &http.Client{Timeout: 30 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("serper search HTTP %d: %s", resp.StatusCode, string(body))
		}

		var parsed struct {
			Organic []SearchResult `json:"organic"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return err
		}
		results = parsed.Organic
		return nil
	})
	return results, err
}

// GetRecentNews fetches recent news articles for a company via the Serper News API.
func GetRecentNews(ctx context.Context, company string) (string, error) {
	payload, _ := json.Marshal(map[string]any{
		"q":   company,
		"num": 20,
		"tbs": "qdr:y",
	})

	var output string
	err := retry.Do(ctx, retry.DefaultMaxRetries, func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://google.serper.dev/news", bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("X-API-KEY", os.Getenv("SERPER_API_KEY"))
		req.Header.Set("Content-Type", "application/json")

		client := &http.Client{Timeout: 30 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("serper news HTTP %d: %s", resp.StatusCode, string(body))
		}

		var parsed struct {
			News []struct {
				Title   string `json:"title"`
				Snippet string `json:"snippet"`
				Date    string `json:"date"`
				Link    string `json:"link"`
			} `json:"news"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return err
		}

		var out strings.Builder
		for i := len(parsed.News) - 1; i >= 0; i-- {
			item := parsed.News[i]
			fmt.Fprintf(&out, "Title: %s\nSnippet: %s\nDate: %s\nURL: %s\n\n", item.Title, item.Snippet, item.Date, item.Link)
		}
		output = out.String()
		return nil
	})
	return output, err
}
