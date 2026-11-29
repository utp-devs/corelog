# PostgreSQL 18: migración desde PostgreSQL 17

Este documento describe la migración de la base de datos de CoreLog de PostgreSQL 17 a PostgreSQL 18: por qué se hace, qué cambia en la imagen oficial, el orden exacto del corte en el VPS, cómo verificar los datos, cómo volver atrás y qué hacer con el entorno local.

## 1. Por qué

PostgreSQL 17 deja de ser la versión más reciente con soporte completo. PostgreSQL 18 aporta mejoras de rendimiento y de mantenimiento, y el proyecto mantiene la rama 17 solo con correcciones. La base de datos de producción es pequeña (decenas de MB), así que el coste de la migración es bajo y compensa hacerla ahora, mientras el volumen de datos permite una copia lógica completa en pocos minutos.

La migración usa `pg_dump` y restauración en una base nueva (no `pg_upgrade`): es más simple de verificar, deja el volumen antiguo intacto como salida de emergencia y no depende de tener los binarios de ambas versiones a la vez.

## 2. Qué cambia en la imagen oficial `postgres`

Comprobado con las imágenes `postgres:17-alpine` y `postgres:18.7-alpine` (versiones 17.12 y 18.7):

| Aspecto | PostgreSQL 17 | PostgreSQL 18 |
| --- | --- | --- |
| `PGDATA` | `/var/lib/postgresql/data` | `/var/lib/postgresql/18/docker` |
| Volumen declarado en la imagen | `/var/lib/postgresql/data` | `/var/lib/postgresql` |
| Checksums de datos | desactivados por defecto | activados por defecto (`data_checksums = on`) |

Consecuencias para el stack:

- El volumen de PostgreSQL 18 se monta en `/var/lib/postgresql`. Montarlo en `/var/lib/postgresql/data` (la ruta de la versión 17) con la imagen 18 deja la base de datos antigua en una subcarpeta que el contenedor no usa: la aplicación arrancaría con una base vacía.
- Por eso el volumen nuevo tiene **otro nombre** (`corelog_pg18_data`). El volumen de PostgreSQL 17 (`corelog_db_data`) no se monta en ningún servicio nuevo y se conserva para el rollback.
- Los checksums quedan activados en la base nueva. No afectan a la aplicación; tienen un coste pequeño de CPU en escrituras.
- Para el corte se usa el `pg_dump` del contenedor de origen (17), que se restaura en el contenedor de destino (18). No hace falta instalar ningún cliente en el servidor.

Imagen elegida: `postgres:18.7-alpine` (versión menor estable vigente al redactar esto; la imagen reporta `PG_VERSION=18.7`). Se fija la etiqueta menor para que las actualizaciones de imagen sean explícitas.

## 3. Extensiones y SQL

Las migraciones de `migrations/postgres` usan `pgcrypto` (migración 1) y `pg_trgm` (migración 42, con creación condicional). Ambas están disponibles en PostgreSQL 18.7 (`pgcrypto` 1.4, `pg_trgm` 1.6). Las 60 migraciones se aplican sin errores sobre PostgreSQL 18.7 y la suite Go se ejecuta contra esa base (ver la sección 8).

Diferencia de comportamiento encontrada en el ensayo: al borrar una fila referenciada por una clave foránea `ON DELETE RESTRICT`, PostgreSQL 17 devuelve SQLSTATE `23503` (`foreign_key_violation`) y PostgreSQL 18 devuelve `23001` (`restrict_violation`). El código de la aplicación que traduce esos errores a "en uso" o "referencia no válida" acepta ahora ambos códigos (`internal/workflow`, `internal/issue`, `internal/project`, `internal/calendar` y `internal/platform/retention`). Cualquier código nuevo que compare SQLSTATE debe aceptar los dos.

## 4. Corte en el VPS

Ejecutar en `/opt/corelog`. Los comandos están en `deploy/vps/postgres-17-to-18.sh`, que imprime cada paso.

Tiempo de parada estimado (no medido a escala real): la API y la interfaz quedan paradas desde el paso 1 hasta el final del paso 8. Para 15-60 MB, el volcado y la restauración tardan segundos o pocos minutos; el total de parada prevista es de **5 a 15 minutos**, según el tamaño y el tiempo de arranque del contenedor. En el ensayo de la sección 8 (256 KB de volcado comprimido) el proceso completo de `migrate` tardó unos 20 segundos.

