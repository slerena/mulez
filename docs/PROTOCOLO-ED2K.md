# Protocolo eD2k / Kad — referencia de implementación

> Documento de trabajo para MuleZ. Describe **lo que viaja por el cable**, no la
> estructura interna de aMule. Las referencias `src/...` apuntan al repositorio
> `amule-org/amule` (GPL-2.0-or-later) y sirven para contrastar detalles.

## 0. Convenciones

- Todos los enteros van en **little-endian**, pero las IPv4 no se codifican
  igual en todas las capas:
  - paquetes eD2k (fuentes, servidores, callback, `OP_SERVERLIST`): 4 bytes en
    **orden de red**;
  - Kad (contactos de 25/34 bytes, `nodes.dat` y tag `0xFE`): 4 bytes
    **little-endian**, es decir, los octetos invertidos;
  - `HighID`/`ClientID`: `uint32` little-endian. Ejemplo: `0xD5AF2053` es
    `83.32.175.213`.
- Los hashes eD2k son **MD4 de 16 bytes**. No son una medida de seguridad: son
  identificadores de contenido.
- Las cadenas llevan normalmente un `uint16` con su longitud en bytes delante.
  Si el cliente anuncia soporte Unicode, los bytes son UTF-8; si no, Latin-1.
- Tamaño de parte: `9_728_000` bytes (9,28 MB).
- Tamaño de bloque: `184_320` bytes (180 KB).
- Una parte tiene como máximo 53 bloques (el último puede ser menor).

## 1. Framing

### TCP

```
offset  tamaño  campo
0       1       protocolo   (0xE3 eD2k, 0xC5 eMule, 0xD4 zlib)
1       4       tamaño      (opcode + payload, little-endian)
5       1       opcode
6       N       payload
```

`tamaño` incluye el byte de opcode. Por tanto `N = tamaño - 1`.
El tamaño máximo práctico es ~1 MB; hay que rechazar paquetes mayores y no
reservar memoria a partir de un tamaño no validado.

### UDP

```
0  1  protocolo
1  1  opcode
2  N  payload
```

El tamaño lo da el datagrama. Los paquetes de servidor suelen ir al puerto TCP
+ 4 (p. ej. 4661 TCP → 4665 UDP), salvo puertos de ofuscación anunciados.

### Compresión

- `0xD4` = paquete TCP comprimido con zlib. Al descomprimir, el contenido es un
  paquete eD2k/eMule normal (normalmente `0xC5`).
- `0xE5` = paquete Kad comprimido. Al descomprimir, `0xE4`.
- Solo se comprime si el resultado es menor. Nivel 1 es suficiente (aMule usa
  nivel 1 para datos de subida).
- Hay que limitar el tamaño descomprimido (aMule usa 50 KB para cliente y
  250 KB para servidor por defecto).

## 2. Tags

Un tag es un par nombre/valor. El nombre puede ser numérico (IDs del protocolo)
o una cadena (tags de extensiones y de Kad).

```
byte tipo
  bit 7 = 0  -> uint16 longitud_nombre + nombre (UTF-8/ASCII)
  bit 7 = 1  -> uint8 nameID numérico
valor según tipo
```

Tipos:

| valor | tipo | payload |
|---|---|---|
| 0x01 | HASH16 | 16 bytes |
| 0x02 | STRING | uint16 len + bytes |
| 0x03 | UINT32 | 4 bytes |
| 0x04 | FLOAT32 | 4 bytes IEEE-754 |
| 0x05 | BOOL | 1 byte |
| 0x06 | BOOLARRAY | uint16 len + bytes |
| 0x07 | BLOB | uint32 len + bytes |
| 0x08 | UINT16 | 2 bytes |
| 0x09 | UINT8 | 1 byte |
| 0x0A | BSOB | uint8 len + bytes |
| 0x0B | UINT64 | 8 bytes |
| 0x11..0x16 | STR1..STR6 | bytes sin longitud (la da el tipo) |

