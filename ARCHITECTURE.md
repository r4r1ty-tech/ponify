# Ponify — архитектура и план разработки

Дата: 2026-12-30. Статус: архитектурные решения синхронизированы с **ADR-0003** (Android — форк PixelPlayer; P0–P7 + ребрендинг Ponify ACCEPT; P8/P9 не начаты) и **ADR-0004** (Linux — Rustify, spike T11R ACCEPT — технический Go, Linux P0/L2/L3/HiDPI + ребрендинг ACCEPT, UI 1:1 PixelPlayer (L4) ACCEPT; E2E-тестеры 6/6 PASS; запасная Looper не требуется).
Связанные документы: `docs/API.md` (API `ponify-syncd`), `docs/CLIENTS.md` (клиенты Android/Linux), `docs/ADR-0003-pixelplayer.md`, `docs/ADR-0004-linux-player.md`, `docs/pixelplayer-integration.md`, `docs/linux-player-integration.md`, `docs/downloader-in-apk.md`, `docs/protocol.md`, `docs/protocol-test-vectors.json`, `docs/protocol-test-vectors-v2.json`, `docs/ADR-0002-app-base.md` (история), `docs/spec/*`, `PLAN.md` (корень, `app/`, `app-linux/`), `RESEARCH.md`, `TORRENTS.md`, `SOURCES.md`, `catalog.jsonl`.

> **Историческая пометка.** Ранние версии этого документа (и `docs/ADR-0002-app-base.md`, `docs/linthra-integration.md`) описывали единый кодбейс **Linthra** (Flutter UI + Rust-ядро) на Android+Linux и Termux-докачку. 2026-12-29 решение пересмотрено: Android переведён на нативный форк **PixelPlayer** (Kotlin/Compose, всё в APK, без Termux), Linux — на форк **Rustify** (Kotlin/CMP + Rust). Документы Linthra сохранены как исторические.

## 1. Цель и не-цели

**Цель.** Заменить Spotify связкой «ноутбук Fedora + Google Pixel» с единой медиатекой:
- на VDS (`glebprod`) — только манифест и журнал операций (килобайты–мегабайты), **без аудио**;
- аудио (FLAC/Opus) лежит локально на каждом устройстве (`~/Music/Ponify` на Linux, `Music/Ponify` на Android);
- изменение на одном устройстве (добавил/скачал/удалил/переименовал трек) уезжает в манифест на сервер;
- второе устройство при выходе в сеть подтягивает изменения и **само докачивает недостающие треки из исходников** (не с сервера);
- Android — нативный PixelPlayer-форк (Kotlin/Compose, Material 3 Expressive, dynamic color на Pixel, всё в APK: плеер, скан, синк, докачка); Linux — Rustify-форк (Compose Multiplatform, M3E-тема, синк/CLI, внешний `ponify-fetcher`) в едином визуальном стиле;
- Алексей (и агент) может **полностью автономно** собирать, устанавливать APK, запускать, снимать `logcat`, скриншоты, гонять автотесты и смотреть результат.

**Не-цели первого этапа.** Стриминг из интернета, шаринг с друзьями, веб-клиент, iOS/Windows, отказ от форков в пользу приложения с нуля, Termux-агент на Android.

## 2. Ключевые решения (ADR)

