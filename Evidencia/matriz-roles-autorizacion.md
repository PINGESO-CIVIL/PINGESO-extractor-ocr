# Matriz de Roles y Autorizaciones — Extractor OCR (PT5)

Definida en `apps/api/internal/auth/auth.go` y aplicada en `apps/api/internal/handler/handler.go` mediante validación **JWT contra JWKS** (cabecera `Authorization: Bearer <token>` o cookie `session` con validación CSRF de `Origin`).

---

## 1. Matriz de Permisos por Rol

| Rol (claim `roles` / `rol`)    | `extracciones:leer`  | `extracciones:operar` | Descripción                                                                                               |
| :----------------------------- | :------------------: | :-------------------: | :-------------------------------------------------------------------------------------------------------- |
| **`admin`**                    |     ✅ Permitido     |     ✅ Permitido      | Acceso total de lectura y ejecución de extracciones OCR.                                                  |
| **`operador`**                 |     ✅ Permitido     |     ✅ Permitido      | Puede ejecutar extracciones OCR (imagen o `documento_id` de Bóveda PT7) y consultar resultados/historial. |
| **`consulta`**                 |     ✅ Permitido     |  ❌ Denegado (`403`)  | Solo lectura del historial y detalle de extracciones OCR.                                                 |
| **Sin rol / Rol desconocido**  | ❌ Denegado (`403`)  |  ❌ Denegado (`403`)  | Autenticado pero sin permisos asignados en la matriz.                                                     |
| **Sin token / Token inválido** | ❌ Rechazado (`401`) | ❌ Rechazado (`401`)  | Falla autenticación JWT/JWKS (`WWW-Authenticate: Bearer`).                                                |

---

## 2. Matriz de Acceso por Endpoint

| Método | Ruta                        | Permiso requerido (`x-permiso`) | `admin`  | `operador` | `consulta` | Sin token |
| :----- | :-------------------------- | :------------------------------ | :------: | :--------: | :--------: | :-------: |
| `GET`  | `/healthz`                  | _Público (sin auth)_            | ✅ `200` |  ✅ `200`  |  ✅ `200`  | ✅ `200`  |
| `GET`  | `/readyz`                   | _Público (sin auth)_            | ✅ `200` |  ✅ `200`  |  ✅ `200`  | ✅ `200`  |
| `GET`  | `/api/v1/extracciones`      | `extracciones:leer`             | ✅ `200` |  ✅ `200`  |  ✅ `200`  | ❌ `401`  |
| `GET`  | `/api/v1/extracciones/{id}` | `extracciones:leer`             | ✅ `200` |  ✅ `200`  |  ✅ `200`  | ❌ `401`  |
| `POST` | `/api/v1/extracciones`      | `extracciones:operar`           | ✅ `201` |  ✅ `201`  |  ❌ `403`  | ❌ `401`  |

---

## 3. Reglas de Seguridad Aplicadas

- **Autenticación (`401 Unauthorized` — RFC 9457):** Valida firma asimétrica (`RS256`, `RS384`, `RS512`, `PS256`, `ES256`, `ES384`) contra JWKS, expiración (`exp` obligatorio con tolerancia de 30s), claim `sub` obligatorio, y opcionalmente `iss` / `aud`.
- **Autorización (`403 Forbidden` — RFC 9457):** Verifica que al menos uno de los roles del JWT conceda el permiso `<recurso>:<accion>` exigido por el endpoint.
- **Defensa CSRF con cookie:** En peticiones mutadoras (`POST`) autenticadas por cookie (`AUTH_COOKIE_NAME`), valida que la cabecera `Origin` coincida con `FRONTEND_URL`.
- **Propagación a Bóveda (PT7):** El JWT original (`Principal.Token`) y el `X-Request-Id` se reenvían al descargar documentos (`GET /api/v1/documentos/{id}/contenido`) y al devolver resultados OCR (`POST /api/v1/documentos/{id}/extraccion`).
- **Bypass de desarrollo:** `AUTH_DEV_BYPASS=true` inyecta `dev-user` con rol `admin`, pero la configuración rechaza iniciar el servicio si se activa fuera de `API_ENV=dev`.
