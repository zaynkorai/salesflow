package crm

import "context"

// AvailableStatuses lists valid lead status values across CRM backends.
var AvailableStatuses = []string{
	"NEW",
	"UNQUALIFIED",
	"ATTEMPTED_TO_CONTACT",
	"ERROR",
}

// LeadLoader defines the interface for fetching and updating lead records in a CRM.
type LeadLoader interface {
	FetchRecords(ctx context.Context, leadIDs []string, statusFilter string) ([]map[string]any, error)
	UpdateRecord(ctx context.Context, leadID string, updates map[string]any) error
}
