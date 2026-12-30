# Linthra: аудит, карта кода и план интеграции Ponify (исторический документ)

> **Ponify — ранее Spotik; документ исторический (superseded).** План интеграции в форк Linthra не реализуется: после ADR-0003/0004 клиенты — **Ponify Android** (форк PixelPlayer, `fun.r4r1ty.ponify`) и **Ponify Linux** (форк Rustify, `fun.r4r1ty.ponify`). Имена/бренд в тексте обновлены для согласованности; `Spotik*`/`spotik_*`/`src/spotik/` — внутренние legacy-имена исходного плана.

Дата: 2026-12-29. Аудит выполнен по клону `/tmp/opencode/linthra-audit`
(`git clone --depth 1 https://github.com/TheZupZup/Linthra`), не в репозиторий Ponify.
Приложение Ponify не менялось; документ описывает **минимальные точечные патчи** форка.
Связано: `docs/ADR-0002-app-base.md`, `ARCHITECTURE.md` §2/§4.4–4.5/§5/§8/§11–12 (синхронизирован с этим документом по тулчейну, Rust-ядру синка и цифрам каталога), `RESEARCH.md`.

> **Пометка о непроверенном:** хеши коммита/тегов и размеры релизных ассетов получены из неполного клона/`git ls-remote` и GitHub API 2026-12-29 — перепроверить после полного клона (`git fetch --tags --force`) и в spike. Версии pub.dev-пакетов (`material_ui 1.14.0`, `dynamic_color 2.1.0`, `material_3_expressive 1.2.5`, `material_symbols_icons 4.2960.0`, `material_color_utilities 0.13.1`) получены из pub.dev API на 2026-12-29 — проверить совместимость и зафиксировать в `pubspec.lock` в spike. Канонические цифры каталога: **1745 треков, 168 алиасов у 151 трека, 70 CSV-групп дублей, 1814 + 99 строк CSV**.

---

## 1. Снимок репозитория-кандидата

| Что | Значение |
|---|---|
| URL | `https://github.com/TheZupZup/Linthra` |
| Ветка по умолчанию | `main` |
| Последний коммит `main` | `b87cddec5944425a09fce95af2789ed71ed48234`, 2026-12-29 07:50 -0500, `feat(sync): adapt the WebDAV scan to the connection (#1177)` (проверить после полного клона) |
| Последний релиз / тег | `v0.2.15` от 2026-12-24; тег указывает на `6e98e76729624f158838e5a1c3bacdd1ad2e8c37` (рекомендуемый пин форка; SHA — проверить после полного клона `git fetch --tags`) |
| Звёзды / размер | 87 ★; клон ~91 МБ, 882 Dart-файла (~174.6 тыс. строк), 304 Rust-файла (~135.9 тыс. строк), 846 Dart-тестов |
| Лицензия | **AGPL-3.0-or-later** (`LICENSE`, `native/linthra_core/Cargo.toml`); до `v0.2.4` включительно был MPL-2.0; `third_party/*` под своими лицензиями (`docs/audits/license-transition.md`, `TRADEMARKS.md`) |
| Flutter / Dart | `.flutter-version` = **3.47.5**; `pubspec.yaml`: `sdk >=3.6.0 <4.0.0`, `version: 0.2.15+215999` |
| Rust | `.rust-version` = **1.100.0**; `native/linthra_core/Cargo.toml`: edition 2021, `flutter_rust_bridge = "=2.11.1"`, `rusqlite = "=0.44.0"` (bundled), `ureq = "=3.6.0"` + `rustls` + `rustls-platform-verifier = "=0.7.1"`, `ring`, `quick-xml`, `md-5`, `base64`; `[lib] crate-type = ["rlib","cdylib"]`; сборка через `hook/build.dart` (Dart build hooks вызывают `cargo build --release --lib --locked` под Linux/Android, без prebuilt-бинарников) |
| Java / Gradle / Android | `.java-version` = **17**; Gradle **9.3.1** (`android/gradle/wrapper/gradle-wrapper.properties`); AGP **9.1.1**, Kotlin **2.4.21** (`android/settings.gradle`); `compileSdk = 37`, `targetSdk = 37`, `minSdk = flutter.minSdkVersion` (документация: 24); `ndkVersion = flutter.ndkVersion`; `applicationId = io.github.thezupzup.linthra` |
| Android-зависимости | `just_audio` и `just_audio_media_kit` — локальные патчи в `third_party/` (`dependency_overrides`), `media_kit` 1.2.6, `media_kit_libs_linux`, `audio_service` 0.18.15, `audio_session`, `flutter_secure_storage`, `permission_handler`, `http`, `bonsoir`, `dbus`, `audio_metadata_reader`; сборочный модуль `:media3_decoder_flac` |
| Релизы v0.2.15 | `linthra-v0.2.15-release-signed.apk` (92.9 МБ), `linthra-v0.2.15-arm64-v8a-release-signed.apk` (32.6 МБ), `...-armeabi-v7a...apk` (28.9 МБ), `...-x86_64...apk` (35.0 МБ), `...-release-signed.aab` (91.0 МБ), `Linthra-v0.2.15-linux-x64.tar.gz` (16.6 МБ), `Linthra-v0.2.15-x86_64.flatpak` (25.3 МБ) — размеры проверить в spike |
| CI / скрипты | `scripts/setup_flutter.sh` (ставит Flutter 3.47.5 в `.tool/flutter`, без sudo), `scripts/doctor.sh`, `scripts/verify_android.sh`, `scripts/verify_linux.sh`, `scripts/verify_native.sh`, `scripts/check_*` (секреты, сетевые адреса, трекеры, целостность, toolchain pins), `.github/actions/setup-flutter`, `.github/actions/setup-rust-android`, workflows `android-debug-apk.yml`, `android-release-build.yml`, `linux-desktop-build.yml`, `flatpak-build.yml`, `rust-core.yml` и др. |
| Документация | `docs/development/setup.md`, `architecture.md`, `codebase-tour.md`, `localization.md`, `android-17.md`, `docs/linux/desktop.md`, `docs/distribution/release-process.md`, `flatpak/README.md`, `docs/audits/dependency-licenses.md`, `docs/audits/pr-security-guard.md` |
| Guardrails | `scripts/check_pr_security_surface.py` (блокирует добавление `Process.run/start/runSync/startSync/killPid` в Dart, `runInShell`, `dart:ffi`/`DynamicLibrary` вне разрешённых путей; помечает sensitive новые `MethodChannel`, `HttpClient`, secure storage/файлы/креды), `scripts/check_network_destinations.py`, `scripts/check_tracker_dependencies.py`, `scripts/check_android_channel_threading.py`, `scripts/check_secrets.sh`, `scripts/check_android_target_sdk.py`, `scripts/check_apk_rust_core.py`, `scripts/check_vendored_packages.sh` |

**Структура верхнего уровня:** `lib/` (Flutter), `native/linthra_core` (Rust + FRB), `native/linthra_audio` (C++ DSP), `native/linthra_desktop` (C++ GTK-раннер), `android/`, `linux/`, `hook/` (build hook для Rust), `third_party/` (пропатченные `just_audio`, `just_audio_media_kit`, `media3_decoder_flac`), `test/` + `test/tooling` (Rust-тесты guardrails), `integration_test/`, `scripts/`, `tool/`, `tools/`, `flatpak/`, `metadata/` (F-Droid), `fastlane/`, `docs/`, `assets/brand/`.

**Лицензия и бренд:** AGPL-3.0-or-later (сеть/распространение форка — исходники под AGPL; личное использование без публикации ок). `TRADEMARKS.md` разрешает форки и фразу «based on Linthra», но запрещает выдавать сборку за официальный Linthra; для форка стоит сменить `applicationId`/имя и подписывать своим ключом. F-Droid-рецепт лежит отдельно в `metadata/io.github.thezupzup.linthra.yml` (не в `pubspec.yaml`; в `pubspec.yaml` только `version`/зависимости) — для форка не используется. Смена `applicationId`/бренда требует обновить `android/app/build.gradle` (`applicationId`/`namespace`), `AndroidManifest.xml`, команду запуска (`adb shell am start -n <new.id>/.MainActivity`), MPRIS-имя `org.mpris.MediaPlayer2.linthra` (константа и тесты), `.desktop`/иконки/Flatpak/`metadata` ID, `AppInfo.name`; без смены ID возможен конфликт обновлений с апстримом.

---

## 2. Требования сборки и сверка с окружением ноутбука (2026-12-29)

Окружение проверено командами без установки пакетов: Fedora 45 Workstation, Wayland/niri (`XDG_SESSION_DESKTOP=niri`, `WAYLAND_DISPLAY=wayland-1`), Rust 1.96.0, Go 1.27.4, JDK `JBR-17.0.14`, Android SDK в `~/Android/Sdk`, Flutter на PATH отсутствует.

| Компонент | Требование Linthra | Сейчас на ноутбуке | Что нужно для spike (после согласия) |
|---|---|---|---|
| Flutter | **3.47.5** (`.flutter-version`) | нет на PATH (возможно, ставится параллельно другим агентом) | `./scripts/setup_flutter.sh` → `.tool/flutter` (без sudo, ~1 ГБ), `export PATH="$PWD/.tool/flutter/bin:$PATH"` |
| Rust | **1.100.0** (`.rust-version`), targets `aarch64-linux-android`, `armv7-linux-androideabi`, `x86_64-linux-android`, `i686-linux-android` + Linux `x86_64-unknown-linux-gnu` | `rustc 1.96.0`; targets только `x86_64-unknown-linux-gnu` и `aarch64-unknown-linux-musl` | `rustup toolchain install 1.100.0 --profile minimal --target ...`; проверить, компилируется ли `Cargo.lock` на 1.96.0, но для воспроизводимости ставить 1.100.0 |
| `flutter_rust_bridge_codegen` | 2.11.1 (для регенерации `lib/core/native/*`, `native/linthra_core/src/frb_generated.rs`) | в `~/.cargo/bin` отсутствует | `cargo install flutter_rust_bridge_codegen --version 2.11.1 --locked` (только когда понадобится добавлять FRB-API Ponify) |
| JDK | 17 (`.java-version`) | **JBR 17.0.14** ✓ | достаточно |
| Android SDK | `platforms;android-37`, `build-tools` (37), NDK из `flutter.ndkVersion` (в комментариях CI упоминается `28.2.13676358`; уточнить `flutter doctor -v`/`flutter.ndkVersion` после установки Flutter) | есть platforms 32/36/36.1 (**нет 37**), build-tools 32/36/36.1/37 ✓, cmdline-tools 19, platform-tools 37, emulator 36.6.11; **NDK нет**; `ANDROID_HOME` не экспортирован | `export ANDROID_HOME="$HOME/Android/Sdk"`; `sdkmanager "platforms;android-37" "ndk;<версия из flutter.ndkVersion>"` |
| Go | не нужен для Linthra (пригодится для `ponify-syncd`/`ponify-fetcher`) | Go 1.27.4 ✓ | — |
| Linux native | `clang cmake ninja pkgconf-pkg-config gtk3-devel xz-devel libsecret-devel mpv-libs mpv-devel` (Fedora; `mpv-libs` — runtime libmpv, `mpv-devel` — dev) + Secret Service (`gnome-keyring`) | `clang 23.1.6` ✓, `cmake 4.3.0` ✓, `ninja 1.13.2` ✓, `pkg-config` ✓; **gtk3-devel, libsecret-devel, mpv-libs, mpv-devel отсутствуют**; `xz-devel` проверить | `sudo dnf install clang cmake ninja-build pkgconf-pkg-config gtk3-devel xz-devel libsecret-devel mpv-libs mpv-devel` (нужен sudo/согласие) или сборка/запуск Flatpak-бандла как запасной путь |
| Wayland/niri | GTK3-эмбеддер Flutter; Wayland вероятен, XWayland — запасной | niri/Wayland ✓ | проверить запуск и рендер; лог и скриншот `grim` |
| Android-раннер | Tinydroid (основной) или headless AVD `Joty_API34` | `/dev/kvm` есть (по `ARCHITECTURE.md` §8.1); Tinydroid не проверялся | поднять раннер по `ARCHITECTURE.md` §8.2; проверить установку APK и `adb logcat` |
| Flatpak (опционально) | `flatpak`, `org.flatpak.Builder`, `org.gnome.Sdk//51` | не проверялось | не требуется для spike: для быстрой проверки можно взять готовый `Linthra-v0.2.15-x86_64.flatpak` или `tar.gz` |

**Важно:** `hook/build.dart` запускает `cargo` при `flutter build`/`flutter test`, поэтому Rust-тулчейн обязателен даже для `flutter test` на Linux. `scripts/verify_linux.sh` при отсутствии native-пакетов **пропускает** сборку и аудио-smoke, а не падает — для честного spike нужно, чтобы шаги сборки реально выполнились. В `docs/development/setup.md` Linux назван «не production-ready», в `docs/linux/desktop.md` — «stable and functional»: это внутреннее противоречие апстрима, оценивать Linux только по факту запуска на niri.

---

## 3. Карта кода Linthra (точные пути)

### 3.1. Точка входа, навигация, Riverpod

| Назначение | Пути |
|---|---|
| Точка входа, ранняя обработка `--version`, инициализация `WidgetsFlutterBinding`, `LinthraCore.ensureAvailable()`, `LinthraBridgeLoader.ensureReady()`, чтение темы/языка, `ProviderContainer`, `bootstrapApplication`, `runApp` | `lib/main.dart` |
| Корневой виджет `LinthraApp`, `MaterialApp.router`, `supportedLocales`, `DynamicColor`-точка подключения, `productionApplicationOverrides` | `lib/app/linthra_app.dart` |
| Сборка `ProviderContainer` и список production-overrides | `lib/app/application_container.dart` |
| Bootstrap/teardown приложения, старт фоновых сервисов, привязка медиа-сессии (Android audio_service / Linux MPRIS), подписки | `lib/app/application_lifecycle.dart` |
| Android 17 локальная сеть (`ACCESS_LOCAL_NETWORK`) — проверка/запрос только по действию пользователя | `lib/core/services/local_network/local_network_access.dart`, `local_network_address.dart`, `local_network_permission.dart`, `lib/features/settings/local_network/local_network_providers.dart`, `local_network_access_card.dart`, `android/.../LocalNetworkPermissionChannel.kt`, Rust `native/linthra_core/src/local_network.rs`, `api/local_network.rs`; документация `docs/development/android-17.md` |
| Роутер (`GoRouter`, `StatefulShellRoute.indexedStack`, 5 вкладок, вложенные routes настроек) | `lib/app/router.dart` |
| Константы маршрутов (`AppRoutes`) | `lib/app/routes.dart` |
| Оболочка: bottom `NavigationBar` / desktop `NavigationRail`, mini-player, очередь, статус источников | `lib/features/shell/home_shell.dart`, `sidebar_source_status.dart`, `source_status.dart`, `source_status_providers.dart` |
| Riverpod-провайдеры | отдельных «провайдер-файлов» много: `lib/**/**_provider(s).dart`, `lib/features/library/*_providers.dart`, `lib/features/player/*_providers.dart`, `lib/data/repositories/*_provider.dart`; глобальные overrides — `lib/app/application_container.dart` |
| Язык/локализация в рантайме | `lib/features/language/app_language_controller.dart`, `language_settings_screen.dart`, `lib/core/models/app_language.dart`, `lib/l10n/l10n_context.dart` |

### 3.2. Настройки

