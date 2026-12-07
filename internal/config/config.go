package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Config содержит настройки, зависящие от окружения.
type Config struct {
	HTTPAddr     string
	DatabasePath string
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
			return Config{}, fmt.Errorf("SMTP_PORT is required when SMTP is configured")
		}
		if cfg.SMTPPort, err = strconv.Atoi(portText); err != nil || cfg.SMTPPort < 1 || cfg.SMTPPort > 65535 {
			return Config{}, fmt.Errorf("SMTP_PORT must be between 1 and 65535")
		}
		if cfg.SMTPHost == "" || cfg.SMTPFrom == "" {
			return Config{}, fmt.Errorf("SMTP_HOST and SMTP_FROM are required when SMTP is configured")
		}
		if (cfg.SMTPUser == "") != (cfg.SMTPPassword == "") {
			return Config{}, fmt.Errorf("SMTP_USER and SMTP_PASSWORD must both be configured or both be empty")
		}
		if cfg.BaseURL == "" {
			return Config{}, fmt.Errorf("BASE_URL is required when SMTP is configured")
		}
		if cfg.SMTPPort != 465 && cfg.SMTPPort != 587 && !isLocalSMTPHost(cfg.SMTPHost) {
			return Config{}, fmt.Errorf("unencrypted SMTP is allowed only for localhost, 127.0.0.1, or mailpit")
		}
	}

	if len(cfg.CookieSecret) < 32 {
		return Config{}, fmt.Errorf("COOKIE_SECRET must contain at least 32 bytes")
	}
	if cfg.BaseURL != "" {
		parsed, err := url.ParseRequestURI(cfg.BaseURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return Config{}, fmt.Errorf("BASE_URL must be an absolute URL")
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
