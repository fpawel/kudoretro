package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/fpawel/kudoretro/internal/domain"
	"github.com/fpawel/kudoretro/internal/i18n"
)

type language string

const (
	languageRussian language = "ru"
	languageEnglish language = "en"
)

type requestLanguageContextKey struct{}

func (h *Handler) withRequestLanguage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		locale := ""
		if cookie, err := r.Cookie(languageCookieName); err == nil && validLanguage(cookie.Value) {
			locale = cookie.Value
		}
		if locale == "" {
			if cookie, err := r.Cookie(sessionCookieName); err == nil {
				if sess, verifyErr := h.verifySession(cookie.Value); verifyErr == nil && validLanguage(sess.Language) {
					locale = sess.Language
				}
			}
		}
		if locale == "" {
			locale = languageFromAcceptLanguage(r.Header.Get("Accept-Language"))
		}
		ctx := context.WithValue(r.Context(), requestLanguageContextKey{}, locale)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func requestLanguage(r *http.Request) string {
	return requestLanguageFromContext(r.Context())
}

func requestLanguageFromContext(ctx context.Context) string {
	locale, ok := ctx.Value(requestLanguageContextKey{}).(string)
	if ok && validLanguage(locale) {
		return locale
	}
	return string(languageRussian)
}

func validLanguage(value string) bool {
	return value == string(languageRussian) || value == string(languageEnglish)
}

func languageFromAcceptLanguage(header string) string {
	for _, item := range strings.Split(strings.ToLower(header), ",") {
		languageTag := strings.TrimSpace(strings.SplitN(item, ";", 2)[0])
		if strings.HasPrefix(languageTag, "en") {
			return string(languageEnglish)
		}
		if strings.HasPrefix(languageTag, "ru") {
			return string(languageRussian)
		}
	}
	return string(languageRussian)
}

func text(locale, key string) string { return i18n.Text(locale, key) }

func languagePlural(locale, key string, count int) string {
	return i18n.Plural(locale, key, count)
}

func columnTitle(locale string, column domain.RetroColumn) string {
	if column.TitleKey == "" {
		return column.Title
	}
	return text(locale, column.TitleKey)
}
