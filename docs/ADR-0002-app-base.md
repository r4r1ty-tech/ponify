# ADR-0002. База приложения Spotik: форк Linthra

- **Дата:** 2026-12-29
- **Статус:** **superseded** — исторический документ. Не действует в части Android: заменено `docs/ADR-0003-pixelplayer.md` (форк PixelPlayer, 2026-12-29). В части Linux заменено `docs/ADR-0004-linux-player.md` (Rustify pending T11R, запасная Looper). Прежнее решение по Linthra как единой базе не действует.
- **Связанные документы:** `RESEARCH.md`, `docs/linthra-integration.md` (история). Актуальные документы: `docs/ADR-0003-pixelplayer.md` (Android), `docs/ADR-0004-linux-player.md` (Linux), `ARCHITECTURE.md` (синхронизирован с ADR-0003/0004, не с этим ADR)
- **Историческая пометка:** упоминания «Rust-ядра синка» (`native/linthra_core/src/spotik/`, HLC/outbox/редьюсер на Rust) из этого ADR относятся **только к Linux-форку** (Rustify/Rust-модуль или Linthra Linux-only как резерв), **не к Android**: Android-приложение — форк PixelPlayer на Kotlin/Compose (`data/spotik/`, HLC/редьюсер/outbox на Kotlin/JVM, общие тест-векторы Go+Kotlin/JVM). Пункты §4.4–4.5 (модель/цикл синка) актуальны для обоих клиентов в части контракта `docs/protocol.md` (с уточнениями: первый синк `snapshot?include_deleted=1`, tombstone-защита, `429/Retry-After`).
- **Аудит-клон:** `/tmp/opencode/linthra-audit` (не входит в репозиторий Spotik)
- **Пометка о непроверенном:** SHA коммита/тега и размеры релизных ассетов ниже получены из неполного клона/`git ls-remote` и GitHub API 2026-12-29; полный список тегов/peeled SHA и размеры перепроверить после полного клона (`git fetch --tags --force`) и в spike. Версии pub.dev-пакетов (см. `docs/linthra-integration.md` §6.2) — из pub.dev API, перепроверить совместимость в spike.

## Контекст

Spotik нужен как единая медиатека на Linux (Fedora 45, niri/Wayland) и Android (Pixel), с локальным аудио на устройствах, обменом только манифестом через `spotik-syncd` (Go + SQLite на VDS) и докачкой недостающего из источников через `spotik-fetcher`. Требования к приложению:

- один кодбейс на Linux и Android, Material 3 + максимум M3 Expressive, на Pixel — dynamic color (Monet), кириллица (ru), Roboto Flex/Google Sans, Material Symbols;
- встроенный модуль синхронизации с `spotik-syncd` (HTTP, HLC, outbox, локальные таблицы маппинга, экран статуса, кнопка «Синк», фоновая синхронизация);
- локальная библиотека FLAC/Opus, сканер папок, плеер с MPRIS/Android Auto, очередь загрузок/докачки;
- приложение должно автономно собираться, устанавливаться на тестовый Android-раннер и запускаться в headless/скриптовом режиме.

Рассматривались: собственная разработка, **Linthra** (`TheZupZup/Linthra`), fallback-связка **PixelPlayer + Looper** и **Rustify** (CMP).

## Факты аудита Linthra (2026-12-29)

