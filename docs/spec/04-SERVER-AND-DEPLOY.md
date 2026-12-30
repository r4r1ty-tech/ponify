# 04. Сервер `ponify-syncd` и деплой

> **Дополнение 0.4.0 (2026-12-30):**
> Целевая версия сервера — **`ponify-syncd 0.4.0`** (Go + SQLite): добавлены Telegram/QR-авторизация (`/v1/auth/*`), **Ponify Connect** (SSE + REST + `PUT|DELETE /v1/connect/push`), опциональная статистика (`/v1/stats/*`) и nullable `genres`. Рядом на VDS разворачивается **self-hosted `ntfy`** как UnifiedPush-реле для пробуждения спящего Android (без токенов и приватных данных в push-payload). См. `docs/API.md` §8.8–§8.10.

> **Статус:** **Accepted** — код сервера (T2), протокол v1, rate limiting (**T2-rate / T2R6**), **T12 / T12-fix (Docker/Caddy/бэкап/Dockerfile, T12R3 ACCEPT)**, **T2 v2 (`album_completion`/`import-album-completion`, O20) — ACCEPT** (сервер `0.2.0`), **протокол 0.3.0 (`artwork_url`/`lyrics`, O22) — ACCEPT** (сервер **`0.3.0`**, features `["album_completion","artwork","lyrics"]`), **фикс 413 — ACCEPT** (bounded drain/`Connection: close`, chunked, тесты на реальном сервере), **ребрендинг сервера — ACCEPT WITH FIXES** (единственное low — пути в `server/README.md`/`tools/README.md` — исправлены на `/home/alex/dev/spotik`); **деплой на `glebprod` ВЫПОЛНЕН 2026-12-30** (O9/O5 resolved): `https://player.r4r1ty.fun`, 0.3.0, `max_seq` 5754, 1869 треков, Caddy + Let's Encrypt, HTTP→HTTPS 308, HSTS, `ponify-backup.timer` активен, restore-test на 18087, контрольные точки совпали; `03-DATA-AND-SYNC.md` §16–§17, O20/O22 resolved; справочник API — `docs/API.md`.
> **Дата:** 2026-12-30
> **Основано на:** `server/README.md` (0.3.0, `artwork_url`/`lyrics`, `import-album-completion`, фикс 413), `server/Dockerfile`, `server/docker-compose.yml`, `server/deploy/*`, `docs/protocol.md` §1/§6.6/§9/§10/§11, `docs/API.md` §7.2/§7.3, `artifacts/vds-audit.md`, `artifacts/deploy-glebprod-20261230-065403/REPORT.md`, `artifacts/deploy-0.3.0-20261230T142913Z/REPORT.md`, `server/cmd/ponify-syncd/main.go`, `server/internal/*`, `~/.config/agents/SERVERS.md` (раздел «Пользователь deploy», без секретов).

