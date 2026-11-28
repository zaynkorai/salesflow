package googleapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
)

// GmailClient creates drafts and sends emails via the Gmail REST API.
type GmailClient struct {
	auth *TokenProvider
}

// NewGmailClient constructs a GmailClient using the given TokenProvider.
func NewGmailClient(auth *TokenProvider) *GmailClient {
	if auth == nil {
		auth = NewTokenProvider()
	}
	return &GmailClient{auth: auth}
}

// CreateDraftEmail creates a draft email in the authenticated user's Gmail account.
func (g *GmailClient) CreateDraftEmail(ctx context.Context, recipient, subject, emailContent string) error {
	raw := encodeMIMEMessage(recipient, subject, emailContent)
	payload, err := json.Marshal(map[string]any{
		"message": map[string]string{"raw": raw},
	})
	if err != nil {
		return err
	}
	_, _, err = g.auth.DoAuthorized(
		ctx,
		http.MethodPost,
		"https://gmail.googleapis.com/gmail/v1/users/me/drafts",
		"application/json",
		bytes.NewReader(payload),
	)
	if err != nil {
		return fmt.Errorf("create draft: %w", err)
	}
	fmt.Printf("Draft created for email for %s with subject '%s'\n", recipient, subject)
	return nil
}

// SendEmail sends an email directly via the Gmail API.
func (g *GmailClient) SendEmail(ctx context.Context, recipient, subject, emailContent string) error {
	raw := encodeMIMEMessage(recipient, subject, emailContent)
	payload, err := json.Marshal(map[string]string{"raw": raw})
	if err != nil {
		return err
	}
	_, _, err = g.auth.DoAuthorized(
		ctx,
		http.MethodPost,
		"https://gmail.googleapis.com/gmail/v1/users/me/messages/send",
		"application/json",
		bytes.NewReader(payload),
	)
	if err != nil {
		return fmt.Errorf("send email: %w", err)
	}
	fmt.Printf("Email sent to %s with subject '%s'\n", recipient, subject)
	return nil
}

func encodeMIMEMessage(recipient, subject, body string) string {
	msg := fmt.Sprintf("To: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=\"UTF-8\"\r\n\r\n%s", recipient, subject, body)
	return base64.URLEncoding.EncodeToString([]byte(msg))
}
