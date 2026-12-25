package oauth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Token represents an OAuth2 token response from a provider.
type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type"`
	ExpiresAt    time.Time `json:"expires_at"`
	Scope        string    `json:"scope,omitempty"`
}

// UserInfo represents the normalized user information returned by an OAuth2 provider.
type UserInfo struct {
	Email      string `json:"email"`
	Name       string `json:"name"`
	AvatarURL  string `json:"avatar_url"`
	ProviderID string `json:"provider_id"`
	Provider   string `json:"provider"`
}

// Provider defines the interface that all OAuth2 providers must implement.
type Provider interface {
	Name() string
	AuthURL(state string) string
	Exchange(ctx context.Context, code string) (*Token, error)
	GetUserInfo(ctx context.Context, token *Token) (*UserInfo, error)
}

// ProviderConfig holds shared configuration for all OAuth2 providers.
type ProviderConfig struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       []string
}

// ------------------- Google Provider -------------------

// GoogleProvider implements OAuth2 authentication with Google.
type GoogleProvider struct {
	config     ProviderConfig
	httpClient *http.Client
}

const (
	googleAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL    = "https://oauth2.googleapis.com/token" // #nosec G101 -- public address, not a credential
	googleUserInfoURL = "https://www.googleapis.com/oauth2/v2/userinfo"
)

