# Trazabilidad distribuida de la cadena de peticiones

Este documento describe cómo se propaga la traza W3C (`traceparent`) desde la primera entrada HTTP hasta la API
y PostgreSQL, qué configura cada salto, cómo activarlo y cómo comprobar una traza. Solo trazas: no hay métricas
ni logs enviados al colector en esta cadena.

## Cadena

```
navegador -> nginx del host (TLS, WAF) -> Traefik (gateway) -> nginx de la imagen web (SPA y /api) -> API Go -> PgBouncer -> PostgreSQL
                 |                           |                       |                              |
                 +---------------------------+-----------------------+------------------------------+--> OpenTelemetry Collector -> Jaeger
```

| Salto | Servicio en la traza | Cómo se traza | Estado |
| --- | --- | --- | --- |
| nginx del host | nombre de `otel_service_name` del host | `ngx_otel_module`, `otel_trace_context propagate` | Lo configura otro equipo. Se prueba con un nginx `nginx:1.30-alpine-otel` de sustitución |
| Traefik | `corelog-gateway` | OTLP/HTTP con `tracing` en `deploy/gateway/traefik-tracing.yml` | Verificado |
| nginx de la imagen web | `corelog-ui` | `ngx_otel_module` activado con `OTEL_ENABLED=true` | Verificado |
| API Go | `corelog-core` | `TELEMETRY_ENABLED=true` (span de servidor por petición) | Verificado |
| PgBouncer y PostgreSQL | - | Sin spans (PgBouncer no exporta trazas; no hay instrumentación de base de datos en esta prueba) | No cubierto |

## Configuración por salto

### nginx del host (sustituto en la prueba)

El nginx del host debe cargar el módulo en el contexto principal y propagar el contexto a Traefik:

```nginx
load_module modules/ngx_otel_module.so;   # contexto principal
http {
    otel_exporter { endpoint otel-collector:4317; }
    otel_service_name <nombre-del-host>;
    otel_trace on;
    otel_trace_context propagate;          # acepta el traceparent entrante y lo reenvía en proxy_pass
    server { location / { proxy_pass http://127.0.0.1:18000; } }
}
```

En la prueba (`deploy/gateway/test/trace-chain.sh`) el sustituto se llama `host-nginx-standin` y usa la imagen
oficial `nginx:1.30-alpine-otel`.

### Traefik

`deploy/gateway/traefik-tracing.yml` (variante de `traefik.yml` con el bloque `tracing`):

- `tracing.serviceName: corelog-gateway`.
- `tracing.sampleRate: 0.1`: se aplica a las peticiones **sin** `traceparent` muestreado. Traefik sigue la decisión
  del padre: con `sampleRate: 0.1`, 40 de 40 peticiones con `traceparent` muestreado se trazaron.
- `tracing.otlp.http.endpoint: http://otel-collector:4318/v1/traces`.
- Cada petición produce dos spans: `GET` (servidor, atributos `entry_point`, `url.path`,
  `http.response.status_code`, `client.address`) y `ReverseProxy` (cliente). El span de Traefik **no** incluye el
  nombre del router como atributo en la v3.8.0. Para saber qué router atendió una petición hay que mirar la
  configuración o el log de acceso, que en este fichero solo registra 400-599, peticiones lentas y reintentos
  (no comprobado si el log de acceso incluye el router en esa configuración).

### nginx de la imagen web (`web/`)

- Imagen base: `nginxinc/nginx-unprivileged:1.30-alpine-otel` (variante con `ngx_otel_module.so`).
- `web/nginx/nginx.conf` incluye dos ficheros generados en el arranque:
  - `/etc/nginx/otel/main.conf`: `load_module` (solo con tracing activo).
  - `/etc/nginx/otel/http.conf`: `otel_exporter`, `otel_service_name`, `otel_trace on`,
    `otel_trace_context propagate` y `otel_span_attr corelog.component ui`.
- `web/nginx/15-otel.sh` (en `/docker-entrypoint.d/`) escribe esos ficheros. Con `OTEL_ENABLED` distinto de `true`
  los ficheros quedan vacíos: el módulo no se carga y nginx funciona como sin trazas.
- `propagate` hace que el `traceparent` del salto anterior sea el padre del span del servidor y que el `proxy_pass`
  hacia la API lleve el contexto. Las rutas `/api/` y el stream `/api/v1/notifications/stream` heredan la
  configuración del nivel `http`.
- Comprobado: `nginx -t` correcto con el módulo activo y con él desactivado.

### API Go

`internal/platform/middleware/telemetry.go` crea un span de servidor por petición, usa el `traceparent` entrante
como padre y nombra el span `METODO ruta` (sin query string, cabeceras ni cuerpo). Variables:
`TELEMETRY_ENABLED=true`, `OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318`,
`OTEL_TRACES_SAMPLER_ARG` (ratio de muestreo de las raíces; en la prueba `1`).

## Cómo activar la cadena

| Componente | Variable o fichero | Valor |
| --- | --- | --- |
| nginx del host | bloque `otel_*` y `load_module` de arriba | cargar el módulo y `propagate` |
| Traefik | fichero estático | `GATEWAY_STATIC_CONFIG=traefik-tracing.yml` (con la observabilidad de `deploy/compose/observability.yml`) |
| nginx web (imagen `web`) | `OTEL_ENABLED` | `true` (por defecto `false`) |
| nginx web | `OTEL_EXPORTER_OTLP_ENDPOINT_GRPC` | `otel-collector:4317` (por defecto) |
| nginx web | `OTEL_SERVICE_NAME` | `corelog-ui` (por defecto) |
| API | `TELEMETRY_ENABLED` | `true` |
| API | `OTEL_EXPORTER_OTLP_ENDPOINT` | `http://otel-collector:4318` |

