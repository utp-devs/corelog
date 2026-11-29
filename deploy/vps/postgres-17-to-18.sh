#!/bin/sh
# PostgreSQL 17 -> 18 cutover for the CoreLog VPS stack. Runs ON the VPS, needs docker and the compose plugin.
# Subcommands: plan | backup | migrate | rollback. Procedure and checks: docs/postgres-18.md.
#
# Safety rules of this script:
#   - It never removes a volume and never runs "docker rm" or "docker volume rm".
#   - migrate stops the writers (api, worker, ui) before the final dump, and it aborts without starting
#     the API when the restored row counts or checksums differ from the source.
#   - rollback keeps the PostgreSQL 18 data: it dumps it before switching back.
#
# Configuration (environment variables, all optional):
#   PROJECT_DIR      stack directory with the compose files and .env        (default /opt/corelog)
#   BASE_COMPOSE     base compose file inside PROJECT_DIR                    (default docker-compose.yml)
#   DB_SERVICE       database service name in compose                        (default db)
#   WRITER_SERVICES  services that write to the database, stopped first     (default "api worker ui")
#   BACKUP_DIR       where dumps and reports are written                    (default /var/backups/vps)
#   API_HEALTH_URL   checked after migrate                                  (default http://127.0.0.1:18080/health)
#   WAIT_SECONDS     seconds to wait for the database health check          (default 120)
#
# Rehearsal: the same script runs against a throwaway compose project (see docs/postgres-18.md, section 8)
# by setting PROJECT_DIR and BACKUP_DIR to scratch locations.

set -eu

PROJECT_DIR="${PROJECT_DIR:-/opt/corelog}"
BASE_COMPOSE="${BASE_COMPOSE:-docker-compose.yml}"
DB_SERVICE="${DB_SERVICE:-db}"
WRITER_SERVICES="${WRITER_SERVICES:-api worker ui}"
BACKUP_DIR="${BACKUP_DIR:-/var/backups/vps}"
API_HEALTH_URL="${API_HEALTH_URL:-http://127.0.0.1:18080/health}"
WAIT_SECONDS="${WAIT_SECONDS:-120}"
STAMP="$(date +%Y%m%d-%H%M%S)"

say() { printf '%s [postgres-17-to-18] %s\n' "$(date +%H:%M:%S)" "$*"; }
die() { printf '%s [postgres-17-to-18] ERROR: %s\n' "$(date +%H:%M:%S)" "$*" >&2; exit 1; }

# Table counts and key checksums. Read-only. Used on both sides of the comparison.
COUNTS_SQL="select table_name as tbl, (xpath('/row/c/text()', query_to_xml(format('select count(*) as c from public.%I', table_name), false, true, '')))[1]::text::bigint as rows from information_schema.tables where table_schema = 'public' and table_type = 'BASE TABLE' order by 1;"
CHECKSUM_SQL="select 'issues', md5(string_agg(id::text, ',' order by id)) from issues
union all select 'comments', md5(string_agg(id::text, ',' order by id)) from comments
union all select 'users', md5(string_agg(id::text, ',' order by id)) from users
union all select 'projects', md5(string_agg(id::text, ',' order by id)) from projects
union all select 'organizations', md5(string_agg(id::text, ',' order by id)) from organizations;"

need() { command -v "$1" >/dev/null 2>&1 || die "missing command: $1"; }

# compose_run ARGS...: runs docker compose in PROJECT_DIR with the base file and the layers from .env.
# EXTRA_COMPOSE, when set, is inserted right after the base file (used by rollback).
compose_run() {
  extra="${EXTRA_COMPOSE:-}"
  layers=""
  if [ -f "$PROJECT_DIR/.env" ]; then
    layers="$(sed -n 's/^COMPOSE_FILE=//p' "$PROJECT_DIR/.env" | tail -n 1)"
  fi
  [ -n "$layers" ] || layers="$BASE_COMPOSE"
  files=""
  first=1
  old_ifs="$IFS"; IFS=":"
  for f in $layers; do
    IFS="$old_ifs"
    files="$files -f $f"
    if [ "$first" = 1 ] && [ -n "$extra" ]; then files="$files -f $extra"; fi
    first=0
    IFS=":"
  done
  IFS="$old_ifs"
  # shellcheck disable=SC2086
  (cd "$PROJECT_DIR" && docker compose $files "$@")
}

db_container() {
  compose_run ps -a -q "$DB_SERVICE" | head -n 1
}

service_present() {
  compose_run config --services | grep -qx "$1"
}

db_image_in_compose() {
  compose_run config | awk -v svc="$DB_SERVICE" '
    $0 ~ "^  " svc ":$" { f = 1; next }
    /^  [a-zA-Z0-9_-]+:$/ { f = 0 }
    f && /^    image:/ { print $2; exit }'
}

