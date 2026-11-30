# Despliegue y operación

Guía operativa del despliegue continuo de Corelog en el VPS. No contiene secretos: los valores sensibles viven en los *secrets* del entorno `production` de GitHub y en `/opt/corelog/.env` dentro del servidor.

## Requisitos previos

- Un servidor Linux con Docker Engine y el plugin Docker Compose v2, y nginx en el host como única entrada pública.
- Un dominio para el frontend y otro para la API (o el mismo, ver más abajo) con certificado TLS vigente.
- Acceso a GHCR (`ghcr.io/utp-devs/corelog-api` y `corelog-ui`) desde el servidor.
- Un servidor SMTP para correo saliente (recuperación de contraseña, verificación, resumen y alertas).
- El archivo `/opt/corelog/.env` con los valores de la sección *Variables de entorno de la API*. Las obligatorias hacen que `docker compose` se niegue a arrancar si faltan: `DB_USER`, `DB_PASSWORD`, `DB_NAME`, `JWT_SECRET`, `TWO_FACTOR_ENCRYPTION_KEY`, `APP_ENCRYPTION_KEY`, `APP_PUBLIC_URL` y `CORS_ALLOWED_ORIGINS` (o la variable anterior `CORS_ALLOWED_ORIGIN`).

Plantilla mínima de `/opt/corelog/.env` (valores de ejemplo, nunca los publiques):

```dotenv
DB_USER=corelog
DB_PASSWORD=<contraseña larga y única>
DB_NAME=corelog
JWT_SECRET=<salida de: openssl rand -base64 48>
TWO_FACTOR_ENCRYPTION_KEY=<salida de: openssl rand -base64 32>
APP_ENCRYPTION_KEY=<salida de: openssl rand -base64 32>
APP_PUBLIC_URL=https://corelog.example.com
PUBLIC_URL=https://corelog.example.com
CORS_ALLOWED_ORIGINS=https://corelog.example.com
TRUSTED_PROXIES=172.16.0.0/12
SMTP_HOST=smtp.example.com
SMTP_USER=<usuario>
SMTP_PASSWORD=<contraseña>
SMTP_FROM=CoreLog <no-reply@example.com>
```

## Arquitectura

```
Internet ─► nginx (host, TLS wildcard) ─┬─► frontend  127.0.0.1:18081  (contenedor ui)
                                        └─► API       127.0.0.1:18080  (contenedor api) ─► PostgreSQL (red interna)
```

- Frontend: `https://corelog.utpdevs.dev` · API: `https://api.corelog.utpdevs.dev`.
- `api` y `ui` solo escuchan en `127.0.0.1`; nginx es la única entrada pública. PostgreSQL no publica puertos.
- Las imágenes se publican en GHCR: `ghcr.io/utp-devs/corelog-api` y `ghcr.io/utp-devs/corelog-ui`.

## Flujo de despliegue

Workflow: `.github/workflows/deploy.yml`. En cada push a `main` construye y publica las imágenes, pero **solo despliega en el servidor** si se ejecuta manualmente (*workflow_dispatch*) o si la variable del repositorio `AUTO_DEPLOY` vale `true`. Mientras no esté definida, fusionar a `main` no toca el VPS: así se puede verificar antes la actualización de la base de datos.

1. `build-and-push`: construye ambas imágenes y las publica con el SHA del commit y `latest`.
2. `deploy` (entorno `production`): abre SSH con la huella del servidor fijada, copia `deploy/docker-compose.prod.yml` y las migraciones a `/opt/corelog`, ejecuta `docker compose pull && up -d` y verifica que la API responda desde el propio servidor.
3. Antes de actualizar, el flujo hace un volcado de PostgreSQL en `/opt/corelog/backups/pre-deploy-<fecha>.sql.gz` (se conservan los 5 últimos; se omite en el primer despliegue).
4. El servicio `migrate` aplica las migraciones pendientes antes de arrancar la API. `migrate up` es idempotente: sin migraciones nuevas no hace nada.
5. La verificación final llama a `GET /health` de la API desde el propio servidor y exige `200`. La API y la base de datos tienen *healthcheck* en el compose; la imagen del frontend trae el suyo (`/healthz`). La API expone `/health` (vivacidad) y `/ready` (disponibilidad: responde 503 si la base de datos no contesta, para que un balanceador deje de enviarle tráfico).

### Configuración necesaria en GitHub

| Tipo | Nombre | Uso |
|---|---|---|
| Secret (entorno `production`) | `VPS_HOST`, `VPS_USER` | Destino SSH |
| Secret (entorno `production`) | `VPS_SSH_KEY` | Llave privada de despliegue |
| Secret (entorno `production`) | `VPS_KNOWN_HOSTS` | Huella del servidor (evita MITM) |
| Secret / variable de entorno de la API | `TWO_FACTOR_ENCRYPTION_KEY` | Clave de 32 bytes en base64 que cifra los secretos de la verificación en dos pasos (obligatoria en producción) |
| Variable | `WEB_BUILD_CONFIGURATION` | Configuración de entorno de Angular del build (opcional, por defecto `production`) |

Recomendado: activar *required reviewers* en el entorno `production` para que un merge no despliegue sin aprobación.

## Actualizar desde la versión anterior a la plataforma de gestión

La versión anterior era una aplicación de un solo espacio. Las migraciones nuevas crean la organización predeterminada y asignan a ella a las personas, equipos, proyectos e incidencias existentes, y añaden roles, catálogos, flujos, notificaciones, automatización, tokens, webhooks, importación, índices y borrado lógico. Algunas reescriben datos, por lo que el orden importa.

1. **Respaldar primero.** Aunque el flujo automático hace un volcado, haz uno manual y guárdalo fuera del servidor:
   ```bash
   cd /opt/corelog
   docker compose exec -T db sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB"' | gzip > corelog-antes-de-actualizar-$(date +%F).sql.gz
   ```
   Respalda también el volumen de adjuntos (`corelog_attachments`).