aMule acepta `STR1..STR22` por compatibilidad con un bug antiguo de eMule;
nosotros podemos aceptar hasta `STR16` y rechazar el resto con cuidado.

**Tags antiguos vs nuevos.** El protocolo original escribe el tipo “ancho”
(`TAGTYPE_STRING`, `TAGTYPE_UINT32`). Las extensiones eMule usan tags “nuevos”
que eligen el tipo mínimo (UINT8/UINT16/UINT32, STR1..STR16). El login de
servidor y el hello usan tags antiguos; las búsquedas y Kad usan tags nuevos.
Implementa ambos modos y elige por contexto.

### Tags importantes

Archivo (`src/include/tags/FileTags.h`):

| ID | nombre | tipo |
|---|---|---|
| 0x01 | nombre de archivo | string |
| 0x02 | tamaño | uint32 |
| 0x3A | tamaño alto (large files) | uint32 |
| 0x03 | tipo (“Audio”, “Video”, “Image”, “Doc”, “Pro”, “Arc”, “Iso”) | string/uint32 |
| 0x04 | formato/extensión | string |
| 0x15 | fuentes | uint32 |
| 0x27 | AICH hash | hash/string |
| 0xD0..0xD5 | metadatos multimedia | varios |

Cliente (`ClientTags.h`):

| ID | nombre |
|---|---|
| 0x01 | nombre de usuario |
| 0x0F | puerto TCP |
| 0x11 | versión del cliente |
| 0x20 | flags/capacidades para el servidor |
| 0xF9 | puertos UDP (Kad << 16 \| UDP) |
| 0xFA | misc options 1 |
| 0xFB | versión eMule |
| 0xFC | buddy IP |
| 0xFD | buddy UDP |
| 0xFE | misc options 2 (incluye versión Kad) |

Servidor (`ServerTags.h`): nombre 0x01, descripción 0x0B, ping 0x0C, fail 0x0D,
preferencia 0x0E, maxusers 0x87, softfiles 0x88, hardfiles 0x89, lastping 0x90,
versión 0x91, UDP flags 0x92, auxports 0x93, lowidusers 0x94, UDP key 0x95,
etc.

## 3. Hash eD2k

Para un archivo:

1. Se parte en trozos de `9_728_000` bytes.
2. `partHash[i] = MD4(trozo[i])`.
3. `fileHash = MD4(partHash[0] || partHash[1] || ...)`.

Casos límite:

- Archivo vacío: `fileHash = MD4("")` = `31D6CFE0D16AE931B73C59D7E0C089C0`.
- Archivo de una sola parte: `fileHash == partHash[0]` (no hay concatenación).
- El hashset que se envía por `OP_HASHSETANSWER` incluye **solo los hashes de
  parte**; para un archivo de una parte, el contador es 0.

AICH (opcional, fase posterior) es un árbol SHA-1 con bloques de 180 KB. El hash
raíz se codifica en Base32 y aparece en el link como `h=...`. Sirve para
recuperar partes corruptas sin volver a descargarlas enteras; no es necesario
para el primer cliente funcional.

## 4. Links

```
ed2k://|file|NOMBRE|TAMAÑO|HASH_MD4|/
ed2k://|server|IP|PUERTO|/
ed2k://|serverlist|URL|/
```

Campos opcionales del link de archivo:

- `sources,IP:PUERTO[:CRYPTOPTIONS[:USERHASH]],...`
- `p=HASH1:HASH2:...` (hashes de parte)
- `h=BASE32` (hash raíz AICH)

Los delimitadores `|` pueden venir codificados como `%7C` (Chromium los bloquea
en claro). Hay que decodificar antes de parsear, pero sin romper un `%7C` que
forme parte real del nombre. El nombre se sanea: se sustituyen `/` por `_` y se
eliminan caracteres de control; nunca se debe usar tal cual como ruta.

## 5. Protocolo cliente ↔ servidor

### 5.1 Login

Cliente → servidor, TCP `0xE3`, opcode `0x01` (`OP_LOGINREQUEST`):

