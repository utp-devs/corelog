# PgBouncer: pool de conexiones de CoreLog

Este documento explica por qué CoreLog usa PgBouncer en producción, qué base de datos lógica usa cada tipo de
trabajo, cómo configurarlo, cómo vigilarlo y cómo volver a la conexión directa.

## Por qué

Cada instancia de la API abre sus propias conexiones a PostgreSQL. Con varias réplicas, o con los procesos de
fondo (despachadores, planificador, purga), el número de conexiones crece deprisa y PostgreSQL trabaja peor con
muchas conexiones activas. PgBouncer se pone delante: los clientes (la API) abren muchas conexiones ligeras y
PgBouncer reparte un número pequeño de conexiones reales con PostgreSQL.

El modo de pool determina qué se puede hacer con una conexión:

- **Transacción** (`pool_mode=transaction`): una conexión real sirve a varios clientes, entre transacciones. Es el
  modo más eficiente y el que usan las peticiones HTTP normales.
- **Sesión** (`pool_mode=session`): una conexión real queda asignada a un cliente hasta que el cliente se
  desconecta. Es necesario para lo que vive en la sesión de PostgreSQL.

Lo que vive en la sesión y **no** puede ir por el pool de transacción:

- `LISTEN` / `NOTIFY` (el bus de notificaciones en tiempo real, `internal/platform/sse/bus.go`).
- Bloqueos advisory de sesión (`pg_try_advisory_lock` / `pg_advisory_lock` seguidos de su unlock en la misma
  conexión): despachadores de eventos, líder del planificador, tareas de retención y el lock de reglas
  programadas de la automatización.

Los bloqueos advisory transaccionales (`pg_advisory_xact_lock`) sí funcionan en modo transacción.

## Dos bases de datos lógicas

Un único PgBouncer expone dos bases lógicas que apuntan a la misma base de PostgreSQL:

| Alias | Modo de pool | Qué usa |
| --- | --- | --- |
| `corelog` | `transaction` | Peticiones HTTP, lecturas y escrituras normales (el pool principal de la API). `migrate` no pasa por PgBouncer. |
| `corelog_session` | `session` | Bloqueos advisory de sesión, la conexión `LISTEN` del bus y el líder del planificador. |

En el código, el manejador de sesión (`database.OpenSession`) solo se pasa a los despachadores de eventos, al
planificador (líder), a las tareas de retención, al bloqueo de reglas programadas y al bus SSE. El resto de la
aplicación usa el manejador normal. Si no se definen las variables `DB_SESSION_*`, ambos manejadores son el mismo
y el comportamiento es idéntico al de siempre.

## Variables de entorno

| Variable | Por defecto | Descripción |
| --- | --- | --- |
| `DB_HOST`, `DB_PORT`, `DB_NAME` | `localhost`, `5432`, `corelog` | Destino de la conexión principal. Con PgBouncer: `pgbouncer`, `6432`, `corelog`. |
| `DB_POOLER` | `none` | `none` conecta directamente. `pgbouncer` indica que la conexión principal pasa por PgBouncer en modo transacción. Cualquier otro valor se rechaza al arrancar. |
| `DB_SESSION_HOST` | igual que `DB_HOST` | Host de la base de sesión. |
| `DB_SESSION_PORT` | igual que `DB_PORT` | Puerto de la base de sesión. |
| `DB_SESSION_NAME` | igual que `DB_NAME` | Base de sesión. Con PgBouncer: `corelog_session`. |
| `DB_MAX_OPEN_CONNS` | `25` (`10` con `DB_POOLER=pgbouncer`) | Conexiones máximas del pool principal. Con PgBouncer, el valor bajo es el recomendado porque PgBouncer multiplexa. |
| `DB_MAX_IDLE_CONNS` | `25` (`10` con `DB_POOLER=pgbouncer`) | Conexiones inactivas que se conservan. |

Reglas de validación:

- Con `DB_POOLER=pgbouncer` es obligatorio que la base de sesión sea distinta de la principal (`DB_SESSION_NAME`,
  o `DB_SESSION_HOST`/`DB_SESSION_PORT`). Si no, la aplicación no arranca: con el pool de transacción los bloqueos
  de sesión no funcionan.
