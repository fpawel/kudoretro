package smtp

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSenderDeliversThroughImplicitTLS465AndStartTLS587(t *testing.T) {
	t.Parallel()
	for _, port := range []int{465, 587} {
		t.Run(fmt.Sprintf("port_%d", port), func(t *testing.T) {
			t.Parallel()
			serverTLS, roots := testTLSConfigs(t)
			listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
			require.NoError(t, err, "listen for test SMTP server")
			t.Cleanup(func() { _ = listener.Close() })
			message := make(chan string, 1)
			helo := make(chan string, 2)
			serverErr := make(chan error, 1)
			done := make(chan struct{})
			go serveTestSMTP(listener, port == 465, port == 587, serverTLS, message, helo, serverErr, done)

			sender, err := NewSender("localhost", port, "", "", "KudoRetro <no-reply@example.com>", "https://retro.example.com:8443")
			require.NoError(t, err, "NewSender")
			sender.address = listener.Addr().String()
			sender.tlsRoots = roots
			if err := sender.SendCredentialCode(context.Background(), "member@example.com", "https://retro.example.com/activate?request=test", "CODE123", app.CredentialActivation); err != nil {
				require.NoError(t, err, "SendCredentialCode on port %d", port)
			}
			select {
			case got := <-helo:
				assert.Equal(t, "retro.example.com", got)
			case <-time.After(time.Second):
				require.FailNow(t, "SMTP server did not receive EHLO")
			}
			select {
			case got := <-message:
				assert.Contains(t, got, "To: member@example.com")
				assert.True(t, emailContainsCredentialCode(t, got), "SMTP email should contain the activation code")
			case err := <-serverErr:
				require.NoError(t, err, "test SMTP server")
			case <-time.After(2 * time.Second):
				require.FailNow(t, "test SMTP server did not receive a message")
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				require.FailNow(t, "test SMTP server did not close the SMTP session")
			}
			select {
			case err := <-serverErr:
				require.NoError(t, err, "test SMTP server")
			default:
			}
		})
	}

	t.Run("local unencrypted Mailpit port", func(t *testing.T) {
		t.Parallel()
		serverTLS, _ := testTLSConfigs(t)
		listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
		require.NoError(t, err, "listen for test SMTP server")
		t.Cleanup(func() { _ = listener.Close() })
		message := make(chan string, 1)
		helo := make(chan string, 2)
		serverErr := make(chan error, 1)
		done := make(chan struct{})
		go serveTestSMTP(listener, false, false, serverTLS, message, helo, serverErr, done)

		sender, err := NewSender("mailpit", 1025, "", "", "no-reply@example.com", "http://localhost:8080")
		require.NoError(t, err, "NewSender for Mailpit")
		sender.address = listener.Addr().String()
		require.NoError(t, sender.SendCredentialCode(context.Background(), "member@example.com", "https://retro.example.com/activate?request=test", "CODE123", app.CredentialActivation), "SendCredentialCode to local Mailpit")
		select {
		case got := <-helo:
			assert.Equal(t, "example.com", got)
		case <-time.After(time.Second):
			require.FailNow(t, "local SMTP server did not receive EHLO")
		}
		select {
		case got := <-message:
			assert.True(t, emailContainsCredentialCode(t, got), "local SMTP email should contain activation code")
		case err := <-serverErr:
			require.NoError(t, err, "test SMTP server")
		case <-time.After(2 * time.Second):
			require.FailNow(t, "test SMTP server did not receive a message")
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			require.FailNow(t, "test SMTP server did not close the SMTP session")
		}
	})
}

func emailContainsCredentialCode(t *testing.T, raw string) bool {
	t.Helper()
	message, err := mail.ReadMessage(strings.NewReader(raw))
	require.NoError(t, err, "parse SMTP email")
	_, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	require.NoError(t, err, "parse SMTP email MIME type")
	reader := multipart.NewReader(message.Body, params["boundary"])
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return false
		}
		require.NoError(t, err, "read SMTP email MIME part")
		body, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
		require.NoError(t, err, "decode SMTP email MIME part")
		if strings.Contains(string(body), "CODE123") {
			return true
		}
	}
}