```
hash16      user hash
uint32      client ID (0 si aún no tenemos)
uint16      puerto TCP
uint32      número de tags
tags        CT_NAME (string)
            CT_VERSION (uint32)
            CT_SERVER_FLAGS (uint32)
            CT_EMULE_VERSION (uint32)
```

`CT_SERVER_FLAGS` anuncia capacidades: zlib `0x00000001`, newtags `0x00000008`,
unicode `0x00000010`, large files `0x00000100`, etc. Para un primer cliente:
zlib + newtags + unicode + largefiles. `CT_EMULE_VERSION` lleva el cliente
compatible en el byte alto (`SO_AMULE = 3`, `SO_EMULE = 0`) y la versión en los
24 bits bajos.

Servidor → cliente, `OP_IDCHANGE` (`0x40`):

```
uint32  nuevo client ID   (0 = login rechazado)
uint32  TCP flags
uint32  aux port          (opcional)
uint32  IP vista por el servidor (opcional)
uint32  puerto de ofuscación TCP (opcional)
```

Si el ID es `>= 0x01000000` es **HighID** (normalmente la IPv4 pública). Si es
menor, es **LowID**: el servidor nos ha asignado un identificador y no somos
alcanzables directamente.

Después llegan `OP_SERVERIDENT` (`0x41`), `OP_SERVERSTATUS` (`0x34`) y
`OP_SERVERMESSAGE` (`0x38`).

### 5.2 Búsqueda

`OP_SEARCHREQUEST` (`0x16`) lleva un árbol de búsqueda:

- String simple: `0x01` + string(uint16 len).
- Booleano: `0x00` + `0x00` AND / `0x01` OR / `0x02` NOT.
- Metadato string: `0x02` + string + uint16 len_nombre + nombre.
- Metadato numérico: `0x03` + uint32 + operador + uint16 len_nombre + nombre.
- Metadato numérico 64-bit: `0x08` + uint64 + operador + nombre.

Operadores: `0` igual, `1` mayor, `2` menor, `3` mayor o igual, `4` menor o
igual, `5` distinto.

Respuesta `OP_SEARCHRESULT` (`0x33`):

```
uint32 count
repetido count:
  hash16
  uint32 client ID
  uint16 puerto
  uint32 número de tags
  tags
```

`OP_QUERY_MORE_RESULT` (`0x21`) pide más resultados.

### 5.3 Fuentes

`OP_GETSOURCES` (`0x19`):

```
hash16
uint32 tamaño            (versión 2)
o uint32 0 + uint64 tamaño  (large files, versión 2large)
```

Respuesta `OP_FOUNDSOURCES` (`0x42`):

```
hash16
uint8 count
repetido count: uint32 ID, uint16 puerto
```

`OP_FOUNDSOURCES_OBFU` (`0x44`) añade un byte de opciones de ofuscación y, si el
bit 0x80 está puesto, el user hash de 16 bytes.

Para pedir fuentes de varios archivos a la vez por UDP:

- `OP_GLOBGETSOURCES` (`0x9A`): `hash16` (una o varias).
- `OP_GLOBGETSOURCES2` (`0x94`): `hash16` + `uint32 tamaño` (o 0 + uint64).
- Respuesta `OP_GLOBFOUNDSOURCES` (`0x9B`): pares hash + lista de fuentes.
- `OP_GLOBSEARCHREQ` (`0x98`) lleva el árbol de búsqueda; `OP_GLOBSEARCHRES`
  (`0x99`) devuelve **un** resultado (hash16 + ID4 + puerto2 + tags).
- Se envían al puerto UDP del servidor, normalmente TCP+4.

### 5.4 Publicar archivos

`OP_OFFERFILES` (`0x15`):

```
uint32 count
repetido count:
  hash16
  uint32 client ID
  uint16 puerto
  uint32 número de tags
  tags (nombre, tamaño, tipo...)
```

El ritmo estándar es **200 archivos por minuto**; algunos servidores anuncian
límites más altos en `OP_SERVERIDENT` (extensión OFFERFILES v1). Publicar más
de la cuenta puede hacer que el servidor ignore el paquete.

