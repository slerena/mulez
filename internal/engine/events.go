package engine

import (
	"context"
	"log/slog"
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
	Count    int       `json:"count,omitempty"`
}

// EventQuery selects and paginates the event log.
type EventQuery struct {
	Offset   int
	Limit    int
	Text     string
	Type     string
	Severity string
	From     time.Time
	To       time.Time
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
	if n := len(e.events); n > 0 {
		last := &e.events[n-1]
		if last.Kind == kind && last.Title == title && last.Detail == detail && time.Since(last.Time) < 2*time.Second {
			last.Time = time.Now()
			last.Count++
			entry = *last
			e.eventMu.Unlock()
			return entry
		}
	}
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
		if q.Severity != "" && q.Severity != "all" && ev.Severity != q.Severity {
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

// eventHandler forwards WARN and ERROR records into the UI event log while
// preserving the normal slog output. It keeps low-level debug noise out.
type eventHandler struct {
	next slog.Handler
	e    *Engine
}

func (h *eventHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if level < slog.LevelInfo {
		return h.e.DebugEvents()
	}
	return h.next.Enabled(ctx, level)
}

func (h *eventHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level < slog.LevelInfo {
		if !h.e.DebugEvents() {
			return nil
		}
		h.record(r)
		return nil
	}
	err := h.next.Handle(ctx, r)
	if err != nil || r.Level < slog.LevelWarn {
		return err
	}
	var attrs []string
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "err" || a.Key == "error" || strings.Contains(strings.ToLower(a.Key), "hash") || strings.Contains(strings.ToLower(a.Key), "peer") || strings.Contains(strings.ToLower(a.Key), "addr") || strings.Contains(strings.ToLower(a.Key), "opcode") {
			attrs = append(attrs, a.Key+"="+a.Value.String())
		}
		return true
	})
	kind := "system"
	msg := strings.ToLower(r.Message)
	switch {
	case strings.Contains(msg, "login") || strings.Contains(msg, "auth") || strings.Contains(msg, "password"):
		kind = "security"
	case strings.Contains(msg, "kad"):
		kind = "kad"
	case strings.Contains(msg, "chunk") || strings.Contains(msg, "packet") || strings.Contains(msg, "protocol") || strings.Contains(msg, "opcode") || strings.Contains(msg, "frame") || strings.Contains(msg, "tag"):
		kind = "protocol"
	case strings.Contains(msg, "server") || strings.Contains(msg, "peer") || strings.Contains(msg, "disconnect"):
		kind = "connection"
	case strings.Contains(msg, "download") || strings.Contains(msg, "source") || strings.Contains(msg, "part"):
		kind = "download"
	case strings.Contains(msg, "share") || strings.Contains(msg, "upload"):
		kind = "share"
	}
	severity := "warn"
	if r.Level >= slog.LevelError {
		severity = "error"
	}
	detail := strings.Join(attrs, "\n")
	if len(detail) > 2000 {
		detail = detail[:2000] + "…"
	}
	h.e.RecordEvent(kind, severity, r.Message, detail)
	return nil
}

func (h *eventHandler) record(r slog.Record) {
	var attrs []string
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, a.Key+"="+a.Value.String())
		return true
	})
	kind := "protocol"
	msg := strings.ToLower(r.Message)
	if strings.Contains(msg, "kad") {
		kind = "kad"
	} else if strings.Contains(msg, "peer") || strings.Contains(msg, "server") || strings.Contains(msg, "connection") {
		kind = "connection"
	}
	severity := "info"
	if r.Level >= slog.LevelError {
		severity = "error"
	} else if r.Level >= slog.LevelWarn {
		severity = "warn"
	}
	detail := strings.Join(attrs, "\n")
	if len(detail) > 2000 {
		detail = detail[:2000] + "…"
	}
	h.e.RecordEvent(kind, severity, r.Message, detail)
}

func (h *eventHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &eventHandler{next: h.next.WithAttrs(attrs), e: h.e}
}

func (h *eventHandler) WithGroup(name string) slog.Handler {
	return &eventHandler{next: h.next.WithGroup(name), e: h.e}
}
