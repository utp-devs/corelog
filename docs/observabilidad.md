# Observabilidad de trazas y borde opcional

Esta guía describe dos paquetes **opcionales** de Docker Compose. Ninguno se aplica solo: hay que añadirlos con `-f` a propósito. La producción actual (nginx del host con ModSecurity/CRS, Anubis y GeoIP delante de los contenedores) **no cambia**.

| Archivo | Para qué |
| --- | --- |
| `deploy/compose/observability.yml` | Capa mínima de **trazas**: OpenTelemetry Collector y Jaeger |
| `deploy/compose/edge.yml` | Caddy v2 como borde con HTTPS automático, solo para un entorno de pruebas (staging) o una migración futura |
| `deploy/observability/` | Configuración del Collector (`otel-collector.yml`) y de Jaeger (`jaeger.yml`) |
| `deploy/edge/Caddyfile` | Configuración de Caddy |

Alcance actual: **solo trazas**. No hay métricas ni registros centralizados en el repositorio. Grafana, Prometheus, Loki y las sondas blackbox se retiraron de producción y no forman parte de ninguna capa. Las métricas se miran con `docker stats` (o con `deploy/vps/capacity-snapshot.sh`), y los registros de cada servicio se consultarán más adelante, enviados por OTLP desde el SDK de OpenTelemetry de cada servicio.

## 1. Arquitectura

```
API y servicios Go ──OTLP/HTTP :4318──► OpenTelemetry Collector ──OTLP/gRPC──► Jaeger (Badger, 7 días)
Traefik (traefik-tracing.yml) ──OTLP/HTTP :4318──┘                                      │
                                                                  UI de Jaeger 127.0.0.1:16686 (túnel SSH)
```

- **Collector** (`otel/opentelemetry-collector-contrib`, versión fijada 0.166.0): recibe trazas por OTLP/HTTP (4318) y OTLP/gRPC (4317) en la red interna y las reenvía a Jaeger. Publica `127.0.0.1:4318` para procesos del host. Solo tiene el *pipeline* de trazas: las métricas que envíe un servicio reciben `404` y no se almacenan, y no hay receptor de registros.
- **Jaeger v2** (`jaegertracing/jaeger:2.20.0`, fijada): almacenamiento **Badger** en el volumen `jaeger_data` con caducidad de 7 días. Elasticsearch necesita más de 1 GB de memoria (demasiado para el VPS de 8 GB) y el modo en memoria pierde las trazas al reiniciar. Los puertos OTLP de Jaeger solo existen en la red interna `observability`; su interfaz se publica únicamente en `127.0.0.1:16686`. **No existe ningún vhost público**: se abre con un túnel SSH (sección 3).
- **Red**: el Collector se une a la red `default` del proyecto (para que `api` y `ui` lleguen a `otel-collector:4318`) y a `observability`; Jaeger solo está en `observability`.
- **Puertos**: todos se publican en `127.0.0.1`; nada queda expuesto a internet.

## 2. Variables de entorno

| Variable | Obligatoria | Valor por defecto | Descripción |
| --- | --- | --- | --- |
| `OTLP_HTTP_PORT` | No | `4318` | Puerto local del receptor OTLP/HTTP (`127.0.0.1`) |
| `JAEGER_UI_PORT` | No | `16686` | Puerto local de la interfaz de Jaeger (`127.0.0.1`) |
| `CORELOG_DEPLOY_DIR` | No | `./deploy` | Carpeta con `observability/` y `edge/`, relativa al directorio del proyecto |
| `CORELOG_DOMAIN`, `ACME_EMAIL` | Solo con `edge.yml` | (ninguno) | Dominio público y correo de contacto para los certificados |

Para que la API envíe trazas, añade a su entorno (`/opt/corelog/.env` o la variable equivalente del servicio):

```
TELEMETRY_ENABLED=true
OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318
OTEL_SERVICE_NAME=corelog-core
```

## 3. Cómo arrancar (nada es automático)

Ejecuta siempre desde la raíz del repositorio (o de `/opt/corelog` en el VPS) con `--project-directory .`, para que las rutas relativas de los montajes se resuelvan bien.

```bash
# Local, junto al stack de desarrollo
docker compose --project-directory . \
  -f docker-compose.local.yaml -f deploy/compose/observability.yml up -d

# VPS, junto a producción
docker compose --project-directory . \
  -f deploy/docker-compose.prod.yml -f deploy/compose/observability.yml up -d
```

