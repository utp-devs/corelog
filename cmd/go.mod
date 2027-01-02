module github.com/jhonsferg/corelog/cmd

go 1.27.5

require (
	github.com/go-chi/chi/v5 v5.5.0
	github.com/google/uuid v1.6.0
	github.com/jackc/pgx/v5 v5.14.1
	github.com/jhonsferg/corelog/modules/apitoken v0.0.0
	github.com/jhonsferg/corelog/modules/audit v0.0.0
	github.com/jhonsferg/corelog/modules/authorization v0.0.0
	github.com/jhonsferg/corelog/modules/automation v0.0.0
	github.com/jhonsferg/corelog/modules/board v0.0.0
	github.com/jhonsferg/corelog/modules/calendar v0.0.0
	github.com/jhonsferg/corelog/modules/chat v0.0.0
	github.com/jhonsferg/corelog/modules/dashboard v0.0.0
	github.com/jhonsferg/corelog/modules/document v0.0.0
	github.com/jhonsferg/corelog/modules/favorite v0.0.0
	github.com/jhonsferg/corelog/modules/federation v0.0.0
	github.com/jhonsferg/corelog/modules/git v0.0.0
	github.com/jhonsferg/corelog/modules/importexport v0.0.0
	github.com/jhonsferg/corelog/modules/issue v0.0.0
	github.com/jhonsferg/corelog/modules/kanban v0.0.0
	github.com/jhonsferg/corelog/modules/legal v0.0.0
	github.com/jhonsferg/corelog/modules/meeting v0.0.0
	github.com/jhonsferg/corelog/modules/note v0.0.0
	github.com/jhonsferg/corelog/modules/notification v0.0.0
	github.com/jhonsferg/corelog/modules/organization v0.0.0
	github.com/jhonsferg/corelog/modules/project v0.0.0
	github.com/jhonsferg/corelog/modules/release v0.0.0
	github.com/jhonsferg/corelog/modules/report v0.0.0
	github.com/jhonsferg/corelog/modules/roadmap v0.0.0
	github.com/jhonsferg/corelog/modules/search v0.0.0
	github.com/jhonsferg/corelog/modules/sprint v0.0.0
	github.com/jhonsferg/corelog/modules/team v0.0.0
	github.com/jhonsferg/corelog/modules/user v0.0.0
	github.com/jhonsferg/corelog/modules/webhook v0.0.0
	github.com/jhonsferg/corelog/modules/workflow v0.0.0
	github.com/jhonsferg/corelog/modules/worklog v0.0.0
	github.com/jhonsferg/corelog/platform v0.0.0
	github.com/jmoiron/sqlx v1.4.0
	golang.org/x/crypto v0.62.0
	gopkg.in/yaml.v3 v3.0.1
)

