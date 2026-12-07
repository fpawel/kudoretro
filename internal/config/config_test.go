package config

import "testing"

func TestLoadReadsEnvironmentAndDefaults(t *testing.T) {
	t.Setenv("HTTP_ADDR", "127.0.0.1:9000")
	t.Setenv("DATABASE_PATH", "./data/test.db")
	t.Setenv("COOKIE_SECRET", "01234567890123456789012345678901")
	t.Setenv("BASE_URL", "https://retro.example.test/")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.HTTPAddr != "127.0.0.1:9000" {
		t.Errorf("HTTPAddr = %q, want %q", cfg.HTTPAddr, "127.0.0.1:9000")
	}
	if cfg.DatabasePath != "./data/test.db" {
		t.Errorf("DatabasePath = %q, want %q", cfg.DatabasePath, "./data/test.db")
	}
	if cfg.CookieSecret != "01234567890123456789012345678901" {
		t.Error("CookieSecret was not loaded")
	}
	if cfg.BaseURL != "https://retro.example.test" {
		t.Errorf("BaseURL = %q, want trailing slash removed", cfg.BaseURL)
	}
}

func TestLoadRejectsShortCookieSecret(t *testing.T) {
	t.Setenv("COOKIE_SECRET", "short")
	t.Setenv("BASE_URL", "")

	if _, err := Load(); err == nil {
		t.Fatal("Load() succeeded with a short COOKIE_SECRET")
	}
}
