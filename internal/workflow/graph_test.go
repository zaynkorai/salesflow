package workflow

import (
	"context"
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
	app := NewOutReachAutomation(loader)
	out, err := app.Invoke(context.Background(), state.GraphInputState{})
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	if out.NumberLeads != 0 {
		t.Fatalf("expected 0 leads, got %d", out.NumberLeads)
	}
}

func TestCheckIfQualified(t *testing.T) {
	nodes := NewOutReachAutomationNodes(&mockLoader{})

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
