#!/usr/bin/env bash
# End-to-end test of W3C trace propagation through the whole request path, in a throwaway Docker project:
#
#   client -> stand-in host nginx (ngx_otel_module) -> Traefik -> UI nginx (ngx_otel_module) -> API (Go)
#   (the API host goes from Traefik straight to the API, without the UI nginx)
#
# Every hop exports its spans to the OpenTelemetry Collector, which sends them to Jaeger. The script sends
# requests with and without an incoming traceparent, reads the traces back from the Jaeger query API, prints the
# spans of each trace (service, span, parent, start, duration, status) and measures the latency and the idle
# memory of the UI container with tracing on and off.
#
# Everything runs in the compose project "trace-chain" with containers named tchain-*, host ports 17650-17651 and
# a generated compose file in a temporary directory, removed on exit. The only existing container used is
# corelog-local-db-1: the script creates the database "tchain" there, runs the migrations and drops it at the end.
#
# Usage (repository root, Docker Desktop running, corelog-local-db-1 running):
#   sh deploy/gateway/test/trace-chain.sh
# Environment (all optional):
#   UI_IMAGE            web image with the OpenTelemetry module (default tchain-ui; build it from web/ first)
#   CHAIN_DB_PASSWORD   password of the corelog role of corelog-local-db-1 (default: the local development value)
#   CHAIN_REQUESTS      requests per mode for the latency measurement (default 50)
#   CHAIN_MODES         modes to run, space separated (default "on off")
set -euo pipefail

export MSYS_NO_PATHCONV=1

ROOT="$(cd "$(dirname "$0")/../../.." && pwd)"
ROOT_W="$(cygpath -m "$ROOT" 2>/dev/null || echo "$ROOT")"
WORK="$(mktemp -d)"
WORK_W="$(cygpath -m "$WORK" 2>/dev/null || echo "$WORK")"
PROJECT=trace-chain
UI_IMAGE="${UI_IMAGE:-tchain-ui}"
DB_PASSWORD="${CHAIN_DB_PASSWORD:-corelog}"
REQUESTS="${CHAIN_REQUESTS:-50}"
MODES="${CHAIN_MODES:-on off}"
TRAEFIK_RATE="${CHAIN_TRAEFIK_RATE:-1.0}"
RATIO_CHECK="${CHAIN_RATIO_CHECK:-0}"
ENTRY="http://127.0.0.1:17650"
JAEGER="http://127.0.0.1:17651"
DB_CONTAINER=corelog-local-db-1
DB_NAME=tchain

compose() { docker compose -p "$PROJECT" -f "$WORK_W/compose.yml" "$@"; }

cleanup() {
    set +e
    compose down -v --remove-orphans >/dev/null 2>&1
    docker exec "$DB_CONTAINER" psql -U corelog -d postgres -qc "drop database if exists $DB_NAME" >/dev/null 2>&1
    rm -rf "$WORK"
}
trap cleanup EXIT

log() { printf '\n== %s\n' "$*"; }

# Prints the spans of Jaeger traces. argv[2] = "all" prints every trace of the file, otherwise the first one.
cat > "$WORK_W/summarize.js" <<'EOF'
const fs = require("fs");
const data = JSON.parse(fs.readFileSync(process.argv[2], "utf8")).data || [];
const traces = process.argv[3] === "all" ? data : data.slice(0, 1);
if (traces.length === 0) { console.log("  (no trace found)"); process.exit(0); }
const tagOf = (s, k) => { const x = (s.tags || []).find((y) => y.key === k); return x ? String(x.value) : ""; };
for (const t of traces) {
    const start = Math.min(...t.spans.map((s) => s.startTime));
    console.log("  trace " + t.traceID + ", " + t.spans.length + " spans");
    console.log("  service | span | span-id | parent-id | start ms | duration ms | status | attributes");
    for (const s of t.spans.slice().sort((a, b) => a.startTime - b.startTime)) {
        const p = t.processes[s.processID];
        const parent = (s.references || []).find((r) => r.refType === "CHILD_OF");
        const status = tagOf(s, "http.response.status_code") || tagOf(s, "http.status_code") || tagOf(s, "http.status");
        const attrs = ["http.request.method", "http.method", "http.route", "http.target", "url.path",
            "traefik.router.name", "traefik.entrypoint.name", "corelog.component"]
            .filter((k) => tagOf(s, k)).map((k) => k + "=" + tagOf(s, k)).join(" ");
        console.log("  " + [p.serviceName, s.operationName, s.spanID, parent ? parent.spanID : "-",
            ((s.startTime - start) / 1000).toFixed(2), (s.duration / 1000).toFixed(2), status || "-", attrs].join(" | "));
    }
    const gw = t.spans.find((s) => t.processes[s.processID].serviceName === "corelog-gateway" && s.operationName === "GET");
    if (gw && process.env.SHOW_TAGS) console.log("  gateway span tags: " + gw.tags.map((x) => x.key + "=" + x.value).join(" "));
}
EOF

