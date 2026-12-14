package web

import (
	"crypto/hmac"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"uuid"

	"github.com/fpawel/kudoretro/internal/domain"
)

const (
	formErrorMessage       = "Проверьте данные формы и попробуйте ещё раз."
	maxRetroTitleRunes     = 160
	maxCardTextRunes       = 2000
	maxKudosTextRunes      = 500
	maxActionItemRunes     = 500
	maxGroupTitleRunes     = 100
	maxMemberNameRunes     = 100
	maxEmailRunes          = 320
	maxCredentialCodeRunes = 128
	maxEmailTokenRunes     = 512
	maxRosterFormRunes     = 10000
	maxFormRequestBodySize = 25 << 20
)

func validDomainID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.String() == value
}

func formTextLimit(name string) int {
	switch name {
	case "retro-title":
		return maxRetroTitleRunes
	case "card":
		return maxCardTextRunes
	case "kudos":
		return maxKudosTextRunes
	case "action-item":
		return maxActionItemRunes
	case "group-title":
		return maxGroupTitleRunes
	case "member-name":
		return maxMemberNameRunes
	default:
		return 0
	}
}

func formValue(r *http.Request, name string) string {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return r.URL.Query().Get(name)
	}
	if r.PostForm == nil {
		if err := r.ParseForm(); err != nil {
			return ""
		}
	}
	if values := r.PostForm[name]; len(values) > 0 {
		return values[0]
	}
	return ""
}

func exactPostFormValue(r *http.Request, name string) (value string, present, valid bool) {
	if r.PostForm == nil {
		if err := r.ParseForm(); err != nil {
			return "", false, false
		}
	}
	values, exists := r.PostForm[name]
	if !exists {
		return "", false, true
	}
	if len(values) != 1 {
		return "", true, false
	}
	return values[0], true, true
}

func validFormCSRF(r *http.Request, expected string) bool {
	value, present, valid := exactPostFormValue(r, "csrf")
	return valid && present && hmac.Equal([]byte(expected), []byte(value))
}

func rejectRepeatedFormFields(w http.ResponseWriter, r *http.Request) bool {
	if r.PostForm == nil {
		if err := r.ParseForm(); err != nil {
			writeFormError(w, formErrorMessage)
			return false
		}
	}
	for name, values := range r.PostForm {
		if name == "completed" {
			if _, valid := checkboxBoolValue(values); !valid {
				writeFormError(w, formErrorMessage)
				return false
			}
			continue
		}
		if len(values) > 1 {
			writeFormError(w, formErrorMessage)
			return false
		}
	}
	if r.MultipartForm != nil {
		for _, files := range r.MultipartForm.File {
			if len(files) > 1 {
				writeFormError(w, formErrorMessage)
				return false
			}
		}
	}
	return true
}

