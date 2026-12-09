package smtp

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	netsmtp "net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
)

var (
	errUnencryptedRemoteSMTP                 = errors.New("unencrypted SMTP is allowed only for localhost, 127.0.0.1, or mailpit")
	errSMTPHostRequired                      = errors.New("SMTP host is required")
	errSMTPBaseURLHost                       = errors.New("parse BASE_URL host for SMTP EHLO")
	errSMTPFromDomainLocal                   = errors.New("SMTP_FROM address must include a domain for local BASE_URL")
	errSMTPStartTLSRequired                  = errors.New("SMTP server does not advertise STARTTLS on port 587")
	errSMTPAuthRequiresTLS                   = errors.New("SMTP authentication requires TLS")
	errSMTPFromDomain                        = errors.New("SMTP_FROM address must include a domain")
	_                        app.LoginMailer = (*Sender)(nil)
)

type Sender struct {
	host       string
	port       int
	address    string
	user       string
	password   string
	from       mail.Address
	heloDomain string
	tlsRoots   *x509.CertPool
}

func NewSender(host string, port int, user, password, from, baseURL string) (*Sender, error) {
	if port < 1 || port > 65535 || (port != 465 && port != 587 && !isLocalSMTPHost(host)) {
		return nil, errUnencryptedRemoteSMTP
	}
	if strings.TrimSpace(host) == "" || strings.ContainsAny(host, "\r\n") {
		return nil, errSMTPHostRequired
	}
	parsedFrom, err := mail.ParseAddress(from)
	if err != nil {
		return nil, fmt.Errorf("parse SMTP_FROM address: %w", err)
	}
	heloDomain, err := smtpHelloDomain(baseURL, parsedFrom.Address)
	if err != nil {
		return nil, err
	}
	return &Sender{host: host, port: port, address: net.JoinHostPort(host, strconv.Itoa(port)), user: user, password: password, from: *parsedFrom, heloDomain: heloDomain}, nil
}

func smtpHelloDomain(baseURL, from string) (string, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Hostname() == "" {
		return "", errSMTPBaseURLHost
	}
	hostDomain := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if hostDomain == "localhost" || net.ParseIP(hostDomain) != nil {
		at := strings.LastIndex(from, "@")
		if at < 1 || at == len(from)-1 {
			return "", errSMTPFromDomainLocal
		}
		hostDomain = strings.TrimSuffix(strings.ToLower(from[at+1:]), ".")
	}
	return hostDomain, nil
}

func isLocalSMTPHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return host == "localhost" || host == "127.0.0.1" || host == "mailpit"
}

func (*Sender) Enabled() bool { return true }

func (s *Sender) SendLoginLink(ctx context.Context, recipient, link, language string) error {
	message, err := loginMessage(s.from, recipient, link, language)
	if err != nil {
		return err
	}
	return s.sendMessage(ctx, recipient, message)
}

func (s *Sender) SendCredentialCode(ctx context.Context, recipient, link, code string, purpose app.CredentialPurpose) error {
	title := "Активируйте аккаунт KudoRetro"
	intro := "Введите код, чтобы активировать аккаунт и задать пароль."
	switch purpose {
	case app.CredentialActivation:
	case app.CredentialRecovery:
		title = "Восстановление пароля KudoRetro"
		intro = "Введите код, чтобы задать новый пароль."
	case app.CredentialTransfer:
		title = "Подтверждение нового email KudoRetro"
		intro = "Введите код, чтобы подтвердить новый адрес."
	}
	body := intro + " Код действует 30 минут:\n\n" + code + "\n\n" + link + "\n\nЕсли вы не запрашивали это действие, проигнорируйте письмо."
	htmlBody := `<p>` + html.EscapeString(intro) + `</p><p><strong>` + html.EscapeString(code) + `</strong></p><p><a href="` + html.EscapeString(link) + `">Продолжить</a></p><p>Если вы не запрашивали это действие, проигнорируйте письмо.</p>`
	message, err := emailMessage(s.from, recipient, title, body, htmlBody)
	if err != nil {
		return err
	}
	return s.sendMessage(ctx, recipient, message)
}