Orden del corte:

1. **Desactivar el despliegue automático.** En GitHub, el workflow de despliegue se ejecuta en cada `push` a `main` si `AUTO_DEPLOY` es `true`. Mientras el corte esté en curso, no debe ejecutarse: un despliegue con el archivo nuevo arrancaría una base vacía. Dejar `AUTO_DEPLOY` en `false` o no fusionar hasta terminar.
2. **Copia de seguridad previa (sin parar nada).**
   `sh /opt/corelog/deploy/vps/postgres-17-to-18.sh plan` (solo lectura: versión, tamaños, conteos) y después `sh .../postgres-17-to-18.sh backup`. Se genera `/var/backups/vps/corelog-pg17-AAAAMMDD-HHMMSS.sql.gz` con su `.sha256`, y los conteos y checksums de origen.
3. **Colocar el archivo de PostgreSQL 18 sin arrancarlo.** Copiar `deploy/docker-compose.prod.yml` a `/opt/corelog/docker-compose.yml` y, si se usan capas (`COMPOSE_FILE` en `.env`), copiar también `deploy/`. No ejecutar `docker compose up` todavía. El script `migrate` se niega a continuar si el archivo sigue apuntando a PostgreSQL 17.
4. **Corte.** `sh .../postgres-17-to-18.sh migrate`. El script hace, en este orden:
   1. Para `api`, `worker` y `ui` (los que escriben).
   2. Calcula conteos y checksums del origen con la base aún encendida (solo lectura).
   3. Vuelca la base final en `/var/backups/vps/cutover-AAAAMMDD-HHMMSS/final-pg17.sql.gz`.
   4. Para el servicio `db` de PostgreSQL 17. El contenedor antiguo se elimina al recrear el servicio; **su volumen no se toca**.
   5. Arranca `db` con la imagen 18 y el volumen `<proyecto>_corelog_pg18_data` (vacío, creado por compose).
   6. Restaura el volcado con `psql -v ON_ERROR_STOP=1`.
   7. Compara conteos por tabla y checksums de claves (`issues`, `comments`, `users`, `projects`, `organizations`). **Si hay cualquier diferencia, el script termina con error y no arranca la API.**
   8. Arranca el resto del stack y comprueba `/health`.
5. **Verificación manual** (sección 5) y reactivar `AUTO_DEPLOY` solo cuando el archivo de PostgreSQL 18 esté en `main`.

Si el paso 4 falla antes del paso 8, la base de PostgreSQL 17 sigue en su volumen. Ver la sección 6.

## 5. Verificación

Consultas de comprobación en el contenedor nuevo (`docker exec -it <proyecto>-db-1 psql -U corelog -d corelog`):

```sql
show server_version;                 -- 18.x
show data_checksums;                 -- on
select count(*) from issues;         -- igual que en el origen
select md5(string_agg(id::text, ',' order by id)) from issues;   -- igual que en el origen
select count(*) from schema_migrations where dirty;              -- 0 filas
select version, dirty from schema_migrations;                     -- misma versión que antes del corte
```

El script ya hace la comparación por tabla de todas las tablas del esquema `public` y los checksums de claves. Los archivos `counts-pg17.txt`, `counts-pg18.txt`, `checksums-pg17.txt` y `checksums-pg18.txt` quedan en la carpeta del corte.

Después del corte, comprobar también: inicio de sesión, un listado de incidencias, una búsqueda, la creación de un comentario y `GET /health` desde el propio servidor.

## 6. Rollback

Hay dos situaciones:

- **Fallo durante `migrate` (antes del paso 8).** El volumen de PostgreSQL 17 (`<proyecto>_corelog_db_data`) no se ha modificado. Ejecutar `sh .../postgres-17-to-18.sh rollback`. Es lo mismo que volver atrás después de un corte correcto, pero sin volcado previo si el contenedor nuevo no está encendido.
- **Problema después del corte.** `rollback` guarda antes un volcado de la base de PostgreSQL 18 (`/var/backups/vps/rollback-from-pg18-*.sql.gz`) para recuperar a mano las escrituras hechas después del corte. Después escribe `docker-compose.pg17-rollback.yml` (imagen `postgres:17-alpine` y volumen `corelog_db_data` en `/var/lib/postgresql/data`), para los escritores, arranca `db` con esa capa y el resto del stack.

