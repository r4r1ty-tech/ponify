<p align="center">
  <a href="https://r4r1ty-tech.github.io/ponify/">
    <img src="docs/assets/banner.png" alt="Ponify — сервер синхронизации манифеста и инструменты; на сервере только метаданные, аудио локально" width="100%">
  </a>
</p>

<h1 align="center">Ponify</h1>

<p align="center">
  <b>Сервер синхронизации манифеста · протокол · фетчер · инструменты</b>
</p>

<p align="center">
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-1DB954?style=for-the-badge&labelColor=07140d"></a>
  <img alt="ponify-syncd" src="https://img.shields.io/badge/ponify--syncd-0.2.0-1DB954?style=for-the-badge&labelColor=07140d">
  <img alt="Go 1.27" src="https://img.shields.io/badge/Go-1.27-1DB954?style=for-the-badge&labelColor=07140d&logo=go&logoColor=white">
  <img alt="Protocol v2" src="https://img.shields.io/badge/protocol-v2%20%C2%B7%20album__completion-1DB954?style=for-the-badge&labelColor=07140d">
  <img alt="SQLite" src="https://img.shields.io/badge/SQLite-pure%20Go-1DB954?style=for-the-badge&labelColor=07140d&logo=sqlite&logoColor=white">
  <img alt="Mascot" src="https://img.shields.io/badge/mascot-unicorn%20Ponify-6C4FF5?style=for-the-badge&labelColor=07140d">
</p>

<p align="center">
  <a href="https://r4r1ty-tech.github.io/ponify/"><b>Сайт проекта</b></a> ·
  <a href="#repos">Три репо</a> ·
  <a href="#protocol">Протокол v1/v2</a> ·
  <a href="#api">API</a> ·
  <a href="#быстрый-старт">Быстрый старт</a> ·
  <a href="#status">Статусы</a> ·
  <a href="docs/API.md">Документация API</a>
</p>

> ## Что это за репозиторий
>
> **Ponify — self-hosted замена Spotify: сервер синхронизации манифеста `ponify-syncd` (Go + SQLite) и инструменты.**
> **На сервере хранится только манифест и журнал операций — аудиофайлов на сервере нет.**
>
> Здесь живут сам сервер `ponify-syncd 0.2.0`, исполнитель рецептов `ponify-fetcher`, Python-инструменты каталога,
> контракт протокола и HTTP API, тест-векторы, E2E-скрипты и спецификация. Клиентские плееры вынесены в отдельные
> репозитории (ссылки ниже). Проект ранее назывался **Spotik**; старые внутренние имена вроде ветки `spotik` или пакетов
> в форках относятся к истории кода, а не к бренду.

---

## Принцип работы (коротко)

1. **Сервер — источник истины только по метаданным.** `ponify-syncd` принимает операции (`add` / `update` / `delete` / `restore`) и отдаёт журнал `ops` и материализованный снимок `tracks`.
2. **Аудио лежит локально на устройствах.** Музыка и обложки никогда не загружаются на `ponify-syncd`.
3. **Каждое устройство докачивает недостающее само** — по рецептам `source` / `alt_sources` из манифеста (HTTP, YouTube, SoundCloud, torrent, Soulseek), сверяя `sha256`, формат и длительность (±3 с).

<p align="center">
  <img src="docs/assets/architecture.png" alt="Схема Ponify: клиенты обмениваются операциями манифеста с ponify-syncd по HTTPS, а аудио получают напрямую из источников" width="100%">
</p>

---

<a id="repos"></a>

## Связанные репозитории

Проект состоит из трёх независимых репозиториев. **Этот — серверный и протокольный.**

