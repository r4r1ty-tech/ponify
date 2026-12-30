<p align="center">
  <a href="https://r4r1ty-tech.github.io/ponify/">
    <img src="docs/assets/banner.png" alt="Ponify — твоя музыка. Твои устройства. В облаке — только манифест." width="100%">
  </a>
</p>

<h1 align="center">Ponify</h1>

<p align="center">
  <b>Твоя музыка. Твои устройства. В облаке — только манифест.</b><br>
  Self-hosted экосистема музыки для связки <b>Linux (Fedora/niri) + Android (Pixel)</b>: аудио лежит локально,
  сервер синхронизирует только метаданные и журнал операций, а плееры сами докачивают недостающие треки.
</p>

<p align="center">
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-1DB954?style=for-the-badge&labelColor=07140d"></a>
  <img alt="ponify-syncd" src="https://img.shields.io/badge/ponify--syncd-0.2.0-1DB954?style=for-the-badge&labelColor=07140d">
  <img alt="Go 1.27" src="https://img.shields.io/badge/Go-1.27-1DB954?style=for-the-badge&labelColor=07140d&logo=go&logoColor=white">
  <img alt="Protocol v2" src="https://img.shields.io/badge/protocol-v2-1DB954?style=for-the-badge&labelColor=07140d">
  <img alt="SQLite" src="https://img.shields.io/badge/SQLite-pure%20Go-1DB954?style=for-the-badge&labelColor=07140d&logo=sqlite&logoColor=white">
  <img alt="Tests" src="https://img.shields.io/badge/tests-go%20test%20%2B%2096%20pytest-1DB954?style=for-the-badge&labelColor=07140d">
  <img alt="Mascot" src="https://img.shields.io/badge/mascot-unicorn%20Ponify-6C4FF5?style=for-the-badge&labelColor=07140d">
</p>

<p align="center">
  <a href="https://r4r1ty-tech.github.io/ponify/"><b>Сайт проекта</b></a> ·
  <a href="#три-репозитория--один-продукт">Репозитории</a> ·
  <a href="#два-плеера--в-чём-разница">Плееры</a> ·
  <a href="#архитектура">Архитектура</a> ·
  <a href="#скриншоты">Скриншоты</a> ·
  <a href="#сервер-ponify-syncd">Сервер</a> ·
  <a href="#api">API</a> ·
  <a href="#быстрый-старт">Быстрый старт</a> ·
  <a href="docs/protocol.md">Протокол</a> ·
  <a href="docs/spec/README.md">Спецификация</a>
</p>

> **Ponify (ранее Spotik).** Проект переименован в Ponify: обновлены сервер (`ponify-syncd`), фетчер (`ponify-fetcher`),
> репозитории и клиентские бренды (приложения называются просто **Ponify**, ID `fun.r4r1ty.ponify`).
> Внутренние идентификаторы исходников в форках — каталог `data/spotik`, модуль `spotik-core`, классы `Spotik*` и
> ветка `spotik` — это технические детали реализации, а не название продукта.

<p align="center">
  <b>Документация:</b>
  <a href="docs/API.md">HTTP API сервера Ponify</a> ·
  <a href="docs/CLIENTS.md">Android и Linux клиенты</a> ·
  <a href="docs/protocol.md">Протокол синхронизации</a> ·
  <a href="PLAN.md">План и архитектура</a> ·
  <a href="docs/spec/README.md">Сборник ТЗ</a> ·
  <a href="app-linux/docs/PIXELPLAYER-UI-SPEC.md">UI Linux 1:1 PixelPlayer</a>
</p>

---

## Что такое Ponify

**Ponify** — личная музыкальная инфраструктура без облачного стриминга и подписок. На VDS стоит лёгкий сервер
**`ponify-syncd`** (Go + SQLite, версия `0.2.0`), который хранит только **манифест медиатеки** и **append-only журнал
операций** — без единого аудиофайла. Музыка (FLAC/Opus) лежит на ноутбуке (`~/Music/Ponify`) и телефоне (`Music/Ponify`).
Устройства обмениваются изменениями через HTTPS, разрешают конфликты через **HLC + LWW**, а недостающие треки каждое
устройство докачивает самостоятельно по рецептам источников (`torrent`, `youtube`, `soundcloud`, `soulseek`, `http`).

В этом репозитории — **серверная часть и ядро экосистемы**: `ponify-syncd`, фетчер `ponify-fetcher`, Python-инструменты,
E2E-контур, протокол v1/v2, тест-векторы, спецификация и каталог из 1745 треков.

### Почему Ponify

