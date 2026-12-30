# Ponify — встроенный в APK загрузчик (нативный форк PixelPlayer, без Termux)

- **Дата:** 2026-12-29 (редакция 2, учтены замечания ревью T10R)
- **Статус:** **T10 ACCEPT (T10R5)**; **P7 (HTTP-исполнитель, `SpotikAudioVerifier`, `SpotikMediaStoreWriter`, `SpotikDownloadWorker`, `spotik_downloads` v2) — ACCEPT**; **P8 (YouTube/torrent/Soulseek-исполнители) — не начат** (заглушки `manual_required`). Документ сохраняет исследование, рекомендации и контракт; см. `docs/CLIENTS.md`, `docs/API.md`, `docs/spec/05-ANDROID-APP.md`.
- **Контекст:** `ARCHITECTURE.md` §6–7, `TORRENTS.md`, `RESEARCH.md`, `docs/ADR-0003-pixelplayer.md`, `docs/pixelplayer-integration.md`, `docs/protocol.md`, `fetcher/` (`README.md`, `internal/model/model.go`, `internal/engine/engine.go`, `internal/executors/*`, `internal/sanitize/sanitize.go`), `server/internal/protocol/types.go`.
- **Решение Алексея:** Android-приложение — нативный форк PixelPlayer (Kotlin/Compose), всё внутри APK, без Termux; синхронизация с `ponify-syncd` по HTTPS+Bearer; приложение само докачивает недостающие треки (YouTube, торренты, direct HTTP) в `Music/Ponify`.
- **Что проверено:** GitHub API/raw (версии, лицензии, даты, README/исходники), Maven Central/JitPack/Google Maven (размеры артефактов, POM, классы `media3-muxer`), crates.io, документация Android (14–17), локальный аудит PixelPlayer `0343959` (2026-12-28), `fetcher`/`server` исходники, ELF-выравнивание нативных библиотек (`readelf`). В конце — список того, что **не проверено**.
- **Оговорка:** версии внешних библиотек и Android-поведение зафиксированы на 2026-12-29 по доступным источникам; перед интеграцией **пин**овать версии и перепроверить в spike. В конце сессии GitHub API исчерпал анонимный лимит (60 req/ч); часть данных добиралась через `raw.githubusercontent.com`, `git ls-remote`, Maven Central, JitPack, crates.io.

---

## 0. Краткий вывод (TL;DR)

| Источник | Основной вариант | Запасной | Решение |
|---|---|---|---|
| YouTube-аудио | **NewPipeExtractor v0.27.2** (GPL-3.0, Java, JitPack, ~2.7 МБ с зависимостями) | **InnerTubeX v0.14.0** (GPL-3.0, Kotlin KMP, JitPack, AAR 2.08 МБ) | Только lossy (Opus 251 ~160 kbps → remux в Ogg/Opus через `media3-muxer` `OggMuxer`, иначе AAC 140 128 kbps `.m4a`); cookies не нужны; `youtubedl-android` — **отклонить** (Python 3.8 vs yt-dlp ≥3.11, AAR 59–139 МБ) |
| Торренты | **libtorrent4j 2.1.0-39** (обёртка MIT, libtorrent BSD-3; основной jar 0.83 МБ + arm64 jar 6.2 МБ → `.so` 15.9 МБ; x86_64 jar 6.03 МБ; 16 KB alignment проверен) | **librqbit 9.1.0** (Apache-2.0, Rust) через собственный JNI | libtorrent4j — in-process, используется LibreTorrent (`2.1.0-38`); выборочная загрузка `Priority.IGNORE`, сразу `pause()`+`remove(handle)` без удаления staging после готовности (без сидирования; полностью запретить отдачу во время загрузки нельзя — только ограничивать, см. §3.1) |
| Soulseek | **`needs_manual`** + кнопка «Открыть Seeker» / копирование запроса | `soulseek-rs-lib` v22.0.0 (MIT, Rust) через JNI — фаза 2 | Готовой Android-библиотеки нет; `slskd`/`slskr` — AGPL-3.0: юридически совместимы с GPLv3 (§13), но политически не берём (обязательства AGPL включая сетевой §13), Seeker — C#-приложение |
| HTTP / прямая ссылка | **уже есть в PixelPlayer**: OkHttp 5.5.1 + `CloudTrackDownloadWorker` (Range/If-Range, `.part`, foreground dataSync) | — | Добавить `HttpDownloadExecutor` (контракт в §8.2), sha256, санитизацию URL/заголовков, запись в `MediaStore` (`Music/Ponify`); M3U — через `SpotikM3uWriter`/`DocumentTreeM3uFolder`, а не `CloudDownloadExports` |
| Проверка аудио | **уже есть**: `io.github.kyant0:taglib:1.0.6` (Apache-2.0; ISRC/теги/длительность) + `org.jellyfin.media3:media3-ffmpeg-decoder:1.9.0+1` (POM GPL-3.0, 1.46 МБ/ABI) + полный декод Media3/MediaCodec + sha256 | libFLAC JNI (BSD-3, ~0.3–0.5 МБ/ABI) для точного `flac -t`/MD5; `ffmpeg-kit-next` (LGPL-3.0, без готовых артефактов, только локальная сборка) | ffmpeg-kit (arthenica) архивирован, Maven-артефактов нет; отдельный ffprobe в APK для MVP не нужен |

**Рекомендованный стек:** `NewPipeExtractor` (YouTube) + `libtorrent4j` (торренты) + существующие `OkHttp`/`WorkManager`/`Media3`/`TagLib`/`CloudTrackDownloadWorker` + `media3-muxer` (Ogg/Opus) + `needs_manual` для Soulseek.
**Оценка роста APK (arm64):** ~+18–21 МБ (в основном несжатый `libtorrent4j.so` ~15.9 МБ; NewPipeExtractor ~2.7 МБ; desugaring; `media3-muxer` ~0.1 МБ; опционально libFLAC ~0.5 МБ). Точные цифры — в spike.
**Оценка T10-внедрения:** 11–20 рабочих дней (фаза 0: 1–2; фазы 1–7: 10–18), из них собственно исполнители T10/`P8` — 5–7 дней; пересчёт с `P8 3–5 дней` — в §8.3 (общий план PixelPlayer 17–25 + замена P8 на 5–7 → 19–27).

---

## 1. Что уже есть в PixelPlayer (аудит `0343959`, 2026-12-28)

PixelPlayer — удачная база для встроенного загрузчика: значительная часть инфраструктуры уже написана и покрыта тестами.

| Компонент | Факт | Как используем |
|---|---|---|
| Сборка | Kotlin 2.5.0, AGP 9.5.3, Compose BOM `2026.12.00`, Hilt 2.61, KSP, `minSdk 30`, `compileSdk/targetSdk 37`, NDK `27.2.12479018`, CMake, лицензия **GPL-3.0** (в ADR-0003 — GPL-3.0-or-later) | Совместимость с NewPipeExtractor/libtorrent4j по лицензиям (см. §7) |
| Сеть | Retrofit 3.0, OkHttp **5.5.1**, Ktor только как сервер в тестах; `usesCleartextTraffic="true"`, `network_security_config` с user-CA | OkHttp-клиент для `SpotikDownloadExecutor`, `NewPipeExtractor` Downloader; **отдельный строгий клиент** для рецептов (HTTPS-only, без cleartext/user-CA, без приватных IP — см. §5.3) |
| Фон | WorkManager **2.12.0**, `androidx.hilt:hilt-work`, `CloudTrackDownloadWorker` (`CoroutineWorker`), `setForeground(...)` с `dataSync`, при отказе foreground — `Result.retry`/продолжение позже; `SystemForegroundService` с `foregroundServiceType="dataSync"`; собственный `UpdateDownloadService` (dataSync FGS) | Готовый паттерн очереди/прогресса/нотификаций и FGS (его отключаем вместе с апдейтером — §8.4) |
| HTTP-докачка | `PartialDownload` (`.part` + `.part.info`: variant, ETag/Last-Modified, total, content-type) + `Range: bytes=N-` + `If-Range`; проверка `Content-Range`; лимит размера; проверка Content-Type; `CloudStreamSecurity` (безопасные редиректы, DNS-фильтр, запрет приватных IP) | Переиспользовать для `HttpDownloadExecutor`; добавить sha256, проверку длительности/формата |
| SAF | `CloudDownloadExports` (выбор дерева, persistable read+write, `createDocument`/`openOutputStream`), `M3uFolder`/`DocumentTreeM3uFolder` (атомарная замена temp → backup → rename), `FolderGrants` | `CloudDownloadExports` — **только пример SAF**; для M3U — `SpotikM3uWriter` + `DocumentTreeM3uFolder`/`FolderGrants` (см. §5.2) |
| MediaStore | `MediaStorePermissionHelper`: `createWriteRequest`/`createDeleteRequest`, `holdWriteAccess`, константа `MAX_FILES_PER_REQUEST = 1_000` (в комментарии — «Android 16 отказывает >2000», **не проверено** — см. §10), lookup по `DATA`/`_ID`/`VOLUME_NAME`; `MediaStoreObserver` (ContentObserver), `SyncManager` сравнивает поколения MediaStore в фоне | Запись новых аудио в `Music/Ponify` (свои строки не требуют consent), права на чужие файлы — только по действию пользователя |
| Метаданные/теги | `io.github.kyant0:taglib:1.0.6` (POM Apache-2.0, JNI `libtaglib.so` 1.25 МБ arm64, 16 KB alignment — проверено; внутри TagLib MPL-1.1/LGPL-2.1), `jaudiotagger 3.0.1`, `vorbisjava 0.10`, `MediaMetadataRetriever` | ISRC (`isrc`/`TSRC`), теги, длительность; запись канонических тегов **в staging-файл через TagLib до публикации** в MediaStore |
| Декодер | Media3 1.10.1 + `org.jellyfin.media3:media3-ffmpeg-decoder:1.9.0+1` (POM: **GPL-3.0**; AAR 2.91 МБ; `libffmpegJNI.so` 1.46 МБ arm64; 16 KB alignment — проверено) | Полный декод FLAC/Opus/MP3/AAC при верификации |
| Контейнеры | `AudioContainer`: MP3, M4A, FLAC, OGG_OPUS (`.opus`), OGG_VORBIS, WAV, AIFF; **WebM/Matroska не поддерживается** | YouTube Opus нельзя класть как `.webm` без remux в Ogg/Opus (§8.3) или брать AAC `.m4a` |
| Манифест | `INTERNET`, `ACCESS_LOCAL_NETWORK`, `ACCESS_NETWORK_STATE`, `READ_MEDIA_AUDIO`, `READ_MEDIA_IMAGES` (опц.), `READ_EXTERNAL_STORAGE` (maxSdk 32), `FOREGROUND_SERVICE`, `FOREGROUND_SERVICE_DATA_SYNC`, `FOREGROUND_SERVICE_MEDIA_PLAYBACK`, `POST_NOTIFICATIONS`, `WAKE_LOCK`, `REQUEST_IGNORE_BATTERY_OPTIMIZATIONS`; **нет** `MANAGE_EXTERNAL_STORAGE`/`WRITE_EXTERNAL_STORAGE`; есть `REQUEST_INSTALL_PACKAGES` (убираем вместе с апдейтером) | Новых «широких» прав не требуется |
| JitPack | `settings.gradle.kts`: JitPack ограничен `includeGroup` только для `com.github.philburk` и `com.github.racra` | Расширить exact-группами (регистр важен!) — см. §8.3, фаза 0 |
| Сеть/секреты | `CredentialPreferences` (EncryptedSharedPreferences + plain-fallback при сбое Keystore); `allowBackup="true"` с `backup_rules.xml`/`data_extraction_rules.xml`; встроенный апдейтер GitHub/F-Droid (`AppReleaseSource`, `AppUpdateManager`, `UpdateCheckWorker`, `UpdateDownloadService`, `UpdateInstallReceiver`) | Исключить `spotik_credentials`/`spotik_database`/`files/spotik/` из бэкапа; полностью отключить апдейтер (§8.4) |
| Прочее | Hilt Application `PixelPlayerApplication.startDeferredCoordinators()` | Учесть в `:potoken`-процессе InnerTubeX (см. §2.3) |

Вывод: **не нужно писать загрузчик с нуля**. Нужны: резолверы/исполнители рецептов (`SpotikSourceResolver`/`SpotikDownloadExecutor`), менеджер торрент-сессии, запись в MediaStore `Music/Ponify`, верификация, политика lossy/lossless и связка с `SpotikSyncWorker`/`SpotikDownloadWorker`.

---

## 2. YouTube-аудио внутри APK

### 2.1. Ключевой факт о 2026

YouTube в 2026 требует **PO-token** (BotGuard GVS/player) и использует **SABR/UMP** для web-клиентов; но клиент **VISIONOS 0.1** отдаёт полные аудиопотоки **без PO-token**, и именно он используется в актуальных открытых клиентах (NewPipeExtractor, Metrolist). Сессия живёт недолго: YouTube может ужесточить правила в любой момент, поэтому нужен запасной путь. Cookies/аккаунт не обязательны: анонимно доступен каталог и обычные треки; cookies дают Premium (256 kbps), age-restricted/приватные и т.п., но повышают риск бана аккаунта и требуют защищённого хранения — **не нужны для MVP**, в манифесте не хранить (сервер отклоняет поля с `token`/`cookie`/`session` и т.п. — `checkNoSecretKeys`).

### 2.2. NewPipeExtractor

| Параметр | Значение (2026-12-29) |
|---|---|
| Репозиторий | `TeamNewPipe/NewPipeExtractor`, ★2143, активен (push 2026-12-22) |
| Версия | **v0.27.2** (2026-12-19; тег `e76654f3…`), JitPack-сборка `ok` |
| Лицензия | **GPL-3.0** (LICENSE = GPLv3); совместим с PixelPlayer GPL-3.0(-or-later) |
| Язык/API | Java, `NewPipe.init(Downloader, Localization)`, `StreamInfo.getInfo(service, url)` → `getAudioStreams()` (`getUrl()`, `getItag()`, `getBitrate()`, `getFormat()`) |
| Кто использует | **NewPipe v0.29.3** (2026-11-10), `ArchiveTune` (0.27.1), форки `PipePipeExtractor` и `BravePipeExtractor` в SimpMusic (`v0.26.1` + коммиты) |
| Как достаёт потоки | `fetchVisionOsClient()` → `getVisionOsPlayerResponse()` (tokenless); WEB-клиент только для метаданных/миниатюр. `YoutubeStreamExtractor.setPoTokenProvider()` — **no-op**: «doesn't do anything… until SABR support is added». SABR не поддерживается |
| Зависимости | **JitPack:** `com.github.TeamNewPipe:NewPipeExtractor:v0.27.2` (README показывает lowercase `com.github.teamnewpipe` — включить обе группы/regex) и транзитивный `com.github.TeamNewPipe:nanojson:<commit e9d656…>`; **Maven Central:** jsoup 1.24.1 (0.59 МБ), Rhino 1.8.1 (1.27 МБ, JS для `sig`/`n`); **core library desugaring** `desugar_jdk_libs_nio` для `minSdk < 33` |
| Размер | JitPack jar **0.86 МБ** + Rhino 1.27 МБ + jsoup 0.59 МБ ≈ **2.7 МБ** (без нативных библиотек) |
| Риски | Нет PO-token/SABR-фолбэка: если YouTube отключит visionOS или начнёт массово требовать токен — часть треков перестанет скачиваться; 429/403 bot-check при серии запросов; Rhino/JitPack-зависимость; R8 keep-правила из README (`org.mozilla.javascript.**` и т.д.); требует desugaring |

