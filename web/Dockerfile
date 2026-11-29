ARG NODE_IMAGE=node:24-alpine
# -otel: the same unprivileged nginx with ngx_otel_module (loaded only when OTEL_ENABLED=true, see nginx/15-otel.sh).
ARG NGINX_IMAGE=nginxinc/nginx-unprivileged:1.30-alpine-otel

FROM ${NODE_IMAGE} AS deps
WORKDIR /app
COPY package.json package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund --prefer-offline

FROM deps AS build
ARG BUILD_CONFIGURATION=production
ENV NG_CLI_ANALYTICS=false
COPY . .
RUN case "${BUILD_CONFIGURATION}" in production) SUFIJO=prod ;; *) SUFIJO="${BUILD_CONFIGURATION}" ;; esac \
    && npm run build:libs \
    && npm run "build:all:${SUFIJO}" \
    && mkdir -p /site/workspace /site/admin \
    && cp -r dist/portal/browser/. /site/ \
    && cp -r dist/workspace/browser/. /site/workspace/ \
    && cp -r dist/admin/browser/. /site/admin/ \
    && find /site -type f \
        \( -name '*.js' -o -name '*.css' -o -name '*.html' -o -name '*.svg' -o -name '*.json' -o -name '*.txt' -o -name '*.ico' \) \
        -size +1k -exec gzip -9 -k -n {} +

FROM ${NGINX_IMAGE} AS runtime
ARG SECURITY_HEADERS=security-headers.conf
# Tracing is off by default. To enable the OpenTelemetry module of nginx set OTEL_ENABLED=true (and, when needed,
# OTEL_EXPORTER_OTLP_ENDPOINT_GRPC=host:port of the collector, default otel-collector:4317).
ENV API_UPSTREAM=http://api:8080 \
    NGINX_RESOLVER=127.0.0.11 \
    OTEL_ENABLED=false \
    OTEL_EXPORTER_OTLP_ENDPOINT_GRPC=otel-collector:4317 \
    OTEL_SERVICE_NAME=corelog-ui
LABEL org.opencontainers.image.title="corelog-web" \
      org.opencontainers.image.description="Aplicaciones web de CoreLog" \
      org.opencontainers.image.vendor="jhonsferg"
COPY nginx/${SECURITY_HEADERS} /etc/nginx/snippets/security-headers.conf
COPY nginx/default.conf.template /etc/nginx/templates/default.conf.template
COPY nginx/nginx.conf /etc/nginx/nginx.conf
# Empty include files (main and http context) until 15-otel.sh renders them; owned by the nginx user that runs the entrypoint.
COPY --chown=101:0 nginx/otel/ /etc/nginx/otel/
COPY --chmod=0755 nginx/15-otel.sh /docker-entrypoint.d/15-otel.sh
COPY --from=build /site /usr/share/nginx/html
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1
