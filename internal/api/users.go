package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"mulez/internal/auth"
)

type createUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

type updateUserRequest struct {
	Role     string `json:"role"`
	Password string `json:"password"`
}

func (a *API) users(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.auth.List())
}

func (a *API) createUser(w http.ResponseWriter, r *http.Request) {
	var req createUserRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Role == "" {
		req.Role = auth.RoleNormal
	}
	if err := a.auth.CreateUser(req.Username, req.Password, req.Role); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.e.RecordEvent("security", "ok", "Usuario web creado", req.Username+" · "+req.Role)
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func (a *API) updateUser(w http.ResponseWriter, r *http.Request) {
	username := strings.TrimSpace(r.PathValue("username"))
	var req updateUserRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := a.auth.UpdateUser(username, req.Role, req.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.sessions.DeleteByUsername(username)
	a.e.RecordEvent("security", "ok", "Usuario web actualizado", username+" · "+req.Role)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) deleteUser(w http.ResponseWriter, r *http.Request) {
	username := strings.TrimSpace(r.PathValue("username"))
	if s, ok := a.session(r); ok && s.Username == username {
		writeError(w, http.StatusBadRequest, "no puedes borrar tu propio usuario")
		return
	}
	if err := a.auth.DeleteUser(username); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.sessions.DeleteByUsername(username)
	a.e.RecordEvent("security", "warn", "Usuario web eliminado", username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
