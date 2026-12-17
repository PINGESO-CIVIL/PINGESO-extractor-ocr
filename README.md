# Microservicio Extractor OCR (Grupo 5 — DAS PT5)

Repositorio base del microservicio **Extractor OCR** correspondiente al **Paquete de Trabajo 5 (PT5)**, siguiendo los lineamientos técnicos del curso **DAS (Desarrollo de Microservicios)**.

### Enlaces de Evidencia

- **Pipeline de CI (GitHub Actions):** [GitHub Actions — extractor-ocr](https://github.com/PINGESO-CIVIL/PINGESO-extractor-ocr/actions)
- **Panel de SonarQube (instancia local):** [http://localhost:9000/dashboard?id=extractor-ocr](http://localhost:9000/dashboard?id=extractor-ocr) (Clave del proyecto: `extractor-ocr`)

---

## 1. Alcance del Microservicio (PT5)

- **Objetivo:** Recibir imágenes digitalizadas (directamente o por referencia), procesar la extracción óptica de caracteres (OCR) y retornar el texto extraído y estructurado en formato JSON.
- **Dependencias:** Bóveda Documental (PT7).
- **Mock Requerido (Hito 1):** Simulación del envío final con JSON estático, registrando el resultado por consola.
- **Protección de Rama `main`:** Requiere activar en GitHub (_Settings > Branches_): PR obligatorio con al menos 1 aprobación y checks obligatorios `calidad`, `seguridad`, `imagen`.

---

## 2. Composición y Estructura del Repositorio

El proyecto implementa una arquitectura desacoplada basada en contratos (**API-First**) y principios de **Clean Architecture** y **Shift-Left Security**.

```text
extractor-ocr/
├── apps/
│   ├── api/                          # Backend en Go (módulo extractor-ocr)
│   │   ├── cmd/
│   │   │   ├── api/                  # Punto de entrada de la API HTTP
│   │   │   ├── migrate/              # Binario que aplica las migraciones goose (corre antes que la API)
│   │   │   └── openapi/              # Generador del contrato OpenAPI 3.1 desde structs Huma
│   │   ├── db/
│   │   │   ├── migrations/           # Migraciones goose (extracciones, auditoría, idempotencia)
│   │   │   └── queries/              # Queries SQL que sqlc convierte en código Go
│   │   ├── e2e/testdata/             # Imágenes y datos de prueba
│   │   ├── internal/
│   │   │   ├── api/                  # DTOs de request/response y errores RFC 9457 (contrato)
│   │   │   ├── app/                  # Ensamblado de capas y middleware
│   │   │   ├── auth/                 # JWT contra JWKS, roles y permisos
│   │   │   ├── boveda/               # Cliente HTTP de la Bóveda Documental (PT7)
│   │   │   ├── config/               # Variables de entorno validadas al arrancar
│   │   │   ├── docs/                 # Swagger UI (/api/docs, solo dev) y copia embebida del contrato
│   │   │   ├── domain/               # Entidades, errores de negocio y contrato de persistencia
│   │   │   ├── handler/              # Controladores HTTP (solo hablan con el service)
│   │   │   ├── httpx/                # Request-Id, logs JSON, recover, CORS y problem+json
│   │   │   ├── ocr/                  # Validación de imágenes y motor Tesseract
│   │   │   ├── repository/           # Código generado por sqlc (no editar a mano)
│   │   │   ├── service/              # Lógica de negocio: OCR, idempotencia, auditoría
│   │   │   ├── store/                # Persistencia PostgreSQL (implementa domain.Almacen)
│   │   │   └── testutil/             # Ayudantes de pruebas (JWT, JWKS, base aislada)
│   │   ├── sqlc.yaml                 # Configuración de sqlc
│   │   ├── Dockerfile                # Multi-stage de la API; runtime Alpine 3.23.7 con Tesseract (usuario sin privilegios)
│   │   ├── Dockerfile.migrate        # Multi-stage de migraciones; runtime Alpine 3.23.7 sin Tesseract ni Go
│   │   ├── go.mod                    # Módulos Go (Go 1.26.0 + toolchain go1.26.12, pgx v5.10.0)
│   │   └── go.sum                    # Checksums verificados de dependencias
│   └── web/                          # Frontend SPA de desarrollo (Vue.js / Vite)
│       ├── src/                      # Componentes Vue y estilos
│       ├── Dockerfile                # Multi-stage build con nginx-unprivileged (USER 101:101)
│       ├── nginx.conf                # Configuración Nginx escuchando en puerto 8080
│       └── package.json              # Dependencias y scripts de frontend
├── contracts/
│   └── openapi.yaml                  # Contrato OpenAPI 3.1 publicado (API-First, con /healthz y /readyz)
├── docs/
│   └── modos-de-falla.md             # Matriz de resiliencia y modos de falla de Extractor OCR
├── .github/
│   └── workflows/
│       └── ci.yml                    # Pipeline de CI con servicio PostgreSQL para tests de cobertura
├── .dockerignore                     # Archivos excluidos del contexto Docker (.git, .env*, coverage.out)
├── .env.example                      # Plantilla de variables de entorno con valores replace-with-*
├── .gitignore                        # Exclusiones de Git (.env, coverage.out, .scannerwork/)
├── .trivyignore.yaml                 # Excepciones autorizadas para Trivy (con CVE y fecha)
├── docker-compose.yaml               # Orquestación local (PostgreSQL 17, migrate, API :5151 y Web :5150)
├── lefthook.yml                      # Configuración de hooks locales pre-commit y pre-push
├── sonar-project.properties          # Configuración SonarQube (clave: extractor-ocr)
└── README.md                         # Documentación general y evidencias del proyecto
```

---

## 3. Stack Tecnológico y Reglas Obligatorias

| Componente          | Tecnología / Versión                  | Consideraciones del Estándar DAS                                                                                                                                                                 |
| :------------------ | :------------------------------------ | :----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Backend**         | Go `1.26.12`                          | `go 1.26.0` con `toolchain go1.26.12` para incluir las correcciones de seguridad de la biblioteca estándar.                                                                                      |
| **Driver BD**       | `github.com/jackc/pgx/v5` `v5.10.0`   | Versión exacta exigida en la pauta oficial, libre de vulnerabilidades críticas.                                                                                                                  |
| **Frontend**        | Vue 3 + Vite `8.1.5` + pnpm `10.13.1` | Servido mediante Nginx en contenedor no privilegiado (`UID 101:101`) en puerto interno `8080` (expuesto en `5150`), con `oxlint 1.75.0` y `prettier 3.9.6`.                                      |
| **Base de Datos**   | PostgreSQL `17.11`                    | Contenedor aislado en Compose con healthcheck `pg_isready` y base de datos `extractor_ocr`.                                                                                                      |
| **Contrato**        | OpenAPI `3.1.0`                       | Especificación estricta de rutas, parámetros, respuestas de error RFC 9457 y endpoints `/healthz` y `/readyz`.                                                                                   |
| **Observabilidad**  | Healthchecks nativos                  | `GET /healthz` (liveness del proceso) y `GET /readyz` (readiness verificando conexión activa a PostgreSQL).                                                                                      |
| **Contenedores**    | Docker Multi-Stage                    | Imágenes separadas (`Dockerfile`, `Dockerfile.migrate`, `apps/web/Dockerfile`), puertos internos en `8080` y usuarios sin privilegios (`app` UID `10001` en API/migrate y `UID 101:101` en Web). |
| **Puertos Grupo 5** | `5150` (Web) / `5151` (API)           | Convención de puertos locales `51N0` y `51N1` para el servicio $N=5$.                                                                                                                            |
| **Resiliencia**     | Modos de Falla                        | Matriz documentada en [`docs/modos-de-falla.md`](docs/modos-de-falla.md) con timeouts explícitos de 5s.                                                                                          |

### 3.1. Desviaciones Justificadas respecto al DAS

Las siguientes diferencias respecto a la tabla base del DAS se documentan explícitamente por motivos de seguridad, requerimientos nativos de OCR o consistencia con la presentación inicial del curso:

| Aspecto                             | Estándar DAS                                     | Implementación en `extractor-ocr`                                                                       | Justificación                                                                                                                                                                                                                                                                                                                                                                       |
| :---------------------------------- | :----------------------------------------------- | :------------------------------------------------------------------------------------------------------ | :---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Versión de Go e imagen de build** | Go `1.26.5` (`golang:1.26.5-alpine3.23`)         | Go `1.26.12` (`golang:1.26.12-alpine3.24` con digest fijado)                                            | Actualización necesaria para incorporar parches de seguridad de la biblioteca estándar y cumplir el umbral de 0 CVEs `HIGH`/`CRITICAL` en `govulncheck` y Trivy.                                                                                                                                                                                                                    |
| **Runtime de la API**               | `gcr.io/distroless/static-debian13:nonroot`      | `alpine:3.23.7` (digest fijado) con usuario `app` (`UID 10001`)                                         | El motor OCR ejecuta el binario nativo `tesseract-ocr` y sus paquetes de idiomas (`eng`/`spa`), que no están disponibles en `distroless`. El contenedor `migrate` sí se mantiene separado en `apps/api/Dockerfile.migrate` sin Tesseract ni Go.                                                                                                                                     |
| **Frontend y servidor estático**    | React + TypeScript + `spa-server` distroless     | Vue `3.5.44` + `vite 8.1.5` (en `catalog`) + `nginx-unprivileged:alpine` (digest fijado, `UID 101:101`) | Se inició con Vue 3 según la presentación inicial del DAS. Se mantienen microcomponentes desacoplados, `oxlint 1.75.0`, `prettier 3.9.6`, `openapi-typescript 7.13.0`, contenedor sin root y ausencia total de `localStorage`/`sessionStorage`.                                                                                                                                     |
| **Validación JWKS**                 | `github.com/MicahParks/keyfunc/v3`               | Implementación propia en `internal/auth/jwks.go`                                                        | Caché JWKS autocontenido con TTL, cooldown ante rotación de `kid` y suite dedicada (`jwks_test.go`), sin dependencias externas adicionales. Se contempla migrar a `keyfunc/v3` en una iteración posterior para soporte adicional de `EdDSA`.                                                                                                                                        |
| **Mock de Bóveda (PT7)**            | `@stoplight/prism-cli` en `apps/web`             | Servicio `prism-pt7` (`stoplight/prism:4` fijado por digest) en `docker-compose.yaml`                   | Permite levantar toda la topología local (PostgreSQL, migrate, API, Web y mock PT7) con un único `docker compose up -d --build`.                                                                                                                                                                                                                                                    |
| **Exclusiones en SonarQube**        | `internal/repository/**`, `src/components/ui/**` | Exclusiones adicionales en [`sonar-project.properties`](sonar-project.properties)                       | En `sonar.exclusions` se excluyen solo artefactos autogenerados (`sqlc`, `oapi-codegen`, `openapi-typescript`, `components/ui`) y helpers/archivos de prueba (`internal/testutil/**`, `**/*_test.go`). En `sonar.coverage.exclusions` se excluyen además `cmd/migrate/**`, `cmd/openapi/**`, `db/**` y `apps/web/**` (cobertura medida sobre el backend Go, incluyendo `cmd/api/`). |

---

## 4. Endpoints y Contrato de la API

Los endpoints publicados cumplen con el contrato OpenAPI 3.1 definido en [`contracts/openapi.yaml`](contracts/openapi.yaml):

| Método | Ruta                        | Propósito                                                                                                                                      |       Autenticación        | Códigos de Respuesta                                                               |
| :----- | :-------------------------- | :--------------------------------------------------------------------------------------------------------------------------------------------- | :------------------------: | :--------------------------------------------------------------------------------- |
| `GET`  | `/healthz`                  | **Liveness Probe**: Indica si el proceso de la API está vivo.                                                                                  |             No             | `200 OK`                                                                           |
| `GET`  | `/readyz`                   | **Readiness Probe**: Verifica la conexión activa con PostgreSQL con timeout de 2s.                                                             |             No             | `200 OK`, `503 Service Unavailable`                                                |
| `GET`  | `/api/v1/extracciones`      | Historial de extracciones OCR (filtros `estado`, `desde`, `hasta`, `limite`, `desplazamiento`).                                                |  Sí (`extracciones:leer`)  | `200`, `400`, `401`, `403`, `500`                                                  |
| `POST` | `/api/v1/extracciones`      | Extracción OCR de una imagen (multipart) o de un `documento_id` de la Bóveda (PT7). Header `Idempotency-Key` (obligatorio con `documento_id`). | Sí (`extracciones:operar`) | `201`, `400`, `401`, `403`, `409`, `413`, `415`, `422`, `500`, `502`, `503`, `504` |
| `GET`  | `/api/v1/extracciones/{id}` | Detalle y resultado estructurado de una extracción por UUID.                                                                                   |  Sí (`extracciones:leer`)  | `200`, `400`, `401`, `403`, `404`, `500`                                           |

Todos los errores retornan un payload estructurado conforme a **RFC 9457** (`application/problem+json`), sin exponer trazas de depuración ni detalles internos de la base de datos.

---

## 5. Pipeline de Integración Continua (CI)

El archivo [`.github/workflows/ci.yml`](.github/workflows/ci.yml) implementa las verificaciones automáticas de seguridad y calidad en cada push o pull request:

```mermaid
flowchart LR
    A["git push / PR"] --> B["calidad\n(PostgreSQL service + tests + SonarQube)"]
    A --> C["seguridad\n(Gitleaks + Govulncheck + Hadolint + Trivy fs)"]
    C --> D["imagen\n(Docker build + Trivy image + Dockle)"]
```

1. **Job `calidad`**:
   - Levanta un servicio de base de datos `postgres:17-alpine` con healthcheck `pg_isready` y base `extractor_ocr`.
   - Valida la integridad del `go.mod` con `go mod verify`.
   - Ejecuta la suite de pruebas unitarias y de integración generando el reporte de cobertura:
     ```bash
     cd apps/api && go test -v -coverprofile=../../coverage.out ./...
     ```
   - Sanitiza automáticamente las variables `SONAR_HOST_URL` y `SONAR_TOKEN`.
   - Ejecuta **SonarScanner CLI** y evalúa el cumplimiento estricto del **Quality Gate** en código nuevo.
2. **Job `seguridad`**:
   - **Gitleaks**: Detecta secretos, contraseñas y llaves commiteadas accidentalmente.
   - **Govulncheck**: Analiza vulnerabilidades de seguridad alcanzables en el código Go.
   - **Hadolint**: Inspecciona buenas prácticas y sintaxis de Dockerfiles con umbral `error`.
   - **Trivy fs**: Analiza vulnerabilidades en paquetes (`vuln`), malas configuraciones (`misconfig`) y secretos (`secret`).
3. **Job `imagen`**:
   - Compila las imágenes `api:ci` y `web:ci` con usuario no-root y paquetes actualizados.
   - **Trivy image**: Analiza las imágenes de contenedor construidas en busca de vulnerabilidades en el runtime.
   - **Dockle**: Audita el cumplimiento de las recomendaciones de seguridad CIS para contenedores Docker.

---

## 6. Guía de Puesta en Marcha: Trivy

**Trivy** es el analizador integral de seguridad para dependencias, malas configuraciones e imágenes de contenedor.

### 6.1. Reglas y Umbrales

- **Tolerancia Cero**: Falla el pipeline (código de salida `1`) ante cualquier vulnerabilidad `HIGH` o `CRITICAL` que disponga de solución (`--ignore-unfixed`).
- **Misconfiguration (`DS-0002` / `DL3066`)**: Exige que todo `Dockerfile` declare explícitamente una instrucción `USER` con un identificador numérico no root (`USER 10001:10001` y `USER 101:101`).
- **Excepciones**: Si una vulnerabilidad no tiene parche o es un falso positivo justificado, se registra en [`.trivyignore.yaml`](.trivyignore.yaml) indicando CVE, justificación técnica y fecha de expiración aprobada.

### 6.2. Ejecución Local de Trivy

Puedes ejecutar los mismos análisis de CI en tu máquina usando Docker:

```bash
mkdir -p trivy-reports

# A. Escaneo del Sistema de Archivos (fs)
docker run --rm \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v "$(pwd):/work" \
  -w /work \
  aquasec/trivy:0.76.1 fs \
  --scanners vuln,misconfig,secret \
  --severity HIGH,CRITICAL \
  --ignore-unfixed \
  --skip-dirs trivy-reports \
  --format json \
  --output trivy-reports/fs-report.json \
  --exit-code 1 \
  .

# B. Escaneo de Imágenes de Contenedor
docker build -f apps/api/Dockerfile -t api:local .
docker build -f apps/web/Dockerfile -t web:local .

docker run --rm \
  -v /var/run/docker.sock:/var/run/docker.sock \
  aquasec/trivy:0.76.1 image \
  --severity HIGH,CRITICAL \
  --ignore-unfixed \
  --format json \
  --output trivy-reports/api-image-report.json \
  --exit-code 1 \
  api:local
```

Los reportes locales se guardan en `trivy-reports/` y no se incluyen en Git. En CI, se pueden descargar desde los artefactos de la ejecución: `trivy-filesystem-report` y `trivy-image-reports`.

---

## 7. Guía de Puesta en Marcha: SonarQube

SonarQube analiza la calidad del código fuente, duplicación, code smells, cobertura y hotspots de seguridad.

### 7.1. Levantar SonarQube Local

Si aún no está corriendo, levanta una instancia comunitaria en Docker:

```bash
docker run -d --name sonarqube -p 9000:9000 sonarqube:community
```

- **URL de acceso**: `http://localhost:9000`
- **Credenciales por defecto**: Usuario `admin`, Contraseña `admin` (solicitará cambio al primer inicio).

### 7.2. Configuración del Proyecto y Token

1. En la barra superior, pulsa en **Create Project** > **Manually**.
2. Asigna la clave del proyecto (**Project Key**): `extractor-ocr`.
3. Selecciona la opción **GitHub Actions**.
4. En el paso 1 (_Create GitHub Secrets_), pulsa **Generate a token** y copia el token generado (`SONAR_TOKEN`).

### 7.3. Exponer SonarQube a GitHub Actions (Túnel Cloudflare)

Los ejecutores (_runners_) de GitHub Actions corren en la nube y **no** pueden conectarse directamente a `http://localhost:9000` de tu equipo local. Para habilitar la comunicación durante el pipeline:

```bash
docker run --rm -it --network=host cloudflare/cloudflared:latest tunnel --url http://localhost:9000
```

En la salida de la terminal verás una URL pública HTTPS temporal (ej. `https://xxxx.trycloudflare.com`).

### 7.4. Configurar Secretos en GitHub

En tu repositorio de GitHub:

1. Ve a **Settings** > **Secrets and variables** > **Actions**.
2. Crea o actualiza los siguientes secretos de repositorio:
   - `SONAR_TOKEN`: Token generado en el paso 7.2.
   - `SONAR_HOST_URL`: URL pública HTTPS generada por el túnel Cloudflare.

---

## 8. Verificaciones de Seguridad Local (Shift-Left)

Para verificar el cumplimiento antes de realizar commits o pushes:

```bash
# 1. Detectar secretos con Gitleaks
gitleaks detect --source . -v

# 2. Analizar vulnerabilidades de dependencias Go
cd apps/api && go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./... && cd ../..

# 3. Validar sintaxis y buenas prácticas en Dockerfiles
docker run --rm -i hadolint/hadolint:v2.15.1 hadolint - < apps/api/Dockerfile
docker run --rm -i hadolint/hadolint:v2.15.1 hadolint - < apps/api/Dockerfile.migrate
docker run --rm -i hadolint/hadolint:v2.15.1 hadolint - < apps/web/Dockerfile
```

---

## 9. Ejecución Local del Entorno de Desarrollo

### 9.1. Variables de Entorno

Copia el archivo de plantilla [`.env.example`](.env.example) a `.env`:

```bash
cp .env.example .env
```

Con `API_ENV=dev` y `AUTH_DEV_BYPASS=true` la API omite el login (solo desarrollo local; se rechaza en cualquier otro entorno). En `/api/docs` (solo dev) está la documentación interactiva.

### 9.2. Ejecutar Pruebas Localmente

Para correr las pruebas unitarias y verificar cobertura:

```bash
cd apps/api
export TEST_DATABASE_URL=postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable  # PostgreSQL con permiso CREATEDB
go test -v -coverpkg=./... -coverprofile=../../coverage.out ./...
cd ../..
```

### 9.3. Levantar Contenedores con Docker Compose

Para levantar el ecosistema completo, es decir, base de datos PostgreSQL, backend API y frontend Vue:

```bash
# Construir y levantar contenedores en segundo plano
docker compose up --build -d

# Ver registros en tiempo real
docker compose logs -f
```

- **Frontend SPA (Dev App)**: `http://localhost:5150`
- **Backend API**: `http://localhost:5151` (endpoints `/healthz`, `/readyz`, `/api/v1/extracciones`)
- **PostgreSQL 17**: `127.0.0.1:5432` (Base de datos: `extractor_ocr`, Usuario: `postgres`)
