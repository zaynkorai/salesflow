package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"salesflow/internal/config"
	"salesflow/internal/crm"
	"salesflow/internal/state"
	"salesflow/internal/workflow"
)

func main() {
	if err := config.LoadEnv(".env"); err != nil {
		slog.Error("failed to load .env", "error", err)
		os.Exit(1)
	}

	cfg := config.DefaultConfig()
	ctx := context.Background()

	// Use Airtable for accessing your leads list.
	leadLoader := crm.NewAirtableLeadLoader(
		os.Getenv("AIRTABLE_ACCESS_TOKEN"),
		os.Getenv("AIRTABLE_BASE_ID"),
		os.Getenv("AIRTABLE_TABLE_NAME"),
	)

	// Alternatively, use Google Sheets:
	// leadLoader, err := crm.NewGoogleSheetLeadLoader(ctx, nil, os.Getenv("SHEET_ID"), "")
	// if err != nil {
	// 	slog.Error("init google sheets loader", "error", err)
	// 	os.Exit(1)
	// }

	// Or HubSpot:
	// leadLoader := crm.NewHubSpotLeadLoader(os.Getenv("HUBSPOT_API_KEY"))

	automation := workflow.NewOutReachAutomation(leadLoader, cfg)

	// Lead IDs to process; leave empty to fetch all NEW leads.
	inputs := state.GraphInputState{
		LeadsIDs: []string{},
	}

	output, err := automation.Invoke(ctx, inputs)
	if err != nil {
		slog.Error("outreach automation failed", "error", err)
		os.Exit(1)
	}
	fmt.Printf("%+v\n", output)
}
