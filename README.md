<p align="center">
  <a href="https://r4r1ty-tech.github.io/spotik/">
    <img src="docs/assets/banner.svg" alt="Spotik — self-hosted синхронизация музыки: твоя музыка, твои устройства, в облаке только манифест" width="100%">
  </a>
</p>

<h1 align="center">Spotik</h1>

<p align="center">
  <b>Твоя музыка. Твои устройства. В облаке — только манифест.</b><br>
  Self-hosted замена Spotify для связки Linux (Fedora/niri) + Android (Pixel): аудио лежит локально,
  сервер синхронизирует только метаданные и журнал операций.
</p>

<p align="center">
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-1f8f5f?style=for-the-badge&labelColor=0b1a13"></a>
  <img alt="Go 1.27" src="https://img.shields.io/badge/Go-1.27-1f8f5f?style=for-the-badge&labelColor=0b1a13&logo=go&logoColor=white">
  <img alt="Protocol v2" src="https://img.shields.io/badge/protocol-v2-1f8f5f?style=for-the-badge&labelColor=0b1a13">
  <img alt="SQLite" src="https://img.shields.io/badge/SQLite-pure%20Go-1f8f5f?style=for-the-badge&labelColor=0b1a13&logo=sqlite&logoColor=white">
  <img alt="Tests" src="https://img.shields.io/badge/tests-go%20test%20%2B%2096%20pytest-1f8f5f?style=for-the-badge&labelColor=0b1a13">
  <img alt="Clients" src="https://img.shields.io/badge/clients-Android%20%C2%B7%20Linux-1f8f5f?style=for-the-badge&labelColor=0b1a13&logo=android&logoColor=white">
</p>

<p align="center">
  <a href="https://r4r1ty-tech.github.io/spotik/"><b>Сайт проекта</b></a> ·
  <a href="#проект-spotik">Три репозитория</a> ·
  <a href="#архитектура">Архитектура</a> ·
  <a href="#api">API</a> ·
  <a href="#быстрый-старт">Быстрый старт</a> ·
  <a href="docs/protocol.md">Протокол</a> ·
  <a href="docs/spec/README.md">Спецификация</a>
</p>

---

**Spotik** — это личная музыкальная инфраструктура без облачного стриминга и подписок. На VDS стоит лёгкий
сервер `spotik-syncd` (Go + SQLite), который хранит только **манифест медиатеки** и **append-only журнал
операций** — без аудио. Музыка (FLAC/Opus) лежит на ноутбуке и телефоне; устройства обмениваются изменениями
через HTTPS, разрешают конфликты через HLC и LWW, а недостающие треки каждое устройство докачивает
самостоятельно по рецептам источников (`torrent`, `youtube`, `soundcloud`, `soulseek`, `http`).

В этом репозитории — **серверная часть**: `spotik-syncd`, фетчер `spotik-fetcher`, Python-инструменты,
E2E-контур, протокол, тест-векторы, спецификация и каталог из 1745 треков.

## Почему Spotik

- **Аудио — только у тебя.** На сервере нет ни одного аудиофайла: только `ops` и материализованный снимок.
  Диск VDS занимает база на килобайты–мегабайты, а не медиатека на десятки гигабайт.
- **Синхронизация без блокировок и «последний перезаписал всё».** Каждое поле трека имеет собственного
  победителя по `(ts, device_id, op_id)`; HLC-время монотонно на устройстве, редьюсер детерминирован и
  не зависит от порядка применения операций.
- **Надёжная доставка.** `seq`-курсор для инкрементальной подписки, идемпотентность по `op_id`, tombstone'ы
  и обязательный `GET /v1/snapshot?include_deleted=1` при первом синке, чтобы локальный сканер не воскресил
  удалённые треки.
- **Докачка на месте.** Недостающее устройство качает само: `spotik-fetcher` (Linux) и встроенный загрузчик
  в APK (Android) понимают рецепты `source`/`alt_sources`, проверяют формат, длительность и `sha256`.
- **Один протокол — три платформы.** Go-сервер и клиенты на Kotlin/JVM (Android и Linux) проходят одни и те же
  тест-векторы v1 (8 кейсов) и v2 (11 кейсов); Rust-редьюсер — резервный.
