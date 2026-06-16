package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/ChanreachTry/mending-backend/internal/config"
)

type googleProvider struct {
	config *oauth2.Config
}

type googleUserInfo struct {
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	GivenName     string `json:"given_name"`
	FamilyName    string `json:"family_name"`
	Picture       string `json:"picture"`
}

func NewGoogle(cfg *config.GoogleOAuthConfig) *googleProvider {
	oauthScopes := make([]string, 0, len(cfg.Scopes))
	for _, scope := range cfg.Scopes {
		switch strings.TrimSpace(scope) {
		case "openid":
			oauthScopes = append(oauthScopes, "openid")
		case "email":
			oauthScopes = append(oauthScopes, "https://www.googleapis.com/auth/userinfo.email")
		case "profile":
			oauthScopes = append(oauthScopes, "https://www.googleapis.com/auth/userinfo.profile")
		default:
			oauthScopes = append(oauthScopes, scope)
		}
	}

	return &googleProvider{
		config: &oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			RedirectURL:  cfg.RedirectURL,
			Scopes:       oauthScopes,
			Endpoint:     google.Endpoint,
		},
	}
}

func (p *googleProvider) AuthURL(state string) string {
	return p.config.AuthCodeURL(
		state,
		oauth2.AccessTypeOnline,
		oauth2.SetAuthURLParam("prompt", "select_account"),
	)
}

func (p *googleProvider) Exchange(ctx context.Context, code string) (*UserInfo, error) {
	token, err := p.config.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("exchange authorization code: %w", err)
	}

	client := p.config.Client(ctx, token)
	resp, err := client.Get("https://www.googleapis.com/oauth2/v3/userinfo")
	if err != nil {
		return nil, fmt.Errorf("fetch google userinfo: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("google userinfo returned status %d", resp.StatusCode)
	}

	var raw googleUserInfo
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode google userinfo: %w", err)
	}

	if raw.Sub == "" {
		return nil, fmt.Errorf("google userinfo missing sub field")
	}

	if raw.Email == "" {
		return nil, fmt.Errorf("google userinfo missing email field")
	}

	return &UserInfo{
		Provider:       "google",
		ProviderUserID: raw.Sub,
		Email:          raw.Email,
		EmailVerified:  raw.EmailVerified,
		FirstName:      raw.GivenName,
		LastName:       raw.FamilyName,
		Picture:        raw.Picture,
	}, nil
}