| Назначение | Пути |
|---|---|
| Хаб настроек (секции `SettingsSection`: musicLibrary, storageOffline, personalization, aboutHelp) | `lib/features/settings/settings_screen.dart`, `lib/features/settings/hub/settings_categories.dart`, `settings_category_tile.dart`, `settings_detail_scaffold.dart`, `settings_panes.dart` |
| Connections (Jellyfin/Subsonic/Plex/WebDAV/Local/Audiobookshelf) — сюда добавлять карточку Ponify или отдельный пункт | `lib/features/settings/hub/connections_settings_screen.dart`, `lib/features/settings/source/*` (`local_music_settings_section.dart`, `local_music_controller.dart`, `provider_summary_cards.dart`, `resume_library_syncs.dart`, `remote_sync_controller.dart`) |
| Music & playback | `lib/features/settings/hub/music_and_playback_screen.dart`, `lib/features/settings/playback/*` |
| Downloads & storage | `lib/features/settings/hub/downloads_storage_screen.dart`, `lib/features/settings/cache/cache_settings_section.dart` |
| Language | `lib/features/settings/hub/` → route `settingsLanguage`, `lib/features/language/language_settings_screen.dart` |
| Appearance (режим темы, варианты иконки, кастомная палитра) | `lib/features/appearance/appearance_settings_screen.dart`, `theme_mode_card.dart`, `theme_mode_controller.dart`, `app_icon_controller.dart`, `app_icon_variant.dart`, `custom_theme_card.dart`, `custom_theme_controller.dart`, `custom_brand_palette.dart` |
| Diagnostics/About/Support/Bug report | `lib/features/settings/hub/diagnostics_support_screen.dart`, `about_screen.dart`, `lib/features/settings/diagnostics/*`, `lib/features/settings/about/*`, `lib/features/settings/bug_report/*`, `lib/features/support/*` |
| Хранилища настроек (SharedPreferences, secure storage) | `lib/data/repositories/shared_preferences_*.dart`, `lib/data/repositories/secure_*_store.dart`, `lib/data/repositories/linux_shared_preferences_store.dart` |

### 3.3. Локализация

- `l10n.yaml`: `arb-dir: lib/l10n`, шаблон `app_en.arb`, вывод `app_localizations.dart`; `generate: true` в `pubspec.yaml` (файлы генерируются на `flutter pub get`/`flutter gen-l10n` и не коммитятся).
- `lib/l10n/app_en.arb` — **1259 ключей**; `app_fr.arb` — 1259; `app_pt.arb`, `app_pt_BR.arb` — по 5.
- `lib/l10n/l10n_context.dart` (`context.l10n`), `AppLocalizations.supportedLocales`, `resolveAppLocale` в `lib/features/language/app_language_controller.dart`.
- `lib/core/models/app_language.dart` — enum `AppLanguage { english, french, system }`; `label()` в `app_language_controller.dart` (exhaustive switch — при добавлении `russian` компилятор потребует ветку); `lib/features/language/language_settings_screen.dart` рендерит все `AppLanguage.values`.
- Правила: `docs/development/localization.md` — новые строки сначала в `app_en.arb`, ошибки ядра без текста (только enum/коды), `AppLocalizations` не тащить в `lib/core`. **ru нет** — нужно добавить `app_ru.arb` (1259 ключей; допустимо начать с частичного файла — отсутствующие ключи падают в английский).

### 3.4. Тема и Material 3

| Назначение | Пути |
|---|---|
| Палитры бренда (classic/neon/gold/blackWhite, light/dark) | `lib/app/brand_theme.dart` (`BrandPalette`, `BrandPalettes`) |
| Сборка `ThemeData` | `lib/app/theme.dart`: `useMaterial3: true` (строка ~116), `ColorScheme.fromSeed` (строка ~62) + ручные `copyWith` поверх `surfaceContainer*`, `Typography.material2021` (строка ~369), темы Card/NavigationBar/NavigationRail/FilledButton/OutlinedButton/TextButton/IconButton/FAB/Slider/Switch/Chip/ListTile/PopupMenu/Dialog/BottomSheet/SnackBar/Divider |
| Цвета/токены | `lib/app/colors.dart` (нейтральные поверхности, фиолетовый акцент), `lib/app/dimens.dart` (`AppSpacing`, `AppRadii`, `AppBorders`, `AppElevation`) |
| Кастомная палитра (за GitHub-спонсорство) | `lib/features/appearance/custom_brand_palette.dart`, `custom_theme_controller.dart`, `custom_theme_card.dart`, `lib/features/support/supporter_entitlement.dart`; применение в `lib/app/linthra_app.dart` (`mayApplyCustomPalette`) |
| Фон Now Playing из обложки | `lib/features/player/widgets/now_playing_background.dart` (размытая обложка + scrim, без извлечения палитры) |
| Обложки | `lib/shared/widgets/artwork_image.dart`, `lib/features/player/widgets/album_artwork.dart`, `lib/core/services/artwork_*` |

Чего нет сейчас: `dynamic_color`, `material_ui`, `material_3_expressive`, `material_symbols_icons`, `google_fonts`/бандл-шрифтов, `ColorScheme.fromImageProvider`/палитры из обложки или обоев, `Typography.material2025()`. Иконки — стандартные Flutter `Icons.*` (Material Icons), не Material Symbols. `assets/` содержит только `assets/brand/*` (иконки/баннеры для Reddit/Play Store), шрифтов и `fonts:` в `pubspec.yaml` нет.

### 3.5. Модели, SQLite-каталог, mappers

| Назначение | Пути |
|---|---|
| Доменная модель `Track` (поля: `id`, `title`, `uri`, `artistName`, `albumName`, `albumId`, `albumArtistName`, `duration`, `trackNumber`, `discNumber`, `cueStart/End`, `cueSheetSizeBytes/ModifiedAtMs`, `serverAddedAt`, `artworkUri`, `replayGain`; **нет** `isrc`, `sha256`, относительного `path`) | `lib/core/models/track.dart`; `lib/core/models/local_file_stamp.dart`; `lib/core/models/download_progress.dart` и др. в `lib/core/models/` |
| `Track` ↔ строка каталога | `lib/data/mappers/track_mapper.dart` (`trackFromRow`, `trackToRow`, `stampedTrackFromRow`) |
| Обёртка SQLite-каталога в Dart (очередь операций, путь `linthra.sqlite`, FRB `CatalogStore`) | `lib/data/database/catalog_database.dart`, `catalog_database_file.dart` (`resolveCatalogFile`: Android — app documents, Linux — application support), `catalog_database_provider.dart` |
| Rust-каталог: схема **v8**, таблица `tracks` (PK `uri`, колонки `id, source_id, title, uri, artist_name, album_name, album_id, album_artist_name, duration_ms, track_number, cue_start_ms, cue_end_ms, cue_sheet_size_bytes, cue_sheet_modified_at_ms, artwork_uri, file_size_bytes, file_modified_at_ms, server_added_at, disc_number`), миграции drift-совместимые | `native/linthra_core/src/catalog/mod.rs`, `read.rs`, `tests.rs`, `migration_tests.rs` |
| FRB-API каталога | `native/linthra_core/src/api/catalog.rs`; сгенерированные `lib/core/native/api/catalog.dart`, `frb_generated*.dart`, `frb_generated.rs` |
| Репозиторий библиотеки | `lib/core/repositories/music_library_repository.dart` (интерфейс), `lib/data/repositories/catalog_music_library_repository.dart` (SQLite), `recording_music_library_repository.dart`, `source_catalog_reader.dart`, `stamped_catalog_writer.dart`, `reconciling_catalog_writer.dart` |
| «Каркас sync» (это синк библиотеки с **серверными** источниками Jellyfin/Subsonic/Plex/WebDAV, не op-log манифеста) | `native/linthra_core/src/library_sync.rs` (машина состояний `SyncDesk`/`Act`/`Answer`), `sync_record.rs` (запись прогресса: account, pending, whole/part marks), `api/library_sync.rs`; Dart `lib/core/native/api/library_sync.dart`, `lib/core/repositories/sync_record_store.dart` (SharedPreferences, `syncRecordStoreProvider`), `lib/features/settings/source/remote_sync_controller.dart`, `account_sync_controller.dart`, `resume_library_syncs.dart`, `jellyfin/plex/subsonic/webdav_sync_controller.dart` |
| Поиск/сортировка библиотеки | `native/linthra_core/src/library.rs` фактически `api/library.rs` + `library_search.rs`, `library_grouping.rs`; Dart `lib/core/catalog/*`, `lib/features/library/*` |

**Вывод для Ponify:** не менять таблицу `tracks` и её `user_version`; хранить Ponify-состояние в **отдельном `ponify.sqlite`** (тот же `rusqlite` в Rust, тот же каталог приложения). Так миграции каталога Linthra не затрагиваются, а Ponify-модуль получает атомарные транзакции и доступ из Rust/CLI/WorkManager без нового Dart-SQLite-плагина.

### 3.6. Сканер локальных папок

| Назначение | Пути |
|---|---|
| `LocalMusicSource` (`id = 'local'`, три стратегии: filesystem path / SAF tree / MediaStore), `scanTracks()` | `lib/core/sources/local/local_music_source.dart` |
| Сканер, типы файлов, метаданные, CUE, SAF, MediaStore | `lib/core/sources/local/` — `local_library_scanner.dart`, `audio_file_scanner.dart`, `native_audio_file_scanner.dart`, `audio_file_types.dart`, `local_metadata_reader.dart`, `filesystem_local_metadata_reader.dart`, `local_track_mapper.dart`, `local_music_roots.dart`, `local_file_stat.dart`, `local_directory_watch.dart`, `local_library_watcher.dart`, `local_catalog_reconciliation.dart`, `saf_document_lister.dart`, `method_channel_saf_document_lister.dart`, `method_channel_saf_permission_probe.dart`, `android_media_library.dart`, `method_channel_android_media_library.dart`, `cue_sheet.dart` |
| Rust-сторона сканера | `native/linthra_core/src/scan/` (`walk.rs`, `files.rs`, `mapper.rs`, `roots.rs`, ...), `local_reconcile.rs`; FRB `native/linthra_core/src/api/scan.rs` → `lib/core/native/api/scan.dart`, `lib/core/native/native_*.dart` |
| Контроллер библиотеки (скан, запись в каталог, refresh) | `lib/features/library/library_controller.dart` (`scanFolders`, `scanFoldersWithReport`; запись каталога на строках ~421 `upsertStampedCatalog` и ~428 `upsertCatalog`), `library_providers.dart`, `library_state.dart`, `selected_folder_controller.dart`, `local_scan_report_provider.dart`, `local_root_availability_controller.dart`, `unified_library_providers.dart`, `library_sync_activity.dart` |
| Наблюдатель ФС (inotify на Linux; Android — `UnsupportedDirectoryWatchFactory`, т.е. watcher выключен) | `lib/features/library/local_library_watch_service.dart` |
| Настройки локальной музыки | `lib/features/settings/source/local_music_settings_section.dart`, `local_music_controller.dart`; `lib/features/library/folders_screen.dart` |

Для локального трека `Track.id == Track.uri`: на Linux это абсолютный путь файла (в каталоге `source_id = 'local'`), на Android — `content://` (SAF document) или MediaStore URI. `LocalPlayableUriResolver` превращает путь в `file://`, а `content://` отдаёт как есть (`lib/core/services/local_playable_uri_resolver.dart`).

### 3.7. Загрузки, офлайн-кэш, планировщик

| Назначение | Пути |
|---|---|
| `DownloadRepository` (интерфейс), `DownloadStatus` | `lib/core/repositories/download_repository.dart`, `download_store.dart`, `download_preferences.dart` |
| Реализация политики загрузок (Wi-Fi/mobile, лимит кэша, LRU-вытеснение, pinned, batch) | `lib/data/repositories/cache_download_repository.dart`, `shared_preferences_download_store.dart`, `download_repository_provider.dart` |
| Планировщик слотов (Rust `transfer_slots`, приоритет: playback > downloads > pre-cache; sync получает слот отдельно) | `lib/core/services/download_scheduler.dart`; `native/linthra_core/src/transfer_slots.rs` |
| Леджер и состояние загрузок (чистый Rust, без IO) | `native/linthra_core/src/download_ledger.rs`, `download_state.rs`, `download_records.rs`, `download_resume.rs`, `download_gate.rs`, `download_settle_cases_test.rs`, `download_held_cases_test.rs`, `api/download_ledger.rs`, `api/download_resume.rs`, `api/downloads.rs` |
| UI загрузок | `lib/features/downloads/downloads_screen.dart`, `download_providers.dart`, `download_catalog.dart`, `download_messages.dart`, `bulk_download_controller.dart`, `collection_download_actions.dart` |
| Загрузчики источников | `lib/core/services/remote_track_downloader.dart`, `remote_cache/*`, `lib/core/sources/{jellyfin,plex,subsonic,webdav}/*_track_downloader.dart` |

Этот кэш **не** про локальные файлы из `ponify-fetcher`: он качает с настроенных серверных источников в приватную папку приложения. Для Ponify его не переписываем. `ponify-fetcher` пишет прямо в библиотеку (Linux `~/Music/Ponify`, Android `Music/Ponify`), после чего линтровый сканер подхватывает файлы (Linux — watcher/скан; Android — SAF-скан по кнопке/возврату в приложение).

### 3.8. Провайдеры источников

| Провайдер | Пути |
|---|---|
| Реестр провайдеров и capabilities (`MusicProvider`, `MusicProviders.local/jellyfin/subsonic/plex/webdav/...`) | `lib/core/sources/music_provider.dart` |
| Контракт `MusicSource` | `lib/core/services/music_source.dart`; вспомогательные `folder_browsable_music_source.dart`, `library_reading.dart`, `stream_reading.dart`, `source_availability.dart`, `fetch_download.dart`, `media_content_type.dart`, `audio_file_extension.dart`, `server_url_normalizer.dart` |
| Local | `lib/core/sources/local/*` |
| Jellyfin (HTTP-клиент, auth, mapper, stream/download/resolver, playback reporter, diagnostics) | `lib/core/sources/jellyfin/*` (`http_jellyfin_client.dart`, `jellyfin_api.dart`, `jellyfin_endpoints.dart`, `jellyfin_authenticator.dart`, `jellyfin_music_source.dart`, `jellyfin_track_mapper.dart`, `jellyfin_playable_uri_resolver.dart`, `jellyfin_track_downloader.dart`, `jellyfin_sync_diagnostics.dart`, ...) |
| Subsonic/Navidrome | `lib/core/sources/subsonic/*` (`http_subsonic_client.dart`, `subsonic_api.dart`, `subsonic_endpoints.dart`, `subsonic_catalog_walk.dart`, `subsonic_music_source.dart`, `subsonic_track_mapper.dart`, ...) |
| Plex | `lib/core/sources/plex/*` (`http_plex_client.dart`, `http_plex_tv_client.dart`, `plex_api.dart`, `plex_pin_auth.dart`, `plex_music_source.dart`, `plex_track_mapper.dart`, ...) |
| WebDAV/NAS (сканирует и стримит Rust) | `lib/core/sources/webdav/*`; Rust `native/linthra_core/src/webdav/*` (включая `playlist.rs` — чтение `.m3u/.m3u8`) |
| Audiobookshelf | `lib/core/sources/audiobookshelf/*`; Rust `native/linthra_core/src/audiobookshelf/*` |
| Rust HTTP-клиент для серверов (ureq + rustls + platform verifier) | `native/linthra_core/src/http/mod.rs`, `native/linthra_core/src/api/http.rs`; Dart `lib/core/native/rust_http_client.dart`, `lib/core/native/api/http.dart`; Android CA: `android/app/src/main/kotlin/com/.../NativeTls.kt` / `AndroidUserCaChannel.kt`, `lib/core/services/android_user_ca_trust.dart` |

Ponify — ещё один серверный источник, но **со своей моделью** (read-mostly manifest + op-log), поэтому его API-клиент/редьюсер делаем отдельным Rust-модулем `src/spotik/`, переиспользуя `crate::http` (TLS/доверие к CA) и `rusqlite`.

### 3.9. Плеер, медиа-сессия, MPRIS

