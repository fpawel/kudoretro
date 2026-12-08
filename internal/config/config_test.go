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
	if err != nil {
		require.FailNowf(t, "Load() error = %v", "", err)
	}
	if cfg.HTTPAddr != "127.0.0.1:9000" {
		assert.Failf(t, "HTTPAddr = %q, want %q", "", cfg.HTTPAddr, "127.0.0.1:9000")
	}
	if cfg.DatabasePath != "./data/test.db" {
		assert.Failf(t, "DatabasePath = %q, want %q", "", cfg.DatabasePath, "./data/test.db")
	}
	if cfg.CookieSecret != "01234567890123456789012345678901" {
		assert.Fail(t, "CookieSecret was not loaded")
	}
	if cfg.BaseURL != "https://retro.example.test" {
		assert.Failf(t, "BaseURL = %q, want trailing slash removed", "", cfg.BaseURL)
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
	if err != nil {
		require.FailNowf(t, "Load() error = %v", "", err)
	}
	if cfg.SMTPHost != "mail.example.com" || cfg.SMTPPort != 587 || cfg.SMTPUser != "mailer" || cfg.SMTPPassword != "secret" || cfg.SMTPFrom != "no-reply@example.com" {
		assert.Failf(t, "SMTP settings were not loaded: %#v", "", cfg)
	}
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
	if err != nil {
		require.FailNowf(t, "Load() error = %v", "", err)
	}
	if cfg.SMTPPort != 1025 || cfg.SMTPHost != "mailpit" {
		assert.Failf(t, "local SMTP settings = %q:%d", "", cfg.SMTPHost, cfg.SMTPPort)
	}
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
