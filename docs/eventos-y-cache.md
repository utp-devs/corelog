# Eventos y cache

CoreLog usa dos puertos independientes de la tecnologia: el bus de eventos
(`internal/platform/eventbus`) y la cache (`internal/platform/cache`). El codigo de dominio
depende solo de los puertos. Los adaptadores se eligen por configuracion, asi que cambiar de
tecnologia no toca el dominio.

## Puertos

- `eventbus.Bus`: `Publish(ctx, Message) error`, `Subscribe(ctx, Subscription, Handler) (Subscriber, error)`,
  `Close() error`. Un `Message` tiene `ID` (clave de idempotencia), `Type`, `Subject` (clave de orden),
  `Headers`, `ContentType`, `Payload` y `OccurredAt`.
- `cache.Cache`: `Get`, `Set` (con TTL y etiquetas), `Delete`, `GetOrLoad` (single-flight y cache negativa),
  `Invalidate(namespace, name)` y `Close`.

## Drivers y configuracion

| Variable | Valores | Por defecto | Uso |
| --- | --- | --- | --- |
| `EVENTBUS_DRIVER` | `memory`, `postgres`, `nats` | `memory` | `memory` en un proceso; `postgres` usa la tabla `domain_events`; `nats` usa JetStream (ver la seccion NATS) |
| `CACHE_DRIVER` | `none`, `memory` | `none` | `none` no guarda nada; `memory` es un LRU en proceso |
| `CACHE_PREFIX` | texto | `corelog` | prefijo de claves del servicio |
| `CACHE_MAX_ENTRIES` | entero positivo | `10000` | tamano maximo del LRU |
| `CACHE_NEGATIVE_TTL` | duracion | `30s` | cuanto se recuerda un "no encontrado" |

Las fabricas `eventbus/selector.Open(driver, Settings)` y `cache/selector.Open(driver, Settings)` devuelven
el adaptador correspondiente. Aun no estan conectadas al arranque de `cmd/api`.

## Semantica

- **Al menos una vez.** Un mensaje queda pendiente hasta que el manejador responde `nil`, o hasta que
  se descarta (`MaxDeliver` intentos, por defecto 5, o `eventbus.ErrPermanent`). Los manejadores deben ser idempotentes.
- **Deduplicacion.** `Publish` ignora un `ID` ya aceptado en las ultimas 24 horas y devuelve `nil`.
- **Orden.** Un nombre durable procesa los mensajes en orden de publicacion. Los miembros de un grupo
  de colas pueden ejecutarse en paralelo solo si el adaptador mantiene el orden por `Subject`.
- **Errores del manejador.** `nil` confirma; `ErrPermanent` descarta al instante; cualquier otro error
  se reintenta tras `Backoff` (por defecto exponencial desde 100 ms, tope 30 s).
- **Cache.** Las claves llevan el prefijo del servicio. `GetOrLoad` ejecuta una sola carga por clave
  aunque haya llamadas concurrentes. Un `ErrNotFound` se guarda como resultado negativo. `Invalidate`
  hace que las entradas con esa etiqueta fallen desde ese momento.

### Limites de los adaptadores

- `memory` (bus): guarda todo el flujo en memoria, sin limite; procesa en serie por nombre durable.
  Una posicion durable sobrevive mientras viva la misma instancia del bus.
- `postgres` (bus): sondea `domain_events` con el mismo bloqueo advisory del despachador. Los reintentos
  se cuentan en el proceso: tras un reinicio, un mensaje que fallaba empieza de nuevo. Un `Publish` no
  participa en la transaccion del llamador. Los eventos sin orden de commit concurrente pueden
  saltarse, igual que el despachador existente. Los mensajes del bus aparecen tambien ante los
  consumidores de `events`, que ignoran los tipos que no conocen.
- `memory` (cache): LRU acotado, valores copiados, etiquetas por version.
- `noop` (cache): no guarda nada; es el valor por defecto.

## Driver NATS (JetStream)

Adaptador `internal/platform/eventbus/nats`. Requiere un servidor NATS con JetStream activo.

| Variable | Por defecto | Uso |
| --- | --- | --- |
| `NATS_URL` | `nats://localhost:4222` | direccion del servidor. Dentro de la red de compose: `nats://nats:4222` |
| `NATS_STREAM` | `COREDOMAIN` | stream de JetStream que guarda los eventos (letras, cifras, `-` y `_`) |
| `NATS_DUPLICATE_WINDOW` | `2m` | ventana en la que el servidor descarta un `ID` repetido |
| `NATS_USER` / `NATS_PASSWORD` | vacio | autenticacion por usuario y contrasena (juntos) |
| `NATS_TOKEN` | vacio | autenticacion por token. No combinar con usuario y contrasena |
| `NATS_CONNECT_TIMEOUT` | `5s` | tiempo maximo para conectar y preparar el stream |

Las credenciales nunca se escriben en logs: `config.EventBusConfig` y `nats.Config` las ocultan en `String()`.

### Subjects y cabeceras

- El stream captura `corelog.events.>`.
- `Publish` envia cada mensaje a `corelog.events.<tipo>`. Los caracteres del tipo fuera de `[A-Za-z0-9_-]`
  pasan a `_` (`issue.created` se publica como `corelog.events.issue_created`). El tipo exacto viaja en la cabecera
  `Corelog-Type`, asi que el consumidor recibe siempre el tipo original.
