# Pasarela de API y registro de servicios (Traefik)

Guía de la pasarela **opcional** de CoreLog para el VPS: Traefik v3 hace de pasarela de API y de registro de servicios de un solo nodo. Nada de esto se aplica solo: hay que añadir el paquete con `-f` a propósito, y el nginx del host se cambia a mano, un vhost cada vez, con reversión de un comando.

| Archivo | Para qué |
| --- | --- |
| `deploy/compose/gateway.yml` | Traefik, el proxy del socket de Docker, las etiquetas de `api` y `ui` y el servicio de ejemplo (`--profile sample`) |
| `deploy/gateway/traefik.yml` | Configuración estática (puntos de entrada, proveedores, registro de acceso, métricas) |
| `deploy/gateway/traefik-tracing.yml` | La misma más trazas y métricas OTLP hacia el Collector (se elige con `GATEWAY_STATIC_CONFIG`) |
| `deploy/gateway/dynamic/` | Middlewares y transportes reutilizables (se recargan solos); marcador de `forward-auth-identity` |
| `deploy/vps/nginx/` | Plantillas de los vhosts del nginx del host y su procedimiento de cambio |
| `deploy/compose/observability.yml` | Collector, Prometheus, Grafana, Loki y **Jaeger** ([observabilidad.md](observabilidad.md)) |

## 1. Arquitectura

```
Internet
   │  DNS comodín (solo DNS, sin proxy de Cloudflare): *.utpdevs.dev y *.corelog.utpdevs.dev -> VPS
   ▼
nginx del host :80/:443   TLS (certificado comodín), GeoIP, ModSecurity/CRS, block-attacks,
   │                      limit_req (api_limit, auth_limit, req_limit_per_ip), Anubis en el web, fail2ban
   │  http://127.0.0.1:18000     (Host original, X-Forwarded-For = un solo salto)
   ▼
Traefik v3 (entrada "web" :8000)     enrutado por Host y prefijo de ruta, middlewares, reintentos, cortacircuitos
   │  red Docker corelog_gateway
   ├──► api   (monolito actual: /api/v1 en api.corelog... y /api en corelog...)
   ├──► ui    (corelog.utpdevs.dev, resto de rutas)
   ├──► issues, identity, ...      servicios extraídos del monolito, uno por prefijo de ruta
   └──► <modulo>.corelog.utpdevs.dev   microfrontends y otros módulos (solo etiquetas)

Operación (solo por túnel SSH, nunca por internet):
   127.0.0.1:18099  panel de Traefik, /metrics, /ping        127.0.0.1:16686  interfaz de Jaeger

Telemetría:  Traefik y servicios ──OTLP/HTTP──► Collector ──► Jaeger (trazas), Prometheus (métricas), Loki (registros)
Socket de Docker:  Traefik ──(red interna, solo GET)──► proxy del socket ──► /var/run/docker.sock
```

Reglas de diseño:

- **El nginx del host sigue siendo el borde público.** Conserva WAF, Anubis, GeoIP, limitadores y fail2ban. Traefik nunca escucha en 80 ni 443 y solo se publica en `127.0.0.1` (puertos 18000 y 18099). Con la pasarela, todos los microservicios viven detrás de ella y se publican como `api.corelog.utpdevs.dev`.
- **Los puertos `127.0.0.1:18080` (API) y `127.0.0.1:18081` (interfaz) del compose de producción siguen existiendo**: son la vía de reversión del nginx.
- **Traefik es la pasarela y el registro**: los contenedores se registran con etiquetas, no hay un registro aparte que mantener. Consul haría falta con varios nodos (sección 8).

## 2. Cómo arrancarla

Desde `/opt/corelog` (o la raíz del repositorio), con `--project-directory .`:

