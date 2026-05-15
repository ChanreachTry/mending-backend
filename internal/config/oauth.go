package config

type OAuthConfig struct {
	Google GoogleOAuthConfig
}

type GoogleOAuthConfig struct {
	ClientID     string   `env:"GOOGLE_CLIENT_ID" required:"true"`
	ClientSecret string   `env:"GOOGLE_CLIENT_SECRET" required:"true"`
	RedirectURL  string   `env:"GOOGLE_REDIRECT_URL" required:"true"`
	Scopes       []string `env:"GOOGLE_SCOPES" envSeparator:"," default:"openid,email,profile"`
}