### 2.3. InnerTubeX (запасной/альтернатива)

| Параметр | Значение |
|---|---|
| Репозиторий | `MetrolistGroup/innertubex`, ★72, GPL-3.0, Kotlin Multiplatform (Android/JVM/iOS) |
| Версия | **v0.14.0** (JitPack `ok`, коммит `8d6cfd7…`, дек. 2026); AAR `innertubex-android` **2.08 МБ** |
| Кто использует | **Metrolist v14.2.1** (2026-12-26, ★16.9k) и ещё ~20 приложений (BitChord, Vivi Music, Echo Music, Kreate, OpenTune, Natune, Sonora и др.) |
| Возможности | `YouTubeStreams.resolve(videoId, ContentHints(wantVideo=false, sabrFirst=false))`: `Direct` (visionOS tokenless), `Hls`, `Sabr`; PO-token minting через `WebViewTokenProvider(context)` (BotGuard в отдельном процессе `:potoken`), `QuackJS` (Kotlin-дешифратор sig/n, без JS-движка/JNI); fallback-клиенты и health-трекинг |
| Зависимости/вес | Ktor-клиент (можно на OkHttp-движке), QuackJS, корутины; полный рост APK не измерен (ориентир +3–5 МБ) |
| Интеграционные нюансы | Библиотека объявляет сервис/провайдер с `android:process=":potoken"`; Android создаёт в этом процессе `Application` (у PixelPlayer — Hilt-инициализация). **Обязательно** изолировать `Application`/`startDeferredCoordinators` для `:potoken` (не поднимать WorkManager/плеер/синк), иначе тяжёлый старт/падения; для простого Direct-скачивания можно обойтись без SABR, но `YouTubeStreams` всё равно тянет Ktor и QuackJS |
| Риски | Молодая библиотека (72★, один мейнтейнер Metrolist); сложнее NewPipeExtractor; зато есть SABR + PO-token, когда tokenless перестанет работать |

### 2.4. Остальные варианты (почему нет)

- **rustypipe** (`TeamPiped/rustypipe`, форк Codeberg ThetaDev): GPL-3.0, Rust, ★29, активен (2026-12-28). Для Android нужен Rust/NDK + JNI-мост; выигрыша перед готовыми JVM-библиотеками нет.
- **youtubedl-android** (`yausername/youtubedl-android`, 0.18.1 от 2025-11-16, GPL-3.0, ★1408): бандлит **Python 3.8** и yt-dlp; текущий yt-dlp (`2026.12.26`) требует **Python ≥ 3.11**, JS-рантайм (Deno/Node/QuickJS), `yt-dlp-ejs` и PO-token-провайдер. Плюс размеры AAR на Maven Central: `library` **59.2 МБ**, `ffmpeg` **139.4 МБ**, `aria2c` **20.3 МБ** (все ABI). Не обновлялся с ноября 2025 → **непригоден**.
- **yt-dlp в APK напрямую** (Python 3.11+ + Deno/QuickJS + EJS): 50–100+ МБ, хрупко; для Linux-ноутбука остаётся, в APK не тащить.
- **InnerTube API «с нуля»**: поддержка SABR/PO-token/расшифровки — сотни часов работы; есть готовые NewPipeExtractor/InnerTubeX.

### 2.5. Выбор лучшего аудиопотока без Premium

По `ItagItem` NewPipeExtractor (актуально на 2026):

| Itag | Формат | Битрейт | Примечание |
|---|---|---|---|
| **251** | WebM/Opus | ~160 kbps VBR | **лучший без Premium**; рекомендуется основным |
| 140 | MP4/AAC | 128 kbps | универсальный `.m4a`, без remux |
| 250 | WebM/Opus | ~70 kbps | только если 251/140 недоступны |
| 139 | MP4/AAC | 48 kbps | запасной |
| 141 | MP4/AAC | 256 kbps | Premium/cookies |
| 774 | WebM/Opus | 256 kbps | Premium (не в списке NewPipe ItagItem) |

Практика:
- Запрашивать **251 (Opus)** → проверять длительность ±3 с → скачать OkHttp → **remux WebM→Ogg/Opus** (`.opus`) через `androidx.media3:muxer` `OggMuxer` (§8.3, фаза 3) ИЛИ, если remux не прошёл, брать **140 (AAC `.m4a`)**.
- Причина: `AudioContainer` PixelPlayer **не знает WebM**; MediaStore может не проиндексировать `.webm` как аудио, а тег-писатель/плеер ожидают `.opus`/`.ogg`/`.m4a`. Для MVP допустим AAC 140 как «безопасный», но Opus 251 лучше по качеству.
- Помечать lossy **локально** (`wanted`/`local_tracks`/`DownloadOutcome.lossy`), **не добавлять поле `lossy` в манифест/ops**: сервер отклоняет неизвестные поля `400 invalid_op` (`types.go`, `parseField` default). В манифест можно писать `format`/`size_bytes`/`sha256`/`source` только по политике §8.2 (lossy vs lossless).
- Теги (title/artist/album/ISRC) — из метаданных YouTube Music/каталога Ponify, писать через TagLib/jaudiotagger в staging до публикации; после remux OggMuxer метаданные не пишет (`addMetadataEntry` → `UnsupportedOperationException`) — теги писать TagLib после remux.

### 2.6. Bot-check / PO-token / cookies (сводка 2026)

- PO-token — это **аттестация**, а не «взлом»: web/SABR требуют video-bound GVS-токен с watch-страницы (challenge + `EVENT_ID`) и отдельный player-токен; нельзя подставлять токен, добытый вне страницы. InnerTubeX умеет это через скрытый WebView (BotGuard, процесс `:potoken`); NewPipeExtractor — нет.
- **VISIONOS 0.1** отдаёт полные песни без PO-token (Metrolist `DefaultStreamResolver`, NewPipeExtractor) — рабочий путь на 2026-12-29, но YouTube может ограничить его в любой момент; `IOS_PRODUCER` тоже без токена, но отдаёт только muxed 360p (itag 18) — для аудио-загрузки не лучший.
- Анти-бот: всегда получать `visitorData` из Innertube; не долбить запросами — cooldown после HTTP 429/403 «automated queries» (в Metrolist: 30 с → 60 с экспоненциально), последовательные запросы, пауза между треками, один `visitorData` на сессию; при 403 «a bot» — не ретраить сразу.
- **Поиск по `query` небезопасен по качеству:** `ytsearch1` может вернуть кавер/ремикс/лайв/другую версию. Приоритет — `video_id`/`url` из рецепта. Если только `query`: искать несколько кандидатов, сверять нормализованные title/artist (кириллица, фиты, ремастеры) и длительность ±3 с, отклонять live/cover/remix/sped-up/8d; при неоднозначности — `NeedsManual`/подтверждение пользователя, а не первый результат.
- Cookies: **не нужны** для анонимной загрузки; если однажды понадобятся (age-restricted/Premium) — хранить только в Android Keystore/EncryptedSharedPreferences, никогда в манифесте/логах; использовать отдельный аккаунт и понимать риск блокировки.

### 2.7. Юридические риски YouTube

Скачивание с YouTube нарушает YouTube ToS и может нарушать авторские права (гл. 70 ГК РФ; ст. 1273 не универсальная индульгенция). Приложение с такой функцией не пройдёт модерацию Google Play (см. §8.4); распространять только как sideload/F-Droid/личную сборку, с явным предупреждением пользователю. Ответственность — на пользователе; в документации не позиционировать как «легальный обход».

---

## 3. Торренты на Android

### 3.1. libtorrent4j (рекомендуется)

| Параметр | Значение |
|---|---|
| Репозиторий | `aldenml/libtorrent4j`, ★295, активен (push 2026-02-07) |
| Версия | **2.1.0-39** (2026-02-07), Maven Central `org.libtorrent4j:*` |
| Лицензия | Обёртка/Java — **MIT** (`LICENSE.md`), libtorrent (C++) — **BSD-3-Clause**; всё совместимо с GPL-3.0 |
| Кто использует | **LibreTorrent** (`proninyaroslav/libretorrent`, ★4258, push 2026-12-27, `libtorrent4j 2.1.0-38`, minSdk 24, targetSdk 36) — боевое доказательство на Android |
| Язык/API | Java/SWIG: `SessionManager`, `TorrentHandle` (`filePriority(i, Priority.IGNORE)`, `filePriorities()`, `prioritizeFiles()`, `pause()`, `fileProgress()` / `fileProgress(file_progress_flags_t)`, `addListener`), `SessionManager.remove(TorrentHandle)` / `remove(TorrentHandle, remove_flags_t)`, `Priority`, `AddTorrentParams`, DHT (`startDht()`), magnet, BEP 52/53 |
| Размеры (Maven Central) | `libtorrent4j` **0.83 МБ**; `libtorrent4j-android-arm64` **6.2 МБ** → несжатый `libtorrent4j.so` **15.9 МБ**; `android-arm` 5.42 МБ; **`android-x86_64` 6.03 МБ** (нужен для AVD x86_64!); `android-x86` 6.0 МБ |
| 16 KB pages (Android 15+) | **Проверено `readelf`:** все `LOAD`-сегменты `libtorrent4j.so` (arm64) выровнены на `0x4000` (16 КБ); остальные ABI проверить в spike |
| Упаковка APK | `packaging.jniLibs.useLegacyPackaging = false` (по умолчанию; `.so` несжатые, с выравниванием 16 КБ), затем `zipalign -c -P 16 -v 4 <apk>` (build-tools 35+) и установка на 16 KB-образ/устройство; при `useLegacyPackaging=true` 16 KB-устройства не загрузят `.so` |
| ProGuard | `-keep class org.libtorrent4j.swig.libtorrent_jni {*;}` |
| Плюсы | In-process (тот же процесс/сервис), готовые Android-артефакты для 4 ABI (включая x86_64 для AVD), знакомый Java/Kotlin API, проверено LibreTorrent |
| Минусы/риски | Последний релиз 2026-02 (10 мес. без релиза; апстрим libtorrent 2.1.3 активен 2026-11); вес APK (+~16 МБ на arm64 из-за несжатого `.so`, в матрице считать `0.83 МБ jar + 6.2 МБ arm64 jar → .so 15.9 МБ`); `Priority.IGNORE`/прогресс/`remove` проверять в spike |

**Выбор файлов (аналог `filePrio=0`):**
1. До добавления торрента проверить свободное место (`DownloadStorage`, резерв 300 МБ) против ожидаемого размера (если известен из `.torrent`/метаданных; для magnet — после получения метаданных, до старта загрузки нужных файлов).
2. Проверить/вычислить **infohash** из рецепта (`infohash` нормализовать: lower/trim, 40 hex; поддержать base32 32 символа из magnet `xt=urn:btih:`); после получения `TorrentInfo`/`TorrentHandle` сверить `infoHash()` с рецептом; несовпадение → ошибка/следующий рецепт. Magnet в рецепте санитизировать: для canonical `source` оставлять только `xt=urn:btih:<infohash>` (без `tr`/`xs`/`dn`, где могут быть passkey/секреты, см. §5.3).
3. `sessionManager.addTorrent(magnet/url)` → дождаться метаданных (`TorrentInfo`).
4. Сопоставить файлы раздачи с рецептом `files[]` (нормализация имени + размер/длительность); всем ненужным — `handle.filePriority(i, Priority.IGNORE)`, нужным — `DEFAULT`/`TOP_PRIORITY`; можно `prioritizeFiles(mask)`. Проверить в spike, что libtorrent не создаёт/не качает игнорируемые файлы (или создаёт пустые заглушки — удалять при очистке).
5. Ждать завершения нужных файлов: `fileProgress()` (или `fileProgress(PIECE_GRANULARITY)`) = ожидаемому размеру; проверить overload/семантику возвращаемого массива в spike. По завершении — `pause()` и `sessionManager.remove(handle)` (без флага удаления файлов, чтобы не потерять staging); **не сидировать**, не передавать `delete_files` до копирования. После `remove` скопировать целевые файлы из staging в `filesDir/spotik/staging/<track_id>/` (или сразу использовать их), затем удалить дерево раздачи руками; fastresume — в приватной папке приложения (возобновление после kill).
6. **Отдача во время загрузки:** полностью отключить upload в libtorrent нельзя. `setUploadMode(bool)` — это **upload-only режим** (торрент только раздаёт и не качает), **не запрет отдачи**; `upload_rate_limit = 0` — «без лимита», а не «без отдачи». Можно лишь ограничивать отдачу ненулевым лимитом (например, 1–10 КБ/с; единицы — байты/с, проверить) и отключать сидирование сразу после готовности; в UI — предупреждение, что во время загрузки возможна отдача, и что раздача повышает юридическую ответственность.
7. Импорт в `Music/Ponify` (MediaStore/SAF), удаление staging, очистка fastresume.

### 3.2. librqbit (запасной)

- `ikatson/rqbit` (crates `librqbit`/`rqbit`), **Apache-2.0**, ★2135, crate **9.1.0** (2026-10-29), активность ноябрь 2026; magnet/DHT, последовательная загрузка по умолчанию, выборочная загрузка по regex/файлам, стриминг, HTTP API/Web UI.
- Нет готового Android/JNI-артефакта: нужен Rust-тулчейн + NDK + собственный JNI-мост (или встраивание локального HTTP-сервера rqbit, что всё равно требует Rust-кода в APK). Размер Rust-ядра (`tokio`/`hyper`/`rustls`) не измерен; ориентировочно +10–20 МБ/ABI — проверить.
- Лицензия совместима (Apache-2.0 → GPL-3.0), но трудозатраты и риск выше. Держать как запасной, если libtorrent4j заглохнет.

### 3.3. libtorrent C++ через NDK

`arvidn/libtorrent` v2.1.3 (2026-11-23, BSD-3, ★6179) — апстрим libtorrent4j. Сборка Boost/OpenSSL/libtorrent под 4 ABI + SWIG/JNI — это ровно то, что уже упаковано в libtorrent4j; писать своё нет смысла.

### 3.4. aria2

- `aria2/aria2`, ★43933, лицензия **GPL-2.0-or-later** (COPYING GPLv2, заголовки «or any later version» → совместимо с GPL-3.0), последний релиз 1.37.0 (2023-11), push 2026-06.
- Умеет HTTP Range и BitTorrent/magnet (`--select-file`, `--seed-time=0`), но это CLI/daemon; Android-сборка в youtubedl-android AAR `aria2c` — **20.3 МБ**; запуск отдельным процессом, интеграция с FGS/WorkManager/прогрессом/выбором файлов беднее, чем у libtorrent4j. Не основной вариант.

### 3.5. Android 14–16: фон, FGS, WorkManager (без противоречий)