| Назначение | Пути |
|---|---|
| Интерфейс `PlaybackController`, очередь/shuffle/repeat | `lib/core/services/playback_controller.dart`; `lib/core/models/playback_state.dart`, `playback_queue.dart`, `repeat_mode.dart`, `playback_source.dart` |
| Роутер активного вывода (телефон/Cast) | `lib/core/services/active_playback_controller.dart` |
| Движок (Android ExoPlayer/Media3; Linux libmpv через media_kit) | `lib/core/services/just_audio_playback_controller.dart`, `linux_playback_controller.dart`, `linux_playback_runtime.dart`, `linux_mpv_probe.dart`, `linux_audio_output_device_service.dart`, `linux_next_song.dart`; пропатченные `third_party/just_audio`, `third_party/just_audio_media_kit` |
| Резолверы URI (local/offline/remote) | `lib/core/services/local_playable_uri_resolver.dart`, `offline_first_playable_uri_resolver.dart`, `routing_playable_uri_resolver.dart`, `playable_uri_resolver.dart`, `reachability_aware_playable_uri_resolver.dart`, `remote_cache/*` |
| Android background/MediaSession/Android Auto | `lib/core/services/linthra_audio_handler.dart`, `media_session_binding.dart`, `media_browser_tree.dart`; `android/app/src/main/AndroidManifest.xml` (`AudioService`, `FOREGROUND_SERVICE`, `FOREGROUND_SERVICE_MEDIA_PLAYBACK`, `WAKE_LOCK`, `POST_NOTIFICATIONS`), `MainActivity.kt` (`AudioServiceActivity`) |
| Linux MPRIS (`org.mpris.MediaPlayer2.linthra`) | `lib/core/services/mpris/mpris_media_session.dart`, `mpris_player_object.dart`, `mpris_rust.dart`; Rust `native/linthra_core/src/mpris.rs`, `mpris/*`, `api/mpris.rs`; D-Bus `dbus` пакет; владение именем/teardown в `lib/app/application_lifecycle.dart` |
| UI плеера | `lib/features/player/player_providers.dart`, `now_playing.dart`, `player_screen.dart`, `mini_player.dart`, `widgets/*` (`album_artwork.dart`, `now_playing_background.dart`, `playback_controls.dart`, `queue_sheet.dart`, `queue_side_panel.dart`, `wavy_seek_bar.dart`, `lyrics/*`, `cast/*`, `sleep_timer_controller.dart`) |
| Linux CMake/раннер | `linux/CMakeLists.txt` (`NO_DOWNLOAD_MIMALLOC` для media_kit, системный libmpv), `linux/flutter/generated_plugins.cmake` (`media_kit_libs_linux`), `linux/runner/*` (GTK window, folder picker, pipewire guard), `linux/packaging/io.github.thezupzup.linthra.desktop`, `linux/packaging/icons/...` |

**Что переиспользуется без изменений:** движок воспроизведения, очередь, резолверы, Android audio_service/Android Auto, Linux MPRIS, Linux-раннер — Ponify-модуль только вызывает `libraryControllerProvider.refresh()` и (при удалении/tombstone) трогает файлы/каталог, не вмешиваясь в плеер.

---

## 4. Что переиспользуем без изменений, что добавляем, что минимально правим

### 4.1. Переиспользуется без изменений (не переписывать)

- **Каталог и SQLite:** `lib/data/database/*`, `lib/data/mappers/track_mapper.dart`, `lib/data/repositories/catalog_music_library_repository.dart`, `native/linthra_core/src/catalog/*`, `native/linthra_core/src/api/catalog.rs`.
- **Сканер и наблюдатель:** `lib/core/sources/local/*`, `native/linthra_core/src/scan/*`, `local_reconcile.rs`, `lib/features/library/local_library_watch_service.dart`, SAF/MediaStore-каналы.
- **Download scheduler / леджер / кэш:** `lib/core/services/download_scheduler.dart`, `lib/data/repositories/cache_download_repository.dart`, `native/linthra_core/src/download_*.rs`, `transfer_slots.rs`, `lib/features/downloads/*` (Ponify-фетчер внешний, его очередь не смешивается с этим кэшем).
- **Плеер и медиа-сессия:** `just_audio`, `just_audio_media_kit`, `media_kit`, `audio_service`, `PlaybackController`, `ActivePlaybackController`, резолверы, `lib/features/player/*`, `third_party/*`, Linux MPRIS/D-Bus, Linux GTK-раннер.
- **Оболочка/навигация/настройки:** `HomeShell`, `SettingsScreen`, `settings_categories.dart` (кроме добавления одного пункта), `settings_detail_scaffold.dart`.
- **База темы и токенов:** `lib/app/colors.dart`, `dimens.dart`, `theme.dart`, `brand_theme.dart` (используются как основа; см. §6 — точечные хуки для dynamic color/artwork palette, без переписывания).
- **Локализация-инфраструктура:** ARB/gen-l10n, `l10n_context.dart`, `resolveAppLocale`, стор языка.
- **HTTP/CA-инфраструктура Rust:** `native/linthra_core/src/http/mod.rs`, `NativeTls.kt`, `trustAndroidUserCas` — Ponify-клиент использует их как есть.
- **Сборка/CI-каркас:** `hook/build.dart`, `scripts/setup_flutter.sh`, `verify_*.sh`, GitHub workflows (только обновление guardrail-списков при новых зависимостях/маршрутах).

### 4.2. Новые файлы Ponify (добавляются, существующие не переписываются)

**HTTP-клиент, HLC, редьюсер, SQLite, outbox и M3U — в Rust** (`native/linthra_core/src/spotik/`, вызов через FRB), **не в Dart**: переиспользуются `crate::http` (ureq/rustls/platform verifier), `rusqlite` и один код для Android/Linux CLI/WorkManager. Dart-слой — тонкий UI и платформенный мост.

```
lib/features/spotik/
  data/
    spotik_token_store.dart    # токен/device_id в flutter_secure_storage (по образцу secure_subsonic_session_store.dart)
    spotik_store.dart          # тонкая обёртка над FRB-типами Rust SpotikStore (открытие ponify.sqlite, статус/ops)
  domain/
    spotik_sync_service.dart   # жизненный цикл синка, ручной «Синк», статус, реакция на resume/скан; вызовы Rust через FRB
    fetcher_bridge.dart        # только вызов FRB `spotikFetcherTrigger` (Linux) и Termux MethodChannel (Android); БЕЗ dart:io Process
  presentation/
    sync_screen.dart           # статус: сервер, last sync, cursor/seq, pending, missing, needs_manual, ошибки; кнопки «Синк», «Докачать»
    sync_card.dart             # карточка в Connections/Настройках (статус + переход)
    sync_chip.dart             # компактный чип/кнопка в шапке (Library/HomeShell) с индикатором
    spotik_settings_section.dart # URL сервера, токен (маскированный ввод), device_id, автосинк, «Докачивать отсутствующие», выбор корня библиотеки
  spotik_providers.dart        # Riverpod-провайдеры фичи

native/linthra_core/src/spotik/
  mod.rs                       # экспорт, SyncEngine
  hlc.rs                       # HLC (wall_ms, counter, device_id), сравнение, monotonic bump
  models.rs                    # ManifestTrack, Op, OpSet, Snapshot, Wanted, SourceRecipe (serde)
  api_client.rs                # /healthz, /v1/time, /v1/ops POST/GET, /v1/snapshot через crate::http (весь HTTP — здесь)
  store.rs                     # rusqlite: ponify.sqlite, миграции, таблицы local_tracks/outbox_ops/sync_state/tracks/wanted/trash_index
  reducer.rs                   # применение ops, max(ts,device_id,op_id), tombstone, вычисление outbox
  scanner_diff.rs              # сопоставление локального скана с local_tracks; path↔track_id↔uri; volume; исключение trash/
  m3u.rs                       # атомарная генерация liked_newest/liked_oldest/top_2026 .m3u8 (абсолютные пути от StorageVolume, не content://)
  sync.rs                      # цикл из ARCHITECTURE §4.5 (time → скан → push outbox → pull ops → wanted → M3U → статус)
  worker.rs                    # sync_once для CLI/WorkManager/JNI, логирование tracing с тегом Ponify
  fetcher.rs                   # wanted-файл/рецепты + запуск ponify-fetcher: std::process::Command на Linux (не Dart Process.start); JNI/CLI-хук

native/linthra_core/src/api/spotik.rs      # FRB-экспорт (SpotikStore, sync_now, status, fetcher_trigger, enqueue_manual...)
native/linthra_core/src/bin/spotik_sync.rs # headless CLI для systemd user timer на Linux
contrib/systemd/ponify-sync.service        # user unit (Linux)
contrib/systemd/ponify-sync.timer          # OnCalendar=*:0/5, Persistent=true
android/app/src/main/kotlin/io/github/thezupzup/linthra/SpotikTermuxChannel.kt # RUN_COMMAND/RUN_COMMAND_SERVICE для Termux
android/app/src/main/kotlin/io/github/thezupzup/linthra/SpotikSafChannel.kt    # SAF write/delete/restore + MediaStore consent (createDelete/TrashRequest), M3U createDocument
android/app/src/main/kotlin/io/github/thezupzup/linthra/SpotikSyncWorker.kt   # нативный WorkManager + JNI к Rust (если Flutter workmanager не подойдёт)
# + минимальный патч MainActivity.kt/SafDocumentScanner.kt (read+write grant) — см. §4.3/§4.8
```

**FRB-файлы генерируются, не правятся руками:** `lib/core/native/api/spotik.dart`, `lib/core/native/frb_generated.dart`, `frb_generated.io.dart`, `native/linthra_core/src/frb_generated.rs` — командой `flutter_rust_bridge_codegen generate`.

**Guardrail `scripts/check_pr_security_surface.py`:** блокирует добавление `Process.run/runSync/start/startSync/killPid` и `runInShell` в Dart (исключения в `BLOCKED_RULE_REVIEWED_PATHS` — только `hook/build.dart` и `lib/core/native/*.dart`). Поэтому запуск `ponify-fetcher` на Linux — только `std::process::Command` в Rust (`spotik/fetcher.rs`, экспорт через FRB `spotik_fetcher_trigger`), а не `Process.start` в `fetcher_bridge.dart`. Менять guardrail (добавлять `fetcher_bridge.dart` в исключения) не планируем; если всё же понадобится — только после отдельного ревью владельцем и с тестом guardrail. Rust-файлы и новые `MethodChannel`/token/store-пути классифицируются как sensitive (ревью), но не блокируются.

### 4.3. Минимально правимые существующие файлы

| Файл | Правка (минимальная) | Зачем |
|---|---|---|
| `native/linthra_core/Cargo.toml` | при необходимости `serde`/`serde_json` (сейчас их в зависимостях нет) и `[[bin]] spotik_sync`; обновить `Cargo.lock` (и `flatpak/generated/sources/cargo.json` через `scripts/regenerate_flatpak_sources.sh`, если Flatpak нужен) | Rust-модуль Ponify, JSON-протокол |
| `native/linthra_core/src/lib.rs`, `src/api/mod.rs` | по одной строке `pub mod spotik;` / `pub mod spotik;` | подключение модулей |
| `lib/core/native/api/spotik.dart` и `frb_generated*` | только автогенерация | мост Dart↔Rust |
| `lib/app/routes.dart` | `static const String settingsSpotik = '/settings/spotik';` | маршрут экрана синка |
| `lib/app/router.dart` | один `GoRoute(path: 'spotik', builder: ... SpotikSyncScreen)` внутри `settings` | навигация |
| `lib/features/settings/hub/settings_categories.dart` | один `SettingsCategory` (иконка `Icons.sync`/`Symbols.sync`, секция `musicLibrary` или `storageOffline`) | вход в настройки синка |
| `lib/features/settings/hub/connections_settings_screen.dart` | вставить `SpotikSettingsCard()` (статус + кнопка «Синк»/переход) | доступность рядом с источниками |
| `lib/app/application_container.dart` | 1–2 override провайдера токена/хранилища Ponify | тестируемость, secure storage |
| `lib/app/application_lifecycle.dart` | bootstrap: создать `SpotikSyncService` (подписка на resume/visibility, автосинк при старте, поток статуса для GUI), teardown | фоновый/автосинк в рантайме |
| `lib/app/linthra_app.dart` | на `AppLifecycleState.resumed` вызвать `spotikSyncServiceProvider.onResumed()`; показ SnackBar/баннера о результате фонового синка; (отдельно — §6 для dynamic color/палитры) | синк при возврате в приложение, уведомление GUI |
| `lib/features/library/library_controller.dart` | после успешной записи каталога в `scanFoldersWithReport` (≈ строки 421/428) вызвать `ref.read(spotikSyncServiceProvider).notifyLocalScan(...)`; после применения входящих ops — `refresh()`/`scanFolders` | генерация outbox после скана; обновление UI |
| `lib/features/library/library_screen.dart` | опционально `actions: [SpotikSyncChip()]` в `AppBar` | кнопка «Синк» в шапке |
| `lib/features/shell/home_shell.dart` | опционально компактный индикатор синка в rail/шапке | статус на первом экране |
| `lib/main.dart` | без изменений (или только регистрация secure-storage override, если не влезает в `application_container.dart`) | точка входа не переписывается |
| `android/app/src/main/AndroidManifest.xml` | `<uses-permission android:name="com.termux.permission.RUN_COMMAND"/>`, `<uses-permission android:name="android.permission.FOREGROUND_SERVICE_DATA_SYNC"/>` (если WorkManager foreground), `<queries><package android:name="com.termux"/></queries>`, при необходимости `RECEIVE_BOOT_COMPLETED`; **не добавлять** broad-write (`MANAGE_EXTERNAL_STORAGE`/`WRITE_EXTERNAL_STORAGE`), оставить существующие `READ_MEDIA_AUDIO` и `READ_EXTERNAL_STORAGE` (maxSdk 32) | запуск Termux-фетчера и фоновый синк; запись/удаление — через SAF write grant или MediaStore consent, не через широкие права |
| `android/app/src/main/kotlin/.../MainActivity.kt` | (1) одна lazy-переменная `SpotikTermuxChannel(this)` + регистрация каналов в `configureFlutterEngine`; (2) **минимальный патч SAF-пикера:** в `startFolderPick` (`ACTION_OPEN_DOCUMENT_TREE`, ~строка 234) добавить `Intent.FLAG_GRANT_WRITE_URI_PERMISSION` к `READ|PERSISTABLE`; в `onActivityResult` (~строка 269) брать `takePersistableUriPermission(..., READ or WRITE)` с `catch (SecurityException)` → fallback read-only | Termux/Sync + read+write grant для `trash/restore/M3U`; провайдер, не дающий write, остаётся read-only |
| `android/app/src/main/kotlin/.../SafDocumentScanner.kt` | в `walk()` (~строка 213) `takePersistableUriPermission(treeUri, READ or WRITE)` с fallback на `READ` при `SecurityException` | сохранить write-грант, выданный пикером (сейчас только READ) |
| `android/app/src/main/kotlin/.../SpotikSafChannel.kt` (новый) | методы: `writeM3U` (`DocumentsContract.createDocument`/`openOutputStream`/replace в выбранном tree), `moveToTrash` (copy из SAF `openInputStream` в приватный `filesDir/spotik/trash/` + `DocumentsContract.deleteDocument`), `restoreFromTrash` (`createDocument`/`openOutputStream`), `requestMediaStoreDelete`/`requestMediaStoreTrash` (`MediaStore.createDeleteRequest`/`createTrashRequest` + `IntentSender` consent) | запись/удаление/restore/M3U без broad-write; fallback Termux `RUN_COMMAND` |
| `android/app/build.gradle` | при нативной WorkManager-кнопке — зависимость `androidx.work:work-runtime-ktx` (или Flutter-пакет `workmanager` в `pubspec.yaml`) | периодический синк; выбрать по результату spike |
| `pubspec.yaml` | M3-зависимости и шрифты (§6); при выборе Flutter WorkManager — пакет `workmanager` | M3-полировка, Android-фон |
| `lib/core/models/app_language.dart`, `lib/features/language/app_language_controller.dart` | добавить `russian('ru','ru')` и ветку `'Русский'` в `label()` | ru в селекторе языка |
| `lib/l10n/app_ru.arb` (новый) + `app_en.arb` | переводы; новые ключи экрана Ponify — сначала в `app_en.arb` | локализация |
| `contrib/systemd/ponify-sync.{service,timer}` (установка в `~/.config/systemd/user/`) | новые юниты + `~/.config/ponify/config.json` (base_url, device_id, library_root, auto_sync; без токена) | фоновый синк на Linux |
| смена `applicationId`/бренда (если выбрана) | `android/app/build.gradle`, `AndroidManifest.xml`, `linux/packaging/*.desktop`, иконки, Flatpak `io.github.thezupzup.linthra.yml`, `metadata/*.yml`, `lib/app/...`/MPRIS-константа `org.mpris.MediaPlayer2.linthra`, `AppInfo.name`; при смене Kotlin `namespace`/пакета — JNI-символ в Rust (`Java_io_github_thezupzup_linthra_SpotikSyncWorker_run`) и класс `SpotikSyncWorker.kt` | производные места: `adb shell am start -n <new.id>/.MainActivity`, MPRIS-имя, `.desktop`/Flatpak ID, JNI-символ; иначе конфликт с апстримом и тесты падают по старым константам |
| `scripts/network_destinations.json`, `tracker_policy.json`, `docs/audits/dependency-licenses.md`, профильные guardrail-тесты | добавить новые хосты/зависимости после ревью (если тесты требуют); иначе `verify_*.sh`/CI упадут | соблюдение guardrails апстрима (см. §8) |

