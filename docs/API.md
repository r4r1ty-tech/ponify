# Ponify Server API

Документация серверной части **Ponify** (`ponify-syncd` 0.4.0, протокол v2 + Auth + Ponify Connect + Stats) для **единого кроссплатформенного клиента Ponify** (`r4r1ty-tech/ponify-client`: Linux Desktop + Android), DevOps и разработки сервера.

- Сервер: `ponify-syncd`, Go module `github.com/r4r1ty-tech/ponify/server`, Go 1.27.4.
- Хранилище: SQLite (`modernc.org/sqlite`, pure Go, без cgo), файл по умолчанию `/var/lib/ponify/manifest.db`.
- Публичный endpoint: `https://player.r4r1ty.fun`.
- Протокол: v2 (`"protocol": 2`; `ProtocolFeatures`: `"album_completion"`, `"artwork"`, `"lyrics"`, `"synced_lyrics"`; `GET /healthz` добавляет `"auth"`, `"connect"`, `"stats"`, `"auth_pair"` и при настроенном боте `"auth_telegram"`), обратная совместимость с v1 сохранена.
- Связанные документы: `server/README.md`, `docs/protocol.md`, `docs/protocol-test-vectors.json` (v1, 8 кейсов), `docs/protocol-test-vectors-v2.json` (v2, 11 кейсов), `docs/CLIENTS.md` (единый клиент Ponify).

В примерах используется плейсхолдер `$TOKEN` вместо реального bearer-токена. Реальные токены в документацию, логи и git не попадают.

## 1. Обзор

### 1.1. Что такое `ponify-syncd`

`ponify-syncd` — тонкий сервис синхронизации манифеста медиатеки Ponify. Он один бинарник совмещает HTTP API и CLI-команды (`serve`, `token`, `import-catalog`, `import-album-completion`, `backup`). Сервер — **единственный источник истины по метаданным**: он принимает журнал операций (`ops`) от устройств, детерминированно сворачивает его в материализованный снимок треков и отдаёт операции/снимок клиентам.

**Аудио на сервере не хранится.** Ни загрузок, ни стриминга, ни обложек: только журнал операций и снимок метаданных.

### 1.2. Что хранит сервер

БД SQLite создаётся/открывается с правами `0600` (каталог — `0700`), режим `WAL`, `busy_timeout=5000`, `synchronous=NORMAL`. Схема применяется идемпотентно при старте/открытии.

| Таблица | Назначение | Ключевые поля |
|---|---|---|
| `ops` | Журнал операций (append-only) | `seq INTEGER PRIMARY KEY AUTOINCREMENT`, `op_id TEXT UNIQUE`, `device_id`, `track_id`, `ts`, `payload` (канонический JSON объекта `set`), `received_at`; индекс `ops_track(track_id)` |
| `devices` | Устройства и токены | `device_id TEXT PRIMARY KEY`, `token_sha256 TEXT UNIQUE` (hex sha256, без plaintext), `created_at`, `last_seen_at`, `revoked INTEGER` |
| `meta` | Служебные данные | `schema_version = 1` |

Схема БД при переходе v1→v2 **не менялась**: `payload` — JSON в `ops`, у старых треков `album_completion: null`.

### 1.3. Архитектура запроса

```text
Ponify Android / Ponify для Linux / ponify-fetcher
        │ HTTPS + Bearer (или Tailscale/локальный стенд)
        ▼
Caddy на хосте (player.r4r1ty.fun, TLS, request_body max 2MB, HSTS)
        │ reverse_proxy
        ▼
127.0.0.1:18080  (публикация rootless Docker только на loopback)
        ▼
контейнер ponify-syncd: 0.0.0.0:8787  (внутри контейнера)
        ▼
/var/lib/ponify/manifest.db (named volume ponify-data)
```

- В systemd-варианте `ponify-syncd` слушает `127.0.0.1:8787`; TLS и `X-Forwarded-For` обеспечивает локальный reverse proxy (Caddy/nginx) либо Tailscale.
- В контейнере сервер обязан слушать `0.0.0.0:8787` (иначе rootless port-forward не достучится), но наружу публикуется только `127.0.0.1:18080:8787`.
- Таймауты HTTP-сервера: `ReadHeader 5s`, `Read 15s`, `Write 15s`, `Idle 60s`, `MaxHeaderBytes 64 KiB`. Graceful shutdown по `SIGINT`/`SIGTERM` — до 10 с.
- Все ответы API — `application/json; charset=utf-8` и заголовок `X-Content-Type-Options: nosniff`. Токены и заголовок `Authorization` в логи не пишутся.

### 1.4. Версия и протокол

- Версия сервера: `0.4.0` (`ponify-syncd --version` → `0.4.0`, также в `/healthz`).
- Протокол: v2 (`ProtocolVersion = 2`). Константа `ProtocolFeatures` (`server/internal/protocol/types.go`): `["album_completion","artwork","lyrics","synced_lyrics"]` (поля `"genres"` в `ProtocolFeatures` нет — оно принимается как `omitempty` в модели `Track`). В `GET /healthz` сервер дополнительно дописывает `"auth"`, `"connect"`, `"stats"`, `"auth_pair"` и (если настроены `tgBotToken`, `tgBotUsername`, `tgWebhookSecret`) `"auth_telegram"`.
- v2 добавляет `Track.album_completion`, `import-album-completion`, `Track.artwork_url`, `Track.lyrics`, `Track.synced_lyrics`, опциональное `Track.genres` (`omitempty`), а в `0.4.0` — эндпоинты `/v1/auth/*` (Telegram + QR-пейринг), `/v1/connect/*` (SSE + REST + `ntfy`/UnifiedPush) и `/v1/stats/*` (offline-first статистика).
- Сервер v2 принимает все v1-запросы без изменений; v1-клиенты обязаны игнорировать неизвестные поля в ответах (`ignoreUnknownKeys = true`).

## 2. Быстрый старт локально

### 2.1. Сборка и проверки

```bash
cd server
gofmt -l .
go vet ./...
go build ./...
go test ./...
go test -race ./...
go build -o /tmp/ponify-syncd ./cmd/ponify-syncd
/tmp/ponify-syncd --version   # 0.4.0
```

Зависимости: `modernc.org/sqlite v1.60.1` (pure Go SQLite), `golang.org/x/text v0.37.0` (Unicode NFC для валидации строк/путей) и транзитивные. Сеть при `go test` не нужна.

### 2.2. CLI

```text
ponify-syncd serve [--addr 127.0.0.1:8787] [--db PATH] [--tokens FILE|dev=token,...]
    [--rate-limit-unauth-per-min 60] [--rate-limit-device-per-min 300]
    [--rate-limit-burst N] [--rate-limit-unauth-burst 20] [--rate-limit-device-burst 60]
    [--trusted-proxies 127.0.0.1/32,::1/128|none]
ponify-syncd token add <device_id> [--db PATH]      # 32 случайных байта base64url (43 символа), печатает токен один раз
ponify-syncd token list [--db PATH]
ponify-syncd token revoke <device_id> [--db PATH]
ponify-syncd import-catalog <catalog.jsonl> [--db PATH]
ponify-syncd import-album-completion <album-completion.jsonl> [--db PATH]
ponify-syncd backup <dest.db> [--db PATH]           # VACUUM INTO, атомарная публикация
ponify-syncd --version                              # 0.4.0
ponify-syncd --help | help | -h
```

- Флаги парсятся в формате `--flag value` и `--flag=value` в любом месте команды; `--` завершает список флагов. Неизвестный флаг/лишние позиционные аргументы — ошибка с кодом выхода `1`.
- `stdout` команд: `token add` — только токен + `\n`; `token list` — отформатированный JSON-массив; `import-*` — JSON-сводка; `--version` — `0.4.0`. JSON-логи (`slog`) идут в `stderr`, поэтому при перенаправлении токена используйте `2>/dev/null` или отдельный файл лога.
- `token add` печатает **новый случайный токен один раз**; в БД сохраняется только `sha256(token)`.
- `--db` по умолчанию: `$PONIFY_DB`, иначе `/var/lib/ponify/manifest.db`.

### 2.3. Переменные окружения и флаги `serve`

| Env | Флаг CLI | Дефолт | Назначение |
|---|---|---|---|
| `PONIFY_DB` | `--db PATH` | `/var/lib/ponify/manifest.db` | Путь к SQLite БД |
| `PONIFY_ADDR` | `--addr HOST:PORT` | `127.0.0.1:8787` | Адрес прослушивания (`0.0.0.0:8787` в контейнере) |
| `PONIFY_TOKENS` | `--tokens FILE\|dev=token,...` | — | Bootstrap-токены: файл (строки `device_id=token`, `chmod 600`, можно `@file`) или строка через запятую |
| `PONIFY_RATE_LIMIT_UNAUTH_PER_MIN` | `--rate-limit-unauth-per-min` | `60` | Лимит неавторизованных запросов на IP, req/min; `0` — отключить лимитер |
| `PONIFY_RATE_LIMIT_DEVICE_PER_MIN` | `--rate-limit-device-per-min` | `300` | Лимит авторизованных запросов на `device_id`, req/min; `0` — отключить лимитер |
| `PONIFY_RATE_LIMIT_BURST` | `--rate-limit-burst` | — | Задаёт burst для обоих потоков; отдельные `*-burst` переопределяют его |
| `PONIFY_RATE_LIMIT_UNAUTH_BURST` | `--rate-limit-unauth-burst` | `20` | Burst неавторизованного IP-лимитера |
| `PONIFY_RATE_LIMIT_DEVICE_BURST` | `--rate-limit-device-burst` | `60` | Burst авторизованного лимитера устройства |
| `PONIFY_TRUSTED_PROXIES` | `--trusted-proxies` (алиас `--trust-proxy`) | `127.0.0.1/32,::1/128` | Список IP/CIDR доверенных reverse proxy; `none` — не доверять `X-Forwarded-For` никому |

Правила: отрицательные `per-min`/`burst` — ошибка запуска; `0` в `*-per-min` отключает соответствующий лимитер; `burst=0` трактуется как `1`. Файл БД создаётся/открывается с `0600`, каталог — `0700`. `backup` пишет через временный файл, `fsync` и атомарную публикацию `os.Link` (не перезаписывает существующий файл) с `0600`. `last_seen_at` устройства обновляется не чаще раза в минуту (в том числе на `GET`).

Bootstrap-токены (`--tokens`/`PONIFY_TOKENS`): строки `device_id=token` (пустые строки и `#`-комментарии пропускаются), `token` не короче 16 символов. Сервер хеширует их и добавляет **только новые** устройства; существующие записи (включая отозванные) не изменяются. В логах — `token_bootstrapped` / `token_bootstrap_skipped` (без значений токенов).

### 2.4. Полный локальный пример

```bash
cd server
DB=/tmp/ponify-manifest.db
rm -f "$DB" "$DB-wal" "$DB-shm"
go build -o /tmp/ponify-syncd ./cmd/ponify-syncd

# 1. Каталог (v1 JSONL, идемпотентно)
/tmp/ponify-syncd import-catalog ../catalog.jsonl --db "$DB" | jq .

# 2. v2: album_completion (add/update, идемпотентно)
/tmp/ponify-syncd import-album-completion ../album-completion.jsonl --db "$DB" | jq .

# 3. Токен устройства — печатается один раз в stdout
TOKEN="$(/tmp/ponify-syncd token add linux-laptop --db "$DB" 2>/tmp/ponify-token.log)"
printf '%s\n' "$TOKEN"    # сохранить в secure storage клиента, не логировать

# 4. Сервер
/tmp/ponify-syncd serve --addr 127.0.0.1:8787 --db "$DB"

# 5. Проверка (в другом терминале)
BASE=http://127.0.0.1:8787
curl -s "$BASE/healthz"
# {"features":["album_completion","artwork","lyrics","synced_lyrics","auth","connect","stats","auth_pair"],"max_seq":2161,"protocol":2,"status":"ok","version":"0.4.0"}
# (при настроенном Telegram-боте перед "auth_pair" добавляется "auth_telegram")
curl -s "$BASE/v1/time"
# {"time":"2026-12-30T00:01:26.548Z","unix_ms":1798588886548}
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/v1/snapshot?include_deleted=1" \
  | jq '{seq, tracks: (.tracks|length)}'
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/v1/ops?since=0&limit=5" | jq .
```

Фактический результат импорта каталога (`catalog.jsonl`, 1745 строк):

```json
{
  "accepted": 1745,
  "coverage": {
    "lines": 1745,
    "tracks": 1745,
    "unique_isrc": 1745,
    "alias_entries": 168,
    "tracks_with_aliases": 151,
    "top_rank": 99,
    "contexts": {
      "liked": 1743,
      "top2026": 99
    },
    "missing_spotify_track_id": 0
  },
  "duplicates": 0,
  "max_seq": 1745
}
```

Фактический результат `import-album-completion` (`album-completion.jsonl`, 416 записей):

```json
{
  "accepted": 416,
  "adds": 124,
  "coverage": {
    "lines": 416,
    "records": 416,
    "adds": 124,
    "updates": 292
  },
  "duplicates": 0,
  "max_seq": 2161,
  "records": 416,
  "updates": 292
}
```

Пример `token list`:

```json
[
  {
    "device_id": "doc-test",
    "created_at": "2026-12-30T00:01:25.999Z",
    "last_seen_at": null,
    "revoked": false
  }
]
```

## 3. Авторизация и токены

### 3.1. Bearer-заголовок

Все `/v1/*`, кроме `GET /v1/time`, требуют `Authorization: Bearer <token>`. `GET /healthz` — вне `/v1` и тоже без авторизации.

- Схема `Bearer` регистронезависима; токен не должен содержать пробелы/табы; пустой токен запрещён.
- На сервере хранится только `sha256(token)` в hex. Поиск устройства по уникальному `token_sha256`, сравнение хеша — constant-time (`subtle.ConstantTimeCompare`).
- `device_id` операции **всегда берётся из токена**. Поле `device_id` в теле операции опционально; если указано — должно совпадать с токеном, иначе `403 device_mismatch`.
- Если `device_id` в теле не указан, сервер сам подставит `device_id` из токена в `ops.device_id`.

| Ситуация | HTTP | Код | Пример ответа |
|---|---|---|---|
| Нет заголовка `Authorization` | 401 | `unauthorized` | `{"error":{"code":"unauthorized","message":"missing Authorization header"}}` |
| Не `Bearer`, пустой токен, пробелы в токене | 401 | `unauthorized` | `{"error":{"code":"unauthorized","message":"invalid Authorization header"}}` |
| Токен неизвестен/битый | 401 | `unauthorized` | `{"error":{"code":"unauthorized","message":"invalid token"}}` |
| Токен найден, устройство отозвано (`revoked=1`) | 403 | `token_revoked` | `{"error":{"code":"token_revoked","message":"device token revoked"}}` |
| `device_id` в теле не совпал с токеном | 403 | `device_mismatch` | `{"error":{"code":"device_mismatch","message":"device_id does not match token"}}` |

