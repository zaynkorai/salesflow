package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"salesflow/internal/llm"
	"salesflow/internal/prompts"
	"salesflow/internal/retry"
	"salesflow/internal/state"
)

// ExtractCompanyName extracts the domain portion from a professional email address.
func ExtractCompanyName(email string) string {
	parts := strings.Split(email, "@")
	if len(parts) < 2 || parts[1] == "" {
		return "Company not found"
	}
	return parts[1]
}

// ExtractLinkedInURLBase finds the first linkedin.com/in URL directly from search results.
func ExtractLinkedInURLBase(results []SearchResult) string {
	for _, r := range results {
		if strings.Contains(r.Link, "linkedin.com/in") {
			return r.Link
		}
	}
	return ""
}

// ExtractLinkedInURL uses the LLM to select the personal LinkedIn URL from Google search results.
func ExtractLinkedInURL(ctx context.Context, client *llm.Client, results []SearchResult, model string) (string, error) {
	raw, err := json.Marshal(results)
	if err != nil {
		return "", err
	}
	out, err := client.Invoke(ctx, prompts.ExtractLinkedInURLPrompt, string(raw), model)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// ScrapeLinkedIn calls the RapidAPI Fresh LinkedIn Profile Data API for a person or company URL.
func ScrapeLinkedIn(ctx context.Context, linkedinURL string, isCompany bool) (map[string]any, error) {
	base := "https://fresh-linkedin-profile-data.p.rapidapi.com/get-linkedin-profile"
	if isCompany {
		base = "https://fresh-linkedin-profile-data.p.rapidapi.com/get-company-by-linkedinurl"
	}
	endpoint := base + "?linkedin_url=" + url.QueryEscape(linkedinURL)

	var data map[string]any
	err := retry.Do(ctx, retry.DefaultMaxRetries, func() error {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if reqErr != nil {
			return reqErr
		}
		req.Header.Set("x-rapidapi-key", os.Getenv("RAPIDAPI_KEY"))
		req.Header.Set("x-rapidapi-host", "fresh-linkedin-profile-data.p.rapidapi.com")

		httpClient := &http.Client{Timeout: 30 * time.Second}
		resp, respErr := httpClient.Do(req)
		if respErr != nil {
			return respErr
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("linkedin scrape HTTP %d", resp.StatusCode)
		}
		body, bodyErr := io.ReadAll(resp.Body)
		if bodyErr != nil {
			return bodyErr
		}
		return json.Unmarshal(body, &data)
	})
	return data, err
}

// ResearchLeadOnLinkedIn searches for the lead's LinkedIn profile, scrapes it, and summarizes it.
// Returns typed errors (state.ErrURLNotFound, state.ErrProfileNotFound) instead of sentinel strings.
func ResearchLeadOnLinkedIn(ctx context.Context, client *llm.Client, leadName, leadEmail, model string) (profileSummary, companyName, companyWebsite, companyLinkedInURL string, err error) {
	domain := ExtractCompanyName(leadEmail)
	query := fmt.Sprintf("LinkedIn %s %s", leadName, domain)

	searchResults, err := GoogleSearch(ctx, query)
	if err != nil {
		return "", "", "", "", fmt.Errorf("search for linkedin profile: %w", err)
	}
	leadURL, err := ExtractLinkedInURL(ctx, client, searchResults, model)
	if err != nil {
		return "", "", "", "", fmt.Errorf("extract linkedin URL: %w", err)
	}
	if leadURL == "" {
		return "", "", "", "", state.ErrURLNotFound
	}

	linkedinData, err := ScrapeLinkedIn(ctx, leadURL, false)
	if err != nil {
		return "", "", "", "", fmt.Errorf("scrape linkedin profile: %w", err)
	}
	profileData, ok := linkedinData["data"].(map[string]any)
	if !ok {
		return "", "", "", "", state.ErrProfileNotFound
	}

	leadProfileContent := map[string]any{
		"about":     profileData["about"],
		"full_name": profileData["full_name"],
		"location":  profileData["location"],
		"city":      profileData["city"],
		"country":   profileData["country"],
		"skills":    profileData["skills"],
		"current_company": map[string]any{
			"name":       profileData["company"],
			"industry":   profileData["company_industry"],
			"join_month": profileData["current_company_join_month"],
			"join_year":  profileData["current_company_join_year"],
		},
		"educations":           profileData["educations"],
		"experiences":          profileData["experiences"],
		"certifications":       profileData["certifications"],
		"organizations":        profileData["organizations"],
		"volunteer_experience": profileData["volunteers"],
		"awards":               profileData["honors_and_awards"],
	}

	companyName, _ = profileData["company"].(string)
	companyWebsite, _ = profileData["company_website"].(string)
	companyLinkedInURL, _ = profileData["company_linkedin_url"].(string)

	contentJSON, _ := json.MarshalIndent(leadProfileContent, "", "  ")
	inputs := fmt.Sprintf("# Lead Name: %s\n\n# LinkedIn Scraped Information:\n%s", leadName, string(contentJSON))
	profileSummary, err = client.Invoke(ctx, prompts.SummarizeLinkedInProfilePrompt, inputs, model)
	if err != nil {
		return "", companyName, companyWebsite, companyLinkedInURL, fmt.Errorf("summarize linkedin profile: %w", err)
	}
	return profileSummary, companyName, companyWebsite, companyLinkedInURL, nil
}
