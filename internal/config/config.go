package config

import (
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"
)

var (
	errSMTPPortRequired        = errors.New("SMTP_PORT is required when SMTP is configured")
	errSMTPPortInvalid         = errors.New("SMTP_PORT must be between 1 and 65535")
	errSMTPHostAndFromRequired = errors.New("SMTP_HOST and SMTP_FROM are required when SMTP is configured")
	errSMTPAuthConfiguration   = errors.New("SMTP_USER and SMTP_PASSWORD must both be configured or both be empty")
	errSMTPBaseURLRequired     = errors.New("BASE_URL is required when SMTP is configured")
	errSMTPUnencryptedRemote   = errors.New("unencrypted SMTP is allowed only for localhost, 127.0.0.1, or mailpit")
	errCookieSecretTooShort    = errors.New("COOKIE_SECRET must contain at least 32 bytes")
	errBaseURLInvalid          = errors.New("BASE_URL must be an absolute URL")
)

// Config содержит настройки, зависящие от окружения.
type Config struct {
	HTTPAddr     string
	DatabasePath string
	BackupDir    string
	CookieSecret string
	BaseURL      string
	SMTPHost     string
	SMTPPort     int
	SMTPUser     string
	SMTPPassword string
	SMTPFrom     string
}

// Load читает конфигурацию из переменных окружения.
func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:     valueOrDefault("HTTP_ADDR", ":8080"),
		DatabasePath: DatabasePath(),
		BackupDir:    valueOrDefault("BACKUP_DIR", "/data/backups"),
		CookieSecret: os.Getenv("COOKIE_SECRET"),
		BaseURL:      strings.TrimRight(os.Getenv("BASE_URL"), "/"),
		SMTPHost:     strings.TrimSpace(os.Getenv("SMTP_HOST")),
		SMTPUser:     strings.TrimSpace(os.Getenv("SMTP_USER")),
		SMTPPassword: os.Getenv("SMTP_PASSWORD"),
		SMTPFrom:     strings.TrimSpace(os.Getenv("SMTP_FROM")),
	}
	portText := strings.TrimSpace(os.Getenv("SMTP_PORT"))
	smtpConfigured := cfg.SMTPHost != "" || portText != "" || cfg.SMTPUser != "" || cfg.SMTPPassword != "" || cfg.SMTPFrom != ""
	if smtpConfigured {
		var err error
		if portText == "" {
			return Config{}, errSMTPPortRequired
		}
		if cfg.SMTPPort, err = strconv.Atoi(portText); err != nil || cfg.SMTPPort < 1 || cfg.SMTPPort > 65535 {
			return Config{}, errSMTPPortInvalid
		}
		if cfg.SMTPHost == "" || cfg.SMTPFrom == "" {
			return Config{}, errSMTPHostAndFromRequired
		}
		if (cfg.SMTPUser == "") != (cfg.SMTPPassword == "") {
			return Config{}, errSMTPAuthConfiguration
		}
		if cfg.BaseURL == "" {
			return Config{}, errSMTPBaseURLRequired
		}
		if cfg.SMTPPort != 465 && cfg.SMTPPort != 587 && !isLocalSMTPHost(cfg.SMTPHost) {
			return Config{}, errSMTPUnencryptedRemote
		}
	}

	if len(cfg.CookieSecret) < 32 {
		return Config{}, errCookieSecretTooShort
	}
	if cfg.BaseURL != "" {
		parsed, err := url.ParseRequestURI(cfg.BaseURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return Config{}, errBaseURLInvalid
		}
	}

	return cfg, nil
}

func isLocalSMTPHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return host == "localhost" || host == "127.0.0.1" || host == "mailpit"
}

func DatabasePath() string {
	return valueOrDefault("DATABASE_PATH", "/data/kudoretro.db")
}

func valueOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