- El pool de sesión de la aplicación tiene como máximo 8 conexiones abiertas y 2 inactivas (constantes en
  `internal/platform/database/postgres.go`).
- Si `DB_MAX_OPEN_CONNS` se define explícitamente, se respeta aunque `DB_POOLER=pgbouncer`.

El fichero `.env.example` documenta las mismas variables.

## Despliegue

Archivos:

- `deploy/compose/pgbouncer.yml`: overlay de Compose con el servicio `pgbouncer` y la configuración de `api`.
- `deploy/pgbouncer/pgbouncer.ini`: configuración de PgBouncer (plantilla).
- `deploy/pgbouncer/entrypoint.sh`: genera el `userlist` y la configuración a partir de `DB_USER` y `DB_PASSWORD`
  al arrancar, así que ninguna contraseña entra en el repositorio.

Activación en local (requiere `DB_PASSWORD` en el entorno, porque el overlay lo exige):

```sh
docker compose -f docker-compose.local.yaml -f deploy/compose/pgbouncer.yml up -d
```

Activación en producción (sobre el fichero de producción, en el mismo directorio de despliegue):

```sh
docker compose -f deploy/docker-compose.prod.yml -f deploy/compose/pgbouncer.yml up -d
```

Notas:

- La imagen es `pgbouncer/pgbouncer:1.25.1` (PgBouncer 1.25.1). Se requiere PgBouncer 1.23 o posterior.
- El servicio no publica puertos: solo es accesible desde la red de Compose.
- `migrate` sigue conectándose directamente a `db`: las migraciones son DDL y no deben pasar por el pool.
- El servicio `worker` del perfil `split` del compose local no pasa por el overlay. Si se usa, puede seguir
  conectado directamente (funciona igual).
- El overlay fija `DB_MAX_OPEN_CONNS` y `DB_MAX_IDLE_CONNS` a `10` por defecto (`${VAR:-10}`), y eso sustituye el `25`
  del fichero de producción. Para otro valor, define la variable al arrancar.

## Dimensionado

- PostgreSQL: `max_connections` por defecto es `100`. Reserva al menos 10 para superusuario y mantenimiento.
- PgBouncer: `default_pool_size = 20` conexiones reales por base lógica y usuario. Con las dos bases, el pico
  teórico es de 40 conexiones reales.
- Cliente de la API por réplica: hasta 10 conexiones de transacción y hasta 8 de sesión. Con la sesión, cada
  conexión abierta ocupa una conexión real del pool de sesión mientras exista, aunque esté inactiva.
- Regla práctica: `default_pool_size` de `corelog_session` >= 8 x réplicas de la API + margen de 2. Con 2 réplicas,
  20 es suficiente; a partir de 3 réplicas, sube `pool_size` de `corelog_session` en `pgbouncer.ini`.
- `max_client_conn = 400` admite de sobra las réplicas y los procesos de fondo previstos.
- `reserve_pool_size = 5` da margen cuando el pool se satura durante un instante.
- `max_prepared_statements = 100` permite que el driver use sentencias preparadas en modo transacción.

## Monitorización

Consola de administración de PgBouncer: la base lógica `pgbouncer` (el usuario administrador es `DB_USER`).
Desde el contenedor de `db`, que incluye `psql`:

```sh
docker compose exec -e PGPASSWORD="$DB_PASSWORD" db psql -h pgbouncer -p 6432 -U "$DB_USER" -d pgbouncer -c "SHOW POOLS"
docker compose exec -e PGPASSWORD="$DB_PASSWORD" db psql -h pgbouncer -p 6432 -U "$DB_USER" -d pgbouncer -c "SHOW STATS"
docker compose exec -e PGPASSWORD="$DB_PASSWORD" db psql -h pgbouncer -p 6432 -U "$DB_USER" -d pgbouncer -c "SHOW CLIENTS"
docker compose exec -e PGPASSWORD="$DB_PASSWORD" db psql -h pgbouncer -p 6432 -U "$DB_USER" -d pgbouncer -c "SHOW SERVERS"
```

Columnas que importan en `SHOW POOLS`:

