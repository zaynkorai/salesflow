package workflow

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"salesflow/internal/config"
	"salesflow/internal/crm"
	"salesflow/internal/googleapi"
	"salesflow/internal/llm"
	"salesflow/internal/prompts"
	"salesflow/internal/rag"
	"salesflow/internal/scraper"
	"salesflow/internal/state"
	"salesflow/internal/tools"
	"salesflow/internal/utils"
)

// OutReachAutomationNodes implements each step of the sales outreach workflow.
type OutReachAutomationNodes struct {
	Config          *config.AppConfig
	LeadLoader      crm.LeadLoader
	DocsManager     *googleapi.DocsManager
	GmailClient     *googleapi.GmailClient
	LLM             *llm.Client
	DriveFolderName string
	mu              sync.Mutex
}

// NewOutReachAutomationNodes constructs a node runner with the given CRM loader and config.
func NewOutReachAutomationNodes(loader crm.LeadLoader, cfg *config.AppConfig) *OutReachAutomationNodes {
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	auth := googleapi.NewTokenProvider()
	return &OutReachAutomationNodes{
		Config:      cfg,
		LeadLoader:  loader,
		DocsManager: googleapi.NewDocsManager(auth),
		GmailClient: googleapi.NewGmailClient(auth),
		LLM:         llm.NewClient(cfg.Provider),
	}
}

func (n *OutReachAutomationNodes) appendReport(gs *state.GraphState, r state.Report) {
	if r.Title == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	gs.Reports = append(gs.Reports, r)
}

func (n *OutReachAutomationNodes) getReport(gs *state.GraphState, title string) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return utils.GetReport(gs.Reports, title)
}

func (n *OutReachAutomationNodes) snapshotReports(gs *state.GraphState) []state.Report {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]state.Report(nil), gs.Reports...)
}

func (n *OutReachAutomationNodes) GetNewLeads(ctx context.Context, gs *state.GraphState) error {
	slog.Info("fetching new leads")
	rawLeads, err := n.LeadLoader.FetchRecords(ctx, gs.LeadsIDs, "NEW")
	if err != nil {
		return err
	}

	leads := make([]state.LeadData, 0, len(rawLeads))
	for _, raw := range rawLeads {
		id, _ := raw["id"].(string)
		first := strField(raw, "First Name", "firstname")
		last := strField(raw, "Last Name", "lastname")
		email := strField(raw, "Email", "email")
		phone := strField(raw, "Phone", "phone")
		address := strField(raw, "Address", "address")

		leads = append(leads, state.LeadData{
			ID:      id,
			Name:    strings.TrimSpace(first + " " + last),
			Email:   email,
			Phone:   phone,
			Address: address,
		})
	}

	slog.Info("fetched leads", "count", len(leads))
	gs.Leads = leads
	gs.NumberLeads = len(leads)
	return nil
}

func (n *OutReachAutomationNodes) FetchLinkedInProfileData(ctx context.Context, gs *state.GraphState) error {
	lead := gs.CurrentLead
	if lead == nil {
		return fmt.Errorf("no current lead set")
	}
	start := time.Now()
	slog.Info("searching lead data on LinkedIn", "lead_id", lead.ID, "lead_name", lead.Name)

	profileSummary, companyName, companyWebsite, companyLinkedInURL, err := tools.ResearchLeadOnLinkedIn(
		ctx, n.LLM, lead.Name, lead.Email, n.Config.ModelFast,
	)
	if err != nil {
		if errors.Is(err, state.ErrURLNotFound) || errors.Is(err, state.ErrProfileNotFound) {
			slog.Warn("lead LinkedIn profile unavailable, continuing with partial data", "lead_id", lead.ID, "reason", err)
			lead.Profile = ""
		} else {
			return err
		}
	} else {
		lead.Profile = profileSummary
	}

	var companyProfile string
	if companyLinkedInURL != "" {
		cp, cpErr := tools.ResearchLeadCompany(ctx, companyLinkedInURL)
		if cpErr != nil {
			if errors.Is(cpErr, state.ErrCompanyNotFound) {
				slog.Warn("company LinkedIn profile unavailable", "company", companyName, "reason", cpErr)
			} else {
				return cpErr
			}
		} else {
			companyProfile = cp
		}
	}

	gs.CompanyData.Name = companyName
	gs.CompanyData.Website = companyWebsite
	gs.CompanyData.Profile = companyProfile
	gs.Reports = nil
	n.DriveFolderName = fmt.Sprintf("%s_%s", lead.Name, companyName)

	slog.Info("fetched LinkedIn data", "lead_id", lead.ID, "company", companyName, "duration", time.Since(start))
	return nil
}

