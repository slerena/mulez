package engine

import (
	"fmt"
	"net"
	"testing"
	"time"

	"mulez/internal/hash"
)

func TestNoisyDebugEventsAreFiltered(t *testing.T) {
	noisy := []string{
		"Kad packet", "Kad find-node response", "Kad search response for unknown target",
		"Kad source request sent plain", "Kad publish response", "found sources raw", "server packet",
	}
	for _, msg := range noisy {
		if !noisyDebugEvent(msg) {
			t.Fatalf("%q debería filtrarse", msg)
		}
	}
	if noisyDebugEvent("Kad nodes loaded") {
		t.Fatal("un evento informativo no debe filtrarse")
	}
}

func TestRetryDelayGrowsAndCaps(t *testing.T) {
	prev := time.Duration(0)
	for i := 0; i < 10; i++ {
		d := retryDelay(i)
		if d < prev {
			t.Fatalf("retroceso en %d: %s < %s", i, d, prev)
		}
		prev = d
	}
	if retryDelay(10) != 15*time.Minute {
		t.Fatalf("tope = %s", retryDelay(10))
	}
}

func TestFillWorkersSkipsCoolingDownSources(t *testing.T) {
	dir := t.TempDir()
	e := New(Config{ClientName: "cooldown", TempDir: dir, DownloadDir: dir, Logger: testLogger()})
	h := hash.Sum([]byte("cooldown-file"))
	d := &Download{
		Hash: h, Name: "cooldown.bin", Size: 100, Dir: dir, TempDir: dir,
		State: DownloadError, Parts: make([]bool, 1), claims: make([]bool, 1),
		Sources: []string{"203.0.113.10:4662", "203.0.113.11:4662"},
	}
	e.markSourceDown("203.0.113.10:4662", &net.OpError{Op: "dial", Err: errTimeout{}})
	e.markSourceDown("203.0.113.11:4662", &net.OpError{Op: "dial", Err: errTimeout{}})
	e.fillWorkers(d)
	d.mu.RLock()
	active, next, started := d.activeWorkers, d.nextSource, d.started
	d.mu.RUnlock()
	if active != 0 || next != len(d.Sources) || started {
		t.Fatalf("cooled sources should be skipped: active=%d next=%d started=%v", active, next, started)
	}
}

func TestSourceCooldown(t *testing.T) {
	e := testServerEngine(t)
	addr := "203.0.113.10:4662"
	if e.sourceCoolingDown(addr) {
		t.Fatal("no debería estar en cuarentena")
	}
	e.markSourceDown(addr, &net.OpError{Op: "dial", Err: errTimeout{}})
	if !e.sourceCoolingDown(addr) {
		t.Fatal("debería estar en cuarentena")
	}
	e.clearSourceDown(addr)
	if e.sourceCoolingDown(addr) {
		t.Fatal("la cuarentena debería haberse limpiado")
	}
}

type errTimeout struct{}

func (errTimeout) Error() string   { return "i/o timeout" }
func (errTimeout) Timeout() bool   { return true }
func (errTimeout) Temporary() bool { return true }

func TestCheckStalledThrottlesEvents(t *testing.T) {
	e := testServerEngine(t)
	h := hash.Sum([]byte("stalled"))
	d := &Download{
		Hash: h, Name: "stalled.bin", Size: 100, State: DownloadConnecting,
		Parts: []bool{false}, started: true,
	}
	e.mu.Lock()
	e.downloads[h] = d
	e.downloadOrder = append(e.downloadOrder, h)
	e.mu.Unlock()

	e.checkStalled(d)
	e.checkStalled(d)

	e.eventMu.Lock()
	count := 0
	for _, ev := range e.events {
		if ev.Title == "Descarga sin fuentes alcanzables" {
			count++
		}
	}
	e.eventMu.Unlock()
	if count != 1 {
		t.Fatalf("eventos = %d, se esperaba 1", count)
	}
}

func TestAddSourcesCapsAndDeduplicates(t *testing.T) {
	e := testServerEngine(t)
	h := hash.Sum([]byte("cap"))
	d := &Download{
		Hash: h, Name: "cap.bin", Size: 100, State: DownloadPaused,
		Parts: []bool{false}, paused: true,
	}
	e.mu.Lock()
	e.downloads[h] = d
	e.downloadOrder = append(e.downloadOrder, h)
	e.mu.Unlock()

	addrs := make([]string, 0, 200)
	for i := 0; i < 200; i++ {
		addrs = append(addrs, fmt.Sprintf("10.0.%d.%d:4662", i/250, i%250+1))
	}
	e.addSources(d, addrs)
	d.mu.RLock()
	first := len(d.Sources)
	unique := map[string]bool{}
	for _, addr := range d.Sources {
		unique[addr] = true
	}
	d.mu.RUnlock()
	if first != maxSourcesPerDownload || len(unique) != first {
		t.Fatalf("fuentes = %d, únicas = %d", first, len(unique))
	}
	e.addSources(d, append(addrs, "10.9.9.9:4662"))
	d.mu.RLock()
	second := len(d.Sources)
	d.mu.RUnlock()
	if second != first {
		t.Fatalf("el tope no se respetó: %d -> %d", first, second)
	}
}

func TestGetSourcesIsThrottled(t *testing.T) {
	e := testServerEngine(t)
	h := hash.Sum([]byte("throttle"))
	if err := e.GetSources(h, 100); err == nil {
		t.Fatal("sin servidor debería devolver error")
	}
	if err := e.GetSources(h, 100); err != nil {
		t.Fatalf("la segunda petición debería estar limitada, err=%v", err)
	}
}

func TestDebugLogsAreNotRecordedAsEvents(t *testing.T) {
	e := testServerEngine(t)
	e.log.Debug("recv part chunk", "part", 1)
	e.log.Debug("request parts", "part", 1)
	if len(e.events) != 0 {
		t.Fatalf("los logs debug no deben guardarse: %+v", e.events)
	}
	e.log.Warn("fallo de prueba")
	if len(e.events) != 1 || e.events[0].Title != "fallo de prueba" {
		t.Fatalf("el aviso sí debe guardarse: %+v", e.events)
	}
}

func TestAutoRetryKeepsBackoffAndManualResets(t *testing.T) {
	e := testServerEngine(t)
	h := hash.Sum([]byte("backoff"))
	d := &Download{Hash: h, Name: "backoff.bin", Size: 100, State: DownloadError, retryCount: 4, Parts: []bool{false}, Dir: e.cfg.DownloadDir, TempDir: e.cfg.TempDir}
	e.mu.Lock()
	e.downloads[h] = d
	e.downloadOrder = append(e.downloadOrder, h)
	e.mu.Unlock()

	e.autoRetry(h)
	d.mu.RLock()
	count, state := d.retryCount, d.State
	d.mu.RUnlock()
	if count != 4 {
		t.Fatalf("el reintento automático reinició el backoff: %d", count)
	}
	if state != DownloadQueued {
		t.Fatalf("estado tras autoRetry = %s", state)
	}
	if err := e.RetryDownload(h); err != nil {
		t.Fatal(err)
	}
	d.mu.RLock()
	count = d.retryCount
	d.mu.RUnlock()
	if count != 0 {
		t.Fatalf("el reintento manual debe reiniciar el backoff: %d", count)
	}
}