- **Android 12+:** фоновое приложение не может запустить foreground service — `ForegroundServiceStartNotAllowedException`; запуск допустим только из видимого UI/по явному действию пользователя/в разрешённых исключениях (Android 14+ ужесточил). WorkManager `setForeground` использует `SystemForegroundService` и тоже может получить отказ, если приложение в фоне (как ловит `CloudTrackDownloadWorker` → `IllegalStateException`/`foregroundRefused`).
- **Android 14 (API 34):** обязателен `foregroundServiceType` и разрешение типа (`FOREGROUND_SERVICE_DATA_SYNC`) — у PixelPlayer уже есть.
- **Android 15 (API 35):** `dataSync` (и `mediaProcessing`) FGS суммарно **не более 6 часов за 24 часа**; по истечении `Service.onTimeout(int,int)` — несколько секунд на `stopSelf()`, иначе `RemoteServiceException`. Таймер общий для всех dataSync-FGS приложения; возврат приложения на передний план сбрасывает лимит. Ограничен запуск ряда FGS-типов (включая dataSync) из `BOOT_COMPLETED`; ограничен запуск FGS при активном `SYSTEM_ALERT_WINDOW`. (`developer.android.com/about/versions/15/behavior-changes-15` — проверено.)
- **Android 16 (API 36):** по документации `behavior-changes-16` (раздел Security) у приложений с targetSdk 36 `MediaStore.getVersion()` уникален для приложения — не полагаться на строку версии (у PixelPlayer сравнение поколений — проверить в spike). Остальные изменения фоновой работы/JobScheduler проверить на устройстве (в behavior-changes-16 явных изменений dataSync не найдено).
- **Android 17 (API 37):** `ACCESS_LOCAL_NETWORK` (runtime, группа NEARBY_DEVICES) для локальной сети, включая Tailscale `100.64.0.0/10` — у PixelPlayer разрешение и логика уже есть; downloader-запросы к YouTube/трекерам — интернет, не локальная сеть; связь с `SpotikSyncWorker` — по существующей схеме `LocalNetworkAccess` (запрос только по действию пользователя, фон без запроса).
- **Выбор модели (явно):**
  - **MVP:** `SpotikDownloadWorker` (`@HiltWorker CoroutineWorker`, unique work, foreground `dataSync` по образцу `CloudTrackDownloadWorker`/`NavidromeSyncWorker`): запускается по кнопке «Докачать» из UI и из `SpotikSyncWorker` (когда приложение на переднем плане/через expedited work); для торрентов — `NetworkType.UNMETERED`, `setForeground`, `WAKE_LOCK` (`PARTIAL_WAKE_LOCK`) на время активной торрент-загрузки, один торрент за раз; при отказе foreground/`onTimeout`/остановке воркера — сохранить `.part`/fastresume, `Result.retry()`/ждать ручную кнопку. Сессия libtorrent — singleton `TorrentSession` в процессе; воркер только владеет/паузами.
  - **Прод-вариант (если фоновые ограничения мешают):** отдельный `SpotikDownloadService` (FGS `dataSync`, запуск только из UI/по кнопке в уведомлении, уведомление с прогрессом/«Стоп», `onTimeout` → fastresume + stop) владеет `TorrentSession`; WorkManager остаётся для триггеров и HTTP/YouTube. Не заявлять запуск FGS из фона/`BOOT_COMPLETED` — это запрещено/ограничено.
  - В обоих вариантах ручная кнопка «Докачать» в UI всегда доступна; лимит 6 ч/24 ч общий для всех dataSync-FGS приложения (включая `SpotikSyncWorker`/`CloudTrackDownloadWorker`/`UpdateDownloadService` — последний отключаем).

### 3.6. Юридические риски торрентов

Скачивание коммерческих записей через торренты нарушает авторские права; **раздача (seeding) повышает ответственность**. Отключать сидирование сразу после завершения, ограничивать отдачу во время загрузки, предупреждать в UI; трекеры/домены могут быть заблокированы (РКН), rutracker требует аккаунт/VPN — приложение только исполняет рецепты из манифеста, не занимается поиском трекеров.

---

## 4. Soulseek

| Вариант | Язык | Лицензия | 2026 | Вывод |
|---|---|---|---|---|
| **soulseek-rs-lib** (`michel/soulseek-rs`) | Rust | **MIT** | crate **22.0.0** (2026-12-13), ★118, активен; полный протокол, поиск/загрузка, докачка `.part`, fallback через сервер | Совместим с GPL-3.0, но нет Android-сборки/JNI; молодой → **фаза 2**, не MVP |
| Soulseek.jvm (`ahianf/Soulseek.jvm`) | Java | GPL-3.0 | ★0, push 2026-08-26; virtual threads (Java 21) | На Android не готов (virtual threads/десктопный стек) → нет |
| slskd (`slskd/slskd`) | C#/ASP.NET | **AGPL-3.0** | 0.26.2 (2026-10-23), ★4499 | См. §7.2: юридически комбинируется с GPLv3 (§13), но итоговая работа становится AGPL-3.0 с сетевыми обязательствами + .NET-сервер не встраивается в APK → политически не берём |
| slskr (`snapetech-org/slskr`) | Rust | AGPL-3.0 | ★26, 2026-12-29 | То же — политически не берём |
| Seeker (`jackBonadies/SeekerAndroid`) | C# | GPL-3.0-only + доп. условия §7 | v3.15.1 (2026-11-18), ★789 | Отдельное приложение; встроить нельзя, использовать как ручной инструмент |

**Fallback для MVP:** `SoulseekDownloadExecutor` (`type="soulseek"`) всегда возвращает `NeedsManual(query / peer / remote_path)`; перебор идёт к следующему `alt_sources`, а `needs_manual` ставится только после исчерпания всех рецептов. UI показывает «Открыть Seeker» (пакет **`com.companyname.andriodapp1`** указан в Play-ссылке README Seeker — **проверить** `pm`/манифест в spike; иначе «Скопировать запрос» + «Поделиться»). После ручного скачивания в `Music/Ponify` — обычный скан/импорт. Позже (если Soulseek реально нужен) — JNI-обёртка над `soulseek-rs-lib` (MIT) с тестами на Android.

---

## 5. HTTP / прямые ссылки, хранение и безопасность рецептов

### 5.1. HTTP-загрузчик

- **OkHttp 5.5.1 + WorkManager/CoroutineWorker** — уже в PixelPlayer; `CloudTrackDownloadWorker` + `PartialDownload` реализуют докачку (`Range: bytes=N-`, `If-Range` по ETag/Last-Modified, проверка `Content-Range`, отказ от битого `.part`, лимит размера, проверка Content-Type, безопасные редиректы/DNS, периодическая проверка свободного места, foreground для долгих загрузок). Семантика как в `fetcher/internal/executors/http.go`: `206` с проверкой `Content-Range`, `200` при игноре Range → с нуля, `416` при совпадающем полном `.part` → готово, иначе ошибка/перекачка.
- **DownloadManager не подходит:** нет нормального контроля заголовков/Range/валидации/атомарности, запись только в разрешённые публичные папки/приватный каталог, уведомления системные, сложно встроить в очередь и sha256.
- Добавить: потоковый **sha256** (`MessageDigest`), сверку `size_bytes`/`sha256` из манифеста/рецепта по политике §8.2 (строгая проверка `sha256`/`size_bytes` — для lossless-контракта/pinned, а также при `track.format == ""` + непустых `track.sha256`/`size_bytes` (как `fetcher/verify.go:118-123`); при разрешённой lossy-замене старые `sha256`/`size_bytes` не контракт, пишутся новые), проверку длительности/кодека, очистку staging при ошибке, идемпотентность по `(track_id, sha256)`, `expectedSha256` зависит от формата/источника (см. §8.2).

### 5.2. Запись в `Music/Ponify` (Android 14–16, Scoped Storage)

**Валидация `relPath` (по `protocol.md` §3, `types.go: ValidPath`):**
- непустой UTF-8 **≤1024 байт**, Unicode **NFC** (NFD отклонять/нормализовать до проверки — для путей из манифеста уже NFC);
- относительный POSIX-путь: без ведущего `/`, без `\`, без NUL (`0x00`), без управляющих `< 0x20` и `DEL` (`0x7f`); без завершающего `/`;
- сегменты: не пустые, не `.`, не `..`, каждый **≤255 байт UTF-8**;
- для генерируемых имён — `SpotikPaths.sanitizePathSegment` (NFC, `/` и `\` → `_`, удаление control/NUL, trim, запрет `.`/`..`, обрезка ≤255 байт по границе символа, fallback `Unknown`); пустые/невалидные `album`/`album_artist` → `Unknown`; при записи проверять, что итоговый `RELATIVE_PATH` начинается с `Music/Ponify/`, без `..`, заканчивается `/`.

**Путь A — MediaStore (основной, без новых разрешений; `SpotikMediaStoreWriter` вызывается только после проверки аудио и lossy/lossless-политики §8.2):**
- `resolver.insert(MediaStore.Audio.Media.getContentUri(volumeName), ContentValues)`:
  - `DISPLAY_NAME` (имя файла), `MIME_TYPE` (`audio/flac`, `audio/ogg` или `audio/opus`, `audio/mp4` для `.m4a`, `audio/mpeg`), `RELATIVE_PATH = "Music/Ponify/<album_artist>/<album>/"` (**с завершающим `/`**; без ведущего `/`, без `..`; сегменты — `SpotikPaths.sanitizePathSegment`, пустые → `Unknown`), `IS_PENDING = 1`, минимальные колонки `TITLE`/`ARTIST`/`ALBUM`/`TRACK`/`YEAR`.
- **Теги — до публикации:** записывать `ISRC`, `ALBUM_ARTIST`, `TITLE`, `ARTIST`, `ALBUM`, `TRACK`, `DATE`, ReplayGain и обложку в staging-файл через TagLib/jaudiotagger (FLAC/MP3/Opus/M4A). Не полагаться на колонки `ISRC`/`ALBUM_ARTIST` MediaStore (их наличие/поведение на API 30–37 не проверено; `ISRC` в стандартной `MediaStore.Audio.Media` может отсутствовать; `ALBUM_ARTIST` — проверить в spike; неизвестное имя колонки в `ContentValues` может дать ошибку). После публикации MediaStore-сканер прочитает теги из файла.
- **Upsert по `(RELATIVE_PATH, DISPLAY_NAME)` в том же volume:** перед вставкой искать существующую строку `Audio.Media`; если своя — обновить (`IS_PENDING=1` → запись → `IS_PENDING=0`), не плодить дубли; если чужая — `MediaStore.createWriteRequest`/`createDeleteRequest` только по действию пользователя (переиспользовать `MediaStorePermissionHelper`), иначе `failed`/`needs_manual` с причиной `storage_permission_required` (не путать со статусами очереди §8.2). **Апгрейд lossy → lossless:** если для трека уже есть свой файл с прежним `path` (например `.opus`/`.m4a`) и публикуется lossless-результат с новым `path` (`.flac`) — после успешной публикации нового файла и до/в одной операции с записью `update` удалить старую свою строку/файл MediaStore (по сохранённым `content_uri`/`media_store_id`/`local_tracks.file_path`; своя строка удаляется без consent), обновить `local_tracks`/`song_map`; при ошибке публикации нового старый файл не трогать; orphan/дубль не остаётся (как и при обычной замене `lossy`-файла на новый `lossy` с другим именем/расширением).
- **`IS_PENDING`:** снимать `0` только после полного копирования/`flush`; при краше/отмене/повторе — при старте воркера удалять/перезаписывать свои незавершённые `IS_PENDING=1`-строки; учитывать, что Android может автоматически удалять «зависшие» pending-элементы через ~7 дней (по документации `MediaStore.MediaColumns#IS_PENDING` — проверить в spike), поэтому не оставлять pending и делать cleanup.
- **MIME/расширения:** `.opus`/`.ogg` (Ogg Opus), `.m4a` (MP4/AAC) — проверить в spike, как MediaStore индексирует (`audio/opus` vs `audio/ogg`, MIME для `.m4a`), и как их видит/играет PixelPlayer (`AudioMetaUtils` уже различает Ogg Opus по `OpusHead`). При проблеме — fallback на AAC `.m4a` (`audio/mp4`).
- **Тома:** не хардкодить `/storage/emulated/0`; использовать `MediaStore.getExternalVolumeNames`/`VOLUME_NAME` и `StorageVolume` (primary и SD-карта); `MediaStore.Audio.Media.getContentUri(volumeName)`.
- **Разрешения:** `READ_MEDIA_AUDIO` уже есть; для добавления своих файлов на API 29+ `WRITE_EXTERNAL_STORAGE` **не нужен**; `MANAGE_EXTERNAL_STORAGE` не добавлять.
- **Медиаскан:** после `IS_PENDING=0` отдельный `MediaScannerConnection.scanFile` не обязателен; PixelPlayer увидит через `MediaStoreObserver` / сравнение поколений MediaStore в `SyncManager`; после импорта — пнуть локальный скан/`SpotikLocalScanner` и `SyncManager.incrementalSync()` (под `SpotikLibraryMutex`), обновить UI.

