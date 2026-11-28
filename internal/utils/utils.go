package utils

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"salesflow/internal/state"
)

// GetCurrentDate returns today's date in YYYY-MM-DD format.
func GetCurrentDate() string {
	return time.Now().Format("2006-01-02")
}

// GetReport retrieves the content of a report by its title.
func GetReport(reports []state.Report, reportName string) string {
	for _, r := range reports {
		if r.Title == reportName {
			return r.Content
		}
	}
	return ""
}

// SaveReportsLocally writes each non-empty report to ./reports/<Title>.txt.
func SaveReportsLocally(reports []state.Report) error {
	const reportsFolder = "reports"
	if err := os.MkdirAll(reportsFolder, 0o755); err != nil {
		return fmt.Errorf("create reports dir: %w", err)
	}
	for _, r := range reports {
		if r.Title == "" {
			continue
		}
		filePath := filepath.Join(reportsFolder, r.Title+".txt")
		if err := os.WriteFile(filePath, []byte(r.Content), 0o644); err != nil {
			return fmt.Errorf("write report %s: %w", filePath, err)
		}
	}
	return nil
}
