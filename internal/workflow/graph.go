package workflow

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"salesflow/internal/config"
	"salesflow/internal/crm"
	"salesflow/internal/state"
)

// OutReachAutomation orchestrates the multi-step lead research and outreach workflow.
type OutReachAutomation struct {
	nodes *OutReachAutomationNodes
}

// NewOutReachAutomation constructs an OutReachAutomation workflow with the given CRM loader and config.
// If cfg is nil, config.DefaultConfig() is used.
func NewOutReachAutomation(loader crm.LeadLoader, cfg *config.AppConfig) *OutReachAutomation {
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	return &OutReachAutomation{
		nodes: NewOutReachAutomationNodes(loader, cfg),
	}
}

// Invoke runs the outreach automation workflow for all fetched leads, isolating per-lead failures.
func (a *OutReachAutomation) Invoke(ctx context.Context, input state.GraphInputState) (*state.GraphState, error) {
	gs := &state.GraphState{
		LeadsIDs: input.LeadsIDs,
	}

	if err := a.nodes.GetNewLeads(ctx, gs); err != nil {
		return gs, err
	}

	for i := range gs.Leads {
		if ctx.Err() != nil {
			return gs, ctx.Err()
		}

		lead := gs.Leads[i]
		gs.CurrentLead = &lead
		gs.CompanyData = state.CompanyData{}
		gs.Reports = nil
		gs.LeadScore = ""
		gs.ReportsFolderLink = ""
		gs.CustomOutreachReportLink = ""

		if err := a.processLead(ctx, gs); err != nil {
			slog.Error("lead processing failed", "lead_id", lead.ID, "lead_name", lead.Name, "error", err)
			gs.Results = append(gs.Results, state.LeadResult{
				Lead:  lead,
				Error: err.Error(),
			})
			// Best-effort CRM update to mark lead as ERROR.
			if crmErr := a.nodes.MarkLeadError(ctx, lead.ID, err); crmErr != nil {
				slog.Warn("failed to mark lead error in CRM", "lead_id", lead.ID, "error", crmErr)
			}
			gs.NumberLeads--
			continue
		}

		gs.Results = append(gs.Results, state.LeadResult{
			Lead:  lead,
			Score: gs.LeadScore,
		})
	}

	gs.CurrentLead = nil
	slog.Info("workflow finished", "processed", len(gs.Results))
	return gs, nil
}

func (a *OutReachAutomation) processLead(ctx context.Context, gs *state.GraphState) error {
	if err := a.nodes.FetchLinkedInProfileData(ctx, gs); err != nil {
		return err
	}
	if err := a.nodes.ReviewCompanyWebsite(ctx, gs); err != nil {
		return err
	}

	// Branch into parallel analyses: blog, social media, and recent news.
	if err := runParallel(ctx,
		func(c context.Context) error { return a.nodes.AnalyzeBlogContent(c, gs) },
		func(c context.Context) error { return a.nodes.AnalyzeSocialMediaContent(c, gs) },
		func(c context.Context) error { return a.nodes.AnalyzeRecentNews(c, gs) },
	); err != nil {
		return err
	}

	if err := a.nodes.GenerateDigitalPresenceReport(ctx, gs); err != nil {
		return err
	}
	if err := a.nodes.GenerateFullLeadResearchReport(ctx, gs); err != nil {
		return err
	}
	if err := a.nodes.ScoreLead(ctx, gs); err != nil {
		return err
	}

	if a.nodes.CheckIfQualified(gs) == "qualified" {
		if err := a.nodes.GenerateCustomOutreachReport(ctx, gs); err != nil {
			return err
		}
		// Branch into parallel outreach creation: personalized email and interview script.
		if err := runParallel(ctx,
			func(c context.Context) error { return a.nodes.GeneratePersonalizedEmail(c, gs) },
			func(c context.Context) error { return a.nodes.GenerateInterviewScript(c, gs) },
		); err != nil {
			return err
		}
	}

	if err := a.nodes.SaveReportsToGoogleDocs(ctx, gs); err != nil {
		return err
	}
	return a.nodes.UpdateCRM(ctx, gs)
}

// runParallel executes fns concurrently, cancelling remaining goroutines on the first error
// and returning all collected errors joined via errors.Join.
func runParallel(ctx context.Context, fns ...func(context.Context) error) error {
	pctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	errs := make(chan error, len(fns))
	for _, fn := range fns {
		wg.Add(1)
		go func(f func(context.Context) error) {
			defer wg.Done()
			if err := f(pctx); err != nil {
				errs <- err
				cancel()
			}
		}(fn)
	}
	wg.Wait()
	close(errs)

	var allErrs []error
	for err := range errs {
		if err != nil {
			allErrs = append(allErrs, err)
		}
	}
	return errors.Join(allErrs...)
}
