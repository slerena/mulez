# DLNA / UPnP en MuleZ

MuleZ incorpora un servidor DLNA/UPnP-AV para ver la carpeta de descargas en
una Smart TV sin depender de `minidlna`.

## Qué implementa

- Descubrimiento SSDP en `239.255.255.250:1900`.
- Descripción UPnP en `/rootDesc.xml`.
- `ContentDirectory` SOAP con `Browse` y paginación.
- `ConnectionManager` con `GetProtocolInfo`.
- HTTP de medios con `Range`, necesario para reproducir y hacer seek.
- Indexación recursiva de la carpeta de descargas.
- Reindexado automático cada 30 segundos y manual desde la API.

## Configuración

Ajustes:

```text
DLNAEnabled       true|false
DLNAPort          8200
DLNAFriendlyName  MuleZ
```

La carpeta servida es la misma que `download_dir` de MuleZ. En la configuración
de `server` es:

```text
/home/mulez/mulez/data/downloads
```

Puertos:

```text
8200/TCP   HTTP y descripción
1900/UDP   SSDP
```

Los cambios de nombre, puerto o activación requieren reiniciar `mulezd`.

## Uso desde la TV

La TV y el servidor tienen que estar en la misma LAN. En una LG webOS:

1. Home → **Media Server** / **Servidor multimedia**.
2. Seleccionar **MuleZ**.
3. Abrir la carpeta **downloads**.
4. Reproducir el archivo.

También puede aparecer dentro de la app **Photo & Video** → **Devices**.

## API

```text
GET  /api/dlna
POST /api/dlna/rescan
```

`GET /api/dlna` devuelve el estado, URL de descripción, número de archivos y
carpetas, y el último escaneo.

## Notas

- DLNA no tiene autenticación: cualquier equipo de la LAN puede leer la carpeta.
- Los archivos `.part`, ocultos y enlaces simbólicos no se indexan.
- El televisor decide qué códecs puede reproducir; si un MKV/AVI no arranca,
  hay que remuxear o transcodecarlo.