| Параметр | Значение |
|---|---|
| Последний коммит `main` | `b87cddec5944425a09fce95af2789ed71ed48234`, 2026-12-29, `feat(sync): adapt the WebDAV scan to the connection (#1177)` (проверить после полного клона) |
| Последний релиз | `v0.2.15`, 2026-12-24 (тег: `6e98e76729624f158838e5a1c3bacdd1ad2e8c37`; проверить после полного клона `git fetch --tags`) |
| Звёзды / лицензия | 87 ★; **AGPL-3.0-or-later** (переход с MPL-2.0 после v0.2.4; `third_party/*` под своими лицензиями) |
| Стек | Flutter 3.47.5 (`.flutter-version`), Dart SDK `>=3.6 <4.0`, Rust 1.100.0 (`.rust-version`), `flutter_rust_bridge` 2.11.1, Riverpod 2.6, go_router 14.6 |
| Нативные зависимости | `just_audio` (Android ExoPlayer, пропатчен в `third_party/just_audio`), `just_audio_media_kit` + `media_kit` 1.2.6 + системный libmpv на Linux, `audio_service`, `dbus` (MPRIS), `flutter_secure_storage`, `audio_metadata_reader` |
| SQLite | Один файл `linthra.sqlite` (схема `tracks`, `PRAGMA user_version = 8`), читается/пишется в Rust (`rusqlite` bundled), Dart ходит через `flutter_rust_bridge` |
| Android | `compileSdk/targetSdk 37`, `minSdk 24`, Gradle 9.3.1, AGP 9.1.1, Kotlin 2.4.21, JDK 17 |
| Linux | Flutter Linux (GTK 3), упаковка `.desktop`/Flatpak-манифест, MPRIS, системный libmpv; APK/Flatpak/tar.gz публикуются |
| Артефакты v0.2.15 | universal APK 92.9 МБ, arm64-v8a APK 32.6 МБ, armeabi-v7a 28.9 МБ, x86_64 35.0 МБ, AAB 91.0 МБ, `Linthra-v0.2.15-linux-x64.tar.gz` 16.6 МБ, `Linthra-v0.2.15-x86_64.flatpak` 25.3 МБ (размеры — проверить в spike) |
| Объём | 882 Dart-файла (~174.6 тыс. строк), 304 Rust-файла (~135.9 тыс. строк), 846 Dart-тестов; клон 91 МБ |
| Локализация | `lib/l10n/app_en.arb` и `app_fr.arb` — по 1259 ключей, `app_pt*.arb` — по 5; **ru отсутствует** |
| Тема | `useMaterial3: true`, `ColorScheme.fromSeed`, `Typography.material2021`, встроенные палитры от варианта иконки (violet/neon/gold/black-white) + кастомная палитра за GitHub-спонсорство; **нет** `dynamic_color`, `material_ui`, `material_3_expressive`, `material_symbols_icons`, бандл-шрифтов, палитры из обложки |
| Синхронизация | `library_sync`/`sync_record` — это синк библиотеки с Jellyfin/Subsonic/Plex/WebDAV (карточка сервера), **не** локальный op-log/iCloud-подобный sync. Каркас можно переиспользовать как образец пошаговой машины состояний, но модуль Spotik пишется отдельно |
| CI/сборка | `scripts/setup_flutter.sh`, `scripts/verify_linux.sh`, `scripts/verify_android.sh`, `scripts/verify_native.sh`, GitHub Actions: `android-debug-apk.yml`, `android-release-build.yml`, `linux-desktop-build.yml`, `flatpak-build.yml`, `rust-core.yml`; guardrails: `scripts/check_pr_security_surface.py` (блокирует `Process.*` в Dart), `check_network_destinations.py`, `check_tracker_dependencies.py`, `check_android_channel_threading.py`, `docs/audits/dependency-licenses.md` |

Подробная карта кода, требования сборки, план патчей и окружение ноутбука — в `docs/linthra-integration.md`.

## Решение

1. **Основная база — форк `TheZupZup/Linthra`** (Flutter UI + Rust-ядро `native/linthra_core`), зафиксированный на релизном теге **`v0.2.15`** (`6e98e76729624f158838e5a1c3bacdd1ad2e8c37`); ветка `main` (`b87cdde…`) используется для сверки свежих исправлений, но не как плавающая база.
2. **Принцип форка — минимальные точечные патчи.** Не переписываем архитектуру и не заменяем существующие подсистемы. Переиспользуем без изменений:
   - SQLite-каталог `linthra.sqlite` и его Rust-слой (`native/linthra_core/src/catalog/`, `lib/data/database/`, `lib/data/repositories/catalog_music_library_repository.dart`);
   - сканер локальных папок (`lib/core/sources/local/*`, `native/linthra_core/src/scan/*`, `local_reconcile.rs`), наблюдатель ФС (`local_library_watcher.dart`), SAF/MediaStore на Android;
   - плеер и очередь (`just_audio`, `just_audio_media_kit`/libmpv, `audio_service`, MPRIS, `PlaybackController`/`ActivePlaybackController`);
   - загрузчик/леджер и планировщик (`download_scheduler.dart`, `cache_download_repository.dart`, `download_ledger.rs` и др.) — как есть, для внешней докачки `spotik-fetcher` он не переписывается;
   - оболочку и навигацию (`go_router`, `HomeShell`, `SettingsScreen`/`settings_categories.dart`), тему как отправную точку (`lib/app/theme.dart`, `brand_theme.dart`), ARB-инфраструктуру локализации;
   - существующие тесты, CI-скрипты и guardrails (обновляя их точечно там, где меняется состав зависимостей/маршрутов/строк).