- **Аудио — только у тебя.** На сервере нет ни одного аудиофайла: только `ops` и материализованный снимок. База на VDS занимает килобайты–мегабайты, а не десятки гигабайт.
- **Честная синхронизация без «последний перезаписал всё».** Каждое поле трека имеет своего победителя по `(ts, device_id, op_id)`; HLC-время монотонно, редьюсер детерминирован и не зависит от порядка доставки операций.
- **Надёжный журнал.** `seq`-курсор для инкрементальной подписки, идемпотентность по `op_id`, tombstone'ы (`deleted`/`restore`) и обязательный первый синк `GET /v1/snapshot?include_deleted=1`.
- **Докачка там, где удобно устройству.** На Linux — внешний Go-бинарник **`ponify-fetcher`**, на Android — **встроенный в APK движок загрузки**: оба понимают рецепты `source`/`alt_sources` и проверяют аудио перед импортом.
- **Один протокол — несколько платформ.** Go-сервер и Kotlin-клиенты проходят одни и те же тест-векторы v1 (8 кейсов) и v2 (11 кейсов, `album_completion`).
- **Безопасность по умолчанию.** В БД только SHA-256 токенов и constant-time сравнение, `device_id` берётся из токена, rate limit `429 + Retry-After`, лимиты `1 MiB / 500 ops`, стабильный `413` без RST, структурные JSON-логи без токенов и тел запросов.

---

## Три репозитория — один продукт

