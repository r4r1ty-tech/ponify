# Linux-плеер Ponify: аудит, план интеграции и spike

Дата: 2026-12-29. Решения зафиксированы в `docs/ADR-0004-linux-player.md`. Этот документ — рабочий план для **основной базы Rustify** (`PabloSoage/Rustify`, пин `v6.1.2-beta` = `36a61470729cdcc32a52291e5360389bb3e17b2b`) и краткий план переключения на **запасную базу Looper** (`sthrnilshaaa/looper`, `3.3.0` = `ffea92d31bc07ce997866f5e307797ff5213238b`).

> **Статус на 2026-12-30:** документ — план T11-fix/spike; фактически **spike T11R, Linux P0/L2/L3/HiDPI + ребрендинг Ponify — ACCEPT**, **UI 1:1 PixelPlayer (L4) — ACCEPT** (ревьюер; фиксы rail 232 dp `f7bdd29f` и Shuffle/Repeat `c245f09a`; тесты 43 PASS; скриншоты 1472×868; E2E-тестеры 6/6 PASS), gates до прода/MVP — остаточные gate до прода (не блокируют ACCEPT): HCT-палитра для не-`#6C4FF5` seed, Secret Service keyring (сейчас token-file 0600), 7 локалей (`de/en/es/fr/it/ja/pt/zh` — english fallback), 5 подэкранов настроек открывают legacy SettingsScreen, golden-тесты, subset шрифтов, формальный §13-чеклист Go, Opus conformance/libopus-fallback/WebM; актуальные контракт/состояние — `docs/API.md`, `docs/CLIENTS.md`, `docs/spec/06-LINUX-APP.md`, `app-linux/PLAN.md`. Исходный план сохранён.

Аудит-клоны (вне репозитория Ponify): `/tmp/opencode/linux-audit/rustify`, `/tmp/opencode/linux-audit/looper`, `/tmp/opencode/linux-audit/musicpod`, `/tmp/opencode/linthra-audit`. Факты ниже — из исходников на 2026-12-29; версии и имена пакетов Fedora проверить в spike. Связанные документы: `docs/protocol.md`, `docs/protocol-test-vectors.json`, `docs/linthra-integration.md` §4.4 (схема `ponify.sqlite` и правила протокола), `ARCHITECTURE.md` §4.4–4.5.

---

## 1. Снимок и сверка окружения

| Компонент | Требование Rustify (Linux desktop) | На ноутбуке (2026-12-29) | Что нужно для spike (после согласия) |
|---|---|---|---|
| JDK | **21** (`jvmToolchain(21)`, jpackage) | JBR 17 (`java -version`), `/usr/lib/jvm/java-25-openjdk` есть; JDK 21 на PATH не найден | `sudo dnf install java-21-openjdk-devel` (или Temurin 21 в `~/.local`); JDK 21 всё равно нужен PixelPlayer (README PixelPlayer: JDK 21) |
| Rust | стабильный, edition 2021 (`core_engine/Cargo.toml`, без пина); `desktopApp/login/Cargo.toml` — `rust-version = "1.92"` (собирается только при `rustify.loginHelper=true`) | `rustc 1.96.0` ✓ | проверить сборку `cargo build --release --lib --features desktop-audio,media-controls,secure-store,window-style` (и `login` при включённом helper) |
| Android SDK | **нужен даже для desktop-сборки:** `settings.gradle.kts` всегда включает `:app` и `:wear`, поэтому Gradle конфигурирует Android-модули; `:shared` использует `compileSdk 37.1` (`android { compileSdk { version = release(37) { minorApiLevel = 1 } } }`), `:app` — `compileSdk/targetSdk 37`; нужны `platforms;android-37.1`, build-tools 37 и `ANDROID_HOME`/`ANDROID_SDK_ROOT` (или `local.properties: sdk.dir=`) | SDK в `~/Android/Sdk`; по ADR-0002 были platforms 32/36/36.1/37 — **37.1 проверить** | `export ANDROID_HOME="$HOME/Android/Sdk"`; при отсутствии `sdkmanager "platforms;android-37.1"`; без этого `./gradlew ... :desktopApp:...` падает на конфигурации |
| Gradle | wrapper **9.8.2** (`gradle/wrapper/gradle-wrapper.properties`), `org.gradle.jvmargs=-Xmx5g` | wrapper скачает сам | сеть/зеркала, ~1–2 ГБ кэша Gradle |
| Kotlin / Compose | Kotlin **2.5.0**, Compose Multiplatform **1.13.0**, Material3 **1.13.0**, Coil 3.7.0, Ktor 3.6.3, OkHttp 5.5.1, kotlinx.serialization 1.13.0 | — | — |
| Native libs Linux | При `-Prustify.loginHelper=false` (существующий флаг, оставляет Spotify-вход только через вставку cookie) `desktopApp/login` не собирается и **не требует `webkit2gtk4.1-devel`/`gtk3-devel`** (проверить в spike); остаются Rust core: `alsa-lib-devel`, `dbus-devel`, `pkgconf-pkg-config`, `rpm-build` (для `.rpm`), базовые `clang cmake ninja-build`. Без флага README требует `libasound2-dev libdbus-1-dev pkg-config libwebkit2gtk-4.1-dev libgtk-3-dev` | проверить `rpmbuild`/`pkg-config`; Flatpak есть (`/usr/bin/flatpak`) | Fedora: `alsa-lib-devel dbus-devel rpm-build pkgconf-pkg-config clang cmake ninja-build`; `webkit2gtk4.1-devel gtk3-devel` — только если `loginHelper=true` |
| Wayland | Compose Desktop (Skiko/JVM). Официальный путь на Linux исторически X11/XWayland; в `desktopApp/login` явно `tao` с feature `x11`; Wayland-кода в `desktopApp` нет | niri/Wayland (`xwayland-satellite` проверить: `pgrep -a xwayland`) | **обязательный пункт spike**: запуск на niri (Wayland-окно или XWayland), `grim`-скриншот, ввод/фокус |
| Flutter | **не нужен** (важное отличие от Linthra/Looper) | на PATH нет | — |
| Раскладка сборки | `settings.gradle.kts`: `:desktopApp` включается только `-Prustify.desktop=true`, но `:app`/`:wear` присутствуют всегда (см. строку Android SDK) | — | `./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:createDistributable` |

Почему это удобно: PixelPlayer и Rustify уже на **одних и тех же версиях** — Kotlin 2.5.0, AGP 9.5.3, Ktor 3.6.3, OkHttp 5.5.1, JDK 21; PixelPlayer использует Room 2.8.5 и Compose Material3 (`compose-bom 2026.12.00`), Rustify — `compose.material3 1.13.0` (та же линия Material3; **наличие и работоспособность M3 Expressive API именно в CMP 1.13 — `MaterialExpressiveTheme`, `MotionScheme.expressive()` — требует проверки в spike**, не считать фактом; fallback — токены/`design-tokens.json`). Шрифты: для `ru` основной — **Roboto Flex** (OFL, кириллица); Google Sans Flex `gflex_variable.ttf` из PixelPlayer **не содержит кириллицы** (установлено в ADR-0003, повторно не проверять) — для русского интерфейса не использовать как основной. Это позволяет делать общие KMP-модули под Android и JVM-desktop.

---

## 2. Архитектура форка

```
┌──────────────────────────── Linux (Fedora 45, niri/Wayland) ────────────────────────────┐
│  Ponify (форк Rustify: Compose Desktop + Rust core)      ponify-fetcher (Go)       │
│  ├─ UI: Compose Material3 Expressive (общие токены с Pixel)     ├─ qBittorrent Web API   │
│  ├─ локальная библиотека ~/Music/Ponify (сканер + lofty)       ├─ yt-dlp / slskd        │
│  ├─ spotik-core (KMP: API/HLC/редьюсер/outbox/SQLite) ◄──┐      └─ пишет файлы в библиотеку│
│  ├─ плеер: Rust core (Symphonia+cpal, + Opus) + MPRIS     │            ▲                  │
│  └─ Systemd user units: ponify-sync.timer, ponify-fetcher.timer (headless)                      │
└──────────────────────────────┬────────────────────────────┴────────────────────────────┘
                               │ HTTPS + Bearer: https://player.r4r1ty.fun
                               ▼
            glebprod: Caddy :443 → 127.0.0.1:18080 → rootless Docker
                       ponify-syncd (Go + SQLite; Tailscale не обязателен)
                               ▲
┌──────────────────────────────┴────────────────────────────────────────────────────────┐
│  Android Pixel: PixelPlayer-fork (fun.r4r1ty.ponify)                                  │
│  ├─ тот же KMP spotik-core (Android target) + WorkManager/foreground sync             │
│  ├─ общие токены spotik-design (Compose)                                              │
│  └─ встроенная докачка в APK (HTTP/YouTube/торренты)                                   │
└────────────────────────────────────────────────────────────────────────────────────────┘
```

Принцип: сервер хранит только манифест/op-log; аудио — локально; докачка — рецепты `source`/`alt_sources`: на Linux через внешний `ponify-fetcher`, на Android — встроенный загрузчик в APK (Termux не используется). Публичный HTTPS `https://player.r4r1ty.fun` (Caddy на `glebprod`, rootless Docker `deploy`, порт `127.0.0.1:18080→8787`); Tailscale не обязателен (опционально для локальных/Tailscale-стендов).

---

## 3. Что переиспользуем в Rustify, что добавляем, что меняем

### 3.1. Переиспользуем без переписывания

| Область | Файлы/модули Rustify | Замечание |
|---|---|---|
| Локальный сканер | `sharedUi/src/commonMain/kotlin/com/varuna/rustify/bridge/FileTreeMusicScanner.kt`, `LocalLibrary.kt`; `shared/src/commonMain/kotlin/com/varuna/rustify/bridge/LocalFolders.kt`, `LocalTags.kt`; Rust `core_engine/src/matcher/local.rs` | Обход реальных папок, теги `lofty` (title/artist/album/ISRC/year/track/disc), обложки, кэш `local_music_cache.json`; dot-папки пропускаются (`walk`: `name.startsWith(".")`) — удобно для `.spotik/*.m3u8`; ISRC уже читается |
| M3U | `shared/src/commonMain/kotlin/com/varuna/rustify/bridge/M3u.kt` (+ `M3uTest.kt`) | `parse/resolve/write`, абсолютные пути; добавить генератор `spotik/m3u` (наборы liked_newest/liked_oldest/top_2026) рядом |
| Аудио | `core_engine/src/engine/*` (`decode.rs`, cpal); `core_engine/Cargo.toml` features `desktop-audio` | FLAC/MP3/AAC/ALAC/Vorbis/WAV есть; **Opus добавить** (см. §8.1) |
| MPRIS/медиа-клавиши | Rust `core_engine/src/media_controls.rs` (`souvlaki`, feature `media-controls`), `desktopApp/.../MediaKeys.kt`, `Shortcuts.kt` | Сейчас `dbus_name: "rustify"` (`media_controls.rs:158-159`) → `org.mpris.MediaPlayer2.rustify`; на P0 переименовать в `org.mpris.MediaPlayer2.<spotik-id>` и проверить `playerctl -l`/metadata на niri |
| Secret Service | Rust `core_engine/src/secrets.rs` (`keyring`, feature `secure-store`; `SERVICE = "com.varuna.rustify"` → сменить на id форка) | Токен Ponify — отдельная запись (см. §5.3), не в SQLite; fallback при отсутствии Secret Service — token-file 0600 |
| HTTP/TLS | Rust `reqwest 0.12.7` (`rustls-tls`) в `core_engine`; Kotlin Ktor 3.6.3 (`shared`) | Для `spotik-core` — Ktor OkHttp; если синк уходит в Rust — reqwest |
| Загрузки/внешние CLI | `sharedUi/src/desktopMain/kotlin/com/varuna/rustify/audio/DesktopCustomDownloads.kt` (`ProcessBuilder yt-dlp`), `EngineDownloads.kt` | Образец для запуска `ponify-fetcher`; внешние инструменты допустимы |
| Синк-паттерны | `sharedUi/.../sync/DriveSync.kt`, `RustifyBackup.kt`, `ui/screens/DriveSyncSection.kt` | Не наш протокол (JSON union+LWW), но годятся UI-статусы/ошибки; Ponify-редьюсер пишем по `docs/protocol.md` |
| Оболочка desktop | `desktopApp/.../Main.kt`, `DesktopAppShell.kt`, `SingleInstance.kt`, трей, `AppDirs` (`~/.local/share/rustify`) | Сменить имя/ID форка; скрыть чужие разделы |
| Тесты | 147 Kotlin-тест-файлов, тесты в 158 Rust-файлах | Запуск: `./gradlew -Prustify.desktop=true :sharedUi:desktopTest`, `:shared:desktopTest`, `cargo test --manifest-path core_engine/Cargo.toml` |