| Репозиторий | Роль | Стек · лицензия |
|---|---|---|
| **[r4r1ty-tech/ponify](https://github.com/r4r1ty-tech/ponify)** (этот) | Сервер синхронизации манифеста **`ponify-syncd`**, фетчер **`ponify-fetcher`**, CLI/инструменты, протокол, API и документация | Go 1.27 + SQLite · **MIT** |
| **[r4r1ty-tech/ponify-player](https://github.com/r4r1ty-tech/ponify-player)** | **Android-клиент** Ponify (`fun.r4r1ty.ponify`) — плеер и синхронизация на телефоне · [описание клиента](https://github.com/r4r1ty-tech/ponify-player/blob/spotik/README.PONIFY.md) | Форк **PixelPlayer** · GPL-3.0-or-later |
| **[r4r1ty-tech/ponify-linux](https://github.com/r4r1ty-tech/ponify-linux)** | **Linux-клиент** Ponify (`fun.r4r1ty.ponify`) — десктопный плеер и синхронизация на компьютере · [описание клиента](https://github.com/r4r1ty-tech/ponify-linux/blob/spotik/README.PONIFY.md) | Форк **Rustify** · GPL-3.0-only |

> Как именно клиенты сканируют папки и качают аудио — описано в их собственных README по ссылкам выше и кратко в сводке [docs/CLIENTS.md](docs/CLIENTS.md) (а также в разделе скриншотов на [сайте проекта](https://r4r1ty-tech.github.io/ponify/#screenshots)).

---

## Что лежит в этом репозитории

| Путь | Назначение |
|---|---|
| [`server/`](server/README.md) | **`ponify-syncd` 0.2.0** — Go 1.27 + SQLite (`modernc.org/sqlite`, pure Go, без cgo), один статический бинарник: HTTP API, op-log, HLC/LWW-редьюсер, токены, rate limiter, импорт каталога и `album_completion`, бэкап, Docker / systemd / Caddy-файлы |
| [`fetcher/`](fetcher/README.md) | **`ponify-fetcher`** — исполнитель рецептов источников на чистой stdlib Go (`CGO_ENABLED=0`): `torrent` (qBittorrent Web API), `youtube`/`soundcloud` (yt-dlp), `http` (Range/416), политика `soulseek`/manual; проверка `ffprobe` / `flac -t` / декодирование / длительность ±3000 мс / `sha256` |
| [`tools/`](tools/README.md) | Python-инструменты (только stdlib): сборка каталога, манифеста и карты источников, `album_completion`, M3U, проверка аудио — **96 тестов pytest** |
| [`docs/`](docs/spec/README.md) | [docs/API.md](docs/API.md) (HTTP API), [протокол](docs/protocol.md) и тест-векторы v1/v2, [сводка клиентов](docs/CLIENTS.md), ADR, сборник ТЗ, статика сайта |
| [`scripts/`](scripts/e2e.sh) | Герметичный E2E `e2e.sh` (сервер + 2 клиента), `linux-e2e.sh`, `android-test.sh`, bootstrap |
| [`catalog.jsonl`](catalog.jsonl), [`album-completion.jsonl`](album-completion.jsonl) | Каталог **1745 треков** и v2-данные комплектности **42 альбомов** (416 записей: 292 `update` + 124 `add`) |

---

<a id="protocol"></a>

## Протокол v1/v2 — ключевые правила

| Механизм | Контракт |
|---|---|
| **Версионирование (`protocol: 2`)** | `/healthz` отдаёт `version`, `max_seq`, **`protocol: 2`** и **`features: ["album_completion"]`**. Если поля `protocol` в `/healthz` нет — клиент считает сервер **v1**. Протокол v2 полностью обратно совместим с v1 |
| **`album_completion` (v2)** | Nullable-поле из **ровно 5 ключей**: `album`, `album_artist`, `complete`, `expected_total`, `expected_track_ids` (`len(expected_track_ids) == expected_total`). Участвует в LWW как единый скаляр, `null` очищает. Передаётся в `POST /v1/ops` и через `import-album-completion`; схема БД не меняется |
| **HLC + LWW** | Конфликты разрешаются **по каждому полю отдельно** победой тройки **`(ts, device_id, op_id)`**. `ts` — гибридное логическое время `YYYY-MM-DDTHH:MM:SS.mmmZ` (синхронизация часов через `GET /v1/time`, защита от будущего `MaxFutureSkew = 5m`). Редьюсер детерминирован и не зависит от порядка операций |
| **Доставка и `seq`** | Журнал `ops` монотонен по **`seq`** (AUTOINCREMENT): `GET /v1/ops?since=<seq>&limit=<n>` возвращает `ops`, `next_seq` и `has_more`. Повторные `op_id` не меняют журнал и попадают в `duplicates` (`POST /v1/ops` батчем ≤500 оп / ≤1 MiB атомарно) |
| **Tombstone и первый синк** | Удаление — не физическое стирание строки, а `deleted: true` / `deleted_at` с `restore`. Первый синк клиента начинается с **`GET /v1/snapshot?include_deleted=1`** (чтобы не воскресить удалённое и получить корректные клоки), далее — инкремент по `seq` |
| **Снимок** | `GET /v1/snapshot` (и `/v1/tracks` для отладки) отдаёт консистентный в read-транзакции снимок `{seq, tracks}`; сервер кэширует его по `max_seq` |
| **Тест-векторы** | Обязательная проверка реализаций: [v1 — 8 кейсов](docs/protocol-test-vectors.json) и [v2 — 11 кейсов](docs/protocol-test-vectors-v2.json). Прогоняются и Go-сервером, и клиентами |

Источник истины по протоколу — **[docs/protocol.md](docs/protocol.md)**, по HTTP API — **[docs/API.md](docs/API.md)**.

---

## Возможности сервера `ponify-syncd`

Версия **0.2.0**, один бинарник, без внешних сервисов (ни PostgreSQL, ни брокеров, ни cgo).

| Возможность | Как сделано |
|---|---|
| **Надёжная запись** | Батч валидируется целиком и пишется одной транзакцией; `device_id` берётся только из токена (`403 device_mismatch` при попытке подмены) |
| **Токены** | `token add <device_id>` — 32 случайных байта base64url, печатается один раз. В БД только `sha256`, сравнение constant-time, мгновенный отзыв, права файла БД `0600`; bootstrap через `--tokens` / `PONIFY_TOKENS` |
| **Rate limit (`429`)** | Два in-memory token bucket: **60 req/min** (burst 20) на IP без токена и **300 req/min** (burst 60) на авторизованное устройство; `Retry-After` и `X-RateLimit-*`; `X-Forwarded-For` только от `--trusted-proxies`, разбор справа налево |
| **Лимиты и `413`** | Тело `POST /v1/ops` ≤ **1 MiB**, ≤ **500** операций; при превышении — стабильный `413 payload_too_large` с ограниченным drain (`4×MaxBodyBytes`) и `Connection: close` без RST (в т.ч. chunked) |
| **Строгая валидация** | Неизвестные JSON-поля и trailing data запрещены; `path` — POSIX-относительный в Unicode NFC; в `source`/`alt_sources` запрещены секретные ключи (`cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl`); канонизация `contexts`/`aliases` |
| **Импорт** | `import-catalog` (v1) и `import-album-completion` (v2): детерминированные `op_id`, монотонное время цепочки `catalog`, идемпотентный повтор (возвращает `accepted: 0` и `duplicates`), валидация файла до записи |
| **Бэкап** | `ponify-syncd backup <dest.db>` — `VACUUM INTO` через временный файл, `fsync` и атомарная публикация `os.Link` (`0600`, не перезаписывает существующий файл); таймер ротации на 14 дней |
| **Логи без секретов** | Структурный JSON (`http_request` — метод, путь, статус, длительность, `device_id`, байты): без `Authorization`, токенов и тел запросов |
| **Деплой** | [`server/Dockerfile`](server/Dockerfile), [`server/docker-compose.yml`](server/docker-compose.yml), файлы systemd, Caddy и бэкапов в каталоге [`server/deploy/`](server/deploy/) (`ponify-syncd.service`, `ponify-backup.timer`, `Caddyfile.player.snippet`) |

---

## API

Все ответы — `application/json; charset=utf-8`. Bearer-токен обязателен для всех `/v1/*`, кроме `GET /v1/time` и `GET /healthz`.

| Метод | Путь | Авторизация | Назначение |
|---|---|---|---|
| `GET` | `/healthz` | нет | `{status, version, max_seq, protocol: 2, features: ["album_completion"]}` |
| `GET` | `/v1/time` | нет | `{time, unix_ms}` — серверное время для HLC |
| `POST` | `/v1/ops` | Bearer | Батч операций (1..500, ≤1 MiB): `{accepted, duplicates, max_seq}` |
| `GET` | `/v1/ops?since=<seq>&limit=<n>` | Bearer | Операции с `seq > since` (limit 1..500, по умолчанию 500): `{ops, next_seq, has_more}` |
| `GET` | `/v1/snapshot?include_deleted=0\|1` | Bearer | Снимок `{seq, tracks}`; `include_deleted=1` — с tombstone'ами |
| `GET` | `/v1/tracks?include_deleted=0\|1` | Bearer | Синоним `/v1/snapshot` для отладки |

Ошибки имеют единый вид `{"error":{"code":"...","message":"..."}}`: `unauthorized` (401), `token_revoked` / `device_mismatch` (403), `invalid_json` / `too_many_ops` / `invalid_op` / `invalid_query` (400), `payload_too_large` (413), `rate_limited` (429), `internal_error` (500).

> ### 📖 Полный справочник API
> Схемы JSON, форматы `set`, `album_completion`, заголовки, коды ошибок и готовые примеры запросов — в документе **[`docs/API.md`](docs/API.md)**.

Пример за три команды:

```bash
# поднять локально сервер (после сборки из раздела «Быстрый старт»)
TOKEN=$(ponify-syncd token add dev-1 --db /tmp/ponify.db)
curl -s http://127.0.0.1:8787/healthz
curl -s -H "Authorization: Bearer $TOKEN" "http://127.0.0.1:8787/v1/snapshot?include_deleted=1"
```

---

## Быстрый старт

Нужны **Go 1.27+** и **Python 3.11+** (для инструментов). Системный SQLite не нужен — драйвер pure Go.

### Сервер

```bash
git clone https://github.com/r4r1ty-tech/ponify.git
cd ponify/server

go test ./...
go build -o /tmp/ponify-syncd ./cmd/ponify-syncd

DB=/tmp/ponify-manifest.db
rm -f "$DB" "$DB-wal" "$DB-shm"

/tmp/ponify-syncd import-catalog ../catalog.jsonl --db "$DB"
/tmp/ponify-syncd import-album-completion ../album-completion.jsonl --db "$DB"
TOKEN=$(/tmp/ponify-syncd token add linux-laptop --db "$DB")   # печатается один раз — сохраните

/tmp/ponify-syncd serve --addr 127.0.0.1:8787 --db "$DB"
```

Проверка в другом терминале:

```bash
curl -s http://127.0.0.1:8787/healthz
# {"status":"ok","version":"0.2.0","max_seq":1745,"protocol":2,"features":["album_completion"]}
```

CLI `ponify-syncd`: `serve`, `token add|list|revoke`, `import-catalog`, `import-album-completion`, `backup`, `--version`.
Переменные окружения — с префиксом `PONIFY_*` (`PONIFY_DB`, `PONIFY_ADDR`, `PONIFY_TOKENS`, `PONIFY_RATE_LIMIT_*`, `PONIFY_TRUSTED_PROXIES`). Флаги и деплой подробно — в [`server/README.md`](server/README.md).

### Фетчер, инструменты и E2E

```bash
# ponify-fetcher (чистый stdlib, статический бинарник)
cd fetcher
go test ./...
CGO_ENABLED=0 go build -o ~/bin/ponify-fetcher ./cmd/ponify-fetcher

# инструменты: 96 тестов pytest
cd ..
python3 -m venv tools/.venv && tools/.venv/bin/pip install pytest
tools/.venv/bin/python -m pytest tools/tests -q

# герметичный E2E «сервер + 2 клиента» (~40 с, PASS=51 / FAIL=0)
scripts/e2e.sh
```

Запуск `ponify-fetcher` против сервера:

```bash
export PONIFY_TOKEN   # токен устройства из команды token add
ponify-fetcher sync --server http://127.0.0.1:8787 --token "$PONIFY_TOKEN" \
  --library ~/Music/Ponify --incoming ~/Downloads/ponify/incoming \
  --state ~/.local/state/ponify-fetcher/state.json --limit 20
```

---

<a id="status"></a>

## Стабильность и статусы

**Протокол и сервер стабилизированы:** сервер, токены/rate limit, `413`, протокол v2 `album_completion`, бэкап и E2E прошли ревью (`ACCEPT`); сервер дополнительно проверен `go vet`, `go test ./...` и `go test -race ./...`, инструменты — 96 pytest, ребрендинг на `ponify-*` и `PONIFY_*` проверен повторным прогоном тестов и E2E.

Срез на **2026-12-30** (по зафиксированным статусам приёмки в `PLAN.md`):

| Компонент / этап | Статус |
|---|---|
| Сервер `ponify-syncd` 0.2.0 (API, HLC/LWW, токены, rate limit, 413, v2 `album_completion`, backup) | **ACCEPT** · протокол `0.2.0` / v2 |
| Деплой-артефакты сервера (Docker, compose, Caddy, systemd, backup-таймер) | **ACCEPT** |
| `ponify-fetcher` (рецепты, проверка аудио, state, очереди) | **Код ACCEPT**; живой E2E с внешними аккаунтами/сидированием источников открыт (O2/O3) |
| Инструменты и каталог (`tools/`, 1745 треков, `--sources`) | **ACCEPT** · 96 pytest |
| Герметичный E2E `scripts/e2e.sh` | **ACCEPT** · **PASS=51 / FAIL=0** |
| E2E-тестеры клиентского контура (6 сценариев) | **PASS 6/6** |
| Ребрендинг на Ponify (`ponify-*`, `PONIFY_*`, документация) | **Выполнен и проверен** (`ACCEPT WITH FIXES`, правки внесены) |
| Клиенты (`ponify-player` и `ponify-linux` — отдельные репо) | **Приняты:** Android **P0–P7 + ребрендинг — ACCEPT**; Linux **P0 / L2 / L3 / HiDPI + ребрендинг / UI 1:1 — ACCEPT** (P8/P9 Android не начаты — см. их README) |
| Деплой на VDS (`glebprod`, O9) | **Открыт:** код и deploy-файлы приняты, сам продакшен-деплой не выполнялся (нужно окно/согласие Алексея) |

---

## Документация этого репозитория

- **[docs/API.md](docs/API.md)** — полная документация HTTP API `ponify-syncd` (модели, эндпоинты, ошибки, примеры).
- **[docs/protocol.md](docs/protocol.md)** — спецификация протокола синхронизации v1/v2 и [тест-векторы v1](docs/protocol-test-vectors.json) / [v2](docs/protocol-test-vectors-v2.json).
- **[docs/CLIENTS.md](docs/CLIENTS.md)** — как клиенты соприкасаются с API сервера (контрактный контекст клиентов).
- **[PLAN.md](PLAN.md)** и **[ARCHITECTURE.md](ARCHITECTURE.md)** — план, приёмка этапов, архитектурные решения и открытые вопросы.
- **[server/README.md](server/README.md)** — CLI, флаги, env, токены, деплой и бэкапы `ponify-syncd`.
- **[fetcher/README.md](fetcher/README.md)** — `ponify-fetcher`: рецепты, флаги, конфиг и исполнители источников.
- **[tools/README.md](tools/README.md)** — скрипты построения каталога, манифеста, M3U и проверки аудио.
- **[docs/spec/README.md](docs/spec/README.md)** — сборник ТЗ: [01-PRODUCT](docs/spec/01-PRODUCT.md), [02-DECISIONS](docs/spec/02-DECISIONS.md), [03-DATA-AND-SYNC](docs/spec/03-DATA-AND-SYNC.md), [04-SERVER-AND-DEPLOY](docs/spec/04-SERVER-AND-DEPLOY.md), [09-ROADMAP](docs/spec/09-ROADMAP-AND-TASKS.md), [10-OPEN-QUESTIONS](docs/spec/10-OPEN-QUESTIONS.md), [CHANGELOG](docs/spec/CHANGELOG.md).
- **ADR:** [ADR-0002](docs/ADR-0002-app-base.md) (история), [ADR-0003](docs/ADR-0003-pixelplayer.md) (Android), [ADR-0004](docs/ADR-0004-linux-player.md) (Linux), а также [RESEARCH.md](RESEARCH.md), [SOURCES.md](SOURCES.md) и [TORRENTS.md](TORRENTS.md).

---

## Лицензия, маскот и атрибуция

- **Этот репозиторий** (сервер `ponify-syncd`, фетчер `ponify-fetcher`, инструменты, скрипты, документация) — под лицензией **[MIT](LICENSE)**.
- **Клиенты — отдельные GPL-форки с сохранённой атрибуцией апстримов:**
  - [r4r1ty-tech/ponify-player](https://github.com/r4r1ty-tech/ponify-player) — форк [PixelPlayerHQ/PixelPlayer](https://github.com/PixelPlayerHQ/PixelPlayer), **GPL-3.0-or-later** (`LICENSE`, `NOTICE`, `THIRD_PARTY_NOTICES.md` сохранены).
  - [r4r1ty-tech/ponify-linux](https://github.com/r4r1ty-tech/ponify-linux) — форк [PabloSoage/Rustify](https://github.com/PabloSoage/Rustify), **GPL-3.0-only** (`LICENSE`, `NOTICE`, `THIRD-PARTY-NOTICES` сохранены).
- **Маскот Ponify** (белая пони-единорог с фиолетовой гривой, изумрудным кулоном и ромбами) — оригинальный персонаж проекта; проект не аффилирован с Hasbro и не использует ассеты My Little Pony.

<p align="center">
  <sub><a href="https://r4r1ty-tech.github.io/ponify/">Сайт проекта</a> · <a href="docs/API.md">API</a> · <a href="docs/protocol.md">Протокол</a> · <a href="LICENSE">MIT</a></sub>
</p>