```bash
# Pasarela sola, junto a producción
docker compose --project-directory . -f deploy/docker-compose.prod.yml -f deploy/compose/gateway.yml up -d

# Con trazas y métricas hacia el Collector (la observabilidad debe estar en la misma pila)
export GATEWAY_STATIC_CONFIG=traefik-tracing.yml GRAFANA_ADMIN_PASSWORD='...'
docker compose --project-directory . -f deploy/docker-compose.prod.yml \
  -f deploy/compose/observability.yml -f deploy/compose/gateway.yml up -d

# Servicio de ejemplo en https://sample.corelog.utpdevs.dev (añade --profile sample)
```

Variables (todas opcionales): `GATEWAY_PORT` (18000), `GATEWAY_DASHBOARD_PORT` (18099), `GATEWAY_STATIC_CONFIG` (`traefik.yml` o `traefik-tracing.yml`), `GATEWAY_API_HOST` (`api.corelog.utpdevs.dev`), `GATEWAY_WEB_HOST` (`corelog.utpdevs.dev`), `GATEWAY_SAMPLE_HOST`, `DOCKER_GID` (grupo `docker` del servidor, `getent group docker`, por defecto 999: el proxy del socket lo necesita para leer el socket sin ser root).

Los servicios unidos a la red de la pasarela (`corelog_gateway`) son `api`, `ui` y los que añadas. La red del proxy del socket (`corelog_gateway_socket`) es interna (`internal: true`): solo la comparten Traefik y el proxy.

`TRUSTED_PROXIES` de la API debe seguir cubriendo `172.16.0.0/12`: la petición llega ahora con un salto más (nginx, Traefik) y `X-Forwarded-For` es `cliente, salto-docker`.

## 3. Cómo se registra un servicio (etiquetas)

Un contenedor se enruta solo si tiene **las dos** etiquetas `traefik.enable=true` y `corelog.gateway=true` (`exposedByDefault=false` y una restricción de espacio de nombres). Plantilla para un servicio nuevo (el bloque `sample` de `deploy/compose/gateway.yml` es la versión ejecutable):

```yaml
  issues:
    image: ghcr.io/utp-devs/corelog-issues:${IMAGE_TAG:-latest}
    networks: [default, gateway]            # gateway: la red que Traefik conoce
    labels:
      traefik.enable: "true"
      corelog.gateway: "true"
      traefik.docker.network: "corelog_gateway"
      # Puerto del servicio y comprobación de salud (si falla, 503 en lugar de 502)
      traefik.http.services.issues.loadbalancer.server.port: "8080"
      traefik.http.services.issues.loadbalancer.healthcheck.path: "/ready"
      # Regla: Host y prefijo de ruta. Prioridad = 1000 + longitud del prefijo
      traefik.http.routers.issues.rule: "Host(`api.corelog.utpdevs.dev`) && PathPrefix(`/api/v1/issues`)"
      traefik.http.routers.issues.priority: "1019"
      traefik.http.routers.issues.entrypoints: "web"
      traefik.http.routers.issues.middlewares: "rate-limit-api@file,inflight-limit@file,circuit-breaker@file,body-limit@file"
      traefik.http.routers.issues.service: "issues"
```

**Prioridades** (gana la mayor; números explícitos para no depender de la longitud de la regla):

| Prioridad | Qué |
| --- | --- |
| 5000 | Flujos de eventos (SSE) |
| 1000 + longitud del prefijo | Servicios extraídos del monolito: gana el prefijo más largo |
| 200 | Rutas de sesión de cuenta del monolito (`/api/v1/auth`, límite estricto) |
| 110 / 100 | Monolito, lecturas (GET y HEAD, con reintento) / resto |
| 20 / 10 | Anfitrión de la API (sondas y documentación) / todo el anfitrión web |

**Extraer un servicio del monolito (estrangulamiento)**: levanta el servicio nuevo con una regla `PathPrefix(/api/v1/<area>)` y prioridad `1000 + len(prefijo)`. Desde ese momento las peticiones de ese prefijo van al servicio nuevo y el resto sigue en el monolito; para volver atrás basta con parar el servicio nuevo (o quitar `corelog.gateway`) sin tocar nginx. Se mueve un prefijo cada vez.

