package subtitles

import (
	"context"
	"errors"
	"strings"
)

// EnsureForPlayback looks for existing subtitles and, when an OpenSubtitles
// key is configured, tries to download the missing preferred languages. It
// returns the updated video entry even if a provider call fails so playback is
// never blocked by subtitles.
func (s *Service) EnsureForPlayback(ctx context.Context, rel string, languages []string) (PlaybackSubtitleResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	video, _, _, err := s.videoDetails(rel, languages)
	if err != nil {
		return PlaybackSubtitleResult{}, err
	}
	result := PlaybackSubtitleResult{Video: video, Downloaded: []SavedSubtitle{}}
	if len(video.Missing) == 0 {
		return result, nil
	}
	st := s.settings()
	if strings.TrimSpace(st.OpenSubtitlesAPIKey) == "" {
		return result, nil
	}
	pending := make([]string, 0, len(video.Missing))
	for _, lang := range video.Missing {
		if !s.autoCoolingDown(video.Path, lang) {
			pending = append(pending, lang)
		}
	}
	if len(pending) == 0 {
		return result, nil
	}

	search, err := s.Search(ctx, video.Path, pending)
	if err != nil {
		if errors.Is(err, ErrNoAPIKey) {
			return result, nil
		}
		if ctx.Err() == nil {
			for _, lang := range pending {
				s.markAutoAttempt(video.Path, lang)
			}
		}
		result.Error = err.Error()
		return result, nil
	}
	foundByLang := map[string]Candidate{}
	for _, cand := range search.Candidates {
		for _, lang := range pending {
			if _, exists := foundByLang[lang]; exists {
				continue
			}
			if languageMatches(cand.Language, lang) {
				foundByLang[lang] = cand
			}
		}
	}
	var firstErr string
	for _, lang := range pending {
		cand, ok := foundByLang[lang]
		if !ok {
			s.markAutoAttempt(video.Path, lang)
			continue
		}
		saved, err := s.Download(ctx, video.Path, cand.Provider, cand.FileID, lang, false)
		if err != nil {
			var conflict *ConflictError
			if errors.As(err, &conflict) {
				continue
			}
			if firstErr == "" {
				firstErr = err.Error()
			}
			s.markAutoAttempt(video.Path, lang)
			if st := providerStatus(err); st == 401 || st == 403 || st == 429 {
				break
			}
			continue
		}
		result.Downloaded = append(result.Downloaded, saved)
	}
	if updated, _, _, err := s.videoDetails(video.Path, languages); err == nil {
		result.Video = updated
	}
	if firstErr != "" {
		result.Error = firstErr
	}
	return result, nil
}

// PreferredLanguages returns the configured preferred subtitle languages.
func (s *Service) PreferredLanguages() []string {
	return preferredLanguages(s.settings())
}

// PlaybackSubtitle chooses the best subtitle for a video and returns its
// absolute path and language. It tries to download missing preferred languages
// first, but falls back to the existing subtitles if the provider fails or ctx
// expires. An empty path with nil error means there is no usable subtitle.
func (s *Service) PlaybackSubtitle(ctx context.Context, rel string) (string, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := s.EnsureForPlayback(ctx, rel, nil)
	if err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			return "", "", err
		}
		v, verr := s.Video(rel)
		if verr != nil {
			return "", "", verr
		}
		return s.pickPlaybackSubtitle(v)
	}
	return s.pickPlaybackSubtitle(res.Video)
}

func (s *Service) pickPlaybackSubtitle(video Video) (string, string, error) {
	preferred := preferredLanguages(s.settings())
	type pick struct {
		path  string
		lang  string
		score int
	}
	formatScore := map[string]int{"srt": 5, "ass": 4, "ssa": 3, "vtt": 2}
	best := pick{score: -1}
	for _, sub := range video.Subtitles {
		format := strings.ToLower(strings.TrimSpace(sub.Format))
		fs := formatScore[format]
		if fs == 0 {
			continue
		}
		langIdx := -1
		for i, lang := range preferred {
			if languageMatches(sub.Language, lang) {
				langIdx = i
				break
			}
		}
		if langIdx < 0 {
			continue
		}
		score := (len(preferred)-langIdx)*100 + fs*2
		if !sub.Forced {
			score += 10
		}
		if score > best.score {
			best = pick{path: sub.Path, lang: sub.Language, score: score}
		}
	}
	if best.path == "" {
		return "", "", nil
	}
	abs, _, info, err := s.resolveFile(best.path)
	if err != nil {
		return "", "", err
	}
	if info.IsDir() {
		return "", "", nil
	}
	return abs, best.lang, nil
}
