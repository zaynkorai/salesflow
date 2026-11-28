package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var reYouTubeHandle = regexp.MustCompile(`@([a-zA-Z0-9_]+)`)

type youtubeVideo struct {
	Title       string
	Description string
	PublishedAt string
}

// ExtractChannelName extracts the channel handle after '@' from a YouTube URL.
func ExtractChannelName(rawURL string) string {
	matches := reYouTubeHandle.FindStringSubmatch(rawURL)
	if len(matches) < 2 {
		return ""
	}
	return matches[1]
}

// GetYouTubeStats fetches channel and recent video statistics via the YouTube Data API v3.
func GetYouTubeStats(ctx context.Context, channelURL string) (string, error) {
	apiKey := os.Getenv("YOUTUBE_API_KEY")
	if apiKey == "" {
		return "", fmt.Errorf("YOUTUBE_API_KEY is not set")
	}
	channelName := ExtractChannelName(channelURL)
	if channelName == "" {
		return "", fmt.Errorf("could not extract channel name from %s", channelURL)
	}

	httpClient := &http.Client{Timeout: 30 * time.Second}
	channelID, err := getChannelIDByName(ctx, httpClient, apiKey, channelName)
	if err != nil {
		return "", err
	}

	totalVideos, subscriberCount, err := getChannelStats(ctx, httpClient, apiKey, channelID)
	if err != nil {
		return "", err
	}

	last15, err := getLast15Videos(ctx, httpClient, apiKey, channelID)
	if err != nil {
		return "", err
	}

	allIDs, err := getAllVideoIDs(ctx, httpClient, apiKey, channelID)
	if err != nil {
		return "", err
	}

	avgViews, avgLikes, err := getAverageVideoStats(ctx, httpClient, apiKey, allIDs)
	if err != nil {
		return "", err
	}

	var videosList strings.Builder
	for _, v := range last15 {
		fmt.Fprintf(&videosList, "- %s (Published: %s)\n", v.Title, v.PublishedAt)
	}

	return fmt.Sprintf(`
    Total Videos: %d
    Number of Subscribers: %d
    Average Views: %.2f
    Average Likes: %.2f
    Last 15 Videos:
    %s
    `, totalVideos, subscriberCount, avgViews, avgLikes, videosList.String()), nil
}

func getChannelIDByName(ctx context.Context, client *http.Client, apiKey, channelName string) (string, error) {
	endpoint := fmt.Sprintf(
		"https://www.googleapis.com/youtube/v3/search?part=snippet&q=%s&type=channel&maxResults=1&key=%s",
		url.QueryEscape(channelName),
		url.QueryEscape(apiKey),
	)
	raw, err := ytGet(ctx, client, endpoint)
	if err != nil {
		return "", err
	}
	var res struct {
		Items []struct {
			ID struct {
				ChannelID string `json:"channelId"`
			} `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", err
	}
	if len(res.Items) == 0 {
		return "", fmt.Errorf("no channel found with name: %s", channelName)
	}
	return res.Items[0].ID.ChannelID, nil
}

func getChannelStats(ctx context.Context, client *http.Client, apiKey, channelID string) (int, int, error) {
	endpoint := fmt.Sprintf(
		"https://www.googleapis.com/youtube/v3/channels?part=statistics&id=%s&key=%s",
		url.QueryEscape(channelID),
		url.QueryEscape(apiKey),
	)
	raw, err := ytGet(ctx, client, endpoint)
	if err != nil {
		return 0, 0, err
	}
	var res struct {
		Items []struct {
			Statistics struct {
				VideoCount      string `json:"videoCount"`
				SubscriberCount string `json:"subscriberCount"`
			} `json:"statistics"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return 0, 0, err
	}
	if len(res.Items) == 0 {
		return 0, 0, fmt.Errorf("channel %s not found", channelID)
	}
	vids, _ := strconv.Atoi(res.Items[0].Statistics.VideoCount)
	subs, _ := strconv.Atoi(res.Items[0].Statistics.SubscriberCount)
	return vids, subs, nil
}

func getLast15Videos(ctx context.Context, client *http.Client, apiKey, channelID string) ([]youtubeVideo, error) {
	endpoint := fmt.Sprintf(
		"https://www.googleapis.com/youtube/v3/search?part=id,snippet&channelId=%s&maxResults=15&order=date&key=%s",
		url.QueryEscape(channelID),
		url.QueryEscape(apiKey),
	)
	raw, err := ytGet(ctx, client, endpoint)
	if err != nil {
		return nil, err
	}
	var res struct {
		Items []struct {
			ID struct {
				Kind string `json:"kind"`
			} `json:"id"`
			Snippet struct {
				Title       string `json:"title"`
				Description string `json:"description"`
				PublishedAt string `json:"publishedAt"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	var out []youtubeVideo
	for _, it := range res.Items {
		if it.ID.Kind == "youtube#video" {
			out = append(out, youtubeVideo{
				Title:       it.Snippet.Title,
				Description: it.Snippet.Description,
				PublishedAt: it.Snippet.PublishedAt,
			})
		}
	}
	return out, nil
}

func getAllVideoIDs(ctx context.Context, client *http.Client, apiKey, channelID string) ([]string, error) {
	var ids []string
	pageToken := ""
	for {
		endpoint := fmt.Sprintf(
			"https://www.googleapis.com/youtube/v3/search?part=id&channelId=%s&maxResults=50&key=%s",
			url.QueryEscape(channelID),
			url.QueryEscape(apiKey),
		)
		if pageToken != "" {
			endpoint += "&pageToken=" + url.QueryEscape(pageToken)
		}
		raw, err := ytGet(ctx, client, endpoint)
		if err != nil {
			return nil, err
		}
		var res struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				ID struct {
					Kind    string `json:"kind"`
					VideoID string `json:"videoId"`
				} `json:"id"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, err
		}
		for _, it := range res.Items {
			if it.ID.Kind == "youtube#video" && it.ID.VideoID != "" {
				ids = append(ids, it.ID.VideoID)
			}
		}
		if res.NextPageToken == "" {
			break
		}
		pageToken = res.NextPageToken
	}
	return ids, nil
}

func getAverageVideoStats(ctx context.Context, client *http.Client, apiKey string, videoIDs []string) (float64, float64, error) {
	var totalViews, totalLikes, count int
	for i := 0; i < len(videoIDs); i += 50 {
		end := i + 50
		if end > len(videoIDs) {
			end = len(videoIDs)
		}
		endpoint := fmt.Sprintf(
			"https://www.googleapis.com/youtube/v3/videos?part=statistics&id=%s&key=%s",
			url.QueryEscape(strings.Join(videoIDs[i:end], ",")),
			url.QueryEscape(apiKey),
		)
		raw, err := ytGet(ctx, client, endpoint)
		if err != nil {
			return 0, 0, err
		}
		var res struct {
			Items []struct {
				Statistics struct {
					ViewCount string `json:"viewCount"`
					LikeCount string `json:"likeCount"`
				} `json:"statistics"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return 0, 0, err
		}
		for _, it := range res.Items {
			v, _ := strconv.Atoi(it.Statistics.ViewCount)
			l, _ := strconv.Atoi(it.Statistics.LikeCount)
			totalViews += v
			totalLikes += l
			count++
		}
	}
	if count == 0 {
		return 0, 0, nil
	}
	return float64(totalViews) / float64(count), float64(totalLikes) / float64(count), nil
}

func ytGet(ctx context.Context, client *http.Client, endpoint string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("youtube API HTTP %d: %s", resp.StatusCode, string(body))
	}
	return body, nil
}
