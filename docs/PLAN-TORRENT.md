# Plan de implementación — cliente BitTorrent

> Estado: **v1 implementada** (manager, persistencia, API, UI, detalle y
> descarga real verificada). Objetivo: integrar BitTorrent en la misma sección
> de Descargas de MuleZ, con magnet links y archivos `.torrent`.
>
> Implementado en `internal/torrent`: anacrolix/torrent, DHT/PEX/uTP,
> persistencia, pausa/reanudación, seeding opcional global y por torrent,
> selección individual de archivos persistente, límites, blocklist, snapshots
> de archivos/peers/trackers, anuncios propios de tracker HTTP/UDP con estado
> real e historial gráfico de velocidad. Pendiente de fases posteriores:
> métricas históricas persistentes y selección de prioridades por rango.

## 1. Decisión de base

Usaremos **`github.com/anacrolix/torrent`** como motor.

- Licencia: **MPL-2.0**.
- Uso previsto: dependencia embebida en el daemon Go.
- Cualquier modificación de ficheros de la librería se publicará en GitHub.
- Mantendremos un `THIRD_PARTY_NOTICES.md` y el aviso de licencia original.
- Si se mantiene un fork, se declarará con `replace` en `go.mod` y se enlazará
  el repositorio público del fork.

La librería requiere Go 1.26 o superior; MuleZ usa actualmente Go 1.27.

## 2. Principio de integración

No se mete un torrent dentro de `engine.Download`. El motor eD2k/Kad sigue
siendo dueño de su modelo; BitTorrent tendrá un manager propio.

```
cmd/mulezd
  ├── engine (eD2k/Kad)
  ├── torrent.Manager
  ├── webdl.Manager (plan separado)
  └── api (compone snapshots de todos los managers)
```

### Identidad común

Cada transferencia tendrá un ID estable y un tipo de red:

```text
ed2k:<hash-md4-32>
torrent:<infohash-40>
web:<id-local>
```

La UI usará `id` para pausar, reanudar, quitar y abrir el detalle; no usará
`hash` para acciones genéricas.

### Representación de un torrent

Para v1:

- un torrent = **una fila** en Descargas,
- progreso agregado de todos sus archivos,
- todos los archivos seleccionados,
- el detalle muestra archivos, piezas, peers y trackers.

La selección individual de archivos queda para una fase posterior.

## 3. Paquete `internal/torrent`

Interfaz pública propuesta:

```go
type Manager interface {
    Start(context.Context) error
    Close() error

    AddMagnet(ctx context.Context, uri, dir string) (Snapshot, error)
    AddTorrentFile(ctx context.Context, path, dir string) (Snapshot, error)

    Pause(id string) error
    Resume(id string) error
    Remove(id string, deleteFiles bool) error

    List() []Snapshot
    Get(id string) (Snapshot, error)
    Files(id string) ([]FileSnapshot, error)
    Peers(id string) ([]PeerSnapshot, error)
    Trackers(id string) ([]TrackerSnapshot, error)
}
```

`Snapshot` debe contener, como mínimo:

```go
type Snapshot struct {
    ID        string
    Network   string // "Torrent"
    Name      string
    Size      uint64
    Done      uint64
    State     string
    Error     string
    Speed     uint64
    Uploaded  uint64
    Ratio     float64
    Peers     int
    Seeds     int
    Files     int
    AddedAt   time.Time
    Path      string
}
```

Estados normalizados:

```text
queued, fetching_metadata, downloading, verifying, complete, paused, error
```

## 4. Configuración

Campos nuevos en `settings.Settings`:

```go
TorrentEnabled       bool
TorrentDownloadDir   string
TorrentListenPort    int
TorrentDHT           bool
TorrentPEX           bool
TorrentUTP           bool
TorrentSeed          bool
TorrentMaxPeers      int
TorrentDownloadKBps  int
TorrentUploadKBps    int
TorrentIPFilterPath  string
```

Valores iniciales seguros:

- torrents desactivados hasta que el usuario los active,
- DHT activado, PEX activado,
- uTP activado,
- seeding desactivado,
- sin límites de velocidad por defecto,
- puerto dedicado distinto de 12000/12003.

Configuración del cliente:

```go
cfg := torrent.NewDefaultClientConfig()
cfg.DataDir = torrentDataDir
cfg.ListenPort = settings.TorrentListenPort
cfg.NoDHT = !settings.TorrentDHT
cfg.DisablePEX = !settings.TorrentPEX
cfg.DisableUTP = !settings.TorrentUTP
cfg.Seed = settings.TorrentSeed
cfg.NoUpload = !settings.TorrentSeed
cfg.ExtendedHandshakeClientVersion = "MuleZ/" + version.Version
```

Nota: `DownloadRateLimiter` de anacrolix no está pensado para cambiarse en
caliente. Si el usuario cambia el límite, se reiniciará el cliente torrent o se
pedirá reinicio del daemon.

## 5. Persistencia

Guardar estado de alto nivel en el `state.json` de MuleZ:

```json
{
  "id": "torrent:...",
  "magnet": "magnet:?xt=urn:btih:...",
  "torrent_file": "data/torrents/<infohash>.torrent",
  "dir": "/downloads/torrents",
  "paused": false,
  "seed": true,
  "added_at": "..."
}
```

Además:

