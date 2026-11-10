# Plan de implementación — descargas directas por URL

> Estado: diseño. Objetivo: pegar una URL HTTP/HTTPS y descargarla usando la
> misma sección de Descargas, el mismo modelo de transferencias y la misma UI.

## 1. Alcance

v1:

- HTTP y HTTPS.
- Redirecciones.
- `Content-Length` y `Content-Disposition`.
- Reanudación con `Range` si el servidor la soporta.
- Nombre de archivo deducido de la URL o de la cabecera.
- Pausa, reanudación, borrado y reintento.
- Persistencia tras reiniciar.
- Límite de velocidad.
- Barra de progreso y velocidad integradas en la tabla actual.

Fuera de v1:

- FTP/SFTP,
- autenticación compleja,
- cookies de navegador,
- descarga de páginas con enlaces,
- metalinks,
- descarga por trozos paralelos,
- checksum obligatorio.

## 2. Decisión técnica

No hace falta una librería externa para v1: `net/http` de la biblioteca estándar
cubre HTTP, HTTPS, redirecciones, `Range`, timeouts y TLS.

Se creará un manager independiente:

```
internal/webdl
```

El motor eD2k no se toca. La API compone los snapshots de eD2k, torrents y WEB.

### Identidad

```text
web:<uuid-o-hash-local>
```

La red será `WEB`, que ya está contemplada por `normalizeNetwork`.

### Representación

Una URL = una fila en Descargas.

```go
type Snapshot struct {
    ID        string
    Network   string // "WEB"
    Name      string
    URL       string
    FinalURL  string
    Size      uint64
    Done      uint64
    State     string
    Error     string
    Speed     uint64
    ETag      string
    LastModified string
    Resumable bool
    AddedAt   time.Time
    Path      string
}
```

Estados:

```text
queued, resolving, downloading, verifying, complete, paused, error
```

## 3. Flujo de descarga

1. Validar URL y esquema.
2. Resolver nombre de archivo:
   - `Content-Disposition: filename*` / `filename`,
   - último segmento de la URL,
   - fallback `download-<timestamp>.bin`.
3. Sanear el nombre y comprobar que queda dentro de la carpeta.
4. Hacer `HEAD` o un `GET` con `Range: bytes=0-0` para conocer:
   - tamaño,
   - `Accept-Ranges`,
   - `ETag` / `Last-Modified`.
5. Si hay `.part` y metadatos compatibles, pedir `Range: bytes=<done>-`.
6. Escribir con `io.CopyBuffer` en el `.part`.
7. Actualizar progreso con throttle de UI (por ejemplo, cada 250 ms).
8. Al terminar:
   - verificar tamaño si se conoce,
   - renombrar `.part` al nombre final de forma atómica,
   - guardar estado completo.

Si el servidor responde `200` a una petición `Range`, se reinicia el archivo. Si
responde `206`, se continúa. `416` se trata como archivo ya completo o metadata
inválida.

## 4. Persistencia

Estado de alto nivel en `state.json`:

```json
{
  "id": "web:...",
  "url": "https://example.com/file.iso",
  "final_url": "https://cdn.example.com/file.iso",
  "dir": "/downloads",
  "file": "file.iso",
  "part": "file.iso.part",
  "size": 1234,
  "done": 500,
  "etag": "\"abc\"",
  "last_modified": "...",
  "resumable": true,
  "paused": false,
  "added_at": "..."
}
```

Ficheros:

- `<nombre>.part` para datos,
- `<nombre>.part.json` para metadatos de reanudación,
- rename atómico al completar.

## 5. API

```text
POST   /api/url-downloads             JSON: {"url":"...","dir":"...","filename":"..."}
GET    /api/url-downloads             lista
GET    /api/url-downloads/{id}        detalle
POST   /api/url-downloads/{id}/pause
POST   /api/url-downloads/{id}/resume
POST   /api/url-downloads/{id}/retry
DELETE /api/url-downloads/{id}?delete_files=0|1
```

`GET /api/downloads` devuelve la unión de eD2k + torrents + WEB.

Validaciones:

- solo `http` y `https`,
- URL con host y sin credenciales embebidas,
- límite de longitud,
- nombre de archivo saneado,
- destino dentro de la carpeta configurada,
- tamaño máximo configurable.

## 6. UI

### Añadir

