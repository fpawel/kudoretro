package web

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/fpawel/kudoretro/internal/i18n"
)

func logResponseWriteError(ctx context.Context, err error) {
	slog.WarnContext(ctx, "Failed to write localized response", "reason", err)
}

type language string

const (
	languageRussian language = "ru"
	languageEnglish language = "en"
)

type requestLanguageContextKey struct{}

func withRequestLanguage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		locale := requestLanguage(r)
		*r = *r.WithContext(context.WithValue(r.Context(), requestLanguageContextKey{}, locale))
		localizedWriter := &languageResponseWriter{ResponseWriter: w, language: locale}
		next.ServeHTTP(localizedWriter, r)
		localizedWriter.language = requestLanguageFromContext(r.Context())
		if err := localizedWriter.finish(); err != nil {
			logResponseWriteError(r.Context(), err)
		}
	})
}

type languageResponseWriter struct {
	http.ResponseWriter
	language string
	status   int
	body     bytes.Buffer
	capture  bool
	writeErr error
}

func (w *languageResponseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.capture = status >= http.StatusBadRequest
	if !w.capture {
		w.ResponseWriter.WriteHeader(status)
	}
}

//nolint:wrapcheck // net/http expects ResponseWriter write errors to be returned unchanged.
func (w *languageResponseWriter) Write(value []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.capture {
		written, err := w.body.Write(value)
		if err != nil {
			return written, fmt.Errorf("capture error response: %w", err)
		}
		return written, nil
	}
	return w.ResponseWriter.Write(value)
}

func (w *languageResponseWriter) Flush() {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.capture {
		if err := w.flushCaptured(); err != nil {
			w.writeErr = err
		}
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *languageResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *languageResponseWriter) finish() error {
	if w.writeErr != nil {
		return w.writeErr
	}
	if w.capture {
		return w.flushCaptured()
	}
	return nil
}

func (w *languageResponseWriter) flushCaptured() error {
	if w.status == 0 {
		w.status = http.StatusInternalServerError
	}
	message := strings.TrimSpace(w.body.String())
	if message == "" {
		switch w.status {
		case http.StatusBadRequest:
			message = text(w.language, "error.form")
		case http.StatusForbidden:
			message = text(w.language, "error.forbidden")
		case http.StatusNotFound:
			message = text(w.language, "error.not_found")
		default:
			message = text(w.language, "error.internal")
		}
	}
	for _, entry := range i18n.Catalog {
		if w.language == string(languageEnglish) && entry.Russian == message {
			message = entry.English
			break
		}
		if w.language == string(languageRussian) && entry.English == message {
			message = entry.Russian
			break
		}
	}
	w.ResponseWriter.WriteHeader(w.status)
	if _, err := w.ResponseWriter.Write(append([]byte(message), '\n')); err != nil {
		return fmt.Errorf("write localized error response: %w", err)
	}
	w.body.Reset()
	w.capture = false
	return nil
}

func requestLanguage(r *http.Request) string {
	if cookie, err := r.Cookie(languageCookieName); err == nil {
		if cookie.Value == string(languageRussian) || cookie.Value == string(languageEnglish) {
			return cookie.Value
		}
	}
	if locale, ok := r.Context().Value(requestLanguageContextKey{}).(string); ok && (locale == string(languageRussian) || locale == string(languageEnglish)) {
		return locale
	}
	if strings.TrimSpace(r.Header.Get("Accept-Language")) == "" {
		return string(languageRussian)
	}
	return languageFromAcceptLanguage(r.Header.Get("Accept-Language"))
}

func requestLanguageFromContext(ctx context.Context) string {
	locale, ok := ctx.Value(requestLanguageContextKey{}).(string)
	if !ok {
		return string(languageRussian)
	}
	if locale != string(languageEnglish) {
		return string(languageRussian)
	}
	return locale
}

func text(language, key string) string { return i18n.Text(language, key) }
func languagePlural(language, key string, count int) string {
	return i18n.Plural(language, key, count)
}
func localizeTemplateSource(source, language string) string {
	return i18n.TranslateTemplate(source, language)
}
func translatePhrase(language, value string) string { return i18n.TranslatePhrase(language, value) }