### 3.2. Новые модули/файлы

```
spotik-core/                                  # НОВЫЙ KMP-модуль (Android + jvm("desktop"))
  src/commonMain/kotlin/fun/r4r1ty/spotik/core/
    models.kt                                 # Track, Op, Set, Alias, Snapshot (строго по protocol.md)
    hlc.kt                                    # HLC 24-символьный UTC-мс, next = max(now, last+1ms), skew ≤5m
    reducer.kt                                # детерминированный редьюсер (per-field LWW (ts,device_id,op_id), aliases, alt_sources)
    api.kt                                    # Ktor client: /healthz (protocol 1/2), /v1/time, /v1/ops POST/GET, /v1/snapshot?include_deleted=1, Bearer, ошибки 429/Retry-After, ignoreUnknownKeys
    store.kt                                  # интерфейс + Room/SQLDelight реализация (ponify.sqlite)
    sync.kt                                   # цикл синка (шаги 1–8 ARCHITECTURE §4.5), mutex/flock, retry/backoff
    scanner_diff.kt                           # diff local_tracks ↔ tracks; ops add/update/delete; trash-исключения
    m3u.kt                                    # liked_newest/liked_oldest/top_2026, абсолютные пути, tmp+rename
    fetcher.kt                                # запись wanted + запуск наружного ponify-fetcher
  src/androidMain/...                         # Android-драйвер (context/db path/WorkManager-вызовы) для PixelPlayer
  src/desktopMain/...                         # JVM-драйвер (XDG paths, lock-файл, ProcessBuilder)
  src/commonTest/...                          # тест-векторы docs/protocol-test-vectors.json, HLC, reducer, M3U, path validation
  src/desktopMain/kotlin/.../SpotikSyncCli.kt  # headless `main` для systemd; запуск см. §5.4 (в jpackage runtime нет `bin/java`)
spotik-design/                                # НОВЫЙ KMP-модуль (Android + jvm("desktop")), либо общий design-tokens.json (fallback)
  commonMain/.../SpotikTheme.kt               # ColorScheme/Shapes/Typography; MotionScheme.expressive() — если API CMP 1.13 подтверждён в spike
  commonMain/.../Tokens.kt                    # радиусы 4/8/12/16/20/28/32/48, spacing 4/8/12/16/24, motion; единые токены формы/цвета/типографики
  desktopMain/.../LinuxColorScheme.kt         # генерация схемы из обложки/matugen/акцента/seed (HCT, expressive variant)

sharedUi/src/commonMain/kotlin/com/varuna/rustify/ui/spotik/   # UI Ponify
  SpotikSyncScreen.kt, SpotikSyncChip.kt, SpotikSettingsSection.kt, SpotikDownloadsScreen.kt, SpotikLibraryScreen.kt
  spotik/SpotikController.kt, SpotikState.kt

sharedUi/src/desktopMain/kotlin/com/varuna/rustify/spotik/
  DesktopSpotikBridge.kt                      # путь БД, ключи, ProcessBuilder ponify-fetcher, systemd-подсказки

sharedUi/src/commonMain/kotlin/com/varuna/rustify/sync/SpotikSync.kt   # адаптер spotik-core → Compose state (если не общий KMP)
```

Также патчим:
- `settings.gradle.kts` — `include(":spotik-core", ":spotik-design")` (или один общий `:spotik-core` с пакетом design);
- `gradle/libs.versions.toml` — только нужные версии (Room 2.8.5 / SQLDelight, KSP, Material Symbols font asset, OFL-шрифт);
- `sharedUi/.../theme/Theme.kt`, `Color.kt`, `Type.kt`, `Look.kt` — M3E-тема (см. §6);
- `RustifyApp.kt`, `AppShell.kt`, `DesktopAppShell.kt` — стартовый экран Ponify/Library, скрытие Spotify/YouTube/Drive/AI/подкастов/радио на desktop (feature-флаг `spotikMode = true`), пункт настроек «Ponify»;
- `FileTreeMusicScanner.kt`/`LocalLibrary.kt` — вызов `SpotikController.onScanFinished(...)`, скрытие/замена локальных плейлистов на Ponify-плейлисты (или сосуществование);
- `desktopApp/.../Main.kt` — режим `--ponify-sync` (до создания окна/Compose) или отдельный launcher; проверка единственности; P0-отключения из §3.4;
- `desktopApp/build.gradle.kts` — имя пакета/приложения/иконка/desktop-файл Ponify, зависимости модулей; сборка с `-Prustify.loginHelper=false` (без `desktopApp/login`/WebKitGTK, §3.4).

### 3.3. Что скрываем/выключаем (не удаляя глубоко)

Spotify/YouTube-вход, радио, подкасты, Drive-синк, DJ/AI, Jam, Wear, веб-сервер, апстрим-обновления, отчёты об ошибках в апстрим, MCP-эндпоинт, `rustify://` и `rustify-server` — не нужны Linux-плееру. В первом этапе:
- `AppShell`/`DesktopAppShell`: стартовый экран — Ponify-библиотека (Любимые/Альбомы/Треки/Артисты), в настройках убрать пункты Spotify/YouTube/Drive/радио/подкастов/AI/Updates/MCP/ServerLink (проверить `SettingsSlot`, `SettingsLocalMusicSections.kt`, `DesktopSettingsSections.kt`, `SettingsRoot.kt`);
- вызовы сети к Spotify/YouTube не инициировать (локальный режим Rustify уже работает без аккаунтов — README);
- `desktopApp/login` (Spotify WebView) исключается существующим флагом `-Prustify.loginHelper=false`: сборка без `rustify-login`, без зависимости от `libwebkit2gtk-4.1-dev`/`libgtk-3-dev` (проверить в spike; при необходимости оставить флаг включённым);
- глубокое удаление 100+ тыс. строк — отдельной задачей после MVP, чтобы не ломать апстрим-ребейзы.

### 3.4. P0: ребрендинг и отключение апстрим-интеграций (`spotikMode = true`)

Обязательные патчи **до** первого запуска форка — иначе приложение продолжает ходить на GitHub/апстрим, отдаёт чужие идентификаторы и поднимает лишние сервисы:

| Что | Факт в Rustify `v6.1.2-beta` | Что сделать в форке |
|---|---|---|
| Апдейтер desktop | `sharedUi/src/desktopMain/kotlin/com/varuna/rustify/ui/DesktopUpdate.kt`: `OWNER = "PabloSoage"`, `REPO = "Rustify"`, `LATEST_API`/`RELEASES_API = "https://api.github.com/repos/PabloSoage/Rustify/..."`, `RELEASES_PAGE`; вызовы в `DesktopSettingsSections.kt` (`DesktopUpdatesSection`, `DesktopUpdateAction`, проверка на старте/кнопке) | Полностью отключить в `spotikMode`: не вызывать `DesktopUpdate.check`/`download`/`open`, убрать пункты «Updates»/действие; константы апстрима удалить/переопределить; тест-мок: **нет запросов к `api.github.com/repos/PabloSoage/*`** и `github.com/PabloSoage/Rustify/*` |
| Апдейтер Android-модуля | `app/src/main/java/com/varuna/rustify/update/AppUpdate.kt`: те же `OWNER/REPO`, `api.github.com/repos/PabloSoage/Rustify/*`, `RELEASES_PAGE` (модуль `:app` всё равно конфигурируется/собирается) | Отключить/перебрендить; для desktop-сборки не запускать проверки; в тестах — отсутствие обращений к апстрим-URL |
| Отчёт об ошибках | `sharedUi/src/commonMain/kotlin/com/varuna/rustify/util/ProblemReport.kt`: `NEW_ISSUE = "https://github.com/PabloSoage/Rustify/issues/new"`; экран `ReportProblem.kt` | Скрыть пункт «Report problem» в `spotikMode` или переключить на свой репозиторий; не открывать апстрим-URL |
| Модель распознавания/voice | `core_engine/src/voice/mod.rs`: `MODEL_URLS` содержит `https://github.com/PabloSoage/Rustify/releases/download/v6.1.0-beta/scnet.int8.onnx` (и HuggingFace) | Отключить voice/AI-фичи в `spotikMode`, не вызывать `fetch_model` (иначе скачивание с апстрим-GitHub); удалить/заменить URL |
| MPRIS-имя | `core_engine/src/media_controls.rs:156-159`: `dbus_name: "rustify"` → `org.mpris.MediaPlayer2.rustify` | Заменить на `spotik`/`fun.r4r1ty.ponify` (например `dbus_name: "fun.r4r1ty.ponify"`), проверить `playerctl -l`; тест на отсутствие `org.mpris.MediaPlayer2.rustify` |
| Secret Service | `core_engine/src/secrets.rs:14`: `SERVICE = "com.varuna.rustify"` (`Entry::new(SERVICE, key)` — в Secret Service это атрибуты `service` + `username`) | Сменить `SERVICE` на `fun.r4r1ty.ponify`/`spotik`; запись Ponify — `service=<id>`, `username=<device_id>` (не `account`); ключи апстрима не читать/не мигрировать |
| `rustify://` | `sharedUi/src/desktopMain/kotlin/com/varuna/rustify/ui/UrlScheme.kt`, `DesktopLinks.kt`, `LinkTargets.kt`, `SingleInstance.kt`, `desktopApp/.../Main.kt` (регистрация схемы и обработка ссылок) | Не регистрировать `rustify://` и не обрабатывать апстрим-ссылки в `spotikMode` (или переименовать схему в свою, если нужна); убрать `registerIfNeeded()`/`DesktopLinks.offer` для `rustify://` |
| Loopback MCP | `sharedUi/src/desktopMain/kotlin/com/varuna/rustify/mcp/DesktopMcp.kt` (порт 39517, `mcp.endpoint`), `Main.kt` (`--mcp`, `DesktopMcp.install/apply/stop`), `DesktopMcpSection()` | Не устанавливать/не запускать MCP в `spotikMode` (порт не открывать, `--mcp` не обслуживать), скрыть раздел настроек |
| `rustify-server` | `sharedUi/.../sync/ServerLink.kt`, `ui/screens/ServerLinkSection.kt`, `SettingsRoot.kt` (`ServerLinkSection`), `server/` | Скрыть/отключить `ServerLinkSection` и серверный контур в `spotikMode` (не строить `rustify-server`, не показывать «Link my Rustify server») |
| `desktopApp/login` | `desktopApp/login/` (Spotify WebView; `rust-version = "1.92"`), `desktopApp/build.gradle.kts:169-205` | Собирать с `-Prustify.loginHelper=false`; зависимости `webkit2gtk4.1-devel`/`gtk3-devel` не нужны (проверить) |
| Идентификаторы | `app` `namespace/applicationId = com.varuna.rustify`; `packageName = "Rustify"`; иконки/desktop `rustify.desktop`; `AppDirs` `~/.local/share/rustify`; `SharedPreferences`/ключи `com.varuna.rustify` (desktop — `DesktopStores`/`AppDirs.data`) | Переименовать в `fun.r4r1ty.ponify` / `Ponify` (app-id, desktop-файл, иконка, данные `~/.local/share/ponify` или app-id, `SERVICE`, MPRIS); пользовательские данные апстрима не смешивать; тест grep по запрещённым строкам `PabloSoage/Rustify`, `com.varuna.rustify`, `org.mpris.MediaPlayer2.rustify`, `rustify://` |

