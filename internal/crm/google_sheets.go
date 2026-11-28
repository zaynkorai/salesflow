package crm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"salesflow/internal/googleapi"
)

// GoogleSheetLeadLoader loads and updates lead records in Google Sheets via Sheets API v4.
type GoogleSheetLeadLoader struct {
	auth          *googleapi.TokenProvider
	SpreadsheetID string
	SheetName     string
}

// NewGoogleSheetLeadLoader constructs a GoogleSheetLeadLoader. If sheetName is empty, it uses the first sheet.
func NewGoogleSheetLeadLoader(ctx context.Context, auth *googleapi.TokenProvider, spreadsheetID, sheetName string) (*GoogleSheetLeadLoader, error) {
	if auth == nil {
		auth = googleapi.NewTokenProvider()
	}
	loader := &GoogleSheetLeadLoader{
		auth:          auth,
		SpreadsheetID: spreadsheetID,
		SheetName:     sheetName,
	}
	if loader.SheetName == "" {
		name, err := loader.getFirstSheetName(ctx)
		if err != nil {
			return nil, err
		}
		loader.SheetName = name
	}
	return loader, nil
}

func (g *GoogleSheetLeadLoader) FetchRecords(ctx context.Context, leadIDs []string, statusFilter string) ([]map[string]any, error) {
	if statusFilter == "" {
		statusFilter = "NEW"
	}
	rows, err := g.getRows(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	headers := rows[0]
	idSet := make(map[string]struct{}, len(leadIDs))
	for _, id := range leadIDs {
		idSet[id] = struct{}{}
	}

	var records []map[string]any
	for i, row := range rows[1:] {
		rowID := fmt.Sprintf("%d", i+2)
		rec := map[string]any{"id": rowID}
		for c, h := range headers {
			if c < len(row) {
				rec[h] = row[c]
			}
		}
		if len(idSet) > 0 {
			if _, ok := idSet[rowID]; ok {
				records = append(records, rec)
			}
		} else if status, _ := rec["Status"].(string); status == statusFilter {
			records = append(records, rec)
		}
	}
	return records, nil
}

func (g *GoogleSheetLeadLoader) UpdateRecord(ctx context.Context, leadID string, updates map[string]any) error {
	rows, err := g.getRows(ctx)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return fmt.Errorf("sheet %s is empty", g.SheetName)
	}
	headers := rows[0]

	var data []map[string]any
	for field, val := range updates {
		for idx, h := range headers {
			if h == field {
				colLetter := columnLetter(idx)
				rangeStr := fmt.Sprintf("%s!%s%s", g.SheetName, colLetter, leadID)
				data = append(data, map[string]any{
					"range":  rangeStr,
					"values": [][]any{{val}},
				})
				break
			}
		}
	}
	if len(data) == 0 {
		return nil
	}

	body, err := json.Marshal(map[string]any{
		"valueInputOption": "RAW",
		"data":             data,
	})
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("https://sheets.googleapis.com/v4/spreadsheets/%s/values:batchUpdate", url.PathEscape(g.SpreadsheetID))
	_, _, err = g.auth.DoAuthorized(ctx, http.MethodPost, endpoint, "application/json", bytes.NewReader(body))
	return err
}

func (g *GoogleSheetLeadLoader) getRows(ctx context.Context) ([][]string, error) {
	endpoint := fmt.Sprintf(
		"https://sheets.googleapis.com/v4/spreadsheets/%s/values/%s",
		url.PathEscape(g.SpreadsheetID),
		url.PathEscape(g.SheetName),
	)
	raw, _, err := g.auth.DoAuthorized(ctx, http.MethodGet, endpoint, "", nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Values [][]string `json:"values"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Values, nil
}

func (g *GoogleSheetLeadLoader) getFirstSheetName(ctx context.Context) (string, error) {
	endpoint := fmt.Sprintf("https://sheets.googleapis.com/v4/spreadsheets/%s", url.PathEscape(g.SpreadsheetID))
	raw, _, err := g.auth.DoAuthorized(ctx, http.MethodGet, endpoint, "", nil)
	if err != nil {
		return "", err
	}
	var res struct {
		Sheets []struct {
			Properties struct {
				Title string `json:"title"`
			} `json:"properties"`
		} `json:"sheets"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", err
	}
	if len(res.Sheets) == 0 {
		return "", fmt.Errorf("no sheets found in spreadsheet %s", g.SpreadsheetID)
	}
	return res.Sheets[0].Properties.Title, nil
}

func columnLetter(idx int) string {
	result := ""
	for idx >= 0 {
		result = string(rune('A'+(idx%26))) + result
		idx = idx/26 - 1
	}
	return result
}
