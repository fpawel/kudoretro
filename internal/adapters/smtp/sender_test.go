package smtp

import (
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCredentialCodeMessageHasRussianAndEnglishTextWithoutTracking(t *testing.T) {
	t.Parallel()
	from := mail.Address{Name: "KudoRetro", Address: "no-reply@example.com"}
	for _, test := range []struct {
		language string
		contains string
	}{
		{language: "ru", contains: "Введите код, чтобы активировать аккаунт и задать пароль."},
		{language: "en", contains: "Enter this code to activate your account and set a password."},
	} {
		message, err := credentialCodeMessage(from, "member@example.com", "https://retro.example.com/activate?request=request-id", "ABC123", app.CredentialActivation, test.language)
		require.NoError(t, err, "credentialCodeMessage(%q)", test.language)
		parsed, err := mail.ReadMessage(strings.NewReader(string(message)))
		require.NoError(t, err, "parse %s email", test.language)
		mediaType, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
		require.NoError(t, err, "parse email content type")
		require.Equal(t, "multipart/alternative", mediaType)
		_, err = mail.ParseDate(parsed.Header.Get("Date"))
		require.NoError(t, err, "parse email Date header")
		gotMessageID := parsed.Header.Get("Message-ID")
		assert.True(t, strings.HasPrefix(gotMessageID, "<"), "Message-ID should use example.com")
		assert.True(t, strings.HasSuffix(gotMessageID, "@example.com>"), "Message-ID should use example.com")
		reader := multipart.NewReader(parsed.Body, params["boundary"])
		partCount := 0
		for {
			part, err := reader.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			require.NoError(t, err, "read MIME part")
			body, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
			require.NoError(t, err, "decode MIME part")
			assert.Contains(t, string(body), test.contains, "%s MIME part translation", test.language)
			assert.Contains(t, string(body), "https://retro.example.com/activate?request=request-id", "%s MIME part activation link", test.language)
			assert.Contains(t, string(body), "ABC123")
			assert.NotContains(t, strings.ToLower(string(body)), "<img", "%s email should not contain images", test.language)
			assert.NotContains(t, strings.ToLower(string(body)), "tracking", "%s email should not contain tracking", test.language)
			partCount++
		}
		assert.Equal(t, 2, partCount, "email should contain plain text and HTML MIME parts")
	}
}

func TestRecoveryCredentialMessageExplainsOneTimeCode(t *testing.T) {
	t.Parallel()
	from := mail.Address{Name: "KudoRetro", Address: "no-reply@example.com"}
	message, err := credentialCodeMessage(from, "member@example.com", "https://retro.example.com/password/recover?request=abc", "XYZ789", app.CredentialRecovery, "ru")
	require.NoError(t, err)
	got := decodeMessageParts(t, message)
	assert.Contains(t, got, "задать новый пароль")
	assert.Contains(t, got, "XYZ789")
	assert.Contains(t, got, "https://retro.example.com/password/recover?request=abc")
}

func TestEmailChangeMessagesConfirmNewAddressAndNotifyOldAddress(t *testing.T) {
	t.Parallel()
	from := mail.Address{Name: "KudoRetro", Address: "no-reply@example.com"}
	confirmation, err := emailChangeMessage(from, "new.person@example.test", "https://retro.example.test/profile/email/confirm?token=secret-token", "ru")
	require.NoError(t, err)
	assert.Contains(t, decodeMessageParts(t, confirmation), "https://retro.example.test/profile/email/confirm?token=secret-token", "ru")
	notice, err := emailChangedNoticeMessage(from, "old.person@example.test", "new.person@example.test", "ru")
	require.NoError(t, err)
	content := decodeMessageParts(t, notice)
	assert.Contains(t, content, "n***@example.test")
	assert.NotContains(t, content, "new.person@example.test", "ru")
	assert.NotContains(t, content, "old.person@example.test")
}

func decodeMessageParts(t *testing.T, message []byte) string {
	t.Helper()
	parsed, err := mail.ReadMessage(strings.NewReader(string(message)))
	require.NoError(t, err, "parse MIME message")
	_, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	require.NoError(t, err, "parse MIME content type")
	reader := multipart.NewReader(parsed.Body, params["boundary"])
	var result strings.Builder
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err, "read MIME part")
		body, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
		require.NoError(t, err, "decode MIME part")
		result.Write(body)
	}
	return result.String()
}

func TestSMTPHelloDomainUsesBaseURLHostOrFromDomainForLocalHosts(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ baseURL, want string }{{"https://retro.example.com:8443", "retro.example.com"}, {"http://localhost:8080", "example.com"}, {"http://127.0.0.1:8080", "example.com"}, {"http://[::1]:8080", "example.com"}} {
		got, err := smtpHelloDomain(test.baseURL, "no-reply@example.com")
		require.NoError(t, err)
		assert.Equal(t, test.want, got, "smtpHelloDomain(%q)", test.baseURL)
	}
}
