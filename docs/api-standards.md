# Convenciones y estandares de API REST (CoreLog)

Este documento define las directrices obligatorias de diseño, convenciones y patrones para los endpoints de la API REST de CoreLog (`/api/v1`). Todo nuevo modulo, adaptador HTTP o caso de uso debe respetar estos estandares.

---

## 1. Principios generales

1. **Protocolo**: HTTP/1.1 o HTTP/2 sobre TLS.
2. **Formato**: JSON (`application/json; charset=utf-8`) tanto en peticiones con cuerpo como en respuestas.
3. **Identificadores**: Siempre UUID v4 representados como cadenas canónicas (ej. `550e8400-e29b-41d4-a716-446655440000`).
4. **Fechas y horas**: Formato ISO 8601 / RFC 3339 en UTC (ej. `2026-11-21T18:30:00Z`).
5. **Nomenclatura en JSON**: `snake_case` para todas las claves de los objetos JSON.
6. **URLs**:
   - Prefijo global: `/api/v1` (salvo `/health` que vive en la raíz).
   - Rutas en minúsculas y nombres de recursos en **plural** (ej. `/teams`, `/users`, `/projects`, `/issues`).
   - Identificadores de recurso mediante parámetros de ruta: `/{resource}/{id}` (ej. `/issues/{id}/status`).

---

## 2. Envoltorios de respuesta

Todas las respuestas de la API utilizan un envoltorio estándar unificado gestionado mediante `internal/platform/httpresponse`:

### 2.1 Respuestas exitosas (`200 OK`, `201 Created`)

El resultado exitoso se encapsula en la propiedad `data`:

```json
{
  "data": {
    "id": "11111111-1111-4111-8111-111111111111",
    "title": "Producción API devuelve 500s",
    "status": "open",
    "created_at": "2026-09-10T09:30:00Z"
  }
}
```

Para listas paginadas:

```json
{
  "data": [
    { "id": "...", "name": "Team A" },
    { "id": "...", "name": "Team B" }
  ]
}
```

### 2.2 Respuestas de error (`4xx`, `5xx`)

Los errores se encapsulan en la propiedad `error` con un `message` legible y, opcionalmente, `details`:

```json
{
  "error": {
    "message": "title is required"
  }
}
```

---

## 3. Manejo y mapeo de errores (`apperror`)

El backend desacopla los errores de dominio y aplicación de HTTP mediante `internal/platform/apperror`. La capa HTTP (`httpresponse.Error`) mapea cada `apperror.Kind` a su código HTTP correspondiente:

| `apperror.Kind` | HTTP Status | Significado / Uso |
| --- | --- | --- |
| `KindValidation` | `422 Unprocessable Entity` | Formato JSON inválido, datos requeridos faltantes o fallo de validaciones de reglas de entrada |
| `KindUnauthorized` | `401 Unauthorized` | Token JWT ausente, expirado, malformado o credenciales de acceso inválidas |
| `KindForbidden` | `403 Forbidden` | El usuario está autenticado pero carece de permisos para realizar la acción (rol insuficiente o recurso protegido) |
| `KindNotFound` | `404 Not Found` | El recurso solicitado no existe o no es visible para el actor |
| `KindConflict` | `409 Conflict` | Conflicto de estado (ej. email ya registrado, nombre de equipo duplicado o transición de estado ilegal) |
| `KindInternal` | `500 Internal Server Error` | Fallos no controlados del servidor o de base de datos; nunca debe filtrar trazas ni secretos al cliente |
| `KindRateLimited` | `429 Too Many Requests` | Límite de peticiones superado |

### 3.1 Campos `code` y `details` en los errores

Además de `message`, el cuerpo de error puede incluir:

- `code`: identificador estable y legible por máquina (por ejemplo `issue_not_found`, `team_name_taken`). Los clientes deben basar su lógica en `code`, no en `message`, que puede cambiar.
- `details`: lista de errores por campo, cada uno con `field` (nombre del campo en snake_case) y `message` (descripción en español). Se usa en fallos de validación de varios campos a la vez.

