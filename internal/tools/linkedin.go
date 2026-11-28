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
func ExtractLinkedInURL(ctx context.Context, client *llm.Client, results []SearchResult) (string, error) {
	raw, err := json.Marshal(results)
	if err != nil {
		return "", err
	}
	out, err := client.Invoke(ctx, prompts.ExtractLinkedInURLPrompt, string(raw), "gemini-1.5-flash")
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

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-rapidapi-key", os.Getenv("RAPIDAPI_KEY"))
	req.Header.Set("x-rapidapi-host", "fresh-linkedin-profile-data.p.rapidapi.com")

	httpClient := &http.Client{Timeout: 30 * time.Second}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("linkedin scrape failed with status code: %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var data map[string]any
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, err
	}
	return data, nil
}

// ResearchLeadOnLinkedIn searches for the lead's LinkedIn profile, scrapes it, and summarizes it.
func ResearchLeadOnLinkedIn(ctx context.Context, client *llm.Client, leadName, leadEmail string) (profileSummary, companyName, companyWebsite, companyLinkedInURL string, err error) {
	domain := ExtractCompanyName(leadEmail)
	query := fmt.Sprintf("LinkedIn %s %s", leadName, domain)

	searchResults, err := GoogleSearch(ctx, query)
	if err != nil {
		return "", "", "", "", err
	}
	leadURL, err := ExtractLinkedInURL(ctx, client, searchResults)
	if err != nil {
		return "", "", "", "", err
	}
	if leadURL == "" {
		return "Lead LinkedIn URL not found.", "", "", "", nil
	}

	linkedinData, err := ScrapeLinkedIn(ctx, leadURL, false)
	if err != nil {
		return "LinkedIn profile not found", "", "", "", nil
	}
	profileData, ok := linkedinData["data"].(map[string]any)
	if !ok {
		return "LinkedIn profile not found", "", "", "", nil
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
	profileSummary, err = client.Invoke(ctx, prompts.SummarizeLinkedInProfilePrompt, inputs, "gemini-1.5-flash")
	if err != nil {
		return "", companyName, companyWebsite, companyLinkedInURL, err
	}
	return profileSummary, companyName, companyWebsite, companyLinkedInURL, nil
}
