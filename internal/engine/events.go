package engine

import (
	"strings"
	"time"
)

// EventLogEntry is one technical event kept by the daemon.
type EventLogEntry struct {
	ID       uint64    `json:"id"`
	Time     time.Time `json:"time"`
	Kind     string    `json:"kind"`
	Severity string    `json:"severity"`
	Title    string    `json:"title"`
	Detail   string    `json:"detail,omitempty"`
	Source   string    `json:"source,omitempty"`
}

// EventQuery selects and paginates the event log.
type EventQuery struct {
	Offset int
	Limit  int
	Text   string
	Type   string
	From   time.Time
	To     time.Time
}

// EventPage is the public event history response.
type EventPage struct {
	Items  []EventLogEntry `json:"items"`
	Total  int             `json:"total"`
	Offset int             `json:"offset"`
	Limit  int             `json:"limit"`
}

const eventLogLimit = 5000

func (e *Engine) appendEvent(kind, severity, title, detail string) EventLogEntry {
	e.eventSeq++
	entry := EventLogEntry{
		ID:       e.eventSeq,
		Time:     time.Now(),
		Kind:     kind,
		Severity: severity,
		Title:    title,
		Detail:   detail,
		Source:   "daemon",
	}
	e.eventMu.Lock()
	e.events = append(e.events, entry)
	if len(e.events) > eventLogLimit {
		e.events = append([]EventLogEntry(nil), e.events[len(e.events)-eventLogLimit:]...)
	}
	e.eventMu.Unlock()
	return entry
}

// RecordEvent adds an event and broadcasts it to SSE subscribers.
func (e *Engine) RecordEvent(kind, severity, title, detail string) {
	entry := e.appendEvent(kind, severity, title, detail)
	e.emit(Event{Type: "event", Log: &entry})
}

// Events returns a filtered, newest-first page of the event log.
func (e *Engine) Events(q EventQuery) EventPage {
	if q.Limit <= 0 {
		q.Limit = 50
	}
	if q.Limit > 200 {
		q.Limit = 200
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	e.eventMu.Lock()
	all := append([]EventLogEntry(nil), e.events...)
	e.eventMu.Unlock()

	filtered := make([]EventLogEntry, 0, len(all))
	text := strings.ToLower(strings.TrimSpace(q.Text))
	for i := len(all) - 1; i >= 0; i-- {
		ev := all[i]
		if q.Type != "" && q.Type != "all" && ev.Kind != q.Type {
			continue
		}
		if !q.From.IsZero() && ev.Time.Before(q.From) {
			continue
		}
		if !q.To.IsZero() && ev.Time.After(q.To) {
			continue
		}
		if text != "" {
			hay := strings.ToLower(ev.Title + "\n" + ev.Detail + "\n" + ev.Source)
			if !strings.Contains(hay, text) {
				continue
			}
		}
		filtered = append(filtered, ev)
	}
	total := len(filtered)
	if q.Offset > total {
		q.Offset = total
	}
	end := q.Offset + q.Limit
	if end > total {
		end = total
	}
	items := append([]EventLogEntry(nil), filtered[q.Offset:end]...)
	return EventPage{Items: items, Total: total, Offset: q.Offset, Limit: q.Limit}
}
