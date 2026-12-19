package dlna

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max <= 0 {
		b.max = 4096
	}
	if b.buf.Len() < b.max {
		remain := b.max - b.buf.Len()
		if len(p) > remain {
			b.buf.Write(p[:remain])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

func (s *Server) transcodeArgs(input, subtitlePath string) []string {
	vf := "scale=w='min(1920,iw)':h=-2"
	if subtitlePath != "" {
		vf += ",subtitles=filename=" + subtitlePath + ":force_style='FontSize=20,Outline=1,Shadow=0,MarginV=20'"
	}
	return []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-i", input,
		"-map", "0:V:0", "-map", "0:a:0?",
		"-sn", "-dn", "-map_metadata", "-1",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-pix_fmt", "yuv420p",
		"-vf", vf,
		"-c:a", "aac", "-b:a", "160k", "-ac", "2",
		"-max_muxing_queue_size", "1024",
		"-f", "mpegts", "pipe:1",
	}
}

func (s *Server) registerTranscode(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	s.transcodeMu.Lock()
	if s.transcodeProcs == nil {
		s.transcodeProcs = make(map[*os.Process]struct{})
	}
	s.transcodeProcs[cmd.Process] = struct{}{}
	s.transcodeMu.Unlock()
}

func (s *Server) unregisterTranscode(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	s.transcodeMu.Lock()
	delete(s.transcodeProcs, cmd.Process)
	s.transcodeMu.Unlock()
}

func (s *Server) killTranscodes() {
	s.transcodeMu.Lock()
	procs := make([]*os.Process, 0, len(s.transcodeProcs))
	for p := range s.transcodeProcs {
		procs = append(procs, p)
	}
	s.transcodeMu.Unlock()
	for _, p := range procs {
		_ = p.Kill()
	}
}

func ffmpegSupportsSubtitles(ffmpeg string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-filters").Output()
	if err != nil {
		return false
	}
	text := string(out)
	return strings.Contains(text, " subtitles ") || strings.Contains(text, " ass ")
}

func (s *Server) transcodeFFmpeg() string {
	if strings.TrimSpace(s.cfg.FFmpeg) != "" {
		return s.cfg.FFmpeg
	}
	return "ffmpeg"
}

func (s *Server) handleTranscode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	raw := strings.TrimPrefix(r.URL.Path, "/Transcode/")
	id := strings.SplitN(raw, "/", 2)[0]
	n := s.node(id)
	if n == nil || n.isDir || !strings.HasPrefix(n.mime, "video/") {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "video/mp2t")
		w.Header().Set("transferMode.dlna.org", "Streaming")
		w.Header().Set("contentFeatures.dlna.org", "DLNA.ORG_OP=00;DLNA.ORG_CI=1")
		w.WriteHeader(http.StatusOK)
		return
	}

	if s.transcodeSem != nil {
		select {
		case s.transcodeSem <- struct{}{}:
			defer func() { <-s.transcodeSem }()
		case <-r.Context().Done():
			return
		case <-time.After(30 * time.Second):
			http.Error(w, "too many concurrent DLNA transcodes", http.StatusServiceUnavailable)
			return
		}
	}

	// Resolve and copy the preferred subtitle to a path with no special
	// characters, so the ffmpeg subtitles filter does not need escaping.
	var subtitlePath, subtitleLang string
	if s.cfg.Subtitles != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		sub, lang, err := s.cfg.Subtitles.PlaybackSubtitle(ctx, filepath.ToSlash(n.rel))
		cancel()
		if err != nil {
			s.log.Debug("DLNA subtitle lookup failed", "video", n.rel, "err", err)
		} else if sub != "" {
			subtitlePath, subtitleLang = sub, lang
		}
	}

	if err := os.MkdirAll(s.cfg.TranscodeDir, 0o755); err != nil {
		http.Error(w, "cannot create transcode directory", http.StatusInternalServerError)
		return
	}
	workDir, err := os.MkdirTemp(s.cfg.TranscodeDir, "dlna-")
	if err != nil {
		http.Error(w, "cannot create transcode workdir", http.StatusInternalServerError)
		return
	}
	defer os.RemoveAll(workDir)

	filterSub := ""
	if subtitlePath != "" && !s.hasSubtitleFilter {
		s.log.Debug("DLNA subtitle skipped: ffmpeg has no subtitles filter", "video", n.rel, "subtitle", subtitleLang)
		subtitlePath = ""
		subtitleLang = ""
	}
	if subtitlePath != "" {
		ext := strings.ToLower(filepath.Ext(subtitlePath))
		if ext != ".srt" && ext != ".ass" && ext != ".ssa" {
			ext = ".srt"
		}
		data, err := os.ReadFile(subtitlePath)
		if err == nil {
			copyPath := filepath.Join(workDir, "subtitle"+ext)
			if err := os.WriteFile(copyPath, data, 0o600); err == nil {
				filterSub = copyPath
			}
		}
	}

	cmd := exec.CommandContext(r.Context(), s.transcodeFFmpeg(), s.transcodeArgs(n.path, filterSub)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		http.Error(w, "transcode pipe: "+err.Error(), http.StatusInternalServerError)
		return
	}
	stderr := &limitedBuffer{max: 4096}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		s.log.Warn("DLNA transcode start failed", "video", n.rel, "err", err)
		http.Error(w, "cannot start transcode: "+err.Error(), http.StatusBadGateway)
		return
	}
	s.registerTranscode(cmd)
	finished := false
	defer func() {
		if !finished {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		s.unregisterTranscode(cmd)
	}()
	s.log.Info("DLNA transcode started", "video", n.rel, "subtitle", subtitleLang)

	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Content-Disposition", "inline; filename="+quoteHeader(n.name+".ts"))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("transferMode.dlna.org", "Streaming")
	w.Header().Set("contentFeatures.dlna.org", "DLNA.ORG_OP=00;DLNA.ORG_CI=1")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		nr, rerr := stdout.Read(buf)
		if nr > 0 {
			if _, werr := w.Write(buf[:nr]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr != nil {
			break
		}
	}
	waitErr := cmd.Wait()
	finished = true
	if waitErr != nil && r.Context().Err() == nil {
		s.log.Warn("DLNA transcode failed", "video", n.rel, "err", waitErr, "stderr", stderr.String())
		return
	}
	if s.log != nil {
		s.log.Info("DLNA transcode finished", "video", n.rel, "subtitle", subtitleLang)
	}
}