Ambos campos se **omiten** cuando están vacíos. Ejemplo de error de validación:

```json
{
  "error": {
    "message": "datos de entrada no válidos",
    "code": "issue_invalid",
    "details": [
      { "field": "title", "message": "es obligatorio" },
      { "field": "priority", "message": "debe ser low, medium, high o critical" }
    ]
  }
}
```

---

## 4. Paginación y filtrado

Todos los endpoints que devuelven listados de recursos deben soportar paginación consistente:

1. **Parámetros de consulta (Query params)**:
   - `page`: Número de página, entero positivo (mínimo `1`, valor por defecto: `1`).
   - `page_size`: Tamaño de página, entero positivo (mínimo `1`, valor por defecto: `20`, máximo permitido: `100`).
2. **Filtros**:
   - Se pasan como query params en snake_case (ej. `status`, `priority`, `project_id`, `q`).
   - El backend ignora filtros vacíos o los trata con su valor por defecto.

---

## 5. Autenticación y Autorización

1. **Autenticación**:
   - Cabecera obligatoria en rutas protegidas: `Authorization: Bearer <token_jwt>`.
   - Token emitido mediante `POST /api/v1/auth/login`.
   - Claims estándar: `sub` (UUID del usuario), `role` (cadena de rol: `admin`, `agent`, `requester`), expiración (`exp`), emisión (`iat`).
2. **Autorización global por rol**:
   - Middleware `middleware.RequireRole("admin")` restringe endpoints administrativos globales.
3. **Autorización por recurso**:
   - Las reglas de negocio específicas de acceso a un recurso (por ejemplo, asignar issues solo a miembros del mismo equipo o proyecto) se evalúan en el caso de uso y devuelven `KindForbidden` (403) o `KindNotFound` (404 si la existencia del recurso debe ocultarse).

---

## 5.1 Tokens de acceso de vida corta y renovación

El servicio de autenticación emite tokens de acceso firmados con ES256 y de vida corta (5 minutos). La renovación usa un token de refresco que viaja en una cookie `corelog_refresh` (HttpOnly, Secure, SameSite=Strict, ruta `/api/v1/auth`) y que el servidor rota en cada uso.

**Contrato de la API**

| Endpoint | Entrada | Respuesta |
|---|---|---|
| `POST /api/v1/auth/login` y 2FA | credenciales | Los campos de siempre más `expires_in` (segundos). Sin `expires_in` el token es de larga duración, como antes |
| `POST /api/v1/auth/refresh` | sin cuerpo, con la cookie | La misma forma que el login, con un token nuevo y la cookie rotada. Error `401` con código `auth.refresh_invalid` si la cookie falta, caducó o se reutilizó |
| `POST /api/v1/auth/logout` | token de acceso y cookie | Cierra la sesión y borra la cookie |

Una petición con token caducado responde `401` con código `auth.token_expired`. Solo ese código dispara la renovación en el cliente; cualquier otro `401` sigue cerrando la sesión.

**Verificación en el monolito**

Las rutas del monolito aceptan los tokens ES256 con una de estas variables de entorno, y siguen aceptando HS256 con `JWT_SECRET`:

- `JWT_JWKS_URL`: URL del JWKS del servicio de autenticación (https, o http solo en loopback). Las claves se cachean 5 minutos, se recargan al encontrar un `kid` desconocido (como máximo cada 30 segundos) y se usan hasta 1 hora si el JWKS deja de responder.
- `JWT_JWKS_HTTP_ALLOWED_HOSTS`: opcional. Nombres de host exactos (separados por comas) a los que `JWT_JWKS_URL` puede llegar por `http`, para la red interna de contenedores (por ejemplo `corelog-service-auth`). Sin valor, solo `https` o loopback. Las demás comprobaciones siguen igual: sin credenciales en la URL, sin redirecciones (nunca se siguen), tamaño máximo del documento y tiempos de espera.
- `JWT_PUBLIC_KEYS_PEM`: lista fija de claves públicas P-256 en PEM, para pruebas o arranque. El `kid` de cada clave es el SHA-256 hexadecimal de su DER.

