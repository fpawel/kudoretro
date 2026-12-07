package smtp

import (
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

func TestLoginMessageHasRussianAndEnglishTextAndHTMLWithoutTracking(t *testing.T) {
	from := mail.Address{Name: "KudoRetro", Address: "no-reply@example.com"}
	for _, test := range []struct {
		language string
		contains string
	}{
		{language: "ru", contains: "Чтобы войти в KudoRetro"},
		{language: "en", contains: "To sign in to KudoRetro"},
	} {
		message, err := loginMessage(from, "member@example.com", "https://retro.example.com/login/consume/token", test.language)
		if err != nil {
			t.Fatalf("loginMessage(%q): %v", test.language, err)
		}
		parsed, err := mail.ReadMessage(strings.NewReader(string(message)))
		if err != nil {
			t.Fatalf("parse %s email: %v", test.language, err)
		}
		mediaType, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
		if err != nil || mediaType != "multipart/alternative" {
			t.Fatalf("email content type = %q, err = %v", mediaType, err)
		}
		if _, err := mail.ParseDate(parsed.Header.Get("Date")); err != nil {
			t.Errorf("email Date header = %q, err = %v", parsed.Header.Get("Date"), err)
		}
		if got := parsed.Header.Get("Message-ID"); !strings.HasPrefix(got, "<") || !strings.HasSuffix(got, "@example.com>") {
			t.Errorf("email Message-ID = %q, want generated ID at example.com", got)
		}
		reader := multipart.NewReader(parsed.Body, params["boundary"])
		partCount := 0
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("read MIME part: %v", err)
			}
			body, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
			if err != nil {
				t.Fatalf("decode MIME part: %v", err)
			}
			if !strings.Contains(string(body), test.contains) || !strings.Contains(string(body), "https://retro.example.com/login/consume/token") {
				t.Errorf("%s MIME part is missing translated sign-in content or link: %s", test.language, body)
			}
			if strings.Contains(strings.ToLower(string(body)), "<img") || strings.Contains(strings.ToLower(string(body)), "tracking") {
				t.Errorf("%s email contains image tracking content", test.language)
			}
			partCount++
		}
		if partCount != 2 {
			t.Errorf("email has %d MIME parts, want plain text and HTML", partCount)
		}
	}
}

func TestSMTPHelloDomainUsesBaseURLHostOrFromDomainForLocalHosts(t *testing.T) {
	for _, test := range []struct{ baseURL, want string }{{"https://retro.example.com:8443", "retro.example.com"}, {"http://localhost:8080", "example.com"}, {"http://127.0.0.1:8080", "example.com"}, {"http://[::1]:8080", "example.com"}} {
		got, err := smtpHelloDomain(test.baseURL, "no-reply@example.com")
		if err != nil || got != test.want {
			t.Errorf("smtpHelloDomain(%q)=(%q,%v), want %q", test.baseURL, got, err, test.want)
		}
	}
}
