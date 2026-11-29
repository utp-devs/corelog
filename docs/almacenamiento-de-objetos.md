# Almacenamiento de objetos

CoreLog guarda los archivos binarios (adjuntos, avatares, logos, informes y exportaciones) a través del puerto `internal/platform/blobstore`. El adaptador se elige con `BLOB_DRIVER`:

| Valor | Uso | Infraestructura |
| --- | --- | --- |
| `disk` (por defecto) | Un directorio local, escritura atómica. Desarrollo y despliegues pequeños. | Ninguna |
| `s3` | Cualquier servicio compatible con S3. Recomendado: Garage 2.x. | `deploy/compose/objectstore.yml` |
| `memory` | Solo pruebas. El contenido se pierde al salir del proceso. | Ninguna |

El servidor elegido es **Garage v2.6.0** (imagen `dxflrs/garage:v2.6.0`), un servicio de un solo nodo con una copia de cada objeto. SeaweedFS queda como alternativa futura: el puerto no depende de ninguna función propia de Garage.

## Qué no depende el puerto

- **Cifrado en servidor (SSE).** Garage ignora en silencio las cabeceras SSE. CoreLog no las envía nunca, así que el comportamiento es igual en cualquier servicio. Si se necesita cifrado en reposo, debe aplicarse a nivel de disco o de volumen.
- **Versionado de objetos.** No se usa. La protección frente a borrados accidentales es la copia de seguridad descrita más abajo.

## Activar el almacenamiento S3

1. Genere los secretos (no se guardan en git):

   ```sh
   openssl rand -hex 32   # GARAGE_RPC_SECRET (64 caracteres hexadecimales)
   openssl rand -hex 32   # GARAGE_ADMIN_TOKEN
   ```

   La clave de acceso debe tener la forma `GK` seguida de 24 caracteres hexadecimales (por ejemplo `GK` + `openssl rand -hex 12`) y el secreto 64 caracteres hexadecimales (`openssl rand -hex 32`).

2. Añada las variables al `.env` local (no versionado):

   ```sh
   GARAGE_RPC_SECRET=...
   GARAGE_ADMIN_TOKEN=...
   BLOB_S3_BUCKET=corelog
   BLOB_S3_ACCESS_KEY=GK...
   BLOB_S3_SECRET_KEY=...
   BLOB_DRIVER=s3
   BLOB_S3_ENDPOINT=http://garage:3900
   ```

3. Levante la capa desde la raíz del repositorio, encima de la pila local:

   ```sh
   docker compose --project-directory . -f docker-compose.local.yaml -f deploy/compose/objectstore.yml up -d
   ```

   El servicio `garage-init` crea el diseño del clúster, el bucket y la clave, y termina con código 0. Puede ejecutarlo de nuevo: cada paso comprueba antes si ya existe.

4. Compruebe el estado:

   ```sh
   docker compose --project-directory . -f docker-compose.local.yaml -f deploy/compose/objectstore.yml logs garage-init
   ```

Para desactivarlo basta con quitar `-f deploy/compose/objectstore.yml` del comando y poner `BLOB_DRIVER=disk`.

## Variables de entorno

| Variable | Por defecto | Descripción |
| --- | --- | --- |
| `BLOB_DRIVER` | `disk` | `disk`, `s3` o `memory`. |
| `BLOB_DISK_ROOT` | `data/blobs` | Directorio del adaptador `disk`. |
| `BLOB_S3_ENDPOINT` | (vacío) | URL base del servicio, con `http://` o `https://` y sin ruta. Ejemplo: `http://garage:3900`. |
| `BLOB_S3_REGION` | `garage` | Región de firma. Garage usa `garage` por defecto (`s3_region` en `garage.toml`). |
| `BLOB_S3_BUCKET` | (vacío) | Bucket existente. Debe tener entre 3 y 63 caracteres en minúsculas, dígitos, puntos o guiones. |
| `BLOB_S3_ACCESS_KEY` | (vacío) | Identificador de la clave. Obligatorio con `s3`. |
| `BLOB_S3_SECRET_KEY` | (vacío) | Secreto de la clave. Obligatorio con `s3`. Nunca se registra: la representación de la configuración lo oculta. |
| `BLOB_S3_PATH_STYLE` | `true` | Direcciones `http://endpoint/bucket/clave`. Garage necesita este modo sin DNS comodín. |

Variables de la capa de Compose: `GARAGE_RPC_SECRET` y `GARAGE_ADMIN_TOKEN` (obligatorias), `BLOB_S3_HOST_PORT` (puerto publicado en `127.0.0.1`, por defecto 3900), `GARAGE_LOG`, `GARAGE_ZONE`, `GARAGE_CAPACITY_BYTES`.

## Puertos y seguridad

- El puerto S3 se publica solo en `127.0.0.1`. Los demás servicios lo alcanzan por la red de Compose.
- La API de administración (puerto 3903) no se publica. Es accesible desde la red de Compose y está protegida por `GARAGE_ADMIN_TOKEN`; el job de inicio la usa.
- El contenedor de Garage tiene un límite de memoria de 128 MB.

## Copia de seguridad y restauración

