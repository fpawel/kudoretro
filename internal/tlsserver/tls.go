package tlsserver

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"

	"github.com/fpawel/kudoretro/internal/config"
)

const hstsMaxAge = "max-age=31536000"

var (
	errHTTPSBaseURL       = errors.New("BASE_URL must be an absolute HTTPS URL")
	errCertificateMissing = errors.New("TLS certificate is unavailable")
)

// Setup holds the HTTPS configuration and the HTTP-01/redirect handler.
type Setup struct {
	TLSConfig   *tls.Config
	HTTPHandler http.Handler
	Reloader    *FileReloader
	AutoCert    *autocert.Manager
}

// New configures TLS for a validated TLS-enabled application configuration.
func New(cfg *config.Config) (Setup, error) {
	redirect, err := httpsRedirect(cfg.BaseURL)
	if err != nil {
		return Setup{}, err
	}
	setup := Setup{HTTPHandler: redirect}
	var getCertificate func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	nextProtos := []string{"h2", "http/1.1"}
	if len(cfg.TLSDomains) != 0 {
		cachePath := filepath.Join(filepath.Dir(cfg.DatabasePath), "autocert")
		if err := os.MkdirAll(cachePath, 0o700); err != nil {
			return Setup{}, fmt.Errorf("create autocert cache directory: %w", err)
		}
		manager := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			Email:      cfg.ACMEEmail,
			Cache:      autocert.DirCache(cachePath),
			HostPolicy: autocert.HostWhitelist(cfg.TLSDomains...),
		}
		setup.AutoCert = manager
		nextProtos = append(nextProtos, acme.ALPNProto)
		getCertificate = manager.GetCertificate
		setup.HTTPHandler = manager.HTTPHandler(redirect)
	} else {
		reloader, err := NewFileReloader(cfg.TLSCertFile, cfg.TLSKeyFile)
		if err != nil {
			return Setup{}, err
		}
		setup.Reloader = reloader
		getCertificate = reloader.GetCertificate
	}
	setup.TLSConfig = &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: getCertificate,
		NextProtos:     nextProtos,
	}
	return setup, nil
}

// ApplicationHandler adds HSTS to responses served over HTTPS.
func ApplicationHandler(application http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Strict-Transport-Security", hstsMaxAge)
		application.ServeHTTP(w, r)
	})
}

func httpsRedirect(baseURL string) (http.Handler, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, errHTTPSBaseURL
	}
	host := parsed.Host
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := (&url.URL{Scheme: "https", Host: host, Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: r.URL.RawQuery}).String()
		http.Redirect(w, r, target, http.StatusPermanentRedirect)
	}), nil
}

// FileReloader atomically swaps certificates after a successful file reload.
type FileReloader struct {
	certPath string
	keyPath  string
	cert     atomic.Pointer[tls.Certificate]
	certMod  time.Time
	keyMod   time.Time
}

func NewFileReloader(certPath, keyPath string) (*FileReloader, error) {
	reloader := &FileReloader{certPath: certPath, keyPath: keyPath}
	if err := reloader.Reload(); err != nil {
		return nil, fmt.Errorf("load TLS certificate files: %w", err)
	}
	return reloader, nil
}

func (r *FileReloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	certificate := r.cert.Load()
	if certificate == nil {
		return nil, errCertificateMissing
	}
	return certificate, nil
}

// Reload loads both files together and keeps the previous certificate on failure.
func (r *FileReloader) Reload() error {
	certificate, err := tls.LoadX509KeyPair(r.certPath, r.keyPath)
	if err != nil {
		return fmt.Errorf("load certificate and key files: %w", err)
	}
	certInfo, err := os.Stat(r.certPath)
	if err != nil {
		return fmt.Errorf("stat certificate file: %w", err)
	}
	keyInfo, err := os.Stat(r.keyPath)
	if err != nil {
		return fmt.Errorf("stat key file: %w", err)
	}
	r.cert.Store(&certificate)
	r.certMod = certInfo.ModTime()
	r.keyMod = keyInfo.ModTime()
	return nil
}

// Run checks file timestamps once a minute and reloads on SIGHUP.
func (r *FileReloader) Run(ctx context.Context) {
	sighup := make(chan os.Signal, 1)
	signal.Notify(sighup, syscall.SIGHUP)
	defer signal.Stop(sighup)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sighup:
			if err := r.Reload(); err != nil {
				slog.ErrorContext(ctx, "Failed to reload TLS certificate after SIGHUP", "reason", err)
			}
		case <-ticker.C:
			if err := r.ReloadIfChanged(); err != nil {
				slog.ErrorContext(ctx, "Failed to reload changed TLS certificate", "reason", err)
			}
		}
	}
}

func (r *FileReloader) filesChanged() bool {
	certInfo, certErr := os.Stat(r.certPath)
	keyInfo, keyErr := os.Stat(r.keyPath)
	if certErr != nil || keyErr != nil {
		return true
	}
	return !certInfo.ModTime().Equal(r.certMod) || !keyInfo.ModTime().Equal(r.keyMod)
}

// ReloadIfChanged reloads only when either configured file has changed.
func (r *FileReloader) ReloadIfChanged() error {
	if !r.filesChanged() {
		return nil
	}
	return r.Reload()
}
