# Observabilidad y borde opcional

Esta guía describe dos paquetes **opcionales** de Docker Compose. Ninguno se aplica solo: hay que añadirlos con `-f` a propósito. La producción actual (nginx del host con ModSecurity/CRS, Anubis y GeoIP delante de los contenedores) **no cambia**.

| Archivo | Para qué |
| --- | --- |
| `deploy/compose/observability.yml` | Métricas, trazas y registros: Collector, Prometheus, Grafana, Loki, Jaeger y sondas blackbox |
| `deploy/compose/edge.yml` | Caddy v2 como borde con HTTPS automático, solo para un entorno de pruebas (staging) o una migración futura |
| `deploy/observability/` | Configuración de cada componente, reglas de alerta y el tablero de Grafana |
| `deploy/edge/Caddyfile` | Configuración de Caddy |

## 1. Arquitectura

```
Go core / futuros servicios ──OTLP/HTTP :4318──► OpenTelemetry Collector ──trazas (OTLP gRPC)──► Jaeger (Badger)
                                                        │  ├──métricas (exporter :8889)◄── Prometheus ◄── sondas blackbox (api, ui, stack)
contenedores (json-file) ──lectura de solo lectura─────┘  └──registros (OTLP/HTTP)──► Loki
                                                                       Grafana ◄── Prometheus, Loki, Jaeger
```

- **Collector** (`otel/opentelemetry-collector-contrib`): recibe OTLP en `otel-collector:4318` (red interna) y publica además `127.0.0.1:4318` para procesos del host. También lee los registros JSON de Docker con el receptor `filelog`.
- **Prometheus**: raspa el exportador del Collector y las sondas blackbox; retención de 15 días (y tope de 3 GB).
- **Registros sin Promtail**: se usa el receptor `filelog` del propio Collector porque reutiliza un proceso que ya existe, no exige montar el socket de Docker (equivale a root) y Promtail está fuera de soporte. Contrapartida: los registros llevan el identificador del contenedor (`container_id`, 12 caracteres), no su nombre. Para traducirlo: `docker ps --format '{{.ID}} {{.Names}}'`.
- **Trazas con Jaeger v2** (un solo binario) con almacenamiento **Badger** en un volumen con nombre y caducidad de 7 días. Elasticsearch necesita más de 1 GB de memoria (demasiado para el VPS de 8 GB) y el modo en memoria pierde las trazas al reiniciar. Los puertos OTLP de Jaeger son internos (solo el Collector llega a ellos) y su interfaz se publica únicamente en `127.0.0.1:16686`: **no existe ningún vhost público**, se abre con un túnel SSH (sección 3). Versión fijada: `jaegertracing/jaeger:2.20.0`, la última que conserva la API v1 (`/api/services`) que usa el origen de datos Jaeger de Grafana; desde la 2.21.0 solo existe `/api/v3`, así que súbela cuando Grafana la admita.
- **Sin Alertmanager**: hay un solo servidor y un solo operador. Las alertas se evalúan en Prometheus y se ven en Prometheus y en Grafana. Añade Alertmanager el día que necesites enviar avisos por correo o chat.
- **Red**: los servicios se unen a la red `default` del proyecto (para llegar a `api` y `ui`) y a la red dedicada `observability`; los almacenes de datos (Prometheus, Loki, Jaeger, Grafana) solo están en esta última.
- **Puertos**: todos se publican en `127.0.0.1`; nada queda expuesto a internet.

## 2. Variables de entorno

| Variable | Obligatoria | Valor por defecto | Descripción |
| --- | --- | --- | --- |
| `GRAFANA_ADMIN_PASSWORD` | Sí | (ninguno) | Contraseña del administrador de Grafana. Compose se niega a arrancar sin ella |
| `GRAFANA_ADMIN_USER` | No | `admin` | Usuario administrador |
| `GRAFANA_PORT` | No | `3000` | Puerto local de Grafana (`127.0.0.1`) |
| `PROMETHEUS_PORT` | No | `9090` | Puerto local de Prometheus (`127.0.0.1`) |
| `OTLP_HTTP_PORT` | No | `4318` | Puerto local del receptor OTLP/HTTP |
| `JAEGER_UI_PORT` | No | `16686` | Puerto local de la interfaz de Jaeger (`127.0.0.1`) |
| `GRAFANA_ROOT_URL` | No | `http://localhost:3000/` | URL con la que se abre Grafana (útil con túnel SSH en otro puerto) |
| `CORELOG_DEPLOY_DIR` | No | `./deploy` | Carpeta con `observability/` y `edge/`, relativa al directorio del proyecto |
| `CORELOG_DOMAIN`, `ACME_EMAIL` | Solo con `edge.yml` | (ninguno) | Dominio público y correo de contacto para los certificados |