require (
	ariga.io/atlas v0.36.2-0.20250730182955-2c6300d0a3e1 // indirect
	buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go v1.36.11-20260415201107-50325440f8f2.1 // indirect
	buf.build/go/protovalidate v1.2.0 // indirect
	buf.build/go/protoyaml v0.7.0 // indirect
	cel.dev/expr v0.25.3 // indirect
	codeberg.org/go-pdf/fpdf v0.12.0 // indirect
	entgo.io/ent v0.14.6 // indirect
	github.com/agext/levenshtein v1.2.3 // indirect
	github.com/antlr4-go/antlr/v4 v4.13.1 // indirect
	github.com/apparentlymart/go-textseg/v15 v15.0.0 // indirect
	github.com/benbjohnson/clock v1.3.5 // indirect
	github.com/beorn7/perks v1.0.1 // indirect
	github.com/bep/debounce v1.2.1 // indirect
	github.com/bmatcuk/doublestar v1.3.4 // indirect
	github.com/caarlos0/env/v11 v11.4.2 // indirect
	github.com/cenkalti/backoff/v7 v7.0.3 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/coreos/go-oidc/v3 v3.22.0 // indirect
	github.com/dennwc/iters v1.2.2 // indirect
	github.com/frostbyte73/core v0.1.1 // indirect
	github.com/fsnotify/fsnotify v1.10.1 // indirect
	github.com/gabriel-vasile/mimetype v1.4.16 // indirect
	github.com/gammazero/deque v1.2.3 // indirect
	github.com/go-chi/cors v1.2.2 // indirect
	github.com/go-jose/go-jose/v4 v4.1.8 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/go-openapi/inflect v0.19.0 // indirect
	github.com/go-playground/locales v0.14.2 // indirect
	github.com/go-playground/universal-translator v0.18.2 // indirect
	github.com/go-playground/validator/v10 v10.30.6 // indirect
	github.com/golang-jwt/jwt/v5 v5.4.0 // indirect
	github.com/google/cel-go v0.29.0 // indirect
	github.com/google/go-cmp v0.7.0 // indirect
	github.com/gorilla/websocket v1.5.4-0.20250319132907-e064f32e3674 // indirect
	github.com/grpc-ecosystem/grpc-gateway/v2 v2.34.0 // indirect
	github.com/hashicorp/go-cleanhttp v0.5.2 // indirect
	github.com/hashicorp/go-retryablehttp v0.7.8 // indirect
	github.com/hashicorp/hcl/v2 v2.18.1 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.4 // indirect
	github.com/jhonsferg/corelog/platform/persistence v0.0.0 // indirect
	github.com/joho/godotenv v1.5.1 // indirect
	github.com/jxskiss/base62 v1.1.0 // indirect
	github.com/klauspost/compress v1.20.5 // indirect
	github.com/klauspost/cpuid/v2 v2.4.0 // indirect
	github.com/leodido/go-urn v1.5.0 // indirect
	github.com/lithammer/shortuuid/v4 v4.3.0 // indirect
	github.com/livekit/mageutil v0.0.0-20250511045019-0f1ff63f7731 // indirect
	github.com/livekit/mediatransportutil v0.0.0-20261116220501-6af81419a977 // indirect
	github.com/livekit/protocol v1.56.0 // indirect
	github.com/livekit/psrpc v0.8.2 // indirect
	github.com/livekit/server-sdk-go/v2 v2.20.1 // indirect
	github.com/magefile/mage v1.17.2 // indirect
	github.com/mitchellh/go-wordwrap v1.0.1 // indirect
	github.com/munnerz/goautoneg v0.0.0-20191010083416-a7dc8b61c822 // indirect
	github.com/petermattis/goid v0.0.0-20260918085751-abfca077860b // indirect
	github.com/pion/datachannel v1.6.3 // indirect
	github.com/pion/dtls/v3 v3.1.15 // indirect
	github.com/pion/ice/v4 v4.4.8 // indirect
	github.com/pion/interceptor v0.1.51 // indirect
	github.com/pion/logging v0.2.4 // indirect
	github.com/pion/mdns/v2 v2.2.2 // indirect
	github.com/pion/randutil v0.1.0 // indirect
	github.com/pion/rtcp v1.2.20 // indirect
	github.com/pion/rtp v1.10.6 // indirect
	github.com/pion/sctp v1.12.0 // indirect
	github.com/pion/sdp/v3 v3.0.20 // indirect
	github.com/pion/srtp/v3 v3.1.3 // indirect
	github.com/pion/stun/v4 v4.0.1 // indirect
	github.com/pion/transport/v5 v5.1.4 // indirect
	github.com/pion/turn/v5 v5.1.3 // indirect
	github.com/pion/webrtc/v4 v4.2.26 // indirect
	github.com/prometheus/client_golang v1.25.0 // indirect
	github.com/prometheus/client_model v0.6.3 // indirect
	github.com/prometheus/common v0.72.0 // indirect
	github.com/prometheus/procfs v0.23.0 // indirect
	github.com/puzpuzpuz/xsync/v4 v4.5.0 // indirect
	github.com/richardlehane/mscfb v1.0.9 // indirect
	github.com/richardlehane/msoleps v1.0.6 // indirect
	github.com/tiendc/go-deepcopy v1.7.2 // indirect
	github.com/twitchtv/twirp v8.1.3+incompatible // indirect
	github.com/wlynxg/anet v0.0.5 // indirect
	github.com/xuri/efp v0.0.3-0.20260924042702-217b81952dec // indirect
	github.com/xuri/excelize/v2 v2.11.1 // indirect
	github.com/xuri/nfp v0.0.2-0.20250530014748-2ddeb826f9a9 // indirect
	github.com/zclconf/go-cty v1.14.4 // indirect
	github.com/zclconf/go-cty-yaml v1.1.0 // indirect
	github.com/zeebo/xxh3 v1.1.0 // indirect
	go.opentelemetry.io/auto/sdk v1.2.2 // indirect
	go.opentelemetry.io/contrib/instrumentation/runtime v0.73.0 // indirect
	go.opentelemetry.io/otel v1.48.0 // indirect
	go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp v1.48.0 // indirect
	go.opentelemetry.io/otel/exporters/otlp/otlptrace v1.48.0 // indirect
	go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp v1.48.0 // indirect
	go.opentelemetry.io/otel/log v1.48.0 // indirect
	go.opentelemetry.io/otel/metric v1.48.0 // indirect
	go.opentelemetry.io/otel/metric/x v0.70.0 // indirect
	go.opentelemetry.io/otel/sdk v1.48.0 // indirect
	go.opentelemetry.io/otel/sdk/metric v1.48.0 // indirect
	go.opentelemetry.io/otel/trace v1.48.0 // indirect
	go.opentelemetry.io/proto/otlp v1.11.1 // indirect
	go.opentelemetry.io/proto/slim/otlp v1.11.1 // indirect
	go.uber.org/atomic v1.12.0 // indirect
	go.uber.org/multierr v1.11.0 // indirect
	go.uber.org/zap v1.28.0 // indirect
	go.uber.org/zap/exp v0.3.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/exp v0.0.0-20261113113407-e3970619a1a4 // indirect
	golang.org/x/image v0.49.0 // indirect
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/oauth2 v0.38.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	golang.org/x/time v0.16.0 // indirect
	google.golang.org/genproto/googleapis/api v0.0.0-20261202194610-22e8acf14972 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261202194610-22e8acf14972 // indirect
	google.golang.org/grpc v1.85.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)

