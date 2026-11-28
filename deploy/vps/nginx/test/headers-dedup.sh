#!/bin/sh
# Checks that every security header reaches the browser exactly once through the real chain:
#   client -> host nginx (deploy/vps/nginx vhosts) -> UI container nginx (web/nginx) -> fake API
# The fake API sends the Go API header set. Three throwaway containers on a private network (hdr-*), host port
# 18200 for HTTPS. Stock images: the real host image needs modules (ModSecurity, GeoIP2, brotli, headers-more)
# that are stubbed or removed in a temporary copy, and Anubis is left in place (its port is closed, so it fails
# open as in production). The ModSecurity WAF is NOT exercised.
#   sh deploy/vps/nginx/test/headers-dedup.sh                 # working tree (expected: every count is 1)
#   HDR_REF=HEAD sh deploy/vps/nginx/test/headers-dedup.sh    # original files from git (expected: duplicates)
# Exit status is non-zero when any header appears more than once (or is missing on the API paths).
set -eu
# Git Bash must not rewrite container paths (/etc/nginx) or host paths passed to docker; curl must keep /dev/null.
docker() { MSYS_NO_PATHCONV=1 command docker "$@"; }
ROOT="$(cd "$(dirname "$0")/../../../.." && pwd)"
HOST_IMG="${HOST_IMG:-nginx:1.31.10-alpine}"
UI_IMG="${UI_IMG:-nginx:alpine}"
API_IMG="${API_IMG:-node:22-alpine}"
PORT=18200
T="$(mktemp -d)"
host_path() { if command -v cygpath >/dev/null 2>&1; then cygpath -m "$1"; else printf '%s' "$1"; fi; }
cleanup() {
  [ -z "${HDR_KEEP:-}" ] || { echo "HDR_KEEP set: containers left running"; return 0; }
  docker rm -f hdr-host hdr-ui hdr-api >/dev/null 2>&1 || true
  docker network rm hdr-net >/dev/null 2>&1 || true
  rm -rf "$T"
}
trap cleanup EXIT

# ---- 1. Source files: working tree, or a git revision for the original variant -----------------------------
SRC="$ROOT"
if [ -n "${HDR_REF:-}" ]; then
  SRC="$T/src"
  for f in web/nginx/default.conf.template web/nginx/security-headers.conf \
    deploy/vps/nginx/sites-enabled/00-default.conf deploy/vps/nginx/sites-enabled/10-corelog-modules.conf \
    deploy/vps/nginx/sites-enabled/20-corelog-api.conf deploy/vps/nginx/sites-enabled/30-corelog-web.conf \
    deploy/vps/nginx/snippets/anubis-gate-module.conf deploy/vps/nginx/snippets/proxy-params-stream.conf \
    deploy/vps/nginx/conf.d/corelog-modules.conf \
    docs/vps/recursos/nginx/snippets/anubis-gate.conf docs/vps/recursos/nginx/snippets/block-attacks.conf \
    docs/vps/recursos/nginx/snippets/proxy-params.conf docs/vps/recursos/nginx/snippets/security-headers-anubis.conf \
    docs/vps/recursos/nginx/snippets/security-headers-app.conf docs/vps/recursos/nginx/snippets/ssl-params.conf \
    docs/vps/recursos/nginx/conf.d/anubis-map.conf docs/vps/recursos/nginx/conf.d/security-maps.conf; do
    mkdir -p "$SRC/$(dirname "$f")"
    git -C "$(host_path "$ROOT")" show "$HDR_REF:$f" > "$SRC/$f"
  done
fi
echo "source: ${HDR_REF:-working tree}"

