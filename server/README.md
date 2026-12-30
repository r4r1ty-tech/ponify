# server — `ponify-syncd`

Тонкий сервис синхронизации манифеста Ponify: Go 1.27 + SQLite (`modernc.org/sqlite`, pure Go без cgo), один бинарник. Аудио на сервере нет — только журнал операций и материализованный снимок.

Протокол и тест-векторы: `../docs/protocol.md`, `../docs/protocol-test-vectors.json` (v1), `../docs/protocol-test-vectors-v2.json` (v2, `album_completion`). Версия сервера `0.3.1`, протокол v2 (`protocol: 2`, features `["album_completion","artwork","lyrics","synced_lyrics"]`), обратная совместимость с v1 сохранена.

## Сборка и проверки

```bash
cd server
gofmt -l .
go vet ./...
go build ./...
go test ./...
go test -race ./...
go build -o /tmp/ponify-syncd ./cmd/ponify-syncd
```

Зависимости: `modernc.org/sqlite v1.60.1` (pure Go SQLite) и `golang.org/x/text v0.37.0` (Unicode NFC для проверки `path`) плюс их транзитивные. Сеть при `go test` не нужна.

## Локальный запуск

```bash
cd server
DB=/tmp/ponify-manifest.db
rm -f "$DB" "$DB-wal" "$DB-shm"

go build -o /tmp/ponify-syncd ./cmd/ponify-syncd

# 1. Первичный снимок каталога (идемпотентно: повторный запуск даст duplicates=1745)
/tmp/ponify-syncd import-catalog ../catalog.jsonl --db "$DB"

# 1b. v2: полные альбомы/недостающие треки (идемпотентно; 416 записей = 292 update + 124 add)
/tmp/ponify-syncd import-album-completion ../album-completion.jsonl --db "$DB"

# 2. Токен устройства — печатается один раз в stdout, в БД хранится только sha256
TOKEN=$(/tmp/ponify-syncd token add linux-laptop --db "$DB")
echo "$TOKEN"  # сохранить в secure storage клиента; в логи не выводить

# 3. Сервер
/tmp/ponify-syncd serve --addr 127.0.0.1:8787 --db "$DB"
```

Токены можно также задать при старте: `--tokens /etc/ponify/tokens` (строки `device_id=token`, chmod 600) или `--tokens "laptop=...,phone=..."`; сервер хеширует их и кладёт в БД только для новых устройств (существующие записи, включая отозванные, не трогаются; plaintext можно удалить). Тот же путь через `PONIFY_TOKENS`. Также поддерживаются `PONIFY_DB`, `PONIFY_ADDR`. Файл БД создаётся/открывается с правами `0600`; `backup` пишет через временный файл, fsync и атомарную публикацию `os.Link` (не перезаписывает существующий файл) с `0600`. `last_seen_at` обновляется не чаще раза в минуту на устройство (в том числе на GET); метка троттлинга ставится только после успешной записи в БД, при ошибке следующий запрос повторяет попытку.

Проверка:

```bash
curl -s http://127.0.0.1:8787/healthz
curl -s http://127.0.0.1:8787/v1/time
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8787/v1/snapshot | jq '.seq, (.tracks|length)'
curl -s -H "Authorization: Bearer $TOKEN" 'http://127.0.0.1:8787/v1/ops?since=0&limit=5'
```

## CLI

```
ponify-syncd serve [--addr 127.0.0.1:8787] [--db PATH] [--tokens FILE|dev=token,...]
    [--rate-limit-unauth-per-min 60] [--rate-limit-device-per-min 300]
    [--rate-limit-burst N] [--rate-limit-unauth-burst 20] [--rate-limit-device-burst 60]
    [--trusted-proxies 127.0.0.1/32,::1/128|none]
ponify-syncd token add <device_id> [--db PATH]      # случайный 32-байтный bearer, печатается один раз
ponify-syncd token list [--db PATH]
ponify-syncd token revoke <device_id> [--db PATH]
ponify-syncd import-catalog <catalog.jsonl> [--db PATH]
ponify-syncd import-album-completion <album-completion.jsonl> [--db PATH]
ponify-syncd backup <dest.db> [--db PATH]           # VACUUM INTO для ежедневного бэкапа
ponify-syncd --version                              # 0.3.1
```

Env-аналоги: `PONIFY_RATE_LIMIT_UNAUTH_PER_MIN`, `PONIFY_RATE_LIMIT_DEVICE_PER_MIN`, `PONIFY_RATE_LIMIT_BURST`, `PONIFY_RATE_LIMIT_UNAUTH_BURST`, `PONIFY_RATE_LIMIT_DEVICE_BURST`, `PONIFY_TRUSTED_PROXIES`. `0` в `*-per-min` отключает соответствующий лимитер; отрицательные значения — ошибка запуска; `burst=0` трактуется как `1`; `--trusted-proxies none` — не доверять XFF никому.

`--db` по умолчанию: `$PONIFY_DB` или `/var/lib/ponify/manifest.db`.

## API (кратко)

| Метод | Путь | Авторизация | Ответ |
|---|---|---|---|
| GET | `/healthz` | нет | `{status, version, max_seq, protocol: 2, features: ["album_completion","artwork","lyrics","synced_lyrics"]}` |
| GET | `/v1/time` | нет | `{time, unix_ms}` для HLC |
| POST | `/v1/ops` | Bearer | `{accepted, duplicates, max_seq}`; ≤500 оп, ≤1 MiB, идемпотентно по `op_id` |
| GET | `/v1/ops?since=<seq>&limit=500` | Bearer | `{ops, next_seq, has_more}` |
| GET | `/v1/snapshot?include_deleted=0` | Bearer | `{seq, tracks}` (материализованный редьюсером снимок) |
| GET | `/v1/tracks?include_deleted=0` | Bearer | синоним `/v1/snapshot` для отладки |

