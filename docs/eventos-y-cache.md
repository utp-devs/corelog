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
| `EVENTBUS_DRIVER` | `memory`, `postgres` | `memory` | `memory` en un proceso; `postgres` usa la tabla `domain_events` |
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

## Anadir un adaptador (NATS, RabbitMQ, Redis o Valkey)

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
