# 06. Единый клиент **Ponify** (Linux Desktop + Android)

> **Обновление 2026-12-30:**
> Репозиторий `r4r1ty-tech/ponify-linux` (локально `app-linux/`) стал **единым кроссплатформенным клиентом Ponify для Linux Desktop и Android**: общий адаптивный Compose Multiplatform Material 3 Expressive UI, единое KMP-ядро синка (`:spotik-core` — legacy internal имя), 6 тем + истинный `#000000` AMOLED + динамическая тема из обложки, фирменная иконка **Gem-Note**, `synced_lyrics`, авторизация Telegram/QR/Bearer, **Ponify Connect** (SSE + REST + self-hosted `ntfy`/UnifiedPush + скип/предложение скачать при отсутствии трека), опциональная offline-first статистика. На Linux работает внешний `ponify-fetcher`, на Android — встроенный загрузчик в APK. См. `docs/CLIENTS.md` и `ARCHITECTURE.md`.

> **Статус:** **T11 / T11-fix ACCEPT (T11R2)**: ADR-0004 и план интеграции приняты — основная база **Rustify**, запасная **Looper** (не требуется). **Практический spike T11R — ACCEPT (технический Go по ADR-0004):** desktop-сборка с **`-Prustify.loginHelper=false`** (без Spotify WebView; `webkit2gtk4.1-devel`/`gtk3-devel` опциональны), запуск на niri/XWayland, MPRIS, FLAC+Opus (pure-Rust `opus-pure 0.2.7`, 164 unsafe SIMD — нужен conformance/libopus-fallback до прода), `SpotikTheme` (внутреннее имя; M3E API CMP 1.13, light/dark/AMOLED, WCAG), `spotik-core` JVM (HLC, 8 векторов v1, живой контракт, 429/Retry-After, token-file 0600), CLI, RPM. Ограничения spike: Seek O(n), только Ogg Opus (не WebM), `duration_ms` None для Opus → crossfade/BPM. **Linux P0 (ребрендинг + отключение апстрим-интеграций) — ACCEPT:** приложение **Ponify**, app-id/desktop/MPRIS/keyring `fun.r4r1ty.ponify`, desktop `fun.r4r1ty.ponify.desktop`, MPRIS `org.mpris.MediaPlayer2.fun.r4r1ty.ponify`, RPM/package `ponify-linux`, бинарь `/opt/ponify-linux/bin/Ponify` и `/usr/bin/ponify-linux`, CLI `--ponify-sync`, systemd `ponify-sync.service/.timer`, env `PONIFY_UI_SCALE`/`PONIFY_TEST_*`; пути `~/.local/share/ponify` (`ponify/ponify.sqlite`), `~/.config/ponify` (token fallback 0600), `~/.local/state/ponify`, `~/.cache/ponify`; библиотека `~/Music/Ponify`; namespace `com.varuna.rustify.*`, классы `Spotik*`, модуль `spotik-core` — legacy internal (WM_CLASS остаточный риск); апстрим-обвязка отключена; `spotikMode`/`SpotikUiPolicy` скрывает чужие разделы (O12 default); NOTICE BSD-3 `opus-pure`, иконка 512, RPM пересобран. **Linux L2 (M3E-тема/шрифты/токены) — ACCEPT. Linux L3 (prod `spotik-core`: SQLite schema 2→3, outbox, сканер, trash/restore, M3U, CLI, systemd, live E2E `PASS=36/FAIL=0` на сервере 0.3.0, schema 3) — ACCEPT. HiDPI-фикс на niri — ACCEPT. UI 1:1 PixelPlayer (L4) — ACCEPT** (ревьюер; после фиксов: desktop-only PonifyShell, рабочая CommandPalette, оживлённые контролы, 9 локалей/195 ключей строк, полные скриншоты 1472×868; тесты 43 PASS: SpotikThemeTest 12, SpotikP0ContractTest 9, SpotikUiLogicTest 7, SpotikBridgeTest 7, LanguagesTest 2, StringsTest 7; дополнительно приняты фиксы rail 232 dp `f7bdd29f` и кнопок Now Playing Shuffle/Repeat `c245f09a`; живой E2E повторно PASS). **Artwork/lyrics (0.3.0) — ACCEPT:** `ponify-fetcher` `internal/tagwriter` (ffmetadata через ffmpeg: title/artist/album/album_artist/track/disc/date/label/ISRC (Vorbis ISRC; MP3 TSRC+TXXX:ISRC), lyrics (LYRICS/USLT), обложка (attached_pic; Opus METADATA_BLOCK_PICTURE), атомарно, настройки `tagging.*`, ошибки не валят импорт, state `manifest_sha256`/`manifest_size_bytes`, раздельная проверка SHA/size); `spotik-core`: `Track.artworkUrl`/`lyrics`, `AudioMetadata` читает `LYRICS`/`LABEL`/`TPUB`/`USLT`/`TXXX`, сканер, SQLite **schema v3** (миграция 2→3), `lyricsForPath`, `ponifyLyricsText`, UI «Текст»; UI показывает обложки из манифеста (fallback `artworkUrl`; фикс подбора по артисту; ACCEPT); RPM пересобран; сервер 0.3.0 и прод `https://player.r4r1ty.fun` задеплоены (O9/O5 resolved, `max_seq` 5754); карта источников: lossless 638/unresolved 60; E2E-тестеры 6/6 PASS. Gates до прода/MVP (не блокируют ACCEPT): HCT-палитра для не-`#6C4FF5` seed, Secret Service keyring (сейчас token-file 0600), 7 локалей (`de/en/es/fr/it/ja/pt/zh` — english fallback), 5 подэкранов настроек открывают legacy SettingsScreen (`PLAYBACK/SOUND/SOURCES/DOWNLOADS/ADVANCED`), adapter HCT/golden-тесты, subset шрифтов, формальный §13-чеклист Go; Opus conformance/libopus-fallback/WebM, `duration_ms`/crossfade/BPM, Seek O(n), fetcher bridge (O16); Flatpak/Deb, `tools/desktop/make-appimage.sh` апстримный. Учесть: первый синк — `GET /v1/snapshot?include_deleted=1` + tombstone-защита; `album_completion` (v2) и `artwork_url`/`lyrics` (0.3.0) — сервер ACCEPT и **задеплоен на `glebprod`** (`https://player.r4r1ty.fun`, O9/O22 resolved) с v1-fallback; `contexts` — LWW всего массива (read-modify-write).
> **Дата:** 2026-12-30 (после ребрендинга Ponify, L2/L3/HiDPI/UI 1:1 L4 ACCEPT, artwork/lyrics ACCEPT, E2E-тестеры 6/6 PASS; коммиты `app-linux`: `1bbdb4b4`, `f7bdd29f`, `c245f09a`)
> **Основано на:** `docs/ADR-0004-linux-player.md`, `docs/linux-player-integration.md`, `docs/protocol.md` (§10–§11), `docs/protocol-test-vectors.json`, `docs/protocol-test-vectors-v2.json`, `docs/API.md` §7.2/§7.3, `fetcher/README.md`, `server/README.md` (0.3.0), `artifacts/artwork-fetcher-20261230-173730/REPORT.md`, `artifacts/artwork-fetcher-fix-20261230-180555/REPORT.md`, `artifacts/linux-ui-artwork-20261230-183923/REPORT.md`, `artifacts/linux-l3-e2e-20261230-183607/report.md`.
### Решения P0/T11R (зафиксировано)

| Область | Решение |
|---|---|
| Имя и ID | Имя **Ponify**; app-id/desktop/MPRIS/keyring SERVICE **`fun.r4r1ty.ponify`**; desktop **`fun.r4r1ty.ponify.desktop`**; MPRIS **`org.mpris.MediaPlayer2.fun.r4r1ty.ponify`**; RPM/package **`ponify-linux`**; бинарь `/opt/ponify-linux/bin/Ponify` + `/usr/bin/ponify-linux`; CLI `--ponify-sync`; systemd `ponify-sync.service/.timer`; Kotlin namespace **`com.varuna.rustify.*`** и классы `Spotik*`/`spotik-core` — legacy internal (WM_CLASS — остаточный риск) |
| Пути | Данные **`~/.local/share/ponify`** (SQLite **`~/.local/share/ponify/ponify/ponify.sqlite`**, trash `~/.local/share/ponify/ponify/trash/`); конфиг и секреты **`~/.config/ponify`** (токен fallback `~/.config/ponify/token` **0600**); состояние **`~/.local/state/ponify`**; кэш **`~/.cache/ponify`**; библиотека `~/Music/Ponify`; `trash/` вне корня |
| Секреты/токен | GUI — Secret Service/keyring (SERVICE `fun.r4r1ty.ponify`, `username=<device_id>`), `SpotikSecrets` (внутреннее имя) унифицирован с `TokenStore`; headless CLI — `--token-file ~/.config/ponify/token` (0600); токен не в конфиге/логах/аргументах |
| Чужие разделы | `SpotikMode`/`SpotikUiPolicy` (внутренние имена) скрывает Spotify/YouTube/Drive/AI/радио/подкасты/Wear/веб (O12 default); `CommandPalette`/`Visualizer` сохранены; глубоко не удалять до MVP |
| Отключено в P0 | Апстрим-обновления, ProblemReport, voice `MODEL_URLS`, MCP (порт 39517), ServerLink, `rustify://`, sponsors; App Links/апстрим-хосты в Android-модуле почищены; Rust-тест voice `fetch_model` без сети |
| Лицензии/упаковка | NOTICE с BSD-3 `opus-pure`; иконка 512; RPM пересобран; GPL-3.0-only сохранён |

## Оглавление

