package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"mulez/internal/subtitles"
)

func (a *API) subtitleService(w http.ResponseWriter) *subtitles.Service {
	if a.subtitles == nil {
		writeError(w, http.StatusServiceUnavailable, "subtitles service is not available")
		return nil
	}
	return a.subtitles
}

func (a *API) subtitlesLibrary(w http.ResponseWriter, r *http.Request) {
	svc := a.subtitleService(w)
	if svc == nil {
		return
	}
	lib, err := svc.Library()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, lib)
}

func (a *API) searchSubtitles(w http.ResponseWriter, r *http.Request) {
	svc := a.subtitleService(w)
	if svc == nil {
		return
	}
	var req struct {
		Path      string   `json:"path"`
		Languages []string `json:"languages"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	result, err := svc.Search(ctx, req.Path, req.Languages)
	if err != nil {
		writeSubtitleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) downloadSubtitle(w http.ResponseWriter, r *http.Request) {
	svc := a.subtitleService(w)
	if svc == nil {
		return
	}
	var req struct {
		Path      string `json:"path"`
		Provider  string `json:"provider"`
		FileID    int64  `json:"file_id"`
		Language  string `json:"language"`
		Overwrite bool   `json:"overwrite"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	saved, err := svc.Download(ctx, req.Path, req.Provider, req.FileID, req.Language, req.Overwrite)
	if err != nil {
		writeSubtitleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func writeSubtitleError(w http.ResponseWriter, err error) {
	var conflict *subtitles.ConflictError
	if errors.As(err, &conflict) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "Ya existe un subtítulo con ese idioma: " + conflict.Path,
			"code":  "exists",
			"path":  conflict.Path,
		})
		return
	}
	if errors.Is(err, subtitles.ErrNoAPIKey) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, subtitles.ErrVideoNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if errors.Is(err, subtitles.ErrNotVideo) || errors.Is(err, subtitles.ErrOutsideRoot) || errors.Is(err, subtitles.ErrNoProvider) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var pe *subtitles.ProviderError
	if errors.As(err, &pe) {
		status := http.StatusBadGateway
		if pe.Status == http.StatusTooManyRequests {
			status = http.StatusTooManyRequests
		}
		writeError(w, status, pe.Error())
		return
	}
	writeError(w, http.StatusBadGateway, err.Error())
}