- **Безопасность и предсказуемость по умолчанию.** Bearer-токены (в БД только SHA-256, сравнение constant-time),
  HTTPS за Caddy или Tailscale, rate limiting `429 + Retry-After`, лимиты `1 MiB / 500 ops`, bounded drain
  для `413`, структурные JSON-логи без токенов и тел запросов.

## Проект Spotik

Все части проекта живут в трёх репозиториях и сходятся на странице
**[r4r1ty-tech.github.io/spotik](https://r4r1ty-tech.github.io/spotik/)**:

| Репозиторий | Роль | Стек | Лицензия |
|---|---|---|---|
| **[r4r1ty-tech/spotik](https://github.com/r4r1ty-tech/spotik)** — этот репозиторий | Сервер `spotik-syncd`, фетчер `spotik-fetcher`, инструменты, протокол, спецификация, каталог и E2E | Go 1.27, SQLite (`modernc.org/sqlite`), Python 3.11+ | **MIT** (оригинальный код) |
| **[r4r1ty-tech/r4r1ty-player](https://github.com/r4r1ty-tech/r4r1ty-player)** | Android-клиент `r4r1ty.player` — форк PixelPlayer: M3E-плеер, синк, скан, докачка в APK | Kotlin, Jetpack Compose, Material 3 Expressive, Room, OkHttp, Media3 | **GPL-3.0-or-later** (форк, `LICENSE`/`NOTICE` сохранены) |
| **[r4r1ty-tech/spotik-linux](https://github.com/r4r1ty-tech/spotik-linux)** | Linux-клиент Spotik Linux — форк Rustify: M3E-тема, `spotik-core`, `spotik-fetcher`, MPRIS | Kotlin/CMP, Rust, Material 3 Expressive | **GPL-3.0-only** (форк, `LICENSE`/`NOTICE`/`THIRD-PARTY-NOTICES` сохранены) |

```text
                         ┌──────────────────────────────┐
                         │        VDS · spotik-syncd    │
                         │  Go 1.27 + SQLite, один bin  │
                         │  op-log · HLC · LWW · seq    │
                         │  только манифест, БЕЗ аудио  │
                         └───────────┬──────────┬───────┘
                     HTTPS + Bearer  │          │  HTTPS + Bearer
                    ┌────────────────┘          └────────────────┐
        ┌───────────▼───────────┐                  ┌──────────────▼─────────┐
        │  Linux · Spotik Linux │                  │  Android · r4r1ty.player│
        │  Rustify fork         │                  │  PixelPlayer fork       │
        │  ~/Music/Spotik       │                  │  Music/Spotik           │
        │  + spotik-fetcher     │                  │  + докачка в APK        │
        └───────────┬───────────┘                  └──────────────┬─────────┘
                    └──────────────► источники аудио ◄─────────────┘
                           torrent · YouTube · Soulseek · HTTP
```

Подробнее — [docs/ADR-0003-pixelplayer.md](docs/ADR-0003-pixelplayer.md),
[docs/ADR-0004-linux-player.md](docs/ADR-0004-linux-player.md) и
[ARCHITECTURE.md](ARCHITECTURE.md).

## Архитектура

<p align="center">
  <img src="docs/assets/architecture.svg" alt="Архитектура Spotik: Spotik Linux и r4r1ty.player синхронизируются с spotik-syncd через HTTPS; аудио локально и докачивается из источников" width="100%">
</p>

```mermaid
sequenceDiagram
    autonumber
    participant L as Spotik Linux
    participant S as spotik-syncd (VDS)
    participant A as r4r1ty.player (Android)
    L->>S: GET /v1/snapshot?include_deleted=1
    S-->>L: seq + все треки, включая tombstone
    L->>S: POST /v1/ops (outbox: HLC ts, op_id, set)
    S-->>L: accepted / duplicates, max_seq
    A->>S: GET /v1/ops?since=<seq>&limit=500
    S-->>A: новые операции
    A->>A: редьюсер → чего не хватает локально
    Note over L,A: аудио через сервер не идёт — каждое устройство качает само по рецепту source / alt_sources
```

**Принцип:** сервер — единственный источник истины по метаданным; аудио — у устройств; источник аудио —
рецепт `source`/`alt_sources` на каждом устройстве.

## Компоненты

| Путь | Что внутри |
|---|---|
| [`server/`](server/README.md) | **`spotik-syncd` 0.2.0** — Go 1.27 + SQLite (`modernc.org/sqlite`, pure Go, без cgo), один бинарник: HTTP API, op-log, HLC/LWW-редьюсер, токены, rate limiter, импорт каталога и `album_completion`, бэкап, Docker/systemd-деплой |
| [`fetcher/`](fetcher/README.md) | **`spotik-fetcher`** — Go-исполнитель рецептов (`torrent` → qBittorrent Web API, `youtube`/`soundcloud` → yt-dlp, `soulseek` → slskd/manual, `http` → Range), проверка аудио (`ffprobe`, `flac -t`, полное декодирование, длительность ±3000 мс, `sha256`), state-очередь, `flock`, systemd-юниты; чистый stdlib, `CGO_ENABLED=0` |
| [`tools/`](tools/README.md) | Python-инструменты (только stdlib): `build_catalog.py`, `build_manifest.py --sources`, `build_album_completion.py`, `m3u.py`, `verify_audio.py`; 96 тестов `pytest` |
| [`docs/`](docs/spec/README.md) | [протокол](docs/protocol.md) v1/v2 и тест-векторы ([v1](docs/protocol-test-vectors.json), [v2](docs/protocol-test-vectors-v2.json)), ADR-0002/0003/0004, планы интеграции Android/Linux, сборник ТЗ [`docs/spec/`](docs/spec/README.md) |
| [`scripts/`](scripts/e2e.sh) | bootstrap окружения, герметичный E2E `e2e.sh` (сервер + 2 клиента), `android-test.sh`, `linux-e2e.sh` |
| [`catalog.jsonl`](catalog.jsonl), [`album-completion.jsonl`](album-completion.jsonl) | Каталог из **1745 треков** (168 алиасов у 151 трека, 99 `top_rank`) и данные v2 `album_completion` (42 альбома: 292 `update` + 124 `add` = 416 записей) |
| [`sources/`](SOURCES.md), [`sources.jsonl`](sources.jsonl) | Карта источников: `sources/sources.jsonl`, `coverage.json`, скрипты пересборки; 1484 YouTube-рецепта, 113 торрент-рецептов, 1919 `alt_sources` |
| [`ARCHITECTURE.md`](ARCHITECTURE.md), [`RESEARCH.md`](RESEARCH.md), [`SOURCES.md`](SOURCES.md), [`TORRENTS.md`](TORRENTS.md) | Архитектура, исследование, карта источников и торрент-пайплайн |

## Сервер `spotik-syncd`

Тонкий сервис синхронизации: **Go 1.27 + SQLite**, один статический бинарник, без внешних сервисов.
Версия **0.2.0**, протокол **v2** (`protocol: 2`, feature `album_completion`) с полной обратной
совместимостью с v1.

| Возможность | Как реализовано |
|---|---|
| **Op-log + LWW HLC** | Append-only журнал `ops`; для каждого поля трека хранится победитель `(ts, device_id, op_id)`. `ts` — HLC-формат `YYYY-MM-DDTHH:MM:SS.mmmZ`; `GET /v1/time` синхронизирует часы; защита от будущего `MaxFutureSkew = 5m` в HTTP-слое. Редьюсер не зависит от порядка операций |
| **Доставка по `seq`** | `seq` — монотонный AUTOINCREMENT; `GET /v1/ops?since=<seq>&limit=<n>` отдаёт `ops`, `next_seq`, `has_more`; клиент сохраняет курсор в одной транзакции с применением операций |
| **Идемпотентность `op_id`** | `POST /v1/ops` принимает батч ≤500 операций; уже известные `op_id` возвращаются в `duplicates` и не меняют журнал; батч валидируется целиком и пишется одной транзакцией |
| **Снимок и кэш** | `GET /v1/snapshot` / `/v1/tracks` — материализованный снимок (`tracks` отсортированы по `id`, `seq` консистентен в read-транзакции), кэшируется в памяти по `max_seq` и пересчитывается только при новых операциях |
| **Tombstone и первый синк** | `delete`/`restore` через `deleted`/`deleted_at`; `include_deleted=1` отдаёт tombstone'ы. Первый синк клиента: `snapshot?include_deleted=1` → далее `ops?since=<seq>` |
| **Протокол v2: `album_completion`** | Nullable-поле `{album, album_artist, complete, expected_total, expected_track_ids}` (ровно 5 ключей, фиксированный порядок, `len(expected_track_ids) == expected_total`), участвует в LWW как единый скаляр, `null` очищает; `POST /v1/ops` и `import-album-completion`; схема БД не меняется |
| **Токены и доступ** | `token add <device_id>` — 32 случайных байта base64url, печатается один раз; в БД только `sha256(token)` hex, сравнение constant-time; `device_id` всегда из токена (`403 device_mismatch`), отзыв (`403 token_revoked`), bootstrap-токены из файла/строки, права БД `0600` |
| **Rate limiting** | In-memory token bucket: неавторизованные **60 req/min** (burst 20) на IP, авторизованные **300 req/min** (burst 60) на `device_id`; `429 rate_limited` + `Retry-After` + `X-RateLimit-*`, приоритетнее 401/403; `X-Forwarded-For` только от доверенных прокси (по умолчанию loopback), разбор справа налево; bounded LRU ≤10 000 bucket'ов |
| **Лимиты и `413`** | Тело `POST /v1/ops` ≤ **1 MiB**, батч ≤ **500** ops; `413 payload_too_large` с ограниченным drain до `4×MaxBodyBytes` и/или `Connection: close`, поддержка chunked, стабильно без RST |
| **Валидация** | Строгий JSON (неизвестные поля и trailing data запрещены), `path` — POSIX-относительный в Unicode NFC, запрет секретных ключей в `source`/`alt_sources` (`cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl`), канонизация `contexts`/`aliases`/`alt_sources` |
| **Импорт каталога** | `import-catalog` (строго v1) и `import-album-completion` (v2): детерминированные `op_id = <prefix>:<track_id>:<sha256(set)[:16]>`, монотонный `ts` цепочки `catalog`, идемпотентный повторный импорт (`duplicates`, `accepted: 0`), валидация файла до записи |
| **Бэкап и restore** | `spotik-syncd backup <dest.db>` — `VACUUM INTO` через временный файл, fsync и атомарную публикацию `os.Link` (`0600`, не перезаписывает существующий); timer/скрипт ротации на 14 дней |
| **Логи без секретов** | Структурный JSON в stderr/journald: `http_request` (метод, путь, статус, длительность, `device_id`, `client_ip`, байты), `rate_limited`, события жизненного цикла; без заголовков авторизации, токенов и тел запросов |
| **E2E-контур** | `scripts/e2e.sh` — герметичный сценарий «сервер + 2 клиента»: 25 треков (20 FLAC + 5 Opus), `include_deleted=1`, докачка реальным `spotik-fetcher` по HTTP-рецепту, tombstone/restore, свежий клиент, M3U/`wanted`, 401/403/400/413/429, офлайн-outbox, сигналы 130/143 — **PASS=51 / FAIL=0** |

## API

Все ответы — `application/json; charset=utf-8`. Bearer-токен нужен для всех `/v1/*`, кроме `GET /v1/time`;
`GET /healthz` — вне `/v1` и без авторизации.

| Метод | Путь | Авторизация | Назначение |
|---|---|---|---|
| `GET` | `/healthz` | нет | `{status, version, max_seq, protocol: 2, features: ["album_completion"]}` |
| `GET` | `/v1/time` | нет | `{time, unix_ms}` — серверное время для HLC |
| `POST` | `/v1/ops` | Bearer | Батч операций (1..500, ≤1 MiB): `{accepted, duplicates, max_seq}`; `set`: `add` / `update` / `delete` / `restore` |
| `GET` | `/v1/ops?since=<seq>&limit=<n>` | Bearer | Операции с `seq > since` (limit 1..500, по умолчанию 500): `{ops, next_seq, has_more}` |
| `GET` | `/v1/snapshot?include_deleted=0\|1` | Bearer | Материализованный снимок `{seq, tracks}`; `include_deleted=1` — с tombstone'ами |
| `GET` | `/v1/tracks?include_deleted=0\|1` | Bearer | Синоним `/v1/snapshot` для отладки |

Ошибки единообразны: `{"error":{"code":"invalid_op","message":"..."}}` — коды `unauthorized` (401),
`token_revoked` / `device_mismatch` (403), `invalid_json` / `empty_batch` / `too_many_ops` / `invalid_op` /
`invalid_query` (400), `payload_too_large` (413), `rate_limited` (429), `method_not_allowed` (405),
`not_found` (404), `internal_error` (500).

```bash
BASE=http://127.0.0.1:8787
TOKEN='...'  # из spotik-syncd token add linux-laptop

# без авторизации
curl -s "$BASE/healthz"
curl -s "$BASE/v1/time"

# добавить операцию (add)
curl -s -X POST "$BASE/v1/ops" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"ops":[{
    "op_id":"op-20261229-0001",
    "track_id":"trk_TEST00000001",
    "ts":"2026-12-29T12:00:00.123Z",
    "set":{"add":{
      "isrc":"TEST00000001","title":"Track One","artists":["Artist A"],
      "album":"Album","duration_ms":180000,
      "path":"Artist A/Album/01 - Track One.flac","format":"flac",
      "sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "size_bytes":12345678
    }}
  }]}'

# tombstone и restore
curl -s -X POST "$BASE/v1/ops" -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"ops":[{"op_id":"op-del-1","track_id":"trk_TEST00000001","ts":"2026-12-29T12:00:01.000Z","set":{"deleted":true}}]}'
curl -s -X POST "$BASE/v1/ops" -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"ops":[{"op_id":"op-res-1","track_id":"trk_TEST00000001","ts":"2026-12-29T12:00:02.000Z","set":{"restore":true}}]}'

# изменения и снимок
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/v1/ops?since=0&limit=500"
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/v1/snapshot?include_deleted=1" | jq '.seq, (.tracks|length)'
```

Полный контракт (формат `set`, HLC, конфликты, коды ошибок, XFF, v2 `album_completion`) —
в [docs/protocol.md](docs/protocol.md).

## Быстрый старт

Нужны Go 1.27+, Python 3.11+ (для инструментов) и SQLite не нужен — драйвер pure Go.

### Сервер

```bash
cd server
go test ./...            # + go test -race ./...
go build -o /tmp/spotik-syncd ./cmd/spotik-syncd

DB=/tmp/spotik-manifest.db
rm -f "$DB" "$DB-wal" "$DB-shm"

/tmp/spotik-syncd import-catalog ../catalog.jsonl --db "$DB"
/tmp/spotik-syncd import-album-completion ../album-completion.jsonl --db "$DB"
TOKEN=$(/tmp/spotik-syncd token add linux-laptop --db "$DB")

/tmp/spotik-syncd serve --addr 127.0.0.1:8787 --db "$DB"
# в другом терминале:
curl -s http://127.0.0.1:8787/healthz
# {"status":"ok","version":"0.2.0","max_seq":1745,"protocol":2,"features":["album_completion"]}
```

CLI: `serve`, `token add|list|revoke`, `import-catalog`, `import-album-completion`, `backup`, `--version`.
Основные флаги `serve`: `--addr`, `--db`, `--tokens FILE|dev=token,...`, `--rate-limit-unauth-per-min`,
`--rate-limit-device-per-min`, `--rate-limit-burst`, `--rate-limit-unauth-burst`,
`--rate-limit-device-burst`, `--trusted-proxies`. Есть env-аналоги `SPOTIK_*`.
Деплой: [systemd-юнит](server/deploy/spotik-syncd.service), [Dockerfile](server/Dockerfile),
[docker-compose.yml](server/docker-compose.yml), [Caddyfile-сниппет](server/deploy/Caddyfile.player.snippet),
[бэкап-таймер](server/deploy/spotik-backup.timer) (подробности — в [server/README.md](server/README.md)).

### Фетчер, инструменты, E2E

```bash
# фетчер (чистый stdlib, статический бинарник)
cd fetcher
go test ./...
go build -o ~/bin/spotik-fetcher ./cmd/spotik-fetcher

# инструменты: 96 pytest
python3 -m venv tools/.venv && tools/.venv/bin/pip install pytest
tools/.venv/bin/python -m pytest tools/tests -q

# герметичный E2E: сервер + 2 клиента, ~40 с, PASS=51/FAIL=0
scripts/e2e.sh
```

Пример запуска фетчера против сервера:

```bash
spotik-fetcher sync --server http://127.0.0.1:8787 --token "$TOKEN" \
  --library ~/Music/Spotik --incoming ~/Downloads/spotik/incoming \
  --state ~/.local/state/spotik-fetcher/state.json --limit 20
```

## Структура репозитория

```text
spotik/
├── server/                 # spotik-syncd 0.2.0: Go 1.27 + SQLite
│   ├── cmd/spotik-syncd/   # CLI: serve, token, import-*, backup
│   ├── internal/api/       # HTTP API, auth, rate limiter, 413 drain
│   ├── internal/protocol/  # типы, валидация, HLC, редьюсер, catalog
│   ├── internal/store/     # SQLite: ops, tokens, snapshot, backup
│   ├── deploy/             # systemd, Caddyfile, backup timer, env
│   └── Dockerfile, docker-compose.yml
├── fetcher/                # spotik-fetcher: Go-исполнитель рецептов
│   ├── cmd/spotik-fetcher/
│   ├── internal/{engine,executors,verify,importer,state,qbit,...}
│   └── deploy/             # config.example.json, systemd unit/timer
├── tools/                  # Python: каталог, манифест, v2, M3U, аудио
├── docs/
│   ├── protocol.md         # протокол v1/v2 (источник истины по API)
│   ├── protocol-test-vectors*.json
│   ├── ADR-000{2,3,4}-*.md # решения по базе, Android, Linux
│   ├── spec/               # сборник ТЗ: 01-PRODUCT … 10-OPEN-QUESTIONS
│   └── assets/             # banner.svg, architecture.svg, favicon.svg, site CSS
├── scripts/                # e2e.sh, android-test.sh, linux-e2e.sh, bootstrap
├── sources/                # карта источников: sources.jsonl, coverage.json, скрипты
├── catalog.jsonl           # 1745 треков
├── album-completion.jsonl  # v2: 42 альбома, 416 записей
└── ARCHITECTURE.md, RESEARCH.md, SOURCES.md, TORRENTS.md, README.md, LICENSE
```

## Документация

- **[docs/spec/README.md](docs/spec/README.md)** — единая точка входа: статусы, быстрый старт, глоссарий,
  карта документов.
- **[docs/protocol.md](docs/protocol.md)** — протокол синхронизации v1/v2, API, редьюсер, лимиты, rate limit,
  импорт каталога и `album_completion`.
- **[docs/protocol-test-vectors.json](docs/protocol-test-vectors.json)** (v1, 8 кейсов) и
  **[docs/protocol-test-vectors-v2.json](docs/protocol-test-vectors-v2.json)** (v2, 11 кейсов) — обязательные
  тест-векторы для Go-сервера и Kotlin/JVM-клиентов.
- **[ARCHITECTURE.md](ARCHITECTURE.md)** — архитектура и план разработки; **[RESEARCH.md](RESEARCH.md)** —
  исследование; **[SOURCES.md](SOURCES.md)** и **[TORRENTS.md](TORRENTS.md)** — источники и торрент-пайплайн.
- **Компонентные README:** [server/README.md](server/README.md), [fetcher/README.md](fetcher/README.md),
  [tools/README.md](tools/README.md).
- **Сборник ТЗ:** [01-PRODUCT](docs/spec/01-PRODUCT.md), [02-DECISIONS](docs/spec/02-DECISIONS.md),
  [03-DATA-AND-SYNC](docs/spec/03-DATA-AND-SYNC.md), [04-SERVER-AND-DEPLOY](docs/spec/04-SERVER-AND-DEPLOY.md),
  [05-ANDROID-APP](docs/spec/05-ANDROID-APP.md), [06-LINUX-APP](docs/spec/06-LINUX-APP.md),
  [07-DOWNLOAD-AND-SOURCES](docs/spec/07-DOWNLOAD-AND-SOURCES.md),
  [08-DEV-WORKFLOW](docs/spec/08-DEV-WORKFLOW.md),
  [09-ROADMAP-AND-TASKS](docs/spec/09-ROADMAP-AND-TASKS.md),
  [10-OPEN-QUESTIONS](docs/spec/10-OPEN-QUESTIONS.md), [CHANGELOG](docs/spec/CHANGELOG.md).
- **ADR:** [ADR-0002 (история, Linthra)](docs/ADR-0002-app-base.md),
  [ADR-0003 (PixelPlayer)](docs/ADR-0003-pixelplayer.md),
  [ADR-0004 (Rustify)](docs/ADR-0004-linux-player.md).

## Статус и дорожная карта

Активная разработка, срез на **2026-12-30**. Статусы честные: `pending` не считается `accepted`.

| Направление | Статус |
|---|---|
| Сервер `spotik-syncd` 0.2.0 | **Готово и принято:** op-log/HLC/LWW, API, токены, rate limit, фикс 413, v2 `album_completion`, `import-album-completion`, backup, Docker/systemd-деплой |
| Фетчер `spotik-fetcher` | **Код принят:** рецепты torrent/YouTube/SoundCloud/Soulseek/HTTP, проверка аудио, state, qBittorrent-очередь, systemd; живой E2E с реальными аккаунтами — открыт |
| Инструменты и каталог | **Готово:** 1745 треков, карта источников, `--sources`, v2 (42 альбома / 416 записей), 96 pytest |
| Герметичный E2E | **Принят:** `scripts/e2e.sh`, PASS=51 / FAIL=0, ~39–44 с |
| Android · `r4r1ty.player` | **P0 принят**, P1–P4 на финальной приёмке, P5–P6 в работе; P7–P8 (докачка в APK) и P9 не начаты |
| Linux · Spotik Linux | **P0 принят**, L2 (тема/дизайн) в работе; дальше UI, M3U, fetcher bridge, systemd/E2E, prod `spotik-core` |
| Деплой на VDS | **Открыт:** `glebprod` + rootless Docker + Caddy `player.r4r1ty.fun`, O9 — окно/согласие; живой E2E на устройствах — после деплоя |

Подробная дорожная карта — [docs/spec/09-ROADMAP-AND-TASKS.md](docs/spec/09-ROADMAP-AND-TASKS.md),
открытые вопросы — [docs/spec/10-OPEN-QUESTIONS.md](docs/spec/10-OPEN-QUESTIONS.md).

## Лицензия и атрибуция

Оригинальный код этого репозитория (`server/`, `fetcher/`, `tools/`, `scripts/`, документация) распространяется
под лицензией **[MIT](LICENSE)**.

Клиентские приложения — отдельные репозитории-форки со своими лицензиями и сохранённой атрибуцией апстримов:

- **[r4r1ty-player](https://github.com/r4r1ty-tech/r4r1ty-player)** — форк
  [PixelPlayer](https://github.com/PixelPlayerHQ/PixelPlayer), лицензия **GPL-3.0-or-later**;
  `LICENSE` и `NOTICE` сохранены в репозитории форка.
- **[spotik-linux](https://github.com/r4r1ty-tech/spotik-linux)** — форк
  [Rustify](https://github.com/PabloSoage/Rustify), лицензия **GPL-3.0-only**;
  `LICENSE`, `NOTICE` и `THIRD-PARTY-NOTICES` сохранены в репозитории форка.

---

<p align="center">
  <a href="https://github.com/r4r1ty-tech/spotik">GitHub</a> ·
  <a href="https://r4r1ty-tech.github.io/spotik/">Сайт проекта</a> ·
  <a href="docs/spec/README.md">Документация</a> ·
  <a href="LICENSE">MIT</a>
</p>
