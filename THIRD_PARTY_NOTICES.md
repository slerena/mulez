# Avisos de terceros

MuleZ incorpora las siguientes dependencias de terceros.

## anacrolix/torrent

- Proyecto: https://github.com/anacrolix/torrent
- Uso: motor BitTorrent embebido en el daemon.
- Licencia: Mozilla Public License 2.0 (MPL-2.0).
- Texto de la licencia: https://mozilla.org/MPL/2.0/

No se han modificado ficheros fuente de esta dependencia. Si en el futuro se
mantiene un fork con cambios, se declarará mediante `replace` en `go.mod` y se
publicará el repositorio del fork con sus modificaciones, conforme a la MPL-2.0.

## hls.js

- Proyecto: https://github.com/video-dev/hls.js
- Uso: reproducción de HLS en el navegador; `internal/api/web/hls.min.js` es la
  distribución minificada v1.5.17 incluida en la web embebida.
- Licencia: Apache License 2.0.
- Texto de la licencia: https://www.apache.org/licenses/LICENSE-2.0

El resto de dependencias transitivas conservan sus licencias originales; pueden
consultarse con `go list -m -json all` y en el repositorio de cada módulo.
