package engine

import (
	"path/filepath"
	"testing"
)

func TestEventLogPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{
		ClientName: "events-test",
		ListenPort: 0,
		StatePath:  filepath.Join(dir, "state.json"),
		Logger:     testLogger(),
	}
	e := New(cfg)
	e.RecordEvent("system", "info", "primero", "detalle uno")
	e.RecordEvent("connection", "warn", "segundo", "detalle dos")
	e.Close()

	e2 := New(cfg)
	defer e2.Close()
	page := e2.Events(EventQuery{})
	if page.Total != 2 {
		t.Fatalf("events after restart = %d, want 2", page.Total)
	}
	if page.Items[0].Title != "segundo" || page.Items[1].Title != "primero" {
		t.Fatalf("unexpected event order: %+v", page.Items)
	}
	e2.RecordEvent("system", "info", "tercero", "")
	if got := e2.Events(EventQuery{}).Items[0].ID; got <= page.Items[0].ID {
		t.Fatalf("event ID did not continue after restart: got %d, previous %d", got, page.Items[0].ID)
	}
}
