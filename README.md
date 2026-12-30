<p align="center">
  <a href="https://r4r1ty-tech.github.io/ponify/">
    <img src="docs/assets/banner.png" alt="Ponify — сервер синхронизации манифеста и единый кроссплатформенный клиент; на сервере только метаданные, аудио локально" width="100%">
  </a>
</p>

<h1 align="center">Ponify</h1>

<p align="center">
  <b>Self-hosted музыкальная экосистема для Linux Desktop и Android · сервер синхронизации, Connect и инструменты</b>
</p>

<p align="center">
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-1DB954?style=for-the-badge&labelColor=07140d"></a>
  <img alt="ponify-syncd" src="https://img.shields.io/badge/ponify--syncd-0.4.0-1DB954?style=for-the-badge&labelColor=07140d">
  <img alt="Go 1.27" src="https://img.shields.io/badge/Go-1.27-1DB954?style=for-the-badge&labelColor=07140d&logo=go&logoColor=white">
  <img alt="Protocol v2" src="https://img.shields.io/badge/protocol-v2%20%C2%B7%20Connect%20%C2%B7%20Stats-1DB954?style=for-the-badge&labelColor=07140d">
  <img alt="SQLite" src="https://img.shields.io/badge/SQLite-pure%20Go-1DB954?style=for-the-badge&labelColor=07140d&logo=sqlite&logoColor=white">
</p>

<p align="center">
  <a href="https://r4r1ty-tech.github.io/ponify/"><b>Сайт проекта</b></a> ·
  <a href="#repos">Репозитории</a> ·
  <a href="#protocol">Протокол v2</a> ·
  <a href="#connect">Ponify Connect</a> ·
  <a href="#api">API</a> ·
  <a href="#быстрый-старт">Быстрый старт</a> ·
  <a href="docs/API.md">Документация API</a>
</p>

