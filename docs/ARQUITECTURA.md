# Arquitectura propuesta — MuleZ

> Nombre provisional. Objetivo: cliente eD2k/Kad en Go, multiplataforma
> (macOS primero, luego Linux/Windows), con un núcleo separado de la UI.

## 1. Principios

1. **El motor no sabe de UI.** Expone eventos y una API de control; la UI es un
   consumidor.
2. **Actores, no locks globales.** Cada subsistema con estado mutable tiene un
   goroutine dueño y recibe mensajes tipados.
3. **Todo lo que entra por la red es hostil.** Validar tamaños, límites y
   rangos antes de asignar memoria o tocar disco.
4. **Verificar antes de publicar.** Un archivo solo se comparte cuando su hash
   completo coincide.
5. **Respetar la red.** Intervalos de reask, colas justas, límites de
   publicación y de conexiones.
6. **Abstracciones para testear.** Red, reloj y disco detrás de interfaces, con
   implementaciones falsas para tests.
7. **Persistencia atómica.** `.part.met` y base de datos se escriben con
   temporal + rename; nunca dejar estado a medias.

## 2. Vista de componentes

```
┌──────────────────────────────────────────────────────────────┐
│                         UI / CLI / API                       │
│   Fyne (macOS/Linux/Windows) · TUI · HTTP/JSON · bandeja     │
└───────────────▲──────────────────────────────┬───────────────┘
                │ eventos / snapshots          │ comandos
┌───────────────┴──────────────────────────────▼───────────────┐
│                          Engine                              │
│  downloads · uploads · sources · servers · identity · config │
│  scheduler · publish · stats · event bus                     │
└───▲───────────▲────────────▲────────────▲────────────▲───────┘
    │           │            │            │            │
┌───┴───┐ ┌─────┴─────┐ ┌────┴────┐ ┌─────┴─────┐ ┌────┴─────┐
│Server │ │  Peer     │ │  Kad    │ │  Disk     │ │ Listener │
│Session│ │  Session  │ │  Node   │ │  Workers  │ │  TCP/UDP │
└───┬───┘ └─────┬─────┘ └────┬────┘ └─────┬─────┘ └────┬─────┘
    │           │            │            │            │
   TCP         TCP/UDP       UDP          files        sockets
```

## 3. Paquetes

```
mulez/
  cmd/
    mulez/              # daemon + CLI (y opcionalmente UI)
    mulez-gui/          # app Fyne (si se separa)
  internal/
    wire/                # framing, tags, compresión, buffers
    ed2k/                # opcodes y constantes del protocolo
    kad/                 # DHT: routing, lookup, publish, index
    link/                # parser de ed2k://
    hash/                # MD4, partes, AICH (fase 3)
    identity/            # user hash, client ID, Secure Ident (fase 3)
    server/              # sesión con servidor, login, search, sources
    peer/                # handshake y sesión peer-peer
    transfer/            # descarga: partes, bloques, verificación
    upload/              # cola y servicio de subida
    source/              # fuentes, reask, dead sources
    engine/              # actor raíz, scheduler, eventos
    store/               # SQLite/bbolt, .part.met, server.met, nodes.dat
    netx/                # dialer, listener, rate limit, IP filter, NAT
    config/              # preferencias y migraciones
    event/               # bus de eventos y snapshots
  pkg/
    mulez/              # API pública para incrustar el motor
  docs/
  testdata/              # paquetes capturados, vectores de hash
```

Regla de dependencias: `wire`, `ed2k`, `link`, `hash` no importan nada del
resto. `server`, `peer`, `transfer`, `upload`, `kad` dependen de `wire` y de
interfaces de `netx`/`store`. `engine` los compone. La UI solo depende de
`pkg/mulez` y `event`.

## 4. Modelo de actores

### Engine

Dueño de:

- lista de descargas y su estado;
- lista de subidas y cola;
- fuentes por archivo;
- servidores conocidos y conexión actual;
- identidad (user hash, client ID, puertos);
- configuración en caliente;
- scheduler (ticks de 1 s).

Recibe mensajes:

```go
type Msg interface{ isMsg() }

type AddDownload struct{ Link string; Dir string }
type PauseDownload struct{ Hash Hash }
type ResumeDownload struct{ Hash Hash }
type RemoveDownload struct{ Hash Hash; DeleteFiles bool }
type AddSource struct{ Hash Hash; Source Source }
type PeerConnected struct{ Peer *peer.Session }
type PeerEvent struct{ ... }
type ServerEvent struct{ ... }
type Tick struct{ Now time.Time }
```