Дополнительно проверить `grep -R "PabloSoage\\|api.github.com\\|com.varuna.rustify\\|MediaPlayer2.rustify\\|rustify://"` по форку: остатки допустимы только в `LICENSE`/истории/тестах, не в рантайм-путях и UI.

---

## 4. Модель данных и локальное хранилище

### 4.1. `ponify.sqlite`

Файл: `$XDG_DATA_HOME/<app-id>/spotik/ponify.sqlite` (у Rustify сейчас `~/.local/share/rustify`; после ребрендинга — свой каталог; путь берётся из `AppDirs.data` + `/spotik/`). Режим WAL, `busy_timeout=5000`, все изменения — в транзакциях; конкурентный доступ GUI и CLI — через файловый lock `~/.local/state/ponify/sync.lock` (`flock`) + SQLite busy_timeout.

Схема — та же, что в `docs/linthra-integration.md` §4.4, **без Android-специфичных таблиц** (нет `storage_actions`, нет `volume`/SAF/MediaStore):

```sql
CREATE TABLE local_tracks (
  rel_path TEXT PRIMARY KEY, track_id TEXT, abs_path TEXT NOT NULL,
  size_bytes INTEGER NOT NULL, mtime_ms INTEGER NOT NULL, sha256 TEXT,
  format TEXT, duration_ms INTEGER, updated_at TEXT NOT NULL
);
CREATE TABLE outbox_ops (
  op_id TEXT PRIMARY KEY, track_id TEXT NOT NULL, ts_hlc TEXT NOT NULL,
  payload TEXT NOT NULL, created_at TEXT NOT NULL, sent_at TEXT
);
CREATE TABLE sync_state (key TEXT PRIMARY KEY, value TEXT NOT NULL); -- cursor,last_sync_at,last_error,hlc_max,last_ts
CREATE TABLE tracks (
  track_id TEXT PRIMARY KEY, path TEXT, deleted INTEGER NOT NULL DEFAULT 0,
  updated_ts TEXT, updated_by TEXT, isrc TEXT, title TEXT, artists_json TEXT,
  album TEXT, duration_ms INTEGER, size_bytes INTEGER, sha256 TEXT, format TEXT,
  source_json TEXT, payload TEXT NOT NULL
);
CREATE TABLE wanted (
  track_id TEXT PRIMARY KEY, rel_path TEXT NOT NULL, state TEXT NOT NULL,
  recipe_json TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, next_at TEXT, last_error TEXT
);
CREATE TABLE trash_index (
  rel_path TEXT PRIMARY KEY, track_id TEXT NOT NULL, trash_path TEXT,
  state TEXT NOT NULL DEFAULT 'trashed', trashed_at TEXT NOT NULL,
  expires_at TEXT NOT NULL, restored_at TEXT
);
```

Правила (сверено с `docs/protocol.md`):
- **Первый синк:** `GET /v1/snapshot?include_deleted=1` (сохранить **все** треки, включая tombstone: `deleted=1`, `deleted_at`, полный `payload`, в таблицу `tracks`), курсор = `seq` снимка записать в `sync_state.cursor` в той же транзакции; **только после этого** запускать локальный `scanner_diff`/outbox, затем инкрементально `GET /v1/ops?since=cursor`. Без `include_deleted=1` клиент с локальными файлами не увидит tombstone и при скане создаст `add`, воскресив удалённый трек. Снимок должен применяться до первого скана и до отправки любых локальных `add` (в т.ч. при пустой локальной БД с уже лежащими файлами в `~/Music/Ponify`).
- **Tombstone-защита:** известный `deleted=true` (из снимка или ops) **запрещает автоматический `add`/`restore`** в `scanner_diff`: если локальный файл найден, а `track_id`/ISRC/`rel_path` уже есть в `tracks` с `deleted=1`, клиент **не** генерирует `add` — файл остаётся в `trash/` (переносится туда) или не индексируется; `restore` создаёт только явное действие пользователя (op `restore` или локальный сценарий после него). Тест: «сервер удалил трек → у нового клиента файл уже лежит в `~/Music/Ponify` при первом синке → после `snapshot?include_deleted=1` и скана `add` не появляется, файл в `trash/`».
- **`contexts` — LWW всего массива, не union:** сервер (`server/internal/protocol/reduce.go:178-180`) хранит `contexts` как обычное поле трека по тройке `(ts, device_id, op_id)`; union+sort применяется только к `contexts` внутри `aliases` при слиянии алиасов (`reduce.go:142-164`), не к `tracks.contexts`. Клиент для лайка/анлайка делает **read-modify-write**: после pull берёт актуальный `tracks.contexts` (из локального материализованного канона), добавляет/убирает тег, сортирует/дедуплицирует и отправляет новый массив целиком в `update{contexts:[...]}` с новым HLC. Конкурентные офлайн-лайки двух устройств разрешаются LWW: побеждает операция с максимальной `(ts, device_id, op_id)` целиком для массива, тег проигравшего может потеряться — это ограничение v1; изменение протокола на per-context op (`contexts_add`/`contexts_remove` или отдельные op-типы) — **отдельное решение/изменение протокола**, не в этом форке по умолчанию. Тест-кейс на конкурентный лайк обязателен (см. §11): два клиента офлайн меняют `contexts` одного трека → после обмена LWW-массив последнего, `aliases[].contexts` при этом union.
- **`429 rate_limited` + `Retry-After`:** клиент читает `Retry-After` (секунды ≥1), ждёт `max(Retry-After,1s)+jitter`, без немедленного цикла; `429` обрабатывается раньше `401/403` (на неавторизованном IP-бакете он может прийти с неверным токеном); лимиты: неавторизованный bucket 60 req/min burst 20 (общий для `/healthz`, `/v1/time`, неверных токенов), авторизованный 300 req/min burst 60 на `device_id`; `401/403` — без ретрая, `400` — не повторять вслепую, `413` — уменьшить батч, `5xx`/сеть — backoff.
- **Версия протокола и `album_completion`:** `GET /healthz` v2 добавляет `"protocol": 2` (у v1 поля нет → `1`); поле `album_completion` отправлять только при `protocol >= 2` (v1-сервер отвечает `400 invalid_op` на неизвестное поле). На v1-fallback «Альбомы» строятся только по уже импортированным трекам (1745 каталога), не-лайкнутые треки полного альбома требуют серверной задачи **T2 v2 / `import-album-completion`** (v1 `import-catalog` не принимает `album_artist/track_no/path/format/size_bytes/sha256/source/alt_sources/album_completion` и требует ISRC); до T2 v2 такие треки — «нет в манифесте»/`needs_manual`. В v2 `album_completion.album_artist` — строка или `null`, не обязан совпадать с `track.album_artist` (у лайкнутых из `catalog.jsonl` он `null`; у сборников — канонический artist); группировка при наличии поля — `(album_completion.album_artist ?: artists[0], album_completion.album)`, иначе `(album_artist ?: artists[0], album)`. v1-клиент обязан игнорировать неизвестное поле в ответах (`ignoreUnknownKeys = true`); `docs/protocol-test-vectors-v2.json` создаётся в T2 v2.
- Победитель по каждому полю — `max(ts, device_id, op_id)`; `ts` — 24-символьный UTC-мс HLC; клиент берёт время из `GET /v1/time`; `next_ts = max(now_utc, last_ts + 1ms)`; сервер режет будущее >5 минут.
- `outbox_ops`: скан → diff → `add`/`update`/`delete`; `POST /v1/ops` батчами ≤500/≤1 МиБ; при успехе `sent_at`; повтор с backoff; `op_id` уникален.
- `payload` — канонический JSON `set` (`add`/`update`/`delete`/`restore`); `add` требует непустой `title`; `path` — POSIX-относительный, NFC, без `..`, сегменты ≤255 байт; проверять на клиенте до отправки.
- `trash_index`: `deleted=true` с сервера → файл **перемещается** в `trash/` (не `rm`), запись в `trash_index`, исходный путь удаляется из `local_tracks`; `restore` → обратно из `trash/` или в `wanted`; чистка старше 30 дней в sync/CLI. **`trash/` строго вне корня библиотеки:** `AppDirs.data/ponify/trash/` (обычно `~/.local/share/<app-id>/spotik/trash/`); `~/Music/Ponify` не содержит `trash`. `scanner_diff` явно игнорирует всё вне `library_root` и `trash/`; тест «trash не порождает `add`».
- Локальный файл пропал, но трек активен и был локально → `wanted(pending)`; трек никогда не был скачан → `wanted(pending)`.
- M3U не внутри `local_tracks`; генерируются после sync/скана в `~/Music/Ponify/.ponify/playlists/{liked_newest,liked_oldest,top_2026}.m3u8` (dot-каталог пропускается сканером Rustify `FileWalk`; проверить, что Flutter/иные сканеры его тоже игнорируют) — либо в `AppDirs.data/ponify/playlists/`; абсолютные пути `~/Music/Ponify/<rel>`, UTF-8, `#EXTM3U`, `#EXTINF:<sec>,<artist> - <title>`, запись tmp+rename. Внешние плееры и Rustify M3U-импорт читают абсолютные пути.
- Путь библиотеки по умолчанию `~/Music/Ponify` (реальный `$HOME`, не `~`); корень настраивается в UI и хранится в настройках приложения/`sync_state` (`library_root`).

### 4.2. Маппинг path ↔ track_id ↔ локальный трек

- Первичный ключ — `rel_path` из манифеста (фетчер/beets кладут `$albumartist/$album/$track $title.flac`); `rel_path = relativize(library_root, abs_path)`.
- Дополнительно: теги ISRC из `lofty` (Rust `LocalTags.isrc` уже есть в `FileTreeMusicScanner`), сопоставление с `trk_<ISRC>`; резерв — `size_bytes` + `duration_ms` ±2–3 с + title/artist/album; `sha256` — лениво (при конфликте/после фетчера).
- Переименование: diff `local_tracks` по `track_id`/ISRC → `outbox` `update{path}`; новый файл без совпадения — `add` (если нет в `tracks` — генерируем `trk_<ISRC>` или `trk_<ulid>`), **кроме известного tombstone**: если совпадение по `rel_path`/ISRC/`track_id` указывает на `tracks.deleted=1`, автоматический `add`/`restore` запрещён (см. §4.1), файл уходит в `trash/`; явное удаление пользователем через UI → `delete` (tombstone) после подтверждения/grace-периода, затем trash.
- В `LocalLibrary` локальный id трека имеет вид `local:<file-uri>`; для UI-связки хранить `abs_path` и сопоставлять `pathOf(trackId)` (M3u.kt уже умеет `file://` на desktop). Для «Любимых песен» использовать `tracks.contexts` (`liked`) с LWW-семантикой массива и read-modify-write (§4.1/§7); «Альбомы» — существующие экраны Rustify (`LibraryLocalMusic`/`AlbumScreen`), наполнять из `tracks`/локального скана.

