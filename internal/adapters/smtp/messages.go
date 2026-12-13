package smtp

import (
	"html"
	"net/mail"
	"strings"

	"github.com/fpawel/kudoretro/internal/app"
)

func credentialCodeMessage(from mail.Address, recipient, link, code string, purpose app.CredentialPurpose) ([]byte, error) {
	title := "Активируйте аккаунт KudoRetro"
	intro := "Введите код, чтобы активировать аккаунт и задать пароль."
	if purpose == app.CredentialRecovery {
		title = "Восстановление пароля KudoRetro"
		intro = "Введите код, чтобы задать новый пароль."
	}
	body := intro + " Код действует 24 часа:\n\n" + code + "\n\n" + link + "\n\nЕсли вы не запрашивали это действие, проигнорируйте письмо."
	htmlBody := `<p>` + html.EscapeString(intro) + `</p><p><strong>` + html.EscapeString(code) + `</strong></p><p><a href="` + html.EscapeString(link) + `">Продолжить</a></p><p>Если вы не запрашивали это действие, проигнорируйте письмо.</p>`
	return emailMessage(from, recipient, title, body, htmlBody)
}

func emailChangeMessage(from mail.Address, recipient, link string) ([]byte, error) {
	title := "Подтвердите новый email KudoRetro"
	intro := "Чтобы сменить email, перейдите по ссылке. Она действует один час и может быть использована один раз."
	body := intro + "\n\n" + link + "\n\nЕсли вы не запрашивали смену адреса, проигнорируйте письмо."
	htmlBody := `<p>` + html.EscapeString(intro) + `</p><p><a href="` + html.EscapeString(link) + `">Подтвердить новый email</a></p><p>Если вы не запрашивали смену адреса, проигнорируйте письмо.</p>`
	return emailMessage(from, recipient, title, body, htmlBody)
}

func emailChangedNoticeMessage(from mail.Address, recipient, newEmail string) ([]byte, error) {
	masked := maskEmail(newEmail)
	title := "Email аккаунта KudoRetro изменён"
	body := "Email вашего аккаунта KudoRetro изменён на " + masked + ". Если это были не вы, обратитесь к администратору сервиса."
	htmlBody := `<p>Email вашего аккаунта KudoRetro изменён на <strong>` + html.EscapeString(masked) + `</strong>.</p><p>Если это были не вы, обратитесь к администратору сервиса.</p>`
	return emailMessage(from, recipient, title, body, htmlBody)
}

func maskEmail(email string) string {
	local, domain, ok := strings.Cut(email, "@")
	if !ok {
		return "***"
	}
	if len(local) > 1 {
		local = local[:1] + "***"
	} else {
		local = "*"
	}
	return local + "@" + domain
}