| # | Решение | Выбор | Почему | Запасной |
|---|---|---|---|---|
| A1 | Сервер | Go 1.27 (`modernc.org/sqlite`), один бинарник/образ; деплой на **`glebprod`** в **rootless Docker** (пользователь `deploy`, `/home/deploy/apps/ponify`, публикация только `127.0.0.1:18080→8787`), перед ним хостовый **Caddy** `https://player.r4r1ty.fun` (TLS, HSTS, лимит тела 2 MB, access-лог без credentials); ежедневный бэкап (`ponify-backup.timer`, ротация 14 дней) | VDS `moyavds` перегружена (ETL); `glebprod` уже держит Caddy/сайты и rootless Docker; контейнер `MemoryMax`-лимиты, read_only, `cap_drop: ALL` | Исторический вариант: systemd-юнит на `moyavds` (`server/deploy/ponify-syncd.service`) и Tailscale-only; сохраняется как альтернатива |
| A2 | Транспорт | **Публичный HTTPS** `https://player.r4r1ty.fun` (Caddy терминирует TLS, Let's Encrypt/ZeroSSL) + **Bearer-токены устройств**; rate limiting (`429 rate_limited` + `Retry-After`: неавторизованный bucket 60 req/min burst 20 на IP, авторизованный 300 req/min burst 60 на `device_id`); XFF только от доверенных прокси (loopback по умолчанию); Tailscale **не обязателен** (опция для локальных/Tailscale-стендов; на Android — существующий `LocalNetworkAccess`) | Телефон/ноутбук работают без Tailscale; публичный endpoint защищён Bearer+rate limit; `ponify-syncd` слушает loopback за Caddy | Локальный стенд `127.0.0.1:8787` / Tailscale; debug-флаг HTTP только для localhost |
| A3 | Формат | Append-only журнал операций (op-log) + материализованный снимок; `seq` для доставки, HLC-`ts` для конфликтов; идемпотентность `op_id`, tombstone-флаги; **первый синк — `GET /v1/snapshot?include_deleted=1`** (tombstone сохраняются, локальный скан не воскрешает удалённое); протокол v1; **v2 (`album_completion`) реализован и ACCEPT в сервере 0.2.0** (`docs/protocol.md` §10, `import-album-completion`, `protocol: 2`, `features: ["album_completion"]`, v2-векторы 11; деплой O9 — open) | Слияние без конфликтов, история/бэкап, безопасный первый синк | — |
| A4 | Базовое приложение | **Android:** форк **`PixelPlayerHQ/PixelPlayer`** v1.0.0-alpha.40 (`0343959…`), репо `r4r1ty-tech/ponify-player`, Kotlin/Compose, GPL-3.0-or-later, `applicationId = fun.r4r1ty.ponify`, имя **Ponify**, библиотека `Music/Ponify`, actions `fun.r4r1ty.ponify.*`, namespace остаётся `com.pixel.player` (legacy internal; launch-component `fun.r4r1ty.ponify/com.pixel.player.MainActivity`); **P0–P7 + ребрендинг ACCEPT; P8/P9 не начаты**. **Linux:** форк **`PabloSoage/Rustify`** v6.1.2-beta (`36a6147…`), Kotlin/CMP + Rust, GPL-3.0-only, **spike T11R ACCEPT (технический Go по ADR-0004)**; репо `r4r1ty-tech/ponify-linux`; **Linux P0/L2/L3/HiDPI + ребрендинг ACCEPT** (приложение **Ponify**, `fun.r4r1ty.ponify`, desktop `fun.r4r1ty.ponify.desktop`, MPRIS `org.mpris.MediaPlayer2.fun.r4r1ty.ponify`, package `ponify-linux`, `/opt/ponify-linux/bin/Ponify` + `/usr/bin/ponify-linux`, CLI `--ponify-sync`, systemd `ponify-sync.service/.timer`, namespace `com.varuna.rustify.*`/`spotik-core`/`Spotik*` — legacy internal), **UI 1:1 PixelPlayer (L4) — ACCEPT**; запасная — Looper 3.3.0 (не требуется) | Android: 7187★, M3E+dynamic color, ru 98.9%, Media3/скан/WorkManager/Keystore; Linux: тот же Kotlin/Compose/Material3 стек, RPM/AppImage, MPRIS, сканер с ISRC, M3U, внешние CLI-загрузчики | Android: Rhythm/Auxio; Linux: Looper, затем Linthra Linux-only. **История:** ADR-0002 Linthra (Flutter+Rust, Android+Linux) — superseded |
| A5 | Material 3 | Android: M3E из PixelPlayer (`dynamicLight/DarkColorScheme`, `MotionScheme.expressive()`, `SchemeExpressive`, M3E-формы/компоненты). Linux: тема Rustify переведена на M3E + light/dark/AMOLED (внутренние имена `SpotikTheme`/`SpotikDesignTokens`, `design-tokens.json` + тест паритета; L2/L3 ACCEPT). Шрифты: **Roboto Flex** (кириллица; Google Sans Flex без кириллицы не использовать для ru без fallback), Material Symbols; палитра из обложки/обоев/seed | Единый стиль Pixel↔Linux, Pixel dynamic color | Для Linux — fallback Looper с собственной темой |
| A6 | Синхронизация в приложении | Android: Kotlin-модуль `data/spotik/` внутри PixelPlayer (OkHttp + Room `SpotikDatabase` + WorkManager foreground, отдельная БД, HLC/редьюсер/outbox, экран статуса). Linux: **KMP-модуль `spotik-core`** (Kotlin/JVM, общий с Android, если spike подтвердит) или Rust-модуль + headless CLI/systemd timer. Тест-векторы `docs/protocol-test-vectors.json` обязательны для Go-сервера и Kotlin/JVM-клиентов (Rust — если используется) | «Патчим плеер под синхронизацию с нашим сервером»; один контракт и тест-векторы на все клиенты | Внешний CLI-агент, если встраивание в UI окажется тяжёлым |
| A7 | Докачка аудио | **Android:** встроенная в APK (`SpotikDownloadWorker` + `SpotikDownloadExecutor`): **P7 ACCEPT** — HTTP/верификатор/MediaStore writer/worker; **P8 не начат** — YouTube (NewPipeExtractor/InnerTubeX), торренты (libtorrent4j, T10, `docs/downloader-in-apk.md`), Soulseek — `needs_manual`; запись в `Music/Ponify` через MediaStore upsert `(RELATIVE_PATH, DISPLAY_NAME)` + `IS_PENDING`, M3U — SAF/абсолютные пути. **Linux:** внешний Go `ponify-fetcher` (qBittorrent Web API → yt-dlp → slskd → aria2) | На VDS аудио нет; телефон качает сам без Termux, всё в APK; Linux переиспользует готовые CLI | Ручной Seeker/LibreTorrent + скан; HTTP/manual |
| A8 | Автономное тестирование Android | Лёгкий ADB-совместимый раннер **Tinydroid** (50 МБ RAM) как основной, официальный AVD headless (`Joty_API34`) — эталон; `scripts/android-test.sh` по умолчанию работает с PixelPlayer APK, разрешает launch-component через `cmd package resolve-activity --brief`, проверяет `pidof`/`dumpsys` (не доверяет коду возврата `am start`) | Агент сам ставит APK, снимает `logcat`, скриншоты, гоняет тесты без Android Studio | AVD (`-no-window -no-audio -no-snapshot -memory 2048 -gpu off`), Waydroid/Halcyon при необходимости |
| A9 | Источники аудио | Торренты (apibay/TPB, RuTracker через VPN, LosslessClub, NNM) + fallback yt-dlp/Soulseek; карта в `SOURCES.md`/`sources.jsonl`; список источников и 10 тестовых треков — отдельная задача (T10+) | 1745 треков торрентами целиком не закрываются; нужен `source`/`alt_sources` с рецептами и ручным разбором | Deezer-превью/стрим не дают файл без ARL |

## 3. Общая схема

```
┌──────────────────────────── Linux (Fedora 45, niri) ────────────────────────────┐
│  Rustify-fork (Kotlin/CMP + Rust core; M3E-тема)       ponify-fetcher (Go CLI)   │
│  ├─ библиотека ~/Music/Ponify (FLAC/Opus, сканер, ISRC) ├─ qBittorrent Web API   │
│  ├─ spotik-core (KMP/JVM или Rust+CLI): HLC/outbox/ops  ├─ yt-dlp / slskd        │
│  ├─ playback (Rust Symphonia/cpal+libopus; MPRIS)       └─ пишет файлы в Music/Ponify │
│  └─ M3 UI: Библиотека/Плеер/Очередь/Синк/Альбомы                                       │
└──────────────────────────────────────────────────┬────────────────────────────────┘
                 │ HTTPS + Bearer (https://player.r4r1ty.fun)
                 ▼
┌────────────────────── VDS glebprod (13.143.234.228) ─────────────────────────────┐
│  Caddy :443 (TLS, HSTS, player.r4r1ty.fun → 127.0.0.1:18080, лог без токенов)    │
│    └─ rootless Docker (deploy): ponify-syncd Go+SQLite, 127.0.0.1:18080→8787     │
│         • /v1/time, /v1/ops, /v1/snapshot?include_deleted=1, /healthz            │
│         • ops: op_id, device_id, track_id, ts(HLC), set{...}; tokens SHA-256     │
│         • rate limit 429+Retry-After; ежедневный backup в host-каталог (14 дней)  │
│         • том /var/lib/ponify/manifest.db (килобайты-мегабайты, аудио НЕТ)       │
└──────────────────────────────────────────────────▲────────────────────────────────┘
                 │ HTTPS + Bearer (публичный интернет; Tailscale не обязателен)
┌──────────────────────────── Android Pixel ───────┴──────────────────────────────┐
│  PixelPlayer-fork APK (fun.r4r1ty.ponify, Kotlin/Compose, M3E+dynamic color)    │
│  ├─ локальная библиотека Music/Ponify (MediaStore, Media3 ExoPlayer)            │
│  ├─ data/spotik: OkHttp + Room SpotikDatabase + WorkManager foreground          │
│  ├─ встроенная докачка в APK: HTTP/YouTube/торренты (без Termux)                │
│  └─ «Любимые песни», «Альбомы» (+ album_completion), экран синка, M3U SAF       │
└─────────────────────────────────────────────────────────────────────────────────┘
```

Принцип: **сервер — единственный источник истины по метаданным; аудио — у устройств; источник аудио — по `source`/`alt_sources` рецепту на каждом устройстве.**

## 4. Сервер `ponify-syncd` (Go + SQLite)

### 4.1. Раскладка и деплой (`glebprod`, rootless Docker + Caddy)
- **Хост:** `glebprod` (`13.143.234.228`); rootless Docker пользователя `deploy` (`ssh glebprod-deploy`); проект в `/home/deploy/apps/ponify/` (`server/Dockerfile`, `docker-compose.yml`, `go.mod`, `cmd/`, `internal/`, `deploy/`).
- **Контейнер (T12-fix ACCEPT):** multi-stage `golang:1.27.4-alpine` → `alpine:3.22`, uid/gid `10001`, бинарник `/opt/ponify/ponify-syncd`, **ENTRYPOINT намеренно не задан** (используются явные команды/`--entrypoint`), `read_only: true`, `tmpfs /tmp:size=16m,mode=1777`, `cap_drop: [ALL]`, `no-new-privileges`, лимиты `cpus: 0.5`, `memory: 160M`, `pids: 64`; volume `ponify-data` (`/var/lib/ponify`, `manifest.db`); порт хоста `127.0.0.1:18080:8787` (наружу Docker не публикуется). Данные и секреты в репозиторий не попадают. Деплой не выполнялся (O9 open).
- **Публикация:** хостовый **Caddy** (`server/deploy/Caddyfile.player.snippet`): site `player.r4r1ty.fun` → `reverse_proxy 127.0.0.1:18080`, `request_body max_size 2MB`, HSTS, скрытие `Server`/`Via`/`X-Powered-By` (`defer`), access-лог без credentials; DNS A `player.r4r1ty.fun` → `13.143.234.228`; AAAA проверено — пусто (перепроверить перед Caddy/O9); TLS-сертификаты Caddy (Let's Encrypt/ZeroSSL). Применение конфигурации — root/Алексей на хосте (бэкап Caddyfile → `caddy validate` → `systemctl kill -s USR1 caddy`, при `admin off`; откат при проблемах с другими сайтами).
- **Альтернатива/история:** systemd-юнит `server/deploy/ponify-syncd.service` на `moyavds` (127.0.0.1:8787, `MemoryMax=128M`, `NoNewPrivileges`, `ProtectSystem=strict`) или Tailscale-only доступ; сохранён в репо, но целевой деплой — `glebprod` + Caddy.
- **Токены:** `device_id` + случайный 32-байтный bearer (base64url), печатается один раз; на сервере только `sha256(token)` hex, сравнение constant-time; `ponify-syncd token add <device_id>`; отзыв — `revoked=1`/удаление; токены не логируются.
- **Бэкап (T12-fix ACCEPT):** `deploy/ponify-backup.sh` + `ponify-backup.service/.timer` — **ежедневно 03:30 UTC**, бэкап через `docker exec` (внутри контейнера `VACUUM INTO`) + `docker cp` (не `docker compose cp`), `flock`/stale cleanup, уникальное имя `ponify-manifest-YYYYMMDD-HHMMSS.db`, ротация **14 дней** (`-mtime +13`) в `/home/deploy/backups/ponify/` (`~/backups/ponify`, 0700, вне каталога проекта); restore-test — на 18087.
- **Логи/метрики:** JSON-логи в stderr/journald/`docker logs`: `http_request` (method, path, status, duration_ms, device_id, client_ip, req/resp bytes), `rate_limited` (scope, client_ip, device_id, retry_after_s), жизненный цикл; без заголовков авторизации, токенов и тел. `/healthz` без авторизации, но под общим IP-лимитом.

### 4.2. Схема БД
```sql
CREATE TABLE ops (
  seq        INTEGER PRIMARY KEY AUTOINCREMENT,
  op_id      TEXT NOT NULL UNIQUE,
  device_id  TEXT NOT NULL,
  track_id   TEXT NOT NULL,
  ts         TEXT NOT NULL,          -- HLC, ISO-8601 с миллисекундами
  payload    TEXT NOT NULL,          -- JSON объекта set
  received_at TEXT NOT NULL
);
CREATE INDEX ops_track ON ops(track_id);
CREATE TABLE devices (device_id TEXT PRIMARY KEY, token_sha256 TEXT NOT NULL, created_at TEXT NOT NULL, last_seen_at TEXT, revoked INTEGER NOT NULL DEFAULT 0);
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT);
-- Снимок материализуется редьюсером из ops; кэшируется в памяти по max_seq.
```
`seq` — только порядок доставки. Победитель конфликта по каждому полю: max(`ts`, `device_id`, `op_id`); `ts` — гибридные логические часы: `now_utc` с поправкой `max(now, last+1ms)`; при старте клиент синхронизирует часы с сервером (`GET /v1/time`), `ts`/`deleted_at` не могут превышать серверное время >5 минут (`MaxFutureSkew = 5m`).

### 4.3. API
| Метод | Путь | Назначение |
|---|---|---|
| GET | `/healthz` | `{status:"ok", version, max_seq}` + (v2, сервер 0.2.0) `protocol: 2`, `features: ["album_completion"]`; без авторизации; подробности — `docs/API.md` |
| GET | `/v1/time` | серверное UTC-время `{time, unix_ms}` для HLC; без авторизации |
| POST | `/v1/ops` | батч `{ops:[{op_id, track_id, ts, set:{...}}]}` (≤500 оп/≤1 MiB); ответ `{accepted:[...], duplicates:[...], max_seq}`; идемпотентно по `op_id`; `device_id` берётся из токена (несовпадение в теле → `403 device_mismatch`) |
| GET | `/v1/ops?since=<seq>&limit=500` | `{ops:[...], next_seq, has_more}` |
| GET | `/v1/snapshot?include_deleted=0\|1` | `{seq, tracks:[...]}`; **для первого синка клиента — `include_deleted=1`** (tombstone обязателен), `include_deleted=0` по умолчанию — для отладки |
| GET | `/v1/tracks?include_deleted=0` | синоним снапшота для отладки |

Ошибки: `{"error":{"code","message"}}`: `400 invalid_json/bad_request/empty_batch/too_many_ops/invalid_op/invalid_query`, `401 unauthorized`, `403 token_revoked/device_mismatch`, `404 not_found`, `405 method_not_allowed`, `413 payload_too_large`, **`429 rate_limited` + `Retry-After`/`X-RateLimit-Limit`/`X-RateLimit-Remaining: 0`** (429 приоритетнее 401/403), `500 internal_error`. Подробности — `docs/protocol.md` (§6, §6.6).

### 4.4. Модель трека (канонический снимок)
```json
{
  "id": "trk_RUUM72100689",
  "isrc": "RUUM72100689",
  "title": "Но уже",
  "artists": ["LILDRUGHILL"],
  "album": "glow",
  "album_artist": "LILDRUGHILL",
  "release_date": "2021-08-13",
  "duration_ms": 125434,
  "track_no": 1,
  "disc_no": 1,
  "path": "LILDRUGHILL/glow/01 - Но уже.flac",
  "format": "flac",
  "size_bytes": 32123456,
  "sha256": "...",
  "source": {"type": "torrent", "infohash": "...", "files": ["..."], "quality": "flac_16_44100"},
  "alt_sources": [
    {"type": "youtube", "video_id": "...", "url": "https://...", "quality": "opus_128"},
    {"type": "soulseek", "query": "LILDRUGHILL Но уже", "quality": "flac"}
  ],
  "ids": {"spotify_track_id": "...", "deezer_id": null, "musicbrainz_recording_id": null},
  "contexts": ["liked"],
  "top_rank": null,
  "aliases": [{"spotify_uri": "...", "contexts": ["liked"], "top_rank": null}],
  "deleted": false, "deleted_at": null,
  "updated_at": "2026-12-29T12:00:00.123Z", "updated_by": "linux-laptop"
}
```
Правила:
- `id` — стабильный `trk_<ISRC>` для сидированных треков (ISRC в верхнем регистре); для треков без ISRC — `trk_<ulid>`.
- Один файл на уникальный ISRC (1745 треков); дубли строк CSV — в `aliases[]` (168 алиасов у 151 трека; 70 CSV-групп дублей; у Top 2026 — `top_rank`).
- `path` — POSIX-относительный от корня библиотеки (Linux `~/Music/Ponify`, Android `Music/Ponify`), без `..`, Unicode NFC; имя файла ≤255 байт. На Android клиентский `sanitizePathSegment` (NFC, `/`→`_`, trim, ≤255 UTF-8 байт, fallback `Unknown`).
- `set` в операциях: `{"add": {...}}`, `{"update": {...}}`, `{"deleted": true, "deleted_at": "..."}`, `{"restore": true}` — точные формы в `docs/protocol.md`.
- `source` — рецепт скачивания; никаких cookies/ARL/подписанных URL с секретами.
- **Tombstone:** удаление — `deleted=true`; на других устройствах файл → `trash/` на 30 дней (не мгновенный `rm`). `trash/` — **вне сканируемого корня** (Linux — application support/data dir; Android — `filesDir/spotik/trash/`, вне MediaStore и вне `Music/Ponify`), иначе сканер вернёт удалённое как новый `add`; для `trash/` действует явное исключение в сканере и тест «trash не сканируется». **Известный tombstone (`deleted=true` из `snapshot?include_deleted=1`/ops) запрещает автоматический `add`/`restore` при локальном скане** — только явный `restore` пользователем. Файл пропал локально, трек активен и ранее был — клиент докачивает; если никогда не был скачан — очередь `wanted`.
- **CUE:** на один `file_path` может быть несколько `Song` (CUE-треки с `cueStartMs`/`cueEndMs`) — на Android такие треки исключаются из Ponify-скана на MVP (или матчатся по `(file_path, cueStartMs, cueEndMs)` без sha256 файла); пустой `file_path` пропускается.
- **`album_completion` (v2, `docs/protocol.md` §10; реализовано в сервере 0.2.0, T2 v2 / `import-album-completion`):** в 0.2.0 добавлены поле `album_completion` (`album`, `album_artist` — непустая строка **или `null`**, не обязан совпадать с `track.album_artist`; у лайкнутых из `catalog.jsonl` он `null`; у сборников — канонический artist; `complete`, `expected_total`, `expected_track_ids`, LWW-скаляр, `null`-очистка), валидатор/редьюсер/снимок v2, `"protocol": 2`/`"features": ["album_completion"]` в `/healthz`, команда `import-album-completion` (расширенные поля `album_artist/track_no/.../source/alt_sources`, `trk_<ulid>` без ISRC), `docs/protocol-test-vectors-v2.json`, `tools/build_album_completion.py` (+ `album-completion.jsonl`). `import-catalog` остаётся строго v1 (до 0.2.0 сервер был v1 и отвергал `album_completion` `400 invalid_op`, расширенные поля/`trk_<ulid>` не принимались). **v1-fallback** клиента при старом сервере: «Альбомы» только по уже импортированным 1745 трекам (`liked`/`top2026`), группировка `(album_artist ?: artists[0], album)`, полнота — эвристика по `contexts`/локальной таблице, сборники могут разбиться; клиент не шлёт поле и не создаёт `add`, отсутствующие треки — «нет в манифесте»/`needs_manual`; v1-клиент игнорирует неизвестное поле в ответах (`ignoreUnknownKeys = true`).

### 4.5. Клиентский цикл синхронизации
1. Единый `Mutex` (single-writer) + проверить сеть/токен/аккаунт; `GET /healthz` (кэшировать; определить `protocol`/`features`/`max_seq`, не опрашивать в цикле).
2. `GET /v1/time` → offset/HLC (один запрос на цикл; помнить про неавторизованный bucket 60/min burst 20).
3. Локальный скан библиотеки (по расписанию + watcher/ContentObserver): сравнить с `local_tracks` (path, sha256, size, mtime, ISRC, cue-поля, track_id); сгенерировать исходящие ops (новые локальные файлы, переименования, удаления после grace-периода). **Не создавать авто-`add` для известного tombstone**; CUE/пустые пути пропускать.
4. `POST /v1/ops` батчами ≤500/≤1 MiB → пометить отправленные (`accepted`/`duplicates`) в outbox. Ошибки: `429` → ждать `Retry-After` (+ jitter), без шторма; `401/403` → `needsAuth` без ретрая; `400` → op в quarantine без бесконечного повтора; `413` → уменьшить батч; `5xx`/сеть → backoff.
5. Pull: если курсор пуст — **`GET /v1/snapshot?include_deleted=1`** (сохранить треки и tombstone, курсор `seq`); **replay `GET /v1/ops?since=0`** (пагинация до `has_more=false`) для точных per-field клоков без изменения протокола (PM решение; fallback seeded с `warn`, если replay недоступен); затем `GET /v1/ops?since=cursor` в цикле; применить к локальному состоянию (редьюсер/HLC) и сохранить новый `cursor` в той же транзакции.
6. Для активных треков без локального файла — поставить в `wanted` (Android: встроенный загрузчик; Linux: `ponify-fetcher`); при исчерпании рецептов/неподдерживаемом источнике — `needs_manual`; для v2 — перестроить `spotik_album_completion`.
7. Перегенерировать локальные M3U (`liked_newest.m3u8`, `liked_oldest.m3u8`, `top_2026.m3u8`) атомарно (tmp+rename, под общим мьютексом); в M3U — абсолютные файловые пути (**не** `content://`): Linux `~/Music/Ponify/<rel>`, Android `<volumeRoot>/Music/Ponify/<rel>` из `StorageVolume`/`MediaStore` volume (primary `/storage/emulated/0/...`, secondary `/storage/XXXX-XXXX/...`; не хардкодить primary); на Android запись аудио — MediaStore upsert по `(RELATIVE_PATH, DISPLAY_NAME)` с `IS_PENDING`, M3U — SAF write grant (`DocumentsContract.createDocument`) или MediaStore; уведомить плеер/медиаскан.
8. Повторить pull, если пришли новые операции; записать статус в UI (last sync, cursor, pending ops, missing count, ошибка/`rateLimitedUntil`).
Офлайн: ops копятся в outbox, повтор при появлении сети; `op_id` защищает от дублей.

## 5. Приложения

### 5.1. Android — форк PixelPlayer (Kotlin/Compose, всё в APK)
- **База:** `PixelPlayerHQ/PixelPlayer` v1.0.0-alpha.40 (`0343959…`), GPL-3.0-or-later; `applicationId = fun.r4r1ty.ponify`, имя `Ponify`, namespace `com.pixel.player`; полный план — `docs/pixelplayer-integration.md`, решение — `docs/ADR-0003-pixelplayer.md`.
- **Стек:** Kotlin 2.5.0, AGP 9.5.3, Gradle 9.9.4, JDK 21, compileSdk 37.1/targetSdk 37/minSdk 30, NDK 27.2.12479018/CMake 3.22.1; Compose BOM 2026.12.00, M3E + dynamic color, Media3 1.10.1 + FFmpeg/MIDI, Hilt, Room 2.8.5, WorkManager 2.12.0, OkHttp 5.5.1/Retrofit 3.0.0, kotlinx.serialization 1.13.0, `security-crypto` 1.1.0, TagLib/jaudiotagger.
- **Модуль `data/spotik/`** (отдельная `SpotikDatabase`, не трогает `PixelPlayerDatabase`): API-клиент (HTTPS+Bearer, `/healthz` protocol, `/v1/time`, `/v1/ops`, `/v1/snapshot?include_deleted=1`, `429`/`Retry-After`, ошибки без зацикливания), HLC, детерминированный редьюсер + тест-векторы (Go↔Kotlin/JVM паритет canonical JSON), `local_tracks` (ISRC/sha256/size/mtime, CUE/пустой путь пропуск), `outbox_ops`, `sync_state` (cursor/seq), `wanted`, `spotik_song_map`, `album_completion_json`/`spotik_album_completion`; `SpotikSyncWorker` (WorkManager foreground `dataSync`, unique work, retry/backoff с `Retry-After`), `SpotikSyncCoordinator`, `SpotikLibraryMutex` (single-writer sync/downloader/M3U), `SpotikPaths.sanitizePathSegment`.
- **Токен/безопасность:** `SpotikAccountStore` в `CredentialPreferences` (Android Keystore); при `isFallback=true` токен **не сохраняется** в plain-fallback; `network_security_config` domain-config для `player.r4r1ty.fun` (`cleartextTrafficPermitted="false"`, только system CA), OkHttp `ConnectionSpec.MODERN_TLS`, проверка схемы/редиректов, `Authorization` редактируется в логгере; локальные/Tailscale URL — `LocalNetworkAccess`/`LocalNetworkAccessCard`.
- **Встроенная докачка:** `SpotikDownloadWorker` (foreground `dataSync`) + `SpotikSourceResolver`/`SpotikDownloadExecutor`: HTTP (OkHttp, Range/`If-Range`/`416`, sha256 mismatch → одна перекачка → `failed`/`needs_manual`), YouTube (NewPipeExtractor/InnerTubeX, T10), торренты (libtorrent4j, T10), Soulseek → `needs_manual`; staging `filesDir/spotik/staging/`, `trash/` `filesDir/spotik/trash/` (30 дней); запись в `Music/Ponify` через MediaStore upsert по `(RELATIVE_PATH, DISPLAY_NAME)` + `IS_PENDING` (очистка незавершённых), `sanitizePathSegment`; `docs/downloader-in-apk.md`.
- **UI:** «Любимые песни» (треки с `contexts` `liked`, 1743), «Альбомы» (лайкнутые + полные/`album_completion`, v1/v2), экран синка (статус, курсор, outbox, `wanted`, ошибки/rate-limit, кнопки «Синк»/«Докачать», ввод URL/токена, SAF-папка `Music/Ponify`), настройки; Material 3 Expressive + dynamic color через `PixelPlayerTheme`; ru-строки; шрифт для ru — Roboto Flex (Google Sans Flex без кириллицы).
- **Бренд/апдейтер:** automation-действия/shortcuts/`MainActivityIntentContract` → `fun.r4r1ty.ponify.*`; launch-component `fun.r4r1ty.ponify/com.pixel.player.MainActivity`; **встроенный апдейтер апстрима полностью отключён** (`updateCheckScheduler.start()`, `UpdateCheckWorker`, `UpdateInstallReceiver`, `UpdateDownloadService`, `UpdateNotifications`, `AppUpdateManager`, `REQUEST_INSTALL_PACKAGES`, `ACTION_OPEN_UPDATES`/`Screen.Updates`/`Destination.UPDATES`, `FDROID_REPO`/`parseFdroidPackage`); атрибуция PixelPlayer/GPL сохранена.
- **Статус (2026-12-30):** форк `app/` (`r4r1ty-tech/ponify-player`, PixelPlayer `v1.0.0-alpha.40`, ветка `spotik`, коммиты `2dd6743a6`, `11b25aa0b`); **P0–P7 + ребрендинг Ponify ACCEPT** (приложение **Ponify**, `fun.r4r1ty.ponify`, `app_name=Ponify`, `Music/Ponify`, actions `fun.r4r1ty.ponify.*`, fastlane Ponify; namespace `com.pixel.player`, `data/spotik`, `Spotik*`, `spotik_*`, `spotik_database.db`, `spotik_credentials`/`spotik_prefs` — legacy internal; апдейтер полностью удалён — `data/update`, manifest permission/receiver/service, UI/настройки/тесты; network config `player.r4r1ty.fun`; backup исключения; unit 4663 теста P7 rfix зелёные, после ребрендинга — 617 suites / 4664 теста (0 failures/errors/skipped), lint 0 errors, release unsigned, smoke Tinydroid OK); **P1–P2 ACCEPT** (`data/spotik/` — 8 таблиц Room `spotik_database.db` **v1 сразу с `album_completion_json`**, без миграции 1→2 под поле; HLC/редьюсер v1/v2, строгий OkHttp API, Keystore/fallback, репозиторий, replay ops `since=0` для точных клоков, fallback seeded с warn); **P3–P4 ACCEPT** (сканер/ISRC/sha256/ULID/trash/матчер/M3U + `SpotikSyncWorker`/Coordinator/хуки); **P5–P6 ACCEPT** (UI «Любимые»/«Альбомы»/«Синк»/онбординг/настройки); **P7 ACCEPT** (HTTP-докачка/верификатор/MediaStore writer/worker, Room v2 `spotik_downloads` + `MIGRATION_1_2`); **P8 (YouTube/торрент/Soulseek-исполнители) и P9 (namespace) не начаты**. Апстрим: `v1.0.0-alpha.40` (альфа; Room v1 до 1.0.0), AI-контрибьютор `google-labs-jules[bot]` (539 коммитов), MediaStore-only, нет ISRC/sha256 в `songs` — компенсируется модулем Ponify.

### 5.2. Linux — форк Rustify (spike T11R ACCEPT — технический Go; Linux P0/L2/L3/HiDPI + ребрендинг ACCEPT; UI 1:1 PixelPlayer (L4) ACCEPT)
- **База:** `PabloSoage/Rustify` v6.1.2-beta (`36a6147…`), GPL-3.0-only, Kotlin 2.5.0 / Compose Multiplatform 1.13 / Material3 1.13 / Ktor 3.6.3 / OkHttp 5.5.1 + Rust `core_engine` (reqwest/rustls, lofty, souvlaki/MPRIS, cpal/symphonia; SQLite/Room в апстриме нет — слой `spotik-core` добавляется); подробно — `docs/ADR-0004-linux-player.md`, `docs/linux-player-integration.md`, `docs/spec/06-LINUX-APP.md`.
- **Spike T11R (ACCEPT, технический Go):** desktop-сборка `-Prustify.loginHelper=false`, niri/XWayland, MPRIS, FLAC+Opus (pure-Rust `opus-pure 0.2.7`, 164 unsafe SIMD — нужен conformance/libopus-fallback до прода), `SpotikTheme`-прототип (M3E API CMP 1.13, light/dark/AMOLED, WCAG), `spotik-core` JVM (HLC, 8 векторов v1, живой контракт, 429/Retry-After, token-file 0600), CLI `--ponify-sync`, RPM; ограничения: Seek O(n), только Ogg Opus (не WebM), `duration_ms` None для Opus → crossfade/BPM, `spotik-core` прототип (seed-штампы, `trk_local_hash`, нет SQLite/outbox/KMP). Формальный §13-чеклист Go — до MVP.
- **Linux P0/L2/L3/HiDPI + ребрендинг (ACCEPT):** приложение **Ponify**; app-id/desktop/MPRIS/keyring `fun.r4r1ty.ponify`, desktop `fun.r4r1ty.ponify.desktop`, MPRIS `org.mpris.MediaPlayer2.fun.r4r1ty.ponify`; RPM/package `ponify-linux`; бинарь `/opt/ponify-linux/bin/Ponify` + `/usr/bin/ponify-linux`; CLI `--ponify-sync`; systemd `ponify-sync.service/.timer`; env `PONIFY_UI_SCALE`/`PONIFY_TEST_*`; namespace `com.varuna.rustify.*`, `spotik-core`, классы `Spotik*` — legacy internal (WM_CLASS — остаточный риск); данные `~/.local/share/ponify` (`ponify/ponify.sqlite`), конфиг/секреты `~/.config/ponify` (token fallback 0600), состояние `~/.local/state/ponify`, кэш `~/.cache/ponify`, библиотека `~/Music/Ponify`; апстрим-обновления/ProblemReport/voice `MODEL_URLS`/MCP (порт 39517)/ServerLink/`rustify://`/sponsors отключены; `SpotikMode`/`SpotikUiPolicy` скрывает чужие разделы (O12 default), CommandPalette/Visualizer сохранены; App Links/апстрим-хосты в Android-модуле почищены; Rust-тест voice `fetch_model` без сети; `SpotikSecrets` унифицирован с TokenStore; NOTICE BSD-3 `opus-pure`; иконка 512; RPM пересобран. **L2** — M3E-тема/токены/Roboto Flex/Material Symbols/OKLCH-миграция (~100+ UI-файлов); **L3** — prod `spotik-core`: SQLite schema 2 (7 таблиц), первый синк + replay `since=0`, outbox/split/quarantine, сканер/trash/restore/`wanted`/M3U, headless CLI, systemd, live E2E `PASS=36/FAIL=0`; **HiDPI-фикс niri** — `PONIFY_UI_SCALE` → `ui_scale` → niri IPC → AWT → `GDK_SCALE` → 1.0. **UI 1:1 PixelPlayer (L4) — ACCEPT** (ревьюер; после фиксов: desktop-only PonifyShell, рабочая CommandPalette, оживлённые контролы, 9 локалей/195 ключей строк, полные скриншоты 1472×868; тесты 43 PASS: SpotikThemeTest 12, SpotikP0ContractTest 9, SpotikUiLogicTest 7, SpotikBridgeTest 7, LanguagesTest 2, StringsTest 7; приняты фиксы rail 232 dp `f7bdd29f` и Shuffle/Repeat `c245f09a`, живой E2E PASS): тема/токены/формы/типографика PixelPlayer (`#6C4FF5`, fallback-схемы, AMOLED, MaterialShapes, Roboto Flex), PonifyShell, экраны «Любимые»/«Альбомы»/«Синхронизация», DesktopPonifyBridge → `spotik-core`; остаточные gate до прода (не блокируют ACCEPT): HCT-палитра для не-`#6C4FF5` seed, Secret Service keyring (сейчас token-file 0600), 7 локалей (`de/en/es/fr/it/ja/pt/zh` — english fallback), 5 подэкранов настроек открывают legacy SettingsScreen, golden-тесты, subset шрифтов, формальный §13-чеклист Go.
- **Синк:** модуль `spotik-core` (Kotlin/JVM, внутреннее имя; prod L3 ACCEPT): SQLite schema 2 (`~/.local/share/ponify/ponify/ponify.sqlite`), HLC/редьюсер/векторы v1/v2, API/429/`Retry-After`, outbox/split/quarantine, сканер/trash/restore/`wanted`/M3U, CLI `--ponify-sync`, systemd; `contexts` read-modify-write; первый синк `include_deleted=1` + replay ops `since=0` для точных клоков; тест-векторы обязательны; формат интеграции с фетчером — O16 (bridge впереди).
- **Докачка:** внешний Go `ponify-fetcher` (qBittorrent/yt-dlp/slskd) — Linux-контур, `ponify-fetcher` bridge и systemd timer ещё впереди (O21 код ACCEPT); `wanted`-очередь.
- **Тема:** `SpotikTheme`/`SpotikDesignTokens` (внутренние имена); **L2 ACCEPT**, **UI 1:1 PixelPlayer (L4) — ACCEPT** (light/dark/AMOLED, палитра из обложки/`matugen`/seed `#6C4FF5`, fallback-схемы, Roboto Flex, Material Symbols/MaterialShapes, `design-tokens.json` + тест паритета); HCT/subset шрифтов — тех. долг.
- **Упаковка:** RPM/AppImage (jpackage, opt-in `-Prustify.desktop=true`, package `ponify-linux`, `/opt/ponify-linux/bin/Ponify`, `/usr/bin/ponify-linux`, desktop `fun.r4r1ty.ponify.desktop`, `packaging/systemd/ponify-sync.{service,timer}`); Flatpak — опционально (O11); MPRIS, Secret Service (`service=fun.r4r1ty.ponify`)/`~/.config/ponify/token` 0600; `trash/` `~/.local/share/ponify/ponify/trash/` вне сканируемого корня.
- **Запасная:** **Looper** 3.3.0 (Flutter, mpv/libmpv — FLAC/Opus, MPRIS, RPM/DEB/AppImage, ru почти полный; синк/БД/тесты/M3U-экспорт писать самим) — не требуется после T11R ACCEPT (технический Go); Linthra Linux-only — исторический третий резерв (AGPL, нет ru/M3E).

### 5.3. Material Design 3 (единый стиль)
- **Android:** `PixelPlayerTheme` — dynamic color API 31+ (`dynamicLight/DarkColorScheme`), пресеты, AMOLED, `MotionScheme.expressive()`, `SchemeExpressive` для обложек, M3E-формы (`ShapeCache`), `ExpressiveEmptyState`/expressive-компоненты.
- **Linux:** `MaterialExpressiveTheme`/`MotionScheme.expressive()`, light/dark/AMOLED, палитра из обложки / `matugen` / системного акцента / seed; Material Symbols; Roboto Flex (кириллица).
- **Типографика:** Roboto Flex (OFL, кириллица) как основной для ru; Google Sans Flex (`gflex_variable.ttf`) без кириллицы — только с проверенным fallback/для латиницы; шрифты бандлить.
- **Токены:** радиусы 4/8/12/16/20/28/32/48, spacing 4/8/12/16/24, tonal surfaces (`surfaceContainer*`), motion-пружины где доступны.
- **Экраны:** Библиотека (Треки/Альбомы/Артисты/Плейлисты, поиск, фильтры-чипы), Now Playing (полноэкранный, фон от обложки), Очередь (ModalBottomSheet), Mini-player, «Любимые песни», «Альбомы» (+ `album_completion`), Синк (статус, cursor, pending, `wanted`, «Синк», «Докачать»), Настройки (тема, сервер, устройство, папка, хранилище, логи/экспорт).
- **Локализация:** Android — `values-ru` (3381/3418 ключей PixelPlayer) + новые `strings_spotik.xml` (ru/en); Linux — ru/en; русские названия не транслитерировать.

## 6. Catalog, источники и первичное сидирование

### 6.1. Каталог
- `catalog.jsonl` (готов): 1745 уникальных `trk_<ISRC>`; поля `title`, `artists[]`, `album`, `release_date`, `duration_ms`, `label`, `spotify_uri`, `spotify_track_id`, `added_at`, `contexts`, `aliases[]`, `top_rank`.
- 1814 + 99 строк CSV (`Liked_Songs.csv` + `Your_Top_Songs_2026.csv`): **1745 треков**, **168 алиасов у 151 трека**, **70 CSV-групп дублей ISRC**; `top_rank` 1–99 по порядку строк CSV (у Top нет `Added At`).
- **Полные альбомы (`album_completion`, сервер 0.2.0 — ACCEPT, T2 v2):** `tools/build_album_completion.py` (флаги `--strict`/`--dry-run`/`--stats-json`/`--missing-file`/`--album-artist-overrides`/`--with-search-recipes`/`--include-anomalies`) и `import-album-completion` формируют список полных альбомов + недостающие (не-лайкнутые) треки с `contexts: ["album_complete"]`, расширенными полями (`album_artist`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source`, `alt_sources`, `trk_<ulid>` — ULID 26 Crockford при отсутствии ISRC) и v2-полем `album_completion` (детерминированный `op_id="album-completion:<track_id>:<sha16>"`, `docs/protocol.md` §10); сгенерирован `album-completion.jsonl` (42 альбома: 292 update + 124 add = 416; 8 аномалий Deezer по `--include-anomalies`; 444 сингла исключены; 2 warning MUSIC 35/30, Title Tk 4/3). Схема БД не менялась, старые треки `album_completion: null`, откат на v1 — только без v2-операций; деплой на `glebprod` — O9 (open). v1-клиент показывает только уже импортированные 1745 треков и не создаёт `add`.
- Инструменты импорта: `tools/build_catalog.py`, `tools/build_manifest.py` → снимок для сервера и M3U; `tools/build_album_completion.py` → `album-completion.jsonl` (v2) и `ponify-syncd import-album-completion`.

### 6.2. Источники (`source`/`alt_sources`, `SOURCES.md`/`sources.jsonl`)
- **Торренты:** apibay/TPB (западные, magnet без регистрации), RuTracker (русские дискографии, нужен аккаунт+VPN, Cloudflare), LosslessClub (FLAC, свободная регистрация), NNM-Club, RuTor; покрытие — сопоставление по названию+длительности ±2–3 с, выборочная загрузка (`filePrio=0`/`Priority.IGNORE` для лишних файлов).
- **Fallback:** yt-dlp (обновить до 2026.12.12+, JS-runtime Deno/Node, PO-token-провайдер; Opus/AAC ~128–160k, помечать `lossy`), Soulseek (`slskd` на Linux, `needs_manual`/Seeker на Android) для редкого/отсутствующего, Bandcamp/archive.org где легально.
- Deezer API — только метаданные/обложки/подсказки (1733/1745 ISRC); без ARL полный трек не скачать.
- Пайплайн сидирования: раздача → qBittorrent (Web API, категория `ponify`, `~/Downloads/ponify/incoming`) → отбор/проверка (`flac -t`, `ffprobe`, `ffmpeg -f null -`, длительность ±3 с, `sha256`) → `beets` 2.15 (`autotag: no`, канон из CSV, пути `$albumartist/$album/$track $title`, `asciify_paths: false`, обложки, ReplayGain) → файл в `~/Music/Ponify` → манифест (`source`, `path`, `sha256`, `size_bytes`).
- Автоматизация: Linux `ponify-fetcher` читает `wanted` (треки манифеста без локального файла), ищет рецепт, качает, проверяет, атомарно переносит, пишет op `add/update` в outbox; ручной разбор — `needs_manual` в UI. Android — встроенный загрузчик в APK (§7).

## 7. Докачка

### 7.1. Android — встроенный загрузчик в APK (`docs/downloader-in-apk.md`, T10)
- Без Termux и Python: `NewPipeExtractor` v0.27.2 (YouTube, lossy Opus/AAC; `youtubedl-android` отклонён), `libtorrent4j` 2.1.0-39 (in-process libtorrent, выборочные файлы, seeding off, 16 KB alignment), HTTP — существующие OkHttp/`PartialDownload`/`CloudStreamSecurity` + sha256, Soulseek — `needs_manual`.
- `SpotikDownloadWorker` (WorkManager foreground `dataSync`) + `SpotikDownloadExecutor` (HTTP/YouTube/torrent), staging `filesDir/spotik/staging/`, проверка длительности/формата/декода (TagLib + Media3 FFmpeg), `SpotikMediaStoreWriter` (MediaStore upsert `(RELATIVE_PATH, DISPLAY_NAME)`, `IS_PENDING`, `Music/Ponify`), `SpotikLibraryMutex` (single-writer), очистка `IS_PENDING` при сбое, `needs_manual` при отсутствии рецептов (`no_source_recipe`).
- Очередь/состояния: `pending → searching → downloading → verifying → importing → done | needs_manual | failed`; идемпотентность по `(isrc, sha256)`; ретраи с backoff; кнопка «Докачать»/«Докачать альбом» всегда доступна; `trash/` 30 дней.

### 7.2. Linux — внешний `ponify-fetcher` (Go)
- Go-бинарник (Linux x86-64; Termux-вариант больше не нужен — исторический ADR-0002); режимы `sync`, `--watch`/systemd timer (5–10 мин), `--only <isrc>`, `--dry-run`.
- Исполнители: `torrent` → qBittorrent Web API (add-running → ожидание filelist `qbt.metadata_timeout` 2m → stop → `filePrio` → start; существующие торренты; очистка через state `torrent_hash`/`cleanup_hash`; seeding off по умолчанию: stop после импорта при `delete_after_import=false`, delete при true; `.torrent`-URL без infohash — `ListHashes`/неоднозначность/удаление нового); `youtube` → `yt-dlp -x --audio-format opus` (+ `youtube.proxy`/`PONIFY_YOUTUBE_PROXY`, схемы socks5/socks5h/http/https, маскировка); `soundcloud` → yt-dlp (`url`/`scsearch1`, lossy-only, `isLossyOnlyRecipeType`); `soulseek` → slskd REST (`/api/v0/searches`, transfers); `http` → aria2/curl; единый `IsLosslessFormat` (+wave/wavpack); запись в `~/Music/Ponify`, `trash/` вне корня; один процесс через flock. O21 — код ACCEPT (живой E2E/O3/O2 open). Android-приложение не вызывает Termux; его `needs_manual` для Soulseek показывает запрос/кнопку.

## 8. Автономная разработка и тестирование

### 8.1. Окружение (проверено bootstrap/T11R)
- **Android (PixelPlayer):** JDK **21** (`~/.jdks/temurin-21.0.13+2`; в PATH по умолчанию JBR 17), Gradle wrapper **9.9.4**, AGP 9.5.3, Kotlin 2.5.0, **compileSdk 37.1 / targetSdk 37 / minSdk 30**, **NDK 27.2.12479018**, CMake 3.22.1. Установлено (T1/T1R2 ACCEPT): JDK 21 Temurin `21.0.13.1+2`, `platforms;android-37.1`, `ndk;27.2.12479018`, `cmake;3.22.1`, Gradle 9.9.4, Tinydroid v0.11.5; сборка апстрима `BUILD SUCCESSFUL in 7m 57s`. Также есть: Go 1.27, Python 3.15, uv 0.11, Node 22, ffmpeg 9.0.2, flac, git, Android SDK, qBittorrent 5.2.4, `/dev/kvm`. Flutter/Rust для Android не нужны.
- **Linux (Rustify, spike T11R/P0 ACCEPT):** JDK 21, Gradle wrapper 9.8.2, Rust 1.96+, `alsa-lib-devel dbus-devel rpm-build pkgconf-pkg-config clang cmake ninja-build` (+ `libopus`/ffmpeg при необходимости; `webkit2gtk4.1-devel`/`gtk3-devel` — **опциональны при `-Prustify.loginHelper=false`**); для desktop-сборки нужны Android SDK `platforms;android-37.1` и `ANDROID_HOME`/`local.properties` (`:shared` требует compileSdk 37.1) — проверено в spike; запуск на niri/XWayland, MPRIS, Opus `opus-pure 0.2.7`. См. `docs/spec/06-LINUX-APP.md`, `docs/linux-player-integration.md`, `docs/ADR-0004-linux-player.md`.
- **Общее:** `beets` 2.15, `qbittorrent-api` (venv), Prowlarr (по мере надобности); ничего в системный Python.

### 8.2. Android-раннеры и `scripts/android-test.sh`
1. **Tinydroid** (основной лёгкий): `tinydroid --serve 18080 --net --adb 5555 --no-stats --log 4`, `adb connect localhost:5555`; ставит APK, `logcat`, `run-as`, `am instrument`.
2. **Официальный AVD headless** (эталон; есть `Joty_API34`, `Joty_API34_NEW`): `emulator -avd <name> -no-window -no-audio -no-snapshot -no-boot-anim -memory 2048 -gpu off -netdelay none -netspeed full`; ждать `adb wait-for-device` + `sys.boot_completed=1`. **`Joty_API34` не проверяет `ACCESS_LOCAL_NETWORK`** (Android 17/API 37) — для этого нужен образ API 37 или unit-тест `LocalNetworkAccess`.
3. **Waydroid/Halcyon** — запасные.
4. **`scripts/android-test.sh`**: по умолчанию работает с PixelPlayer (скачивает релиз `v1.0.0-alpha.40` при отсутствии локальной сборки; пакет определяется через `aapt dump badging`), поддерживает `--apk`, `--package`, `--activity`; **компонент запуска** разрешается через `cmd package resolve-activity --brief -a android.intent.action.MAIN -c android.intent.category.LAUNCHER "$PACKAGE"` (учитывает `activity-alias` вроде `.AppIconDefault` → `IconLauncherActivity`; fallback — resolve без action/category и `com.pixel.player.MainActivity`), а не `$PKG/.MainActivity` (для форка `fun.r4r1ty.ponify/com.pixel.player.MainActivity`); проверяет вывод `am start` на `Error type 3` (код возврата бывает 0), пробует fallback-компонент/`monkey`, падает при пустом `pidof`, снимает `logcat`/скриншот/`uiautomator`, артефакты в `artifacts/android-<timestamp>/`.
5. **Тесты:** unit — JUnit Jupiter (`./gradlew :app:testDebugUnitTest`), androidTest — `adb shell am instrument` (Room/WorkManager/Compose UI); при скане 10 FLAC считать только `file_path` в `Music/Ponify` (SyncWorker сканирует весь MediaStore).

### 8.3. Linux-тестирование (T11R)
- Сборка Rustify: `./gradlew -Prustify.desktop=true :desktopApp:packageDistributionForCurrentOS` (RPM) / `createDistributable`; запуск на niri/Wayland (или XWayland), `grim`-скриншот, `playerctl -l` (MPRIS), логи в `artifacts/`; `xvfb-run`/headless для UI-тестов.
- Тесты: Kotlin-тесты Rustify + Rust `cargo test`; общие KMP/протокольные тесты; проверка Opus/FLAC, темы M3E, `spotik-core`.

### 8.4. Серверные и контрактные тесты
- `go test ./...`: API (httptest), идемпотентность, конфликты HLC, пагинация, auth, лимиты/`429`+`Retry-After`, XFF, `snapshot?include_deleted=1`.
- `docs/protocol-test-vectors.json`: **обязателен для Go-сервера и Kotlin/JVM-клиента** (Android PixelPlayer + Linux; при Rust-редьюсере — и для Rust); паритет канонического JSON Go↔Kotlin (байт/значение); v2-векторы `docs/protocol-test-vectors-v2.json` (`version: 2`, 11 кейсов, включая `album_artist: null` и сборники) созданы в T2 v2 (Go-сервер 0.2.0 их проходит, **ACCEPT**) и включены в Android P0–P7 (ACCEPT); Linux L3 — `commonTest`/`desktopTest` (ACCEPT).
- E2E (`scripts/e2e.sh` + `scripts/e2e_client.py`/`e2e_probe.py`/`e2e_fixtures.py`, **ACCEPT**): сервер на tmp-порту → два клиента (два каталога/процесса) → 25 треков (20 FLAC + 5 Opus), `include_deleted=1`, докачка реальным `ponify-fetcher` по локальному HTTP-рецепту, tombstone/trash/restore/свежий C, M3U/`wanted`, 401/403/400/413/429, офлайн outbox, security-scan, сигналы rc 130/143, `GOCACHE` в tmp, ~39–44 с, PASS=51/FAIL=0, 5+2 прогонов без флейков; логи/артефакты в `artifacts/e2e-*/`; см. `docs/spec/08-DEV-WORKFLOW.md` §9. **Linux L3 E2E:** `scripts/linux-e2e.sh` — **ACCEPT**, PASS=36/FAIL=0; **E2E-тестеры 6/6 PASS:** логин/авторизация, сервер/протокол, масштаб, добавление треков, прослушивание/плеер (после фикса Shuffle/Repeat), стиль/UI.
- Деплой на `glebprod`: rootless Docker (`/home/deploy/apps/ponify`), Caddy snippet применяет Алексей/root (не агент), проверка `https://player.r4r1ty.fun/healthz`, тестовый device-токен, бэкап, откат; **не выполнялся — O9 open** (перед Caddy перепроверить AAAA O5).

### 8.5. Definition of Done для каждого этапа
- код + тесты + логи; `go test ./...`, `:app:testDebugUnitTest`, Kotlin/JVM/Rust-тесты зелёные; артефакты логов/скриншотов приложены; обновлены `ARCHITECTURE.md`/`docs/protocol.md`/интеграционные планы; секреты не в логах/репозитории; ручной smoke на реальном устройстве/эмуляторе.

## 9. Репозиторий и инструменты

```
~/dev/spotik/                  # локальный путь; репозиторий r4r1ty-tech/ponify
  ARCHITECTURE.md, PLAN.md, RESEARCH.md, TORRENTS.md, SOURCES.md
  catalog.jsonl, album-completion.jsonl, sources.jsonl
  docs/                   # API.md, CLIENTS.md, protocol.md, protocol-test-vectors*.json, ADR-0002/0003/0004,
                          # pixelplayer-integration.md, linux-player-integration.md, downloader-in-apk.md,
                          # linthra-integration.md (история), index.html + assets/ (сайт), spec/ (сборник); app-linux/docs/PIXELPLAYER-UI-SPEC.md
  server/                 # Go: ponify-syncd + тесты, Dockerfile, docker-compose.yml, deploy/ (Caddyfile.player.snippet, ponify-backup.*, ponify-syncd.service)
  app/                    # Android: форк PixelPlayer (Kotlin/Compose), ветка spotik; P0–P7 + ребрендинг ACCEPT, P8/P9 не начаты; PLAN.md
  app-linux/              # Linux: форк Rustify (Kotlin/CMP+Rust), spike T11R/P0/L2/L3/HiDPI + ребрендинг + UI 1:1 (L4) ACCEPT; PLAN.md
  fetcher/                # Go: ponify-fetcher (Linux), O21 код ACCEPT
  tools/                  # build_catalog.py, build_manifest.py (--sources), build_album_completion.py, m3u.py, verify_audio.py
  scripts/                # bootstrap-dev.sh, android-test.sh, e2e.sh (PASS=51), e2e_client.py, e2e_probe.py, e2e_fixtures.py, linux-e2e.sh (PASS=36)
  artifacts/              # логи/скриншоты/пилот/треки/e2e-* (gitignored, кроме согласованных артефактов)```
- Ветвление: `main` — стабильно; работа в ветках; коммиты только по просьбе, сообщения по-русски, без AI-трейлеров; не пушить без просьбы.
- Секреты: `.env`/`secrets/`/`keystore.properties` в `.gitignore`; токены устройств генерируются скриптом; в репо — только примеры.

## 10. Дорожная карта и оценки

| Этап | Что | Результат / критерий готовности | Оценка |
|---|---|---|---|
| 0a | Spike PixelPlayer + форк: клон v1.0.0-alpha.40, `platforms;android-37.1`+NDK 27.2, сборка debug/бренд/апдейтер off, установка на Tinydroid, скан 10 FLAC, экран синка Ponify; ADR-0003; далее P0–P9 | **T9/T9R3 ACCEPT; P0–P7 + ребрендинг Ponify ACCEPT** (4663 теста P7 rfix зелёные, lint 0 errors, release unsigned, smoke OK); P8/P9 не начаты | выполнено (P0–P7), P8/P9 впереди |
| 0b | Spike Rustify Linux (T11R), затем Linux P0/L2/L3 | **T11R ACCEPT (технический Go по ADR-0004):** сборка `-Prustify.loginHelper=false`, niri/XWayland, MPRIS, FLAC+Opus (`opus-pure 0.2.7`, нужен conformance/libopus-fallback до прода), `spotik-core`, CLI `--ponify-sync`, RPM; **Linux P0/L2/L3/HiDPI + ребрендинг ACCEPT** (приложение Ponify, `fun.r4r1ty.ponify`, `ponify-linux`, `/opt/ponify-linux/bin/Ponify`, `ponify-sync.service/.timer`, пути `~/.local/share/ponify`/`~/.config/ponify`/`~/.local/state/ponify`/`~/.cache/ponify`, prod `spotik-core` L3, live E2E PASS=36); **UI 1:1 PixelPlayer (L4) — ACCEPT** (43 теста PASS, скриншоты 1472×868; фиксы rail/Shuffle/Repeat); формальный §13-чеклист Go — до MVP | выполнено (spike/P0/L2/L3/HiDPI/ребрендинг + UI 1:1); остаток — прод-гейты UI, bridge, Opus/§13 |
| 1 | `ponify-syncd`: Go+SQLite, API, токены, rate limit, тесты, импорт каталога (1745 треков), **v2 0.2.0 (`album_completion`, `import-album-completion`, 416 записей), фикс 413 ACCEPT**, деплой на `glebprod` (rootless Docker + Caddy `player.r4r1ty.fun`, backup timer 03:30 UTC) | `go test`/`-race` зелёные; e2e/413; `curl https://player.r4r1ty.fun/healthz` — после деплоя; токен/бэкап; Caddy применяет Алексей/root; **деплой O9 не выполнялся** | код готов и ACCEPT; деплой — O9 (0.5–1 день) |
| T2 v2 | **Сервер v2 / `import-album-completion` — ACCEPT (сервер 0.2.0):** расширенный импорт (`album_artist/track_no/disc_no/path/format/size_bytes/sha256/source/alt_sources/contexts:["album_complete"]`, `trk_<ulid>` ULID 26 Crockford, `album_completion`), v2-валидатор/редьюсер/снимок, `protocol: 2`/`features: ["album_completion"]` в `/healthz`, `docs/protocol-test-vectors-v2.json` (11 кейсов), `tools/build_album_completion.py` + `album-completion.jsonl` (42 альбома: 292 update + 124 add = 416; 8 аномалий Deezer по `--include-anomalies`; 444 сингла исключены; 2 warning); `import-catalog` остаётся строго v1; схема БД не менялась, старые треки `null`, откат на v1 — только без v2-операций; Android Room v1 сразу с `album_completion_json` (без миграции 1→2 под поле; P7 добавил `spotik_downloads` → схема v2 + `MIGRATION_1_2`), P0–P7 ACCEPT; Linux L3 ACCEPT | `go test`/`-race` зелёные; v2-векторы Go↔Kotlin; `import-album-completion` идемпотентен (416); e2e на 0.2.0 | ACCEPT; деплой O9 впереди |
| 2 | Android-модуль `data/spotik/`: API (429/Retry-After), HLC, редьюсер+векторы v1/v2+паритет Go↔Kotlin, Room `spotik_database.db` v1 (8 таблиц сразу с `album_completion_json`), `include_deleted=1`/tombstone + replay ops `since=0` (точные клоки, fallback seeded), скан/ISRC/sha256/ULID/CUE/sanitize, WorkManager, хуки, «Любимые»/«Альбомы» (v1 fallback, v2), M3U | **P1–P7 ACCEPT** (включая UI и HTTP-докачку; P7 — `spotik_downloads` v2); P8/P9 не начаты | 5–8 дней (P1–P7 выполнены и приняты) |
| 3 | Android-докачка в APK: `SpotikDownloadWorker` + HTTP (Range/sha), MediaStore upsert/`IS_PENDING`, затем YouTube (NewPipeExtractor) и торренты (libtorrent4j) по T10 | **P7 ACCEPT** (HTTP/верификатор/MediaStore writer/worker/`spotik_downloads`); **P8 не начат** (YouTube/торрент/Soulseek); E2E «ноут добавил → телефон докачал» — open; 10 FLAC; `needs_manual` для Soulseek; APK-размер/ABI проверить в P8 | 4–7 дней (P7 выполнен; P8 5–7) |
| 4 | Android APK на раннере: `scripts/android-test.sh`, установка/логи/скриншоты, instrumentation/Compose-тесты, апдейтер off, security-тесты | **P0–P7 + ребрендинг ACCEPT** (smoke Tinydroid OK, 4663 теста P7 rfix, lint 0, release unsigned); device-smoke MediaStore/SAF/populated и реальные androidTest — открытый хвост | 1–2 дня (база выполнена) |
| 5 | Linux-синк/тема/докачка (Rustify): spike T11R, P0/L2/L3/HiDPI, ребрендинг Ponify — ACCEPT; prod `spotik-core` (SQLite/outbox/сканер/trash/M3U/CLI/systemd/live E2E PASS=36) — ACCEPT; UI 1:1 PixelPlayer (L4) — ACCEPT; далее остаточные gate до прода (не блокируют ACCEPT): HCT-палитра для не-`#6C4FF5` seed, Secret Service keyring (сейчас token-file 0600), 7 локалей (`de/en/es/fr/it/ja/pt/zh` — english fallback), 5 подэкранов настроек открывают legacy SettingsScreen, golden-тесты, subset шрифтов, формальный §13-чеклист Go, `ponify-fetcher` bridge (O16), Opus conformance/libopus-fallback/WebM, `duration_ms`/crossfade/BPM, Seek O(n), RPM/AppImage установка | Linux и Android синхронизируются через сервер; MPRIS/звук/Opus; тесты; **прод-гейты UI — до прода; формальный §13 — до MVP** | план ~3–4 недели; выполнены spike/P0/L2/L3/HiDPI/ребрендинг + UI 1:1 (L4) ACCEPT; остаток — прод-гейты, bridge, техдолг/Opus/§13 |
| 6 | Сидирование и источники: `ponify-fetcher` (O21 код ACCEPT), qBittorrent/yt-dlp/slskd, `beets`, проверка, M3U; `build_manifest.py --sources` ACCEPT (96 pytest); T8 ACCEPT; E2E ACCEPT | Файлы/манифест с `source/path/sha256`; отчёт покрытия; живой E2E/O3/O2 — open; массовая загрузка — только по команде Алексея ночью | 3–6 дней + фоновая закачка |
| 7 | Полировка M3E (dynamic color/обложки, Roboto Flex, Material Symbols, ru), багфиксы, документация | Единый вид Pixel/Linux; скриншоты; README; после P5–P8/Linux UI | 2–4 дня |

**Итого:** Android-форк **~19–27 рабочих дней** (T10 11–20, P8 5–7; P0–P7 выполнены и ACCEPT, впереди P8/P9); Linux — исходный план **~3–4 недели** (spike T11R, P0/L2/L3/HiDPI, ребрендинг и UI 1:1 (L4) ACCEPT; остаток — прод-гейты UI, fetcher bridge, Opus/Seek/§13); сидирование — фоном по команде Алексея. Оценки экспертные, зависят от живого E2E и источников.

## 11. Риски и меры

- **PixelPlayer альфа (`v1.0.0-alpha.40`), 365 тыс. строк Kotlin, AI-бот `google-labs-jules[bot]` (539 коммитов):** пин на тег, отдельная `SpotikDatabase`, точечные патчи, `.pxpl`-бэкапы, ревью апстрима; форк под GPL-3.0-or-later (открытые исходники при раздаче, сохранить `LICENSE`/`THIRD_PARTY_NOTICES`).
- **Смена бренда/пакета и апдейтер:** `applicationId=fun.r4r1ty.ponify` при namespace `com.pixel.player` → launch-component `fun.r4r1ty.ponify/com.pixel.player.MainActivity`; отключить все точки апдейтера включая `REQUEST_INSTALL_PACKAGES`, `ACTION_OPEN_UPDATES`/`Screen.Updates`, F-Droid-ветку; `am start` может вернуть 0 при `Error type 3` — проверять `pidof`/`dumpsys`.
- **MediaStore-only / права / CUE:** свои загрузки через MediaStore upsert+`IS_PENDING`; чужие — consent `createDeleteRequest`/`createWriteRequest` или SAF; CUE-треки пропускать/матчить без sha256 файла; пустой `file_path` игнорировать; `sanitizePathSegment`; `trash/` вне сканируемого корня; single-writer `SpotikLibraryMutex`.
- **Нет ISRC/sha256 в `songs`:** собственный `local_tracks` + TagLib/ID3/Vorbis ISRC, sha256 инкрементально; матчинг ISRC→path→sha256→мета; ручной разбор `needs_manual`.
- **Tombstone/первый синк:** `GET /v1/snapshot?include_deleted=1`, запрет авто-`add` для известного tombstone, E2E-тест; без параметра — воскрешение удалённого трека.
- **Транспорт/rate limit/токен:** HTTPS `player.r4r1ty.fun` через Caddy (TLS/HSTS), `network_security_config` domain-config без cleartext/user-CA, `ConnectionSpec.MODERN_TLS`; Bearer не логируется; `isFallback=true` → токен не сохраняется; `429`+`Retry-After` (unauth 60/min burst 20, auth 300/min burst 60), `429` раньше `401/403`, без штормов/зацикливания; 413→меньше батч; 400→quarantine.
- **Android Room/статусы:** `SpotikDatabase` v1 сразу с `album_completion_json` (8 таблиц, без миграции 1→2 под поле — PM решение; P7 добавил `spotik_downloads` → схема v2 + `MIGRATION_1_2`); точные per-field клоки через replay ops `since=0` после `snapshot?include_deleted=1`, fallback seeded с `warn`; **P0–P7 + ребрендинг ACCEPT**, P8/P9 не начаты.
- **`album_completion` v2 / импорт полных альбомов:** серверная часть **T2 v2 ACCEPT** в `ponify-syncd` 0.2.0 (`import-album-completion`, поле `album_completion`, `protocol: 2`/`features`, `protocol-test-vectors-v2.json` 11 кейсов, `tools/build_album_completion.py` + `album-completion.jsonl` 42 альбома/416 записей, ULID 26 Crockford, `op_id="album-completion:<track_id>:<sha16>"`); деплой O9 — open. `import-catalog` остаётся строго v1 (`DecodeStrict`; историческое: до 0.2.0 сервер отвергал `400 invalid_op`). v1-fallback показывает «Альбомы» только по уже импортированным 1745 трекам; кнопка без рецептов → `needs_manual`.
- **Linux Rustify (spike T11R ACCEPT — технический Go; P0/L2/L3/HiDPI + ребрендинг + UI 1:1 PixelPlayer (L4) ACCEPT):** остаточные риски — pure-Rust `opus-pure 0.2.7` (164 unsafe SIMD) нужен conformance/libopus-fallback до прода, только Ogg Opus (не WebM), `duration_ms` None для Opus → crossfade/BPM, Seek O(n), остаточные gate до прода (не блокируют ACCEPT): HCT-палитра для не-`#6C4FF5` seed, Secret Service keyring (сейчас token-file 0600), 7 локалей (`de/en/es/fr/it/ja/pt/zh` — english fallback), 5 подэкранов настроек открывают legacy SettingsScreen, golden-тесты, subset шрифтов, формальный §13-чеклист Go, WM_CLASS/namespace `com.varuna.rustify.*`; GPL-3.0-only.
- **Докачка в APK:** P7 (HTTP/верификатор/MediaStore writer/worker) — ACCEPT; P8 (YouTube/torrent/Soulseek) не начат — YouTube-экстракторы хрупки/ToS; libtorrent4j — нативный `.so` (размер/ABI/16KB/лицензия); интерфейсы исполнителей, `needs_manual`, HTTP/manual fallback (T10 ACCEPT).
- **Источники/право:** торренты и yt-dlp — нарушение авторских прав/ToS; решение Алексея; помечать lossy честно, проверять malware/подмены, не раздавать (seeding off); O21-код фетчера ACCEPT (прокси/`soundcloud`/qBittorrent add-running/state cleanup/`IsLosslessFormat`), живой E2E/O3/O2 — open.
- **VDS `glebprod`:** rootless Docker без root-прав агента; Caddy-конфиг применяет Алексей/root (бэкап/валидация/USR1/откат), старые сайты не ломать; бэкап SQLite (`VACUUM INTO` в контейнере + `docker cp`, 03:30 UTC, `-mtime +13`, `flock`) из Docker volume в `/home/deploy/backups/ponify/`; секреты не в репо; деплой O9 не выполнялся.
- **Android 17 / `ACCESS_LOCAL_NETWORK`:** нужен только для локальных/Tailscale URL; переиспользовать `LocalNetworkAccess` (запрос по действию пользователя, фон без запроса); публичный HTTPS `player.r4r1ty.fun` не требует разрешения; `Joty_API34` не проверяет API 37.
- **Шрифты:** Google Sans Flex без кириллицы — Roboto Flex для ru или системный fallback, скриншоты.

## 12. Ближайшие шаги

1. **Android:** **P8 (следующий этап)** — YouTube (NewPipeExtractor/InnerTubeX + `OggMuxer`), торренты (libtorrent4j), Soulseek (`needs_manual`) по `docs/downloader-in-apk.md`; P9 (полный namespace) — опционально; device-smoke MediaStore/SAF/populated и реальные androidTest на Tinydroid. P0–P7 + ребрендинг — ACCEPT.
2. **Linux:** **UI 1:1 PixelPlayer (L4) — ACCEPT**; закрыть прод-гейты (остаточные gate до прода (не блокируют ACCEPT): HCT-палитра для не-`#6C4FF5` seed, Secret Service keyring (сейчас token-file 0600), 7 локалей (`de/en/es/fr/it/ja/pt/zh` — english fallback), 5 подэкранов настроек открывают legacy SettingsScreen, golden-тесты, subset шрифтов, формальный §13-чеклист Go); затем `ponify-fetcher` bridge (O16), Opus conformance/libopus-fallback/WebM, `duration_ms`/crossfade/BPM, Seek O(n), установка RPM/systemd и smoke из пакета. Spike/P0/L2/L3/HiDPI/ребрендинг — ACCEPT.
3. **Сервер:** согласовать окно деплоя O9 с Алексеем/root, перепроверить AAAA O5 (проверено пусто), применить `server/deploy/Caddyfile.player.snippet` и runbook `04-SERVER-AND-DEPLOY.md` на `glebprod` (0.2.0, фикс 413, ребрендинг Ponify; порт 18080, restore-test 18087), импортировать `catalog.jsonl` (1745) и `album-completion.jsonl` (42 альбома / 416 записей), выдать токены, проверить `https://player.r4r1ty.fun/healthz` (`protocol: 2`), бэкап timer 03:30 UTC и restore-test.
4. **Открытые хвосты:** живой E2E фетчера/O21 (реальные торрент-API/yt-dlp), аккаунты O3, seeding O2, O1 (место на Pixel), O10 (AVD/API 37), O11 (Flatpak), O16 (формат интеграции Linux-фетчера), O17 (`/healthz`); живые Android/Linux GUI E2E и E2E на VDS после O9; O19 resolved (`~/.config/ponify/fetcher.json`).
5. **Массовая загрузка** — только по команде Алексея (ночью): `build_manifest.py --sources` ACCEPT (96 pytest), O21 код ACCEPT, T2 v2 ACCEPT, T8/T7R2 ACCEPT; после O1–O3/O2 и живого E2E.
