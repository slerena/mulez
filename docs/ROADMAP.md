# Roadmap — MuleZ

Cada fase tiene un criterio de aceptación verificable. No se pasa a la
siguiente sin cumplirlo y sin `go test -race ./...` en verde.

## Planes activos

- [Cliente BitTorrent](PLAN-TORRENT.md) — v1 implementada (manager, API y UI)
- [Descargas directas por URL](PLAN-DESCARGAS-URL.md) — pendiente
- [TODO / backlog](TODO.md) — MuleZ Cinema y AutoPilot

## M0 — Cimientos (hecho)

- Repo, `go.mod`, licencia y convenciones.
- `internal/wire`: framing TCP/UDP, tags, compresión, límites.
- `internal/hash`: MD4 por partes, hash de archivo, hashset.
- `internal/link`: parser `ed2k://` completo (sources, `p=`, `h=`, `%7C`).
- CLI `mulez-hash`: hashea un archivo y genera su link.
- Tests: vectores MD4 conocidos, round-trip de tags y paquetes, fuzz.

**Aceptación:** hashear un archivo y obtener el mismo link que aMule/eMule;
los tests de framing pasan; fuzz sin pánicos.

## M1a — Vertical slice (hecho)

- Daemon `mulezd` con API HTTP y web embebida.
- Fake server eD2k y fake peer que sirve un archivo.
- Login TCP, `OP_IDCHANGE` (HighID y LowID), `OP_SERVERIDENT`,
  `OP_SERVERSTATUS`.
- Búsqueda TCP y petición de fuentes.
- Hello peer-peer, petición de archivo, estado de partes, hashset.
- Descarga por bloques de 180 KB, verificación MD4 por parte y del archivo.
- Listener TCP y subida de archivos completos.
- Callback LowID: petición al servidor, peer que conecta de vuelta, descarga
  sobre la conexión entrante, y subida por callback.
- Tests de integración con fake server/peer y `go test -race`.

**Aceptación:** descargar el archivo del fake peer, verificarlo y volver a
servirlo a otro nodo; login LowID y descarga desde un peer LowID vía callback.

## M1b — Servidor real y robustez (casi hecho)

Hecho:

- Login contra un servidor eD2k real desde un servidor Linux.
- **HighID verificado** con TCP 12000 redirigido y firewall abierto.
- Búsqueda TCP real y petición de fuentes; búsqueda global UDP.
- Varias fuentes por archivo con reintento y hasta 4 conexiones simultáneas.
- Selección básica por score de éxito/fallo de fuentes.
- Links con `sources,IP:PUERTO` para pruebas directas.
- Persistencia atómica (`state.json`) y resume de `.part` entre reinicios.
- Cola real (`OP_QUEUERANK`/`OP_QUEUERANKING`) y reask UDP.
- Transferencia MuleZ → MuleZ por LAN verificada en ambos sentidos.
- Carga de `server.met` (`-server-met`).
- Interop **MuleZ descarga de aMule**: OK y hash verificado.
- Correcciones de protocolo: hello con server IP/port, filename answer sin
  tamaño, hashset solo multi-parte, offsets exclusivos y bloques fragmentados.

Pendiente:

- Interop **aMule descarga de MuleZ** (aMule ve la fuente, no la diala en LAN).
- Publicar archivos con `OP_OFFERFILES`.
- Reconexión y timeouts más finos.
- Endgame y límite global de conexiones.
- Corregir/limitar peers que envían datos corruptos.
- Probar aMule/eMule en otra máquina o VM.

**Aceptación:** descargar un archivo de prueba de dominio público desde un
servidor real, reanudarlo tras reiniciar y compartirlo con aMule en ambos
sentidos.

## M2 — Compartir y escalar (3–4 semanas)

- Subida real con cola, slots y rotación.
- Source exchange v1/v2.
- Reask UDP y búsqueda global de fuentes por UDP.
- Varias descargas simultáneas, prioridades y límites de velocidad.
- Multipacket y compresión de datos.
- Persistencia de fuentes y servidores.
- Filtro de IP.

**Aceptación:** dos instancias de MuleZ se intercambian un archivo; un peer
eMule descarga de nosotros; la cola respeta turnos; el ancho de banda se limita.

## M3 — Kad y LowID (3–4 semanas)

- Bootstrap, routing table k-buckets, `FIND_NODE`/`FIND_VALUE`.
- Búsqueda de fuentes por Kad y publicación mínima.
- Índice local de keywords/fuentes.
- Callbacks para LowID (servidor y directos).
- Firewall check UDP/TCP.
- `nodes.dat`.

**Aceptación:** encontrar fuentes sin servidor; descargar con Kad; un peer
LowID puede conectarse a nosotros por callback.

## M4 — Calidad y extensiones (3–4 semanas)

- AICH (árbol SHA-1, recuperación de partes corruptas).
- Ofuscación TCP/UDP.
- Créditos y Secure User Identification.
- IPv6 dual-stack.
- UPnP / NAT-PMP / PCP.
- GUI Fyne o web.
- Empaquetado macOS/Linux/Windows.

**Aceptación:** interop con aMule/eMule en ambos sentidos; descarga estable en
un enlace real; apps firmadas/empaquetadas.

## M5 — Endurecimiento

- Soak test 24 h.
- Fuzz continuo.
- Matriz de interop (aMule, eMule, Kelpie, MyMule, Gopeed).
- Métricas y logs de producción.
- Documentación de usuario.

## Riesgos y mitigaciones

| riesgo | impacto | mitigación |
|---|---|---|
| LowID mayoritario | menos fuentes | callbacks + UPnP/NAT-PMP en M3/M4 |
| Ofuscación exigida por seedboxes | conexiones rechazadas | implementar en M4, probar con aMule |
| Baneos por reask agresivo | el peer nos ignora | respetar ~10 min y rangos de cola |
| Corrupción de datos | archivos malos | verificar cada parte y el hash final |
| Paquetes maliciosos | crashes/OOM | límites, fuzz, timeouts |
| GPL vs MIT | problema legal | decidir licencia antes de copiar código |
| Fyne en macOS | bugs de ventana | evitar `CenterOnScreen`, probar ambos temas |
| Windows sin consola | ventanas negras | `-H=windowsgui` + `CREATE_NO_WINDOW` |

## Decisiones abiertas

1. Licencia: GPL-2.0+ (ecosistema, si se copia aMule) o MIT (clean-room).
2. UI: daemon + API + Fyne, monolito Fyne, o web.
3. v1: ¿solo eD2k o Kad también? ¿HighID o LowID?
4. Nombre del módulo y repositorio remoto.
