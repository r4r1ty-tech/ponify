# Ponify — архитектура

Дата обновления: 2026-12-31. Статус: документация актуализирована под **единую архитектуру Ponify** — сервер **`ponify-syncd 0.4.0`** (`r4r1ty-tech/ponify-server`, Go + SQLite, протокол v2 + Auth + Ponify Connect + Stats) и **единый кроссплатформенный клиент Ponify** (`r4r1ty-tech/ponify-client`, локально `app-linux/`) для **Linux Desktop и Android** на Compose Multiplatform Material 3 Expressive и едином KMP-ядре синхронизации (`:spotik-core` — внутреннее имя модуля).

> **Единая структура репозиториев:**
> Активная экосистема состоит из двух публичных репозиториев: **[r4r1ty-tech/ponify-server](https://github.com/r4r1ty-tech/ponify-server)** (сервер, фетчер, инструменты, спецификация и сайт) и **[r4r1ty-tech/ponify-client](https://github.com/r4r1ty-tech/ponify-client)** (единый клиент для Linux Desktop и Android).

Связанные документы: [docs/API.md](docs/API.md), [docs/CLIENTS.md](docs/CLIENTS.md), [docs/protocol.md](docs/protocol.md), [docs/protocol-test-vectors.json](docs/protocol-test-vectors.json), [docs/protocol-test-vectors-v2.json](docs/protocol-test-vectors-v2.json), [docs/M3E-DESIGN-PLAYBOOK.md](docs/M3E-DESIGN-PLAYBOOK.md), [docs/spec/README.md](docs/spec/README.md).

---

## 1. Цель и принципы

**Цель.** Self-hosted замена Spotify для связки **Linux Desktop + Android** с единой медиатекой, единым UI и мгновенным переносом воспроизведения:

- на VDS (`glebprod`, `https://player.r4r1ty.fun`) — только метаданные, op-log v2, сессии устройств, SSE-брокер Ponify Connect, привязки UnifiedPush и опциональная статистика — **без аудиофайлов**;
- аудио (FLAC, Ogg Opus, MP3 и др.) хранится локально на каждом устройстве (`~/Music/Ponify` на Linux, `Music/Ponify` на Android);
- изменения на одном устройстве (`add` / `update` / `delete` / `restore`) синхронизируются через `ponify-syncd`;
- недостающие треки каждое устройство докачивает самостоятельно по рецептам `source` / `alt_sources`: на Android — встроенный загрузчик в APK (HTTP / YouTube / торренты), на Linux — внешний `ponify-fetcher`;
- **Ponify Connect** обеспечивает управление и перенос воспроизведения между ПК и телефоном в реальном времени (SSE + REST) и будит спящий Android через **self-hosted `ntfy` + UnifiedPush**;
- **offline-first статистика прослушиваний** полностью опциональна (отключается пользователем), буферизуется локально в SQLite и синхронизируется при наличии сети.

---

## 2. Ключевые архитектурные решения

| # | Компонент | Решение |
|---|---|---|
| A1 | Сервер | `ponify-syncd 0.4.0` (Go 1.27 + `modernc.org/sqlite`, pure Go, без cgo). Один бинарник в rootless Docker на `glebprod` (`127.0.0.1:18080→8787`) за Caddy (`https://player.r4r1ty.fun`, TLS, HSTS). Ежедневные бэкапы (`VACUUM INTO` + `docker cp`, ротация 14 дней) |
| A2 | Авторизация | Гибридная схема: **Telegram-бот** (`/v1/auth/telegram/start`, webhook), **QR-пейринг** (`/v1/auth/pair/start`, `/approve`, `/poll`), список и отзыв устройств (`/v1/auth/devices`, `.../revoke`) + классический Bearer-токен через CLI `token add`. В БД хранится только `sha256(token)`, сравнение constant-time |
| A3 | Протокол синка | Append-only op-log v2 + материализованный снимок, HLC/LWW `(ts, device_id, op_id)` по каждому полю, `MaxFutureSkew = 5m`, идемпотентность по `op_id`, tombstone-флаги. Поля v2: `album_completion`, `artwork_url`, `lyrics`, `synced_lyrics`, nullable `genres` (`[]string`). Первый синк строго `GET /v1/snapshot?include_deleted=1` + replay `GET /v1/ops?since=0` |
| A4 | Единый клиент | `r4r1ty-tech/ponify-client` (локально `app-linux/`), `fun.r4r1ty.ponify` (Linux + Android, **GPL-3.0-only**). Общий адаптивный Compose Multiplatform M3E UI (`:sharedUi`), единое KMP-ядро синка (`:spotik-core`, внутреннее имя модуля), Rust audio core (`core_engine`) |
| A5 | Дизайн-система | Material 3 Expressive (`MotionScheme.expressive()`, `LinearWavyProgressIndicator`, сгруппированные списки `2.dp`, Roboto Flex с `tnum`, Material Symbols Rounded). **6 тем + истинный `#000000` AMOLED + динамическая тема из обложки**, поддержка `matugen` на Linux, фирменная иконка **Gem-Note**. См. `docs/M3E-DESIGN-PLAYBOOK.md` |
| A6 | Ponify Connect | SSE (`GET /v1/connect/stream`) + REST (`devices`, `state`, `command`, `transfer`, `event`, `pending`) + **self-hosted `ntfy` (`/ntfy/*`) + UnifiedPush** (`PUT`/`DELETE /v1/connect/push`) для пробуждения спящего Android. Если перенесённого трека нет на целевом устройстве: скип на следующий доступный трек + событие `POST /v1/connect/event` + предложение скачать |
| A7 | Статистика | Опциональная, отключаемая **offline-first статистика**: локальный SQLite-буфер на устройстве → батч `POST /v1/stats/events` → сводка минут по трекам/артистам/альбомам/жанрам (`GET /v1/stats/summary`) → полная очистка (`DELETE /v1/stats/events`) |
| A8 | Докачка аудио | Android APK: встроенные исполнители (HTTP Range / безопасные редиректы, YouTube Opus/AAC, торренты с выбором файла и seeding off, Soulseek → `needs_manual`), запись в MediaStore. Linux: внешний Go-бинарник `ponify-fetcher` (qBittorrent / yt-dlp / HTTP / Soulseek, `tagwriter` для тегов/обложек/`SYNCEDLYRICS`) |
| A9 | Политика сторонних источников | По умолчанию в Ponify видны и активны **только собственные источники Ponify**; сторонние бэкенды/сервисы (YouTube, Deezer, Subsonic, веб-плеер) скрыты за пользовательским переключателем `ponify_allow_external_sources` (дефолт **OFF**) в Настройках и контролируются единой `SpotikUiPolicy` на Linux и Android |
| A10 | Серверный streaming-proxy скачивания *(запланировано, спецификация на бумаге)* | Запланированный эндпоинт `GET /v1/proxy/download?track_id=...` в `ponify-syncd` через `https://player.r4r1ty.fun`: zero-disk HTTP/YouTube-мост (`io.Copy` 32–64 КБ, `Range`/`Content-Length`, централизованный `yt-dlp` + cookies/PO-token), sequential-стриминг торрентов (`anacrolix/torrent`) во временный буфер с немедленным удалением/коротким TTL, строгий `Bearer` + разрешение только по `track_id` из манифеста, лимит 1–2 потока/пользователь и клиентский режим `auto` / `always` / `direct` |

---

## 3. Общая схема

```
┌────────────────── Единый клиент Ponify (Linux Desktop) ──────────────────┐
│  Compose Multiplatform M3E (rail, 6 тем + #000000 AMOLED + обложка)      │
│  ├─ Единое KMP-ядро (:spotik-core): SQLite WAL, HLC/LWW, outbox, stats   │
│  ├─ Библиотека ~/Music/Ponify (FLAC, Ogg Opus, MP3), MPRIS, Secret Svc   │
│  ├─ Connect: SSE /v1/connect/stream + REST control/transfer              │
│  └─ Внешний ponify-fetcher (qBittorrent / yt-dlp / HTTP / tagwriter)     │
└────────────────────────────────────┬─────────────────────────────────────┘
                                     │ HTTPS (Bearer / Telegram / QR)
                                     ▼
┌────────────────────── VDS glebprod (player.r4r1ty.fun) ──────────────────┐
│  Caddy :443 (TLS, HSTS, без токенов в логах)                             │
│    ├─ ponify-syncd 0.4.0 (Go + SQLite, rootless Docker, 127.0.0.1:18080) │
│    │   • Sync v2: /healthz, /v1/time, /v1/ops, /v1/snapshot, /v1/tracks  │
│    │   • Auth: /v1/auth/telegram/*, /v1/auth/pair/*, /poll, /devices     │
│    │   • Connect: /v1/connect/{stream,devices,state,command,transfer,    │
│    │              event,pending,push}                                    │
│    │   • Stats: /v1/stats/{events,summary}                               │
│    │   • БД: только метаданные, устройства, буфер Connect и статистика   │
│    └─ self-hosted ntfy (/ntfy/*, UnifiedPush relay для пробуждения Android)│
└────────────────────────────────────▲─────────────────────────────────────┘
                                     │ HTTPS + SSE + ntfy UnifiedPush wake
┌────────────────── Единый клиент Ponify (Android) ────────────────────────┐
│  Тот же Compose Multiplatform M3E UI (мобильный layout, Gem-Note)        │
│  ├─ То же KMP-ядро (:spotik-core): SQLite, HLC/LWW, outbox, stats        │
│  ├─ Библиотека Music/Ponify (MediaStore), Android Keystore               │
│  ├─ UnifiedPush receiver (self-hosted ntfy) → забирает pending-команды  │
│  └─ Встроенный загрузчик в APK (HTTP / YouTube / торренты)               │
└──────────────────────────────────────────────────────────────────────────┘
```

Аудио всегда идёт напрямую из источников (`source` / `alt_sources`) на устройство, минуя `ponify-syncd`.

---

## 4. Сервер `ponify-syncd 0.4.0`

### 4.1. Модель данных и хранение (SQLite WAL, `0600`)

- `ops` — append-only журнал операций (`seq`, `op_id UNIQUE`, `device_id`, `track_id`, `ts`, канонический `payload`, `received_at`).
- `devices` — устройства и SHA-256 хеши токенов (`device_id`, `token_sha256`, `device_name`, `platform`, `user_id`, `created_at`, `last_seen_at`, `revoked`).
- `auth_challenges` — временные challenge'и для Telegram-входа и QR-пейринга (TTL 10 минут, `poll_token_hash`, `pair_code_hash`).
- `connect_state` / `connect_pending` / `connect_push` — последнее состояние воспроизведения устройств, очередь команд/переносов (для пробуждённых клиентов) и URL UnifiedPush-подписок (`ntfy`).
- `stats_events` — события прослушиваний (если статистика включена пользователем; поддерживается полное удаление `DELETE /v1/stats/events`).
- `meta` — служебные версии схемы.

### 4.2. Модель трека (протокол v2, `ponify-syncd 0.4.0`)

В каноническом снимке присутствуют:
- базовые поля: `id`, `isrc`, `title`, `artists`, `album`, `album_artist`, `release_date`, `duration_ms`, `track_no`, `disc_no`, `label`, `path`, `format`, `size_bytes`, `sha256`, `source`, `alt_sources`, `ids`, `contexts`, `top_rank`, `added_at`, `aliases`;
- расширения v2:
  - `album_completion` (`object | null`, 5 ключей);
  - `artwork_url` (`string | null`, ≤2048 байт, `http`/`https`, без userinfo);
  - `lyrics` (`string | null`, ≤64 KiB);
  - `synced_lyrics` (`string | null`, LRC ≤64 KiB, независимо от `lyrics`);
  - **`genres`** (`string[]`, `json:"genres,omitempty"` — при пустом значении/`nil` опускается в снимке, `maxItems=16`, `maxLen=64` байт UTF-8, `sort` + dedup без `TrimSpace`/NFC; отдельного флага `"genres"` в `/healthz` нет);
- служебные: `deleted`, `deleted_at`, `updated_at`, `updated_by`.

### 4.3. Группы HTTP API

| Группа | Эндпоинты |
|---|---|
| Health / Time | `GET /healthz`, `GET /v1/time` (без токена) |
| Sync | `POST /v1/ops`, `GET /v1/ops?since=&limit=`, `GET /v1/snapshot?include_deleted=0\|1`, `GET /v1/tracks` |
| Auth | `POST /v1/auth/telegram/start`, `POST /v1/auth/telegram/webhook`, `POST /v1/auth/pair/start`, `POST /v1/auth/pair/approve`, `POST /v1/auth/poll`, `GET /v1/auth/devices`, `POST /v1/auth/devices/{id}/revoke` |
| Ponify Connect | `GET /v1/connect/stream` (SSE), `GET /v1/connect/devices`, `POST /v1/connect/state`, `POST /v1/connect/command`, `POST /v1/connect/transfer`, `POST /v1/connect/event`, `GET /v1/connect/pending`, `PUT /v1/connect/push`, `DELETE /v1/connect/push` |
| Stats | `POST /v1/stats/events`, `GET /v1/stats/summary`, `DELETE /v1/stats/events` |

Подробные схемы запросов/ответов, заголовки и коды ошибок — в [docs/API.md](docs/API.md) и [docs/protocol.md](docs/protocol.md).

### 4.4. Rate limit, лимиты и безопасность

- Два token bucket: `60 req/min` (burst 20) на неавторизованный IP, `300 req/min` (burst 60) на устройство (`429 rate_limited` + `Retry-After`).
- `X-Forwarded-For` учитывается только от доверенных прокси (`PONIFY_TRUSTED_PROXIES`).
- Тело `POST /v1/ops` ≤ 1 MiB, ≤ 500 операций (`413 payload_too_large` с bounded drain и `Connection: close`).
- В `source`/`alt_sources` запрещены секретные ключи (`cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl`).
- Push через self-hosted `ntfy` не содержит Bearer-токена и служит только триггером пробуждения.

---

## 5. Единый кроссплатформенный клиент (`r4r1ty-tech/ponify-client`)

- **UI (`:sharedUi`):** Compose Multiplatform Material 3 Expressive, адаптивный для широкого окна ПК (rail 232 dp) и экрана телефона. Общие экраны: «Главная», «Поиск», «Медиатека», «Любимые песни», «Альбомы», «Синхронизация», «Ponify Connect», «Статистика», «Сейчас играет» (с `synced_lyrics` LRC-скроллом), «Настройки».
- **Темы и брендинг:** 6 цветовых пресетов + истинный `#000000` AMOLED + динамическая тема из обложки (+ `matugen` на Linux), Roboto Flex (`tnum`), Material Symbols Rounded, фирменная иконка Gem-Note.
- **Ядро синка (`:spotik-core`, legacy internal имя модуля):** единый Kotlin Multiplatform слой — HTTP API клиент, HLC/LWW-редьюсер (векторы v1/v2), offline-outbox, локальный SQLite (WAL), Connect-клиент (SSE + pending fallback), локальный буфер offline-first статистики, генерация M3U8.
- **Linux (`:desktopApp`):** `~/Music/Ponify`, HiDPI-масштабирование (включая niri IPC), MPRIS (`org.mpris.MediaPlayer2.fun.r4r1ty.ponify`), Secret Service keyring (fallback `~/.config/ponify/token` `0600`), CLI `--ponify-sync`, systemd-таймер, внешний `ponify-fetcher`.
- **Android (`:app`):** `Music/Ponify` через MediaStore, Android Keystore, встроенная докачка в APK (HTTP / YouTube / торренты; Soulseek — `needs_manual`), пробуждение через **self-hosted `ntfy` + UnifiedPush**.
- **Аудиодвижок (`core_engine`, Rust):** Symphonia + pure-Rust Ogg Opus декодер (`pre-skip`, `end-trim`).

### 5.1. Сценарий отсутствующего трека при Ponify Connect

1. Пользователь на ПК отправляет `POST /v1/connect/transfer` на телефон (или наоборот).
2. Сервер доставляет команду по SSE (`GET /v1/connect/stream`); если Android спит и SSE закрыт, сервер кладёт команду в `pending` и шлёт wake-push через `ntfy` + UnifiedPush.
3. Целевой клиент просыпается, забирает команду через `GET /v1/connect/pending` и пытается открыть запрошенный `track_id`.
4. Если файла локально нет:
   - клиент **автоматически пропускает его на следующий доступный трек** в очереди;
   - отправляет `POST /v1/connect/event` (например, `type: "track_missing"`) для синхронного уведомления на управляющем устройстве;
   - показывает пользователю предложение скачать недостающий трек (встроенно в Android APK или через `ponify-fetcher` на Linux).

---

## 6. Докачка аудио

- **Android APK:** встроенный очередь-воркер для HTTP (`Range`/`If-Range`, безопасные редиректы, проверка `sha256` и длительности), YouTube (Opus/AAC), торрентов (выборочный файл, seeding off); Soulseek помечается `needs_manual`. Выбор качества — `ASK_EVERY_TIME` по умолчанию.
- **Linux (`fetcher/`):** внешний Go-бинарник `ponify-fetcher` (`CGO_ENABLED=0`) — qBittorrent Web API, `yt-dlp` (YouTube/SoundCloud), HTTP, `slskd`/manual; `tagwriter` (ffmpeg) записывает теги, обложку и `SYNCEDLYRICS`.

### 6.1. A10 — Серверный streaming-proxy скачивания (`/v1/proxy/download`) *(запланировано, спецификация на бумаге)*

> **Статус:** запланировано, спецификация «на бумаге» — в коде `ponify-syncd` и клиентов ещё не реализовано.

- **Мотивация:** гарантированная доступность загрузки треков с мобильных и домашних сетей без VPN через единый всегда доступный сервер (`https://player.r4r1ty.fun`), без долгосрочного хранения аудиофайлов на диске VDS.
- **HTTP / YouTube:** zero-disk streaming-мост — передача потока напрямую клиенту через `io.Copy` с RAM-буфером 32–64 КБ, проброс `Content-Length` и `Range` для докачки, централизованный `yt-dlp` и управление cookies / PO-token на сервере.
- **Торренты (FLAC):** sequential-стриминг через `anacrolix/torrent` во временный буфер с немедленным удалением сразу после отдачи клиенту (или с коротким TTL), без постоянного хранения аудиофайлов на сервере.
- **Безопасность и лимиты:** обязательная авторизация по `Authorization: Bearer <token>`, разрешение источника строго по `track_id` из манифеста пользователя (запрет произвольных URL — защита от SSRF и open-proxy), ограничение конкурентности (1–2 одновременных потока на пользователя) и жёсткие таймауты на upstream и отдачу.
- **Клиентская настройка:** гибридный режим проксирования в клиенте — `auto` (fallback на серверный прокси при ошибке прямой загрузки), `always` (всегда скачивать через сервер) и `direct` (только напрямую).

---

## 7. Структура репозиториев

```
~/dev/spotik/                  # локальная рабочая папка; репозиторий r4r1ty-tech/ponify-server (MIT)
  README.md, ARCHITECTURE.md
  server/                      # Go: ponify-syncd 0.4.0, Dockerfile, docker-compose.yml, deploy/
  fetcher/                     # Go: ponify-fetcher для Linux
  tools/                       # Python-инструменты каталога, artwork, lyrics, genres, M3U
  scripts/                     # e2e.sh, linux-e2e.sh, android-test.sh, bootstrap
  docs/                        # index.html + assets/ (GitHub Pages), API.md, CLIENTS.md,
                               # protocol.md, protocol-test-vectors*.json, M3E-DESIGN-PLAYBOOK.md,
                               # spec/*
  app-linux/                   # r4r1ty-tech/ponify-client (GPL-3.0-only): ЕДИНЫЙ клиент Linux + Android
```

---

## 8. Внутренние legacy-имена

Внутренние технические идентификаторы вроде `:spotik-core` (имя Gradle-модуля), пакетов `data/spotik`, классов `Spotik*` и таблиц `spotik_*` могут сохраняться в исходном коде для совместимости с историей и миграциями БД. Пользовательский бренд, приложения, пакеты, UI и документация — строго **Ponify**.