---

## 5. Синхронизация (`spotik-core`)

### 5.1. Общий KMP-модуль (рекомендуется)

`spotik-core` — Kotlin Multiplatform, таргеты `androidLibrary` (для PixelPlayer) и `jvm("desktop")` (для Rustify), как `:shared` в Rustify (`com.android.kotlin.multiplatform.library` + `kotlin("multiplatform")`, JDK 21). Зависимости: Ktor client core + OkHttp engine, kotlinx-serialization-json, coroutines, KSP + **Room 2.8.5 KMP** (`room-runtime`, `sqlite-bundled`) — те же версии уже в PixelPlayer (Room 2.8.5, Ktor 3.6.3, OkHttp 5.5.1). Если Room KMP на JVM-desktop даст проблемы в spike — запасной вариант SQLDelight 2.x (Android+JVM) или Rust `rusqlite` + JNI; протокол и тест-векторы от выбора БД не зависят.

Публичный API для UI (Kotlin):
```
class SpotikEngine(config: SpotikConfig, store: SpotikStore) {
  suspend fun syncNow(): SyncReport
  fun status(): Flow<SpotikStatus>          // lastSync, cursor, pendingOutbox, missing, needsManual, error
  fun onLibraryScanned(files: List<LocalFileInfo>)  // scanner_diff → outbox
  suspend fun triggerFetcher(only: String? = null): FetcherResult
  fun regeneratePlaylists(root: String)
  fun exportPlaylists(): List<PlaylistFile>
}
```
Тесты `commonTest`/`desktopTest`: все кейсы `docs/protocol-test-vectors.json` (`add_creates_track`, `field_lww_by_ts`, `tie_break_device_then_op_id`, `delete_tombstone`, `restore_after_delete`, `merge_aliases_and_alt_sources`, `add_after_delete_resurrects`, `merge_duplicate_alias_in_one_op`), HLC-монотонность и кламп, валидация `path`/`aliases`/`alt_sources`, outbox-идемпотентность, `scanner_diff`/trash, M3U, **`contexts` как LWW всего массива + read-modify-write и конкурентный лайк двух устройств** (отдельный тест-кейс; вектор `concurrent_contexts_lww` добавить в `docs/protocol-test-vectors.json`/`v2` отдельной задачей с T9/T13, не блокирует описание семантики). Те же векторы прогоняются в Android-таргете PixelPlayer (`testDebugUnitTest`) — одна логика на двух устройствах.

### 5.2. Цикл синка (как ARCHITECTURE §4.5)

1. Взять lock (`flock` на `~/.local/state/ponify/sync.lock`; в Android — mutex).
2. Проверить сеть/токен; `429 rate_limited` — уважать `Retry-After` и обрабатывать раньше `401/403` (см. §4.1); при `401/403` — статус `unauthorized`/`token_revoked` (без ретраев).
3. `GET /v1/time` → синхронизировать HLC (UTC-мс).
4. **Первый синк (обязательно до локального diff и до отправки `add`):** если `sync_state.cursor` пуст/нет — `GET /v1/snapshot?include_deleted=1` → записать все треки (включая tombstone `deleted=1`, `deleted_at`, `payload`) в `tracks` и `cursor = snapshot.seq` в `sync_state` одной транзакцией. Если локальная библиотека уже содержит файлы, они ещё не сканировались/не отправлялись; сканировать после снимка.
5. Локальный diff (`scanner_diff`) → `outbox_ops` (`add`/`update`/`delete`), не отправляя ops с будущим `ts` >5 мин; для известного tombstone (`tracks.deleted=1`) **не** создавать автоматический `add`/`restore` — файл переносится в `trash/`/не индексируется (только явный `restore` от пользователя).
6. `POST /v1/ops` батчами ≤500/≤1 МиБ → `sent_at`; частичные дубли допустимы (`duplicates`).
7. `GET /v1/ops?since=cursor&limit=500` в цикле, применить редьюсером к `tracks` (включая `contexts` как LWW всего массива), обновить `cursor` в той же транзакции; если пришли новые ops — повторить pull.
8. Для активных `tracks` без локального файла → `wanted(pending)`; `deleted` → файл в `trash/` (30 дней) и `wanted` очистить; `restore` → вернуть из `trash/` (или `wanted`).
9. Перегенерировать M3U и уведомить UI/обновить библиотеку Rustify (кэш `local_music_cache.json` / перезагрузка `LocalLibrary`); поставить `ponify-fetcher` (или пометить `needs_manual` для slskd/manual).
10. Офлайн: outbox копится, повтор при появлении сети; `op_id` защищает от дублей.

### 5.3. Конфиг, токен, device_id

- `device_id` (например `linux-laptop`) и `base_url` — по умолчанию только **HTTPS `https://player.r4r1ty.fun`** (Caddy на `glebprod`, rootless Docker; Bearer; локальный/Tailscale-стенд — отдельная опция, тоже только HTTPS) — в настройках Rustify (`prefs`/`KeyValueStore`) и в `~/.config/ponify/config.json` (0644) для CLI: `base_url`, `device_id`, `library_root`, `wanted_path`, `log_path`; **токен в конфиге не хранится**.
- Токен: в GUI — Secret Service через `keyring` (Rust `secrets.rs`; `Entry::new(service, username)` → в Secret Service атрибуты **`service` и `username`**, не `account`; сменить `SERVICE` с `com.varuna.rustify` на id форка); запись Ponify: `service=fun.r4r1ty.ponify`, `username=<device_id>`. Если Secret Service недоступен (niri без gnome-keyring/KWallet или сервис не запущен) — GUI показывает понятную ошибку «хранилище секретов недоступно» и предлагает **fallback: token-file `~/.config/ponify/token` (0600)** (пользователь создаёт вручную или кнопка «Экспорт токена для CLI» в приложении с `chmod 0600`), либо хранит токен только в памяти до конца сессии — **никогда** не пишет токен в `ponify.sqlite`, конфиг или логи. Для headless CLI основной путь — `--token-file ~/.config/ponify/token` (0600); опционально — чтение Secret Service (`secret-tool lookup service fun.r4r1ty.ponify username <device_id>`), но не полагаться на случайный ключ. Токен не передаётся аргументом CLI и не пишется в логи. Тесты: (а) keyring недоступен → fallback/ошибка, токен не в БД/конфиге/логах; (б) `secret-tool`/`keyring` с атрибутами `service`+`username`.
- UI настроек: сервер URL, device_id, токен (PasswordField), «Проверить соединение» (`GET /healthz` — версия/`protocol 1|2`, `GET /v1/time`), «Автосинк», «Скачивать отсутствующие», папка библиотеки, кнопки «Синк»/«Докачать», показ `last sync`, `cursor/seq`, `pending outbox`, `missing`, `needs_manual`, ошибка/`rateLimitedUntil` (masked).

### 5.4. Фоновая синхронизация на Linux

- **Headless CLI — важное ограничение jpackage:** в runtime-образе Rustify **нет `bin/java`** (`desktopApp/build.gradle.kts`, задача `createRuntimeImage`: JDK-шный `java` копируется только на время `-Xshare:dump` и затем удаляется; образ предназначен для встроенного JVM-лаунчера). Поэтому запускать `SpotikSyncCli` как `java -cp` из app-image нельзя. Варианты (проверить в spike, выбрать один):
  1. **Лаунчер app-image с режимом `--ponify-sync`:** `Main.kt` до `application { ... }` проверяет аргумент и выполняет headless-синк без окна/Compose (использует встроенный в launcher JVM; single-instance/lock не должен конфликтовать с GUI); systemd `ExecStart=<app>/bin/spotik --ponify-sync --config ... --token-file ...`. Проверить, что в runtime включены модули Ktor/TLS/SQLite: `jdk.crypto.ec`, `java.naming` (DNS), `java.sql`/JDBC (если Room/SQLite-Driver на JVM), при необходимости `java.management` — через `suggestRuntimeModules`/`jdeps` и реальный запуск синка из собранного образа.
  2. **Отдельный jlink-образ / второй jpackage launcher** для `ponify-sync` с `java` Launcher и теми же модулями (`jdk.crypto.ec`, `java.naming`, `java.sql`, …), собираемый из JDK 21; unit ссылается на его `bin/java`/лаунчер.
  3. **Системный JDK 21:** `java -cp /usr/lib/spotik/.../*.jar fun.r4r1ty.ponify.core.SpotikSyncCliKt ...` (требует установленного `java-21-openjdk-headless`; классы — из установленного пакета/fat-jar). Допустимо как fallback, но зависимость от системной Java хуже для RPM.
  `SpotikSyncCli` пишет в ту же `ponify.sqlite` (`sync_state`), единая логика с GUI; открытое окно подхватывает статус. При закрытом окне — опционально `notify-send` (D-Bus/Wayland), без секретов. Альтернатива: Rust-бинарник `ponify-sync` в `core_engine` (reqwest+rusqlite) — если JVM-запуск для фона окажется тяжёлым.
- **systemd user units** (в форке `contrib/systemd/`):
  - `ponify-sync.service` — `Type=oneshot`, `ExecStart=.../ponify-sync --config ... --token-file ...`, `Restart=no`;
  - `ponify-sync.timer` — `OnCalendar=*:0/5`, `Persistent=true`;
  - `ponify-fetcher.service`/`.timer` — `ponify-fetcher sync --wanted ...` каждые 5–10 минут (или `--watch`); сам `ponify-fetcher` держит `flock`.
  Установка: `systemctl --user enable --now ponify-sync.timer ponify-fetcher.timer`; документация в README форка.
- Пока окно открыто: ручная кнопка «Синк», автосинк по таймеру/после скана/на возврате фокуса/старте. На Android — тот же `spotik-core` из PixelPlayer, WorkManager/foreground (вне этого Linux-документа).

---

## 6. Material 3 Expressive и единый стиль с PixelPlayer

### 6.1. Что есть у PixelPlayer (эталон)

- `PixelPlayerTheme` (`app/src/main/java/com/pixel/player/ui/theme/Theme.kt`): `MaterialTheme(colorScheme=..., motionScheme = MotionScheme.expressive(), typography=..., shapes=...)`.
- Dynamic color: `dynamicLightColorScheme(context)` / `dynamicDarkColorScheme(context)` на Android 12+, fallback свои `LightColorScheme`/`DarkColorScheme`; AMOLED-пресет; палитра из текущего трека/обложки (`ColorSchemePair`, `ColorSchemeProcessor`, `SavedTheme`, `ThemePresetColors`).
- Типографика: `gflex_variable.ttf` (Google Sans Flex — **кириллицы нет**, ADR-0003) и `genre_variable.ttf` (Roboto Flex — **кириллица есть**, OFL), запасной системный шрифт (`useSystemFont`); для `ru` на Linux основной — Roboto Flex.
- Компоненты M3E (`MotionScheme.expressive`, формы/кнопки/прогресс и т.д.), `ColorRoles`, иконки/стиль M3.

### 6.2. Что есть в Rustify сейчас (честно)