Para detenerla sin tocar la aplicación: `docker compose ... -f deploy/compose/observability.yml stop otel-collector jaeger`. Las trazas viven en el volumen `jaeger_data`; `down -v` lo borra.

### Abrir Jaeger con un túnel SSH

Solo hay un camino: un túnel SSH. Sustituye `<alias-ssh-del-vps>` por el alias de tu `~/.ssh/config`:

```bash
ssh -N -L 16686:127.0.0.1:16686 <alias-ssh-del-vps>
# Jaeger: http://localhost:16686
```

Para el panel de Traefik añade `-L 18099:127.0.0.1:18099` (`http://localhost:18099/dashboard/`). El túnel no necesita nada más en el servidor.

Nunca cambies el enlace a `0.0.0.0`, ni lo expongas desde nginx. El Collector solo escucha en `127.0.0.1:4318` del servidor y Jaeger solo en la red interna `observability`.

## 4. Métricas y registros

- **Métricas**: no se recolectan. Para ver el consumo de los contenedores usa `docker stats` o `deploy/vps/capacity-snapshot.sh`.
- **Registros**: el Collector no lee los registros de Docker (no hay receptor `filelog` ni controlador de registros de Docker). Los registros de los servicios se enviarán más adelante por OTLP desde el SDK de OpenTelemetry de cada servicio, sin montar el socket de Docker ni instalar plugins de Docker.
- **Métricas de la API**: si la API exporta métricas por OTLP, el Collector responde `404` a `/v1/metrics` y el exportador de la API lo registra como error. Mientras no se decida lo contrario, desactiva su exportación de métricas en la API.

## 5. Consumo de recursos (medido)

Medido con `docker stats` en un proyecto aislado (`obs-slim`, solo las dos capas, sin API ni UI, tras unos 3 minutos de arranque, sin tráfico salvo una traza de prueba):

| Servicio | Memoria en reposo | Límite configurado |
| --- | --- | --- |
| Collector | 37 MiB | 48 MiB |
| Jaeger (Badger) | 10 MiB | 64 MiB |
| **Total** | **~47 MiB** | **112 MiB** |

El límite de Jaeger se ha dejado en 64 MiB (con `GOMEMLIMIT=48MiB`) porque Badger necesita margen al escribir trazas; el uso real crecerá con el volumen de trazas. En un VPS de 8 GB la capa cabe con holgura. Vigila el disco: la retención de Jaeger es de 7 días.

## 6. Relación con el nginx del host (borde actual)

El borde de producción es el nginx del host con ModSecurity/CRS, Anubis y GeoIP (ver `docs/vps/`). **No se sustituye.**

`deploy/compose/edge.yml` añade Caddy v2 (HTTPS automático con Let's Encrypt, HTTP/3, las mismas cabeceras de seguridad que `web/nginx/security-headers.conf` más HSTS, proxy a `ui` y `api`, ruta SSE `/api/v1/notifications/stream` con `flush_interval -1` y lectura de hasta 1 h, comprobaciones de salud, registro de acceso en JSON sin credenciales). Úsalo solo en un servidor donde los puertos 80 y 443 estén libres: **no lo arranques en el VPS mientras el nginx del host esté activo** (choque de puertos y sin WAF ni Anubis).

```bash
export CORELOG_DOMAIN=staging.example.com ACME_EMAIL=ops@example.com
docker compose --project-directory . -f deploy/docker-compose.prod.yml -f deploy/compose/edge.yml up -d
```

Límites que debes conocer: Caddy no trae limitador de peticiones propio (la API ya limita inicio de sesión, registro y tokens con `RATE_LIMIT_*`; para un límite en el borde hay que compilar Caddy con el módulo `caddy-ratelimit`), ni WAF ni equivalente a Anubis. Ajusta `TRUSTED_PROXIES` de la API al rango de la red de Compose.

## 7. Validación realizada

Prueba real y aislada (proyecto `obs-slim`, puertos 17300 y 17301, solo `observability.yml`):

- `docker compose config -q` correcto.
- Ambos contenedores en estado correcto: Jaeger `healthy`; el Collector no tiene healthcheck (su imagen no trae shell).
- Puertos publicados solo en `127.0.0.1` (`docker port` y `netstat`); desde la IP de la red del equipo no responden.
- Una traza OTLP/HTTP enviada a `127.0.0.1:17300/v1/traces` aparece en Jaeger (`/api/traces/<id>`).
- Una métrica OTLP enviada a `/v1/metrics` recibe `404` y no produce errores en el registro del Collector.
- Consumo en reposo: sección 5.