### 5.5 Otros opcodes útiles

| opcode | nombre | uso |
|---|---|---|
| 0x14 | OP_GETSERVERLIST | pedir lista de servidores |
| 0x32 | OP_SERVERLIST | recibir lista |
| 0x1C | OP_CALLBACKREQUEST | pedir callback para un LowID |
| 0x35 | OP_CALLBACKREQUESTED | el servidor nos pide conectar a un LowID |
| 0x23 | OP_GETSOURCES_OBFU | fuentes con ofuscación |
| 0x18 | OP_DISCONNECT | desconectar |

## 6. Protocolo cliente ↔ cliente (TCP)

### 6.1 Hello

El cliente que inicia envía `OP_HELLO` (`0x01`, protocolo `0xE3`):

```
uint8  tamaño del hash (0x10)
hash16 user hash
uint32 client ID
uint16 puerto TCP
uint32 número de tags
tags
```

El `OP_HELLO` lleva además, al final, `uint32 serverIP` + `uint16 serverPort`
(la dirección del servidor al que está conectado el emisor; 0.0.0.0:0 si no
tiene servidor).

El receptor responde `OP_HELLOANSWER` (`0x4C`, protocolo `0xE3`):

```
hash16 user hash
uint32 client ID
uint16 puerto TCP
uint32 número de tags
tags
uint32 IP del servidor
uint16 puerto del servidor
```

Ojo: el `OP_HELLO` lleva el byte `0x10` delante del hash; el `OP_HELLOANSWER`
no.

Tags típicos del hello: nombre, versión, `CT_EMULE_UDPPORTS`, misc options 1,
misc options 2, versión eMule. Si el peer es eMule, se envía además
`OP_EMULEINFO` (`0xC5`, opcode `0x01`):

```
uint8  versión eMule
uint8  protocolo (0x01)
uint32 número de tags
tags: compresión, UDP port, UDP ver, source exchange, comments,
      extended requests, features, compatible client, mod version
```

El otro lado responde `OP_EMULEINFOANSWER` (`0x02`). La identificación segura
(RSA, `OP_PUBLICKEY`/`OP_SIGNATURE`) y los créditos son opcionales para el
primer cliente; sin ellos se funciona, pero se tarda más en las colas.

### 6.2 Pedir un archivo

`OP_REQUESTFILENAME` (`0x58`):

```
hash16
(opcional) part status si extended requests > 0
(opcional) complete sources count si > 1
```

Respuesta `OP_REQFILENAMEANSWER` (`0x59`):

```
hash16
string nombre (uint16 len)
```

No lleva el tamaño: el tamaño se conoce por el link o por la búsqueda. Incluir
4 bytes de tamaño aquí rompe la compatibilidad con aMule/eMule.

`OP_SETREQFILEID` (`0x4F`): `hash16`. Respuesta `OP_FILESTATUS` (`0x50`):

```
hash16
uint16 número de partes   (0 = archivo completo)
bytes bit array           ((partes + 7) / 8)
```

Cada bit indica si el peer tiene esa parte.

`OP_HASHSETREQUEST` (`0x51`): `hash16`. Respuesta `OP_HASHSETANSWER` (`0x52`):

```
hash16
uint16 count
hash16 * count
```

### 6.3 Cola de subida

`OP_STARTUPLOADREQ` (`0x54`): `hash16` pide un slot de subida.

Respuestas posibles:

- `OP_ACCEPTUPLOADREQ` (`0x55`): slot concedido.
- `OP_QUEUERANK` (`0x5C`): `uint32` posición en la cola (protocolo eD2k).
- `OP_QUEUERANKING` (`0x60`): `uint16` posición + 10 bytes (protocolo eMule).
- `OP_OUTOFPARTREQS` (`0x57`): vuelve a la cola.
- `OP_CANCELTRANSFER` (`0x56`): cancelado.

