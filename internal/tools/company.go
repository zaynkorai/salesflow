package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"salesflow/internal/llm"
	"salesflow/internal/prompts"
	"salesflow/internal/state"
)

// ResearchLeadCompany scrapes a company's LinkedIn profile and returns structured details.
// Returns state.ErrCompanyNotFound if the URL is empty or scraping fails.
func ResearchLeadCompany(ctx context.Context, linkedinURL string) (string, error) {
	if linkedinURL == "" {
		return "", state.ErrCompanyNotFound
	}
	companyPage, err := ScrapeLinkedIn(ctx, linkedinURL, true)
	if err != nil {
		return "", fmt.Errorf("scrape company linkedin: %w", err)
	}
	companyProfile, ok := companyPage["data"].(map[string]any)
	if !ok {
		return "", state.ErrCompanyNotFound
	}

	structured := map[string]any{
		"company_name":   companyProfile["company_name"],
		"description":    companyProfile["description"],
		"year_founded":   companyProfile["year_founded"],
		"industries":     companyProfile["industries"],
		"specialties":    companyProfile["specialties"],
		"employee_count": companyProfile["employee_count"],
		"social_metrics": map[string]any{
			"follower_count": companyProfile["follower_count"],
		},
		"locations": companyProfile["locations"],
	}
	b, err := json.Marshal(structured)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// GenerateCompanyProfile synthesizes LinkedIn and website summaries into a 300-word company profile.
func GenerateCompanyProfile(ctx context.Context, client *llm.Client, companyLinkedInInfo, scrapedWebsite, model string) (string, error) {
	inputs := fmt.Sprintf("# Scraped Website:\n %s\n\n# Company LinkedIn Information:\n%s", scrapedWebsite, companyLinkedInInfo)
	return client.Invoke(ctx, prompts.CreateCompanyProfilePrompt, inputs, model)
}
