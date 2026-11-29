#!/bin/sh
# OpenTelemetry switch of the web image. The file name sorts before the envsubst script of the base image.
#
# OTEL_ENABLED=true loads ngx_otel_module and exports the server spans of the web tier to the OpenTelemetry
# Collector over OTLP/gRPC. Any other value keeps the three include files empty: the module is not loaded and
# nginx runs exactly as it does without tracing (no extra process, no extra memory, no extra directive).
#
# Variables (only read when OTEL_ENABLED=true):
#   OTEL_EXPORTER_OTLP_ENDPOINT_GRPC  collector address, host:port without scheme (default otel-collector:4317)
#   OTEL_SERVICE_NAME                 service.name of the spans (default corelog-ui)

set -e

ME=$(basename "$0")
DIR=/etc/nginx/otel

case "${OTEL_ENABLED:-false}" in
    true|TRUE|True|1|yes|on)
        ;;
    *)
        echo "$ME: OpenTelemetry off (OTEL_ENABLED is not true)"
        exit 0
        ;;
esac

ENDPOINT="${OTEL_EXPORTER_OTLP_ENDPOINT_GRPC:-otel-collector:4317}"
SERVICE="${OTEL_SERVICE_NAME:-corelog-ui}"

echo "$ME: OpenTelemetry on, exporting to ${ENDPOINT} as ${SERVICE}"

cat > "${DIR}/main.conf" <<EOF
# Rendered by ${ME}: main context.
load_module /usr/lib/nginx/modules/ngx_otel_module.so;
EOF

cat > "${DIR}/http.conf" <<EOF
# Rendered by ${ME}: http context.
otel_exporter {
    endpoint ${ENDPOINT};
}
otel_service_name ${SERVICE};
otel_trace on;
# Honour an incoming W3C traceparent (parent of the server span) and send it on to the proxied API.
otel_trace_context propagate;
otel_span_attr corelog.component ui;
EOF
