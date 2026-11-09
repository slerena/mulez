# Análisis de aMule como referencia

> aMule es un cliente eD2k/Kad en C++ con wxWidgets, GPL-2.0-or-later. No es una
> base directa para un cliente Go, pero sus cabeceras de protocolo y sus máquinas
> de estado son la mejor documentación disponible del comportamiento real de la
> red.

## 1. Qué es aMule

aMule nació como un fork de xMule/lMule, a su vez derivados de eMule. Implementa
las dos redes de eMule:

- **eD2k**: red con servidores centrales que indexan archivos y fuentes.
- **Kad**: DHT Kademlia sin servidores, para búsquedas y fuentes.

Además implementa el “ecosistema” eMule: colas de subida, créditos, source
exchange, compresión, ofuscación, AICH, IPv6, NAT traversal, UPnP, filtro de IP,
chat, comentarios, previsualización, etc.

El repositorio tiene ~3.000 archivos y ~278 MB. Es monolítico, con una parte
GUI (wxWidgets) y una parte demonio (`amuled`) que se controla por el protocolo
**EC** (External Connection). **EC no es eD2k**: es el protocolo de control
remoto de aMule (equivalente a una API de administración). No hay que
implementarlo para el núcleo P2P.

## 2. Arquitectura de aMule

```
amule (GUI) ──┐
amulegui ─────┼── EC ──> amuled (core sin GUI) ──> red eD2k/Kad
amuleweb ─────┘
amulecmd ─────┘
```

Dentro del core:

- **Servidores**: `CServerList`, `CServerConnect`, `CServerSocket`,
  `CServerUDPSocket`, `CServerMet`.
- **Peers**: `CUpDownClient` (una sola clase para descarga y subida),
  `CClientTCPSocket`, `CClientUDPSocket`, `CListenSocket`.
- **Archivos**: `CKnownFile` (archivo compartido/completo), `CPartFile`
  (descarga parcial), `CAbstractFile`, `CSearchFile`.
- **Colas**: `CDownloadQueue`, `CUploadQueue`.
- **Hashing**: `CMD4Hash`, `CAICHHashSet`, `SHAHashSet`.
- **Kad**: `CKademlia`, `CRoutingZone`, `CSearch`, `CSearchManager`,
  `CKademliaUDPListener`, `CIndexed`.
- **Preferencias y persistencia**: `CPreferences`, `server.met`, `nodes.dat`,
  `.part.met`, `known.met`.
- **Extensiones**: `EncryptedStreamSocket` (obfuscación TCP),
  `EncryptedDatagramSocket` (UDP), `UPnPBase`, `NAT*`, `IPFilter`.

## 3. Mapa de ficheros que merece la pena leer

### Protocolo (lo primero)

| fichero | qué contiene |
|---|---|
| `src/include/protocol/ed2k/Client2Server/TCP.h` | opcodes y flags servidor-cliente |
| `src/include/protocol/ed2k/Client2Server/UDP.h` | opcodes UDP de servidor |
| `src/include/protocol/ed2k/Client2Client/TCP.h` | opcodes peer-peer |
| `src/include/protocol/ed2k/Client2Client/UDP.h` | reask y UDP peer |
| `src/include/protocol/ed2k/Constants.h` | PART SIZE, BLOCK SIZE, timeouts |
| `src/include/protocol/ed2k/ClientSoftware.h` | IDs de cliente (eMule, aMule...) |
| `src/include/protocol/Protocols.h` | bytes de protocolo (0xE3, 0xC5, 0xD4, 0xE4...) |
| `src/include/protocol/kad2/Client2Client/UDP.h` | opcodes Kad2 |
| `src/include/tags/*.h` | IDs de tags de archivo, cliente y servidor |

### Implementación

| fichero | qué mirar |
|---|---|
| `src/Packet.cpp` | framing, compresión zlib, tamaño máximo |
| `src/Tag.cpp` | codificación/decodificación de tags |
| `src/ED2KLink.cpp` | parser de links y campos opcionales |
| `src/ServerConnect.cpp` | construcción del `OP_LOGINREQUEST` |
| `src/ServerSocket.cpp` | `OP_IDCHANGE`, búsqueda, fuentes, serverlist |
| `src/ServerUDPSocket.cpp` | búsqueda global y fuentes por UDP |
| `src/BaseClient.cpp` | `OP_HELLO`, `OP_HELLOANSWER`, `OP_EMULEINFO` |
| `src/ClientTCPSocket.cpp` | despacho de opcodes y errores |
| `src/DownloadClient.cpp` | petición de archivo, partes, bloques, hashset |
| `src/UploadClient.cpp` | cola, aceptación, peticiones, ranking |
| `src/UploadPacketBuilder.cpp` | construcción de `OP_SENDINGPART` |
| `src/KnownFile.cpp` | hash MD4, part status, source exchange |
| `src/PartFile.cpp` | `.part.met`, huecos, escritura, corrupción |
| `src/SHAHashSet.cpp` | AICH |
| `src/kademlia/**` | routing table, lookups, publish, firewall check |
| `src/IPFilter.cpp` | filtro de IP |
| `src/UPnPBase.cpp` | UPnP |

### Lo que no necesitas para el primer cliente

- `src/libs/ec/**` y `src/webserver/**` (control remoto y web).
- `src/AboutDialog.cpp`, `*Wnd.cpp`, `*Dialog.cpp` (GUI).
- `src/utils/**` (herramientas auxiliares).
- AICH, ofuscación, créditos, NAT traversal, IPv6, chat, previews,
  comentarios, media probe.

## 4. Lecciones de diseño de aMule

### 4.1 Una sola clase para peer