- `sharedUi/.../theme/Theme.kt`: `RustifyTheme` → `MaterialTheme(colorScheme=darkColorScheme(... hardcoded ...), typography=Typography, shapes=SHAPES)`; только тёмная тема.
- `Color.kt`: `OnAccent #121212`, `DarkSurface #282828`, `DarkSurfaceVariant #3E3E3E`, `LightText #FFF`, `SecondaryText #B3B3B3`.
- `Look.kt`: `AccentColor` (пресеты, системный акцент через `systemAccent()`, цвет обложки `fromCover`, pure black), `AppBackground` `#121212`.
- `Type.kt`: `FontFamily.Default`, один стиль `bodyLarge`; остальные — дефолт Material.
- Нет `MaterialExpressiveTheme`/`MotionScheme.expressive()`, нет light-схемы, dynamic color, Material Symbols, встроенных шрифтов. Наличие и работоспособность M3E-API в Compose Multiplatform 1.13 (**`MaterialExpressiveTheme`, `MotionScheme.expressive()`**) — **не факт, а пункт проверки в spike**; Material3 1.13 в зависимостях есть, но какие именно API/компоненты доступны в CMP-артефакте, проверить компиляцией. Fallback при отсутствии API: обычный `MaterialTheme(colorScheme, shapes, typography)` + собственные expressive-токены/компоненты (формы, wavy progress, motion-кривые) и общий `design-tokens.json` с тестом паритета к PixelPlayer.
- `Type.kt`/`Theme.kt` — маленькие, изолированные файлы: замена темы локальна; но UI-экраны используют `AccentColor`/`AppBackground` напрямую (`sharedUi/.../DesktopSettingsSections.kt`, `FloatingPlayer.kt` и др.) — их надо перевести на `MaterialTheme.colorScheme.*`, иначе светлая тема сломается.

### 6.3. План приведения к единому стилю

1. **Общие токены.** Вынести `spotik-design` (KMP commonMain): `ColorScheme`-роли, `Shapes` (extraSmall 4/8, small 8/12, medium 12/16, large 16/20, extraLarge 24/28/32/48 — уточнить по M3-спеке и PixelPlayer `Shapes`), spacing 4/8/12/16/24, `Typography` (**Roboto Flex OFL — основной для ru**, кириллица гарантирована; Google Sans Flex `gflex_variable.ttf` из PixelPlayer **без кириллицы** (ADR-0003), для русского UI не использовать как основной), motion. `MotionScheme.expressive()`/`MaterialExpressiveTheme` — **только если API подтверждён в spike**; fallback — `design-tokens.json` + эквивалентные Kotlin-файлы + тест паритета значений с PixelPlayer (и собственные expressive-компоненты на базе `MaterialTheme`).
2. **Источники палитры на Linux:** (а) палитра текущей обложки (`CoverAccent.kt` уже есть в Rustify — расширить до полной HCT-схемы `DynamicSchemeVariant.expressive` через `material-color-utilities`-совместимый генератор; проще всего — портировать/вызвать HCT-алгоритм на JVM, либо Rust-крейт `material_colors` в `core_engine` и вернуть роли через JNI); (б) `~/.config/ponify/matugen.properties` (watcher/чтение при старте и смене файла) для палитры из обоев — аналог Monet на Linux; (в) системный акцент (портал/`systemAccent()` Rustify); (г) фиксированный seed Ponify. Режимы: System/Light/Dark/AMOLED + «Из обложки»/«Обои»/«Seed»; кэш схемы по ключу (seed/обложка/вариант).
3. **Тема Rustify:** заменить `RustifyTheme` на обёртку `SpotikTheme(scheme, dark, amoled)` с `MaterialTheme(colorScheme, shapes, typography, motionScheme = …)`; `MotionScheme.expressive()` и `MaterialExpressiveTheme`/экспериментальные M3E-компоненты (`ButtonGroup`, `LoadingIndicator`, expressive FAB/прогресс) — **проверить в spike**, что они есть и компилируются в CMP 1.13; если нет — fallback: стандартный `MaterialTheme` + собственные expressive-токены/компоненты и `design-tokens.json`. В любом случае перевести прямые `AccentColor`/`AppBackground`/`DarkSurface` на `MaterialTheme.colorScheme` (grep по `sharedUi`, `desktopApp`).
4. **Иконки/шрифты:** вместо/в дополнение к `material-icons-extended` (уже есть, 11 000 иконок обрезаются `TrimIcons` в `desktopApp/build.gradle.kts`) — бандл `Material Symbols Rounded`/`Outlined` (variable font, OFL) для навигации и плеера, как на Pixel; **Roboto Flex** (OFL, кириллица) — основной шрифт для ru; Google Sans Flex `gflex_variable.ttf` не содержит кириллицу (ADR-0003) — не использовать для русского как основной; тест наличия кириллических глифов (`fonttools`/`fc-query` или Compose-тест «Но уже/Ёжик» без tofu).
5. **Экраны (MVP):** Библиотека (сегменты/вкладки: Любимые песни, Альбомы, Треки, Артисты — на основе `LibraryLocalMusic`/`AlbumScreen` и новых Ponify-запросов), Now Playing (M3E-стиль: обложка, wavy progress, transport, очередь в bottom sheet), Очередь, Mini-player, Синк/Докачка (статус, ошибки, кнопки `FilledButton`/`OutlinedButton`, chips), Настройки (сервер/токен/устройство/папка/тема/логи). Переиспользовать существующие плеерные контролы Rustify (`EnginePlayerController`, `QueuePlayer`, `TrackScreen`, `MiniPlayer`, `FloatingPlayer`), заменив оформление на общие токены.
6. **Проверка стиля:** golden/screenshot-тесты Compose (`desktopTest` + `grim` на niri) ключевых экранов в light/dark; unit-тест генерации `ColorScheme` из seed/обложки/обоев и контраста (WCAG AA для текста/иконок); сравнение с PixelPlayer-скриншотами по токенам (цвета/формы/типографика/компоненты).

---

## 7. Локальная библиотека, «Любимые песни», «Альбомы», M3U

- **Сканер:** Rustify уже обходит `~/Music/Ponify` (`FileTreeMusicScanner`), читает теги `lofty` (включая ISRC), кэширует по `mtime`, генерирует обложки; пропускает dot-каталоги. После скана: `SpotikController.onLibraryScanned(...)` → `scanner_diff` → outbox (новые/переименованные/исчезнувшие). Рескан запускать после `ponify-fetcher` (кнопка/таймер) и при старте/по кнопке; filesystem-watcher в Rustify нет — добавить простой debounce-watcher на JVM (`WatchService` для `library_root`, событие → через 2–5 с рескан) как задача после MVP.
- **Любимые песни:** канонический признак — `tracks.contexts` содержит `liked`; UI-раздел «Любимые песни» строит список из `tracks` (активные, локально доступные — сверху/с фильтром «только на устройстве»). **Семантика `contexts` в v1 — LWW всего массива на сервере** (`server/internal/protocol/reduce.go:178-180`: обычное поле трека по `(ts, device_id, op_id)`; union+sort — только внутри `aliases` при слиянии алиасов, строки 142-164), **не union на сервере**. Лайк/анлайк в UI — **read-modify-write**: после pull/синка взять актуальный `tracks.contexts` (из локального материализованного канона), смержить/убрать тег, отсортировать+дедуплицировать и отправить новый массив целиком в `update{contexts:[...]}` с новым HLC; при ошибке/конфликте перечитать после pull и применить намерение заново (перед отправкой можно перепроверить `tracks` после короткого pull, если онлайн). Конкурентные офлайн-лайки двух устройств разрешаются LWW: побеждает последняя тройка `(ts, device_id, op_id)`, массив проигравшего теряется — это ограничение v1, зафиксировать в UI-подсказке/README. Если нужны конфликт-свободные лайки — **отдельное решение об изменении протокола** (per-context op: `contexts_add`/`contexts_remove` или отдельные op-типы, v2/векторы, сервер+оба клиента); в текущем плане не делаем. Не хранить liked только в JSON Rustify (`local_favorites` — производный локальный кэш/фильтр, но не источник истины для синка), иначе второй клиент его не увидит. Тест-кейс: два клиента офлайн меняют `contexts` одного трека (A добавляет `liked`, B убирает/меняет другой тег) → после обмена итог = LWW-массив последнего по `(ts, device_id, op_id)`; `aliases[].contexts` при этом объединяются.
- **Альбомы:** группировка `tracks` по `album`/`album_artist` (+ локальные обложки из `FileTreeMusicScanner`); для треков без локального файла — «скачать» (wanted); воспроизведение — существующий движок Rustify по `abs_path` из `local_tracks`/`local:` id (для отсутствующих — disabled/кнопка докачки).
- **M3U:** новый генератор в `spotik-core/m3u.kt` (на базе `M3u.write`/`M3u.pathOf`):
  - `liked_newest.m3u8` — `liked`, сортировка по `added_at`/`updated_at` (по убыванию), только существующие локально;
  - `liked_oldest.m3u8` — обратный порядок;
  - `top_2026.m3u8` — `top_rank` 1–99 (только локальные);
  - пути абсолютные: `~/Music/Ponify/<rel>` (реальный `$HOME`, NFC); без `content://`; tmp+rename; заголовок `#EXTM3U`, `#EXTINF:<duration_sec>,<artist> - <title>`;
  - писать после каждого sync/скана/загрузки; вызывать `notify-send`/лог; M3U-импорт Rustify (`M3u.parse/resolve`) оставить для пользовательских плейлистов.
  - Тест: импорт сгенерированного M3U обратно Rustify и внешним парсером; файлы в dot-каталоге не попадают в сканер.
- **Удаление/trash:** tombstone → move в `AppDirs.data/ponify/trash/<track_id>/<basename>` (сверка размера/при желании sha256), запись `trash_index`, удаление из `LocalLibrary` кэша и рескан; restore → обратно; чистка 30 дней. Ошибка move (нет прав/файл занят) → `last_error`, не терять трек.

---

## 8. Аудио, Opus и докачка

### 8.1. Opus (обязательно закрыть до Go)

Сейчас desktop-движок Rustify (`core_engine/src/engine/decode.rs`) декодирует FLAC/MP3/AAC/ALAC/Vorbis/WAV, а **Opus возвращает `EngineError::Unsupported`** (в комментарии прямо: «No Opus decoder exists in Symphonia… Adding Opus is a libopus binding»). Библиотека Ponify допускает FLAC и Opus (`alt_sources` youtube → opus). Варианты по убыванию предпочтения:
1. Добавить декодер Opus в `core_engine`: `ogg`/`opus`-crate или биндинг `libopus` (`audiopus`/`opus`), регистрация в `decode.rs` и тест «FLAC + Opus play → PCM» на desktop. Нужно проверить наличие крейта/сборки на Fedora (vendored libopus предпочтительнее системного).
2. Если п.1 не укладывается в день: при импорте/докачке конвертировать Opus→FLAC/ALAC через `ffmpeg` (фетчер уже использует ffmpeg) или играть Opus через внешний `ffmpeg`-пайп в PCM — временно, с явной пометкой; но требование «FLAC/Opus» лучше закрыть п.1.
3. Подключить системный libmpv только для Opus/всего аудио — крупнее по объёму; не предпочтительно.
В spike: 20 FLAC + 5 Opus, проверка `playerctl`, MPRIS metadata, `pw-top`/`pactl` (звук идёт), лог.
- **Риск вывода звука (cpal/ALSA → PipeWire):** desktop-движок Rustify выводит через `cpal` 0.15, на Linux это ALSA-устройство (`core_engine/src/engine/output.rs`); на Fedora Workstation звук идёт через PipeWire, и без слоя `pipewire-alsa`/настроенного default ALSA-устройства возможен `DeviceUnavailable`/тишина. В spike проверить `wpctl status`/`aplay -l`, наличие `pipewire-alsa` (RPM) и что Rustify реально звучит на PipeWire; при необходимости — установить `pipewire-alsa`/выбрать устройство или предусмотреть в форке fallback/сообщение об ошибке (не краш).

