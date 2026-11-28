# Plantillas de nginx del host para la pasarela (Traefik)

Plantillas versionadas del nuevo reparto de vhosts del nginx del host (el contenedor `nginx` con ModSecurity/CRS, Anubis, GeoIP y fail2ban descrito en `docs/vps/`). **No se aplican solas**: este directorio es el estado deseado; copiarlo al servidor es un paso manual y reversible. Explicación completa de la arquitectura: [docs/gateway.md](../../../docs/gateway.md).

| Archivo | Destino en el VPS (`/opt/nginx/...`) | Qué hace |
| --- | --- | --- |
| `sites-enabled/00-default.conf` | `sites-enabled/00-default.conf` | Sin cambios: dominio desconocido o IP directa responde 444 y el handshake TLS con SNI desconocido se rechaza |
| `sites-enabled/20-corelog-api.conf` | `sites-enabled/` | `api.corelog.utpdevs.dev`: TLS, GeoIP, `block-attacks`, `api_limit`, `auth_limit`, SSE sin búfer (1 h); reenvía a `127.0.0.1:18000` |
| `sites-enabled/30-corelog-web.conf` | `sites-enabled/` | `corelog.utpdevs.dev`: igual y con la puerta de Anubis; reenvía a Traefik en lugar de al contenedor `ui` |
| `sites-enabled/10-corelog-modules.conf` | `sites-enabled/` | Un solo vhost para `<modulo>.corelog.utpdevs.dev`: TLS, `block-attacks`, `api_limit`, cabeceras, Anubis opcional |
| `conf.d/corelog-modules.conf` | `conf.d/` | Mapas: nombres reservados (devuelven 444) y módulos que llevan Anubis |
| `snippets/anubis-gate-module.conf` | `snippets/` | La misma puerta que `anubis-gate.conf`, pero la decisión de saltarla depende del módulo |
| `snippets/proxy-params-stream.conf` | `snippets/` | `proxy-params.conf` para flujos SSE: sin búfer y lectura de 1 h (nginx no admite repetir `proxy_read_timeout` en un `location`) |
| `test/run.sh` | (no se copia) | Valida con `nginx -t` en un contenedor y, opcionalmente, prueba el encadenamiento real contra un Traefik |

Todo lo demás se reutiliza tal cual del servidor: `ssl-params.conf`, `block-attacks.conf`, `proxy-params.conf`, `anubis-gate.conf`, `security-headers-app.conf`, `security-headers-anubis.conf`, `conf.d/anubis-map.conf`, `conf.d/security-maps.conf` y las zonas de `nginx.conf` (`api_limit`, `auth_limit`, `req_limit_per_ip`, `$connection_upgrade`, `$is_blocked_country`).

## Supuestos que debes comprobar en el servidor

Los snippets reales del servidor no están en el repositorio: `docs/vps/recursos/nginx/` contiene la versión de referencia con `example.com`, y es la que se usó para las pruebas. Antes de aplicar:

1. El certificado comodín está en `/etc/letsencrypt/live/utpdevs.dev/` (cambia las dos líneas `ssl_certificate*` de cada vhost si el linaje se llama distinto: `ls /etc/letsencrypt/live/`).
2. Los snippets del servidor se llaman y se comportan como en `docs/vps/recursos/nginx/snippets/` (en especial `proxy-params.conf` con `proxy_read_timeout 60s` y `Connection $connection_upgrade`, y `security-headers-app.conf` con la CSP real).
3. El nginx real tiene los módulos `brotli` y `headers-more` (los vhosts usan `brotli off;`). La imagen de nginx estándar no los trae: `test/run.sh` los quita de una copia temporal.
4. Anubis escucha en `127.0.0.1:10020` como en `anubis-gate.conf`.

## Probar sin tocar nada

Desde la raíz del repositorio (en un equipo con Docker; no hace falta el VPS):

```bash
sh deploy/vps/nginx/test/run.sh                              # solo nginx -t con certificados autofirmados
TRAEFIK_CONTAINER=<contenedor-traefik> sh deploy/vps/nginx/test/run.sh   # además prueba nginx -> Traefik
sh deploy/vps/nginx/test/headers-dedup.sh               # cada cabecera de seguridad aparece una sola vez (levanta hdr-*)
```

