#!/usr/bin/env bash
# Ежедневный бэкап SQLite ponify-syncd в rootless Docker (glebprod, deploy).
#
# Использование (от пользователя deploy, без sudo):
#   /home/deploy/apps/ponify/src/deploy/ponify-backup.sh
# Бэкапы кладутся ВНЕ каталога проекта: /home/deploy/backups/ponify/
# (каталог 0700, файлы ponify-manifest-YYYYMMDD-HHMMSS.db 0600, ротация 14 дней,
#  `-mtime +13`), чтобы `rm -rf ~/apps/ponify` при откате не удалял бэкапы.
# Можно переопределить каталог: PONIFY_BACKUP_DIR=... ponify-backup.sh
#
# Схема: `ponify-syncd backup` (VACUUM INTO, безопасно при работающем сервере)
# пишет staging-файл в /var/lib/ponify/backups (named volume), затем `docker cp`
# забирает его на хост. Нужны: /bin/bash, docker (rootless context/сокет),
# flock (util-linux), standard coreutils/find. Остановка сервера не требуется.
set -euo pipefail

umask 077

BACKUP_DIR="${PONIFY_BACKUP_DIR:-/home/deploy/backups/ponify}"
CONTAINER="ponify-syncd"
BIN="/opt/ponify/ponify-syncd"
DB_IN_CONTAINER="/var/lib/ponify/manifest.db"
STAGING_DIR="/var/lib/ponify/backups"
LOCK_FILE="$BACKUP_DIR/.ponify-backup.lock"
RETENTION_DAYS=13  # find -mtime +13 ≈ хранить 14 дней

ts="$(date -u +%Y%m%d-%H%M%S)"
name="ponify-manifest-${ts}.db"
host_dest="$BACKUP_DIR/$name"
stage="${STAGING_DIR}/.staging-${ts}.db"
tmp_host="$BACKUP_DIR/.${name}.tmp-$$"

install -d -m 700 "$BACKUP_DIR"
exec 9>"$LOCK_FILE"
if ! flock -n 9; then
	echo "ponify-backup: another backup is already running" >&2
	exit 0
fi

cleanup() {
	rm -f "$tmp_host"
}
trap cleanup EXIT

# Повторный запуск в ту же секунду (крайне редко) — не перезаписывать.
if [[ -e "$host_dest" ]]; then
	name="ponify-manifest-${ts}-$$.db"
	host_dest="$BACKUP_DIR/$name"
	stage="${STAGING_DIR}/.staging-${ts}-$$.db"
	tmp_host="$BACKUP_DIR/.${name}.tmp-$$"
fi

if ! docker inspect --format '{{.State.Running}}' "$CONTAINER" 2>/dev/null | grep -qx 'true'; then
	echo "ponify-backup: container $CONTAINER is not running" >&2
	exit 1
fi

# Подчистка оставшихся staging/tmp от прерванных запусков (под flock безопасно).
docker exec "$CONTAINER" sh -c \
	'rm -f /var/lib/ponify/backups/.staging-*.db /var/lib/ponify/backups/..staging-*.db.tmp-* /var/lib/ponify/backups/.tmp-*.db' || true
find "$BACKUP_DIR" -maxdepth 1 -type f -name '.ponify-manifest-*.tmp-*' -delete || true

# Consistency snapshot без остановки сервера; файл создаётся с правами 0600.
docker exec "$CONTAINER" "$BIN" backup "$stage" --db "$DB_IN_CONTAINER"

# Забрать на хост и опубликовать атомарно.
docker cp "${CONTAINER}:${stage}" "$tmp_host"
chmod 600 "$tmp_host"
mv "$tmp_host" "$host_dest"
chmod 600 "$host_dest"

# Удалить staging из volume (ошибка чистки не должна мешать ротации/отчёту).
docker exec "$CONTAINER" rm -f "$stage" || true

# Ротация: удалить только свои бэкапы старше ~14 дней (не валить отчёт при ошибке find).
find "$BACKUP_DIR" -maxdepth 1 -type f -name 'ponify-manifest-*.db' \
	-mtime +"$RETENTION_DAYS" -delete || true

echo "ponify-backup: ok: $host_dest"
