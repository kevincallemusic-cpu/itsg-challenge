# Pipeline de Transformación y Análisis de Matrices (Go + Node.js)

Sistema compuesto por **dos APIs RESTful** conectadas por HTTP que reciben una matriz rectangular, la transforman (**rotación 90°** + **factorización QR**) y calculan **estadísticas** sobre las matrices resultantes. Protegido con **JWT (RS256)**, contenerizado con **Docker Compose** y con **pruebas unitarias e integración** en ambos servicios.

---

## 🧭 Visión general del sistema

```
                POST /api/v1/auth/login
                   (user/pass)
                       │
                       ▼
                     JWT
                       │
                       │
                POST /api/v1/matrix/process
                (Bearer JWT)
                       │
                       ▼

                ┌───────────────┐
                │    Cliente    │
                └───────┬───────┘
                        │
                        ▼

    ┌─────────────────────────────────────┐
    │          API 1 · Matrix API         │
    │      Go 1.26 + Fiber v2 (:8080)     │
    │        servicio: go-api             │
    │                                     │
    │  1. Valida JWT                      │
    │  2. Rota la matriz 90° (horario)    │
    │  3. Factoriza QR (A = Q·R)          │
    │  4. Firma token de servicio         │
    └──────────────────┬──────────────────┘
                       │
                       │ POST /api/v1/statistics
                       │ (Bearer JWT)
                       ▼

    ┌─────────────────────────────────────┐
    │           API 2 · Stats API         │
    │     Node.js 22 + Express 5 (:3000)  │
    │        servicio: node-api           │
    │                                     │
    │  max · min · promedio · suma       │
    │  verificación de matriz diagonal    │
    └──────────────────┬──────────────────┘
                       │
                       │ { statistics }
                       ▼

    ┌─────────────────────────────────────┐
    │        Respuesta agregada           │
    │                                     │
    │ {                                   │
    │   original,                         │
    │   rotated,                          │
    │   qr:{Q,R},                         │
    │   statistics                        │
    │ }                                   │
    └─────────────────────────────────────┘
```

| Componente | Stack | Puerto | Contenedor | Rol |
|---|---|---|---|---|
| **API 1 — Matrix API** | Go 1.26 · Fiber v2 · Gonum · golang-jwt | `8080` | `itsg-go-api` | Rotación 90°, factorización QR, orquestación |
| **API 2 — Stats API** | Node.js 22 · Express 5 · Zod · pino | `3000` | `itsg-node-api` | Estadísticas: max, min, promedio, suma, diagonal |

---

## ⚙️ Prerrequisitos

- **Docker + Docker Compose** (recomendado) — para ejecutar ambos servicios completos.
- O bien **Go 1.26+** y **Node.js 22+** para desarrollo local.

Las llaves RSA se generan automáticamente al levantar los servicios con Docker Compose.
Para desarrollo local, generarlas manualmente:

```bash
cd go-api && go run ./cmd/genkeys -out ../keys && cd ..
```

---

## 🐳 Puesta en marcha con Docker Compose

```bash
# 1. (opcional) configurar secretos
cp .env.example .env

# 2. levantar ambos servicios (las llaves RSA se generan automáticamente)
docker compose up --build
```

Esto construye y levanta:

| Servicio | Contenedor | Puerto |
|---|---|---|
| `go-api` | `itsg-go-api` | `8080` |
| `node-api` | `itsg-node-api` | `3000` |

La Matrix API espera a que la Stats API esté *healthy* (`depends_on` + `healthcheck`) antes de arrancar.

```bash
docker compose ps      # ver estado/salud de los contenedores
docker compose logs -f # ver logs en vivo
docker compose down    # detener y eliminar los contenedores
```

### 💻 Desarrollo local (sin Docker)

```bash
# Terminal 1 — node-api
cd node-api
cp ../.env.example ../.env
npm ci
npm run dev              # escucha en :3000

# Terminal 2 — go-api
cd go-api
go run ./cmd/api         # escucha en :8080
```

### Recorrido de validación end-to-end

Con los servicios corriendo en Docker, ejecuta el script de smoke test:

```powershell
# Requisito: docker compose up --build ejecutado previamente
./scripts/smoke-e2e.ps1
```

El script verifica health checks, autenticación JWT RS256, el pipeline completo
(matrix → rotate → QR → statistics), propagación de request IDs, y validación
de entradas incorrectas. No compila ni levanta nada — solo hace HTTP requests
contra los contenedores.

También podés probar manualmente con curl:

```bash
# 1. Obtener un token JWT
TOKEN=$(curl -s -X POST http://localhost:8080/api/v1/auth/login \
  -H "Content-Type: application/json" \
  -d '{"username":"demo","password":"demo1234"}' | jq -r .data.accessToken)

# 2. Enviar una matriz para procesar (rotación + QR + estadísticas)
curl -s -X POST http://localhost:8080/api/v1/matrix/process \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"matrix":[[1,2,3],[4,5,6]]}' | jq
```

### Ejemplo de salida del pipeline

```json
{
  "original": [[1,2,3],[4,5,6]],
  "rotated":  [[4,1],[5,2],[6,3]],
  "qr": {
    "Q": [[-0.243, 0.970], [-0.970, -0.243]],
    "R": [[-4.123, -5.335], [0, -0.728]]
  },
  "statistics": {
    "max": 6, "min": 1, "average": 3.5, "sum": 21,
    "anyDiagonal": false,
    "diagonal": { "original": false, "rotated": false, "q": false, "r": false }
  },
  "meta": { "originalRows": 2, "originalCols": 3, "rotatedRows": 3, "rotatedCols": 2, "durationMs": 2 }
}
```

---