wait_healthy() {
  ct="$1"; i=0
  while [ "$i" -lt "$WAIT_SECONDS" ]; do
    st="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$ct" 2>/dev/null || echo missing)"
    if [ "$st" = healthy ] || [ "$st" = running ]; then
      say "container $ct is $st"
      return 0
    fi
    i=$((i + 1)); sleep 1
  done
  die "container $ct did not become healthy in ${WAIT_SECONDS}s"
}

volume_at() {
  docker inspect -f "{{range .Mounts}}{{if eq .Destination \"$2\"}}{{.Name}}{{end}}{{end}}" "$1"
}

project_name() {
  docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$1"
}

# Writes a verified, gzipped plain dump of the running database and prints its path.
dump_to() {
  ct="$1"; file="$2"
  docker exec "$ct" sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" --no-owner --no-privileges' | gzip > "$file"
  gzip -t "$file" || die "gzip check failed for $file"
  [ "$(gunzip -c "$file" | grep -c 'PostgreSQL database dump complete')" -ge 1 ] || die "dump incomplete: $file"
  chmod 600 "$file"
  sha256sum "$file" > "$file.sha256"
  say "dump written and verified: $file ($(du -h "$file" | cut -f1))"
}

counts_of() {
  docker exec -i "$1" sh -c 'psql -X -At -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f -' <<EOF
$COUNTS_SQL
EOF
}

checksums_of() {
  docker exec -i "$1" sh -c 'psql -X -At -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f -' <<EOF
$CHECKSUM_SQL
EOF
}

cmd_plan() {
  need docker
  ct="$(db_container)"
  [ -n "$ct" ] || die "no $DB_SERVICE container found in $PROJECT_DIR"
  proj="$(project_name "$ct")"
  old_vol="$(volume_at "$ct" /var/lib/postgresql/data)"
  say "project: $proj   container: $(docker inspect -f '{{.Name}}' "$ct" | sed "s#^/##")   image: $(docker inspect -f '{{.Config.Image}}' "$ct")"
  say "state: $(docker inspect -f '{{.State.Status}}' "$ct")   data volume (PG17 layout): ${old_vol:-none}"
  say "compose db image: $(db_image_in_compose)"
  say "new volume ${proj}_corelog_pg18_data: $(docker volume inspect "${proj}_corelog_pg18_data" >/dev/null 2>&1 && echo exists || echo absent)"
  say "server version and checksums:"
  docker exec "$ct" sh -c 'psql -X -At -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "show server_version" -c "show data_checksums" -c "select pg_size_pretty(pg_database_size(current_database()))"'
  say "largest tables:"
  docker exec -i "$ct" sh -c 'psql -X -At -U "$POSTGRES_USER" -d "$POSTGRES_DB"' <<'EOF'
select relname || ' ' || pg_size_pretty(pg_total_relation_size(relid)) from pg_statio_user_tables order by pg_total_relation_size(relid) desc limit 5;
EOF
  say "row counts per table:"
  counts_of "$ct"
  say "disk free for backups (KB): $(df -Pk "$BACKUP_DIR" 2>/dev/null | awk 'NR==2 {print $4}' || echo 'directory missing, backup creates it')"
}

cmd_backup() {
  need docker; need gzip; need sha256sum
  ct="$(db_container)"
  [ -n "$ct" ] || die "no $DB_SERVICE container found"
  mkdir -p "$BACKUP_DIR"
  file="$BACKUP_DIR/corelog-pg17-$STAMP.sql.gz"
  dump_to "$ct" "$file"
  counts_of "$ct" > "$BACKUP_DIR/corelog-pg17-$STAMP.counts.txt"
  checksums_of "$ct" > "$BACKUP_DIR/corelog-pg17-$STAMP.checksums.txt"
  say "row counts and checksums saved next to the dump"
}