**Reintento solo en GET**: un middleware no filtra por método, así que `retry` va únicamente en un router cuya regla incluya `(Method(`GET`) || Method(`HEAD`))` (ver `api-read`). Los demás métodos nunca se reenvían.

### Middlewares disponibles (`deploy/gateway/dynamic/middlewares.yml`)

| Nombre | Efecto |
| --- | --- |
| `strip-internal-headers` | Borra cabeceras de identidad que un cliente podría falsificar (`X-Internal-*`, `X-Forwarded-User`, `X-User-Id`, ...). **Ya va en el punto de entrada: se aplica a todas las rutas** y no se puede olvidar. Traefik no borra por comodín: si un servicio empieza a confiar en un nombre nuevo, añádelo a la lista |
| `secure-headers` | Mismas cabeceras que la imagen del web (`nosniff`, `X-Frame-Options`, `Referrer-Policy`, `Permissions-Policy`, COOP). No la pongas donde nginx ya las añade (web y módulos de navegador) |
| `rate-limit-api` | 600 peticiones/min por cliente y ráfaga 60 (igual que `api_limit` de nginx) |
| `rate-limit-auth` | 10 peticiones/min y ráfaga 5 (igual que `auth_limit`) |
| `compress` | zstd, brotli y gzip desde 1 KiB; excluye `text/event-stream` |
| `inflight-limit` | 50 peticiones simultáneas por cliente (no en SSE: cada flujo es una petición abierta) |
| `retry` | 2 reintentos si falla la conexión (solo en routers GET/HEAD) |
| `circuit-breaker` | Se abre con más del 30 % de errores de red o 5xx: 503 durante 30 s y vuelve a probar |
| `body-limit` | 25 MB de cuerpo, 1 MiB en memoria (nginx ya limita a 20 MB) |
| `cors-corelog` | Orígenes `https://*.corelog.utpdevs.dev` y `https://corelog.utpdevs.dev`, credenciales sí, nunca `*`. **No** se pone en la API actual: ya responde CORS con `CORS_ALLOWED_ORIGINS` y dos cabeceras `Access-Control-Allow-Origin` hacen que el navegador rechace la respuesta. Para que un microfrontend llame a la API actual, añade su origen a `CORS_ALLOWED_ORIGINS` |
| `forward-auth-identity` | **Desactivado**: `forward-auth-identity.yml.example` describe la llamada al futuro servicio de identidad. Se activa copiándolo sin `.example` |

### Flujo de notificaciones (SSE) y tiempos

`GET /api/v1/notifications/stream` (latido cada 20 s) tiene su propio router (prioridad 5000) y su propio servicio `api-stream`:

- Sin `compress`, `retry`, `body-limit`, `inflight-limit` ni `circuit-breaker`, y sin almacenamiento intermedio de la respuesta (`flushinterval=-1ms`).
- `writeTimeout: 0s` en el punto de entrada: nada de la pasarela corta una respuesta larga. `readTimeout` es 120 s (lectura de la petición completa, no del flujo) y `idleTimeout` 180 s (conexiones inactivas entre nginx y Traefik).
- Transporte `stream@file`: sin tiempo máximo hasta la cabecera de respuesta. El transporte por defecto da 60 s a los demás servicios; `slow@file` da 300 s a los lentos (informes, exportaciones).
- En nginx el `location` del flujo usa `proxy-params-stream.conf`: `proxy_buffering off`, `gzip off` y lectura de 1 h (solo ahí).

## 4. Subdominios de módulos

Convención: **`<modulo>.corelog.utpdevs.dev`**, una sola etiqueta en minúsculas, dígitos y guiones. Con los registros DNS comodín y el certificado comodín (`utpdevs.dev`, `*.utpdevs.dev`, `*.corelog.utpdevs.dev`) que ya existen, **un módulo nuevo no necesita DNS ni certificado**: solo etiquetas con `Host(`<modulo>.corelog.utpdevs.dev`)`. El vhost comodín del nginx (`10-corelog-modules.conf`) ya lo recibe. `a.b.corelog.utpdevs.dev` (dos etiquetas) no lo cubre el certificado.

