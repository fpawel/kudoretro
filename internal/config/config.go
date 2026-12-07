package config

import (
	"fmt"
	"net/url"
	"os"
	"strings"
)

// Config содержит настройки, зависящие от окружения.
type Config struct {
	HTTPAddr     string
	DatabasePath string
	CookieSecret string
	BaseURL      string
}

// Load читает конфигурацию из переменных окружения.
func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:     valueOrDefault("HTTP_ADDR", ":8080"),
		DatabasePath: valueOrDefault("DATABASE_PATH", "/data/kudoretro.db"),
		CookieSecret: os.Getenv("COOKIE_SECRET"),
		BaseURL:      strings.TrimRight(os.Getenv("BASE_URL"), "/"),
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

func valueOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