No comparte mapas con nadie: las consultas de la UI se responden con snapshots
inmutables.

### ServerSession

Un goroutine por servidor conectado. Estados:

```
Disconnected -> Dialing -> Connected -> LoggingIn -> Online -> Closing
```

Responsabilidades:

- construir y enviar `OP_LOGINREQUEST`;
- procesar `OP_IDCHANGE`, `OP_SERVERIDENT`, `OP_SERVERSTATUS`;
- búsquedas TCP;
- peticiones de fuentes;
- publicación de archivos con pacing;
- keepalive / reconexión.

### PeerSession

Un goroutine por conexión TCP (entrante o saliente). Estados:

```
New -> Dialing -> Handshaking -> HelloDone -> FileRequested
    -> PartStatus -> Hashset -> Queued -> Uploading -> Downloading
    -> Complete / Failed / Closed
```

Responsabilidades:

- hello / hello answer / eMule info;
- petición de nombre, estado de partes y hashset;
- petición de slot y gestión de cola;
- peticiones de bloques (máx. 3 por paquete, sin cruzar parte);
- recepción y validación de bloques;
- source exchange;
- timeouts y desconexión.

El `PeerSession` no escribe directamente el archivo: envía bloques al
`DiskWorker` del archivo y espera confirmación. Así el disco lento no bloquea la
red.

### Transfer (descarga)

Estado por archivo:

```go
type PartState uint8
const (
    PartMissing PartState = iota
    PartRequested
    PartDownloading
    PartComplete
    PartCorrupt
)

type Transfer struct {
    Hash      Hash
    Size      uint64
    Name      string
    PartSize  uint64
    Parts     []PartState
    PartHash  []Hash
    FileHash  Hash
    Sources   map[PeerKey]*SourceState
    Blocks    BlockPicker
    Done      uint64
}
```

Invariantes:

- `Done` solo cuenta partes verificadas.
- Una parte `Complete` tiene su MD4 verificado.
- Una parte `Corrupt` se puede volver a pedir; se registra el peer que la envió.
- El archivo final solo se renombra cuando el hash completo coincide.

### UploadQueue

- Cola de espera FIFO con puntuación (créditos + tiempo).
- N slots (3–5).
- Un slot se concede con `OP_ACCEPTUPLOADREQ`.
- Rotación cada 10 MB o 15 min.
- `OP_OUTOFPARTREQS` al agotar los bloques solicitados.
- Límite de velocidad global y por peer.

Para “básico” se puede empezar con FIFO y 3 slots; la puntuación por créditos
llega en la fase 3.

### KadNode

- Routing table con k-buckets.
- Bootstrap desde `nodes.dat` y desde peers del hello.
- Lookups iterativos (`FIND_NODE`, `FIND_VALUE`).
- Índice local de keywords/fuentes (si publicamos).
- Firewall check y buddy (fase 4).

Kad puede empezar como **consumidor**: bootstrap, búsqueda de fuentes y
publicación mínima. No hace falta ser un nodo completo para descargar.

## 5. Flujo de una descarga

```
UI: AddDownload(link)
  -> Engine crea Transfer, valida link, crea .part
  -> Engine pide fuentes:
       - sources del link
       - servidor TCP (OP_GETSOURCES)
       - servidor UDP (OP_GLOBGETSOURCES)
       - source exchange de peers
       - Kad (fase 3)
  -> Engine ordena peers por probabilidad/velocidad
  -> PeerSession.connect()
      -> OP_HELLO / OP_HELLOANSWER / OP_EMULEINFO
      -> OP_REQUESTFILENAME / OP_REQFILENAMEANSWER
      -> OP_SETREQFILEID / OP_FILESTATUS
      -> OP_HASHSETREQUEST / OP_HASHSETANSWER (si falta)
      -> OP_STARTUPLOADREQ
      -> OP_ACCEPTUPLOADREQ
      -> OP_REQUESTPARTS (3 bloques)
      -> OP_SENDINGPART * N
      -> verificar parte
  -> Transfer completa -> verificar hash global -> rename -> evento
```

## 6. Flujo de una subida

