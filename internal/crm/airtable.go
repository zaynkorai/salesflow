package crm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// AirtableLeadLoader loads and updates lead records in Airtable via REST API v0.
type AirtableLeadLoader struct {
	AccessToken string
	BaseID      string
	TableName   string
	HTTPClient  *http.Client
}

// NewAirtableLeadLoader constructs an AirtableLeadLoader.
func NewAirtableLeadLoader(accessToken, baseID, tableName string) *AirtableLeadLoader {
	return &AirtableLeadLoader{
		AccessToken: accessToken,
		BaseID:      baseID,
		TableName:   tableName,
		HTTPClient:  &http.Client{Timeout: 30 * time.Second},
	}
}

func (a *AirtableLeadLoader) FetchRecords(ctx context.Context, leadIDs []string, statusFilter string) ([]map[string]any, error) {
	if statusFilter == "" {
		statusFilter = "NEW"
	}
	if len(leadIDs) > 0 {
		leads := make([]map[string]any, 0, len(leadIDs))
		for _, id := range leadIDs {
			rec, err := a.getRecord(ctx, id)
			if err != nil {
				return nil, err
			}
			if rec != nil {
				leads = append(leads, rec)
			}
		}
		return leads, nil
	}

	var all []map[string]any
	offset := ""
	formula := fmt.Sprintf("{Status}='%s'", statusFilter)
	for {
		endpoint := fmt.Sprintf(
			"https://api.airtable.com/v0/%s/%s?filterByFormula=%s",
			url.PathEscape(a.BaseID),
			url.PathEscape(a.TableName),
			url.QueryEscape(formula),
		)
		if offset != "" {
			endpoint += "&offset=" + url.QueryEscape(offset)
		}
		raw, err := a.doRequest(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		var page struct {
			Records []struct {
				ID     string         `json:"id"`
				Fields map[string]any `json:"fields"`
			} `json:"records"`
			Offset string `json:"offset"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, err
		}
		for _, r := range page.Records {
			m := map[string]any{"id": r.ID}
			for k, v := range r.Fields {
				m[k] = v
			}
			all = append(all, m)
		}
		if page.Offset == "" {
			break
		}
		offset = page.Offset
	}
	return all, nil
}

func (a *AirtableLeadLoader) UpdateRecord(ctx context.Context, leadID string, updates map[string]any) error {
	rec, err := a.getRecord(ctx, leadID)
	if err != nil {
		return err
	}
	if rec == nil {
		return fmt.Errorf("record with ID %s not found", leadID)
	}

	merged := make(map[string]any, len(rec)+len(updates))
	for k, v := range rec {
		if k == "id" {
			continue
		}
		merged[k] = v
	}
	for k, v := range updates {
		merged[k] = v
	}

	payload := map[string]any{"fields": merged}
	endpoint := fmt.Sprintf("https://api.airtable.com/v0/%s/%s/%s", url.PathEscape(a.BaseID), url.PathEscape(a.TableName), url.PathEscape(leadID))
	_, err = a.doRequest(ctx, http.MethodPatch, endpoint, payload)
	return err
}

func (a *AirtableLeadLoader) getRecord(ctx context.Context, leadID string) (map[string]any, error) {
	endpoint := fmt.Sprintf("https://api.airtable.com/v0/%s/%s/%s", url.PathEscape(a.BaseID), url.PathEscape(a.TableName), url.PathEscape(leadID))
	raw, err := a.doRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	var rec struct {
		ID     string         `json:"id"`
		Fields map[string]any `json:"fields"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, err
	}
	m := map[string]any{"id": rec.ID}
	for k, v := range rec.Fields {
		m[k] = v
	}
	return m, nil
}

func (a *AirtableLeadLoader) doRequest(ctx context.Context, method, endpoint string, payload any) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.AccessToken)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("airtable HTTP %d: %s", resp.StatusCode, string(data))
	}
	return data, nil
}
