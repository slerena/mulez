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
		for _, lang := range pending {
			s.markAutoAttempt(video.Path, lang)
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
