# MuleZ

Cliente P2P compatible con las redes **eD2k**, **Kad** y **BitTorrent**,
escrito en Go y multiplataforma (macOS, Linux y Windows).

> Estado: **M1b avanzado + BitTorrent + web autenticada**. Hay daemon + web UI
> con login, eD2k HighID/LowID, búsqueda TCP/UDP, Kad con publicación,
> keyword y fuentes, descarga por partes verificadas, subida y BitTorrent con
> magnet, `.torrent`, DHT/PEX/uTP, pausa/reanudación y persistencia.

## Web, autenticación y ajustes

`mulezd` sirve la web en `-api` (por defecto `0.0.0.0:8080`). La web y la API
están protegidas por usuario y contraseña; solo `/login`, los estáticos y
`/api/health` son públicos.

- Contraseñas con **Argon2id**, sal aleatoria y archivo `auth.json` con permisos
  `0600`.
- **Multiusuario** con dos perfiles:
  - **Administrador:** todo, incluidos ajustes, servidores, compartición, Kad y
    gestión de usuarios.
  - **Normal:** inicio de sesión, búsqueda, descargas, torrents, archivos
    (consulta/descarga) y eventos; no puede cambiar ajustes, usuarios,
    compartición, servidores ni operaciones destructivas del gestor de archivos.
- Sesiones en memoria, cookie `HttpOnly`, `SameSite=Strict` y `Secure`
  obligatoriamente porque la web siempre se sirve por HTTPS.
- Límite de intentos fallidos por IP + usuario.
- Los ajustes de red, descargas, interfaz, TLS y cuenta se cambian desde la web
  y se guardan en el `settings.json` interno. No hace falta editar ficheros a
  mano.
- La interfaz conserva algunos controles del mockup (límites de velocidad,
  autoarranque, notificaciones) que todavía no están aplicados en el motor.
- Los cambios de puertos, dirección de escucha, TLS y dirección de la web se
  guardan, pero requieren reiniciar el daemon; la web lo indica.

En el primer arranque se genera una contraseña aleatoria y se imprime **una
vez** en stderr. Cámbiala desde **Ajustes → Cuenta web** o por CLI. En
**Ajustes → Usuarios web** un administrador puede crear usuarios, cambiarles el
perfil o eliminarlos.

```sh
mulezd -set-password -data ./data
# o sin terminal interactiva:
printf 'NuevaContraseña-123' | mulezd -set-password -password-stdin -data ./data
```

El cambio por CLI se aplica en el siguiente login **sin reiniciar** el daemon.

### Exposición pública

La web **siempre** arranca con TLS. Si no configuras un certificado, MuleZ crea
uno autofirmado en `<data>/tls/` y lo reutiliza en los siguientes arranques:

```text
https://192.0.2.10:8080/
```

El navegador mostrará un aviso de certificado no confiable la primera vez;
es normal con un autofirmado. Para usar uno propio, pon `tls_cert` y `tls_key`
en **Ajustes → Servicio** y reinicia. El servidor HTTP en claro no existe: no
hay fallback sin TLS.

## Arranque rápido (local)

```sh
# Terminal 1: red eD2k falsa (servidor + peer + archivo de prueba)
go run ./cmd/mulez-fake

# Terminal 2: daemon
go run ./cmd/mulezd \
  -listen 0.0.0.0:12000 \
  -api 127.0.0.1:8080 \
  -server 127.0.0.1:4661 \
  -data ./data

# Navegador
open https://127.0.0.1:8080/
```

En la web puedes conectar, buscar el archivo de prueba y descargarlo. El
archivo aparece en `./data/downloads/`.

## Servidores eD2k

La lista de servidores se guarda en `state.json` y se refresca sola a los 30
segundos del arranque y cada 12 horas. Al conectar, MuleZ pide al servidor su
propia lista con `OP_GETSERVERLIST` y además descarga `server.met` desde siete
mirrors públicos (eMule Security, Peerates, ShortyPower, Sharing-Devils, Gypes,
Telemacore y Gruk) para poner nombre a las direcciones que solo llegan como
IP:puerto. En **Servidores → Buscar en la red** se puede forzar. Acepta tanto
el formato eMule (`0xE0`) como el antiguo eDonkey (`0x0E`). Los servidores
nuevos se añaden sin sobrescribir el nombre, ping o contadores de los que ya
existían; los que no responden a la identificación no se muestran.
Kad no distribuye listas de servidores: es una red sin servidores.

## Idiomas