Никаких изменений (кроме прямо перечисленных в §4.3/§4.5/§4.8): `native/linthra_core/src/catalog/*`, `src/download_*.rs` (кроме переиспользования типов из нового кода), `lib/core/services/*playback*`, `lib/core/services/mpris/*`, `lib/core/sources/{jellyfin,subsonic,plex,webdav}/*`, `lib/features/player/*` (кроме M3-косметики). В `lib/core/sources/local/*` запрещены все файлы, **кроме точечного расширения `lib/core/sources/local/native_audio_file_scanner.dart`** (только получение `RELATIVE_PATH`/`volumeName`/`StorageVolume` для MediaStore, §4.5); остальные файлы `lib/core/sources/local/*` не трогаем. **`android/app/src/main/kotlin/.../SafDocumentScanner.kt` в no-change-список не входит:** патч `takePersistableUriPermission(..., READ or WRITE)` обязателен (§4.3/§4.8); также разрешены только перечисленные в §4.3 файлы (`MainActivity.kt`, `SpotikSafChannel.kt`, `SpotikTermuxChannel.kt`, `SpotikSyncWorker.kt` и, при необходимости для `RELATIVE_PATH`/`StorageVolume`, `AndroidMediaLibraryChannel.kt`); остальные пути запрещены.

### 4.4. Схема `ponify.sqlite` (в Rust, отдельный файл)

Путь: рядом с `linthra.sqlite` (application support dir; Dart передаёт путь через `SpotikStore.open(path)` по образцу `CatalogDatabase.file`).

```sql
-- локальные файлы и маппинг path↔track_id↔Linthra uri
CREATE TABLE local_tracks (
  rel_path   TEXT PRIMARY KEY,      -- POSIX-относительный путь от корня библиотеки/тома (NFC)
  track_id   TEXT,                  -- trk_<ISRC> | trk_<ulid>, NULL пока не сопоставлен
  uri        TEXT NOT NULL,         -- Track.uri Linthra (абсолютный путь / content://)
  volume     TEXT,                  -- том/корень (Linux: library_root; Android: StorageVolume uuid/primary)
  size_bytes INTEGER NOT NULL,
  mtime_ms   INTEGER NOT NULL,
  sha256     TEXT,                  -- ленивое хэширование/после фетчера
  format     TEXT,                  -- flac/opus
  duration_ms INTEGER,
  updated_at TEXT NOT NULL
);
CREATE INDEX local_tracks_track ON local_tracks(track_id);

CREATE TABLE outbox_ops (
  op_id      TEXT PRIMARY KEY,      -- ULID/случайный
  track_id   TEXT NOT NULL,
  ts_hlc     TEXT NOT NULL,         -- ISO-8601 UTC мс + логический счётчик (см. HLC)
  payload    TEXT NOT NULL,         -- JSON set{...}
  created_at TEXT NOT NULL,
  sent_at    TEXT
);

CREATE TABLE sync_state (
  key TEXT PRIMARY KEY,             -- cursor, last_sync_at, last_error, hlc_max, device_id?
  value TEXT NOT NULL
);

CREATE TABLE tracks (                -- материализованный канон с сервера (snapshot + ops)
  track_id    TEXT PRIMARY KEY,
  path        TEXT,                  -- POSIX relative
  deleted     INTEGER NOT NULL DEFAULT 0,
  updated_ts  TEXT,
  updated_by  TEXT,
  isrc        TEXT,
  title       TEXT,
  artists_json TEXT,
  album       TEXT,
  duration_ms INTEGER,
  size_bytes  INTEGER,
  sha256      TEXT,
  format      TEXT,
  source_json TEXT,                  -- рецепт и alt_sources (без cookies/секретов)
  payload     TEXT NOT NULL          -- полный канонический JSON для UI/дебага
);

CREATE TABLE wanted (               -- очередь докачки для ponify-fetcher (только скачивание, не storage-действия)
  track_id    TEXT PRIMARY KEY,
  rel_path    TEXT NOT NULL,
  state       TEXT NOT NULL,          -- pending|searching|downloading|verifying|importing|done|needs_manual|failed
  recipe_json TEXT NOT NULL,          -- source/alt_sources
  attempts    INTEGER NOT NULL DEFAULT 0,
  next_at     TEXT,
  last_error  TEXT
);

CREATE TABLE storage_actions (      -- действия, требующие прав/consent пользователя (не в wanted)
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  track_id     TEXT NOT NULL,
  rel_path     TEXT NOT NULL,
  volume       TEXT,
  action       TEXT NOT NULL,         -- delete|trash|restore|write_m3u
  state        TEXT NOT NULL DEFAULT 'pending_user_action', -- pending_user_action|awaiting_consent|done|failed|canceled
  reason       TEXT,                  -- no_write_grant|mediastore_consent_required|termux_required|...
  created_at   TEXT NOT NULL,
  updated_at   TEXT
);
CREATE INDEX storage_actions_pending ON storage_actions(state, action);

CREATE TABLE trash_index (          -- корзина tombstone (30 дней), файлы лежат вне корня библиотеки
  rel_path    TEXT PRIMARY KEY,
  track_id    TEXT NOT NULL,
  original_name TEXT,
  volume      TEXT,                  -- том/корень исходного файла (Android StorageVolume uuid/primary)
  mode        TEXT NOT NULL DEFAULT 'app_trash', -- app_trash | system_trash | termux_trash
  trash_path  TEXT,                  -- путь в приватном trash (app_trash/termux_trash); NULL для system_trash
  system_trash_uri TEXT,             -- MediaStore URI/id для mode=system_trash (consent restore/delete)
  state       TEXT NOT NULL DEFAULT 'trashed', -- trashed | pending_user_action | restored | purged
  trashed_at  TEXT NOT NULL,
  expires_at  TEXT NOT NULL,         -- trashed_at + 30 дней, по нему чистка в sync/CLI
  restored_at TEXT,                  -- NULL пока не восстановлен/не удалён окончательно
  FOREIGN KEY (track_id) REFERENCES tracks(track_id)
);
CREATE INDEX trash_index_expires ON trash_index(expires_at);
CREATE INDEX trash_index_track ON trash_index(track_id);
```

Ключи `sync_state` (помимо `cursor`, `last_sync_at`, `hlc_max`): `last_error` (в т.ч. `needs_storage_permission`, `needs_local_network_permission`), `storage_action_pending` (флаг для бейджа UI; источник истины — `storage_actions`). В `wanted.state` значения `pending_storage_action` **нет** — storage-действия идут через `storage_actions`.

Правила:
- `track_id` — стабильный `trk_<ISRC>`/`trk_<ulid>` из манифеста; на старте `GET /v1/snapshot` наполняет `tracks`, затем `GET /v1/ops?since=cursor`.
- Outbox: скан библиотеки → `local_tracks` diff → ops `add`/`update`/`delete`; отправка `POST /v1/ops` батчами ≤500/≤1 МБ; идемпотентность `op_id`; при успехе `sent_at`, при ошибке — повтор с backoff.
- Конфликт: победитель по полю `max(ts_hlc, device_id, op_id)` (HLC от `GET /v1/time`: `wall=server_now`, `counter=max(counter+1, last+1)` при равенстве/отставании).
- **Tombstone и `trash/`:** `deleted=1`; локальный файл перемещается в `trash/` (30 дней) и удаляется из каталога Linthra (`MusicLibraryRepository.removeTracks` + скан), не `rm`. **`trash/` обязан быть вне сканируемого корня библиотеки:** Linux — `getApplicationSupportDirectory()/spotik/trash/` (обычно `~/.local/share/<app-id>/spotik/trash/`), Android — приватный `filesDir/spotik/trash/` (application support/documents dir приложения; SAF-дерево `Music/Ponify` и MediaStore его не видят). Если положить `trash/` внутрь `~/Music/Ponify` или `Music/Ponify`, сканер Linthra вернёт удалённые файлы как новые `add` и сломает tombstone. Учёт — `trash_index` (`mode`: `app_trash` с `trash_path`; `system_trash` — `trash_path IS NULL`, `system_trash_uri`; `termux_trash` — `trash_path` в приватном `$HOME` Termux) для restore/очистки; `scanner_diff` явно игнорирует любой путь вне `library_root` и под `trash/`, плюс тест «`trash/` не сканируется и не порождает `add`». Чистка старше 30 дней — в `sync`/CLI (`rm` только для собственного `trash/` старше 30 дней после проверки `expires_at`). **Android:** перемещение файла в приватный `filesDir/spotik/trash/` и удаление оригинала требуют прав: SAF-пикер должен выдать persistable read+write grant (патч `MainActivity.kt`/`SafDocumentScanner.kt`, §4.3/§4.8): копируем через `ContentResolver.openInputStream` в `filesDir/spotik/trash/` (проверяем размер/`sha256`), затем `DocumentsContract.deleteDocument`; для MediaStore-режима — **сначала** копия в приватный trash (или `mode=system_trash` с `system_trash_uri`), затем `MediaStore.createTrashRequest`/`createDeleteRequest` (consent); если согласие отменено — удалить приватную копию, оригинал не тронут. При отсутствии write grant/consent действие не выполняется и фиксируется в `storage_actions` (`state=pending_user_action`, `reason=no_write_grant|mediastore_consent_required`), статус `needs_storage_permission`; tombstone не применяется к каталогу Linthra до успешного move/consent.
- Файл пропал локально, а трек активен и ранее был → `wanted` со статусом `pending`; если трек никогда не был скачан — тоже `pending` (по правилам ARCHITECTURE §4.5).
- `path` — POSIX-относительный от корня библиотеки; валидация: без `..`, без абсолютных путей, Unicode NFC, ≤255 байт на имя.
- **Секреты (bearer-токен)** в `ponify.sqlite` не хранятся: токен — в `flutter_secure_storage` (Android Keystore / libsecret) для UI. Важно про Linux: `flutter_secure_storage_linux` пишет запись в libsecret **своим ключом/схемой**, и `secret-tool lookup` с произвольными атрибутами её не найдёт. Поэтому для systemd-CLI: **основной путь — `--token-file ~/.config/ponify/token` с правами 0600** (пользователь создаёт вручную `install -m 600` или приложение по явной кнопке «Экспорт токена для CLI» пишет файл и `chmod 0600`), либо приложение дополнительно кладёт **отдельную** запись libsecret с явными атрибутами `service=spotik account=<device_id>` (через Secret Service/`secret-tool store --label='Ponify device token' service spotik account <device_id>`, проверить в spike), и тогда CLI может читать её `secret-tool lookup service spotik account <device_id>` (пакет `libsecret-tools`). Не полагаться на чтение записи `flutter_secure_storage_linux` через `secret-tool`. Токен не передаётся аргументом командной строки и не попадает в логи.

### 4.5. Маппинг path ↔ track_id ↔ локальный трек

- **Linux:** `Track.uri` = абсолютный путь (`/home/alex/Music/Ponify/<rel>`), `source_id='local'`; `rel_path = path.relative(root, track.uri)`; `root` — выбранная папка библиотеки (предлагается `~/Music/Ponify`). Обратное: `uri = path.join(root, rel_path)`.
- **Android SAF:** для предсказуемого маппинга использовать отдельный корень `content://...tree/primary%3AMusic%2FSpotik` (или `...tree/XXXX-XXXX%3AMusic%2FSpotik` для SD-карты); `rel_path` извлекается из document id (`primary:Music/Ponify/<rel>` → `<rel>`, `XXXX-XXXX:Music/Ponify/<rel>` → `<rel>`), а не из `Track.title`; том (`primary`/UUID) сохраняется в `local_tracks.volume`. Для MediaStore-режима «вся музыка» относительный путь восстанавливается по `RELATIVE_PATH/DISPLAY_NAME` и `volumeName` (потребуется небольшое расширение `AndroidMediaLibraryChannel.kt`/`native_audio_file_scanner` или матчинг по имени+размеру+длительности). Для M3U и внешних импортёров на Android нужен **файловый абсолютный путь**, но **не хардкодить `/storage/emulated/0`**: корень тома берётся из `StorageManager.getStorageVolumes()`/`StorageVolume.getDirectory()` (primary → `/storage/emulated/0`, secondary SD/USB → `/storage/XXXX-XXXX`), затем `RELATIVE_PATH`/`rel_path` → `<volumeRoot>/Music/Ponify/<rel>`; для primary это `/storage/emulated/0/Music/Ponify/<rel>`, для secondary — `/storage/XXXX-XXXX/Music/Ponify/<rel>` (`content://` в M3U не писать). На Linux — абсолютный путь от `~/Music/Ponify/<rel>` (реальный `$HOME`).
- **Первичный ключ матчинга:** `rel_path` из манифеста (фетчер/beets раскладывают файлы канонически `$albumartist/$album/$track $title.flac`), поэтому файлы, созданные фетчером, сопоставляются детерминированно без ID3/ISRC. Резерв: совпадение `size_bytes` + `duration_ms` ±2–3 с + теги (title/artist/album); `sha256` — после проверки фетчером/при конфликте.
- **Переименование/перемещение:** существующий `LocalCatalogReconciliation` (`native/linthra_core/src/local_reconcile.rs`) уже определяет moves по тегам; Ponify-модуль сопоставляет новый `uri` со старой записью `local_tracks` по `track_id` (если тот же) и генерирует `update{path}`.
- **Отсутствие ISRC в `Track`:** не расширяем таблицу `tracks`; при необходимости читать ISRC из тегов в Rust-модуле `spotik/scanner_diff.rs` (Vorbis/ID3) только для сопоставления, не меняя модель Linthra.

### 4.6. Хуки и жизненный цикл

