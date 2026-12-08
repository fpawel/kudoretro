package web

import (
	"crypto/hmac"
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
		message := "Не удалось прочитать изображение"
		var maxBytesErr *http.MaxBytesError
		if errors.As(parseErr, &maxBytesErr) {
			message = "Файл слишком большой"
		}
		h.renderAvatarError(w, r, &sess, &member, message)
		return
	}
	if !hmac.Equal([]byte(sess.CSRF), []byte(r.FormValue("csrf"))) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	crop, err := parseAvatarCrop(r)
	if err != nil {
		h.renderAvatarError(w, r, &sess, &member, avatarErrorMessage(err))
		return
	}
	file, _, err := r.FormFile("avatar")
	if err != nil {
		h.renderAvatarError(w, r, &sess, &member, "Не удалось прочитать изображение")
		return
	}
	defer func() { _ = file.Close() }()
	if err := h.avatars.Upload(r.Context(), sess.TeamID, sess.MemberID, file, crop); err != nil {
		message := avatarErrorMessage(err)
		if message != "" {
			h.renderAvatarError(w, r, &sess, &member, message)
			return
		}
		if errors.Is(err, app.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		internalError(w, r, "Failed to save member avatar", err)
		return
	}
	http.Redirect(w, r, "/profile?message=avatar-updated", http.StatusSeeOther)
}

func (h *Handler) renderAvatarError(w http.ResponseWriter, r *http.Request, sess *session, member *app.Member, message string) {
	data, err := h.profileDraftData(r, sess, member, member.DisplayName, member.Email)
	if err != nil {
		internalError(w, r, "Failed to render profile after avatar upload error", err)
		return
	}
	data.AvatarError = message
	h.renderStatus(r.Context(), w, "profile.html", data, http.StatusBadRequest)
}

func avatarErrorMessage(err error) string {
	switch {
	case errors.Is(err, app.ErrAvatarUnsupportedFormat):
		return "Этот формат не поддерживается, выберите JPEG, PNG или WebP"
	case errors.Is(err, app.ErrAvatarTooLarge):
		return "Изображение слишком большое по разрешению"
	case errors.Is(err, app.ErrAvatarUnreadable):
		return "Не удалось прочитать изображение"
	case errors.Is(err, app.ErrAvatarCropInvalid):
		return "Не удалось применить выбранную область"
	default:
		return ""
	}
}

func parseAvatarCrop(r *http.Request) (app.AvatarCrop, error) {
	values := []string{r.FormValue("crop_x"), r.FormValue("crop_y"), r.FormValue("crop_size")}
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
	http.Redirect(w, r, "/profile?message=avatar-deleted", http.StatusSeeOther)
}

func (h *Handler) deleteMemberAvatar(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.authorizeAdminPost(w, r)
	if !ok {
		return
	}
	memberID := domain.ID(r.PathValue("id"))
	members, err := h.teams.ListMembers(r.Context(), sess.TeamID)
	if err != nil {
		internalError(w, r, "Failed to find member for avatar deletion", err)
		return
	}
	found := false
	for _, member := range members {
		if member.ID == memberID {
			found = true
			break
		}
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	if err := h.avatars.Delete(r.Context(), sess.TeamID, memberID); err != nil {
		internalError(w, r, "Failed to delete member avatar", err)
		return
	}
	http.Redirect(w, r, "/admin/members/"+string(memberID)+"/edit?message=avatar-deleted", http.StatusSeeOther) //nolint:gosec // Редирект остаётся внутри сервиса и строится из ID маршрута.
}

func (h *Handler) avatarImage(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if !strings.HasSuffix(file, ".jpg") {
		http.NotFound(w, r)
		return
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sess, err := h.verifySession(cookie.Value)
	if err != nil || sess.Expires <= time.Now().Unix() {
		http.NotFound(w, r)
		return
	}
	switch sess.Role {
	case "admin":
		if operationErr := h.teams.ValidateAdminSession(r.Context(), sess.TeamID, sess.PasswordFingerprint); operationErr != nil {
			http.NotFound(w, r)
			return
		}
	case "participant":
		if _, operationErr := h.teams.ValidateMemberSession(r.Context(), sess.TeamID, sess.MemberID); operationErr != nil {
			http.NotFound(w, r)
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	avatar, err := h.avatars.Get(r.Context(), sess.TeamID, domain.ID(strings.TrimSuffix(file, ".jpg")))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	version, err := strconv.ParseInt(r.URL.Query().Get("v"), 10, 64)
	if err != nil || version != avatar.UpdatedAt.Unix() {
		http.NotFound(w, r)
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
		return "Фото обновлено"
	case "avatar-deleted":
		return "Фото удалено"
	default:
		return ""
	}
}
