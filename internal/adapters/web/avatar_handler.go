package web

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/fpawel/kudoretro/internal/app"
	"github.com/fpawel/kudoretro/internal/domain"
)

const maxAvatarRequestBytes = 25 << 20

func (h *Handler) uploadAvatar(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAvatarRequestBytes)
	parseErr := r.ParseMultipartForm(maxAvatarRequestBytes) //nolint:gosec // MaxBytesReader выше ограничивает всё тело запроса.
	sess, member, ok := h.authorizeProfile(w, r)
	if !ok {
		return
	}
	if parseErr != nil {
		message := text(pageLanguage(r), "error.avatar_unreadable")
		var maxBytesErr *http.MaxBytesError
		if errors.As(parseErr, &maxBytesErr) {
			message = text(pageLanguage(r), "error.image_dimensions")
		}
		h.renderAvatarError(w, r, &sess, &member, message)
		return
	}
	if !rejectRepeatedFormFields(w, r) {
		return
	}
	if !validFormCSRF(r, sess.CSRF) {
		http.Error(w, text(pageLanguage(r), "error.forbidden"), http.StatusForbidden)
		return
	}
	crop, err := parseAvatarCrop(r)
	if err != nil {
		h.renderAvatarError(w, r, &sess, &member, avatarErrorMessage(err, pageLanguage(r)))
		return
	}
	file, _, err := r.FormFile("avatar")
	if err != nil {
		h.renderAvatarError(w, r, &sess, &member, text(pageLanguage(r), "error.avatar_unreadable"))
		return
	}
	defer func() { _ = file.Close() }()
	if err := h.avatars.Upload(r.Context(), sess.TeamID, sess.MemberID, file, crop); err != nil {
		message := avatarErrorMessage(err, pageLanguage(r))
		if message != "" {
			h.renderAvatarError(w, r, &sess, &member, message)
			return
		}
		if errors.Is(err, app.ErrNotFound) {
			writeNotFound(w, r)
			return
		}
		internalError(w, r, "Failed to save member avatar", err)
		return
	}
	http.Redirect(w, r, "/profile?message=avatar-updated", http.StatusSeeOther)
}

func (h *Handler) renderAvatarError(w http.ResponseWriter, r *http.Request, sess *session, member *app.Member, message string) {
	data := profilePageData{TeamName: sess.TeamName, Member: *member, CSRF: sess.CSRF, AvatarError: message, Messages: []profileNotice{{Text: message, IsError: true}}}
	h.renderStatusWithSession(r.Context(), w, "profile.html", data, http.StatusBadRequest, sess)
}

func avatarErrorMessage(err error, locale string) string {
	switch {
	case errors.Is(err, app.ErrAvatarUnsupportedFormat):
		return text(locale, "error.image_format")
	case errors.Is(err, app.ErrAvatarTooLarge):
		return text(locale, "error.image_dimensions")
	case errors.Is(err, app.ErrAvatarUnreadable):
		return text(locale, "error.avatar_unreadable")
	case errors.Is(err, app.ErrAvatarCropInvalid):
		return text(locale, "common.crop_failed")
	default:
		return ""
	}
}

func parseAvatarCrop(r *http.Request) (app.AvatarCrop, error) {
	values := []string{formValue(r, "crop_x"), formValue(r, "crop_y"), formValue(r, "crop_size")}
	present := 0
	for _, value := range values {
		if value != "" {
			present++
		}
	}
	if present == 0 {
		return app.AvatarCrop{}, nil
	}
	if present != len(values) {
		return app.AvatarCrop{}, app.ErrAvatarCropInvalid
	}
	x, xErr := strconv.ParseFloat(values[0], 64)
	y, yErr := strconv.ParseFloat(values[1], 64)
	size, sizeErr := strconv.ParseFloat(values[2], 64)
	if xErr != nil || yErr != nil || sizeErr != nil {
		return app.AvatarCrop{}, app.ErrAvatarCropInvalid
	}
	return app.AvatarCrop{X: x, Y: y, Size: size, Set: true}, nil
}

func (h *Handler) deleteOwnAvatar(w http.ResponseWriter, r *http.Request) {
	sess, _, ok := h.authorizeProfilePost(w, r)
	if !ok {
		return
	}
	if err := h.avatars.Delete(r.Context(), sess.TeamID, sess.MemberID); err != nil {
		internalError(w, r, "Failed to delete member avatar", err)
		return
	}
	redirectAfterHTMX(w, r, "/profile?message=avatar-deleted")
}

func (h *Handler) avatarImage(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if !strings.HasSuffix(file, ".jpg") {
		writeNotFound(w, r)
		return
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		writeNotFound(w, r)
		return
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() {
		writeNotFound(w, r)
		return
	}
	if h.validateAccountSession(r.Context(), &sess) != nil || sess.MemberID == "" {
		writeNotFound(w, r)
		return
	}
	avatar, err := h.avatars.Get(r.Context(), sess.TeamID, domain.ID(strings.TrimSuffix(file, ".jpg")))
	if err != nil {
		writeNotFound(w, r)
		return
	}
	version, err := strconv.ParseInt(r.URL.Query().Get("v"), 10, 64)
	if err != nil || version != avatar.UpdatedAt.Unix() {
		writeNotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := w.Write(avatar.Image); err != nil {
		slog.WarnContext(r.Context(), "Failed to write avatar response", "reason", err)
	}
}

func avatarMessage(r *http.Request) string {
	switch strings.TrimSpace(r.URL.Query().Get("message")) {
	case "avatar-updated":
		return text(pageLanguage(r), "status.photo_updated")
	case "avatar-deleted":
		return text(pageLanguage(r), "common.photo_deleted")
	default:
		return ""
	}
}