1. **Локальный скан завершён** (`LibraryController.scanFoldersWithReport`) → `SpotikSyncService.onLocalScan()` вызывает Rust `scanner_diff::diff_and_enqueue` (читает `ponify.sqlite` + переданные `(uri, rel_path, size, mtime, format)`; при необходимости запускает `sync_now`).
2. **Ручная кнопка «Синк»** (`SpotikSyncScreen`) → `SpotikSyncService.syncNow()` → Rust `sync_once` (mutex/flock): `GET /v1/time` → HLC → diff/outbox → `POST /v1/ops` → `GET /v1/ops?since=cursor` (цикл) → применить `tracks`, обновить `wanted` → записать M3U → статус. Перед вызовом Rust на Android `SpotikSyncService` проверяет `LocalNetworkAccess.blockerFor(serverUri, prompt: LocalNetworkPrompt.userAction)` для ручных действий («Синк», «Проверить соединение», сохранение/подключение); в фоне/по таймеру — `prompt: LocalNetworkPrompt.never` (без диалога; при блокировке статус `needs_local_network_permission`, UI показывает карточку/кнопку). Tailscale-адрес `100.64.0.0/10` (CGNAT) уже классифицируется `LocalNetworkAccess`/`local_network.rs` как локальная сеть; при поднятом VPN `blockerFor` может пропустить запрос, но при VPN без tailnet-маршрута Android 17 всё равно требует `ACCESS_LOCAL_NETWORK`.
3. **Входящие ops:**
   - добавлен/изменён трек без локального файла → `wanted.pending` + `FetcherBridge.enqueue()` (FRB);
   - tombstone → файл в `trash/` **вне корня библиотеки** (30 дней) → `musicLibraryRepository.removeTracks` + скан/`refresh`; на Android: SAF-режим — copy в приватный `filesDir/spotik/trash/` + `DocumentsContract.deleteDocument` (нужен read+write grant, §4.8), MediaStore-режим — copy в приватный trash + `MediaStore.createTrashRequest`/`createDeleteRequest` consent (или `mode=system_trash` + `system_trash_uri`) / Termux; при отказе/отсутствии прав — запись в `storage_actions` (`state=pending_user_action`), статус `needs_storage_permission`, файл и каталог не трогаются;
   - `restore` → трек снова активен → файл из `trash/` (если есть) или `wanted`; на Android SAF — `createDocument`/`openOutputStream` обратно в tree (write grant) или Termux; MediaStore — consent-запрос восстановления (`createTrashRequest(..., false)`/`createWriteRequest` для `system_trash`, либо copy из приватного trash); при отсутствии прав — `wanted`/`storage_actions(pending_user_action)`/`needs_storage_permission`;
   - изменения затронули локальные метаданные/пути → `libraryControllerProvider.refresh()`.
4. **Докачка:** Rust `spotik/fetcher.rs` пишет `wanted.json` и вызывает `ponify-fetcher` (Linux — `std::process::Command::new("ponify-fetcher")` с `args(["sync","--wanted",...])`; FRB `spotik_fetcher_trigger`; `fetcher_bridge.dart` не использует `dart:io Process`):
   - Linux: Rust `std::process::Command` + systemd timer (сам фетчер держит flock); код возврата/лог без секретов;
   - Android: `SpotikTermuxChannel` отправляет `RUN_COMMAND` интентом в Termux (`com.termux.RUN_COMMAND`, `com.termux.app.RunCommandService`, `RUN_COMMAND_BACKGROUND=true`, `RUN_COMMAND_ARGUMENTS=["~/bin/ponify-fetcher","sync",...]`, нужно разрешение `com.termux.permission.RUN_COMMAND` и `allow-external-apps=true`), либо кнопка «Докачать» запускает Termux:Widget/скрипт; после загрузки — `termux-media-scan` и скан SAF в приложении (на Android watcher выключен — вызывать `libraryController.scanFolders` по возврату/кнопке).
5. **Удаление на устройстве:** локальный файл исчез, трек активен и был скачан → `wanted.pending` (докачать); если пользователь удалил намеренно через UI → outbox `deleted: true` (tombstone) после grace-периода/подтверждения.
6. **M3U:** после каждого sync/скана писать `liked_newest.m3u8`, `liked_oldest.m3u8`, `top_2026.m3u8` (tmp+rename, UTF-8, `#EXTM3U`). Строки — **только абсолютные файловые пути**: Linux `~/Music/Ponify/<rel>` (реальный `$HOME`), Android `<volumeRoot>/Music/Ponify/<rel>`, где `volumeRoot` — из `StorageVolume.getDirectory()`/`StorageManager.getStorageVolumes()` (primary `/storage/emulated/0`, secondary `/storage/XXXX-XXXX`), а `Music/Ponify/<rel>` — из `rel_path`/`RELATIVE_PATH`; **никаких `content://` URI** и не хардкодить `/storage/emulated/0` для SD/USB (внешние плееры и импортёры `content://` не понимают). На Android запись в общий `Music/Ponify` — через SAF `DocumentsContract.createDocument`/`openOutputStream` в выбранном tree (нужен write grant, §4.8; tmp-документ + replace/rename) либо силами Termux/фетчера; при отсутствии write grant — сохранить текст в приватный `filesDir/spotik/outbox_m3u/` и показать в UI действие «Записать через Termux»/`RUN_COMMAND` (не подменять write широкими правами). На Linux — прямой `std::fs` в `~/Music/Ponify` (tmp+rename). Это отдельный Rust `spotik/m3u.rs`, существующие WebDAV-playlist-функции не трогаем. Проверка импорта M3U на раннере — в §10.

### 4.7. Фоновая синхронизация

- **Linux (конфиг, токен, GUI-уведомление):** основной путь — `spotik_sync` (Rust bin, без Flutter/GTK, переиспользует `spotik` + `http` + `rusqlite`) + systemd user timer (`OnCalendar=*:0/5`, `Persistent=true`, `flock` на `~/.local/state/ponify/sync.lock` + SQLite `busy_timeout`). Конфиг `~/.config/ponify/config.json` (0600 или 0644): `base_url`, `device_id`, `library_root` (`~/Music/Ponify`), `auto_sync`, `wanted_out`, путь к логу; **токен в конфиге не хранится** — **основной путь для CLI — `--token-file ~/.config/ponify/token` (0600)**: пользователь создаёт вручную (`install -m 600`) или приложение по явной кнопке «Экспорт токена для CLI» записывает файл с `chmod 0600`; опционально — **отдельная** запись libsecret с атрибутами `service=spotik account=<device_id>` (приложение пишет её явно/через `secret-tool store`, CLI читает `secret-tool lookup service spotik account <device_id>`, пакет `libsecret-tools` — проверить в spike). Запись `flutter_secure_storage_linux` своим ключом через `secret-tool` не читается — не рассчитывать на неё. Установка юнитов в `~/.config/systemd/user/`, `systemctl --user enable --now ponify-sync.timer`; логи в `~/.local/state/ponify/app.log` + journald, тег `Ponify`, без токенов. **Уведомление GUI:** CLI/systemd не имеет Flutter-UI; результат и статус пишутся в `ponify.sqlite` (`sync_state`, `wanted`), поэтому открытое приложение подхватывает изменения и показывает `SnackBar`/баннер (`sync_chip`/`SpotikSyncScreen`), а при закрытом окне — опционально `notify-send` (если доступны `WAYLAND_DISPLAY`/`DBUS_SESSION_BUS_ADDRESS` и `org.freedesktop.Notifications`), с текстом без секретов; на следующем запуске — статус last sync/ошибка и кнопка «Синк». Пока приложение открыто — дополнительно автосинк по таймеру/после скана/на resume.
- **Android — bootstrap фонового WorkManager (вариант A, предпочтительный, проверить в spike):** Flutter-пакет `workmanager` + `@pragma('vm:entry-point')` функция `spotikCallbackDispatcher()`; инициализация в `main.dart`/`SpotikSyncService`: `Workmanager().initialize(spotikCallbackDispatcher, isInIsolate: true)` и регистрация периодической задачи ≥15 мин (`registerPeriodicTask`, constraints `NetworkType.connected`, `existingWorkPolicy: keep`) + `OneOffTask` для ручного «Синк». В фоновом isolate **не выполняется** `main()`/`LinthraApp`, поэтому callback обязан явно поднять всё нужное:
  1. `WidgetsFlutterBinding.ensureInitialized();`
  2. `DartPluginRegistrant.ensureInitialized();` — регистрация плагинов (`flutter_secure_storage`, `path_provider`, `shared_preferences`) в фоновом isolate (без этого `FlutterSecureStorage()`/`getApplicationSupportDirectory()` бросят `MissingPluginException`);
  3. `LinthraCore.ensureAvailable(); await LinthraBridgeLoader.ensureReady();` — загрузка `liblinthra_core.so` (уже в APK через `hook/build.dart`) и инициализация FRB (как в `lib/main.dart`); `LinthraApplication`/`NativeTls` уже подняты в процессе приложения; на всякий случай `await trustAndroidUserCas()` в try/catch;
  4. чтение токена/device_id через `FlutterSecureStorage` (тот же `SpotikTokenStore`), путь `ponify.sqlite` и `library_root` через `getApplicationSupportDirectory()`/`SharedPreferences` или передать в `inputData`;
  5. проверка `LocalNetworkAccess` в фоне с `LocalNetworkPrompt.never` (без диалога); при блокировке записать статус `needs_local_network_permission`;
  6. вызов Rust `spotik_sync_now(baseUrl, token, deviceId, dbPath, libraryRoot, ...)` через FRB; логировать с тегом `Ponify`; вернуть `true`/`false` из callback (`Workmanager().executeTask`); длинную докачку делает Termux (`RUN_COMMAND`), не WorkManager.
  **Вариант B (если плагин несовместим с AGP 9.1.1/Kotlin 2.4/Flutter 3.47.5):** нативный `SpotikSyncWorker : Worker` (AndroidX WorkManager `androidx.work:work-runtime-ktx`) + JNI-обёртка в Rust (`#[cfg(target_os = "android")] pub extern "system" fn Java_io_github_thezupzup_linthra_SpotikSyncWorker_run(...)` в `spotik/worker.rs`, crate уже зависит от `jni` на Android). **Имя JNI-символа выводится из Kotlin-пакета (`namespace`) и класса:** при смене `namespace`/пакета/бренда (ребрендинг) обновить и символ в Rust (`Java_<underscore-пакет>_SpotikSyncWorker_run`), и файл/пакет `SpotikSyncWorker.kt`, и инструментальный тест; смена только `applicationId` без смены `namespace` символ не меняет, но менять оба синхронно. Worker читает конфиг/токен (Keystore/EncryptedSharedPreferences или через уже сохранённый `flutter_secure_storage`-формат), вызывает Rust `spotik_sync_once` без Flutter-движка, пишет статус в `ponify.sqlite`; `SpotikSyncScheduler` ставит PeriodicWorkRequest (≥15 мин, `NetworkType.CONNECTED`), JNI возвращает код/строку ошибки без секретов. В обоих вариантах: foreground service (dataSync) — только если нужно держать синк при активном UI; Doze/Android 17 — ручная кнопка «Синк» и Termux:Widget всегда остаются надёжным путём; тест WorkManager — на AVD с убитым приложением и `adb logcat`/`dumpsys jobscheduler` (§10).

### 4.8. Android: права на запись/удаление (SAF и MediaStore)

**Факт в апстриме:** `MainActivity.startFolderPick()` запрашивает `ACTION_OPEN_DOCUMENT_TREE` только с `FLAG_GRANT_READ_URI_PERMISSION | FLAG_GRANT_PERSISTABLE_URI_PERMISSION`, `onActivityResult()` и `SafDocumentScanner.walk()` берут `takePersistableUriPermission(..., FLAG_GRANT_READ_URI_PERMISSION)`; в `AndroidManifest.xml` только `READ_MEDIA_AUDIO` (+ `READ_EXTERNAL_STORAGE` до API 32). Прав на запись/удаление в общем `Music/Ponify` у приложения сейчас нет.

**Решение (минимальный патч + fallback, без broad-write):**

1. **SAF read+write grant:** в `MainActivity.kt` в `startFolderPick` добавить `Intent.FLAG_GRANT_WRITE_URI_PERMISSION` к `addFlags(...)`; в `onActivityResult` и `SafDocumentScanner.kt::walk` вызывать `takePersistableUriPermission(treeUri, Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION)`; при `SecurityException`/провайдере без write — откатиться на `READ` и пометить выбор read-only (UI скрывает/деактивирует «Удалить»/«Восстановить»/запись M3U, показывает «Нужен доступ на запись или Termux»; требуемое действие лежит в `storage_actions` как `pending_user_action`).
2. **Запись/удаление через SAF (`SpotikSafChannel.kt`):** `writeM3U` — `DocumentsContract.createDocument` (MIME `audio/x-mpegurl`/`application/vnd.apple.mpegurl`) + `openOutputStream` (tmp-документ → rename/replace, старый удалить); `moveToTrash` — `openInputStream` → приватный `filesDir/spotik/trash/` (сверить размер/`sha256`) → `DocumentsContract.deleteDocument`; `restoreFromTrash` — `createDocument`/`openOutputStream` обратно в tree. В `trash_index`: `mode='app_trash'`, `trash_path` заполнен. Права проверяются перед операцией; при отказе — `storage_actions(state=pending_user_action)` + статус `needs_storage_permission`, файл/каталог не меняются.
3. **MediaStore-режим («All music on this device»):** удаление/перемещение — **сначала** копия файла в приватный `filesDir/spotik/trash/` (чтение аудио разрешено `READ_MEDIA_AUDIO`; `mode='app_trash'`, `trash_path` заполнен), затем `MediaStore.createTrashRequest`/`createDeleteRequest` (API 30+, consent-диалог через `IntentSender`; на API 34/37 проверить) удаляет оригинал из MediaStore; если пользователь отменил consent — приватная копия удаляется, оригинал не тронут, `storage_actions.state='canceled'`. Альтернативно допускается `mode='system_trash'`: без приватной копии (`trash_path IS NULL`), в `trash_index.system_trash_uri` хранится URI/ID MediaStore, восстановление — consent `createTrashRequest(..., false)`/`createWriteRequest` (срок системной корзины не гарантируем — 30 дней наш `expires_at` только для `app_trash`/`termux_trash`). M3U в общий `Music/Ponify` — через SAF tree или Termux (у MediaStore нет API создавать произвольные `.m3u8` в произвольной папке без broad-write). Consent-запрос запускается **только по действию пользователя** (кнопка «Удалить»/«Восстановить»/«Записать M3U»), не из фонового sync; фоновый sync при отсутствии прав/consent создаёт запись `storage_actions(action, state='pending_user_action', reason=...)` и статус `needs_storage_permission` (в `wanted` storage-действия не пишутся).
4. **Termux fallback:** `SpotikTermuxChannel` `RUN_COMMAND` (`~/bin/ponify-fetcher`/`spotik-storage`) для tombstone/удаления **не выполняет голый `rm` исходника**: скрипт сначала копирует файл в trash (`$HOME/.local/share/spotik/trash/<track_id>/<name>` — приватный каталог Termux вне `Music/Ponify`, недоступный сканеру; либо в приватный trash приложения через SAF/MediaStore) и сверяет размер/`sha256`, и только затем удаляет оригинал (`mv` в пределах своего trash допустим как copy+remove после проверки); в `trash_index` — `mode='termux_trash'`, `trash_path` = путь в Termux trash (restore — обратная копия через Termux `RUN_COMMAND`; приложение не читает приватный `$HOME` Termux напрямую). Голый `rm` в Termux-скрипте допускается **только** для чистки `trash/` старше 30 дней (по `expires_at`) или уже скопированного в trash файла после успешной проверки. M3U — запись в `<volumeRoot>/Music/Ponify` (у Termux свои права; `volumeRoot` — из `StorageVolume`, не хардкод `/storage/emulated/0` для secondary volume); UI предлагает кнопку «Выполнить через Termux» и показывает статус.
5. **Без `MANAGE_EXTERNAL_STORAGE`/`WRITE_EXTERNAL_STORAGE`:** манифест не расширяем; `SpotikSafChannel.kt` не выполняет тяжёлую работу на platform thread (по аналогии с `PlatformChannelWorker`, см. `check_android_channel_threading.py`).
6. **Тесты API 34 и API 37:** (а) пикер выдаёт persistable read+write grant, `contentResolver.persistedUriPermissions` содержит `isWritePermission=true`; (б) `writeM3U` создаёт/перезаписывает `*.m3u8` в `Music/Ponify`; (в) tombstone с реальным файлом: файл копируется в `filesDir/spotik/trash/`, оригинал удаляется `deleteDocument`, восстановление возвращает файл; (г) read-only провайдер/отказ write → `storage_actions(pending_user_action)` + `needs_storage_permission`, оригинал цел; (д) MediaStore-режим: `createDeleteRequest`/`createTrashRequest` consent — подтверждение удаляет оригинал (приватная копия остаётся в trash), отмена удаляет приватную копию и не меняет файл/каталог; `mode=system_trash` (`trash_path NULL`, `system_trash_uri`) restore consent; (е) Termux fallback: copy-to-trash + сверка + удаление оригинала, restore из `termux_trash`, `expires_at`/очистка старше 30 дней. Для API 37 — отдельный образ/устройство (см. §9–10); если образа API 37 нет — зафиксировать и прогнать API 34 + unit/instrumentation-тесты прав.

