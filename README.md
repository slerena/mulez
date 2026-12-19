<p align="center">
  <img src="internal/api/web/logo.svg" alt="MuleZ" width="140" height="140">
</p>

<h1 align="center">MuleZ</h1>

MuleZ es un cliente P2P escrito en Go, compatible con las redes **eD2k**,
**Kad** y **BitTorrent**, con daemon, API HTTP y una interfaz web moderna.
Es un proyecto para aprender, experimentar y compartir archivos de forma
autónoma en tu propio servidor.

> **Aviso importante:** MuleZ es una herramienta tecnológica neutral. No
> incluye, aloja ni distribuye contenido de terceros. Eres responsable de usar
> únicamente contenido que tengas derecho a compartir y de cumplir las leyes de
> tu país sobre derechos de autor, privacidad y comunicaciones. Los autores no
> promueven ni se responsabilizan del uso indebido del software.

---

## Qué incluye

- **eD2k y Kad**
  - Login TCP, HighID/LowID, búsqueda TCP/UDP, petición de fuentes y
    transferencias por partes con verificación MD4.
  - Callbacks para peers LowID, source exchange y reask UDP.
  - Publicación de archivos compartidos en el servidor y en Kad.
  - **Secure User Identification (SUI)**, créditos por peer, cola de subida con
    prioridad, PowerShare, amigos y slots reservados.
- **BitTorrent**
  - Magnet links, archivos `.torrent`, DHT, PEX y uTP mediante
    [`anacrolix/torrent`](https://github.com/anacrolix/torrent).
  - Seeding opcional por torrent, trackers, peers y búsqueda en índices
    públicos.
- **Web UI**
  - Resumen con telemetría del servidor (CPU, carga, IO, disco y RAM),
    estado de eD2k, Kad, BitTorrent y gráficas de historial.
  - Gestión de descargas, archivos, compartidos, servidores y eventos.
  - Reproducción web de vídeo (directo o HLS con `ffmpeg`) y descarga de
    subtítulos con la API oficial de OpenSubtitles.
  - Servidor DLNA/UPnP con transcodificación opcional a H.264/AAC y subtítulos
    incrustados.
  - Autenticación web con Argon2id, sesiones, roles y TLS.
- **Interno**
  - Persistencia atómica en `state.json`, historial de eventos, límites de
    velocidad, métricas y tests de integración.

## Compilación

Requisitos:

- Go **1.27** o superior.
- Opcional: `ffmpeg` en el `PATH` para DLNA y reproducción HLS.

```sh
make build
```

Se generan los binarios en `bin/`:

- `bin/mulezd`: daemon + API + web embebida.
- `bin/mulez-hash`: calcula hashes MD4 y enlaces `ed2k://`.
- `bin/mulez-fake`: servidor y peer falsos para pruebas locales.

También puedes compilar directamente con `go build ./cmd/mulezd`.

## Arranque rápido

```sh
./bin/mulezd \
  -data ./data \
  -listen 0.0.0.0:12000 \
  -api 0.0.0.0:8080 \
  -name "Mi MuleZ" \
  -server <servidor>:<puerto> \
  -server-met ./server.met
```

En el primer arranque se crea la carpeta de datos y se imprime **una sola vez**
la contraseña web generada. Apúntala y cámbiala desde **Ajustes → Cuenta web**
o con:

```sh
./bin/mulezd -set-password -data ./data
```

La web escucha por HTTPS con certificado autofirmado en
`https://localhost:8080/` (o la IP de tu máquina). Los puertos y la dirección
se pueden cambiar después desde **Ajustes**; los cambios de red requieren
reiniciar el daemon.

### Carpetas de datos

Todo lo persistente vive dentro de `-data` (por ejemplo `./data`):

- `settings.json`, `state.json`, `auth.json`
- `secureident.key`
- descargas, parciales y caché del reproductor

La carpeta `/data/` está ignorada por Git para evitar subir configuración,
credenciales o archivos personales. No la incluyas en commits ni en capturas.

## Despliegue remoto opcional

El script `scripts/deploy-ssh.sh` compila para Linux, copia los binarios por SSH
y crea una unidad systemd. No contiene hosts ni usuarios concretos; se
configura con variables de entorno:

```sh
HOST=user@example.com SERVER=server.example:4661 ./scripts/deploy-ssh.sh
```

Para comprobar el estado remoto:

```sh
HOST=user@example.com ./scripts/check-health.sh
```

Si defines `MULEZ_USER` y `MULEZ_PASSWORD`, también valida el login y que el
daemon tenga HighID.

## Documentación

- [`docs/ARQUITECTURA.md`](docs/ARQUITECTURA.md): componentes internos.
- [`docs/PROTOCOLO-ED2K.md`](docs/PROTOCOLO-ED2K.md): notas del protocolo.
- [`docs/DLNA.md`](docs/DLNA.md): servidor DLNA y transcodificación.
- [`docs/PLAN-TORRENT.md`](docs/PLAN-TORRENT.md) y
  [`docs/PLAN-DESCARGAS-URL.md`](docs/PLAN-DESCARGAS-URL.md): planes de
  características.
- [`docs/ROADMAP.md`](docs/ROADMAP.md) y [`docs/TODO.md`](docs/TODO.md):
  estado y siguientes pasos.
- [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) y
  [`THIRD_PARTY_LICENSES/`](THIRD_PARTY_LICENSES/): avisos y textos de
  licencias de terceros.

## Seguridad y buenas prácticas

- Usa contraseñas largas y no reutilices la de otros servicios.
- No publiques la web directamente en Internet sin TLS, firewall y, si es
  posible, una VPN o proxy inverso.
- Revisa los permisos de la carpeta de datos: contiene tu identidad, claves y
  el historial de descargas.
- Si encuentras una vulnerabilidad, evita abrir un issue público con detalles
  explotables hasta que exista una solución.

## Licencia

MuleZ se publica bajo la **licencia MIT**. Consulta [`LICENSE`](LICENSE).

Las dependencias y componentes de terceros conservan sus propias licencias;
consulta [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) y la carpeta
[`THIRD_PARTY_LICENSES/`](THIRD_PARTY_LICENSES/).

Gracias por pasarte por aquí. Si usas MuleZ, hazlo con cabeza y disfruta
trasteando con la red.