- Nombres reservados que nginx rechaza con 444 aunque exista un router: `traefik`, `jaeger`, `grafana`, `prometheus`, `loki`, `otel`, `collector`, `dashboard`, `socket-proxy`, `docker`, `registry`, `consul` (mapa en `conf.d/corelog-modules.conf`).
- Anubis es opcional por módulo (mismo archivo): por defecto no se aplica, porque un reto rompe la carga de módulos y las llamadas `fetch`. Añade el nombre al mapa para las páginas que abre una persona.
- Los módulos que sirven eventos continuos deben responder `X-Accel-Buffering: no`.

### Si algún día se activa el proxy de Cloudflare

Hoy el DNS es solo DNS (sin proxy), y `X-Forwarded-For` es la IP real porque el nginx es el primer salto. Con el proxy activo hay que cambiar:

1. **IP real**: nginx vería las IP de Cloudflare. Añade `set_real_ip_from` con los rangos publicados de Cloudflare (IPv4 e IPv6, actualízalos con cron) y `real_ip_header CF-Connecting-IP;` en `nginx.conf`; GeoIP, `limit_req` y fail2ban pasan a usar la IP restaurada. Cierra 80 y 443 a cualquier otro origen con UFW (solo los rangos de Cloudflare).
2. **SSE**: Cloudflare corta una conexión sin datos tras unos 100 s; el latido de 20 s lo evita (hay que mantenerlo menor de 100 s). Comprueba que el flujo no se comprime ni se almacena en el borde.
3. **TLS**: modo **Full (strict)**; el certificado de Let's Encrypt del origen sigue siendo válido. El comodín de dos niveles `*.corelog.utpdevs.dev` no lo cubre el certificado universal de Cloudflare: habría que usar Advanced Certificate Manager o dejar esos nombres en solo DNS.
4. Anubis, ModSecurity y los límites siguen en el nginx; los límites de Traefik usan `excludedIPs`, así que solo cuentan la IP del cliente que dejó nginx.

## 5. Servicios síncronos y asíncronos

- **Síncronos** (reciben peticiones de un cliente o de otro servicio): se registran con etiquetas y pasan por la pasarela.
- **Asíncronos** (consumen colas, trabajos programados, bandeja de eventos): **no llevan router**. Solo exponen `/health` y `/metrics` en un puerto interno de la red del proyecto, que Prometheus (sondas blackbox) o el Collector leen; no se unen a `corelog_gateway` y no tienen etiquetas de Traefik. Así no hay forma de llamarlos desde fuera aunque se configure mal un vhost.

## 6. Seguridad

- **Socket de Docker**: Traefik no lo monta. El proxy `wollomatic/socket-proxy` (lista de rutas exactas: GET de versión, ping, eventos, listado e inspección de contenedores y redes) corre sin privilegios (`65534`), con sistema de archivos de solo lectura, sin capacidades, en una red interna sin salida, y solo acepta conexiones del contenedor `traefik`. Equivale a Tecnativa `docker-socket-proxy` con `CONTAINERS=1` y `POST=0`, pero con rutas exactas. Verificado: `GET /containers/json` y `/version` responden 200; `/images/json`, `/volumes` y `/secrets` devuelven 403; un `POST /containers/create` devuelve 405; otro contenedor de la red recibe 403.
- **Panel y métricas**: entrada `traefik` (:8099) publicada solo en `127.0.0.1:18099`; ningún router la enruta desde la entrada web ni existe vhost público. Dentro de la red Docker cualquier contenedor de `corelog_default` o `corelog_gateway` podría pedir `traefik:8099` (el panel es de solo lectura): no pongas ahí contenedores que no sean de confianza.
- **Falsificación de identidad**: `strip-internal-headers` se aplica en el punto de entrada y `aliasHeadersStrategy: delete` elimina las variantes `X_Internal_User` y `X.Internal.User`. Verificado: con `X-Internal-User`, `X-Internal-Roles`, `X_Internal_User` y `X-Forwarded-User` en la petición, el servicio solo recibió las cabeceras legítimas.
- **Cabeceras reenviadas**: Traefik confía en `X-Forwarded-*` solo de `127.0.0.1` y `172.16.0.0/12` (el salto del nginx).
- **Contenedores**: `read_only`, `cap_drop: [ALL]`, `no-new-privileges`, Traefik como `65532`.
- **Registro de acceso** en JSON, solo errores (400-599), reintentos y peticiones de más de 2 s (nginx ya registra todo); `Authorization`, `Cookie` y `Set-Cookie` se censuran.
- **Trazas**: muestreo del 10 % (`sampleRate` en `traefik-tracing.yml`; súbelo a 1.0 un rato para depurar). La configuración estática de Traefik no admite variables de entorno si existe el archivo, por eso hay dos archivos: mantén sus diferencias limitadas a los bloques `tracing` y `metrics.otlp`.

