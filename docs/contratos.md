# Contratos compartidos

El directorio `contracts/` guarda los contratos que comparten el monolito Go y los servicios que vendrán (realtime, chat, meet, worker). Hoy contiene los esquemas de eventos de dominio en Protocol Buffers y el código Go generado a partir de ellos. La API REST sigue documentada en `openapi.yaml`, en la raíz.

## Estructura

| Ruta | Contenido |
| --- | --- |
| `contracts/buf.yaml` | Módulo de buf: reglas de lint `STANDARD` y de compatibilidad `FILE` |
| `contracts/buf.gen.yaml` | Generación de código (Go hacia `contracts/gen/go`) |
| `contracts/proto/corelog/<dominio>/v1/*.proto` | Esquemas, un paquete por dominio y versión |
| `contracts/gen/go/` | Código generado; se versiona y nunca se edita a mano |
| `contracts/events/events.md` | Catálogo de eventos: tipo, payload JSON, productor y consumidores |
| `contracts/envelope_test.go` | Pruebas de ida y vuelta y de bytes de referencia (golden) |

## Sobre de eventos

Todo evento viaja dentro de `corelog.events.v1.EventEnvelope`: `id`, `type`, `aggregate_type`, `aggregate_id`, `organization_id`, `actor_id`, `occurred_at`, `schema_version`, `correlation_id`, `causation_id` y `payload`. El payload son bytes con su `payload_content_type`: los eventos actuales llevan JSON (`application/json`) y los nuevos pueden llevar un mensaje protobuf (`application/x-protobuf; type=<mensaje>`). Así un consumidor solo decodifica los tipos que entiende y reenvía el resto sin tocarlo.

## Añadir un evento

1. Crea o amplía un archivo en `contracts/proto/corelog/events/v1/` con el mensaje del payload (campos en `snake_case`, enums con valor `_UNSPECIFIED = 0`).
2. Documenta el tipo (cadena `type`), el payload, el productor y los consumidores en `contracts/events/events.md`.
3. Ejecuta `make contracts-lint` y `make contracts-generate`.
4. Añade una prueba en `contracts/` con una ida y vuelta y, si el formato ya está en producción, bytes de referencia.
5. Versiona juntos los `.proto`, el código generado y el catálogo.

## Añadir la API de un servicio

Crea el paquete `contracts/proto/corelog/<servicio>/v1/` con sus mensajes y su `service`. Añade los plugins que necesiten los clientes en `contracts/buf.gen.yaml` (hay un ejemplo comentado para TypeScript); los lenguajes nuevos se incorporan solo cuando un consumidor los usa.

## Regla de versionado

- Dentro de `v1` solo se añaden campos nuevos, con número nuevo. Nunca se cambia el tipo ni el número de un campo, ni se reutiliza un número eliminado (usa `reserved`).
- No se eliminan ni se renombran campos, mensajes, enums ni valores de enum en `v1`.
- Un cambio incompatible exige un paquete nuevo `v2` que convive con `v1`.
- Despliegue en dos versiones: primero se publican los consumidores que entienden lo nuevo y después los productores que lo emiten; `v1` se retira solo cuando ningún servicio lo usa.
- `buf breaking` en CI compara contra `main` y bloquea los cambios incompatibles.

## Uso local

No hace falta instalar buf: los objetivos usan `go run github.com/bufbuild/buf/cmd/buf@v1.50.0` (versión fijada). La generación descarga el plugin remoto de Go, así que necesita red.

| Comando | Qué hace |
| --- | --- |
| `make contracts-lint` | Valida los esquemas |
| `make contracts-breaking` | Compara con la rama `main` (falla mientras `main` no tenga `contracts/`; para otra rama usa `CONTRACTS_AGAINST`) |
| `make contracts-generate` | Regenera `contracts/gen/go` |
| `make contracts-check` | Regenera y falla si el código versionado difiere |
| `go test ./contracts/...` | Pruebas del sobre y de los eventos |

El flujo `.github/workflows/contracts.yml` ejecuta lint, compatibilidad, comprobación de generación y compilación cuando cambia `contracts/**`.

## Catálogo de eventos

Consulta `contracts/events/events.md`. Incluye la correspondencia entre la fila del outbox `domain_events` y el sobre, y una lista de desajustes detectados entre productores y consumidores.