La interfaz está disponible en **español e inglés**. El cambio se aplica al
instante (incluida la pantalla de acceso) y se guarda en `settings.json`; no
requiere reiniciar el daemon.

## Subtítulos

MuleZ puede buscar y descargar subtítulos para los vídeos de la carpeta de
descargas usando la API oficial de **OpenSubtitles**. La API key se configura en
**Ajustes → Subtítulos**; los idiomas preferidos por defecto son **ES** y
**EN** y se pueden marcar varios. Cualquier usuario autenticado puede buscar y
descargar subtítulos; la vista **Subtítulos** lista los vídeos, los idiomas que
ya tienen y los que faltan.

- Búsqueda por hash OpenSubtitles del vídeo y, como respaldo, por
  título/año/temporada/episodio extraídos del nombre.
- Se guardan junto al vídeo como `<vídeo>.<idioma>.srt` (UTF-8); no se
  sobrescribe un subtítulo existente sin confirmación.
- **Buscar faltantes** procesa los vídeos con idiomas pendientes.
- La opción de búsqueda automática revisa la biblioteca cada 2 minutos y
  descarga el mejor resultado para los idiomas preferidos (desactivada por
  defecto).

## Reproducir

La vista **Reproducir** (y el botón ▶ de **Archivos** y **Subtítulos**) abre un
reproductor HTML5 dentro de la web. Los vídeos compatibles con el navegador
(MP4 H.264/AAC, WebM) se sirven directamente con `Range`; los contenedores o
códecs no compatibles (MKV, AVI, AC3, HEVC…) se transcodifican bajo demanda a
**HLS** con `ffmpeg` en `server`, con caché en `<data>/player-cache`.
El reproductor usa `hls.js` (incluido en la web, sin CDN) para HLS en Chrome y
la reproducción nativa en Safari.

Al abrir un vídeo se cargan automáticamente los subtítulos existentes (SRT/ASS
convertidos a WebVTT), se elige el primer idioma preferido disponible y, si
faltan idiomas y hay API key de OpenSubtitles, se buscan y descargan en segundo
plano sin bloquear la reproducción. El selector del reproductor permite cambiar
de idioma o desactivarlos. Para el transcoding hace falta `ffmpeg` y `ffprobe`
en el `PATH` del daemon.

## Descargas

Sobre la tabla hay una gráfica de **throughput de red** (bajada y subida,
ventana de 2 minutos). Desde la tabla se puede pausar, reanudar, reintentar, copiar el
enlace eD2k y quitar la descarga. El diálogo de borrado es propio de la web e
incluye la opción de borrar también el archivo parcial o completado. Las
descargas pausadas se conservan en `state.json` y siguen pausadas al reiniciar.
Borrar un archivo desde **Archivos** elimina también su entrada de **Descargas**
y deja de compartirlo; al arrancar se limpian los completados cuyo archivo ya
no existe. Los peers que fallan entran en cuarentena temporal y los reintentos
de descargas sin fuentes usan espera creciente (30 s → 30 min) para no saturar
la red ni el registro de eventos. El historial solo guarda avisos, errores e
hitos del sistema; las trazas de paquetes van al log del daemon, nunca al
historial. La sección **Archivos** muestra además el espacio libre y total del
disco. El botón **Buscar alternativas** de cada
descarga fuerza una consulta de fuentes para ese hash y, si no hay ninguna,
busca en Kad otras copias con un nombre similar para añadirlas a descargas.

### Prioridad, créditos e identificación segura

Cada descarga eD2k tiene una **prioridad** (`Alta`, `Normal`, `Baja`) que se
elige al añadirla o en el detalle de la descarga. Los archivos de prioridad alta
abren más workers simultáneos; los de prioridad baja, menos.

MuleZ implementa **Secure User Identification (SUI)** de eMule:

- genera y guarda una clave RSA compatible (384 bits) en
  `<data>/secureident.key` (permisos `0600`),
- la anuncia en el hello y la usa en el handshake `OP_SECIDENTSTATE` /
  `OP_PUBLICKEY` / `OP_SIGNATURE`,
- guarda los créditos por peer (subido/descargado y clave pública) en
  `state.json`; los peers que más nos han subido respecto a lo que les hemos
  subido ganan prioridad en la cola de subida, y una identidad verificada desde
  otra IP no puede heredar créditos ajenos.

La lista de archivos compartidos se vuelve a ofrecer al servidor eD2k cada
15 minutos además de al conectar y al cambiar la lista. Los bytes subidos de los
archivos compartidos escaneados del disco también se persisten en `state.json`.