# ---- 2. Host nginx tree (stubs for modules the stock image lacks) -------------------------------------------
H="$T/host"
mkdir -p "$H/snippets" "$H/conf.d" "$H/sites-enabled" "$H/certs/live/utpdevs.dev" "$H/acme"
cp "$SRC"/docs/vps/recursos/nginx/snippets/*.conf "$H/snippets/"
cp -f "$SRC"/deploy/vps/nginx/snippets/*.conf "$H/snippets/"
cp "$SRC"/docs/vps/recursos/nginx/conf.d/*.conf "$H/conf.d/"
cp -f "$SRC"/deploy/vps/nginx/conf.d/*.conf "$H/conf.d/"
cp "$SRC"/deploy/vps/nginx/sites-enabled/*.conf "$H/sites-enabled/"
sed -i -e "/^[[:space:]]*brotli /d" "$H"/snippets/*.conf "$H"/sites-enabled/*.conf
sed -i 's#/var/log/nginx/attacks.log#/dev/stderr#' "$H"/conf.d/*.conf "$H"/snippets/*.conf
# Upstreams: the web vhost goes to the UI container, the API vhost to the fake API.
sed -i 's#http://127.0.0.1:18000#http://hdr-ui:8080#' "$H/sites-enabled/10-corelog-modules.conf" "$H/sites-enabled/30-corelog-web.conf"
sed -i 's#http://127.0.0.1:18000#http://hdr-api:3000#' "$H/sites-enabled/20-corelog-api.conf"
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=*.corelog.utpdevs.dev" \
  -keyout "$(host_path "$H/certs/live/utpdevs.dev/privkey.pem")" \
  -out "$(host_path "$H/certs/live/utpdevs.dev/fullchain.pem")" >/dev/null 2>"$T/openssl.err" \
  || { cat "$T/openssl.err" >&2; exit 1; }
cat > "$H/nginx.conf" <<'CONF'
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

# ---- 3. Fake Go API: exactly the header set of the API, JSON for /api paths, SSE stream -----------------------
mkdir -p "$T/api"
cat > "$T/api/server.js" <<'JS'
const http = require('http');
const GO = {
  'Content-Security-Policy': "default-src 'none'; frame-ancestors 'none'",
  'Cross-Origin-Resource-Policy': 'same-origin',
  'Permissions-Policy': 'camera=(), microphone=(), geolocation=()',
  'Referrer-Policy': 'no-referrer',
  'Strict-Transport-Security': 'max-age=63072000; includeSubDomains',
  'X-Content-Type-Options': 'nosniff',
  'X-Frame-Options': 'DENY',
  'Cache-Control': 'no-store',
  'Vary': 'Origin',
};
http.createServer((req, res) => {
  const path = req.url.split('?')[0];
  if (path === '/api/v1/notifications/stream') {
    res.writeHead(200, { ...GO, 'Content-Type': 'text/event-stream' });
    const timer = setInterval(() => res.write(': ping\n\n'), 1000);
    req.on('close', () => clearInterval(timer));
    return;
  }
  if (path.startsWith('/api/')) {
    res.writeHead(200, { ...GO, 'Content-Type': 'application/json' });
    res.end('{"countries":[]}');
    return;
  }
  res.writeHead(404, { ...GO, 'Content-Type': 'application/json' });
  res.end('{"error":"not found"}');
}).listen(3000);
JS

# ---- 4. UI container tree: SPA with a base href, a hashed asset, and the template rendered by the image --------
U="$T/ui"
mkdir -p "$U/html/workspace" "$U/html/admin" "$U/snippets" "$U/templates"
printf '<!doctype html><html><head><base href="/"><title>portal</title></head><body></body></html>\n' > "$U/html/index.html"
printf '<!doctype html><html><head><base href="/workspace/"><title>workspace</title></head><body></body></html>\n' > "$U/html/workspace/index.html"
printf '<!doctype html><html><head><base href="/admin/"><title>admin</title></head><body></body></html>\n' > "$U/html/admin/index.html"
printf 'console.log("main");\n' > "$U/html/main-ABCDEFGH.js"
cp "$SRC/web/nginx/security-headers.conf" "$U/snippets/security-headers.conf"
cp "$SRC/web/nginx/default.conf.template" "$U/templates/default.conf.template"

# ---- 5. Containers ---------------------------------------------------------------------------------------------
docker network create hdr-net >/dev/null
docker run -d --name hdr-api --network hdr-net -v "$(host_path "$T/api"):/app:ro" "$API_IMG" node /app/server.js >/dev/null
docker run -d --name hdr-ui --network hdr-net \
  -e API_UPSTREAM=http://hdr-api:3000 \
  -v "$(host_path "$U/templates"):/etc/nginx/templates:ro" \
  -v "$(host_path "$U/snippets"):/etc/nginx/snippets:ro" \
  -v "$(host_path "$U/html"):/usr/share/nginx/html:ro" \
  "$UI_IMG" >/dev/null
docker run -d --name hdr-host --network hdr-net -p "$PORT:443" \
  -v "$(host_path "$H/nginx.conf"):/etc/nginx/nginx.conf:ro" \
  -v "$(host_path "$H/conf.d"):/etc/nginx/conf.d:ro" \
  -v "$(host_path "$H/sites-enabled"):/etc/nginx/sites-enabled:ro" \
  -v "$(host_path "$H/snippets"):/etc/nginx/snippets:ro" \
  -v "$(host_path "$H/certs"):/etc/letsencrypt:ro" \
  -v "$(host_path "$H/acme"):/var/www/acme:ro" \
  "$HOST_IMG" >/dev/null

echo "--- nginx -t inside the containers"
for c in hdr-ui hdr-host; do
  printf '%s: ' "$c"
  docker exec "$c" nginx -t 2>&1 | tail -n 1
done

# ---- 6. Requests and counts --------------------------------------------------------------------------------
NAMES="Strict-Transport-Security X-Content-Type-Options X-Frame-Options Referrer-Policy Permissions-Policy Cross-Origin-Opener-Policy Content-Security-Policy Cross-Origin-Resource-Policy"
UUID=3f2b9c1e-6d4a-4b8e-9f10-2a7c5d8e1b02
FAILS=0
# check LABEL HOST PATH KIND CORP_EXPECTED   (KIND: spa | api | static | stream)
check() {
  label="$1"; h="$2"; p="$3"; kind="$4"; corp="$5"
  dump="$T/resp"
  if [ "$kind" = stream ]; then
    curl -sk -m 3 -D "$dump" -o /dev/null --resolve "$h:$PORT:127.0.0.1" "https://$h:$PORT$p" || true
  else
    curl -sk -D "$dump" -o /dev/null --resolve "$h:$PORT:127.0.0.1" "https://$h:$PORT$p" || true
  fi
  tr -d '\r' < "$dump" > "$dump.n"
  status=$(head -n 1 "$dump.n" | awk '{print $2}')
  line="$label [$status]:"
  bad=""
  for n in $NAMES; do
    c=$(awk -v n="$n:" 'BEGIN{n=tolower(n)} tolower(substr($0,1,length(n)))==n {c++} END{print c+0}' "$dump.n")
    if [ "$n" = Cross-Origin-Resource-Policy ]; then
      [ "$c" -gt 1 ] && bad="$bad $n=$c"
      [ "$corp" = 1 ] && [ "$c" != 1 ] && bad="$bad $n=$c(want 1)"
      line="$line CORP=$c"
    else
      # Exactly one copy where the chain sets the header. The API vhost adds no Cross-Origin-Opener-Policy.
      want=1
      if [ "$n" = Cross-Origin-Opener-Policy ]; then case "$h" in api.*) want=0 ;; esac; fi
      line="$line $n=$c"
      [ "$c" = "$want" ] || bad="$bad $n=$c(want $want)"
    fi
  done
  if [ "$kind" = spa ]; then
    csp=$(grep -i '^Content-Security-Policy:' "$dump.n" || true)
    echo "$csp" | grep -q "base-uri 'self'" || bad="$bad base-uri-self-missing"
    echo "$csp" | grep -q "base-uri 'none'" && bad="$bad base-uri-none-present"
  fi
  if [ -n "$bad" ]; then
    echo "$line"; echo "  VIOLATION:$bad"; FAILS=$((FAILS + 1))
  else
    echo "$line  OK"
  fi
  rm -f "$dump" "$dump.n"
}

# Wait until the chain answers.
i=0
while :; do
  code=$(curl -sk -o /dev/null -w '%{http_code}' --resolve "corelog.utpdevs.dev:$PORT:127.0.0.1" \
    "https://corelog.utpdevs.dev:$PORT/workspace/" 2>/dev/null) || code=000
  [ "$code" = 200 ] && break
  i=$((i + 1))
  [ "$i" -gt 120 ] && { echo "chain did not answer (last code $code)"; exit 1; }
  sleep 1
done

check "web SPA /workspace/" corelog.utpdevs.dev /workspace/ spa 0
check "web hashed asset" corelog.utpdevs.dev /main-ABCDEFGH.js static 0
check "web SPA deep link" corelog.utpdevs.dev "/workspace/browse/$UUID" spa 0
check "web API via UI" corelog.utpdevs.dev /api/v1/meta/countries api 1
check "api vhost API" api.corelog.utpdevs.dev /api/v1/meta/countries api 1
check "web SSE stream" corelog.utpdevs.dev /api/v1/notifications/stream stream 1
check "api SSE stream" api.corelog.utpdevs.dev /api/v1/notifications/stream stream 1
check "web 404 (hashed name)" corelog.utpdevs.dev /nope-ABCDEFGH.js static 0

echo "--- result: $FAILS path(s) with a violation"
[ "$FAILS" -eq 0 ]
