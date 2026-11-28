package workflow

import (
	"context"
	"sync"

	"salesflow/internal/crm"
	"salesflow/internal/state"
)

// OutReachAutomation orchestrates the multi-step lead research and outreach workflow.
type OutReachAutomation struct {
	nodes *OutReachAutomationNodes
}

// NewOutReachAutomation constructs an OutReachAutomation workflow with the given CRM loader.
func NewOutReachAutomation(loader crm.LeadLoader) *OutReachAutomation {
	return &OutReachAutomation{
		nodes: NewOutReachAutomationNodes(loader),
	}
}

// Invoke runs the full outreach automation workflow for the provided input state.
func (a *OutReachAutomation) Invoke(ctx context.Context, input state.GraphInputState) (*state.GraphState, error) {
	gs := &state.GraphState{
		LeadsIDs: input.LeadsIDs,
	}

	if err := a.nodes.GetNewLeads(ctx, gs); err != nil {
		return gs, err
	}

	for {
		a.nodes.CheckForRemainingLeads(gs)
		if a.nodes.CheckIfThereMoreLeads(gs) == "No more leads" {
			break
		}

		if err := a.nodes.FetchLinkedInProfileData(ctx, gs); err != nil {
			return gs, err
		}
		if err := a.nodes.ReviewCompanyWebsite(ctx, gs); err != nil {
			return gs, err
		}

		// Branch into parallel analyses: blog, social media, and recent news.
		if err := runParallel(ctx,
			func(c context.Context) error { return a.nodes.AnalyzeBlogContent(c, gs) },
			func(c context.Context) error { return a.nodes.AnalyzeSocialMediaContent(c, gs) },
			func(c context.Context) error { return a.nodes.AnalyzeRecentNews(c, gs) },
		); err != nil {
			return gs, err
		}

		if err := a.nodes.GenerateDigitalPresenceReport(ctx, gs); err != nil {
			return gs, err
		}
		if err := a.nodes.GenerateFullLeadResearchReport(ctx, gs); err != nil {
			return gs, err
		}
		if err := a.nodes.ScoreLead(ctx, gs); err != nil {
			return gs, err
		}

		if a.nodes.CheckIfQualified(gs) == "qualified" {
			if err := a.nodes.GenerateCustomOutreachReport(ctx, gs); err != nil {
				return gs, err
			}
			// Branch into parallel outreach creation: personalized email and interview script.
			if err := runParallel(ctx,
				func(c context.Context) error { return a.nodes.GeneratePersonalizedEmail(c, gs) },
				func(c context.Context) error { return a.nodes.GenerateInterviewScript(c, gs) },
			); err != nil {
				return gs, err
			}
		}

		if err := a.nodes.SaveReportsToGoogleDocs(ctx, gs); err != nil {
			return gs, err
		}
		if err := a.nodes.UpdateCRM(ctx, gs); err != nil {
			return gs, err
		}
	}

	return gs, nil
}

func runParallel(ctx context.Context, fns ...func(context.Context) error) error {
	var wg sync.WaitGroup
	errs := make(chan error, len(fns))
	for _, fn := range fns {
		wg.Add(1)
		go func(f func(context.Context) error) {
			defer wg.Done()
			if err := f(ctx); err != nil {
				errs <- err
			}
		}(fn)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