> ## Что это за репозиторий
>
> **Ponify — self-hosted замена Spotify: сервер `ponify-syncd` (Go + SQLite), единый кроссплатформенный клиент для Linux Desktop и Android, фетчер `ponify-fetcher` и инструменты каталога.**
> **На сервере хранятся только манифест, журнал операций, сессии устройств и опциональная статистика — аудиофайлов на сервере нет.**
>
> Здесь живут сервер `ponify-syncd 0.4.0`, исполнитель рецептов `ponify-fetcher`, Python-инструменты каталога,
> спецификация протокола и HTTP API, тест-векторы, E2E-скрипты и сайт GitHub Pages.
> Единый кроссплатформенный клиент (Compose Multiplatform Material 3 Expressive, Linux + Android) развивается в **[r4r1ty-tech/ponify-linux](https://github.com/r4r1ty-tech/ponify-linux)**.

---

## Принцип работы

1. **Сервер — источник истины только по метаданным.** `ponify-syncd` принимает операции (`add` / `update` / `delete` / `restore`) и отдаёт журнал `ops` и материализованный снимок `tracks`.
2. **Аудио лежит локально на устройствах.** Музыка и обложки никогда не загружаются на `ponify-syncd`.
3. **Каждое устройство докачивает недостающее само** по рецептам `source` / `alt_sources` из манифеста (HTTP, YouTube, SoundCloud, торренты, Soulseek), сверяя `sha256`, формат и длительность (±3 с). На Android докачка встроена в APK, на Linux работает внешний `ponify-fetcher`.
4. **Ponify Connect связывает ПК и телефон.** Управление и перенос воспроизведения в реальном времени через SSE + REST, пробуждение спящего Android через self-hosted `ntfy` + UnifiedPush и автоматический сценарий отсутствующего трека (пропуск на следующий трек + предложение скачать).
5. **Авторизация без ручной копии токенов.** Вход через **Telegram**, **QR-пейринг** с уже подключённого устройства или классический Bearer-токен.

<p align="center">
  <img src="docs/assets/architecture.png" alt="Схема Ponify: единый клиент для Linux и Android синхронизируется с ponify-syncd по HTTPS, а аудио получает напрямую из источников" width="100%">
</p>

---

<a id="repos"></a>

## Репозитории экосистемы

| Репозиторий | Роль | Стек · лицензия |
|---|---|---|
| **[r4r1ty-tech/ponify](https://github.com/r4r1ty-tech/ponify)** (этот) | Сервер **`ponify-syncd` 0.4.0**, фетчер **`ponify-fetcher`**, инструменты каталога, протокол, HTTP API, сайт и документация | Go 1.27 + SQLite · **MIT** |
| **[r4r1ty-tech/ponify-linux](https://github.com/r4r1ty-tech/ponify-linux)** | **Единый кроссплатформенный клиент Ponify (Linux Desktop + Android)** (`fun.r4r1ty.ponify`): общий адаптивный Compose Multiplatform Material 3 Expressive UI, единое KMP-ядро синка, 6 тем + `#000000` AMOLED + динамическая тема из обложки, Gem-Note, синхронные тексты, Ponify Connect, статистика, встроенный загрузчик на Android | Kotlin / Compose Multiplatform + Rust · **GPL-3.0-only** |
| **[r4r1ty-tech/ponify-player](https://github.com/r4r1ty-tech/ponify-player)** | *Архивный legacy Android-клиент* — разработка перенесена в единый кроссплатформенный клиент [ponify-linux](https://github.com/r4r1ty-tech/ponify-linux) | Kotlin / Compose · **GPL-3.0-or-later** |

> Подробное описание взаимодействия клиентов с API — в [docs/CLIENTS.md](docs/CLIENTS.md), архитектура — в [ARCHITECTURE.md](ARCHITECTURE.md), скриншоты — на [сайте проекта](https://r4r1ty-tech.github.io/ponify/#screenshots).

---

## Что лежит в этом репозитории

| Путь | Назначение |
|---|---|
| [`server/`](server/README.md) | **`ponify-syncd` 0.4.0** — Go 1.27 + SQLite (`modernc.org/sqlite`, pure Go, без cgo), один статический бинарник: HTTP API, op-log v2, HLC/LWW-редьюсер, авторизация Telegram/QR/Bearer, Ponify Connect (SSE + REST + `ntfy`/UnifiedPush), опциональная статистика, rate limiter, импорт каталога и `album_completion`, бэкап, Docker / systemd / Caddy |
| [`fetcher/`](fetcher/README.md) | **`ponify-fetcher`** — исполнитель рецептов источников для Linux (`CGO_ENABLED=0`): `torrent` (qBittorrent Web API), `youtube`/`soundcloud` (yt-dlp), `http` (Range/416), политика `soulseek`/manual; запись тегов, обложек и LRC (`tagwriter`); проверка `ffprobe` / `flac -t` / длительность ±3000 мс / `sha256` |
| [`tools/`](tools/README.md) | Python-инструменты (stdlib): сборка каталога, манифеста, карты источников, `album_completion`, `artwork_url`, `lyrics`/`synced_lyrics`, `genres`, M3U и проверка аудио |
| [`docs/`](docs/spec/README.md) | [docs/API.md](docs/API.md), [протокол](docs/protocol.md) и тест-векторы v1/v2, [docs/CLIENTS.md](docs/CLIENTS.md), [M3E-DESIGN-PLAYBOOK.md](docs/M3E-DESIGN-PLAYBOOK.md), сборник ТЗ, сайт GitHub Pages |
| [`scripts/`](scripts/e2e.sh) | Герметичный E2E `e2e.sh` (сервер + 2 клиента), `linux-e2e.sh`, `android-test.sh`, bootstrap |
| [`catalog.jsonl`](catalog.jsonl), [`album-completion.jsonl`](album-completion.jsonl) | Каталог **1745 треков** (с обогащением обложками и текстами) и v2-данные комплектности **42 альбомов** (416 записей) |

---

<a id="protocol"></a>

## Протокол v2 — ключевые правила

| Механизм | Контракт |
|---|---|
| **Версионирование (`protocol: 2`)** | `/healthz` отдаёт `version`, `max_seq`, **`protocol: 2`** и список `features`: `album_completion`, `artwork`, `lyrics`, `synced_lyrics`, `auth`, `connect`, `stats`, `auth_pair` и (при настроенном боте) `auth_telegram` |
| **Расширенные метаданные** | `album_completion` (5 ключей: `album`, `album_artist`, `complete`, `expected_total`, `expected_track_ids`), `artwork_url` (`http`/`https` ≤2048 байт), `lyrics` (≤64 KiB), `synced_lyrics` (LRC ≤64 KiB), `genres` (nullable `[]string` для статистики и фильтрации) |
| **HLC + LWW** | Конфликты разрешаются **по каждому полю отдельно** победой тройки **`(ts, device_id, op_id)`**. `ts` — гибридное логическое время `YYYY-MM-DDTHH:MM:SS.mmmZ` (синхронизация часов через `GET /v1/time`, защита от будущего `MaxFutureSkew = 5m`) |
| **Доставка и `seq`** | Журнал `ops` монотонен по **`seq`**: `GET /v1/ops?since=<seq>&limit=<n>` возвращает `ops`, `next_seq` и `has_more`. Повторные `op_id` попадают в `duplicates` (`POST /v1/ops` батчем ≤500 оп / ≤1 MiB атомарно) |
| **Tombstone и первый синк** | Удаление — tombstone `deleted: true` / `deleted_at` с явным `restore`. Первый синк начинается с **`GET /v1/snapshot?include_deleted=1`** + replay `ops?since=0` для точных per-field клоков, далее — инкремент по `seq` |
| **Тест-векторы** | Обязательная проверка Go-сервера и KMP-ядра: [v1 — 8 кейсов](docs/protocol-test-vectors.json) и [v2 — 11 кейсов](docs/protocol-test-vectors-v2.json) |

---

<a id="connect"></a>

## Ponify Connect и статистика

### Ponify Connect (удалённое управление и перенос воспроизведения)

- **Realtime-канал:** сервер рассылает состояния и команды через **`GET /v1/connect/stream` (SSE)** с fallback на опрос `GET /v1/connect/pending`.
- **Пробуждение спящего Android:** при недоступном SSE сервер отправляет push-сигнал через **self-hosted `ntfy` + UnifiedPush** на вашей VDS (регистрация и удаление подписки через `PUT`/`DELETE /v1/connect/push`). Токен и метаданные воспроизведения в push не передаются — клиент просыпается и забирает ожидающие команды с сервера.
- **Отсутствующий трек на целевом устройстве:** если при переносе воспроизведения выбранного трека локально нет, клиент **пропускает его на следующий доступный трек**, отправляет событие через `POST /v1/connect/event` и предлагает скачать недостающий трек.

### Offline-first статистика прослушиваний (опциональная)

- **Отключается одной настройкой** на любом устройстве и может быть полностью очищена (`DELETE /v1/stats/events`).
- **Offline-first:** события воспроизведения пишутся в локальный SQLite-буфер и синхронизируются на сервер батчами (`POST /v1/stats/events`) при появлении сети.
- **Агрегация:** минуты и количество прослушиваний по трекам, артистам, альбомам и жанрам (`GET /v1/stats/summary`).

---

## Возможности сервера `ponify-syncd` 0.4.0

Один статический бинарник без PostgreSQL, Redis и cgo.

| Возможность | Как сделано |
|---|---|
| **Авторизация** | **Telegram** (`/v1/auth/telegram/start` + webhook), **QR-пейринг** (`/v1/auth/pair/start`, `/approve`, `/poll`), список и отзыв устройств (`/v1/auth/devices`, `.../revoke`), плюс CLI `token add` |
| **Надёжная запись** | Батч `POST /v1/ops` валидируется целиком и пишется одной транзакцией; `device_id` берётся только из токена (`403 device_mismatch`) |
| **Токены** | 32 случайных байта base64url, печатаются один раз. В БД только `sha256`, сравнение constant-time, мгновенный отзыв, права файла БД `0600` |
| **Rate limit (`429`)** | Token bucket: **60 req/min** (burst 20) на IP без токена и **300 req/min** (burst 60) на устройство; `Retry-After` и `X-RateLimit-*`; `X-Forwarded-For` только от `--trusted-proxies` |
| **Лимиты и `413`** | Тело `POST /v1/ops` ≤ **1 MiB**, ≤ **500** операций; ограниченный drain (`4×MaxBodyBytes`) и `Connection: close` без RST |
| **Импорт и бэкап** | `import-catalog`, `import-album-completion` (идемпотентно по детерминированным `op_id`); `backup <dest.db>` через `VACUUM INTO` + `fsync` + атомарный `os.Link` (`0600`, ротация 14 дней) |
| **Логи без секретов** | Структурный JSON без `Authorization`, токенов и тел запросов |
| **Деплой** | [`server/Dockerfile`](server/Dockerfile), [`server/docker-compose.yml`](server/docker-compose.yml), [`server/deploy/`](server/deploy/) (systemd, Caddy, backup-таймер) |

---

<a id="api"></a>

## HTTP API (кратко)

Все ответы — `application/json; charset=utf-8` (кроме SSE-потока `text/event-stream`). Bearer-токен обязателен для всех защищённых `/v1/*`.

| Группа | Метод и путь | Назначение |
|---|---|---|
| Служебные | `GET /healthz`, `GET /v1/time` | Версия/features/seq и серверное UTC-время для HLC (без токена) |
| Синхронизация | `POST /v1/ops`, `GET /v1/ops?since=&limit=` | Атомарная отправка и инкрементальная выгрузка op-log |
| Снимок | `GET /v1/snapshot?include_deleted=0\|1`, `GET /v1/tracks` | Материализованный снимок `{seq, tracks}` |
| Auth | `POST /v1/auth/telegram/start`, `POST /v1/auth/telegram/webhook` | Вход через Telegram-бота |
| Auth | `POST /v1/auth/pair/start`, `POST /v1/auth/pair/approve`, `POST /v1/auth/poll` | QR-пейринг нового устройства с подтверждённого |
| Устройства | `GET /v1/auth/devices`, `POST /v1/auth/devices/{id}/revoke` | Список и отзыв устройств |
| Ponify Connect | `GET /v1/connect/stream`, `GET /v1/connect/devices`, `POST /v1/connect/state`, `POST /v1/connect/command`, `POST /v1/connect/transfer`, `POST /v1/connect/event`, `GET /v1/connect/pending` | SSE-поток, список онлайн-устройств, состояние, команды, перенос воспроизведения и события (вкл. отсутствующий трек) |
| UnifiedPush | `PUT /v1/connect/push`, `DELETE /v1/connect/push` | Регистрация/удаление `ntfy` + UnifiedPush endpoint для пробуждения спящего Android |
| Статистика | `POST /v1/stats/events`, `GET /v1/stats/summary`, `DELETE /v1/stats/events` | Offline-first события, сводка минут (треки/артисты/альбомы/жанры) и полная очистка |

> ### Полный справочник API
> Схемы JSON, события SSE, коды ошибок и примеры запросов — в **[`docs/API.md`](docs/API.md)** и **[`docs/protocol.md`](docs/protocol.md)**.

---

## Быстрый старт

Нужны **Go 1.27+** и **Python 3.11+** (для инструментов). Системный SQLite не нужен — драйвер pure Go.

```bash
git clone https://github.com/r4r1ty-tech/ponify.git
cd ponify/server

go test ./...
go build -o /tmp/ponify-syncd ./cmd/ponify-syncd

DB=/tmp/ponify-manifest.db
/tmp/ponify-syncd import-catalog ../catalog.jsonl --db "$DB"
/tmp/ponify-syncd import-album-completion ../album-completion.jsonl --db "$DB"
TOKEN=$(/tmp/ponify-syncd token add linux-laptop --db "$DB")   # печатается один раз

/tmp/ponify-syncd serve --addr 127.0.0.1:8787 --db "$DB"
```

Проверка:

```bash
curl -s http://127.0.0.1:8787/healthz
curl -s -H "Authorization: Bearer $TOKEN" "http://127.0.0.1:8787/v1/snapshot?include_deleted=1"
```

Фетчер и E2E:

```bash
cd ../fetcher && go test ./... && CGO_ENABLED=0 go build -o ~/bin/ponify-fetcher ./cmd/ponify-fetcher
cd .. && scripts/e2e.sh
```

Переменные окружения сервера используют префикс `PONIFY_*`. Подробности деплоя на VDS, Caddy и `ntfy` — в [`server/README.md`](server/README.md).

---

## Документация

- **[docs/API.md](docs/API.md)** — полный контракт HTTP API `ponify-syncd 0.4.0` (Sync, Auth, Ponify Connect, UnifiedPush, Stats).
- **[docs/protocol.md](docs/protocol.md)** — спецификация протокола v1/v2 (`album_completion`, `artwork_url`, `lyrics`, `synced_lyrics`, `genres`) и [тест-векторы v1](docs/protocol-test-vectors.json) / [v2](docs/protocol-test-vectors-v2.json).
- **[docs/CLIENTS.md](docs/CLIENTS.md)** — единый кроссплатформенный клиент Ponify (Linux + Android) и его взаимодействие с сервером.
- **[ARCHITECTURE.md](ARCHITECTURE.md)** — общая архитектура, потоки данных и исторические пометки.
- **[docs/M3E-DESIGN-PLAYBOOK.md](docs/M3E-DESIGN-PLAYBOOK.md)** — дизайн-система Material 3 Expressive, 6 тем, AMOLED, динамическая тема из обложки и Gem-Note.
- **[server/README.md](server/README.md)**, **[fetcher/README.md](fetcher/README.md)**, **[tools/README.md](tools/README.md)** — подробные руководства компонентов.
- **[docs/spec/README.md](docs/spec/README.md)** — сборник технических спецификаций.

---

## Лицензия и атрибуция

- **Этот репозиторий** (сервер `ponify-syncd`, фетчер `ponify-fetcher`, инструменты, скрипты, документация) распространяется под лицензией **[MIT](LICENSE)**.
- **Клиентские репозитории** распространяются под GPL с сохранением файлов `LICENSE`, `NOTICE` и `THIRD-PARTY-NOTICES` / `THIRD_PARTY_NOTICES.md`:
  - [r4r1ty-tech/ponify-linux](https://github.com/r4r1ty-tech/ponify-linux) — единый кроссплатформенный клиент Ponify (Linux Desktop + Android), **GPL-3.0-only**.
  - [r4r1ty-tech/ponify-player](https://github.com/r4r1ty-tech/ponify-player) — архивный legacy Android-клиент, **GPL-3.0-or-later**.
- **Фирменный знак Ponify (Gem-Note)** — минималистичная геометрическая иконка с изумрудными и фиолетовыми гранями.

<p align="center">
  <sub><a href="https://r4r1ty-tech.github.io/ponify/">Сайт проекта</a> · <a href="docs/API.md">API</a> · <a href="docs/protocol.md">Протокол</a> · <a href="LICENSE">MIT</a></sub>
</p>