2. **Completar `/opt/corelog/.env`** con las variables obligatorias nuevas (`JWT_SECRET`, `TWO_FACTOR_ENCRYPTION_KEY`, `APP_ENCRYPTION_KEY`, `APP_PUBLIC_URL`, `CORS_ALLOWED_ORIGINS`). Guarda las dos claves de cifrado en un gestor de secretos.
3. **Desplegar** (*workflow_dispatch*, o push a `main` con `AUTO_DEPLOY=true`). Orden de operaciones: volcado previo, `docker compose pull`, `up -d`; el servicio `migrate` aplica las migraciones en orden y la API arranca solo si terminaron bien. Si una migración falla la API no arranca: revisa `docker compose logs migrate`.
4. **Verificar:** `curl -s http://127.0.0.1:18080/health` devuelve `{"status":"ok"}`; inicia sesión con la cuenta administradora, confirma que existe la organización predeterminada con sus proyectos y que las personas conservan sus roles.
5. **Revisar el registro de la API** (`docker compose logs api`) en busca de avisos de configuración.

**Reversión.** Existen migraciones `down`, pero deshacer la organización predeterminada pierde la relación entre los datos y su organización. La vía segura es restaurar el volcado previo: detener `api` y `ui`, restaurar la base (ver *Backups y restauración*) y volver a la imagen anterior con `IMAGE_TAG`. Hazlo cuanto antes: lo escrito con la versión nueva después del volcado se perdería.

## Rollback

Cada despliegue deja la imagen etiquetada con su SHA. Para volver a una versión anterior, en el servidor:

```bash
cd /opt/corelog
IMAGE_TAG=<sha-anterior> docker compose pull
IMAGE_TAG=<sha-anterior> docker compose up -d
```

Las migraciones no se revierten solas: si la versión anterior no es compatible con el esquema actual, restaurar el volcado previo (preferido) o ejecutar la migración `down` correspondiente antes de arrancar la imagen anterior.

## Agregar un subdominio

El DNS (`*.utpdevs.dev` y `*.corelog.utpdevs.dev`) y el certificado wildcard ya existen, así que solo falta un `server` en nginx que use ese certificado:

```nginx
server {
    listen 443 ssl;
    http2 on;
    server_name nuevo.utpdevs.dev;
    ssl_certificate     /etc/letsencrypt/live/utpdevs.dev/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/utpdevs.dev/privkey.pem;
    location / { proxy_pass http://127.0.0.1:<puerto>; }
}
```

Validar y recargar: `docker compose exec nginx nginx -t && docker compose exec nginx nginx -s reload`.

Un subdominio de tercer nivel distinto (por ejemplo `x.otro.utpdevs.dev`) requiere ampliar el certificado con `*.otro.utpdevs.dev`.

Los puertos de los contenedores deben publicarse siempre en `127.0.0.1`: Docker ignora las reglas de `ufw` para puertos publicados en `0.0.0.0`.

## Backups y restauración

Un cron diario respalda la configuración del servidor y un volcado de PostgreSQL (retención de 14 días). La migración de PostgreSQL 17 a 18 y su rollback se describen en [docs/postgres-18.md](postgres-18.md). Para restaurar la base de datos:

```bash
zcat corelog-db-<fecha>.sql.gz | docker exec -i corelog-db-1 sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB"'
```

Probar la restauración periódicamente en un entorno aparte.

Además de la base de datos, respalda los volúmenes de archivos: `corelog_attachments` (adjuntos), `corelog_avatars` (fotos de perfil), `corelog_logos` (logotipos de organización) y `corelog_imports` (CSV de importación). Ejemplo para un volumen:

```bash
docker run --rm -v corelog_corelog_attachments:/data:ro -v "$PWD":/backup alpine tar czf /backup/attachments-$(date +%F).tgz -C /data .
```

(El nombre real del volumen lleva el prefijo del proyecto de Compose: confírmalo con `docker volume ls`.)

## Proxy inverso y notificaciones en tiempo real

La plantilla nginx de la imagen web ya incluye un bloque propio para este flujo (sin búfer, sin compresión y con lectura de una hora). El fragmento siguiente es para un proxy inverso adicional delante de la imagen.

El flujo `GET /api/v1/notifications/stream` es una conexión SSE que queda abierta durante horas. Si un proxy la almacena en búfer o la corta por inactividad, las notificaciones llegan con retraso o la interfaz reconecta sin parar. La API responde con `X-Accel-Buffering: no`, envía un comentario de latido cada 20 s y exime esa ruta del plazo de 30 s de las peticiones normales, pero conviene configurar explícitamente cada nginx por el que pasa. En el nginx del host:

```nginx
location /api/v1/notifications/stream {
    proxy_pass http://127.0.0.1:18080;
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
    proxy_cache off;
    proxy_read_timeout 1h;
}
```

Si el dominio de la API es distinto del del frontend, esta regla va en el `server` de la API. Si el navegador usa el frontend como puerta de entrada (`/api/` hacia el contenedor `ui`), el nginx de la imagen del frontend también intermedia la conexión: su bloque `location /api/` usa `proxy_read_timeout 60s` y no desactiva el búfer de forma explícita. Con el latido de 20 s y la cabecera `X-Accel-Buffering` funciona, pero se recomienda añadir allí un bloque equivalente al anterior para el flujo.

## TLS