Para que la API envíe datos, añade a su entorno (`/opt/corelog/.env` o la variable equivalente del servicio):

```
TELEMETRY_ENABLED=true
OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318
OTEL_SERVICE_NAME=corelog-core
```

## 3. Cómo arrancar (nada es automático)

Ejecuta siempre desde la raíz del repositorio (o de `/opt/corelog` en el VPS) con `--project-directory .`, para que las rutas relativas de los montajes se resuelvan bien.

```bash
export GRAFANA_ADMIN_PASSWORD='una-contraseña-larga'

# Local, junto al stack de desarrollo
docker compose --project-directory . \
  -f docker-compose.local.yaml -f deploy/compose/observability.yml up -d

# VPS, junto a producción
docker compose --project-directory . \
  -f deploy/docker-compose.prod.yml -f deploy/compose/observability.yml up -d

# Solo la observabilidad (sin API ni UI: las sondas api/ui aparecerán caídas, es lo esperado)
docker compose --project-directory . -f deploy/compose/observability.yml up -d
```

Para detenerla sin tocar la aplicación: `docker compose ... -f deploy/compose/observability.yml stop otel-collector prometheus blackbox loki jaeger grafana`. Los datos viven en volúmenes con nombre (`otel_data`, `prometheus_data`, `loki_data`, `jaeger_data`, `grafana_data`); `down -v` los borra.

### Abrir Grafana con seguridad

Grafana no se publica. Desde tu equipo abre un túnel SSH y entra por `localhost`:

```bash
ssh -L 3000:127.0.0.1:3000 usuario@servidor
# después abre http://localhost:3000  (usuario GRAFANA_ADMIN_USER, contraseña GRAFANA_ADMIN_PASSWORD)
```

### Abrir Jaeger y el panel de Traefik

Solo hay un camino: un túnel SSH. No hay vhost, ni subdominio, ni regla de Traefik para ellos, y ambos puertos están ligados a `127.0.0.1` del servidor. Sustituye `<alias-ssh-del-vps>` por el alias de tu `~/.ssh/config`:

```bash
ssh -N -L 16686:127.0.0.1:16686 -L 18099:127.0.0.1:18099 <alias-ssh-del-vps>
# Jaeger:           http://localhost:16686
# Panel de Traefik: http://localhost:18099/dashboard/   (y /metrics, /ping)
```

Puedes añadir `-L 3000:127.0.0.1:3000` para Grafana en el mismo túnel. Los puertos OTLP del Collector y de Jaeger (4317/4318) no se publican hacia internet: el Collector solo escucha en `127.0.0.1:4318` del servidor y Jaeger solo en la red interna `observability`.

Nunca cambies el enlace a `0.0.0.0`, ni lo expongas desde nginx sin autenticación adicional. El acceso anónimo y el registro de usuarios están desactivados.

## 4. El tablero "Core golden signals"

Se carga solo en la carpeta **CoreLog** de Grafana (provisionado, de solo lectura). Variable `Service`: servicio(s) a mostrar.

| Fila | Paneles |
| --- | --- |
| Traffic and errors | Tasa de peticiones por ruta, proporción de 5xx, respuestas por código |
| Duration | p50, p95 y p99 por patrón de ruta |
| Saturation | Peticiones en curso, pool de conexiones a la base (usadas, libres, máximo), retraso de la bandeja de eventos |
| Go runtime | Goroutines, memoria usada frente al objetivo del GC, tiempo en pausas de GC |

**Nombres de métrica asumidos** (convertidos de OpenTelemetry a Prometheus: puntos a guiones bajos y unidad como sufijo). Si el código emite otros, hay que ajustar el tablero y `deploy/observability/alerts.yml`:

| Métrica OpenTelemetry | Nombre en Prometheus |
| --- | --- |
| `http.server.request.duration` (histograma, s) | `http_server_request_duration_seconds_{bucket,sum,count}` con `http_route`, `http_request_method`, `http_response_status_code` |
| `http.server.active_requests` | `http_server_active_requests` |
| Instrumentación de runtime de Go | `go_goroutine_count`, `go_memory_used_bytes`, `go_memory_gc_goal_bytes` |
| Pausas de GC (supuesta) | `go_gc_pause_seconds_{sum,count}` |
| Pool de la base | `db_client_connection_count{state="used\|idle"}`, `db_client_connection_max` |
| Retraso de la bandeja (supuesta) | `corelog_outbox_lag_seconds` |
| Planificador elegido (supuesta) | `corelog_scheduler_leader` (1 en la instancia elegida) |