func (n *OutReachAutomationNodes) ReviewCompanyWebsite(ctx context.Context, gs *state.GraphState) error {
	start := time.Now()
	slog.Info("reviewing company website", "website", gs.CompanyData.Website)

	if gs.CompanyData.Website != "" {
		content, err := scraper.ScrapeWebsiteToMarkdown(ctx, gs.CompanyData.Website)
		if err != nil {
			return err
		}
		websiteInfo, err := llm.InvokeStructured[state.WebsiteData](
			ctx,
			n.LLM,
			prompts.WebsiteAnalysisPrompt(gs.CompanyData.Website),
			content,
			n.Config.ModelFast,
		)
		if err != nil {
			return err
		}
		gs.CompanyData.SocialMediaLinks.Blog = websiteInfo.BlogURL
		gs.CompanyData.SocialMediaLinks.Facebook = websiteInfo.Facebook
		gs.CompanyData.SocialMediaLinks.Twitter = websiteInfo.Twitter
		gs.CompanyData.SocialMediaLinks.YouTube = websiteInfo.YouTube

		profile, err := tools.GenerateCompanyProfile(ctx, n.LLM, gs.CompanyData.Profile, websiteInfo.Summary, n.Config.ModelFast)
		if err != nil {
			return err
		}
		gs.CompanyData.Profile = profile
	}

	inputs := fmt.Sprintf(`
        # **Lead Profile:**

        %s

        # **Company Information:**

        %s
        `, gs.CurrentLead.Profile, gs.CompanyData.Profile)

	reportContent, err := n.LLM.Invoke(ctx, prompts.LeadSearchReportPrompt, inputs, n.Config.ModelFast)
	if err != nil {
		return err
	}

	n.appendReport(gs, state.Report{
		Title:      "General Lead Research Report",
		Content:    reportContent,
		IsMarkdown: true,
	})
	slog.Info("reviewed company website", "duration", time.Since(start))
	return nil
}

func (n *OutReachAutomationNodes) AnalyzeBlogContent(ctx context.Context, gs *state.GraphState) error {
	blogURL := gs.CompanyData.SocialMediaLinks.Blog
	companyName := gs.CompanyData.Name
	if blogURL == "" {
		return nil
	}
	slog.Info("analyzing company blog", "url", blogURL)
	blogContent, err := scraper.ScrapeWebsiteToMarkdown(ctx, blogURL)
	if err != nil {
		return err
	}
	report, err := n.LLM.Invoke(ctx, prompts.BlogAnalysisPrompt(companyName), blogContent, n.Config.ModelFast)
	if err != nil {
		return err
	}
	n.appendReport(gs, state.Report{
		Title:      "Blog Analysis Report",
		Content:    report,
		IsMarkdown: true,
	})
	return nil
}

func (n *OutReachAutomationNodes) AnalyzeSocialMediaContent(ctx context.Context, gs *state.GraphState) error {
	ytURL := gs.CompanyData.SocialMediaLinks.YouTube
	companyName := gs.CompanyData.Name
	if ytURL == "" {
		return nil
	}
	slog.Info("analyzing company YouTube channel", "url", ytURL)
	ytData, err := tools.GetYouTubeStats(ctx, ytURL)
	if err != nil {
		return err
	}
	insight, err := n.LLM.Invoke(ctx, prompts.YouTubeAnalysisPrompt(companyName), ytData, n.Config.ModelFast)
	if err != nil {
		return err
	}
	n.appendReport(gs, state.Report{
		Title:      "Youtube Analysis Report",
		Content:    insight,
		IsMarkdown: true,
	})
	return nil
}

func (n *OutReachAutomationNodes) AnalyzeRecentNews(ctx context.Context, gs *state.GraphState) error {
	companyName := gs.CompanyData.Name
	if companyName == "" {
		return nil
	}
	slog.Info("analyzing recent news", "company", companyName)
	recentNews, err := tools.GetRecentNews(ctx, companyName)
	if err != nil {
		return err
	}
	prompt := prompts.NewsAnalysisPrompt(companyName, 6, utils.GetCurrentDate())
	insight, err := n.LLM.Invoke(ctx, prompt, recentNews, n.Config.ModelFast)
	if err != nil {
		return err
	}
	n.appendReport(gs, state.Report{
		Title:      "News Analysis Report",
		Content:    insight,
		IsMarkdown: true,
	})
	return nil
}