func (s *Sender) EnqueueCredentialCode(ctx context.Context, _ domain.ID, recipient, link, code string, purpose app.CredentialPurpose) error {
	return s.SendCredentialCode(ctx, recipient, link, code, purpose)
}

func (s *Sender) SendEmailChangeConfirmation(ctx context.Context, recipient, link string) error {
	message, err := emailChangeConfirmationMessage(s.from, recipient, link)
	if err != nil {
		return err
	}
	return s.sendMessage(ctx, recipient, message)
}

func emailChangeConfirmationMessage(from mail.Address, recipient, link string) ([]byte, error) {
	return emailMessage(from, recipient, "Подтвердите новый email в KudoRetro",
		"Подтвердите новый email в KudoRetro, открыв ссылку в течение 24 часов:\n\n"+link+"\n\nЕсли вы не запрашивали смену email, проигнорируйте это письмо.",
		`<p>Подтвердите новый email в KudoRetro в течение 24 часов:</p><p><a href="`+html.EscapeString(link)+`">Подтвердить email</a></p><p>Если кнопка не работает, откройте ссылку:</p><p>`+html.EscapeString(link)+`</p><p>Если вы не запрашивали смену email, проигнорируйте это письмо.</p>`)
}

func (s *Sender) SendEmailChangedNotification(ctx context.Context, recipient, newEmail string) error {
	message, err := emailChangedNotificationMessage(s.from, recipient, newEmail)
	if err != nil {
		return err
	}
	return s.sendMessage(ctx, recipient, message)
}

func emailChangedNotificationMessage(from mail.Address, recipient, newEmail string) ([]byte, error) {
	body := "Email вашего профиля в KudoRetro изменён на " + newEmail + ". Если это были не вы, обратитесь к администратору команды."
	return emailMessage(from, recipient, "Email вашего профиля в KudoRetro изменён", body, `<p>`+html.EscapeString(body)+`</p>`)
}

func (s *Sender) sendMessage(ctx context.Context, recipient string, message []byte) error {
	dialer := net.Dialer{Timeout: 10 * time.Second}
	connection, err := dialer.DialContext(ctx, "tcp", s.address)
	if err != nil {
		return fmt.Errorf("connect to SMTP server: %w", err)
	}
	defer func() { _ = connection.Close() }()
	if operationErr := connection.SetDeadline(time.Now().Add(20 * time.Second)); operationErr != nil {
		return fmt.Errorf("set SMTP deadline: %w", operationErr)
	}
	if s.port == 465 {
		tlsConnection := tls.Client(connection, s.tlsConfig())
		if operationErr := tlsConnection.HandshakeContext(ctx); operationErr != nil {
			return fmt.Errorf("start implicit SMTP TLS: %w", operationErr)
		}
		connection = tlsConnection
	}
	client, err := netsmtp.NewClient(connection, s.host)
	if err != nil {
		return fmt.Errorf("create SMTP client: %w", err)
	}
	defer func() { _ = client.Close() }()
	if operationErr := client.Hello(s.heloDomain); operationErr != nil {
		return fmt.Errorf("introduce SMTP client as %s: %w", s.heloDomain, operationErr)
	}

	secured := s.port == 465
	if s.port == 587 {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errSMTPStartTLSRequired
		}
		if operationErr := client.StartTLS(s.tlsConfig()); operationErr != nil {
			return fmt.Errorf("start SMTP TLS: %w", operationErr)
		}
		secured = true
	}
	if s.user != "" {
		if !secured {
			return errSMTPAuthRequiresTLS
		}
		if operationErr := client.Auth(netsmtp.PlainAuth("", s.user, s.password, s.host)); operationErr != nil {
			return fmt.Errorf("authenticate with SMTP server: %w", operationErr)
		}
	}
	if operationErr := client.Mail(s.from.Address); operationErr != nil {
		return fmt.Errorf("set SMTP sender: %w", operationErr)
	}
	if shadowErr170 := client.Rcpt(recipient); shadowErr170 != nil {
		return fmt.Errorf("set SMTP recipient: %w", shadowErr170)
	}
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("start SMTP message: %w", err)
	}
	if _, err := writer.Write(message); err != nil {
		_ = writer.Close()
		return fmt.Errorf("write SMTP message: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("finish SMTP message: %w", err)
	}
	if err := client.Quit(); err != nil {
		return fmt.Errorf("close SMTP session: %w", err)
	}
	return nil
}

