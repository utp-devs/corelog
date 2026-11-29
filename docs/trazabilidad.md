# Trazabilidad de una petición (OpenTelemetry)

← [Observabilidad](observabilidad.md) · [Gateway](gateway.md) · [Imagen nginx](vps/06-imagen-nginx-clang.md)

**Objetivo:** que una petición que entra por internet se pueda seguir de extremo a extremo en Jaeger, desde la primera capa (el nginx del host) hasta la API, con un identificador de traza común (`traceparent`, W3C Trace Context).

Alcance: **solo trazas**. No hay métricas ni registros en este recorrido.

## 1. Recorrido

```
navegador ──HTTPS──► nginx del host ──► Traefik (127.0.0.1:18000) ──► nginx de la UI (contenedor) ──► API
                     │  ngx_otel_module   │  traces ya activas         │                              │
                     │  (nginx-clang r3)  │  (gateway, muestreo 10 %)  │                              │
                     └────────── OTLP/gRPC 127.0.0.1:4317 ──► collector ──► Jaeger
```

| Capa | Qué añade a la traza | Estado |
|---|---|---|
| Navegador | Nada (no envía trazas). Puede enviar `traceparent` propio | No instrumentado |
| **nginx del host** (imagen `nginx-clang:1.31.9-r3`) | Crea el **span de entrada** de cada petición (nombre `MÉTODO /ruta`, código de estado, host, identificador de petición). Extrae un `traceparent` entrante o crea una traza nueva, e **inyecta** el `traceparent` en la petición al upstream con el span de nginx como padre | **Verificado** en prueba aislada |
| Traefik (gateway) | Span propio de enrutado; ya exporta a Jaeger con muestreo del 10 % (`deploy/gateway/traefik-tracing.yml`) | Configurado en el repositorio; no verificado dentro de esta cadena |
| nginx de la UI (contenedor) | Sin módulo de trazas en el repositorio | Solo propaga cabeceras si se configura |
| API | Depende del SDK de cada servicio | No verificado en esta cadena |

Lo que hace que la cadena sea una sola traza es la **cabecera de propagación**: cada capa que lee y reenvía `traceparent` mantiene el mismo identificador de traza. Si una capa no la reenvía, la traza se corta allí y aparece como traza nueva.

## 2. Cabecera de propagación

`traceparent` tiene cuatro campos separados por guiones:

```
traceparent: 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01
             │  │                                │                │
             │  identificador de traza (16 bytes)  │                indicador: 01 = muestreada
             versión                           identificador del span padre (8 bytes)
```

Con `otel_trace_context propagate` (en [`snippets/otel.conf`](../deploy/vps/nginx/snippets/otel.conf)):

- **Entrada con `traceparent`:** nginx conserva el identificador de traza, toma el span entrante como padre y crea su propio span.
- **Entrada sin `traceparent`:** nginx genera una traza nueva.
- **Salida al upstream:** la petición lleva `traceparent` con el mismo identificador de traza y como identificador de padre el **span de nginx**.