### 8.2. Докачка (`ponify-fetcher`)

- `ponify-fetcher` остаётся внешним Go-бинарём (см. `ARCHITECTURE.md` §7, `/tmp/opencode/ponify-fetcher` уже собран в исследовании, в репо — `fetcher/`). Устанавливается в `~/.local/bin/ponify-fetcher` (или `/usr/local/bin`), конфиг — `~/.config/ponify/fetcher.json` (qBittorrent URL/секрет — через env/файл 0600, не в логах; slskd, yt-dlp, каталоги `incoming`/`library_root`).
- Из GUI: `DesktopSpotikBridge` → `ProcessBuilder("ponify-fetcher", "sync", "--only", trackId)` (или без `--only`) с захватом stdout/stderr в лог `Ponify` (без секретов); `wanted`-очередь читается/пишется в `ponify.sqlite`/JSON, совместимом с `--wanted`-режимом `ponify-fetcher` (согласовать формат; в `docs/linthra-integration.md` уже описан `--wanted`); по завершении — рескан и M3U. Кнопка «Докачать» в UI доступна всегда (в т.ч. для `needs_manual`: подсветить и открыть каталог/подсказку).
- Фон: `ponify-fetcher.timer` (`OnCalendar=*:0/5` или `--watch`), `flock`; статусы `pending → searching → downloading → verifying → importing → done | needs_manual | failed` (ARCHITECTURE §7) — отображать в `wanted`/UI; после импорта обновлять `local_tracks`/outbox (`add/update` с `path`, `sha256`, `size_bytes`).
- Автономный E2E: скачать 1–2 тестовых трека (yt-dlp или локальный mock-источник), убедиться, что файл попал в `~/Music/Ponify`, скан подхватил, M3U обновился, op `add/update` ушёл на сервер.

---

## 9. Логирование и секреты

- Kotlin/Compose: существующий `Log`/`DesktopLogBook` Rustify + единый тег `Ponify` (или `logger` с тегом); логировать: старт/конец `syncNow` (длительность, статус, cursor, counts — без токена), `scanner_diff` (число файлов/ops), запуск `ponify-fetcher` (команда без секретов, pid, код возврата, длительность), ошибки HTTP (код/тело ≤500 символов, `Authorization` вырезан), переключение темы (источник палитры), действия пользователя («Синк», «Докачка», смена сервера/папки), рескан.
- Rust `core_engine`: `log`/`tracing` по существующему паттерну; ошибки — на уровне error/warn, без `Debug`-печати токенов; `secrets.rs` не логирует значения.
- Секреты **никогда**: bearer-токен, `Authorization`-заголовок, тело токен-эндпоинтов, qBittorrent/slskd пароли, cookies — маскировать `<скрыто>`. В логах только факт наличия, длина, `device_id`, `sha256`-префикс токена (если нужно).
- Лог-файл: `~/.local/state/ponify/app.log` (или лог-вьюер Rustify + файл), ротация; systemd CLI пишет в journald + тот же файл; `SpotikLog` тест: в логе нет синтетического токена.

---

## 10. Сборка и упаковка (Fedora / niri / RPM / Flatpak)

### 10.1. DEPs и команды (после согласия Алексея; ничего не ставим сейчас)

```bash
# Предусловия: JDK 21, Android SDK platform 37.1 + ANDROID_HOME (settings.gradle.kts включает :app/:wear всегда),
# Rust >= 1.92 (у нас 1.96; login helper не собирается при -Prustify.loginHelper=false).
export ANDROID_HOME="$HOME/Android/Sdk"           # или sdk.dir в local.properties
# Если platforms;android-37.1 ещё нет:
# "$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager" "platforms;android-37.1" "build-tools;37.0.0"

# JDK 21 (нужен и PixelPlayer) + нативные зависимости Rustify/Linux (без webkit/gtk при loginHelper=false — проверить)
sudo dnf install java-21-openjdk-devel alsa-lib-devel dbus-devel \
  rpm-build pkgconf-pkg-config clang cmake ninja-build
# pipewire-alsa — если звук через cpal/ALSA не идёт (проверить в spike)

export JAVA_HOME=/usr/lib/jvm/java-21-openjdk
export PATH="$JAVA_HOME/bin:$PATH"

cd <форк-rustify>
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:createDistributable          # app-image: desktopApp/build/compose/binaries/main/app/Rustify
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:packageDistributionForCurrentOS  # .deb/.rpm через jpackage
tools/desktop/make-appimage.sh                                            # AppImage (нужен appimagetool)
# тесты
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :sharedUi:desktopTest :shared:desktopTest
cargo test --locked --manifest-path core_engine/Cargo.toml --features desktop-audio,media-controls,secure-store
# запуск на niri (из app-image)
desktopApp/build/compose/binaries/main/app/Rustify/bin/Rustify > artifacts/linux-run.log 2>&1 &
grim artifacts/linux-screen.png; playerctl -l
```

- Проверить, какой JVM модуль нужен jpackage (`modules("java.prefs","java.net.http","jdk.httpserver")` уже прописан; для синка/БД/TLS добавить при необходимости `jdk.crypto.ec`, `java.naming`, `java.sql` (Room/JDBC), `java.management` и проверить `suggestRuntimeModules`/`jdeps` в `desktopApp/build.gradle.kts`). **В runtime-образе jpackage нет `bin/java`** (`createRuntimeImage` копирует JDK-шный `java` только для `-Xshare:dump` и удаляет) — headless `ponify-sync` запускать лаунчером `--ponify-sync` из app-image, отдельным jlink-образом с `Launcher` или системным JDK 21 (§5.4), не рассчитывать на `java` внутри app-image.
- Сборка с `-Prustify.loginHelper=false` использует существующий флаг Rustify: `desktopApp/login` (Spotify WebView) не собирается, зависимости `webkit2gtk4.1-devel`/`gtk3-devel` не нужны (проверить, что Compose desktop без них собирается; если нет — вернуть `gtk3-devel`). Rust `core_engine` требует Rust >= 1.92 для login-крейта; наш 1.96 подходит.
- RPM устанавливается `sudo dnf install ./rustify-...rpm` (или `rpm -i`), `.desktop`/иконка/`rustify` бинарь; переименовать packageName/desktop/иконку под Ponify (например `ponify-linux`, `fun.r4r1ty.ponify.desktop`, `APPLICATION_ID`/single-instance/URL scheme); проверить, что не конфликтует с PixelPlayer/апстримом. P0-патчи из §3.4 (MPRIS/`SERVICE`/апдейтер/MCP/`rustify://`/ServerLink) обязательны до запуска.
- Wayland: если окно не стартует нативно, проверить `xwayland-satellite`/Skiko-переменные (`SKIKO_RENDER_API` и т.п. на актуальный момент; `GDK_BACKEND` — только для GTK/Flutter-кандидатов, для JVM/Skiko не применять), зафиксировать в логе; падение/фокус/ввод на niri — No-Go по ADR.

### 10.2. Flatpak (после RPM/MVP)

- В апстриме Flatpak-манифеста нет. План: self-hosted манифест в форке (`flatpak/fun.r4r1ty.ponify.yml`), runtime `org.freedesktop.Platform` (текущий стабильный, например 25.08 — уточнить в 2026) + `org.freedesktop.Sdk.Extension.openjdk21`; сборка из исходников требует офлайн-кэша Gradle/Rust-крейтов (сложно) — на первом этапе допустим манифест, упаковывающий собранный jpackage app-image (или RPM-распаковку) как модуль `simple`, либо AppImage как запасной формат. Цель — запуск Ponify в Flatpak-песочнице с доступом к `~/Music` (`--filesystem=xdg-music`) и сетью (`--share=network`), Secret Service через портал/`--talk-name=org.freedesktop.secrets`; проверить доступ к `ponify-fetcher` (в Flatpak внешние CLI хоста недоступны — либо flatpak-spawn, либо докачка только через host-сервис/systemd timer вне песочницы; отразить в UI). Не блокирует Go, если RPM/AppImage работают; отметить в README/ADR.

---

## 11. Тест-план

1. **Kotlin common/JVM (`spotik-core`):** тест-векторы `protocol-test-vectors.json` (все 8 кейсов, сравнение по значению JSON; паритет с Go), HLC/кламп, валидация `path`/aliases/alt_sources/секретных ключей, outbox/idempotency, `scanner_diff` (20 FLAC+5 Opus, переименование, удаление, пропажа файла), trash (не сканируется, restore/purge 30 дней), **первый синк `snapshot?include_deleted=1` до скана/outbox**, **tombstone: известный `deleted=true` не даёт авто-`add`/`restore`; сценарий «сервер удалил трек, у нового клиента файл уже лежит локально при первом синке → не воскресает, файл в trash»**, **`contexts`: LWW всего массива (не union), read-modify-write; конкурентный лайк двух устройств → побеждает последняя тройка `(ts,device_id,op_id)`, `aliases[].contexts` union**, **429/`Retry-After` (без зацикливания, раньше 401/403) + 401/403/400/413/500/дубли** (mock `MockEngine` Ktor), `ignoreUnknownKeys` (v1-клиент читает ответ v2 с `album_completion`), `/healthz` protocol 1/2 и v1-fallback `album_completion` (не-лайкнутые — `needs_manual`/«нет в манифесте»; v2-векторы — после серверной задачи T2 v2), M3U (порядок, абсолютные пути, NFC, atomic).
2. **Rust (`core_engine`):** существующие тесты + Opus/FLAC decode-тест; если синк-часть в Rust — те же векторы и HTTP-тесты; `cargo test --locked`.
3. **Compose desktop:** `:sharedUi:desktopTest`, unit-тесты темы/палитры/контраста, golden-скриншоты ключевых экранов (light/dark/AMOLED); **проверка кириллических глифов** Roboto Flex (`fonttools`/`fc-query` или Compose-рендер «Но уже/Ёжик» без tofu); тест, что `gflex_variable` не выбран основным для ru.
4. **E2E на Linux (скрипт `scripts/linux-e2e.sh`):** поднять локальный `ponify-syncd` на tmp-порту/SQLite; два клиента (`tmp/library-A`, `tmp/library-B`, два device_id `linux-a`/`android-mock` через CLI `ponify-sync`); скан 20 FLAC+5 Opus на A → ops на сервер → sync B (первый синк с `GET /v1/snapshot?include_deleted=1`) → проверить `wanted`/докачку mock-фетчером → файл появился, M3U обновился; удалить трек на A → tombstone → B кладёт файл в trash (вне корня), не возвращает как `add`; **отдельный свежий клиент C с файлом удалённого трека на диске (и пустой БД) после первого синка не воскрешает трек и кладёт файл в trash**; restore; clean DB; 429/Retry-After и ошибки в mock-тестах; **конкурентный `contexts` двух офлайн-клиентов (LWW массива)**; логи/артефакты в `artifacts/<timestamp>/`. Отдельный тест: `systemd --user` timer-юниты (dry-run), `flock`, отсутствие секретов в логах.
5. **Реальный Linux smoke:** запуск GUI на niri, скриншот `grim`, `playerctl -l`/`playerctl status` (**имя `org.mpris.MediaPlayer2.<spotik-id>`, не `.rustify`**), `pw-top`/звук FLAC и Opus (**проверка cpal/ALSA→PipeWire**), переключение темы (обложка/обои/seed, light/dark), скан `~/Music/Ponify` (1745 треков — замерить время/память), MPRIS, меню, трей.
6. **Пакет:** `rpm -qip`/установка/запуск из RPM, desktop-файл/иконка, удаление; по возможности Flatpak bundle.
7. **P0/ребрендинг/приватность (обязательные тесты):**
   - **Mock «нет запросов к апстриму»:** перехват/`MockWebServer` (или запрет сети в тесте) — при старте/работе `spotikMode` нет запросов к `api.github.com/repos/PabloSoage/*`, `github.com/PabloSoage/Rustify/*`, `github.com/sponsors/PabloSoage`; `DesktopUpdate`/`AppUpdate`/`ProblemReport`/`voice/model` не вызываются; grep-тест по коду/ресурсам на остатки `PabloSoage/Rustify`, `com.varuna.rustify`, `org.mpris.MediaPlayer2.rustify`, `rustify://` в рантайм-путях.
   - **Rebranding-тест:** MPRIS (`playerctl -l` / `dbus-send` → `org.mpris.MediaPlayer2.<spotik-id>`), `.desktop` id `fun.r4r1ty.ponify.desktop`, app-id/packageName, `SERVICE` keyring = id форка, данные в `~/.local/share/<spotik-id>` (не `rustify`), иконка/имя окна; приложение не регистрирует `rustify://`, не открывает порт MCP `39517`, не показывает ServerLink/Updates/Report.
   - **Секреты:** Secret Service есть → сохраняет/читает `service=<spotik-id>`, `username=<device_id>`; Secret Service недоступен → внятная ошибка + fallback token-file 0600/память; токен отсутствует в `ponify.sqlite`, конфиге, логах.
   - **Запуск `ponify-sync`:** из app-image лаунчером `--ponify-sync` (и/или из отдельного jlink/системного JDK 21) в чистом окружении без `java` в PATH; проверить, что jpackage runtime не содержит `bin/java` и что модули TLS/DNS/SQLite (`jdk.crypto.ec`, `java.naming`, `java.sql`, …) включены — синк реально доходит до локального сервера; systemd-юнит с этим ExecStart работает, `flock` держится.
   - **M3E-API:** компиляционный тест `MaterialExpressiveTheme`/`MotionScheme.expressive()` в CMP 1.13 — записать результат; при отсутствии — fallback на токены/`design-tokens.json` + собственные компоненты, тест паритета токенов с PixelPlayer.