- Cabeceras: `Nats-Msg-Id` (el `ID` del mensaje, deduplicacion del servidor), `Corelog-Subject` (clave de orden),
  `Corelog-Content-Type`, `Corelog-Occurred-At` (RFC 3339) y `Corelog-Headers` (cabeceras propias en JSON,
  para conservar mayusculas).

### Semantica de entrega

- **Consumidor durable por nombre.** Cada `Subscription.Name` es un consumidor pull durable con acuse explicito.
  Varias suscripciones con el mismo nombre comparten el consumidor: es el grupo de colas. Un nombre distinto
  recibe todos los mensajes por su cuenta.
- **Una entrega pendiente cada vez.** El consumidor usa `MaxAckPending=1`: un solo mensaje sin acusar a la vez.
  Los mensajes se procesan en el orden del stream, y los miembros de un grupo nunca se ejecutan en paralelo.
  El precio es el rendimiento: un grupo procesa un mensaje por viaje de ida y vuelta al servidor.
- **Orden.** El orden es estricto dentro de un nombre durable, para todos los subjects (es mas fuerte que
  el orden por clave). El `Subject` no forma parte del subject de transporte: una suscripcion con filtro de
  `Subject` consume todos los mensajes y acusa los que no le corresponden.
- **Acuse y reintentos.** `nil` acusa. `ErrPermanent` termina el mensaje y llama a `OnDeadLetter`.
  Cualquier otro error se reintenta con `NakWithDelay(Backoff(intento))`. Al llegar a `MaxDeliver` se termina
  y se llama a `OnDeadLetter`. El `AckWait` del servidor es el de la suscripcion mas 5 segundos, para que el
  adaptador agote el tiempo del manejador antes que el servidor.
- **Reinicio.** Los consumidores son durables: JetStream guarda la posicion y los contadores de entrega. Una
  suscripcion que vuelve con el mismo nombre continua tras el ultimo mensaje acusado.
- **Cierre.** `Close` de la suscripcion detiene el consumidor y espera al manejador en curso. `Close` del bus
  detiene las suscripciones y vacia la conexion (`Drain`). Una entrega interrumpida por el cierre se devuelve
  al instante y cuenta como intento.

### Limites

- **Deduplicacion acotada.** El servidor recuerda los `ID` solo durante `NATS_DUPLICATE_WINDOW` (2 minutos
  por defecto), no las 24 horas del puerto. Un `ID` repetido despues de esa ventana se guarda otra vez.
- **Sin cola de mensajes muertos.** `OnDeadLetter` es la unica senal. El mensaje terminado sigue en el stream.
- **Retencion.** El stream no tiene limite de edad: los limites son los del servidor
  (`max_file_store` y `max_memory_store` en `deploy/nats/nats-server.conf`). Revisar el uso de disco.
- **Rendimiento.** Un solo mensaje sin acusar por consumidor limita el caudal. Un grupo de colas no escala
  con mas miembros mientras el mensaje en curso no termine.
- **Orden por clave con paralelismo.** Si hiciera falta paralelismo con orden por clave, habria que repartir
  las claves en varios consumidores (una particion por consumidor). El adaptador no lo hace hoy.

### Despliegue opcional (compose)

`deploy/compose/nats.yml` es un overlay opcional: imagen `nats:2.15.3-alpine`, volumen con nombre para JetStream,
limite de memoria de 256 MB, healthcheck en `/healthz` del puerto 8222 y el puerto 4222 solo dentro de la red de
compose. El puerto de monitorizacion se publica en `127.0.0.1` (`NATS_MONITOR_PORT`, por defecto 8222). Ejecutarlo
desde la raiz del repositorio, para que las rutas relativas resuelvan:

```sh
docker compose --project-directory . -f deploy/compose/nats.yml up -d
```

### Ejecutar la suite de conformidad contra NATS

La suite de `bustest` corre contra un servidor real si se define `CORELOG_TEST_NATS_URL`; sin esa variable las
pruebas se saltan con un aviso. Cada escenario usa su propio stream y su propio subject raiz, y borra el stream al terminar.

```sh
docker run -d --name nats-test -p 127.0.0.1:4222:4222 nats:2.15.3-alpine -js
CORELOG_TEST_NATS_URL=nats://127.0.0.1:4222 go test ./internal/platform/eventbus/nats/ -count=1 -p 1 -v
docker rm -f nats-test
```

Los 11 escenarios de `bustest` pasan contra NATS. Ninguno se omite.

## Anadir un adaptador (RabbitMQ, Redis o Valkey)

1. Crear el paquete `internal/platform/eventbus/<driver>` (o `cache/<driver>`) que implemente el puerto.
   No importar nada del dominio.
2. Escribir `<driver>_test.go` que llame a `bustest.Run` (o `cachetest.Run`) con una fabrica del adaptador.
3. Anadir el caso al `switch` de `selector.Open` y el valor permitido en la validacion de `config/eventbus.go`
   o `config/cache.go`.
4. Anadir las variables nuevas a `.env.example` y a la tabla de este documento.

## Ejecutar la suite de conformidad

```sh
go test ./internal/platform/eventbus/... ./internal/platform/cache/... -count=1 -p 2
```

Los escenarios de `bustest` y `cachetest` estan numerados en la documentacion del paquete, para que
otro lenguaje pueda reimplementarlos. Las pruebas de `postgres` se saltan sin
`CORELOG_TEST_DATABASE_URL`.