Rate limiting включён по умолчанию: токен-bucket в памяти — 60 req/min (burst 20) на IP для неавторизованных запросов (включая `/healthz`, `/v1/time`, 404/405, неверные/отозванные токены и ошибки lookup) и 300 req/min (burst 60) на `device_id` для авторизованных; превышение — `429 {"error":{"code":"rate_limited",...}}` + `Retry-After` + `X-RateLimit-Limit`/`X-RateLimit-Remaining: 0` (429 приоритетнее 401/403/405). `X-Forwarded-For` учитывается только от доверенных прокси (по умолчанию loopback `127.0.0.1/32,::1/128` — локальный Caddy/nginx), цепочка разбирается справа налево со спуфинг-защитой; с недоверенного адреса XFF игнорируется. В `trusted-proxies` нельзя включать клиентские сети; при доверии loopback любой локальный процесс может подставить XFF; если прокси не передаёт XFF — все клиенты делят один bucket `127.0.0.1`. Bucket'ы чистятся лениво (idle >10 мин), при переполнении (10 000 на лимитер) вытесняются самые старые по `touched` (LRU, ~10% за раз).

Подробности (формат `set`, HLC, конфликты, ошибки, лимиты, XFF, примеры curl) — в `../docs/protocol.md`.

## Импорт каталога

`import-catalog` читает `catalog.jsonl`, нормализует ISRC (trim + верхний регистр, проверка `id == trk_<ISRC>`), валидирует строки и пишет по одной `add`-операции на трек с детерминированным `op_id = catalog:<track_id>:<sha256(set)[:16]>`, `device_id=catalog` и единым `ts = max(now, max(ts прошлых catalog-операций) + 1ms)` без клампа: монотонность сохраняется, поэтому изменённая строка побеждает старую по `ts`; при legacy future catalog-операциях логируется `catalog_last_ts_future` (окно `MaxFutureSkew` применяется только к HTTP `POST /v1/ops`). Повторный импорт неизменённого файла — `accepted=0, duplicates=1745`. В stdout печатается JSON с покрытием:

- 1745 треков, 1745 уникальных ISRC;
- 168 записей `aliases` у 151 трека (исходный CSV: 1913 строк = 1814 Liked + 99 Top, 1745 уникальных ISRC, 70 CSV-групп дублей / 71 лишняя строка в лайках; в готовом `catalog.jsonl` дубли уже свёрнуты);
- 99 `top_rank`;
- контексты: `liked` 1743, `top2026` 99.

Изменённая строка каталога получает новый `op_id` и `ts` больше прошлых `catalog`-операций (перезаписывает поля при следующем импорте).

