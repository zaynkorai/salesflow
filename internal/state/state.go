package state

import "errors"

// Sentinel errors for partial-data scenarios.
var (
	ErrProfileNotFound  = errors.New("linkedin profile not found")
	ErrURLNotFound      = errors.New("linkedin URL not found")
	ErrCompanyNotFound  = errors.New("company linkedin profile not found")
	ErrNewsFetchFailed  = errors.New("failed to fetch recent news")
)

// SocialMediaLinks holds discovered blog and social profile URLs for a company.
type SocialMediaLinks struct {
	Blog     string `json:"blog"`
	Facebook string `json:"facebook"`
	Twitter  string `json:"twitter"`
	YouTube  string `json:"youtube"`
}

// Report represents a generated analysis or outreach document.
type Report struct {
	Title      string `json:"title"`
	Content    string `json:"content"`
	IsMarkdown bool   `json:"is_markdown"`
}

// LeadData holds core contact and LinkedIn summary information for a lead.
type LeadData struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Email   string `json:"email"`
	Phone   string `json:"phone"`
	Profile string `json:"profile"`
}

// CompanyData holds scraped and synthesized details about a lead's company.
type CompanyData struct {
	Name             string           `json:"name"`
	Profile          string           `json:"profile"`
	Website          string           `json:"website"`
	SocialMediaLinks SocialMediaLinks `json:"social_media_links"`
}

// GraphInputState defines the initial input to the outreach workflow.
type GraphInputState struct {
	LeadsIDs []string `json:"leads_ids"`
}

// LeadResult holds the outcome for a single lead processing attempt.
type LeadResult struct {
	Lead  LeadData `json:"lead"`
	Score string   `json:"score"`
	Error string   `json:"error,omitempty"`
}

// GraphState holds the mutable state passed between workflow nodes.
type GraphState struct {
	LeadsIDs                 []string    `json:"leads_ids"`
	Leads                    []LeadData  `json:"leads"`
	CurrentLead              *LeadData   `json:"current_lead"`
	LeadScore                string      `json:"lead_score"`
	CompanyData              CompanyData `json:"company_data"`
	Reports                  []Report    `json:"reports"`
	ReportsFolderLink        string      `json:"reports_folder_link"`
	CustomOutreachReportLink string      `json:"custom_outreach_report_link"`
	NumberLeads              int         `json:"number_leads"`
	Results                  []LeadResult `json:"results"`
}

// WebsiteData is the structured LLM output for company website analysis.
type WebsiteData struct {
	Summary  string `json:"summary"`
	BlogURL  string `json:"blog_url"`
	YouTube  string `json:"youtube"`
	Twitter  string `json:"twitter"`
	Facebook string `json:"facebook"`
}

// EmailResponse is the structured LLM output for personalized outreach email generation.
type EmailResponse struct {
	Subject string `json:"subject"`
	Email   string `json:"email"`
}
