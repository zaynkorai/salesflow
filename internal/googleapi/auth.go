package googleapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Scopes matches the Google API scopes required for Gmail, Sheets, Docs, and Drive.
var Scopes = []string{
	"https://www.googleapis.com/auth/gmail.modify",
	"https://www.googleapis.com/auth/spreadsheets",
	"https://www.googleapis.com/auth/documents",
	"https://www.googleapis.com/auth/drive",
}

type clientCredentialsFile struct {
	Installed *oauthClientConfig `json:"installed"`
	Web       *oauthClientConfig `json:"web"`
}

type oauthClientConfig struct {
	ClientID     string   `json:"client_id"`
	ClientSecret string   `json:"client_secret"`
	AuthURI      string   `json:"auth_uri"`
	TokenURI     string   `json:"token_uri"`
	RedirectURIs []string `json:"redirect_uris"`
}

type tokenFile struct {
	Token        string   `json:"token"`
	AccessToken  string   `json:"access_token"`
	RefreshToken string   `json:"refresh_token"`
	TokenURI     string   `json:"token_uri"`
	ClientID     string   `json:"client_id"`
	ClientSecret string   `json:"client_secret"`
	Scopes       []string `json:"scopes"`
	Expiry       string   `json:"expiry"`
}

// TokenProvider supplies a valid Google OAuth2 bearer access token, refreshing or prompting when needed.
type TokenProvider struct {
	TokenPath       string
	CredentialsPath string
	HTTPClient      *http.Client
}

// NewTokenProvider returns a TokenProvider using default token.json and credentials.json paths.
func NewTokenProvider() *TokenProvider {
	return &TokenProvider{
		TokenPath:       "token.json",
		CredentialsPath: "credentials.json",
		HTTPClient:      &http.Client{Timeout: 30 * time.Second},
	}
}

// AccessToken returns a valid OAuth2 access token.
func (p *TokenProvider) AccessToken(ctx context.Context) (string, error) {
	tok, err := p.loadToken()
	if err == nil {
		access := tok.AccessToken
		if access == "" {
			access = tok.Token
		}
		if access != "" && !isExpired(tok.Expiry) {
			return access, nil
		}
		if tok.RefreshToken != "" {
			refreshed, rerr := p.refreshToken(ctx, tok)
			if rerr == nil {
				_ = p.saveToken(refreshed)
				return refreshed.AccessToken, nil
			}
		}
	}

	cfg, err := p.loadClientConfig()
	if err != nil {
		return "", err
	}
	fresh, err := p.runLocalServerFlow(ctx, cfg)
	if err != nil {
		return "", err
	}
	if err := p.saveToken(fresh); err != nil {
		return "", err
	}
	return fresh.AccessToken, nil
}

// DoAuthorized executes an HTTP request with a Google OAuth2 Bearer token.
func (p *TokenProvider) DoAuthorized(ctx context.Context, method, rawURL, contentType string, body io.Reader) ([]byte, int, error) {
	token, err := p.AccessToken(ctx)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := p.HTTPClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return data, resp.StatusCode, fmt.Errorf("google API HTTP %d (%s): %s", resp.StatusCode, rawURL, string(data))
	}
	return data, resp.StatusCode, nil
}

func (p *TokenProvider) loadToken() (*tokenFile, error) {
	raw, err := os.ReadFile(p.TokenPath)
	if err != nil {
		return nil, err
	}
	var tok tokenFile
	if err := json.Unmarshal(raw, &tok); err != nil {
		return nil, err
	}
	if tok.AccessToken == "" {
		tok.AccessToken = tok.Token
	}
	return &tok, nil
}

func (p *TokenProvider) saveToken(tok *tokenFile) error {
	if tok.Token == "" {
		tok.Token = tok.AccessToken
	}
	data, err := json.MarshalIndent(tok, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p.TokenPath, data, 0o600)
}

func (p *TokenProvider) loadClientConfig() (*oauthClientConfig, error) {
	raw, err := os.ReadFile(p.CredentialsPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", p.CredentialsPath, err)
	}
	var f clientCredentialsFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	if f.Installed != nil {
		return f.Installed, nil
	}
	if f.Web != nil {
		return f.Web, nil
	}
	return nil, fmt.Errorf("no installed or web OAuth config in %s", p.CredentialsPath)
}

func (p *TokenProvider) refreshToken(ctx context.Context, tok *tokenFile) (*tokenFile, error) {
	tokenURI := tok.TokenURI
	if tokenURI == "" {
		tokenURI = "https://oauth2.googleapis.com/token"
	}
	clientID := tok.ClientID
	clientSecret := tok.ClientSecret
	if clientID == "" || clientSecret == "" {
		if cfg, err := p.loadClientConfig(); err == nil {
			clientID = cfg.ClientID
			clientSecret = cfg.ClientSecret
		}
	}

	form := url.Values{
		"client_id":     {clientID},
		"client_secret": {clientSecret},
		"refresh_token": {tok.RefreshToken},
		"grant_type":    {"refresh_token"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("refresh token HTTP %d: %s", resp.StatusCode, string(body))
	}

	var res struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	updated := *tok
	updated.AccessToken = res.AccessToken
	updated.Token = res.AccessToken
	updated.Expiry = time.Now().Add(time.Duration(res.ExpiresIn-60) * time.Second).UTC().Format(time.RFC3339)
	return &updated, nil
}

func (p *TokenProvider) runLocalServerFlow(ctx context.Context, cfg *oauthClientConfig) (*tokenFile, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer ln.Close()

	redirectURI := fmt.Sprintf("http://%s/callback", ln.Addr().String())
	authURI := cfg.AuthURI
	if authURI == "" {
		authURI = "https://accounts.google.com/o/oauth2/auth"
	}
	tokenURI := cfg.TokenURI
	if tokenURI == "" {
		tokenURI = "https://oauth2.googleapis.com/token"
	}

	params := url.Values{
		"client_id":     {cfg.ClientID},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"scope":         {strings.Join(Scopes, " ")},
		"access_type":   {"offline"},
		"prompt":        {"consent"},
	}
	fmt.Printf("Open this URL in your browser to authorize Google APIs:\n%s?%s\n", authURI, params.Encode())

	codeCh := make(chan string, 1)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			code := r.URL.Query().Get("code")
			if code != "" {
				_, _ = fmt.Fprintln(w, "Authorization complete. You may close this window.")
				select {
				case codeCh <- code:
				default:
				}
			} else {
				http.Error(w, "Missing code", http.StatusBadRequest)
			}
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Shutdown(context.Background()) }()

	var code string
	select {
	case code = <-codeCh:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	form := url.Values{
		"code":          {code},
		"client_id":     {cfg.ClientID},
		"client_secret": {cfg.ClientSecret},
		"redirect_uri":  {redirectURI},
		"grant_type":    {"authorization_code"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("exchange token HTTP %d: %s", resp.StatusCode, string(body))
	}

	var res struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	return &tokenFile{
		Token:        res.AccessToken,
		AccessToken:  res.AccessToken,
		RefreshToken: res.RefreshToken,
		TokenURI:     tokenURI,
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		Scopes:       Scopes,
		Expiry:       time.Now().Add(time.Duration(res.ExpiresIn-60) * time.Second).UTC().Format(time.RFC3339),
	}, nil
}

func isExpired(expiry string) bool {
	if expiry == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, expiry)
	if err != nil {
		return true
	}
	return time.Now().After(t)
}
