package workflow

import (
	"context"
	"errors"
	"testing"

	"salesflow/internal/state"
)

type mockLoader struct {
	records []map[string]any
	updated map[string]map[string]any
}

func (m *mockLoader) FetchRecords(_ context.Context, _ []string, _ string) ([]map[string]any, error) {
	return m.records, nil
}

func (m *mockLoader) UpdateRecord(_ context.Context, leadID string, updates map[string]any) error {
	if m.updated == nil {
		m.updated = make(map[string]map[string]any)
	}
	m.updated[leadID] = updates
	return nil
}

func TestWorkflowNoLeads(t *testing.T) {
	loader := &mockLoader{}
	app := NewOutReachAutomation(loader, nil)
	out, err := app.Invoke(context.Background(), state.GraphInputState{})
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	if out.NumberLeads != 0 {
		t.Fatalf("expected 0 leads, got %d", out.NumberLeads)
	}
}

func TestCheckIfQualified(t *testing.T) {
	nodes := NewOutReachAutomationNodes(&mockLoader{}, nil)

	if got := nodes.CheckIfQualified(&state.GraphState{LeadScore: "7.5"}); got != "qualified" {
		t.Fatalf("expected qualified, got %s", got)
	}
	if got := nodes.CheckIfQualified(&state.GraphState{LeadScore: "6.9"}); got != "not qualified" {
		t.Fatalf("expected not qualified, got %s", got)
	}
	if got := nodes.CheckIfQualified(&state.GraphState{LeadScore: "invalid"}); got != "not qualified" {
		t.Fatalf("expected not qualified for invalid score, got %s", got)
	}
}

func TestGetNewLeadsFieldMapping(t *testing.T) {
	loader := &mockLoader{
		records: []map[string]any{
			{
				"id":         "rec1",
				"First Name": "Jane",
				"Last Name":  "Doe",
				"Email":      "jane@example.com",
				"Phone":      "555-0100",
				"Address":    "123 Main St",
			},
			{
				"id":        "rec2",
				"firstname": "John",
				"lastname":  "Smith",
				"email":     "john@example.com",
				"phone":     "555-0200",
				"address":   "456 Oak Ave",
			},
		},
	}

	nodes := NewOutReachAutomationNodes(loader, nil)
	gs := &state.GraphState{}
	if err := nodes.GetNewLeads(context.Background(), gs); err != nil {
		t.Fatalf("GetNewLeads failed: %v", err)
	}
	if len(gs.Leads) != 2 {
		t.Fatalf("expected 2 leads, got %d", len(gs.Leads))
	}
	if gs.Leads[0].Name != "Jane Doe" || gs.Leads[0].Email != "jane@example.com" {
		t.Fatalf("unexpected lead[0]: %+v", gs.Leads[0])
	}
	if gs.Leads[1].Name != "John Smith" || gs.Leads[1].Email != "john@example.com" {
		t.Fatalf("unexpected lead[1]: %+v", gs.Leads[1])
	}
}

func TestRunParallelCollectsErrorsAndCancels(t *testing.T) {
	errA := errors.New("boom A")
	errB := errors.New("boom B")
	cancelled := make(chan bool, 1)

	err := runParallel(context.Background(),
		func(ctx context.Context) error { return errA },
		func(ctx context.Context) error { return errB },
		func(ctx context.Context) error {
			<-ctx.Done()
			cancelled <- true
			return nil
		},
	)
	if !errors.Is(err, errA) || !errors.Is(err, errB) {
		t.Fatalf("expected joined errors errA and errB, got %v", err)
	}
	select {
	case <-cancelled:
	default:
		t.Fatalf("expected sibling goroutine to be cancelled")
	}
}
