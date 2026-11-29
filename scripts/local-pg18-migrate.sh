#!/bin/sh
# Copies the local CoreLog database from PostgreSQL 17 (running stack) into a NEW PostgreSQL 18 volume.
#
# Dry run by default: it only reads state and prints the plan. Add --yes to execute.
# It never deletes or modifies the old volume or the running containers, and it does not edit
# docker-compose.local.yaml. Switching the stack to the new volume is a manual step printed at the end.
#
# Usage (from the repository root):
#   sh scripts/local-pg18-migrate.sh            # dry run, read-only
#   sh scripts/local-pg18-migrate.sh --yes      # copy the data into the new volume
#
# Options and environment (optional):
#   --yes                   execute the copy (without it nothing is written)
#   --allow-running-api     proceed while the API container runs (writes made after the dump are lost: avoid)
#   OLD_CONTAINER           default corelog-local-db-1
#   OLD_VOLUME              default corelog-local_corelog_local_db_data (PG17 data, never touched)
#   NEW_VOLUME              default corelog-local_corelog_local_pg18_db_data
#   API_CONTAINER           default corelog-local-api-1
#   PG_IMAGE                default postgres:18.7-alpine
#   DB_USER, DB_NAME, DB_PASSWORD  default corelog (same as the local compose file)

set -eu

OLD_CONTAINER="${OLD_CONTAINER:-corelog-local-db-1}"
OLD_VOLUME="${OLD_VOLUME:-corelog-local_corelog_local_db_data}"
NEW_VOLUME="${NEW_VOLUME:-corelog-local_corelog_local_pg18_db_data}"
API_CONTAINER="${API_CONTAINER:-corelog-local-api-1}"
TMP_CONTAINER="${TMP_CONTAINER:-corelog-local-pg18-restore}"
PG_IMAGE="${PG_IMAGE:-postgres:18.7-alpine}"
DB_USER="${DB_USER:-corelog}"
DB_NAME="${DB_NAME:-corelog}"
DB_PASSWORD="${DB_PASSWORD:-corelog}"

EXECUTE=0
ALLOW_API=0
for arg in "$@"; do
  case "$arg" in
    --yes) EXECUTE=1 ;;
    --allow-running-api) ALLOW_API=1 ;;
    -h|--help) sed -n '2,20p' "$0"; exit 0 ;;
    *) echo "unknown option: $arg" >&2; exit 2 ;;
  esac
done

say() { echo "[local-pg18] $*"; }
die() { echo "[local-pg18] ERROR: $*" >&2; exit 1; }

command -v docker >/dev/null 2>&1 || die "docker not found"

# Table counts, read-only, same query as the VPS procedure.
COUNTS_SQL="select table_name as tbl, (xpath('/row/c/text()', query_to_xml(format('select count(*) as c from public.%I', table_name), false, true, '')))[1]::text::bigint as rows from information_schema.tables where table_schema = 'public' and table_type = 'BASE TABLE' order by 1;"

counts_of() {
  docker exec -i "$1" sh -c 'psql -X -At -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f -' <<EOF
$COUNTS_SQL
EOF
}

container_state() {
  st="$(docker inspect -f '{{.State.Status}}' "$1" 2>/dev/null)" || st=absent
  echo "$st"
}

volume_state() {
  docker volume inspect "$1" >/dev/null 2>&1 && echo "exists" || echo "absent"
}

old_state="$(container_state "$OLD_CONTAINER")"
api_state="$(container_state "$API_CONTAINER")"
new_vol_state="$(volume_state "$NEW_VOLUME")"
say "old container $OLD_CONTAINER: $old_state"
say "old volume $OLD_VOLUME: $(volume_state "$OLD_VOLUME") (kept, never modified)"
say "api container $API_CONTAINER: $api_state"
say "new volume $NEW_VOLUME: $new_vol_state"