func (n *OutReachAutomationNodes) GenerateDigitalPresenceReport(ctx context.Context, gs *state.GraphState) error {
	slog.Info("generating digital presence report", "company", gs.CompanyData.Name)
	reports := n.snapshotReports(gs)

	inputs := fmt.Sprintf(`
        # **Digital Presence Data:**
        ## **Blog Information:**

        %s

        ## **Youtube Information:**

        %s

        # **Recent News:**

        %s
        `,
		utils.GetReport(reports, "Blog Analysis Report"),
		utils.GetReport(reports, "Youtube Analysis Report"),
		utils.GetReport(reports, "News Analysis Report"),
	)

	prompt := prompts.DigitalPresenceReportPrompt(gs.CompanyData.Name, utils.GetCurrentDate())
	content, err := n.LLM.Invoke(ctx, prompt, inputs, n.Config.ModelFast)
	if err != nil {
		return err
	}
	n.appendReport(gs, state.Report{
		Title:      "Digital Presence Report",
		Content:    content,
		IsMarkdown: true,
	})
	return nil
}

func (n *OutReachAutomationNodes) GenerateFullLeadResearchReport(ctx context.Context, gs *state.GraphState) error {
	slog.Info("generating global lead analysis report", "company", gs.CompanyData.Name)
	inputs := fmt.Sprintf(`
        # **Lead & company Information:**

        %s

        ---

        # **Digital Presence Information:**

        %s
        `,
		n.getReport(gs, "General Lead Research Report"),
		n.getReport(gs, "Digital Presence Report"),
	)

	prompt := prompts.GlobalLeadResearchReportPrompt(gs.CompanyData.Name, utils.GetCurrentDate())
	fullReport, err := n.LLM.Invoke(ctx, prompt, inputs, n.Config.ModelFast)
	if err != nil {
		return err
	}
	n.appendReport(gs, state.Report{
		Title:      "Global Lead Analysis Report",
		Content:    fullReport,
		IsMarkdown: true,
	})
	return nil
}

func (n *OutReachAutomationNodes) ScoreLead(ctx context.Context, gs *state.GraphState) error {
	slog.Info("scoring lead", "lead_id", gs.CurrentLead.ID)
	globalReport := n.getReport(gs, "Global Lead Analysis Report")
	score, err := n.LLM.Invoke(ctx, prompts.ScoreLeadPrompt, globalReport, n.Config.ModelStrong)
	if err != nil {
		return err
	}
	gs.LeadScore = strings.TrimSpace(score)
	return nil
}

func (n *OutReachAutomationNodes) CheckIfQualified(gs *state.GraphState) string {
	threshold := n.Config.QualificationThreshold
	if threshold <= 0 {
		threshold = 7.0
	}
	val, err := strconv.ParseFloat(strings.TrimSpace(gs.LeadScore), 64)
	if err == nil && val >= threshold {
		slog.Info("lead qualified", "score", gs.LeadScore, "threshold", threshold)
		return "qualified"
	}
	slog.Info("lead not qualified", "score", gs.LeadScore, "threshold", threshold)
	return "not qualified"
}

func (n *OutReachAutomationNodes) GenerateCustomOutreachReport(ctx context.Context, gs *state.GraphState) error {
	slog.Info("crafting custom outreach report", "lead_id", gs.CurrentLead.ID)
	generalReport := n.getReport(gs, "General Lead Research Report")
	globalReport := n.getReport(gs, "Global Lead Analysis Report")

	caseStudy, err := rag.FetchSimilarCaseStudy(ctx, n.LLM, generalReport)
	if err != nil {
		return err
	}

	inputs := fmt.Sprintf(`
        **Research Report:**

        %s

        ---

        **Case Study:**

        %s
        `, globalReport, caseStudy)

	draftReport, err := n.LLM.Invoke(ctx, prompts.GenerateOutreachReportPrompt, inputs, n.Config.ModelStrong)
	if err != nil {
		return err
	}

	proofInputs := fmt.Sprintf(`
        %s

        ---

        **Correct Links:**

        ** Our website link**: https://elevateAI.com
        ** Case study link**: https://elevateAI.com/case-studies/A
        `, draftReport)

	revisedReport, err := n.LLM.Invoke(ctx, prompts.ProofReaderPrompt, proofInputs, n.Config.ModelFast)
	if err != nil {
		return err
	}

	doc, err := n.DocsManager.AddDocument(ctx, revisedReport, "Outreach Report", n.DriveFolderName, true, true, true)
	if err != nil {
		return err
	}
	gs.CustomOutreachReportLink = doc.ShareableURL
	gs.ReportsFolderLink = doc.FolderURL
	return nil
}