**Путь B — SAF-дерево (M3U/обложки/не-аудио):**
- M3U писать **не** через `CloudDownloadExports`, а через **`SpotikM3uWriter`** поверх `M3uFolder`/`DocumentTreeM3uFolder` (атомарная замена temp → backup → rename: `DocumentsContract.createDocument/renameDocument/deleteDocument`) и `FolderGrants` (persistable READ|WRITE на выбранную `Music/Ponify`, освобождение неиспользуемых grant'ов); M3U-строки — абсолютные `<volumeRoot>/Music/Ponify/<rel>` (не `content://`), без `#PIXELPLAYER-*`; перезапись только при изменении содержимого; под `SpotikLibraryMutex`. `CloudDownloadExports` — только пример работы с SAF-деревом (не переиспользовать как M3U-писатель).
- Для произвольных не-аудио файлов в `Music/Ponify` (обложки и т.п.) — также SAF-дерево; MediaStore для не-аудио в `Music/` ненадёжен.

**Фон/права итого:** PixelPlayer уже имеет всё необходимое (`FOREGROUND_SERVICE_DATA_SYNC`, `POST_NOTIFICATIONS`, `WAKE_LOCK`, `READ_MEDIA_AUDIO`); новые права не нужны. На Android 12+ — запрет запуска FGS из фона; Android 15+ — 6 ч/24 ч для dataSync и запрет `BOOT_COMPLETED`; Android 17 — `ACCESS_LOCAL_NETWORK` только для локального/Tailscale URL синка (Tailscale **опционален**: публичный `https://player.r4r1ty.fun` разрешения не требует; для YouTube/трекеров — интернет, не локальная сеть).

### 5.3. Безопасность рецептов и секреты

- **Канонический рецепт (`RecipeDto`/`source`) — только поля протокола:** `type, infohash, magnet, url, files[], quality, video_id, query, peer, remote_path` (snake_case; см. §8.2). Всё остальное (заголовки, cookies, токены, подписанные query-параметры, userinfo, `Authorization`) **никогда** не пишется в `source`/`alt_sources`/outbox/Room/логи/бэкап.
- **Серверный валидатор:** `server/internal/protocol/types.go` `parseRecipeObject` → `checkNoSecretKeys` отклоняет рецепты с ключами, содержащими (case-insensitive, подстрока) `cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl`. Клиент **зеркалит** эту проверку перед записью op (`source`/`alt_sources`) и **дополнительно** использует allowlist полей; для рецепта сервер допускает произвольные не-секретные ключи, но наш canonical пишет только известные поля (`type, infohash, magnet, url, files[], quality, video_id, query, peer, remote_path`); неизвестные поля Track (включая `lossy`/верхнеуровневый `quality`) сервер отклоняет `400 invalid_op`.
- **Заголовки:** в протоколе поля `headers` нет. HTTP-заголовки — только runtime, из **allowlist**: `User-Agent`, `Accept` (и, при необходимости, `Accept-Language`); всё остальное отбрасывать/отклонять; **запрещены** `Authorization`, `Proxy-Authorization`, `Cookie`, `Set-Cookie`, `X-API-Key`, `X-Auth-*`, `Token`, `Password`, `Secret`, `Session`, `ARL` и любые ключи с этими подстроками (case-insensitive). Не хранить заголовки в БД/outbox/манифесте; не логировать.
- **URL:** санитизация как в `fetcher/internal/sanitize` (`URL`/`URLString`/`HTTPError`/`TextURLs`): убирать **userinfo, query, fragment** в логах, сообщениях об ошибках (включая `*url.Error`/OkHttp-ошибки и тексты исключений) и в canonical `source`. Для `http`-рецепта: if URL содержит userinfo/query (подписанная ссылка) — использовать в рантайме для текущей загрузки, но в `source`/outbox писать только `scheme://host/path` (или не писать `source` вовсе и помечать `needs_manual`, если без подписи повторно не скачать); секретные параметры не должны попадать в манифест/логи. Для `magnet` — canonical только `magnet:?xt=urn:btih:<infohash>` (без `tr`/`xs`/`dn`, где бывают passkey).
- **HTTPS-only по умолчанию и строгий TLS:** upstream PixelPlayer имеет `usesCleartextTraffic=true` и user-CA в `network_security_config`, поэтому одного манифеста недостаточно. `ConnectionSpec.MODERN_TLS` задаёт только версии TLS/шифры и **не управляет доверием к CA**. Отдельный строгий Ponify-OkHttp-клиент:
  - собственный `X509TrustManager` только с **системными CA** (системный trust store, без user-CA; например `TrustManagerFactory` поверх системного CA-хранилища / отдельный `network_security_config` domain-config с `<certificates src="system"/>` без `user` для известных хостов + кастомный `X509TrustManager` для произвольных хостов рецептов) и стандартный `HostnameVerifier`; для `player.r4r1ty.fun` при желании — pinning;
  - `ConnectionSpec.MODERN_TLS` + явная проверка схемы `https`; `http://`-рецепты в протоколе допустимы (`fetcher` принимает http/https), но Android strict-клиент: **`http://` вне явного debug-флага (`localhost`/`127.0.0.1`/`10.0.2.2`) → `NeedsManual("insecure_http_recipe")`** (переход к следующему рецепту, без сетевого запроса). Правило применяется и к `http`-рецепту, и к **`torrent.url` (`.torrent` URL)**; `magnet:` — не http (канонизировать до `xt=urn:btih:`, http-трекеры из magnet отбрасывать, DHT);
  - отказ от приватных/loopback/link-local/metadata IP (`169.254.169.254`, `10/8`, `172.16/12`, `192.168/16`, `127/8`, `::1`, `fc00::/7`, `fe80::/10`) на всех редиректах, лимит редиректов, запрет редиректа https→http, снятие `Authorization` при смене хоста (для синка); переиспользовать `CloudStreamSecurity` (уже проверяет приватные IP/DNS-пиннинг);
  - `Content-Type`/`Content-Length`/лимит размера, проверка `sha256`/длительности/формата после загрузки (§8.2).
- **Валидация рецепта:** `type` case-insensitive + trim → lower; `infohash` lower/trim (40 hex или base32→hex); `video_id` — `^[A-Za-z0-9_-]{11}$`; YouTube `url` — только https-хосты `youtube.com`/`www.youtube.com`/`m.youtube.com`/`music.youtube.com`/`youtu.be` **или `ytsearch…`** (`ytsearch1:<query>`, `ytsearch<digits>:<query>`, `ytsearch:<query>` — как в `fetcher`/§8.2, разбирается как поиск по `query` с проверками неоднозначности; некорректный `ytsearch` → `NeedsManual`; `http://` YouTube URL вне debug → `NeedsManual`), либо `video_id`/`query`; `query` — не пустой, разумный лимит; `peer`/`remote_path` — только метаданные для ручного режима (в сеть не ходить); `http` `url` — только https (см. выше), без секретов; `files[]` — лимит количества/длины, нормализация имён; общий размер рецепта ≤64 КБ (как на сервере). `manual`/неизвестный тип → `NeedsManual` (не ошибка).
- **Логи/БД/бэкап:** `Timber.tag("Spotik")` (внутреннее имя) без URL с query/userinfo, без заголовков и токенов; URL в логах — только `sanitize.URLString`; `CredentialPreferences`/токен — не в `SpotikDatabase`; `allowBackup` — исключения (см. §8.4); тест «в дампе БД/логах/бэкапе нет секретов».

---

## 6. Проверка аудио на устройстве

**Что нужно проверять:** длительность ±2–3 с против `duration_ms` манифеста, полный декод (аналог `flac -t` / `ffmpeg -f null -`), формат/кодек, ISRC (сверка), `sha256` файла, отсутствие обрезанного/битого файла, честная пометка lossy (локально).

| Инструмент | Что даёт | Лицензия | Размер / статус 2026 |
|---|---|---|---|
| **TagLib 1.0.6 (`io.github.kyant0:taglib`)** — уже в PixelPlayer | Чтение/запись тегов и audio properties (duration, sample rate, bitrate, channels), ISRC (Vorbis comment/ID3 `TSRC`), обложки | Обёртка Apache-2.0; TagLib MPL-1.1/LGPL-2.1 | AAR 1.82 МБ; `libtaglib.so` 1.25 МБ arm64 (16 KB OK) |
| **JAudioTagger 3.0.1 / VorbisJava** — уже в PixelPlayer | Резервное чтение/запись тегов, обложки | LGPL/MPL/BSD | JVM, ~0.5–1 МБ |
| **MediaMetadataRetriever** — платформа | Длительность, MIME, bitrate (быстро, без полного декода) | Android | 0 |
| **Media3 1.10.1 + `media3-ffmpeg-decoder 1.9.0+1`** — уже в PixelPlayer | Полный декод FLAC/Opus/MP3/AAC/… через ExoPlayer/`FfmpegAudioRenderer` (и платформенный MediaCodec): прогнать весь файл в счётчик сэмплов/пустой `AudioSink`, сравнить длительность/наличие ошибок | Media3 Apache-2.0; декодер POM **GPL-3.0** (FFmpeg) | AAR 2.91 МБ; `libffmpegJNI.so` 1.46 МБ/ABI (16 KB OK) |
| **libFLAC JNI (`xiph/flac`)** — добавить при необходимости | Точный аналог `flac -t`: полный декод + проверка MD5 из STREAMINFO | BSD-3 (`COPYING.Xiph`) | Не собран; оценить в spike (~0.3–0.5 МБ/ABI) |
| **ffmpeg-kit (arthenica)** | `ffprobe`/`ffmpeg -f null -` | LGPL-3.0 | **Архивирован** (GitHub API `archived=true`, push 2026-07-02); Maven Central `com/arthenica/ffmpeg-kit-audio` → 404 (в `com/arthenica/` только smart-exception). Не использовать |
| **ffmpeg-kit-next (arthenica)** | Официальное продолжение FFmpegKit, FFmpeg **9.0.2** (2026-10-24), Android API 24+, Kotlin API, SAF/mem-протоколы, LGPL-3.0 по умолчанию / GPL-3.0 с `--enable-gpl` | LGPL-3.0 / GPL-3.0 | **Нет готовых пакетов** — только локальная сборка (Nix или non-Nix, NDK r27d, `nix-android.sh`), AAR `com.arthenica:ffmpeg-kit-next:9.0.2` в локальном Maven. Тяжело; нужно только при строгом `ffprobe` |
| Форк SimpMusic `io.github.maxrave-dev:ffmpeg-kit-audio:6.0.1` | ffmpeg-kit-audio | LGPL-3.0 | Используется в SimpMusic (2026); JitPack `io.github.maxrave-dev` → «Repo not found» (координаты/репозиторий не подтверждены) |

**Рекомендация для MVP:**
1. `sha256` — потоково при записи/после staging.
2. `ISRC` и теги — через существующий TagLib (`propertyMap["ISRC"]`/`TSRC`), fallback — каталог Ponify; длительность — TagLib audio properties + `MediaMetadataRetriever`.
3. Полный декод — через Media3/`FfmpegAudioRenderer` (или MediaCodec) с подсчётом декодированных сэмплов и проверкой ошибок; длительность декода ±2–3 с против manifest. Дёшево (уже в APK), ловит обрезанные/битые файлы.
4. Если нужна строгость `flac -t` (MD5 STREAMINFO) — добавить небольшую JNI-обёртку над libFLAC (BSD-3) или сравнить PCM-MD5; проверить в spike.
5. **ffmpeg-kit-next/ffprobe не тащить в MVP**: локальная сборка + вес; вернуться, если понадобится спектр/транскод-детект или точный `ffprobe`.

---

## 7. Сравнительная матрица и лицензии

### 7.1. Матрица

| Библиотека | Язык | Лицензия | Версия / живость (2026-12-29) | APK-вес (arm64, ориентир) | Риск | Трудозатраты |
|---|---|---|---|---|---|---|
| **NewPipeExtractor** | Java | GPL-3.0 | v0.27.2 (2026-12-19), ★2143, активен | ~2.7 МБ + desugaring | Средний: visionOS tokenless, нет PO-token/SABR | Низкие (1–2 д) |
| **InnerTubeX** | Kotlin KMP | GPL-3.0 | v0.14.0 (дек. 2026), ★72, активен; Metrolist v14.2.1 | AAR 2.08 МБ + Ktor/QuackJS (~3–5 МБ, не измерено) | Средний: молодая, `:potoken`-процесс/WebView, Hilt-нюанс | Средние (2–4 д) |
| rustypipe | Rust | GPL-3.0 | ★29, активен (2026-12-28) | Rust lib + JNI (не измерено) | Высокий: JNI/NDK | Высокие |
| youtubedl-android 0.18.1 | Java+Python | GPL-3.0 | 2025-11-16, ★1408; Python 3.8 | 59 МБ library + 139 МБ ffmpeg (все ABI); Python ≥3.11 нужен | **Блокер**: несовместим с yt-dlp 2026 | — |
| **libtorrent4j 2.1.0-39** | Java/SWIG (C++) | MIT + BSD-3 | 2026-02-07, ★295; LibreTorrent использует | основной jar **0.83 МБ** + arm64 jar **6.2 МБ** → `.so` **15.9 МБ** несжато (+ x86_64 jar 6.03 МБ для AVD) | Средний: редкие релизы, вес, сидирование/выбор файлов | Средние (2–4 д) |
| librqbit 9.1.0 | Rust | Apache-2.0 | crate 2026-10-29, ★2135, активен | Rust lib/JNI не измерен (~10–20 МБ?) | Высокий: нет Android/JNI, сборка | Высокие |
| libtorrent C++ NDK | C++ | BSD-3 | v2.1.3 (2026-11-23), ★6179 | ~16 МБ + Boost/OpenSSL | Очень высокий: своя сборка | Очень высокие |
| aria2 | C++ | GPL-2.0-or-later | 1.37.0 (2023-11), push 2026-06 | AAR 20.3 МБ (все ABI) | Средний: CLI/процесс, интеграция | Средние |
| soulseek-rs-lib 22.0.0 | Rust | MIT | 2026-12-13, ★118, активен | Rust lib + JNI (не измерено) | Средний/высокий: молодой, нет Android | Высокие (фаза 2) |
| Soulseek.jvm | Java | GPL-3.0 | ★0, 2026-08-26 | — | Высокий: virtual threads, не Android | — |
| slskd / slskr | C#/Rust | AGPL-3.0 | активны | — | Политически не берём (AGPL-обязательства, §13; см. §7.2) | — |
| Seeker 3.15.1 | C# | GPL-3.0-only + §7 | 2026-11-18, ★789 | отдельное приложение | Ручной режим | 0 (intent) |
| OkHttp + WorkManager | Kotlin/Java | Apache-2.0 | уже в PixelPlayer (5.5.1 / 2.12.0) | 0 (есть) | Нет | Низкие |
| DownloadManager | Android | — | платформа | 0 | Не подходит (нет контроля/Range/sha) | — |
| Media3 FFmpeg decoder 1.9.0+1 | Java+JNI | POM GPL-3.0 | уже в PixelPlayer | 1.46 МБ/ABI (есть) | Нет | Низкие |
| TagLib 1.0.6 | Kotlin+JNI | Apache-2.0 (TagLib MPL/LGPL) | уже в PixelPlayer | 1.25 МБ/ABI (есть) | Нет | Низкие |
| media3-muxer 1.10.1 (`OggMuxer`) | Java | Apache-2.0 | версия совпадает с Media3 1.10.1 (зависимость добавить явно — в Compose BOM её нет) | AAR 0.10 МБ | Низкий/средний: только Ogg Opus, без метаданных (`@UnstableApi`) | 0.5–1 д + spike |
| libFLAC JNI | C+JNI | BSD-3 | 1.5.0 (2025-02) | ~0.3–0.5 МБ/ABI (оценка) | Низкий | Низкие/средние |
| ffmpeg-kit (arthenica) | — | LGPL-3.0 | **архивирован**, Maven 404 | — | Не использовать | — |
| ffmpeg-kit-next 9.0.2 | Kotlin+C | LGPL-3.0 (GPL-3.0 с --enable-gpl) | 2026-10-24, ★229, активен | только локальная сборка (Nix), размер проверить | Высокий: сборка/вес | Средние/высокие |

### 7.2. Совместимость с GPL-3.0 (PixelPlayer)

PixelPlayer распространяется под **GPL-3.0** (в ADR-0003 — GPL-3.0-or-later); `THIRD_PARTY_NOTICES.md` уже фиксирует GPL-3.0 для `media3-ffmpeg-decoder` и Apache-2.0 для TagLib.

- **Совместимо:** MIT (libtorrent4j, soulseek-rs), BSD-2/3 (libtorrent, libFLAC), Apache-2.0 (librqbit, TagLib-обёртка, QuackJS/quickjs-kt, OkHttp, media3-muxer), LGPL-2.1/3.0 (TagLib, FFmpeg/ffmpeg-kit-next LGPL-сборка), MPL-1.1/2.0 (TagLib; MPL-2.0 совместима с GPLv3 при соблюдении условий; TagLib двойная MPL-1.1/LGPL-2.1), GPL-3.0 (NewPipeExtractor, InnerTubeX, rustypipe, GPL-сборка FFmpeg — итоговая работа остаётся GPL-3.0), GPL-2.0-or-later (aria2 — можно лицензировать как GPLv3).
- **AGPL-3.0 (slskd, slskr):** **GNU GPLv3 §13 прямо разрешает объединение с AGPLv3**; комбинированная работа при этом распространяется под **AGPL-3.0** (сетевые обязательства §13: пользователям, взаимодействующим с сервисом по сети, должен предоставляться соответствующий исходный код). Это не «юридическая несовместимость». Решение **политическое**: не брать slskd/slskr в APK, потому что это навязало бы AGPL-обязательства всему приложению (и .NET-сервер всё равно не встраивается в Android-процесс); Soulseek — `needs_manual`/фаза 2 (MIT `soulseek-rs`).
- **Нельзя смешивать:** GPL-2.0-only (без «or later») с GPL-3.0 — таких среди выбранных нет.
- **Обязанности при распространении APK:** исходники форка под GPL-3.0(-or-later, с учётом AGPL если бы взяли), сохранение лицензий/уведомлений, не использовать имя/торговые марки апстрима, пометка об изменённой версии. Для личного использования обязательства не возникают, но при раздаче — да.
- JitPack-артефакты NewPipeExtractor/InnerTubeX — GPL-3.0; добавить в `THIRD_PARTY_NOTICES.md`/`docs/DEPENDENCY_LICENSES.md`. `media3-muxer` — Apache-2.0 (новый артефакт в NOTICES).

---

## 8. Рекомендованный стек и план внедрения в PixelPlayer

### 8.1. Стек

**Основной:**
- YouTube: **NewPipeExtractor v0.27.2** (OkHttp Downloader, `StreamInfo.getInfo`, выбор 251 → `media3-muxer` Ogg/Opus или fallback 140 `.m4a`, cooldown на 429, lossy-флаг локально, политика §8.2).
- Торренты: **libtorrent4j 2.1.0-39** (in-process `TorrentSession`, `Priority.IGNORE`, выборочные файлы, `pause()` + `remove(handle)` без удаления staging после готовности, без сидирования; проверки infohash/места; x86_64 для AVD).
- HTTP: существующие **OkHttp 5.5.1 + `CloudTrackDownloadWorker`/`PartialDownload`** + новый `HttpDownloadExecutor` (строгий TLS-клиент, санитизация, sha256).
- Запись: **MediaStore Audio `Music/Ponify/...`** (IS_PENDING, upsert, теги TagLib до публикации); M3U — **`SpotikM3uWriter`/`DocumentTreeM3uFolder`/`FolderGrants`** (не `CloudDownloadExports`).
- Проверка: существующие **TagLib 1.0.6** + **Media3 FFmpeg decoder** (полный декод) + `MediaMetadataRetriever` + sha256; при необходимости libFLAC JNI.
- Soulseek: **`needs_manual`** + Seeker.

**Запасной:**
- YouTube: **InnerTubeX v0.14.0** (если spike покажет bot-check/PO-token/SABR-проблемы или visionOS сломается; `:potoken`-процесс + изоляция Application).
- Торренты: **librqbit 9.1.0** через JNI (если libtorrent4j перестанет обновляться/сломается на 16 KB).
- Проверка: libFLAC JNI / `ffmpeg-kit-next` (при требовании строгого `ffprobe`).
- Soulseek: `soulseek-rs-lib` через JNI (фаза 2).

### 8.2. Контракт рецептов, статусы, интерфейс исполнителя

**Единственная модель рецепта — `RecipeDto`, 1:1 с `fetcher/internal/model/model.go` (`Recipe`) и `docs/protocol.md`:**

> Отдельного `DownloadRecipe(type, params: Map<String, String>, quality)` **нет** — исполнитель получает `RecipeDto` напрямую; маппинга дважды не нужно. Контракт в `docs/pixelplayer-integration.md` §3.6 уже синхронизирован T9 (1:1 с T10: `RecipeDto`/`PinnedRecipe`/`download(jobId, …)`/`cancel(jobId)`).

```kotlin
@Serializable
data class RecipeDto(
    val type: String,                         // нормализуется: lowercase + trim
    val infohash: String? = null,             // lowercase + trim (40 hex; base32 → hex)
    val magnet: String? = null,
    val url: String? = null,                  // torrent: magnet/.torrent URL; youtube: video URL или ytsearch…; http: URL
    val files: List<String>? = null,          // torrent: имена файлов раздачи
    val quality: String? = null,              // "flac_16_44100", "opus_160", "aac_128", ... (только внутри рецепта!)
    @SerialName("video_id") val videoId: String? = null,
    val query: String? = null,                // youtube search / soulseek
    val peer: String? = null,                 // soulseek
    @SerialName("remote_path") val remotePath: String? = null, // soulseek
) {
    fun normalize() = copy(
        type = type.trim().lowercase(),
        infohash = infohash?.trim()?.lowercase(),
    )
    /** Канонический вид для source/alt_sources/outbox: только известные поля протокола, без секретов. */
    fun canonical(): RecipeDto = /* normalize + sanitize url/magnet + whitelist above */
}
```

- **В `RecipeDto`/canonical-схеме НЕТ `sha256`:** у `fetcher.Recipe` и сервера такого поля нет. Если нужен «явно пинованный рецепт» со строгим sha256 — это **runtime-only** обёртка `PinnedRecipe(recipe: RecipeDto, pinnedSha256: String?, pinnedSizeBytes: Long?, headers: Map<String,String>)` в памяти/приватной конфигурации; в `source`/`alt_sources`/outbox/Room/логи она не сериализуется (см. §5.3, §8.2).
- JSON — **snake_case**: `video_id`, `remote_path`, `infohash`, `alt_sources`, `size_bytes`, `duration_ms`, `album_artist`, `track_no` (не `videoId`/`sizeBytes`).
- Разбор: `SpotikSourceResolver.recipesFor(track)` берёт `source` + `alt_sources` (порядок как у `Track.Recipes()` в `model.go`), каждый `normalize()`; пустой `type` пропускается. **Лимиты как на сервере (`types.go`):** рецепт (JSON) ≤65536 байт; `alt_sources` ≤64 записей и **суммарный сериализованный размер `alt_sources` ≤65536 байт (64 КиБ)** (`types.go:402-404`); вложенность ≤8; ключи с секретными подстроками (`cookie/token/authorization/password/secret/session/arl`) запрещены. При превышении — `NeedsManual("alt_sources_too_large")`/пропуск рецепта, не `failed`.
- Типы:
  - `torrent` — принимает `url` (`.torrent` http(s) **или** `magnet:` в `url`), `magnet`, `infohash` (хотя бы одно; если только `infohash` — собрать magnet `magnet:?xt=urn:btih:<hash>`), `files[]`; `http://` `.torrent` URL вне debug → `NeedsManual` (§5.3);
  - `youtube` — `url` (https-хосты YouTube **или `ytsearch…`**, как в `fetcher/README.md` и `youtube.go`: `ytsearch1:<query>`, `ytsearch<digits>:<query>`, `ytsearch:<query>` — разбирается как поиск по `query`, с теми же проверками неоднозначности; некорректный `ytsearch` → `NeedsManual`), `video_id`, `query`; ровно 1:1 с `fetcher`;
  - `soulseek` — `query`, `peer`, `remote_path` (для ручного режима — все три сохраняются в запрос/UI, в сеть из APK не ходим);
  - `http` — `url` (https, без секретов; `http://` вне debug → `NeedsManual`, §5.3);
  - `manual` и любой неизвестный тип → `NeedsManual("unsupported_recipe:<type>")` **без запроса в сеть**.
- **Ошибки: `NeedsManual` vs `Failed` (как в `fetcher`):**
  - `NeedsManual` = аналог `model.ManualError` (`Manual`): неподдерживаемый/`manual`-рецепт, отказ lossy/lossless (§ниже), некорректный/отрицательный `quality`, отсутствие обязательных полей рецепта (`torrent` без infohash/magnet/url, `youtube` без url/video_id/query, `http` без url), `http://` вне debug, неоднозначный YouTube-поиск. **Не ретраится:** `attempts = 0`, переход к следующему рецепту; если рецепты кончились — статус `needs_manual` (как `Engine.processTrack`: `ManualError` → `RecipeIndex++`; `RecipeIndex >= len(recipes)` → `needs_manual`).
  - `Failed` (обычная ошибка) = сеть/HTTP 4xx/5xx, таймаут, битый/недокачанный файл, `Content-Type`, несовпадение длительности/формата/`sha256`/`size_bytes`, ошибка декода/remux, нет места. **Ретраится:** `attempts++`, `Retry` с backoff (`attempts < MaxAttempts`, по умолчанию 3); при `attempts >= MaxAttempts` → `attempts = 0`, `RecipeIndex++` (следующий рецепт); когда рецепты кончились — статус **`failed`**, `Cycles++`, `next_retry_at = backoff(Cycles)` (как `engine.go`); ручная кнопка «Повторить» сбрасывает цикл. Не путать: `failed` ≠ `needs_manual`.
  - **Отмена (`ctx`/`cancel(jobId)`):** статус остаётся `pending`, `attempts`/`RecipeIndex` не меняются, рецепты дальше не перебираются (как `TestEngineCanceledContextDoesNotAdvanceManualRecipes`).
- **Статусы очереди — только принятый словарь `model.go`:** `pending`, `searching`, `downloading`, `verifying`, `importing`, `done`, `needs_manual`, `failed` (никаких `queued`/`resolving`). Причины (`error_code`) — отдельным полем: `no_source_recipe`, `lossy_refused_lossless`, `sha_mismatch`, `size_mismatch`, `format_mismatch`, `storage_permission_required`, `unsupported_recipe`, `insecure_http_recipe`, `ambiguous_youtube_match`, `alt_sources_too_large`, `no_space`, `duration_mismatch`, `decode_failed`, `rate_limited`, `http_403`, ... `token`/секреты не в причинах.
- **`lossy`/`quality` в манифест не вводить:** `lossy` — только локальное (`wanted`/`local_tracks`/`DownloadOutcome`); `quality` — **не поле Track** (верхнеуровневого `quality` в `Track`/`protocol.Track` нет; только `source.quality`/`alt_sources[].quality` внутри рецептов). В ops `add`/`update` писать только поля Track: `format`, `size_bytes`, `sha256`, `path`, `source`, `alt_sources` и т.п.; `lossy` и верхнеуровневый `quality` сервер отклонит `400 invalid_op` (неизвестное поле). `DownloadResult.quality` — локальная metadata результата, в манифест не пишется.

**Политика lossy vs lossless (согласована с `ponify-fetcher`):**
- `isLosslessFormat(format)`: `flac, alac, wav, wave, aiff, aif, ape, wv, wavpack` (как `engine.go: isLosslessFormat`).
- `RecipePromisesLossless(quality)`: кодек из `quality` (часть до `_`, `parseQuality`, как в `youtube.go`) входит в lossless-набор; например `flac`, `flac_16_44100`, `wav_16` → true; `"opus_128"`, `"mp3_320"`, `"192K"`, `"aac"` → false.
- YouTube — **всегда lossy-источник**, даже если контейнер/транскод выглядит lossless (`media.Lossy = true` принудительно, `engine.go:358`).
- **Проверка ДО загрузки/remux (пропуск рецепта, `NeedsManual`, как `Engine.processTrack`):**
  1. `recipe.type == "youtube"` и `isLosslessFormat(track.format)` → `NeedsManual("youtube: манифест ожидает lossless...")` **до** запуска и без ретраев; переходим к следующему рецепту (TestEngineYouTubeLosslessTrackFallsBackToAlt).
  2. `recipe.type == "youtube"` и `RecipePromisesLossless(recipe.quality)` → `NeedsManual("youtube: рецепт обещает lossless...")`.
- **Проверка ПОСЛЕ проверки аудио, но ДО `SpotikMediaStoreWriter`** (в `SpotikDownloadWorker`/`SpotikRepository`; при отказе — удалить staging, **не** вызывать MediaStore-писатель; если файл/строка уже опубликованы из-за сбоя/повтора — немедленно удалить свою строку/файл MediaStore, затем не писать `update`):
  3. `recipe.type == "youtube"` ⇒ `lossy=true`; если `RecipePromisesLossless(recipe.quality)` и фактически lossy → отказ (не импортировать).
  4. **`format == ""` и `source.quality` обещает lossless** (`track.Source` есть, `RecipePromisesLossless(track.Source.Quality)`), а выбран fallback-рецепт (`index > 0`) и результат lossy → **`NeedsManual`** (TestEngineLosslessSourceRejectsLossyFallback): lossy-файл **не импортируется**, **не публикуется в MediaStore**, **не пишется `update`** в манифест.
  5. Lossless-контракт манифеста определяется **только** через `format` и `source.quality` (не через «sha256 lossless-файла»): если `isLosslessFormat(track.format)` **или** (`track.format == ""` и `track.Source != null` и `RecipePromisesLossless(track.Source.Quality)`) — никакой YouTube/Opus/AAC/MP3-результат не пишет `update`/`add` в манифест и не публикуется; исход — `needs_manual`/следующий рецепт (+ локальная пометка `lossy_refused_lossless`), staging удаляется; согласовано с Linux (`ponify-fetcher` тот же отказ).
  6. Lossy-результат разрешён к импорту/записи `update` только если манифест не обещает lossless: `format == ""` без lossless `source.quality`, **или** `format` уже lossy (`opus/ogg/mp3/aac/m4a/...`). При этом:
     - если `track.format` непустой lossy — требовать совпадение фактического формата с ним (как `verify.FormatMatches`), иначе не публиковать/не перезаписывать манифест (`needs_manual`/локальная пометка; либо только по явному разрешению пользователя);
     - lossless-результат (новый FLAC) может заменить lossy-контракт (улучшение) — публикуется и пишет `update` с новым `format`/`sha256`/`size_bytes`/`source`; старый lossy-файл/своя строка MediaStore по прежнему `path` (`.opus`/`.m4a`) **удаляется/заменяется после успешной публикации нового и до/вместе с `update`** (§5.2), чтобы не было orphan/дубля; при ошибке публикации новый откатывается, старый остаётся;
     - в `update` писать `path`, `format`, `size_bytes`, `sha256` (**новый фактический**), `source` = **канонический использованный рецепт без секретов**; `lossy`/верхнеуровневый `quality` — нет.
- **`expectedSha256` и `size_bytes`: строгая сверка vs разрешённая lossy-замена:**
  - **Lossless `format` требует совпадения формата результата:** если `isLosslessFormat(track.format)`, то фактический формат результата обязан совпасть с `track.format` (нормализованно, как `FormatMatches`/`verify.go:115-117`); несовпадение (например, манифест `flac`, а результат `wav`/lossy) → **отказ до sha/публикации**: удалить staging, `Failed`/`NeedsManual` (`format_mismatch`), `update` не писать. Только при совпавшем формате применяется строгий pin.
  - **Строгий контракт (`Pin(expectedSha, expectedSize, STRICT)`):** применяется только (а) при **lossless-контракте** — `isLosslessFormat(track.format)`, формат результата совпал, и непустой `track.sha256`/`size_bytes`; либо (б) при `track.format == ""` и непустом `track.sha256`/`size_bytes` — **синхронно с `fetcher/verify.go:118-123`** (там непустой `track.sha256`/размер проверяются и без `format`; `source.quality` может быть lossless-обещанием, но pin — это сам непустой `track.sha256`/`size_bytes` из манифеста), либо (в) runtime-only `PinnedRecipe.pinnedSha256`/`pinnedSizeBytes` (не поля `RecipeDto`/canonical, в манифест/outbox не попадают). При несовпадении: удалить staging, один раз перекачать с нуля, повторно — `Failed`/`NeedsManual` (`sha_mismatch`/`size_mismatch`), не импортировать/не публиковать (как `pixelplayer-integration.md` §3.6).
  - **Разрешённая lossy-замена (без строгого sha/size):** `track.format` lossy (например `opus`) + старый `track.sha256`/`size_bytes` от прошлого файла, а выбран другой источник/рецепт/качество — старые `sha256`/`size_bytes` **не** являются контрактом и **не** применяются; перекачка не падает `sha_mismatch`/`size_mismatch`: считаются новые sha256/`size_bytes`, проверяются декод/длительность/формат, файл публикуется, в `update` пишутся **новые** `sha256`, `size_bytes`, `format`, `source`. Это **осознанное отличие Android от `fetcher/verify.go:118-123`** (fetcher проверяет непустой `track.sha256`/размер безусловно; на Android lossy-перекачка из другого источника должна проходить и обновлять хэш/размер, иначе lossy-фолбэк невозможен); зафиксировать в ADR/тестах.
  - `track.format == ""` **без** непустого `track.sha256`/`size_bytes` и без runtime pin: `expectedSha256 = null`, `expectedSizeBytes = null`; sha256/размер считаются и пишутся в `update` (если политика разрешает).
  - `expectedFor(track, pinnedRecipe, resultFormat)`: `pinnedSha256`/`pinnedSizeBytes` → STRICT; иначе:
    - если `isLosslessFormat(track.format)`: при `normalized(resultFormat) != normalized(track.format)` → `REJECT(format_mismatch)`; при совпадении — `track.sha256`/`size_bytes` (если непустые) → STRICT, иначе `null`;
    - если `track.format == ""`: `track.sha256`/`size_bytes` (если непустые) → STRICT, иначе `null`;
    - иначе (lossy `format`): `null` (lossy-замена/новый файл).
    `size_bytes` проверяется по тому же правилу, что и `sha256` (не отдельный контракт для lossy).
- **`DownloadOutcome.Done` несёт `lossy`/`quality`:** `stagingFile`, `format`, `quality`, `sha256`, `sizeBytes`, `durationMs`, **`lossy: Boolean`**, `recipe` canonical (`RecipeDto`). Только `SpotikDownloadWorker`/`SpotikRepository` решает, публиковать ли файл и писать ли `update` в outbox (по политике выше).

**Интерфейс исполнителя (исправленный контракт; старый сниппет в `docs/pixelplayer-integration.md` §3.6 обновляет T9-fix2):**

```kotlin
data class DownloadResult(
    val stagingFile: File,
    val format: String,
    val quality: String?,    // локальная metadata результата; в Track/манифест не пишется
    val sha256: String,
    val sizeBytes: Long,
    val durationMs: Long,
    val lossy: Boolean,
    val recipe: RecipeDto,   // canonical(), без секретов
)
sealed interface DownloadOutcome {
    data class Done(val result: DownloadResult) : DownloadOutcome
    data class NeedsManual(val reason: String) : DownloadOutcome // ManualError: перебор продолжается, без ретраев
    data class Retry(val reason: String, val backoffMs: Long) : DownloadOutcome // обычная ошибка, attempts++
    data class Failed(val reason: String) : DownloadOutcome // исчерпаны MaxAttempts по всем рецептам
}

interface SpotikDownloadExecutor {
    val type: String // "http" | "youtube" | "torrent" | "soulseek"
    /** jobId уникален на процесс; один executor может вести несколько заданий (или строго 1 — см. ниже). */
    suspend fun download(
        jobId: String,
        recipe: RecipeDto,
        pinned: PinnedRecipe?, // runtime-only pinnedSha256/pinnedSizeBytes/headers; не сериализуется в source/outbox
        targetDir: File,
        onProgress: (downloaded: Long, total: Long?) -> Unit,
    ): DownloadOutcome
    /** Отменяет ТОЛЬКО задание jobId этого executor'а; чужой/неизвестный jobId — no-op. */
    fun cancel(jobId: String)
}
```

- **Отмена/параллелизм:** `cancel(jobId: String)` хранит `Map<String, Job/Handle>` внутри executor'а; отменяет только своё задание (для торрента — pause/remove **своего** `TorrentHandle` для этого `jobId`, для HTTP — cancel **своего** `Call`/корутины); не трогает другие задания и не сбрасывает общий `TorrentSession`; чужой/неизвестный `jobId` — no-op. Допускается внутренняя сериализация (например, `Semaphore(1)`/очередь), но сигнатура остаётся `cancel(jobId: String)`. Рабочий `SpotikDownloadWorker` на `onStopped`/отмене вызывает `cancel(myJobId)` в `NonCancellable` и не задевает другие воркеры (unique work на трек/очередь, лимит параллелизма).
- **Single-writer:** `SpotikDownloadWorker` берёт `SpotikLibraryMutex` только на MediaStore-запись/обновление `local_tracks`/`song_map`/outbox/`wanted` и M3U; сетевой стейджинг — вне мьютекса.

### 8.3. Пошаговый план и пересчёт оценок

**Фаза 0 — spike (1–2 дня, ветка форка, без мержа):**
0. **Предпосылки сборки (см. `docs/pixelplayer-integration.md` §5.1/§7.2):** JDK 21 (`~/.jdks/temurin-21.0.13+2`); Android SDK `~/Android/Sdk` — сейчас есть `build-tools;37.0.0`, `platforms;android-36.1`, `platforms;android-37.0`, `emulator`, `platform-tools`, `system-images;android-34;google_apis;x86_64`; **не хватает** `platforms;android-37.1` (compileSdk 37.1) и `ndk;27.2.12479018` (стоит только `ndk/28.2.13676358`) — установить после согласия (`sdkmanager "platforms;android-37.1" "ndk;27.2.12479018"`); **AVD API 37** (`system-images;android-37;...`) для проверки `ACCESS_LOCAL_NETWORK`/16 KB — проверить наличие/установить, иначе зафиксировать и проверить unit-тестом/API 34 + устройство.
1. `settings.gradle.kts`: расширить JitPack-фильтр **точными группами с учётом регистра**: `includeGroup("com.github.TeamNewPipe")` (NewPipeExtractor и транзитивный `nanojson`; README показывает lowercase `com.github.teamnewpipe` — добавить `includeGroup("com.github.teamnewpipe")`/regex `includeGroupByRegex("com\\.github\\.(TeamNewPipe|teamnewpipe)")`, проверить резолв); для InnerTubeX — **проверить резолвом**, какая группа реально используется: `com.github.MetrolistGroup` (owner) vs подгруппы из README `com.github.MetrolistGroup.innertubex` и `com.github.MetrolistGroup.quackjs` (JitPack для multi-module выдаёт артефакты под `com.github.<Owner>.<Repo>`); включить `includeGroup("com.github.MetrolistGroup")` + нужные подгруппы (или regex `com\\.github\\.MetrolistGroup(\\..*)?`) и проверить, что JitPack не тянет лишнего.
2. `app/build.gradle.kts`/`gradle/libs.versions.toml`: `NewPipeExtractor:v0.27.2` (JitPack), `coreLibraryDesugaring` (`desugar_jdk_libs_nio`), R8-правила Rhino; `libtorrent4j` + `libtorrent4j-android-arm64` (+ `android-x86_64` для AVD, `android-arm` по необходимости; ABI splits); **явно добавить `androidx.media3:media3-muxer:1.10.1`** (в `libs.versions.toml` как `androidx-media3-muxer` с версией `media3Session`/1.10.1 — в BOM Compose этой зависимости нет); проверить сборку, `@OptIn(UnstableApi::class)` для `OggMuxer`, `THIRD_PARTY_NOTICES`/`DEPENDENCY_LICENSES`, `zipalign -c -P 16 -v 4`, `useLegacyPackaging=false`, `assembleRelease` с `keystore.properties`.
3. На устройстве (Pixel/AVD API 34/37, x86_64 и arm64): скачать 10 YouTube-треков (5 Opus remux/5 AAC), 1 торрент (magnet, выбрать файл, `Priority.IGNORE` остальным, пауза+remove после готовности, без сидирования, проверка infohash/места); записать в `Music/Ponify` через MediaStore (`IS_PENDING`, `RELATIVE_PATH` с `/`), убедиться, что PixelPlayer видит/играет; замерить APK/время.
4. Проверить ELF 16 KB (`readelf`/установка на 16 KB-образ, если доступен), `.so` x86_64, `adb logcat` без фаталов; проверить, что `.opus`/`.m4a` индексируются MediaStore.

**Фаза 1 — контракты, рецепты и очередь (1–2 дня):**
- `data/spotik/download/`: `RecipeDto` (snake_case, normalize, canonical), `PinnedRecipe` (runtime-only), `SpotikSourceResolver`, `SpotikDownloadExecutor` (jobId/cancel), `DownloadResult`, `DownloadOutcome`, `SpotikDownloadRepository`, Room (`wanted`/`spotik_downloads`: status из словаря §8.2, attempts, retry_at, cycles, error_code, recipe_index, local_uri, sha256, format, result_quality, lossy, size_bytes, created_at), DAO, Hilt `SpotikModule`.
- Валидация `relPath` по `protocol.md` (≤1024 байт, NFC, control/DEL/NUL, сегменты ≤255 байт, без `.`/`..`/пустых), санитизация генерации имён (`SpotikPaths`), allowlist схем/заголовков/полей рецепта, mirror `checkNoSecretKeys`, лимиты размеров (рецепт ≤65536 байт; `alt_sources` ≤64 записей и **суммарно ≤65536 байт сериализованного JSON**).

**Фаза 2 — HTTP, верификация, импорт (1–2 дня):**
- `HttpDownloadExecutor` (`type="http"`, jobId): строгий Ponify-OkHttp (HTTPS-only; собственный `X509TrustManager` только с системными CA + `ConnectionSpec.MODERN_TLS`; без user-CA/cleartext; `http://` вне debug → `NeedsManual`; запрет приватных IP/редиректов, sanitize URL в ошибках/логах), `PartialDownload`/`Range`/`If-Range`/`416`, sha256 по политике §8.2, `Content-Length`/`Content-Type`.
- `SpotikAudioVerifier`: TagLib (ISRC, duration, properties) + `MediaMetadataRetriever` + полный декод через Media3/`FfmpegAudioRenderer` (или MediaCodec), сверка `duration_ms ± 3000`, sha256/`size_bytes` по §8.2 (строгий pin для lossless-контракта/pinned, а также при `track.format == ""` + непустых `track.sha256`/`size_bytes`; lossy-замена получает новые sha256/`size_bytes`), формат (lossless `format` обязан совпасть с фактическим форматом результата — иначе отказ `format_mismatch`, как `FormatMatches` в `fetcher/verify.go:115-117`), `lossy`.
- **Приёмка lossy/lossless (до публикации):** `SpotikDownloadWorker`/`SpotikRepository` применяет политику §8.2 **до** `SpotikMediaStoreWriter`; при отказе — удалить staging, не вызывать writer (ноль вставок в MediaStore), перейти к следующему рецепту; если строка/файл уже опубликованы при повторе — удалить свою строку/файл MediaStore.
- `SpotikMediaStoreWriter`: вызывается только после успешной проверки и политики; валидация/`RELATIVE_PATH="Music/Ponify/.../"`, upsert по `(RELATIVE_PATH, DISPLAY_NAME)`, `IS_PENDING=1→0`, cleanup pending при старте, теги TagLib в staging до публикации, чужая строка → `storage_permission_required`/consent только по действию пользователя, volume-aware, MIME `.opus`/`.ogg`/`.m4a`; удаление staging; триггер `SpotikLocalScanner`/`SyncManager.incrementalSync`/`MediaStoreObserver`; M3U — `SpotikM3uWriter` через `DocumentTreeM3uFolder`/`FolderGrants` (не `CloudDownloadExports`).

**Фаза 3 — YouTube + remux (2–3 дня):**
- `YoutubeDownloadExecutor` (`type="youtube"`, jobId): `NewPipe.init(OkHttpDownloader)`; приоритет `video_id`/`url`; `url` с `ytsearch…` и `query` — поиск по кандидатам + сверка title/artist/duration ±3с, отказ от cover/remix/live/неоднозначности (`NeedsManual`/подтверждение); `http://` YouTube URL вне debug → `NeedsManual`; выбор itag 251 > 140; lossless-запреты §8.2 до загрузки (пропуск рецепта); скачивание OkHttp; для 251 — **remux WebM→Ogg/Opus через `androidx.media3:muxer:1.10.1` (`OggMuxer`)**: `MatroskaExtractor` (из `media3-extractor`/`media3-exoplayer`) читает WebM/Opus сэмплы, `OggMuxer.Builder(...).build()`, `addTrack(Format(sampleMimeType=audio/opus, initializationData=OpusHead из CodecPrivate/построенный, sampleRate, channelCount))`, `writeSampleData(0, buf, BufferInfo)`, `close()`; метаданные `OggMuxer` не пишет (`addMetadataEntry` → `UnsupportedOperationException`) — теги после remux через TagLib; проверить в spike, что `MatroskaExtractor` отдаёт OpusHead/`Format` (иначе fallback AAC 140); fallback при любой ошибке remux — AAC 140 `.m4a` (без remux); теги/ISRC, `lossy=true`, cooldown/backoff 429/403, sanitize логов, кэш `videoId` в манифесте через op update (без секретов).
- Если spike показал проблемы — `InnerTubeXDownloadExecutor` (`YouTubeStreams.resolve`, `sabrFirst=false`; `WebViewTokenProvider` + изоляция `Application` для `:potoken`).

**Фаза 4 — торренты (2–4 дня):**
- `TorrentSession` (singleton): `SessionManager` + `SessionParams` (DHT, listen, ограничение отдачи ненулевым лимитом; НЕ `setUploadMode`), папка `filesDir/spotik/torrents/` (fastresume), staging по `track_id`; проверка свободного места (`DownloadStorage`, резерв 300 МБ) до добавления/после метаданных.
- `TorrentDownloadExecutor` (`type="torrent"`, jobId): нормализация/проверка `infohash` (magnet/`url`/`infohash`/`files[]`), сверка `infoHash()` после метаданных; `Priority.IGNORE` лишним, ожидание `fileProgress()` нужных; `pause()` + `sessionManager.remove(handle)` (без delete-files; проверить overload) сразу по готовности; копирование целевых файлов в staging, очистка дерева вручную; `cancel(jobId)` — только свой handle; отдача ограничивается, UI-предупреждение.
- `SpotikDownloadWorker` (MVP, foreground `dataSync`, `NetworkType.UNMETERED` для торрентов, `PARTIAL_WAKE_LOCK`, уведомление с прогрессом/«Стоп», `IllegalStateException` при отказе foreground, `onTimeout` → fastresume+stop, `Result.retry`/ручная кнопка) — см. §3.5; прод-опция `SpotikDownloadService`.
- Проверка: `dumpsys activity services`/`dumpsys jobscheduler`, kill процесса → fastresume, лимит 6 ч, 16 KB, x86_64 AVD.

**Фаза 5 — Soulseek и UI (1–2 дня):**
- `SoulseekDownloadExecutor` (`type="soulseek"`) → `NeedsManual` (query/peer/remote_path) без сети; `needs_manual` только после исчерпания рецептов; экран очереди/статуса: статусы из словаря, прогресс, ошибки/причины, «Повторить», «Открыть Seeker» (пакет `com.companyname.andriodapp1` — проверить; иначе копирование запроса/поделиться), «Докачать всё».

**Фаза 6 — связка с `SpotikSyncWorker` (1–2 дня):**
- После применения входящих ops и локального скана: `wanted` = активные треки без локального файла → `SpotikSourceResolver` строит рецепты (`source` → `alt_sources`) → `SpotikDownloadWorker.enqueue(...)` (unique work, как в `docs/pixelplayer-integration.md` §3.5–3.6).
- После `done`: по политике §8.2 — если разрешено, op `update {path, sha256, format, size_bytes, source}` (канонический рецепт, без секретов; **без `lossy`**) в outbox + пнуть синк; если lossy-результат запрещён (lossless-ожидание) — **не писать update**, `needs_manual`/локальная пометка `lossy_refused_lossless`; обновить `local_tracks`/`song_map`/`wanted`, `SpotikM3uWriter`, уведомить `SyncManager`/`MediaStoreObserver`.
- Синхронизация — HTTPS+Bearer (`https://player.r4r1ty.fun`; Tailscale/локальный URL — опционально, тогда существующий `LocalNetworkAccess`); загрузка из интернета — отдельно.

**Фаза 7 — тесты и hardening (2–3 дня):**
- Unit/интеграционные (полный список — §8.5): lossy/lossless, контракт рецептов/статусы, секреты/sanitize, параллельные задания/cancel, MediaStore/пути, проверка аудио, HTTP, remux; release R8/desugaring/zipalign/x86_64; отсутствие токенов в логах/БД/бэкапах.

**Пересчёт оценок (сверка с `docs/pixelplayer-integration.md`):**
- Сумма фаз 1–7 здесь: `1–2 + 1–2 + 2–3 + 2–4 + 1–2 + 1–2 + 2–3 = 10–18` дней; с фазой 0 — **11–20 дней**. Это полный объём T10-внедрения, он перекрывается с P0–P7/P9 из `pixelplayer-integration.md`, поэтому **не прибавляется** к общему плану целиком.
- В `pixelplayer-integration.md` `P8. Исполнители T10` оценён в **3–5 дней** (планируемый итог — **17–25 дней** с учётом P8 3–5; T9-fix2 синхронизирует цифры и сниппет §3.6). P8 покрывает только `YoutubeDownloadExecutor`/`TorrentDownloadExecutor` и зависимости, без remux WebM→Ogg/Opus, политики lossy/lossless, `expectedSha256`, санитизации/TrustManager и проверок libtorrent (infohash, место, remove, 16 KB/x86_64). Реалистичная оценка **P8 = 5–7 дней** (фазы 3+4 здесь = 4–7 дней).
- **Итог с P8 5–7:** `17–25` (P8 3–5 внутри) заменить P8 на 5–7 → **19–27 рабочих дней** (+2 дня к плану). Если оставить P8 3–5 — риск недооценки 2–3 дня зафиксировать в ADR. (Старый вариант «18–26 → 20–28» относился к прежней базе до T9-fix2.)

### 8.4. Риски поставки и сборки (обязательно до релиза)

- **Отключить встроенный апдейтер PixelPlayer полностью** (иначе форк может предложить/поставить APK апстрима `com.pixel.player` с GitHub/F-Droid):
  - `data/update/AppReleaseSource.kt` (`PUBLISHED_PACKAGE = "com.pixel.player"`, `FDROID_REPO`, `parseFdroidPackage`, `fdroidPageUrl`), `AppUpdateManager.kt`, `UpdateCheckWorker.kt`/`UpdateCheckScheduler`, `UpdateDownloadService.kt`, `UpdateInstallReceiver.kt`, `UpdateNotifications.kt`;
  - `PixelPlayerApplication.kt` — не вызывать `updateCheckScheduler.get().start()` в `startDeferredCoordinators()`;
  - `MainActivity.kt` — `ACTION_OPEN_UPDATES` (не открывать `Screen.Updates`), ссылки из `SettingsCategoryScreen.kt`; `MainActivityIntentContract.kt`;
  - `SettingsMainList.kt` (`Destination.UPDATES`), `SettingsRegistry.kt`, `AppNavigation.kt` (`Screen.Updates`), строки/тесты (`SettingsMainListTest`, `AppReleaseSourceTest`, `LaunchIntentsTest`); `shortcuts.xml` при наличии;
  - `AndroidManifest.xml`: убрать `REQUEST_INSTALL_PACKAGES`, `UpdateInstallReceiver`, `UpdateDownloadService`; скрыть/удалить UI «Обновления»/`Screen.Updates`/`ACTION_OPEN_UPDATES` (или вести в About); убрать F-Droid-ветку.
- **Подпись release:** `keystore.properties` в корне (`storeFile` по умолчанию `vz-pixelplay.jks`, `storePassword`, `keyAlias`, `keyPassword`) — не коммитить; либо `-Ppixelplayer.disableReleaseSigning=true` для локальной проверки. Использовать собственный long-lived ключ; `applicationId = fun.r4r1ty.ponify` (namespace `com.pixel.player`) ставится рядом с апстримом; установка — через «неизвестные источники»/ADB; автообновление отключено → обновления APK вручную/через свой канал.
- **Play Store:** нельзя из-за YouTube-ToS/скачивания и торрентов; только sideload/личная сборка/F-Droid-подобный канал с исходниками (GPL) и предупреждениями.
- **`allowBackup="true"`:** в `res/xml/backup_rules.xml` и `res/xml/data_extraction_rules.xml` (**и cloud-backup, и device-transfer**) исключить: `sharedpref` `spotik_credentials.xml` (и plain-fallback `spotik_credentials_plain.xml`, если появится; ключ `openCredentialPreferences(context, "spotik_credentials")`), `database` `spotik_database.db` (+ `-wal`/`-shm`, или весь `spotik_database*`), `file` `spotik/` (`files/spotik/` — staging, torrents, trash), при необходимости `sharedpref` `spotik_prefs`/`datastore/spotik_prefs.preferences_pb`. Токен — только в `CredentialPreferences` (и не сохранять при `isFallback=true`); в `SpotikDatabase`/логах/бэкапах токенов и подписанных URL нет.
- **InnerTubeX `:potoken`:** библиотека сама объявляет компонент с `android:process=":potoken"`; в этом процессе создаётся `Application` — изолировать Hilt/`startDeferredCoordinators`/WorkManager/плеер/синк для процесса `:potoken`; не запускать там `SpotikSyncWorker`/`TorrentSession`. Для основного пути (NewPipeExtractor) этот процесс не нужен.
- **Сеть:** upstream `usesCleartextTraffic=true` + user-CA оставить для старых функций, но **все** запросы загрузчика/Ponify-рецептов идут через строгий клиент (§5.3); при желании — `domain-config` для `player.r4r1ty.fun` без cleartext/user-CA.

### 8.5. Тесты (по T10R §4 + интеграция)

**Unit / MockWebServer / JVM:**
- **Lossy/lossless + expectedSha256:** lossless `format` (`flac`) + `youtube`-рецепт → пропуск без сети, переход к `alt_sources`; `source.quality="flac_16_44100"` + `format=""` + lossy-fallback → `needs_manual`, staging не импортируется, `update` не пишется; `youtube` с `quality=flac`/`opus_128`; `Done.lossy/quality`; отсутствие `lossy` и верхнеуровневого `quality` в любых ops (`JSON` Track/op не содержит `quality`/`lossy` на верхнем уровне, только `source.quality`/`alt_sources[].quality`); `expectedSha256`/`size_bytes`: lossless `format` + несовпадающий `resultFormat` (например `flac`→`wav`/lossy) → отказ `format_mismatch` до sha/публикации; lossless `format` + совпавший формат + `sha256`/`size_bytes` → строгая сверка (mismatch → staging удалён, одна перекачка, `failed/needs_manual sha_mismatch/size_mismatch`); `format=""` + непустой `track.sha256`/`size_bytes` → строгая сверка (как `fetcher/verify.go:121`, даже без lossless `source.quality`); `format="opus"` + старый `sha256`/`size_bytes` + другой lossy-рецепт → сверка **не** применяется (осознанное отличие от fetcher), перекачка успешна, в `update` новые `sha256`/`size_bytes`/`format`/`source`; runtime `PinnedRecipe.pinnedSha256/pinnedSizeBytes` → строгая сверка; `format=""` без sha/size → новые считаются и пишутся; lossless-результат поверх lossy-контракта → upgrade с новым `format`/`sha256`/`size_bytes`, **старый свой lossy-файл/строка MediaStore удаляются после публикации нового** (нет orphan/дубля); при запрете lossy — ноль outbox-ops; `youtube.url = ytsearch1:<q>`/`ytsearch5:<q>` → поиск по `query` с проверками, некорректный `ytsearch` → `NeedsManual`.
- **Отказ lossy до MediaStore:** при отказе политики §8.2 `SpotikMediaStoreWriter` не вызывается (проверка порядка вызовов/mock: ноль insert/update в MediaStore, staging удалён); при сценарии «уже опубликовано» — своя строка/файл MediaStore удаляются, `update` не пишется; в `Music/Ponify` не остаётся orphan lossy-файла.
- **Контракт рецептов/статусы:** JSON round-trip `RecipeDto` 1:1 с `fetcher.Recipe`/`docs/protocol.md` (snake_case: `video_id`, `remote_path`, `infohash`, `files[]`, `magnet`, `url`, `quality`, `peer`, `query`; **нет** `sha256`/`headers` в canonical); `DownloadResult.recipe` — canonical без секретов; `type` case-insensitive (`TORRENT`, ` YouTube `); `infohash` lowercase/trim и base32→hex; torrent `url`/`magnet`/`infohash`/`files[]`; youtube `url` (https YouTube/`ytsearch…`/`ytsearch1:`/`ytsearch5:`/некорректный `ytsearch` → `NeedsManual`), `video_id`/`query`; soulseek `query`/`peer`/`remote_path`; http; `manual`/неизвестный тип → `NeedsManual` без сети; неизвестные поля; mirror `checkNoSecretKeys`; **суммарный лимит `alt_sources` ≤65536 байт сериализованного JSON и ≤64 записей** (переполнение → `NeedsManual`/пропуск), рецепт ≤65536 байт, вложенность ≤8; `NeedsManual` (ManualError) продолжает перебор `alt_sources` без ретраев; обычная ошибка → `attempts++`/backoff до MaxAttempts, затем `RecipeIndex++`, при исчерпании — **`failed`** + `retry_at` (не `needs_manual`); `needs_manual` — только после исчерпания manual-рецептов; отмена не двигает `recipe_index`/`attempts`; статусы только из словаря `pending/searching/downloading/verifying/importing/done/needs_manual/failed`.
- **Секреты/sanitize:** URL с `?token=...`, userinfo (`https://user:pass@host/...`), fragment → в логах/ошибках/`source`/outbox только `scheme://host/path` (как `fetcher/internal/sanitize`); magnet с `&tr=http://user:pass@tracker` → canonical только `xt=urn:btih:`; заголовки: `Authorization`/`Cookie`/`X-API-Key`/`Token`/`Session`/`ARL` отклоняются/не логируются, allowlist (`User-Agent`, `Accept`) проходит; `PinnedRecipe.headers`/`pinnedSha256`/`pinnedSizeBytes` не попадают в `RecipeDto.canonical()`/outbox/Room/логи; ошибки `*url.Error`/OkHttp-исключений санитизируются; в дампе Room/outbox/логах/бэкапе нет токенов/секретов; `checkNoSecretKeys`-mirror на запись ops.
- **TrustManager/http-рецепты:** строгий клиент использует собственный `X509TrustManager` только с системными CA (user-CA не принимается, self-signed/user-CA сертификат → handshake fail), `ConnectionSpec.MODERN_TLS`, `HostnameVerifier`; `http://`-рецепт (http и torrent.url) в release → `NeedsManual("insecure_http_recipe")` **без сетевого запроса**; прочие схемы (`ftp://`, `file://`, `data:`) отклоняются; в debug — только `localhost`/`127.0.0.1`/`10.0.2.2`; magnet `tr=http://...` вырезается; `magnet:`/`ytsearch` не считаются http.
- **Параллелизм/cancel:** два параллельных `download(jobId=...)` на одном executor; `cancel(job1)` отменяет только job1 (job2 продолжается и завершается); `cancel(unknown)`/`cancel(чужой)` — no-op; отмена воркера отменяет только свой jobId; отмена не оставляет `.part`/торрент-хендл/`IS_PENDING`; при внутренней сериализации (`Semaphore(1)`/очередь) сигнатура остаётся `cancel(jobId)` и отменяет только своё задание (не чужие executor'ы).
- **HTTP:** `206` с `Range`/`If-Range`, `Content-Range`, `416` (готовый `.part` vs несовпадение), `200` при игноре Range, обрыв/resume, `Content-Type` не аудио, лимит размера; редирект на приватный IP (`10.0.0.1`, `127.0.0.1`, `169.254.169.254`, `[::1]`, `fc00::/7`, `fe80::/10`), https→http даунгрейд, cleartext http (кроме debug localhost) → отказ; strict sha256 на lossless → mismatch → staging удалён, одна перекачка, повторный mismatch → `failed/needs_manual (sha_mismatch)`; lossy-манифест с `format=opus` + старый sha256 → успешная перекачка с новым sha256; `PinnedRecipe` strict pin → mismatch-поведение как выше.
- **Проверка аудио:** валидный/битый/обрезанный FLAC/Opus/M4A, неверная длительность (>3 с), несовпадение формата, ISRC из FLAC/MP3/Opus, полный декод, `flac -t`/libFLAC (если добавлен), lossy-кодек при lossless-ожидании; remux WebM→Ogg/Opus: длительность/декод/теги после TagLib, fallback AAC 140.
- **Пути:** `SpotikPaths.sanitizePathSegment` (кириллица «Но уже», эмодзи/многобайтовые, >255 байт UTF-8 — обрезка по границе символа, `..`, `.`, `/`, `\`, NUL/control/DEL, пробелы/точки, пустое → `Unknown`); валидация `relPath` по `protocol.md`: 1024 байта, NFD отклоняется/нормализуется, control/DEL/NUL, пустые/`.`/`..` сегменты, сегмент >255 байт; `RELATIVE_PATH` начинается с `Music/Ponify/`, заканчивается `/`, без `..`; пустые/невалидные `album`/`album_artist` → `Unknown`.

**Instrumentation (API 34 и 37; AVD x86_64 и устройство arm64):**
- **MediaStore:** insert в `Music/Ponify/.../` с `IS_PENDING=1→0`, upsert по `(RELATIVE_PATH, DISPLAY_NAME)` (повторная загрузка не плодит дубль), своя строка обновляется, чужая → `storage_permission_required`/consent (отмена не меняет файл); очистка своих pending при старте; NFD/кириллица/эмодзи; MIME `.opus`/`.ogg`/`.m4a` индексируются и видны PixelPlayer (`SpotikLocalScanner`/`SpotikSongMap`); теги/ISRC читаются TagLib после публикации; `RELATIVE_PATH` с завершающим `/`; secondary volume (если доступен).
- **Фон:** WorkManager foreground dataSync/отказ foreground в фоне, ограничение Android 12+ `ForegroundServiceStartNotAllowedException` (кнопка из UI работает, фон не падает), `onTimeout` Android 15, `NetworkType.UNMETERED` для торрентов, `PARTIAL_WAKE_LOCK`, kill процесса → fastresume/`.part`, лимит 6 ч, `dumpsys jobscheduler`.
- **Релиз/сборка/предпосылки:** фаза 0 preconditions (`platforms;android-37.1`, `ndk;27.2.12479018`, JDK 21, AVD API 37 — есть/установлены), JitPack-группы (`com.github.TeamNewPipe`, `com.github.teamnewpipe`, `nanojson`, InnerTubeX `com.github.MetrolistGroup(.innertubex/.quackjs)` — резолв в `dependencies` без ошибок), `androidx.media3:media3-muxer:1.10.1` резолвится и вызывается (`OggMuxer`), `assembleRelease` (R8/minify) с desugaring (`NewPipeExtractor` при minSdk 30); `useLegacyPackaging=false`; `zipalign -c -P 16 -v 4 app-release.apk`; установка на 16 KB-устройство/образ; x86_64 AVD (libtorrent4j x86_64) и arm64; `.so` в APK; апдейтер отсутствует (нет `REQUEST_INSTALL_PACKAGES`, `UpdateInstallReceiver`, `UpdateDownloadService`, `UpdateCheckWorker` не планируется, `Destination.UPDATES`/`ACTION_OPEN_UPDATES` недоступны/ведут в About, нет F-Droid-ветки); установка рядом с апстримом (`fun.r4r1ty.ponify` vs `com.pixel.player`), подпись своим ключом; в `backup_rules`/`data_extraction_rules` есть исключения `spotik_credentials`, `spotik_database`, `files/spotik/`; в `adb logcat`/БД/бэкапе нет токенов/секретных URL.
- **E2E:** «ноут добавил трек (lossless) → телефон синкнул → докачал разрешённым рецептом → PixelPlayer видит/играет»; lossless-трек с только lossy-рецептами → `needs_manual`, манифест не перезаписан; Soulseek → `needs_manual` + Seeker intent.

---

## 9. Риски и меры

| Риск | Проявление | Мера |
|---|---|---|
| YouTube меняет защиту (PO-token/SABR/visionOS) | 403/429, «Sign in to confirm you're not a bot», потоки без URL | Абстракция `SpotikDownloadExecutor`; primary NewPipeExtractor → fallback InnerTubeX; cooldown/последовательные запросы; `needs_manual`; не хранить cookies в манифесте; следить за апстримом |
| YouTube: качество/контейнер/подмена | Opus в WebM не индексируется/не тегается; `query` подбирает кавер/ремикс | Приоритет `video_id`/`url`; сверка title/artist/длительности, отказ от неоднозначности; `OggMuxer` remux или AAC 140 `.m4a`; тест в spike; локальная пометка lossy |
| Lossy перезаписывает lossless | YouTube/Opus `update` затрёт FLAC-ожидание | Политика §8.2 (как `ponify-fetcher`): запрет до загрузки и после проверки; `Done.lossy/quality`; `needs_manual`/локальная пометка; `lossy` не в манифест; тесты |
| Секреты в рецептах/URL/логах | Подписанный URL с `?token=`, userinfo, заголовки в outbox/логах | Canonical whitelist полей; sanitize URL/magnet; allowlist заголовков; mirror `checkNoSecretKeys`; HTTPS-only/строгий клиент; исключения бэкапа; тесты |
| Торренты: вес APK / ABI | +16 МБ на arm64; AVD x86_64 без `.so` | ABI splits; `android-x86_64` для AVD; `useLegacyPackaging=false`; `zipalign -P 16`; замер в spike |
| Торренты: сидирование/ответственность | Отдача во время загрузки; нельзя полностью запретить | Немедленный `pause()`+`remove(handle)` после готовности; низкий ненулевой upload-limit; предупреждение в UI; только рецепты из манифеста |
| libtorrent4j: API/поведение | `setUploadMode` — upload-only, не запрет; `remove` с delete-files удалит staging; `fileProgress` overload; infohash | Проверить в spike; `remove(handle)` без удаления файлов; сверять `infoHash()`; проверка места в `DownloadStorage` (резерв 300 МБ) до старта |
| Android 12+ FGS из фона | `ForegroundServiceStartNotAllowedException`; WorkManager foreground отказ | Запуск только из UI/по кнопке; ловить отказ foreground; сохранять `.part`/fastresume; ручная кнопка всегда; прод — сервис из UI |
| Android 15+ FGS timeout (6 ч/24 ч) | `Service.onTimeout`, обрыв длинной загрузки | Обработать `onTimeout`, сохранить fastresume/`.part`, перезапуск по кнопке; лимит общий для всех dataSync-FGS |
| Doze/энергосбережение | Загрузка не стартует/останавливается | FGS для длинных задач, WorkManager для триггеров, `REQUEST_IGNORE_BATTERY_OPTIMIZATIONS` только по желанию, `NetworkType.UNMETERED` для торрентов |
| MediaStore: чужие файлы/переустановка/pending | Нельзя перезаписать без consent; `IS_PENDING` завис | upsert своих строк; consent только по действию пользователя; cleanup pending при старте; `IS_PENDING=0` после записи; учитывать возможное 7-дневное автоудаление pending |
| Потеря данных при импорте | Обрезанный файл в библиотеке | `IS_PENDING`, staging → verify → TagLib-теги → publish, sha256, полный декод |
| Soulseek | Нет библиотеки | `needs_manual` + Seeker; фаза 2 soulseek-rs (MIT) |
| Лицензии/поставка | AGPL-обязательства; апдейтер апстрима; Play Store | Не брать slskd/slskr (политика); отключить апдейтер целиком; свой ключ/`keystore.properties`; sideload |
| Безопасность | Малваре в раздачах, path traversal, приватные IP, подмена URL, утечка токена | Валидация путей/размеров/MIME/content-type, staging только в приватной папке, не запускать файлы, проверка длительности/декода, строгий TLS-клиент, секреты не логировать, бэкап-исключения |
| JitPack/R8/16 KB | Новые зависимости ломают сборку/минификацию/загрузку | Точные `includeGroup` (регистр), R8 keep-правила Rhino/libtorrent4j, `desugar_jdk_libs_nio`, `zipalign -c -P 16`, установка на 16 KB-образ |

---

## 10. Что проверено и что — нет

**Проверено (2026-12-29):**
- Версии/лицензии/активность репозиториев через GitHub API/raw: NewPipeExtractor v0.27.2, NewPipe v0.29.3, InnerTubeX v0.14.0, Metrolist v14.2.1, SimpMusic v2.9.0 (зависимости), libtorrent4j 2.1.0-39, LibreTorrent (2.1.0-38), librqbit 9.1.0, libtorrent v2.1.3, rustypipe, youtubedl-android 0.18.1, soulseek-rs 22.0.0, Soulseek.jvm, slskd, Seeker v3.15.1, ffmpeg-kit (archived), ffmpeg-kit-next 9.0.2, TagLib, libFLAC, PixelPlayer `0343959`.
- Размеры артефактов Maven Central/JitPack/Google Maven (NewPipeExtractor jar 0.86 МБ, nanojson — JitPack-зависимость, InnerTubeX AAR 2.08 МБ, libtorrent4j основной jar 0.83 МБ / arm64 jar 6.2 МБ / `.so` 15.88 МБ / x86_64 jar 6.03 МБ, media3-ffmpeg-decoder AAR 2.91 МБ, taglib AAR 1.82 МБ, youtubedl-android AAR 59/139/20 МБ, `media3-muxer` 1.10.1 AAR 0.10 МБ и классы `OggMuxer`/`OggWriter`: только `audio/opus`, `addMetadataEntry` → `UnsupportedOperationException`).
- ELF-выравнивание `libtorrent4j.so` (arm64), `libffmpegJNI.so`, `libtaglib.so` — `0x4000` (16 КБ).
- Исходники/README: NewPipeExtractor (visionOS, no-op PoTokenProvider, Rhino/desugaring, `nanojson` из `com.github.TeamNewPipe`), InnerTubeX (SABR, WebViewTokenProvider, QuackJS), Metrolist (PO-token/VISIONOS), `fetcher` (`model.go` Recipe/статусы — 8 статусов, `engine.go` lossless-политика/перебор `alt_sources`/`ManualError` vs `failed`, `youtube.go` `RecipePromisesLossless` и `ytsearch…` в `url`, `sanitize.go`, `http.go`, `torrent.go`, `slskd.go`, `README.md`), `server/types.go` (`ValidPath`, `checkNoSecretKeys`, поля рецепта/JSON: `alt_sources` ≤64 записей и суммарно ≤65536 байт (`types.go:402-404`), у `Track` нет верхнеуровневого `quality`, у `Recipe` нет `sha256`), PixelPlayer (`CloudTrackDownloadWorker`, `PartialDownload`, `CloudDownloadExports`, `MediaStorePermissionHelper`, манифест, `AudioContainer`, `AppReleaseSource`, `UpdateDownloadService`, `backup_rules`/`data_extraction_rules`, `network_security_config`, `settings.gradle.kts`).
- Документация Android: dataSync 6 ч/24 ч и BOOT_COMPLETED (Android 15), MediaStore IS_PENDING/RELATIVE_PATH/createWriteRequest, ACCESS_LOCAL_NETWORK (Android 17), Security/MediaStore в `behavior-changes-16` (уникальный `MediaStore#getVersion()` для targetSdk 36 — ссылка `developer.android.com/about/versions/16/behavior-changes-16`).
- yt-dlp: `requires-python >= 3.11`; README (JS runtime/EJS/PO-token).

**Не проверено / вынесено в spike (не считать фактами до проверки):**
- Реальная сборка PixelPlayer с NewPipeExtractor (desugaring + R8 + AGP 9.5, JitPack-группы `TeamNewPipe`/`nanojson`, регистр; **резолв группы InnerTubeX** — `com.github.MetrolistGroup` vs `com.github.MetrolistGroup.innertubex`/`quackjs`) и с libtorrent4j; **явное подключение `androidx.media3:muxer:1.10.1`** (не входит в Compose BOM; версия/резолв в `libs.versions.toml`); рост APK/RAM; `assembleRelease`, `zipalign -P 16`, установка на 16 KB-образ; x86_64 AVD.
- **Предпосылки фазы 0:** наличие/установка `platforms;android-37.1`, `ndk;27.2.12479018`, JDK 21, AVD API 37 (`system-images;android-37;...` — сейчас есть только API 34 x86_64; `sdkmanager --list` и доступность проверить).
- Живое скачивание с YouTube на устройстве/эмуляторе на 2026-12-29: доля успешных треков через NewPipeExtractor (visionOS), 429/bot-check, нужен ли InnerTubeX уже сейчас; поведение поиска по `query`/`ytsearch…` (каверы/ремиксы), парсинг `ytsearch<digits>:`.
- **Строгий TLS-клиент:** поведение кастомного `X509TrustManager` (только системные CA, без user-CA) на API 30–37, отказ self-signed/user-CA, совместимость с `CloudStreamSecurity`; `http://`-рецепты и `torrent.url` → `NeedsManual` вне debug (проверить, что `OkHttp` не делает запрос).
- **Лимит `alt_sources` ≤65536 байт суммарно:** проверить сериализацию/подсчёт на Android (как `json.Marshal` сервера — компактный UTF-8 JSON) и поведение при 64 записях/переполнении.
- Remux WebM→Ogg/Opus через `media3-muxer` `OggMuxer` + `MatroskaExtractor` (`Format`/OpusHead, `BufferInfo`, длительность/декод/теги после TagLib); MIME/индексация `.opus`/`.ogg`/`.m4a` в MediaStore и PixelPlayer.
- libtorrent4j: создаются ли 0-байтные файлы для `IGNORE`, семантика `fileProgress()`/overloads, `remove(handle)` без удаления staging, ограничение отдачи (upload rate limit, единицы/минимум), fastresume после kill, `infoHash()`/magnet, Android 16/17; остальные ABI 16 KB.
- MediaStore: поведение `ALBUM_ARTIST`/`ISRC`-колонок на API 30–37 (мы пишем теги TagLib — проверить, что после публикации `SpotikLocalScanner` видит ISRC), автоудаление `IS_PENDING` через 7 дней, поведение upsert/consent после переустановки, secondary volume, batch limit `createWriteRequest` (в PixelPlayer-комментарии заявлено «Android 16 >2000», константа 1000 — **не проверено**, проверить на API 36/37).
- Полный декод через Media3/`FfmpegAudioRenderer`: какие ошибки реально ловит; необходимость libFLAC JNI для MD5.
- Сборка/размер `ffmpeg-kit-next` (Nix) и форк `io.github.maxrave-dev:ffmpeg-kit-audio:6.0.1` (координаты не подтверждены).
- Android-сборка `librqbit`/`soulseek-rs` через JNI и их размеры.
- Точные изменения фоновых квот Android 16 (в behavior-changes-16 не нашлись; проверить на устройстве/API 36–37), поведение WorkManager foreground в фоне на API 34/37.
- Deep-link/интеграция с Seeker (пакет `com.companyname.andriodapp1` взят из Play-ссылки README — проверить манифест/`pm`), наличие внешних intent'ов.
- Версии внешних библиотек — зафиксированы по источникам на 2026-12-29, **пин**овать и перепроверить при сборке (GitHub API частично исчерпан).

---

## 11. Источники (accessed 2026-12-29)

- `https://github.com/TeamNewPipe/NewPipeExtractor` (v0.27.2; LICENSE; README; `YoutubeStreamExtractor.java`, `YoutubeStreamHelper.java`, `PoTokenProvider.java`, `ItagItem.java`, `extractor/build.gradle.kts`, `gradle/libs.versions.toml`)
- `https://github.com/TeamNewPipe/NewPipe` (v0.29.3)
- `https://github.com/MetrolistGroup/innertubex` (v0.14.0, README) и `https://github.com/MetrolistGroup/Metrolist` (`docs/innertube.md`, `DefaultStreamResolver.kt`, `gradle/libs.versions.toml`)
- `https://github.com/maxrave-dev/SimpMusic` (`gradle/libs.versions.toml`, `settings.gradle.kts`)
- `https://github.com/rukamori/ArchiveTune` (`gradle/libs.versions.toml`)
- `https://github.com/yausername/youtubedl-android` (README, 0.18.1) и Maven Central `io.github.junkfood02.youtubedl-android`
- `https://github.com/yt-dlp/yt-dlp` (`pyproject.toml`, README)
- `https://github.com/TeamPiped/rustypipe`
- `https://github.com/aldenml/libtorrent4j` (README, LICENSE.md, 2.1.0-39) и Maven Central `org.libtorrent4j`
- `https://github.com/proninyaroslav/libretorrent` (`gradle/libs.versions.toml`, `app/build.gradle`)
- `https://github.com/ikatson/rqbit` (README, LICENSE, crates.io `librqbit`)
- `https://github.com/arvidn/libtorrent`, `https://github.com/aria2/aria2`, `https://github.com/arthenica/ffmpeg-kit`, `https://github.com/arthenica/ffmpeg-kit-next`
- `https://github.com/michel/soulseek-rs`, `https://github.com/ahianf/Soulseek.jvm`, `https://github.com/slskd/slskd`, `https://github.com/jackBonadies/SeekerAndroid`
- `https://github.com/PixelPlayerHQ/PixelPlayer` (коммит `0343959`: `app/build.gradle.kts`, `AndroidManifest.xml`, `settings.gradle.kts`, `THIRD_PARTY_NOTICES.md`, `data/worker/CloudTrackDownloadWorker.kt`, `data/offline/PartialDownload.kt`, `data/offline/CloudDownloadExports.kt`, `data/media/AudioContainer.kt`, `utils/MediaStorePermissionHelper.kt`, `data/update/*`, `res/xml/backup_rules.xml`, `res/xml/data_extraction_rules.xml`, `res/xml/network_security_config.xml`)
- `https://github.com/kyant0/taglib`, `https://github.com/jellyfin/jellyfin-androidx-media` (POM `org.jellyfin.media3:media3-ffmpeg-decoder:1.9.0+1`), `https://github.com/xiph/flac`, `https://dl.google.com/dl/android/maven2/androidx/media3/media3-muxer/1.10.1/` (AAR/POM), `https://github.com/androidx/media` (`OggMuxer.java`, `OggWriter.java`)
- Ponify: `fetcher/internal/model/model.go`, `fetcher/internal/engine/engine.go`, `fetcher/internal/engine/engine_test.go`, `fetcher/internal/executors/{http,youtube,torrent,slskd}.go`, `fetcher/internal/sanitize/sanitize.go`, `fetcher/internal/verify/verify.go`, `fetcher/README.md`, `server/internal/protocol/types.go`, `docs/protocol.md`, `docs/pixelplayer-integration.md`, `docs/ADR-0003-pixelplayer.md`
- Android docs: `developer.android.com/about/versions/15/behavior-changes-15`, `/16/behavior-changes-16`, `/17/behavior-changes-17`, `/about/versions/14/changes/fgs-types-required`, `/training/data-storage/shared/media`, `MediaStore.MediaColumns#IS_PENDING`