```
Peer entrante -> Listener -> PeerSession
  -> hello
  -> OP_REQUESTFILENAME -> OP_REQFILENAMEANSWER
  -> OP_SETREQFILEID -> OP_FILESTATUS
  -> OP_HASHSETREQUEST -> OP_HASHSETANSWER
  -> OP_STARTUPLOADREQ -> UploadQueue
      -> si hay slot: OP_ACCEPTUPLOADREQ
      -> si no: OP_QUEUERANK / OP_QUEUERANKING
  -> OP_REQUESTPARTS -> leer del disco -> OP_SENDINGPART
```

## 7. Persistencia

### Base de datos

SQLite con `modernc.org/sqlite` (sin CGO) o `bbolt`. SQLite facilita consultas
y migraciones. Configuración:

- `SetMaxOpenConns(1)` (un solo escritor),
- `journal_mode=WAL`,
- `busy_timeout=5000`,
- `synchronous=NORMAL`.

Tablas mínimas:

```sql
files(hash BLOB PRIMARY KEY, name TEXT, size INTEGER, part_size INTEGER,
      status INTEGER, dir TEXT, added_at INTEGER, completed_at INTEGER)
parts(hash BLOB, idx INTEGER, state INTEGER, hash BLOB, PRIMARY KEY(hash, idx))
sources(hash BLOB, peer_key TEXT, ip BLOB, tcp_port INTEGER, udp_port INTEGER,
        user_hash BLOB, last_seen INTEGER, failures INTEGER,
        PRIMARY KEY(hash, peer_key))
servers(ip BLOB, port INTEGER, name TEXT, flags INTEGER, last_seen INTEGER,
        failures INTEGER, PRIMARY KEY(ip, port))
kad_nodes(id BLOB PRIMARY KEY, ip BLOB, udp_port INTEGER, tcp_port INTEGER,
          version INTEGER, last_seen INTEGER)
settings(key TEXT PRIMARY KEY, value BLOB)
```

### Archivos

- `.part`: archivo disperso del tamaño final. `Truncate(size)` y escritura por
  offset.
- `.part.met`: JSON versionado o binario compatible con eMule. Recomendación:
  JSON propio al principio (más fácil de depurar) y exportador/importador
  `.part.met` compatible después.
- `server.met`: binario 0xE0 (compatible).
- `nodes.dat`: binario Kad (compatible).
- `known.met`: catálogo de archivos compartidos (fase 2).

### Recuperación

Al arrancar:

1. Abrir DB.
2. Cargar descargas no completadas.
3. Verificar que `.part` existe y tiene el tamaño correcto.
4. Recontar partes completas (si falta, marcar como desconocidas).
5. Reanudar sin volver a hashear todo (salvo verificación explícita).

## 8. Red

### TCP

- Un `net.Listener` para peers (`:port`).
- `net.Dialer` con timeout (10–20 s), keepalive y `SO_REUSEADDR` en el listener.
- Límite de conexiones entrantes y salientes.
- Un reader y un writer por conexión; writer con cola acotada y prioridad para
  control.

### UDP

- Un socket UDP compartido para servidor + peer reask + Kad (o sockets
  separados por puerto).
- Demultiplexar por protocolo/opcode y por dirección.
- Validar que la respuesta viene del peer/servidor esperado.
- Rate limit para no amplificar tráfico.

### Rate limiting

- `golang.org/x/time/rate` con dos buckets globales (up/down) y opcional por
  peer.
- El límite cuenta bytes de payload + overhead de protocolo.
- El control (hello, cola) tiene prioridad sobre datos.

### IP filter

- Parsear `ipfilter.dat` (rangos CIDR y “start-end”) y `.gz`.
- Estructura ordenada por rango + búsqueda binaria; o un radix tree.
- Aplicar a conexiones entrantes, salientes y fuentes.

### NAT

- Fase 4: PCP, NAT-PMP, UPnP. Sin esto, muchos usuarios quedan en LowID.
- Escuchar en IPv4 e IPv6 (dual-stack) desde el diseño, aunque la v1 use IPv4.

## 9. UI

### Opción recomendada: daemon + API + UI fina

```
mulez daemon  <-- HTTP/JSON local o Unix socket -->  mulez-gui (Fyne)
                                                       mulez tui
                                                       scripts
```

Ventajas:

- el motor se prueba sin GUI;
- se puede ejecutar como servicio (sin sesión gráfica);
- la UI puede ser Fyne, web o TUI sin tocar el núcleo;
- multiplataforma real.

### Opción monolítica

