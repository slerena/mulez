package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mulez/internal/auth"
)

type ctxKey int

const sessionCtxKey ctxKey = 1

func (a *API) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; img-src 'self' data:; media-src 'self' blob:; worker-src 'self' blob:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if a.secure {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/login" {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions && !a.sameOrigin(r) {
			a.e.RecordEvent("security", "warn", "Petición cross-origin rechazada", r.Method+" "+r.URL.Path+"\nIP: "+remoteIP(r))
			writeError(w, http.StatusForbidden, "cross-origin request rejected")
			return
		}
		c, err := r.Cookie(auth.SessionCookie)
		var sess auth.Session
		ok := false
		if err == nil {
			sess, ok = a.sessions.Get(c.Value)
		}
		if !ok {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeError(w, http.StatusUnauthorized, "authentication required")
				return
			}
			next := r.URL.RequestURI()
			http.Redirect(w, r, "/login?next="+url.QueryEscape(next), http.StatusSeeOther)
			return
		}
		ctx := context.WithValue(r.Context(), sessionCtxKey, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *API) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, ok := a.session(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if s.Role != auth.RoleAdmin {
			writeError(w, http.StatusForbidden, "admin role required")
			return
		}
		next(w, r)
	}
}

func (a *API) session(r *http.Request) (auth.Session, bool) {
	s, ok := r.Context().Value(sessionCtxKey).(auth.Session)
	return s, ok
}

func (a *API) loginPage(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookie); err == nil {
		if _, ok := a.sessions.Get(c.Value); ok {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
	}
	a.serveEmbedded(w, r, "login.html", "text/html; charset=utf-8")
}

func (a *API) index(w http.ResponseWriter, r *http.Request) {
	a.serveEmbedded(w, r, "index.html", "text/html; charset=utf-8")
}

func (a *API) staticFile(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ct := "application/octet-stream"
		switch {
		case strings.HasSuffix(name, ".css"):
			ct = "text/css; charset=utf-8"
		case strings.HasSuffix(name, ".js"):
			ct = "application/javascript; charset=utf-8"
		case strings.HasSuffix(name, ".html"):
			ct = "text/html; charset=utf-8"
		case strings.HasSuffix(name, ".svg"):
			ct = "image/svg+xml"
		}
		a.serveEmbedded(w, r, name, ct)
	}
}

func (a *API) serveEmbedded(w http.ResponseWriter, r *http.Request, name, contentType string) {
	data, err := webFS.ReadFile("web/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache, must-revalidate")
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func (a *API) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if !a.sameOrigin(r) {
		a.e.RecordEvent("security", "warn", "Login cross-origin rechazado", remoteIP(r))
		writeError(w, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	var req loginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "usuario y contraseña son obligatorios")
		return
	}
	ip := remoteIP(r)
	key := ip + "|" + strings.ToLower(req.Username)
	if ok, wait := a.limiter.Allow(key); !ok {
		a.e.RecordEvent("security", "warn", "Login bloqueado por rate limit", fmt.Sprintf("IP: %s\nUsuario: %s\nEspera: %s", ip, req.Username, wait))
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds()+0.5)))
		writeError(w, http.StatusTooManyRequests, "demasiados intentos; espera unos minutos")
		return
	}
	user, ok := a.auth.Authenticate(req.Username, req.Password)
	if !ok {
		a.limiter.Fail(key)
		a.log.Warn("login failed", "ip", ip, "user", req.Username)
		a.e.RecordEvent("security", "warn", "Login web fallido", fmt.Sprintf("Usuario: %s\nIP: %s", req.Username, ip))
		writeError(w, http.StatusUnauthorized, "usuario o contraseña incorrectos")
		return
	}
	a.limiter.Success(key)
	token, expires := a.sessions.Create(req.Username, user.Role, ip)
	a.setSessionCookie(w, token, expires)
	a.log.Info("login ok", "ip", ip, "user", req.Username)
	a.e.RecordEvent("security", "ok", "Login web correcto", fmt.Sprintf("Usuario: %s\nIP: %s", req.Username, ip))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": req.Username})
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookie); err == nil {
		a.sessions.Delete(c.Value)
	}
	a.clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) me(w http.ResponseWriter, r *http.Request) {
	s, ok := a.session(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"username": s.Username, "role": s.Role})
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request) {
	s, ok := a.session(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var req changePasswordRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !a.auth.Verify(s.Username, req.CurrentPassword) {
		writeError(w, http.StatusForbidden, "contraseña actual incorrecta")
		return
	}
	if err := auth.ValidatePassword(req.NewPassword); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := a.auth.SetCredentials(s.Username, req.NewPassword); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.sessions.DeleteAll()
	token, expires := a.sessions.Create(s.Username, s.Role, remoteIP(r))
	a.setSessionCookie(w, token, expires)
	a.log.Info("web password changed", "user", s.Username, "ip", remoteIP(r))
	a.e.RecordEvent("security", "ok", "Contraseña web cambiada", fmt.Sprintf("Usuario: %s\nIP: %s", s.Username, remoteIP(r)))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteStrictMode,
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
	})
}

func (a *API) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

func (a *API) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	hosts := []string{r.Host}
	if forwarded := r.Header.Get("X-Forwarded-Host"); forwarded != "" {
		hosts = append(hosts, strings.TrimSpace(strings.Split(forwarded, ",")[0]))
	}
	for _, h := range hosts {
		if strings.EqualFold(u.Host, h) {
			return true
		}
	}
	return false
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
