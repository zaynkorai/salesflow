package scraper

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var (
	reScript      = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	reStyle       = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	reNoScript    = regexp.MustCompile(`(?is)<noscript[^>]*>.*?</noscript>`)
	reSVG         = regexp.MustCompile(`(?is)<svg[^>]*>.*?</svg>`)
	reLink        = regexp.MustCompile(`(?is)<a\s+[^>]*href\s*=\s*["']([^"']+)["'][^>]*>(.*?)</a>`)
	reHeading     = regexp.MustCompile(`(?is)<h([1-6])[^>]*>(.*?)</h[1-6]>`)
	reListItem    = regexp.MustCompile(`(?is)<li[^>]*>(.*?)</li>`)
	reBlockEnd    = regexp.MustCompile(`(?is)</?(p|div|section|article|header|footer|br|tr|ul|ol|blockquote)[^>]*>`)
	reAnyTag      = regexp.MustCompile(`(?is)<[^>]+>`)
	reMultiSpace  = regexp.MustCompile(`[ \t]+`)
	reMultiNL     = regexp.MustCompile(`\n{3,}`)
)

// ScrapeWebsiteToMarkdown fetches a webpage and converts its HTML body to clean Markdown.
func ScrapeWebsiteToMarkdown(ctx context.Context, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/91.0.4472.77 Safari/537.36")
	req.Header.Set("Accept-Language", "en-US,en;q=0.5")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed to fetch the URL: status code %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return HTMLToMarkdown(string(raw)), nil
}

// HTMLToMarkdown converts an HTML string into readable Markdown without external dependencies.
func HTMLToMarkdown(rawHTML string) string {
	s := reScript.ReplaceAllString(rawHTML, "")
	s = reStyle.ReplaceAllString(s, "")
	s = reNoScript.ReplaceAllString(s, "")
	s = reSVG.ReplaceAllString(s, "")

	s = reHeading.ReplaceAllStringFunc(s, func(match string) string {
		sub := reHeading.FindStringSubmatch(match)
		if len(sub) < 3 {
			return match
		}
		level := int(sub[1][0] - '0')
		text := strings.TrimSpace(reAnyTag.ReplaceAllString(sub[2], ""))
		return "\n\n" + strings.Repeat("#", level) + " " + text + "\n\n"
	})

	s = reLink.ReplaceAllStringFunc(s, func(match string) string {
		sub := reLink.FindStringSubmatch(match)
		if len(sub) < 3 {
			return match
		}
		href := strings.TrimSpace(sub[1])
		label := strings.TrimSpace(reAnyTag.ReplaceAllString(sub[2], ""))
		if label == "" {
			return href
		}
		return fmt.Sprintf("[%s](%s)", label, href)
	})

	s = reListItem.ReplaceAllString(s, "\n- $1\n")
	s = reBlockEnd.ReplaceAllString(s, "\n")
	s = reAnyTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)

	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(reMultiSpace.ReplaceAllString(line, " "))
	}
	s = strings.Join(lines, "\n")
	s = reMultiNL.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}