# ---- 1. Throwaway database in the local Postgres, migrations, API binary --------------------------------------
log "database $DB_NAME in $DB_CONTAINER (migrations)"
docker exec "$DB_CONTAINER" psql -U corelog -d postgres -qc "drop database if exists $DB_NAME" >/dev/null
docker exec "$DB_CONTAINER" psql -U corelog -d postgres -qc "create database $DB_NAME"
docker run --rm --network corelog-local_default \
    -v "$ROOT_W/migrations/postgres:/migrations:ro" migrate/migrate:v4.17.1 \
    -path=/migrations -database "postgres://corelog:$DB_PASSWORD@$DB_CONTAINER:5432/$DB_NAME?sslmode=disable" up | tail -1

log "API binary (linux/amd64, static) and its image context"
mkdir -p "$WORK_W/api"
(cd "$ROOT" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o "$WORK_W/api/api" ./cmd/api)
cat > "$WORK_W/api/Dockerfile" <<'EOF'
FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY api /app/api
ENTRYPOINT ["/app/api"]
EOF

# ---- 2. Stand-in host nginx (the real host nginx is handled elsewhere) -----------------------------------------
write_standin() { # $1 = on|off
    local otel_main="" otel_block=""
    if [ "$1" = on ]; then
        otel_main="load_module /usr/lib/nginx/modules/ngx_otel_module.so;"
        otel_block="    otel_exporter { endpoint otel-collector:4317; }
    otel_service_name host-nginx-standin;
    otel_trace on;
    otel_trace_context propagate;"
    fi
    mkdir -p "$WORK_W/standin-$1"
    cat > "$WORK_W/standin-$1/nginx.conf" <<EOF
$otel_main
worker_processes 1;
error_log /var/log/nginx/error.log notice;
pid /tmp/nginx.pid;
events { worker_connections 256; }
http {
    client_body_temp_path /tmp/cb; proxy_temp_path /tmp/pt; fastcgi_temp_path /tmp/ft;
    uwsgi_temp_path /tmp/ut; scgi_temp_path /tmp/st;
    access_log off;
$otel_block
    server {
        listen 8000;
        location / {
            proxy_pass http://traefik:8000;
            proxy_http_version 1.1;
            proxy_set_header Host \$host;
            proxy_set_header X-Forwarded-For \$remote_addr;
            proxy_set_header X-Forwarded-Proto http;
            proxy_buffering off;
        }
    }
}
EOF
}