1. [Зачем этот документ](#зачем-этот-документ)
2. [База: Rustify и факты аудита](#база-rustify-и-факты-аудита)
3. [Архитектура форка](#архитектура-форка)
4. [Что переиспользуем, что добавляем, что меняем](#что-переиспользуем-что-добавляем-что-меняем)
5. [Общие KMP-модули `spotik-core` и `spotik-design`](#общие-kmp-модули-spotik-core-и-spotik-design)
6. [Синхронизация по HTTPS API](#синхронизация-по-https-api)
7. [Хранилище `ponify.sqlite` и маппинг](#хранилище-ponifysqlite-и-маппинг)
8. [Локальная библиотека, «Любимые песни», «Альбомы», M3U](#локальная-библиотека-любимые-песни-альбомы-m3u)
9. [M3 Expressive-тема и единый стиль с PixelPlayer](#m3-expressive-тема-и-единый-стиль-с-pixelplayer)
10. [Аудио, Opus и докачка](#аудио-opus-и-докачка)
11. [Сборка, упаковка RPM/AppImage/Flatpak](#сборка-упаковка-rpmappimageflatpak)
12. [Логи, секреты, keyring/Secret Service](#логи-секреты-keyringsecret-service)
13. [Тесты и E2E](#тесты-и-e2e)
14. [Spike Rustify: чек-лист Go/No-Go (T11R)](#spike-rustify-чек-лист-gono-go-t11r)
15. [Запасной вариант: Looper и условия переключения](#запасной-вариант-looper-и-условия-переключения)
16. [Риски и меры](#риски-и-меры)

## Зачем этот документ

Android и Linux после ADR-0003 — **два разных приложения**, но с общим протоколом, тест-векторами и (по возможности) общими Kotlin Multiplatform-модулями. Здесь — всё для интеграции Ponify в Linux-форк Rustify: что уже есть, какие файлы менять, как получить M3E-тему как на Pixel, как синхронизироваться, как качать аудио и при каких условиях переключаемся на Looper.

## База: Rustify и факты аудита

| Параметр | Значение |
|---|---|
| Репозиторий / пин | `PabloSoage/Rustify`, тег **`v6.1.2-beta`** = **`36a61470729cdcc32a52291e5360389bb3e17b2b`** (2026-12-28), 69 ★, 9 форков, один основной мейнтейнер; статус **beta** |
| Лицензия | **GPL-3.0-only** (`core_engine/Cargo.toml`; корневой `LICENSE` — GPLv3) |
| Стек | Kotlin **2.5.0**, AGP 9.5.3, Gradle wrapper **9.8.2**, **Compose Multiplatform 1.13.0**, **Material3 1.13.0**, Ktor 3.6.3, OkHttp 5.5.1, kotlinx.serialization 1.13.0, **JDK 21**; Rust-ядро `core_engine` (edition 2021, reqwest 0.12.7 + rustls, tokio 1.40, serde, keyring 3, souvlaki 0.7/MPRIS, cpal/symphonia) |
| Объём/тесты | ~101 тыс. строк Kotlin (app/shared/sharedUi/desktopApp) + ~46 тыс. строк Rust; 147 Kotlin-тестовых файлов, тесты в 158 Rust-файлах |
| Desktop | **opt-in**: `-Prustify.desktop=true`, модуль `:desktopApp` (JVM, jpackage); `createDistributable` → app-image; `packageDistributionForCurrentOS` → `.deb`/`.rpm`; `.AppImage` через `tools/desktop/make-appimage.sh`; релиз-ассеты Linux x86_64/aarch64 (94–102 МБ) |
| Нативные зависимости Linux | **При `-Prustify.loginHelper=false`** (существующий флаг отключает `desktopApp/login`/Spotify WebView): `alsa-lib-devel dbus-devel rpm-build pkgconf-pkg-config clang cmake ninja-build` (+ `libopus`/ffmpeg при необходимости); **`webkit2gtk4.1-devel`/`gtk3-devel` опциональны** (только если `loginHelper=true`); без флага README требует `libasound2-dev libdbus-1-dev pkg-config libwebkit2gtk-4.1-dev libgtk-3-dev`, `rpm`. **Для desktop-сборки также нужны Android SDK `platforms;android-37.1` и `ANDROID_HOME`/`local.properties`** (`settings.gradle.kts` всегда включает `:app`/`:wear`, `:shared` требует compileSdk 37.1); в runtime-образе jpackage нет `bin/java`. Проверить в spike. |
| Локальная библиотека | `FileTreeMusicScanner` (`sharedUi/.../bridge/FileTreeMusicScanner.kt`), `LocalLibrary.kt`, `LocalFolders.kt`, `LocalTags.kt`; теги через Rust `lofty` (**включая ISRC**), обложки; кэш `local_music_cache.json`; dot-папки пропускаются (`walk`: `name.startsWith(".")`) |
| БД | **SQLite/Room нет** (SharedPreferences/JSON-кэши) → добавить `ponify.sqlite` (Room KMP/SQLDelight или Rust `rusqlite`) |
| M3U | **чтение и запись** (`shared/.../bridge/M3u.kt`, `M3uTest.kt`; абсолютные пути, `#EXTM3U`, `#EXTINF`), на desktop `file://` |
| Аудио desktop | Rust-движок **Symphonia + cpal**: FLAC, MP3, AAC/ALAC, Vorbis, WAV, Matroska/WebM; **Opus не декодируется** (`core_engine/src/engine/decode.rs`: «No Opus decoder exists in Symphonia… Adding Opus is a libopus binding») — обязательно закрыть до Go |
| MPRIS/система | Rust `media_controls.rs` (souvlaki, feature `media-controls`), keyring 3 (Secret Service, feature `secure-store`), трей, single instance, `rustify://` |
| Синк/загрузки | `DriveSync`/`RustifyBackup` (Google Drive, JSON, union+LWW) — **не наш op-log/HLC**, но образец UI-статусов; загрузки: Rust-источники + `DesktopCustomDownloads` (`ProcessBuilder` yt-dlp + ffmpeg), интерфейс `CustomDownloads` |
| Тема/M3 | `Theme.kt`: **жёстко тёмная** `darkColorScheme` (#121212/#282828/…), свои `SHAPES`; `Type.kt` — `FontFamily.Default`; `Look.kt` — `AccentColor` (пресеты/системный/цвет обложки/pure black). **Нет** light-темы, `dynamicLight/DarkColorScheme`, `MaterialExpressiveTheme`, `MotionScheme.expressive()`, Material Symbols, Roboto Flex; библиотека Material3 1.13 (M3E-API) присутствует, но не используется |
| Локализация | `values-ru` есть (4 файла `strings*.xml` в `sharedUi/src/commonMain/composeResources/values-ru`) |
| Шум | Много лишнего: Spotify, YouTube Music, радио, подкасты, AI/DJ, Jam, Wear OS, веб-сервер, Drive |

Окружение ноутбука (2026-12-29): JDK 21 есть в `~/.jdks/temurin-21.0.13+2` (для Rustify нужен `java-21-openjdk-devel` или Temurin 21; JBR 17 в PATH — переопределять `JAVA_HOME`); Rust 1.96.0 ✓; `rpmbuild` проверить; Wayland — niri + проверить `xwayland-satellite`; Flutter **не нужен** (важное отличие от Linthra/Looper); PixelPlayer и Rustify на одних версиях (Kotlin 2.5.0, AGP 9.5.3, Ktor 3.6.3, OkHttp 5.5.1, JDK 21) — это база для общих KMP-модулей.

## Архитектура форка

```
┌──────────────────────────── Linux (Fedora 45, niri/Wayland) ────────────────────────────┐
│  Ponify (форк Rustify: Compose Desktop + Rust core)      ponify-fetcher (Go)      │
│  ├─ UI: Compose Material3 Expressive (общие токены с Pixel)     ├─ qBittorrent Web API   │
│  ├─ локальная библиотека ~/Music/Ponify (сканер + lofty)       ├─ yt-dlp / slskd        │
│  ├─ spotik-core (KMP: API/HLC/редьюсер/outbox/SQLite)           └─ пишет файлы в библиотеку│
│  ├─ плеер: Rust core (Symphonia+cpal, + Opus) + MPRIS                                   │
│  └─ systemd --user: ponify-sync.timer, ponify-fetcher.timer (headless)                  │
└──────────────────────────────┬───────────────────────────────────────────────────────────┘
                               │ HTTPS + Bearer (player.r4r1ty.fun; Tailscale — опционально)
                               ▼
                    glebprod: ponify-syncd (Go + SQLite)
                               ▲
┌──────────────────────────────┴───────────────────────────────────────────────────────────┐
│  Android Pixel: Ponify (форк PixelPlayer, fun.r4r1ty.ponify)                      │
│  ├─ тот же KMP spotik-core (Android target) + WorkManager/foreground sync                 │
│  ├─ общие токены spotik-design (Compose)                                                  │
│  └─ встроенная докачка в APK (HTTP/YouTube/торренты; Soulseek manual)                     │
└───────────────────────────────────────────────────────────────────────────────────────────┘
```

Принцип: VDS хранит только манифест/op-log; аудио — локально; докачка — рецепты `source`/`alt_sources` через `ponify-fetcher`.

## Что переиспользуем, что добавляем, что меняем

### Переиспользуем без переписывания

| Область | Файлы/модули Rustify | Замечание |
|---|---|---|
| Локальный сканер | `sharedUi/.../bridge/FileTreeMusicScanner.kt`, `LocalLibrary.kt`, `LocalFolders.kt`, `LocalTags.kt`; Rust `core_engine/src/matcher/local.rs` | Обход реальных папок, теги `lofty` (ISRC уже читается), обложки, кэш `local_music_cache.json`; dot-папки пропускаются |
| M3U | `shared/.../bridge/M3u.kt` (+ `M3uTest.kt`) | `parse/resolve/write`, абсолютные пути; добавить генератор `spotik/m3u` рядом |
| Аудио | `core_engine/src/engine/*` (`decode.rs`, cpal), feature `desktop-audio` | FLAC/MP3/AAC/ALAC/Vorbis/WAV/WebM; **Opus добавить** |
| MPRIS/медиаклавиши | `core_engine/src/media_controls.rs` (souvlaki), `desktopApp/.../MediaKeys.kt`, `Shortcuts.kt` | Проверить `playerctl -l`/metadata на niri |
| Secret Service | `core_engine/src/secrets.rs` (`keyring`, feature `secure-store`) | Токен Ponify — отдельная запись, не в SQLite |
| HTTP/TLS | Rust `reqwest 0.12.7` (`rustls-tls`); Kotlin Ktor 3.6.3 | Для `spotik-core` — Ktor OkHttp; если синк уходит в Rust — reqwest |
| Внешние CLI | `sharedUi/src/desktopMain/.../audio/DesktopCustomDownloads.kt` (`ProcessBuilder yt-dlp`), `EngineDownloads.kt` | Образец для запуска `ponify-fetcher` |
| Синк-паттерны | `sharedUi/.../sync/DriveSync.kt`, `RustifyBackup.kt`, `ui/screens/DriveSyncSection.kt` | Только UI-статусы/ошибки; редьюсер — по `docs/protocol.md` |
| Оболочка desktop | `desktopApp/.../Main.kt`, `DesktopAppShell.kt`, `SingleInstance.kt`, трей, `AppDirs` (`~/.local/share/rustify`) | Сменить имя/ID форка; скрыть чужие разделы |
| Тесты | 147 Kotlin-тест-файлов, тесты в 158 Rust-файлах | `:sharedUi:desktopTest`, `:shared:desktopTest`, `cargo test` |

### Новые модули и файлы

```text
spotik-core/                                  # НОВЫЙ KMP-модуль (Android + jvm("desktop"))
  src/commonMain/kotlin/fun/r4r1ty/spotik/core/   # примечание: пакет fun.r4r1ty... — возможно, оставить com.pixel.player или иной; см. ниже
    models.kt                                 # Track, Op, Set, Alias, Snapshot (строго по protocol.md)
    hlc.kt                                    # HLC 24-символьный UTC-мс, next = max(now, last+1ms), skew ≤5m
    reducer.kt                                # редьюсер (per-field LWW (ts,device_id,op_id), aliases, alt_sources)
    api.kt                                    # Ktor client: /healthz (protocol/features), /v1/time, /v1/ops POST/GET, /v1/snapshot?include_deleted=1, Bearer, ошибки
    store.kt                                  # интерфейс + Room KMP/SQLDelight реализация (ponify.sqlite)
    sync.kt                                   # цикл синка (шаги 1–8), mutex/flock, retry/backoff
    scanner_diff.kt                           # diff local_tracks ↔ tracks; ops add/update/delete; trash-исключения
    m3u.kt                                    # liked_newest/liked_oldest/top_2026, абсолютные пути, tmp+rename
    fetcher.kt                                # запись wanted + запуск внешнего ponify-fetcher
  src/androidMain/...                         # Android-драйвер (context/db path/WorkManager-вызовы) для PixelPlayer
  src/desktopMain/...                         # JVM-драйвер (XDG paths, lock-файл, ProcessBuilder)
  src/commonTest/...                          # тест-векторы docs/protocol-test-vectors.json, HLC, reducer, M3U, path validation
  src/desktopMain/kotlin/.../SpotikSyncCli.kt # headless `main` для systemd
spotik-design/                                # НОВЫЙ KMP-модуль (Android + jvm("desktop")) либо design-tokens.json
  commonMain/.../SpotikTheme.kt               # ColorScheme/Shapes/Typography/MotionScheme.expressive() (Material3 1.13)
  commonMain/.../Tokens.kt                    # радиусы 4/8/12/16/20/28/32/48, spacing 4/8/12/16/24, motion
  desktopMain/.../LinuxColorScheme.kt         # схема из обложки/matugen/акцента/seed (HCT, expressive variant)
sharedUi/src/commonMain/kotlin/com/varuna/rustify/ui/spotik/
  SpotikSyncScreen.kt, SpotikSyncChip.kt, SpotikSettingsSection.kt,
  SpotikDownloadsScreen.kt, SpotikLibraryScreen.kt
  spotik/SpotikController.kt, SpotikState.kt
sharedUi/src/desktopMain/kotlin/com/varuna/rustify/spotik/
  DesktopSpotikBridge.kt                      # путь БД, ключи, ProcessBuilder ponify-fetcher, systemd-подсказки
sharedUi/src/commonMain/kotlin/com/varuna/rustify/sync/SpotikSync.kt   # адаптер spotik-core → Compose state
```

> **Пакет:** решение зафиксировано и реализовано (P0/ребрендинг ACCEPT): приложение **Ponify**, app-id/desktop/MPRIS/keyring SERVICE — `fun.r4r1ty.ponify`, desktop `fun.r4r1ty.ponify.desktop`, MPRIS `org.mpris.MediaPlayer2.fun.r4r1ty.ponify`, RPM/package — `ponify-linux`, бинарь `/opt/ponify-linux/bin/Ponify` + `/usr/bin/ponify-linux`, CLI `--ponify-sync`, systemd `ponify-sync.service/.timer`; Kotlin namespace `com.varuna.rustify.*` и внутренние имена `spotik-core`/`Spotik*` оставлены как legacy internal (WM_CLASS — остаточный риск). Пути: данные `~/.local/share/ponify` (`ponify/ponify.sqlite`), конфиг/секреты `~/.config/ponify`, состояние `~/.local/state/ponify`, кэш `~/.cache/ponify`.

Также патчим:
- `settings.gradle.kts` — `include(":spotik-core", ":spotik-design")`;
- `gradle/libs.versions.toml` — только нужные версии (Room 2.8.5/SQLDelight, KSP, Material Symbols font asset, OFL-шрифт);
- `sharedUi/.../theme/{Theme,Color,Type,Look,CoverAccent}.kt` — M3E-тема (см. §9);
- `sharedUi/.../ui/{RustifyApp,AppShell}.kt`, `DesktopAppShell.kt` — стартовый экран Ponify/Library, скрытие Spotify/YouTube/Drive/AI/подкастов/радио на desktop (feature-флаг `spotikMode = true`), пункт настроек «Ponify»;
- `FileTreeMusicScanner.kt`/`LocalLibrary.kt` — вызов `SpotikController.onScanFinished(...)`, скрытие/замена локальных плейлистов на Ponify-плейлисты (или сосуществование);
- `desktopApp/.../Main.kt` — новый `main`-режим `--ponify-sync` (или отдельный launcher на JVM-класс из `spotik-core`), проверка единственности;
- `desktopApp/build.gradle.kts` — имя пакета/приложения/иконка/desktop-файл Ponify, зависимости модулей.

### Что скрываем/выключаем (не удаляя глубоко)

Spotify/YouTube-вход, радио, подкасты, Drive-синк, DJ/AI, Jam, Wear, веб-сервер — не нужны Linux-плееру:

- `AppShell`/`DesktopAppShell`: стартовый экран — Ponify-библиотека (Любимые/Альбомы/Треки/Артисты), в настройках убрать пункты Spotify/YouTube/Drive/радио/подкастов/AI (проверить `SettingsSlot`, `SettingsLocalMusicSections.kt`, `DesktopSettingsSections.kt`);
- вызовы сети к Spotify/YouTube не инициировать (локальный режим Rustify уже работает без аккаунтов);
- в `desktopApp/build.gradle.kts` можно исключить `desktopApp/login` (Spotify WebView) вместе с `libwebkit2gtk-4.1-dev`, если сборка без него проходит (проверить в spike; иначе оставить);
- глубокое удаление 100+ тыс. строк — отдельной задачей после MVP, чтобы не ломать ребейзы апстрима.

## Общие KMP-модули `spotik-core` и `spotik-design`

- **`spotik-core`** — Kotlin Multiplatform, таргеты `androidLibrary` (для PixelPlayer) и `jvm("desktop")` (для Rustify), JDK 21. Зависимости: Ktor client core + OkHttp engine, kotlinx-serialization-json, coroutines, KSP + **Room 2.8.5 KMP** (`room-runtime`, `sqlite-bundled`) — те же версии уже в PixelPlayer. Если Room KMP на JVM-desktop даст проблемы в spike — запасной вариант SQLDelight 2.x либо Rust `rusqlite` + JNI; протокол и тест-векторы от выбора БД не зависят.
- **Запасной вариант для Android:** если подключить KMP-таргет в PixelPlayer-форке (AGP 9.5/Kotlin 2.5) не получится — дублировать минимальный код в `data/spotik/` и синхронизировать тест-векторами (риск расхождений, закрывается общими векторами).
- **Публичный API для UI (Kotlin):**

```kotlin
class SpotikEngine(config: SpotikConfig, store: SpotikStore) {
  suspend fun syncNow(): SyncReport
  fun status(): Flow<SpotikStatus>          // lastSync, cursor, pendingOutbox, missing, needsManual, error
  fun onLibraryScanned(files: List<LocalFileInfo>)  // scanner_diff → outbox
  suspend fun triggerFetcher(only: String? = null): FetcherResult
  fun regeneratePlaylists(root: String)
  fun exportPlaylists(): List<PlaylistFile>
}
```

- **`spotik-design`** — общие токены: `ColorScheme`-роли, `Shapes` (4/8/12/16/20/28/32/48), spacing 4/8/12/16/24, `Typography` (Roboto Flex OFL с кириллицей или проверенный Google Sans Flex), `MotionScheme.expressive()` (Material3 1.13). PixelPlayer и Rustify подключают один модуль (Android target / JVM desktop target); если KMP-интеграция дорогая — `design-tokens.json` + эквивалентные Kotlin-файлы с тестом паритета значений.
- **Тесты `commonTest`/`desktopTest`:** все 8 кейсов `docs/protocol-test-vectors.json`, HLC-монотонность и кламп, валидация `path`/`aliases`/`alt_sources`/секретных ключей, outbox-идемпотентность, `scanner_diff`/trash, M3U, статус-коды API (mock Ktor `MockEngine`: 401/403/400/413/500/дубли). Те же векторы прогоняются в Android-таргете PixelPlayer (`testDebugUnitTest`).

## Синхронизация по HTTPS API

Транспорт: HTTPS + `Authorization: Bearer <token>` на `https://player.r4r1ty.fun` (или Tailscale-адрес/локальный стенд — для локальных/Tailscale URL при необходимости `LocalNetworkAccess`-аналог/просто HTTPS). Сервер: `ponify-syncd`. Контракт — `03-DATA-AND-SYNC.md`, `docs/protocol.md`.

Цикл синка (`spotik-core/sync.kt`):

1. Взять lock (`flock` на `~/.local/state/ponify/sync.lock`; в Android — mutex).
2. Проверить сеть/токен; при 401/403 — статус `unauthorized`/`token_revoked` (без ретраев).
3. `GET /v1/time` → синхронизировать HLC (`offset`, `last_ts`).
4. Локальный diff (`scanner_diff`) → `outbox_ops` (`add`/`update`/`delete`), не отправляя ops с будущим `ts` >5 мин; валидация до постановки в outbox.
5. `POST /v1/ops` батчами ≤500/≤1 MiB → `sent_at`; `duplicates` допустимы; `413` → уменьшить батч; `400 invalid_op` → ошибка на op.
6. Pull: если курсора нет — **строго `GET /v1/snapshot?include_deleted=1`** (сохранить все треки, **включая tombstone**, и курсор `seq`), затем `GET /v1/ops?since=cursor&limit=500` в цикле, применить редьюсером к `tracks`, обновить `cursor` в той же транзакции; если пришли новые ops — повторить pull. Без `include_deleted=1` локальный скан может воскресить удалённый трек через `add`. `include_deleted=0` — только для отладочного просмотра.
7. Для активных `tracks` без локального файла → `wanted(pending)`; `deleted` → файл в `trash/` (30 дней) и `wanted` очистить; `restore` → вернуть из `trash/` (или `wanted`). **Известный tombstone (`deleted=true` из снимка/ops) не воскрешается автоматическим `add`/`restore` при скане** — файл не индексируется/остаётся в `trash/`, UI показывает «удалён на другом устройстве»; `restore` — только явное действие пользователя.
8. Перегенерировать M3U и уведомить UI/обновить библиотеку Rustify (кэш `local_music_cache.json`/перезагрузка `LocalLibrary`); поставить `ponify-fetcher` (или пометить `needs_manual` для slskd/manual).
9. Офлайн: outbox копится, повтор при появлении сети; `op_id` защищает от дублей.

**Конфиг и токен:**

- `device_id` (например `linux-laptop`) и `base_url` — в настройках Rustify (`prefs`/`KeyValueStore`) и в `~/.config/ponify/config.json` (**0644**) для CLI: `base_url`, `device_id`, `library_root`, `wanted_path`, `log_path`; **токен в конфиге не хранится**.
- Токен: в GUI — **Secret Service через `keyring`** (Rust `secrets.rs`, Linux Secret Service; либо KMP-обёртка/JNI); для headless CLI — основной путь `--token-file ~/.config/ponify/token` (**0600**, создаёт пользователь или кнопка «Экспорт токена для CLI» в приложении с `chmod 0600`), опционально отдельная запись Secret Service с атрибутами `service=fun.r4r1ty.ponify account=<device_id>` (не путать с ключом Rustify). Токен не передаётся аргументом CLI и не пишется в логи.
- UI настроек: сервер URL, `device_id`, токен (PasswordField), «Проверить соединение» (`GET /healthz` или `/v1/time`), «Автосинк», «Скачивать отсутствующие», папка библиотеки, кнопки «Синк»/«Докачать», показ `last sync`, `cursor/seq`, `pending outbox`, `missing`, `needs_manual`, последняя ошибка (masked).

**Фоновая синхронизация на Linux:**

- **Headless CLI** `SpotikSyncCli` (JVM `main` в `spotik-core`, запускается из jpackage-образа или `java -cp` установленного приложения): `ponify-sync --config ~/.config/ponify/config.json --token-file ~/.config/ponify/token`; единая логика с GUI; пишет в ту же `ponify.sqlite` (`sync_state`), поэтому открытое окно подхватывает статус; при закрытом окне — опционально `notify-send`, без секретов. Альтернатива — Rust-бинарник `ponify-sync` в `core_engine` (reqwest+rusqlite), если KMP на JVM для фона тяжёлый.
- **systemd user units** (в форке `contrib/systemd/`): `ponify-sync.service` (`Type=oneshot`, `ExecStart=.../ponify-sync --config ... --token-file ...`, `Restart=no`), `ponify-sync.timer` (`OnCalendar=*:0/5`, `Persistent=true`); `ponify-fetcher.service`/`.timer` — `ponify-fetcher sync --wanted ...` каждые 5–10 минут или `--watch` (сам `ponify-fetcher` держит `flock`). Установка: `systemctl --user enable --now ponify-sync.timer ponify-fetcher.timer`.
- Пока окно открыто: ручная кнопка «Синк», автосинк по таймеру/после скана/на возврате фокуса/старте.

## Хранилище `ponify.sqlite` и маппинг

Файл `~/.local/share/ponify/ponify/ponify.sqlite` (`$XDG_DATA_HOME/ponify/ponify/ponify.sqlite`; `AppDirs.data` = `~/.local/share/ponify`, подкаталог `ponify/`). WAL, `busy_timeout=5000`, все изменения в транзакциях; конкурентный доступ GUI и CLI — файловый lock `~/.local/state/ponify/sync.lock` (`flock`) + SQLite `busy_timeout`.

Схема — та же, что в `03-DATA-AND-SYNC.md` §12 (`local_tracks`, `outbox_ops`, `sync_state`, `tracks`, `wanted`, `trash_index`), **без Android-специфичных таблиц** (нет `storage_actions`, `volume`/SAF/MediaStore). Правила:

- `tracks` наполняется **`GET /v1/snapshot?include_deleted=1`** при первом синке (включая tombstone), затем инкрементально `GET /v1/ops?since=cursor`; `cursor` обновляется в той же транзакции. `payload` хранит канонический Track (включая `album_completion` v2 и `artwork_url`/`lyrics` 0.3.0; игнорируются неизвестные поля — `ignoreUnknownKeys`). **Schema v3 (artwork/lyrics, ACCEPT):** миграция 2→3 добавляет `artwork_url`/`lyrics`; `Track.artworkUrl`/`lyrics` в `Models.kt`, `AudioMetadata` читает `LYRICS`/`LABEL`/`TPUB`/`USLT`/`TXXX`, сканер подхватывает теги, `lyricsForPath`/`ponifyLyricsText` для UI «Текст»; `artwork_url`/`lyrics` в исходящих ops — только при `features` `artwork`/`lyrics` из `/healthz` (feature-gating).
- `outbox_ops`: скан → diff → `add`/`update`/`delete`; `POST /v1/ops` батчами ≤500/≤1 MiB; при успехе `sent_at`; повтор с backoff; `op_id` уникален; `429` — уважать `Retry-After` (+ jitter, лимит попыток), не дёргать `/healthz`/`/v1/time` в цикле; `album_completion` отправлять только при `healthz protocol >= 2` (на v1 — `400 invalid_op`); `artwork_url`/`lyrics` — только при наличии соответствующих `features`.
- `payload` — канонический JSON `set` (`add`/`update`/`delete`/`restore`); `add` требует непустой `title`; `path` — POSIX-относительный, NFC, без `..`, сегменты ≤255 байт; проверять на клиенте до отправки. Верхнеуровневых `lossy`/`quality` в ops не писать (их нет в Track).
- `trash_index`: `deleted=true` с сервера → файл **перемещается** в `trash/` (не `rm`), запись в `trash_index`, исходный путь удаляется из `local_tracks`; `restore` → обратно из `trash/` или в `wanted`; чистка старше 30 дней в sync/CLI. **`trash/` строго вне корня библиотеки:** `~/.local/share/ponify/ponify/trash/<track_id>/<basename>` (`AppDirs.data/ponify/trash/`); `~/Music/Ponify` не содержит `trash`. `scanner_diff` явно игнорирует всё вне `library_root`; тест «trash не порождает `add`».
- Локальный файл пропал, но трек активен и был локально → `wanted(pending)`; трек никогда не был скачан → `wanted(pending)`.
- M3U не внутри `local_tracks`; генерируются после sync/скана в `~/Music/Ponify/.ponify/playlists/{liked_newest,liked_oldest,top_2026}.m3u8` (dot-каталог пропускается сканером Rustify) — либо в `~/.local/share/ponify/ponify/playlists/`; абсолютные пути `~/Music/Ponify/<rel>`, UTF-8, `#EXTM3U`, `#EXTINF:<sec>,<artist> - <title>`, tmp+rename.
- Путь библиотеки по умолчанию `~/Music/Ponify` (реальный `$HOME`), корень настраивается в UI и хранится в настройках/`sync_state` (`library_root`).

**Маппинг path ↔ track_id ↔ локальный трек:**

- Первичный ключ — `rel_path` из манифеста (фетчер/beets кладут `$albumartist/$album/$track $title.flac`); `rel_path = relativize(library_root, abs_path)`.
- Дополнительно: теги ISRC из `lofty` (`LocalTags.isrc` уже есть в `FileTreeMusicScanner`), сопоставление с `trk_<ISRC>`; резерв — `size_bytes` + `duration_ms` ±2–3 с + title/artist/album; `sha256` — лениво (при конфликте/после фетчера).
- Переименование: diff `local_tracks` по `track_id`/ISRC → outbox `update{path}`; новый файл без совпадения → `add` (если нет в `tracks` — `trk_<ISRC>` или `trk_<ulid>`); явное удаление пользователем через UI → `delete` (tombstone) после подтверждения/grace-периода, затем trash.
- В `LocalLibrary` локальный id трека имеет вид `local:<file-uri>`; для UI-связки хранить `abs_path` и сопоставлять `pathOf(trackId)` (`M3u.kt` уже умеет `file://` на desktop).

## Локальная библиотека, «Любимые песни», «Альбомы», M3U

- **Сканер:** Rustify уже обходит `~/Music/Ponify` (`FileTreeMusicScanner`), читает теги `lofty` (включая ISRC), кэширует по `mtime`, генерирует обложки; пропускает dot-каталоги. После скана: `SpotikController.onLibraryScanned(...)` → `scanner_diff` → outbox (новые/переименованные/исчезнувшие). Рескан — после `ponify-fetcher` (кнопка/таймер), при старте/по кнопке; filesystem-watcher в Rustify нет — добавить простой debounce-watcher на JVM (`WatchService` для `library_root`, событие → через 2–5 с рескан) как задача после MVP.
- **«Любимые песни»:** канонический признак — `tracks.contexts` содержит `liked`; UI-раздел строит список из `tracks` (активные, локально доступные сверху/фильтр «только на устройстве»); лайк/анлайк в UI → op `update{contexts}`. **Семантика `contexts` в v1 — LWW всего массива на сервере** (`reduce.go`: обычное поле по `(ts, device_id, op_id)`; union+sort — только внутри `aliases`): UI делает **read-modify-write** — берёт актуальный `tracks.contexts` из локального канона, добавляет/убирает тег, сортирует/дедуплицирует и отправляет новый массив целиком с новым HLC; при конфликте/ошибке перечитывает после pull и повторяет намерение. Конкурентные офлайн-лайки двух устройств разрешаются LWW (массив проигравшего теряется — ограничение v1, отразить в UI-подсказке/README). Конфликт-свободные per-context ops (`contexts_add`/`contexts_remove`) — отдельное решение о протоколе v2+, в текущем плане не делаем. Не хранить liked только в JSON Rustify (`local_favorites` — производный кэш/фильтр, не источник истины для синка).
- **«Альбомы»:** группировка `tracks` по `album`/`album_artist` (+ локальные обложки из `FileTreeMusicScanner`, а для треков без локальной обложки — `artwork_url` из манифеста; в UI обложки показываются из манифеста, fallback `artworkUrl`, локальная обложка приоритетом); при наличии `album_completion` (v2) ключ — `(album_completion.album_artist ?: artists[0], album_completion.album)`, иначе `(track.album_artist ?: artists[0], album)`; для треков без локального файла — «скачать» (`wanted`); воспроизведение — существующий движок Rustify по `abs_path` из `local_tracks`/`local:` id (отсутствующие — disabled/кнопка докачки). **`album_completion`:** протокол v2 — **ACCEPT (сервер 0.2.0/0.3.0; задеплоен)** (`docs/protocol.md` §10, `03-DATA-AND-SYNC.md` §16, `album_completion {album, album_artist, complete, expected_total, expected_track_ids}`, `protocol: 2`/`features: ["album_completion","artwork","lyrics"]` в `/healthz`, `import-album-completion`, 42 альбома / 416 записей); для старых серверов v1 — v1-fallback: только уже импортированные 1745 треков, локальная таблица `spotik_album_completion`, `expected_total` скрыт, не-лайкнутые треки полного альбома отсутствуют/`needs_manual` («нет в манифесте»), клиент не создаёт `add`. Кнопка «Докачать альбом»: рецепт есть → `pending`, нет рецепта/только `soulseek` → `needs_manual` (`no_source_recipe`).
- **Artwork и lyrics (0.3.0, ACCEPT):** обложки — `Track.artworkUrl` из манифеста (fallback для локальных/очередных треков по title+artist; фикс подбора по артисту — ACCEPT, `artifacts/linux-ui-artwork-20261230-183923/REPORT.md`), локальная обложка файла приоритетом; текст песни — `lyricsForPath`/`ponifyLyricsText` из `Track.lyrics` / тега `LYRICS`/`USLT`, UI-экран/панель «Текст». При докачке `ponify-fetcher` `internal/tagwriter` пишет теги (см. ниже) — `lyrics`/`label`/ISRC/обложка (`attached_pic`; Opus `METADATA_BLOCK_PICTURE`), ошибки тегирования не валят импорт; state хранит `manifest_sha256`/`manifest_size_bytes`, SHA и size проверяются раздельно (фикс ревью ACCEPT).
- **M3U:** новый генератор в `spotik-core/m3u.kt` (на базе `M3u.write`/`M3u.pathOf`): `liked_newest.m3u8` (liked, `added_at`/лайк по убыванию, только локальные), `liked_oldest.m3u8` (обратный порядок), `top_2026.m3u8` (`top_rank` 1–99, только локальные); пути абсолютные `~/Music/Ponify/<rel>` (реальный `$HOME`, NFC), без `content://`; tmp+rename; `#EXTM3U`, `#EXTINF:<duration_sec>,<artist> - <title>`; писать после каждого sync/скана/загрузки; вызывать `notify-send`/лог; M3U-импорт Rustify (`M3u.parse/resolve`) оставить для пользовательских плейлистов. Тест: импорт сгенерированного M3U обратно Rustify и внешним парсером; файлы в dot-каталоге не попадают в сканер.
- **Удаление/trash:** tombstone → move в `AppDirs.data/ponify/trash/<track_id>/<basename>` (сверка размера/при желании sha256), запись в `trash_index`, удаление из `LocalLibrary`-кэша и рескан; restore → обратно; чистка 30 дней. Ошибка move (нет прав/файл занят) → `last_error`, не терять трек.

## M3 Expressive-тема и единый стиль с PixelPlayer

**Эталон PixelPlayer:** `PixelPlayerTheme` (`MaterialTheme(colorScheme, motionScheme = MotionScheme.expressive(), typography, shapes)`), dynamic color API 31+ (`dynamicLight/DarkColorScheme`), AMOLED-пресет, палитра из текущего трека/обложки (`ColorSchemePair`/`ColorSchemeProcessor`/`ThemePresetColors`), переменный `gflex_variable.ttf`, M3E-компоненты/формы/`ColorRoles`.

**Сейчас в Rustify (честно):** `RustifyTheme` → `MaterialTheme(colorScheme = darkColorScheme(... hardcoded ...), typography = Typography, shapes = SHAPES)`; только тёмная тема; `Color.kt` — `OnAccent #121212`, `DarkSurface #282828`, `DarkSurfaceVariant #3E3E3E`, `LightText #FFF`, `SecondaryText #B3B3B3`; `Look.kt` — `AccentColor` (пресеты, системный акцент, цвет обложки, pure black), `AppBackground #121212`; `Type.kt` — `FontFamily.Default`, один стиль `bodyLarge`; нет `MaterialExpressiveTheme`/`MotionScheme.expressive()`, light-схемы, dynamic color, Material Symbols, встроенных шрифтов. `Theme.kt`/`Type.kt` маленькие и изолированные, но экраны используют `AccentColor`/`AppBackground` напрямую (`DesktopSettingsSections.kt`, `FloatingPlayer.kt` и др.) — их надо перевести на `MaterialTheme.colorScheme.*`, иначе светлая тема сломается.

**План приведения к единому стилю:**

1. **Общие токены.** `spotik-design` (KMP commonMain): роли, `Shapes` (extraSmall 4/8, small 8/12, medium 12/16, large 16/20, extraLarge 24/28/32/48 — уточнить по M3-спеке и `Shapes` PixelPlayer), spacing 4/8/12/16/24, `Typography` (Roboto Flex OFL с кириллицей или Google Sans Flex `gflex_variable` — проверить лицензию/кириллицу; в PixelPlayer уже `gflex_variable.ttf`, но кириллических глифов нет — проверить `fonttools`/`fc-query`), `MotionScheme.expressive()`. PixelPlayer и Rustify подключают один модуль (Android target / JVM desktop target) или синхронизированные `design-tokens.json` + тест паритета.
2. **Источники палитры на Linux:** (а) палитра текущей обложки (`CoverAccent.kt` уже есть — расширить до полной HCT-схемы `DynamicSchemeVariant.expressive` через `material-color-utilities`-совместимый генератор; портировать/вызвать HCT на JVM либо Rust-крейт `material_colors` в `core_engine` + JNI); (б) `~/.config/ponify/matugen.properties` (watcher/чтение при старте и смене файла) — аналог Monet на Linux; (в) системный акцент (портал/`systemAccent()`); (г) фиксированный seed Ponify. Режимы: System/Light/Dark/AMOLED + «Из обложки»/«Обои»/«Seed»; кэш схемы по ключу (seed/обложка/вариант).
3. **Тема Rustify:** заменить `RustifyTheme` на `SpotikTheme(scheme, dark, amoled)` с `MaterialTheme(colorScheme, shapes, typography, motionScheme = MotionScheme.expressive())`; добавить `MaterialExpressiveTheme`/экспериментальные M3E-компоненты по мере поддержки material3 1.13 (проверить в spike: `MaterialExpressiveTheme`, `MotionScheme.expressive()`, `ButtonGroup`, `LoadingIndicator`, expressive FAB/прогресс); перевести прямые `AccentColor`/`AppBackground`/`DarkSurface` на `MaterialTheme.colorScheme` (grep по `sharedUi`, `desktopApp`).
4. **Иконки/шрифты:** вместо/в дополнение к `material-icons-extended` (уже есть, 11 000 иконок обрезаются `TrimIcons` в `desktopApp/build.gradle.kts`) — бандл `Material Symbols Rounded`/`Outlined` (variable font, OFL) для навигации и плеера, как на Pixel; `Roboto Flex` (OFL, кириллица) или `gflex_variable.ttf` (если лицензия позволяет) в `appResourcesRootDir`/`composeResources`; тест кириллических глифов.
5. **Экраны (MVP):** Библиотека (сегменты/вкладки: Любимые песни, Альбомы, Треки, Артисты — на основе `LibraryLocalMusic`/`AlbumScreen` и Ponify-запросов), Now Playing (M3E: обложка, wavy progress, transport, очередь в bottom sheet), Очередь, Mini-player, Синк/Докачка (статус, ошибки, кнопки `FilledButton`/`OutlinedButton`, chips), Настройки (сервер/токен/устройство/папка/тема/логи). Переиспользовать существующие плеерные контролы Rustify (`EnginePlayerController`, `QueuePlayer`, `TrackScreen`, `MiniPlayer`, `FloatingPlayer`), заменив оформление на общие токены.
6. **Проверка стиля:** golden/screenshot-тесты Compose (`desktopTest` + `grim` на niri) ключевых экранов в light/dark; unit-тест генерации `ColorScheme` из seed/обложки/обоев и контраста (WCAG AA); сравнение с PixelPlayer-скриншотами по токенам (цвета/формы/типографика/компоненты).

## Аудио, Opus и докачка

### Opus (в spike закрыт через `opus-pure 0.2.7`; до прода — conformance/libopus-fallback)

Исторический аудит: desktop-движок Rustify (`core_engine/src/engine/decode.rs`) декодирует FLAC/MP3/AAC/ALAC/Vorbis/WAV, а Symphonia не содержит Opus-декодера. **В spike T11R Opus закрыт pure-Rust `opus-pure 0.2.7`** (164 unsafe SIMD) — FLAC+Opus играют; ограничения: только Ogg Opus (не WebM), `duration_ms` None для Opus → crossfade/BPM. До прода обязательны conformance-тесты и libopus-fallback (варианты ниже остаются в силе для продакшена: libopus-биндинг/`opus`-crate, ffmpeg-пайп как fallback, libmpv — крайний случай).

1. **Добавить декодер Opus в `core_engine`:** `ogg`/`opus`-crate или биндинг `libopus` (`audiopus`/`opus`), регистрация в `decode.rs` и тест «FLAC + Opus play → PCM» на desktop. Проверить наличие крейта/сборки на Fedora (vendored libopus предпочтительнее системного).
2. Если п.1 не укладывается в день: при импорте/докачке конвертировать Opus→FLAC/ALAC через `ffmpeg` (фетчер уже использует ffmpeg) или играть Opus через внешний `ffmpeg`-пайп в PCM — временно, с явной пометкой; требование «FLAC/Opus» лучше закрыть п.1.
3. Подключить системный libmpv только для Opus/всего аудио — крупнее по объёму; не предпочтительно.

В spike: 20 FLAC + 5 Opus, проверка `playerctl`, MPRIS metadata, `pw-top`/`pactl` (звук идёт), лог.

### Докачка (`ponify-fetcher`)

- **`ponify-fetcher` остаётся внешним Go-бинарём** (`fetcher/`, `fetcher/README.md`; собранный бинарник `fetcher/ponify-fetcher` уже есть). Устанавливается в `~/.local/bin/ponify-fetcher` (или `/usr/local/bin`), конфиг — `~/.config/ponify/fetcher.json` (env-файл юнита — `~/.config/ponify/env`; qBittorrent URL/секрет — через env/`*_file` 0600, не в логах; slskd, yt-dlp, каталоги `incoming`/`library_root`). Пример — `fetcher/deploy/config.example.json`.
- **Из GUI:** `DesktopSpotikBridge` → `ProcessBuilder("ponify-fetcher", "sync", "--only", trackId)` (или без `--only`) с захватом stdout/stderr в лог `Ponify` (без секретов); `wanted`-очередь — в `ponify.sqlite`/JSON, совместимом с `--snapshot`/`wanted`-режимом фетчера (согласовать формат: фетчер читает снимок манифеста `manifest-snapshot.jsonl`/`/v1/snapshot`, а не нашу SQLite; поэтому либо генерировать `snapshot.jsonl`/`wanted.json` из `spotik-core` и передавать `--snapshot`, либо запускать `--server https://player.r4r1ty.fun --token-file ...`); по завершении — рескан и M3U. Кнопка «Докачать» в UI доступна всегда (в т.ч. для `needs_manual`: подсветить и открыть каталог/подсказку).
- **Фон:** `ponify-fetcher.timer` (`OnUnitActiveSec=10min`/`--watch`, `flock`); статусы `pending → searching → downloading → verifying → importing → done | needs_manual | failed` — отображать в `wanted`/UI; после импорта обновлять `local_tracks`/outbox (`add/update` с `path`, `sha256`, `size_bytes`). **Теги (0.3.0, `internal/tagwriter`, ACCEPT):** ffmetadata через `ffmpeg`: `title`/`artist`/`album`/`album_artist`/`track`/`disc`/`date`/`label`/ISRC (Vorbis ISRC; MP3 `TSRC`+`TXXX:ISRC`), `lyrics` (`LYRICS`/`USLT`), обложка (`attached_pic`; Opus `METADATA_BLOCK_PICTURE`), атомарная запись; настройки `tagging.*`; ошибки не валят импорт; state `manifest_sha256`/`manifest_size_bytes`; `TestRealFFmpegSmokeFLACOpusMP3` PASS (`artifacts/artwork-fetcher-20261230-173730/`, `artifacts/artwork-fetcher-fix-20261230-180555/`).
- **Важно:** фетчер **не пишет op-log** на сервер; результат (`path`, `sha256`, `size_bytes`, `format`) лежит в его state и логах; отправка `add/update` — задача клиента (`spotik-core`/сканер).
- **Альтернатива/запасной контур:** systemd timer `ponify-fetcher --watch` без UI-интеграции + кнопка; на Android — встроенные исполнители (см. `05-ANDROID-APP.md`), не Termux.
- **Автономный E2E:** скачать 1–2 тестовых трека (yt-dlp или локальный mock-источник), убедиться, что файл попал в `~/Music/Ponify`, скан подхватил, M3U обновился, op `add/update` ушёл на сервер.

## Сборка, упаковка RPM/AppImage/Flatpak

```bash
# JDK 21 (нужен и PixelPlayer) + нативные зависимости Rustify/Linux
export ANDROID_HOME="$HOME/Android/Sdk"; export ANDROID_SDK_ROOT="$ANDROID_HOME"   # :shared требует compileSdk 37.1
sudo dnf install java-21-openjdk-devel alsa-lib-devel dbus-devel \
  rpm-build pkgconf-pkg-config clang cmake ninja-build
# webkit2gtk4.1-devel gtk3-devel — опционально (только если loginHelper=true)
export JAVA_HOME=/usr/lib/jvm/java-21-openjdk   # или ~/.jdks/temurin-21.0.13+2
export PATH="$JAVA_HOME/bin:$PATH"

cd <форк-rustify>
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:createDistributable          # app-image: desktopApp/build/compose/binaries/main/app/Rustify
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:packageDistributionForCurrentOS  # .deb/.rpm через jpackage
tools/desktop/make-appimage.sh                                            # AppImage (нужен appimagetool)
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :sharedUi:desktopTest :shared:desktopTest
cargo test --locked --manifest-path core_engine/Cargo.toml --features desktop-audio,media-controls,secure-store
# запуск на niri (из app-image)
desktopApp/build/compose/binaries/main/app/Rustify/bin/Rustify > artifacts/linux-run.log 2>&1 &
grim artifacts/linux-screen.png; playerctl -l
```

- Проверить, какой JVM модуль нужен jpackage (`modules("java.prefs","java.net.http","jdk.httpserver")` уже прописан; добавить при необходимости `java.sql`/`jdk.crypto.ec` для Ktor/TLS, если jlink не включит автоматически — `suggestRuntimeModules` в `desktopApp/build.gradle.kts`).
- RPM устанавливается `sudo dnf install ./ponify-linux-...rpm`; `.desktop`/иконка/бинарь переименованы под Ponify (`ponify-linux`, `/opt/ponify-linux/bin/Ponify`, `/usr/bin/ponify-linux`, `fun.r4r1ty.ponify.desktop`, `APPLICATION_ID`/single-instance/URL scheme, MPRIS/keyring SERVICE `fun.r4r1ty.ponify`, `org.mpris.MediaPlayer2.fun.r4r1ty.ponify`); иконка 512, RPM пересобран (P0/ребрендинг ACCEPT).
- **Wayland/niri:** если окно не стартует нативно, проверить `xwayland-satellite`/`GDK_BACKEND` (для JVM — Skiko переменные `SKIKO_RENDER_API` и т.п. на актуальный момент), зафиксировать в логе; падение/фокус/ввод на niri — No-Go по ADR. (В `desktopApp/login` явно `tao` с feature `x11`; Wayland-кода в `desktopApp` нет — CMP/Skiko на niri может потребовать XWayland.)
- **Flatpak (после RPM/MVP, опционально — открытый вопрос):** в апстриме манифеста нет. План: self-hosted манифест в форке (`flatpak/fun.r4r1ty.ponify.yml`), runtime `org.freedesktop.Platform` (текущий стабильный, уточнить в 2026) + `org.freedesktop.Sdk.Extension.openjdk21`; сборка из исходников требует офлайн-кэша Gradle/Rust-крейтов (сложно) — на первом этапе допустим манифест, упаковывающий собранный jpackage app-image (или RPM-распаковку) как модуль `simple`, либо AppImage как запасной формат. Цель — запуск в Flatpak-песочнице с доступом к `~/Music` (`--filesystem=xdg-music`) и сетью (`--share=network`), Secret Service через портал/`--talk-name=org.freedesktop.secrets`; проверить доступ к `ponify-fetcher` (в Flatpak внешние CLI хоста недоступны — либо `flatpak-spawn`, либо докачка только через host-сервис/systemd timer вне песочницы; отразить в UI). Не блокирует Go, если RPM/AppImage работают.

## Логи, секреты, keyring/Secret Service

- **Kotlin/Compose:** существующий `Log`/`DesktopLogBook` Rustify + единый тег `Ponify` (или `logger` с тегом); логировать: старт/конец `syncNow` (длительность, статус, cursor, counts — без токена), `scanner_diff` (число файлов/ops), запуск `ponify-fetcher` (команда без секретов, pid, код возврата, длительность), ошибки HTTP (код/тело ≤500 символов, `Authorization` вырезан), переключение темы (источник палитры), действия пользователя («Синк», «Докачка», смена сервера/папки), рескан.
- **Rust `core_engine`:** `log`/`tracing` по существующему паттерну; ошибки — `error`/`warn`, без `Debug`-печати токенов; `secrets.rs` не логирует значения.
- **Секреты никогда:** bearer-токен, `Authorization`, тело токен-эндпоинтов, qBittorrent/slskd пароли, cookies — маскировать `<скрыто>`. В логах только факт наличия, длина, `device_id`, sha256-префикс токена (если нужно).
- **Хранение:** GUI — Secret Service (`keyring`, отдельная запись `service=fun.r4r1ty.ponify account=<device_id>`, SERVICE `fun.r4r1ty.ponify`), `SpotikSecrets` (внутреннее имя) унифицирован с `TokenStore`; headless CLI — `--token-file ~/.config/ponify/token` (0600); `~/.config/ponify/config.json` (0644, без токена); состояние — `~/.local/state/ponify`.
- **Лог-файл:** `~/.local/state/ponify/app.log` (или лог-вьюер Rustify + файл), ротация; systemd CLI пишет в journald + тот же файл; тест `SpotikLog`: в логе нет синтетического токена.

## Тесты и E2E

1. **Kotlin common/JVM (`spotik-core`):** тест-векторы `protocol-test-vectors.json` (все 8 кейсов, сравнение по значению JSON), HLC/кламп, валидация `path`/aliases/alt_sources/секретных ключей, outbox/idempotency, `scanner_diff` (20 FLAC+5 Opus, переименование, удаление, пропажа файла), trash (не сканируется, restore/purge 30 дней), M3U (порядок, абсолютные пути, NFC, atomic), статус-коды API (mock `MockEngine` Ktor: 401/403/400/413/500/дубли).
2. **Rust (`core_engine`):** существующие тесты + Opus/FLAC decode-тест; если синк-часть в Rust — те же векторы и HTTP-тесты; `cargo test --locked`.
3. **Compose desktop:** `:sharedUi:desktopTest`, unit-тесты темы/палитры/контраста, golden-скриншоты ключевых экранов (light/dark/AMOLED).
4. **E2E на Linux (`scripts/linux-e2e.sh`):** локальный `ponify-syncd` 0.3.0 на tmp-порту/SQLite; два клиента (`tmp/library-A`, `tmp/library-B`, device_id `linux-a`/`android-mock` через CLI `ponify-sync`); скан 20 FLAC+5 Opus на A → ops на сервер → sync B → `wanted`/докачка mock-фетчером → файл появился, M3U обновился; удалить трек на A → tombstone → B кладёт файл в trash (вне корня), не возвращает как `add`; restore; логи/артефакты в `artifacts/<timestamp>/`. Итог: **PASS=36/FAIL=0** (сервер 0.3.0, schema 3; `artifacts/linux-l3-e2e-20261230-183607/report.md`). Отдельный тест: systemd `--user` timer-юниты (dry-run), `flock`, отсутствие секретов в логах. Дополнительно (0.3.0): `smoke/tagged-{flac,opus,mp3}` + `ffprobe` (attached_pic, теги, lyrics), Kotlin `parsesRealTagwriterArtifactsWhenProvided`, `AudioLyricsParseTest`/`ScannerLyricsAndLabelTest` 9/9 PASS, `:spotik-core:desktopTest` 58 PASS (`artifacts/artwork-fetcher-fix-20261230-180555/`).
5. **Реальный Linux smoke:** запуск GUI на niri, скриншот `grim`, `playerctl -l`/`playerctl status`, `pw-top`/звук FLAC и Opus, переключение темы (обложка/обои/seed, light/dark), скан `~/Music/Ponify` (1745 треков — замерить время/память), MPRIS, меню, трей.
6. **Пакет:** `rpm -qip`/установка/запуск из RPM, desktop-файл/иконка, удаление; по возможности AppImage/Flatpak bundle.
7. **Android-совместимость `spotik-core`:** Android-таргет модуля собирается в PixelPlayer (или тестовом Android-проекте) и проходит те же векторы (JVM unit tests); ручной smoke на PixelPlayer-форке — вне Linux-этапа, но контракт модуля фиксируется сразу.

## Spike Rustify: чек-лист Go/No-Go (T11R)

Таймбокс **1–2 рабочих дня**; отдельный клон/ветка (`/tmp/opencode/rustify-spike` или `app-linux/`), основной репозиторий Ponify не менять; артефакты — в `artifacts/`. Подробно — `docs/linux-player-integration.md` §13.

**День 0 / предусловия (после согласия):** JDK 21 и нативные пакеты (§11), `git clone --branch v6.1.2-beta https://github.com/PabloSoage/Rustify rustify-spike`, `git switch -c spotik-spike`, `git rev-parse HEAD = 36a6147…`.

**День 1 — сборка, запуск, библиотека, звук:**
1. `./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:createDistributable` (при `ANDROID_HOME`/platform 37.1) — успех; зафиксировать время/размер/`build.log`; проверить, что `desktopApp/login` не собирался и `webkit2gtk4.1-devel`/`gtk3-devel` не понадобились (если нужны — вернуть `gtk3-devel`); ошибка зависимостей — классифицировать (Fedora-пакет/JDK/Rust/CompileSdk), обойти ≤2 ч.
2. Запуск app-image на niri: окно/скриншот `grim`, без падений; `playerctl -l` видит MPRIS; лог `linux-run.log`.
3. Локальная библиотека: `~/Music/Ponify` с 20 FLAC + 5 Opus, скан, альбомы/треки; FLAC играет, **Opus играет или есть рабочий прототип фикса** (libopus/ffmpeg) с логом; M3U записать/импортировать.
4. `./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:packageDistributionForCurrentOS` → `.rpm`; установка/запуск, `.desktop`/иконка.

**День 2 — M3/токены, Ponify-каркас:**
5. Тема-прототип: `SpotikTheme` с `MaterialTheme(..., motionScheme = MotionScheme.expressive())`, light/dark, палитра из обложки/seed, Roboto Flex (кириллица), Material Symbols; скриншот сравнить с PixelPlayer-токенами; `desktopTest` (тема/контраст) зелёный.
6. `spotik-core`/или Rust-модуль: скелет, все кейсы `docs/protocol-test-vectors.json`; локальный `ponify-syncd` (или mock `MockEngine`), `GET /v1/time`/`POST /v1/ops`/`GET /v1/ops?since`; токен в Secret Service/keyring; экран/маршрут Ponify в desktop-оболочке, лог с тегом `Ponify`, секретов нет.
7. `ponify-fetcher` bridge: вызвать внешний бинарь (`--dry-run`/`--help`), лог, без секретов.
8. Базовые тесты: `:sharedUi:desktopTest`, `:shared:desktopTest`, `cargo test --locked`; зафиксировать результаты.

**Go (все пункты обязательны):** сборка + запуск + RPM на Fedora/niri; FLAC и Opus играют; MPRIS; скан/альбомы/M3U; M3E-тема и общие токены компилируются и выглядят как Pixel; `spotik-core`/редьюсер проходит тест-векторы и HTTP-контракт; токен защищён; тесты зелёные; автономные скрипты/артефакты есть.

**No-Go → Looper:** desktop не собирается/не стартует на niri за таймбокс (Skiko/XWayland/нативные зависимости без обходного пути ≤1 дня); Opus не решается ≤1 дня; M3E-тема требует переписывания большинства экранов/ломает сборку; KMP/Rust-модуль не встраивается или векторы не сходятся; RPM/jpackage не собирается/не ставится без крупных патчей. При No-Go зафиксировать в ADR-0004 `Status: rejected for Linux, fallback Looper` и запустить мини-spike Looper (§15).

**Желательно (не блокирует Go):** Flatpak-манифест/бандл; AppImage; systemd-юниты; UI-прототип экрана «Библиотека» в M3E.

**Текущий статус T11 / T11R2 и spike T11R (на 2026-12-30):** клон Rustify и аудит выполнены; ADR-0004 и план обновлены (**T11/T11-fix ACCEPT — T11R2**). **Практический spike T11R выполнен и ACCEPT (технический Go по ADR-0004):** desktop-сборка с `-Prustify.loginHelper=false`, запуск на niri/XWayland, MPRIS, FLAC+Opus (pure-Rust `opus-pure 0.2.7`, 164 unsafe SIMD — нужен conformance/libopus-fallback до прода), `SpotikTheme` (внутреннее имя), `spotik-core` JVM, CLI, RPM. **Linux P0/L2/L3/HiDPI + ребрендинг Ponify — ACCEPT** (имена/ID/пути/отключение апстрима/`SpotikMode` — см. таблицу решений выше). **UI 1:1 PixelPlayer (L4) — ACCEPT** (ревьюер; после фиксов: desktop-only PonifyShell, рабочая CommandPalette, оживлённые контролы, 9 локалей/195 ключей строк, полные скриншоты 1472×868; тесты 43 PASS: SpotikThemeTest 12, SpotikP0ContractTest 9, SpotikUiLogicTest 7, SpotikBridgeTest 7, LanguagesTest 2, StringsTest 7; приняты дополнительные фиксы rail 232 dp `f7bdd29f` и Now Playing Shuffle/Repeat `c245f09a`, живой E2E повторно PASS). Остаточные gate до прода (не блокируют ACCEPT): HCT-палитра для не-`#6C4FF5` seed, Secret Service keyring (сейчас token-file 0600), 7 локалей (`de/en/es/fr/it/ja/pt/zh` — english fallback), 5 подэкранов настроек открывают legacy SettingsScreen (`PLAYBACK/SOUND/SOURCES/DOWNLOADS/ADVANCED`), golden-тесты, subset шрифтов, формальный §13-чеклист Go. Формальный §13-чеклист Go не закрыт до MVP; дальше — прод-гейты, fetcher bridge (O16), Opus conformance/libopus-fallback/WebM, `duration_ms`/crossfade/BPM, Seek O(n), установка RPM/systemd. Looper не требуется (остаётся историческим fallback).

## Запасной вариант: Looper и условия переключения

**Looper** (`sthrnilshaaa/looper`, пин **`3.3.0`** = `ffea92d31bc07ce997866f5e307797ff5213238b`, GPL-3.0, 324 ★, активен до 2026-12-28):

| Параметр | Значение |
|---|---|
| Стек | Flutter/Dart (`pubspec` sdk `^3.11.0`, CI **Flutter 3.50.1**), Riverpod 3.3, **mpv_audio_kit 0.8.1** (mpv/libmpv, MPRIS через D-Bus), **Isar Community 3.3.2**, `metadata_god` (Rust/FRB 2.11.1), `ffprobe` на Linux |
| Объём/тесты | 433 Dart-файла (~156,6 тыс. строк); **тестов нет**; CI только `release.yml` |
| Библиотека | `LibraryScanner` + `LibraryNotifier.scanLibrary` (папки, ручной рескан, без watcher); Isar `Song/Album/Artist/PlayEvent/Playlist/AppSettings`; первый запуск находит `~/Music` |
| Аудио | mpv: **FLAC/Opus/ALAC/…**, 18-полосный эквалайзер, MPRIS/media keys; на Linux нужен `ffprobe` и `libmpv-dev` при сборке |
| M3U | **только импорт**; экспорт M3U отсутствует — писать в `import_export_service.dart`/плейлистах |
| Тема/M3 | `useMaterial3`, `ColorScheme.fromSeed`, **только тёмная**; динамические цвета из обложки; 13 стилей плеера, M3E-виджеты в стилях 9–12; Google Sans бандлом (проверить лицензию, заменить на Roboto Flex); Lucide/кастом иконки; нет light/dynamic color |
| Локализация | ru ARB 1669/1677 (почти полная) |
| Сеть/синк | только лирика/AutoEq/обновления; синка/облака/менеджера загрузок нет |
| Упаковка | `package.sh` (`flutter build linux`, `rpmbuild`, `dpkg-deb`, AppImage, tarball); Flatpak-манифеста нет; релиз RPM 29,7 МБ, DEB 23,3 МБ, tar.gz 29,8 МБ, AppImage 28,1 МБ |

**Что придётся сделать самим при переключении:**

1. **Синк/БД:** Isar оставить для плеера; Ponify-состояние — в отдельном чистом Dart-пакете `packages/spotik_sync` (`http`, `crypto`, `sqlite3` FFI) с `ponify.sqlite` (схема §7), HLC/редьюсер/outbox/scan diff/M3U и `bin/spotik_sync.dart` → `dart compile exe` для systemd; тесты `dart test` по `protocol-test-vectors.json`. Общий код с PixelPlayer (Kotlin) невозможен — вторая реализация (риск расхождений, закрывается общими векторами).
2. **Хуки:** после `LibraryNotifier.scanLibrary` (`lib/features/library/presentation/providers/library/library_notifier.dart`, `.../data/scanner/*`, `linux_tag_reader.dart` через `ffprobe`) — `spotik_sync` diff; root `~/Music/Ponify`; Isar-кэш обновлять после sync; UI-экран «Синк» (Riverpod) и пункт в `settings_category_screen.dart`.
3. **Докачка:** `Process.run('ponify-fetcher', ...)` (Looper уже вызывает `ffprobe` в Dart) + systemd-юнит; `wanted`/статусы.
4. **M3U-экспорт:** `liked_newest.m3u8`, `liked_oldest.m3u8`, `top_2026.m3u8`, абсолютные пути, tmp+rename.
5. **Тема:** light/dark/AMOLED + палитра из обложки/`matugen`/seed, бандл Roboto Flex (OFL, кириллица), Material Symbols вместо/в дополнение к Lucide (`material_symbols_icons`, `material_3_expressive`/`material_ui` по совместимости с Flutter 3.50.1), перевести цвета на токены PixelPlayer; `lib/l10n/app_ru.arb` уже почти полон.
6. **Тесты:** в апстриме 0 — писать с нуля для sync/темы/M3U/сканера; `flutter test`/golden + E2E.
7. **Упаковка:** `package.sh linux --build` → RPM (нужны `rpm-build`, `ffprobe` в зависимостях), AppImage; Flatpak — новый манифест.
8. **Ребрендинг:** `APPLICATION_ID "com.looper.player"` в `linux/CMakeLists.txt`, имя/иконки/desktop, MPRIS bus name в `mpv_audio_kit`, `pubspec`/`PackageInfo`.

**Условия переключения:** после **T11R ACCEPT (технический Go)** и Linux P0 ACCEPT Looper не требуется (Rustify основной по ADR-0004); Looper/Linthra остаются историческими запасными вариантами на случай будущего отказа Rustify. Формальный §13-чеклист Go закрывается до MVP (см. ограничения spike выше: Opus conformance/libopus-fallback, WebM/`duration_ms`/crossfade/BPM, Seek O(n), fetcher bridge/прод-гейты UI (HCT, Secret Service, 7 локалей, legacy-подэкраны, golden, subset), WM_CLASS/namespace).

## Риски и меры

| Риск | Детали | Мера |
|---|---|---|
| Beta/один мейнтейнер Rustify | `v6.1.2-beta`, 69 ★, апстрим меняется часто (5.x→6.x за месяцы) | Пин на тег `36a6147…`, ветка форка, минимальные патчи, осознанный ребейз |
| Тема Rustify не соответствует заявке | Жёстко тёмная, без dynamic/M3E/шрифтов; экраны завязаны на `AccentColor`/`AppBackground` | Переписать `Theme.kt`/`Color.kt`/`Type.kt`/`Look.kt`, перевести экраны на `colorScheme`; golden/контраст-тесты |
| Opus на desktop | Spike: pure-Rust `opus-pure 0.2.7` (164 unsafe SIMD) играет, Symphonia Opus не декодирует; только Ogg Opus (не WebM), `duration_ms` None → crossfade/BPM; Seek O(n) | До прода — conformance/libopus-fallback, тест; WebM/`duration_ms`/crossfade/BPM/Seek — в остатке L2+; ограничения зафиксированы (spike ACCEPT — технический Go) |
| Desktop/Wayland | Spike: запуск на niri/XWayland и MPRIS проверены; WM_CLASS/namespace `com.varuna.rustify.*` — остаточный риск; L2/HiDPI/UI 1:1 PixelPlayer (L4) ACCEPT | UI 1:1/E2E на niri, `grim`, ввод/фокус пройдены (E2E-тестеры прослушивание и стиль/UI PASS); ребрендинг/namespace не ломает сборку |
| GPL-3.0-only и бренд | При распространении — исходники под GPL; не конфликтовать с апстримом/PixelPlayer | Имя/ID зафиксированы и реализованы (P0/ребрендинг ACCEPT): **Ponify**, `fun.r4r1ty.ponify`, package `ponify-linux`; сохранить `LICENSE`/уведомления, NOTICE BSD-3 `opus-pure` |
| Лишний код/функции | Spotify/YouTube/Drive/AI/Wear/веб-сервер; jpackage ~100 МБ | P0 (ребрендинг) ACCEPT: `SpotikMode`/`SpotikUiPolicy` скрывает чужие разделы (O12 default), CommandPalette/Visualizer сохранены; апстрим-обновления/ProblemReport/voice/MCP(39517)/ServerLink/`rustify://`/sponsors отключены; глубоко не удалять до MVP |
| Нет SQLite | Rustify хранит JSON/SharedPreferences; prod `spotik-core` L3 добавлен — SQLite **schema 3** (`~/.local/share/ponify/ponify/ponify.sqlite`; миграция 2→3 — artwork_url/lyrics), outbox, сканер, M3U, CLI, systemd — ACCEPT | Векторы v1/v2 не зависят от БД; прямые миграции — идемпотентны |
| Flatpak и внешний fetcher | В песочнице нет хостовых CLI (`ponify-fetcher`, `qBittorrent`, `yt-dlp`) | Докачка через host-systemd timer/`flatpak-spawn`; Flatpak не блокирует Go, если RPM/AppImage работают |
| Фон при закрытом окне | JVM/Compose приложение закрыто | Headless CLI `ponify-sync` + systemd user timer; SQLite WAL + `flock`; статус в UI после старта |
| Секреты | Токен/Authorization/qBittorrent/slskd | Secret Service/файл 0600; маскирование в логах; тест на синтетический токен |
| Liked/`contexts` | `update{contexts}` и union-семантика редьюсера не позволяют «убрать лайк» простым способом | Сверить с протоколом до UI лайков; при необходимости — согласованное расширение протокола (открытый вопрос) |

## Следующие шаги и оценка (Linux)

- **Сделано и принято:** spike T11R — ACCEPT (технический Go; Rustify основной, Looper не нужен); Linux P0 (ребрендинг/пути/отключение апстрима/секреты/иконка 512/RPM) — ACCEPT; **L2** (M3E-тема/токены/Roboto Flex/Material Symbols/OKLCH-миграция) — ACCEPT; **L3** (prod `spotik-core`: SQLite schema 2→3, outbox, сканер/trash/restore, M3U, CLI, systemd, live E2E `PASS=36/FAIL=0` на сервере 0.3.0) — ACCEPT; **HiDPI-фикс на niri** — ACCEPT; **ребрендинг Ponify** — ACCEPT (ACCEPT WITH FIXES, low-фиксы внесены); **artwork/lyrics — ACCEPT** (`tagwriter` в `ponify-fetcher`, `AudioMetadata`, schema 3, `lyricsForPath`/`ponifyLyricsText`, UI «Текст» и обложки из манифеста; `scripts/linux-e2e.sh` PASS=36, сервер 0.3.0; `artifacts/artwork-fetcher-fix-20261230-180555/REPORT.md`, `artifacts/linux-ui-artwork-20261230-183923/REPORT.md`, `artifacts/linux-l3-e2e-20261230-183607/report.md`); RPM пересобран.
- **Принято (UI 1:1 PixelPlayer, L4 — ACCEPT):** тема/токены/формы/типографика PixelPlayer, PonifyShell (desktop-only), рабочая CommandPalette, оживлённые контролы, 9 локалей/195 ключей строк, экраны «Любимые»/«Альбомы»/«Синхронизация», DesktopPonifyBridge → `spotik-core`; полные скриншоты 1472×868; тесты 43 PASS (SpotikThemeTest 12, SpotikP0ContractTest 9, SpotikUiLogicTest 7, SpotikBridgeTest 7, LanguagesTest 2, StringsTest 7); фиксы rail 232 dp (`f7bdd29f`) и Shuffle/Repeat (`c245f09a`) — ACCEPT, живой E2E PASS; RPM `ponify-linux-6.1.2-1.x86_64.rpm` sha256 `7cf9a95358ce385fbc576c402bdb7447038dda21e641224ce31b9f12ae7e2ff3`. Остаточные gate до прода (не блокируют ACCEPT): HCT-палитра для не-`#6C4FF5` seed, Secret Service keyring (сейчас token-file 0600), 7 локалей (`de/en/es/fr/it/ja/pt/zh` — english fallback), 5 подэкранов настроек открывают legacy SettingsScreen (`PLAYBACK/SOUND/SOURCES/DOWNLOADS/ADVANCED`), golden-тесты, subset шрифтов, формальный §13-чеклист Go.
- **Дальше до MVP:** fetcher bridge (O16), Opus conformance/libopus-fallback и WebM, `duration_ms` для Opus → crossfade/BPM, Seek O(n), формальный §13-чеклист Go; Flatpak/Deb — опционально (O11), AppImage (апстримный `tools/desktop/make-appimage.sh`); установка RPM/systemd на хост и smoke из установленного пакета. Прод-гейты UI: HCT, Secret Service, 7 локалей, 5 legacy-подэкранов настроек, adapter HCT/golden, subset шрифтов.
- **Оценка:** исходный план **~3–4 недели**; spike T11R, P0, L2, L3, HiDPI, ребрендинг, UI 1:1 (L4) и artwork/lyrics приняты; остаток — прод-гейты, техдолг/Opus/§13. Массовая загрузка аудио не запускалась (только манифест).
