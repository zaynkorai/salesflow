package crm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

var hubspotContactProperties = []string{
	"email",
	"firstname",
	"lastname",
	"hs_lead_status",
	"address",
	"phone",
}

// HubSpotLeadLoader loads and updates contacts in HubSpot CRM v3.
type HubSpotLeadLoader struct {
	AccessToken string
	HTTPClient  *http.Client
}

// NewHubSpotLeadLoader constructs a HubSpotLeadLoader, falling back to HUBSPOT_API_KEY.
func NewHubSpotLeadLoader(accessToken string) *HubSpotLeadLoader {
	if accessToken == "" {
		accessToken = os.Getenv("HUBSPOT_API_KEY")
	}
	return &HubSpotLeadLoader{
		AccessToken: accessToken,
		HTTPClient:  &http.Client{Timeout: 30 * time.Second},
	}
}

func (h *HubSpotLeadLoader) FetchRecords(ctx context.Context, leadIDs []string, statusFilter string) ([]map[string]any, error) {
	if statusFilter == "" {
		statusFilter = "NEW"
	}
	propsParam := url.QueryEscape(strings.Join(hubspotContactProperties, ","))
	if len(leadIDs) > 0 {
		leads := make([]map[string]any, 0, len(leadIDs))
		for _, id := range leadIDs {
			endpoint := fmt.Sprintf("https://api.hubapi.com/crm/v3/objects/contacts/%s?properties=%s", url.PathEscape(id), propsParam)
			raw, err := h.doRequest(ctx, http.MethodGet, endpoint, nil)
			if err != nil {
				return nil, err
			}
			var contact struct {
				ID         string         `json:"id"`
				Properties map[string]any `json:"properties"`
			}
			if err := json.Unmarshal(raw, &contact); err != nil {
				return nil, err
			}
			m := map[string]any{"id": contact.ID}
			for k, v := range contact.Properties {
				m[k] = v
			}
			leads = append(leads, m)
		}
		return leads, nil
	}

	endpoint := fmt.Sprintf("https://api.hubapi.com/crm/v3/objects/contacts?limit=100&archived=false&properties=%s", propsParam)
	raw, err := h.doRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Results []struct {
			ID         string         `json:"id"`
			Properties map[string]any `json:"properties"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	var records []map[string]any
	for _, contact := range res.Results {
		if status, _ := contact.Properties["hs_lead_status"].(string); status == statusFilter {
			m := map[string]any{"id": contact.ID}
			for k, v := range contact.Properties {
				m[k] = v
			}
			records = append(records, m)
		}
	}
	return records, nil
}

func (h *HubSpotLeadLoader) UpdateRecord(ctx context.Context, leadID string, updates map[string]any) error {
	endpoint := fmt.Sprintf("https://api.hubapi.com/crm/v3/objects/contacts/%s", url.PathEscape(leadID))
	payload := map[string]any{"properties": updates}
	_, err := h.doRequest(ctx, http.MethodPatch, endpoint, payload)
	return err
}

func (h *HubSpotLeadLoader) doRequest(ctx context.Context, method, endpoint string, payload any) ([]byte, error) {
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
	req.Header.Set("Authorization", "Bearer "+h.AccessToken)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := h.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("hubspot HTTP %d: %s", resp.StatusCode, string(data))
	}
	return data, nil
}
