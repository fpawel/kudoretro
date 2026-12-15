package smtp

import (
	"fmt"
	"html"
	"net/mail"
	"strings"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/i18n"
)

func credentialCodeMessage(from mail.Address, recipient, link, code string, purpose app.CredentialPurpose, language string) ([]byte, error) {
	titleKey, introKey := "email.activation.subject", "email.activation.intro"
	if purpose == app.CredentialRecovery {
		titleKey, introKey = "email.recovery.subject", "email.recovery.intro"
	}
	intro := i18n.Text(language, introKey)
	expiry := i18n.Text(language, "email.credential.expiry")
	ignore := i18n.Text(language, "email.credential.ignore")
	continueText := i18n.Text(language, "email.continue")
	body := intro + " " + expiry + "\n\n" + code + "\n\n" + link + "\n\n" + ignore
	htmlBody := `<p>` + html.EscapeString(intro) + `</p><p>` + html.EscapeString(expiry) + `</p><p><strong>` + html.EscapeString(code) + `</strong></p><p><a href="` + html.EscapeString(link) + `">` + html.EscapeString(continueText) + `</a></p><p>` + html.EscapeString(ignore) + `</p>`
	return emailMessage(from, recipient, i18n.Text(language, titleKey), body, htmlBody)
}

func emailChangeMessage(from mail.Address, recipient, link, language string) ([]byte, error) {
	intro := i18n.Text(language, "email.change.intro")
	ignore := i18n.Text(language, "email.change.ignore")
	confirm := i18n.Text(language, "email.change.confirm")
	body := intro + "\n\n" + link + "\n\n" + ignore
	htmlBody := `<p>` + html.EscapeString(intro) + `</p><p><a href="` + html.EscapeString(link) + `">` + html.EscapeString(confirm) + `</a></p><p>` + html.EscapeString(ignore) + `</p>`
	return emailMessage(from, recipient, i18n.Text(language, "email.change.subject"), body, htmlBody)
}

func emailChangedNoticeMessage(from mail.Address, recipient, newEmail, language string) ([]byte, error) {
	masked := maskEmail(newEmail)
	body := fmt.Sprintf(i18n.Text(language, "email.changed.body"), masked)
	htmlBody := `<p>` + html.EscapeString(i18n.Text(language, "email.changed.html_before")) + ` <strong>` + html.EscapeString(masked) + `</strong>.</p><p>` + html.EscapeString(i18n.Text(language, "email.changed.html_after")) + `</p>`
	return emailMessage(from, recipient, i18n.Text(language, "email.changed.subject"), body, htmlBody)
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
