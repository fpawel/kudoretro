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
	if cfg.CookieSecret != "01234567890123456789012345678901" {
		assert.Fail(t, "CookieSecret was not loaded")
	}
	if cfg.BaseURL != "https://retro.example.test" {
		assert.Fail(t, "trailing slash should be removed from BASE_URL")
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