func (s *Sender) tlsConfig() *tls.Config {
	config := &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}
	if s.tlsRoots != nil {
		config.RootCAs = s.tlsRoots
	}
	return config
}

func loginMessage(from mail.Address, recipient, link, language string) ([]byte, error) {
	var subject, textBody, htmlBody string
	if strings.EqualFold(language, "ru") {
		subject = "Вход в KudoRetro"
		textBody = "Чтобы войти в KudoRetro, откройте ссылку в течение 15 минут:\n\n" + link + "\n\nЕсли вы не запрашивали вход, проигнорируйте это письмо."
		htmlBody = `<p>Чтобы войти в KudoRetro, откройте ссылку в течение 15 минут:</p><p><a href="` + html.EscapeString(link) + `">Войти в KudoRetro</a></p><p>Если кнопка не работает, откройте ссылку:</p><p>` + html.EscapeString(link) + `</p><p>Если вы не запрашивали вход, проигнорируйте это письмо.</p>`
	} else {
		subject = "Sign in to KudoRetro"
		textBody = "To sign in to KudoRetro, open this link within 15 minutes:\n\n" + link + "\n\nIf you did not request this link, you can ignore this email."
		htmlBody = `<p>To sign in to KudoRetro, open this link within 15 minutes:</p><p><a href="` + html.EscapeString(link) + `">Sign in to KudoRetro</a></p><p>If the button does not work, open this link:</p><p>` + html.EscapeString(link) + `</p><p>If you did not request this link, you can ignore this email.</p>`
	}
	return emailMessage(from, recipient, subject, textBody, htmlBody)
}

func emailMessage(from mail.Address, recipient, subject, textBody, htmlBody string) ([]byte, error) {
	boundary := "kudoretro-alternative-message"
	fromAt := strings.LastIndex(from.Address, "@")
	if fromAt < 1 || fromAt == len(from.Address)-1 {
		return nil, errSMTPFromDomain
	}
	messageID := "<" + rand.Text() + "@" + from.Address[fromAt+1:] + ">"
	var message strings.Builder
	if _, err := fmt.Fprintf(&message, "From: %s\r\nTo: %s\r\nDate: %s\r\nMessage-ID: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=%q\r\n\r\n",
		from.String(), recipient, time.Now().UTC().Format(time.RFC1123Z), messageID, mime.QEncoding.Encode("UTF-8", subject), boundary); err != nil {
		return nil, fmt.Errorf("write email headers: %w", err)
	}
	multipartWriter := multipart.NewWriter(&message)
	if err := multipartWriter.SetBoundary(boundary); err != nil {
		return nil, fmt.Errorf("set email MIME boundary: %w", err)
	}
	for _, part := range []struct{ contentType, content string }{
		{"text/plain; charset=UTF-8", textBody},
		{"text/html; charset=UTF-8", htmlBody},
	} {
		header := make(map[string][]string)
		header["Content-Type"] = []string{part.contentType}
		header["Content-Transfer-Encoding"] = []string{"base64"}
		partWriter, err := multipartWriter.CreatePart(header)
		if err != nil {
			return nil, fmt.Errorf("create email MIME part: %w", err)
		}
		if _, err := partWriter.Write([]byte(base64.StdEncoding.EncodeToString([]byte(part.content)))); err != nil {
			return nil, fmt.Errorf("write email MIME part: %w", err)
		}
	}
	if err := multipartWriter.Close(); err != nil {
		return nil, fmt.Errorf("finish email MIME message: %w", err)
	}
	return []byte(message.String()), nil
}