---

## 5. Карта патчей по файлам (сводно)

| Область | Новые файлы | Минимальные правки существующих |
|---|---|---|
| Rust-ядро sync | `native/linthra_core/src/spotik/*` (HTTP/HLC/редьюсер/SQLite/outbox/M3U/fetcher Process), `src/api/spotik.rs`, `src/bin/spotik_sync.rs` | `src/lib.rs` (+1 строка), `src/api/mod.rs` (+1 строка), `Cargo.toml` (serde/serde_json при необходимости, `[[bin]]`) |
| Dart-фича | `lib/features/spotik/**` (тонкий UI/контроллеры/secure token store; без HTTP/SQLite/редьюсера/`Process.start`) | — |
| Навигация | — | `lib/app/routes.dart`, `lib/app/router.dart`, `lib/features/settings/hub/settings_categories.dart`, `lib/features/settings/hub/connections_settings_screen.dart` |
| Жизненный цикл/хуки | — | `lib/app/application_container.dart`, `lib/app/application_lifecycle.dart`, `lib/app/linthra_app.dart`, `lib/features/library/library_controller.dart`, опц. `library_screen.dart`/`home_shell.dart` |
| Android | `SpotikTermuxChannel.kt`, `SpotikSafChannel.kt`, при нативном фоне `SpotikSyncWorker.kt`/`SpotikSyncScheduler.kt`; при `workmanager` — `spotikCallbackDispatcher` в Dart | `AndroidManifest.xml` (permissions/queries; без broad-write), `MainActivity.kt` (регистрация каналов + read+write grant в `startFolderPick`/`onActivityResult`), `SafDocumentScanner.kt` (takePersistable READ or WRITE), `android/app/build.gradle`/`pubspec.yaml` (WorkManager, если нужен), `applicationId`/бренд/JNI-символ при смене namespace |
| Linux | `contrib/systemd/ponify-sync.service`, `ponify-sync.timer`, `scripts/build_spotik_sync.sh` (опц.); конфиг `~/.config/ponify/config.json` (без токена) | — (bin собирается cargo из того же crate); токен — `secret-tool`/`token` 0600; GUI-статус через `ponify.sqlite` + `notify-send`/баннер |
| Локализация | `lib/l10n/app_ru.arb` | `app_en.arb` (новые ключи), `lib/core/models/app_language.dart`, `lib/features/language/app_language_controller.dart` |
| M3-полировка | `lib/app/artwork_palette.dart` (новый, опц.), `assets/fonts/*` | `pubspec.yaml`, `lib/app/brand_theme.dart`, `lib/app/theme.dart`, `lib/app/linthra_app.dart`, `lib/features/appearance/*`, `lib/features/library/widgets/*`, `lib/shared/widgets/*` (Material Symbols точечно) |
| Guardrails/CI | — | при необходимости `scripts/network_destinations.json`, `scripts/tracker_policy.json`, `docs/audits/dependency-licenses.md`, `test/tooling/*` (обновлять только после ревью); `scripts/check_pr_security_surface.py` не ослаблять |

---

## 6. Material 3 / M3 Expressive: план встраивания

### 6.1. Что уже есть в Linthra

- `useMaterial3: true`; `ColorScheme.fromSeed` (но затем поверхности перезаписываются фиксированными серо-фиолетовыми цветами `AppColors`), `Typography.material2021`, широкий набор тем компонентов (`ThemeData` в `lib/app/theme.dart`).
- Экраны: Onboarding; Library (Songs/Albums/Artists, поиск, быстрый поиск, мультивыбор, сортировки); Folders; Playlists / Favorites / Smart mixes; Album/Artist detail; Downloads; Settings hub (+ Connections, Music & playback, Downloads & storage, Language, Appearance, Diagnostics, About, Support, Report a bug, Audiobooks); Now Playing (обложка, лирика, очередь, sleep timer, Cast, ошибки); Mini-player; очереди в `ModalBottomSheet` и боковой панели; адаптивные `NavigationBar`/`NavigationRail` и двухпанельные layout'ы.
- Компоненты: `Card`, `ListTile`, `FilledButton`/`OutlinedButton`/`TextButton`/`IconButton`, `TabBar`, `ModalBottomSheet`, `SnackBar`, `Dialog`, `PopupMenu`, `ChipTheme`, кастомные `WavySeekBar`/`WavyProgressIndicator`, `FocusRing`, `ArtworkImage`, `EmptyState`.
- Чего нет: dynamic color (Monet), палитры из обложки/обоев/`matugen`, бандл-шрифтов (Roboto Flex), Material Symbols, M3 Expressive-компонентов (`material_3_expressive`/`material_ui`), `Typography.material2025()`, ru-локализации, слияния «системной» палитры с текущими бренд-палитрами, темы из обложки на экране Now Playing (сейчас только размытый фон).

### 6.2. Зависимости (версии из pub.dev API на 2026-12-29 — проверить в spike)

| Пакет | Версия | Роль |
|---|---|---|
| `material_ui` | **1.14.0** (проверить в spike) | официальная Material UI библиотека Flutter (M3-компоненты/токены; подключать точечно, проверить совместимость с `flutter/material.dart` и Flutter 3.47.5, не переписывать все импорты сразу) |
| `dynamic_color` | **2.1.0** (проверить в spike) | `DynamicColorBuilder` → системная палитра обоев на Android 12+ (Pixel Monet), `null` на Linux |
| `material_3_expressive` | **1.2.5** (проверить в spike) | M3 Expressive-компоненты (split button, expressive loading, FAB/кнопки и пр.) — использовать vs `material_ui` по факту spike, не дублировать |
| `material_symbols_icons` | **4.2960.0** (проверить в spike) | `Symbols.*` (Material Symbols Rounded/Outlined); проверить офлайн-бандл шрифта (при необходимости положить TTF в `assets/fonts`) |
| `material_color_utilities` | **0.13.1** (проверить в spike) | генерация схем из seed/изображения (обычно транзитивно; объявить, если используем `DynamicSchemeVariant.expressive` напрямую) |
| шрифты | **Roboto Flex** (OFL, кириллица; проверить в spike) | бандлить вариативный TTF в `assets/fonts/` (`pubspec.yaml: flutter.fonts`); Google Sans Flex без кириллицы — не брать |

`google_fonts` не нужен: приложение офлайн-first, шрифт кладём ассетом. Точные версии зафиксировать в `pubspec.yaml` + `pubspec.lock` (обновлять lock только закреплённым Flutter 3.47.5; F-Droid-сборка требует `--enforce-lockfile`).

### 6.3. Источники палитры

1. **Android 12+ / Pixel:** `DynamicColorBuilder` в `lib/app/linthra_app.dart` даёт `lightColorScheme`/`darkColorScheme` из обоев; при наличии — основа темы (Monet). На Linux `DynamicColorBuilder` возвращает `null` → fallback.
2. **Linux (и Android по выбору):** палитра из обложки текущего трека — `ColorScheme.fromImageProvider(provider: artworkImageProvider(uri), brightness: ...)` с `DynamicSchemeVariant.expressive`/`content` (или через `material_color_utilities` по доминирующим цветам), кэш по `artworkUri`, debounce на смену трека; fallback — фиксированный seed Ponify. Опционально watcher `~/.config/ponify/matugen.properties` (как в `ARCHITECTURE.md` §5.3) — читать в отдельном провайдере темы.
3. **Ручные режимы:** «Обои/Система», «Обложка», «Seed Ponify», встроенные палитры Linthra (сохранить classic/neon/gold/blackWhite как варианты). Кастомная палитра за спонсорство в форке не должна блокировать выбор темы: в `linthra_app.dart` убрать зависимость `mayApplyCustomPalette` от `supporterEntitlement` (или заменить на свой контроллер темы), карточку спонсорства не трогать.

### 6.4. Точечные правки темы

- `lib/app/brand_theme.dart`: оставить `BrandPalette`/`BrandPalettes` для совместимости тестов; добавить адаптер `BrandPalette` ↔ `ColorScheme` или новый `SpotikThemeSpec` (источник + seed/scheme).
- `lib/app/theme.dart`: новый `AppTheme.fromColorScheme(ColorScheme scheme, {required Brightness brightness})`, который **не** перезаписывает `surfaceContainer*` фиксированными цветами; `Typography.material2025()` (если доступно в Flutter 3.47.5/material_ui, иначе `material2021` с явным `fontFamily: 'RobotoFlex'`); расширить радиусы в `lib/app/dimens.dart` (4/8/12/16/20/28/32/48) и motion/springs там, где доступны API Flutter; существующие `light/dark(palette)` оставить как fallback.
- `lib/app/linthra_app.dart`: `DynamicColorBuilder` (или провайдер `themeSpecProvider`), подписка на текущую обложку (`nowPlayingProvider`/`playbackControllerProvider`), выбор light/dark схемы по `ThemeMode`, передача в `AppTheme`.
- `lib/features/appearance/appearance_settings_screen.dart` + новый `theme_source_card.dart`: выбор источника палитры (Система/Обои, Обложка, Seed, Встроенная), предпросмотр; текущие `ThemeModeCard`/`_VariantGrid`/`CustomThemeCard` переиспользуются.
- `lib/app/routes.dart`/`router.dart`: экран Splash/Onboarding можно оставить; для Now Playing палитра применяется глобально при смене трека.
- Иконки: постепенно `Icons.*` → `Symbols.*` в `home_shell.dart`, `settings_categories.dart`, `player/widgets/*`, `shared/widgets/*`; массовую замену всех 882 файлов не делаем (риск конфликтов с апстримом), но в затронутых экранах и шапке — сразу.
- Тесты: `test/app/theme_contrast_test.dart` и golden/theme-тесты обновить под новые палитры; добавить юнит-тест выбора палитры (dynamic/artwork/seed fallback) и golden для Sync-экрана.

### 6.5. Новые экраны/компоненты Ponify в M3-стиле

- Экран «Синк» (`sync_screen.dart`): `Scaffold` + `AppBar(title: 'Синк')`, секции `Card`/`surfaceContainer*`: статус соединения (URL, health), last sync, cursor/seq, счётчики `pending outbox / missing / needs_manual / failed`, список `wanted` с состояниями, кнопки `FilledButton.icon(Symbols.sync, 'Синк')`, `OutlinedButton.icon(Symbols.download, 'Докачать')`, настройки (сервер, токен — `TextField(obscureText)`, device_id, автосинк, докачивать отсутствующие, корень библиотеки). Ошибки — `SnackBar`/`Card`, без секретов.
- `sync_chip.dart`: `AssistChip`/`ActionChip`/`IconButton` с `Badge`/progress-индикатором; на широком экране — в `HomeShell`/`LibraryScreen` AppBar, на узком — в Settings/Connections.
- `spotik_settings_section.dart`: форма по образцу `LocalMusicSettingsSection`/`ProviderSummaryCard` (Card + `SettingsCardTitle` + `ListTile`/`SwitchListTile` + кнопки), валидация URL, сохранение токена в secure storage.

---

## 7. Команды сборки, проверки и кодогенерации

Все команды выполнять в каталоге форка (например, `~/dev/spotik/app` или временный `/tmp/opencode/...`), не в основном репозитории Ponify.

### 7.1. Подготовка окружения (после согласия Алексея)

```bash
# Linux native-пакеты (Fedora 45; сейчас отсутствуют gtk3-devel/libsecret-devel/mpv*)
sudo dnf install clang cmake ninja-build pkgconf-pkg-config \
  gtk3-devel xz-devel libsecret-devel mpv-libs mpv-devel

# Flutter 3.47.5 в .tool/flutter (без sudo, без глобальной установки)
./scripts/setup_flutter.sh
export PATH="$PWD/.tool/flutter/bin:$PATH"
flutter --version          # ожидается Flutter 3.47.5

# Rust 1.100.0 + Android-таргеты
rustup toolchain install 1.100.0 --profile minimal \
  --target aarch64-linux-android \
  --target armv7-linux-androideabi \
  --target x86_64-linux-android \
  --target i686-linux-android
rustup override set 1.100.0  # в каталоге форка (не менять глобальный default)
rustc --version              # ожидается 1.100.0 (в каталоге форка)

# Android SDK (обязательный шаг Дня 0)
export ANDROID_HOME="$HOME/Android/Sdk"
export PATH="$ANDROID_HOME/cmdline-tools/latest/bin:$ANDROID_HOME/platform-tools:$PATH"
sdkmanager "platforms;android-37" "ndk;28.2.13676358"
# Если `flutter doctor -v` сообщает другой flutter.ndkVersion — поставить его:
# sdkmanager "ndk;<версия из flutter.ndkVersion>"

# Кодогенерация FRB (только когда добавляем/меняем FRB-API Ponify)
cargo install flutter_rust_bridge_codegen --version 2.11.1 --locked
```

### 7.2. Сборка и проверка Linux

```bash
flutter config --enable-linux-desktop
flutter pub get --enforce-lockfile
flutter analyze
flutter test
./scripts/verify_linux.sh                 # формат, анализ, тесты, runner-check, аудио-smoke, release build
flutter build linux --release             # -> build/linux/x64/release/bundle/linthra
./build/linux/x64/release/bundle/linthra  # запуск (Wayland/niri)
```

Артефакт: `build/linux/x64/release/bundle/` (`linthra`, `lib/libflutter_linux_gtk.so`, `data/flutter_assets`, `lib/liblinthra_core.so`). Запуск с логом:

```bash
mkdir -p artifacts
./build/linux/x64/release/bundle/linthra > artifacts/linux-run.log 2>&1 &
# затем: grim artifacts/linux-screen.png; playerctl -l; cat artifacts/linux-run.log
```

### 7.3. Сборка и установка Android

```bash
flutter pub get --enforce-lockfile
flutter build apk --debug                 # -> build/app/outputs/flutter-apk/app-debug.apk
# релиз (для форка — своим keystore; без keystore APK будет unsigned):
# flutter build apk --release
# flutter build appbundle --release
# flutter build apk --release --split-per-abi

adb install -r build/app/outputs/flutter-apk/app-debug.apk
adb shell am start -n io.github.thezupzup.linthra/.MainActivity
# если в форке сменён applicationId/namespace — подставить новый id:
# adb shell am start -n <new.application.id>/.MainActivity
adb logcat -c
adb logcat -s Flutter Ponify AndroidRuntime
adb exec-out screencap -p > artifacts/android-screen.png
```

Проверка, что Rust-ядро попало в APK: `python3 scripts/check_apk_rust_core.py build/app/outputs/flutter-apk/app-debug.apk`.

### 7.4. Rust / FRB / guardrails

```bash
cargo test --locked --manifest-path native/linthra_core/Cargo.toml
cargo clippy --locked --manifest-path native/linthra_core/Cargo.toml --all-targets -- -D warnings
flutter_rust_bridge_codegen generate      # после изменения native/linthra_core/src/api/*
./scripts/verify_native.sh                # если установлены rust/ruff/ctest (опционально)
./scripts/verify_android.sh               # analyze/test/guardrails + debug APK
```

### 7.5. Готовые артефакты (быстрый baseline без сборки)

Для проверки поведения на niri/AVD можно сначала скачать с GitHub Releases `v0.2.15`: `Linthra-v0.2.15-x86_64.flatpak` (или `linux-x64.tar.gz`) и `linthra-v0.2.15-arm64-v8a-release-signed.apk` / universal APK. Они не заменяют spike (нужна сборка из исходников для форка), но дают эталон «как выглядит/работает апстрим» до установки тулчейна. Наличие/имена/размеры ассетов проверить после полного клона/в spike (данные выше — из GitHub API на 2026-12-29).

---

## 8. Риски и меры