En el modal actual, tercera pestaña:

- **URL directa**,
- campo URL,
- carpeta de destino,
- nombre opcional.

### Lista

La fila usa la etiqueta `WEB` y muestra:

- nombre,
- progreso,
- velocidad,
- estado,
- acciones pausar/reanudar/quitar.

### Detalle

- Resumen: URL original, URL final, tamaño, progreso, velocidad.
- HTTP: estado, `ETag`, `Last-Modified`, `Accept-Ranges`.
- Archivo: ruta `.part`, ruta final, bytes.
- Actividad/errores.

## 7. Seguridad

Una descarga por URL es una petición saliente controlada por el usuario. Hay
que evitar SSRF y abusos:

- bloquear por defecto:
  - loopback (`127.0.0.0/8`, `::1`),
  - redes privadas (`10/8`, `172.16/12`, `192.168/16`),
  - link-local (`169.254/16`, `fe80::/10`),
  - multicast y unspecified.
- impedir `file://`, `gopher://`, `ftp://` y esquemas desconocidos.
- validar también la URL final tras redirecciones.
- no reenviar cabeceras de autenticación a otro host.
- TLS verificado por defecto.
- límite de redirecciones.
- timeout de conexión, cabeceras y lectura.
- límite de tamaño de descarga.
- no seguir `Content-Disposition` con rutas absolutas.
- no permitir escritura fuera de la carpeta de descargas.

Si en el futuro se permite descargar desde la LAN, será una opción explícita
por descarga o global.

## 8. Límites y concurrencia

- Número máximo de descargas simultáneas configurable.
- Una goroutine por descarga activa.
- Cola FIFO para las que esperan.
- Límite global de bajada con token bucket compartido.
- Pausa: cancelar contexto y cerrar respuesta; conservar `.part`.
- Reanudar: validar metadatos y lanzar `Range`.
- Reintento con backoff exponencial y jitter.
- No reintentar errores 4xx permanentes.

## 9. Tests

- `httptest.Server` con:
  - `Content-Length`,
  - `Content-Disposition`,
  - redirecciones,
  - `Range` y `206`,
  - `416`,
  - servidor que ignora `Range`,
  - corte de conexión y reanudación.
- Nombre de archivo con caracteres peligrosos.
- URL a localhost/red privada rechazada.
- Redirección a red privada rechazada.
- Pausa y reanudación.
- Reinicio del daemon con `.part` parcial.
- Límite de velocidad.
- `go test -race ./...`.

## 10. Fases

### Fase 0 — Spike

- `net/http` con `Range`, progreso y `.part`.
- Probar un servidor local y una URL real.

**Aceptación:** descargar y reanudar un archivo por consola.

### Fase 1 — Manager

- `internal/webdl`.
- Estados, pausa, resume, remove.
- Persistencia y restauración.
- Límite de velocidad.

**Aceptación:** reiniciar conserva la descarga y continúa desde `.part`.

### Fase 2 — API y modelo común

- Endpoints.
- Snapshot común con red `WEB`.
- Merge en `/api/downloads`.

**Aceptación:** la API lista URLs junto a eD2k y torrents.

### Fase 3 — UI

- Pestaña URL en el modal.
- Fila con etiqueta WEB.
- Detalle HTTP.
- Acciones.

**Aceptación:** pegar una URL desde la web y ver la descarga completarse.

### Fase 4 — Hardening

- SSRF, redirecciones, límites, timeouts.
- Tests de reanudación y errores.
- Soak test.

**Aceptación:** `go test -race ./...` y descarga estable con cortes.

## 11. Riesgos

| Riesgo | Mitigación |
|---|---|
| SSRF | bloquear rangos privados y validar redirecciones |
| Servidores sin `Range` | reiniciar descarga, marcar no reanudable |
| Nombre malicioso | sanear y confinar a la carpeta |
| Tamaño desconocido | mostrar progreso indeterminado y límite máximo |
| Muchas descargas | cola y máximo concurrente |
| Cambio de ETag | invalidar `.part` y reiniciar |
| Timeout lento | deadlines y cancelación por contexto |

## 12. No objetivos iniciales

- descarga paralela por rangos,
- reanudación basada en checksum,
- autenticación con cookies,
- proxies por descarga,
- descarga de HLS/DASH,
- extracción automática de enlaces.
