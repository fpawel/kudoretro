package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/fpawel/kudoretro/internal/app"
)

func formRequest(values url.Values) *http.Request {
	request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request
}

func TestMemberNameFormRuneLimit(t *testing.T) {
	t.Parallel()
	limit := formTextLimit("member-name")
	assert.Equal(t, app.MaxMemberNameRunes, limit)
	name := strings.Repeat("Я", app.MaxMemberNameRunes)
	recorder := httptest.NewRecorder()
	value, valid := requireFormTextAllowEmpty(recorder, formRequest(url.Values{"display_name": {name}}), "display_name", limit)
	assert.True(t, valid)
	assert.Equal(t, name, value)

	recorder = httptest.NewRecorder()
	_, valid = requireFormTextAllowEmpty(recorder, formRequest(url.Values{"display_name": {name + "Я"}}), "display_name", limit)
	assert.False(t, valid)
	assert.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestFormValidationHelpers(t *testing.T) {
	t.Parallel()
	assert.True(t, validDomainID("123e4567-e89b-12d3-a456-426614174000"))
	assert.False(t, validDomainID("not-an-id"))
	assert.Equal(t, 2000, formTextLimit("card"))
	assert.Equal(t, 500, formTextLimit("kudos"))
	assert.Equal(t, 500, formTextLimit("action-item"))
	assert.Equal(t, app.MaxMemberNameRunes, formTextLimit("member-name"))
	assert.True(t, validFormEnum("open", "open", "done"))
	assert.False(t, validFormEnum("unknown", "open", "done"))
	assert.Equal(t, "from-query", formValue(httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/?value=from-query", http.NoBody), "value"))
	assert.Empty(t, formValue(formRequest(url.Values{"value": {"from-query"}}), "missing"), "POST fields must not fall back to URL query values")

	t.Run("exact post value reports missing, repeated, and single values", func(t *testing.T) {
		t.Parallel()
		value, present, valid := exactPostFormValue(formRequest(url.Values{}), "value")
		assert.Empty(t, value)
		assert.False(t, present)
		assert.True(t, valid)

		value, present, valid = exactPostFormValue(formRequest(url.Values{"value": {"one"}}), "value")
		assert.Equal(t, "one", value)
		assert.True(t, present)
		assert.True(t, valid)

		_, present, valid = exactPostFormValue(formRequest(url.Values{"value": {"one", "two"}}), "value")
		assert.True(t, present)
		assert.False(t, valid)
	})

	t.Run("required and optional values reject repeats", func(t *testing.T) {
		t.Parallel()
		request := formRequest(url.Values{"value": {"first", "second"}})
		recorder := httptest.NewRecorder()
		_, valid := requireFormValue(recorder, request, "value")
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)

		recorder = httptest.NewRecorder()
		_, valid = optionalFormValue(recorder, request, "value")
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)

		recorder = httptest.NewRecorder()
		value, valid := optionalFormText(recorder, formRequest(url.Values{}), "missing", 10)
		assert.True(t, valid)
		assert.Empty(t, value)
	})

	t.Run("text trims and enforces rune limits", func(t *testing.T) {
		t.Parallel()
		recorder := httptest.NewRecorder()
		value, valid := requireFormText(recorder, formRequest(url.Values{"value": {"  текст  "}}), "value", 5)
		assert.True(t, valid)
		assert.Equal(t, "текст", value)

		recorder = httptest.NewRecorder()
		_, valid = requireFormText(recorder, formRequest(url.Values{"value": {"  "}}), "value", 5)
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)

		recorder = httptest.NewRecorder()
		value, valid = requireFormTextAllowEmpty(recorder, formRequest(url.Values{"value": {"  "}}), "value", 5)
		assert.True(t, valid)
		assert.Empty(t, value)

		recorder = httptest.NewRecorder()
		_, valid = requireFormTextAllowEmpty(recorder, formRequest(url.Values{}), "value", 5)
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)

		recorder = httptest.NewRecorder()
		_, valid = optionalFormText(recorder, formRequest(url.Values{"value": {"слишком длинно"}}), "value", 3)
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)
	})

	t.Run("IDs and enums validate", func(t *testing.T) {
		t.Parallel()
		const id = "123e4567-e89b-12d3-a456-426614174000"
		recorder := httptest.NewRecorder()
		parsed, valid := requireFormID(recorder, formRequest(url.Values{"id": {id}}), "id")
		assert.True(t, valid)
		assert.Equal(t, id, string(parsed))

		recorder = httptest.NewRecorder()
		parsed, valid = requireOptionalFormID(recorder, formRequest(url.Values{}), "id")
		assert.True(t, valid)
		assert.Empty(t, parsed)

		recorder = httptest.NewRecorder()
		_, valid = requireOptionalFormID(recorder, formRequest(url.Values{"id": {"bad"}}), "id")
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)

		recorder = httptest.NewRecorder()
		_, valid = requireFormID(recorder, formRequest(url.Values{"id": {"not-an-id"}}), "id")
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)

		recorder = httptest.NewRecorder()
		value, valid := requireFormEnum(recorder, formRequest(url.Values{"phase": {"voting"}}), "phase", "collect", "voting")
		assert.True(t, valid)
		assert.Equal(t, "voting", value)

		recorder = httptest.NewRecorder()
		_, valid = optionalFormEnum(recorder, formRequest(url.Values{"status": {"invalid"}}), "status", "open", "done")
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)
	})

	t.Run("bools and explicit checkbox pair validate", func(t *testing.T) {
		t.Parallel()
		for _, test := range []struct {
			values []string
			want   bool
			valid  bool
		}{
			{[]string{"true"}, true, true},
			{[]string{"false"}, false, true},
			{[]string{"false", "true"}, true, true},
			{[]string{"true", "false"}, true, true},
			{[]string{"false", "false"}, false, false},
			{[]string{"true", "true"}, false, false},
			{[]string{"yes"}, false, false},
			{nil, false, false},
		} {
			got, valid := checkboxBoolValue(test.values)
			assert.Equal(t, test.valid, valid, "%v", test.values)
			if valid {
				assert.Equal(t, test.want, got, "%v", test.values)
			}
		}

		recorder := httptest.NewRecorder()
		got, valid := requireFormBool(recorder, formRequest(url.Values{"enabled": {"false"}}), "enabled")
		assert.True(t, valid)
		assert.False(t, got)

		recorder = httptest.NewRecorder()
		_, valid = requireFormBool(recorder, formRequest(url.Values{"enabled": {"maybe"}}), "enabled")
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)

		recorder = httptest.NewRecorder()
		got, valid = optionalFormBool(recorder, formRequest(url.Values{}), "enabled")
		assert.True(t, valid)
		assert.False(t, got)

		recorder = httptest.NewRecorder()
		got, valid = requireCheckboxBool(recorder, formRequest(url.Values{"completed": {"false", "true"}}), "completed")
		assert.True(t, valid)
		assert.True(t, got)

		recorder = httptest.NewRecorder()
		_, valid = requireCheckboxBool(recorder, formRequest(url.Values{"completed": {"false", "false"}}), "completed")
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)
	})

	t.Run("integer and repeated-field validation", func(t *testing.T) {
		t.Parallel()
		recorder := httptest.NewRecorder()
		value, valid := parseFormInt(recorder, formRequest(url.Values{"count": {"3"}}), "count")
		assert.True(t, valid)
		assert.Equal(t, 3, value)

		recorder = httptest.NewRecorder()
		_, valid = parseFormInt(recorder, formRequest(url.Values{"count": {"three"}}), "count")
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)

		recorder = httptest.NewRecorder()
		valid = rejectRepeatedFormFields(recorder, formRequest(url.Values{"csrf": {"a", "b"}}))
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)

		recorder = httptest.NewRecorder()
		valid = rejectRepeatedFormFields(recorder, formRequest(url.Values{"completed": {"false", "true"}}))
		assert.True(t, valid)
		assert.True(t, validFormCSRF(formRequest(url.Values{"csrf": {"token"}}), "token"))
		assert.False(t, validFormCSRF(formRequest(url.Values{"csrf": {"one", "two"}}), "token"))

		recorder = httptest.NewRecorder()
		enum, valid := requireFormEnum(recorder, formRequest(url.Values{"phase": {"not-a-phase"}}), "phase", "collect", "voting")
		assert.False(t, valid)
		assert.Empty(t, enum)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)
	})

	t.Run("form middleware rejects duplicates and accepts checkbox pairs", func(t *testing.T) {
		t.Parallel()
		next := validateFormSubmissions(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		recorder := httptest.NewRecorder()
		next.ServeHTTP(recorder, formRequest(url.Values{"name": {"one", "two"}}))
		assert.Equal(t, http.StatusBadRequest, recorder.Code)
		assert.NotEmpty(t, recorder.Body.String())

		recorder = httptest.NewRecorder()
		next.ServeHTTP(recorder, formRequest(url.Values{"completed": {"false", "true"}}))
		assert.Equal(t, http.StatusNoContent, recorder.Code)

		recorder = httptest.NewRecorder()
		next.ServeHTTP(recorder, formRequest(url.Values{"confluence_mentions_enabled": {"false", "true"}}))
		assert.Equal(t, http.StatusNoContent, recorder.Code)
	})

	t.Run("path ID distinguishes invalid POST from missing resource", func(t *testing.T) {
		t.Parallel()
		request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", http.NoBody)
		request.SetPathValue("id", "bad")
		recorder := httptest.NewRecorder()
		_, valid := requirePathID(recorder, request)
		assert.False(t, valid)
		assert.Equal(t, http.StatusBadRequest, recorder.Code)
		assert.NotEmpty(t, strings.TrimSpace(recorder.Body.String()))
	})
}