## 🔧 Configuración y variables de entorno

| Variable | Servicio | Default | Descripción |
|---|---|---|---|
| `JWT_PRIVATE_KEY_PATH` | Matrix API | `./keys/jwt_private.pem` | Llave privada RSA para firmar tokens |
| `JWT_PUBLIC_KEY_PATH` | Stats API | `./keys/jwt_public.pem` | Llave pública RSA para verificar tokens |
| `GO_API_PORT` | Matrix API | `8080` | Puerto de escucha |
| `NODE_API_PORT` | Stats API | `3000` | Puerto de escucha |
| `STATS_SERVICE_URL` | Matrix API | `http://node-api:3000` | URL de la Stats API |
| `DEMO_USERNAME` / `DEMO_PASSWORD_HASH` | Matrix API | `demo` / `demo1234` | Credenciales de acceso |
| `MAX_MATRIX_DIMENSION` | ambos | `100` | Límite de dimensión de matriz |

---

## 📡 Catálogo de rutas disponibles

| API | Método | Ruta | Auth | Descripción |
|---|---|---|---|---|
| Matrix API | `GET` | `/health/live` | — | Liveness check |
| Matrix API | `GET` | `/health/ready` | — | Readiness check (verifica dependencias) |
| Matrix API | `POST` | `/api/v1/auth/login` | — | Valida credenciales y emite JWT |
| Matrix API | `POST` | `/api/v1/matrix/process` | Bearer JWT | **Pipeline**: rota 90°, factoriza QR y agrega estadísticas |
| Matrix API | `POST` | `/api/v1/matrix/factorize` | Bearer JWT | Solo factorización QR |
| Matrix API | `POST` | `/api/v1/matrix/rotate` | Bearer JWT | Solo rotación 90° |
| Stats API | `GET` | `/health/live` | — | Liveness check |
| Stats API | `POST` | `/api/v1/statistics` | Bearer JWT | Calcula estadísticas de 4 matrices |

---

## 🛡️ Autenticación (JWT RS256)

- Algoritmo **RS256** (asimétrico). La Matrix API posee la **llave privada** (único emisor). La Stats API solo tiene la **llave pública** (verifica, no puede firmar).
- Si la Stats API se viera comprometida, no podría forjar tokens — a diferencia de HS256 donde un secreto compartido pone en riesgo todo el sistema.
- `POST /api/v1/auth/login` valida credenciales demo (`demo` / `demo1234`) y emite un token con vigencia de 15 minutos.
- La Matrix API reenvía el token del cliente original a la Stats API (no crea un token de servicio separado).
- Toda petición a `/api/v1/matrix/*` sin `Authorization: Bearer <token>` válido recibe `401`.

---

## 🔢 Algoritmos implementados

- **Rotación 90° (horario):** para `A` de `m×n` el resultado es `n×m` con `R[i][j] = A[m-1-j][i]`. También soporta antihorario.
- **Factorización QR (`A = Q·R`):** implementada con Gonum mediante reflectores de Householder. `Q` con columnas ortonormales, `R` triangular superior. Las pruebas verifican los invariantes: `Q·R ≈ A`, ortonormalidad de `Q` y triangularidad de `R`.
- **Estadísticas:** cálculo en una sola pasada `O(N)` de max, min, suma y promedio sobre todos los valores de las 4 matrices; verificación de matriz diagonal por matriz (tolerancia `1e-9` para punto flotante).

---

## ✅ Cobertura de testing

| Servicio | Tests | Cobertura |
|---|---|---|
| **go-api** | 95.3% statements | `go test ./... -cover` |
| **node-api** | 97.3% statements / 91.9% branches / 100% functions | `npm test` |

**Casos cubiertos:** validación de matrices, factorización QR (reconstrucción, ortonormalidad, triangularidad, columnas linealmente dependientes), rotación, estadísticas (max/min/promedio/suma/diagonal con tolerancia float), autenticación JWT (RS256, algoritmo `none` rechazado, token expirado, malformado), middleware, errores HTTP (400/401/422/502/504), integración end-to-end con `supertest` y `httptest`.

---

## 🗂️ Organización del repositorio

```
itsg-challenge/
├── docker-compose.yml
├── .env.example
├── README.md
├── go-api/                        # API 1 — Go + Fiber (servicio: go-api)
│   ├── cmd/api/main.go
│   ├── cmd/genkeys/main.go
│   ├── internal/
│   │   ├── apperr/                # Errores → HTTP
│   │   ├── auth/                  # JWT RS256, bcrypt
│   │   ├── config/                # Variables de entorno
│   │   ├── domain/                # Matriz validada
│   │   ├── http/                  # Handlers, middleware, router
│   │   ├── logging/               # Logs estructurados
│   │   ├── qr/                    # Factorización Gonum
│   │   ├── rotation/              # Rotación de matrices
│   │   └── stats/                 # Cliente HTTP hacia Stats API
│   └── Dockerfile
├── node-api/                      # API 2 — Node + Express (servicio: node-api)
│   ├── src/
│   │   ├── domain/statistics.ts   # Cálculos puros
│   │   ├── errors/app-error.ts    # Envelope de error
│   │   ├── config/                # Variables de entorno
│   │   ├── validation/            # Schemas Zod
│   │   ├── services/              # Capa de servicio
│   │   ├── middleware/            # Auth, request-id, error handler
│   │   ├── controllers/           # Traducción HTTP
│   │   ├── app.ts
│   │   └── server.ts
│   └── Dockerfile
├── keys/                          # Llaves RSA (generadas)
├── scripts/smoke-e2e.ps1          # Smoke test (requiere Docker corriendo)
```# itsg-challenge
# itsg-challenge
