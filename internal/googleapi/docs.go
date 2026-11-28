package googleapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// DocResult holds URLs returned after creating a Google Document.
type DocResult struct {
	DocumentURL  string
	ShareableURL string
	FolderURL    string
}

// DocsManager manages Google Docs and Google Drive folders via REST APIs.
type DocsManager struct {
	auth *TokenProvider
}

// NewDocsManager creates a DocsManager backed by the provided TokenProvider.
func NewDocsManager(auth *TokenProvider) *DocsManager {
	if auth == nil {
		auth = NewTokenProvider()
	}
	return &DocsManager{auth: auth}
}

// AddDocument creates a Google Document (optionally converting from Markdown) inside folderName.
func (m *DocsManager) AddDocument(ctx context.Context, content, docTitle, folderName string, makeShareable, folderShareable, markdown bool) (*DocResult, error) {
	folderID, folderURL, err := m.getOrCreateFolder(ctx, folderName, folderShareable)
	if err != nil {
		return nil, err
	}

	var docID string
	if markdown {
		docID, err = m.convertMarkdownToGoogleDoc(ctx, content, docTitle)
	} else {
		docID, err = m.createPlainGoogleDoc(ctx, content, docTitle)
	}
	if err != nil {
		return nil, err
	}

	moveURL := fmt.Sprintf(
		"https://www.googleapis.com/drive/v3/files/%s?addParents=%s&removeParents=root&fields=id,parents",
		url.PathEscape(docID),
		url.QueryEscape(folderID),
	)
	if _, _, err := m.auth.DoAuthorized(ctx, http.MethodPatch, moveURL, "application/json", bytes.NewReader([]byte("{}"))); err != nil {
		return nil, fmt.Errorf("move doc to folder: %w", err)
	}

	var shareableURL string
	if makeShareable {
		shareableURL, err = m.makeDocumentShareable(ctx, docID)
		if err != nil {
			return nil, err
		}
	}

	return &DocResult{
		DocumentURL:  fmt.Sprintf("https://docs.google.com/document/d/%s", docID),
		ShareableURL: shareableURL,
		FolderURL:    folderURL,
	}, nil
}

// GetDocument retrieves the plain-text content of a Google Document by URL.
func (m *DocsManager) GetDocument(ctx context.Context, docURL string) (string, error) {
	re := regexp.MustCompile(`/d/([a-zA-Z0-9-_]+)`)
	matches := re.FindStringSubmatch(docURL)
	if len(matches) < 2 {
		return "", fmt.Errorf("invalid Google Docs URL format")
	}
	docID := matches[1]

	raw, _, err := m.auth.DoAuthorized(ctx, http.MethodGet, "https://docs.googleapis.com/v1/documents/"+docID, "", nil)
	if err != nil {
		return "", err
	}

	var doc struct {
		Body struct {
			Content []struct {
				Paragraph *struct {
					Elements []struct {
						TextRun *struct {
							Content string `json:"content"`
						} `json:"textRun"`
					} `json:"elements"`
				} `json:"paragraph"`
			} `json:"content"`
		} `json:"body"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", err
	}

	var out strings.Builder
	for _, el := range doc.Body.Content {
		if el.Paragraph == nil {
			continue
		}
		for _, pe := range el.Paragraph.Elements {
			if pe.TextRun != nil {
				out.WriteString(pe.TextRun.Content)
			}
		}
	}
	return out.String(), nil
}

func (m *DocsManager) createPlainGoogleDoc(ctx context.Context, content, title string) (string, error) {
	createBody, _ := json.Marshal(map[string]string{"title": title})
	raw, _, err := m.auth.DoAuthorized(ctx, http.MethodPost, "https://docs.googleapis.com/v1/documents", "application/json", bytes.NewReader(createBody))
	if err != nil {
		return "", err
	}
	var doc struct {
		DocumentID string `json:"documentId"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", err
	}

	batchBody, _ := json.Marshal(map[string]any{
		"requests": []map[string]any{
			{
				"insertText": map[string]any{
					"location": map[string]int{"index": 1},
					"text":     content,
				},
			},
		},
	})
	batchURL := fmt.Sprintf("https://docs.googleapis.com/v1/documents/%s:batchUpdate", doc.DocumentID)
	if _, _, err := m.auth.DoAuthorized(ctx, http.MethodPost, batchURL, "application/json", bytes.NewReader(batchBody)); err != nil {
		return "", err
	}
	return doc.DocumentID, nil
}