func validateFormSubmissions(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			next.ServeHTTP(w, r)
			return
		}
		if contentType := r.Header.Get("Content-Type"); r.ContentLength > 0 && !strings.HasPrefix(contentType, "application/x-www-form-urlencoded") {
			writeFormError(w, formErrorMessage)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxFormRequestBodySize)
		if !rejectRepeatedFormFields(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeFormError(w http.ResponseWriter, message string) {
	http.Error(w, message, http.StatusBadRequest)
}

func writeNotFound(w http.ResponseWriter, message string) {
	if strings.TrimSpace(message) == "" {
		message = "Не найдено. Обновите страницу и попробуйте ещё раз."
	}
	http.Error(w, message, http.StatusNotFound)
}

func requireFormValue(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	value, present, valid := exactPostFormValue(r, name)
	if !valid || !present {
		writeFormError(w, formErrorMessage)
		return "", false
	}
	return value, true
}

func optionalFormValue(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	value, present, valid := exactPostFormValue(r, name)
	if !valid {
		writeFormError(w, formErrorMessage)
		return "", false
	}
	if !present {
		return "", true
	}
	return value, true
}

func requireFormText(w http.ResponseWriter, r *http.Request, name string, maxRunes int) (string, bool) {
	value, valid := requireFormValue(w, r, name)
	if !valid {
		return "", false
	}
	value = strings.TrimSpace(value)
	if value == "" || !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxRunes {
		writeFormError(w, formErrorMessage)
		return "", false
	}
	return value, true
}

func requireFormTextAllowEmpty(w http.ResponseWriter, r *http.Request, name string, maxRunes int) (string, bool) {
	value, valid := requireFormValue(w, r, name)
	if !valid {
		return "", false
	}
	value = strings.TrimSpace(value)
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxRunes {
		writeFormError(w, formErrorMessage)
		return "", false
	}
	return value, true
}

func optionalFormText(w http.ResponseWriter, r *http.Request, name string, maxRunes int) (string, bool) {
	value, valid := optionalFormValue(w, r, name)
	if !valid {
		return "", false
	}
	value = strings.TrimSpace(value)
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxRunes {
		writeFormError(w, formErrorMessage)
		return "", false
	}
	return value, true
}

func requireFormID(w http.ResponseWriter, r *http.Request, name string) (domain.ID, bool) {
	value, valid := requireFormValue(w, r, name)
	if !valid || !validDomainID(value) {
		if valid {
			writeFormError(w, formErrorMessage)
		}
		return "", false
	}
	return domain.ID(value), true
}

func requireOptionalFormID(w http.ResponseWriter, r *http.Request, name string) (domain.ID, bool) {
	value, valid := optionalFormValue(w, r, name)
	if !valid {
		return "", false
	}
	if value == "" {
		return "", true
	}
	if !validDomainID(value) {
		writeFormError(w, formErrorMessage)
		return "", false
	}
	return domain.ID(value), true
}

func requireFormEnum(w http.ResponseWriter, r *http.Request, name string, allowed ...string) (string, bool) {
	value, valid := requireFormValue(w, r, name)
	if !valid {
		return "", false
	}
	return validateFormEnum(w, value, allowed...)
}

func validFormEnum(value string, allowed ...string) bool {
	for _, option := range allowed {
		if value == option {
			return true
		}
	}
	return false
}

func optionalFormEnum(w http.ResponseWriter, r *http.Request, name string, allowed ...string) (string, bool) {
	value, valid := optionalFormValue(w, r, name)
	if !valid || value == "" {
		return value, valid
	}
	return validateFormEnum(w, value, allowed...)
}

func validateFormEnum(w http.ResponseWriter, value string, allowed ...string) (string, bool) {
	for _, option := range allowed {
		if value == option {
			return value, true
		}
	}
	writeFormError(w, formErrorMessage)
	return "", false
}

func requireFormBool(w http.ResponseWriter, r *http.Request, name string) (result, valid bool) {
	value, valid := requireFormEnum(w, r, name, "true", "false")
	if !valid {
		return false, false
	}
	return value == "true", true
}

func optionalFormBool(w http.ResponseWriter, r *http.Request, name string) (result, valid bool) {
	value, valid := optionalFormValue(w, r, name)
	if !valid || value == "" {
		return false, valid
	}
	if value != "true" && value != "false" {
		writeFormError(w, formErrorMessage)
		return false, false
	}
	return value == "true", true
}

func checkboxBoolValue(values []string) (result, valid bool) {
	falseCount, trueCount := 0, 0
	for _, value := range values {
		switch value {
		case "false":
			falseCount++
		case "true":
			trueCount++
		default:
			return false, false
		}
	}
	if len(values) == 0 || falseCount > 1 || trueCount > 1 {
		return false, false
	}
	return trueCount == 1, true
}

func requireCheckboxBool(w http.ResponseWriter, r *http.Request, name string) (result, valid bool) {
	if r.PostForm == nil {
		if err := r.ParseForm(); err != nil {
			writeFormError(w, formErrorMessage)
			return false, false
		}
	}
	values, exists := r.PostForm[name]
	if !exists {
		writeFormError(w, formErrorMessage)
		return false, false
	}
	value, valid := checkboxBoolValue(values)
	if !valid {
		writeFormError(w, formErrorMessage)
		return false, false
	}
	return value, true
}

func requirePathID(w http.ResponseWriter, r *http.Request, name string) (domain.ID, bool) {
	value := r.PathValue(name)
	if !validDomainID(value) {
		if r.Method == http.MethodPost {
			writeFormError(w, formErrorMessage)
		} else {
			writeNotFound(w, "Не найдено.")
		}
		return "", false
	}
	return domain.ID(value), true
}

func parseFormInt(w http.ResponseWriter, r *http.Request, name string) (int, bool) {
	value, valid := requireFormValue(w, r, name)
	if !valid {
		return 0, false
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		writeFormError(w, formErrorMessage)
		return 0, false
	}
	return parsed, true
}
