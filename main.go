package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"salesflow/internal/config"
	"salesflow/internal/crm"
	"salesflow/internal/state"
	"salesflow/internal/workflow"
)

func main() {
	if err := config.LoadEnv(".env"); err != nil {
		log.Fatalf("load .env: %v", err)
	}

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
	// 	log.Fatalf("init google sheets loader: %v", err)
	// }

	// Or HubSpot:
	// leadLoader := crm.NewHubSpotLeadLoader(os.Getenv("HUBSPOT_API_KEY"))

	automation := workflow.NewOutReachAutomation(leadLoader)

	// Lead IDs to process; leave empty to fetch all NEW leads.
	inputs := state.GraphInputState{
		LeadsIDs: []string{},
	}

	output, err := automation.Invoke(ctx, inputs)
	if err != nil {
		log.Fatalf("outreach automation failed: %v", err)
	}
	fmt.Printf("%+v\n", output)
}
