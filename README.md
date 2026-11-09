# MuleZ

Cliente P2P compatible con las redes **eD2k** y **Kad** de eMule, escrito en Go
y multiplataforma (macOS, Linux y Windows).

> Estado: **M0 en curso**. Ya existe el módulo Go, el codec de paquetes y tags,
> el hashing eD2k, el parser de links y una CLI para hashear archivos. Todavía
> no hay conexión a la red ni interfaz gráfica.

## Uso rápido

```sh
go test ./...
go run ./cmd/mulez-hash /ruta/a/archivo
```

Salida:

```
A448017AAF21D8525FC10AE87AA6729D  /ruta/a/archivo
ed2k://|file|archivo|3|A448017AAF21D8525FC10AE87AA6729D|/
```

## Documentación

- [`docs/ANALISIS-AMULE.md`](docs/ANALISIS-AMULE.md) — qué es aMule, cómo está
  organizado, qué partes sirven de referencia y cuáles no.
- [`docs/PROTOCOLO-ED2K.md`](docs/PROTOCOLO-ED2K.md) — referencia de protocolo:
  framing, tags, hashing, links, servidores, peers y Kad.
- [`docs/ARQUITECTURA.md`](docs/ARQUITECTURA.md) — arquitectura Go propuesta:
  actores, paquetes, persistencia, red, UI y testing.
- [`docs/ROADMAP.md`](docs/ROADMAP.md) — fases, criterios de aceptación y
  riesgos.

## Objetivo de la primera versión

Un cliente que:

1. Se conecte a servidores eD2k y obtenga HighID.
2. Busque archivos y pida fuentes.
3. Descargue un archivo por partes, verificando MD4 y reanudando tras reinicio.
4. Comparta archivos y atienda subidas con una cola justa.
5. Funcione en macOS, Linux y Windows con el mismo núcleo.

Kad, LowID, AICH, ofuscación, créditos, IPv6 y NAT traversal quedan para fases
posteriores.

## Decisiones pendientes

- Nombre definitivo y licencia (GPL-2.0+ vs MIT).
- UI: daemon + API + Fyne, app monolítica Fyne, o web.
- Alcance de la v1: solo eD2k o también Kad; solo HighID o también LowID.
- Repositorio remoto y convención de ramas.

## Referencias

- aMule: <https://github.com/amule-org/amule> (GPL-2.0-or-later).
- eMule: <https://www.emule-project.com/> (GPL-2.0).
- Prior art en Go: `monkeyWie/goed2k` (MIT), `XiaoYouChR/Kelpie` (MIT),
  `i234dev/MyMule` (GPL-3.0).