func (n *OutReachAutomationNodes) GeneratePersonalizedEmail(ctx context.Context, gs *state.GraphState) error {
	slog.Info("generating personalized email", "lead_id", gs.CurrentLead.ID)
	generalReport := n.getReport(gs, "General Lead Research Report")
	recipientEmail := gs.CurrentLead.Email
	outreachLink := gs.CustomOutreachReportLink

	leadData := fmt.Sprintf(`
        # **Lead & company Information:**

        %s

        # Outreach report Link:

        %s
        `, generalReport, outreachLink)

	output, err := llm.InvokeStructured[state.EmailResponse](ctx, n.LLM, prompts.PersonalizeEmailPrompt, leadData, n.Config.ModelFast)
	if err != nil {
		return err
	}

	if err := n.GmailClient.CreateDraftEmail(ctx, recipientEmail, output.Subject, output.Email); err != nil {
		return err
	}
	if n.Config.SendEmailDirectly {
		if err := n.GmailClient.SendEmail(ctx, recipientEmail, output.Subject, output.Email); err != nil {
			return err
		}
	}

	n.appendReport(gs, state.Report{
		Title:      "Personalized Email",
		Content:    output.Email,
		IsMarkdown: false,
	})
	return nil
}

func (n *OutReachAutomationNodes) GenerateInterviewScript(ctx context.Context, gs *state.GraphState) error {
	slog.Info("generating interview script", "lead_id", gs.CurrentLead.ID)
	globalReport := n.getReport(gs, "Global Lead Analysis Report")

	spinQuestions, err := n.LLM.Invoke(ctx, prompts.GenerateSpinQuestionsPrompt, globalReport, n.Config.ModelFast)
	if err != nil {
		return err
	}

	inputs := fmt.Sprintf(`
        # **Lead & company Information:**

        %s

        # **SPIN questions:**

        %s
        `, globalReport, spinQuestions)

	script, err := n.LLM.Invoke(ctx, prompts.WriteInterviewScriptPrompt, inputs, n.Config.ModelFast)
	if err != nil {
		return err
	}

	n.appendReport(gs, state.Report{
		Title:      "Interview Script",
		Content:    script,
		IsMarkdown: true,
	})
	return nil
}

func (n *OutReachAutomationNodes) SaveReportsToGoogleDocs(ctx context.Context, gs *state.GraphState) error {
	slog.Info("saving reports", "save_to_google_docs", n.Config.SaveToGoogleDocs)
	reports := n.snapshotReports(gs)
	if err := utils.SaveReportsLocally(reports); err != nil {
		return err
	}
	if n.Config.SaveToGoogleDocs {
		for _, r := range reports {
			if r.Title == "" {
				continue
			}
			if _, err := n.DocsManager.AddDocument(ctx, r.Content, r.Title, n.DriveFolderName, false, false, r.IsMarkdown); err != nil {
				return err
			}
		}
	}
	return nil
}

func (n *OutReachAutomationNodes) UpdateCRM(ctx context.Context, gs *state.GraphState) error {
	slog.Info("updating CRM records", "lead_id", gs.CurrentLead.ID)
	newData := map[string]any{
		"Status":           "ATTEMPTED_TO_CONTACT",
		"Score":            gs.LeadScore,
		"Analysis Reports": gs.ReportsFolderLink,
		"Outreach Report":  gs.CustomOutreachReportLink,
		"Last Contacted":   utils.GetCurrentDate(),
	}
	if err := n.LeadLoader.UpdateRecord(ctx, gs.CurrentLead.ID, newData); err != nil {
		return err
	}
	gs.Reports = nil
	gs.NumberLeads--
	return nil
}

// MarkLeadError updates a lead's CRM status to ERROR when processing fails.
func (n *OutReachAutomationNodes) MarkLeadError(ctx context.Context, leadID string, leadErr error) error {
	updates := map[string]any{
		"Status":         "ERROR",
		"Last Contacted": utils.GetCurrentDate(),
	}
	return n.LeadLoader.UpdateRecord(ctx, leadID, updates)
}

func strField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}
