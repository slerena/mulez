# Interop con aMule / eMule

## Qué se ha probado

Entorno:

- Servidor Linux de pruebas (Fedora 44, x86_64): `amule-nogui` 3.2.0 + `amuled` + `amulecmd`.
- Cliente macOS: `mulezd` (MuleZ) en el puerto 12002.
- aMule en `192.0.2.10:12005`, EC en `127.0.0.1:4713`.

### MuleZ descarga de aMule — **OK**

aMule comparte `mulez-interop.bin` (64 KB). MuleZ lo descarga con un link que
lleva `sources,192.0.2.10:12005` y verifica el hash MD4:

```
4BB87AA8E03C08B3B5638F9B429A86D2  mulez-interop.bin
```

### aMule descarga de MuleZ — **parcial**

aMule parsea el link y muestra la fuente (`0/1`), pero en la prueba LAN no
inicia la conexión al peer. Queda pendiente comprobar si es por tratarse de una
fuente en la misma LAN / misma IP o por la política de fuentes de aMule. El
camino de subida de MuleZ está probado contra otro MuleZ y contra el fake peer.

## Correcciones de protocolo descubiertas con aMule

Estas diferencias no se ven con un fake peer permisivo y son obligatorias para
interoperar:

| Punto | Formato real |
|---|---|
| `OP_HELLO` | después de los tags lleva `serverIP` (4) + `serverPort` (2) |
| `OP_REQFILENAMEANSWER` | `hash16 + string16(nombre)`; **no** lleva tamaño |
| hashset de una sola parte | no se pide: eMule/aMule no responden |
| `OP_SENDINGPART` | el `end` del cable es **exclusivo** |
| `OP_REQUESTPARTS` | el `end` del cable también es **exclusivo** |
| bloque solicitado | el peer puede partirlo en varios `OP_SENDINGPART` |

También hay que respetar el **user hash estable por IP:puerto**: aMule banea
cuando el mismo peer cambia de hash. Usa siempre un `state.json` persistente y
no borres el directorio de datos entre pruebas.

## Configuración de aMule usada

```ini
[eMule]
Port=12005
UDPPort=12008
IncomingDir=/path/to/amule-share
Autoconnect=0
ConnectToED2K=1
ConnectToKad=0
FilterLanIPs=0
ParanoidFiltering=0
AddServerListFromServer=0
AddServerListFromClient=0

[ExternalConnect]
AcceptExternalConnections=1
ECAddress=127.0.0.1
ECPort=4713
ECPassword=<md5 de la contraseña>
```

Además, para pruebas LAN:

```ini
[eMule]
IpFilterClients=0
IpFilterServers=0
```

Con el filtro de IP activo, aMule acepta el TCP y luego lo cierra sin responder
al hello.

## Comandos

```sh
# Ver estado de aMule
amulecmd -p 4713 -P <password> -c "Status"
amulecmd -p 4713 -P <password> -c "Show DL"
amulecmd -p 4713 -P <password> -c "Show UL"

# Añadir un link con fuente directa
amulecmd -p 4713 -P <password> \
  -c "Add ed2k://|file|fichero.bin|65536|HASH|sources,192.0.2.37:12002|/"
```

## Siguiente paso

1. Investigar por qué aMule no diala fuentes LAN en la prueba inversa.
2. Publicar archivos de MuleZ con `OP_OFFERFILES` para que aMule los encuentre
   por el servidor, sin depender de `sources,`.
3. Probar con aMule en otra máquina/VM (IP distinta) para descartar el caso
   “misma LAN/ misma IP”.