## BitTorrent

BitTorrent está **desactivado por defecto**. Se activa en **Ajustes →
BitTorrent** y requiere reiniciar el daemon. El motor usa
[`anacrolix/torrent`](https://github.com/anacrolix/torrent) (MPL-2.0), con:

- magnet links y archivos `.torrent` (máximo 10 MB),
- DHT, PEX, uTP y seeding configurables; seeding apagado por defecto,
- carpeta de descarga propia y puerto distinto de eD2k (`51413` por defecto),
- pausa, reanudación, borrado opcional de datos y restauración tras reinicio,
- selección individual de archivos (las prioridades y la selección persisten),
- seeding activable/desactivable por torrent, sin activarlo globalmente,
- detalle de archivos, peers y trackers con estado real de announce,
- historial gráfico de velocidad de bajada y subida,
- botón **Buscar más fuentes**: reannounce, scrape, DHT, caché cross-swarm y peers manuales,
- búsquedas con pestañas independientes y resultados eD2k + Kad unificados,
- búsqueda de torrents por texto en índices públicos (**Red → Torrent**):
  The Pirate Bay (apibay), YTS y Nyaa en paralelo; EZTV responde a búsquedas
  por IMDb (`tt1234567`). Los resultados se deduplican por infohash, muestran
  seeders/leechers y se añaden a descargas con un clic,
- varias palabras en una búsqueda: todas deben aparecer; `"frase exacta"` y `-palabra` para excluir,
- servidor DLNA/UPnP integrado para ver las descargas desde una Smart TV, con transcodificación al vuelo a H.264/AAC (MPEG-TS) y subtítulos preferidos incrustados con ffmpeg.

Los torrents se guardan aparte en `<data>/torrents.json`; el metainfo se
conserva en `<data>/torrents/<infohash>.torrent` para poder restaurarlos sin
volver a pedir metadata. La carpeta de destino debe quedar dentro de la carpeta
de torrents configurada. Consulta [`docs/PLAN-TORRENT.md`](docs/PLAN-TORRENT.md).

## Compartición de la carpeta de descargas

MuleZ recorre **recursivamente** la carpeta de descargas y la carpeta de
torrents cada 5 minutos, y al pulsar **Compartidos → Refrescar**. Publica en
eD2k/Kad todos los archivos completos que encuentra, incluidos los descargados
por BitTorrent dentro de subcarpetas. Ignora archivos en curso (`.part`), la
carpeta temporal, carpetas ocultas y los torrents que todavía no han
terminado. Los hashes eD2k se guardan en `<data>/shares.json` para no tener que
recalcularlos en cada arranque.

## DLNA / Smart TV

MuleZ incluye un servidor DLNA/UPnP propio, sin depender de `minidlna`:

- descubre la carpeta de descargas por SSDP,
- expone ContentDirectory SOAP y un servidor HTTP con `Range`,
- la TV lo ve como **MuleZ**,
- funciona con MP4/MKV/AVI y otros formatos según los códecs del televisor,
- no usa autenticación: está pensado para la LAN.

Se activa en **Ajustes → DLNA / TV** y requiere reiniciar el daemon. El puerto
por defecto es `8200`; SSDP usa `1900/UDP`. La carpeta de descargas se
reindexa cada 30 segundos y también se puede forzar desde la API. Ver
[`docs/DLNA.md`](docs/DLNA.md).

## Persistencia y resume

`mulezd` guarda `state.json` en el directorio `-data`:

- user hash estable (evita baneos por cambio de identidad),
- descargas y partes completadas,
- fuentes conocidas,
- servidores.

Al arrancar restaura las descargas, verifica qué partes están completas y
continúa las que falten. Los archivos completos se sirven a otros peers.

## Pruebas reales en `server`

La máquina de pruebas es **192.0.2.10** y el router redirige TCP
**12000–12010** a esa IP. Ver [`docs/DEPLOY.md`](docs/DEPLOY.md).

```sh
# En server
./mulezd \
  -listen 0.0.0.0:12000 \
  -api 0.0.0.0:8080 \
  -name "MuleZ@server" \
  -server <IP_SERVIDOR_ED2K>:<PUERTO>
```

> Solo hay TCP redirigido. eD2k TCP/HighID funciona; para reasks UDP, búsqueda
> global de fuentes y Kad hay que abrir también UDP 12000–12010.

## DLNA / Smart TV

MuleZ incluye un servidor DLNA/UPnP propio, sin depender de `minidlna`:

- descubre la carpeta de descargas por SSDP,
- expone ContentDirectory SOAP y un servidor HTTP con `Range`,
- la TV lo ve como **MuleZ**,
- funciona con MP4/MKV/AVI y otros formatos según los códecs del televisor,
- no usa autenticación: está pensado para la LAN.

Se activa en **Ajustes → DLNA / TV** y requiere reiniciar el daemon. El puerto
por defecto es `8200`; SSDP usa `1900/UDP`. La carpeta de descargas se
reindexa cada 30 segundos y también se puede forzar desde la API. Ver
[`docs/DLNA.md`](docs/DLNA.md).

## Persistencia y resume

`mulezd` guarda `state.json` en el directorio `-data`:

- user hash estable (evita baneos por cambio de identidad),
- descargas y partes completadas,
- fuentes conocidas,
- servidores.

Al arrancar restaura las descargas, verifica qué partes están completas y
continúa las que falten. Los archivos completos se sirven a otros peers.

## Pruebas reales

`server` está desplegado con HighID y conectado al servidor real. Para
reproducir:

```sh
SERVER=192.0.2.1:4725 sh scripts/deploy-server.sh
sh scripts/check-server.sh
```

La web queda en `https://192.0.2.10:8080/` (o la IP pública si se abre el
puerto 8080 en el router). La contraseña inicial se imprime en el arranque y se
puede cambiar con `mulezd -set-password -data ~/mulez/data`.

Detalles en [`docs/DEPLOY.md`](docs/DEPLOY.md).

## API

| Método | Ruta | Uso |
|---|---|---|
| POST | `/api/login` | `{"username","password"}` · público |
| POST | `/api/logout` | cierra la sesión |
| GET | `/api/me` | usuario autenticado |
| POST | `/api/auth/password` | cambia la contraseña del usuario actual |
| GET/POST | `/api/users` | lista/crea usuarios (admin) |
| PUT/DELETE | `/api/users/{username}` | cambia rol/contraseña o borra (admin) |
| GET/PUT | `/api/settings` | ajustes de la web |
| GET | `/api/status` | estado de la conexión |
| POST | `/api/connect` | `{"addr":"host:puerto"}` |
| POST | `/api/servers/update` | pedir servidores al conectado o a `server.met` |
| POST | `/api/downloads/{hash}/alternatives` | buscar fuentes del hash y copias alternativas |
| POST | `/api/disconnect` | desconectar |
| POST | `/api/search` | `{"query":"texto","network":"all\|ed2k\|kad"}`; devuelve `search_id` |
| GET | `/api/results?search_id=...` | resultados de una búsqueda; sin ID, la activa |
| POST | `/api/downloads` | `{"link":"ed2k://..."}` o `{"hash","size","name","client_id","port"}` |
| GET | `/api/downloads` | descargas y progreso |
| POST | `/api/downloads/{hash}/pause` | pausar una descarga |
| POST | `/api/downloads/{hash}/resume` | reanudar una descarga |
| POST | `/api/downloads/{hash}/retry` | reintentar una descarga fallida |
| POST | `/api/downloads/{hash}/priority` | `{"priority":"high\|normal\|low"}` |
| POST | `/api/downloads/{hash}/probe` | sondear TCP/hello/fichero de todas las fuentes |
| GET | `/api/downloads/{hash}/peers` | resultado del sondeo de fuentes |
| DELETE | `/api/downloads/{hash}?delete_files=0\|1` | quitar de la lista, opcionalmente borrando el archivo |
| GET | `/api/dlna` | estado del servidor DLNA |
| POST | `/api/dlna/rescan` | reindexar la biblioteca DLNA |
| GET | `/api/torrents` | lista de torrents |
| GET | `/api/torrents/search?q=...` | buscar torrents en índices públicos (TPB, YTS, Nyaa, EZTV por IMDb) |
| POST | `/api/torrents` | `{"magnet":"...","dir":"..."}` |
| POST | `/api/torrents/file` | subida multipart de un `.torrent` |
| GET | `/api/torrents/{id}` | detalle de un torrent |
| GET | `/api/torrents/{id}/files` | archivos del torrent |
| GET | `/api/torrents/{id}/peers` | peers conectados |
| GET | `/api/torrents/{id}/trackers` | trackers declarados y estado real |
| POST | `/api/torrents/{id}/sources` | forzar trackers/DHT/PEX y buscar peers |
| POST | `/api/torrents/{id}/peers` | añadir peers manuales |
| POST | `/api/torrents/{id}/trackers` | añadir trackers manuales |
| PUT | `/api/torrents/{id}/files` | `{"selected":["archivo1","archivo2"]}` |
| POST | `/api/torrents/{id}/seed` | `{"seed":true\|false}` |
| GET | `/api/events` | SSE de estado/resultados/descargas |
| GET | `/api/subtitles/library` | vídeos, subtítulos existentes y idiomas pendientes |
| POST | `/api/subtitles/search` | `{"path":"…","languages":["es","en"]}` |
| POST | `/api/subtitles/download` | `{"path":"…","provider":"opensubtitles","file_id":123,"language":"es"}` |
| GET | `/api/player/open?path=...` | plan de reproducción (directo o HLS) y subtítulos existentes |
| POST | `/api/player/subtitles/ensure` | `{"path":"…","languages":["es","en"]}`; busca/descarga subtítulos que faltan |
| GET | `/api/player/subtitle?path=...` | subtítulo convertido a WebVTT |
| GET | `/api/player/hls/{id}/{name}` | playlist y segmentos HLS de la sesión de transcoding |
| GET | `/api/shared` | archivos compartidos, subidas activas y estado del escaneo |
| POST | `/api/shared/refresh` | reescanear carpetas y republicar archivos |
| POST | `/api/sharing` | `{"enabled":false}` pausa/reanuda compartición |
| POST | `/api/shared/{hash}/pause` | pausa un archivo compartido |
| POST | `/api/shared/{hash}/resume` | reanuda un archivo compartido |

Todas las rutas `/api/*` salvo `login` y `health` requieren sesión.

## Documentación

- [`docs/ANALISIS-AMULE.md`](docs/ANALISIS-AMULE.md) — qué es aMule, cómo está
  organizado, qué partes sirven de referencia y cuáles no.
- [`docs/PROTOCOLO-ED2K.md`](docs/PROTOCOLO-ED2K.md) — referencia de protocolo:
  framing, tags, hashing, links, servidores, peers y Kad.
- [`docs/ARQUITECTURA.md`](docs/ARQUITECTURA.md) — arquitectura Go propuesta:
  actores, paquetes, persistencia, red, UI y testing.
- [`docs/ROADMAP.md`](docs/ROADMAP.md) — fases, criterios de aceptación y
  riesgos.
- [`docs/DEPLOY.md`](docs/DEPLOY.md) — puertos y pruebas reales.
- [`docs/PLAN-TORRENT.md`](docs/PLAN-TORRENT.md) — plan y fases de BitTorrent.
- [`docs/DLNA.md`](docs/DLNA.md) — servidor DLNA y uso desde la TV.
- [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) — licencias de dependencias.
- Kad: nodo bootstrap desde `nodes.dat`, tabla de contactos, `FIND_NODE` y
  `SEARCH_SOURCE` por hash; `nodes.dat` se descarga de
  `https://upd.emule-security.org/nodes.dat` si falta.
- [`docs/INTEROP.md`](docs/INTEROP.md) — interop con aMule/eMule y diferencias
  de protocolo descubiertas.

## Estructura

```
cmd/mulez-hash/        CLI para hashear archivos y generar links
cmd/mulez-fake/        fake server + fake peer para desarrollo
cmd/mulezd/            daemon + API + web UI
internal/wire/         framing TCP/UDP, tags, compresión
internal/hash/         MD4, partes, hash compuesto
internal/link/         parser ed2k://
internal/ed2k/         paquetes de servidor y peer
internal/fakeserver/   servidor y peer falsos
internal/engine/       estado, conexión, búsqueda, descarga, subida, callbacks, UDP
internal/store/        persistencia atómica del estado
internal/torrent/      manager BitTorrent (anacrolix/torrent) y buscadores públicos
internal/identity/     Secure User Identification (RSA) y créditos por peer
internal/player/       sondeo ffprobe y transcoding HLS con ffmpeg
internal/subtitles/    biblioteca y descarga de subtítulos (OpenSubtitles)
internal/dlna/         servidor DLNA/UPnP + SSDP + HTTP Range
internal/api/          HTTP API + web embebida (reproductor y hls.js incluidos)
```

## Referencias

- aMule: <https://github.com/amule-org/amule> (GPL-2.0-or-later), usado solo
  como referencia de protocolo.
- Prior art MIT en Go: `monkeyWie/goed2k`, `XiaoYouChR/Kelpie`.
- eMule: <https://www.emule-project.com/>.