Все три репозитория открыты (`public`) и собираются вокруг одного протокола. Общая точка входа —
**[r4r1ty-tech.github.io/ponify](https://r4r1ty-tech.github.io/ponify/)**.

| Репозиторий | Роль и бренд | Стек | Лицензия |
|---|---|---|---|
| **[r4r1ty-tech/ponify](https://github.com/r4r1ty-tech/ponify)** — этот репозиторий | Сервер **`ponify-syncd` 0.2.0**, фетчер **`ponify-fetcher`**, Python-инструменты, протокол v1/v2, тест-векторы, спецификация, каталог и E2E | Go 1.27, SQLite (`modernc.org/sqlite`, pure Go), Python 3.11+ | **MIT** (оригинальный код) |
| **[r4r1ty-tech/ponify-player](https://github.com/r4r1ty-tech/ponify-player)** | **Ponify для Android** — форк PixelPlayer `v1.0.0-alpha.40`. `applicationId` **`fun.r4r1ty.ponify`** (ранее `r4r1ty.player`), M3E-плеер, экраны «Синхронизация Ponify», «Любимые песни», «Альбомы», докачка в APK. Подробнее: [README.PONIFY.md](https://github.com/r4r1ty-tech/ponify-player/blob/spotik/README.PONIFY.md) | Kotlin, Jetpack Compose, Material 3 Expressive, Media3, Room, OkHttp, WorkManager | **GPL-3.0-or-later** (форк, `LICENSE`/`NOTICE` сохранены) |
| **[r4r1ty-tech/ponify-linux](https://github.com/r4r1ty-tech/ponify-linux)** | **Ponify для Linux** (ранее Spotik Linux) — форк Rustify `v6.1.2-beta`. App-id / MPRIS / keyring **`fun.r4r1ty.ponify`**, пакет **`ponify-linux`** (`/usr/bin/ponify-linux`), M3E-тема, новый UI 1:1 PixelPlayer, `spotik-core` (внутр. имя ядра), `--ponify-sync` CLI и systemd. Подробнее: [README.PONIFY.md](https://github.com/r4r1ty-tech/ponify-linux/blob/spotik/README.PONIFY.md) | Kotlin / Compose Multiplatform, Rust `core_engine`, Material 3 Expressive, MPRIS | **GPL-3.0-only** (форк, `LICENSE`/`NOTICE`/`THIRD-PARTY-NOTICES` сохранены) |

Атрибуция апстримов сохранена: `ponify-player` — форк [PixelPlayerHQ/PixelPlayer](https://github.com/PixelPlayerHQ/PixelPlayer),
`ponify-linux` — форк [PabloSoage/Rustify](https://github.com/PabloSoage/Rustify).

---

## Два плеера — в чём разница

Оба плеера называются **Ponify** и синхронизируются с одним `ponify-syncd`, но построены на разных апстримах под разные
устройства. Главное практическое отличие — **где живёт и как работает докачка аудио**:

<p align="center">
  <img src="docs/assets/devices-art.webp" alt="Плееры Ponify на телефоне и ноутбуке связаны потоком музыки" width="100%">
</p>

| Критерий | **Ponify для Android** (`ponify-player`) | **Ponify для Linux** (`ponify-linux`) |
|---|---|---|
| Платформа | **Android 11+** (`minSdk 30`, `targetSdk 37`), Pixel и другие смартфоны | **Linux desktop** (Fedora, Wayland / композитор **niri**, RPM `ponify-linux`) |
| Апстрим и лицензия | **PixelPlayer** `v1.0.0-alpha.40` · **GPL-3.0-or-later** | **Rustify** `v6.1.2-beta` · **GPL-3.0-only** |
| Стек и дизайн | Kotlin, Jetpack Compose, **Material 3 Expressive**, dynamic color, AMOLED, Media3, Room, Hilt, WorkManager | Kotlin / Compose Multiplatform + Rust `core_engine`, **M3E-тема** light / dark / AMOLED с палитрой цветовых пресетов (от лавандового `#6C4FF5` до лесного), шрифт Roboto Flex, иконки Material Symbols |
| Отличия в UI/теме | Палитра dynamic color + акцент Ponify, выразительные формы M3E, экраны синка, «Любимых» и «Альбомов» | **Новый UI 1:1 как в PixelPlayer**: боковая навигация (rail) «Главная · Поиск · Медиатека · Любимые · Альбомы · Синхронизация · Настройки», M3E-темы, исправленный **Ogg Opus** (`opus-pure`), **HiDPI на niri** |
| Локальная папка | `Music/Ponify` на общем накопителе через **MediaStore** | **`~/Music/Ponify`** на файловой системе (путь `library_root` / `--library`) |
| Чем синхронизируется | Модуль синхронизации внутри APK (`data/spotik`, отдельная Room БД, HLC/LWW, outbox, WorkManager) | Ядро `spotik-core` (внутр. имя модуля): SQLite WAL, HLC/LWW, outbox, сканер FLAC/Opus/MP3, `trash`/restore (30 дней), M3U |
| Как качает недостающее | **Внутри самого APK**: HTTP-исполнитель с докачкой `Range`/`If-Range`, проверкой формата, длительности (±3 с) и `sha256`, записью в MediaStore уже готов (**P7**). YouTube / торренты внутри APK (**P8**) — не начаты (`needs_manual` до реализации) | Через внешний **`ponify-fetcher`** из этого репозитория: HTTP, YouTube/SoundCloud (`yt-dlp`), torrent (qBittorrent), Soulseek + проверка `ffprobe`/`flac -t`/`sha256` |
| Планировщик синхронизации | WorkManager по ограничениям ОС (сеть, батарея, свободное место) | Headless CLI `/usr/bin/ponify-linux --ponify-sync` и systemd user **`ponify-sync.timer`** (раз в 5 мин, `Persistent=true`) |
| Плейлисты M3U | `liked_newest.m3u8`, `liked_oldest.m3u8`, `top_2026.m3u8` в **выбранную через SAF папку** | Те же три `.m3u8` в `<library>/.spotik/playlists/` (служебное имя папки внутреннее) + `wanted.json` |
| Где хранится токен | **Android Keystore** (при недоступности Keystore — только в RAM на сессию) | Файл `~/.config/ponify/token` с правами **`0600`** (и в GUI-экране синка, и в CLI); интеграция Secret Service keyring в GUI пока не подключена |
| Что вырезано из апстрима | Автоапдейтер GitHub удалён **полностью** (кода, permission, сервисов, экрана Updates нет) | Автоапдейтер, Spotify / YouTube Music / Drive / AI / подкасты / радио (скрыты), voice-модели, MCP, ServerLink, `rustify://` |
| Статус | **P0–P7 + ребрендинг Ponify — ACCEPT** (`fun.r4r1ty.ponify`); **P8/P9 не начаты** | **P0/L2/L3/HiDPI/ребрендинг/UI 1:1 PixelPlayer — ACCEPT**; проверено на локальном сервере и вложенном niri |

Подробные разборы «чем отличается от апстрима и друг от друга», сборка и ограничения каждого плеера:
- [Ponify для Android — `README.PONIFY.md`](https://github.com/r4r1ty-tech/ponify-player/blob/spotik/README.PONIFY.md)
- [Ponify для Linux — `README.PONIFY.md`](https://github.com/r4r1ty-tech/ponify-linux/blob/spotik/README.PONIFY.md)

---

## Архитектура

<p align="center">
  <img src="docs/assets/architecture.png" alt="Архитектура Ponify: клиенты для Linux и Android синхронизируют манифест с ponify-syncd по HTTPS, а аудио получают напрямую из источников" width="100%">
</p>

```mermaid
sequenceDiagram
    autonumber
    participant L as Ponify для Linux
    participant S as ponify-syncd (VDS)
    participant A as Ponify для Android
    L->>S: GET /v1/snapshot?include_deleted=1
    S-->>L: seq + все треки, включая tombstone
    L->>S: POST /v1/ops (outbox: HLC ts, op_id, set)
    S-->>L: accepted / duplicates, max_seq
    A->>S: GET /v1/ops?since=<seq>&limit=500
    S-->>A: новые операции
    A->>A: редьюсер → список недостающих на устройстве треков
    Note over L,A: аудио через сервер не идёт — каждое устройство качает само по рецепту source / alt_sources
```

**Принцип:** `ponify-syncd` — источник истины по метаданным; аудиофайлы принадлежат устройствам; источник каждого файла
описан рецептом `source`/`alt_sources` и подтверждается хешем `sha256`, форматом и длительностью.

Подробнее — [ARCHITECTURE.md](ARCHITECTURE.md), [docs/ADR-0003-pixelplayer.md](docs/ADR-0003-pixelplayer.md),
[docs/ADR-0004-linux-player.md](docs/ADR-0004-linux-player.md).

---

## Скриншоты

Реальные кадры актуальных сборок плееров **Ponify** с новым брендом. На Android — приложение `fun.r4r1ty.ponify`
после принятого ребрендинга. На Linux — **новый интерфейс 1:1 как в PixelPlayer** с боковой навигацией (rail) и темами
Material 3 Expressive.

### Ponify для Android

<table>
  <tr>
    <td align="center" width="20%"><img src="docs/assets/android-onboarding.webp" alt="Приветственный экран Ponify" width="100%"><br><sub>Онбординг «Ponify»</sub></td>
    <td align="center" width="20%"><img src="docs/assets/android-connect.webp" alt="Лист «Подключить Ponify»" width="100%"><br><sub>«Подключить Ponify»</sub></td>
    <td align="center" width="20%"><img src="docs/assets/android-sync.webp" alt="Экран «Синхронизация Ponify»" width="100%"><br><sub>«Синхронизация Ponify»</sub></td>
    <td align="center" width="20%"><img src="docs/assets/android-liked.webp" alt="Экран «Любимые песни»" width="100%"><br><sub>«Любимые песни»</sub></td>
    <td align="center" width="20%"><img src="docs/assets/android-albums.webp" alt="Экран «Альбомы»" width="100%"><br><sub>«Альбомы»</sub></td>
  </tr>
</table>

### Ponify для Linux — новый UI 1:1 как в PixelPlayer

Кадры полного окна Ponify (`1472×868`) с rail-навигацией: «Главная», «Любимые песни» и «Альбомы», «Синхронизация Ponify»,
медиатека и темы — тёмная, светлая и AMOLED.

| Главная «Ваш микс» с rail-навигацией (тёмная тема) | Главная (светлая тема) |
|---|---|
| ![Ponify для Linux — главная в тёмной теме](docs/assets/linux-home-dark.webp) | ![Ponify для Linux — главная в светлой теме](docs/assets/linux-home-light.webp) |

| «Любимые песни» — 25 из 25 на устройстве (тёмная тема) | «Любимые песни» (светлая тема) |
|---|---|
| ![Ponify для Linux — любимые песни, тёмная тема](docs/assets/linux-liked-dark.webp) | ![Ponify для Linux — любимые песни, светлая тема](docs/assets/linux-liked-light.webp) |

| «Альбомы» — прогресс и «Докачать альбом» | «Синхронизация Ponify» — сервер, ID и токен |
|---|---|
| ![Ponify для Linux — альбомы](docs/assets/linux-albums-dark.webp) | ![Ponify для Linux — синхронизация Ponify](docs/assets/linux-sync-dark.webp) |

| «Медиатека» с треками и мини-плеером (светлая тема) | «Вид и язык» — AMOLED и пресеты цвета |
|---|---|
| ![Ponify для Linux — медиатека в светлой теме](docs/assets/linux-library-light.webp) | ![Ponify для Linux — AMOLED-тема и цвета](docs/assets/linux-appearance-amoled.webp) |

---

## Компоненты серверного репозитория

| Путь | Что внутри |
|---|---|
| [`server/`](server/README.md) | **`ponify-syncd` 0.2.0** — Go 1.27 + SQLite (`modernc.org/sqlite`, pure Go, без cgo), один статический бинарник: HTTP API, op-log, HLC/LWW-редьюсер, токены, rate limiter, импорт каталога и `album_completion`, бэкап, Docker / systemd / Caddy-деплой |
| [`fetcher/`](fetcher/README.md) | **`ponify-fetcher`** — Go-исполнитель рецептов (`torrent` → qBittorrent Web API, `youtube`/`soundcloud` → yt-dlp, `soulseek` → slskd/manual, `http` → Range/416), проверка аудио (`ffprobe`, `flac -t`, полное декодирование, длительность ±3000 мс, `sha256`), state-очередь, `flock`, systemd-юниты; чистый stdlib, `CGO_ENABLED=0` |
| [`tools/`](tools/README.md) | Python-инструменты (только stdlib): `build_catalog.py`, `build_manifest.py --sources`, `build_album_completion.py`, `m3u.py`, `verify_audio.py`; 96 тестов `pytest` |
| [`docs/`](docs/spec/README.md) | [Протокол](docs/protocol.md) v1/v2 и тест-векторы ([v1](docs/protocol-test-vectors.json), [v2](docs/protocol-test-vectors-v2.json)), ADR-0002/0003/0004, планы интеграции Android/Linux, сборник ТЗ [`docs/spec/`](docs/spec/README.md), статика сайта `docs/index.html` и иллюстрации `docs/assets/` |
| [`scripts/`](scripts/e2e.sh) | Bootstrap окружения, герметичный E2E `e2e.sh` (сервер + 2 клиента), `android-test.sh`, `linux-e2e.sh` |
| [`catalog.jsonl`](catalog.jsonl), [`album-completion.jsonl`](album-completion.jsonl) | Каталог из **1745 треков** (168 алиасов у 151 трека, 99 `top_rank`) и данные v2 `album_completion` (42 альбома: 292 `update` + 124 `add` = 416 записей) |
| [`sources/`](SOURCES.md), [`sources.jsonl`](sources.jsonl) | Карта источников: `sources/sources.jsonl`, `coverage.json`, скрипты пересборки; 1484 YouTube-рецепта, 113 торрент-рецептов, 1919 `alt_sources` |
| [`ARCHITECTURE.md`](ARCHITECTURE.md), [`RESEARCH.md`](RESEARCH.md), [`SOURCES.md`](SOURCES.md), [`TORRENTS.md`](TORRENTS.md) | Архитектура, исследование, карта источников и торрент-пайплайн |

---

## Сервер `ponify-syncd`

Тонкий сервис синхронизации: **Go 1.27 + SQLite**, один статический бинарник, без внешних сервисов и без аудио.
Версия **0.2.0**, протокол **v2** (`protocol: 2`, feature `album_completion`) с полной обратной совместимостью с v1.

| Возможность | Как реализовано |
|---|---|
| **Op-log + LWW HLC** | Append-only журнал `ops`; для каждого поля трека хранится победитель `(ts, device_id, op_id)`. `ts` — HLC-формат `YYYY-MM-DDTHH:MM:SS.mmmZ`; `GET /v1/time` синхронизирует часы; защита от будущего `MaxFutureSkew = 5m`. Редьюсер не зависит от порядка операций |
| **Доставка по `seq`** | Монотонный `seq` (AUTOINCREMENT); `GET /v1/ops?since=<seq>&limit=<n>` отдаёт `ops`, `next_seq`, `has_more`; клиент сохраняет курсор в одной транзакции с применением операций |
| **Идемпотентность `op_id`** | `POST /v1/ops` принимает батч ≤500 операций; повторные `op_id` попадают в `duplicates` и не меняют журнал; батч валидируется целиком и пишется одной транзакцией |
| **Снимок и кэш** | `GET /v1/snapshot` / `/v1/tracks` — материализованный снимок (`tracks` отсортированы по `id`, `seq` консистентен в read-транзакции), кэшируется в памяти по `max_seq` |
| **Tombstone и первый синк** | `delete`/`restore` через `deleted`/`deleted_at`; `include_deleted=1` отдаёт tombstone'ы. Первый синк клиента: `snapshot?include_deleted=1` (+ у клиентов Ponify — точный replay `ops?since=0` для per-field клоков), далее `ops?since=<seq>` |
| **Протокол v2: `album_completion`** | Nullable-поле `{album, album_artist, complete, expected_total, expected_track_ids}` (ровно 5 ключей, `len(expected_track_ids) == expected_total`), участвует в LWW как единый скаляр, `null` очищает; `POST /v1/ops` и `import-album-completion`, схема БД не меняется |
| **Токены и доступ** | `token add <device_id>` — 32 случайных байта base64url, печатается один раз; в БД только `sha256(token)` hex, сравнение constant-time; `device_id` всегда из токена (`403 device_mismatch`), отзыв (`403 token_revoked`), bootstrap-токены через `--tokens` / `PONIFY_TOKENS`, права БД `0600` |
| **Rate limiting** | In-memory token bucket: неавторизованные **60 req/min** (burst 20) на IP, авторизованные **300 req/min** (burst 60) на `device_id`; `429 rate_limited` + `Retry-After` + `X-RateLimit-*`; `X-Forwarded-For` только от доверенных прокси, разбор справа налево; bounded LRU ≤10 000 bucket'ов |
| **Лимиты и `413`** | Тело `POST /v1/ops` ≤ **1 MiB**, батч ≤ **500** ops; `413 payload_too_large` с ограниченным drain до `4×MaxBodyBytes` и/или `Connection: close`, поддержка chunked, стабильно без RST |
| **Валидация** | Строгий JSON (неизвестные поля и trailing data запрещены), `path` — POSIX-относительный в Unicode NFC, запрет секретных ключей в `source`/`alt_sources` (`cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl`), канонизация `contexts`/`aliases`/`alt_sources` |
| **Импорт каталога** | `import-catalog` (строго v1) и `import-album-completion` (v2): детерминированные `op_id`, монотонный `ts` цепочки `catalog`, идемпотентный повторный импорт (`duplicates`, `accepted: 0`), валидация файла до записи |
| **Бэкап и restore** | `ponify-syncd backup <dest.db>` — `VACUUM INTO` через временный файл, fsync и атомарную публикацию `os.Link` (`0600`, не перезаписывает существующий); timer/скрипт ротации на 14 дней (`ponify-backup.timer`) |
| **Логи без секретов** | Структурный JSON в stderr/journald: `http_request` (метод, путь, статус, длительность, `device_id`, `client_ip`, байты), `rate_limited`, события жизненного цикла; без заголовков авторизации, токенов и тел запросов |
| **Деплой** | systemd-юнит `ponify-syncd.service`, [Dockerfile](server/Dockerfile), [docker-compose.yml](server/docker-compose.yml), [Caddyfile-сниппет](server/deploy/Caddyfile.player.snippet), бэкап-таймер `ponify-backup.timer`. Контейнер `ponify-syncd:local` (`read_only`, `cap_drop: ALL`, user `10001:10001`), данные `/var/lib/ponify` |
| **E2E-контур** | `scripts/e2e.sh` — герметичный сценарий «сервер + 2 клиента»: 25 треков (20 FLAC + 5 Opus), `include_deleted=1`, докачка `ponify-fetcher` по HTTP-рецепту, tombstone/restore, свежий клиент, M3U/`wanted`, 401/403/400/413/429, офлайн-outbox — **PASS=51 / FAIL=0** |

---

## API

Все ответы — `application/json; charset=utf-8`. Bearer-токен нужен для всех `/v1/*`, кроме `GET /v1/time`;
`GET /healthz` — вне `/v1` и без авторизации.

| Метод | Путь | Авторизация | Назначение |
|---|---|---|---|
| `GET` | `/healthz` | нет | `{status, version: "0.2.0", max_seq, protocol: 2, features: ["album_completion"]}` |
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
PONIFY_TOKEN='...'  # из ponify-syncd token add linux-laptop

# без авторизации
curl -s "$BASE/healthz"
curl -s "$BASE/v1/time"

# добавить операцию (add)
curl -s -X POST "$BASE/v1/ops" \
  -H "Authorization: Bearer $PONIFY_TOKEN" -H 'Content-Type: application/json' \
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
curl -s -X POST "$BASE/v1/ops" -H "Authorization: Bearer $PONIFY_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"ops":[{"op_id":"op-del-1","track_id":"trk_TEST00000001","ts":"2026-12-29T12:00:01.000Z","set":{"deleted":true}}]}'

# изменения и снимок
curl -s -H "Authorization: Bearer $PONIFY_TOKEN" "$BASE/v1/ops?since=0&limit=500"
curl -s -H "Authorization: Bearer $PONIFY_TOKEN" "$BASE/v1/snapshot?include_deleted=1"
```

Полный контракт (формат `set`, HLC, конфликты, коды ошибок, XFF, v2 `album_completion`) — в [docs/protocol.md](docs/protocol.md).

---

## Быстрый старт

Нужны **Go 1.27+** и **Python 3.11+** (для инструментов). SQLite в системе не нужен — драйвер pure Go.

### 1. Сервер `ponify-syncd`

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
curl -s -H "Authorization: Bearer $TOKEN" "http://127.0.0.1:8787/v1/snapshot?include_deleted=1" | head -c 200
```

CLI: `serve`, `token add|list|revoke`, `import-catalog`, `import-album-completion`, `backup`, `--version`.
Флаги `serve`: `--addr`, `--db`, `--tokens FILE|dev=token,...`, `--rate-limit-unauth-per-min`, `--rate-limit-device-per-min`,
`--rate-limit-burst`, `--rate-limit-unauth-burst`, `--rate-limit-device-burst`, `--trusted-proxies`.
Env-аналоги — с префиксом **`PONIFY_*`** (`PONIFY_DB`, `PONIFY_ADDR`, `PONIFY_TOKENS`, `PONIFY_RATE_LIMIT_*`, `PONIFY_TRUSTED_PROXIES`).
Подробности — в [`server/README.md`](server/README.md).

### 2. Фетчер `ponify-fetcher`, инструменты и E2E

```bash
# статический бинарник фетчера (чистый stdlib)
cd fetcher
go test ./...
CGO_ENABLED=0 go build -o ~/bin/ponify-fetcher ./cmd/ponify-fetcher

# инструменты: 96 тестов pytest
cd ..
python3 -m venv tools/.venv && tools/.venv/bin/pip install pytest
tools/.venv/bin/python -m pytest tools/tests -q

# герметичный E2E: сервер + 2 клиента, ~40 с, PASS=51 / FAIL=0
scripts/e2e.sh
```

Разовая докачка через `ponify-fetcher` против сервера:

```bash
export PONIFY_TOKEN   # экспортированный ранее токен устройства
ponify-fetcher sync --server http://127.0.0.1:8787 --token "$PONIFY_TOKEN" \
  --library ~/Music/Ponify --incoming ~/Downloads/ponify/incoming \
  --state ~/.local/state/ponify-fetcher/state.json --limit 20
```

Удобные флаги: `--dry-run` (показать план без скачивания), `--only <ISRC|track_id>`, `--retry-manual`, `--watch` (фоновый цикл). Подробности — в [`fetcher/README.md`](fetcher/README.md).

### 3. Подключить клиентов Ponify

- **Android (`ponify-player`):** соберите debug APK (`./gradlew :app:assembleDebug -Ppixelplayer.enableAbiSplits=false`) и установите через `adb install -r`. В приложении откройте **«Синхронизация Ponify»**, введите URL сервера (`https://…` или локальный `http://` через debug-переключатель с `adb reverse tcp:8787 tcp:8787`) и токен. Пошагово: [README.PONIFY.md](https://github.com/r4r1ty-tech/ponify-player/blob/spotik/README.PONIFY.md#быстрый-старт-с-сервером-ponify).
- **Linux (`ponify-linux`):** установите `ponify-linux` RPM (или распакованный дистрибутив `bin/Ponify`), создайте `~/.config/ponify/config.json` и `~/.config/ponify/token` (`0600`), запустите `/usr/bin/ponify-linux --ponify-sync --config ~/.config/ponify/config.json --once` или включите `systemctl --user enable --now ponify-sync.timer`. Пошагово: [README.PONIFY.md](https://github.com/r4r1ty-tech/ponify-linux/blob/spotik/README.PONIFY.md#запуск-токены-и-конфигурация).

---

## Структура репозитория

```text
ponify/
├── server/                    # ponify-syncd 0.2.0: Go 1.27 + SQLite
│   ├── cmd/ponify-syncd/      # CLI: serve, token, import-*, backup
│   ├── internal/api/          # HTTP API, auth, rate limiter, 413 drain
│   ├── internal/protocol/     # типы, валидация, HLC, редьюсер, catalog
│   ├── internal/store/        # SQLite: ops, tokens, snapshot, backup
│   ├── deploy/                # ponify-syncd.service, Caddyfile, ponify-backup.timer
│   └── Dockerfile, docker-compose.yml
├── fetcher/                   # ponify-fetcher: Go-исполнитель рецептов
│   ├── cmd/ponify-fetcher/
│   ├── internal/{engine,executors,verify,importer,state,qbit,...}
│   └── deploy/                # config.example.json, ponify-fetcher.service/timer
├── tools/                     # Python: каталог, манифест, v2, M3U, аудио
├── docs/
│   ├── protocol.md            # протокол v1/v2 (источник истины по API)
│   ├── protocol-test-vectors*.json
│   ├── ADR-000{2,3,4}-*.md     # решения по базе, Android, Linux
│   ├── spec/                  # сборник ТЗ: 01-PRODUCT … 10-OPEN-QUESTIONS
│   ├── index.html             # лендинг Ponify (GitHub Pages, main:/docs)
│   └── assets/                # banner.png, architecture.png, mascot.webp, og-image.png, скриншоты
├── scripts/                   # e2e.sh, android-test.sh, linux-e2e.sh, bootstrap
├── sources/                   # карта источников: sources.jsonl, coverage.json, скрипты
├── catalog.jsonl              # 1745 треков
├── album-completion.jsonl     # v2: 42 альбома, 416 записей
└── ARCHITECTURE.md, RESEARCH.md, SOURCES.md, TORRENTS.md, README.md, LICENSE
```

## Документация

- **[docs/spec/README.md](docs/spec/README.md)** — единая точка входа: статусы, быстрый старт, глоссарий, карта документов.
- **[docs/protocol.md](docs/protocol.md)** — протокол синхронизации v1/v2, API, редьюсер, лимиты, rate limit, импорт каталога и `album_completion`.
- **[docs/protocol-test-vectors.json](docs/protocol-test-vectors.json)** (v1, 8 кейсов) и **[docs/protocol-test-vectors-v2.json](docs/protocol-test-vectors-v2.json)** (v2, 11 кейсов) — обязательные тест-векторы для Go-сервера и Kotlin-клиентов.
- **[ARCHITECTURE.md](ARCHITECTURE.md)** — архитектура и план разработки; **[RESEARCH.md](RESEARCH.md)** — исследование; **[SOURCES.md](SOURCES.md)** и **[TORRENTS.md](TORRENTS.md)** — источники и торрент-пайплайн.
- **Компонентные README:** [server/README.md](server/README.md) (`ponify-syncd`), [fetcher/README.md](fetcher/README.md) (`ponify-fetcher`), [tools/README.md](tools/README.md).
- **Клиентские README форков:** [Ponify Android — README.PONIFY.md](https://github.com/r4r1ty-tech/ponify-player/blob/spotik/README.PONIFY.md), [Ponify Linux — README.PONIFY.md](https://github.com/r4r1ty-tech/ponify-linux/blob/spotik/README.PONIFY.md).
- **Сборник ТЗ:** [01-PRODUCT](docs/spec/01-PRODUCT.md), [02-DECISIONS](docs/spec/02-DECISIONS.md), [03-DATA-AND-SYNC](docs/spec/03-DATA-AND-SYNC.md), [04-SERVER-AND-DEPLOY](docs/spec/04-SERVER-AND-DEPLOY.md), [05-ANDROID-APP](docs/spec/05-ANDROID-APP.md), [06-LINUX-APP](docs/spec/06-LINUX-APP.md), [07-DOWNLOAD-AND-SOURCES](docs/spec/07-DOWNLOAD-AND-SOURCES.md), [08-DEV-WORKFLOW](docs/spec/08-DEV-WORKFLOW.md), [09-ROADMAP-AND-TASKS](docs/spec/09-ROADMAP-AND-TASKS.md), [10-OPEN-QUESTIONS](docs/spec/10-OPEN-QUESTIONS.md), [CHANGELOG](docs/spec/CHANGELOG.md).
- **ADR:** [ADR-0002 (история, Linthra)](docs/ADR-0002-app-base.md), [ADR-0003 (PixelPlayer)](docs/ADR-0003-pixelplayer.md), [ADR-0004 (Rustify)](docs/ADR-0004-linux-player.md).

> Во время параллельного ребрендинга Spotik → Ponify отдельные внутренние разделы документов `docs/spec/` и `ARCHITECTURE.md` могут временно содержать прежние названия путей и бинарников — целевые имена описаны в этом README и компонентных README `server/` и `fetcher/`.

## Статус и дорожная карта

Активная разработка, срез на **2026-12-30**. Статусы честные: реализованное не приравнивается к принятому (`ACCEPT`).

| Направление | Статус |
|---|---|
| Сервер `ponify-syncd` 0.2.0 | **Готово и принято (ACCEPT):** op-log/HLC/LWW, API, токены, rate limit, `413`, v2 `album_completion`, `import-album-completion`, backup, Docker/systemd. Ребрендинг `spotik-syncd` → `ponify-syncd` и env `PONIFY_*` выполнен; Go vet/build/test/-race зелёные |
| Фетчер `ponify-fetcher` | **Код принят (ACCEPT):** рецепты torrent / YouTube / SoundCloud / Soulseek / HTTP, проверка аудио, state, qBittorrent-очередь, systemd. Живой E2E с реальными аккаунтами — открыт (O2/O3) |
| Инструменты и каталог | **Готово:** 1745 треков, карта источников, `--sources`, v2 (42 альбома / 416 записей), 96 pytest |
| Герметичный E2E | **Принят:** `scripts/e2e.sh`, **PASS=51 / FAIL=0** (~40 с) |
| E2E-тестеры по аспектам | **6/6 PASS:** логин/авторизация, сервер/протокол, масштаб (20 000 ops за 0.65 с, snapshot 6869 треков 0.25 с, RSS 75–90 МБ), добавление треков, прослушивание/плеер, стиль/UI |
| **Ponify для Android** (`ponify-player`) | **P0–P7 и ребрендинг Ponify — ACCEPT.** P1–P2 (синк/HLC/Room), P3–P4 (сканер/ISRC/trash/M3U), P5–P6 (UI «Синхронизация», «Любимые», «Альбомы») и **P7 (HTTP-докачка в APK)** приняты (последний полный прогон — 4664 unit-теста, 0 падений; androidTest скомпилированы; smoke Tinydroid OK). **P8 (YouTube/торренты в APK) и P9 не начаты**; device-smoke MediaStore/SAF на реальном телефоне впереди |
| **Ponify для Linux** (`ponify-linux`) | **P0/L2/L3/HiDPI/ребрендинг/UI 1:1 PixelPlayer — ACCEPT.** M3E-тема (L2), prod-ядро синхронизации `spotik-core` (L3: SQLite, outbox, сканер, trash/restore, M3U, headless CLI `--ponify-sync`, systemd-таймер) и **HiDPI niri** приняты (`PASS=36/FAIL=0` в локальном E2E, окно `2867×1715` на 2880×1800 @ 1.75); ID `fun.r4r1ty.ponify` и пути `ponify` переведены. **Новый UI 1:1 как в PixelPlayer** принят: точные токены Pixel (seed `#6C4FF5`, 48 ролей, AMOLED), `MaterialShapes`, Roboto Flex, rail-навигация, экраны «Главная», «Поиск», «Медиатека», «Любимые песни», «Альбомы», «Синхронизация Ponify», Now Playing; E2E воспроизведения PASS (FLAC/Opus/MP3, MPRIS, PipeWire). Остаточные gate до прода: HCT, Secret Service keyring, fetcher bridge, подэкраны настроек |
| Деплой на VDS | **Открыт (O9):** целевая схема — `glebprod` + rootless Docker (`ponify-syncd:local`) + Caddy `player.r4r1ty.fun`, данные в `/var/lib/ponify`, ежедневные бэкапы `ponify-backup.timer`; живой HTTPS-прогон клиентов — после деплоя |

Подробная дорожная карта — [docs/spec/09-ROADMAP-AND-TASKS.md](docs/spec/09-ROADMAP-AND-TASKS.md),
открытые вопросы — [docs/spec/10-OPEN-QUESTIONS.md](docs/spec/10-OPEN-QUESTIONS.md).

## Лицензия, маскот и атрибуция

Оригинальный код этого репозитория (`server/`, `fetcher/`, `tools/`, `scripts/`, документация) распространяется
под лицензией **[MIT](LICENSE)**.

Клиентские приложения — отдельные открытые репозитории-форки со своими лицензиями и сохранённой атрибуцией апстримов:

- **[ponify-player](https://github.com/r4r1ty-tech/ponify-player)** (Ponify для Android) — форк
  [PixelPlayer](https://github.com/PixelPlayerHQ/PixelPlayer), лицензия **GPL-3.0-or-later**;
  `LICENSE`, `NOTICE` и `THIRD_PARTY_NOTICES.md` сохранены в репозитории форка.
- **[ponify-linux](https://github.com/r4r1ty-tech/ponify-linux)** (Ponify для Linux) — форк
  [Rustify](https://github.com/PabloSoage/Rustify), лицензия **GPL-3.0-only**;
  `LICENSE`, `NOTICE` и `THIRD-PARTY-NOTICES` сохранены в репозитории форка.

Маскот **Ponify** (белая пони-единорог с фиолетовой завитой гривой, изумрудным кулоном и ромбами) — оригинальный
иллюстративный персонаж, созданный для проекта. Проект не аффилирован с Hasbro и не использует официальные ассеты My Little Pony.

---

<p align="center">
  <a href="https://github.com/r4r1ty-tech/ponify">Сервер · ponify</a> ·
  <a href="https://github.com/r4r1ty-tech/ponify-player">Android · ponify-player</a> ·
  <a href="https://github.com/r4r1ty-tech/ponify-linux">Linux · ponify-linux</a> ·
  <a href="https://r4r1ty-tech.github.io/ponify/">Сайт проекта</a> ·
  <a href="docs/spec/README.md">Документация</a> ·
  <a href="LICENSE">MIT</a>
</p>