[ "$old_state" = running ] || die "$OLD_CONTAINER is not running; start the local stack on PostgreSQL 17 first"
[ "$(volume_state "$OLD_VOLUME")" = exists ] || die "volume $OLD_VOLUME not found"
[ "$new_vol_state" = absent ] || die "volume $NEW_VOLUME already exists; this script only creates a new volume"
if [ "$api_state" = running ] && [ "$ALLOW_API" = 0 ]; then
  die "the API is running and would keep writing during the copy: stop it first (docker stop $API_CONTAINER), or pass --allow-running-api"
fi

if [ "$EXECUTE" = 0 ]; then
  say "dry run: no change made. The plan with --yes:"
  say "  1. create volume $NEW_VOLUME"
  say "  2. start a temporary $PG_IMAGE container $TMP_CONTAINER on that volume (no published ports)"
  say "  3. pg_dump from $OLD_CONTAINER (plain, --no-owner --no-privileges) piped into psql in the temporary container"
  say "  4. compare per-table row counts; fail loudly on any difference; remove only the temporary container"
  say "current row counts in the source (read-only):"
  counts_of "$OLD_CONTAINER" | awk -F"|" '$2 > 0 {print "[local-pg18]   " $0}'
  exit 0
fi

say "step 1: create volume $NEW_VOLUME"
docker volume create "$NEW_VOLUME" >/dev/null

say "step 2: temporary PostgreSQL 18 container $TMP_CONTAINER"
docker run -d --name "$TMP_CONTAINER" \
  -e POSTGRES_USER="$DB_USER" -e POSTGRES_PASSWORD="$DB_PASSWORD" -e POSTGRES_DB="$DB_NAME" \
  -v "$NEW_VOLUME:/var/lib/postgresql" "$PG_IMAGE" >/dev/null
i=0
until docker exec "$TMP_CONTAINER" pg_isready -U "$DB_USER" -d "$DB_NAME" >/dev/null 2>&1; do
  i=$((i + 1)); [ "$i" -lt 90 ] || die "temporary container did not become ready"; sleep 1
done

say "step 3: dump and restore"
docker exec "$OLD_CONTAINER" sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" --no-owner --no-privileges' \
  | docker exec -i "$TMP_CONTAINER" sh -c 'psql -X -v ON_ERROR_STOP=1 -q -U "$POSTGRES_USER" -d "$POSTGRES_DB" >/dev/null' \
  || die "dump or restore failed; the old volume is untouched. Remove $TMP_CONTAINER and $NEW_VOLUME manually after reading the error"

say "step 4: compare row counts"
counts_of "$OLD_CONTAINER" > "${TMPDIR:-/tmp}/local-pg18-counts-src.$$"
counts_of "$TMP_CONTAINER" > "${TMPDIR:-/tmp}/local-pg18-counts-dst.$$"
if ! diff -u "${TMPDIR:-/tmp}/local-pg18-counts-src.$$" "${TMPDIR:-/tmp}/local-pg18-counts-dst.$$"; then
  rm -f "${TMPDIR:-/tmp}/local-pg18-counts-src.$$" "${TMPDIR:-/tmp}/local-pg18-counts-dst.$$"
  die "row counts differ (diff above). The temporary container $TMP_CONTAINER is kept for inspection"
fi
tables="$(wc -l < "${TMPDIR:-/tmp}/local-pg18-counts-src.$$" | tr -d ' ')"
rm -f "${TMPDIR:-/tmp}/local-pg18-counts-src.$$" "${TMPDIR:-/tmp}/local-pg18-counts-dst.$$"
say "row counts equal for $tables tables"

docker rm -f "$TMP_CONTAINER" >/dev/null
say "done. The old volume $OLD_VOLUME is still in place and the running stack still uses it."
say "To switch the local stack to PostgreSQL 18 (manual, after checking the data):"
say "  a) in docker-compose.local.yaml set the db image to $PG_IMAGE, the volume to"
say "     corelog_local_pg18_db_data:/var/lib/postgresql (and the volume key to corelog_local_pg18_db_data)"
say "  b) docker compose -f docker-compose.local.yaml up -d db api ui"
say "To go back: restore the previous lines of docker-compose.local.yaml and start the stack again."