- guardar el `.torrent` original o el metainfo obtenido del magnet,
- dejar que anacrolix gestione las piezas y su almacenamiento,
- al arrancar, reañadir los torrents guardados,
- recuperar pausa/seeding antes de anunciar,
- no borrar datos parciales sin confirmación del usuario.

## 6. API

Endpoints nuevos:

```text
POST   /api/torrents                 JSON: {"magnet":"...","dir":"..."}
POST   /api/torrents/file            multipart: .torrent
GET    /api/torrents                 lista
GET    /api/torrents/{id}            detalle
GET    /api/torrents/{id}/files      archivos
GET    /api/torrents/{id}/peers      peers
GET    /api/torrents/{id}/trackers   trackers
POST   /api/torrents/{id}/pause
POST   /api/torrents/{id}/resume
DELETE /api/torrents/{id}?delete_files=0|1
```

`GET /api/downloads` devolverá la unión de eD2k/Kad + torrents + WEB con el
modelo común de transferencia.

Validaciones de entrada:

- magnet con `xt=urn:btih` válido,
- `.torrent` limitado a 10 MB,
- límite de archivos y piezas,
- rechazar rutas absolutas, `..`, symlinks y nombres vacíos,
- rechazar `file://` y esquemas no HTTP(S) en fuentes,
- validar que el destino queda dentro de la carpeta de descargas.

## 7. UI

### Añadir

En el modal actual:

- pestaña **eD2k / Kad** (lo existente),
- pestaña **Torrent**:
  - campo magnet,
  - selector de `.torrent`,
  - carpeta de destino.

### Lista de Descargas

La tabla ya tiene columna Red. Añadir:

- etiqueta `Torrent`,
- progreso agregado,
- velocidad de bajada/subida,
- peers/seeds,
- estado,
- acciones pausar/reanudar/quitar.

### Detalle

El modal de detalle debe adaptarse por red. Para torrents:

- Resumen: tamaño, progreso, velocidad, ratio, estado.
- Archivos: nombre, tamaño, progreso, seleccionado.
- Peers: dirección, cliente, progreso, velocidad.
- Trackers: URL, estado, última respuesta.
- Actividad.

## 8. Eventos y SSE

- El manager emite cambios de estado agrupados cada 1–2 segundos.
- La API los mezcla con los snapshots de eD2k.
- No emitir un evento por bloque/pieza.
- Errores de tracker, DHT, disco y metadata se registran como eventos de
  MuleZ.

## 9. Seguridad y robustez

- Límite de tamaño del `.torrent` y del metainfo de magnet.
- Límite de número de archivos y piezas.
- Saneado de nombres y comprobación de traversal.
- Límite de disco y comprobación de espacio.
- DHT, PEX, uTP y UPnP configurables.
- IP blocklist opcional.
- No seeding por defecto.
- Timeout de obtención de metadata.
- Cierre ordenado del cliente al parar el daemon.
- Evitar conflicto de puertos con eD2k/Kad.

## 10. Fases

### Fase 0 — Spike

- Añadir dependencia.
- Probar magnet y `.torrent` reales.
- Verificar descarga, reinicio y convivencia de puertos.

**Aceptación:** descarga completa de un torrent de prueba desde consola.

### Fase 1 — Manager y persistencia

- `internal/torrent`.
- Configuración.
- Alta/baja/pausa/resume.
- Persistencia y restauración.

**Aceptación:** reiniciar el daemon conserva torrents y progreso.

### Fase 2 — API y modelo común

- Endpoints.
- `TransferSnapshot` común.
- Merge en `/api/downloads`.

**Aceptación:** la API devuelve eD2k y torrents con IDs estables.

### Fase 3 — UI de alta y lista

- Pestaña Torrent en el modal.
- Subida de `.torrent`.
- Fila, red, progreso, acciones.

**Aceptación:** añadir magnet y `.torrent` desde la web y ver progreso.

### Fase 4 — Detalle y seeding

- Archivos, peers, trackers.
- Ratio y seeding.
- Límites de velocidad.
- Eventos SSE.

**Aceptación:** detalle completo y seeding controlado.

### Fase 5 — Hardening

- Path traversal, límites, blocklist.
- Tests de integración con dos clientes.
- Soak test y revisión de licencia.

**Aceptación:** `go test -race ./...` y descarga multiarchivo estable.

## 11. Tests mínimos

- Unitarios de snapshots y estados.
- Magnet inválido y `.torrent` corrupto.
- Torrent de un archivo y multiarchivo.
- Pausa/reanudación.
- Reinicio con progreso parcial.
- Path traversal.
- Límites de tamaño y piezas.
- Integración seeder/leecher con anacrolix.
- Conflicto de puertos con eD2k.

## 12. Riesgos

| Riesgo | Mitigación |
|---|---|
| Dependencia grande y cambiante | encapsular en `internal/torrent` |
| MPL-2.0 | avisos, publicación de modificaciones y fork declarado |
| Puerto/DHT comparte socket | puerto dedicado y configuración explícita |
| Límite de bajada no dinámico | reiniciar cliente torrent al cambiarlo |
| Torrents multiarchivo | una fila agregada en v1 |
| SSRF de trackers/WebSeeds | validar y limitar URLs salientes |
| Consumo de disco | cuota, espacio libre y límites de metadata |

## 13. Fuera de alcance inicial

- prioridades por rango de archivos,
- streaming/seek en la web,
- WebTorrent en navegador,
- seeding privado con ratio avanzado,
- IPv6 específico,
- UPnP automático.