func (m *DocsManager) convertMarkdownToGoogleDoc(ctx context.Context, markdownContent, title string) (string, error) {
	boundary := randomBoundary()
	metaJSON, _ := json.Marshal(map[string]string{
		"name":     title,
		"mimeType": "application/vnd.google-apps.document",
	})

	var buf bytes.Buffer
	buf.WriteString("--" + boundary + "\r\n")
	buf.WriteString("Content-Type: application/json; charset=UTF-8\r\n\r\n")
	buf.Write(metaJSON)
	buf.WriteString("\r\n--" + boundary + "\r\n")
	buf.WriteString("Content-Type: text/markdown; charset=UTF-8\r\n\r\n")
	buf.WriteString(markdownContent)
	buf.WriteString("\r\n--" + boundary + "--\r\n")

	uploadURL := "https://www.googleapis.com/upload/drive/v3/files?uploadType=multipart&fields=id"
	raw, _, err := m.auth.DoAuthorized(ctx, http.MethodPost, uploadURL, "multipart/related; boundary="+boundary, &buf)
	if err != nil {
		return "", err
	}
	var file struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return "", err
	}
	return file.ID, nil
}

func (m *DocsManager) getOrCreateFolder(ctx context.Context, folderName string, makeShareable bool) (string, string, error) {
	q := fmt.Sprintf("mimeType='application/vnd.google-apps.folder' and name='%s' and trashed=false", strings.ReplaceAll(folderName, "'", "\\'"))
	listURL := "https://www.googleapis.com/drive/v3/files?spaces=drive&fields=" + url.QueryEscape("files(id,name,webViewLink)") + "&q=" + url.QueryEscape(q)

	raw, _, err := m.auth.DoAuthorized(ctx, http.MethodGet, listURL, "", nil)
	if err != nil {
		return "", "", err
	}
	var res struct {
		Files []struct {
			ID          string `json:"id"`
			WebViewLink string `json:"webViewLink"`
		} `json:"files"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", "", err
	}

	var folderID, folderLink string
	if len(res.Files) > 0 {
		folderID = res.Files[0].ID
		folderLink = res.Files[0].WebViewLink
	} else {
		meta, _ := json.Marshal(map[string]string{
			"name":     folderName,
			"mimeType": "application/vnd.google-apps.folder",
		})
		createRaw, _, err := m.auth.DoAuthorized(ctx, http.MethodPost, "https://www.googleapis.com/drive/v3/files?fields=id,webViewLink", "application/json", bytes.NewReader(meta))
		if err != nil {
			return "", "", err
		}
		var created struct {
			ID          string `json:"id"`
			WebViewLink string `json:"webViewLink"`
		}
		if err := json.Unmarshal(createRaw, &created); err != nil {
			return "", "", err
		}
		folderID = created.ID
		folderLink = created.WebViewLink
	}

	if makeShareable {
		permBody, _ := json.Marshal(map[string]string{"type": "anyone", "role": "reader"})
		permURL := fmt.Sprintf("https://www.googleapis.com/drive/v3/files/%s/permissions?fields=id", folderID)
		if _, _, err := m.auth.DoAuthorized(ctx, http.MethodPost, permURL, "application/json", bytes.NewReader(permBody)); err != nil {
			return "", "", err
		}
	}

	return folderID, folderLink, nil
}

func (m *DocsManager) makeDocumentShareable(ctx context.Context, docID string) (string, error) {
	permBody, _ := json.Marshal(map[string]string{"type": "anyone", "role": "reader"})
	permURL := fmt.Sprintf("https://www.googleapis.com/drive/v3/files/%s/permissions?fields=id", docID)
	if _, _, err := m.auth.DoAuthorized(ctx, http.MethodPost, permURL, "application/json", bytes.NewReader(permBody)); err != nil {
		return "", err
	}
	getURL := fmt.Sprintf("https://www.googleapis.com/drive/v3/files/%s?fields=webViewLink", docID)
	raw, _, err := m.auth.DoAuthorized(ctx, http.MethodGet, getURL, "", nil)
	if err != nil {
		return "", err
	}
	var info struct {
		WebViewLink string `json:"webViewLink"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return "", err
	}
	return info.WebViewLink, nil
}

func randomBoundary() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "salesflow_" + hex.EncodeToString(b)
}