Mientras se espera, se puede enviar un “reask” por UDP al puerto del peer:
`OP_REASKFILEPING` (`0x90`, protocolo eMule `0xC5`) con `hash16` y, según la
versión UDP del peer, el estado de partes y el número de fuentes completas.
Respuestas `OP_REASKACK` (`0x91`, `uint16 rank`), `OP_FILENOTFOUND` (`0x92`),
`OP_QUEUEFULL` (`0x93`).

### 6.4 Transferencia

`OP_REQUESTPARTS` (`0x47`):

```
hash16
uint32 start[3]
uint32 end[3]     // exclusivo en el cable
```

`OP_SENDINGPART` (`0x46`):

```
hash16
uint32 start
uint32 end       // exclusivo en el cable
bytes  data      // end - start
```

El `end` del cable es **exclusivo**: pedir `0..65535` significa 65536 bytes.
Un peer puede partir el bloque pedido en varios `OP_SENDINGPART`; hay que
acumular trozos hasta cubrir el bloque solicitado. Internamente MuleZ usa
`end` inclusivo y convierte en el codec.

Para archivos grandes:

- `OP_REQUESTPARTS_I64` (`0xA3`) y `OP_SENDINGPART_I64` (`0xA2`) usan `uint64`.
- `OP_COMPRESSEDPART` (`0x40`) / `OP_COMPRESSEDPART_I64` (`0xA1`) llevan
  `uint32 tamaño_comprimido` en lugar del end, y datos zlib.

Reglas prácticas:

- Pedir como máximo 3 bloques por paquete.
- No cruzar el límite de una parte en una petición: la verificación es por parte.
- El bloque mide 180 KB; el último de cada parte puede ser menor.
- Al recibir un bloque, comprobar que cae dentro de un bloque solicitado y que
  el tamaño cuadra; si no, descartar y penalizar.
- Al completar una parte, verificar su MD4; si falla, marcar corrupta y volver a
  descargarla.

### 6.5 Source Exchange

`OP_REQUESTSOURCES` (`0x81`) / `OP_REQUESTSOURCES2` (`0x83`) piden fuentes a un
peer. `OP_ANSWERSOURCES` (`0x82`) / `OP_ANSWERSOURCES2` (`0x84`) responden con
una lista de fuentes. El formato SX2:

```
uint8 versión (4)
hash16 archivo
uint16 count
repetido:
  uint32 ID
  uint16 puerto
  uint32 IP del servidor
  uint16 puerto del servidor
  hash16 user hash      (si versión >= 2)
  uint8 crypt options   (si versión >= 4)
```

Es una de las vías más eficaces para encontrar fuentes y no depende del
servidor conectado.

### 6.6 Multipacket

`OP_MULTIPACKET` (`0x92`) y `OP_MULTIPACKET_EXT` (`0xA4`) agrupan varias
peticiones en un solo paquete eMule:

```
hash16
uint64 tamaño (solo EXT)
opcode embebido + payload
opcode embebido + payload
...
```

Respuesta `OP_MULTIPACKETANSWER` (`0x93`) con el mismo esquema. Es una
optimización; se puede dejar para la fase 2.

## 7. Kad (DHT)

Kad es una red Kademlia sobre UDP, independiente de los servidores. Permite
buscar palabras clave y fuentes sin servidor central.

- ID de nodo: 128 bits aleatorios.
- Distancia: XOR de 128 bits.
- Tabla de rutas: k-buckets (k≈10) por prefijo.
- Paquete: protocolo `0xE4`, opcode, payload. Comprimido: `0xE5`.
- Contacto en respuestas: `ID16 + IP4 + UDP2 + TCP2 + versión1` = 25 bytes.
- En hello: `ID16 + TCP2 + versión1 + tagcount1 + tags`; la IP y el puerto UDP
  se toman del datagrama.

Opcodes Kad2:

