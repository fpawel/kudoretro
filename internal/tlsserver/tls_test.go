package tlsserver

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTLSFilesServeTLSAndHTTPRedirect(t *testing.T) {
	t.Parallel()
	temp := t.TempDir()
	certPath, keyPath := writeTestCertificate(t, temp, "one")
	cfg := config.Config{
		HTTPAddr: ":8080", HTTPSAddr: ":8443", TLSCertFile: certPath, TLSKeyFile: keyPath,
		BaseURL: "https://retro.example.test", DatabasePath: filepath.Join(temp, "app.db"),
	}
	setup, err := New(&cfg)
	require.NoError(t, err)
	assert.Equal(t, uint16(tls.VersionTLS12), setup.TLSConfig.MinVersion)
	assert.Empty(t, setup.TLSConfig.CipherSuites)

	app := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Add("Set-Cookie", "session=test; Secure")
		w.WriteHeader(http.StatusOK)
	})
	server := httptest.NewUnstartedServer(ApplicationHandler(app))
	server.TLS = setup.TLSConfig
	server.StartTLS()
	defer server.Close()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, http.NoBody)
	require.NoError(t, err)
	response, err := server.Client().Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	assert.Equal(t, http.StatusOK, response.StatusCode)
	assert.Equal(t, hstsMaxAge, response.Header.Get("Strict-Transport-Security"))
	assert.Contains(t, response.Header.Get("Set-Cookie"), "Secure")
	assert.GreaterOrEqual(t, response.TLS.Version, uint16(tls.VersionTLS12))

	redirectServer := httptest.NewServer(setup.HTTPHandler)
	defer redirectServer.Close()
	redirectClient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	redirectRequest, err := http.NewRequestWithContext(t.Context(), http.MethodGet, redirectServer.URL+"/login?next=%2Fteams", http.NoBody)
	require.NoError(t, err)
	redirect, err := redirectClient.Do(redirectRequest)
	require.NoError(t, err)
	defer redirect.Body.Close()
	assert.Equal(t, http.StatusPermanentRedirect, redirect.StatusCode)
	assert.Equal(t, "https://retro.example.test/login?next=%2Fteams", redirect.Header.Get("Location"))
}

func TestFileReplacementAndSIGHUPReloadCertificateWithoutRestart(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	certPath, keyPath := writeTestCertificate(t, directory, "first")
	reloader, err := NewFileReloader(certPath, keyPath)
	require.NoError(t, err)
	first, err := reloader.GetCertificate(nil)
	require.NoError(t, err)
	firstSerial := certificateSerialFromChain(t, first)

	secondCert, secondKey := certificatePEM(t, "second")
	require.NoError(t, os.WriteFile(certPath, secondCert, 0o600))
	require.NoError(t, os.WriteFile(keyPath, secondKey, 0o600))
	future := time.Now().Add(2 * time.Second)
	require.NoError(t, os.Chtimes(certPath, future, future))
	require.NoError(t, os.Chtimes(keyPath, future, future))
	require.NoError(t, reloader.ReloadIfChanged())
	second, err := reloader.GetCertificate(nil)
	require.NoError(t, err)
	assert.NotEqual(t, firstSerial, certificateSerialFromChain(t, second))
	secondSerial := certificateSerialFromChain(t, second)
	require.NoError(t, os.WriteFile(certPath, []byte("invalid certificate"), 0o600))
	future = future.Add(2 * time.Second)
	require.NoError(t, os.Chtimes(certPath, future, future))
	require.Error(t, reloader.ReloadIfChanged())
	stillSecond, err := reloader.GetCertificate(nil)
	require.NoError(t, err)
	assert.Equal(t, secondSerial, certificateSerialFromChain(t, stillSecond), "failed reload must keep serving the previous certificate")

	thirdCert, thirdKey := certificatePEM(t, "third")
	require.NoError(t, os.WriteFile(certPath, thirdCert, 0o600))
	require.NoError(t, os.WriteFile(keyPath, thirdKey, 0o600))
	future = future.Add(2 * time.Second)
	require.NoError(t, os.Chtimes(certPath, future, future))
	require.NoError(t, os.Chtimes(keyPath, future, future))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reloader.Run(ctx)
	time.Sleep(20 * time.Millisecond)
	thirdSerial := certificateSerial(t, certPath)
	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGHUP))
	assert.Eventually(t, func() bool {
		certificate, getErr := reloader.GetCertificate(nil)
		return getErr == nil && certificateSerialFromChain(t, certificate) == thirdSerial
	}, time.Second, 10*time.Millisecond)
}

func TestAutocertRejectsUnlistedSNI(t *testing.T) {
	t.Parallel()
	temp := t.TempDir()
	cfg := config.Config{
		HTTPAddr: ":8080", HTTPSAddr: ":8443", TLSDomains: []string{"retro.example.test"},
		BaseURL: "https://retro.example.test", DatabasePath: filepath.Join(temp, "app.db"),
	}
	setup, err := New(&cfg)
	require.NoError(t, err)
	_, err = setup.AutoCert.GetCertificate(&tls.ClientHelloInfo{ServerName: "attacker.example"})
	require.Error(t, err)
	assert.NotEmpty(t, err.Error())
}

func writeTestCertificate(t *testing.T, directory, commonName string) (certPath, keyPath string) {
	t.Helper()
	certPEM, keyPEM := certificatePEM(t, commonName)
	certPath = filepath.Join(directory, "cert.pem")
	keyPath = filepath.Join(directory, "key.pem")
	require.NoError(t, os.WriteFile(certPath, certPEM, 0o600))
	require.NoError(t, os.WriteFile(keyPath, keyPEM, 0o600))
	return certPath, keyPath
}

func certificatePEM(t *testing.T, commonName string) (certPEM, keyPEM []byte) {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	require.NoError(t, err)
	now := time.Now()
	template := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.Add(time.Hour),
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	certificate, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	require.NoError(t, err)
	privateDER, err := x509.MarshalPKCS8PrivateKey(privateKey)
	require.NoError(t, err)
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})
	return certPEM, keyPEM
}

func certificateSerial(t *testing.T, certPath string) string {
	t.Helper()
	contents, err := os.ReadFile(certPath)
	require.NoError(t, err)
	block, _ := pem.Decode(contents)
	require.NotNil(t, block)
	certificate, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	return certificate.SerialNumber.String()
}

func certificateSerialFromChain(t *testing.T, certificate *tls.Certificate) string {
	t.Helper()
	parsed, err := x509.ParseCertificate(certificate.Certificate[0])
	require.NoError(t, err)
	return parsed.SerialNumber.String()
}