При успешной авторизации `last_seen_at` устройства обновляется не чаще раза в минуту (в том числе для `GET /v1/ops`, `/v1/snapshot`, `/v1/tracks`). Метка троттлинга ставится только после успешной записи в БД: при ошибке записи следующий запрос повторит попытку (в лог — `device_touch_error`). Отозванный токен и неверный токен `last_seen_at` не обновляют.

### 3.2. Выдача, ротация, отзыв

- `token add <device_id>` генерирует 32 случайных байта (`crypto/rand`) и кодирует их `base64.RawURLEncoding` — **43 символа base64url без padding**. `device_id` валидируется регуляркой `^[A-Za-z0-9_.-]{1,64}$`.
- Токен печатается один раз в `stdout`; в `stderr` пишется JSON-событие `token_issued` (только `device_id`). В БД — только sha256.
- Повторный `token add <device_id>` для существующего устройства — **ротация**: хеш токена заменяется, `revoked` сбрасывается в `0` (устройство снова активно), старый токен сразу перестаёт работать (`401 unauthorized`). `created_at` существующей записи не меняется.
- `token revoke <device_id>` выставляет `revoked=1`; если устройства нет — ошибка `device "..." not found` (код выхода 1). После отзыва запросы с токеном получают `403 token_revoked`, пока токен не отозван обратно ротацией (`token add`) или не выдано другое устройство.
- `token list` возвращает массив `{device_id, created_at, last_seen_at, revoked}` (хеш не выводится), отсортированный по `device_id`; пустой список — `[]`.
- Отзыв необратим только в рамках bootstrap-токенов: `PONIFY_TOKENS` при старте добавляет только новые устройства и не трогает существующие/отозванные. Чтобы вернуть доступ, используйте `token add`.

### 3.3. Где хранить токен на клиентах

| Платформа | Хранилище | Правила |
|---|---|---|
| Ponify Android | `EncryptedSharedPreferences` + `MasterKey` (AES256_GCM) из `security-crypto`, файл внутренних prefs (`spotik_credentials`, внутреннее имя) | Если Keystore недоступен (`isFallback=true`), токен **не сохраняется** в plain-prefs: живёт только в памяти процесса на текущую сессию, `saveToken` возвращает `saved=false, reason=keystore_fallback`; UI показывает предупреждение. Токен/заголовок `Authorization` не логируются (в debug-логгере заголовок редактируется). |
| Ponify (Linux, GUI) | Secret Service / keyring: `service=fun.r4r1ty.ponify`, `username=<device_id>` | При недоступном Secret Service — ошибка с подсказкой и fallback на token-file `0600` или память. Токен никогда не пишется в конфиг, SQLite, логи. |
| Ponify (Linux, headless CLI) | token-file `~/.config/ponify/token` (или `token_file`/`--token-file`), права строго `0600` | `TokenStore.readTokenFile` требует ровно `rw-------` у владельца; файл создаётся атомарно с `0600`, вновь создаваемые родительские каталоги — `0700`. Токен не передаётся аргументом CLI, не хранится в `config.json`. В логах — только fingerprint `len=N sha256=<8 hex>`. |

```bash
# Пример подготовки token-file (без вывода секрета в историю команд)
install -d -m 700 ~/.config/ponify
umask 077
read -r -s TOKEN && printf '%s\n' "$TOKEN" > ~/.config/ponify/token
unset TOKEN
chmod 600 ~/.config/ponify/token
# для systemd/скрипта токен не логируйте; server-side — только sha256
```

Рекомендации: не печатать токены в отчёты/логи/чаты; на сервере предпочитать `token add` вместо хранения plaintext bootstrap-файла; при компрометации — `token revoke` и/или `token add` с новым устройством; в манифесте (`source`/`alt_sources`) секретные ключи запрещены (см. §5).

## 4. Rate limiting

Встроенный in-memory token bucket (без внешних зависимостей), два независимых лимитера. Проверяется до обработки эндпоинта; на 429 возвращается JSON-ошибка и заголовки.

### 4.1. Лимитеры и ключи

| Поток | Ключ bucket | Дефолт | Что учитывается |
|---|---|---|---|
| Неавторизованный (IP) | IP клиента (с учётом trusted proxies, см. §4.4) | **60 req/min, burst 20** | `GET /healthz`, `GET /v1/time`, отсутствующий/неверный/отозванный токен и ошибки lookup, неподдерживаемый метод (405) и неизвестный путь (404) |
| Авторизованный (device) | `device_id` из токена | **300 req/min, burst 60** | Успешно авторизованные `POST /v1/ops`, `GET /v1/ops`, `GET /v1/snapshot`, `GET /v1/tracks` |

Детали:

- Пополнение непрерывно со скоростью `per_min / 60` токенов/с, максимум `burst`.
- Успешный запрос к `/v1/ops`, `/v1/snapshot`, `/v1/tracks` потребляет **только** device-bucket; IP-bucket на него не расходуется.
- Успешный `GET /healthz`/`GET /v1/time` потребляет IP-bucket.
- Запрос без токена / с неверным / с отозванным токеном потребляет IP-bucket; после успешной авторизации (включая последующий `device_mismatch`) расходуется device-bucket.
- `429` имеет приоритет над `401`/`403`/`405`: при исчерпании IP-bucket на запросе с неверным токеном вернётся `429 rate_limited`, а не `401/403`.
- Валидный токен на устройстве с исчерпанным device-bucket получает `429` уже после успешной аутентификации.

### 4.2. Ответ 429

```http
HTTP/1.1 429 Too Many Requests
Content-Type: application/json; charset=utf-8
Retry-After: 60
X-Ratelimit-Limit: 300
X-Ratelimit-Remaining: 0
X-Content-Type-Options: nosniff
```

```json
{"error":{"code":"rate_limited","message":"too many requests, retry later"}}
```

- `Retry-After` — целые секунды до следующего токена, минимум `1` (`ceil(deficit / rate)`).
- `X-RateLimit-Limit` — лимит `req/min` соответствующего лимитера. Go канонизирует имя заголовка на проводе как `X-Ratelimit-Limit`.
- `X-RateLimit-Remaining: 0`.
- На успешных ответах заголовки `X-RateLimit-*` не выставляются.
- В лог пишется событие `rate_limited`: `{"msg":"rate_limited","scope":"ip|device","client_ip":"...","device_id":"...","retry_after_s":N}` (без токенов); запрос также попадает в `http_request` со статусом `429`.

### 4.3. Что относится к какому лимитеру

- `/healthz`, `/v1/time`, 404 на любой неизвестный путь, 405 на неверный метод, `401 unauthorized`, `403 token_revoked` (после lookup и до 403 проверяется IP-лимитер), `403 device_mismatch` (после успешной авторизации; успешная авторизация уже потребила device-bucket) — IP-bucket на ошибках auth/маршрутизации; успешно авторизованный POST с `device_mismatch` consumes device-bucket.
- Успешно авторизованные `POST /v1/ops`, `GET /v1/ops`, `GET /v1/snapshot`, `GET /v1/tracks` — device-bucket (проверяется сразу после auth, до валидации query/тела; `400 invalid_query`/`invalid_json` уже потребили токен устройства).

### 4.4. Доверенные прокси и `X-Forwarded-For`

- `X-Forwarded-For` учитывается **только** если непосредственный peer (`RemoteAddr`) входит в `trusted-proxies`; иначе заголовок полностью игнорируется и используется `RemoteAddr` (спуфинг XFF с недоверенного адреса не работает).
- При доверенном peer цепочка `X-Forwarded-For` (включая несколько заголовков) разбирается **справа налево**: доверенные прокси пропускаются, первый валидный недоверенный IP становится `client_ip`. Спуфинг слева (`1.2.3.4, real_client`) не создаёт новый bucket. Невалидные элементы и порты/скобки/zone-id очищаются/пропускаются; если недоверенных hop'ов нет — fallback на `RemoteAddr`.
- По умолчанию доверяется loopback: `127.0.0.1/32,::1/128` (локальный Caddy/nginx). `none` — не доверять никому (пустой список). IPv4-mapped CIDR (`::ffff:10.0.0.0/104`) нормализуются к IPv4 (`10.0.0.0/8`).
- **Важно для контейнера:** Caddy на хосте ходит на `127.0.0.1:18080`, но внутри rootless Docker контейнер видит соединение от gateway (rootlesskit/slirp), а не `127.0.0.1`. При дефолтном `PONIFY_TRUSTED_PROXIES=127.0.0.1/32,::1/128` XFF не используется, и все неавторизованные клиенты делят один IP-bucket по gateway-IP. Проверяйте фактический `client_ip` в JSON-логе `http_request`; при необходимости добавьте **точный** адрес/узкую подсеть gateway в `PONIFY_TRUSTED_PROXIES` (или в `environment` compose) после проверки. Не хардкодить `172.19.0.0/16` без проверки.
- Никогда не включайте в `trusted-proxies` клиентские/публичные сети: иначе клиент сможет подставить себе любой IP. При доверии loopback любой локальный процесс на сервере может подставить `X-Forwarded-For` — поэтому сервер слушает только loopback/закрытый порт.
- Если reverse proxy не передаёт `X-Forwarded-For`, все клиенты схлопываются в один bucket `127.0.0.1` (общий лимит 60 req/min на всех).

### 4.5. Настройка

Флаги и env — в таблице §2.3. `0` в `PONIFY_RATE_LIMIT_UNAUTH_PER_MIN` / `PONIFY_RATE_LIMIT_DEVICE_PER_MIN` (или соответствующих флагах) полностью отключает лимитер. Отрицательные значения отклоняются при запуске. `burst=0` → `1`.

### 4.6. Память и eviction

- Не более **10 000** bucket'ов на каждый лимитер.
- Ленивая чистка раз в минуту (при обращении): удаляются bucket'ы, неактивные более 10 минут (`idleTTL`).
- При достижении жёсткого лимита вытесняются самые старые по `touched` (LRU; при равенстве — по ключу), ~10% записей за вызов, минимум 1. Память ограничена (укладывается в `MemoryMax=128M` / лимит контейнера 160M).

### 4.7. Как вести себя клиентам

- Обрабатывать `429` **раньше** `401`/`403` (на неавторизованном bucket `429` может прийти даже с неверным токеном).
- Уважать `Retry-After`: ждать не меньше указанных секунд + небольшой jitter, не ретраить бесконечно (Android: `maxRateLimitAttempts=3` + WorkManager retry; Linux: `maxAttempts=4` и отдельный `sleep(retryAfter*1000+50+jitter)`).
- Не дёргать `/healthz` и `/v1/time` в цикле: это общий неавторизованный bucket (Android кэширует `/healthz` по URL на 5 минут; повторный `/v1/time` нужен один раз на цикл синка).
- Показывать в UI статус `rate_limited`/`RATE_LIMITED`, сохранять outbox и повторять позже.
- Снижать частоту запросов при росте 429; не обходить лимит перебором URL/IP.

## 5. Лимиты и валидация

### 5.1. Лимиты транспорта и батча

| Что | Лимит | Ответ при превышении |
|---|---|---|
| Тело `POST /v1/ops` | **1 MiB** (`1 048 576` байт) | `413 payload_too_large` |
| Oversize drain | до `4 * 1 MiB` с read deadline 1 с; если тело не удалось догрузить/слишком большое — `Connection: close`; chunked тело тоже ограничено | `413 payload_too_large` доставляется без RST |
| Операций в батче | **1..500** (`MaxBatchOps = 500`) | пусто/нет `ops` → `400 empty_batch`; >500 → `400 too_many_ops` |
| `GET /v1/ops` `since` | целое ≥ 0 (дефолт 0) | `400 invalid_query` |
| `GET /v1/ops` `limit` | 1..500 (дефолт 500) | `400 invalid_query` |
| `include_deleted` | `0`/`1`/`false`/`true` (дефолт `0`) | `400 invalid_query` |
| Будущее `ts`/`deleted_at` в HTTP `POST /v1/ops` | не более **5 минут** (`MaxFutureSkew = 5m`) вперёд от серверного UTC | `400 invalid_op` |
| Таймауты HTTP | ReadHeader 5s, Read/Write 15s, Idle 60s, MaxHeaderBytes 64 KiB | обрыв соединения/таймаут |

Особенности 413: при известном `Content-Length > MaxBodyBytes` сервер делает ограниченный drain (если `Content-Length ≤ 4 MiB`; иначе сразу `Connection: close`), затем отдаёт `413`. Для chunked-тела `http.MaxBytesReader` обрывает чтение на 1 MiB, сервер догружает остаток до 3 MiB (итого до 4 MiB) за ограниченное время и отвечает `413`; если не успел — ставит `Connection: close`. Клиент должен уменьшить батч и повторить; одиночная операция >1 MiB не отправится вовсе (клиенты помечают её failed/quarantine).

### 5.2. Регулярки и форматы идентификаторов

| Поле | Правило |
|---|---|
| `op_id` | `^[A-Za-z0-9_.:-]{1,128}$`; глобально уникален (идемпотентность) |
| `track_id` | `^trk_[A-Za-z0-9_-]{1,64}$` |
| `device_id` | `^[A-Za-z0-9_.-]{1,64}$` |
| `ts`, `deleted_at` | строго 24 символа: `YYYY-MM-DDTHH:MM:SS.mmmZ` (UTC, миллисекунды), `ValidTS` = regex + `time.Parse` |
| `isrc` | строка ровно 12 заглавных `[A-Z0-9]{12}` (в `add`/`update` не nullable; в импортах нормализуется `TrimSpace` + upper) |
| `sha256` | 64 lowercase hex `^[0-9a-f]{64}$` |
| `album_completion.expected_track_ids` | валидные `track_id` по `ValidTrackID` |
| `artwork_url` | `null` (очистка) или абсолютный URL `http`/`https` ≤2048 байт: непустой host, без userinfo, без управляющих символов/пробелов; сохраняется как есть |
| `lyrics` | `null` (очистка) или UTF-8 строка ≤65536 байт; без NUL и управляющих символов, кроме `\n`, `\r`, `\t`; `""` допустима; сохраняется как есть |
| `synced_lyrics` | `null` (очистка) или UTF-8 строка LRC ≤65536 байт; без NUL и управляющих символов, кроме `\n`, `\r`, `\t`; `""` допустима; строгий LRC-синтаксис не требуется; сохраняется как есть |