replace github.com/jhonsferg/corelog/platform => ../platform

replace github.com/jhonsferg/corelog/modules/apitoken => ../modules/apitoken

replace github.com/jhonsferg/corelog/modules/audit => ../modules/audit

replace github.com/jhonsferg/corelog/modules/authorization => ../modules/authorization

replace github.com/jhonsferg/corelog/modules/automation => ../modules/automation

replace github.com/jhonsferg/corelog/modules/board => ../modules/board

replace github.com/jhonsferg/corelog/modules/calendar => ../modules/calendar

replace github.com/jhonsferg/corelog/modules/dashboard => ../modules/dashboard

replace github.com/jhonsferg/corelog/modules/favorite => ../modules/favorite

replace github.com/jhonsferg/corelog/modules/kanban => ../modules/kanban

replace github.com/jhonsferg/corelog/modules/federation => ../modules/federation

replace github.com/jhonsferg/corelog/modules/git => ../modules/git

replace github.com/jhonsferg/corelog/modules/importexport => ../modules/importexport

replace github.com/jhonsferg/corelog/modules/issue => ../modules/issue

replace github.com/jhonsferg/corelog/modules/legal => ../modules/legal

replace github.com/jhonsferg/corelog/modules/note => ../modules/note

replace github.com/jhonsferg/corelog/modules/notification => ../modules/notification

replace github.com/jhonsferg/corelog/modules/organization => ../modules/organization

replace github.com/jhonsferg/corelog/modules/project => ../modules/project

replace github.com/jhonsferg/corelog/modules/release => ../modules/release

replace github.com/jhonsferg/corelog/modules/report => ../modules/report

replace github.com/jhonsferg/corelog/modules/roadmap => ../modules/roadmap

replace github.com/jhonsferg/corelog/modules/search => ../modules/search

replace github.com/jhonsferg/corelog/modules/sprint => ../modules/sprint

replace github.com/jhonsferg/corelog/modules/team => ../modules/team

replace github.com/jhonsferg/corelog/modules/user => ../modules/user

replace github.com/jhonsferg/corelog/modules/webhook => ../modules/webhook

replace github.com/jhonsferg/corelog/modules/workflow => ../modules/workflow

replace github.com/jhonsferg/corelog/modules/worklog => ../modules/worklog

replace github.com/jhonsferg/corelog/modules/chat => ../modules/chat

replace github.com/jhonsferg/corelog/modules/document => ../modules/document

replace github.com/jhonsferg/corelog/modules/meeting => ../modules/meeting

replace github.com/jhonsferg/corelog/platform/persistence => ../platform/persistence
