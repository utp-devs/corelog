#!/bin/sh
# Read-only capacity snapshot of the CoreLog host. Run it on the VPS (or `ssh <alias> 'sh -s' < deploy/vps/capacity-snapshot.sh`)
# before and after every deployment and during busy hours, and keep the outputs to compare real numbers instead of estimates.
# It changes nothing: it only reads system counters, Docker stats and Postgres statistics.
set -u
DB_CONTAINER="${DB_CONTAINER:-corelog-db-1}"

echo "== snapshot $(date -u +%Y-%m-%dT%H:%M:%SZ) on $(hostname)"
echo "-- load and uptime"; uptime
echo "-- memory (MiB)"; free -m | sed -n 1,3p
echo "-- disk"; df -h / | tail -1
echo "-- containers (one sample)"
docker stats --no-stream --format '{{.Name}}\tCPU {{.CPUPerc}}\tMEM {{.MemUsage}}\tNET {{.NetIO}}\tPIDS {{.PIDs}}'
echo "-- top resident memory on the host"
ps -eo rss,comm --sort=-rss | sed 1d | head -8 | awk '{printf "%7.1f MiB  %s\n", $1/1024, $2}'
echo "-- postgres"
docker exec -i "$DB_CONTAINER" sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -At' <<'SQL' 2>/dev/null || echo "(postgres unavailable)"
select pg_size_pretty(pg_database_size(current_database())) as database_size;
select count(*) as connections from pg_stat_activity;
select name, setting from pg_settings where name in ('max_connections', 'shared_buffers');
SQL
echo "-- requests in the current access log"
wc -l < /var/log/nginx/access.log 2>/dev/null || true
