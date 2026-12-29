# 01. Продукт и границы

> **Статус:** Accepted (границы и решения; T1/T7/T8/T9/T10/T11/T12, T2 v2, 413, O21-код, `--sources`, E2E, T11R spike, Linux P0, Android P0 — ACCEPT; T13R2 ACCEPT WITH FIXES) / в работе: Android P1–P4 (финальная приёмка), P5–P6, Linux L2; не начаты: Android P7–P8/P9; деплой O9 open
> **Дата:** 2026-12-29 (ревизия T13-fix)
> **Основано на:** `docs/ADR-0003-pixelplayer.md`, `docs/ADR-0004-linux-player.md`, `ARCHITECTURE.md` §1, `docs/protocol.md` (§6.5, §10 v2), `docs/pixelplayer-integration.md` §3.7/§3.8, `docs/linux-player-integration.md` §6–7, `SOURCES.md`, `artifacts/pilot-10/report.md`, `docs/downloader-in-apk.md`.

## Оглавление

1. [Зачем нужен продукт](#зачем-нужен-продукт)
2. [Цели и не-цели](#цели-и-не-цели)
3. [Пользователь и сценарии](#пользователь-и-сценарии)
4. [Границы системы](#границы-системы)
5. [Бренд и пакеты](#бренд-и-пакеты)
6. [Единая медиатека](#единая-медиатека)
7. [Разделы приложения](#разделы-приложения)
8. [Дизайн: Material 3 Expressive и dynamic color](#дизайн-material-3-expressive-и-dynamic-color)
9. [Локализация](#локализация)
10. [Докачка и источники (обзор)](#докачка-и-источники-обзор)
11. [Статусы готовности продукта](#статусы-готовности-продукта)
12. [Глоссарий](#глоссарий)

## Зачем нужен продукт

Заменить Spotify (подписка + стриминг) собственной связкой **Fedora-ноутбук + Google Pixel**, которая:

- держит **одну медиатеку** на обоих устройствах;
- хранит **аудио только локально** (FLAC/Opus/MP3), а на VDS — **только манифест и журнал операций** (килобайты–мегабайты);
- синхронизирует изменения (добавил/скачал/удалил/переименовал трек) через сервер `spotik-syncd` по HTTPS с Bearer-токенами;
- позволяет каждому устройству **самостоятельно докачать недостающий трек** из источников по рецептам `source`/`alt_sources`;
- даёт **единый визуальный стиль** Material 3 Expressive: на Pixel — dynamic color (Monet), на Linux — палитра из обложки/обоев/seed;
- полностью **автономно собирается, ставится и тестируется** агентом (APK, `adb`, `logcat`, скриншоты, `uiautomator`, Tinydroid; AVD на текущем хосте не стартует — SIGSEGV 139).

## Цели и не-цели

### Цели (MVP и полная версия)

| Цель | Критерий |
|---|---|
| Единая медиатека Linux + Android | 1745 уникальных треков каталога синхронизируются через op-log; на обоих устройствах одинаковый канонический снимок. |
| VDS без аудио | На сервере только SQLite с `ops`/`devices`/`meta`, бинарник и бэкапы; объём — КБ–МБ. |
| Локальное аудио | Файлы в `~/Music/Spotik` (Linux) и `Music/Spotik` (Android); сервер аудио не отдаёт. |
| Синхронизация изменений | HLC + детерминированный редьюсер; `op_id`-идемпотентность; tombstone/restore; офлайн-outbox. |
| Докачка недостающего | `wanted`-очередь; на Android — встроенные исполнители (`http`, `youtube`, `torrent`, `soulseek`→`needs_manual`); на Linux — внешний `spotik-fetcher`. |
| M3 Expressive + dynamic color | PixelPlayerTheme (dynamic color API 31+, `MotionScheme.expressive()`) и общие токены/тема на Linux. |
| Русский язык | `ru` основной + `en`; шрифт с кириллицей (Roboto Flex / проверенный fallback). |
| Автономная разработка | `scripts/bootstrap-dev.sh`, `scripts/android-test.sh`, артефакты в `artifacts/`, тесты Go/Rust/Kotlin/Python. |
| Пилот и массовая загрузка | 10 тестовых треков в `artifacts/pilot-10/music`; массовая загрузка — только по команде Алексея (ночью). |

### Не-цели первого этапа

- Стриминг из интернета, веб-клиент, шаринг с друзьями, iOS/Windows.
- Хранение аудио на VDS или стриминг с VDS.
- Раздача/сидирование торрентов (seeding по умолчанию **off**, вопрос открыт — см. `10-OPEN-QUESTIONS.md`).
- Полноценный Soulseek-клиент в APK на MVP (только `needs_manual` + Seeker).
- Единый кодбейс Android+Linux: после ADR-0003 это **два приложения** (PixelPlayer-форк и Rustify-форк), объединённые общим протоколом, тест-векторами и (по возможности) KMP-модулями `spotik-core`/`spotik-design`.
- Публикация в Google Play (встроенная докачка с YouTube нарушает ToS; только sideload/F-Droid/личная сборка — см. `07-DOWNLOAD-AND-SOURCES.md`).

## Пользователь и сценарии

**Основной пользователь:** Алексей (ноутбук Fedora 45 + niri/Wayland, Google Pixel). Плюс агент, который автономно собирает/тестирует.

| Сценарий | Что происходит |
|---|---|
| Первый запуск Android | Пустая БД → **`GET /v1/snapshot?include_deleted=1`** (1745 треков + tombstone, курсор `seq`) → разделы «Любимые песни» (1743) и «Альбомы»; отсутствующие попадают в `wanted`. Tombstone сохраняются; авто-`add` для известного tombstone запрещён. |
| Первый запуск Linux | Тот же снимок; локальный скан `~/Music/Spotik`; недостающие — в очередь `spotik-fetcher`. |
| Добавил трек на ноутбуке | Файл в `~/Music/Spotik` → скан → `outbox add/update` → `POST /v1/ops` → сервер → телефон при синке применяет op → трек в манифесте → докачка в `Music/Spotik`. |
| Удалил трек на телефоне | Локальное удаление → после grace-периода `delete` (tombstone) → сервер → на ноутбуке файл в `trash/` на 30 дней, не `rm`. |
| Восстановил трек | `restore` → `deleted=false`, `deleted_at=null`; файл возвращается из `trash/` или ставится в `wanted`. |
| Трек пропал локально, но активен | Клиент видит активный трек без файла → `wanted` → докачка. |
| Офлайн | Ops копятся в outbox; при появлении сети отправляются; `op_id` защищает от дублей. |
| Просмотр «Любимых»/«Альбомов» | Списки из канонического снимка; бейдж «на устройстве»/«нет файла», кнопка докачки. |
| Проверка синка | Экран/пункт настроек «Синк»: статус, курсор, pending ops, missing, ошибки, кнопки «Синк» и «Докачать». |

## Границы системы

```
┌──────────────────── Linux (Fedora 45, niri/Wayland) ────────────────────┐
│  Spotik Linux (форк Rustify: Compose Desktop + Rust core)               │
│  ├─ UI M3E: Любимые / Альбомы / Треки / Плеер / Синк / Настройки        │
│  ├─ библиотека ~/Music/Spotik (сканер + lofty/ISRC)                     │
│  ├─ spotik-core (KMP: HTTP/Bearer, HLC, редьюсер, outbox, SQLite)       │
│  ├─ MPRIS, Secret Service, systemd --user (spotik-sync.timer)           │
│  └─ докачка: внешний spotik-fetcher (qBittorrent/yt-dlp/slskd)          │
└───────────────────────────────┬─────────────────────────────────────────┘
                                │ HTTPS + Bearer (player.r4r1ty.fun / Tailscale)
                                ▼
┌────────────────── glebprod (13.143.234.228): rootless Docker ───────────┐
│  Caddy (host, 443) → 127.0.0.1:18080 → spotik-syncd (Go+SQLite)         │
│  /v1/time, POST/GET /v1/ops, /v1/snapshot?include_deleted=1, /healthz   │
│  volume spotik-data: manifest.db (только манифест, аудио НЕТ)           │
│  бэкап: systemd --user timer deploy → backups/, ротация 14 дней         │
└───────────────────────────────┬─────────────────────────────────────────┘
                                │ HTTPS + Bearer
                                ▼
┌────────────────── Android Pixel: форк PixelPlayer (Kotlin/Compose) ─────┐
│  applicationId fun.r4r1ty.player, имя r4r1ty.player                     │
│  ├─ M3E + dynamic color (Monet), ru/en                                  │
│  ├─ Media3 плеер, MediaStore-скан, MediaStore-запись Music/Spotik       │
│  ├─ data/spotik: Retrofit/OkHttp, Room SpotikDatabase, HLC/редьюсер    │
│  ├─ SpotikSyncWorker (WorkManager/foreground)                           │
│  └─ встроенная докачка в APK: HTTP/YouTube/торренты; Soulseek manual   │
└─────────────────────────────────────────────────────────────────────────┘
```

**Принцип:** VDS — единственный источник истины по метаданным; аудио — у устройств; источник аудио — рецепт `source`/`alt_sources`, исполняемый на устройстве. Никаких cookies/ARL/подписанных URL с секретами в манифесте.

## Бренд и пакеты

| Что | Значение | Источник |
|---|---|---|
| Android: отображаемое имя | **`r4r1ty.player`** (`app_name`, `translatable="false"`) | ADR-0003 §4, `pixelplayer-integration.md` §3.7 |
| Android: `applicationId` | **`fun.r4r1ty.player`** | ADR-0003 §4 |
| Android: `namespace` Kotlin | **оставить `com.pixel.player`** (рекомендация P0: 1812 файлов, JNI `Java_com_pixel_player_*`, proguard, compose_stability; полный перенос — опциональный P9) | ADR-0003 §4, `pixelplayer-integration.md` §3.7/§4 |
| Android: debug-суффикс | убрать `.debug`, чтобы debug и release ставились как `fun.r4r1ty.player` (или осознанно оставить) | ADR-0003 §4 |
| Android: автообновление | **отключить** апдейтер апстрима (`AppReleaseSource`/`AppUpdateManager`, GitHub `PixelPlayerHQ/PixelPlayer`), скрыть пункт «Обновления» | ADR-0003 §4, `pixelplayer-integration.md` §2.3 |
| Linux: имя/ID (предложение) | «Spotik Linux», app-id `fun.r4r1ty.spotik` (или аналог, не конфликтующий с апстримом и PixelPlayer); MPRIS-имя, `.desktop`, пути — выбрать и зафиксировать | `linux-player-integration.md` §15 п.1 |
| Атрибуция | сохранить `LICENSE`, `THIRD_PARTY_NOTICES.md`, упоминание «Based on PixelPlayer, GPL-3.0» / Rustify GPL-3.0-only; не выдавать форк за апстрим | ADR-0003/0004 |

## Единая медиатека

- **Каталог:** `catalog.jsonl` — 1745 уникальных треков (`trk_<ISRC>`), собранных из `Liked_Songs.csv` (1814 строк) и `Your_Top_Songs_2026.csv` (99 строк) = **1913 строк CSV**; 70 CSV-групп дублей свёрнуты; **168 алиасов у 151 трека**; 1743 liked + 99 top2026 (2 трека только в top); `top_rank` 1–99; суммарная длительность ~75,75 ч.
- **Модель:** канонический `Track` (см. `03-DATA-AND-SYNC.md` §3): `id`, `isrc`, `title`, `artists[]`, `album`, `album_artist`, `release_date`, `duration_ms`, `track_no`, `disc_no`, `label`, `path`, `format`, `size_bytes`, `sha256`, `source`, `alt_sources[]`, `ids`, `contexts[]`, `top_rank`, `added_at`, `aliases[]`, `deleted`, `deleted_at`, `updated_at`, `updated_by`.
- **Файлы:** один файл на уникальный ISRC; путь POSIX-относительный от корня библиотеки, NFC, без `..`, имя ≤255 байт. План пути: `Artist/Album/NN - Title.<ext>`.
- **Локальные корни:** Linux `~/Music/Spotik`; Android `Music/Spotik` (primary — `/storage/emulated/0/Music/Spotik/...`, secondary — `/storage/XXXX-XXXX/...`, не хардкодить primary).
- **Удаление:** tombstone; на других устройствах файл → `trash/` на 30 дней; `trash/` вне сканируемого корня, иначе сканер вернёт удалённое как новый `add`.
- **M3U:** `liked_newest.m3u8`, `liked_oldest.m3u8`, `top_2026.m3u8` — абсолютные файловые пути (не `content://`), UTF-8, атомарная запись tmp+rename; на Android — SAF-папка `Music/Spotik`; на Linux — `~/Music/Spotik/.spotik/playlists/` или `AppDirs.data/spotik/playlists/` (dot-каталог не сканируется).

## Разделы приложения

### «Любимые песни»

- **Источник:** `spotik_tracks`, где `deleted=false` и `"liked" in contexts` — **1743 трека** из `catalog.jsonl` (плюс локальные лайки, если решено связать `favorites` PixelPlayer — открыто).
- **Экран Android:** `SpotikLikedSongsScreen`, маршрут `spotik_liked`.
- **Содержимое:** обложка, название, артист, альбом, длительность; бейдж «на устройстве» / «нет файла» + кнопка докачки; play all / shuffle через существующий `PlayerViewModel` (локальные `Song` через `spotik_song_map`; отсутствующие — disabled или в `wanted`); сортировки: дата добавления (новые/старые), `top_rank`, название; поиск; `ExpressiveEmptyState`.
- **Linux:** раздел «Любимые песни» строится из `tracks.contexts` (`liked`), активные и локально доступные — сверху/фильтр «только на устройстве»; лайк/анлайк — операция `update {contexts}` (сверить с протоколом перед реализацией UI лайков — `linux-player-integration.md` §15 п.3).

### «Альбомы»

- **Источник:** группировка активных `spotik_tracks` по `(album_artist ?: artists[0], album)`; в список входят **все альбомы лайкнутых треков** + полные альбомы из `spotik_album_completion`.
- **Карточка:** обложка (из локального файла/заглушка), название, артист, прогресс «N из M на устройстве», кнопка «Докачать альбом» (все отсутствующие треки альбома → `wanted`), переход в детальный экран (треки, play all).
- **`album_completion`:** правило «если в каталоге >50% треков альбома (по метаданным Deezer) — качать полный альбом». В протоколе v1 отдельного поля **нет** (историческое: неизвестные поля `set` отклоняются `400 invalid_op`). **Контракт v2 — ACCEPT (сервер 0.2.0; `docs/protocol.md` §10, `03-DATA-AND-SYNC.md` §16):** nullable-поле Track `album_completion {album, album_artist, complete, expected_total, expected_track_ids}`, `protocol: 2`/`features: ["album_completion"]` в `/healthz`, `import-album-completion`, `album-completion.jsonl` (42 альбома / 416 записей); для старых серверов v1 — **v1-fallback**: только уже импортированные 1745 треков + локальная таблица; Android Room v1 сразу с `album_completion_json` (без миграции 1→2); деплой `glebprod` — O9 open.
- **Экран Android:** `SpotikAlbumsScreen` (`spotik_albums`) + опционально `SpotikAlbumDetail` (`spotik_album/{albumKey}`).
- **Linux:** существующие экраны `LibraryLocalMusic`/`AlbumScreen`, наполняемые из `tracks`/локального скана + Spotik-запросов.

### Экран синка и настроек

- **Android (`SpotikSyncScreen`, `spotik_sync`):**
  - карточка аккаунта: URL сервера, `device_id`, статус токена (скрыт/маска), «Проверить соединение» (`GET /healthz` + `/v1/time` + авторизованный запрос), `LocalNetworkAccessCard` для локального/Tailscale URL;
  - статус: `lastSyncAt`, `cursor_seq`, `pendingOps`, `missingCount`, `wanted` по состояниям, `lastError`, прогресс, кнопки «Синк» и «Докачать недостающие (N)», список очереди/недостающих с retry/«ручной разбор»;
  - настройки: сервер (URL), токен (ввод, `EncryptedSharedPreferences`/Android Keystore, очистка), папка `Music/Spotik` (SAF-пикер, persistable READ|WRITE), тумблеры «Автосинк», «Автодокачка недостающих», «Писать M3U в папку»;
  - точки входа: `SettingsMainList` → `Destination.SPOTIK` → `SpotikSyncScreen`; `SettingsRegistry` → поиск; опционально секция на Home / карточка в `AccountsScreen`.
- **Linux:** `SpotikSyncScreen`, `SpotikSyncChip`, `SpotikSettingsSection`, `SpotikDownloadsScreen`, `SpotikLibraryScreen`; настройки: сервер URL, `device_id`, токен (PasswordField), «Проверить соединение», «Автосинк», «Скачивать отсутствующие», папка библиотеки, кнопки «Синк»/«Докачать», показ `last sync`, `cursor/seq`, `pending outbox`, `missing`, `needs_manual`, последняя ошибка (masked).

## Дизайн: Material 3 Expressive и dynamic color

| Аспект | Android (PixelPlayer-форк) | Linux (Rustify-форк) |
|---|---|---|
| Тема | `PixelPlayerTheme`: dynamic color API 31+ (`dynamicLight/DarkColorScheme`), пресеты, AMOLED, fallback `#6C4FF5`, `MotionScheme.expressive()`, `SchemeExpressive` для обложек | Заменить жёстко тёмную `RustifyTheme` на `SpotikTheme`: `MaterialTheme(colorScheme, shapes, typography, motionScheme = MotionScheme.expressive())`; light/dark/system/AMOLED |
| Палитра | Monet (обои) на Pixel; свой seed `r4r1ty` при желании | обложка текущего трека / `~/.config/spotik/matugen.properties` / системный акцент / фиксированный seed Spotik; HCT-генерация (`DynamicSchemeVariant.expressive`), кэш по ключу |
| Типографика | `gflex_variable.ttf` (Google Sans Flex) **без кириллицы**; `genre_variable.ttf` (Roboto Flex) с кириллицей → для `ru` переключить основной шрифт на Roboto Flex или проверить системный fallback скриншотами | Roboto Flex (OFL, кириллица) или проверенный Google Sans Flex; тест наличия кириллических глифов |
| Иконки | существующие M3/Material Symbols апстрима | бандл Material Symbols Rounded/Outlined (OFL) в дополнение к `material-icons-extended` |
| Компоненты | `ExperimentalMaterial3ExpressiveApi`, `LoadingIndicator`, expressive-кнопки/формы, `ShapeCache` (cookie/clover/soft-burst), `ExpressiveEmptyState`, `CollectionPlayActions`, `NowPlayingBars` | M3E-компоненты material3 1.13 (проверено в spike T11R: API CMP 1.13, light/dark/AMOLED, WCAG); формы/радиусы/спейсинг из `spotik-design` |
| Токены | `ShapeCache`, `ColorRoles`, `Theme.kt` | `spotik-design` (KMP/commonMain): цветовые роли, Shapes (4/8/12/16/20/28/32/48), spacing 4/8/12/16/24, Typography, motion; либо `design-tokens.json` + тест паритета |
| Проверка | скриншоты ru/en, light/dark, dynamic color на API 31+ | golden/скриншоты light/dark/AMOLED, `grim` на niri, unit-тест `ColorScheme` и контраста WCAG AA |

Статус: тема Android существует в апстриме (accepted); Linux — `SpotikTheme`-прототип из spike T11R, **L2 (тема/дизайн/шрифты/цвета) в работе** (`06-LINUX-APP.md`).

## Локализация

- **Основной язык — русский (`ru`), второй — английский (`en`).**
- Android: `values/strings_spotik.xml` + `values-ru/strings_spotik.xml`, ключи `spotik_*`; новые строки — только в ресурсы, не хардкодить в Compose. В апстриме уже 16 локалей, `values/strings*.xml` — 3418 ключей, `values-ru/` — 3381 (98.9%).
- Linux: `values-ru` уже есть в Rustify (4 файла `strings*.xml` в `sharedUi/.../composeResources/values-ru`); новые строки Spotik — с русским переводом.
- Названия треков/артистов не транслитерировать; `asciify_paths: false` (правило из `ARCHITECTURE.md` §5.3/§6.2; для Android пути и так из каталога).

## Докачка и источники (обзор)

| Платформа | Механизм | Детали |
|---|---|---|
| Android | **встроено в APK**, без Termux | `SpotikDownloadWorker` + `RecipeDto`/`SpotikSourceResolver`/`SpotikDownloadExecutor`; HTTP — строгий OkHttp + `PartialDownload`/Range; YouTube — **NewPipeExtractor v0.27.2** (основной) / **InnerTubeX v0.14.0** (запасной), itag 251 → `media3-muxer` `OggMuxer`/AAC 140; торренты — **libtorrent4j 2.1.0-39** (in-process, `Priority.IGNORE`, `pause()+remove` после готовности, без сидирования); Soulseek — `needs_manual` + Seeker; запись в `Music/Spotik` через MediaStore (`RELATIVE_PATH`, `IS_PENDING`, upsert); M3U — `SpotikM3uWriter`; проверка TagLib + Media3 FFmpeg decoder + sha256; policy lossy/lossless как в фетчере. Источник: `docs/downloader-in-apk.md` (ред. 2 + T10-fix4, **ACCEPT T10R5**). |
| Linux | внешний **`spotik-fetcher`** (Go) + опционально кнопка из UI | `torrent` → qBittorrent Web API v2; `youtube` → yt-dlp; `soulseek` → slskd REST или `manual`; `http` → net/http с Range; верификация ffprobe/flac -t/ffmpeg/длительность ±3с/sha256; state JSON + flock; `spotik-fetcher.timer` каждые 10 мин или `--watch`. |
| Массовая загрузка | только по команде Алексея (ночью) | Сначала пилот 10 треков (`artifacts/pilot-10/music`), затем остальное. |

Политика источников, trust ranking, правовые риски и покрытие — в [`07-DOWNLOAD-AND-SOURCES.md`](07-DOWNLOAD-AND-SOURCES.md).

## Статусы готовности продукта

| Компонент | Статус | Комментарий |
|---|---|---|
| Протокол синка v1 | **Accepted** | `docs/protocol.md`, 8 тест-векторов. |
| `spotik-syncd` (T2) | **Accepted** (0.2.0; T2-rate/T2R6, T2 v2/O20, фикс 413 — Accepted) | Код + тесты + rate limiter; протокол v1 + v2 (`album_completion`/`import-album-completion`, 42 альбома/416 записей, `protocol: 2`); деплой O9 open. |
| `tools/` (T3) | **Accepted** | `build_catalog.py`, `build_manifest.py` (`--sources sources.jsonl` — ACCEPT), `build_album_completion.py`, `m3u.py`, `verify_audio.py`; 96 pytest. |
| `spotik-fetcher` (T4) | **Accepted; O21 — код ACCEPT** | Герметичные тесты; O21: qBittorrent add-running→filelist→stop→filePrio→start, state cleanup, seeding off, `.torrent`-URL, `youtube.proxy`/`SPOTIK_YOUTUBE_PROXY`, рецепт `soundcloud`, единый `IsLosslessFormat`; живой E2E/аккаунты O3/seeding O2 — open; E2E сервер+2 клиента ACCEPT. |
| Каталог `catalog.jsonl` | **Accepted** | 1745 треков, 168 алиасов, 1913 строк CSV. |
| Bootstrap / T1 | **Accepted (T1R2)** | `artifacts/bootstrap-report.md`: JDK 21 Temurin, platform 37.1, NDK 27.2.12479018, CMake 3.22.1, Gradle 9.9.4, Tinydroid v0.11.5, `BOOTSTRAP_RC=0`; сборка апстрима PixelPlayer из исходников (`BUILD SUCCESSFUL`, debug universal APK в `artifacts/apk/`). Bootstrap и сборка апстрима приняты; **форк `app/`: P0 ACCEPT**, P1–P4 на финальной приёмке, P5–P6 в работе, P7–P8/P9 не начаты. |
| Android-приложение | **T9/T9R3, T10/T10R5, P0 — Accepted; P1–P4 — финальная приёмка** | ADR-0003 accepted; форк `app/` (PixelPlayer `v1.0.0-alpha.40`, ветка `spotik`, коммитов нет): `fun.r4r1ty.player`, namespace `com.pixel.player`, апдейтер полностью удалён, 4557 unit-тестов на P3/P4 зелёные, lint 0 errors, release unsigned, smoke Tinydroid OK; P1–P4 — ACCEPT WITH FIXES, исправления внесены/в работе; P5–P6 в работе. |
| Linux-приложение | **T11/T11R2 + spike T11R (технический Go) + Linux P0 — Accepted; L2 в работе** | ADR-0004: Rustify основной, Looper не нужен; spike: `-Prustify.loginHelper=false`, niri/XWayland, MPRIS, FLAC+Opus (`opus-pure 0.2.7`, нужен conformance/libopus-fallback до прода), `SpotikTheme`-прототип, `spotik-core` JVM, CLI, RPM; P0: Spotik Linux, `fun.r4r1ty.spotik`, `spotik-linux`, пути `~/.local/share/spotik`/`~/.config/spotik`/`~/.local/state/spotik`, `spotikMode`/`SpotikUiPolicy`, NOTICE BSD-3, иконка 512, RPM; ограничения: Seek O(n), только Ogg Opus, `duration_ms` None, `spotik-core` прототип; gates до MVP. |
| Источники и покрытие (T7) | **Accepted (T7R2)** | `sources/coverage.json` (generated_at 19:03:18Z: `lossless` 2, `lossy` 1522, `needs_account` 79, `unresolved` 142, `needs_manual` 142, `with_public_found_source` 1524, YouTube verified 1596), `sources/sources.jsonl`, `SOURCES.md` (T7-fix); `TORRENTS.md` частично устарел (84 vs 113 — O14). |
| Пилот-10 (T8) | **Accepted** | 10/10 файлов (6 Opus, 3 FLAC, 1 MP3), 203 630 700 Б, verify 10/10 ok, `artifacts/pilot-10/report.md`; `torrents/` удалён. |
| Docker/T12 | **Accepted (T12R3)** | Файлы T12-fix готовы (порт 18080, O4 закрыт, `/home/deploy/backups/spotik`, `deploy`+`docker cp`, Caddy `defer`); **деплой на `glebprod` не выполнялся** — O9 (окно/согласование). |

## Глоссарий

Базовые термины (HLC, op-log, tombstone, `trash/`, `wanted`, `needs_manual`, M3E, Monet, KMP, M3U8) — в [`README.md` § Глоссарий](README.md#глоссарий). Дополнительно:

- **`album_completion`** — признак «альбом добирается целиком» (правило >50% треков альбома в каталоге по метаданным Deezer; актуально: 1106 альбомов, 494 flagged = 50 многотрековых [42 + 8 аномалий Deezer] + 444 сингла 1/1 с `album_completion=false`, flagged с apibay-файлами 6, без файлов 45 многотрековых). В протоколе v1 поля нет; **v2 — ACCEPT (сервер 0.2.0, `docs/protocol.md` §10)** — nullable-объект Track `{album, album_artist, complete, expected_total, expected_track_ids}`, `protocol: 2`, `import-album-completion`; v1-fallback для старых серверов + локальная таблица; деплой O9 open.
- **`top2026`** — контекст треков из `Your_Top_Songs_2026.csv` (99 треков, `top_rank` 1–99).
- **`needs_account`** — кандидат источника требует аккаунт (RuTracker/LosslessClub/NNM); 79 треков в текущем покрытии.
- **`unresolved`** — подтверждённый публичный источник не найден (142 трека в актуальном покрытии T7-fix; `needs_manual` — 142; у 62 есть неподтверждённый YouTube-кандидат).