3. **Добавляем:** новый Rust-модуль `native/linthra_core/src/spotik/` — **HTTP-клиент, HLC, редьюсер, SQLite (`spotik.sqlite`), outbox, `wanted`, M3U-генератор и запуск fetcher (`std::process::Command`, не Dart `Process.start` — он заблокирован `scripts/check_pr_security_surface.py`), фоновый CLI для systemd** — и тонкий Dart-модуль `lib/features/spotik/` (UI/контроллеры/secure token store). `trash/` — вне сканируемого корня библиотеки (application support/data dir; на Android — приватная папка `filesDir/spotik/trash/`, недоступная SAF/сканеру), с исключением в `scanner_diff` и тестом. **Android-права:** Linthra берёт SAF только на чтение (`MainActivity.kt`/`SafDocumentScanner.kt`: `FLAG_GRANT_READ_URI_PERMISSION`, в манифесте только `READ_MEDIA_AUDIO`), поэтому минимально патчим SAF-пикер на read+write grant (`FLAG_GRANT_WRITE_URI_PERMISSION` + persistable READ|WRITE; при отказе провайдера — read-only fallback), а для MediaStore-режима удаление/restore/запись идут через `MediaStore.createDeleteRequest`/`MediaStore.createTrashRequest` (consent) или Termux; тесты на API 34 и API 37 (подробно — `docs/linthra-integration.md` §4.3/§4.6/§10.3). Тонкие хуки в `library_controller.dart`, `application_lifecycle.dart`, `application_container.dart`, `router.dart`, `routes.dart`, `settings_categories.dart`, `connections_settings_screen.dart`, `linthra_app.dart`; новые зависимости M3-полировки (`dynamic_color`, `material_ui`, `material_3_expressive`, `material_symbols_icons`, шрифты) и `app_ru.arb`. Android 17/`ACCESS_LOCAL_NETWORK` интегрируется с существующим `LocalNetworkAccess` (запрос только по действию пользователя; фон — без запроса; Tailscale `100.64.0.0/10` считается локальной сетью).
4. **Material 3:** сохраняем текущий M3-фундамент и добавляем dynamic color (`dynamic_color` 2.1.0, Pixel/Android 12+), палитру из обложки/обоев/фиксированного seed, Roboto Flex (кириллица), Material Symbols, M3 Expressive-компоненты точечно (`material_3_expressive` 1.2.5) и при необходимости `material_ui` 1.14.0.
5. **Fallback при провале spike:** Android — **PixelPlayer** (Kotlin/Compose M3E, готовый SyncWorker/CloudSyncCoordinator) + Linux — **Looper** (Flutter M3, RPM/APK) с общими дизайн-токенами; либо единая CMP-база **Rustify** 1.13 (M3E, Android+Linux, M3U, загрузки, DriveSync → SpotikSync; ограничения: beta, только тёмная тема).

## Критерии spike (Go/No-Go, 1–2 дня)

Spike выполняется на отдельной ветке/клоне форка, без изменений основного репозитория Spotik. Подробный чек-лист и команды — в `docs/linthra-integration.md` §9.

**Обязательные (Go требует все пункты):**