### Acceso al panel de Traefik y a Jaeger: solo por túnel SSH

No existe ningún vhost, subdominio ni router público para ellos. Desde tu equipo:

```bash
ssh -N -L 16686:127.0.0.1:16686 -L 18099:127.0.0.1:18099 <alias-ssh-del-vps>
# Jaeger:   http://localhost:16686
# Traefik:  http://localhost:18099/dashboard/   (métricas en /metrics, salud en /ping)
```

El Collector y Jaeger no se publican hacia internet: OTLP (4317 y 4318) de Jaeger solo existe en la red interna `observability`, y el Collector solo en `127.0.0.1:4318` del servidor.

## 7. Despliegue y reversión

1. **Pasarela**: `docker compose ... -f deploy/compose/gateway.yml up -d` (sin tocar nginx). Comprueba `docker compose ps` (Traefik `healthy`) y `curl -H 'Host: api.corelog.utpdevs.dev' http://127.0.0.1:18000/health`.
2. **Nginx**, un vhost cada vez (módulos, API, web) con copia de seguridad previa, como detalla `deploy/vps/nginx/README.md`. El orden y la reversión de un comando están allí. **Si algo falla: restaura la copia, `nginx -t && systemctl reload nginx`**; los puertos 18080 y 18081 siguen publicados, así que el nginx antiguo vuelve a hablar directo con los contenedores.
3. **Quitar la pasarela**: `docker compose ... -f deploy/docker-compose.prod.yml up -d --remove-orphans` (sin el `-f` de `gateway.yml`). Los servicios `api` y `ui` pierden la etiqueta y la red extra al recrearse.

## 8. Cuándo haría falta Consul

Con un solo nodo, las etiquetas de Docker bastan: los contenedores se registran al arrancar y desaparecen al pararse. Consul (o similar) se justifica cuando:

- hay **varios nodos** (los servicios ya no comparten un demonio de Docker) y hace falta un catálogo común con comprobaciones de salud;
- se necesitan **servicios fuera de Docker** (procesos del host, máquinas virtuales) o de varios proveedores;
- aparece **malla de servicios** (mTLS entre servicios, intenciones de acceso) o configuración distribuida.

Traefik lo admite sin cambiar los servicios: se añade el proveedor `consulCatalog` junto al de Docker.

## 9. Recursos medidos

Prueba aislada (proyecto `gwtest`, Docker Desktop, tráfico de la batería de pruebas), con la configuración de trazas activa:

| Servicio | Memoria | CPU | Límite |
| --- | --- | --- | --- |
| Traefik | 30-36 MiB | 0,1 % | 128 MiB |
| Proxy del socket | 7 MiB | 0,1 % | 32 MiB |
| Collector | 70-73 MiB | 0,8 % | 256 MiB |
| Jaeger (Badger) | 13-16 MiB | 0,9 % | 256 MiB |
| Servicio de ejemplo (`whoami`) | 2 MiB | 0 % | 16 MiB |