`track_id` для недостающих треков альбомов (импорт v2) без ISRC: `^trk_[0-9A-HJKMNP-TV-Z]{26}$` — 26 заглавных символов Crockford base32 (ULID-подобный, исключены `I`, `L`, `O`, `U`).

### 5.3. Строки, массивы, объекты

- Все строки проверяются на валидный UTF-8 и отсутствие NUL (`\u0000`); длина в байтах UTF-8 (Go `len`).
- `title`: непустая строка ≤1000 байт; обязательна и непуста в `add`.
- `artists`: массив строк (не `null`, может быть `[]`), максимум 50 элементов, каждый непустой ≤500 байт; порядок сохраняется.
- `album`, `album_artist`, `label`: строка ≤1000 байт, **пустая строка допустима**; порядок не проверяется. (В JSON `null` при десериализации в Go-строку превращается в `""` — не используйте `null` для этих полей, опускайте поле.)
- `release_date`: строка ≤32 байт, пустая допустима.
- `duration_ms`: целое `0..86 400 000`; `track_no`, `disc_no`: `0..10 000`; `size_bytes`: `0..1 125 899 906 842 624` (`1<<50`).
- `top_rank`: `null` (очистка по LWW) или целое `1..1 000 000`.
- `ids`: JSON-объект (не `null`), ≤32 ключей; ключ непустой ≤64 байт; значение — строка ≤512 байт или `null` (ключи не валидируются по списку — разрешены `spotify_track_id`, `spotify_uri`, `deezer_id`, `musicbrainz_recording_id` и др.).
- `contexts`: массив строк (не `null`, может быть `[]`), ≤32 элементов, каждый непустой ≤64 байт; при сохранении сортируется и дедуплицируется.
- `added_at`: непустая строка ≤64 байт, валидный RFC3339 (`time.Parse(time.RFC3339)`).
- `aliases`: массив ≤100 записей (см. §6.2).
- `alt_sources`: массив ≤64 рецептов, суммарный размер канонического JSON каждого элемента ≤65 536 байт (дубликаты тоже учитываются до дедупликации); см. §6.3.
- `source`: объект-рецепт, канонический JSON ≤65 536 байт; вложенность ≤8 уровней.
- `album_completion`: объект из ровно 5 ключей или `null`; поля — §7.
- `artwork_url`: `null` или абсолютный URL со схемой `http`/`https`, ≤2048 байт, без userinfo (логин/пароль), непустой host, без управляющих символов/пробелов по краям и внутри; канонизация — как есть (§7.2).
- `lyrics`: `null` или строка UTF-8 ≤65536 байт (64 KiB), без NUL и управляющих символов кроме `\n`, `\r`, `\t`; пустая строка допустима и хранится как `""` (отличается от `null`); канонизация — как есть без trim (§7.2).
- `synced_lyrics`: `null` или строка UTF-8 ≤65536 байт (64 KiB) с LRC-метками (свободный текст тоже допустим), без NUL и управляющих символов кроме `\n`, `\r`, `\t`; пустая строка допустима и хранится как `""`; канонизация — как есть без trim (§7.2).

Значения `null` в `add`/`update` допустимы для `top_rank`, полей `alias`, `album_completion`, `artwork_url`, `lyrics` и `synced_lyrics` (очистка по LWW). Для остальных полей `null` обычно приводит к `400 invalid_op` (кроме строковых `album`/`album_artist`/`label`/`release_date`, которые Go-декодер превращает в `""`). **`album_artist: null`** как допустимое каноническое значение есть только внутри `album_completion` (§7.1); верхнеуровневое поле `Track.album_artist` — строка, `null` в `add`/`update` для него не используйте (в снимке `null` означает «не задано», например у каталожных треков).

### 5.4. `path`

Валидация `ValidPath`:

- непустая строка ≤1024 байт, валидный UTF-8, без NUL;
- **Unicode NFC** (`norm.NFC.IsNormalString`), иначе `400 invalid_op`;
- относительный POSIX-путь: без ведущего `/`, без хвостового `/`, без `\`;
- без управляющих символов `< 0x20` и `DEL` (`0x7f`);
- сегменты (через `/`) не пустые, не `.` и не `..`; каждый сегмент ≤255 байт.

Пример ошибки: `{"error":{"code":"invalid_op","message":"ops[0]: path: path: traversal or empty segment"}}`.

### 5.5. Рецепты источников и запрещённые секреты

`source` и каждый элемент `alt_sources` — JSON-объект с обязательным непустым строковым `type` (≤64 байт). Остальные поля свободные (allowlist проверяет инструментарий/клиент, сервер валидирует только `type`, размер, вложенность и секреты).

**Запрещены ключи (рекурсивно, без учёта регистра, на любой глубине, подстрока):** `cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl`. Наличие → `400 invalid_op` (`source recipe must not contain secret field "..."`); в сообщении сохраняется **исходный регистр** запрещённого ключа (ключ `Cookie` → `source recipe must not contain secret field "Cookie"`). Глубина >8 → `source recipe nested too deep`. Канонический JSON рецепта >65 536 байт → `recipe too large`.

### 5.6. Строгий разбор и атомарность

- `DecodeStrict`: `DisallowUnknownFields` + запрет trailing data (второй JSON-объект/мусор после значения). Применяется к телу `POST /v1/ops` верхнего уровня, к каждой операции, к `set`, алиасам, объекту `album_completion` и строкам импорта.
- Верхний уровень `POST /v1/ops` — только ключ `ops` (массив). Лишние/неизвестные поля верхнего уровня, битый JSON, trailing data → `400 invalid_json`; ошибка чтения тела → `400 bad_request`.
- Неизвестные поля внутри операции/`set`/алиаса/`album_completion`, невалидные значения → `400 invalid_op` с префиксом `ops[i]: ...`.
- Весь батч валидируется до записи: при любой ошибке не записывается ни одна операция. Запись батча атомарна (одна SQLite-транзакция).
- Дубли `op_id` (в т.ч. внутри одного батча) попадают в `duplicates`, существующая операция не перезаписывается.

## 6. Модель данных

### 6.1. Track (канонический снимок)

Каждый трек в снимке содержит **все поля**: незаданные скаляры — `null`, пустые списки — `[]`, `ids` — `{}`. Порядок полей в JSON — как в Go-структуре `Track` (см. пример).

| Поле | Тип | Nullable | Примечание / ограничения |
|---|---|---|---|
| `id` | string | нет | `trk_<ISRC>` или `trk_<ULID>`; `^trk_[A-Za-z0-9_-]{1,64}$` |
| `isrc` | string | да (в снимке) | 12 uppercase alnum; в `add`/`update` — непустая строка, не `null` |
| `title` | string | да (в снимке) | в `add` обязателен непустой ≤1000 байт |
| `artists` | string[] | нет (всегда массив) | ≤50 элементов, строки ≤500 байт, непустые; порядок сохраняется |
| `album` | string | да | ≤1000 байт, пустая строка допустима |
| `album_artist` | string | да | ≤1000 байт, пустая строка допустима; у каталога `null`, у v2-импорта заполняется каноническим артистом альбома |
| `release_date` | string | да | ≤32 байт, свободная строка |
| `duration_ms` | int | да | 0..86 400 000 |
| `track_no` | int | да | 0..10 000 |
| `disc_no` | int | да | 0..10 000 |
| `label` | string | да | ≤1000 байт |
| `path` | string | да | POSIX-относительный путь от корня библиотеки, NFC, ≤1024 байт (§5.4) |
| `format` | string | да | непустая строка ≤32 байт (например `flac`, `opus`, `mp3`) |
| `size_bytes` | int | да | 0..`1<<50` |
| `sha256` | string | да | 64 lowercase hex |
| `source` | object | да | рецепт скачивания, обязательное `type`; `null` если не задан; секретные ключи запрещены |
| `alt_sources` | object[] | нет (всегда массив) | альтернативные рецепты, ≤64, суммарно ≤65 536 байт; дедуп/сортировка по каноническому JSON |
| `ids` | object | нет (всегда объект) | `string -> string\|null`; ≤32 ключей; значения ≤512 байт |
| `contexts` | string[] | нет | например `["liked","top2026"]`; сортируется/дедуплицируется; ≤32 |
| `top_rank` | int | да | 1..1 000 000; `null` — очистка по LWW |
| `added_at` | string | да | RFC3339 (в каталоге без миллисекунд) |
| `aliases` | alias[] | нет | см. §6.2; слияние по `spotify_uri`; ≤100 в операции |
| `album_completion` | object | да | протокол v2 (§7); **всегда присутствует в снимке** (`null`, если не задано) |
| `artwork_url` | string | да | URL обложки `http`/`https` ≤2048 байт без userinfo (§7.2); **всегда присутствует в снимке** (`null`, если не задано/очищено) |
| `lyrics` | string | да | текст песни UTF-8 ≤65536 байт, управляющие символы только `\n`/`\r`/`\t` (§7.2); **всегда присутствует в снимке** (`null`, если не задано/очищено) |
| `synced_lyrics` | string | да | синхронизированный текст LRC (временные метки строк) UTF-8 ≤65536 байт, управляющие символы только `\n`/`\r`/`\t` (§7.2); **всегда присутствует в снимке** (`null`, если не задано/очищено) |
| `genres` | string[] | да (`omitempty`) | опциональный массив жанров (`json:"genres,omitempty"` — при пустом значении/`nil` опускается из JSON снимка; пустой `[]` отдельно от `null` не сохраняется). Валидация: `maxItems = 16`, `maxLen = 64` байт UTF-8, непустые строки без NUL; при сохранении сортируется и дедуплицируется без `TrimSpace`/NFC. В `ProtocolFeatures` отдельного флага `"genres"` нет |
| `deleted` | bool | нет | tombstone |
| `deleted_at` | string | да | HLC-время удаления (24 символа) |
| `updated_at` | string | нет (может быть `""` до ops) | `ts` операции с максимальным `(ts, device_id, op_id)` по треку |
| `updated_by` | string | нет (может быть `""` до ops) | `device_id` той же операции |

Пример полного объекта трека из живого `/v1/snapshot?include_deleted=1` (после `add` + `update album_completion`):

```json
{
  "id": "trk_DOC000000001",
  "isrc": "DOC000000001",
  "title": "Doc Track",
  "artists": ["Artist"],
  "album": "Album",
  "album_artist": null,
  "release_date": null,
  "duration_ms": 180000,
  "track_no": null,
  "disc_no": null,
  "label": null,
  "path": "Artist/Album/01 - Doc Track.flac",
  "format": "flac",
  "size_bytes": 12345678,
  "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "source": null,
  "alt_sources": [],
  "ids": {},
  "contexts": [],
  "top_rank": null,
  "added_at": null,
  "aliases": [],
  "album_completion": {
    "album": "Album",
    "album_artist": "Artist",
    "complete": true,
    "expected_total": 1,
    "expected_track_ids": ["trk_DOC000000001"]
  },
  "artwork_url": "https://cdn-images.dzcdn.net/images/cover/9db8108d0e7477ed2861d79c24736076/500x500-000000-80-0-0.jpg",
  "lyrics": "line 1\nline 2",
  "synced_lyrics": "[00:01.00] line 1\n[00:02.00] line 2",
  "deleted": false,
  "deleted_at": null,
  "updated_at": "2026-12-30T00:01:26.000Z",
  "updated_by": "doc-test"
}
```

Трек без `album_completion` в v2-снимке: `"album_completion": null`, `"artwork_url": null`, `"lyrics": null`, `"synced_lyrics": null`. Трек, созданный v1-запросом: все поля на месте, эти поля `null`.

### 6.2. Alias

Канонический alias всегда содержит все 8 ключей:

```json
{
  "spotify_uri": "spotify:track:...",
  "spotify_track_id": "...",
  "title": "...",
  "artists": ["..."],
  "album": "...",
  "duration_ms": 180000,
  "contexts": ["liked", "top2026"],
  "top_rank": null
}
```

- `spotify_uri` обязателен: непустая строка ≤256 байт с префиксом `spotify:`.
- `spotify_track_id`, `title`, `album` — `null` или строка ≤1000 байт (пустая строка допустима); `duration_ms` — `null` или 0..86 400 000; `top_rank` — `null` или 1..1 000 000.
- `artists` — массив (≤50, строки непустые ≤500 байт), по умолчанию `[]`; `contexts` — массив (≤32, строки ≤64 байт), сортируется/дедуплицируется, по умолчанию `[]`.
- Неизвестные ключи в alias запрещены.
- **Слияние дублей `spotify_uri` внутри одной операции** (в порядке массива): более поздние не-null скалярные поля (`spotify_track_id`, `title`, `album`, `duration_ms`, `top_rank`) и **непустой** `artists` перезаписывают ранние; пустая строка — обычное значение (перезаписывает), пустой `artists: []` — не перезаписывает; `contexts` объединяются (union) и сортируются. После слияния массив сортируется по `spotify_uri` (лексикографически, байты UTF-8), дублей нет.

### 6.3. SourceRecipe

`source` и элементы `alt_sources` — рецепты скачивания; сервер их **не исполняет**, только хранит и раздаёт. Типы и поля (исполнители — Linux `ponify-fetcher` и Android-загрузчик):

| `type` | Поля рецепта | Кто исполняет |
|---|---|---|
| `torrent` | `infohash`, `magnet`, `url` (magnet/`.torrent`), `files[]`, `quality` | Linux: `ponify-fetcher` → qBittorrent Web API v2; Android: встроенный torrent-исполнитель (libtorrent4j) |
| `youtube` | `video_id` или `url` (`http(s)://`/`ytsearch…`) или `query`, `quality` только lossy (`opus_128`, `mp3_320`, …) | Linux: `ponify-fetcher` (yt-dlp); Android: встроенный youtube-исполнитель |
| `soulseek` | `query`, опционально `peer`, `remote_path`, `quality` | Linux: `ponify-fetcher` (slskd/ручной); Android: `needs_manual` |
| `http` | `url` | Linux: `ponify-fetcher` (net/http Range); Android: OkHttp + Range |
| `manual` / неизвестный | — | ручной разбор (`needs_manual`) |

Сервер гарантирует: объект, непустой `type: string`, отсутствие секретных ключей, глубину ≤8, размер канонического JSON ≤65 536 байт. Клиенты пробуют рецепты по порядку: `source`, затем `alt_sources`; неподдерживаемый тип/рецепт → `needs_manual`.

### 6.4. Операция и `set`

Операция в теле `POST /v1/ops`:

```json
{
  "op_id": "op-20261229-0001",
  "device_id": "linux-laptop",
  "track_id": "trk_RUUM72100689",
  "ts": "2026-12-29T12:00:00.123Z",
  "set": {"add": {"title": "Но уже", "artists": ["LILDRUGHILL"]}}
}
```

