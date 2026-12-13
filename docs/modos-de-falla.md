# Modos de Falla — Servicio Extractor OCR (Grupo 5 - PT5)

Documento de resiliencia y modos de falla del microservicio **Extractor OCR** de acuerdo con el estándar técnico **DAS (Desarrollo de Microservicios)**.

---

## 1. Alcance y Contexto del Servicio

* **Propósito:** Recibir imágenes digitalizadas (directamente o referenciadas desde la Bóveda Documental), procesarlas mediante extracción óptica de caracteres (OCR) y retornar el contenido estructurado en formato JSON.
* **Dependencias Externas:** Bóveda Documental (PT7).
* **Base de Datos Propia:** PostgreSQL 17 (almacenamiento de auditoría, trazabilidad y registro de extracciones).
* **Estándar de Errores:** Todos los errores retornan payloads estructurados conforme a **RFC 9457** (`application/problem+json`), sin exponer trazas de depuración, rutas internas ni detalles de infraestructura.

---

## 2. Matriz de Modos de Falla

| ID | Modo de Falla | Causa Raíz Potencial | Mitigación / Qué la Impide | Código HTTP / Comportamiento | Cómo se Verifica |
|:---|:---|:---|:---|:---:|:---|
| **MF-01** | Base de datos PostgreSQL no disponible o caída | Problemas de red, contenedor de base de datos detenido o saturación del pool de conexiones | Conexión con timeout explícito (5s), `/readyz` consulta PostgreSQL con límite de 2s y las operaciones devuelven errores RFC 9457 sin exponer detalles SQL | `503 Service Unavailable` en `/readyz`; `500 Internal Server Error` en operaciones de datos | E2E `go test ./e2e -run TestE2EBinarioRealSalud` verifica `/healthz` (`200`) y `/readyz` (`200`) contra PostgreSQL real; para la caída (`503`), detener `extractor-ocr-db` en Compose y consultar `GET /readyz`. |
| **MF-02** | Formato de archivo de imagen no soportado o inválido | Cliente envía archivos binarios ejecutables, documentos de texto plano u otros formatos no soportados por el motor OCR | Detección por firma (magic bytes), sin confiar en el `Content-Type` declarado; se aceptan `image/png`, `image/jpeg`, `image/tiff` y `image/webp` | `415 Unsupported Media Type` con mensaje RFC 9457 | `go test ./internal/ocr -run TestPrepararRechazos` y E2E `go test ./e2e -run TestE2ERechazosYResiliencia` (`415` RFC 9457). |
| **MF-03** | Tamaño de imagen excede el límite permitido (*Payload Too Large*) | Intento de subida de imágenes gigantes o ataques de saturación de memoria | `http.MaxBytesReader` limita el cuerpo multipart y el servicio limita el archivo a 10 MiB | `413 Content Too Large` | E2E `go test ./e2e -run 'TestE2ERechazosYResiliencia/MF-03'` verifica el rechazo `413` RFC 9457 cuando el archivo supera `MAX_UPLOAD_BYTES`. |
| **MF-04** | Imagen corrupta, vacía o con cabeceras dañadas | Transferencia de red incompleta, archivo de 0 bytes o corrupción de mapa de bits | Decodificación y validación de dimensiones antes de ejecutar Tesseract; el error se devuelve sin provocar `panic` | `422 Unprocessable Content` | `go test ./internal/ocr -run TestPrepararRechazos` y E2E `go test ./e2e -run TestE2ERechazosYResiliencia` (`422` RFC 9457). |
| **MF-05** | Timeout o agotamiento de tiempo en procesamiento OCR | Imágenes de muy alta densidad, saturación de CPU o bloqueo en el motor OCR | `OCR_TIMEOUT` controla el límite: 20s por defecto, configurable entre 1s y 2m. El contexto cancela Tesseract al expirar | `504 Gateway Timeout` | `go test ./internal/ocr -run 'TestTesseractErrores/timeout'` verifica que el motor se cancela al vencer el contexto; la traducción HTTP está en el handler. |
| **MF-06** | Indisponibilidad o timeout de dependencia externa (Bóveda Documental - PT7) | Servicio PT7 caído, error de red interna o respuesta lenta al obtener el documento original | `HTTP_CLIENT_TIMEOUT` es 5s por defecto (configurable entre 1s y 30s); se propagan JWT y `X-Request-Id`. No hay circuit breaker implementado | `502 Bad Gateway` para respuestas inesperadas de PT7; `503 Service Unavailable` para timeout o dependencia no disponible | `go test ./internal/boveda` y E2E `go test ./e2e -run 'TestE2ERechazosYResiliencia/MF-06'` verifican tanto error `500` de PT7 (`502` sin confirmar extracción) como timeout (`503`). |
| **MF-07** | Inyección SQL en metadatos o identificadores de documentos | Entrada maliciosa del usuario en campos de texto, nombres de archivo o etiquetas | Queries parametrizadas (`$1`, `$2`, ...) mediante pgx/sqlc; el código generado no se edita a mano | Las entradas se tratan como valores, no como SQL ejecutable | Revisión de `db/queries/` y paso `Código sqlc sin desfase` en `.github/workflows/ci.yml` comprueban el uso y sincronización de queries parametrizadas. |
| **MF-08** | Peticiones CORS preflight no autorizadas | Solicitudes OPTIONS o cross-origin desde dominios o puertos no autorizados | Middleware centralizado que solo añade cabeceras CORS para el origen configurado en `FRONTEND_URL` | Preflight `OPTIONS` responde `204`; un origen ajeno no recibe `Access-Control-Allow-Origin` y el navegador bloquea el acceso | E2E `go test ./e2e -run 'TestE2ESaludYCORSEnProceso/MF-08'` verifica preflight `OPTIONS` (`204`) para el origen autorizado (`Access-Control-Allow-Origin` presente) y para uno ajeno (cabecera ausente). |
| **MF-09** | Reintento concurrente o reutilización conflictiva de `Idempotency-Key` | Doble envío simultáneo de una extracción o uso de la misma clave con otra imagen/`documento_id` | Reserva atómica de clave en PostgreSQL (`db/queries/idempotencia.sql`) por actor y hash de petición. En errores manejados se libera la clave; si el proceso cae después de reservarla y antes de asociar una extracción, la reserva huérfana no se limpia actualmente y puede quedar bloqueada | `201` con `Idempotent-Replayed: true` si ya completó con el mismo payload; `409 Conflict` si sigue en curso; `422 Unprocessable Content` si el payload difiere | E2E `go test ./e2e -run TestE2EConcurrenciaIdempotencia` (concurrencia, replay `201`, conflicto `422`) y run en rojo verificado con `go test -tags sinproteccion_idempotencia ./e2e -run TestE2EConcurrenciaIdempotencia`. |
| **MF-10** | Token JWT ausente, inválido o sin permiso (incluyendo JWKS/CSRF) | Cliente sin sesión, token expirado/manipulado, rol insuficiente, origen ajeno en cookie o servicio de Identidad (`AUTH_JWKS_URL`) inaccesible | Validación de firma con JWKS y claims `exp` y `sub`; `iss` y `aud` se validan solo si `AUTH_ISSUER` y `AUTH_AUDIENCE` están configurados. Aplica la matriz de permisos (`extracciones:leer`, `extracciones:operar`) y, al usar cookie en una petición que modifica datos, rechaza un `Origin` presente que no coincida con `FRONTEND_URL` (no rechaza la ausencia de `Origin`) | `401 Unauthorized` (con `WWW-Authenticate`) si falta token o es inválido; `403 Forbidden` si el rol no tiene permiso o si una petición con cookie incluye un `Origin` ajeno | `go test ./internal/auth` (`apps/api/internal/auth/acceso_test.go`) cubre la matriz por rol, tokens inválidos y `Origin` en cookie; además E2E `TestE2ERechazosYResiliencia/MF-10` y `TestE2EGoldenYFechas` validan `401`/`403` sobre la ruta real. |

---

## 3. Estrategia de Salud y Observabilidad

1. **Liveness Probe (`GET /healthz`):**
   * Determina si el proceso de la API está vivo y sirviendo peticiones HTTP.
   * Retorna `200 OK` (`ok`). No consulta dependencias externas ni bases de datos.

2. **Readiness Probe (`GET /readyz`):**
   * Verifica la conectividad activa con PostgreSQL con un timeout estricto de 2 segundos (`PingContext`).
   * Retorna `200 OK` (`ready`) si la base está operativa.
   * Retorna `503 Service Unavailable` si PostgreSQL no responde o el pool no puede entregar una conexión en el tiempo límite.

3. **Logs Estructurados y Auditoría:**
   * Utilización de `log/slog` en formato JSON a `stdout`.
   * Todo log incluye: `servicio="extractor-ocr"`, `version`, `request_id`, `metodo`, `ruta`, `estado` y `duracion_ms`.
   * Queda estrictamente prohibido registrar tokens, secretos o el payload binario completo de las imágenes.