La pasarela completa (Traefik y proxy del socket) ronda los 40 MiB; con Collector y Jaeger, unos 130 MiB. Imágenes: `traefik:v3.8.0` 293 MB, `socket-proxy:1.14.0` 20 MB, `jaeger:2.20.0` 162 MB. Jaeger crecerá con el volumen de trazas (Badger, 7 días); el límite de 256 MiB y `GOMEMLIMIT=200MiB` lo acotan.

## 10. Versiones fijadas

`traefik:v3.8.0`, `wollomatic/socket-proxy:1.14.0`, `jaegertracing/jaeger:2.20.0` (la 2.21 y posteriores eliminan la API v1 que usa el origen de datos Jaeger de Grafana), `traefik/whoami:v1.12.0`, `otel/opentelemetry-collector-contrib:0.166.0`.

## 11. Validación realizada

Prueba real y aislada (proyecto `gwtest`, red propia, puertos 18000, 18099, 16686, 14318, 13300 y 19090) con el `gateway.yml` y el `observability.yml` reales sobre un `api` y una `ui` de prueba:

- `docker compose config -q` correcto con producción y pasarela, con producción, pasarela y observabilidad, y con cada archivo de observabilidad.
- Enrutado por Host y prefijo: `api.corelog...` a `/api/v1/*` va al monolito, `/api/v1/issues/*` al servicio extraído (gana el prefijo más largo), `corelog...` con `/api/*` va a la API y con `/` a la interfaz, `sample.corelog...` al ejemplo, un Host desconocido da 404.
- Limitadores: con 20 peticiones seguidas a `/api/v1/auth/login` pasan 5 y las otras 15 dan 429; con 800 peticiones concurrentes a la API pasan 182 y 618 dan 429; otro cliente no se ve afectado.
- Cortacircuitos: con la API devolviendo 500, a los pocos segundos pasa a 503 y recupera tras la ventana de espera.
- CORS: un origen `https://crm.corelog.utpdevs.dev` y el web reciben `Access-Control-Allow-Origin` con credenciales; `https://evil.example.com` y un origen parecido no reciben cabecera de origen permitido.
- Cabeceras falsificadas (`X-Internal-User`, `X-Internal-Roles`, `X_Internal_User`, `X-Forwarded-User`) no llegan al servicio.
- SSE: 7 eventos en 6 s con latencia de 0 a 3 ms por Traefik, por ambos anfitriones; un flujo siguió vivo 135 s (más que `readTimeout`) y a través de nginx llegó un evento por segundo.
- Los puertos 18000, 18099, 16686 y 14318 solo escuchan en `127.0.0.1` (`docker port`, `netstat`; no responden por las IP de la máquina). El panel no se alcanza por la entrada web.
- OTLP al Collector: la traza de prueba y las de Traefik aparecen en Jaeger (`/api/services`, `/api/traces`) y sobreviven a un reinicio de Jaeger; Prometheus ve las sondas `jaeger`, `loki`, `grafana`, `otel-collector`, `api` y `ui` en 1; el origen de datos Jaeger de Grafana responde "working"; las métricas `traefik_*` llegan a Prometheus.
- nginx: `nginx -t` correcto con `nginx:1.31.10-alpine` y certificados autofirmados; nginx real delante de Traefik: web, API y módulo responden 200, un URI de ataque (`/.env`) y un nombre reservado se cierran (444), la cabecera falsificada no llega y el flujo SSE llega un evento por segundo.

No verificado: ModSecurity, GeoIP, `brotli` y `headers-more` reales, Anubis real, los snippets reales del servidor (solo la referencia de `docs/vps/`), el certificado comodín real, el comportamiento con el socket del VPS (grupo `docker` y `DOCKER_GID`; en la prueba se usó el grupo raíz de Docker Desktop) y ningún cambio se aplicó al VPS.
