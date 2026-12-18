package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"mulez/internal/player"
	"mulez/internal/subtitles"
)

func (a *API) playerManager(w http.ResponseWriter) *player.Manager {
	if a.player == nil {
		writeError(w, http.StatusServiceUnavailable, "player is not available")
		return nil
	}
	return a.player
}

func (a *API) openPlayer(w http.ResponseWriter, r *http.Request) {
	svc := a.subtitleService(w)
	if svc == nil {
		return
	}
	pm := a.playerManager(w)
	if pm == nil {
		return
	}
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	video, err := svc.Video(rel)
	if err != nil {
		writePlayerError(w, err)
		return
	}
	probe, err := pm.Open(r.Context(), rel)
	if err != nil {
		writePlayerError(w, err)
		return
	}
	preferred := []string{"es", "en"}
	auto := false
	if a.settings != nil {
		st := a.settings.Get()
		if langs, err := subtitles.NormalizeLanguages(st.SubtitleLanguages); err == nil && len(langs) > 0 {
			preferred = langs
		}
		auto = strings.TrimSpace(st.OpenSubtitlesAPIKey) != ""
	}
	playback := map[string]any{
		"mode":        probe.Mode,
		"reason":      probe.Reason,
		"video_codec": probe.VideoCodec,
		"audio_codec": probe.AudioCodec,
		"container":   probe.Container,
		"width":       probe.Width,
		"height":      probe.Height,
		"duration":    probe.Duration,
	}
	if probe.Mode == "direct" {
		playback["direct_url"] = "/api/files/download?path=" + url.QueryEscape(video.Path)
	} else {
		playback["hls_url"] = probe.HLSURL
		playback["session_id"] = probe.SessionID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"video":               video,
		"playback":            playback,
		"preferred_languages": preferred,
		"auto_subtitles":      auto,
	})
}

func (a *API) ensurePlayerSubtitles(w http.ResponseWriter, r *http.Request) {
	svc := a.subtitleService(w)
	if svc == nil {
		return
	}
	var req struct {
		Path      string   `json:"path"`
		Languages []string `json:"languages"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	result, err := svc.EnsureForPlayback(ctx, req.Path, req.Languages)
	if err != nil {
		writePlayerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) playerSubtitle(w http.ResponseWriter, r *http.Request) {
	svc := a.subtitleService(w)
	if svc == nil {
		return
	}
	data, err := svc.SubtitleVTT(strings.TrimSpace(r.URL.Query().Get("path")))
	if err != nil {
		writePlayerError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=60")
	_, _ = w.Write(data)
}

func (a *API) playerHLS(w http.ResponseWriter, r *http.Request) {
	pm := a.playerManager(w)
	if pm == nil {
		return
	}
	id := r.PathValue("id")
	name := r.PathValue("name")
	if name == "index.m3u8" {
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		data, err := pm.Playlist(ctx, id)
		if err != nil {
			if errors.Is(err, player.ErrBadSession) {
				writeError(w, http.StatusNotFound, err.Error())
				return
			}
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
		return
	}
	path, err := pm.SegmentPath(id, name)
	if err != nil {
		if errors.Is(err, player.ErrBadSession) || errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "segment not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFile(w, r, path)
}

func writePlayerError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, subtitles.ErrVideoNotFound), errors.Is(err, subtitles.ErrFileNotFound),
		errors.Is(err, player.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, subtitles.ErrOutsideRoot), errors.Is(err, player.ErrOutsideRoot),
		errors.Is(err, subtitles.ErrNotVideo), errors.Is(err, subtitles.ErrNotSubtitle),
		errors.Is(err, player.ErrNotVideo):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}