8. **Android-совместимость `spotik-core`:** Android-таргет модуля собирается в PixelPlayer (или тестовом Android-проекте) и проходит те же векторы (JVM unit tests); ручной smoke на PixelPlayer-форке — вне этого Linux-этапа, но контракт модуля фиксируется сразу.

---

## 12. Оценка трудозатрат (экспертно, после пивота)

| Этап | Работа | Оценка |
|---|---|---|
| S | Spike Rustify: сборка desktop/RPM, niri/Wayland, MPRIS, скан 20 FLAC+5 Opus, Opus fix-прототип, тема-прототип, `spotik-core` с векторами, экран-заглушка | **1–2 дня** (таймбокс) |
| 1 | Форк/ребрендинг (имя/ID/иконка/desktop), удаление/скрытие чужих разделов, базовый shell Ponify | 1–2 дня |
| 2 | `spotik-core`: модели/HLC/редьюсер/API/outbox/SQLite/тест-векторы; CLI `ponify-sync`; общие тесты с Android-таргетом | 3–5 дней |
| 3 | Интеграция с Rustify: сканер-хук/diff, trash, `wanted`, M3U, `LocalLibrary`-кэш, докачка через `ponify-fetcher`, systemd-юниты | 2–4 дня |
| 4 | M3E-тема и общие токены с PixelPlayer: `spotik-design`/`design-tokens.json`, динамическая палитра (обложка/обои/акцент/seed), light/dark/AMOLED, Roboto Flex (ru; Google Sans Flex без кириллицы), Material Symbols, проверка M3E-API CMP 1.13 + fallback, перевести экраны с `AccentColor` на `colorScheme` | 3–5 дней |
| 5 | UI Ponify: Библиотека (Любимые/Альбомы/Треки/Артисты), Now Playing/Очередь/Mini-player в M3E, Синк/Докачка, Настройки | 3–5 дней |
| 6 | Opus-декодер/фикс (если не сделан в spike), авто-watcher, полировка | 1–2 дня |
| 7 | Упаковка: RPM/AppImage на Fedora, README, systemd-инструкции, Flatpak (опц.) | 1–3 дня |
| 8 | Тесты E2E/логи/скриншоты, DoD | 2–3 дня |
| | **Итого MVP Linux** | **~3–4 недели** (без Flatpak и без учёта Android-модуля PixelPlayer) |

---

## 13. Spike Rustify: чек-лист и Go/No-Go (таймбокс 1–2 дня)

Работать в отдельном клоне/ветке (`/tmp/opencode/rustify-spike` или `app-linux/`), основной репозиторий Ponify не менять; артефакты — в `artifacts/`.

**День 0 / предусловия (после согласия Алексея):** установить JDK 21 и нативные пакеты (§10.1), проверить `rpmbuild`, `git`, `rustc >= 1.92`; **Android SDK: `export ANDROID_HOME="$HOME/Android/Sdk"` и наличие `platforms;android-37.1`** (иначе Gradle не сконфигурирует `:app`/`:wear`, которые `settings.gradle.kts` включает всегда, даже при desktop-сборке); проверить `pipewire-alsa`/`wpctl status`; `git clone --branch v6.1.2-beta https://github.com/PabloSoage/Rustify rustify-spike`; `git switch -c spotik-spike`; зафиксировать `git rev-parse HEAD = 36a6147…`.

**День 1 — сборка, запуск, библиотека, звук:**
1. `./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:createDistributable` — успех (без `webkit2gtk4.1-devel`/`gtk3-devel`, если флаг работает — зафиксировать); зафиксировать время/размер/`build.log`; при ошибке зависимостей — классифицировать (Fedora-пакет/версия JDK/Rust/CompileSdk/Android SDK 37.1), попытаться обойти ≤2 часа. Проверить, что `desktopApp/login` не собирался/не в ресурсах, а в runtime-образе нет `bin/java` (ожидаемо; см. §5.4).
2. Запуск app-image на niri: окно/скриншот `grim`, без падений; **MPRIS виден (`playerctl -l`) с переименованным именем** (после P0-патча `media_controls.rs`), лог `linux-run.log`; проверить Wayland/XWayland (`xwayland-satellite`), без `GDK_BACKEND` для JVM.
3. Звук/библиотека: `~/Music/Ponify` с 20 FLAC + 5 Opus; скан, альбомы/треки; FLAC играет через cpal/ALSA→PipeWire (при тишине — проверить `pipewire-alsa`/default ALSA, зафиксировать), **Opus играет или есть рабочий прототип фикса** (libopus/ffmpeg) с логом; M3U: записать/импортировать.
4. `packageDistributionForCurrentOS` → `.rpm`; `sudo dnf install ./...rpm` (или `rpm2cpio`+запуск из распакованного), запуск, `.desktop`/иконка; проверить, что в RPM нет апстрим-имён/URL (§3.4).

**День 2 — M3/токены, Ponify-каркас, P0:**
5. Тема-прототип: заменить `RustifyTheme` на `SpotikTheme`, **проверить компиляцию `MaterialExpressiveTheme`/`MotionScheme.expressive()` в CMP 1.13** (результат зафиксировать; если API нет — fallback: `MaterialTheme` + собственные expressive-токены/`design-tokens.json`), light/dark, палитра из обложки/seed, **Roboto Flex (кириллица; `gflex_variable` без кириллицы не брать)** и Material Symbols; скриншот сравнить с PixelPlayer-токенами; тест кириллических глифов; `desktopTest` зелёный.
6. `spotik-core`/или Rust-модуль: создать скелет, прогнать все кейсы `docs/protocol-test-vectors.json`; поднять локальный `ponify-syncd` (если готов; иначе mock Ktor `MockEngine` + контракт из `docs/protocol.md`), проверить `GET /healthz`, `GET /v1/time`, **первый синк `GET /v1/snapshot?include_deleted=1` до скана/outbox** (tombstone в `tracks`, `scanner_diff` не делает авто-`add` для известного tombstone), `POST /v1/ops`, `GET /v1/ops?since`; **`contexts` LWW/read-modify-write + конкурентный лайк-тест**; `429/Retry-After`; токен в Secret Service (атрибуты `service`+`username`) или fallback token-file 0600 при недоступном keyring; экран/маршрут Ponify в desktop-оболочке, лог с тегом `Ponify`, секретов нет; P0-патчи §3.4 применены и проверены mock-тестом «нет запросов к `api.github.com/repos/PabloSoage/*`».
7. `ponify-fetcher` bridge: вызвать внешний бинарь (`--dry-run`/`--help`), лог, без секретов.
8. Запуск `ponify-sync` headless: лаунчером `--ponify-sync` из app-image или отдельным jlink/системным JDK 21 (в app-image runtime `bin/java` нет); проверить модули `jdk.crypto.ec`/`java.naming`/`java.sql` реальным синком с локальным сервером; `systemd --user` unit dry-run.
9. Прогнать базовые тесты: `:sharedUi:desktopTest`, `:shared:desktopTest`, `cargo test --locked` (или релевантные); rebranding-grep-тест; зафиксировать результаты.

**Go (все пункты обязательны):** сборка+запуск+RPM на Fedora/niri с `-Prustify.loginHelper=false` (Android SDK 37.1/ANDROID_HOME предусловие); FLAC и Opus играют (PipeWire проверен); MPRIS с новым именем; скан/альбомы/M3U; M3E-тема и общие токены компилируются и выглядят как Pixel (M3E-API проверен или fallback работает) + кириллица Roboto Flex; `spotik-core`/редьюсер проходит тест-векторы и HTTP-контракт (первый синк с tombstone, contexts LWW, 429); токен защищён (Secret Service/fallback); P0-отключения (updater/ProblemReport/voice URL/MCP/`rustify://`/ServerLink) и ребрендинг (MPRIS/desktop id/applicationId/SERVICE) подтверждены тестами; `ponify-sync` запускается без `java` в app-image; тесты зелёные; автономные скрипты/артефакты есть.

**No-Go → Looper:** desktop не собирается/не стартует на niri за таймбокс (Skiko/XWayland/нативные зависимости без обходного пути ≤1 дня); Opus не решается ≤1 дня или cpal/ALSA не звучит на PipeWire без быстрого фикса; M3E-тема/токены требуют переписывания большинства экранов/ломают сборку (отсутствие M3E-API само по себе не No-Go — есть fallback на токены); KMP/Rust-модуль не встраивается или векторы/контракт не сходятся; `ponify-sync` не запускается без `java`/модули не добавляются; RPM/jpackage не собирается/не ставится без крупных патчей. Зафиксировать в ADR-0004 `Status: rejected for Linux, fallback Looper` и причины.

**Желательно (не блокирует Go):** Flatpak-манифест/бандл; AppImage; systemd-юниты; UI-прототип экрана «Библиотека» в M3E.

---

## 14. Запасной план: Looper (если Rustify No-Go)

