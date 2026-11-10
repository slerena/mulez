# TODO — MuleZ

Ideas aprobadas para el backlog. No se consideran cerradas hasta tener
criterio de aceptación verificado y `go test -race ./...` en verde.

## [ ] MuleZ Cinema — ver mientras se descarga

**Origen:** propuesta 3 del listado de ideas.

**Objetivo:** reproducir vídeo desde la web mientras el torrent sigue
descargándose, sin esperar a completar el archivo.

Alcance:

- endpoint HTTP con `Range` y token temporal para el reproductor,
- priorización secuencial de piezas alrededor del punto de reproducción,
- buffer mínimo antes de permitir “Ver ahora”,
- seek dentro de las partes ya descargadas,
- selector de audio/subtítulos cuando el contenedor lo permita,
- integración con el detalle del torrent: botón **Ver ahora**,
- cancelación limpia del streaming sin borrar el torrent.

Fuera de alcance inicial:

- transcodificación en tiempo real,
- streaming de eD2k o de torrents sin metadatos,
- DRM.

**Aceptación:** con un torrent de vídeo con peers, abrir el reproductor en
menos de 5 segundos, reproducir sin cortes con un buffer pequeño y hacer seek
dentro de la zona ya descargada. El endpoint rechaza peticiones sin token.

## [ ] AutoPilot — reglas y automatización

**Origen:** propuesta 4 del listado de ideas.

**Objetivo:** que MuleZ pueda descargar y organizar contenido de forma
desatendida a partir de búsquedas, feeds y reglas del usuario.

Alcance:

- reglas persistentes con condiciones:
  - consulta o feed RSS,
  - red (eD2k/Kad/torrent),
  - tamaño mínimo/máximo,
  - tipo de archivo,
  - fuentes/seeds mínimos,
  - ventana horaria,
- acciones:
  - añadir a descargas,
  - pausar/reanudar,
  - mover/renombrar al completar,
  - buscar subtítulos (fase posterior),
  - notificar por webhook,
- historial de ejecuciones y errores,
- panel de automatizaciones en la web,
- límite de ejecuciones para no crear bucles,
- idempotencia: una misma coincidencia no se descarga dos veces.

Fuera de alcance inicial:

- integración directa con Sonarr/Radarr,
- edición de metadatos de biblioteca,
- reglas basadas en contenido multimedia (codec, resolución) sin parser previo.

**Aceptación:** crear una regla que detecte una búsqueda de prueba, añada el
archivo una sola vez, respete la ventana horaria y registre la ejecución.
Tests de reglas y scheduler con `-race`.

## Orden sugerido

1. MuleZ Cinema: mayor impacto visual y reutiliza el mapa de piezas.
2. AutoPilot: más valor de retención, pero requiere motor de reglas y scheduler.