`CUpDownClient` representa a la vez una fuente de descarga y un cliente de
subida. Tiene un enum de estado de descarga y otro de subida, y comparte
conexión, cola, créditos y estadísticas. En Go es mejor separar:

- `Peer` (identidad y conexión)
- `DownloadPeer` (estado de descarga de un archivo)
- `UploadPeer` (estado de subida de un archivo)

Así se evitan campos que solo aplican a uno de los dos papeles.

### 4.2 El estado está muy acoplado a la GUI

aMule usa eventos de wxWidgets y notificaciones (`Notify_*`) para refrescar la
GUI. En Go conviene un **bus de eventos** propio y que el núcleo no sepa nada
de la UI. La UI se suscribe a eventos y consulta snapshots.

### 4.3 Muchos locks y callbacks

aMule tiene mutex por todos lados y callbacks que se llaman desde hilos de red.
En Go esto se traduce fácilmente en carreras y deadlocks. Mejor **actores**:
un goroutine dueño del estado y mensajes tipados; los sockets y el disco son
hojas sin estado compartido.

### 4.4 El protocolo es tolerante pero peligroso

aMule valida tamaños, lanza excepciones y desconecta ante paquetes inválidos.
Hay que hacer lo mismo en Go: cada lectura comprueba límites, cada paquete
tiene un tamaño máximo, y un peer malicioso no puede hacer que reservemos
gigabytes.

### 4.5 “Buen ciudadano”

eMule tiene intervalos mínimos de reask (~10 min), colas justas, límites de
conexiones y publicación de archivos a ritmo controlado. Ignorarlos hace que
los peers nos banear o nos ignoren. El cliente debe respetarlos desde el
principio, no como optimización posterior.

## 5. Qué se puede reutilizar y qué no

### Reutilizable (concepto, no código)

- Cabeceras de opcodes, tags y constantes (son especificación).
- Formato de los paquetes y de los ficheros `.met`.
- Máquinas de estado de descarga/subida.
- Algoritmo de hashing y de verificación por partes.
- Estructura de la tabla de rutas Kad y del lookup iterativo.
- Reglas de comportamiento (intervalos, cola, source exchange).

### No reutilizable directamente

- Código C++/wxWidgets (no compila en Go y arrastra GPL).
- La GUI y el protocolo EC.
- La gestión de hilos con wxWidgets.
- Las partes experimentales (NAT-T, QUIC, IPv6, eMuleAI) que añaden mucha
  complejidad y no son necesarias para “lo básico”.

## 6. Cómo estudiar aMule de forma práctica

1. **Lee primero las cabeceras de protocolo**, no los `.cpp`. Son pequeñas y
   contienen casi toda la especificación.
2. **Captura tráfico real** con `tcpdump` o Wireshark mientras aMule descarga un
   archivo pequeño. Compara los bytes con las cabeceras.
3. **Ejecuta `amuled` con logs de depuración** (`--debug`) y observa la secuencia
   de login, hello, petición de archivo, cola y bloques.
4. **Haz pruebas de interop**: nuestro cliente contra aMule en una VM, en ambos
   sentidos (nosotros descargamos de aMule y aMule descarga de nosotros).
5. **No traduzcas línea a línea**. Usa aMule para resolver dudas de formato y
   comportamiento; implementa en Go con pruebas propias.

## 7. Prior art en Go (importante)

Antes de escribir código conviene saber que ya existen implementaciones Go:

| proyecto | licencia | alcance | qué aporta |
|---|---|---|---|
| `monkeyWie/goed2k` | MIT | librería + TUI, servidores, Kad, descarga/subida | codecs compactos, cliente usable |
| `XiaoYouChR/Kelpie` | MIT | motor completo, AICH, Kad, ofuscación, créditos | arquitectura de actores, ADRs, tests |
| `i234dev/MyMule` | GPL-3.0 | cliente completo con web UI y *arr | producto, API, funciones |
| `GopeedLab/gopeed` | GPL-3.0 | gestor de descargas que usa goed2k | integración y UI |

Esto no invalida hacerlo desde cero: el valor de un cliente propio es el control
del motor, la UI y las decisiones de producto. Pero sí recomienda:

- **No reinventar los codecs a ciegas**: se pueden consultar los proyectos MIT
  como referencia (con atribución si se copia código).
- **No copiar aMule/eMule** si queremos licencia MIT: su código es GPL.
- **Usar los proyectos existentes como peers de interop** en pruebas.

## 8. Complejidad real: qué es “básico”

Un cliente mínimo que descarga de la red eD2k necesita:

1. Framing y tags.
2. Hash MD4 por partes.
3. Login en un servidor y lista de servidores.
4. Búsqueda y petición de fuentes.
5. Hello peer-peer.
6. Petición de archivo, estado de partes y hashset.
7. Cola de subida (aunque sea FIFO) y petición de bloques.
8. Escritura dispersa, verificación por parte y resume.
9. Listener TCP para ser fuente (HighID).

Eso es el **M1/M2**. Kad, LowID, AICH, ofuscación, créditos, IPv6 y NAT
traversal son fases posteriores. Sin ellas se puede descargar y compartir en la
red, pero con menos fuentes y más problemas detrás de NAT.

## 9. Riesgos específicos de aMule como referencia

- **Código muy grande y cambiante**: no intentes “portar” el repo; usa solo las
  partes de protocolo.
- **Extensiones propietarias**: aMule tiene parches propios (NAT-T, QUIC,
  eMuleAI). No son necesarios y pueden confundir.
- **GPL**: si copias código, el proyecto entero pasa a GPL. Si quieres MIT,
  mantén un proceso clean-room (especificación + pruebas de interop).
- **Comportamiento dependiente de preferencias**: muchos timeouts y límites
  están en `Preferences.cpp`; los valores por defecto son los que hay que
  imitar.
