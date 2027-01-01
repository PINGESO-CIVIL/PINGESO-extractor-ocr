# Evidencia de Lógica, Persistencia, Seguridad e Idempotencia — Extractor OCR (PT5)

**Fecha de ejecución:** 2026-12-17  
**Entorno verificado:**

- **API:** Contenedor real `extractor-ocr-api:local` (Go + Tesseract OCR real, `AUTH_DEV_BYPASS=false`)
- **Base de datos:** PostgreSQL 17 (`extractor_ocr_db`, migraciones Goose aplicadas: `extracciones`, `auditoria`, `idempotencia`)
- **Autenticación:** JWT RS256 validado mediante endpoint JWKS (`/.well-known/jwks.json`)
- **Integración externa:** Bóveda Documental (PT7) sirviendo `factura.png` (`14052 bytes`) y recibiendo el resultado OCR con reenvío de `Authorization: Bearer` y `X-Request-Id`

---

## Parte 1: Lógica de Negocio, Integración Bóveda (PT7) y Persistencia

### 1.1. Solicitud de extracción con `documento_id` de Bóveda (`POST /api/v1/extracciones` → `201 Created`)

**Petición (Rol `operador`, permiso `extracciones:operar`):**

```http
POST /api/v1/extracciones HTTP/1.1
Authorization: Bearer <JWT_OPERADOR>
Idempotency-Key: demo-ppt-idem-220508
X-Request-Id: req-ppt-flujo-001
Content-Type: multipart/form-data

documento_id=11111111-1111-4111-8111-111111111111
```

**Respuesta real de la API:**

```http
HTTP/1.1 201 Created
Content-Type: application/json
Location: /api/v1/extracciones/40bc87e8-3960-45af-a6f1-310e074340cd
Vary: Origin
X-Request-Id: req-ppt-flujo-001
Date: Fri, 18 Dec 2026 01:05:10 GMT
Content-Length: 440

{
  "id": "40bc87e8-3960-45af-a6f1-310e074340cd",
  "documento_id": "11111111-1111-4111-8111-111111111111",
  "nombre_archivo": "factura.png",
  "estado": "completado",
  "texto_extraido": "FACTURA ELECTRONICA 1234\nTOTAL A PAGAR 15990 CLP",
  "confianza_promedio": 0.9333,
  "bloques": [
    { "linea": 1, "texto": "FACTURA ELECTRONICA 1234", "confianza": 0.9402 },
    { "linea": 2, "texto": "TOTAL A PAGAR 15990 CLP", "confianza": 0.9291 }
  ],
  "fecha_creacion": "2026-12-18T01:05:09.069552Z"
}
```

### 1.2. Evidencia de Bóveda (PT7) enviando documento y recibiendo el resultado OCR

Log registrado por el servicio de Bóveda (PT7), confirmando descarga del documento, envío del resultado OCR y propagación de `Authorization: Bearer` y `X-Request-Id`:

```text
[2026-12-17T22:05:09-03:00] BOVEDA_GET_DOCUMENTO method=GET path=/api/v1/documentos/11111111-1111-4111-8111-111111111111/contenido bearer_reenviado=true X-Request-Id=req-ppt-flujo-001 -> 200 OK (factura.png, 14052 bytes)
[2026-12-17T22:05:10-03:00] BOVEDA_POST_EXTRACCION method=POST path=/api/v1/documentos/11111111-1111-4111-8111-111111111111/extraccion bearer_reenviado=true X-Request-Id=req-ppt-flujo-001 Idempotency-Key=<EXTRACCION_ID> body={"bloques":[{"confianza":0.9402,"linea":1,"texto":"FACTURA ELECTRONICA 1234"},{"confianza":0.9291,"linea":2,"texto":"TOTAL A PAGAR 15990 CLP"}],"confianza_promedio":0.9333,"extraccion_id":"40bc87e8-3960-45af-a6f1-310e074340cd","texto_extraido":"FACTURA ELECTRONICA 1234\nTOTAL A PAGAR 15990 CLP"} -> 204 No Content
```

### 1.3. API devuelve el registro guardado (`GET /api/v1/extracciones/{id}` y `GET /api/v1/extracciones`)