1. **Сборка Linux из исходников:** `flutter build linux --release` с закреплённым Flutter 3.47.5, Rust 1.100.0 и пакетами Fedora (`gtk3-devel`, `libsecret-devel`, `mpv-libs`/`mpv-devel`, `xz-devel`); получен `build/linux/x64/release/bundle/linthra`.
2. **Запуск Linux на niri/Wayland:** окно открывается, UI отрисовывается (скриншот `grim`), процесс не падает; лог сохранён в `artifacts/`; при воспроизведении MPRIS-имя видно в `playerctl -l`.
3. **Скан 20 FLAC на Linux:** папка с 20 FLAC добавлена, в каталоге/UI ровно 20 треков, один трек воспроизводится через libmpv (или зафиксирована классифицированная ошибка окружения звука, не краш).
4. **Сборка Android APK из исходников:** `flutter build apk --debug` (или `--release`) с JDK 17, Android SDK platform 37, NDK из `flutter.ndkVersion`, Rust 1.100.0 с Android-таргетами; APK содержит `liblinthra_core.so`.
5. **Запуск APK на автономном раннере:** установка и запуск на Tinydroid или headless AVD (`Joty_API34`), снятие `adb logcat` без фатальных ошибок, скриншот; приложением можно выбрать папку/MediaStore и просканировать 20 FLAC.
6. **Каркас патча Spotik (обязательны оба пункта, не «и/или»):** в форке проверены `flutter pub get --enforce-lockfile`, `flutter analyze`, `flutter test`, `cargo test --locked` (базово зелёные до патчей); **обязательно** добавлена заглушка экрана Spotik по маршруту `/settings/spotik` (видна в UI, пишет лог с тегом `Spotik`) **и обязательно** выполнена регенерация FRB `flutter_rust_bridge_codegen generate` (версия 2.11.1) с минимальным вызовом Rust-функции (`spotik_status()`), результат виден в UI и логе на Linux и Android. Полноценный сетевой синк в spike не входит.
7. **Автономность теста:** команды сборки/запуска/установки/снятия логов воспроизводимы скриптом без ручных действий в Android Studio; артефакты (`logcat.txt`, `screen.png`, `build.log`, `linux-run.log`) лежат в `artifacts/` (gitignored).
8. **`ACCESS_LOCAL_NETWORK` (Android 17 / targetSdk 37):** проверить сценарий на API 37 (AVD/устройство, если доступен system image) либо unit-тестом `LocalNetworkAccess`; ручная проверка с Tailscale значима **только на API 37** (на API 34 разрешение не enforced — там можно проверить только UI/юнит-флоу, не системный запрет). Запрос разрешения — только по явному действию пользователя, фоновый синк без запроса; Tailscale `100.64.0.0/10` классифицируется как локальная сеть. **`Joty_API34` это не проверяет** — его прогон обязателен для базового APK, но не засчитывается за проверку `ACCESS_LOCAL_NETWORK`; если образ API 37 недоступен, зафиксировать это и покрыть `LocalNetworkAccess` unit-тестами.

**Желательные (не блокируют Go, но влияют на оценку):**

- воспроизведение звука на Android в раннере/эмуляторе (ExoPlayer/FLAC);
- `scripts/verify_android.sh` и `scripts/verify_linux.sh` проходят после заглушки;
- Flatpak-сборка или запуск готового `Linthra-v0.2.15-x86_64.flatpak` на niri;
- `flutter_rust_bridge_codegen` и `cargo ndk`-независимая сборка Android-таргетов воспроизводятся по инструкции.

**No-Go (переход на fallback):**

- сборка Linux или Android не проходит за отведённый таймбокс из-за несовместимости закреплённого тулчейна/зависимостей, которую нельзя обойти точечным патчем ≤1 дня;
- приложение не запускается/не рендерится на niri/Wayland или стабильно падает на скане 20 FLAC;
- APK невозможно установить/запустить/снять `logcat` на Tinydroid и AVD одновременно;
- **`ACCESS_LOCAL_NETWORK` не поддаётся интеграции/проверке на API 37:** ручной «Синк» к локальному/Tailscale-серверу блокируется без запроса разрешения, фон пытается показывать диалог или не получает статус `needs_local_network_permission`, а unit-тест/обходной путь не закрывают сценарий;
- добавление базового Spotik-маршрута/FRB-вызова ломает guardrails или требует переписывания значительной части приложения.

Таймбокс: **1–2 рабочих дня**. При провале — фиксируем в этом же ADR «Status: rejected, fallback выбран …» и переходим на PixelPlayer + Looper или Rustify.

## Последствия

**Положительные:**

- Один Flutter+Rust-кодбейс на Linux и Android: единый M3-стиль и один sync-клиент; уже есть локальный сканер, офлайн-кэш загрузок, плеер, MPRIS, Android Auto, настройки и локализация.
- Rust-ядро уже содержит SQLite (`rusqlite` bundled), HTTP-клиент (`ureq`+`rustls`+platform verifier, включая Android trust manager) и FRB-мост — Spotik-модуль ложится в существующие слои без новых движков БД/HTTP.
- Активный апстрим (коммиты ежедневно, 100+ коммитов за 30 дней), релизы APK/AAB/Flatpak/tar.gz, CI и тесты — есть на что опираться и что брать как пример.

**Отрицательные / обязательства:**