| opcode | nombre |
|---|---|
| 0x01 | BOOTSTRAP_REQ |
| 0x09 | BOOTSTRAP_RES |
| 0x11 | HELLO_REQ |
| 0x19 | HELLO_RES |
| 0x21 | REQ (find node/value) |
| 0x22 | HELLO_RES_ACK |
| 0x29 | RES |
| 0x33 | SEARCH_KEY_REQ |
| 0x34 | SEARCH_SOURCE_REQ |
| 0x35 | SEARCH_NOTES_REQ |
| 0x3B | SEARCH_RES |
| 0x43 | PUBLISH_KEY_REQ |
| 0x44 | PUBLISH_SOURCE_REQ |
| 0x45 | PUBLISH_NOTES_REQ |
| 0x4B | PUBLISH_RES |
| 0x4C | PUBLISH_RES_ACK |
| 0x53 | FIREWALLED2_REQ |
| 0x60 | PING |
| 0x61 | PONG |
| 0x62 | FIREWALLUDP |

`KADEMLIA2_REQ`:

```
uint8  tipo (bits bajos: 0x0B find node, 0x02 find value, 0x04 store)
hash16 target
hash16 receiver ID (el nuestro, para validar)
```

Respuesta `KADEMLIA2_RES`: `target16 + count1 + contactos(25)*count`.

`KADEMLIA2_SEARCH_KEY_REQ`: `target16 + startPosition2 (+ search tree)`.
`KADEMLIA2_SEARCH_SOURCE_REQ`: `target16 + start2 + fileSize8`.

Para un primer cliente **no hace falta Kad**. Los servidores bastan para
encontrar fuentes y descargar. Kad es la fase 3.

## 8. Persistencia

### server.met

```
uint8  0xE0
uint32 número de servidores
repetido:
  IP4
  uint16 puerto
  uint32 número de tags
  tags
```

### .part / .part.met

- `.part` es el archivo de datos, disperso (sparse), del tamaño final.
- `.part.met` guarda: versión, hash del archivo, hashes de parte, tags
  (nombre, tamaño, estado, prioridad, categoría) y la lista de huecos.
- Al cerrar, escribir de forma atómica: fichero temporal + `rename`.
- Nunca confiar en un `.part.met` de otra máquina sin verificar los hashes.

### nodes.dat (Kad)

Lista de contactos Kad (ID, IP, puerto UDP/TCP, versión). Se usa para
bootstrap; se puede sembrar con nodos conocidos.

## 9. Constantes y límites recomendados

| cosa | valor |
|---|---|
| parte | 9.728.000 bytes |
| bloque | 184.320 bytes |
| máximo de fuentes por archivo | 500 (soft), 50 por UDP |
| reintento de fuentes | ~10 min mínimo (para no ser baneado) |
| reintento de servidor | ~13 min |
| slots de subida | 3–5 por defecto |
| rotación de slot | 10 MB o 15 min |
| tamaño máximo de archivo | 256 GB (large files) |
| tamaño máximo de paquete | ~1 MB (validar siempre) |

## 10. Fuentes de verdad en aMule

- `src/include/protocol/ed2k/Client2Server/{TCP,UDP}.h`
- `src/include/protocol/ed2k/Client2Client/{TCP,UDP}.h`
- `src/include/protocol/kad2/Client2Client/{TCP,UDP}.h`
- `src/include/tags/*.h`
- `src/Packet.cpp` — framing y compresión.
- `src/Tag.cpp` — codificación de tags.
- `src/ED2KLink.cpp` — links.
- `src/ServerConnect.cpp` — login.
- `src/ServerSocket.cpp` — opcodes de servidor.
- `src/BaseClient.cpp` — hello y tags de cliente.
- `src/ClientTCPSocket.cpp` — despacho de paquetes.
- `src/DownloadClient.cpp` — descarga.
- `src/UploadClient.cpp` / `UploadPacketBuilder.cpp` — subida.
- `src/KnownFile.cpp` / `PartFile.cpp` / `SHAHashSet.cpp` — hashing y resume.
- `src/kademlia/**` — Kad.

> aMule es GPL-2.0-or-later. Este documento es una especificación de protocolo,
> no una traducción de su código. Si se copia código de aMule, el proyecto debe
> ser GPL.