Hay dos niveles. Ambos son obligatorios en producción.

**1. Copia del bucket (recomendado, en caliente).** Use un cliente S3 con la clave de solo lectura o la clave de la aplicación, por ejemplo `rclone`:

```sh
# Copia: el bucket completo a un directorio fuera del servidor
rclone sync garage:corelog /ruta/de/copia/corelog-$(date +%F)
# Restauración: del directorio de copia al bucket
rclone sync /ruta/de/copia/corelog-AAAA-MM-DD garage:corelog
```

Configure el remoto `garage` de rclone con proveedor `Other`, `endpoint = http://127.0.0.1:17702` (o el puerto publicado), `region = garage`, `force_path_style = true` y las credenciales de la clave.

**2. Copia de los volúmenes (en frío).** Pare Garage antes de copiar los volúmenes `garage_meta` y `garage_data`, para que no cambien durante la copia:

```sh
docker compose --project-directory . -f docker-compose.local.yaml -f deploy/compose/objectstore.yml stop garage
# copie los volúmenes con su herramienta habitual (por ejemplo, un contenedor de un solo uso con tar)
docker compose --project-directory . -f docker-compose.local.yaml -f deploy/compose/objectstore.yml start garage
```

Las dos copias deben guardarse juntas: el volumen de metadatos y el de datos forman un único estado.

> Estado de verificación: el procedimiento de copia y restauración con `rclone` no se ha ejecutado todavía contra el servidor. Antes de depender de él, pruebe una restauración completa en un proyecto de Compose separado (`-p`).

## Licencia

Garage se distribuye bajo **AGPL-3.0**. CoreLog lo ejecuta sin modificar, como un servicio independiente que se comunica por HTTP. Con ese uso, la obligación de la AGPL recae sobre las modificaciones de Garage, no sobre el código de CoreLog. Si se modifica Garage o se integra su código, la AGPL exige publicar esas modificaciones a los usuarios del servicio. Esta nota es informativa y no sustituye el asesoramiento jurídico.

## Lo que Garage no soporta (o no se usa)

- Cifrado en servidor (SSE-S3, SSE-KMS, SSE-C): ignorado en silencio.
- Versionado de objetos y bloqueo de objetos (Object Lock).
- Políticas IAM complejas: la autorización es por bucket y por clave (lectura, escritura, propietario).
- Notificaciones de eventos del bucket y replicación entre sitios: no probadas en esta configuración de un solo nodo.
- Escrituras condicionales (`If-None-Match`): no verificadas. Por eso el adaptador comprueba la existencia antes de escribir cuando se pide `IfNotExists`, y esa comprobación no es atómica en S3.
- Subidas multiparte: el SDK puede usarlas para objetos grandes; la prueba de 20 MB pasó, pero el adaptador no las expone como API.

## Rendimiento medido

Medición con el contenedor real `dxflrs/garage:v2.6.0` en el mismo equipo (Windows 11, Docker Desktop). Cada cifra procede de 500 operaciones secuenciales, con el adaptador `s3` y con el adaptador `disk` sobre el mismo volumen del equipo.

| Tamaño | Operación | Adaptador | p50 | p99 |
| --- | --- | --- | --- | --- |
| 4 KB | Put | s3 | 5,95 ms | 9,49 ms |
| 4 KB | Put | disk | 2,05 ms | 2,69 ms |
| 4 KB | Get | s3 | 3,70 ms | 5,33 ms |
| 4 KB | Get | disk | 0 ms (*) | 1,00 ms |
| 5 MB | Put | s3 | 51,1 ms | 101,3 ms |
| 5 MB | Put | disk | 7,15 ms | 33,4 ms |
| 5 MB | Get | s3 | 29,7 ms | 43,2 ms |
| 5 MB | Get | disk | 2,08 ms | 3,29 ms |

(*) El reloj de Windows tiene una resolución gruesa; los valores por debajo de 1 ms no son fiables.

Memoria del contenedor de Garage (`docker stats`, incluye caché de página del contenedor): 37,3 MiB en reposo y 40,3 MiB después de las 4.000 operaciones. Muy por debajo del límite de 128 MB.

Para repetir la medición: con el servicio en marcha, exporte `CORELOG_TEST_S3_LATENCY=1` junto con las variables `CORELOG_TEST_S3_ENDPOINT`, `CORELOG_TEST_S3_ACCESS_KEY`, `CORELOG_TEST_S3_SECRET_KEY` y `CORELOG_TEST_S3_BUCKET`, y ejecute `go test ./internal/platform/blobstore/s3/ -run TestLatency -v`.

## Pruebas de conformidad

`internal/platform/blobstore/blobstoretest` define 17 escenarios que todos los adaptadores deben cumplir. Para ejecutar el de S3 contra un Garage local:

```sh
export CORELOG_TEST_S3_ENDPOINT=http://127.0.0.1:3900
export CORELOG_TEST_S3_ACCESS_KEY=GK...
export CORELOG_TEST_S3_SECRET_KEY=...
export CORELOG_TEST_S3_BUCKET=corelog
go test ./internal/platform/blobstore/... -v
```

Sin esas variables, el escenario de S3 se omite.
