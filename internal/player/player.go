// Package player probes downloaded videos and prepares browser playback.
// Browser-compatible files are streamed directly; other containers/codecs are
// transcoded to an on-demand HLS session with ffmpeg.
package player

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mulez/internal/fileman"
)

var (
	ErrNotFound    = errors.New("video not found")
	ErrNotVideo    = errors.New("file is not a supported video")
	ErrOutsideRoot = errors.New("path is outside the downloads folder")
	ErrBadSession  = errors.New("playback session not found")
)

var playerVideoExtensions = map[string]bool{
	".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".mov": true,
	".webm": true, ".ts": true, ".m2ts": true, ".mpg": true, ".mpeg": true,
	".wmv": true, ".flv": true,
}

var segmentNameRe = regexp.MustCompile(`^seg_\d{6}\.ts$`)

// Config controls the player manager.
type Config struct {
	Root           string
	CacheDir       string
	FFmpeg         string
	FFprobe        string
	SegmentSeconds int
	Logger         *slog.Logger
}

// Probe describes the video streams and the chosen playback mode.
type Probe struct {
	Path       string  `json:"path"`
	Name       string  `json:"name"`
	Size       int64   `json:"size"`
	Duration   float64 `json:"duration,omitempty"`
	Width      int     `json:"width,omitempty"`
	Height     int     `json:"height,omitempty"`
	VideoCodec string  `json:"video_codec,omitempty"`
	AudioCodec string  `json:"audio_codec,omitempty"`
	PixelFmt   string  `json:"pixel_format,omitempty"`
	Container  string  `json:"container,omitempty"`
	Mode       string  `json:"mode"`
	Reason     string  `json:"reason,omitempty"`
	SessionID  string  `json:"session_id,omitempty"`
	HLSURL     string  `json:"hls_url,omitempty"`
}

type session struct {
	id   string
	abs  string
	dir  string
	mu   sync.Mutex
	cmd  *exec.Cmd
	run  bool
	done bool
	err  error
}

// Manager owns probe cache and ffmpeg HLS sessions.
type Manager struct {
	cfg      Config
	log      *slog.Logger
	fm       *fileman.Manager
	mu       sync.Mutex
	sessions map[string]*session
}

// New creates a player manager.
func New(cfg Config) *Manager {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if strings.TrimSpace(cfg.FFmpeg) == "" {
		cfg.FFmpeg = "ffmpeg"
	}
	if strings.TrimSpace(cfg.FFprobe) == "" {
		cfg.FFprobe = "ffprobe"
	}
	if cfg.SegmentSeconds <= 0 {
		cfg.SegmentSeconds = 4
	}
	if strings.TrimSpace(cfg.CacheDir) == "" {
		cfg.CacheDir = filepath.Join(os.TempDir(), "mulez-player")
	}
	m := &Manager{cfg: cfg, log: cfg.Logger, sessions: make(map[string]*session)}
	if fm, err := fileman.New(cfg.Root); err == nil {
		m.fm = fm
	} else {
		m.log.Warn("player download root unavailable", "root", cfg.Root, "err", err)
	}
	return m
}

func (m *Manager) ffmpeg() string  { return m.cfg.FFmpeg }
func (m *Manager) ffprobe() string { return m.cfg.FFprobe }

func (m *Manager) resolve(rel string) (string, string, os.FileInfo, error) {
	if m.fm == nil {
		return "", "", nil, errors.New("player: downloads folder unavailable")
	}
	full, clean, err := m.fm.Resolve(rel)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "symlink") || strings.Contains(strings.ToLower(err.Error()), "outside") || strings.Contains(strings.ToLower(err.Error()), "invalid") {
			return "", "", nil, ErrOutsideRoot
		}
		if os.IsNotExist(err) {
			return "", "", nil, ErrNotFound
		}
		return "", "", nil, ErrOutsideRoot
	}
	info, err := os.Stat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", nil, ErrNotFound
		}
		return "", "", nil, err
	}
	if info.IsDir() || !playerVideoExtensions[strings.ToLower(filepath.Ext(full))] {
		return "", "", nil, ErrNotVideo
	}
	return full, clean, info, nil
}

type ffprobeOutput struct {
	Format struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
	} `json:"format"`
	Streams []struct {
		CodecType   string `json:"codec_type"`
		CodecName   string `json:"codec_name"`
		PixFmt      string `json:"pix_fmt"`
		Width       int    `json:"width"`
		Height      int    `json:"height"`
		Disposition struct {
			AttachedPic int `json:"attached_pic"`
		} `json:"disposition"`
	} `json:"streams"`
}