// NewGoogleProvider creates a new Google OAuth2 provider with the given configuration.
func NewGoogleProvider(clientID, clientSecret, redirectURL string) *GoogleProvider {
	return &GoogleProvider{
		config: ProviderConfig{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			RedirectURL:  redirectURL,
			Scopes:       []string{"openid", "email", "profile"},
		},
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
}

func (g *GoogleProvider) Name() string { return "google" }

func (g *GoogleProvider) AuthURL(state string) string {
	params := url.Values{
		"client_id":     {g.config.ClientID},
		"redirect_uri":  {g.config.RedirectURL},
		"response_type": {"code"},
		"scope":         {strings.Join(g.config.Scopes, " ")},
		"state":         {state},
		"access_type":   {"offline"},
		"prompt":        {"consent"},
	}
	return googleAuthURL + "?" + params.Encode()
}

func (g *GoogleProvider) Exchange(ctx context.Context, code string) (*Token, error) {
	return exchangeCode(ctx, g.httpClient, googleTokenURL, g.config, code)
}

func (g *GoogleProvider) GetUserInfo(ctx context.Context, token *Token) (*UserInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, googleUserInfoURL, nil)
	if err != nil {
		return nil, fmt.Errorf("oauth/google: failed to create user info request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("oauth/google: failed to fetch user info: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("oauth/google: user info request returned %d: %s", resp.StatusCode, body)
	}

	var result struct {
		ID      string `json:"id"`
		Email   string `json:"email"`
		Name    string `json:"name"`
		Picture string `json:"picture"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("oauth/google: failed to decode user info: %w", err)
	}

	return &UserInfo{
		Email:      result.Email,
		Name:       result.Name,
		AvatarURL:  result.Picture,
		ProviderID: result.ID,
		Provider:   "google",
	}, nil
}

// ------------------- GitHub Provider -------------------

// GitHubProvider implements OAuth2 authentication with GitHub.
type GitHubProvider struct {
	config     ProviderConfig
	httpClient *http.Client
}

const (
	githubAuthURL     = "https://github.com/login/oauth/authorize"
	githubTokenURL    = "https://github.com/login/oauth/access_token" // #nosec G101 -- public address, not a credential
	githubUserInfoURL = "https://api.github.com/user"
	githubEmailURL    = "https://api.github.com/user/emails"
)

// NewGitHubProvider creates a new GitHub OAuth2 provider with the given configuration.
func NewGitHubProvider(clientID, clientSecret, redirectURL string) *GitHubProvider {
	return &GitHubProvider{
		config: ProviderConfig{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			RedirectURL:  redirectURL,
			Scopes:       []string{"user:email", "read:user"},
		},
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
}

func (gh *GitHubProvider) Name() string { return "github" }

func (gh *GitHubProvider) AuthURL(state string) string {
	params := url.Values{
		"client_id":    {gh.config.ClientID},
		"redirect_uri": {gh.config.RedirectURL},
		"scope":        {strings.Join(gh.config.Scopes, " ")},
		"state":        {state},
	}
	return githubAuthURL + "?" + params.Encode()
}

func (gh *GitHubProvider) Exchange(ctx context.Context, code string) (*Token, error) {
	data := url.Values{
		"client_id":     {gh.config.ClientID},
		"client_secret": {gh.config.ClientSecret},
		"code":          {code},
		"redirect_uri":  {gh.config.RedirectURL},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, githubTokenURL, strings.NewReader(data.Encode()))
	if err != nil {
		return nil, fmt.Errorf("oauth/github: failed to create token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := gh.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("oauth/github: token exchange failed: %w", err)
	}
	defer resp.Body.Close()

	var tokenResp struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		Scope       string `json:"scope"`
		Error       string `json:"error"`
		ErrorDesc   string `json:"error_description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tokenResp); err != nil {
		return nil, fmt.Errorf("oauth/github: failed to decode token response: %w", err)
	}
	if tokenResp.Error != "" {
		return nil, fmt.Errorf("oauth/github: token error: %s - %s", tokenResp.Error, tokenResp.ErrorDesc)
	}

	return &Token{
		AccessToken: tokenResp.AccessToken,
		TokenType:   tokenResp.TokenType,
		Scope:       tokenResp.Scope,
		ExpiresAt:   time.Now().Add(8 * time.Hour), // GitHub tokens do not expire by default
	}, nil
}

func (gh *GitHubProvider) GetUserInfo(ctx context.Context, token *Token) (*UserInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubUserInfoURL, nil)
	if err != nil {
		return nil, fmt.Errorf("oauth/github: failed to create user info request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := gh.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("oauth/github: failed to fetch user info: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("oauth/github: user info request returned %d: %s", resp.StatusCode, body)
	}

	var result struct {
		ID        int    `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		Email     string `json:"email"`
		AvatarURL string `json:"avatar_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("oauth/github: failed to decode user info: %w", err)
	}

	// If email is not public, fetch from the emails endpoint.
	email := result.Email
	if email == "" {
		email, err = gh.fetchPrimaryEmail(ctx, token)
		if err != nil {
			return nil, fmt.Errorf("oauth/github: failed to fetch primary email: %w", err)
		}
	}

	name := result.Name
	if name == "" {
		name = result.Login
	}

	return &UserInfo{
		Email:      email,
		Name:       name,
		AvatarURL:  result.AvatarURL,
		ProviderID: fmt.Sprintf("%d", result.ID),
		Provider:   "github",
	}, nil
}

func (gh *GitHubProvider) fetchPrimaryEmail(ctx context.Context, token *Token) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubEmailURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := gh.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&emails); err != nil {
		return "", err
	}

	for _, e := range emails {
		if e.Primary && e.Verified {
			return e.Email, nil
		}
	}
	for _, e := range emails {
		if e.Verified {
			return e.Email, nil
		}
	}
	return "", fmt.Errorf("no verified email found")
}

// ------------------- Microsoft Provider -------------------

// MicrosoftProvider implements OAuth2 authentication with Microsoft identity platform.
type MicrosoftProvider struct {
	config     ProviderConfig
	tenantID   string
	httpClient *http.Client
}

const (
	microsoftUserInfoURL = "https://graph.microsoft.com/v1.0/me"
)