Medido en la prueba aislada (ver [sección 5](#5-prueba-de-extremo-a-extremo-aislada)): con `traceparent` entrante `…4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01`, el upstream recibió `…4bf92f3577b34da6a3ce929d0e0e4736-0a809a645eb55f09-01`. El span `0a809a645eb55f09` aparece en Jaeger como span de nginx con padre `00f067aa0ba902b7`. Sin cabecera de entrada, el upstream recibió una traza nueva cuyo span de nginx es el padre exacto de la cabecera enviada.

## 3. Cómo leer una traza en Jaeger (túnel SSH)

Jaeger no se publica en internet: su interfaz solo escucha en `127.0.0.1:16686` del servidor. Desde el ordenador de trabajo:

```bash
ssh -N -L 16686:127.0.0.1:16686 <alias-ssh-del-vps>
```

Y en el navegador: `http://localhost:16686`.

1. En **Search**, elegir el servicio **`corelog-nginx`** (el nombre de `otel_service_name` del snippet).
2. Cada fila es una petición de entrada. El nombre del span es `MÉTODO /ruta` (por ejemplo `GET /api/v1/projects`).
3. Abrir una traza: el span de nginx tiene estos atributos (los configurados en el snippet):

| Atributo | Contenido |
|---|---|
| `http.method`, `http.target`, `http.route` | Método, ruta con parámetros y ruta sin query |
| `http.status_code` | Código de respuesta de nginx |
| `http.host` | Cabecera `Host` |
| `request.id` | Identificador de petición de nginx (`$request_id`); sirve para cruzarlo con el log de acceso |
| `net.sock.peer.addr`, `http.user_agent`, … | Atributos por defecto del módulo |

También por API (la misma interfaz, sin navegador): `http://127.0.0.1:16686/api/traces?service=corelog-nginx` a través del túnel.

Para unir las capas: copiar el identificador de traza de Jaeger y buscarlo en los registros de Traefik y de la API; todos usan el mismo identificador mientras la cadena no se corte.

## 4. Muestreo

La decisión de muestrear está en `snippets/otel.conf`:

```nginx
split_clients "$request_id" $otel_ratio {
    100%    on;     # <- cambiar 100% por 10% para muestrear una de cada diez peticiones
    *       off;
}
```

Con el valor actual (**100 %**) se exporta cada petición. Bajar el porcentaje es **una línea**: no hace falta tocar los sitios, porque la directiva `otel_trace` está en el bloque `http` y todos los `server` la heredan.

Exenciones (no generan traza, en `map $uri $otel_skip`): subsolicitudes internas de Anubis (`/_anubis_check`), las rutas `/.within.website/`, sondas de salud (`/health`, `/healthz`, `/ready`, `/livez`, `/readyz`) y estáticos (imágenes, CSS, JS, fuentes).

Si una petición llega con `traceparent` sin el indicador de muestreo, el módulo **propaga** la traza al upstream pero no exporta span propio. Esto no se ha probado con un `traceparent` no muestreado (ver [sección 6](#qué-no-está-verificado)).

## 5. Prueba de extremo a extremo aislada

Entorno de prueba (no es producción): red propia, colector y Jaeger con las imágenes y configuraciones del repositorio (`otel/opentelemetry-collector-contrib:0.166.0`, `jaegertracing/jaeger:2.20.0`), un servidor de eco que devuelve las cabeceras que recibe, y nginx `nginx-clang:1.31.9-r3` con el snippet real.

| Caso | Resultado |
|---|---|
| Petición sin `traceparent` | El upstream recibe una traza nueva y un padre igual al span de nginx de Jaeger |
| Petición con `traceparent` muestreado | Mismo identificador de traza que la entrada; padre = span de nginx; el span aparece en Jaeger con sus atributos |
| Ruta con `auth_request` | Una sola traza por petición del cliente: **las subsolicitudes no crean spans**. La petición principal (y su padre) son los mismos que en el caso anterior |
| `/health` | Sin traza (exención) |

## 6. Sobrecarga medida

Método: carga de 50 000 peticiones por variante, 32 conexiones keep-alive, desde un contenedor del mismo equipo (`golang`, generador propio). La ruta es `return 200` en nginx (sin upstream), así que mide solo el coste de nginx y del módulo. Tres rondas por variante, intercaladas.

| Variante | Peticiones/s (media, rango) | p99 (media) | RSS en reposo (master + worker) |
|---|---|---|---|
| Sin módulo | 22 262 (20 833–24 774) | 6,2 ms | 9,8 MB |
| Módulo cargado, `otel_trace off` | 25 769 (23 206–28 473) | 5,3 ms | 21,4 MB |
| Módulo cargado, `otel_trace on` (100 %) | 24 345 (22 197–25 696) | 5,2 ms | 21,3 MB |

Lectura: en este equipo la diferencia entre variantes queda **dentro del ruido** (±10 % entre rondas). El coste fijo que sí se ve es de memoria: unos **11,6 MB** por el módulo (gRPC y el SDK de OpenTelemetry en el proceso master y en el worker). No se midió el caso con upstream real, ni con muestreo bajo.

## 7. Qué no está verificado

- **ModSecurity** con reglas reales: no se ejecutó un WAF con CRS en la prueba de traza.
- **Anubis real**: se comprobó el comportamiento de `auth_request` con un upstream de prueba, no con Anubis.
- **Cadena completa** (nginx del host → Traefik → UI → API): la prueba de cabeceras de seguridad (`deploy/vps/nginx/test/headers-dedup.sh`) no llegó a responder en Docker Desktop para Windows, con y sin la imagen nueva (el fallo es idéntico con `1.31.9-r2`, por el modo de red del host en esa plataforma).
- **Traza no muestreada entrante** (`traceparent` con indicador `00`): no probada.
- **Chequeos de TLS y de trabajadores** de la prueba de funcionamiento de la imagen (HTTP/2 y `www-data`): no ejecutables con el `curl` y el `ps` de Git Bash en Windows.
- **Mezcla de muestreo** con Traefik: si nginx y Traefik muestrean de forma distinta, la traza puede llegar incompleta a Jaeger. No se ha medido.

## 8. Despliegue en el servidor

1. Cargar la imagen `nginx-clang:1.31.9-r3` (ver [06](vps/06-imagen-nginx-clang.md), sección 8) y comprobar `nginx -V`.
2. En `nginx.conf`, **antes** del bloque `http`: `load_module modules/ngx_otel_module.so;`.
3. Dentro del bloque `http`: `include /etc/nginx/snippets/otel.conf;`. Los vhosts no cambian: heredan la traza.
4. Levantar el colector con el puerto `127.0.0.1:4317` publicado (`deploy/compose/observability.yml`, `OTLP_GRPC_PORT`); el nginx del host exporta a esa dirección.
5. Validar con `nginx -t` y desplegar con el procedimiento de [16](vps/16-mantenimiento-y-versionado-de-la-imagen.md). Si el colector se cae, nginx sigue sirviendo: las trazas se descartan.

La revisión de la imagen y su procedimiento de despliegue están en [06](vps/06-imagen-nginx-clang.md) (sección 12) y [16](vps/16-mantenimiento-y-versionado-de-la-imagen.md) (sección 9).