Una sola app Fyne con el motor embebido. Es más simple para el usuario final,
pero mezcla ciclos de vida y dificulta el modo servicio. Si se elige, el motor
debe seguir corriendo en goroutines separadas y la UI nunca bloquearse.

### Recomendación

- **v1**: CLI/TUI + daemon con API local.
- **v2**: GUI Fyne que consume la API.
- macOS: menú nativo, bandeja, notificaciones; evitar `CenterOnScreen` (bug
  conocido de Fyne en macOS).
- Windows: `-H=windowsgui` y `CREATE_NO_WINDOW` si se lanzan subprocesos.
- Linux: empaquetar `.deb`/`.rpm`/AppImage.

## 10. Testing

### Unitarios

- `wire`: framing, tags, compresión, límites.
- `hash`: vectores MD4, archivo vacío, una parte, varias partes.
- `link`: links válidos/inválidos, `%7C`, sources, parthashes, AICH.
- `transfer`: block picker, endgame, corrupción, resume.
- `upload`: cola, slots, rotación.
- `kad`: distancia XOR, buckets, lookup con nodos falsos.

### Golden packets

- Guardar en `testdata/` paquetes reales capturados con `tcpdump` (anonimizados)
  y comparar bytes codificados/decodificados.
- Empezar por: login, IDCHANGE, hello, hello answer, request parts, sending
  part, hashset answer, search result.

### Fakes

- `fakenet`: conexiones en memoria con latencia y cortes.
- `fakeclock`: ticks controlados.
- `fakedisk`: errores de disco lleno, lecturas cortas, corrupción.
- `fakeserver`: servidor eD2k mínimo para login/búsqueda/fuentes.
- `fakepeer`: peer que sirve un archivo con partes buenas y corruptas.

### Interop

- aMule/eMule en una VM o contenedor.
- Descargar un archivo de prueba (dominio público) desde aMule.
- Que aMule descargue de nosotros.
- Probar con un peer que solo habla eD2k básico y con uno eMule extendido.
- Probar Kad con un nodo real y con `nodes.dat` sembrado.

### Fuzz

- `FuzzPacket`, `FuzzTag`, `FuzzLink`, `FuzzSearchTree`.
- Ejecutar `go test -fuzz` en CI durante un tiempo acotado.

### Carreras

- `go test -race ./...` en CI.
- Test de soak de 24 h con reconexiones, NAT, disco lleno y peers malos.

## 11. Seguridad

- **Validación de longitud** en cada lectura; nunca `make([]byte, n)` con `n`
  sin comprobar.
- **Límite de paquete** y de tags por paquete.
- **Timeouts** de conexión, handshake, lectura y escritura.
- **Saneamiento de nombres**: quitar `/`, `\`, `..`, caracteres de control,
  nombres reservados de Windows (`CON`, `NUL`, etc.).
- **Verificación de hash** antes de publicar y al completar.
- **Filtro de IP** y lista de peers baneados.
- **No ejecutar** archivos descargados ni abrir previews automáticamente.
- **No confiar en el nombre** que anuncia el peer: el hash manda.
- **Privacidad**: no enviar más datos de los necesarios; la red es pública.

## 12. Multiplataforma

- Go puro para el núcleo; sin CGO salvo la UI.
- SQLite puro Go (`modernc.org/sqlite`) para evitar CGO.
- Rutas con `filepath`, permisos `0600`/`0700` para datos sensibles.
- macOS: `.app` + DMG, firma ad-hoc o Developer ID, notarización si se
  distribuye fuera de la App Store.
- Windows: icono, instalador NSIS, `%APPDATA%`, evitar consolas.
- Linux: `.deb`/`.rpm`/AppImage, systemd user service.
- Tests en las tres plataformas en CI (GitHub Actions o GitLab CI).

## 13. Licencia

Opciones:

- **GPL-2.0-or-later**: si se copia o traduce código de aMule/eMule. Es la
  licencia del ecosistema y evita dudas.
- **MIT/Apache-2.0**: si se hace clean-room a partir de especificación y pruebas
  de interop. Es posible, pero hay que ser disciplinado: no copiar código GPL,
  no traducir función por función.

Recomendación: decidir antes de escribir código y dejar constancia en
`LICENSE` y en la cabecera de los ficheros. Si hay prisa por reaprovechar
goed2k/Kelpie (MIT), se puede mantener MIT con atribución.
