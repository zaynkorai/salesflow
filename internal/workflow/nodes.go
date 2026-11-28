package workflow

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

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

const (
	colorReset  = "\033[0m"
	colorYellow = "\033[33m"
	colorGreen  = "\033[32m"
	colorRed    = "\033[31m"
)

// SendEmailDirectly controls whether generated emails are sent immediately via Gmail.
var SendEmailDirectly = false

// SaveToGoogleDocs controls whether all reports are uploaded to Google Docs in addition to local files.
var SaveToGoogleDocs = false

// OutReachAutomationNodes implements each step of the sales outreach workflow.
type OutReachAutomationNodes struct {
	LeadLoader      crm.LeadLoader
	DocsManager     *googleapi.DocsManager
	GmailClient     *googleapi.GmailClient
	LLM             *llm.Client
	DriveFolderName string
	mu              sync.Mutex
}

// NewOutReachAutomationNodes constructs a node runner with the given CRM loader.
func NewOutReachAutomationNodes(loader crm.LeadLoader) *OutReachAutomationNodes {
	auth := googleapi.NewTokenProvider()
	return &OutReachAutomationNodes{
		LeadLoader:  loader,
		DocsManager: googleapi.NewDocsManager(auth),
		GmailClient: googleapi.NewGmailClient(auth),
		LLM:         llm.NewClient(),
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

func (n *OutReachAutomationNodes) GetNewLeads(ctx context.Context, gs *state.GraphState) error {
	fmt.Println(colorYellow + "----- Fetching new leads -----\n" + colorReset)
	rawLeads, err := n.LeadLoader.FetchRecords(ctx, gs.LeadsIDs, "NEW")
	if err != nil {
		return err
	}

	leads := make([]state.LeadData, 0, len(rawLeads))
	for _, raw := range rawLeads {
		id, _ := raw["id"].(string)
		first, _ := raw["First Name"].(string)
		last, _ := raw["Last Name"].(string)
		if first == "" {
			first, _ = raw["firstname"].(string)
		}
		if last == "" {
			last, _ = raw["lastname"].(string)
		}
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

	fmt.Printf("%s----- Fetched %d leads -----\n\n%s", colorYellow, len(leads), colorReset)
	gs.Leads = leads
	gs.NumberLeads = len(leads)
	return nil
}

func (n *OutReachAutomationNodes) CheckForRemainingLeads(gs *state.GraphState) {
	fmt.Println(colorYellow + "----- Checking for remaining leads -----\n" + colorReset)
	if len(gs.Leads) > 0 {
		last := gs.Leads[len(gs.Leads)-1]
		gs.Leads = gs.Leads[:len(gs.Leads)-1]
		gs.CurrentLead = &last
	} else {
		gs.CurrentLead = nil
	}
}

func (n *OutReachAutomationNodes) CheckIfThereMoreLeads(gs *state.GraphState) string {
	if gs.NumberLeads > 0 {
		fmt.Printf("%s----- Found %d more leads -----\n\n%s", colorYellow, gs.NumberLeads, colorReset)
		return "Found leads"
	}
	fmt.Println(colorGreen + "----- Finished, No more leads -----\n" + colorReset)
	return "No more leads"
}

func (n *OutReachAutomationNodes) FetchLinkedInProfileData(ctx context.Context, gs *state.GraphState) error {
	fmt.Println(colorYellow + "----- Searching Lead data on LinkedIn -----\n" + colorReset)
	lead := gs.CurrentLead
	profileSummary, companyName, companyWebsite, companyLinkedInURL, err := tools.ResearchLeadOnLinkedIn(ctx, n.LLM, lead.Name, lead.Email)
	if err != nil {
		return err
	}
	lead.Profile = profileSummary

	companyProfile, err := tools.ResearchLeadCompany(ctx, companyLinkedInURL)
	if err != nil {
		return err
	}

	gs.CompanyData.Name = companyName
	gs.CompanyData.Website = companyWebsite
	gs.CompanyData.Profile = companyProfile
	gs.Reports = nil
	n.DriveFolderName = fmt.Sprintf("%s_%s", lead.Name, companyName)
	return nil
}

func (n *OutReachAutomationNodes) ReviewCompanyWebsite(ctx context.Context, gs *state.GraphState) error {
	fmt.Println(colorYellow + "----- Scraping company website -----\n" + colorReset)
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
			"gemini-1.5-flash",
		)
		if err != nil {
			return err
		}
		gs.CompanyData.SocialMediaLinks.Blog = websiteInfo.BlogURL
		gs.CompanyData.SocialMediaLinks.Facebook = websiteInfo.Facebook
		gs.CompanyData.SocialMediaLinks.Twitter = websiteInfo.Twitter
		gs.CompanyData.SocialMediaLinks.YouTube = websiteInfo.YouTube

		profile, err := tools.GenerateCompanyProfile(ctx, n.LLM, gs.CompanyData.Profile, websiteInfo.Summary)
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

	reportContent, err := n.LLM.Invoke(ctx, prompts.LeadSearchReportPrompt, inputs, "gemini-1.5-flash")
	if err != nil {
		return err
	}

	n.appendReport(gs, state.Report{
		Title:      "General Lead Research Report",
		Content:    reportContent,
		IsMarkdown: true,
	})
	return nil
}

func (n *OutReachAutomationNodes) AnalyzeBlogContent(ctx context.Context, gs *state.GraphState) error {
	fmt.Println(colorYellow + "----- Analyzing company main blog -----\n" + colorReset)
	blogURL := gs.CompanyData.SocialMediaLinks.Blog
	if blogURL == "" {
		return nil
	}
	blogContent, err := scraper.ScrapeWebsiteToMarkdown(ctx, blogURL)
	if err != nil {
		return err
	}
	report, err := n.LLM.Invoke(ctx, prompts.BlogAnalysisPrompt(gs.CompanyData.Name), blogContent, "gemini-1.5-flash")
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
	fmt.Println(colorYellow + "----- Analyzing company social media accounts -----\n" + colorReset)
	ytURL := gs.CompanyData.SocialMediaLinks.YouTube
	if ytURL != "" {
		ytData, err := tools.GetYouTubeStats(ctx, ytURL)
		if err != nil {
			return err
		}
		insight, err := n.LLM.Invoke(ctx, prompts.YouTubeAnalysisPrompt(gs.CompanyData.Name), ytData, "gemini-1.5-flash")
		if err != nil {
			return err
		}
		n.appendReport(gs, state.Report{
			Title:      "Youtube Analysis Report",
			Content:    insight,
			IsMarkdown: true,
		})
	}
	// Facebook and Twitter analysis placeholders preserved from original workflow.
	_ = gs.CompanyData.SocialMediaLinks.Facebook
	_ = gs.CompanyData.SocialMediaLinks.Twitter
	return nil
}

func (n *OutReachAutomationNodes) AnalyzeRecentNews(ctx context.Context, gs *state.GraphState) error {
	fmt.Println(colorYellow + "----- Analyzing recent news about company -----\n" + colorReset)
	recentNews, err := tools.GetRecentNews(ctx, gs.CompanyData.Name)
	if err != nil {
		return err
	}
	prompt := prompts.NewsAnalysisPrompt(gs.CompanyData.Name, 6, utils.GetCurrentDate())
	insight, err := n.LLM.Invoke(ctx, prompt, recentNews, "gemini-1.5-flash")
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
	fmt.Println(colorYellow + "----- Generate Digital presence analysis report -----\n" + colorReset)
	n.mu.Lock()
	reports := append([]state.Report(nil), gs.Reports...)
	n.mu.Unlock()

	inputs := fmt.Sprintf(`
        # **Digital Presence Data:**
        ## **Blog Information:**

        %s
        
        ## **Facebook Information:**

        %s
        
        ## **Twitter Information:**

        %s

        ## **Youtube Information:**

        %s

        # **Recent News:**

        %s
        `,
		utils.GetReport(reports, "Blog Analysis Report"),
		utils.GetReport(reports, "Facebook Analysis Report"),
		utils.GetReport(reports, "Twitter Analysis Report"),
		utils.GetReport(reports, "Youtube Analysis Report"),
		utils.GetReport(reports, "News Analysis Report"),
	)

	prompt := prompts.DigitalPresenceReportPrompt(gs.CompanyData.Name, utils.GetCurrentDate())
	content, err := n.LLM.Invoke(ctx, prompt, inputs, "gemini-1.5-flash")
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
	fmt.Println(colorYellow + "----- Generate global lead analysis report -----\n" + colorReset)
	inputs := fmt.Sprintf(`
        # **Lead & company Information:**

        %s
        
        ---

        # **Digital Presence Information:**

        %s
        `,
		utils.GetReport(gs.Reports, "General Lead Research Report"),
		utils.GetReport(gs.Reports, "Digital Presence Report"),
	)

	prompt := prompts.GlobalLeadResearchReportPrompt(gs.CompanyData.Name, utils.GetCurrentDate())
	fullReport, err := n.LLM.Invoke(ctx, prompt, inputs, "gemini-1.5-flash")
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
	fmt.Println(colorYellow + "----- Scoring lead -----\n" + colorReset)
	globalReport := utils.GetReport(gs.Reports, "Global Lead Analysis Report")
	score, err := n.LLM.Invoke(ctx, prompts.ScoreLeadPrompt, globalReport, "gemini-1.5-pro")
	if err != nil {
		return err
	}
	gs.LeadScore = strings.TrimSpace(score)
	return nil
}

func (n *OutReachAutomationNodes) CheckIfQualified(gs *state.GraphState) string {
	fmt.Printf("Score: %s\n", gs.LeadScore)
	val, err := strconv.ParseFloat(strings.TrimSpace(gs.LeadScore), 64)
	if err == nil && val >= 7 {
		fmt.Println(colorGreen + "Lead is qualified\n" + colorReset)
		return "qualified"
	}
	fmt.Println(colorRed + "Lead is not qualified\n" + colorReset)
	return "not qualified"
}

func (n *OutReachAutomationNodes) GenerateCustomOutreachReport(ctx context.Context, gs *state.GraphState) error {
	fmt.Println(colorYellow + "----- Crafting Custom outreach report based on gathered information -----\n" + colorReset)
	generalReport := utils.GetReport(gs.Reports, "General Lead Research Report")
	globalReport := utils.GetReport(gs.Reports, "Global Lead Analysis Report")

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

	draftReport, err := n.LLM.Invoke(ctx, prompts.GenerateOutreachReportPrompt, inputs, "gemini-1.5-pro")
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

	revisedReport, err := n.LLM.Invoke(ctx, prompts.ProofReaderPrompt, proofInputs, "gemini-1.5-flash")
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
	fmt.Println(colorYellow + "----- Generating personalized email -----\n" + colorReset)
	generalReport := utils.GetReport(gs.Reports, "General Lead Research Report")

	leadData := fmt.Sprintf(`
        # **Lead & company Information:**

        %s

        # Outreach report Link:

        %s
        `, generalReport, gs.CustomOutreachReportLink)

	output, err := llm.InvokeStructured[state.EmailResponse](ctx, n.LLM, prompts.PersonalizeEmailPrompt, leadData, "gemini-1.5-flash")
	if err != nil {
		return err
	}

	if err := n.GmailClient.CreateDraftEmail(ctx, gs.CurrentLead.Email, output.Subject, output.Email); err != nil {
		return err
	}
	if SendEmailDirectly {
		if err := n.GmailClient.SendEmail(ctx, gs.CurrentLead.Email, output.Subject, output.Email); err != nil {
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
	fmt.Println(colorYellow + "----- Generating interview script -----\n" + colorReset)
	globalReport := utils.GetReport(gs.Reports, "Global Lead Analysis Report")

	spinQuestions, err := n.LLM.Invoke(ctx, prompts.GenerateSpinQuestionsPrompt, globalReport, "gemini-1.5-flash")
	if err != nil {
		return err
	}

	inputs := fmt.Sprintf(`
        # **Lead & company Information:**

        %s

        # **SPIN questions:**

        %s
        `, globalReport, spinQuestions)

	script, err := n.LLM.Invoke(ctx, prompts.WriteInterviewScriptPrompt, inputs, "gemini-1.5-flash")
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
	fmt.Println(colorYellow + "----- Save Reports to Google Docs -----\n" + colorReset)
	if err := utils.SaveReportsLocally(gs.Reports); err != nil {
		return err
	}
	if SaveToGoogleDocs {
		for _, r := range gs.Reports {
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
	fmt.Println(colorYellow + "----- Updating CRM records -----\n" + colorReset)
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

func strField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}