| Риск | Оценка/проявление | Мера |
|---|---|---|
| Молодость проекта (87 ★, 0.2.x, один основной мейнтейнер) | частые изменения, возможные регрессии, ломающие API | пин на теге `v0.2.15`; upstream remote только для чтения; минимальные патчи; `git diff` с апстримом компактный; отдельный `applicationId` для форка |
| AGPL-3.0-or-later | распространение форка требует исходников; бренд | личное использование без публикации ок; при раздаче — публиковать форк с `LICENSE`/нотисами и не называть официальным Linthra; `applicationId`/имя сменить; производные при смене ID: `adb shell am start -n <new.id>/.MainActivity`, MPRIS `org.mpris.MediaPlayer2.linthra`, `.desktop`/Flatpak/`metadata` ID, `AppInfo.name`, тесты |
| Объём кода/тестов | ~310 тыс. строк, 846 тестов, 1259 l10n-ключей; патч темы/настроек может задеть guardrail-тесты | не переписывать; добавлять новое в `features/spotik` и `native/.../spotik`; тесты/guardrails обновлять точечно (после ревью) |
| `trash/` внутри корня библиотеки / нет прав на удаление | сканер Linthra вернёт удалённые файлы как новые `add`, tombstone сломается; Android SAF выдан только read-grant, MediaStore — только `READ_MEDIA_AUDIO` | `trash/` только в application support/data dir приложения (на Android — приватный `filesDir/spotik/trash/`, недоступный SAF/сканеру); явное исключение в `scanner_diff` + тест «trash не сканируется»; минимальный патч SAF-пикера на read+write grant (`MainActivity.kt`/`SafDocumentScanner.kt`), `DocumentsContract.deleteDocument`/`createDocument`, для MediaStore — `MediaStore.createDeleteRequest`/`createTrashRequest` consent, fallback Termux; при отсутствии прав — `needs_storage_permission` без удаления; тесты API 34/37 |
| `Process.start` в Dart / `check_pr_security_surface.py` | guardrail блокирует `Process.run/start/runSync/startSync/killPid` и `runInShell` в Dart; запуск `ponify-fetcher` из Dart невозможен без изменения guardrail | запуск fetcher в Rust `std::process::Command` (`spotik/fetcher.rs`, FRB `spotik_fetcher_trigger`); `fetcher_bridge.dart` без `dart:io Process`; guardrail не ослаблять (иначе только после отдельного ревью и с тестом) |
| Guardrails зависимостей и Android-каналов | `scripts/check_pr_security_surface.py` (полный перечень sensitive-путей и добавлений — сразу под таблицей, не сокращён); `docs/audits/dependency-licenses.md` (новые пакеты M3/workmanager должны быть AGPL-совместимы); `scripts/check_tracker_dependencies.py` + `tracker_policy.json`; `scripts/check_android_channel_threading.py` (MainActivity/`PlatformChannelWorker`/`SafDocumentScanner` не ломать); `scripts/check_network_destinations.py` (литералы хостов/IP, включая тестовые `10.0.2.2`/`127.0.0.1`) | прогонять `python3 scripts/check_pr_security_surface.py`, `check_tracker_dependencies.py`, `check_android_channel_threading.py`, `check_network_destinations.py`, `check_secrets.sh`; новые зависимости/license-аудит/списки хостов обновлять после ревью; `pubspec.lock` обновлять только закреплённым Flutter; новые Kotlin-каналы (`SpotikSafChannel`, `SpotikTermuxChannel`) не смешивать с тяжёлой работой на platform thread (использовать `PlatformChannelWorker`) |
| Flutter Linux на niri/Wayland | GTK3-эмбеддер; возможны проблемы с фокусом/декорациями/масштабом | проверить в spike; запасной вариант `GDK_BACKEND=x11`/XWayland; Flatpak-бандл как альтернатива |
| Тулчейн не совпадает с ноутбуком | Rust 1.96 vs 1.100, нет Flutter, нет platform 37/NDK, нет GTK/libsecret/mpv dev | `scripts/setup_flutter.sh`, `rustup toolchain install 1.100.0`, `sdkmanager`, `dnf install` (после согласия); проверить `flutter doctor -v` |
| Android-автоматика/Tinydroid | Flutter APK может не ставиться/не работать в Tinydroid; Doze/Android 17 ограничивают фон | запасной AVD `Joty_API34` headless; WorkManager + ручная кнопка + Termux RUN_COMMAND; тест в spike |
| M3-полировка ломает тесты контраста/золотые тесты/спонсорскую палитру | `theme_contrast_test.dart`, кастомная палитра привязана к GitHub-спонсорству | тема как отдельный слой (`AppTheme.fromColorScheme`), существующая палитра — fallback; новые deps проверить на совместимость с AGP 9.1/Flutter 3.47.5; dynamic_color на Linux = null |
| Новые зависимости и guardrails апстрима | `check_network_destinations.py` (литералы хостов/IP в коде), `check_tracker_dependencies.py` (`tracker_policy.json`), `check_flutter_sdk_update.py`, `check_toolchain_pins` | добавлять новые расширения после ревью и обновлять соответствующие списки/тесты; `pubspec.lock` обновлять только закреплённым Flutter |
| 1259 строк перевода на ru | большой объём, часть ключей может отсутствовать | частичный `app_ru.arb` (+ fallback на en в gen-l10n), приоритет: оболочка/настройки/Ponify/плеер; перевод отдельными PR |
| Фон на Android с Flutter WorkManager | плагин может конфликтовать с AGP 9/Kotlin 2.4/Flutter 3.47; в фоновом isolate не регистрируются плагины/FRB сами | проверить в spike с AVD: bootstrap `WidgetsFlutterBinding.ensureInitialized()` → `DartPluginRegistrant.ensureInitialized()` → `LinthraCore.ensureAvailable()` → `LinthraBridgeLoader.ensureReady()` → `FlutterSecureStorage` → Rust `spotik_sync_now`; запасной вариант — нативный `SpotikSyncWorker` + JNI в Rust (`jni` уже в crate), либо foreground/manual + Termux |
| `ACCESS_LOCAL_NETWORK` (Android 17 / targetSdk 37) | запросы к локальной сети, включая Tailscale `100.64.0.0/10` (CGNAT), могут блокироваться без разрешения; `Joty_API34` это не проверяет; ручная проверка Tailscale значима только на API 37 (на API 34 разрешение не enforced) | интегрировать с `LocalNetworkAccess` (`local_network_access.dart`/`local_network.rs`): ручные действия — `LocalNetworkPrompt.userAction`, фон/таймер — `never` без диалога; статус `needs_local_network_permission` + карточка/кнопка; проверка на API 37 (AVD/устройство) или unit-тест; VPN-интерфейс учитывается; провал на API 37 — No-Go |
| Локальная схема и миграции | нельзя ломать `linthra.sqlite` (drift-совместимость) | отдельный `ponify.sqlite`, отдельные миграции в Rust; таблицу `tracks` не менять |
| Android SAF/MediaStore права, пути и M3U | `Track.uri` — `content://`, не путь; M3U с `content://` не импортируется; базовый picker только read-grant (`FLAG_GRANT_READ_URI_PERMISSION`), в манифесте только `READ_MEDIA_AUDIO`; жёсткий `/storage/emulated/0` ломает secondary volume | отдельный корень SAF `Music/Ponify` + rel path/volume из document id; MediaStore — `RELATIVE_PATH`/`DISPLAY_NAME`; M3U — абсолютные `<volumeRoot>/Music/Ponify/<rel>` из `StorageVolume`/`RELATIVE_PATH` (primary `/storage/emulated/0`, secondary `/storage/XXXX-XXXX`), не `content://` и не хардкод; read+write grant в SAF-пикере (`MainActivity.kt`/`SafDocumentScanner.kt`) или `MediaStore.createDeleteRequest`/`createTrashRequest` consent/Termux; тесты API 34/37 и импорт M3U на раннере |
| Секреты и Linux-фон | токен сервера, device_id; `spotik_sync` без GUI; `flutter_secure_storage_linux` пишет своим ключом | основной путь Linux CLI — `--token-file ~/.config/ponify/token` 0600 (вручную или экспорт из приложения), опционально отдельная запись libsecret `service=spotik account=<device_id>` (`secret-tool store/lookup`; проверить в spike), не читать запись плагина чужими атрибутами; конфиг `~/.config/ponify/config.json` без токена; в логах/`ponify.sqlite`/M3U/URL-логах токенов нет; GUI-статус через `ponify.sqlite` + баннер/SnackBar/`notify-send` (без секретов) |
| Непроверенные данные аудита | SHA тега/полный список тегов, размеры релизов, версии pub.dev (`material_ui 1.14.0`, `dynamic_color 2.1.0`, `material_3_expressive 1.2.5`, `material_symbols_icons 4.2960.0`, `material_color_utilities 0.13.1`) | перепроверить после полного клона (`git fetch --tags --force`), `pub.dev`/`flutter pub get` и в spike; зафиксировать точные версии в `pubspec.lock` |

**Sensitive-пути и добавления `scripts/check_pr_security_surface.py` (полный перечень, не сокращать):**

- `SENSITIVE_PATH_RULES` (regex, применять без сокращений): `^\.github/(?!ISSUE_TEMPLATE/|PULL_REQUEST_TEMPLATE|FUNDING\.)`; `^(?:scripts|tool|tools)/`; `^(pubspec\.ya?ml|pubspec\.lock)$`; `^android/.*(AndroidManifest\.xml|\.gradle(?:\.kts)?|gradle\.properties)$`; `^android/.*/res/xml/`; `^(?:android|ios|macos|windows)/.*\.(?:kt|java|swift|m|mm)$`; `(?:^|/)gradle/wrapper/`; `^\.[a-z0-9]+-version$`; `^(?:linux|native)/.*\.(?:cc|cpp|cxx|c|h|hpp|hxx|rs|cmake)$`; `(?:^|/)CMakeLists\.txt$`; `^hook/`; `(?:^|/)Cargo\.(?:toml|lock)$`; `(?:^|/)analysis_options\.ya?ml$`; `(?:^|/)(?:LICENSE|COPYING|NOTICE)(?:$|\.)`; `(?:^|/)key\.properties$|\.(?:jks|keystore)$`; `^metadata/.*\.ya?ml$`; `^lib/.*(?:auth|credential|token|session|secure|secret)` (case-insensitive); `^lib/.*(?:network|http|client|socket|provider|source)` (case-insensitive); `^lib/.*(?:database|repository|store|storage|persistence|cache)` (case-insensitive); `(?:^|/)\.gitattributes$`; `(?:^|/)CODEOWNERS$`; `^(?:\.gitmodules|\.github/dependabot\.ya?ml)$`.
- `SENSITIVE_ADDITION_RULES`: `\b(?:HttpClient|WebSocket|Socket)\b|package:http/|\bhttp\.(?:get|post|put|delete|patch)\b`; `\b(?:SharedPreferences|FlutterSecureStorage|File|Directory|RandomAccessFile)\s*\(`; `\b(?:writeAsString|writeAsBytes|openWrite|setString|setStringList)\s*\(`; `\b(?:MethodChannel|EventChannel)\s*\(`; `\b(?:authorization|bearer|access[_-]?token|api[_-]?key|password|credential)\b` (case-insensitive, кроме prose-файлов); `\b(?:schemaVersion|MigrationStrategy|createIndex|alterTable)\b`.
- `BLOCKED_ADDITION_RULES`: `Process.(?:run|runSync|start|startSync|killPid)`, `runInShell` (кроме явного `false`), `dart:ffi`/`package:ffi/`/`DynamicLibrary`/`NativeApi`, `pull_request_target`, `write-all`, download-and-execute; исключения `BLOCKED_RULE_REVIEWED_PATHS` — только `^hook/build\.dart$` и `^lib/core/native/[^/]+\.dart$`.

---

## 9. Чек-лист spike (1–2 дня)

Цель: доказать, что форк Linthra собирается, запускается на обеих платформах, сканирует 20 FLAC, читается в `adb logcat`, и что в него бесконфликтно встраивается каркас Ponify (маршрут + Rust/FRB-вызов/заглушка синка). Таймбокс 1–2 дня; артефакты — в `~/dev/spotik/artifacts/spike-<timestamp>/` или `/tmp/opencode/spike/`.

### День 0 / предусловие (после согласия)

- [ ] Клон форка в отдельный каталог, checkout тега `v0.2.15` (`6e98e76729624f158838e5a1c3bacdd1ad2e8c37`) или `main` `b87cdde…`; зафиксировать `git rev-parse HEAD` и `git status` в `artifacts/audit.txt`.
- [ ] Установить/проверить тулчейн по §7.1: `flutter --version` = 3.47.5, `rustup override set 1.100.0` в каталоге форка, `rustc --version` = 1.100.0 + 4 Android target, JDK 17, `sdkmanager` packages — **обязательно** `sdkmanager "platforms;android-37" "ndk;28.2.13676358"` (если `flutter doctor -v`/`flutter.ndkVersion` называет другую версию NDK — поставить её), `pkg-config --exists gtk+-3.0 libsecret-1`, `ldconfig -p | grep libmpv`.
- [ ] Проверить базовые тесты до изменений: `flutter pub get --enforce-lockfile`, `flutter analyze`, `flutter test`, `cargo test --locked --manifest-path native/linthra_core/Cargo.toml` (лог в `artifacts/`). Если `cargo` на 1.96 не собирает lock — переключиться на 1.100.0 и записать.

### День 1: Linux + сканирование

- [ ] `flutter build linux --release` → `build/linux/x64/release/bundle/linthra`; время сборки и предупреждения в лог.
- [ ] Запуск на niri/Wayland (`WAYLAND_DISPLAY=wayland-1`): окно появляется, UI рисуется; `grim artifacts/linux-launch.png`; `artifacts/linux-run.log` без фатальных ошибок.
- [ ] Создать тестовую папку `~/Music/Ponify-test` с **20 FLAC** (например, сгенерировать `ffmpeg -f lavfi -i sine=...` или скопировать имеющиеся FLAC; проверить `ffprobe`).
- [ ] В приложении выбрать папку, сделать Rescan; убедиться, что в библиотеке 20 треков (UI + при необходимости `sqlite3` по `linthra.sqlite` или `flutter test`), отсортировать/найти; один трек запустить, зафиксировать `PlaybackState`/звук и `playerctl -l` (MPRIS `org.mpris.MediaPlayer2.linthra`); `grim artifacts/linux-library.png`.
- [ ] Проверить `--version` CLI (`./.../linthra --version`) — подтверждает, что раннер запускается headless-путём до окна.
- [ ] Если базовый build Linux не проходит из-за пакетов/GTK — зафиксировать точную ошибку; попробовать готовый `Linthra-v0.2.15-x86_64.flatpak`/`tar.gz` как диагностику (не засчитывать как замену сборке).

### День 1–2: Android

- [ ] Поднять Tinydroid (`ARCHITECTURE.md` §8.2.1) и/или AVD `Joty_API34` headless; `adb devices`.
- [ ] `flutter build apk --debug` (или `--release`); `python3 scripts/check_apk_rust_core.py ...`; `adb install -r ...`.
- [ ] Запуск, `adb logcat -c`, `adb logcat -d > artifacts/android-logcat.txt`; скриншот `adb exec-out screencap -p > artifacts/android-screen.png`.
- [ ] Запушить 20 FLAC: `adb shell mkdir -p /sdcard/Music/Ponify-test && adb push <flac> ...`; в приложении выбрать папку (SAF) или «All music on this device» (MediaStore), просканировать; проверить 20 треков и (по возможности) воспроизведение; повторный `logcat` без ANR/фаталов.
- [ ] Зафиксировать, работает ли UI-автоматизация (`adb shell input tap`/`uiautomator dump`) для SAF-выбора; если SAF недоступен в Tinydroid — описать точную точку клика/альтернативу (MediaStore/ADB-разрешение `READ_MEDIA_AUDIO`).
- [ ] **SAF read+write grant (API 34 и API 37, если доступен образ):** после минимального патча `MainActivity.kt`/`SafDocumentScanner.kt` (§4.8) проверить, что `persistedUriPermissions` содержит `isWritePermission=true` для `Music/Ponify`; если провайдер/устройство не даёт write — зафиксировать и убедиться, что UI уходит в read-only + Termux/MediaStore consent fallback. Проверить `MediaStore.createDeleteRequest`/`createTrashRequest` consent-диалог (отмена не удаляет файл).

