package httpserver

import (
	"bytes"
	"database/sql"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"

	"github.com/Aftab700/knock/internal/auth"
)

const maxPhotoBytes = 2 * 1024 * 1024

func (a *API) updateOwnProfile(w http.ResponseWriter, r *http.Request, user auth.User) {
	var input struct {
		FullName *string `json:"full_name"`
		TimeZone *string `json:"time_zone"`
	}
	if err := readJSON(w, r, &input); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if input.FullName == nil || input.TimeZone == nil {
		a.fail(w, http.StatusBadRequest, "full_name and time_zone are required")
		return
	}
	updated, err := a.Auth.UpdateOwnProfile(r.Context(), user.ID, *input.FullName, *input.TimeZone)
	switch {
	case errors.Is(err, auth.ErrInvalidFullName), errors.Is(err, auth.ErrInvalidTimeZone):
		a.fail(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, sql.ErrNoRows):
		a.fail(w, http.StatusNotFound, "user not found")
	case err != nil:
		a.internal(w, "update own profile", err)
	default:
		a.write(w, http.StatusOK, updated)
	}
}

func (a *API) changeOwnPassword(w http.ResponseWriter, r *http.Request, user auth.User) {
	var input struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := readJSON(w, r, &input); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	cookie, err := r.Cookie(sessionCookieName(r))
	if err != nil {
		a.fail(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if err := a.Auth.ChangePassword(r.Context(), user.ID, cookie.Value, input.CurrentPassword, input.NewPassword); err != nil {
		if errors.Is(err, auth.ErrInvalidCurrentPassword) || errors.Is(err, auth.ErrInvalidPassword) {
			a.fail(w, http.StatusBadRequest, err.Error())
		} else {
			a.internal(w, "change password", err)
		}
		return
	}
	a.write(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) getOwnPhoto(w http.ResponseWriter, r *http.Request, user auth.User) {
	data, contentType, err := a.Auth.Photo(r.Context(), user.ID)
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "photo not found")
		return
	}
	if err != nil {
		a.internal(w, "get profile photo", err)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	if _, err := w.Write(data); err != nil {
		a.Logger.Error("write profile photo", "error", err)
	}
}

func validatePhoto(data []byte, contentType string) error {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || (mediaType != "image/jpeg" && mediaType != "image/png") {
		return errors.New("photo must be a JPEG or PNG image")
	}
	if len(data) == 0 || len(data) > maxPhotoBytes {
		return errors.New("photo must be 2 MiB or smaller")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 4096 || config.Height > 4096 {
		return errors.New("photo must be a valid image up to 4096 × 4096 pixels")
	}
	if config.Width*config.Height > 4*1024*1024 {
		return errors.New("photo must be at most 4 megapixels")
	}
	if (format == "jpeg" && mediaType != "image/jpeg") || (format == "png" && mediaType != "image/png") {
		return errors.New("photo content type does not match the image")
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return errors.New("photo is incomplete or invalid")
	}
	return nil
}

func (a *API) putOwnPhoto(w http.ResponseWriter, r *http.Request, user auth.User) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPhotoBytes+1)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			a.fail(w, http.StatusRequestEntityTooLarge, "photo must be 2 MiB or smaller")
		} else {
			a.fail(w, http.StatusBadRequest, "could not read photo")
		}
		return
	}
	if len(data) > maxPhotoBytes {
		a.fail(w, http.StatusRequestEntityTooLarge, "photo must be 2 MiB or smaller")
		return
	}
	if err := validatePhoto(data, r.Header.Get("Content-Type")); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := a.Auth.UpdatePhoto(r.Context(), user.ID, data, http.DetectContentType(data))
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "user not found")
	} else if err != nil {
		a.internal(w, "update profile photo", err)
	} else {
		a.write(w, http.StatusOK, updated)
	}
}

func (a *API) deleteOwnPhoto(w http.ResponseWriter, r *http.Request, user auth.User) {
	updated, err := a.Auth.DeletePhoto(r.Context(), user.ID)
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "user not found")
	} else if err != nil {
		a.internal(w, "delete profile photo", err)
	} else {
		a.write(w, http.StatusOK, updated)
	}
}