# ---- 3. Compose project: collector, Jaeger, socket proxy, Traefik, stand-in, UI, API ---------------------------
# The services use the images, the static and dynamic configuration files and the labels of
# deploy/compose/observability.yml and deploy/compose/gateway.yml, without the production base file.
write_compose() { # $1 = on|off
    local traefik_cfg="$ROOT_W/deploy/gateway/traefik.yml" ui_otel=false api_telemetry=false
    if [ "$1" = on ]; then
        # The repository file with only sampleRate replaced (CHAIN_TRAEFIK_RATE, default 1.0 for the test).
        sed "s/sampleRate: 0.1 /sampleRate: $TRAEFIK_RATE /" "$ROOT/deploy/gateway/traefik-tracing.yml" > "$WORK/traefik-tracing.yml"
        traefik_cfg="$WORK_W/traefik-tracing.yml"
        ui_otel=true; api_telemetry=true
    fi
    local standin_dir="$WORK_W/standin-$1"
    cat > "$WORK_W/compose.yml" <<EOF
name: trace-chain

x-log: &log
  driver: json-file
  options: {max-size: "5m", max-file: "2"}

services:
  otel-collector:
    image: otel/opentelemetry-collector-contrib:0.166.0
    container_name: tchain-collector
    command: ["--config=/etc/otelcol/config.yaml"]
    volumes:
      - "$ROOT_W/deploy/observability/otel-collector.yml:/etc/otelcol/config.yaml:ro"
    networks: [default, observability]
    logging: *log

  jaeger:
    image: jaegertracing/jaeger:2.20.0
    container_name: tchain-jaeger
    user: "0:0"
    command: ["--config=/etc/jaeger/config.yaml"]
    volumes:
      - "$ROOT_W/deploy/observability/jaeger.yml:/etc/jaeger/config.yaml:ro"
      - jaeger_data:/badger
    ports: ["127.0.0.1:17651:16686"]
    networks: [observability]
    logging: *log

  docker-socket-proxy:
    image: wollomatic/socket-proxy:1.14.0
    container_name: tchain-socket
    # Docker Desktop: the socket is root:root 0660, so the proxy joins group 0 (on a host, use the docker group id).
    user: "65534:0"
    command:
      - -listenip=0.0.0.0
      - -proxyport=2375
      - -allowfrom=traefik
      - -loglevel=INFO
      - '-allowGET=(/v[0-9.]+)?/(_ping|version|info|events|containers/json|containers/[a-zA-Z0-9]+/json|networks)'
      - -allowHEAD=(/v[0-9.]+)?/_ping
    volumes:
      - "/var/run/docker.sock:/var/run/docker.sock:ro"
    networks: [gateway_socket]
    logging: *log

  traefik:
    image: traefik:v3.8.0
    container_name: tchain-traefik
    user: "65532:65532"
    environment:
      USER: traefik
    volumes:
      - "$traefik_cfg:/etc/traefik/traefik.yml:ro"
      - "$ROOT_W/deploy/gateway/dynamic:/etc/traefik/dynamic:ro"
    depends_on: [docker-socket-proxy]
    networks: [default, gateway, gateway_socket]
    logging: *log

  hostnginx:
    image: nginx:1.30-alpine-otel
    container_name: tchain-hostnginx
    restart: "on-failure:10"
    volumes:
      - "$standin_dir/nginx.conf:/etc/nginx/nginx.conf:ro"
    ports: ["127.0.0.1:17650:8000"]
    depends_on: [traefik]
    networks: [default]
    logging: *log

  ui:
    image: $UI_IMAGE
    container_name: tchain-ui
    restart: "on-failure:10"
    environment:
      OTEL_ENABLED: "$ui_otel"
      OTEL_EXPORTER_OTLP_ENDPOINT_GRPC: otel-collector:4317
      API_UPSTREAM: http://api:8080
    networks: [default, gateway]
    labels:
      traefik.enable: "true"
      corelog.gateway: "true"
      traefik.docker.network: corelog_gateway
      traefik.http.services.ui.loadbalancer.server.port: "8080"
      traefik.http.routers.ui.rule: "Host(\`corelog.test\`)"
      traefik.http.routers.ui.priority: "10"
      traefik.http.routers.ui.entrypoints: web
      traefik.http.routers.ui.service: ui
      # The web host sends /api through the UI nginx, which proxies it to the API (this chain's test path).
      traefik.http.routers.ui-api.rule: "Host(\`corelog.test\`) && PathPrefix(\`/api\`)"
      traefik.http.routers.ui-api.priority: "120"
      traefik.http.routers.ui-api.entrypoints: web
      traefik.http.routers.ui-api.service: ui
    depends_on: [api]
    logging: *log

  api:
    build: $WORK_W/api
    image: tchain-api:trace-chain
    container_name: tchain-api
    environment:
      DB_HOST: $DB_CONTAINER
      DB_PORT: "5432"
      DB_NAME: $DB_NAME
      DB_USER: corelog
      DB_PASSWORD: "$DB_PASSWORD"
      JWT_SECRET: trace-chain-throwaway-secret
      TELEMETRY_ENABLED: "$api_telemetry"
      TELEMETRY_METRICS_ENABLED: "false"
      OTEL_EXPORTER_OTLP_ENDPOINT: http://otel-collector:4318
      OTEL_TRACES_SAMPLER_ARG: "1"
    networks: [default, gateway, local]
    labels:
      traefik.enable: "true"
      corelog.gateway: "true"
      traefik.docker.network: corelog_gateway
      traefik.http.services.api.loadbalancer.server.port: "8080"
      traefik.http.services.api-stream.loadbalancer.server.port: "8080"
      traefik.http.services.api-stream.loadbalancer.serverstransport: "stream@file"
      traefik.http.services.api-stream.loadbalancer.responseforwarding.flushinterval: "-1ms"
      # The API host: Traefik talks to the API directly (no UI in the path).
      traefik.http.routers.api.rule: "Host(\`api.corelog.test\`)"
      traefik.http.routers.api.priority: "100"
      traefik.http.routers.api.entrypoints: web
      traefik.http.routers.api.service: api
      traefik.http.routers.api-stream.rule: "Host(\`api.corelog.test\`) && Path(\`/api/v1/notifications/stream\`)"
      traefik.http.routers.api-stream.priority: "5000"
      traefik.http.routers.api-stream.entrypoints: web
      traefik.http.routers.api-stream.service: api-stream
    logging: *log

networks:
  default:
  observability:
    driver: bridge
  gateway:
    name: corelog_gateway
  gateway_socket:
    name: corelog_gateway_socket
    internal: true
  local:
    name: corelog-local_default
    external: true

volumes:
  jaeger_data:
EOF
}