// Open validates a video, probes it with ffprobe and returns its playback
// plan. HLS sessions are registered and started immediately so the playlist is
// ready when the browser asks for it.
func (m *Manager) Open(ctx context.Context, rel string) (Probe, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	abs, clean, info, err := m.resolve(rel)
	if err != nil {
		return Probe{}, err
	}
	probe := Probe{
		Path: clean, Name: info.Name(), Size: info.Size(),
		Mode: "hls", Reason: "se transcodifica a HLS",
	}
	probeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, m.ffprobe(), "-v", "error", "-print_format", "json", "-show_format", "-show_streams", abs)
	out, err := cmd.Output()
	if err != nil {
		m.log.Warn("ffprobe failed; using extension fallback", "video", clean, "err", err)
		if ext := strings.ToLower(filepath.Ext(abs)); ext == ".mp4" || ext == ".m4v" || ext == ".webm" {
			probe.Mode = "direct"
			probe.Reason = "no se pudo analizar el archivo; se intenta reproducción directa"
		} else {
			probe.Reason = "no se pudo analizar el archivo; se intenta transcodificar"
		}
		return m.finishOpen(probe, abs, info)
	}
	var parsed ffprobeOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		m.log.Warn("invalid ffprobe output", "video", clean, "err", err)
		return m.finishOpen(probe, abs, info)
	}
	probe.Container = parsed.Format.FormatName
	if parsed.Format.Duration != "" {
		probe.Duration, _ = strconv.ParseFloat(parsed.Format.Duration, 64)
	}
	for _, st := range parsed.Streams {
		switch st.CodecType {
		case "video":
			if probe.VideoCodec == "" && st.Disposition.AttachedPic == 0 {
				probe.VideoCodec = st.CodecName
				probe.PixelFmt = st.PixFmt
				probe.Width = st.Width
				probe.Height = st.Height
			}
		case "audio":
			if probe.AudioCodec == "" {
				probe.AudioCodec = st.CodecName
			}
		}
	}
	if probe.VideoCodec == "" {
		return Probe{}, errors.New("el archivo no contiene una pista de vídeo")
	}
	if direct, reason := m.canDirectPlay(filepath.Ext(abs), probe.VideoCodec, probe.AudioCodec, probe.PixelFmt); direct {
		probe.Mode = "direct"
		probe.Reason = "reproducción directa"
	} else {
		probe.Mode = "hls"
		probe.Reason = reason
	}
	return m.finishOpen(probe, abs, info)
}

func (m *Manager) finishOpen(probe Probe, abs string, info os.FileInfo) (Probe, error) {
	if probe.Mode != "hls" {
		return probe, nil
	}
	id := sessionID(abs, info)
	s := &session{id: id, abs: abs, dir: filepath.Join(m.cfg.CacheDir, id)}
	m.mu.Lock()
	if existing, ok := m.sessions[id]; ok {
		s = existing
	} else {
		m.sessions[id] = s
	}
	m.mu.Unlock()
	probe.SessionID = id
	probe.HLSURL = "/api/player/hls/" + id + "/index.m3u8"
	m.startSession(s)
	return probe, nil
}

func sessionID(abs string, info os.FileInfo) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%d|%d|hls-v1|1080p", abs, info.Size(), info.ModTime().UnixNano())
	return hex.EncodeToString(h.Sum(nil))[:24]
}

func (m *Manager) canDirectPlay(ext, vcodec, acodec, pixfmt string) (bool, string) {
	ext = strings.ToLower(ext)
	vcodec = strings.ToLower(strings.TrimSpace(vcodec))
	acodec = strings.ToLower(strings.TrimSpace(acodec))
	pixfmt = strings.ToLower(strings.TrimSpace(pixfmt))
	vidOK := false
	audOK := acodec == ""
	switch ext {
	case ".mp4", ".m4v", ".mov":
		vidOK = vcodec == "h264"
		audOK = acodec == "" || acodec == "aac" || acodec == "mp3"
	case ".webm":
		vidOK = vcodec == "vp8" || vcodec == "vp9" || vcodec == "av1"
		audOK = acodec == "" || acodec == "opus" || acodec == "vorbis"
	default:
		return false, "el contenedor " + ext + " se transcodifica a HLS"
	}
	if !vidOK {
		return false, "el códec de vídeo " + vcodec + " se transcodifica a HLS"
	}
	if pixfmt != "" && pixfmt != "yuv420p" && pixfmt != "yuvj420p" {
		return false, "el formato de píxel " + pixfmt + " se transcodifica a HLS"
	}
	if !audOK {
		return false, "el códec de audio " + acodec + " se transcodifica a HLS"
	}
	return true, ""
}