cmd_migrate() {
  need docker; need gzip; need gunzip; need sha256sum
  img="$(db_image_in_compose)"
  case "$img" in
    postgres:18*) ;;
    *) die "the compose file in $PROJECT_DIR points $DB_SERVICE at '$img'. Copy the PostgreSQL 18 compose file first (do not start it), then run migrate again" ;;
  esac
  old="$(db_container)"
  [ -n "$old" ] || die "no $DB_SERVICE container found"
  proj="$(project_name "$old")"
  old_vol="$(volume_at "$old" /var/lib/postgresql/data)"
  new_vol="${proj}_corelog_pg18_data"
  [ -n "$old_vol" ] || die "the running $DB_SERVICE container does not use a PG17 data volume: refusing to continue"
  if docker volume inspect "$new_vol" >/dev/null 2>&1; then
    die "volume $new_vol already exists. Migration creates a new empty volume: remove it manually only if you are sure it holds no data"
  fi
  run_dir="$BACKUP_DIR/cutover-$STAMP"
  mkdir -p "$run_dir"
  say "old container: $old   old volume (kept): $old_vol   new volume: $new_vol"
  say "step 1: stop the writers ($WRITER_SERVICES)"
  for s in $WRITER_SERVICES; do
    if service_present "$s"; then compose_run stop "$s"; fi
  done
  say "step 2: source counts and checksums (database still running, read-only queries)"
  counts_of "$old" > "$run_dir/counts-pg17.txt"
  checksums_of "$old" > "$run_dir/checksums-pg17.txt"
  say "step 3: final dump"
  dump_to "$old" "$run_dir/final-pg17.sql.gz"
  docker inspect "$old" > "$run_dir/old-container.json"
  say "step 4: stop the PG17 database (container kept until compose recreates the service; its volume is not touched)"
  compose_run stop "$DB_SERVICE"
  say "step 5: start the PG18 $DB_SERVICE with the new volume"
  compose_run up -d "$DB_SERVICE"
  new="$(db_container)"
  [ -n "$new" ] || die "PG18 $DB_SERVICE container not created"
  wait_healthy "$new"
  say "step 6: restore into $new"
  gunzip -c "$run_dir/final-pg17.sql.gz" | docker exec -i "$new" sh -c 'psql -X -v ON_ERROR_STOP=1 -q -U "$POSTGRES_USER" -d "$POSTGRES_DB"' > "$run_dir/restore.log" 2>&1 \
    || die "restore failed, see $run_dir/restore.log. The PG17 volume $old_vol is intact; run rollback"
  say "step 7: compare counts and checksums"
  counts_of "$new" > "$run_dir/counts-pg18.txt"
  checksums_of "$new" > "$run_dir/checksums-pg18.txt"
  if ! diff -u "$run_dir/counts-pg17.txt" "$run_dir/counts-pg18.txt" || ! diff -u "$run_dir/checksums-pg17.txt" "$run_dir/checksums-pg18.txt"; then
    die "row counts or checksums differ (see the diff above). The API is NOT started. Run rollback to return to PG17"
  fi
  say "counts equal for $(wc -l < "$run_dir/counts-pg17.txt") tables, checksums equal"
  say "step 8: start the rest of the stack"
  compose_run up -d
  if command -v curl >/dev/null 2>&1; then
    if curl -fsS -o /dev/null --retry 6 --retry-delay 5 "$API_HEALTH_URL"; then say "API health ok at $API_HEALTH_URL"; else say "WARNING: API health check failed at $API_HEALTH_URL"; fi
  fi
  say "done. Old volume $old_vol and the dumps in $run_dir are kept. Keep the old volume until the new database has run for a while"
}

cmd_rollback() {
  need docker; need gzip
  ct="$(db_container)"
  [ -n "$ct" ] || die "no $DB_SERVICE container found"
  proj="$(project_name "$ct")"
  old_vol="${OLD_VOLUME:-${proj}_corelog_db_data}"
  docker volume inspect "$old_vol" >/dev/null 2>&1 || die "PG17 volume $old_vol not found: rollback impossible"
  mkdir -p "$BACKUP_DIR"
  if [ "$(docker inspect -f '{{.State.Running}}' "$ct")" = true ] && [ "$(docker exec "$ct" sh -c 'psql -X -At -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "show server_version"' | cut -d. -f1)" = 18 ]; then
    say "saving the PG18 data first so writes made after the cutover can be merged by hand"
    dump_to "$ct" "$BACKUP_DIR/rollback-from-pg18-$STAMP.sql.gz"
  else
    say "PG18 database not running: no dump taken (nothing written after the cutover can be recovered from it)"
  fi
  override="$PROJECT_DIR/docker-compose.pg17-rollback.yml"
  cat > "$override" <<EOF
# Written by deploy/vps/postgres-17-to-18.sh rollback. Points the database back to the PG17 image and volume.
services:
  $DB_SERVICE:
    image: postgres:17-alpine
    volumes: !override
      - corelog_db_data:/var/lib/postgresql/data
EOF
  say "wrote $override"
  for s in $WRITER_SERVICES; do
    if service_present "$s"; then compose_run stop "$s"; fi
  done
  EXTRA_COMPOSE="docker-compose.pg17-rollback.yml" compose_run up -d "$DB_SERVICE"
  EXTRA_COMPOSE="docker-compose.pg17-rollback.yml" wait_healthy "$(db_container)"
  EXTRA_COMPOSE="docker-compose.pg17-rollback.yml" compose_run up -d
  say "rollback done. IMPORTANT: add docker-compose.pg17-rollback.yml to COMPOSE_FILE in $PROJECT_DIR/.env"
  say "(after the base file, colon separated), otherwise the next deploy moves the database to PG18 again"
}

usage() {
  cat <<'EOF'
usage: postgres-17-to-18.sh plan | backup | migrate | rollback
  plan      read-only report: version, sizes, row counts, volumes
  backup    verified gzip dump of the running PG17 database into BACKUP_DIR
  migrate   cutover: stop writers, final dump, PG18 with a new volume, restore, compare, start the stack
  rollback  dump PG18 (if running), switch the database back to the PG17 image and volume
EOF
}

case "${1:-}" in
  plan) cmd_plan ;;
  backup) cmd_backup ;;
  migrate) cmd_migrate ;;
  rollback) cmd_rollback ;;
  *) usage; exit 2 ;;
esac
