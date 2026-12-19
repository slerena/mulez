package api

import (
	"net/http"
	"time"
)

const (
	overviewHistoryInterval = time.Minute
	overviewHistoryWindow   = 8 * time.Hour
)

// OverviewSample is one point of the Resumen KPI history.
type OverviewSample struct {
	Time            time.Time `json:"time"`
	ActiveDownloads int       `json:"active_downloads"`
	Sources         int       `json:"sources"`
	Queue           int       `json:"queue"`
	Completed       int       `json:"completed"`
	CompletedBytes  uint64    `json:"completed_bytes"`
}

// OverviewHistory is the public response of GET /api/overview-history.
type OverviewHistory struct {
	IntervalMS    int64            `json:"interval_ms"`
	WindowSeconds int              `json:"window_seconds"`
	UpdatedAt     time.Time        `json:"updated_at"`
	History       []OverviewSample `json:"history"`
}

func (a *API) startOverviewHistory() {
	a.appendOverviewSample(time.Now())
	go func() {
		ticker := time.NewTicker(overviewHistoryInterval)
		defer ticker.Stop()
		for now := range ticker.C {
			a.appendOverviewSample(now)
		}
	}()
}

func (a *API) appendOverviewSample(now time.Time) {
	list := a.downloadSnapshots()
	sample := OverviewSample{Time: now}
	for _, d := range list {
		sample.Sources += d.Sources
		switch d.State {
		case "complete":
			sample.Completed++
			sample.CompletedBytes += d.Size
		case "error":
		case "paused":
		default:
			sample.ActiveDownloads++
		}
		switch d.State {
		case "queued", "queued_peer", "connecting", "paused":
			sample.Queue++
		}
	}
	a.overviewMu.Lock()
	cutoff := now.Add(-overviewHistoryWindow)
	keep := 0
	for keep < len(a.overviewSamples) && a.overviewSamples[keep].Time.Before(cutoff) {
		keep++
	}
	if keep > 0 {
		copy(a.overviewSamples, a.overviewSamples[keep:])
		a.overviewSamples = a.overviewSamples[:len(a.overviewSamples)-keep]
	}
	a.overviewSamples = append(a.overviewSamples, sample)
	maxLen := int(overviewHistoryWindow/overviewHistoryInterval) + 4
	if len(a.overviewSamples) > maxLen {
		a.overviewSamples = append([]OverviewSample(nil), a.overviewSamples[len(a.overviewSamples)-maxLen:]...)
	}
	a.overviewUpdated = now
	a.overviewMu.Unlock()
}

// OverviewHistory returns the last 8 hours of Resumen KPI samples.
func (a *API) OverviewHistory() OverviewHistory {
	a.overviewMu.Lock()
	defer a.overviewMu.Unlock()
	history := make([]OverviewSample, len(a.overviewSamples))
	copy(history, a.overviewSamples)
	return OverviewHistory{
		IntervalMS:    overviewHistoryInterval.Milliseconds(),
		WindowSeconds: int(overviewHistoryWindow.Seconds()),
		UpdatedAt:     a.overviewUpdated,
		History:       history,
	}
}

func (a *API) overviewHistory(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.OverviewHistory())
}