- **AGPL-3.0-or-later:** для личного использования правки можно не публиковать; при передаче бинарников/исходников третьим лицам или сетевом сервисе на базе форка нужно предоставлять соответствующий исходный код под AGPL и сохранять `LICENSE` и лицензии `third_party/*`. При распространении не выдавать сборку за официальный Linthra (`TRADEMARKS.md`); для установки рядом с апстримом желательно сменить `applicationId`/имя и подписывать своим ключом.
- **Смена `applicationId`/бренда влечёт производные правки:** `android/app/build.gradle` (`applicationId`, `namespace`), `AndroidManifest.xml`, команды запуска (`adb shell am start -n <new.application.id>/.MainActivity`), MPRIS-имя `org.mpris.MediaPlayer2.linthra` (константа в MPRIS-коде и тесты), `linux/packaging/io.github.thezupzup.linthra.desktop` + иконки + Flatpak `flatpak/io.github.thezupzup.linthra.yml`/`metadata/io.github.thezupzup.linthra.yml`/`AppInfo.name`; при смене `namespace`/пакета обновить JNI-символ `Java_io_github_thezupzup_linthra_SpotikSyncWorker_run` в Rust и Kotlin (см. `docs/linthra-integration.md` §4.7); без смены ID возможен конфликт обновлений с апстримом (Play/F-Droid) и нельзя ставить рядом. Все места перечислены и проверяются тестами в `docs/linthra-integration.md` §4.3/§10.
- **Guardrails Linthra:** `scripts/check_pr_security_surface.py` блокирует `Process.run/start` в Dart (поэтому fetcher запускается из Rust), а новые `MethodChannel`, secure storage/FS-доступ, сетевые/кредитные пути помечает как sensitive (ревью владельца); `check_network_destinations.py`, `check_tracker_dependencies.py`, `check_android_channel_threading.py`, `docs/audits/dependency-licenses.md` требуют точечного обновления/ревью. Риски и меры — в `docs/linthra-integration.md` §8.
- **Android 17 `ACCESS_LOCAL_NETWORK`:** при `targetSdk 37` обращение к локальной сети (включая Tailscale `100.64.0.0/10` CGNAT) может блокироваться; нужна интеграция с `LocalNetworkAccess`, запрос только по действию пользователя, фон без запроса; ручная проверка с Tailscale значима только на API 37, `Joty_API34` не покрывает; провал интеграции/проверки на API 37 — основание для No-Go (см. критерии).
- **Android SAF/MediaStore права:** базовый Linthra имеет только read-grant и `READ_MEDIA_AUDIO`; для `trash/restore/M3U` нужен минимальный патч SAF-пикера на read+write grant и/или consent-операции `MediaStore.createDeleteRequest`/`createTrashRequest`/Termux; тесты на API 34 и 37.
- **Молодость проекта:** 87 ★, один основной мейнтейнер, архитектура быстро эволюционирует; патчи придётся ребейзить. Мера — пин на теге `v0.2.15`, минимальная площадь изменений, ветка форка с сохранением upstream remote.
- **Объём кода:** ~310 тыс. строк и 1259 строк локализации; полная русификация — отдельный заметный объём (частичный `app_ru.arb` допустим, отсутствующие ключи падают в английский).
- **Тема:** текущая палитра жёстко завязана на поверхности (`AppTheme` переопределяет `surfaceContainer*`), кастомная палитра закрыта GitHub-спонсорством; M3-полировка потребует точечной правки `theme.dart`/`brand_theme.dart`/`linthra_app.dart` и тестов контраста.
- **Linux/Wayland:** Flutter Linux использует GTK3-эмбеддер; на niri в первую очередь проверяем запуск через Wayland; запасной вариант — `GDK_BACKEND=x11`/XWayland.

**Сравнение с fallback-базами (кратко):**

- **Linthra:** один Flutter+Rust на обе платформы, готовые сканер/SQLite/плеер/MPRIS/тема/локализация, релизы и CI; минусы — молодой проект, AGPL, нет ru/dynamic color/M3E/Spotik.
- **PixelPlayer + Looper:** зрелее по отдельности (Kotlin/Compose M3E + SyncWorker на Android; Flutter M3 на Linux), но это **два** приложения и две реализации синка/стиля, нужна работа по интеграции Spotik в оба.
- **Rustify (CMP 1.13):** одна CMP-база с M3E, M3U, загрузками и DriveSync-подобным синком на Android+Linux; минусы — beta, только тёмная тема, меньше готовых локальных сценариев по сравнению с Linthra.

## Связанные документы и следующие шаги

1. Выполнить spike по чек-листу `docs/linthra-integration.md` §9 (тест-план — §10); артефакты — в `artifacts/`.
2. По результату обновить статус ADR (accepted/rejected) и при Go завести отдельный репозиторий/сабмодуль `app/` с форком на теге `v0.2.15`.
3. Дальше — этап 1 (`spotik-syncd`), затем этап 2 (Spotik-модуль в форке по плану патчей `docs/linthra-integration.md` §4–5).
