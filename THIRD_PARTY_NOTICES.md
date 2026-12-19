# Avisos de terceros

MuleZ se distribuye bajo la licencia MIT (ver [`LICENSE`](LICENSE)).
Los textos completos de las licencias de las dependencias se recopilan en
[`THIRD_PARTY_LICENSES/`](THIRD_PARTY_LICENSES/).

MuleZ incorpora las siguientes dependencias de terceros.

## anacrolix/torrent

- Proyecto: https://github.com/anacrolix/torrent
- Uso: motor BitTorrent embebido en el daemon.
- Licencia: Mozilla Public License 2.0 (MPL-2.0).
- Texto de la licencia: https://mozilla.org/MPL/2.0/

No se han modificado ficheros fuente de esta dependencia. Si en el futuro se
mantiene un fork con cambios, se declarará mediante `replace` en `go.mod` y se
publicará el repositorio del fork con sus modificaciones, conforme a la MPL-2.0.

## Kelpie

- Proyecto: https://github.com/XiaoYouChR/Kelpie
- Uso: referencia de protocolo y adaptación de la implementación de eMule
  Secure User Identification (claves RSA de 384 bits, firma PKCS#1 v1.5 con
  SHA-1) y del modelo de créditos por peer en `internal/identity/`.
- Licencia: MIT License.
- Texto de la licencia: https://github.com/XiaoYouChR/Kelpie/blob/main/LICENSE

Copyright (c) 2026 XiaoYouChR. Permission is hereby granted, free of charge, to
any person obtaining a copy of this software and associated documentation files
(the "Software"), to deal in the Software without restriction, including
without limitation the rights to use, copy, modify, merge, publish, distribute,
sublicense, and/or sell copies of the Software, and to permit persons to whom
the Software is furnished to do so, subject to the following conditions: The
above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software. THE SOFTWARE IS PROVIDED "AS
IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT
LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE
AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF
CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE
SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

## hls.js

- Proyecto: https://github.com/video-dev/hls.js
- Uso: reproducción de HLS en el navegador; `internal/api/web/hls.min.js` es la
  distribución minificada v1.5.17 incluida en la web embebida.
- Licencia: Apache License 2.0.
- Texto de la licencia: https://www.apache.org/licenses/LICENSE-2.0

El resto de dependencias transitivas conservan sus licencias originales; pueden
consultarse con `go list -m -json all` y en el repositorio de cada módulo.