- `cl_active` y `cl_waiting`: clientes con una transacción en curso y clientes en espera de una conexión real.
  `cl_waiting` sostenido por encima de cero indica pool insuficiente o consultas lentas.
- `sv_active`: conexiones reales ocupadas. Si llega al máximo del pool con `cl_waiting` alto, sube el pool o
  reduce el número de réplicas.
- `maxwait`: segundos de espera máxima de un cliente. Valores altos indican saturación.

Si `SHOW POOLS` muestra `corelog_session` con `sv_active` alto y estable, es normal: son los bloqueos y el `LISTEN`
de cada réplica y de sus despachadores.

## Precauciones

- **Funciones de sesión en el alias `corelog`**: no uses `LISTEN`, bloqueos de sesión, `SET` (sin `SET LOCAL`),
  tablas temporales, `PREPARE` explícito que se deba reutilizar entre transacciones, ni `WITH HOLD`. En modo
  transacción, cualquier estado de sesión se pierde o pasa a otra conexión.
- **Sentencias preparadas**: el driver `pgx` usa sentencias preparadas con nombre. PgBouncer 1.21 y posteriores las
  soportan con `max_prepared_statements > 0`, y así está configurado. Con el valor a cero, PgBouncer no conoce las
  sentencias preparadas del cliente y, según su documentación, las consultas fallan con
  `prepared statement does not exist` (esto último no se probó en este entorno). No bajes ese valor a cero.
- **`search_path`**: PgBouncer no reenvía el parámetro de arranque `search_path`. Un cliente que lo envíe recibe
  `unsupported startup parameter: search_path`. La aplicación no lo usa. Las pruebas de integración que dependen de
  `search_path` no funcionan contra PgBouncer.
- **Transacciones largas**: una transacción abierta ocupa una conexión real durante todo su tiempo. Mantén las
  transacciones cortas.
- **`DISCARD ALL`** (`server_reset_query`): en modo sesión limpia la conexión al desconectarse el cliente, lo que
  también libera los bloqueos advisory de sesión. No lo quites.
- **Contraseñas**: el `userlist` se genera en el arranque. Las comillas dobles de la contraseña se escapan, pero
  evita caracteres de control en ella.

## Verificación realizada

Medidas en el entorno local (PgBouncer 1.25.1, PostgreSQL 17.11):

- Bloqueo advisory de sesión tomado y liberado en la misma conexión, con 200 repeticiones bajo carga de fondo:
  - conexión directa: 200 de 200 bloqueos liberados confirmados;
  - alias `corelog_session`: 200 de 200 confirmados;
  - alias `corelog` (transacción): solo 22 bloqueos se tomaron (178 veces otra sesión del pool tenía el bloqueo) y
    21 de 22 liberaciones no fueron confirmadas por el servidor.
- `LISTEN` / `NOTIFY`: la notificación llega por `corelog_session`; por `corelog` no llega (timeout de 3 s).
- Sentencias preparadas con el alias `corelog`: 4000 consultas parametrizadas y 4000 dentro de transacciones, sin
  errores.
- Carga de 100 clientes simultáneos contra el alias `corelog`: `SHOW POOLS` mostró 20 conexiones reales activas
  y 80 clientes en espera; no hubo fallos.
- API con 100 peticiones simultáneas (`/api/v1/meta/countries` y `/api/v1/legal/documents`): todas 200. `/health` y
  `/ready` respondieron 200.

## Volver a la conexión directa

1. Arranca sin el overlay: `docker compose -f docker-compose.local.yaml up -d` (o `-f docker-compose.yaml`, o el
   fichero de producción sin `deploy/compose/pgbouncer.yml`).
2. Si el `.env` tiene `DB_POOLER`, `DB_SESSION_*` o `DB_HOST=pgbouncer`, elimínalos o déjalos en su valor directo:
   `DB_POOLER=none`, `DB_HOST=db`, `DB_PORT=5432`, sin `DB_SESSION_*`.
3. Con `DB_POOLER=none` y sin `DB_SESSION_*`, la aplicación usa un único manejador como antes.
4. Con `DB_POOLER=pgbouncer` la aplicación exige una base de sesión distinta de la principal: no es posible usar un
   único alias de transacción detrás de PgBouncer.
