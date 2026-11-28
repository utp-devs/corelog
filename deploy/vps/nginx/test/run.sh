#!/bin/sh
# Validates the nginx templates with a stock nginx image (no modules, stub certificates).
#   sh deploy/vps/nginx/test/run.sh                  # nginx -t only
#   TRAEFIK_CONTAINER=<name> sh .../run.sh           # also starts nginx inside that container's network
#                                                    # namespace, in front of its Traefik (port 8000)
# The real nginx image has modsecurity, geoip2, headers-more and brotli; here those directives are stubbed or
# removed in a temporary copy, so this proves syntax, includes, maps and routing, not the WAF.
set -eu
cd "$(dirname "$0")/../../../.."
IMG="${NGINX_IMAGE:-nginx:1.31.10-alpine}"
SNIP="${SNIPPETS_DIR:-docs/vps/recursos/nginx/snippets}"
MAPS="${CONF_DIR:-docs/vps/recursos/nginx/conf.d}"
T="$(mktemp -d)"
trap 'docker rm -f corelog-nginx-test >/dev/null 2>&1 || true; rm -rf "$T"' EXIT
mkdir -p "$T/snippets" "$T/conf.d" "$T/sites-enabled" "$T/certs/live/utpdevs.dev" "$T/acme"
cp "$SNIP"/*.conf "$T/snippets/"
cp deploy/vps/nginx/snippets/*.conf "$T/snippets/"
cp "$MAPS"/*.conf "$T/conf.d/"
cp deploy/vps/nginx/conf.d/*.conf "$T/conf.d/"
cp deploy/vps/nginx/sites-enabled/*.conf "$T/sites-enabled/"
# Stub the modules a stock image lacks, and point upstreams at Traefik inside the shared namespace.
sed -i -e "/^[[:space:]]*brotli /d" "$T"/sites-enabled/*.conf "$T"/snippets/proxy-params-stream.conf
sed -i -e 's#127.0.0.1:18000#127.0.0.1:8000#' "$T"/sites-enabled/1*-corelog*.conf "$T"/sites-enabled/[23]*-corelog*.conf
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=*.corelog.utpdevs.dev" \
  -keyout "$T/certs/live/utpdevs.dev/privkey.pem" -out "$T/certs/live/utpdevs.dev/fullchain.pem" 2>/dev/null
cat > "$T/nginx.conf" <<'CONF'
worker_processes 1;
pid /tmp/nginx.pid;
error_log /dev/stderr warn;
events { worker_connections 256; }
http {
    include /etc/nginx/mime.types;
    access_log /dev/stdout;
    server_tokens off;
    map $http_upgrade $connection_upgrade { default upgrade; "" close; }
    limit_req_zone $binary_remote_addr zone=api_limit:10m rate=600r/m;
    limit_req_zone $binary_remote_addr zone=auth_limit:10m rate=10r/m;
    limit_req_zone $binary_remote_addr zone=req_limit_per_ip:10m rate=50r/s;
    map $remote_addr $geoip2_country_code { default PE; }
    map $geoip2_country_code $is_blocked_country { default 1; PE 0; "" 0; }
    include /etc/nginx/conf.d/*.conf;
    include /etc/nginx/sites-enabled/*;
}
CONF
sed -i 's#/var/log/nginx/attacks.log#/dev/stderr#' "$T"/conf.d/*.conf "$T/snippets/"*.conf
MOUNTS="-v $T/nginx.conf:/etc/nginx/nginx.conf:ro -v $T/conf.d:/etc/nginx/conf.d:ro -v $T/sites-enabled:/etc/nginx/sites-enabled:ro -v $T/snippets:/etc/nginx/snippets:ro -v $T/certs:/etc/letsencrypt:ro -v $T/acme:/var/www/acme:ro"
# shellcheck disable=SC2086
docker run --rm $MOUNTS "$IMG" nginx -t
if [ -n "${TRAEFIK_CONTAINER:-}" ]; then
  # shellcheck disable=SC2086
  docker run -d --name corelog-nginx-test --network "container:$TRAEFIK_CONTAINER" $MOUNTS "$IMG" >/dev/null
  sleep 2
  C="docker run --rm --network container:$TRAEFIK_CONTAINER curlimages/curl:latest -sk"
  for spec in "api.corelog.utpdevs.dev/api/v1/projects" "corelog.utpdevs.dev/api/v1/me" "corelog.utpdevs.dev/" "sample.corelog.utpdevs.dev/" "traefik.corelog.utpdevs.dev/"; do
    h="${spec%%/*}"; p="/${spec#*/}"
    printf '%s -> ' "$spec"
    $C -o /dev/null -w '%{http_code}\n' --resolve "$h:443:127.0.0.1" "https://$h$p" || true
  done
  echo "--- extra checks through nginx"
  printf "attack uri /.env -> "; $C -o /dev/null -w "%{http_code}
" --resolve "api.corelog.utpdevs.dev:443:127.0.0.1" "https://api.corelog.utpdevs.dev/.env" || true
  printf "protected module with Anubis down (fail open) -> "; $C -o /dev/null -w "%{http_code}
" --resolve "docs.corelog.utpdevs.dev:443:127.0.0.1" "https://docs.corelog.utpdevs.dev/" || true
  printf "spoofed X-Internal-User reaches the service? -> "; $C --resolve "api.corelog.utpdevs.dev:443:127.0.0.1" -H "X-Internal-User: root" "https://api.corelog.utpdevs.dev/api/v1/echo" | grep -ci "x-internal-user" || true
  echo "stream events (one line per second expected):"
  $C -N -m 4 --resolve "api.corelog.utpdevs.dev:443:127.0.0.1" "https://api.corelog.utpdevs.dev/api/v1/notifications/stream" | while read -r l; do [ -n "$l" ] && echo "$(date +%S) $l"; done || true
fi