Пин `3.3.0` (`ffea92d…`), GPL-3.0, Flutter 3.50.1 (CI commit `ae9b586f34a8443573f82ef57c3bf914a908cbf7`, Dart ≥3.11) + `clang cmake ninja-build pkg-config gtk3-devel libmpv-devel ffmpeg-free/ffmpeg` + `rpm-build`; Rust нужен для `metadata_god` (cargokit) — проверить сборку Linux-плагина.

**Что даёт сразу:** GTK3 Wayland, mpv (FLAC/Opus/ALAC/…), MPRIS (D-Bus в `third_party/mpv_audio_kit/linux`), `package.sh` → RPM/DEB/tar.gz/AppImage, ru (`lib/l10n/app_ru.arb`, 1669/1677), `useMaterial3`, динамические цвета из обложки, M3E-стили плеера (9–12, wavy seekbar, M3-лирика), 13 стилей, экраны альбомов/исполнителей/избранного/плейлистов.

**Что придётся сделать самим:**
1. **Синк/БД:** `Isar Community` (`lib/core/services/storage/db_service.dart`, коллекции в `lib/features/library/domain/models/models.dart`) для плеера оставить; Ponify-состояние — в **отдельном чистом Dart-пакете** `packages/spotik_sync` (`http`, `crypto`, `sqlite3` FFI) с `ponify.sqlite` (схема §4.1), HLC/редьюсер/outbox/scan diff/M3U и `bin/spotik_sync.dart` → `dart compile exe` для systemd; тесты `dart test` по `protocol-test-vectors.json` (включая первый синк `snapshot?include_deleted=1`, tombstone без авто-`add`, `contexts` LWW/read-modify-write и конкурентный лайк). Плюс: общий код с PixelPlayer (Kotlin) невозможен — синк будет второй реализацией (риск расхождений), нужны общие тест-векторы.
2. **Хуки:** после `LibraryNotifier.scanLibrary` (`lib/features/library/presentation/providers/library/library_notifier.dart`, `lib/features/library/data/scanner/*`, `linux_tag_reader.dart` через `ffprobe`) — `spotik_sync` diff; path root `~/Music/Ponify`; Isar-кэш обновлять после sync; UI-экран «Синк» (Riverpod) и пункт в `settings_category_screen.dart`.
3. **Докачка:** `Process.run('ponify-fetcher', ...)` (Looper уже вызывает `ffprobe` в Dart) + systemd-юнит; `wanted`/статусы.
4. **M3U-экспорт:** добавить в `import_export_service.dart`/плейлисты (`lib/features/playlists/data/m3u_parser.dart` — парсер есть, writer написать): `liked_newest.m3u8`, `liked_oldest.m3u8`, `top_2026.m3u8`, абсолютные пути, tmp+rename.
5. **Тема:** `lib/core/theme/theme_provider.dart` и `app_tokens.dart` зафиксированы на `Brightness.dark`; сделать light/dark/AMOLED + палитра из обложки/`matugen`/seed, бандл Roboto Flex (OFL, кириллица; проверить/заменить Google Sans), Material Symbols вместо/в дополнение к Lucide (`material_symbols_icons`, `material_3_expressive`/`material_ui` по совместимости с Flutter 3.50.1), перевести цвета на токены PixelPlayer; `lib/l10n/app_ru.arb` уже почти полон.
6. **Тесты:** в апстриме их 0 — писать с нуля для sync/темы/M3U/сканера; регрессии при патчах ловить `flutter test`/golden + E2E-скриптом.
7. **Упаковка:** `package.sh linux --build` → RPM (нужны `rpm-build`, `ffprobe` в зависимостях), `fuse`/AppImage; Flatpak — новый манифест.
8. **Ребрендинг:** `APPLICATION_ID "com.looper.player"` в `linux/CMakeLists.txt`, имя/иконки/`desktop`, MPRIS bus name в `mpv_audio_kit` (проверить), `pubspec`/`PackageInfo`.

**Мини-spike Looper (0,5–1 день, если включился):** `flutter build linux --release` с Flutter 3.50.1; запуск на niri, `grim`; скан 20 FLAC+5 Opus, воспроизведение обоих, MPRIS (`playerctl -l`); `./package.sh linux --build` → RPM install/run; M3E-тема-прототип (light/dark, Roboto Flex, Material Symbols) + `spotik_sync` stub с тест-векторами; артефакты в `artifacts/`. No-Go Looper (очень маловероятно): переход на Linthra Linux-only (`docs/linthra-integration.md`) как резерв.

---

### Решения PM по P0 (2026-12-30)

Зафиксировано для реализации P0-ребрендинга и отключения апстрим-интеграций:

- Имя: **Ponify**; app-id/desktop-id/MPRIS/keyring `service` = `fun.r4r1ty.ponify`; MPRIS bus `org.mpris.MediaPlayer2.fun.r4r1ty.ponify`; RPM/package `ponify-linux`; Kotlin namespace `com.varuna.rustify.*` не переименовывается.
- Каталоги: data `~/.local/share/ponify` (настройки/кэш), config/секреты `~/.config/ponify` (token-file fallback 0600), state `~/.local/state/ponify` (`sync.lock`, `app.log`); данные апстрима `~/.local/share/rustify` не читаются и не мигрируются.
- Чужие разделы (Spotify/YouTube/Drive/AI/podcasts/radio/Wear/ServerLink) скрываются флагом `spotikMode = true`, глубоко не удаляются (O12 default).
- Flatpak сейчас не делается (O11); Deb/fakeroot не блокер, достаточно RPM.
- Secret Service на хосте отсутствует: GUI/CLI используют явный fallback `~/.config/ponify/token` 0600 с понятной ошибкой; токен Ponify никогда не пишется в plain prefs/БД/логи. Полный UI синка/Secret Service — следующий этап.

## 15. Открытые вопросы, которые закрывает spike/согласование с Алексом

1. Имя/ID Linux-форка: предлагается `Ponify`, app-id/пакет `fun.r4r1ty.ponify` (соседствует с `fun.r4r1ty.ponify` PixelPlayer; не конфликтует с `com.varuna.rustify`). MPRIS-имя, `.desktop`, systemd-юниты, пути данных (`~/.local/share/ponify` или app-id) — выбрать один и зафиксировать.
2. Общий KMP-модуль `spotik-core`/`spotik-design` с PixelPlayer: подтвердить, что форк PixelPlayer (`fun.r4r1ty.ponify`) сможет подключить KMP-таргет (AGP 9.5/Kotlin 2.5 уже совпадают); если нет — дублировать минимальный код и синхронизировать тест-векторами.
3. **Семантика `contexts` в v1 зафиксирована:** LWW всего массива на сервере (`reduce.go:178-180`), клиент — read-modify-write + pull после конфликта; для «Любимых песен» в UI v1 это приемлемо (лайк/анлайк — редкие действия, последний побеждает), конкурентный кейс покрыт тестом. Отдельно решить (вне этого форка): нужны ли конфликт-свободные лайки через изменение протокола (`contexts_add`/`contexts_remove` или per-context op, v2/векторы, сервер+оба клиента) — если решим делать, оформить отдельным ADR/задачей и не смешивать с v1-форком.
4. Flatpak: обязателен ли в MVP или достаточно RPM+AppImage (Flatpak с внешним `ponify-fetcher`/systemd требует отдельного решения).
5. Opus: чинить в Rustify-движке (libopus) или ограничиться FLAC-выходом фетчера (против требования FLAC/Opus — рекомендуется первое).
6. Судьба чужих разделов Rustify: скрывать флагом или вырезать отдельным форк-коммитом после MVP.
7. M3E API в CMP 1.13 и токены: если `MaterialExpressiveTheme`/`MotionScheme.expressive()` недоступны/нестабильны — достаточно ли fallback «общие `design-tokens.json` + собственные expressive-компоненты на `MaterialTheme`» для единого стиля с PixelPlayer (рекомендуется да, решаем по итогу spike).
8. Сборка без Spotify WebView: подтвердить, что `-Prustify.loginHelper=false` действительно снимает зависимость от `webkit2gtk4.1-devel`/`gtk3-devel` на Fedora и не ломает запуск Composable-UI (всплывёт в spike).
9. Секреты без Secret Service: на niri без keyring-демона согласовать UX — ошибка + token-file 0600/память (рекомендуется) vs требование установить `gnome-keyring`.

---

## 16. Быстрые команды/ссылки для spike

```bash
# Rustify audit / baseline
git clone --depth 1 --branch v6.1.2-beta https://github.com/PabloSoage/Rustify /tmp/opencode/rustify-spike
git -C /tmp/opencode/rustify-spike rev-parse HEAD   # ожидается 36a61470729cdcc32a52291e5360389bb3e17b2b
export ANDROID_HOME="$HOME/Android/Sdk"             # + platforms;android-37.1 (иначе :app/:wear не сконфигурируются)
cd /tmp/opencode/rustify-spike
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:createDistributable
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:packageDistributionForCurrentOS
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :sharedUi:desktopTest :shared:desktopTest
cargo test --locked --manifest-path core_engine/Cargo.toml --features desktop-audio,media-controls,secure-store
# Looper audit (запасной)
git clone --depth 1 --branch 3.3.0 https://github.com/sthrnilshaaa/looper /tmp/opencode/looper-spike
# Протокол Ponify
sed -n '1,260p' /home/alex/dev/spotik/docs/protocol.md
python3 -c 'import json;d=json.load(open("/home/alex/dev/spotik/docs/protocol-test-vectors.json"));print(len(d["cases"]), [c["name"] for c in d["cases"]])'
```

Ключевые пути Rustify для патчей: `settings.gradle.kts`, `gradle/libs.versions.toml`, `shared/build.gradle.kts`, `sharedUi/build.gradle.kts`, `desktopApp/build.gradle.kts`, `desktopApp/src/jvmMain/kotlin/com/varuna/rustify/desktop/{Main,CoreLoader,MediaKeys,Shortcuts}.kt`, `sharedUi/src/commonMain/kotlin/com/varuna/rustify/ui/{RustifyApp,AppShell}.kt`, `sharedUi/src/commonMain/kotlin/com/varuna/rustify/ui/theme/{Theme,Color,Look,Type,CoverAccent}.kt`, `sharedUi/src/commonMain/kotlin/com/varuna/rustify/ui/screens/{LibraryLocalMusic,LibraryScreen,DownloadsScreen,DriveSyncSection,SettingsLocalMusicSections,SettingsRoot,ServerLinkSection}.kt`, `sharedUi/src/commonMain/kotlin/com/varuna/rustify/sync/{DriveSync,RustifyBackup,ServerLink}.kt`, `sharedUi/src/commonMain/kotlin/com/varuna/rustify/util/ProblemReport.kt`, `sharedUi/src/desktopMain/kotlin/com/varuna/rustify/audio/DesktopCustomDownloads.kt`, `sharedUi/src/desktopMain/kotlin/com/varuna/rustify/ui/{DesktopUpdate,UrlScheme,DesktopLinks,SingleInstance,DesktopSettingsSections,DesktopAppShell}.kt`, `sharedUi/src/desktopMain/kotlin/com/varuna/rustify/mcp/DesktopMcp.kt`, `shared/src/commonMain/kotlin/com/varuna/rustify/bridge/{M3u,LocalFolders,LocalTags}.kt`, `shared/src/desktopMain/kotlin/com/varuna/rustify/platform/AppDirs.kt`, `core_engine/src/{engine/decode.rs,engine/output.rs,secrets.rs,media_controls.rs,voice/mod.rs,matcher/local.rs}`, `app/src/main/java/com/varuna/rustify/update/AppUpdate.kt`, `tools/desktop/make-appimage.sh`.