**Consulta por ID (Rol `consulta`, permiso `extracciones:leer` → `200 OK`):**

```http
HTTP/1.1 200 OK
Content-Type: application/json
Vary: Origin
X-Request-Id: req-ppt-get-001
Date: Fri, 18 Dec 2026 01:05:32 GMT
Content-Length: 440

{
  "id": "40bc87e8-3960-45af-a6f1-310e074340cd",
  "documento_id": "11111111-1111-4111-8111-111111111111",
  "nombre_archivo": "factura.png",
  "estado": "completado",
  "texto_extraido": "FACTURA ELECTRONICA 1234\nTOTAL A PAGAR 15990 CLP",
  "confianza_promedio": 0.9333,
  "bloques": [
    { "linea": 1, "texto": "FACTURA ELECTRONICA 1234", "confianza": 0.9402 },
    { "linea": 2, "texto": "TOTAL A PAGAR 15990 CLP", "confianza": 0.9291 }
  ],
  "fecha_creacion": "2026-12-18T01:05:09.069552Z"
}
```

**Consulta de historial (`GET /api/v1/extracciones?limite=3` → `200 OK`):**
El primer elemento retornado corresponde al registro recién persistido (`40bc87e8-3960-45af-a6f1-310e074340cd`) junto al historial previo en PostgreSQL.

### 1.4. Persistencia en PostgreSQL (`extracciones`, `auditoria`, `idempotencia`)

**Tabla `extracciones` (Migración `00001`):**

```text
                  id                  |             documento_id             | nombre_archivo |   estado   | confianza_promedio |   creado_por    |      texto_preview       |        fecha_creacion
--------------------------------------+--------------------------------------+----------------+------------+--------------------+-----------------+--------------------------+-------------------------------
 40bc87e8-3960-45af-a6f1-310e074340cd | 11111111-1111-4111-8111-111111111111 | factura.png    | completado |             0.9333 | operador-ppt-01 | FACTURA ELECTRONICA 1234+| 2026-12-18 01:05:09.069552+00
                                      |                                      |                |            |                    |                 | TOTAL A PAGAR 15990 CLP  |
(1 row)
```

**Tabla `auditoria` (Migración `00002` — trazabilidad de creación y completado):**

```text
 id |  entidad   |              entidad_id              |        accion        |      actor      |    request_id     |                                                                            detalle                                                                            |             fecha
----+------------+--------------------------------------+----------------------+-----------------+-------------------+---------------------------------------------------------------------------------------------------------------------------------------------------------------+-------------------------------
  7 | extraccion | 40bc87e8-3960-45af-a6f1-310e074340cd | extraccion.crear     | operador-ppt-01 | req-ppt-flujo-001 | {"sha256": "7bb103ecdd323761daab3862f1d8c968fc998897db0541a690aeb89b4a1819a9", "documento_id": "11111111-1111-4111-8111-111111111111", "tamano_bytes": 14052} | 2026-12-18 01:05:09.069552+00
  8 | extraccion | 40bc87e8-3960-45af-a6f1-310e074340cd | extraccion.completar | operador-ppt-01 | req-ppt-flujo-001 | {"lineas": 2, "confianza_promedio": 0.9333}                                                                                                                   | 2026-12-18 01:05:10.238176+00
(2 rows)
```

**Tabla `idempotencia` (Migración `00003` — control de solicitudes repetidas):**

```text
      actor      |        clave         |   estado   |            extraccion_id             |   hash_preview   |        fecha_creacion
-----------------+----------------------+------------+--------------------------------------+------------------+-------------------------------
 operador-ppt-01 | demo-ppt-idem-220508 | completada | 40bc87e8-3960-45af-a6f1-310e074340cd | a90a861115446332 | 2026-12-18 01:05:08.942316+00
(1 row)
```

---

## Parte 2: Seguridad (JWT/JWKS, Roles) y Duplicidad de `Idempotency-Key`

### 2.1. Petición sin Token (`401 Unauthorized` — RFC 9457)

