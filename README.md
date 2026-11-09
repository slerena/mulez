# MuleZ

Cliente P2P compatible con las redes **eD2k** y **Kad** de eMule, escrito en Go
y multiplataforma (macOS, Linux y Windows).

> Estado: **M1b en curso**. Hay daemon + API HTTP + web UI, fake server y fake
> peer, login eD2k real (HighID y LowID), búsqueda, fuentes con reintento,
> descarga por partes con verificación MD4, subida de archivos completos,
> callbacks LowID y transferencia MuleZ ↔ MuleZ por LAN. Falta persistencia,
> resume entre reinicios y Kad.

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
open http://127.0.0.1:8080/
```

En la web puedes conectar, buscar el archivo de prueba y descargarlo. El
archivo aparece en `./data/downloads/`.

## Pruebas reales en `server`

La máquina de pruebas es **192.0.2.10** y el router redirige TCP
**12000–12010** a esa IP. Ver [`docs/DEPLOY.md`](docs/DEPLOY.md).

```sh
# En server
./mulezd \
  -listen 0.0.0.0:12000 \
  -api 127.0.0.1:8080 \
  -name "MuleZ@server" \
  -server <IP_SERVIDOR_ED2K>:<PUERTO>
```

> Solo hay TCP redirigido. eD2k TCP/HighID funciona; para reasks UDP, búsqueda
> global de fuentes y Kad hay que abrir también UDP 12000–12010.

## Pruebas reales

`server` está desplegado con HighID y conectado al servidor real. Para
reproducir:

```sh
SERVER=192.0.2.1:4725 sh scripts/deploy-server.sh
sh scripts/check-server.sh
```

Detalles en [`docs/DEPLOY.md`](docs/DEPLOY.md).

## API

| Método | Ruta | Uso |
|---|---|---|
| GET | `/api/status` | estado de la conexión |
| POST | `/api/connect` | `{"addr":"host:puerto"}` |
| POST | `/api/disconnect` | desconectar |
| POST | `/api/search` | `{"query":"texto"}` |
| GET | `/api/results` | resultados de búsqueda |
| POST | `/api/downloads` | `{"link":"ed2k://..."}` o `{"hash","size","name","client_id","port"}` |
| GET | `/api/downloads` | descargas y progreso |
| GET | `/api/events` | SSE de estado/resultados/descargas |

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
internal/engine/       estado, conexión, búsqueda, descarga, subida, callbacks
internal/api/          HTTP API + web embebida
```

## Referencias

- aMule: <https://github.com/amule-org/amule> (GPL-2.0-or-later), usado solo
  como referencia de protocolo.
- Prior art MIT en Go: `monkeyWie/goed2k`, `XiaoYouChR/Kelpie`.
- eMule: <https://www.emule-project.com/>.