Con todo desactivado no hay módulo cargado en nginx ni exportación en la API.

## Resultados medidos (prueba `deploy/gateway/test/trace-chain.sh`)

Entorno: Docker Desktop (WSL2) en Windows, proyecto `trace-chain`, base de datos `tchain` creada en
`corelog-local-db-1` y borrada al final. Peticiones con `Host: corelog.test`.

### Traza completa con `traceparent` de entrada

Traza `e76b8fab2e0b2e5d7da651fe186c64be` (la cabecera enviada tenía el span padre `73ef492a3d302c82`):

| Salto | Servicio | Span | Span id | Padre | Inicio ms | Duración ms | Estado |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | host-nginx-standin | `/` (servidor) | fbf8d90b027ffcdd | 73ef492a3d302c82 (enviado) | 0.00 | 3.00 | 200 |
| 2 | corelog-gateway | `GET` (servidor) | b6a31c7834fea2c9 | fbf8d90b027ffcdd | 0.95 | 2.53 | 200 |
| 3 | corelog-gateway | `ReverseProxy` (cliente) | edf797dcc578d956 | b6a31c7834fea2c9 | 1.07 | 2.11 | 200 |
| 4 | corelog-ui | `/api/` (servidor) | 5b33fe09b21146de | edf797dcc578d956 | 1.00 | 1.00 | 200 |
| 5 | corelog-core | `GET /api/v1/meta/countries` (servidor) | 225009b4513fc624 | 5b33fe09b21146de | 1.71 | 1.05 | 200 |

Atributos clave: `http.route` y `http.target` en la API y en el nginx web; `corelog.component=ui` en el nginx web;
`entry_point=web`, `url.path` y `client.address` en Traefik.

Otras trazas verificadas (misma cadena de cinco spans):

- SPA (`GET /`): stand-in -> `GET` Traefik -> `ReverseProxy` -> `corelog-ui /index.html` (4 spans).
- Sin `traceparent`: el primer salto inicia la traza (padre `-`) y la cadena queda enlazada igual.

### Rutas de error

| Petición | Traza | Estado por salto |
| --- | --- | --- |
| `GET /api/v1/no-such-route` | `a981c82ada02ac70362e22669de16b40` | 404 en stand-in, Traefik `GET`, `ReverseProxy`, nginx web `/api/`, API `GET /api/v1/*` |
| `GET /api/v1/notifications/stream` sin token | `2ad32a2e27c7b43b28c80710af3085d5` | 401 en stand-in, Traefik, nginx web y API `GET notifications/stream` |

Hallazgo: el span de la API del stream (que termina enseguida, según `telemetry.go`) no tiene atributo de estado
en la traza; el 401 se ve en los tres saltos anteriores.

### Latencia y memoria

- Método: 50 peticiones secuenciales `GET /api/v1/meta/countries` a través de toda la cadena, medidas con
  `curl %{time_total}`, primero con trazas activadas y después desactivadas (mismo script, contenedores nuevos).
- Con trazas: media 5.9 ms, p50 5.9 ms, p95 6.3 ms.
- Sin trazas: media 5.9 ms, p50 5.8 ms, p95 6.3 ms.
- Diferencia dentro del ruido de Docker Desktop: no se aprecia sobrecarga medible en la latencia.
- Memoria del contenedor `tchain-ui` en reposo (30 s tras las peticiones): 62.6 MiB con el módulo; 23.4 MiB sin él.
  El módulo y su exportador añaden unos 39 MiB en este entorno.
- Tamaño de imagen: la base `-otel` pesa 152 MB frente a 29 MB de la base `-slim` (incluye perl y más paquetes).
  No existe una variante `-slim` con el módulo. La imagen web final (`tchain-ui`) pesa 194 MB.

### Muestreo de Traefik

Con `sampleRate: 0.1`, 40 de 40 peticiones con `traceparent` muestreado generaron span en `corelog-gateway`.
Sin `traceparent`, el muestreo lo decide Traefik con el ratio configurado.

## Cómo verificar una traza

1. Ejecutar la prueba: `sh deploy/gateway/test/trace-chain.sh` (requiere Docker, `corelog-local-db-1` en marcha y la
   imagen `tchain-ui` construida desde `web/`; `CHAIN_MODES=on` para solo la cadena con trazas).
2. O bien, con la pila en marcha, enviar una petición con `traceparent` y consultar Jaeger:
   `curl http://127.0.0.1:<puerto>/api/traces/<trace-id>` (Jaeger UI en `127.0.0.1:16686` por túnel SSH en producción).
3. Comprobar que aparecen los servicios `host-nginx-standin` (o el del host), `corelog-gateway`, `corelog-ui` y
   `corelog-core`, con el mismo `traceId` y que cada `parent` coincide con el `spanID` del salto anterior.

## Limitaciones conocidas

- El nombre del router de Traefik no es un atributo del span en la v3.8.0 (requisito no cumplido).
- PgBouncer y PostgreSQL no generan spans: la traza termina en la API.
- El nginx web muestrea siempre (`otel_trace on`); no se ha verificado cómo trata un `traceparent` con
  `sampled=0`.
- Un span de stream SSE dura lo que dura la conexión: no se ha probado un stream de 200 real.
- Durante los primeros intentos el colector rechazó datos con `memory_limiter` (`limit_mib: 40`,
  "data refused due to high memory usage"). No se ha vuelto a reproducir en la última ejecución, pero el límite
  es ajustado para el colector; conviene vigilarlo en el VPS.
- El nginx del host real lo configura otro equipo: su parte no está probada aquí, solo el sustituto.