```http
HTTP/1.1 401 Unauthorized
Content-Type: application/problem+json
Vary: Origin
Www-Authenticate: Bearer realm="extractor-ocr"
X-Request-Id: req-ppt-sec-401
Date: Fri, 18 Dec 2026 01:06:04 GMT
Content-Length: 181

{
  "type": "https://httpstatuses.io/401",
  "title": "No autenticado",
  "status": 401,
  "detail": "Se requiere autenticación.",
  "instance": "/api/v1/extracciones",
  "request_id": "req-ppt-sec-401"
}
```

### 2.2. Rechazo por Rol del Usuario (`consulta` en `POST /api/v1/extracciones` → `403 Forbidden` — RFC 9457)

El rol `consulta` posee únicamente `extracciones:leer` (permitido en `GET`), por lo que la matriz de permisos rechaza la operación `POST` que exige `extracciones:operar`:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/problem+json
Vary: Origin
X-Request-Id: req-ppt-sec-403
Date: Fri, 18 Dec 2026 01:06:04 GMT
Content-Length: 202

{
  "type": "https://httpstatuses.io/403",
  "title": "Acceso denegado",
  "status": 403,
  "detail": "Tu rol no tiene el permiso extracciones:operar.",
  "instance": "/api/v1/extracciones",
  "request_id": "req-ppt-sec-403"
}
```

### 2.3. Duplicidad de `Idempotency-Key` — Caso A: Replay con mismo payload (`201 Created` + `Idempotent-Replayed: true`)

Al repetir `POST /api/v1/extracciones` con la misma clave `demo-ppt-idem-220508` y el mismo `documento_id`, la API retorna el mismo recurso (`40bc87e8-3960-45af-a6f1-310e074340cd`) con el header `Idempotent-Replayed: true`, **sin re-ejecutar Tesseract, sin duplicar filas en PostgreSQL (`count = 1`) y sin volver a llamar a Bóveda PT7**:

```http
HTTP/1.1 201 Created
Content-Type: application/json
Idempotent-Replayed: true
Location: /api/v1/extracciones/40bc87e8-3960-45af-a6f1-310e074340cd
Vary: Origin
X-Request-Id: req-ppt-idem-replay
Date: Fri, 18 Dec 2026 01:06:04 GMT
Content-Length: 440

{
  "id": "40bc87e8-3960-45af-a6f1-310e074340cd",
  "documento_id": "11111111-1111-4111-8111-111111111111",
  "nombre_archivo": "factura.png",
  "estado": "completado",
  "texto_extraido": "FACTURA ELECTRONICA 1234\nTOTAL A PAGAR 15990 CLP",
  "confianza_promedio": 0.9333,
  "bloques": [
    { "linea": 1, "texto": "FACTURA ELECTRONICA 1234", "confianza": 0.9402 },
    { "linea": 2, "texto": "TOTAL A PAGAR 15990 CLP", "confianza": 0.9291 }
  ],
  "fecha_creacion": "2026-12-18T01:05:09.069552Z"
}
```

### 2.4. Duplicidad de `Idempotency-Key` — Caso B: Reutilización con payload distinto (`422 Unprocessable Entity` — RFC 9457)

Al reutilizar `demo-ppt-idem-220508` con otro `documento_id` (`22222222-2222-4222-8222-222222222222`), el hash de la petición difiere del registrado en la tabla `idempotencia` y se rechaza conforme a RFC 9457:

```http
HTTP/1.1 422 Unprocessable Entity
Content-Type: application/problem+json
Vary: Origin
X-Request-Id: req-ppt-idem-conflicto
Date: Fri, 18 Dec 2026 01:06:04 GMT
Content-Length: 229

{
  "type": "https://httpstatuses.io/422",
  "title": "Contenido no procesable",
  "status": 422,
  "detail": "La Idempotency-Key ya fue usada con una petición distinta.",
  "instance": "/api/v1/extracciones",
  "request_id": "req-ppt-idem-conflicto"
}
```

### 2.5. Verificación de unicidad tras los reintentos

```text
 total_extracciones_doc
------------------------
                      1
(1 row)
```

El log de Bóveda PT7 permaneció exactamente en 2 eventos (1 `GET /contenido` + 1 `POST /extraccion`).