### День 2: каркас Ponify-патча (минимальный, на ветке форка)

- [ ] Добавить маршрут `/settings/spotik`, пункт в `settings_categories.dart`, `SpotikSyncScreen` (заглушка «Ponify не настроен») и `SpotikSettingsCard` в Connections; убедиться, что `flutter analyze`/`flutter test` зелёные (обновить только упавшие из-за нового route/строки тесты, если нужно).
- [ ] **Обязательно** добавить минимальный Rust-модуль `native/linthra_core/src/spotik/` с функцией `spotik_status() -> String` (например, `"not_configured"`), экспортировать в `src/api/spotik.rs`, выполнить `flutter_rust_bridge_codegen generate` (2.11.1) и вызвать из Dart-экрана; вывести в UI + лог с тегом `Ponify` (`dart:developer`/`log`, Rust `tracing`). Заглушка только на Dart без регенерации FRB не засчитывается.
- [ ] Проверить на Linux: заглушка видна в UI, в логе `Ponify`; на Android: видна в UI, тег `Ponify` в `adb logcat -s Ponify Flutter`.
- [ ] (Желательное) Локальный HTTP-smoke из Rust `crate::http` (`GET /healthz` на крошечном локальном сервере): **только на Linux** (`127.0.0.1:8080`) либо на Android-эмуляторе через `http://10.0.2.2:8080/healthz` (host-loopback AVD; для Tinydroid — `adb reverse tcp:8080 tcp:8080` и `http://127.0.0.1:8080` или не делать); лог в `artifacts/`. Примечание: литерал `10.0.2.2`/`127.0.0.1` в коде/тестах может задеть `check_network_destinations.py` — не коммитить тестовый хост в shipped-код или проверить guardrail.
- [ ] **Проверка `ACCESS_LOCAL_NETWORK`:** на Android 17/API 37 (AVD/устройство, если доступен system image) с `targetSdk 37` проверить: Tailscale-адрес `100.64.0.0/10` классифицируется как локальная сеть; ручной «Синк»/«Проверить соединение» вызывает запрос разрешения только по действию пользователя; фоновый синк — без запроса; при отказе — понятный статус/карточка (`LocalNetworkAccessCard`/Ponify). Ручная проверка с Tailscale значима **только на API 37** (на API 34 разрешение не enforced). Если образ API 37 недоступен — зафиксировать и покрыть `LocalNetworkAccess` unit-тестом (CGNAT/Tailscale, VPN, `userAction` vs `never`), но помнить, что провал на API 37 — основание No-Go. **`Joty_API34` не проверяет это разрешение.**
- [ ] (Для следующего этапа / тест-план §10) Проверить фон WorkManager на AVD: задача выполняется после kill приложения, в фоновом isolate зарегистрированы плагины и FRB, токен читается из `flutter_secure_storage`, `adb logcat -s Ponify` и `adb shell dumpsys jobscheduler` подтверждают запуск; M3U на Android содержит `<volumeRoot>/Music/Ponify/<rel>` (для primary `/storage/emulated/0/Music/Ponify/<rel>`, для secondary volume — `/storage/XXXX-XXXX/...`; не `content://`) и импортируется на раннере.
- [ ] Прогнать `./scripts/verify_android.sh` (или минимум analyze/test + debug APK) и `cargo test --locked`; собрать итоговый отчёт `artifacts/spike-report.md` с версиями, временами сборки, размерами APK/бандла, найденными проблемами и решением **GO/NO-GO** по критериям ADR-0002.

### Критерии зачёта spike

- **GO:** все 8 обязательных пунктов ADR-0002 выполнены (включая обязательные заглушку экрана **и** регенерацию FRB, а также проверку/фиксацию `ACCESS_LOCAL_NETWORK`); артефакты (лог Linux, скриншоты, `logcat`, APK, отчёт) приложены; заглушка Ponify собирается и логируется на обеих платформах; оценка трудозатрат на модуль синка не выросла до «переписать приложение».
- **NO-GO:** не собирается/не запускается Linux либо Android в таймбокс, либо не удаётся автономно установить APK/снять `logcat`, либо минимальный патч ломает значительную часть тестов/архитектуры, либо **проваливается интеграция/проверка `ACCESS_LOCAL_NETWORK` на API 37** (ручной запрос не показывается/блокируется без запроса, фон пытается показать диалог, нет статуса `needs_local_network_permission`). При NO-GO зафиксировать причину в ADR-0002 и переключиться на fallback (PixelPlayer + Looper / Rustify).

---

## 10. Тест-план

### 10.1. Rust (`native/linthra_core`, `cargo test --locked`)

- **HLC:** монотонность при равных/отстающих часах, `counter` при коллизии, сравнение `(ts_hlc, device_id, op_id)`, синхронизация с `/v1/time`; тест-векторы из `docs/protocol-test-vectors.json` (полный снимок + последовательность ops → одинаковый результат с Go-сервером).
- **Редьюсер:** идемпотентность `op_id`, порядок применения (out-of-order, повтор после рестарта), `add/update/delete/restore`, tombstone, конфликты полей по `max(ts, device_id, op_id)`, сохранение `cursor` и применения ops в одной SQLite-транзакции; `apply` не порождает исходящих ops на свои же входящие.
- **Store/outbox:** миграции `ponify.sqlite`, `outbox_ops` (повтор при ошибке/сети, `sent_at`), недоставленные ops переживают рестарт; `busy_timeout`/flock; отсутствие токена в файле БД и логах (тест-маркер секрета не попадает в лог).
- **`scanner_diff`:** Linux-пути (абсолютный `uri` ↔ `rel_path` + `volume`), SAF `content://...tree/primary%3AMusic%2FSpotik/...` и `content://...tree/XXXX-XXXX%3AMusic%2FSpotik/...` → `rel_path`/`volume`, MediaStore `RELATIVE_PATH/DISPLAY_NAME`/`volumeName` → `rel_path`; переименование/перемещение; **`trash/` вне корня не сканируется и не порождает `add`** (юнит на временных каталогах + фикстуры; проверить, что файл в `trash/` не попадает в diff и не возвращается tombstone; отдельно Android-кейсы: нет write grant → `needs_storage_permission`, отмена consent не меняет файлы/каталог).
- **M3U:** golden-строки: Linux `/home/user/Music/Ponify/<rel>`, Android с параметром `volumeRoot`: primary `/storage/emulated/0/Music/Ponify/<rel>`, secondary volume `/storage/XXXX-XXXX/Music/Ponify/<rel>` (не хардкодить `/storage/emulated/0`; никогда `content://`), UTF-8, `#EXTM3U`, порядок `liked_newest`/`liked_oldest`/`top_2026`, атомарная запись tmp+rename, корректное экранирование пробелов/кириллицы.
- **Секреты/CLI:** `--token-file` 0600 читается, токен не логируется/не попадает в `ponify.sqlite`/аргументы; опциональная отдельная запись libsecret с атрибутами `service=spotik account=<device_id>` читается `secret-tool`; тест-маркер не появляется в логах; тест, что `flutter_secure_storage_linux`-запись не обязана читаться чужими атрибутами.
- **HTTP-клиент:** локальный сервер (`httptest`/Go-заглушка на tmp-порту): auth bearer, `401/403/400/413`, батчи ≤500/≤1 МБ, `since`-пагинация, `snapshot`, таймауты/ретраи, логи без токена; TLS с платформенным verifier (Linux CA bundle).
- **Fetcher:** `spotik/fetcher.rs` вызывает `std::process::Command` (тест с mock-бинарником в PATH/`--dry-run`), не логирует токены/команду с секретами; `wanted.json` без cookies/ARL; на Android — контракт JNI/`SpotikTermuxChannel` (юнит/инструментальный тест).
- **Регрессия:** существующие `cargo test`/`verify_native.sh` зелёные; новые guardrail-тесты в `test/tooling` при изменении скриптов.

### 10.2. Dart / Flutter (`flutter test`)

- **Ponify UI:** `SpotikSyncScreen` (состояния: не настроено/офлайн/синк/ошибка/`needs_local_network_permission`, кнопки «Синк»/«Докачать»), `SpotikSettingsCard`, `SyncChip`, маскирование токена, валидация URL, отсутствие секретов в логах/снапшотах.
- **Сервис:** `SpotikSyncService` вызывает FRB-методы (fake bridge), обрабатывает resume/скан, показывает SnackBar/баннер после фонового sync; `fetcher_bridge.dart` не содержит `dart:io Process.*` (можно отдельным grep-тестом).
- **`LocalNetworkAccess` для Ponify:** локальный адрес/Tailscale `100.64.0.0/10` → `local`, интернет → `internet`; `LocalNetworkPrompt.userAction` на ручной кнопке, `never` в фоне; VPN-интерфейс; `needs_local_network_permission` без диалога в фоне; `Joty_API34` не считается проверкой API 37.
- **Tema/M3:** выбор источника палитры (dynamic/artwork/seed/бренд), fallback на Linux, контраст `theme_contrast_test`, golden ключевых экранов (Library/Now Playing/Sync), отсутствие регрессии существующих золотых тестов.
- **Локализация:** `app_ru.arb` парсится `flutter gen-l10n`, переключение `AppLanguage.russian` требует рестарта, отсутствующие ключи падают в английский; существующие `flutter analyze`/`flutter test` зелёные (обновление только затронутых тестов после ревью).

### 10.3. Android (AVD/эмулятор + Tinydroid)

- **Базово (каждый прогон):** `flutter build apk --debug` → `check_apk_rust_core.py` → `adb install -r` → запуск `am start` → скан 20 FLAC (SAF-папка `Music/Ponify` и MediaStore) → `adb logcat -d -s Flutter Ponify AndroidRuntime` без фаталов; скриншот.
- **WorkManager (тест-план, после spike):** поставить периодическую/one-off задачу, `adb shell am force-stop <id>` / убить процесс, дождаться запуска (или `adb shell cmd jobscheduler run -f <id> <jobId>`), проверить в `adb logcat -s Ponify` строки барьера bootstrap (registration плагинов, `LinthraBridgeLoader.ensureReady`, чтение secure storage, Rust sync) и `adb shell dumpsys jobscheduler | grep -i spotik`; убедиться, что фоновый isolate не падает с `MissingPluginException` и не пишет токен в лог.
- **`ACCESS_LOCAL_NETWORK` (API 37):** на образе/устройстве API 37 (если доступен) или unit-тестом `LocalNetworkAccess`: при первом ручном подключении к Tailscale `100.64.0.0/10` показан системный запрос; после отказа — статус/подсказка; фоновый sync не вызывает диалог. Ручная проверка с Tailscale значима только на API 37; явно отметить, что `Joty_API34` (API 34) это не проверяет (на API 34 разрешение не enforced).
- **SAF/MediaStore права (API 34 и 37):** после патча §4.8 проверить `contentResolver.persistedUriPermissions` (`isWritePermission=true`), запись M3U через SAF, `moveToTrash` (copy в `filesDir/spotik/trash/` + `DocumentsContract.deleteDocument`) и restore; read-only провайдер → `needs_storage_permission` без удаления; MediaStore `createDeleteRequest`/`createTrashRequest` consent (подтверждение и отмена); без broad-write в манифесте.
- **M3U:** сгенерировать `*.m3u8` в `Music/Ponify`; `adb shell head -5 <volumeRoot>/Music/Ponify/liked_newest.m3u8` — абсолютные пути с корнем тома (`StorageVolume`: primary `/storage/emulated/0`, secondary `/storage/XXXX-XXXX`), нет `content://` и нет хардкода primary для SD-карты (проверить на AVD с SD-картой/втором томе); импортировать файл в тестовом плеере/импортёре на раннере (Auxio/Linthra folder playlist/любой M3U-импортёр) — треки находятся/играются; проверить запись через SAF/Termux.
- **Termux:** при установленном Termux — отправка `RUN_COMMAND` из `SpotikTermuxChannel`, `allow-external-apps=true`, появление `wanted`-статуса; без Termux — корректная ошибка/инструкция, приложение не падает.
- **JNI (вариант B):** при смене `namespace`/пакета проверить имя `Java_..._SpotikSyncWorker_run` в Rust и вызов из Kotlin (`nm`/инструментальный тест), при несовпадении — `UnsatisfiedLinkError`; тест на AVD.
- **Регрессия:** `./scripts/verify_android.sh` (analyze/test/guardrails/APK) и `scripts/check_secrets.sh`, `check_tracker_dependencies.py`, `check_network_destinations.py`, `check_android_channel_threading.py`, `check_pr_security_surface.py` — зелёные.

### 10.4. Linux (niri/Wayland + CLI/systemd)

- **GUI:** `flutter build linux --release`, запуск на niri/Wayland, скан 20 FLAC, воспроизведение, MPRIS `org.mpris.MediaPlayer2.linthra`, заглушка Ponify; лог/скриншоты `grim`.
- **CLI `spotik_sync`:** против локального `ponify-syncd` на tmp-порту/временном `ponify.sqlite`: snapshot → outbox → push → pull → cursor; повторный запуск идемпотентен; `flock` не даёт двум процессам идти одновременно; логи в `~/.local/state/ponify/app.log` без токена.
- **systemd user timer:** `systemctl --user daemon-reload && systemctl --user enable --now ponify-sync.timer`, `systemctl --user list-timers`, разовый запуск `systemctl --user start ponify-sync.service`; после синка обновлён `ponify.sqlite`; при открытом GUI появляется SnackBar/баннер статуса; при закрытом — опциональный `notify-send` (если доступен) и статус при следующем запуске; конфиг `~/.config/ponify/config.json` без токена; **основной путь — `--token-file ~/.config/ponify/token` 0600** (проверить права и отсутствие в логах), опционально — отдельная запись libsecret `service=spotik account=<device_id>` через `secret-tool lookup`; запись `flutter_secure_storage_linux` напрямую не читать.
- **M3U:** файлы в `~/Music/Ponify/*.m3u8` содержат абсолютные пути `$HOME/Music/Ponify/<rel>`, импортируются в плеер (Strawberry/Quod Libet/Linthra Folders), порядок соответствует `liked_newest/liked_oldest/top_2026`.
- **Регрессия:** `./scripts/verify_linux.sh`, `flutter test`, `cargo test`, существующий MPRIS/аудио-smoke.

### 10.5. Совместимость pub-пакетов и зависимостей (в spike)

- По очереди (или в ветке) добавить `dynamic_color 2.1.0`, `material_ui 1.14.0`, `material_3_expressive 1.2.5`, `material_symbols_icons 4.2960.0`, `material_color_utilities 0.13.1`, шрифты Roboto Flex; выполнить `flutter pub get` закреплённым Flutter 3.47.5, `flutter analyze`, `flutter test`, `flutter build linux --release` и `flutter build apk --debug`; зафиксировать время сборки, размер APK/бандла, конфликты импортов (`material_ui` vs `flutter/material.dart`), совместимость с AGP 9.1.1/Kotlin 2.4.21/Gradle 9.3.1.
- Проверить `workmanager` (Flutter-плагин) на совместимость с AGP 9.1.1/Flutter 3.47.5/Android 17 (`targetSdk 37`) и фоновым isolate; при несовместимости — зафиксировать и перейти на нативный `SpotikSyncWorker` + JNI (или manual/Termux).
- Прогнать guardrails: `scripts/check_pr_security_surface.py`, `check_tracker_dependencies.py`, `check_network_destinations.py`, `check_android_channel_threading.py`, `check_secrets.sh`; проверить лицензии новых пакетов и обновить `docs/audits/dependency-licenses.md` после ревью; `pubspec.lock` обновлять только закреплённым Flutter; проверить, не увеличение ли размера APK/Flatpak критично.
- Проверить, что новые зависимости не ломают `scripts/verify_native.sh`/`verify_linux.sh`/`verify_android.sh` и существующие тесты контраста/golden; вести протокол результатов в `artifacts/spike-deps.md`.