// NewMicrosoftProvider creates a new Microsoft OAuth2 provider.
// Use "common" as tenantID to allow any Microsoft account.
func NewMicrosoftProvider(clientID, clientSecret, redirectURL, tenantID string) *MicrosoftProvider {
	if tenantID == "" {
		tenantID = "common"
	}
	return &MicrosoftProvider{
		config: ProviderConfig{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			RedirectURL:  redirectURL,
			Scopes:       []string{"openid", "email", "profile", "User.Read"},
		},
		tenantID:   tenantID,
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
}

func (m *MicrosoftProvider) authEndpoint() string {
	return fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/authorize", m.tenantID)
}

func (m *MicrosoftProvider) tokenEndpoint() string {
	return fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/token", m.tenantID)
}

func (m *MicrosoftProvider) Name() string { return "microsoft" }

func (m *MicrosoftProvider) AuthURL(state string) string {
	params := url.Values{
		"client_id":     {m.config.ClientID},
		"redirect_uri":  {m.config.RedirectURL},
		"response_type": {"code"},
		"scope":         {strings.Join(m.config.Scopes, " ")},
		"state":         {state},
		"response_mode": {"query"},
	}
	return m.authEndpoint() + "?" + params.Encode()
}

func (m *MicrosoftProvider) Exchange(ctx context.Context, code string) (*Token, error) {
	return exchangeCode(ctx, m.httpClient, m.tokenEndpoint(), m.config, code)
}

func (m *MicrosoftProvider) GetUserInfo(ctx context.Context, token *Token) (*UserInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, microsoftUserInfoURL, nil)
	if err != nil {
		return nil, fmt.Errorf("oauth/microsoft: failed to create user info request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("oauth/microsoft: failed to fetch user info: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("oauth/microsoft: user info request returned %d: %s", resp.StatusCode, body)
	}

	var result struct {
		ID          string `json:"id"`
		DisplayName string `json:"displayName"`
		Mail        string `json:"mail"`
		UPN         string `json:"userPrincipalName"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("oauth/microsoft: failed to decode user info: %w", err)
	}

	email := result.Mail
	if email == "" {
		email = result.UPN
	}

	return &UserInfo{
		Email:      email,
		Name:       result.DisplayName,
		AvatarURL:  "",
		ProviderID: result.ID,
		Provider:   "microsoft",
	}, nil
}

// ------------------- Shared Helpers -------------------

// exchangeCode performs the standard OAuth2 authorization code exchange. Used by
// providers that follow the standard token endpoint contract (Google, Microsoft).
func exchangeCode(ctx context.Context, client *http.Client, tokenURL string, cfg ProviderConfig, code string) (*Token, error) {
	data := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {cfg.RedirectURL},
		"client_id":     {cfg.ClientID},
		"client_secret": {cfg.ClientSecret},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(data.Encode()))
	if err != nil {
		return nil, fmt.Errorf("oauth: failed to create token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("oauth: token exchange failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("oauth: token endpoint returned %d: %s", resp.StatusCode, body)
	}

	var tokenResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tokenResp); err != nil {
		return nil, fmt.Errorf("oauth: failed to decode token response: %w", err)
	}

	return &Token{
		AccessToken:  tokenResp.AccessToken,
		RefreshToken: tokenResp.RefreshToken,
		TokenType:    tokenResp.TokenType,
		ExpiresAt:    time.Now().Add(time.Duration(tokenResp.ExpiresIn) * time.Second),
		Scope:        tokenResp.Scope,
	}, nil
}

// Registry holds all configured OAuth2 providers, indexed by name.
type Registry struct {
	providers map[string]Provider
}

// NewRegistry creates an empty provider registry.
func NewRegistry() *Registry {
	return &Registry{providers: make(map[string]Provider)}
}

// Register adds a provider to the registry.
func (r *Registry) Register(p Provider) {
	r.providers[p.Name()] = p
}

// Get returns a provider by name or an error if not found.
func (r *Registry) Get(name string) (Provider, error) {
	p, ok := r.providers[name]
	if !ok {
		return nil, fmt.Errorf("oauth: unknown provider %q", name)
	}
	return p, nil
}

// List returns the names of all registered providers.
func (r *Registry) List() []string {
	names := make([]string, 0, len(r.providers))
	for n := range r.providers {
		names = append(names, n)
	}
	return names
}