func (m *Manager) startSession(s *session) {
	s.mu.Lock()
	if s.run || (s.done && s.err == nil) {
		s.mu.Unlock()
		return
	}
	playlist := filepath.Join(s.dir, "index.m3u8")
	if data, err := os.ReadFile(playlist); err == nil && strings.Contains(string(data), "#EXT-X-ENDLIST") {
		s.done = true
		s.err = nil
		s.mu.Unlock()
		return
	}
	if s.done && s.err != nil {
		// A previous run failed; allow a new manual attempt on reopen.
		s.done = false
		s.err = nil
	}
	if err := os.RemoveAll(s.dir); err != nil {
		s.done = true
		s.err = err
		s.mu.Unlock()
		return
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		s.done = true
		s.err = err
		s.mu.Unlock()
		return
	}
	logPath := filepath.Join(s.dir, "ffmpeg.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		s.done = true
		s.err = err
		s.mu.Unlock()
		return
	}
	cmd := exec.Command(m.ffmpeg(), m.ffmpegArgs(s.abs, s.dir)...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		s.done = true
		s.err = fmt.Errorf("no se pudo iniciar ffmpeg: %w", err)
		s.mu.Unlock()
		return
	}
	s.cmd = cmd
	s.run = true
	s.mu.Unlock()
	go func() {
		waitErr := cmd.Wait()
		logFile.Close()
		s.mu.Lock()
		s.run = false
		s.done = true
		if waitErr != nil {
			tail := readTail(logPath, 600)
			if tail != "" {
				s.err = fmt.Errorf("ffmpeg falló: %v (%s)", waitErr, tail)
			} else {
				s.err = fmt.Errorf("ffmpeg falló: %v", waitErr)
			}
			m.log.Warn("player transcode failed", "video", filepath.Base(s.abs), "err", waitErr, "log", tail)
		} else {
			m.log.Info("player transcode finished", "video", filepath.Base(s.abs))
		}
		s.mu.Unlock()
	}()
}

func (m *Manager) ffmpegArgs(input, dir string) []string {
	segs := strconv.Itoa(m.cfg.SegmentSeconds)
	return []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-i", input,
		"-map", "0:V:0", "-map", "0:a:0?",
		"-sn", "-dn", "-map_metadata", "-1",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-pix_fmt", "yuv420p",
		"-vf", "scale=w='min(1920,iw)':h=-2",
		"-force_key_frames", "expr:gte(t,n_forced*" + segs + ")",
		"-c:a", "aac", "-b:a", "160k", "-ac", "2",
		"-max_muxing_queue_size", "1024",
		"-f", "hls",
		"-hls_time", segs,
		"-hls_list_size", "0",
		"-hls_playlist_type", "event",
		"-hls_flags", "temp_file",
		"-hls_segment_filename", filepath.Join(dir, "seg_%06d.ts"),
		filepath.Join(dir, "index.m3u8"),
	}
}

func readTail(path string, limit int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(data))
	if len(text) > limit {
		text = text[len(text)-limit:]
	}
	return strings.ReplaceAll(text, "\n", " | ")
}

func (m *Manager) session(id string) *session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

// Playlist returns the HLS playlist for a session, waiting until ffmpeg has
// produced the first segment.
func (m *Manager) Playlist(ctx context.Context, id string) ([]byte, error) {
	s := m.session(id)
	if s == nil {
		return nil, ErrBadSession
	}
	m.startSession(s)
	playlist := filepath.Join(s.dir, "index.m3u8")
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		if data, err := os.ReadFile(playlist); err == nil && strings.Contains(string(data), "#EXTINF") {
			return data, nil
		}
		s.mu.Lock()
		err := s.err
		done := s.done && !s.run
		s.mu.Unlock()
		if err != nil && done {
			return nil, err
		}
		if done {
			if data, readErr := os.ReadFile(playlist); readErr == nil && len(data) > 0 {
				return data, nil
			}
			return nil, errors.New("la transcodificación terminó sin generar vídeo")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// SegmentPath validates a segment name and returns the file on disk.
func (m *Manager) SegmentPath(id, name string) (string, error) {
	s := m.session(id)
	if s == nil {
		return "", ErrBadSession
	}
	if !segmentNameRe.MatchString(name) {
		return "", os.ErrNotExist
	}
	path := filepath.Join(s.dir, name)
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	return path, nil
}

// Close stops all running transcodes.
func (m *Manager) Close() {
	m.mu.Lock()
	sessions := make([]*session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.Unlock()
	for _, s := range sessions {
		s.mu.Lock()
		if s.cmd != nil && s.run && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		s.mu.Unlock()
	}
}