> **Фактический деплой (2026-12-30):** 06:54 UTC — первичный деплой 0.2.0 (`catalog.jsonl` 1745 + `album-completion.jsonl` 416, 1745 update-операций `source`/`alt_sources`, токены Linux `~/.config/ponify/token` 0600 и Android `~/ponify-android-token.txt` 0600 — значения не в доках; Caddy/Let's Encrypt, backup timer, restore-test 18087). 14:29–14:33 UTC — обновление до **0.3.0**: `features: ["album_completion","artwork","lyrics"]`, `max_seq` 4054→**5754**, 1700 update-операций (artwork 1663, lyrics 1223, source 573, alt_sources 566); снимок: 1869 треков, `source` non-null 1685 (http 15, torrent 640, youtube 1030), `artwork_url` 1663, `lyrics` 1223, `label` 1745, `album_completion` 416; контрольные точки до/после совпали. Карта источников (2026-12-30): lossless **638** (FLAC 579, ALAC 55, WAV 4), lossy 1039, needs_account 8, unresolved 60; E2E-тестеры 6/6 PASS.

## Оглавление

1. [Зачем этот документ](#зачем-этот-документ)
2. [Что такое `ponify-syncd`](#что-такое-ponify-syncd)
3. [Хост, порт и сеть](#хост-порт-и-сеть)
4. [Код, CLI, флаги и env](#код-cli-флаги-и-env)
5. [API, авторизация и безопасность](#api-авторизация-и-безопасность)
6. [Rate limiting и доверенные прокси](#rate-limiting-и-доверенные-прокси)
7. [Docker-образ и compose (rootless, glebprod)](#docker-образ-и-compose-rootless-glebprod)
8. [Раскладка на glebprod и сборка](#раскладка-на-glebprod-и-сборка)
9. [Данные, UID, volume и helper-команды](#данные-uid-volume-и-helper-команды)
10. [Инициализация: каталог и токены](#инициализация-каталог-и-токены)
11. [HTTPS `player.r4r1ty.fun` через Caddy](#https-playerr4r1tyfun-через-caddy)
12. [DNS и IPv6](#dns-и-ipv6)
13. [Бэкап и восстановление](#бэкап-и-восстановление)
14. [Runbook деплоя](#runbook-деплоя)
15. [Runbook отката](#runbook-отката)
16. [Контрольные проверки и запреты](#контрольные-проверки-и-запреты)
17. [Мониторинг, логи, инциденты](#мониторинг-логи-инциденты)
18. [Чек-лист перед деплоем](#чек-лист-перед-деплоем)

## Зачем этот документ

Дать всё для локальной разработки, ревью, безопасного деплоя на тестовый хост и отката без риска для соседних сервисов. Прод `moyavds` **не используется** (перегружен: load ~3, swap ~2.4G, диск 83%, :8080 занят).

## Что такое `ponify-syncd`

- **Go 1.27** (в `go.mod`/`golang:1.27.4-alpine`), один статический бинарник, **SQLite `modernc.org/sqlite v1.60.1`** (pure Go, без cgo) + `golang.org/x/text v0.37.0` (Unicode NFC для проверки `path`).
- Хранилище: `/var/lib/ponify/manifest.db` — журнал операций `ops`, токены `devices` (только `sha256`), `meta`. Аудио на сервере **нет**.
- CLI: `serve`, `token add|list|revoke`, `import-catalog`, `import-album-completion`, `backup`, `--version` (`0.3.0`).
- Реализация: `cmd/ponify-syncd/main.go`; `internal/protocol` (типы, валидация, HLC, редьюсер, парсеры `catalog.jsonl` и `album-completion.jsonl`, `album_completion` v2, `artwork_url`/`lyrics` 0.3.0); `internal/store` (SQLite, токены, `VACUUM INTO`); `internal/api` (HTTP, Bearer, лимиты, JSON-логи, recovery, `ratelimit.go`).
- Архитектурная схема и принцип — `03-DATA-AND-SYNC.md`; схема БД применяется идемпотентно при старте.
- **Протокол v2 (`album_completion`, T2 v2 / `import-album-completion`) — ACCEPT:** реализован в `ponify-syncd` 0.2.0 (в 0.3.0 сохранено) — команда `import-album-completion` (JSONL `add`/`update`, расширенные поля `album_artist`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source`, `alt_sources`, `contexts: ["album_complete"]`, `trk_<ulid>` без ISRC — ULID 26 Crockford, детерминированный `op_id="album-completion:<track_id>:<sha16>"`), поле `album_completion` в `add`/`update`/снимке (LWW-скаляр, `null`-очистка, `album_artist: null`, сборники, канонизация `expected_track_ids`), `"protocol": 2` и `"features": ["album_completion","artwork","lyrics"]` в `/healthz` (0.3.0), `docs/protocol-test-vectors-v2.json` (11 кейсов), `tools/build_album_completion.py` (+ реальный `album-completion.jsonl`: 42 альбома, 292 update + 124 add = 416; 8 аномалий Deezer по `--include-anomalies`; 444 сингла исключены; 2 warning MUSIC 35/30, Title Tk 4/3); схема БД не меняется, у старых треков `album_completion: null`, откат на v1 — только без v2-операций в журнале; `go test`/`-race` зелёные. Подробности — `server/README.md`, `docs/protocol.md` §10. **Историческое (до 0.2.0):** сервер был v1, отвергал `album_completion` с `400 invalid_op`, `import-catalog` не принимал расширенные поля/`trk_<ulid>`, команды `import-album-completion` не было; в 0.2.0 `import-catalog` по-прежнему строго v1.
- **Протокол 0.3.0 (`artwork_url`, `lyrics`, O22) — ACCEPT и задеплоен:** nullable-поля Track `artwork_url` (http/https URL ≤2048 байт UTF-8, host непустой, userinfo запрещён) и `lyrics` (UTF-8 ≤65536 байт, control-символы запрещены кроме `\n`/`\r`/`\t`, `""` допустима и отлична от `null`); LWW по полю, `null` — очистка, в снимке всегда; `import-catalog` принимает оба поля (только non-null в `add`), `import-album-completion` тоже; `label` сохранён (1745). `features: ["album_completion","artwork","lyrics"]` в `/healthz`, `docs/protocol.md` §11, `docs/API.md` §7.2/§7.3. Проверки: Go gofmt/vet/build/test/`-race` OK; pytest **123 passed**; `scripts/e2e.sh` **PASS=51**. Каталог обогащён: `artwork_url` 1663 (1636 Deezer + 27 iTunes, null 82), `lyrics` 1223/1745 (LRCLIB 1212, lyrics.ovh 11; high 1206/medium 5/low 12; не найдено 520, instrumental 2, ошибок 0).
- **Oversize/413 (фикс ACCEPT):** тело `POST /v1/ops` >1 MiB (`Content-Length` известен) → ограниченный drain до `4 * MaxBodyBytes` с read deadline 1s и/или заголовок `Connection: close`; chunked-тело drain-ится; `413 payload_too_large` стабильно доставляется клиенту без RST; тесты на реальном HTTP-сервере; e2e проверяет Content-Length и chunked (по 3 повтора, `http-summary.json`).

## Хост, порт и сеть

| Параметр | Значение |
|---|---|
| Тестовый хост | **`glebprod`** (`13.143.234.228`, tailnet `100.114.5.20`), Debian 13 trixie, 4 vCPU, ~2.5 GiB доступно, 46 GiB свободно |
| Пользователь | `deploy` (uid 1003), вход `ssh glebprod-deploy`, linger включён |
| Docker | rootless **29.10.2**, API 1.57, Compose **v5.8.1**, rootlesskit 3.4.0+dev, runc 1.5.3, containerd 2.4.3, storage `overlayfs`, сеть `slirp4netns --disable-host-loopback`, port-driver `builtin` (host-iptables/маршруты не меняются) |
| Каталог проекта | `/home/deploy/apps/ponify/` — `docker-compose.yml` + `src/` (копия `server/`); соседний `/home/deploy/apps` с `apps-tg-relay-1` не трогать |
| Публикация порта | **`127.0.0.1:18080:8787`** (закрыто/решено, O4 resolved): основной боевой порт |
| `18087` | **только restore-test** (временный контейнер проверки восстановления) |
| `18088` | резерв |
| Домен | `player.r4r1ty.fun` |
| Caddy | хостовый systemd-сервис (не контейнер), `/usr/local/bin/caddy`, v2.11.7, слушает `*:80`/`*:443`; в Caddyfile `admin off`, `ExecReload` не работает → перечитывание `systemctl kill -s USR1 caddy` |
| Бэкапы | `/home/deploy/backups/ponify/` (`~/backups/ponify`, 0700, **вне** каталога проекта) |

## Код, CLI, флаги и env

```text
ponify-syncd serve [--addr 127.0.0.1:8787] [--db PATH] [--tokens FILE|dev=token,...]
    [--rate-limit-unauth-per-min 60] [--rate-limit-device-per-min 300]
    [--rate-limit-burst N] [--rate-limit-unauth-burst 20] [--rate-limit-device-burst 60]
    [--trusted-proxies 127.0.0.1/32,::1/128|none]
ponify-syncd token add <device_id> [--db PATH]      # 32 случайных байта base64url, печатается один раз
ponify-syncd token list [--db PATH]
ponify-syncd token revoke <device_id> [--db PATH]
ponify-syncd import-catalog <catalog.jsonl> [--db PATH]          # строго v1
ponify-syncd import-album-completion <album-completion.jsonl> [--db PATH]  # v2: add/update
ponify-syncd backup <dest.db> [--db PATH]           # VACUUM INTO, атомарная публикация
ponify-syncd --version                               # 0.3.0
```

| Env | Назначение / дефолт |
|---|---|
| `PONIFY_DB` | путь БД; дефолт `/var/lib/ponify/manifest.db` |
| `PONIFY_ADDR` | адрес; дефолт `127.0.0.1:8787` (в контейнере — `0.0.0.0:8787`) |
| `PONIFY_TOKENS` | bootstrap-токены: файл (строки `device_id=token`) или `dev=token,...`; сервер хеширует и добавляет только новые устройства, существующие (включая отозванные) не трогает |
| `PONIFY_RATE_LIMIT_UNAUTH_PER_MIN` | `60` (`0` — отключить лимитер) |
| `PONIFY_RATE_LIMIT_DEVICE_PER_MIN` | `300` (`0` — отключить) |
| `PONIFY_RATE_LIMIT_BURST` | задаёт burst обоим потокам (переопределяется отдельными) |
| `PONIFY_RATE_LIMIT_UNAUTH_BURST` | `20` |
| `PONIFY_RATE_LIMIT_DEVICE_BURST` | `60` |
| `PONIFY_TRUSTED_PROXIES` | `127.0.0.1/32,::1/128` (`none` — никому) |

Правила: отрицательные `per-min`/burst — ошибка запуска; `burst=0` трактуется как `1`; `--trusted-proxies none` — не доверять XFF никому; `token add` можно запускать при работающем сервере (WAL, `busy_timeout=5000`), но на первом деплое проще до `up -d`. Файл БД создаётся с правами `0600`; `backup` пишет через временный файл, fsync и атомарную публикацию `os.Link` (не перезаписывает существующий файл) с `0600`. `last_seen_at` обновляется не чаще раза в минуту на устройство (включая GET); метка троттлинга ставится только после успешной записи.

## API, авторизация и безопасность

- API и коды ошибок — `03-DATA-AND-SYNC.md` §8. В systemd-варианте слушает **только loopback** (`127.0.0.1:8787`); в контейнере — `0.0.0.0:8787` (иначе rootless port-forward не достучится), наружу публикуется только `127.0.0.1:18080`.
- **Токены:** `device_id` + 32 случайных байта (base64url, 43 символа); на сервере только `sha256(token)` hex; сравнение constant-time; `device_id` операции берётся из токена; `403 device_mismatch` при несовпадении; отзыв — `token revoke`; токены **не логируются**.
- **Секреты в манифесте запрещены:** ключи в `source`/`alt_sources`, содержащие `cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl` → `400 invalid_op`.
- **Валидация:** `path` (NFC, относительный POSIX, без `..`, сегменты ≤255 байт), `aliases` (≤100 записей, слияние по `spotify_uri`), `alt_sources` (dedup+sort), лимиты 500 оп/1 MiB, `MaxFutureSkew = 5m`, полный батч валидируется до записи.
- **HTTP-таймауты:** `ReadHeader 5s`, `Read/Write 15s`, `Idle 60s`; graceful shutdown; JSON-логи в `stderr` без заголовков авторизации, токенов и тел запросов.
- **Bootstrap-токены** (`PONIFY_TOKENS`) — альтернатива `token add`; plaintext на сервере лучше не хранить (предпочтителен `token add`, в БД только sha256). В compose `env_file` не подключён; `./syncd.env` (chmod 600, не коммитить) может перекрыть `PONIFY_TOKENS`/`PONIFY_RATE_LIMIT_*`/`PONIFY_TRUSTED_PROXIES`, но не `PONIFY_DB`/`PONIFY_ADDR` (они заданы в `environment` compose явно).

## Rate limiting и доверенные прокси

In-memory token bucket, два независимых лимитера (без внешних зависимостей); **T2-rate / T2R6 — Accepted**:

| Поток | Ключ | Дефолт | Что учитывается |
|---|---|---|---|
| Неавторизованный | IP клиента | **60 req/min, burst 20** | `GET /healthz`, `GET /v1/time`, запросы без/с неверным/отозванным токеном, неизвестные пути (404) и 405 |
| Авторизованный | `device_id` (из токена) | **300 req/min, burst 60** | успешно авторизованные `/v1/ops`, `/v1/snapshot`, `/v1/tracks` |

- Пополнение непрерывно `per_min / 60` токенов/с, максимум `burst`.
- При превышении — `429 {"error":{"code":"rate_limited","message":"too many requests, retry later"}}`, заголовки `Retry-After` (целые секунды до следующего токена, ≥1), `X-RateLimit-Limit`, `X-RateLimit-Remaining: 0`. **429 приоритетнее 401/403/405.**
- Клиент обязан уважать `Retry-After` (ждать не меньше указанного + jitter, без немедленного цикла), не ретраить бесконечно, показывать статус в UI; `429` обрабатывается раньше `401`/`403`; не дёргать `/healthz` и `/v1/time` в цикле.
- Лог: `{"msg":"rate_limited","scope":"ip|device","client_ip":...,"device_id":...,"retry_after_s":...}` — без токенов.
- **X-Forwarded-For:** учитывается **только** если непосредственный peer (`RemoteAddr`) входит в `trusted-proxies`; иначе игнорируется. При доверенном peer цепочка (включая несколько заголовков) разбирается **справа налево**: доверенные прокси пропускаются, первый валидный недоверенный IP — клиент (спуфинг слева не создаёт новый bucket). Невалидные элементы пропускаются; если недоверенных hop'ов нет — fallback на `RemoteAddr`. IPv4-mapped CIDR нормализуются к IPv4.
- **Предупреждения:** никогда не включать в `trusted-proxies` клиентские сети/публичные диапазоны; при доверии loopback любой локальный процесс может подставить XFF (поэтому порт слушается только на loopback).
- **Caddy → контейнер:** Caddy на хосте ходит на `127.0.0.1:18080`, но контейнер видит соединение от rootlesskit/slirp gateway (не `127.0.0.1`). При дефолтном `PONIFY_TRUSTED_PROXIES=127.0.0.1/32,::1/128` XFF **не доверяется**, все неавторизованные клиенты делят один bucket по gateway-IP (консервативно). Фактический `client_ip` проверить по JSON-логу `http_request`; при необходимости доверять XFF задать **точный** адрес/узкую подсеть в compose environment/`./syncd.env` и перезапустить `docker compose up -d` (не хардкодить `172.19.0.0/16` без проверки). В Caddy модуля `rate_limit` нет, fail2ban — только `sshd`.
- **Память/eviction:** ≤10 000 bucket'ов на лимитер; лениво раз в минуту удаляются неактивные >10 минут; при переполнении вытесняются самые старые по `touched` (LRU, при равенстве — по ключу), ~10% записей за вызов. Укладывается в `MemoryMax=128M` / лимит контейнера 160M.
- **Критерий до открытия 443:** серия запросов без токена даёт `401`, затем `429` с `Retry-After`; валидный токен продолжает работать.

## Docker-образ и compose (rootless, glebprod)

Файлы T12-fix в репозитории (`server/`):

| Файл | Назначение |
|---|---|
| `Dockerfile` | multi-stage **`golang:1.27.4-alpine`** → `alpine:3.22` + `ca-certificates` (busybox `sh`/`rm`/`wget`/`id`/`touch`); сборка `CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w"`; бинарник **`/opt/ponify/ponify-syncd`** (chmod 0755); uid/gid **10001:10001** (`ponify`), `/var/lib/ponify` 0750, `/var/lib/ponify/backups` 0700; **`ENTRYPOINT` намеренно не задан** — команды вызывают бинарник явно (`/opt/ponify/ponify-syncd serve|import-catalog|import-album-completion|token|backup ...`), `CMD ["/opt/ponify/ponify-syncd", "serve", "--addr", "0.0.0.0:8787", "--db", "/var/lib/ponify/manifest.db"]`; `HEALTHCHECK` через busybox `wget`; `STOPSIGNAL SIGTERM`; `EXPOSE 8787` |
| `.dockerignore` | исключает секреты/данные/каталог из контекста |
| `docker-compose.yml` | проект `name: ponify`, сервис/контейнер `ponify-syncd`, `build.context: ./src`, `image: ponify-syncd:local`, `restart: unless-stopped`, `user: "10001:10001"`, `command: ["/opt/ponify/ponify-syncd","serve","--addr","0.0.0.0:8787","--db","/var/lib/ponify/manifest.db"]`, `ports: "127.0.0.1:18080:8787"`, `volumes: ponify-data:/var/lib/ponify`, `read_only: true`, `tmpfs: /tmp:size=16m,mode=1777`, `cap_drop: [ALL]`, `security_opt: no-new-privileges:true`, `stop_grace_period: 15s`, лимиты `deploy.resources.limits` (`cpus "0.5" / memory 160M / pids 64`), `logging json-file 10m×3`, `healthcheck: ["CMD-SHELL","wget -qO- http://127.0.0.1:8787/healthz >/dev/null \|\| exit 1"]` (30s/3s/3/10s); volume `ponify-data` с явным `name: ponify-data` |
| `deploy/Caddyfile.player.snippet` | site-блок `player.r4r1ty.fun` (см. §11) |
| `deploy/ponify-backup.sh` | бэкап через `docker exec` + `docker cp`, `flock`, уникальные имена, ротация `-mtime +13` (см. §13) |
| `deploy/ponify-backup.service` / `.timer` | systemd user units: ежедневно **03:30 UTC**, `Persistent=true`, `RandomizedDelaySec=5m`, `DOCKER_HOST=unix:///run/user/1003/docker.sock`, `ExecStart=/bin/bash /home/deploy/apps/ponify/src/deploy/ponify-backup.sh` |
| `deploy/ponify-syncd.service` / `syncd.env.example` | альтернативный systemd-вариант (не для glebprod; для обычного VPS): `User=ponify`, `Group=ponify`, `StateDirectory=ponify`, `NoNewPrivileges`, `ProtectSystem=strict`, `ReadWritePaths=/var/lib/ponify`, `MemoryMax=128M`, `MemoryHigh=96M`, `TasksMax=64`, `UMask=0077` |

## Раскладка на glebprod и сборка

```text
/home/deploy/apps/ponify/
  docker-compose.yml        # копия server/docker-compose.yml
  src/                      # копия каталога server/ (Dockerfile, go.mod, cmd/, internal/, deploy/)
  catalog.jsonl             # временно на время импорта (chmod 644), затем удалить
/home/deploy/backups/ponify/  # бэкапы БД, 0700, ВНЕ каталога проекта
```

```bash
# на glebprod-deploy
install -d -m 750 ~/apps/ponify ~/apps/ponify/src
install -d -m 700 ~/backups/ponify
# с ноутбука (без секретов; compose в корень проекта, исходники — в src/)
rsync -a --delete --exclude .git --exclude '*.env' --exclude 'docker-compose.yml' \
  /home/alex/dev/spotik/server/ glebprod-deploy:apps/ponify/src/
scp /home/alex/dev/spotik/server/docker-compose.yml \
  glebprod-deploy:apps/ponify/docker-compose.yml

cd /home/deploy/apps/ponify
docker compose config --quiet      # проверено на Compose v5.8.1
docker compose build               # образ ponify-syncd:local, контекст ./src
```

Альтернатива: собрать образ на ноутбуке и загрузить (`docker build -t ponify-syncd:local server/ && docker save ponify-syncd:local | gzip | ssh glebprod-deploy 'gunzip | docker load'`). **Не запускать `docker compose` без `-f ~/apps/ponify/docker-compose.yml` из `~/apps`** (там чужой проект `apps`/tg-relay). Ограничения контейнера — в таблице §7.

## Данные, UID, volume и helper-команды

Named volume **`ponify-data`** (явное `name: ponify-data`) монтируется в `/var/lib/ponify`. При первом старте Docker копирует каталог из образа с владельцем `10001:10001` — обычно всё работает сразу. Проверка:

```bash
cd /home/deploy/apps/ponify
docker compose up -d
docker exec ponify-syncd id                                  # uid=10001(ponify) gid=10001(ponify)
docker exec ponify-syncd ls -ldn /var/lib/ponify /var/lib/ponify/backups  # 10001 10001
docker exec ponify-syncd sh -c 'touch /var/lib/ponify/.w && rm -f /var/lib/ponify/.w'
```

- **UID-маппинг rootless:** хостовый `uid 1003` (`deploy`) внутри контейнера = `uid 0 (root)`. Bind-файл `0600` от `deploy` виден в контейнере как `root:root 0600` → процесс под uid 10001 получает `Permission denied` (та же логика для `docker cp` при восстановлении). Bind-каталог `./data:/var/lib/ponify` с `USER 10001` в rootless Docker **не подходит**: uid 10001 мапится в subuid пользователя `deploy` (например `296608+`), и каталог, созданный `deploy`, был бы недоступен для записи без chown в subuid (требует root). По умолчанию — named volume; файл БД создаётся с правами `0600`.
- Если volume создан заранее/вручную/после restore и корень `root:root` (в rootless это `deploy` на хосте) — uid 10001 не запишет БД, нужен one-shot chown. **Важно: `docker compose run --user 0:0` наследует `cap_drop: ALL` и теряет `CHOWN`/`DAC_OVERRIDE`/`FOWNER`, поэтому `chown`/`chmod` там падают с EPERM.** Использовать **plain `docker run`** без `cap_drop` (rootless userns даёт root-в-контейнере = `deploy` на хосте полный набор caps внутри userns, sudo не нужен):

```bash
# One-shot chown volume (plain docker run, НЕ docker compose run).
docker compose stop ponify-syncd 2>/dev/null || true
docker run --rm --user 0:0 --entrypoint sh \
  -v ponify-data:/var/lib/ponify \
  ponify-syncd:local -c \
  'chown -R 10001:10001 /var/lib/ponify && chmod 750 /var/lib/ponify && chmod 700 /var/lib/ponify/backups'
docker compose up -d
```

Альтернатива — override compose с `cap_add: [CHOWN, DAC_OVERRIDE, FOWNER]`, но plain `docker run` проще и не трогает боевой compose. После ручных манипуляций с volume обязательно проверить `ls -ldn`.

## Инициализация: каталог и токены

```bash
cd /home/deploy/apps/ponify

# 1. Импорт каталога (идемпотентно; для изменения catalog.jsonl — повторить).
# Рекомендуемый вариант B: catalog.jsonl — public-данные, chmod 644 читается uid 10001,
# импорт идёт штатным пользователем (uid 10001), без root/chown; после импорта удалить.
chmod 644 catalog.jsonl
docker compose run --rm --no-deps \
  -v "$PWD/catalog.jsonl:/import/catalog.jsonl:ro" \
  --entrypoint /opt/ponify/ponify-syncd \
  ponify-syncd import-catalog /import/catalog.jsonl --db /var/lib/ponify/manifest.db
rm -f catalog.jsonl

# Альтернатива, если catalog.jsonl нельзя сделать 0644 (root-helper БЕЗ cap_drop,
# т.к. compose run --user 0:0 падает EPERM; затем чтим владельца volume):
# docker run --rm --user 0:0 --entrypoint /opt/ponify/ponify-syncd \
#   -v ponify-data:/var/lib/ponify -v "$PWD/catalog.jsonl:/import/catalog.jsonl:ro" \
#   ponify-syncd:local import-catalog /import/catalog.jsonl --db /var/lib/ponify/manifest.db
# docker run --rm --user 0:0 --entrypoint sh -v ponify-data:/var/lib/ponify \
#   ponify-syncd:local -c 'chown -R 10001:10001 /var/lib/ponify && chmod 750 /var/lib/ponify && chmod 700 /var/lib/ponify/backups'
# Либо, если контейнер уже работает под 10001: docker exec ponify-syncd /opt/ponify/ponify-syncd import-catalog ... (файл должен быть доступен uid 10001).

# 2. Токен устройства: -T обязателен (без TTY stderr/JSON-лог может смешаться
#    с stdout и попасть в файл токена). stdout — только токен + \n.
umask 077
docker compose run --rm --no-deps -T \
  ponify-syncd /opt/ponify/ponify-syncd token add linux-laptop --db /var/lib/ponify/manifest.db \
  > token-linux-laptop.txt
chmod 600 token-linux-laptop.txt
# Проверка: ровно одна строка, 43 символа base64url (+ \n), без JSON-логов.
[[ "$(wc -l < token-linux-laptop.txt)" -eq 1 && "$(tr -d '\n' < token-linux-laptop.txt | wc -c)" -eq 43 ]] \
  && echo token-ok
# Перенести токен в secure storage клиента, затем удалить файл с хоста:
rm -f token-linux-laptop.txt

# Список/отзыв устройств (при работающем контейнере):
docker exec ponify-syncd /opt/ponify/ponify-syncd token list --db /var/lib/ponify/manifest.db
docker exec ponify-syncd /opt/ponify/ponify-syncd token revoke <device_id> --db /var/lib/ponify/manifest.db
```

- `token add` при работающем сервере безопасен (SQLite WAL, `busy_timeout=5000`), но на первом деплое проще до `up -d`. Повторный импорт неизменённого каталога — `accepted=0, duplicates=1745`. Изменённая строка получает новый `op_id` и `ts` больше прошлых catalog-операций.
- Альтернатива bootstrap-токенам: `PONIFY_TOKENS` в env (файл `/run/secrets/tokens` или строка `device=token,...`). При bind-монтировании файла токенов помните, что `0600`-файл `deploy` виден uid 10001 как `root:root 0600`; проще `./syncd.env` (chmod 600, не коммитить) или `token add` — на сервере только sha256.
- **Секреты:** значения токенов не печатать в отчёт/логи; временные файлы удалять с хоста.

## HTTPS `player.r4r1ty.fun` через Caddy

Caddy — хостовый systemd-процесс (не контейнер), слушает `*:80/*:443`, `127.0.0.1:18080` ему доступен (как `18001` у `pr.vrtx.net.ru`). Существующие блоки `gandon.broodmother.me`, `ssau.r4r1ty.fun`, `pr.vrtx.net.ru` **не менять**. В Caddy нет `log_credentials` (не включать); `trusted_proxies` не заданы — Caddy сам добавляет реальный IP клиента в `X-Forwarded-For`.

Актуальный snippet (`server/deploy/Caddyfile.player.snippet`):

```caddyfile
player.r4r1ty.fun {
	request_body {
		max_size 2MB
	}
	reverse_proxy 127.0.0.1:18080
	header {
		-Server
		-Via
		-X-Powered-By
		defer
		Strict-Transport-Security "max-age=31536000; includeSubDomains"
		X-Content-Type-Options "nosniff"
		Referrer-Policy "no-referrer"
	}
	log {
		output stderr
		format json
	}
}
```

- **`defer` в `header` обязателен:** удаление `Server`/`Via`/`X-Powered-By` применяется после формирования ответа (в т.ч. `Server` от Caddy/upstream). Если `Server` всё же виден — проверить на хосте и при необходимости добавить `header_down -Server` в `reverse_proxy`.
- **Предусловия до вставки блока:** `dig +short A player.r4r1ty.fun` → `13.143.234.228`; `dig +short @1.1.1.1 AAAA player.r4r1ty.fun` и `@8.8.8.8` — **пусто** (у `glebprod` нет глобального IPv6; если AAAA `2a03:6f00:1::5c35:60df` ещё есть у регистратора — удалить, подождать TTL 600); на хосте `curl -fsS http://127.0.0.1:18080/healthz` → 200 (контейнер поднят).

Применение (выполняет **root/Алексей** на `glebprod`, не из контейнера и не агентом; агент/деплой-скрипт хостовые файлы не правит):

```bash
# 1. Бэкап Caddyfile (root:caddy 0640)
stat -c "%U:%G %a" /etc/caddy/Caddyfile
cp -a /etc/caddy/Caddyfile /etc/caddy/Caddyfile.bak-pre-ponify-$(date -u +%Y%m%d-%H%M%S)

# 2. Вставить блок в КОНЕЦ /etc/caddy/Caddyfile (вне других site-блоков; старые блоки не менять)

# 3. Проверка синтаксиса
caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile

# 4. Graceful reload при `admin off` (нет admin API -> сигнал USR1, НЕ `caddy reload`)
systemctl kill -s USR1 caddy
# Fallback только при проблеме, в окно низкой нагрузки: systemctl restart caddy
# (краткий разрыв 80/443 для всех сайтов)

# 5. Проверки
journalctl -u caddy -n 50 --no-pager
curl -fsS --max-time 10 https://player.r4r1ty.fun/healthz
curl -sI --max-time 10 http://player.r4r1ty.fun/healthz | head -6          # 308 -> https
curl -sI --max-time 10 https://player.r4r1ty.fun/healthz \
  | grep -Ei 'strict-transport|server|via|powered'                          # HSTS есть; Server/Via/X-Powered-By отсутствуют
echo | openssl s_client -servername player.r4r1ty.fun -connect 13.143.234.228:443 2>/dev/null \
  | openssl x509 -noout -subject -issuer -dates                             # LE, player.r4r1ty.fun
```

Caddy сам выпускает сертификат Let's Encrypt по HTTP-01 (80/443 открыты в UFW: 22, 80, 443, 24443/tcp+udp от IP пула). При ошибке — откатить Caddyfile из бэкапа (`cp -a`, `chown root:caddy`, `chmod 0640`), `caddy validate`, `systemctl kill -s USR1 caddy`. После reload проверить старые сайты (`gandon.broodmother.me`, `ssau.r4r1ty.fun`, `pr.vrtx.net.ru`) — коды/заголовки как до.

## DNS и IPv6

- `A player.r4r1ty.fun` → `13.143.234.228` (уже настроено; TTL ~600).
- `AAAA`: на момент T6R2 пусто, но ранее был `2a03:6f00:1::5c35:60df`. У `glebprod` **нет глобального IPv6** (`ip -6 route get 2a03:6f00:1::5c35:60df` → `Network is unreachable`). **Перед включением Caddy-блока ещё раз проверить** `dig +short @1.1.1.1 AAAA player.r4r1ty.fun` и `@8.8.8.8` — должно быть пусто; если запись есть у регистратора — **удалить, подождать TTL 600** и повторить. Иначе LE HTTP-01/Caddy может пойти по IPv6 и упасть, а клиенты — пытаться открыть недоступный IPv6. Вопрос O5 — открыт (проверить/удалить).

## Бэкап и восстановление

Бэкап делает сам бинарник (`VACUUM INTO`, консистентно при работающем сервере, файл `0600`). Скрипт `deploy/ponify-backup.sh` (bash, `docker exec` от uid 10001 + `docker cp`, `flock`, уникальное имя `ponify-manifest-YYYYMMDD-HHMMSS.db`, ротация 14 дней `-mtime +13`, подчистка stale staging/`.tmp`) кладёт копии **вне каталога проекта**: `/home/deploy/backups/ponify/` (0700) — `rm -rf ~/apps/ponify` при откате бэкапы не удаляет. Путь скрипта в проекте: `/home/deploy/apps/ponify/src/deploy/ponify-backup.sh` (`PONIFY_BACKUP_DIR` переопределяет каталог).

- **Механика:** `flock -n` на `$BACKUP_DIR/.ponify-backup.lock` (второй экземпляр выходит с 0); проверка `docker inspect --format '{{.State.Running}}' ponify-syncd`; подчистка stale `/var/lib/ponify/backups/.staging-*.db`/`.tmp-*.db` и `.ponify-manifest-*.tmp-*`; `docker exec ponify-syncd /opt/ponify/ponify-syncd backup /var/lib/ponify/backups/.staging-<ts>.db --db /var/lib/ponify/manifest.db`; `docker cp` в `$BACKUP_DIR/.<name>.tmp-<pid>`; `chmod 600`, атомарный `mv`; `docker exec ponify-syncd rm -f <stage>`; ротация `find "$BACKUP_DIR" -maxdepth 1 -type f -name 'ponify-manifest-*.db' -mtime +13 -delete`. Повторный запуск в ту же секунду получает суффикс `-<pid>`. При ошибке чистки staging/ротации скрипт не падает (best-effort).
- **Зависимости:** `bash`, `docker` (rootless), `flock` (util-linux), `install`, `find` — на Debian 13/glebprod есть (проверено в T12-fix).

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

Юнит: `After=docker.service` / `Requires=docker.service`, `Type=oneshot`, `WorkingDirectory=/home/deploy/apps/ponify`, `Environment=HOME=/home/deploy`, `PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin`, `DOCKER_HOST=unix:///run/user/1003/docker.sock` (проверено на `glebprod`; если uid другой — поправить), `ExecStart=/bin/bash /home/deploy/apps/ponify/src/deploy/ponify-backup.sh`, `Nice=10`. Таймер: `OnCalendar=*-*-* 03:30:00 UTC`, `Persistent=true`, `RandomizedDelaySec=5m`.

**Восстановление (сервер остановлен).** Бэкап на хосте — `0600` у `deploy`; в контейнере uid 0 = `deploy`, поэтому helper запускается **plain `docker run --user 0:0` без `cap_drop: ALL`** (см. §9 про EPERM), копирует файл в volume и обязательно выставляет `chown 10001:10001` + `chmod 600`; основной сервис остаётся под `10001:10001`:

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

Эквивалент без root-helper: временно `chmod 644` бэкап на хосте и скопировать/`chmod 600` из контейнера под `--user 10001:10001` (plain `docker run`, без `cap_drop`), но файл бэкапа на хосте тогда читается локальными пользователями — по умолчанию используется helper с chown.

**Проверка восстановления на тестовом порту `18087`** (не на боевом `18080`; 18087 используется только для restore-test):

```bash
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
# на ноутбуке: ssh -N -L 127.0.0.1:18087:127.0.0.1:18087 glebprod-deploy
curl -fsS http://127.0.0.1:18087/healthz
docker stop ponify-restore
docker run --rm --user 0:0 --entrypoint sh \
  -v ponify-data:/var/lib/ponify ponify-syncd:local -c \
  'rm -f /var/lib/ponify/restore-test.db /var/lib/ponify/restore-test.db-wal /var/lib/ponify/restore-test.db-shm'
```

## Runbook деплоя

Все действия — **после явного согласования окна с Алексеем**. Деплой выполнен 2026-12-30 (O9 resolved): первично 0.2.0, затем обновление до 0.3.0 (`rsync server/ → ~/apps/ponify/src/`, `scp docker-compose.yml`, `docker compose config --quiet && docker compose build && docker compose up -d`; `artifacts/deploy-0.3.0-20261230T142913Z/REPORT.md`). Перед/после каждого изменения снимать контрольные точки (§16). Никаких изменений host-iptables/маршрутов/VPN. O4 закрыт: порт **18080**, 18087 — только restore-test.

```bash
SSH_ROOT="ssh -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 \
  -o ControlMaster=auto -o ControlPath=~/.ssh/cm-%r@%h:%p -o ControlPersist=10m glebprod"
SSH_DEP="ssh -o ConnectTimeout=15 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 \
  -o ControlMaster=auto -o ControlPath=~/.ssh/cm-%r@%h:%p -o ControlPersist=10m glebprod-deploy"
for i in 1 2 3; do $SSH_DEP true && break; sleep 3; done
```

1. **Согласование окна (O9):** T12R3 и T9R3 ACCEPT уже есть; проверить, что `18080` свободен (`ss -Hlnt | grep -E ':180(80|87|88)\b'`).
2. **Контрольные точки до** (§16): маршруты, нормализованный `iptables-save`, `iptables -S`/nat, UFW, статусы сервисов, коды старых сайтов, `docker ps`, порты, DNS A/AAAA.
3. **Проверка deploy/Docker:** `docker version --format '{{.Server.Version}}'` (29.10.2), `docker compose version` (v5.8.1), `id` (uid 1003), `systemctl --user is-active docker`.
4. **Раскладка (§8):** `install -d -m 750 ~/apps/ponify ~/apps/ponify/src`; `install -d -m 700 ~/backups/ponify`; `rsync -a --delete --exclude .git --exclude '*.env' --exclude 'docker-compose.yml' /home/alex/dev/spotik/server/ glebprod-deploy:apps/ponify/src/`; `scp /home/alex/dev/spotik/server/docker-compose.yml glebprod-deploy:apps/ponify/docker-compose.yml`. **Из `~/apps` compose не запускать** (чужой проект `apps`).
5. **Сборка:** `cd ~/apps/ponify && docker compose config --quiet && docker compose build` (образ `ponify-syncd:local`, контекст `./src`); или собрать на ноутбуке и `docker load`.
6. **Запуск и проверка volume:** `docker compose up -d`; `docker compose ps` (healthy); `docker exec ponify-syncd id` → `uid=10001(ponify) gid=10001(ponify)`; `docker exec ponify-syncd ls -ldn /var/lib/ponify /var/lib/ponify/backups` → `10001 10001`; `docker exec ponify-syncd sh -c 'touch /var/lib/ponify/.w && rm -f /var/lib/ponify/.w'`. Если `Permission denied`/владелец не 10001 — **plain `docker run --rm --user 0:0 --entrypoint sh -v ponify-data:/var/lib/ponify ponify-syncd:local -c 'chown -R 10001:10001 ...'`** (§9), затем `docker compose up -d`.
7. **Импорт каталога:** положить `catalog.jsonl`, `chmod 644`, `docker compose run --rm --no-deps -v "$PWD/catalog.jsonl:/import/catalog.jsonl:ro" --entrypoint /opt/ponify/ponify-syncd ponify-syncd import-catalog /import/catalog.jsonl --db /var/lib/ponify/manifest.db`, `rm -f catalog.jsonl` (§10). Ожидается 1745 треков; повторный импорт → `accepted=0, duplicates=1745`.
8. **Токены (§10):** `umask 077`; `docker compose run --rm --no-deps -T ponify-syncd /opt/ponify/ponify-syncd token add linux-laptop --db /var/lib/ponify/manifest.db > token-linux-laptop.txt`; проверить 1 строку/43 символа; `chmod 600`; перенести в secure storage; `rm -f`. Аналогично `android-pixel`; `docker exec ponify-syncd /opt/ponify/ponify-syncd token list --db ...`.
9. **Локальные проверки через loopback-туннель:** `ssh -N -L 127.0.0.1:18080:127.0.0.1:18080 glebprod-deploy` (в фоне), затем `curl -s http://127.0.0.1:18080/healthz` → 200 `{"status":"ok",...}`; `/v1/snapshot?include_deleted=1` без токена → 401; с токеном → 200; проверить `max_seq`/число треков; `POST /v1/ops` тестовой операцией/дублем; временный `revoke-test`: `token add` → 200, `token revoke` → 403, удалить временный токен.
10. **Rate limiter (до публикации 443):** серия запросов без токена → 401, затем 429 + `Retry-After`; валидный токен работает.
11. **DNS:** A = `13.143.234.228`, AAAA пуст (иначе стоп, удалить запись — O5).
12. **Caddy (§11):** бэкап → вставка → `caddy validate` → `systemctl kill -s USR1 caddy` → проверки `curl -sI`/HSTS/`Server`; старые сайты живы.
13. **Проверка `PONIFY_TRUSTED_PROXIES`:** сделать запрос, посмотреть `docker logs ponify-syncd --tail=20 2>&1 | grep http_request`; если `client_ip` не `127.0.0.1` и нужно различать клиентов — задать точный адрес/подсеть (не хардкодить `172.19.0.0/16`), перезапустить `docker compose up -d`, проверить, что `client_ip` стал реальным IP клиента.
14. **Бэкап (§13):** установить user timer из `~/apps/ponify/src/deploy/ponify-backup.{service,timer}`, `systemctl --user enable --now ponify-backup.timer`; разовый запуск `/bin/bash ~/apps/ponify/src/deploy/ponify-backup.sh` дважды → два разных файла `ponify-manifest-YYYYMMDD-HHMMSS.db` в `/home/deploy/backups/ponify/` (0600, каталог 0700); проверить восстановление на `:18087` (§13).
15. **Контрольные точки после (§16)** и артефакты в `artifacts/<timestamp>/` (без токенов); обновить `09-ROADMAP-AND-TASKS.md`/`CHANGELOG.md`.

## Runbook отката

```bash
# 1) остановить/удалить контейнер и проект Ponify (соседний apps не трогать)
cd ~/apps/ponify && docker compose down      # volume ponify-data сохраняется
docker image rm ponify-syncd:local 2>/dev/null || true
# 2) удалить user timer и сам каталог проекта; ~/backups/ponify НЕ трогаем
systemctl --user disable --now ponify-backup.timer 2>/dev/null || true
rm -f ~/.config/systemd/user/ponify-backup.service ~/.config/systemd/user/ponify-backup.timer
systemctl --user daemon-reload
systemctl --user list-timers --all --no-pager
rm -rf ~/apps/ponify                          # бэкапы в ~/backups/ponify остаются
# полное удаление volume — только после архива бэкапов:
# docker volume rm ponify-data
# 3) вернуть Caddyfile из бэкапа (root)
cp -a /etc/caddy/Caddyfile.bak-pre-ponify-<ts> /etc/caddy/Caddyfile
chown root:caddy /etc/caddy/Caddyfile && chmod 0640 /etc/caddy/Caddyfile
caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
systemctl kill -s USR1 caddy                 # fallback: restart в окно низкой нагрузки
# 4) если добавлялся fail2ban jail (опционально)
test -f /etc/fail2ban/jail.d/ponify.conf && rm -f /etc/fail2ban/jail.d/ponify.conf && fail2ban-client reload || true
```

После отката — сравнить контрольные точки (§16). Хостовые iptables/маршруты/VPN не затрагиваются: rootless Docker работает в slirp4netns/собственном netns, port-driver `builtin`; Caddy-блок и контейнер откатываются независимо.

## Контрольные проверки и запреты

**Запрещено:** менять host-iptables/маршруты/VPN; трогать `xray-exit`, `openflux@cups1`, `ssau-*`, `caddy` (кроме добавления site-блока по инструкции), `eda-telemetry`, fail2ban (кроме опционального jail), `~/apps` (соседний проект), сервисы на `moyavds`; публиковать порт не на `127.0.0.1`; запускать контейнер от root; складывать аудио/большие данные на сервер.

**Контрольные точки (read-only baseline, 2026-12-29):**

```bash
$SSH_ROOT 'ip -4 route; ip -6 route; ip -4 rule'
$SSH_ROOT 'iptables-save | sed -E "s/\[[0-9]+:[0-9]+\]//g" | sha256sum; iptables -S; iptables -t nat -S; ufw status | head -20'
$SSH_ROOT 'systemctl is-active caddy fail2ban eda-telemetry xray-exit openflux@cups1 ssau-bbb ssau-lk ssau-panel ssau-rasp ssau-tg'
for u in https://gandon.broodmother.me https://ssau.r4r1ty.fun https://pr.vrtx.net.ru; do
  curl -sS -o /dev/null -w "$u %{http_code}\n" --max-time 10 "$u"
done
$SSH_DEP 'docker ps --format "table {{.Names}}\t{{.Image}}\t{{.Ports}}\t{{.Status}}"; ss -Hlnt | grep -E ":180(80|87|88)\b" || echo "18080/18087/18088 FREE"'
dig +short A player.r4r1ty.fun; dig +short AAAA player.r4r1ty.fun; dig +short @1.1.1.1 AAAA player.r4r1ty.fun
```

Сырой `iptables-save | sha256sum` **не использовать** — меняется от трафика; сравнивать нормализованный хэш без счётчиков (`sed` выше) и `iptables -S`/`iptables -t nat -S`. Ожидания после деплоя: `ip route`/`ip -6 route`/`ip -4 rule` идентичны baseline (правила 5210/5230/5250/5270 не трогать), `ufw`/`iptables` без новых правил, все сервисы `active`, старые сайты отдают те же коды, `18080` слушается только на loopback (18087 — только на время restore-test).

## Мониторинг, логи, инциденты

- Логи приложения: JSON в `stderr` (`slog`) → `docker compose logs -f --tail=100 ponify-syncd` / `docker logs -f ponify-syncd`; ротация `json-file` 10 МБ × 3 (в `daemon.json` и compose). Логи rootless dockerd: `journalctl --user -u docker -n 100 --no-pager`.
- На каждый HTTP-запрос: `msg:"http_request"`, `method`, `path`, `status`, `duration_ms`, `device_id`, `client_ip`, `req_bytes`, `resp_bytes`; без `Authorization`, токенов и тел. Rate limit: `msg:"rate_limited"`. События: `server_started`, `server_stopping`, `server_stopped`, `token_issued`, `token_revoked`, `catalog_imported`, `album_completion_imported`, `backup_created`, `catalog_last_ts_future`.
- Healthcheck: `docker compose ps` → `(healthy)`; `docker inspect --format '{{json .State.Health}}' ponify-syncd`; `wget -qO- http://127.0.0.1:8787/healthz` внутри контейнера; `docker exec ponify-syncd /opt/ponify/ponify-syncd --version` → `0.3.0`.
- `/healthz` без авторизации публично раскрывает `version`, `max_seq` (а в v2 — ещё `protocol`/`features`) — **осознанный риск теста** (O17; позже можно ограничить Caddy-матчером/авторизацией или урезать ответ).

| Инцидент | Что проверить | Действия |
|---|---|---|
| Контейнер не стартует / unhealthy | `docker compose logs --tail=100`, `docker compose ps`, `docker exec ponify-syncd id`, `ls -ldn /var/lib/ponify` | Если `Permission denied`/владелец не 10001 — plain `docker run --user 0:0 ... chown` (§9), затем `up -d`; проверить `read_only`/tmpfs; при ошибке БД — бэкап и restore (§13); при сомнении — откат (§15). |
| 502/504 на `player.r4r1ty.fun` | `systemctl is-active caddy`; `journalctl -u caddy -n 50`; `docker compose ps`; `curl http://127.0.0.1:18080/healthz` с хоста | Caddy жив, но upstream недоступен → поднять контейнер/проверить порт 18080; если сломан Caddyfile — откатить из бэкапа и `USR1`. |
| Массовые 401/403 | `token list`, `last_seen_at` в БД, логи без токенов | Проверить, не отозван ли токен, совпадает ли `device_id`; выдать новый `token add`, старый отозвать. |
| Массовые 429 | Логи `rate_limited` (`scope`, `client_ip`, `device_id`) | Проверить gateway/`PONIFY_TRUSTED_PROXIES`: при Caddy за rootlesskit все делят один bucket, если не настроена точная подсеть; увеличить лимиты только осознанно; не открывать порт наружу. |
| Рост БД/диска | `du -h`, размер `manifest.db`, `backups/` | Манифест должен быть КБ–МБ; рост = аномалия (баги ops) → разобрать op-log, бэкап, очистка только по решению; аудио на сервер не класть. |
| Ошибка сертификата/AAAA | `dig AAAA`, `journalctl -u caddy` | Удалить AAAA у регистратора, TTL 600; откатить Caddyfile при сломанном синтаксисе; `USR1`/fallback `restart` в окно низкой нагрузки. |
| `Server` виден в ответе | `curl -sI https://player.r4r1ty.fun/healthz \| grep -i server` | Убедиться, что в `header` есть `defer`; при необходимости `header_down -Server` в `reverse_proxy`; `caddy validate` → `USR1`. |
| Соседние сервисы деградировали | Контрольные точки §16, `docker ps`, `ss -lntp`, `journalctl` | Немедленно остановить Ponify (`docker compose down`), не трогая соседей; проверить `ip route`/`iptables`/VPN на совпадение с baseline; при необходимости откат (§15). |
| Потеря/порча `manifest.db` | Последний бэкап в `/home/deploy/backups/ponify/`, `docker compose ps` | Остановить сервис, восстановить из бэкапа (§13) с plain `docker run --user 0:0` и `chown 10001:10001`, проверить `ls -ln`, healthcheck, `token list`/снимок; зафиксировать инцидент в `artifacts/`. |
| Бэкап не создаётся | `journalctl --user -u ponify-backup.service -n 50`, `/home/deploy/backups/ponify/`, `docker inspect -f '{{.State.Running}}' ponify-syncd` | Проверить `DOCKER_HOST=unix:///run/user/1003/docker.sock`, запуск контейнера, `flock`/lock-файл, права каталога 0700; запустить `/bin/bash ~/apps/ponify/src/deploy/ponify-backup.sh` вручную. |

## Чек-лист перед деплоем

- [x] T12R3 и T9R3 ACCEPT получены; O9 согласован и **выполнен 2026-12-30** (первично 0.2.0, затем 0.3.0; O5 закрыт — AAAA пуст); O4 закрыт — порт **18080** во всех файлах (`docker-compose.yml`, `Caddyfile.player.snippet`, README); 18087 — только restore-test.
- [ ] Сняты контрольные точки до (маршруты, нормализованный `iptables-save`, `iptables -S`/nat, UFW, статусы сервисов, старые сайты, `docker ps`, порты).
- [ ] Раскладка `~/apps/ponify/docker-compose.yml` + `~/apps/ponify/src/`; `docker compose config --quiet` проходит на Compose v5.8.1; образ `ponify-syncd:local` собран (`golang:1.27.4-alpine` → `alpine:3.22`, бинарник `/opt/ponify/ponify-syncd`, ENTRYPOINT не задан).
- [ ] Volume `ponify-data` с владельцем `10001:10001` (`ls -ldn`); при необходимости plain `docker run --user 0:0 ... chown` (не `compose run`).
- [ ] `import-catalog` выполнен (1745 треков; повтор → duplicates 1745); `catalog.jsonl` удалён с хоста.
- [ ] Токены выданы через `token add` с `-T`, проверены 43 символа/строка; plaintext не остался на хосте/в логах; `token list`/`revoke` работают.
- [ ] Проверены `/healthz` на `127.0.0.1:18080` (и через туннель), 401 без токена, 200 с токеном, revoke → 403, rate limit 429 + `Retry-After`.
- [ ] A = `13.143.234.228`, AAAA пуст; Caddyfile забэкаплен, `caddy validate` ок, применён через `systemctl kill -s USR1 caddy` (не `reload`); `header { ... defer ... }`; `curl -sI` проверяет HSTS и отсутствие `Server`/`Via`/`X-Powered-By`.
- [ ] `https://player.r4r1ty.fun/healthz` 200, HTTP→HTTPS 308, старые сайты живы, сервисы active.
- [ ] Бэкап-timer установлен (`03:30 UTC`), разовый запуск создаёт `ponify-manifest-YYYYMMDD-HHMMSS.db` в `/home/deploy/backups/ponify/` (0600, каталог 0700), ротация `-mtime +13`; восстановление проверено на `:18087`, `restore-test.db*` очищены.
- [ ] `PONIFY_TRUSTED_PROXIES` проверен по фактическому `client_ip` в логе (без хардкода `172.19.0.0/16`).
- [ ] Контрольные точки после совпадают с baseline (маршруты/iptables/VPN/сервисы); артефакты сохранены (без секретов).