Definir las dos a la vez impide arrancar. Sin ninguna, el comportamiento es el de siempre. El algoritmo se fija por la clave: un token HS256 nunca se verifica con la clave pública, y `alg: none` se rechaza. Se admiten 30 segundos de desfase en `exp`.

**Comportamiento del cliente web**

- Cuando una petición responde `401 auth.token_expired`, se renueva el token una sola vez (las peticiones concurrentes esperan la misma renovación) y la petición se reintenta una vez con el token nuevo.
- Si la renovación responde `401`, la sesión termina como en cualquier `401`: se borra el estado y se lleva a la pantalla de acceso conservando la URL de retorno.
- Si el inicio de sesión devuelve `expires_in`, el token se renueva 60 segundos antes de caducar. La transmisión en vivo de notificaciones se reconecta con el token nuevo, sin esperas adicionales.
- Un fallo transitorio de la renovación (red, error `5xx` o tiempo agotado) no cierra la sesión: la petición original falla, el estado se conserva y el siguiente intento vuelve a renovar con espera creciente (1 s, duplicando hasta 30 s). Solo `401 auth.refresh_invalid` termina la sesión.
- Las peticiones a `/auth/login`, `/auth/refresh` y `/auth/logout` nunca disparan una renovación. Los tokens sin `expires_in` no se renuevan.

**Orden de despliegue**

No cambiar el orden. Cada paso tolera el anterior.

1. Monolito con `JWT_JWKS_URL` (o `JWT_PUBLIC_KEYS_PEM`): acepta ES256 y sigue emitiendo HS256.
2. Cliente web con la renovación: tolera tokens sin `expires_in`.
3. Servicio de autenticación: emite ES256 de 5 minutos y el token de refresco.
4. Enrutar `login`, `refresh` y `logout` al servicio de autenticación.
5. Retirar HS256 cuando termine la ventana de transición.

## 6. Sincronización del contrato OpenAPI

- La especificación OpenAPI (`openapi.yaml`) en la raíz del repositorio es el contrato vivo de la API.
- **Regla estricta**: Todo commit o PR que añada o modifique un endpoint HTTP debe actualizar simultáneamente `openapi.yaml`.

---

## 7. Configuración por entorno

Toda variable de entorno nueva debe documentarse en `.env.example` y en la sección "Variables de entorno de la API" de `docs/despliegue.md`, con su valor por defecto, su propósito y la recomendación para producción. Las variables sensibles (claves, contraseñas, tokens) nunca se escriben en el repositorio ni en los registros.

## 8. Autenticación con tokens de API

Además del JWT de sesión, las rutas protegidas aceptan un token de API personal en la misma cabecera: `Authorization: Bearer cl_pat_...`. El token tiene alcances (`read`, `write`, `admin`): `read` solo permite consultas, `write` permite además modificar y `admin` queda reservado a administradores de la plataforma. Un alcance insuficiente responde 403 `api_token.scope_insufficient`. Cada token tiene un límite de peticiones por minuto (`API_TOKEN_RATE_LIMIT_PER_MIN`) y se responde 429 al superarlo.

## 9. Límites y protecciones comunes

- Los cuerpos JSON admiten como máximo `MAX_JSON_BODY_BYTES` (1 MiB por defecto) y se rechazan los campos desconocidos.
- Los inicios de sesión, registros, recuperaciones de contraseña y verificaciones de teléfono tienen límite de frecuencia por dirección; superarlo responde 429.
- Tras varios intentos fallidos la cuenta se bloquea temporalmente (`LOCKOUT_*`).
- Las acciones masivas admiten hasta 200 incidencias; las importaciones CSV, hasta 20 000 filas y 10 MiB.