| Поле | Правило |
|---|---|
| `op_id` | `^[A-Za-z0-9_.:-]{1,128}$`; уникален, идемпотентность по нему |
| `device_id` | опционально; если указано — `^[A-Za-z0-9_.-]{1,64}$` и должно совпадать с токеном |
| `track_id` | `^trk_[A-Za-z0-9_-]{1,64}$` |
| `ts` | строгий HLC-формат 24 символа, не более +5 мин от сервера |
| `set` | ровно одна из четырёх форм: `add`, `update`, `delete`, `restore` |

Формы `set`:

| Форма | Пример | Семантика |
|---|---|---|
| `add` | `{"add":{"title":"Doc Track","artists":["Artist"],"album":"Album","path":"Artist/Album/01 - Doc Track.flac"}}` | Создаёт/обновляет переданные поля; ставит `deleted=false`, `deleted_at=null`. Обязателен непустой `title`. Объект непустой. |
| `update` | `{"update":{"path":"Artist/Album/01 - Doc Track.flac","sha256":"aaaa...","album_completion":{...}}}` | Обновляет только переданные поля; `deleted`/`deleted_at` не трогает. Объект непустой. |
| `delete` | `{"deleted":true}` или `{"deleted":true,"deleted_at":"2026-12-29T12:00:00.123Z"}` | Tombstone: `deleted=true`, `deleted_at` = указанный или `ts` операции. `deleted` обязан быть `true`; `deleted_at` — валидный ts или `null` (игнорируется); других ключей нет. |
| `restore` | `{"restore":true}` | Снимает tombstone: `deleted=false`, `deleted_at=null`. `restore` обязан быть `true`. |

- Допустимые поля `add`/`update`: все поля модели трека, **кроме** `id`, `deleted`, `deleted_at`, `updated_at`, `updated_by`. Неизвестное поле → `400 invalid_op`.
- `device_id` операции в хранилище всегда берётся из токена; если передано неверное — весь батч отклоняется `403 device_mismatch` (ничего не пишется).
- Время: `next_ts = max(now_utc + offset, last_ts + 1ms)`, формат `YYYY-MM-DDTHH:MM:SS.mmmZ` (`ts`/`deleted_at` — ровно 24 символа, UTC-мс). `MaxFutureSkew = 5m` применяется только к HTTP `POST /v1/ops`, не к импорту.
- Прошлые метки разрешены (офлайн-outbox может прийти позже).

### 6.5. Канонизация при сохранении

При сохранении операции в БД (и при выдаче `set` в `GET /v1/ops`) выполняется канонизация:

- `contexts` — сортировка и дедупликация;
- `aliases` — слияние дублей по `spotify_uri` по правилам §6.2, итоговая сортировка по `spotify_uri`; все 8 ключей, `artists`/`contexts` — массивы (не `null`);
- `alt_sources` — дедупликация по каноническому JSON и сортировка по нему;
- `album_completion` — фиксированный порядок ключей `album`, `album_artist`, `complete`, `expected_total`, `expected_track_ids`; `expected_track_ids` сортируется и дедуплицируется;
- `artwork_url`, `lyrics` и `synced_lyrics` — без преобразований (как переданы; `null` сохраняется как `null`);
- JSON `set` — без лишних пробелов, ключи объектов в каноническом (отсортированном Go `encoding/json`) порядке; числа сохраняются;
- `set` в ответах `GET /v1/ops` уже в каноническом виде (`payload` из БД).

### 6.6. Редьюсер, LWW и конфликты

Редьюсер детерминирован и **не зависит от порядка применения операций** (для доставки важен только `seq`). Для каждого поля хранится тройка-победитель `(ts, device_id, op_id)`; новое значение применяется, если тройка **строго больше** текущей (лексикографическое сравнение по `ts`, затем `device_id`, затем `op_id`).

- Конфликт разрешается **по каждому полю отдельно**: более старая операция может выиграть по полю, которое более новые не меняли.
- `add` пишет переданные поля, а также `deleted=false` и `deleted_at=null` со своей тройкой.
- `restore` пишет `deleted=false`, `deleted_at=null`.
- `delete` пишет `deleted=true` и `deleted_at` (указанный или `ts` операции).
- `update` меняет только переданные поля и не трогает `deleted`/`deleted_at`.
- `aliases` сливаются по `spotify_uri`: скалярные поля алиаса (`spotify_track_id`, `title`, `artists`, `album`, `duration_ms`, `top_rank`) обновляются по той же тройке; отсутствующее/`null` значение не затирает существующее; пустой `artists` не затирает непустой; `contexts` — union + сортировка; итоговый список сортируется по `spotify_uri`.
- `alt_sources` — множество по каноническому JSON (union, дубликаты схлопываются, сортировка).
- `source`, `ids`, `contexts`, `album_completion`, `artwork_url`, `lyrics`, `synced_lyrics`, `deleted`, `deleted_at` и остальные скалярные поля — обычный LWW «целиком» по тройке (для `ids` новый объект заменяет старый целиком; `contexts` — LWW всего массива; `source` — LWW объекта; `album_completion` — LWW объекта/`null`; `artwork_url`/`lyrics`/`synced_lyrics` — LWW строки/`null`, `delete`/`restore` их не трогают).
- `updated_at` = `ts` максимальной тройки среди всех операций трека; `updated_by` = `device_id` этой тройки.
- Tombstone: `delete` скрывает трек из UI/«любимых»/плейлистов; `restore` или более поздний `add` воскрешает (по LWW). Более поздний `update` не воскрешает трек, если `delete` был позже по тройке.
- Снимок: `tracks` отсортированы по `id`; `seq` — максимальный `seq` журнала (0, если пуст). Внутри редьюсера снимок содержит tombstone; HTTP `GET /v1/snapshot` по умолчанию (`include_deleted=0`) фильтрует `deleted=true`.

### 6.7. Первичный синк и tombstone

**Первый синк клиента — строго `GET /v1/snapshot?include_deleted=1`**, затем курсор `seq` и `GET /v1/ops?since=<seq>`. Без `include_deleted=1` новый клиент с локальными файлами не увидит tombstone удалённого трека и при сканировании создаст локальный `add`, воскресив удалённый трек. Клиент обязан:

- хранить tombstone из снимка/ops;
- **не создавать автоматический `add`/`restore`** для известного tombstone при скане (файл не индексируется, перемещается в `trash/` вне корня библиотеки);
- выполнять `restore` только по явному действию пользователя;
- `include_deleted=0` использовать только для отладочного просмотра, не для первичного синка/пересборки БД.

## 7. Протокол v2: `album_completion`

Реализовано в `ponify-syncd` 0.2.0 (в 0.3.0 сохранено). Поле необязательное, nullable, участвует в LWW как **единый скаляр** (объект заменяется целиком; `null` — очистка).

### 7.1. Объект и правила

JSON-ключи идут строго в порядке: `album`, `album_artist`, `complete`, `expected_total`, `expected_track_ids` (порядок задан Go-структурой `AlbumCompletion`, ключи struct не сортируются `encoding/json`).

```json
"album_completion": {
  "album": "glow",
  "album_artist": "LILDRUGHILL",
  "complete": true,
  "expected_total": 10,
  "expected_track_ids": ["trk_000000000001", "trk_RUUM72100689"]
}
```

| Поле | Тип | Правила |
|---|---|---|
| `album` | string | непустая строка ≤1024 байт UTF-8, без NUL, Unicode NFC |
| `album_artist` | string\|null | `null` или непустая строка ≤1024 байт UTF-8, без NUL, Unicode NFC (пустая строка отвергается). Не обязан совпадать с `Track.album_artist`; у сборников может быть канонический «Various Artists» |
| `complete` | bool | строго `true`/`false` (не число/строка) |
| `expected_total` | int | целое `1..500` |
| `expected_track_ids` | string[] | массив валидных `track_id` (`^trk_[A-Za-z0-9_-]{1,64}$`), не `null`, ≤500 элементов; при разборе сортируется и дедуплицируется; `len(expected_track_ids) == expected_total` (после сортировки/дедупликации), иначе `invalid_op` |

- Объект обязан содержать **ровно 5 ключей**; отсутствующие/неизвестные ключи и неверные типы → `400 invalid_op` (или ошибка импорта с номером строки).
- На уровне поля `album_completion` допустим `null` — очистка значения по LWW.
- В `add`/`update` допустимы оба варианта (`add` с объектом; `update` с объектом или `null`).
- В снимке/`/v1/snapshot`/`/v1/tracks` поле присутствует всегда (`null`, если не задано или очищено).
- `delete`/`restore` поле не трогают. `null` участвует в LWW: более старый `null` не затирает более новый объект; более новый `null` очищает.
- `expected_track_ids` может содержать ID лайкнутых и не-лайкнутых треков; каждый трек альбома обычно получает одинаковый объект `album_completion`.

### 7.2. Пример операций

```bash
# add с album_completion (v2-сервер)
curl -s -X POST "$BASE/v1/ops" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{
  "ops": [{
    "op_id": "op-v2-1",
    "track_id": "trk_TEST00000001",
    "ts": "2026-12-29T12:00:00.123Z",
    "set": {"add": {
      "isrc": "TEST00000001",
      "title": "Track One",
      "artists": ["Artist A"],
      "album": "Album",
      "album_artist": "Artist A",
      "album_completion": {
        "album": "Album",
        "album_artist": "Artist A",
        "complete": true,
        "expected_total": 2,
        "expected_track_ids": ["trk_TEST00000002", "trk_TEST00000001"]
      }
    }}
  }]
}'
# ответ: {"accepted":["op-v2-1"],"duplicates":[],"max_seq":42}
# в снимке expected_track_ids будут отсортированы: ["trk_TEST00000001","trk_TEST00000002"]

# очистка (LWW): update с null
curl -s -X POST "$BASE/v1/ops" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{
  "ops": [{
    "op_id": "op-v2-clear",
    "track_id": "trk_TEST00000001",
    "ts": "2026-12-29T12:00:01.123Z",
    "set": {"update": {"album_completion": null}}
  }]
}'
```

### 7.3. `/healthz`, v1-fallback и совместимость

- `/healthz` v2 (`ponify-syncd 0.4.0`): `{"status":"ok","version":"0.4.0","max_seq":N,"protocol":2,"features":["album_completion","artwork","lyrics","synced_lyrics","auth","connect","stats","auth_pair"]}` (если Telegram-бот настроен, перед `"auth_pair"` также возвращается `"auth_telegram"`). `protocol` — целое; у v1 поля нет, клиент трактует отсутствие как `1`. `features` — массив строк.
- Клиент обязан проверять `protocol >= 2` и/или наличие feature `album_completion` (а для `artwork_url`/`lyrics`/`synced_lyrics` — features `artwork`/`lyrics`/`synced_lyrics`) **до отправки** расширенных полей. На v1-сервере `album_completion` (и `artwork_url`/`lyrics`/`synced_lyrics` на старом сервере без соответствующей feature) отвергается `400 invalid_op` (неизвестное поле), поэтому клиент не должен отправлять их без подтверждённой поддержки.
- v1-клиенты обязаны игнорировать неизвестные поля в ответах (`ignoreUnknownKeys = true` в Kotlin-парсере): v2-сервер отдаёт `album_completion` в `snapshot`/`ops`.
- v2-клиент при старом сервере v1 работает в fallback: не отправляет `album_completion`; «Альбомы» строятся только по уже импортированным трекам каталога (`liked`/`top2026`), группировка `(track.album_artist ?: artists[0], track.album)`, полнота — эвристика по `contexts`/локальному индексу, `expected_total` скрыт; отсутствующие не-лайкнутые треки полного альбома — «нет в манифесте»/`needs_manual`, клиент **не создаёт `add` сам**.
- Кто отправляет `album_completion`: серверный импорт `import-album-completion` (device `catalog`) и v2-клиенты (только при подтверждённом `protocol >= 2`). `import-catalog` остаётся строго v1 и `album_completion` не принимает.
- Тест-векторы: `docs/protocol-test-vectors-v2.json` (`version: 2`, 11 кейсов) — `add_with_album_completion_and_extended_fields`, `v1_add_defaults_album_completion_null`, `album_completion_lww_replaces_whole_object`, `album_completion_tie_break_device_then_op_id`, `album_completion_update_null_clears`, `album_completion_old_null_does_not_override_new_object`, `album_completion_album_artist_null`, `album_completion_compilation_various_artists`, `album_completion_untouched_by_update_delete_restore`, `add_ulid_track_without_isrc`, `album_completion_canonicalizes_expected_track_ids`; v1-файл (`docs/protocol-test-vectors.json`, 8 кейсов) не изменился.

### 7.2. Поля `artwork_url`, `lyrics` и `synced_lyrics` (сохранены в `ponify-syncd 0.4.0`)

`protocol` остаётся `2`; базовые `ProtocolFeatures`: `["album_completion","artwork","lyrics","synced_lyrics"]` (в `/healthz` к ним добавляются `"auth"`, `"connect"`, `"stats"`, опционально `"auth_telegram"` и `"auth_pair"`). Поля `artwork_url`, `lyrics` и `synced_lyrics` необязательные, nullable, всегда присутствуют в снимке (`null`, если не задано/очищено), допустимы в `add`/`update` и участвуют в LWW как обычные скалярные поля по тройке `(ts, device_id, op_id)`; `null` очищает поле по LWW, более старый `null` не затирает новую строку; `delete`/`restore` поля не трогают. Поля независимы друг от друга.

| Поле | Тип | Валидация | Канонизация |
|---|---|---|---|
| `artwork_url` | string\|null | ≤2048 байт, валидный UTF-8, без NUL/управляющих символов, без пробелов по краям/внутри; абсолютный URL со схемой `http` или `https`, непустой host, **без userinfo** (логин/пароль запрещены), относительные/`ftp://` отклоняются | как есть (URL не переписывается) |
| `lyrics` | string\|null | валидный UTF-8 ≤65536 байт (64 KiB); без NUL и управляющих символов, кроме `\n`, `\r`, `\t`; пустая строка `""` допустима и сохраняется как `""` (не эквивалентна `null`; для очистки — `null`) | как есть (без trim/нормализации переводов строк) |
| `synced_lyrics` | string\|null | валидный UTF-8 ≤65536 байт (64 KiB) в формате LRC (`[mm:ss.xx] текст`); без NUL и управляющих символов, кроме `\n`, `\r`, `\t`; строгий LRC-синтаксис не требуется (свободный текст допустим); пустая строка `""` допустима и сохраняется как `""` (для очистки — `null`) | как есть (временные метки и переводы строк не меняются) |