func testTLSConfigs(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err, "generate test TLS key")
	certificate := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		IsCA:                  true,
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &certificate, &certificate, &privateKey.PublicKey, privateKey)
	require.NoError(t, err, "create test TLS certificate")
	keyDER, err := x509.MarshalPKCS8PrivateKey(privateKey)
	require.NoError(t, err, "marshal test TLS key")
	keyPair, err := tls.X509KeyPair(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	require.NoError(t, err, "load test TLS key pair")
	parsedCertificate, err := x509.ParseCertificate(der)
	require.NoError(t, err, "parse test TLS certificate")
	roots := x509.NewCertPool()
	roots.AddCert(parsedCertificate)
	return &tls.Config{Certificates: []tls.Certificate{keyPair}, MinVersion: tls.VersionTLS12}, roots
}

func serveTestSMTP(listener net.Listener, implicitTLS, advertiseSTARTTLS bool, tlsConfig *tls.Config, message, helo chan<- string, result chan<- error, done chan<- struct{}) {
	defer close(done)
	connection, err := listener.Accept()
	if err != nil {
		result <- err
		return
	}
	defer func() { _ = connection.Close() }()
	if err := connection.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		result <- fmt.Errorf("set SMTP test deadline: %w", err)
		return
	}
	if implicitTLS {
		tlsConnection := tls.Server(connection, tlsConfig)
		connection = tlsConnection
		if err := tlsConnection.HandshakeContext(context.Background()); err != nil {
			result <- fmt.Errorf("implicit TLS handshake: %w", err)
			return
		}
	}
	reader := bufio.NewReader(connection)
	writer := bufio.NewWriter(connection)
	if err := smtpReply(writer, "220 localhost test SMTP ready\r\n"); err != nil {
		result <- err
		return
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			result <- fmt.Errorf("read SMTP command: %w", err)
			return
		}
		command := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(command, "EHLO "):
			fields := strings.Fields(command)
			if len(fields) > 1 {
				helo <- strings.ToLower(fields[1])
			}
			if _, err := fmt.Fprint(writer, "250-localhost\r\n"); err != nil {
				result <- err
				return
			}
			if advertiseSTARTTLS && !connectionStateTLS(connection) {
				if _, err := fmt.Fprint(writer, "250-STARTTLS\r\n"); err != nil {
					result <- err
					return
				}
			}
			if _, err := fmt.Fprint(writer, "250 SIZE 1048576\r\n"); err != nil {
				result <- err
				return
			}
			if err := writer.Flush(); err != nil {
				result <- err
				return
			}
		case command == "STARTTLS":
			if err := smtpReply(writer, "220 begin TLS\r\n"); err != nil {
				result <- err
				return
			}
			tlsConnection := tls.Server(connection, tlsConfig)
			if err := tlsConnection.HandshakeContext(context.Background()); err != nil {
				result <- fmt.Errorf("STARTTLS handshake: %w", err)
				return
			}
			connection = tlsConnection
			reader = bufio.NewReader(connection)
			writer = bufio.NewWriter(connection)
		case strings.HasPrefix(command, "MAIL FROM:") || strings.HasPrefix(command, "RCPT TO:"):
			if err := smtpReply(writer, "250 accepted\r\n"); err != nil {
				result <- err
				return
			}
		case command == "DATA":
			if err := smtpReply(writer, "354 send message\r\n"); err != nil {
				result <- err
				return
			}
			var content strings.Builder
			for {
				messageLine, readErr := reader.ReadString('\n')
				if readErr != nil {
					result <- fmt.Errorf("read SMTP message: %w", readErr)
					return
				}
				if messageLine == ".\r\n" {
					break
				}
				content.WriteString(messageLine)
			}
			message <- content.String()
			if err := smtpReply(writer, "250 message accepted\r\n"); err != nil {
				result <- err
				return
			}
		case command == "QUIT":
			if err := smtpReply(writer, "221 goodbye\r\n"); err != nil {
				result <- err
			}
			return
		default:
			result <- fmt.Errorf("unexpected SMTP command %q", strings.TrimSpace(line))
			return
		}
	}
}

func smtpReply(writer *bufio.Writer, reply string) error {
	if _, err := fmt.Fprint(writer, reply); err != nil {
		return err
	}
	return writer.Flush()
}

func connectionStateTLS(connection net.Conn) bool {
	_, ok := connection.(*tls.Conn)
	return ok
}