- Termina TLS en el nginx del host con certificado vigente y renovación automática; la API y el contenedor `ui` solo escuchan en `127.0.0.1`.
- Activa `HSTS_ENABLED=true` (es el valor por defecto del compose de producción) solo cuando todo el tráfico va por HTTPS.
- Usa `https://` en `APP_PUBLIC_URL`, `PUBLIC_URL` y `CORS_ALLOWED_ORIGINS`.
- `DB_SSLMODE` puede quedarse en `disable` mientras la base viva en la red interna del compose; el servicio `migrate` también se conecta sin TLS por esa red.
- `TRUSTED_PROXIES` debe incluir el rango de la red de Docker por la que llegan las peticiones (por ejemplo `172.16.0.0/12`), no solo `127.0.0.1`: nginx del host llega al contenedor desde la puerta de enlace del *bridge*.

## Registros y datos sensibles

La API escribe registros estructurados (JSON fuera de `development`) con el identificador de cada petición. No registra contraseñas, tokens ni secretos de webhooks, y el cuerpo de los correos solo se muestra en `development`. Aun así: no envíes registros a terceros sin revisarlos, rota los de Docker (`max-size`/`max-file` en el demonio o `logrotate`) y limita su acceso, porque contienen correos y direcciones IP. Nunca pegues el contenido de `/opt/corelog/.env` en incidencias o chats.


## Rotación de la llave de despliegue

1. Generar un par nuevo: `ssh-keygen -t ed25519 -f deploy_key -N ""`.
2. Reemplazar la línea correspondiente en `authorized_keys` del usuario de despliegue.
3. Actualizar el secret `VPS_SSH_KEY` y borrar la llave privada local.

## Roles del proceso (ROLE y RUNTIMES)

El mismo binario (y la misma imagen) puede ejecutar todo o solo una parte. Cada tarea de fondo es un *runtime* con nombre. Los runtimes **asíncronos** reaccionan a eventos o tareas y nunca atienden peticiones de negocio (solo exponen la escucha de salud); el runtime `http` es el síncrono. Por defecto `ROLE=all`: un solo proceso ejecuta todos los runtimes, igual que siempre.

- `ROLE=all` (defecto): todos los runtimes. `ROLE=http`: solo `http`. `ROLE=worker`: todos los asíncronos.
- `RUNTIMES=nombre1,nombre2`: lista exacta de runtimes (tiene prioridad sobre `ROLE`). Un nombre desconocido, una lista vacía o un `ROLE` inválido detienen el arranque con un error claro.
- El binario `cmd/worker` nunca sirve la API: arranca todos los asíncronos o los de `RUNTIMES`, y rechaza `http`.

| Runtime | Tipo | Qué hace | `all` | `http` | `worker` |
|---|---|---|---|---|---|
| `http` | síncrono | API `/api/v1/...`, flujo SSE de notificaciones y su escucha `LISTEN` | sí | sí | no |
| `notifications-dispatch` | asíncrono | Menciones y esquemas de notificación (bandeja de eventos) | sí | no | sí |
| `audit` | asíncrono | Consumidor de auditoría | sí | no | sí |
| `webhooks` | asíncrono | Captura de eventos y motor de entrega de webhooks | sí | no | sí |
| `automation` | asíncrono | Motor de reglas y reglas programadas | sí | no | sí |
| `imports` | asíncrono | Ejecución de las importaciones CSV | sí | no | sí |
| `scheduler` | asíncrono | Planificador con líder único: bandeja de correo, resúmenes, suscripciones, depuraciones y retención | sí | no | sí |

Los procesos sin `http` abren solo una escucha de salud en `WORKER_HTTP_ADDR` (defecto `:8081`) con `/health` y `/ready` (más adelante `/metrics`). El correo saliente, los resúmenes y la retención son tareas del `scheduler`: comparten un único líder, por eso no hay un runtime de correo independiente.

Notas de operación:

- Las notificaciones creadas fuera del proceso `http` llegan igualmente a los navegadores: al guardarlas se emite un `NOTIFY` de PostgreSQL y el proceso `http` lo recibe por su conexión `LISTEN` y lo reenvía a sus flujos abiertos. Todos los procesos deben apuntar a la misma base de datos.
- Se pueden ejecutar varias instancias del mismo runtime (o un worker junto a un proceso `all`) sin duplicar trabajo: cada consumidor de eventos toma un candado asesor de PostgreSQL, las entregas de webhooks, las importaciones y la bandeja de correo reservan filas con `FOR UPDATE SKIP LOCKED`, el planificador elige un líder y las reglas programadas de automatización se serializan con otro candado.
- `ATTACHMENTS_DIR` e `IMPORTS_DIR` deben ser el mismo volumen en `http` y en los procesos con `imports`: el CSV se sube en la API y lo lee el runtime de importaciones.
- El apagado ordenado es igual en todos: se deja de aceptar peticiones, se cancelan los runtimes, se espera hasta `SERVER_SHUTDOWN_TIMEOUT` y la conexión a la base se cierra al final. El `/ready` de un proceso sin `http` responde 503 mientras se apaga.
- Ejemplo con la misma imagen: contenedor de la API con `ROLE=http`; otro con `ROLE=worker` (o `RUNTIMES=webhooks`, `RUNTIMES=imports`, etc., uno por servicio) y el mismo entorno. Comprobación de salud: `wget -q -O /dev/null http://localhost:8081/ready`.
- En local: `CORELOG_API_ROLE=http CORELOG_IMPORTS_DIR=/var/lib/corelog/imports docker compose -f docker-compose.local.yaml --profile split up -d` levanta la API sin tareas de fondo y el servicio `worker`. Sin el perfil `split` nada cambia.
- Sin `ROLE` ni `RUNTIMES` en este compose el proceso sigue siendo `all`. Producción fija sus runtimes por la capa `monolith-runtimes.yml` del repositorio `corelog-deploy` (ver [Monolito como respaldo HTTP en producción](#monolito-como-respaldo-http-en-producción)).

## Traspaso de tareas a otro servicio

Cuando una tarea de fondo pasa a un servicio nuevo, el monolito debe dejar de ejecutarla sin apagar las demás. Dos variables lo permiten, ambas vacías por defecto (si están vacías, nada cambia):

| Variable | Qué desactiva | Formato |
|---|---|---|
| `SCHEDULER_DISABLED_JOBS` | Una o varias tareas del planificador (tabla de abajo) | Nombres separados por comas: `email-outbox,filter-subscriptions` |
| `RETENTION_DISABLED_RULES` | Una o varias reglas dentro de una tarea de varias reglas | Nombres separados por comas: `sessions,audit` |

Reglas de comportamiento:

- Los nombres no distinguen mayúsculas ni espacios alrededor de la coma.
- Una tarea desactivada no se registra ni se ejecuta. Al arrancar se escribe una línea en el log por cada una (`job disabled by SCHEDULER_DISABLED_JOBS`). Una regla desactivada no se ejecuta ni cuenta en el resultado de su tarea.
- Un nombre que no corresponde a ninguna tarea o regla produce un aviso en el log al arrancar, para detectar erratas. No detiene el proceso.
- `GET /admin/jobs` lee toda la tabla `scheduler_jobs`, sin filtrar por `last_seen_at`. Una tarea desactivada que se registró antes sigue apareciendo, con su `last_seen_at` congelado en el último arranque en que estaba activa y con la fecha de su última ejecución. Una tarea desactivada desde el primer arranque nunca aparece en el listado.
- Los candados de PostgreSQL de la depuración no cambian: `0x636c726574_01` (eliminados), `_02` (housekeeping) y `_03` (archivos huérfanos). Otro servicio puede reutilizar `_02`.
- Las reglas `password_reset_tokens` y `email_verification_tokens` aparecen en dos tareas (`retention-housekeeping` y `security-cleanup`). Su nombre desactiva la limpieza en las dos, porque es el mismo dato.

### Tareas del planificador

| Tarea | Horario | Reglas (`RETENTION_DISABLED_RULES`) | Desactivar con |
|---|---|---|---|
| `email-outbox` | cada 10 s | - | `SCHEDULER_DISABLED_JOBS` |
| `email-digest` | `EMAIL_DIGEST_SCHEDULE` (defecto diario 08:00 UTC) | - | `SCHEDULER_DISABLED_JOBS` |
| `filter-subscriptions` | cada 1 min | - | `SCHEDULER_DISABLED_JOBS` |
| `notification-cleanup` | diario 03:30 UTC | `notification_deliveries` (entregas de correo de más de 30 días), `scheduler_runs` (historial de tareas de más de 14 días) | `SCHEDULER_DISABLED_JOBS` o la regla |
| `soft-delete-purge` | diario 04:00 UTC (requiere `PURGE_ENABLED=true`) | `soft_deleted_issues`, `soft_deleted_projects` | `SCHEDULER_DISABLED_JOBS` o la regla |
| `retention-soft-deleted` | diario 04:15 UTC (requiere `PURGE_ENABLED=true`) | `soft_deleted_attachments` (filas y archivos), y `soft_deleted_<tabla>` para `issue_links`, `automation_rules`, `webhooks`, `api_tokens`, `saved_filters`, `filters`, `dashboards`, `custom_fields`, `labels`, `components`, `versions`, `sprints`, `boards`, `teams`, `issue_types`, `priorities`, `resolutions`, `notes` y `organizations` | `SCHEDULER_DISABLED_JOBS` o la regla |
| `retention-housekeeping` | diario 04:30 UTC (requiere `PURGE_ENABLED=true`) | `login_fingerprints`, `password_reset_tokens`, `email_verification_tokens`, `sessions` (sesiones expiradas o revocadas), `invitations` (invitaciones revocadas o caducadas sin aceptar), `read_notifications` | `SCHEDULER_DISABLED_JOBS` o la regla |
| `retention-orphan-files` | diario 04:45 UTC (requiere `PURGE_ENABLED=true`) | `orphan_files` | `SCHEDULER_DISABLED_JOBS` o la regla |
| `audit-retention` | cada 24 h | `audit` | `SCHEDULER_DISABLED_JOBS` o la regla |
| `security-cleanup` | cada 1 h | `auth_lockouts`, `password_reset_tokens`, `email_verification_tokens` | `SCHEDULER_DISABLED_JOBS` o la regla |

Las tareas `soft-delete-purge` y `retention-*` solo existen con `PURGE_ENABLED=true`; con `false` no hay nada que desactivar.

### Runtimes que dejan de ejecutarse con `RUNTIMES`

Los runtimes de eventos se apagan quitándolos de `RUNTIMES`. Sirve con `ROLE=all` (el defecto): la lista debe contener el resto de runtimes. Por ejemplo, para dejar solo el planificador y la API:

```
RUNTIMES=http,scheduler
```

| Runtime a retirar | Qué deja de correr |
|---|---|
| `notifications-dispatch` | menciones y esquemas de notificación |
| `audit` | consumidor de auditoría (la retención de auditoría es la regla `audit` del planificador) |
| `webhooks` | captura de eventos y entrega de webhooks |
| `automation` | motor de reglas y reglas programadas |
| `imports` | importaciones CSV |

Ojo: la entrega de webhooks, las reglas programadas de automatización y las importaciones viven dentro de su runtime, no en el planificador. `SCHEDULER_DISABLED_JOBS` no las desactiva; solo `RUNTIMES` lo hace.

### Receta de traspaso

1. Comprueba en el servicio nuevo que su tarea está preparada (mismo horario y, si hay, modo de prueba).
2. En el monolito añade el nombre a `SCHEDULER_DISABLED_JOBS` o a `RETENTION_DISABLED_RULES`, o quita el runtime de `RUNTIMES`, y reinicia el proceso (`docker compose up -d` en el despliegue de producción, que ya pasa estas variables a la API).
3. Confirma en el log del monolito la línea `job disabled by SCHEDULER_DISABLED_JOBS` (o el aviso de regla) y que no aparece una ejecución nueva de esa tarea en `scheduler_runs` en su siguiente horario.
4. Habilita la tarea en el servicio nuevo y verifica su primera ejecución en su propio registro.
5. Para volver atrás, quita el nombre de la variable (o devuelve el runtime a `RUNTIMES`) y reinicia. Las filas antiguas de `scheduler_runs` no se tocan.

Si la tarea es diaria, desactiva aquí y habilita allí en el mismo día para que no quede un horario sin ejecutar. Las tareas de limpieza son idempotentes, así que un solapamiento breve es seguro.

## Monolito como respaldo HTTP en producción

En producción el monolito ejecuta solo el runtime `http`: `MONOLITH_RUNTIMES=http` en el entorno del servidor. La capa `monolith-runtimes.yml` pasa ese valor a `RUNTIMES` del proceso. Las rutas, los procesadores de eventos y las tareas programadas viven en servicios independientes, y el monolito queda como respaldo HTTP: sigue atendiendo las rutas que todavía no tienen servicio y es la ruta de respaldo de las demás.

Las capas de cada pieza están en el repositorio `corelog-deploy`, carpeta `compose/`:

- `service-<nombre>.yml` y `route-service-<nombre>.yml`: el servicio y el enrutamiento de sus rutas (con Traefik, el monolito queda como ruta de respaldo). Servicios con rutas: auth, note, favorite, legal, audit, job, team, api-token, roadmap, calendar, notification, search, dashboard, report, organization, webhook, automation-rule, version, workflow, worklog, sprint, board, project, import-export e issue.
- `event-<nombre>.yml`: procesadores de eventos y tareas programadas. Procesadores: job, auth, notification, organization, webhook, audit, automation, import-export, search y retention. Se activan añadiendo su capa a `COMPOSE_FILE`; algunos necesitan además su variable de activación.
- `monolith-runtimes.yml`: limita los runtimes del monolito a los que indica `MONOLITH_RUNTIMES`. Para volver a ejecutar un runtime en el monolito, se restaura su valor en `MONOLITH_RUNTIMES` y se recrea el contenedor `api`.

Para comprobar el estado después de un cambio de capa: el proceso `api` debe registrar el runtime `http` al arrancar y `/ready` debe responder 200 a través de Traefik.

## Variables de entorno de la API

La API lee su configuración del entorno (y de un archivo `.env` si existe). `.env.example` contiene la lista completa con valores de desarrollo. Las tablas resumen cada variable, su valor por defecto, para qué sirve y qué valor usar en producción.

### Servidor y base de datos

| Variable | Por defecto | Para qué sirve | Producción |
|---|---|---|---|
| `APP_ENV` | `development` | Modo de ejecución. Con `production` se ignoran `RATE_LIMIT_DISABLED` y `WEBHOOK_ALLOW_PRIVATE`, y se exige `TWO_FACTOR_ENCRYPTION_KEY` | `production` |
| `SERVER_PORT` | `8080` | Puerto de la API | `8080` (publicado solo en `127.0.0.1`) |
| `SERVER_READ_HEADER_TIMEOUT` | `5s` | Tiempo que tiene el cliente para enviar las cabeceras (defensa contra conexiones lentas) | Mantener |
| `SERVER_READ_TIMEOUT`, `SERVER_WRITE_TIMEOUT`, `SERVER_SHUTDOWN_TIMEOUT` | `10s`, `10s`, `15s` | Plazos del servidor HTTP y del apagado ordenado. El flujo de notificaciones fija su propio plazo de escritura | Subir `SERVER_WRITE_TIMEOUT` solo si hay exportaciones lentas |
| `SERVER_IDLE_TIMEOUT` | `120s` | Cierra las conexiones *keep-alive* sin uso | Mantener |
| `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD`, `DB_NAME` | `localhost`, `5432`, `corelog`, `corelog`, `corelog` | Conexión a PostgreSQL | Usuario y contraseña propios, nunca los de desarrollo |
| `DB_SSLMODE` | `disable` | Modo TLS de la conexión | `require` o superior si la base no está en la red interna del compose |
| `DB_MAX_OPEN_CONNS`, `DB_MAX_IDLE_CONNS`, `DB_CONN_MAX_LIFETIME` | `25`, `25`, `5m` | Pool de conexiones | Ajustar al `max_connections` de PostgreSQL |
| `CORS_ALLOWED_ORIGINS` | vacío | Orígenes permitidos por CORS, separados por comas. Tiene prioridad sobre `CORS_ALLOWED_ORIGIN` | Solo el dominio del frontend, con `https://` |
| `CORS_ALLOWED_ORIGIN` | `http://localhost:5173` | Variable anterior (un solo origen); se usa si no hay `CORS_ALLOWED_ORIGINS` | Preferir `CORS_ALLOWED_ORIGINS` |
| `ROLE` | `all` | Qué ejecuta el proceso: `all`, `http` o `worker` (ver «Roles del proceso») | `all` hasta separar los procesos |
| `RUNTIMES` | vacío | Lista de runtimes separados por comas; tiene prioridad sobre `ROLE` | vacío |
| `WORKER_HTTP_ADDR` | `:8081` | Escucha de salud (`/health`, `/ready`) de los procesos sin `http` | `:8081`, sin publicar |
| `JOBS_ENABLED` | `true` | Activa las tareas en segundo plano (envío de correo, resumen, suscripciones, depuración). Con `false` no corre ninguna | `true` |
| `TELEMETRY_ENABLED` | `false` | Activa las trazas de OpenTelemetry (solo trazas por defecto) | `true` con la capa de observabilidad |
| `TELEMETRY_METRICS_ENABLED` | `false` | Exporta también métricas por OpenTelemetry (no se capturan: se miran con Docker) | normalmente `false` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | vacío | Destino OTLP/HTTP (el colector) | `http://otel-collector:4318` |
| `OTEL_SERVICE_NAME` | `corelog-core` | Nombre del servicio en las trazas | |
| `OTEL_TRACES_SAMPLER_ARG` | `0.1` | Fracción de trazas que se guardan (0 a 1) | `1` mientras el tráfico sea bajo |
| `ATTACHMENTS_DIR` | `data/attachments` | Carpeta de los archivos adjuntos | Volumen persistente incluido en el respaldo |
| `IMPORTS_DIR` | `data/imports` | Carpeta de los CSV subidos para importar | Volumen persistente |
| `AVATARS_DIR` | `data/avatars` | Carpeta de las fotos de perfil | Volumen persistente |
| `LOGOS_DIR` | `data/logos` | Carpeta de los logotipos de organización | Volumen persistente |

### Autenticación y cifrado

| Variable | Por defecto | Para qué sirve | Producción |
|---|---|---|---|
| `JWT_SECRET` | `change-me-in-production` | Firma de los tokens de sesión y de los enlaces de invitación | Cadena aleatoria larga (32 bytes o más); el valor por defecto no es aceptable |
| `JWT_EXPIRATION` | `24h` | Vigencia de la sesión | `8h` a `24h` |
| `JWT_JWKS_URL` | vacío | JWKS del servicio de autenticación para verificar tokens de acceso ES256 (caché, recarga por `kid` desconocido, hasta 1 hora de tolerancia si el JWKS no responde) | URL `https`, o `http` solo si el host está en `JWT_JWKS_HTTP_ALLOWED_HOSTS`; excluyente con `JWT_PUBLIC_KEYS_PEM` |
| `JWT_JWKS_HTTP_ALLOWED_HOSTS` | vacío | Nombres de host (separados por comas) a los que se permite `http` en `JWT_JWKS_URL`, pensado para la red interna de contenedores, por ejemplo `corelog-service-auth`. Coincidencia exacta, sin distinguir mayúsculas, sin comodines, sin rangos de IP ni puertos. Sin valor, rige la regla de siempre (`https` o loopback). Requiere `JWT_JWKS_URL` y se registra una vez al arrancar | Dejarla vacía si el JWKS se sirve por `https`; no incluir hosts públicos |
| `JWT_PUBLIC_KEYS_PEM` | vacío | Claves públicas P-256 en PEM para verificar tokens ES256 sin JWKS (pruebas o arranque) | Excluyente con `JWT_JWKS_URL` |
| `TWO_FACTOR_ENCRYPTION_KEY` | vacío | Clave AES de 32 bytes en base64 que cifra los secretos de la verificación en dos pasos. Fuera de `development` la API no arranca sin ella | `openssl rand -base64 32`; no rotarla sin un plan, porque invalida los secretos guardados |
| `APP_ENCRYPTION_KEY` | vacío | Clave AES de 32 bytes en base64 que cifra los secretos de firma de los webhooks. Sin ella se deriva de `JWT_SECRET` y se registra un aviso | Definirla y distinta de `JWT_SECRET`, para que cambiar `JWT_SECRET` no invalide los webhooks |
| `LEGAL_ENFORCEMENT` | `warn` | `warn` solo informa de los consentimientos pendientes; `block` responde 403 `legal.consent_pending` hasta que la persona acepte | `block` si hay obligación legal de consentimiento |
| `REQUIRE_EMAIL_VERIFICATION` | `false` | Exige verificar el correo antes de iniciar sesión | `true` si el SMTP está configurado y probado |

### Protección contra abuso

| Variable | Por defecto | Para qué sirve | Producción |
|---|---|---|---|
| `RATE_LIMIT_DISABLED` | `false` | Apaga límites de frecuencia y bloqueo de cuentas (solo pruebas locales; se ignora en producción) | Sin definir |
| `RATE_LIMIT_LOGIN_PER_MIN` | `10` | Intentos de inicio de sesión por minuto y dirección | `10` o menos |
| `RATE_LIMIT_REGISTER_PER_HOUR` | `20` | Registros por hora y dirección | `5` a `20` |
| `RATE_LIMIT_FORGOT_PER_HOUR` | `5` | Solicitudes de recuperación de contraseña por hora | `5` |
| `RATE_LIMIT_PHONE_PER_HOUR` | `10` | Solicitudes de código de verificación de teléfono por hora | `10` |
| `API_TOKEN_RATE_LIMIT_PER_MIN` | `600` | Peticiones por minuto de cada token de API | Según la carga esperada de las integraciones |
| `LOCKOUT_THRESHOLD` | `5` | Intentos fallidos de una cuenta que activan el bloqueo | `5` |
| `LOCKOUT_DURATION` | `15m` | Duración del primer bloqueo; se duplica en cada bloqueo consecutivo hasta 24 horas | `15m` |
| `TRUSTED_PROXIES` | vacío | Direcciones o CIDR cuyo `X-Forwarded-For` se acepta | La dirección del nginx (por ejemplo `127.0.0.1`). Vacío hace que todas las peticiones parezcan venir del proxy y que los límites se apliquen a todas juntas |
| `HSTS_ENABLED` | `false` | Envía `Strict-Transport-Security` | `true` cuando todo el tráfico va por TLS |
| `MAX_JSON_BODY_BYTES` | `1048576` | Tamaño máximo de un cuerpo JSON (1 MiB) | Mantener salvo necesidad real |
| `WEBHOOK_ALLOW_PRIVATE` | `false` | Permite webhooks hacia direcciones privadas o locales (pruebas); se ignora en producción | Sin definir |

### Correo, enlaces y retención

| Variable | Por defecto | Para qué sirve | Producción |
|---|---|---|---|
| `SMTP_HOST` | vacío | Servidor SMTP. Sin valor, los correos solo se escriben en el log (el cuerpo solo se muestra en `development`) | Obligatorio |
| `SMTP_PORT` | `587` | Puerto SMTP | `587` o el de tu proveedor |
| `SMTP_USER`, `SMTP_PASSWORD` | vacío | Credenciales SMTP. La contraseña nunca se registra | Secretos del entorno, no del repositorio |
| `SMTP_FROM` | `CoreLog <no-reply@localhost>` | Remitente | Una dirección del dominio con SPF y DKIM configurados |
| `APP_PUBLIC_URL` | `http://localhost:5173` | Dirección pública del frontend para los enlaces de los correos (recuperación, verificación, resumen) | `https://` y el dominio real |
| `PUBLIC_URL` | vacío | Dirección pública base de los enlaces de invitación y de la suscripción ICS del calendario. Sin ella se usa el origen de la petición | El mismo dominio público |
| `EMAIL_DIGEST_SCHEDULE` | `daily at 08:00 UTC` | Cuándo se envía el resumen por correo. Acepta `daily at 08:00 America/Bogota`, `every 10m` o `cron 0 8 * * *` | La hora local de la mayoría de tus usuarios |
| `AUDIT_RETENTION_DAYS` | `365` | Días que se conserva la auditoría | Según la política de cumplimiento |
| `PURGE_ENABLED` | `false` | Activa la depuración diaria (04:00 UTC) de incidencias y proyectos eliminados hace más de 30 días | `true` tras probar con `PURGE_DRY_RUN=true` |
| `PURGE_DRY_RUN` | `true` | Con `true` la depuración solo registra lo que borraría; con `false` borra de verdad | `false` solo cuando el registro de prueba sea el esperado |
| `PURGE_RETENTION_DAYS` | `30` | Días que se conserva un elemento eliminado antes de depurarse (retención en desarrollo; revisa el valor vigente en `.env.example`) | `30` o la política de la organización |
| `PURGE_NOTIFICATION_RETENTION_DAYS` | `180` | Días que se conservan las notificaciones antiguas | Según la política de privacidad |
| `PURGE_FINGERPRINT_RETENTION_DAYS` | `90` | Días que se conservan las huellas de dispositivos de las sesiones | Según la política de privacidad |
| `PURGE_DELETE_ORPHANS` | `false` | Borra archivos huérfanos de las carpetas de adjuntos | `false` hasta probar en modo de prueba |
| `SCHEDULER_DISABLED_JOBS` | vacío | Tareas del planificador que no se registran en este proceso (traspaso a otro servicio, ver arriba) | vacío |
| `RETENTION_DISABLED_RULES` | vacío | Reglas de depuración y limpieza que se omiten, sin afectar a las demás (ver arriba) | vacío |

### Herramienta de datos de ejemplo

`cmd/seed` lee `SEED_PASSWORD` (obligatoria, sin valor por defecto, no se imprime) y `SEED_ALLOW_DATA_LOSS`. Con `SEED_ALLOW_DATA_LOSS=yes`, `--force-reset` también vacía una base que contiene cuentas que no son de la semilla. Nunca definas esta variable ni ejecutes la semilla contra una base de producción.

El `deploy/docker-compose.prod.yml` pasa a la API todas las variables de las tablas anteriores (excepto `RATE_LIMIT_DISABLED` y `WEBHOOK_ALLOW_PRIVATE`, que no deben existir en producción) y monta volúmenes persistentes para adjuntos, avatares, logotipos e importaciones. Las obligatorias usan `${VAR:?mensaje}`; el resto tiene un valor por defecto seguro. Los valores se leen de `/opt/corelog/.env`.

## Lista de endurecimiento para producción

Marca cada punto antes de abrir el servicio a usuarios reales.

- [ ] **TLS:** todo el tráfico público va por HTTPS (nginx con certificado vigente) y `HSTS_ENABLED=true`. `DB_SSLMODE` acorde a la red de la base.
- [ ] **Secretos:** `JWT_SECRET`, `TWO_FACTOR_ENCRYPTION_KEY` y `APP_ENCRYPTION_KEY` son aleatorios, distintos entre sí y guardados en los secretos del entorno, no en git. Hay una copia en un gestor de secretos: sin ellas no se pueden descifrar los secretos de 2FA ni de webhooks.
- [ ] **Contraseñas:** `DB_PASSWORD` propia; la semilla (`cmd/seed`) nunca se ha ejecutado en esta base.
- [ ] **Proxies:** `TRUSTED_PROXIES` contiene solo al nginx; la API y la base no están publicadas fuera de `127.0.0.1` o de la red interna.
- [ ] **CORS:** `CORS_ALLOWED_ORIGINS` lista solo el dominio del frontend.
- [ ] **Límites:** `RATE_LIMIT_*` y `LOCKOUT_*` con los valores por defecto o más estrictos; `RATE_LIMIT_DISABLED` sin definir.
- [ ] **Correo:** `SMTP_*` configurado, remitente con SPF y DKIM, y probadas la recuperación de contraseña y la verificación de correo con una cuenta real. Si activas `REQUIRE_EMAIL_VERIFICATION=true`, confirma antes que los correos llegan.
- [ ] **Enlaces:** `APP_PUBLIC_URL` y `PUBLIC_URL` apuntan al dominio público con `https://`.
- [ ] **Retención y privacidad:** `AUDIT_RETENTION_DAYS` acorde a la política; documentos legales publicados y `LEGAL_ENFORCEMENT` decidido; depuración (`PURGE_*`) probada primero en modo de prueba.
- [ ] **Backups:** el volcado de PostgreSQL y los volúmenes de adjuntos (`ATTACHMENTS_DIR`) e importaciones (`IMPORTS_DIR`) están en el respaldo diario, y la restauración se probó en un entorno aparte.
- [ ] **Tareas en segundo plano:** con varias réplicas de la API, confirma en el registro que el correo y el resumen no se envían duplicados; ante la duda, deja `JOBS_ENABLED=true` en una sola.
- [ ] **Integraciones:** `WEBHOOK_ALLOW_PRIVATE` sin definir; los tokens de API tienen caducidad y el alcance mínimo.
- [ ] **Observación:** revisa los registros de la API tras el despliegue (avisos como "APP_ENCRYPTION_KEY is not set" indican configuración pendiente) y comprueba que `GET /health` responde.

## API interna de comandos (`/internal`)

Los servicios que se extraen del monolito necesitan a veces comandos cuya lógica sigue en módulos del monolito. Para eso la API expone un grupo `/internal` en el mismo servidor HTTP, con estas reglas:

- **Solo se monta con token.** Si `INTERNAL_API_TOKEN` está vacía o no existe, las rutas no se registran y responden 404.
- **Autenticación.** Cada petición lleva la cabecera `X-Internal-Token` con el valor de la variable, comparado en tiempo constante. Sin cabecera o con un valor incorrecto responde 401.
- **Sin proxy.** Una petición con cabecera `X-Forwarded-For` se rechaza con 403: el grupo nunca debe llegar a través de un proxy.
- **Fuera de la pasarela.** Traefik solo enruta `/api`; nunca enrutes `/internal` hacia la API pública.
- **Secreto.** Genera el valor con `openssl rand -hex 32`, guárdalo en `/opt/corelog/.env` y rótalo cambiando la variable y reiniciando la API.

Comandos (todos usan el sobre `data` de la API y el sobre de error del monolito):

| Método y ruta | Cuerpo | Efecto |
|---|---|---|
| `GET /internal/health` | — | Responde 204 mientras el grupo está montado. |
| `POST /internal/projects/{projectID}/default-board` | — | Crea el tablero por defecto y sus columnas igual que la creación de proyecto. Si el proyecto ya tiene tablero no hace nada. Responde `board_id` y `created`. Idempotente. |
| `POST /internal/projects/{projectID}/workflow` | `{"template": "..."}` | Aprovisiona el flujo de trabajo igual que la creación. La plantilla debe coincidir con la del proyecto (422 si no). Idempotente. |
| `POST /internal/organizations/{orgID}/seed-defaults` | — | Siembra los catálogos por defecto de la organización (tipos de incidencia, prioridades y resoluciones) sin tocar filas existentes. Responde 404 si la organización no existe. Idempotente. |
| `POST /internal/projects/{projectID}/components/{fromID}/move-issues` | `{"to_component_id": "..."}` | Enlaza las incidencias del componente origen con el destino, como el paso de fusión de componentes, sin eliminar el origen. Idempotente. |

Cada comando se ejecuta en una sola transacción: si cualquier paso falla, no queda ninguna fila a medias. Los errores de validación (UUID inválido, cuerpo mal formado, campos desconocidos) responden 422.

## Observabilidad y borde opcionales

Hay dos paquetes de Compose opcionales que no se aplican solos: `deploy/compose/observability.yml` (solo trazas: Collector de OpenTelemetry y Jaeger, publicados solo en `127.0.0.1`; Grafana, Prometheus y Loki no forman parte de este archivo) y `deploy/compose/edge.yml` (Caddy para un entorno de pruebas o una migración futura; no sustituye al nginx con WAF y Anubis de producción). Cómo arrancarlos, variables, alertas y consumo: [observabilidad.md](observabilidad.md).

| Variable | Por defecto | Para qué sirve | Producción |
|---|---|---|---|

## Pasarela de API opcional (Traefik)

`deploy/compose/gateway.yml` añade Traefik v3 como pasarela y registro de servicios de un solo nodo: los servicios se registran con etiquetas, el nginx del host sigue siendo el borde público y reenvía a `127.0.0.1:18000`. Tampoco se aplica solo. Arquitectura, etiquetas, subdominios de módulos, acceso por túnel SSH al panel y a Jaeger, despliegue y reversión: [gateway.md](gateway.md). Plantillas de nginx y su procedimiento de cambio: `deploy/vps/nginx/README.md`.

## PgBouncer

Desde la próxima versión las conexiones a PostgreSQL pasan por PgBouncer (modo transacción para el tráfico normal y un alias en modo sesión para los bloqueos y `LISTEN`). Configuración, variables y comprobación en [`docs/pgbouncer.md`](pgbouncer.md); la capa de compose está en `deploy/compose/pgbouncer.yml`.

## Capas opcionales y `COMPOSE_FILE`

El despliegue copia la carpeta `deploy/` del repositorio a `/opt/corelog/deploy` y el archivo base a `/opt/corelog/docker-compose.yml`. Las capas opcionales (`deploy/compose/pgbouncer.yml`, `gateway.yml`, `observability.yml`) se activan en el servidor con la variable `COMPOSE_FILE` del archivo `/opt/corelog/.env`, sin tocar el workflow:

```sh
# PgBouncer solamente
COMPOSE_FILE=docker-compose.yml:deploy/compose/pgbouncer.yml
# PgBouncer, pasarela Traefik y observabilidad
COMPOSE_FILE=docker-compose.yml:deploy/compose/pgbouncer.yml:deploy/compose/gateway.yml:deploy/compose/observability.yml
```

Con la variable vacía o ausente se usa solo el archivo base. Para volver atrás basta quitar la capa de `COMPOSE_FILE` y ejecutar `docker compose up -d --remove-orphans`. Antes de activar una capa, valida la combinación con `docker compose config -q` en `/opt/corelog`. Activa las capas de una en una y compara con `deploy/vps/capacity-snapshot.sh` antes y después.