`import-catalog` остаётся строго v1: расширенные поля (`album_artist`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source`, `alt_sources`, `album_completion`) и `trk_<ULID>` им отклоняются; необязательные `artwork_url`, `lyrics` и `synced_lyrics` (с 0.3.1) принимаются и валидируются.

## Протокол v2 (`album_completion`) и `import-album-completion`

Сервер `0.3.1` реализует v2 (с 0.2.0): в `/healthz` добавлены `"protocol": 2` и feature `album_completion`; с 0.3.0 — features `"artwork"`/`"lyrics"` и nullable-поля Track `artwork_url` (`http`/`https` URL ≤2048 байт без userinfo, LWW/`null`) и `lyrics` (UTF-8 ≤65536 байт, управляющие только `\n`/`\r`/`\t`, `""` допустима, LWW/`null`); с 0.3.1 — feature `"synced_lyrics"` и nullable-поле Track `synced_lyrics` (LRC-текст с временными метками, та же валидация, что у `lyrics`: UTF-8 ≤65536 байт, управляющие только `\n`/`\r`/`\t`, `""` допустима, строгий LRC-синтаксис не требуется, обычное скалярное LWW-поле, `null` очищает, `delete`/`restore` не трогают, независимо от `lyrics`), поддержка полей в `import-catalog` (валидируются; в `add` только non-null, `null`/отсутствие опускаются) и `import-album-completion`; в модели Track появилось nullable-поле `album_completion` (`{album, album_artist, complete, expected_total, expected_track_ids}`, фиксированный порядок ключей, `expected_track_ids` сортируются/дедуплицируются, `len == expected_total`; `album_artist` — непустая строка или `null`; `album` — непустая строка ≤1024 байт NFC; `complete` — строго bool; `expected_total` — 1..500; ровно 5 обязательных ключей). Поле участвует в LWW как единый скаляр `(ts, device_id, op_id)`, `null` очищает поле по LWW, `delete`/`restore` его не трогают; `add`/`update` с полем принимаются в `POST /v1/ops`. В снимке поле присутствует всегда (`null`, если не задано); v1-запросы и векторы работают без изменений.

`import-album-completion <file.jsonl> [--db PATH]` читает JSONL строк `{"track_id":"trk_...","set":{"add":{...}}}` / `{"set":{"update":{...}}}` (стройный `DecodeStrict`, только `add`/`update`, дубли `track_id` — ошибка с номером строки; весь файл валидируется до записи). Для `add` с `isrc` ISRC нормализуется (`TrimSpace`+upper) и требуется `track_id == trk_<ISRC>`; `add` без `isrc` требует `track_id` вида `^trk_[0-9A-HJKMNP-TV-Z]{26}$` (ULID-подобный Crockford base32); явный `"isrc": null` запрещён. `update` допускает любой валидный `trk_*` и непустой набор полей. Используется `device_id = "catalog"` и та же монотонная цепочка `ts = max(now, max(ts прошлых catalog-операций)+1ms)` без клампа (с предупреждением `catalog_last_ts_future`), `op_id = "album-completion:<track_id>:<sha256(canonical set)[:16]>"` (идемпотентно), запись чанками ≤500, в stdout JSON `{coverage, records, adds, updates, accepted, duplicates, max_seq}`, в лог — `album_completion_imported`. Ошибки: `line N (track_id): field ...`.

Сидирование v2: `tools/build_album_completion.py` собирает `../album-completion.jsonl` из `catalog.jsonl`, `sources/coverage.json`, `sources/sources.jsonl` и опционально `sources/work/deezer_albums_v2.json` (42 альбома по умолчанию: 292 `update` + 124 `add`; см. `../tools/README.md`).

Миграция v1→v2 и откат: схема БД **не меняется** (payload — JSON в `ops`), у старых треков `album_completion: null`; перед обновлением — бэкап (`backup`). **Откат на v1 допустим только если в журнале нет операций с `album_completion`** (v1-редьюсер отвергает неизвестное поле в сохранённых ops); при наличии v2-операций восстанавливайте бэкап v1 либо оставайтесь на v2.

## Тесты

`go test ./...` и `go test -race ./...` (httptest + unit):
- `internal/protocol`: валидация `set`/полей/путей/секретных ключей, HLC, тест-векторы v1 `docs/protocol-test-vectors.json` и v2 `docs/protocol-test-vectors-v2.json` (включая независимость от порядка операций), валидация/канонизация/JSON-порядок `album_completion` (null, tie-break, очистка), валидация/LWW `artwork_url`/`lyrics`/`synced_lyrics`, разбор `import-album-completion` (add/update, ISRC/ULID, дубли, trailing, delete/restore reject), парсинг реального `catalog.jsonl` и `album-completion.jsonl`, отклонение v2-полей `ParseCatalog`;
- `internal/store`: токены (ротация/отзыв/персистентность), идемпотентность `op_id`, пагинация `since/limit`, `AllOpsWithSeq`, backup;
- `internal/api`: `/healthz` (`protocol: 2`, `features`), `/v1/time`, auth (401/403, отзыв, device_id из токена и mismatch), идемпотентность батча и дубли `op_id` внутри батча, атомарность батча, пагинация, валидация (400, trailing JSON, будущий `ts`/`deleted_at` → 400), `POST /v1/ops` с `album_completion`/`null` и отклонением невалидных 400 atomic, лимиты (500 оп / 1 MiB → 413, в т.ч. chunked), snapshot (включая `"album_completion": null`)/delete/restore/конфликты, `include_deleted=1`, кэш снимка по `max_seq`, `last_seen_at` на GET, HTTP-логи без токенов; rate limiter (429 + `Retry-After`, раздельные IP/device bucket'ы, восстановление по окну, отключение `0`, eviction/cleanup, конкурентность, XFF trusted/untrusted и разбор цепочки);
- `cmd`: идемпотентный импорт каталога и `import-album-completion`, монотонный `ts` (общая цепочка `catalog`, legacy future), `import-catalog` отвергает v2-вход, `ts` импорта не в будущем, revoke → рестарт с bootstrap-токенами остаётся 403, лишние аргументы `token list/revoke`.

## Деплой на VDS (systemd)

Файлы: `deploy/ponify-syncd.service`, `deploy/syncd.env.example`.

```bash
# бинарник
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o ponify-syncd ./cmd/ponify-syncd

# на VDS (moyavds): пользователь и каталоги
sudo useradd --system --home /var/lib/ponify --shell /usr/sbin/nologin ponify
sudo mkdir -p /opt/ponify /var/lib/ponify /var/backups/ponify /etc/ponify
sudo install -m 0755 ponify-syncd /opt/ponify/ponify-syncd
sudo chown ponify:ponify /var/lib/ponify /var/backups/ponify

# первичный импорт каталога и токены
sudo -u ponify /opt/ponify/ponify-syncd import-catalog /path/catalog.jsonl --db /var/lib/ponify/manifest.db
sudo -u ponify /opt/ponify/ponify-syncd token add linux-laptop --db /var/lib/ponify/manifest.db

sudo cp deploy/ponify-syncd.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now ponify-syncd
curl -s http://127.0.0.1:8787/healthz
```

Юнит: `User=ponify`, `NoNewPrivileges=yes`, `ProtectSystem=strict`, `ReadWritePaths=/var/lib/ponify`, `MemoryMax=128M`, логи в journald JSON (`journalctl -u ponify-syncd -o cat`). Сервис слушает `127.0.0.1:8787`; для публикации по HTTPS поставьте перед ним reverse proxy (Caddy/nginx на том же хосте): он завершает TLS и передаёт `X-Forwarded-For` с `127.0.0.1`, который по умолчанию входит в доверенные прокси; наружу напрямую порт не открывается. Если proxy на другом адресе — добавьте его IP/CIDR в `--trusted-proxies`. Альтернатива — Tailscale (`tailscale serve`). Rate limiter и Bearer-авторизация включены по умолчанию.

Бэкап (пример cron/systemd timer):

```bash
/opt/ponify/ponify-syncd backup "/var/backups/ponify/manifest-$(date +%F).db" --db /var/lib/ponify/manifest.db
find /var/backups/ponify -name 'manifest-*.db' -mtime +14 -delete
```

## Docker deployment (rootless, glebprod)

Целевой хост — `glebprod` (`13.143.234.228`), rootless Docker пользователя `deploy`
(`ssh glebprod-deploy`, uid 1003). Раскладка и план — по `artifacts/vds-audit.md`
(§3–4, §7–8, §10): проекты в `/home/deploy/apps/<name>`, публикация портов
только на `127.0.0.1:18000-18999`, бэкапы — вне каталога проекта,
`/home/deploy/backups/ponify`. Хостовые iptables/маршрутизация/VPN не меняются;
`80`/`443` занимает хостовый Caddy, не Docker.

Файлы в репозитории: `Dockerfile`, `.dockerignore`, `docker-compose.yml`,
`deploy/Caddyfile.player.snippet`, `deploy/ponify-backup.sh`,
`deploy/ponify-backup.service`, `deploy/ponify-backup.timer`.

### Раскладка на glebprod (план T6)

```
/home/deploy/apps/ponify/
  docker-compose.yml        # копия server/docker-compose.yml
  src/                      # копия каталога server/ (Dockerfile, go.mod, cmd/, internal/, deploy/)
  catalog.jsonl             # временно на время импорта (chmod 644), затем удалить
/home/deploy/backups/ponify/  # бэкапы БД, 0700, ВНЕ каталога проекта
```

Копирование выполняет оператор (агент ничего не деплоит):

```bash
# на glebprod-deploy
install -d -m 750 ~/apps/ponify ~/apps/ponify/src
install -d -m 700 ~/backups/ponify
# с ноутбука (без секретов; compose кладётся в корень проекта, исходники — в src/)
rsync -a --delete --exclude .git --exclude '*.env' --exclude 'docker-compose.yml' \
  /home/alex/dev/spotik/server/ glebprod-deploy:apps/ponify/src/
scp /home/alex/dev/spotik/server/docker-compose.yml \
  glebprod-deploy:apps/ponify/docker-compose.yml
```

Образ: multi-stage `golang:1.27.4-alpine` → `alpine:3.22` + `ca-certificates`
(busybox `sh`/`rm`/`wget`/`id`/`touch`), сборка
`CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w"`, бинарник
`/opt/ponify/ponify-syncd`, uid/gid `10001:10001`. `ENTRYPOINT` намеренно не
задан (как в плане T6): команды вызывают бинарник явно —
`/opt/ponify/ponify-syncd serve|import-catalog|token|backup ...`; `CMD` по
умолчанию — `serve --addr 0.0.0.0:8787 --db /var/lib/ponify/manifest.db`.
Имя образа — `ponify-syncd:local`, контейнера — `ponify-syncd`.
Порт контейнера `8787`, на хосте — `127.0.0.1:18080:8787` (выбран в T6/аудите;
перед деплоем проверить `ss -Hlnt | grep -E ':180(80|87|88)\b'`; `18087` —
резерв/тестовый порт restore, `18088` — резерв).

env по умолчанию: `PONIFY_DB=/var/lib/ponify/manifest.db`,
`PONIFY_ADDR=0.0.0.0:8787`; флаги `serve --addr 0.0.0.0:8787 --db ...` заданы
в `command` явно. Доп. env (реальные имена): `PONIFY_TOKENS` (файл или
`dev=token,...`), `PONIFY_RATE_LIMIT_UNAUTH_PER_MIN`,
`PONIFY_RATE_LIMIT_DEVICE_PER_MIN`, `PONIFY_RATE_LIMIT_BURST`,
`PONIFY_RATE_LIMIT_UNAUTH_BURST`, `PONIFY_RATE_LIMIT_DEVICE_BURST`,
`PONIFY_TRUSTED_PROXIES` (флаги `--tokens`, `--rate-limit-*`,
`--trusted-proxies`). Отдельной переменной `PONIFY_TOKENS_FILE` нет.
`docker-compose.yml` не подключает `env_file`, поэтому одного файла
`./syncd.env` недостаточно: нужно либо раскомментировать переменную в
`environment` compose, либо добавить `env_file: ./syncd.env`. Если подключить
`./syncd.env` (chmod 600, не коммитить), он перекроет только переменные, не
заданные в `environment` compose (`PONIFY_TOKENS`, `PONIFY_RATE_LIMIT_*`,
`PONIFY_TRUSTED_PROXIES`), но не `PONIFY_DB`/`PONIFY_ADDR` — они заданы в
compose явно (см. `deploy/syncd.env.example`).

### Сборка и запуск

Порядок первого деплоя: `docker compose build` → one-shot проверка/chown
volume, импорт каталога, токены (ниже) → `docker compose up -d`. Восстановление
БД — только при остановленном сервисе (`docker compose down`).

```bash
cd /home/deploy/apps/ponify
docker compose config --quiet      # проверено на Compose v5.8.1
docker compose build
# ... первичная инициализация: проверка volume, import-catalog, token add (ниже) ...
docker compose up -d
docker compose ps
# healthz — только на glebprod или через SSH-туннель (см. «Логи, healthcheck»)
curl -fsS http://127.0.0.1:18080/healthz
```

Образ можно собрать на ноутбуке и загрузить (`docker build -t ponify-syncd:local
server/ && docker save ponify-syncd:local | gzip | ssh glebprod-deploy 'gunzip |
docker load'`), либо собрать на хосте (`docker compose build`, контекст `./src`).
Ограничения контейнера: `read_only: true`, `tmpfs /tmp` (16 МБ), `cap_drop: [ALL]`,
`security_opt: [no-new-privileges:true]`, лимиты через
`deploy.resources.limits` (`cpus: "0.5"`, `memory: 160M`, `pids: 64` —
проверено `docker compose config` на v5.8.1), `user: "10001:10001"`, логи
`json-file` 10 МБ × 3, `restart: unless-stopped`.
`HEALTHCHECK` есть и в `Dockerfile`, и в compose (`CMD-SHELL wget -qO- ...`).

### Данные, права и helper-команды (rootless + cap_drop)

Named volume `ponify-data` (явное `name: ponify-data`) монтируется в
`/var/lib/ponify`. При первом старте Docker копирует каталог из образа с
владельцем `10001:10001` — обычно всё работает сразу. Проверка:

```bash
cd /home/deploy/apps/ponify
docker compose up -d
docker exec ponify-syncd id                                  # uid=10001(ponify) gid=10001(ponify)
docker exec ponify-syncd ls -ldn /var/lib/ponify /var/lib/ponify/backups  # 10001 10001
docker exec ponify-syncd sh -c 'touch /var/lib/ponify/.w && rm -f /var/lib/ponify/.w'
```

Если volume создан заранее/вручную/после restore и корень `root:root` (в
rootless это `deploy` на хосте), uid 10001 не запишет БД — нужен one-shot
chown. **Важно:** `docker compose run --user 0:0` наследует `cap_drop: ALL` и
теряет `CHOWN`/`DAC_OVERRIDE`/`FOWNER`, поэтому `chown`/`chmod` там падают
EPERM. Используйте отдельный `docker run` без `cap_drop` (rootless userns даёт
root-в-контейнере = `deploy` на хосте полный набор caps внутри userns, sudo не
нужен):

```bash
# One-shot chown volume (plain docker run, НЕ docker compose run).
docker compose stop ponify-syncd 2>/dev/null || true
docker run --rm --user 0:0 --entrypoint sh \
  -v ponify-data:/var/lib/ponify \
  ponify-syncd:local -c \
  'chown -R 10001:10001 /var/lib/ponify && chmod 750 /var/lib/ponify && chmod 700 /var/lib/ponify/backups'
docker compose up -d
```

(Альтернатива — override compose с `cap_add: [CHOWN, DAC_OVERRIDE, FOWNER]`, но
plain `docker run` проще и не трогает боевой compose.)

Bind-каталог `./data:/var/lib/ponify` с `USER 10001` в rootless Docker **не**
подходит: uid 10001 мапится в subuid пользователя `deploy` (например
`296608+`), и каталог, созданный `deploy`, был бы недоступен для записи без
chown в subuid (требует root). Если всё же нужен bind — запускайте основной
контейнер `user: "0:0"`, но по умолчанию выбран named volume. Файл БД и так
создаётся с правами `0600`.

### Инициализация: каталог и токены

```bash
cd /home/deploy/apps/ponify

# 1. Импорт каталога (идемпотентно; для изменения catalog.jsonl достаточно повторить).
# Рекомендуемый вариант B: catalog.jsonl — public-данные, chmod 644 читается uid 10001,
# импорт идёт штатным пользователем, без root/chown; после импорта файл удалить.
chmod 644 catalog.jsonl
docker compose run --rm --no-deps \
  -v "$PWD/catalog.jsonl:/import/catalog.jsonl:ro" \
  --entrypoint /opt/ponify/ponify-syncd \
  ponify-syncd import-catalog /import/catalog.jsonl --db /var/lib/ponify/manifest.db
rm -f catalog.jsonl

# 2. Токен устройства: -T обязателен (без TTY stderr/JSON-лог может смешаться
#    с stdout и попасть в файл токена). stdout — только токен + \n.
umask 077
docker compose run --rm --no-deps -T \
  ponify-syncd /opt/ponify/ponify-syncd token add linux-laptop --db /var/lib/ponify/manifest.db \
  > token-linux-laptop.txt
chmod 600 token-linux-laptop.txt
# Проверка (POSIX sh/bash): ровно одна строка, 43 символа base64url (+ \n), без JSON-логов.
test "$(wc -l < token-linux-laptop.txt)" -eq 1 \
  && test "$(tr -d '\n' < token-linux-laptop.txt | wc -c)" -eq 43 \
  && echo token-ok
# Перенести токен в secure storage клиента, затем удалить файл с хоста:
rm -f token-linux-laptop.txt

# Список/отзыв устройств (при работающем контейнере):
docker exec ponify-syncd /opt/ponify/ponify-syncd token list --db /var/lib/ponify/manifest.db
docker exec ponify-syncd /opt/ponify/ponify-syncd token revoke <device_id> --db /var/lib/ponify/manifest.db
```

Если `catalog.jsonl` нельзя сделать 0644: альтернатива — root-helper через
plain `docker run` (без cap_drop) с последующим chown, либо выдать токен/импорт
через `docker exec ponify-syncd /opt/ponify/ponify-syncd ...` (контейнер уже
работает под 10001). `token add` при работающем сервере безопасен (SQLite WAL,
`busy_timeout=5000`), но на первом деплое проще до `up -d`.

Альтернатива bootstrap-токенам: `PONIFY_TOKENS` в env (файл `/run/secrets/tokens`
или строка `device=token,...`). При bind-монтировании файла токенов помните,
что `0600`-файл `deploy` виден uid 10001 как `root:root 0600` и не читается;
проще сложить токены в `./syncd.env` (chmod 600, не коммитить) или выдавать
через `token add` — на сервере хранится только sha256.

### Логи, healthcheck, обновление, PONIFY_TRUSTED_PROXIES

```bash
cd /home/deploy/apps/ponify
docker compose logs -f --tail=100 ponify-syncd   # JSON-логи slog в stderr, без токенов
docker compose ps                                 # STATUS ... (healthy)
docker inspect --format '{{json .State.Health}}' ponify-syncd
docker exec ponify-syncd /opt/ponify/ponify-syncd --version
```

Healthcheck — `wget -qO- http://127.0.0.1:8787/healthz >/dev/null || exit 1`
(busybox wget в alpine; distroless не используется).

`/healthz` на `127.0.0.1:18080` слушается только на glebprod; с ноутбука —
через SSH-туннель (не публикуйте порт наружу):

```bash
ssh -N -L 127.0.0.1:18080:127.0.0.1:18080 glebprod-deploy
curl -fsS http://127.0.0.1:18080/healthz
# публичный HTTPS (после применения Caddy-блока):
curl -fsS --max-time 10 https://player.r4r1ty.fun/healthz
```

Помните: `/healthz` без авторизации отдаёт `status`, `version`, `max_seq`,
`protocol` и `features`; на публичном домене это раскрывает версию и размер
журнала (осознанный риск теста; позже можно ограничить Caddy/авторизацией или
урезать ответ).

**PONIFY_TRUSTED_PROXIES (Caddy → контейнер):** Caddy на хосте ходит на
`127.0.0.1:18080`, но контейнер видит соединение от rootlesskit/slirp gateway,
а не от `127.0.0.1`. По умолчанию доверяются только `127.0.0.1/32,::1/128`,
поэтому `X-Forwarded-For` не используется и все неавторизованные клиенты
делят один bucket по gateway-IP (консервативно, не ломает безопасность).
Проверка фактического IP — по JSON-логу `http_request` (поле `client_ip`):

```bash
# на glebprod или через туннель сделать запрос, затем посмотреть лог:
curl -fsS http://127.0.0.1:18080/healthz >/dev/null
docker logs ponify-syncd --tail=20 2>&1 | grep http_request | tail -5
# смотреть "client_ip": если это НЕ 127.0.0.1 (например 10.0.2.2 или gateway
# compose-сети) — при необходимости доверять XFF задать именно этот адрес/узкую
# подсеть в compose environment или ./syncd.env, перезапустить
# `docker compose up -d`, затем снова проверить client_ip на публичном запросе:
# он должен стать реальным IP клиента. Важно: docker-compose.yml НЕ подключает
# env_file, поэтому одного ./syncd.env недостаточно — раскомментируйте
# переменную в `environment` compose или добавьте `env_file: ./syncd.env`.
# Не хардкодить 172.19.0.0/16 без проверки и не добавлять в trusted-proxies
# клиентские/публичные сети.
```

Обновление: пересобрать и поднять (`docker compose up -d --build`; схема БД
применяется идемпотентно при старте). Перед обновлением — бэкап. Откат — см.
раздел «Откат».

### Бэкап и восстановление

Бэкап делает сам бинарник (`VACUUM INTO`, консистентно при работающем
сервере, файл `0600`). Скрипт `deploy/ponify-backup.sh` (bash, `docker exec` от
uid 10001 + `docker cp`, `flock`, уникальное имя
`ponify-manifest-YYYYMMDD-HHMMSS.db`, ротация 14 дней `-mtime +13`, подчистка
stale staging/`.tmp`) кладёт копии **вне каталога проекта**:
`/home/deploy/backups/ponify/` (0700) — `rm -rf ~/apps/ponify` при откате
бэкапы не удаляет (согласовано с `artifacts/vds-audit.md` §8, §10).

```bash
# разовый запуск (повторный запуск создаёт НОВЫЙ файл с другим временем)
/bin/bash /home/deploy/apps/ponify/src/deploy/ponify-backup.sh
ls -la /home/deploy/backups/ponify/

# ежедневный systemd user timer (linger у deploy уже включён; docker — rootless)
mkdir -p ~/.config/systemd/user
cp /home/deploy/apps/ponify/src/deploy/ponify-backup.service ~/.config/systemd/user/
cp /home/deploy/apps/ponify/src/deploy/ponify-backup.timer ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now ponify-backup.timer
systemctl --user list-timers --all | grep ponify
journalctl --user -u ponify-backup.service -n 50 --no-pager
```

Юнит: `After=docker.service` / `Requires=docker.service` (user-юнит rootless
Docker), `HOME=/home/deploy`, `PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin`,
`DOCKER_HOST=unix:///run/user/1003/docker.sock` (проверено на glebprod:
сокет rootless Docker `deploy`; если uid другой — поправить),
`ExecStart=/bin/bash /home/deploy/apps/ponify/src/deploy/ponify-backup.sh`,
таймер ежедневно `03:30 UTC` + `RandomizedDelaySec=5m`. Зависимости скрипта:
`bash`, `docker` (rootless context), `flock` (util-linux), `install`, `find` —
на Debian 13/glebprod есть (проверено `command -v`).

Восстановление (сервер остановлен). Бэкап на хосте — `0600` у `deploy`; в
контейнере uid 0 = `deploy`, поэтому helper запускается plain `docker run
--user 0:0` **без `cap_drop: ALL`** (см. выше про EPERM), копирует файл в
volume и обязательно выставляет `chown 10001:10001` + `chmod 600`; основной
сервис остаётся под `10001:10001`:

```bash
cd /home/deploy/apps/ponify
docker compose down
docker run --rm --user 0:0 --entrypoint sh \
  -v ponify-data:/var/lib/ponify \
  -v /home/deploy/backups/ponify:/restore:ro \
  ponify-syncd:local -c '
    set -eu
    src=/restore/ponify-manifest-YYYYMMDD-HHMMSS.db
    test -f "$src"
    rm -f /var/lib/ponify/manifest.db-wal /var/lib/ponify/manifest.db-shm
    cp "$src" /var/lib/ponify/manifest.db.restore
    chown 10001:10001 /var/lib/ponify/manifest.db.restore
    chmod 600 /var/lib/ponify/manifest.db.restore
    mv /var/lib/ponify/manifest.db.restore /var/lib/ponify/manifest.db
  '
docker compose up -d
docker exec ponify-syncd ls -ln /var/lib/ponify/manifest.db   # 10001 10001, -rw-------
```

Эквивалент без root-helper: временно `chmod 644` бэкап на хосте и выполнить
копирование/`chmod 600` из контейнера под `--user 10001:10001` (plain `docker
run`, без `cap_drop`), но файл бэкапа на хосте тогда читается локальными
пользователями — по умолчанию используется helper с chown.

Проверка восстановления на тестовом порту **18087** (не на боевом 18080):

```bash
# --- на glebprod (пользователь deploy) ---
# копия backup -> restore-test.db в volume (docker cp кладёт root:root 0600)
docker cp /home/deploy/backups/ponify/ponify-manifest-YYYYMMDD-HHMMSS.db \
  ponify-syncd:/var/lib/ponify/restore-test.db
docker run --rm --user 0:0 --entrypoint sh \
  -v ponify-data:/var/lib/ponify ponify-syncd:local -c \
  'chown 10001:10001 /var/lib/ponify/restore-test.db && chmod 600 /var/lib/ponify/restore-test.db'
docker run -d --rm --name ponify-restore --user 10001:10001 \
  -p 127.0.0.1:18087:8787 -v ponify-data:/var/lib/ponify \
  --read-only --tmpfs /tmp:size=16m,mode=1777 --cap-drop ALL \
  --security-opt no-new-privileges:true ponify-syncd:local \
  /opt/ponify/ponify-syncd serve --addr 0.0.0.0:8787 --db /var/lib/ponify/restore-test.db

# --- на ноутбуке ---
ssh -N -L 127.0.0.1:18087:127.0.0.1:18087 glebprod-deploy
# в другом терминале ноутбука:
curl -fsS http://127.0.0.1:18087/healthz

# --- снова на glebprod (пользователь deploy) ---
docker stop ponify-restore
docker run --rm --user 0:0 --entrypoint sh \
  -v ponify-data:/var/lib/ponify ponify-syncd:local -c \
  'rm -f /var/lib/ponify/restore-test.db /var/lib/ponify/restore-test.db-wal /var/lib/ponify/restore-test.db-shm'
```

### HTTPS через Caddy (хостовый)

`deploy/Caddyfile.player.snippet` — site-блок `player.r4r1ty.fun`:
`reverse_proxy 127.0.0.1:18080`, `request_body { max_size 2MB }`, HSTS,
скрытие `Server`/`Via`/`X-Powered-By` (`defer` в `header`, чтобы удалять и
заголовки, добавленные Caddy/upstream), access-лог без credentials (Caddy по
умолчанию редактирует `Authorization`/`Cookie`; `log_credentials` не включать).
Перед вставкой — проверить A/AAAA: `dig +short A player.r4r1ty.fun` →
`13.143.234.228`, `dig +short @1.1.1.1 AAAA player.r4r1ty.fun` и `@8.8.8.8` —
**пусто** (у `glebprod` нет глобального IPv6; если AAAA
`2a03:6f00:1::5c35:60df` ещё у регистратора — удалить, подождать TTL 600).

Применяет root/Алексей на glebprod по инструкции в комментариях файла (и
`artifacts/vds-audit.md` §7): бэкап `/etc/caddy/Caddyfile` → вставка блока в
конец → `caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile` →
`systemctl kill -s USR1 caddy` (из-за `admin off`; `ExecReload`/`caddy reload`
не работают) → fallback `systemctl restart caddy` в окно низкой нагрузки.
Проверки заголовков:

```bash
curl -fsS --max-time 10 https://player.r4r1ty.fun/healthz
curl -sI --max-time 10 http://player.r4r1ty.fun/healthz | head -6        # 308 -> https
curl -sI --max-time 10 https://player.r4r1ty.fun/healthz \
  | grep -Ei 'strict-transport|server|via|powered'
# ожидается Strict-Transport-Security; Server/Via/X-Powered-By отсутствуют
```

`defer` — основное решение: он удаляет заголовки, добавленные Caddy/upstream
после формирования ответа. `header_down -Server` в `reverse_proxy` не уберёт
`Server: Caddy` (это собственный заголовок Caddy, не upstream); если `Server`
всё же виден — проверить фактический ответ/версию Caddy на хосте. Агент/деплой-скрипт
хостовые файлы не правит. Старые сайты после reload тоже проверить (см. чек-лист).

### Откат (согласовано с artifacts/vds-audit.md §10)

```bash
# 1) остановить/удалить контейнер и проект Ponify (соседний apps не трогать)
cd ~/apps/ponify && docker compose down      # volume ponify-data сохраняется
docker image rm ponify-syncd:local 2>/dev/null || true
# 2) удалить user timer и сам каталог проекта; ~/backups/ponify НЕ трогаем
systemctl --user disable --now ponify-backup.timer 2>/dev/null || true
rm -f ~/.config/systemd/user/ponify-backup.service \
      ~/.config/systemd/user/ponify-backup.timer
systemctl --user daemon-reload
systemctl --user list-timers --all --no-pager
rm -rf ~/apps/ponify                          # бэкапы в ~/backups/ponify остаются
# полное удаление volume — только после архива бэкапов:
# docker volume rm ponify-data
# 3) вернуть Caddyfile (root, см. audit §10): cp -a бэкапа,
#    chown root:caddy && chmod 0640, caddy validate, systemctl kill -s USR1 caddy
#    (fallback: systemctl restart caddy в окно низкой нагрузки)
# 4) сверить контрольные точки (ip route/rule, iptables-save, сервисы, старые сайты)
```

Хостовые iptables/маршруты/VPN не затрагиваются: rootless Docker работает в
slirp4netns/собственном netns, port-driver `builtin`; Caddy-блок и контейнер
откатываются независимо. Полные команды отката и сверки — в
`../artifacts/vds-audit.md` §10.

### Smoke-чек-лист после деплоя (T12R §4)

1. **id/version**: `docker exec ponify-syncd id` → `uid=10001(ponify)
   gid=10001(ponify)`; `docker exec ponify-syncd /opt/ponify/ponify-syncd
   --version` → `0.3.1`; `docker ps` → `Up ... (healthy)`.
2. **volume**: `docker exec ponify-syncd ls -ldn /var/lib/ponify
   /var/lib/ponify/backups` → `10001 10001`; `docker exec ponify-syncd sh -c
   'touch /var/lib/ponify/.w && rm -f /var/lib/ponify/.w'` без ошибок; если
   нет — plain `docker run --user 0:0 ... chown` (см. «Данные, права»).
3. **API**: healthz на glebprod/через туннель `:18080` и публично
   `https://player.r4r1ty.fun/healthz` → `200 {"status":"ok",...}`; без токена
   `/v1/snapshot` → `401`; с токеном → `200`; временный `revoke-test`
   `token add`/`revoke` → до `200`, после `403`; серия запросов без токена
   даёт `429` + `Retry-After` (лимитер).
4. **backup**: `/bin/bash .../ponify-backup.sh` дважды подряд → два разных
   файла `ponify-manifest-YYYYMMDD-HHMMSS.db` в `/home/deploy/backups/ponify/`
   (0600, каталог 0700); ротация: файл старше 14 дней удаляется; повторный
   запуск не падает с «exists»; `systemctl --user list-timers | grep ponify`.
5. **restore**: восстановление из бэкапа и тестовый `serve` на `:18087` с
   `restore-test.db`, healthz через туннель, затем остановка и очистка
   `restore-test.db*` (см. «Бэкап и восстановление»).
6. **Caddy**: `caddy validate` OK; после `USR1` `journalctl -u caddy` без
   ошибок; `curl -sI https://player.r4r1ty.fun/healthz` — HSTS есть,
   `Server`/`Via`/`X-Powered-By` скрыты; AAAA пуст; старые сайты
   (`gandon.broodmother.me`, `ssau.r4r1ty.fun`, `pr.vrtx.net.ru`) отвечают с
   теми же статусами/заголовками; сервисы `xray-exit`, `openflux@cups1`,
   `ssau-*`, `caddy`, `eda-telemetry`, `fail2ban` — active.
7. **trusted proxies**: `docker logs ponify-syncd` показывает фактический
   `client_ip`; решение о `PONIFY_TRUSTED_PROXIES` — только после этой
   проверки (см. раздел выше).

## Ponify Connect и статистика прослушиваний (v0.4.0)

С версии `0.4.0` схема SQLite мигрируется идемпотентно `v1 → v2 → v3` в транзакции: добавляются таблицы `device_push_endpoints`, `connect_pending_commands` и `listening_events`. В `/healthz` версия `0.4.0`, добавлены features `auth`, `connect`, `stats` (при сохранении `album_completion`, `artwork`, `lyrics`, `synced_lyrics`, `auth_pair` и опционально `auth_telegram`).

В модели `Track` появилось опциональное nullable-поле `genres` (`json:"genres,omitempty"`, ≤16 тегов, каждый ≤64 байт UTF-8). Существующие тест-векторы v1 и v2 не затронуты.

### Эндпоинты Ponify Connect (только Go stdlib, Bearer auth, изоляция по `user_id`)

| Метод | Путь | Описание |
|---|---|---|
| GET | `/v1/connect/stream` | SSE (`text/event-stream`, heartbeat `: ping` каждые 25 с, сразу шлёт `devices_updated` и неистёкшие `connect_pending_commands` с выставлением `delivered_at`) |
| GET | `/v1/connect/devices` | Устройства пользователя со статусом `online` / `sleeping` / `offline`, `is_active`, `playback_state` |
| POST | `/v1/connect/state` | Публикация состояния воспроизведения (обновляет hub, рассылает `state_updated` остальным устройствам) |
| POST | `/v1/connect/command` | Команда (`play|pause|toggle|seek|next|prev|volume|shuffle|repeat|download_track|play_track`) |
| POST | `/v1/connect/transfer` | Перенос воспроизведения (`track_id`, `position_ms`, `is_playing`, `queue_track_ids`, `queue_index`, `shuffle`, `repeat_mode`) |
| POST | `/v1/connect/event` | Обратная связь клиента (в т.ч. `type: "track_missing"`), ретранслируется по SSE остальным устройствам |
| GET | `/v1/connect/pending` | Забрать и подтвердить pending-команды по REST |
| PUT / DELETE | `/v1/connect/push` | Регистрация/удаление UnifiedPush endpoint текущего устройства (с SSRF-проверкой `https://` и запретом loopback/RFC1918/link-local/CGNAT) |

Если у `target_device_id` нет активного SSE-потока, команда сохраняется в `connect_pending_commands` (TTL 90 с). Если зарегистрирован UnifiedPush endpoint, сервер отправляет `POST` с `X-Priority: 5` и телом `{"type":"ponify_connect_wake","cmd_id":"...","from_device_id":"...","command_type":"..."}` (без Bearer-токенов и секретов). При совпадении префикса с `PONIFY_NTFY_PUBLIC_URL` адрес переписывается на `PONIFY_NTFY_INTERNAL_URL` (внутри Docker-сети), и только туда добавляется `PONIFY_NTFY_TOKEN`.

### Статистика прослушиваний (опциональная, offline-first)

| Метод | Путь | Описание |
|---|---|---|
| POST | `/v1/stats/events` | Батч `{events:[...]}` (≤200 событий, ≤512 KiB, идемпотентность по `event_id` → `{accepted, duplicates}`) |
| GET | `/v1/stats/summary?period=7d\|30d\|365d\|all` | Агрегаты по `user_id`: `total_listened_ms`, `total_plays`, `top_tracks`, `top_artists`, `top_albums`, `top_genres` (≤50), `by_device` |
| DELETE | `/v1/stats/events` | Удаление всех событий прослушивания текущего `user_id` |

### Локальные конфиги ntfy / UnifiedPush

- `docker-compose.yml`: сервис `ntfy` (`binwiederhier/ntfy:v2.11`, `127.0.0.1:18081:80`, `cap_drop: ALL`, `no-new-privileges`, memory limit `96M`, volume `ntfy-cache`).
- `deploy/ntfy-server.yml.example`: UnifiedPush без upstream, `auth-default-access: deny-all` (анонимный доступ только к `up*`).
- `deploy/Caddyfile.player.snippet`: `flush_interval -1` для `/v1/connect/stream` в `player.r4r1ty.fun` и отдельный блок `ntfy.r4r1ty.fun`.
- `deploy/syncd.env.example`: `PONIFY_NTFY_PUBLIC_URL`, `PONIFY_NTFY_INTERNAL_URL`, `PONIFY_NTFY_TOKEN`.

## Структура

```
server/
  Dockerfile                   multi-stage сборка образа (golang:1.27.4-alpine -> alpine:3.22)
  .dockerignore                исключает секреты/данные/каталог/токены из контекста
  docker-compose.yml           для /home/deploy/apps/ponify (context ./src, порт 18080)
  cmd/ponify-syncd/main.go     CLI: serve/token/import-catalog/import-album-completion/backup, graceful shutdown, bootstrap-токены
  internal/protocol/           типы, валидация set (включая album_completion v2), HLC, редьюсер, парсер catalog.jsonl и album-completion.jsonl
  internal/store/              SQLite: ops, devices (sha256 токена), meta, VACUUM INTO
  internal/api/                HTTP API, Bearer auth, лимиты, JSON-логи, recovery
  deploy/ponify-syncd.service  systemd-юнит (VDS/systemd)
  deploy/syncd.env.example     пример окружения (без секретов), вкл. Docker-переменные
  deploy/Caddyfile.player.snippet  site-блок Caddy для player.r4r1ty.fun (порт 18080)
  deploy/ponify-backup.sh      бэкап SQLite из rootless Docker в ~/backups/ponify, ротация 14 дней
  deploy/ponify-backup.service systemd user unit (oneshot, /bin/bash, DOCKER_HOST)
  deploy/ponify-backup.timer   systemd user timer (ежедневно 03:30 UTC)
```