Puntos importantes del rollback:

- Las escrituras hechas en PostgreSQL 18 después del corte no están en el volumen antiguo. Solo se recuperan con el volcado guardado.
- **Añadir `docker-compose.pg17-rollback.yml` a `COMPOSE_FILE` en `/opt/corelog/.env`** (después del archivo base, separado por dos puntos). Si no se hace, el siguiente despliegue vuelve a poner la base en PostgreSQL 18 con el volumen nuevo.
- La capa usa `!override`, que requiere Docker Compose 2.24.4 o superior. Comprobar con `docker compose version`.
- No se elimina ningún volumen en ningún caso.

## 7. Entorno local

El stack local (`docker-compose.local.yaml`, proyecto `corelog-local`) sigue en PostgreSQL 17 a propósito. Su volumen `corelog-local_corelog_local_db_data` contiene datos de PostgreSQL 17 y el servicio nuevo, sin una copia previa, arrancaría una base vacía.

Pasos para migrar el entorno local (el usuario o el orquestador):

1. Parar la API si está en marcha (`docker stop corelog-local-api-1`), para que no escriba durante la copia.
2. Revisar el plan sin cambios: `sh scripts/local-pg18-migrate.sh` (solo lectura, muestra conteos de origen).
3. Copiar los datos a un volumen nuevo: `sh scripts/local-pg18-migrate.sh --yes`. Crea `corelog-local_corelog_local_pg18_db_data`, restaura el volcado en un contenedor temporal de PostgreSQL 18, compara conteos por tabla y termina con error si difieren. No modifica ni elimina el volumen antiguo ni los contenedores del stack.
4. En `docker-compose.local.yaml`, en el servicio `db`: imagen `postgres:18.7-alpine`, volumen `corelog_local_pg18_db_data:/var/lib/postgresql`, y declarar `corelog_local_pg18_db_data:` en la sección `volumes` (manteniendo `corelog_local_db_data:` como referencia).
5. `docker compose -f docker-compose.local.yaml up -d db api ui` y comprobar la aplicación.

Para volver atrás en local, restaurar las líneas anteriores del archivo y arrancar el stack: el volumen de PostgreSQL 17 sigue intacto. Borrar el volumen nuevo solo cuando se esté seguro de que no contiene datos que interesen.

## 8. Ensayo realizado

Todo con contenedores y volúmenes de prueba (prefijo `pg18-`, puertos 17200-17219), datos sintéticos y sin credenciales reales. Ningún contenedor ni volumen del stack local se usó ni se modificó.

- Migraciones: las 60 de `migrations/postgres` aplicadas sobre PostgreSQL 18.7 con `migrate/migrate:v4.17.1`.
- Suite Go completa (`go test ./cmd/... ./internal/...`) contra PostgreSQL 18.7: todos los paquetes en `ok` (137), y `TestPerformanceHotEndpoints` en verde. Antes de corregir el código de la sección 3 hubo un único fallo (`TestDeleteStatusInUseByAWorkflowOrAnIssue`, SQLSTATE 23001), que pasa en PostgreSQL 17 y en 18 tras la corrección.
- Procedimiento de copia (`pg_dump --no-owner --no-privileges` desde 17.12, restauración con `psql -v ON_ERROR_STOP=1` en 18.7): 89 tablas, conteos idénticos por tabla, checksums de `issues`, `comments`, `users`, `projects`, `organizations` idénticos.
- Scripts: `plan`, `backup`, `migrate` (sobre el proyecto de prueba, con PostgreSQL 17 antes y PostgreSQL 18 después) y `rollback` (de vuelta a PostgreSQL 17 con el volumen original, con los datos intactos).
- Script local: dry run y ejecución con `--yes` contra un contenedor de prueba.

## 9. Pendiente y limitaciones

- No se probó el camino de error de `migrate` (conteos distintos) con datos reales: la comparación es la misma que la del caso correcto, pero no se ha forzado una diferencia.
- Los tiempos de parada son estimaciones; deben medirse en el primer corte.
- `docker-compose.yaml` (raíz, para `make docker-up`) sigue en PostgreSQL 17 con el volumen `corelog_db_data` por la misma razón que el local.
- Revisar la versión de Docker Compose del VPS antes del corte (`!override` requiere 2.24.4 o superior).
