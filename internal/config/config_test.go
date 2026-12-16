package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadReadsEnvironmentAndDefaults(t *testing.T) {
	t.Setenv("HTTP_ADDR", "127.0.0.1:9000")
	t.Setenv("DATABASE_PATH", "./data/test.db")
	t.Setenv("COOKIE_SECRET", "01234567890123456789012345678901")
	t.Setenv("BASE_URL", "https://retro.example.test/")
	t.Setenv("SMTP_HOST", "")
	t.Setenv("SMTP_PORT", "")
	t.Setenv("SMTP_USER", "")
	t.Setenv("SMTP_PASSWORD", "")
	t.Setenv("SMTP_FROM", "")

	cfg, err := Load()
	require.NoError(t, err, "configuration must load")
	assert.Equal(t, "127.0.0.1:9000", cfg.HTTPAddr)
	assert.Equal(t, "./data/test.db", cfg.DatabasePath)
	assert.Equal(t, "01234567890123456789012345678901", cfg.CookieSecret, "CookieSecret was not loaded")
	assert.Equal(t, "https://retro.example.test", cfg.BaseURL, "trailing slash should be removed from BASE_URL")
}

func TestLoadTLSConfigurationCombinations(t *testing.T) {
	tests := []struct {
		name      string
		domain    string
		cert      string
		key       string
		baseURL   string
		wantMode  string
		wantError string
	}{
		{name: "http default", baseURL: "http://localhost:8080", wantMode: "http"},
		{name: "autocert", domain: "retro.example, www.retro.example", baseURL: "https://retro.example", wantMode: "autocert"},
		{name: "files", cert: "/cert.pem", key: "/key.pem", baseURL: "https://retro.example", wantMode: "files"},
		{name: "only cert", cert: "/cert.pem", baseURL: "https://retro.example", wantError: "TLS_CERT_FILE and TLS_KEY_FILE"},
		{name: "only key", key: "/key.pem", baseURL: "https://retro.example", wantError: "TLS_CERT_FILE and TLS_KEY_FILE"},
		{name: "both methods", domain: "retro.example", cert: "/cert.pem", key: "/key.pem", baseURL: "https://retro.example", wantError: "either TLS_DOMAIN"},
		{name: "tls needs https base", domain: "retro.example", baseURL: "http://retro.example", wantError: "BASE_URL must start with https://"},
		{name: "blank domain list", domain: ", ,", baseURL: "http://localhost", wantError: "TLS_DOMAIN must contain"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for name, value := range map[string]string{
				"HTTP_ADDR": ":8080", "HTTPS_ADDR": ":8443", "DATABASE_PATH": "/tmp/test.db",
				"COOKIE_SECRET": "01234567890123456789012345678901", "BASE_URL": test.baseURL,
				"TLS_DOMAIN": test.domain, "TLS_CERT_FILE": test.cert, "TLS_KEY_FILE": test.key,
				"ACME_EMAIL": "", "SMTP_HOST": "", "SMTP_PORT": "", "SMTP_USER": "",
				"SMTP_PASSWORD": "", "SMTP_FROM": "",
			} {
				t.Setenv(name, value)
			}
			cfg, err := Load()
			if test.wantError != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, test.wantError)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.wantMode, cfg.TLSMode())
			assert.Equal(t, ":8443", cfg.HTTPSAddr)
			if test.wantMode == "autocert" {
				assert.Equal(t, []string{"retro.example", "www.retro.example"}, cfg.TLSDomains)
			}
		})
	}
}

func TestLoadReadsSMTPConfiguration(t *testing.T) {
	t.Setenv("COOKIE_SECRET", "01234567890123456789012345678901")
	t.Setenv("SMTP_HOST", "mail.example.com")
	t.Setenv("SMTP_PORT", "587")
	t.Setenv("SMTP_USER", "mailer")
	t.Setenv("SMTP_PASSWORD", "secret")
	t.Setenv("SMTP_FROM", "no-reply@example.com")
	t.Setenv("BASE_URL", "https://retro.example.com")
	cfg, err := Load()
	require.NoError(t, err, "configuration must load")
	assert.Equal(t, "mail.example.com", cfg.SMTPHost)
	assert.Equal(t, 587, cfg.SMTPPort)
	assert.Equal(t, "mailer", cfg.SMTPUser)
	assert.Equal(t, "secret", cfg.SMTPPassword)
	assert.Equal(t, "no-reply@example.com", cfg.SMTPFrom)
}

func TestLoadRejectsPartialSMTPConfiguration(t *testing.T) {
	t.Setenv("COOKIE_SECRET", "01234567890123456789012345678901")
	t.Setenv("SMTP_HOST", "mail.example.com")
	t.Setenv("SMTP_PORT", "")
	t.Setenv("SMTP_USER", "")
	t.Setenv("SMTP_PASSWORD", "")
	t.Setenv("SMTP_FROM", "")
	if _, err := Load(); err == nil {
		require.FailNow(t, "Load() succeeded with incomplete SMTP configuration")
	}
}

func TestLoadRejectsUnencryptedSMTPForRemoteHost(t *testing.T) {
	t.Setenv("COOKIE_SECRET", "01234567890123456789012345678901")
	t.Setenv("SMTP_HOST", "mail.example.com")
	t.Setenv("SMTP_PORT", "2525")
	t.Setenv("SMTP_USER", "")
	t.Setenv("SMTP_PASSWORD", "")
	t.Setenv("SMTP_FROM", "no-reply@example.com")
	t.Setenv("BASE_URL", "https://retro.example.com")
	if _, err := Load(); err == nil {
		require.FailNow(t, "Load() succeeded with unencrypted SMTP for a remote host")
	}
}

func TestLoadRequiresBaseURLWhenSMTPIsConfigured(t *testing.T) {
	t.Setenv("COOKIE_SECRET", "01234567890123456789012345678901")
	t.Setenv("BASE_URL", "")
	t.Setenv("SMTP_HOST", "mailpit")
	t.Setenv("SMTP_PORT", "1025")
	t.Setenv("SMTP_USER", "")
	t.Setenv("SMTP_PASSWORD", "")
	t.Setenv("SMTP_FROM", "no-reply@example.com")
	if _, err := Load(); err == nil {
		require.FailNow(t, "Load() succeeded with SMTP enabled and BASE_URL empty")
	}
}

func TestLoadAllowsUnencryptedSMTPForMailpit(t *testing.T) {
	t.Setenv("COOKIE_SECRET", "01234567890123456789012345678901")
	t.Setenv("BASE_URL", "http://localhost:8080")
	t.Setenv("SMTP_HOST", "mailpit")
	t.Setenv("SMTP_PORT", "1025")
	t.Setenv("SMTP_USER", "")
	t.Setenv("SMTP_PASSWORD", "")
	t.Setenv("SMTP_FROM", "no-reply@example.com")
	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, 1025, cfg.SMTPPort)
	assert.Equal(t, "mailpit", cfg.SMTPHost)
}

func TestLoadRejectsShortCookieSecret(t *testing.T) {
	t.Setenv("COOKIE_SECRET", "short")
	t.Setenv("BASE_URL", "")
	t.Setenv("SMTP_HOST", "")
	t.Setenv("SMTP_PORT", "")
	t.Setenv("SMTP_USER", "")
	t.Setenv("SMTP_PASSWORD", "")
	t.Setenv("SMTP_FROM", "")

	if _, err := Load(); err == nil {
		require.FailNow(t, "Load() succeeded with a short COOKIE_SECRET")
	}
}
