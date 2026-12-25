package httpserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Aftab700/knock/internal/auth"
)

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		a.fail(w, http.StatusForbidden, "cross-origin request denied")
		return
	}
	if !a.allowLogin(r.RemoteAddr) {
		a.fail(w, http.StatusTooManyRequests, "too many login attempts")
		return
	}
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &input); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	user, token, err := a.Auth.Login(ctx, input.Username, input.Password)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		a.fail(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	if err != nil {
		a.internal(w, "login", err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName(r), Value: token, Path: "/", MaxAge: 86400, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
	a.write(w, http.StatusOK, user)
}

func (a *API) logout(w http.ResponseWriter, r *http.Request, _ auth.User) {
	cookie, _ := r.Cookie(sessionCookieName(r))
	if cookie != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := a.Auth.Logout(ctx, cookie.Value); err != nil {
			a.internal(w, "logout", err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName(r), Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
	a.write(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) me(w http.ResponseWriter, _ *http.Request, user auth.User) {
	a.write(w, http.StatusOK, user)
}
