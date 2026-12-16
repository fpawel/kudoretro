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
	errTLSMethodsConflict      = errors.New("configure either TLS_DOMAIN or TLS_CERT_FILE and TLS_KEY_FILE, not both")
	errTLSFilesIncomplete      = errors.New("TLS_CERT_FILE and TLS_KEY_FILE must be configured together")
	errTLSBaseURLHTTPS         = errors.New("BASE_URL must start with https:// when TLS is enabled")
	errTLSDomainRequired       = errors.New("TLS_DOMAIN must contain at least one domain")
)

// Config содержит настройки, зависящие от окружения.
type Config struct {
	HTTPAddr     string
	HTTPSAddr    string
	TLSDomains   []string
	TLSCertFile  string
	TLSKeyFile   string
	ACMEEmail    string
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
		HTTPSAddr:    valueOrDefault("HTTPS_ADDR", ":8443"),
		TLSDomains:   parseDomains(os.Getenv("TLS_DOMAIN")),
		TLSCertFile:  strings.TrimSpace(os.Getenv("TLS_CERT_FILE")),
		TLSKeyFile:   strings.TrimSpace(os.Getenv("TLS_KEY_FILE")),
		ACMEEmail:    strings.TrimSpace(os.Getenv("ACME_EMAIL")),
		DatabasePath: DatabasePath(),
		BackupDir:    valueOrDefault("BACKUP_DIR", "/data/backups"),
		CookieSecret: os.Getenv("COOKIE_SECRET"),
		BaseURL:      strings.TrimRight(os.Getenv("BASE_URL"), "/"),
		SMTPHost:     strings.TrimSpace(os.Getenv("SMTP_HOST")),
		SMTPUser:     strings.TrimSpace(os.Getenv("SMTP_USER")),
		SMTPPassword: os.Getenv("SMTP_PASSWORD"),
		SMTPFrom:     strings.TrimSpace(os.Getenv("SMTP_FROM")),
	}
	if err := validateTLSConfig(&cfg); err != nil {
		return Config{}, err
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

func validateTLSConfig(cfg *Config) error {
	filesConfigured := cfg.TLSCertFile != "" || cfg.TLSKeyFile != ""
	if filesConfigured && (cfg.TLSCertFile == "" || cfg.TLSKeyFile == "") {
		return errTLSFilesIncomplete
	}
	if len(cfg.TLSDomains) > 0 && filesConfigured {
		return errTLSMethodsConflict
	}
	if strings.TrimSpace(os.Getenv("TLS_DOMAIN")) != "" && len(cfg.TLSDomains) == 0 {
		return errTLSDomainRequired
	}
	if (len(cfg.TLSDomains) > 0 || filesConfigured) && !strings.HasPrefix(strings.ToLower(cfg.BaseURL), "https://") {
		return errTLSBaseURLHTTPS
	}
	return nil
}

func parseDomains(value string) []string {
	parts := strings.Split(value, ",")
	domains := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		domain := strings.ToLower(strings.TrimSpace(part))
		if domain == "" {
			continue
		}
		if _, exists := seen[domain]; exists {
			continue
		}
		seen[domain] = struct{}{}
		domains = append(domains, domain)
	}
	return domains
}

// TLSMode reports whether HTTPS is enabled and which certificate source is selected.
func (cfg *Config) TLSMode() string {
	switch {
	case len(cfg.TLSDomains) > 0:
		return "autocert"
	case cfg.TLSCertFile != "" && cfg.TLSKeyFile != "":
		return "files"
	default:
		return "http"
	}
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