El Collector convierte el servicio en las etiquetas `job` (nombre del servicio) e `instance`. Un panel sin datos significa que esa métrica aún no se emite.

## 5. Alertas

Reglas en `deploy/observability/alerts.yml`, evaluadas por Prometheus (visibles en `http://localhost:9090/alerts` por túnel y en Grafana).

| Alerta | Condición | Severidad |
| --- | --- | --- |
| `ApiDown` | La sonda `/ready` de la API falla 2 minutos (API o base caída) | crítica |
| `UiDown` | La sonda `/healthz` de la UI falla 2 minutos | aviso |
| `ObservabilityComponentDown` | Falla la sonda de Collector, Loki, Jaeger o Grafana 5 minutos | aviso |
| `CollectorDroppingData` | El Collector no consigue exportar trazas, métricas o registros 10 minutos | aviso |
| `HighServerErrorRatio` | Más del 5 % de respuestas 5xx durante 5 minutos | crítica |
| `HighP95Latency` | p95 global por encima de 1 s durante 10 minutos | aviso |
| `DatabasePoolNearLimit` | Conexiones en uso por encima del 80 % del máximo (`DB_MAX_OPEN_CONNS`) | aviso |
| `SchedulerNotElected` | Ninguna instancia es el planificador elegido durante 10 minutos | aviso |

Las reglas sobre métricas que aún no se emiten no se disparan por error: devuelven un resultado vacío.

## 6. Consumo de recursos

Medido con `docker stats` en una prueba aislada (proyecto `corelog-obs-test`, sin API ni UI, con una métrica y una traza de ejemplo, unos 3 minutos tras el arranque), en Docker Desktop:

| Servicio | Memoria | CPU | Límite configurado |
| --- | --- | --- | --- |
| Grafana | 234 MiB | 0,8 % | 384 MiB |
| Collector | 72 MiB | 0,7 % | 256 MiB |
| Loki | 62 MiB | 0,5 % | 384 MiB |
| Prometheus | 34 MiB | 0,2 % | 384 MiB |
| Jaeger (Badger) | 16 MiB | 0,9 % | 256 MiB |
| Blackbox | 11 MiB | 0 % | 64 MiB |
| **Total** | **~430 MiB** | **~3 %** | 1,7 GiB |

La memoria crecerá con el volumen de series, trazas y registros: Prometheus y Loki suelen llegar a 150-300 MiB con tráfico real. En un VPS de 8 GB el conjunto cabe con holgura; vigila los discos (retención: Prometheus 15 días o 3 GB, Loki 7 días, Jaeger 7 días).

## 7. Relación con el nginx del host (borde actual)

El borde de producción es el nginx del host con ModSecurity/CRS, Anubis y GeoIP (ver `docs/vps/`). **No se sustituye.**

`deploy/compose/edge.yml` añade Caddy v2 (HTTPS automático con Let's Encrypt, HTTP/3, las mismas cabeceras de seguridad que `web/nginx/security-headers.conf` más HSTS, proxy a `ui` y `api`, ruta SSE `/api/v1/notifications/stream` con `flush_interval -1` y lectura de hasta 1 h, comprobaciones de salud, registro de acceso en JSON sin credenciales). Úsalo solo en un servidor donde los puertos 80 y 443 estén libres: **no lo arranques en el VPS mientras el nginx del host esté activo** (choque de puertos y sin WAF ni Anubis).

```bash
export CORELOG_DOMAIN=staging.example.com ACME_EMAIL=ops@example.com
docker compose --project-directory . -f deploy/docker-compose.prod.yml -f deploy/compose/edge.yml up -d
```

Límites que debes conocer: Caddy no trae limitador de peticiones propio (la API ya limita inicio de sesión, registro y tokens con `RATE_LIMIT_*`; para un límite en el borde hay que compilar Caddy con el módulo `caddy-ratelimit`), ni WAF ni equivalente a Anubis. Ajusta `TRUSTED_PROXIES` de la API al rango de la red de Compose.

Los registros de acceso de Caddy salen por la salida estándar del contenedor, así que el Collector los recoge como los demás.

## 8. Validación realizada

`docker compose config -q` de ambos archivos, `caddy validate`, `promtool check config` y `check rules`, `otelcol validate`, validez del JSON del tablero y una prueba real aislada de la observabilidad (todos los servicios arrancan, las sondas, el Collector, las reglas, los datasources y el tablero cargan, métrica y traza de ejemplo llegan a Prometheus y Jaeger, los registros de contenedores llegan a Loki). El Caddyfile se validó, pero no se ha ejecutado con certificados reales.