# ---- 4. Helpers ----------------------------------------------------------------------------------------------
wait_for() { # $1 = url, $2 = Host header, $3 = seconds
    local i
    for i in $(seq 1 "$3"); do
        if [ "$(curl -s -o "$WORK_W/out.bin" -w "%{http_code}" -H "Host: $2" "$1")" = 200 ]; then return 0; fi
        sleep 1
    done
    echo "timeout waiting for $1 (Host $2)" >&2
    return 1
}

random_hex() { od -An -N "$1" -tx1 /dev/urandom | tr -d ' \n'; }

show_trace() { # $1 = trace id
    curl -s "$JAEGER/api/traces/$1" -o "$WORK_W/trace.json"
    node "$WORK_W/summarize.js" "$WORK_W/trace.json"
}

run_mode() { # $1 = on|off
    local mode="$1" tp_trace tp_span code path name i idx
    local names=() ids=() paths=()
    log "mode: tracing $mode"
    write_standin "$mode"
    write_compose "$mode"
    compose down -v --remove-orphans >/dev/null 2>&1 || true
    compose up -d --build
    wait_for "$ENTRY/healthz" corelog.test 120 || { compose logs --tail 80; return 1; }

    if [ "$mode" = on ]; then
        log "nginx -t inside the UI container (otel on)"
        docker exec tchain-ui nginx -t 2>&1 | tail -1

        log "requests with an incoming traceparent (the trace id is the one sent)"
        for name in countries spa error-404 error-401-stream; do
            case "$name" in
                countries)        path=/api/v1/meta/countries ;;
                spa)              path=/ ;;
                error-404)        path=/api/v1/no-such-route ;;
                error-401-stream) path=/api/v1/notifications/stream ;;
            esac
            tp_trace=$(random_hex 16); tp_span=$(random_hex 8)
            code=$(curl -sS -o "$WORK_W/body-$name.bin" --max-time 20 -w '%{http_code}' -H "Host: corelog.test" \
                -H "traceparent: 00-$tp_trace-$tp_span-01" "$ENTRY$path" 2>"$WORK_W/curl-err.txt") \
                || code="curl error: $(cat "$WORK_W/curl-err.txt")"
            echo "-- $name: GET $path -> HTTP $code (trace-id $tp_trace, client span $tp_span)"
            names+=("$name"); ids+=("$tp_trace"); paths+=("$path")
        done

        log "request without traceparent (the first hop starts the trace)"
        curl -s -o "$WORK_W/out.bin" -w 'HTTP %{http_code}\n' -H "Host: corelog.test" "$ENTRY/api/v1/meta/countries"
        sleep 12
        for idx in "${!ids[@]}"; do
            echo
            echo "-- trace of ${names[$idx]} (GET ${paths[$idx]})"
            show_trace "${ids[$idx]}"
        done
        if [ "$RATIO_CHECK" -gt 0 ]; then
            log "Traefik sampling: $RATIO_CHECK requests with a sampled traceparent, sampleRate $TRAEFIK_RATE"
            : > "$WORK_W/ratio-ids.txt"
            for i in $(seq 1 "$RATIO_CHECK"); do
                tp_trace=$(random_hex 16)
                curl -s -o "$WORK_W/out.bin" -H "Host: corelog.test" -H "traceparent: 00-$tp_trace-$(random_hex 8)-01" "$ENTRY/api/v1/meta/countries"
                echo "$tp_trace" >> "$WORK_W/ratio-ids.txt"
            done
            sleep 12
            curl -s "$JAEGER/api/traces?service=corelog-gateway&limit=5000" -o "$WORK_W/gw.json"
            node -e '
              const fs = require("fs");
              const ids = fs.readFileSync(process.argv[1], "utf8").trim().split("\n");
              const seen = new Set((JSON.parse(fs.readFileSync(process.argv[2], "utf8")).data || []).map((t) => t.traceID));
              console.log("traces with a corelog-gateway span: " + ids.filter((i) => seen.has(i)).length + " of " + ids.length);
            ' "$WORK_W/ratio-ids.txt" "$WORK_W/gw.json"
        fi

        log "traces started by the first hop without incoming traceparent (latest 3)"
        curl -s "$JAEGER/api/traces?service=host-nginx-standin&limit=3" -o "$WORK_W/last.json"
        node "$WORK_W/summarize.js" "$WORK_W/last.json" all
    fi

    log "latency: $REQUESTS sequential requests, tracing $mode (GET /api/v1/meta/countries)"
    : > "$WORK_W/times-$mode.txt"
    for i in $(seq 1 "$REQUESTS"); do
        curl -s -o "$WORK_W/out.bin" -w '%{time_total}\n' -H "Host: corelog.test" "$ENTRY/api/v1/meta/countries" >> "$WORK_W/times-$mode.txt"
    done
    node -e '
      const v = require("fs").readFileSync(process.argv[1], "utf8").trim().split("\n").map(Number).sort((a, b) => a - b);
      const mean = v.reduce((a, b) => a + b, 0) / v.length;
      const p = (q) => v[Math.min(v.length - 1, Math.floor(q * v.length))];
      console.log("n=" + v.length + " mean=" + (mean * 1000).toFixed(1) + "ms p50=" + (p(0.5) * 1000).toFixed(1) +
        "ms p95=" + (p(0.95) * 1000).toFixed(1) + "ms");
    ' "$WORK_W/times-$mode.txt"

    log "idle memory of the UI container (tracing $mode, 30 s after the last request)"
    sleep 30
    docker stats --no-stream --format 'tchain-ui mem={{.MemUsage}} cpu={{.CPUPerc}}' tchain-ui

    compose down -v --remove-orphans >/dev/null 2>&1
}

for m in $MODES; do run_mode "$m"; done
log "done (cleanup runs on exit)"
