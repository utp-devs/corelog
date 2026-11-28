#!/bin/sh
# Start script of the PgBouncer container (deploy/compose/pgbouncer.yml). It writes the userlist and the
# configuration from the environment, so no password is stored in the repository, then starts PgBouncer.
set -eu

: "${DB_USER:?DB_USER is required}"
: "${DB_PASSWORD:?DB_PASSWORD is required}"

umask 077
CONF_DIR=/etc/pgbouncer

# PgBouncer quoting: a double quote inside a userlist value is written twice.
escape() { printf '%s' "$1" | sed 's/"/""/g'; }

printf '"%s" "%s"\n' "$(escape "$DB_USER")" "$(escape "$DB_PASSWORD")" > "$CONF_DIR/userlist.txt"

# The admin console and the stats user are the application user, which is the only user of the userlist.
sed_user=$(printf '%s' "$DB_USER" | sed 's/[&\/\\]/\\&/g')
sed "s/__DB_USER__/${sed_user}/g" "$CONF_DIR/pgbouncer.ini.tmpl" > "$CONF_DIR/pgbouncer.ini"

exec /opt/pgbouncer/pgbouncer "$CONF_DIR/pgbouncer.ini"