`headers-dedup.sh` levanta tres contenedores temporales (`hdr-api`, `hdr-ui`, `hdr-host`) en una red propia, publica el 443 en el puerto 18200 y los elimina al terminar. Con `HDR_REF=HEAD` prueba los archivos originales y debe fallar. Detalle de la regla en [docs/vps/07-nginx-configuracion.md](../../../docs/vps/07-nginx-configuracion.md#una-sola-copia-de-cada-cabecera).

En el servidor, con las plantillas ya copiadas a una carpeta de prueba (no a la activa):

```bash
nginx -t                                        # envoltorio del host (docs/vps/10)
curl -sk --resolve api.corelog.utpdevs.dev:443:127.0.0.1 https://api.corelog.utpdevs.dev/health
curl -sk --resolve corelog.utpdevs.dev:443:127.0.0.1 -o /dev/null -w '%{http_code}\n' https://corelog.utpdevs.dev/
curl -sk --resolve sample.corelog.utpdevs.dev:443:127.0.0.1 https://sample.corelog.utpdevs.dev/
curl -s -H 'Host: api.corelog.utpdevs.dev' http://127.0.0.1:18000/health      # Traefik directo, sin nginx
```

## Orden de despliegue (un vhost cada vez)

Nunca cambies los tres a la vez. Cada paso termina con `nginx -t` y una comprobación; si algo falla, se aplica la reversión de la sección siguiente.

0. **Copia de seguridad** (obligatoria, es lo que permite revertir con un solo comando):
   ```bash
   B=/opt/nginx/backup-$(date +%Y%m%d-%H%M%S)
   mkdir -p "$B" && cp -a /opt/nginx/sites-enabled /opt/nginx/conf.d /opt/nginx/snippets "$B"/
   echo "$B" > /opt/nginx/.last-backup
   ```
1. **Traefik primero**: añade la pasarela con `docker compose ... -f deploy/compose/gateway.yml up -d` y comprueba que `curl -H 'Host: api.corelog.utpdevs.dev' http://127.0.0.1:18000/health` responde y que el contenedor está `healthy`. Nginx todavía no la usa: nada cambia para los usuarios.
2. **Añade los archivos nuevos que no chocan con nada**: `conf.d/corelog-modules.conf`, `snippets/anubis-gate-module.conf`, `snippets/proxy-params-stream.conf` y `sites-enabled/10-corelog-modules.conf` (nombres `<modulo>.corelog.utpdevs.dev`, que hoy no tienen vhost). `nginx -t && systemctl reload nginx`. Prueba con el servicio de ejemplo (`--profile sample`).
3. **API**: en el archivo antiguo quita `api.corelog.utpdevs.dev` del `server_name` del bloque del puerto 80 y borra su bloque 443; copia `20-corelog-api.conf`. `nginx -t && systemctl reload nginx`. Comprueba inicio de sesión, una lectura y el flujo de notificaciones (llegan eventos cada pocos segundos, latido de 20 s). Deja pasar unos minutos y mira `docker logs` de Traefik y `/var/log/nginx/error.log`.
4. **Web**: igual con `corelog.utpdevs.dev` y `30-corelog-web.conf`. Comprueba que se muestra el reto de Anubis la primera vez, que la aplicación carga y que las llamadas a `/api` siguen funcionando en el mismo origen.
5. Cuando lleve estable al menos una semana, el archivo antiguo se archiva (no se borra de la copia de seguridad).

Si un nombre figura en el `server_name` de dos bloques, nginx avisa (`conflicting server name ... ignored`) pero no falla: el aviso significa que olvidaste quitar el bloque antiguo.

## Reversión con un comando

```bash
B=$(cat /opt/nginx/.last-backup) && rm -rf /opt/nginx/sites-enabled /opt/nginx/conf.d /opt/nginx/snippets \
  && cp -a "$B"/sites-enabled "$B"/conf.d "$B"/snippets /opt/nginx/ && nginx -t && systemctl reload nginx
```

Funciona porque los puertos `127.0.0.1:18080` (API) y `127.0.0.1:18081` (interfaz) del compose de producción **siguen publicados** con la pasarela; el nginx antiguo habla directamente con ellos. Si la reversión es de un solo vhost, restaura solo ese archivo de la copia y quita el nuevo. La pasarela puede quedarse encendida: sin tráfico no consume nada relevante.

## Qué no se probó

- ModSecurity, GeoIP real, `brotli`, `headers-more` y los snippets reales del servidor (solo la versión de referencia de `docs/vps/`).
- Anubis real (la prueba comprobó que, si Anubis no responde, la puerta falla abierta como antes).
- El certificado comodín real y HTTP/3 (la imagen de prueba usa certificados autofirmados).
