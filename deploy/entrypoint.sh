#!/bin/sh
set -eu

pgdata=/data/postgresql
socket_dir=/run/frunicate-postgres
export DB_PATH="${DB_PATH:-/data/p2p-calls.db}"

install -d -m 0700 -o postgres -g postgres "$socket_dir"
if [ ! -s "$pgdata/PG_VERSION" ]; then
    initial=$(mktemp -d /data/.postgres-init.XXXXXX)
    trap 'rm -rf "$initial"' EXIT
    chown postgres:postgres "$initial"
    su-exec postgres initdb -D "$initial" --encoding=UTF8 --locale=C.UTF-8 --auth-local=peer --auth-host=reject
    cat >"$initial/pg_hba.conf" <<'HBA'
local  postgres   postgres   peer
local  frunicate  frunicate  peer map=frunicate_app
HBA
    printf 'frunicate_app root frunicate\n' >"$initial/pg_ident.conf"
    # Publish the whole cluster after initdb and authentication setup finish.
    mv -T "$initial" "$pgdata"
    trap - EXIT
fi

app_pid=''
pg_pid=''
shutdown() {
    trap - EXIT TERM INT
    if [ -n "$app_pid" ]; then
        kill -TERM "$app_pid" 2>/dev/null || true
        wait "$app_pid" || true
    fi
    if [ -n "$pg_pid" ]; then
        # SIGINT asks PostgreSQL for a fast, clean shutdown and WAL checkpoint.
        kill -INT "$pg_pid" 2>/dev/null || true
        wait "$pg_pid" || true
    fi
}
trap 'shutdown; exit 0' TERM INT
trap shutdown EXIT

su-exec postgres postgres -D "$pgdata" -c listen_addresses= \
    -c unix_socket_directories="$socket_dir" -c unix_socket_permissions=0700 &
pg_pid=$!

attempts=0
until su-exec postgres pg_isready --quiet --host="$socket_dir" -d postgres; do
    kill -0 "$pg_pid" 2>/dev/null || exit 1
    attempts=$((attempts + 1))
    [ "$attempts" -lt 60 ] || exit 1
    sleep 1
done

su-exec postgres psql -X --quiet --host="$socket_dir" -d postgres -v ON_ERROR_STOP=1 <<'SQL'
SELECT 'CREATE ROLE frunicate LOGIN' WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'frunicate')
\gexec
SELECT 'CREATE DATABASE frunicate OWNER frunicate' WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = 'frunicate')
\gexec
SQL

export DATABASE_URL="host=$socket_dir user=frunicate dbname=frunicate sslmode=disable"
export FRUNICATE_POSTGRES_DATA_DIR="$pgdata"
export FRUNICATE_BACKUP_DIR="${FRUNICATE_BACKUP_DIR:-/data/backups}"
/usr/local/bin/p2p-calls-server &
app_pid=$!
status=0
wait -n || status=$?
exit "$status"