- `import-catalog`: все три поля необязательны в строке `catalog.jsonl`; в `add` включается только non-null значение (`artwork_url: null`, `lyrics: null`, `synced_lyrics: null` и отсутствие опускаются, состояние `add` не меняют). Прочие ограничения v1 (`album_completion`, `album_artist`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source`, `alt_sources`, `trk_<ULID>`) сохраняются.
- `import-album-completion`: поля валидируются тем же `validateField` (как обычные поля `add`/`update`).
- Обогащение каталога: `tools/fetch_artwork.py` (Deezer `cover_big` 500×500 с fallback на `cover_xl/cover_medium/cover_small`; для треков без Deezer-альбома/обложки — iTunes Search `artworkUrl100`→`600x600bb`; кеш `sources/work/artwork_cache.json`) пишет `artwork_url` (URL или `null`), не перезаписывая существующие non-null значения; `tools/fetch_lyrics.py` (LRCLIB) пишет `lyrics` (простой текст) и `synced_lyrics` (LRC или `null`/отсутствие); `--apply` переносит оба поля в `catalog.jsonl`. `tools/build_manifest.py` переносит non-null `artwork_url`/`lyrics`/`synced_lyrics` в `manifest-snapshot.jsonl` и `add` payload `initial-ops*`.

Пример `update`:

```json
{"update":{
  "artwork_url":"https://cdn-images.dzcdn.net/images/cover/9db8108d0e7477ed2861d79c24736076/500x500-000000-80-0-0.jpg",
  "lyrics":"[Куплет]\nНе полночь, но уже голая",
  "synced_lyrics":"[00:00.04] Не полночь, но уже голая\n[00:01.22] Что будет потом не должно волновать"
}}
```

Очистка: `{"update":{"artwork_url":null,"lyrics":null,"synced_lyrics":null}}`.

## 8. Эндпоинты

Базовый URL локально: `http://127.0.0.1:8787`, публично: `https://player.r4r1ty.fun`. Во всех примерах `TOKEN` — выданный bearer-токен (не печатайте его реальное значение).

### 8.1. `GET /healthz`

- Метод/путь: `GET /healthz`; авторизация: **нет**; лимитер: IP-bucket.
- Ответ `200`:

```json
{
  "status": "ok",
  "version": "0.4.0",
  "max_seq": 2161,
  "protocol": 2,
  "features": [
    "album_completion",
    "artwork",
    "lyrics",
    "synced_lyrics",
    "auth",
    "connect",
    "stats",
    "auth_telegram",
    "auth_pair"
  ]
}
```

> `"auth_telegram"` присутствует только если заданы `tgBotToken`, `tgBotUsername` и `tgWebhookSecret`. Отдельной feature `"genres"` сервер не публикует.

| Поле | Тип | Описание |
|---|---|---|
| `status` | string | `"ok"` |
| `version` | string | версия сервера, `"0.4.0"` |
| `max_seq` | int | максимальный `seq` журнала (`0`, если пуст) |
| `protocol` | int | версия протокола (v2 = `2`; в v1 поля нет — трактовать как `1`) |
| `features` | string[] | список активных возможностей сервера |

Ошибки: `405 method_not_allowed` (другой метод; `Allow: GET`), `429 rate_limited`, `500 internal_error` (`"database error"`). Публичный `/healthz` без авторизации раскрывает версию и размер журнала — осознанный риск теста.

```bash
curl -s http://127.0.0.1:8787/healthz
```

### 8.2. `GET /v1/time`

- Метод/путь: `GET /v1/time`; авторизация: **нет**; лимитер: IP-bucket.
- Ответ `200`:

```json
{"time":"2026-12-30T00:01:26.548Z","unix_ms":1798588886548}
```

| Поле | Тип | Описание |
|---|---|---|
| `time` | string | серверное UTC-время в формате HLC (24 символа, мс) |
| `unix_ms` | int | Unix epoch в миллисекундах |

Не является частью op-log и не меняет `seq`. Клиент считает `offset = unix_ms - локальная середина запроса` (RTT/2). Ошибки: `405`, `429`, `500` (`internal_error`).

```bash
curl -s http://127.0.0.1:8787/v1/time
```

### 8.3. `POST /v1/ops`

- Авторизация: Bearer (`401 unauthorized`, `403 token_revoked`, `403 device_mismatch`).
- Лимит: тело ≤1 MiB (`413 payload_too_large`), 1..500 операций (`400 empty_batch`/`too_many_ops`), `ts`/`deleted_at` не дальше +5 мин (`400 invalid_op`).
- Запрос:

```json
{
  "ops": [
    {
      "op_id": "op-doc-1",
      "track_id": "trk_DOC000000001",
      "ts": "2026-12-30T00:01:26.000Z",
      "set": {
        "add": {
          "isrc": "DOC000000001",
          "title": "Doc Track",
          "artists": ["Artist"],
          "album": "Album",
          "duration_ms": 180000,
          "path": "Artist/Album/01 - Doc Track.flac",
          "format": "flac",
          "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
          "size_bytes": 12345678
        }
      }
    }
  ]
}
```

`device_id` в операции опционален; если передан — обязан совпадать с токеном. Верхний уровень — только `ops` (массив непустых объектов операций).

- Ответ `200`:

```json
{"accepted":["op-doc-1"],"duplicates":[],"max_seq":2162}
```

| Поле | Тип | Описание |
|---|---|---|
| `accepted` | string[] | `op_id` принятых новых операций (в порядке батча) |
| `duplicates` | string[] | `op_id`, уже существующие в журнале (в т.ч. дубли в батче); идемпотентно, содержимое существующей операции не перезаписывается |
| `max_seq` | int | максимальный `seq` журнала после транзакции |

Дубликат повторного запроса (живой пример):

```json
{"accepted":[],"duplicates":["op-doc-1"],"max_seq":2162}
```

Ошибки: `401 unauthorized`, `403 token_revoked`, `403 device_mismatch`, `429 rate_limited`, `413 payload_too_large`, `400 bad_request` (ошибка чтения тела), `400 invalid_json` (битый JSON/неизвестное поле верхнего уровня/trailing data), `400 empty_batch`, `400 too_many_ops`, `400 invalid_op` (операция/`set`/поле/`path`/секрет/`album_completion`/будущий `ts`), `500 internal_error` (`"failed to store operations"`). Примеры `invalid_op`:

```json
{"error":{"code":"invalid_op","message":"ops[0]: path: path: traversal or empty segment"}}
{"error":{"code":"invalid_op","message":"ops[0]: source: source recipe must not contain secret field \"cookie\""}}
{"error":{"code":"invalid_op","message":"ops[0]: timestamp is more than 5m0s ahead of server time"}}
{"error":{"code":"invalid_op","message":"ops[0]: album_completion: expected_total (2) must equal unique expected_track_ids count (1)"}}
```

Семантика: батч валидируется целиком до записи; запись атомарна (одна SQLite-транзакция); при ошибке не записывается ничего. Порядок проверок: аутентификация/лимиты → тело/размер → JSON → пустота/количество → по каждой операции (`ParseWireOp`, будущее `ts`, будущее `deleted_at`, `device_mismatch`) → `InsertOps`. Поэтому `device_mismatch` может прийти после ошибки валидации более ранней операции.

```bash
curl -s -X POST "$BASE/v1/ops" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"ops":[{"op_id":"op-doc-1","track_id":"trk_DOC000000001","ts":"2026-12-30T00:01:26.000Z","set":{"add":{"isrc":"DOC000000001","title":"Doc Track","artists":["Artist"],"album":"Album","duration_ms":180000,"path":"Artist/Album/01 - Doc Track.flac","format":"flac","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size_bytes":12345678}}}]}'
```

### 8.4. `GET /v1/ops?since=<seq>&limit=<n>`

- Авторизация: Bearer; лимитер: device-bucket.
- Query: `since` ≥0 (дефолт 0), `limit` 1..500 (дефолт 500); неверные/отрицательные/нечисловые → `400 invalid_query`. Пустые query-параметры (`?since=&limit=`) трактуются как отсутствующие и используют дефолты `since=0`, `limit=500`. Возвращаются операции с `seq > since` по возрастанию `seq`.
- Ответ `200`:

```json
{
  "ops": [
    {
      "seq": 1,
      "op_id": "catalog:trk_AEA0Q2304485:16f7f3fae2884068",
      "device_id": "catalog",
      "track_id": "trk_AEA0Q2304485",
      "ts": "2026-12-30T00:01:25.935Z",
      "set": {
        "add": {
          "added_at": "2024-01-12T06:12:03Z",
          "album": "Вау",
          "aliases": [],
          "artists": ["Милая Скарлетт"],
          "contexts": ["liked"],
          "duration_ms": 201600,
          "ids": {
            "spotify_track_id": "6TCcV3t2IXfrVEWaWd6c8F",
            "spotify_uri": "spotify:track:6TCcV3t2IXfrVEWaWd6c8F"
          },
          "isrc": "AEA0Q2304485",
          "label": "Милая Скарлетт",
          "release_date": "2023-10-06",
          "title": "Вау",
          "top_rank": null
        }
      },
      "received_at": "2026-12-30T00:01:25.935Z"
    }
  ],
  "next_seq": 500,
  "has_more": true
}
```

> Пример сокращён: показана только первая операция из страницы. Для `GET /v1/ops?since=0&limit=500` при журнале >500 операций фактический ответ содержит 500 элементов `ops`, `next_seq: 500` и `has_more: true`; следующая страница запрашивается с `since=500`.

| Поле | Тип | Описание |
|---|---|---|
| `ops[].seq` | int | монотонный номер операции |
| `ops[].op_id` | string | ID операции |
| `ops[].device_id` | string | устройство-автор (из токена или `catalog` для импорта) |
| `ops[].track_id` | string | ID трека |
| `ops[].ts` | string | HLC-время операции |
| `ops[].set` | object | канонический `set` (`add`/`update`/`deleted`/`restore`) |
| `ops[].received_at` | string | время приёма на сервере (24 символа; у старых записей может отсутствовать в JSON из-за `omitempty`) |
| `next_seq` | int | `seq` последней возвращённой операции или `since`, если операций нет |
| `has_more` | bool | есть ли ещё операции после `next_seq` |

Клиент сохраняет `next_seq` как курсор **в одной транзакции** с применением операций страницы и продолжает, пока `has_more=true` (и `next_seq > since`). Ошибки: `401/403/429`, `400 invalid_query`, `500 internal_error` (`"failed to list operations"`).

```bash
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/v1/ops?since=0&limit=500"
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/v1/ops?since=2161"
```

### 8.5. `GET /v1/snapshot?include_deleted=0|1`

- Авторизация: Bearer; лимитер: device-bucket.
- Query `include_deleted`: по умолчанию `0`; `0`/`false` — только активные, `1`/`true` — включая tombstone; иное → `400 invalid_query` (`"include_deleted must be 0 or 1"`).
- Ответ `200`:

```json
{"seq": 2161, "tracks": [ /* полные канонические Track, отсортированы по id */ ]}
```

| Поле | Тип | Описание |
|---|---|---|
| `seq` | int | максимальный `seq` журнала на момент чтения (консистентно в одной read-транзакции) |
| `tracks` | Track[] | материализованный снимок, отсортирован по `id` |

- Материализованный снимок кэшируется в памяти сервера по `max_seq` и пересчитывается только при появлении новых операций; семантика ответа не меняется.
- **Первый синк:** строго `GET /v1/snapshot?include_deleted=1` → курсор `seq` → `GET /v1/ops?since=<seq>`.
- Ошибки: `401/403/429`, `400 invalid_query`, `500 internal_error` (`"failed to load snapshot"`).

```bash
curl -s -H "Authorization: Bearer $TOKEN" \
  "$BASE/v1/snapshot?include_deleted=1" | jq '{seq, tracks: (.tracks|length)}'
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/v1/snapshot" | jq '.seq, (.tracks|length)'
```

### 8.6. `GET /v1/tracks?include_deleted=0|1`

Полный синоним `GET /v1/snapshot` (тот же handler, те же параметры, ответ и ошибки). Предназначен для отладки; первичный синк клиентов — через `/v1/snapshot?include_deleted=1`.

```bash
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/v1/tracks?include_deleted=0" | jq '.seq, (.tracks|length)'
```

### 8.7. Коды ошибок

Формат ошибки: `{"error":{"code":"...","message":"..."}}`; `Content-Type: application/json; charset=utf-8`.

| Код | HTTP | Когда | Пример `message` |
|---|---|---|---|
| `unauthorized` | 401 | нет/неверный `Authorization` или неизвестный токен | `missing Authorization header` / `invalid Authorization header` / `invalid token` |
| `token_revoked` | 403 | устройство отозвано | `device token revoked` |
| `device_mismatch` | 403 | `device_id` в теле не совпал с токеном | `device_id does not match token` |
| `invalid_json` | 400 | битый JSON, неизвестные поля/мусор на верхнем уровне батча | `invalid JSON: unexpected EOF` / `invalid JSON: json: unknown field "..."` / `trailing data after JSON value` |
| `bad_request` | 400 | ошибка чтения тела запроса | `failed to read request body` |
| `empty_batch` | 400 | `ops` отсутствует или пуст | `ops must be a non-empty array` |
| `too_many_ops` | 400 | >500 операций | `batch exceeds 500 operations` |
| `invalid_op` | 400 | невалидная операция/`set`/поле/`path`/секрет/будущий `ts`/`album_completion`/`artwork_url`/`lyrics`/`synced_lyrics` | `ops[0]: add requires non-empty title` |
| `invalid_query` | 400 | неверные `since`, `limit`, `include_deleted` | `since must be a non-negative integer` / `limit must be between 1 and 500` / `include_deleted must be 0 or 1` |
| `payload_too_large` | 413 | тело `POST /v1/ops` >1 MiB (в т.ч. chunked) | `request body exceeds 1 MiB` |
| `rate_limited` | 429 | превышен IP/device rate limit; есть `Retry-After` | `too many requests, retry later` |
| `method_not_allowed` | 405 | неподдерживаемый метод (есть `Allow`) | `method not allowed` |
| `not_found` | 404 | неизвестный путь | `not found` |
| `internal_error` | 500 | ошибка БД/внутренняя/panic | `database error` / `auth lookup failed` / `failed to store operations` / `failed to list operations` / `failed to load snapshot` / `encode failed` / `internal error` |

### 8.8. Авторизация 0.4.0 (`/v1/auth/*`)

| Метод и путь | Auth | Запрос (JSON) | Ответ `200` |
|---|---|---|---|
| `POST /v1/auth/telegram/start` | нет (IP limit) | `{"device_id?","device_name?","platform?"}` | `{"challenge_id","poll_token","bot_username","deep_link","expires_at"}` (или `503 telegram_auth_disabled`, если Telegram-бот не настроен) |
| `POST /v1/auth/telegram/webhook` | секрет webhook | Telegram Update JSON | `{"ok":true}` (или `503 telegram_auth_disabled`, если Telegram-бот не настроен) |
| `POST /v1/auth/pair/start` | нет (IP limit) | `{"device_id?","device_name?","platform?"}` | `{"challenge_id","poll_token","pair_code","qr_uri":"ponify://pair?c=...&code=...","expires_at"}` |
| `POST /v1/auth/pair/approve` | Bearer | `{"challenge_id","pair_code"}` | `{"status":"approved","challenge_id"}` |
| `POST /v1/auth/poll` | нет (IP limit) | `{"challenge_id","poll_token"}` | `pending` / `expired` / `denied` или `{"status":"approved","device_token","device_id","user_id"}` |
| `GET /v1/auth/devices` | Bearer | — | `{"devices":[{"device_id","device_name","platform","created_by","created_at","last_seen_at","revoked","current"}]}` |
| `POST /v1/auth/devices/{id}/revoke` | Bearer | — | `{"status":"revoked","device_id"}` |

### 8.9. Ponify Connect и UnifiedPush (`ntfy`, 0.4.0)

Все эндпоинты требуют `Authorization: Bearer <token>`. Лимит тела запросов Connect — `64 KiB`; `queue_track_ids` — до `2000` элементов.

| Метод и путь | Назначение | Контракт |
|---|---|---|
| `GET /v1/connect/stream` | Realtime SSE-поток (`text/event-stream`, heartbeat `: ping` раз в 25 с) | События: `devices_updated`, `state_updated`, `command`, `transfer` (+ пользовательские `type` из `POST /v1/connect/event`) |
| `GET /v1/connect/devices` | Список устройств пользователя и их последнее состояние | `{"devices":[{"device_id","device_name","platform","status":"online\|sleeping\|offline","is_active","current","last_seen_at","playback_state"}]}` |
| `POST /v1/connect/state` | Публикация состояния текущего устройства | `{"track_id?","title?","artists?","album?","artwork_url?","position_ms","duration_ms?","is_playing","volume?","shuffle?","repeat_mode?","queue_track_ids?","queue_index?"}` → `{"status":"ok","is_active"}` |
| `POST /v1/connect/command` | Команда управления соседнему устройству | `{"target_device_id","type","payload?"}`, где `type` ∈ `play`, `pause`, `toggle`, `seek`, `next`, `prev`, `volume`, `shuffle`, `repeat`, `download_track`, `play_track` → `{"status":"delivered\|queued_wake","cmd_id","woke_via_push"}` |
| `POST /v1/connect/transfer` | Перенос воспроизведения на другое устройство | `{"target_device_id","track_id","position_ms","is_playing","queue_track_ids?","queue_index","shuffle","repeat_mode?"}` → `{"status":"delivered\|queued_wake","cmd_id","woke_via_push"}` |
| `POST /v1/connect/event` | Обратное событие от целевого клиента | `{"type","track_id?","title?","skipped_to_track_id?","payload?"}` → `{"status":"ok"}` (`type`: `[A-Za-z0-9_-]{1,64}`) |
| `GET /v1/connect/pending` | Получение ожидающих команд после пробуждения или без SSE (TTL 90 с) | `{"commands":[...]}` |
| `PUT /v1/connect/push` | Регистрация UnifiedPush endpoint (self-hosted `ntfy`) | `{"endpoint":"https://..."}` (без `provider`; SSRF-фильтр, `https`, ≤1024 байт) → `{"status":"ok"}` |
| `DELETE /v1/connect/push` | Удаление UnifiedPush-подписки устройства | `{"status":"ok"}` |

> **Поведение при отсутствующем треке:** если после `POST /v1/connect/transfer` целевое устройство обнаруживает, что `track_id` отсутствует локально, оно пропускает его на следующий доступный трек, отправляет `POST /v1/connect/event` (например, `type: "track_missing"`, `track_id`, `skipped_to_track_id`) и предлагает пользователю скачать трек (встроенным загрузчиком на Android или через `ponify-fetcher` на Linux).
> **Безопасность push:** `ntfy`-сообщение содержит только сигнал пробуждения (`{"type":"ponify_connect_wake","cmd_id","from_device_id","command_type"}`); Bearer-токен и приватные метаданные через push не передаются.

### 8.10. Опциональная offline-first статистика (0.4.0)

Все эндпоинты требуют `Authorization: Bearer <token>`. Сбор полностью опционален и отключается в настройках клиента.

| Метод и путь | Назначение | Контракт |
|---|---|---|
| `POST /v1/stats/events` | Идемпотентная выгрузка событий из локального SQLite-буфера (лимиты: ≤`512 KiB`, ≤`200` событий, `listened_ms` `0..86400000`, `duration_ms` `0..86400000`) | `{"events":[{"event_id","track_id","title?","artists?","album?","genres?","started_at","listened_ms","duration_ms?","completed?","source_context?"}]}` → `{"accepted","duplicates"}` |
| `GET /v1/stats/summary` | Сводка минут и прослушиваний | Query: `period` (`7d` \| `30d` \| `365d` \| `all`, default `30d`). Ответ: `{"period","total_listened_ms","total_plays","top_tracks","top_artists","top_albums","top_genres","by_device"}` |
| `DELETE /v1/stats/events` | Полная очистка истории прослушиваний | `{"status":"deleted","deleted":N}` |

### 8.11. Серверный streaming-proxy скачивания *(запланировано, спецификация «на бумаге»)*

> **Статус:** запланированная спецификация «на бумаге» (см. `ARCHITECTURE.md` A10). Эндпоинт **ещё не реализован** в коде `ponify-syncd`.

Цель эндпоинта — гарантированная доступность скачивания треков с мобильных и домашних сетей без VPN через `https://player.r4r1ty.fun` без долгосрочного хранения аудиофайлов на диске VDS.

| Метод и путь | Назначение | Контракт (план) |
|---|---|---|
| `GET /v1/proxy/download?track_id=<id>` | Проксируемое streaming-скачивание аудио по рецепту трека из манифеста пользователя | Заголовки запроса: `Authorization: Bearer <token>`, опционально `Range: bytes=<start>-<end?>`. Ответ: `200 OK` / `206 Partial Content` с потоком байтов, `Content-Length`, `Accept-Ranges: bytes`, `Content-Type` |

Запланированные правила реализации:
- **HTTP / YouTube:** zero-disk streaming-мост (`io.Copy` с RAM-буфером `32–64 KiB`, проброс `Content-Length` и `Range`), централизованный `yt-dlp` и управление cookies / PO-token на стороне сервера.
- **Торренты (FLAC):** sequential-стриминг через `anacrolix/torrent` во временный буфер с немедленным удалением сразу после отдачи клиенту (или с коротким TTL), без постоянного хранения файлов на сервере.
- **Безопасность и лимиты:** обязательный `Authorization: Bearer <token>`; разрешение источника строго по `track_id` из манифеста пользователя (произвольные URL в параметрах запрещены — защита от SSRF и open-proxy); лимит конкурентности `1–2` одновременных потока на пользователя и жёсткие таймауты на upstream и отдачу.
- **Клиентский режим:** настройка в клиенте — `auto` (fallback на `/v1/proxy/download` при ошибке прямой загрузки), `always` (всегда через сервер) и `direct` (только напрямую).

## 9. Импорт данных

### 9.1. `import-catalog`

```bash
ponify-syncd import-catalog catalog.jsonl [--db PATH]
```

- Читает JSONL (по одной строке; пустые строки пропускаются; лимит строки сканера 4 MiB), **строго v1**: `DecodeStrict` (неизвестные поля и trailing data запрещены).
- Поля строки `catalog.jsonl`: `id`, `isrc`, `title`, `artists`, `album`, `release_date`, `duration_ms`, `label`, `spotify_uri`, `spotify_track_id`, `added_at`, `contexts`, `aliases[]` (`track_uri`, `spotify_track_id`, `title`, `artists`, `album`, `duration_ms`, `context`), `top_rank`, а также необязательные `artwork_url` (null или валидный http(s) URL), `lyrics` (строка/`null`) и `synced_lyrics` (LRC-строка/`null`).
- ISRC нормализуется `strings.TrimSpace` + upper; проверяется `^[A-Z0-9]{12}$`; `id` обязан быть `trk_<normalized isrc>`; дубли `id` и `isrc` — ошибка; `artists`/`contexts`/`aliases` инициализируются `[]` при отсутствии.
- **Принимаются** необязательные `artwork_url`, `lyrics` и `synced_lyrics` (валидируются; в `add` только non-null, `null`/отсутствие опускаются); **отклоняются** прочие расширенные/v2-поля: `album_artist`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source`, `alt_sources`, `album_completion`, а также `trk_<ULID>`.
- Весь файл парсится и валидируется **до** открытия/записи БД; ошибка формата: `line N: ...` или `line N (trk_...): field ...` (в stderr: `ponify-syncd: parse catalog: ...`).
- Маппинг в `add`: одноимённые поля `isrc,title,artists,album,release_date,duration_ms,label,added_at,contexts,top_rank`; `spotify_track_id`, `spotify_uri` → `ids`; `aliases[]` → канонические `aliases` с `spotify_uri` и `contexts: [context]`.
- Для каждого трека создаётся по одной `add`-операции:
  - `device_id = "catalog"`;
  - `track_id = row.id`;
  - `op_id = "catalog:<track_id>:<sha256(canonical set)[:16]>"` (первые 8 байт sha256 в hex = 16 символов) — детерминированный, поэтому повторный импорт неизменённого файла даёт `duplicates`, `accepted: 0`;
  - `ts` — **единый для всего импорта** `max(now_utc, max(ts прошлых catalog-операций) + 1ms)` без клампа (монотонная цепочка с `import-album-completion`); если прошлые `catalog`-операции в будущем, логируется `catalog_last_ts_future` и всё равно берётся `last+1ms`; окно `MaxFutureSkew` к импорту не применяется.
- Запись чанками по 500 операций, транзакция на чанк (файл уже полностью провалидирован).
- `stdout` — JSON: `{coverage:{lines,tracks,unique_isrc,alias_entries,tracks_with_aliases,top_rank,contexts,missing_spotify_track_id}, accepted, duplicates, max_seq}`; `stderr` — событие `catalog_imported` (`tracks`, `accepted`, `duplicates`, `max_seq`, `duration_ms`).

```bash
ponify-syncd import-catalog catalog.jsonl --db /tmp/manifest.db | jq .
ponify-syncd import-catalog catalog.jsonl --db /tmp/manifest.db | jq .
# 2-й запуск: {"accepted":0,"duplicates":1745,"max_seq":1745,...}
```

Покрытие текущего `catalog.jsonl`: 1745 треков, 1745 уникальных ISRC, 168 alias-записей у 151 трека, 99 `top_rank`, `liked` 1743, `top2026` 99. Изменённая строка получает новый `op_id` и новый `ts` больше прошлых `catalog`-операций, поэтому перезаписывает поля по LWW.

### 9.2. `import-album-completion`

```bash
ponify-syncd import-album-completion album-completion.jsonl [--db PATH]
```

- Читает JSONL строк вида `{"track_id":"trk_...","set":{"add":{...}}}` или `{"track_id":"trk_...","set":{"update":{...}}}`; строки с `DecodeStrict` (только ключи `track_id` и `set`, неизвестные поля и trailing data запрещены); пустые строки пропускаются; лимит строки 4 MiB.
- Разрешены только `add` и `update`; `delete`/`restore` → ошибка с номером строки и `track_id`.
- `add`:
  - с `isrc`: `isrc` нормализуется `TrimSpace` + upper, проверяется 12 uppercase alnum; `track_id` обязан быть `trk_<normalized isrc>`; **явный `"isrc": null` запрещён** (поле нужно опустить, если ISRC нет);
  - без `isrc`: `track_id` обязан соответствовать `^trk_[0-9A-HJKMNP-TV-Z]{26}$` (26 заглавных Crockford base32, ULID-подобный);
  - `add` требует непустой `title` (общее правило `ParseSet`), поля валидируются как в HTTP.
- `update`: любой валидный `trk_*`, непустой набор полей; допустимы все поля модели, включая `album_completion` (и `null` для очистки) и `album_artist`.
- Дубли `track_id` в одном файле — ошибка с номером строки и ссылкой на первую строку. Весь файл валидируется до записи; ошибки: `line N (track_id): field ...` (в stderr с префиксом `parse album completion:`).
- Детерминированный `op_id = "album-completion:<track_id>:<sha256(canonical set)[:16]>"`; записи перед записью сортируются по `track_id`. Повторный импорт неизменённого файла → `duplicates`, `accepted: 0`.
- `device_id = "catalog"`; `ts` — общий для импорта `max(now, max(ts прошлых catalog-операций) + 1ms)` без клампа (та же цепочка, что у `import-catalog`; предупреждение `catalog_last_ts_future` при legacy future).
- Запись чанками ≤500 операций (транзакция на чанк). `stdout` — JSON: `{coverage:{lines,records,adds,updates}, records, adds, updates, accepted, duplicates, max_seq}`; `stderr` — событие `album_completion_imported`.

Примеры строк:

```json
{"track_id":"trk_TEST00000001","set":{"update":{"album_completion":{"album":"Album","album_artist":"Artist A","complete":true,"expected_total":2,"expected_track_ids":["trk_TEST00000002","trk_TEST00000001"]},"album_artist":"Artist A"}}}
{"track_id":"trk_01ARZ3NDEKTSV4RRFFQ69G5FAV","set":{"add":{"title":"Missing Track","artists":["Artist A"],"album":"Album","album_artist":"Artist A","duration_ms":180000,"contexts":["album_complete"],"album_completion":{"album":"Album","album_artist":"Artist A","complete":true,"expected_total":2,"expected_track_ids":["trk_01ARZ3NDEKTSV4RRFFQ69G5FAV","trk_TEST00000001"]}}}}
```

Сидирование v2: `tools/build_album_completion.py` собирает `album-completion.jsonl` из `catalog.jsonl`, `sources/coverage.json`, `sources/sources.jsonl` и опционально `sources/work/deezer_albums_v2.json` (по умолчанию 42 альбома: 292 `update` + 124 `add` = 416; 8 аномалий Deezer `total_tracks=1` исключены, 444 сингла 1/1 исключены; флаги `--include-anomalies`, `--strict`, `--missing-file`, `--album-artist-overrides`, `--with-search-recipes` — см. `tools/README.md`). Для отсутствующих треков без ISRC ULID выводится детерминированно из sha256 строки `"spotik-album-missing\0"+album_artist+"\0"+album+"\0"+title_nfc_lower+"\0"+duration_s+"\0"+occurrence_index` (только через `import-album-completion`).

### 9.3. `backup`

```bash
ponify-syncd backup /path/to/backup.db [--db PATH]
```

- Делает консистентный снимок SQLite через `VACUUM INTO` во временный файл рядом с `dest` (можно при работающем сервере).
- Затем `chmod 0600`, `fsync`, атомарная публикация `os.Link` (не перезаписывает существующий `dest`; гонка `EEXIST` → ошибка), `fsync` каталога. Временный файл удаляется.
- Каталог назначения создаётся с `0700`; самого файла бэкапа — `0600`. Если `dest` уже существует — ошибка `backup destination exists: ...` (код выхода 1), поэтому имя должно быть уникальным (например с датой/временем).
- В `stderr` — событие `backup_created` (`dest`), `stdout` пуст. Пример: `ponify-syncd backup "/var/backups/ponify/manifest-$(date +%F).db" --db /var/lib/ponify/manifest.db`.

### 9.4. Альтернативное сидирование через HTTP

`tools/build_manifest.py` дополнительно строит `manifest-snapshot.jsonl`, `initial-ops.json` (для справки; целиком одним `POST /v1/ops` не отправить) и чанки `initial-ops-NNN.json` ≤500 операций и ≤1 MiB, совместимые с `POST /v1/ops`. Для штатного первичного наполнения используйте `import-catalog` и `import-album-completion`.

## 10. Клиентский цикл синхронизации

Устройство/клиент выполняет один цикл синхронизации под локальным lock/mutex (Linux `flock` на `sync.lock`; Android `SpotikLibraryMutex`), с офлайн-outbox и идемпотентными `op_id` (генерируется один раз при создании операции).

1. **Handshake и протокол.** `GET /healthz` (без авторизации; учитывайте IP-лимит — не в цикле; Android кэширует по URL 5 минут). Проверить `protocol`/`features`: `protocol` отсутствует = v1-fallback (не отправлять `album_completion`, UI «Альбомы» только по локально/каталожным данным). `GET /v1/time` (RTT/2): `offset = unix_ms - локальная середина запроса`, сохранить offset и `last_ts`. HLC клиента: `next_ts = max(now_utc + offset, last_ts + 1ms)`; `observe(remote_ts)` поднимает `last_ts = max(last_ts, remote_ts)`.
2. **Первичный синк.** Если курсора/инициализации нет — строго `GET /v1/snapshot?include_deleted=1` (получить `seq` и все треки, включая tombstone), сохранить снимок и курсор `seq` в одной транзакции. Для точных per-field LWW-клоков клиент может выполнить replay `GET /v1/ops?since=0&limit=500` до `snapshot.seq` (ops применяются редьюсером без записи в outbox; курсор синка не откатывается) и восстановить клоки `(ts, device_id, op_id)` по каждому полю; при недоступности/превышении лимитов/несовпадении снимка — fallback seeded из `updated_at`/`updated_by` с предупреждением. Linux делает первый синк **до** сканирования библиотеки; Android выполняет первичный snapshot+replay в фазе pull (см. `docs/CLIENTS.md` о порядке фаз текущей реализации).
3. **Локальный скан и outbox.** Сравнить локальные файлы с `local_tracks` и манифестом: новый файл → `add` (непустой `title`; при отсутствии ISRC — стабильный `trk_<ULID>`), изменение `path/sha256/size_bytes/format/duration_ms` → `update`, исчезновение после grace-периода → `delete`, возврат файла → `restore`. Валидировать поля/пути/секреты локально до постановки в outbox; известный tombstone не воскрешать авто-`add`. Курсор/ops и outbox — в локальных транзакциях.
4. **Push outbox.** `POST /v1/ops` батчами ≤500 операций и ≤1 MiB. Ответ `200`: операции из `accepted + duplicates` помечаются `acked` (в одной транзакции с outbox), `op_id` защищает от дублей при повторе после обрыва.
   - `413 payload_too_large` / `400 too_many_ops` — уменьшить батч (по числу/байтам) и повторить; одиночная слишком большая операция — quarantine/failed.
   - `400 invalid_op`/`invalid_json`/`bad_request` — разделить батч пополам (бинарный split) до выделения невалидной операции, её пометить `failed` с текстом ошибки, остальные не блокировать.
   - `401`/`403` — не ретраить бесконечно: статус «нужен токен»/«токен отозван»/ошибка конфигурации, показать пользователю.
   - `429` — ждать `Retry-After` + jitter (с ограничением попыток), обработать раньше 401/403.
   - `5xx`/сеть/таймаут — ограниченный exponential backoff; outbox сохраняется, офлайн-цикл завершается успешно/кодом 3 с накопленным outbox.
   - Future skew: не отправлять ops с `ts > server_now + 5m` (отложить до следующего синка/обновления часов).
5. **Pull изменений.** `GET /v1/ops?since=<cursor>&limit=500` в цикле до `has_more=false`; применять ops редьюсером и сохранять `next_seq` в одной транзакции с состоянием треков/клоков. Защита от зацикливания: если `has_more=true`, а `next_seq <= since` — ошибка протокола/остановка. После первого синка/пересборки БД повторить pull, если пришли новые ops.
6. **Tombstone / trash / restore.** Для треков с `deleted=true`: скрыть из активных списков, локальный файл **переместить** в `trash/` (не `rm`) вне корня библиотеки, записать индекс/срок 30 дней, убрать из `local_tracks` и `wanted`. При `restore` (снятие tombstone) вернуть файл из trash или поставить в `wanted`, если файла нет. Чистка старше 30 дней — по расписанию/в синке.
7. **Wanted / докачка.** Активные треки без локального файла → `wanted`: есть поддерживаемый рецепт (`http`/`youtube`/`torrent` для Android; для Linux-плейлиста — `http`/`youtube`/`torrent`/`soundcloud`) → `pending`; рецептов нет/только `soulseek`/неизвестный тип → `needs_manual` с причиной (`no_source_recipe`/`manual_required`). Android докачивает встроенными исполнителями и публикует в MediaStore `Music/Ponify`, затем шлёт `update {path,format,size_bytes,sha256,source}`; Linux вызывает `ponify-fetcher` (или systemd timer) и после появления файла сканирует его и пушит `add/update`.
8. **M3U/плейлисты.** После sync/скана/докачки перегенерировать плейлисты (атомарно tmp+rename) и `wanted.json`: `liked_newest.m3u8`, `liked_oldest.m3u8` (активные локальные с `liked`, сортировка по `added_at`), `top_2026.m3u8` (`top_rank` 1..99), `missing.m3u8`/`wanted.json` (активные отсутствующие). В плейлисты попадают только `deleted=false` и реально существующие файлы; tombstone с `path: null` не ломает генерацию.
9. **Статус/повтор.** Сохранить `cursor`, `last_sync`, offset, `pending_ops`, `last_error`, `protocol/features`, `needs_auth`, `rate_limited_until`; уведомить UI/медиатеку. При офлайне outbox и состояние сохраняются, следующий цикл доставит операции.

Детали реализации Android/Linux и таблица «этап → метод API → что хранит клиент» — в `docs/CLIENTS.md`.

## 11. Деплой и эксплуатация

Кратко; полные команды и чек-листы — `server/README.md` (раздел Docker deployment) и `docs/spec/04-SERVER-AND-DEPLOY.md` (исторические имена путей там стоит читать как `ponify`).

### 11.1. Rootless Docker на `glebprod` (целевой тест-хост)

- Хост `glebprod` (`13.143.234.228`), пользователь `deploy` (uid 1003), rootless Docker, Compose. Раскладка: `/home/deploy/apps/ponify/` (`docker-compose.yml` + `src/` — копия `server/`), бэкапы вне проекта: `/home/deploy/backups/ponify/` (`0700`). Хостовые iptables/маршруты/VPN не меняются.
- Образ `ponify-syncd:local` (multi-stage `golang:1.27.4-alpine` → `alpine:3.22` + `ca-certificates`; `CGO_ENABLED=0`, `-trimpath -buildvcs=false -ldflags="-s -w"`); бинарник `/opt/ponify/ponify-syncd`, uid/gid `10001:10001` (`ponify`), `ENTRYPOINT` не задан (команды вызывают бинарник явно), `CMD ["/opt/ponify/ponify-syncd","serve","--addr","0.0.0.0:8787","--db","/var/lib/ponify/manifest.db"]`.
- Контейнер `ponify-syncd`, volume `ponify-data` → `/var/lib/ponify` (каталоги в образе `0750`, `backups/ 0700`), порт `127.0.0.1:18080:8787`; ограничения: `read_only: true`, `tmpfs /tmp 16m`, `cap_drop: ALL`, `no-new-privileges:true`, `user: "10001:10001"`, `cpus 0.5`, `memory 160M`, `pids 64`, `stop_grace_period 15s`, логи `json-file` 10 МБ × 3, `restart: unless-stopped`; `HEALTHCHECK` (в Dockerfile и compose) — `wget -qO- http://127.0.0.1:8787/healthz`.
- Переменные в compose: `PONIFY_DB=/var/lib/ponify/manifest.db`, `PONIFY_ADDR=0.0.0.0:8787`; дополнительно `PONIFY_TOKENS`, `PONIFY_RATE_LIMIT_*`, `PONIFY_TRUSTED_PROXIES` (файл `./syncd.env` не подключается автоматически — нужно раскомментировать переменную в `environment` или добавить `env_file`). `PONIFY_DB`/`PONIFY_ADDR` в compose заданы явно и из `env_file` не перекрываются.
- Первый деплой: собрать (`docker compose build`), импортировать каталог (`import-catalog`, при необходимости `import-album-completion`), выдать токены (`docker compose run --rm --no-deps -T ponify-syncd /opt/ponify/ponify-syncd token add <device> --db /var/lib/ponify/manifest.db > token.txt`, `chmod 600`, проверить 1 строку/43 символа, удалить файл), затем `docker compose up -d`.
- Права volume: uid 10001 в rootless мапится в subuid `deploy`; bind-каталог `./data` не подходит. Если volume создан вручную/после restore и корень не `10001:10001`, сделать one-shot chown через **plain `docker run --user 0:0` без `cap_drop: ALL`** (не `docker compose run --user 0:0`, т.к. он наследует `cap_drop: ALL` и получает `EPERM` на `chown`/`chmod`):

```bash
docker run --rm --user 0:0 --entrypoint sh \
  -v ponify-data:/var/lib/ponify ponify-syncd:local -c \
  'chown -R 10001:10001 /var/lib/ponify && chmod 750 /var/lib/ponify && chmod 700 /var/lib/ponify/backups'
```

### 11.2. Systemd-вариант

Файлы `server/deploy/ponify-syncd.service`, `server/deploy/syncd.env.example`:

- `User=ponify`, `EnvironmentFile=-/etc/ponify/syncd.env`, `ExecStart=/opt/ponify/ponify-syncd serve --addr 127.0.0.1:8787 --db /var/lib/ponify/manifest.db`;
- hardening: `NoNewPrivileges=yes`, `ProtectSystem=strict`, `ProtectHome=yes`, `PrivateTmp=yes`, `PrivateDevices=yes`, `ProtectKernel*`, `RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX`, `RestrictNamespaces=yes`, `LockPersonality=yes`, `UMask=0077`, `ReadWritePaths=/var/lib/ponify`;
- лимиты: `MemoryMax=128M`, `MemoryHigh=96M`, `TasksMax=64`; `Restart=on-failure`, `RestartSec=2s`; логи JSON `slog` в journald (`SyslogIdentifier=ponify-syncd`, смотреть `journalctl -u ponify-syncd -o cat`).
- Каталоги: `/opt/ponify`, `/var/lib/ponify`, `/var/backups/ponify`, `/etc/ponify`; файл БД `0600`.

### 11.3. HTTPS через Caddy (`player.r4r1ty.fun`)

`server/deploy/Caddyfile.player.snippet`:

```caddyfile
player.r4r1ty.fun {
    request_body { max_size 2MB }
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
    log { output stderr; format json }
}
```

- `request_body max_size 2MB` — запас к серверному лимиту 1 MiB; `defer` в `header` обязателен, чтобы удалить `Server`/`Via`/`X-Powered-By`, добавленные Caddy/upstream.
- Caddy на `admin off`: перечитывание конфигурации — `systemctl kill -s USR1 caddy` (fallback — `systemctl restart caddy` в окно низкой нагрузки), перед этим `caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile`.
- DNS: `A player.r4r1ty.fun` → `13.143.234.228`; `AAAA` должен быть пуст (у хоста нет глобального IPv6, иначе LE HTTP-01/клиенты пойдут по IPv6).
- Access-лог Caddy без credentials (не включать `log_credentials`; по умолчанию Caddy редактирует `Authorization`/`Cookie`). Проверка: `curl -sI https://player.r4r1ty.fun/healthz` — HSTS есть, `Server`/`Via`/`X-Powered-By` отсутствуют; `http` → `308` на `https`.

### 11.4. Бэкап и восстановление

- Бинарник: `ponify-syncd backup <dest.db>` (`VACUUM INTO`, консистентно при работающем сервере, `0600`, не перезаписывает файл).
- Скрипт `server/deploy/ponify-backup.sh` (rootless Docker, запуск от `deploy`): `flock` на `$BACKUP_DIR/.ponify-backup.lock`, проверка что контейнер `ponify-syncd` running, чистка stale staging, `docker exec ponify-syncd /opt/ponify/ponify-syncd backup /var/lib/ponify/backups/.staging-<ts>.db --db /var/lib/ponify/manifest.db`, `docker cp`, `chmod 600`, атомарный `mv`, удаление staging, ротация `find ... -mtime +13` (~14 дней). Каталог по умолчанию `/home/deploy/backups/ponify/` (`0700`, можно переопределить `PONIFY_BACKUP_DIR`), имена `ponify-manifest-YYYYMMDD-HHMMSS.db` (при совпадении секунды — суффикс `-<pid>`).
- Systemd user units `server/deploy/ponify-backup.service` и `ponify-backup.timer`: ежедневно `03:30 UTC`, `Persistent=true`, `RandomizedDelaySec=5m`, `DOCKER_HOST=unix:///run/user/1003/docker.sock`, `ExecStart=/bin/bash /home/deploy/apps/ponify/src/deploy/ponify-backup.sh`.

```bash
mkdir -p ~/.config/systemd/user
cp /home/deploy/apps/ponify/src/deploy/ponify-backup.{service,timer} ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now ponify-backup.timer
systemctl --user list-timers --all | grep ponify
```

- **Восстановление** — только при остановленном сервисе (`docker compose down`). Бэкап на хосте `0600` у `deploy`; в контейнере uid 0 = `deploy`, поэтому helper — plain `docker run --user 0:0` без `cap_drop: ALL`: удалить `manifest.db-wal`/`-shm`, скопировать бэкап в `/var/lib/ponify/manifest.db.restore`, `chown 10001:10001`, `chmod 600`, `mv` в `manifest.db`; затем `docker compose up -d` и проверить `ls -ln /var/lib/ponify/manifest.db` (`10001 10001`, `-rw-------`). Проверку восстановления делать на тестовом порту `18087` (`restore-test.db`), не на боевом `18080`; после проверки удалить `restore-test.db*`.

### 11.5. Логи, healthcheck, метрики

- Логи — структурные JSON-строки `slog` в `stderr` (journald в systemd; `docker logs`/`docker compose logs` в Docker), без заголовков авторизации, токенов и тел запросов. Поля `http_request`: `method`, `path`, `status`, `duration_ms`, `device_id`, `client_ip`, `req_bytes`, `resp_bytes`. `http_panic` — panic + stack (ответ `internal_error`, если ещё не отправлен заголовок).
- События: `http_request`, `http_panic`, `rate_limited`, `server_started` (`addr`, `db`, `version`, `rate_limit_*`, `trusted_proxies`), `server_stopping`, `server_stopped`, `shutdown_error`, `token_issued`, `token_revoked`, `token_bootstrapped`, `token_bootstrap_skipped`, `catalog_imported`, `album_completion_imported`, `backup_created`, `catalog_last_ts_future`, `device_touch_error`, `auth_lookup_error`, `health_db_error`, `ops_insert_error`, `ops_query_error`, `snapshot_error`.
- Healthcheck: `GET /healthz` (без авторизации; Docker `HEALTHCHECK`/compose `wget` каждые 30 с, timeout 3 s, retries 3, start_period 10 s). `docker compose ps` → `(healthy)`, `docker inspect --format '{{json .State.Health}}' ponify-syncd`.
- Отдельного Prometheus/метрик-endpoint нет: мониторинг строится на `/healthz` (`max_seq`), JSON-логах (`http_request.status=429/5xx`, `rate_limited`, `duration_ms`) и healthcheck контейнера. Публичный `/healthz` раскрывает `version`/`max_seq`/`protocol`/`features` — осознанный риск теста (можно ограничить Caddy/авторизацией или урезать ответ).

### 11.6. Миграция и откат

- Схема БД при обновлении v1→v2 **не меняется** (payload — JSON в `ops`, у старых треков `album_completion: null`); схема применяется идемпотентно при старте. Перед обновлением — `backup`.
- **Откат на v1 допустим только если в журнале нет операций с `album_completion`**: v1-редьюсер/валидатор отвергает неизвестное поле в сохранённых ops. При наличии v2-операций — либо оставаться на v2, либо восстанавливать бэкап v1 (с потерей v2-операций). Клиенты v2 при откате сервера на v1 автоматически переходят в v1-fallback по `/healthz` без `protocol`.
- Полный откат деплоя: `docker compose down` (volume `ponify-data` сохраняется), удалить user timer `ponify-backup.timer`, каталог `/home/deploy/apps/ponify` (бэкапы `/home/deploy/backups/ponify` не трогать), вернуть Caddyfile из бэкапа (`caddy validate`, `USR1`), сверить контрольные точки. Подробности — `server/README.md` и `docs/spec/04-SERVER-AND-DEPLOY.md`.

## 12. Тестирование и проверка

### 12.1. Go-тесты сервера

```bash
cd server
gofmt -l .
go vet ./...
go build ./...
go test ./...
go test -race ./...
```

Покрытие: `internal/protocol` (валидация `set`/полей/путей/секретов, HLC, редьюсер, векторы v1/v2, `album_completion`, `artwork_url`/`lyrics` и их LWW, разбор `catalog.jsonl`/`album-completion.jsonl`), `internal/store` (токены/ротация/отзыв, идемпотентность `op_id`, пагинация, backup), `internal/api` (healthz/time, auth 401/403/device_id, идемпотентность/атомарность, валидация, 413 Content-Length/chunked, snapshot/delete/restore, include_deleted, кэш снимка, `last_seen_at`, rate limiter 429/Retry-After/IP/device/XFF/eviction), `cmd` (идемпотентный импорт, монотонность ts, отзыв + bootstrap, аргументы CLI).

### 12.2. Python-инструменты

```bash
cd /home/alex/dev/spotik
python3 -m venv tools/.venv && tools/.venv/bin/python -m pip install pytest
tools/.venv/bin/python -m pytest tools/tests -q
# либо: uv run --with pytest pytest tools/tests -q
```

`test_protocol_compat.py` прогоняет чанки `initial-ops-NNN.json`, `sources`/`alt_sources`, `album-completion.jsonl` и тест-векторы v2 через реальный Go-редьюсер (через `go test -overlay`, без изменения `server/`; если `go` недоступен — тест пропускается). `test_build_album_completion.py` — сборка v2-файла, флаги, ULID, реальные данные.

### 12.3. Smoke-проверка локального сервера

```bash
BASE=http://127.0.0.1:8787
curl -s "$BASE/healthz" | jq '{status,version,protocol,features,max_seq}'
curl -s "$BASE/v1/time" | jq .
# 401 без токена
curl -s -o /dev/null -w '%{http_code}\n' "$BASE/v1/snapshot"
# 200 с токеном
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/v1/snapshot?include_deleted=1" | jq '.seq, (.tracks|length)'
# 429: серия запросов без токена на дефолтных лимитах (60/min, burst 20)
for i in $(seq 1 25); do curl -s -o /dev/null -w '%{http_code} ' "$BASE/healthz"; done; echo
# 413: тело > 1 MiB
python3 -c 'print("{\"ops\":[" + " "*1100000 + "]}")' > /tmp/big.json
curl -s -o /dev/null -w '%{http_code}\n' -X POST "$BASE/v1/ops" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' --data-binary @/tmp/big.json
```

### 12.4. E2E-скрипты

- `scripts/e2e.sh` — герметичный E2E (ACCEPT, `PASS=51/FAIL=0`) (только loopback, без внешней сети, рабочие `~/Music`/`~/.config` не трогаются): собирает `ponify-syncd` и `ponify-fetcher` во временный каталог, генерирует фикстуры (20 FLAC + 5 Opus), импортирует подкаталог из 25 треков, запускает эталонный Python-клиент `scripts/e2e_client.py` (2+ устройства). Проверяет: `/healthz` v2; первый синк строго `snapshot?include_deleted=1`; `update`-ops 25 треков; идемпотентный дубль; M3U/wanted; HTTP-рецепт + `ponify-fetcher` + докачку и `update`-цикл; tombstone → trash → restore и свежий клиент без воскрешения; 401/403 revoked/403 device_mismatch/400 atomic/413 (Content-Length и chunked по 3 повтора, полное тело, `Connection: close`)/too_many_ops; офлайн-outbox (код 3 → доставка); 429 `Retry-After` (ip+device bucket) на сервере с малыми лимитами; финальный скан артефактов на утечку токенов/секретов. Артефакты: `artifacts/e2e-<timestamp>-<pid>/` (`report.md`, `server.log`, `checks.tsv`, JSON-сводки). Нужны `go`, `python3`, `ffprobe`/`ffmpeg`/`flac` (для фикстур/проверки аудио — см. `scripts/e2e_fixtures.py`, `tools/verify_audio.py`).
- `scripts/linux-e2e.sh` — живой L3 E2E продакшн-JVM CLI (ACCEPT, `PASS=36/FAIL=0`) (app-image `Ponify`/`ponify-client`): требует собранный app-image (`./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:createDistributable`), `go`, `python3`, `ffmpeg`, `ffprobe`. Покрывает: 2–3 клиента (`linux-a`, `android-b`, свежий `linux-c`), импорт 25 треков, точные per-field клоки через replay `since=0` (`clocks=replayed`), сканирование 25 файлов, M3U, wanted=25 и mock-fetcher, tombstone после grace 2 сканов/24 ч → trash → свежий клиент C не воскрешает, restore из trash, 401 без ретраев/без утечки токена, 429 Retry-After, офлайн-outbox (exit 3) → доставка, статические проверки `app-linux/packaging/systemd/ponify-sync.{service,timer}` и `config.example.json`, запуск CLI из app-image без `java` в `PATH` (dry-run), скан секретов. Артефакты: `artifacts/linux-l3-e2e-<timestamp>/`.
- Векторы: `docs/protocol-test-vectors.json` (v1, 8 кейсов) и `docs/protocol-test-vectors-v2.json` (v2, 11 кейсов) обязательны для Go-сервера и Kotlin-клиентов (Android/Linux JVM-тесты). Сравнение снимка — по значению JSON (порядок ключей не важен), редьюсер обязан быть независим от порядка операций.

## 13. Траблшутинг

| Симптом / ошибка | Причина | Что делать |
|---|---|---|
| `401 unauthorized` (`missing Authorization header` / `invalid token`) | Нет заголовка, неверная схема, токен обрезан/лишний пробел/не тот сервер | Проверить `Authorization: Bearer <token>`, что токен 43 символа base64url и выдан этим сервером (`token list`); не ретраить в цикле; при утечке — `token revoke` + выдать новый. |
| `403 token_revoked` | Устройство отозвано (`token revoke`) | Клиент показывает «токен отозван», не ретраит бесконечно. Выдать новый токен (`token add <device>` ротирует и снимает revoke, либо новое устройство) и обновить secure storage. |
| `403 device_mismatch` | В теле операции передан `device_id`, не совпадающий с токеном | Не передавать `device_id` в `POST /v1/ops` (сервер возьмёт из токена) или синхронизировать конфиг клиента с устройством токена. |
| `429 rate_limited` с `Retry-After` | Превышен IP-bucket (60/min, burst 20) или device-bucket (300/min, burst 60) | Ждать `Retry-After` + jitter, ограничить число ретраев, не дёргать `/healthz`/`/v1/time` в цикле. Проверить лог `rate_limited` (`scope`, `client_ip`, `device_id`). Если все клиенты делят один bucket — проверить, что Caddy передаёт XFF и что gateway-адрес добавлен в `PONIFY_TRUSTED_PROXIES` (точно, после проверки `client_ip` в `http_request`), не включать клиентские сети. |
| `413 payload_too_large` | Тело `POST /v1/ops` >1 MiB (в т.ч. chunked) | Уменьшить батч по числу операций и байтам (≤500 и ≤1 MiB), повторить; одиночную операцию >1 MiB пометить failed/quarantine. Сервер мог ответить `Connection: close` — открыть новое соединение. |
| `400 too_many_ops` / `400 empty_batch` | >500 операций / пустой `ops` | Резать батчи ≤500; не отправлять пустой батч. |
| `400 invalid_json` | Битый JSON, неизвестное поле верхнего уровня, trailing data | Отправлять ровно `{"ops":[...]}`; проверить сериализацию (без комментариев/лишних ключей). |
| `400 invalid_op` в `POST /v1/ops` | Невалидное поле/`set`/`path`/`op_id`/`track_id`/`ts`, секретный ключ, `album_completion` не по правилам, будущий `ts` >5 мин | Смотреть `ops[i]: ...`: `path` — NFC, относительный POSIX, без `..`/`\`/управляющих; `source`/`alt_sources` — убрать ключи с `cookie/token/authorization/password/secret/session/arl`; `ts` — сверить часы через `/v1/time` и отложить ops с future skew; `album_completion` — 5 ключей, `expected_total == len(unique sorted expected_track_ids)`, `album_artist` не пустой/null. Клиенты выделяют невалидную op split-ом и не блокируют остальные. |
| `400 invalid_query` | Неверные `since`/`limit`/`include_deleted` | `since` ≥0, `limit` 1..500, `include_deleted` ∈ `0/1/false/true`. |
| `500 internal_error` (`database error` / `failed to store operations` / ...) | Проблема БД/диска/прав/volume или внутренняя ошибка | Проверить логи `server.log`/journald (`ops_insert_error`, `health_db_error`, `http_panic`), права/владелец volume (`ls -ldn /var/lib/ponify` — `10001 10001`), свободное место; при повреждении — восстановить из бэкапа. Повторять с backoff. |
| Клиент ожидает v2, а сервер старый (или наоборот) | `/healthz` без `protocol`/`features` (v1) или v2-клиент шлёт `album_completion` на v1 | Проверить `/healthz`; при `protocol < 2` клиент обязан не отправлять v2-поля и работать в v1-fallback; v1-клиент должен игнорировать неизвестные поля (`ignoreUnknownKeys`). |
| `502 Bad Gateway` / `504` на `player.r4r1ty.fun` | Caddy жив, но upstream `127.0.0.1:18080` недоступен/контейнер не запущен/порт занят | `systemctl is-active caddy`, `journalctl -u caddy -n 50`, `docker compose ps`, `curl -fsS http://127.0.0.1:18080/healthz`; поднять контейнер, проверить `127.0.0.1:18080:8787`, `docker compose logs --tail=100 ponify-syncd`; при сломанном Caddyfile — восстановить из бэкапа, `caddy validate`, `systemctl kill -s USR1 caddy`. |
| Контейнер не стартует / `permission denied` на `/var/lib/ponify` | Volume создан/восстановлен с владельцем не `10001:10001` (rootless uid-маппинг) | One-shot chown через plain `docker run --user 0:0` **без** `cap_drop: ALL` (см. §11.1); проверить `docker exec ponify-syncd id`, `ls -ldn /var/lib/ponify /var/lib/ponify/backups`, `touch` тест; bind-каталог не использовать без chown в subuid. |
| `backup destination exists` | `backup` не перезаписывает файл, имя уже занято | Использовать уникальное имя с датой/временем/pid; в скрипте `ponify-backup.sh` коллизия секунды обрабатывается суффиксом `-<pid>`. Проверить `PONIFY_BACKUP_DIR`, `flock`/права каталога `0700`, `DOCKER_HOST` user-юнита. |
| Токен попал в лог/артефакт | Печать `$TOKEN`, включён `log_credentials` в Caddy или логирование заголовков | Немедленно `token revoke` + новый токен, почистить логи/артефакты, не включать `log_credentials` в Caddy, не логировать `Authorization`/тела; на клиентах — редактирование заголовка и запрет записи токена в plaintext/БД/конфиг. |
| `catalog_last_ts_future` в логе | В БД есть legacy `catalog`-операции с `ts` в будущем | Это предупреждение; импорт продолжает монотонную цепочку `last+1ms`. Проверить часы/исторические данные; `MaxFutureSkew` к импорту не применяется. |
