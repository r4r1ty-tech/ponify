# 05. Android-приложение **Ponify** (форк PixelPlayer)

> **Статус:** **ADR-0003 — Accepted (T9R3 ACCEPT)**; **T1/T1R2 ACCEPT** (bootstrap: JDK 21 Temurin, platform 37.1, NDK 27.2.12479018, CMake 3.22.1, Gradle 9.9.4, Tinydroid v0.11.5; сборка апстрима из исходников `BUILD SUCCESSFUL`, `artifacts/bootstrap-report.md`); **T9/T9R3 ACCEPT** (release/debug APK апстрима на Tinydroid `artifacts/android-20261229-224537/`, `...230039/`, `...230549/`); **T10/T10R5 ACCEPT** (загрузчик в APK, ред. 2 + T10-fix4). **Форк `app/` (`r4r1ty-tech/ponify-player`, PixelPlayer v1.0.0-alpha.40, ветка `spotik`, коммиты `2dd6743a6`, `11b25aa0b`): P0–P7 — ACCEPT, ребрендинг Ponify — ACCEPT** (приложение **Ponify**, `applicationId=fun.r4r1ty.ponify`, `app_name=Ponify`, actions `fun.r4r1ty.ponify.*`, библиотека `Music/Ponify`, fastlane Ponify; namespace `com.pixel.player`, `data/spotik`, классы `Spotik*`, таблицы `spotik_*`, `spotik_database.db`, `spotik_credentials`/`spotik_prefs` — legacy internal; апдейтер полностью удалён — `data/update`, manifest permission/receiver/service, UI/настройки/тесты; network_security_config domain `player.r4r1ty.fun` (main+debug, system CA, no cleartext); backup/data_extraction исключения; unit-прогон **617 suites / 4663 теста** (P7 rfix; после ребрендинга — **617 suites / 4664 теста**, 0 failures/errors/skipped) зелёный, lint 0 errors, release unsigned собирается, smoke Tinydroid `SMOKE OK`; E2E-тестеры 6/6 PASS, целевые прогоны Android — 61 тест). **P1–P2 ACCEPT:** `data/spotik/` — Room `spotik_database.db` **v1 сразу с `album_completion_json`** (без миграции 1→2 под поле — PM решение), `SpotikHlc`, `SpotikReducer` (векторы v1/v2), строгий `SpotikApiService`, `SpotikAccountStore`, `SpotikPreferences`, `SpotikRepository`, `SpotikAlbumCompletion`; первый синк `snapshot?include_deleted=1` + **replay ops `since=0` для точных per-field клоков** (PM решение; fallback seeded с warn), `healthz`-кэш по URL, HLC strict/observe, canonical JSON Go-совместимый, mutex, статус персистится, `downloading`. **P3–P4 ACCEPT:** сканер/ISRC/sha256/ULID/trash/матчер/M3U + `SpotikSyncWorker`/Coordinator/хуки `SyncWorker`/`MediaStoreObserver`/`Application`. **P5–P6 ACCEPT:** UI «Любимые»/«Альбомы»/«Синк»/онбординг/настройки. **P7 ACCEPT:** докачка в APK — HTTP-исполнитель (Range/If-Range/416, SSRF/DNS-фильтр, системные CA), `SpotikAudioVerifier` (полный декод, ±3 с, формат/sha/size), `SpotikMediaStoreWriter`, `SpotikDownloadEngine`, `SpotikDownloadWorker` (foreground `dataSync`), схема Room v2 (`spotik_downloads` + `MIGRATION_1_2`), теги; P8-исполнители (YouTube/torrent/Soulseek) — заглушки `manual_required`. **P8 (YouTube/торрент/Soulseek-исполнители) и P9 (полный namespace) — не начаты.** AVD `Joty_API34` на этом хосте не стартует (SIGSEGV 139) — рабочий раннер **Tinydroid**.
> **Дата:** 2026-12-30 (после ребрендинга Ponify и ACCEPT P0–P7)
> **Основано на:** `docs/ADR-0003-pixelplayer.md`, `docs/pixelplayer-integration.md` (T9-fix), `docs/downloader-in-apk.md` (ред. 2, T10R), `docs/protocol.md` (§6.5, §10 v2), `docs/protocol-test-vectors.json`, `docs/protocol-test-vectors-v2.json`, `scripts/bootstrap-dev.sh`, `scripts/android-test.sh`, `artifacts/bootstrap-report.md`, `artifacts/android-20261229-224537/`, `app/` (форк).

## Оглавление

1. [Зачем этот документ](#зачем-этот-документ)
2. [База и факты аудита](#база-и-факты-аудита)
3. [Тулчейн, bootstrap и сборка](#тулчейн-bootstrap-и-сборка)
4. [Бренд, пакет, namespace, отключение апдейтера](#бренд-пакет-namespace-отключение-апдейтера)
5. [Карта изменений по файлам](#карта-изменений-по-файлам)
6. [Модуль `data/spotik/`](#модуль-dataspotik)
7. [Сеть, HLC, редьюсер и tombstone](#сеть-hlc-редьюсер-и-tombstone)
8. [Скан, ISRC, sha256, маппинг, M3U](#скан-isrc-sha256-маппинг-m3u)
9. [SpotikSyncWorker и координатор](#spotiksyncworker-и-координатор)
10. [UI: «Любимые песни», «Альбомы», синк, настройки](#ui-любимые-песни-альбомы-синк-настройки)
11. [Встроенная докачка в APK (без Termux)](#встроенная-докачка-в-apk-без-termux)
12. [Запись в `Music/Ponify`, MediaStore, права Android 14–16](#запись-в-musicponify-mediastore-права-android-1416)
13. [Тесты, logcat, Tinydroid, E2E](#тесты-logcat-tinydroid-e2e)
14. [Сборка и подпись](#сборка-и-подпись)
15. [Чек-лист spike (Go/No-Go, T9)](#чек-лист-spike-gono-go-t9)
16. [Риски и меры](#риски-и-меры)

## Зачем этот документ

Дать Android-разработчику/агенту всё для форка PixelPlayer под Ponify: что менять (файлы, классы, таблицы), как проверить (тесты, logcat, Tinydroid), что уже решено и что ждёт ревью/открыто. Связанные документы: протокол — `03-DATA-AND-SYNC.md` (включая v2 §16), загрузчик — `07-DOWNLOAD-AND-SOURCES.md`, DEV-процесс — `08-DEV-WORKFLOW.md`.

## База и факты аудита

| Параметр | Значение |
|---|---|
| Репозиторий | `PixelPlayerHQ/PixelPlayer`, пин **`v1.0.0-alpha.40`** = коммит **`03439590036b101216ac356474f02332b2522dc4`** (2026-12-28) |
| Лицензия | **GPL-3.0-or-later**; `media3-ffmpeg-decoder` — GPL-3.0; TagLib-обёртка Apache-2.0; шрифты OFL-1.1 |
| Масштаб | 7187 ★, 613 форков, 1812 `.kt` (~365 645 строк), 579 unit-тестов, 73 androidTest, 99 файлов строк (3418 en / 3381 ru = 98.9%) |
| Стек | Kotlin **2.5.0**, Jetpack Compose BOM **2026.12.00**, Material 3 Expressive, Hilt 2.61, Room 2.8.5, WorkManager 2.12.0, DataStore 1.3.0, Media3 1.10.1, Retrofit 3.0.0, OkHttp 5.5.1, Gson 2.15.0, kotlinx.serialization 1.13.0, Coil 2.7.0, `security-crypto` 1.1.0, TagLib 1.0.6, jaudiotagger 3.0.1 |
| Сборка | **JDK 21**, Gradle wrapper **9.9.4**, AGP **9.5.3**, Kotlin **2.5.0**, KSP 2.3.16, **compileSdk 37.1**, **targetSdk 37**, **minSdk 30** (Android 11+), **NDK 27.2.12479018**, **CMake 3.22.1** (нативный `equalizer_neon.cpp`, target `pixelplayer_dsp`) |
| Модули | `:app`, `:baselineprofile` |
| Пакет/бренд апстрима | `namespace = "com.pixel.player"`, `applicationId = "com.pixel.player"` (debug `.debug`), имя `PixelPlayer`; JNI `Java_com_pixel_player_data_equalizer_EqualizerNativeDsp_*`; провайдеры `${applicationId}.provider`/`.artwork`; `MainActivity` — `com.pixel.player.MainActivity`; `ExternalPlayerActivity` обрабатывает `ACTION_VIEW`/`ACTION_SEND` |
| Тема | `PixelPlayerTheme`: dynamic color API 31+ (`dynamicLight/DarkColorScheme`), пресеты, AMOLED, fallback `#6C4FF5`, `MotionScheme.expressive()`, `ColorRoles.kt` (`SchemeExpressive`), `ShapeCache` (cookie/clover/soft-burst), expressive-компоненты |
| Шрифты | `gflex_variable.ttf` (Google Sans Flex) — **без кириллицы** (`0400–04FF` отсутствует); `genre_variable.ttf` (Roboto Flex) — кириллица есть |
| Синк | `SyncWorker` — локальный скан MediaStore в Room; `CloudSyncCoordinator`/Navidrome/Jellyfin — только облака; универсального remote-sync нет — Ponify пишется отдельным модулем |
| Room | `PixelPlayerDatabase` v1 (схема в `app/schemas/.../1.json`), 26 сущностей; в `songs` нет ISRC/sha256/size_bytes |
| Скан | MediaStore (`MediaStore.Audio.Media`, колонка `DATA`), CUE по SAF-read; общего SAF-сканера аудио нет; удаление чужих файлов — через `MediaStore.createDeleteRequest` |
| Права апстрима | `INTERNET`, `ACCESS_LOCAL_NETWORK`, `ACCESS_NETWORK_STATE`, `READ_MEDIA_AUDIO`, `READ_MEDIA_IMAGES` (опц.), `FOREGROUND_SERVICE`, `FOREGROUND_SERVICE_DATA_SYNC`, `FOREGROUND_SERVICE_MEDIA_PLAYBACK`, `POST_NOTIFICATIONS`, `WAKE_LOCK`, `REQUEST_IGNORE_BATTERY_OPTIMIZATIONS`, `REQUEST_INSTALL_PACKAGES` (убрать с апдейтером); `usesCleartextTraffic=true` + user-CA |
| Автообновление | `data/update/*` ходит в GitHub `PixelPlayerHQ/PixelPlayer` и F-Droid, проверяет `com.pixel.player` — **в форке обязательно отключить полностью** (P0, см. §4) |
| Конвенции | JUnit Jupiter, Timber (не `android.util.Log`), `navigateSafely`, `ImmutableList`, Room v1 меняется на месте до 1.0.0, без `Co-Authored-By` |

## Тулчейн, bootstrap и сборка

**Bootstrap выполнен (T1-fix, отчёт `artifacts/bootstrap-report.md` обновлён 23:05; T1/T1R2 ACCEPT):** установлены JDK 21 Temurin `21.0.13.1+2` (`~/.jdks/temurin-21.0.13+2`), Android SDK `platforms;android-37.1`, `build-tools;37.0.0`/`36.0.0`, `ndk;27.2.12479018` (r27c), `cmake;3.22.1`, Gradle wrapper 9.9.4 (закэширован), Tinydroid v0.11.5; повторный запуск `BOOTSTRAP_RC=0`. Flutter не ставился (для PixelPlayer не нужен). Release APK PixelPlayer `v1.0.0-alpha.40` (`artifacts/apk/PixelPlayer-1.0.0-alpha.40-900040-arm64-v8a.apk`, 28,8 МБ, sha256 `0d94699b…`) установлен и запущен на Tinydroid (`artifacts/android-20261229-224537/` и `artifacts/android-20261229-230549/`, компонент разрешается как `com.pixel.player/.AppIconDefault` → фактическая `com.pixel.player/.MainActivity`); debug universal апстрима (`com.pixel.player.debug`, `d8748788…`) запущен в `artifacts/android-20261229-230039/` (компонент `com.pixel.player.debug/com.pixel.player.AppIconDefault` → `com.pixel.player.MainActivity`). **§9 отчёта (T1-fix):** сборка апстрима `v1.0.0-alpha.40` из исходников прошла (`BUILD SUCCESSFUL in 7m 57s`, с зеркалом `artifacts/pixelplayer-mirror-init.gradle`), debug universal APK — `artifacts/apk/PixelPlayer-debug-1.0.0-universal.apk` (164 425 747 Б, sha256 `d8748788…`, package `com.pixel.player.debug`, 4 ABI) — это сборка **апстрима**, не форка. AVD `Joty_API34` на этом хосте падает SIGSEGV 139 (и `swiftshader_indirect`, и `-gpu off`) — использовать Tinydroid.

```bash
# аудит/спайк (shallow на теге)
git clone --depth 1 --branch v1.0.0-alpha.40 https://github.com/PixelPlayerHQ/PixelPlayer.git /tmp/opencode/pixelplayer-spike
cd /tmp/opencode/pixelplayer-spike
JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2" ./gradlew :app:assembleDebug -Ppixelplayer.enableAbiSplits=false
# результат: app/build/outputs/apk/debug/app-debug.apk (проверить фактическое имя)
JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2" ./gradlew :app:testDebugUnitTest
JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2" ./gradlew :app:testDebugUnitTest --tests "*Spotik*"
JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2" ./gradlew :app:compileDebugKotlin
JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2" ./gradlew :app:lintDebug
```

Примечания: Gradle 9.9.4 скачан в `~/.gradle/wrapper/dists/...` (сеть до services.gradle.org нестабильна; при необходимости см. `artifacts/bootstrap-report.md` §11 и `artifacts/pixelplayer-mirror-init.gradle` — Maven Central перед Aliyun); первый запуск KSP/Hilt/Room/Compose долгий (`org.gradle.jvmargs=-Xmx4096m`, `workers.max=6`); ABI-сплиты по умолчанию включены (`arm64-v8a`, `armeabi-v7a`) → для эмулятора/Tinydroid (x86_64) собирать universal `-Ppixelplayer.enableAbiSplits=false`; release unsigned: `-Ppixelplayer.disableReleaseSigning=true` или `keystore.properties` (не коммитить). Релизные APK апстрима — только arm64-v8a/armeabi-v7a (x86_64 нет); Tinydroid — arm64-v8a.

## Бренд, пакет, namespace, отключение апдейтера

| Место | Сейчас | В форке |
|---|---|---|
| `app/build.gradle.kts` `defaultConfig.applicationId` | `com.pixel.player` | **`fun.r4r1ty.ponify`** |
| `app/build.gradle.kts` `namespace` | `com.pixel.player` | **оставить `com.pixel.player`** (рекомендация P0; полный перенос — P9, опционально; `fun` — ключевое слово Kotlin) |
| `buildTypes.debug.applicationIdSuffix` | `.debug` | убрать (debug = release = `fun.r4r1ty.ponify`), либо осознанно оставить |
| `res/values/strings.xml` `app_name` (`translatable="false"`) | `PixelPlayer` | **`Ponify`** |
| Бренд-строки (`about_app_name`, `share_card_brand`, `presentation_batch_g_app_name`, `about_link_source_subtitle`, `app_name_change_message`, `Music/PixelPlayer Exports`, `Pictures/PixelPlayer`, backup filename, updates strings) | `PixelPlayer` | `Ponify` (точечно; в About/Licenses сохранить «Based on PixelPlayer, GPL-3.0» и ссылку на апстрим-лицензии) |
| `MainActivityIntentContract.kt` actions | `com.pixel.player.ACTION_*` | `fun.r4r1ty.ponify.ACTION_*` (синхронно `shortcuts.xml`, `AppShortcutManager`, tiles, notifications) |
| `AndroidManifest.xml` custom action | `com.pixel.player.action.OPEN_PLAYER` | `fun.r4r1ty.ponify.action.OPEN_PLAYER` (+ обработка в `MainActivity.handleIntent`) |
| `AutomationReceiver` actions + `AutomationCommand.kt` + `docs/automation.md` | `com.pixel.player.automation.*` | `fun.r4r1ty.ponify.automation.*` (старые действия — опционально deprecated alias для Tasker) |
| `app/src/main/shortcuts.xml` | `com.pixel.player.ACTION_SHUFFLE_ALL`, `targetClass="com.pixel.player.MainActivity"` | шаблон генерирует targetClass из `${applicationId}`; action обновить вручную |
| **ADB launch-component** | `com.pixel.player/.MainActivity` | **`fun.r4r1ty.ponify/com.pixel.player.MainActivity`** (`$PKG/.MainActivity` **не работает** — `Error type 3`; `cmd package resolve-activity --brief "$PKG"` → этот компонент) |
| Провайдеры | `${applicationId}.provider`, `${applicationId}.artwork`, `SharedCloudArtworkStringMapper(context.packageName)` | автоматически подхватят новый `applicationId`; проверить тесты на `com.pixel.player` |
| **Апдейтер** `data/update/*` (`AppReleaseSource.kt`, `AppUpdateManager.kt`, `UpdateCheckWorker.kt`/`UpdateCheckScheduler`, `UpdateDownloadService.kt`, `UpdateInstallReceiver.kt`, `UpdateNotifications.kt`) | GitHub + F-Droid, `PUBLISHED_PACKAGE = "com.pixel.player"`, `FDROID_REPO`, `parseFdroidPackage`; `PixelPlayerApplication.startDeferredCoordinators()` вызывает `updateCheckScheduler.get().start()`; `MainActivity.kt` `ACTION_OPEN_UPDATES`; `SettingsMainList`/`SettingsRegistry`/`AppNavigation` `Updates`; manifest `REQUEST_INSTALL_PACKAGES` + receiver/service | **отключить полностью:** убрать `updateCheckScheduler.start()`, не планировать `UpdateCheckWorker`, обезвредить/убрать `UpdateInstallReceiver`/`UpdateDownloadService` из manifest, удалить `REQUEST_INSTALL_PACKAGES`, скрыть/убрать `Destination.UPDATES`/`Screen.Updates`/`ACTION_OPEN_UPDATES` (или вести в About), удалить F-Droid-ветку (`FDROID_REPO`/`parseFdroidPackage`) и тест `AppReleaseSourceTest`; обновить `SettingsMainListTest`/`LaunchIntentsTest` |
| JNI `equalizer_neon.cpp` / `EqualizerNativeDsp.kt` | `Java_com_pixel_player_data_equalizer_...` | при сохранении namespace не менять; при полном rename — переименовать символы/пакет, пересобрать CMake/NDK |
| `proguard-rules.pro`, `compose_stability.conf` | keep/stable `com.pixel.player.*` | при сохранении namespace не менять |
| `network_security_config.xml` | `usesCleartextTraffic=true` + user-CA | для Ponify-хоста `player.r4r1ty.fun` — domain-config: `cleartextTrafficPermitted="false"`, системные CA (без user-CA); строгий OkHttp-клиент Ponify (`ConnectionSpec.MODERN_TLS`, проверка схемы); локальный debug — только opt-in |
| `backup_rules.xml`/`data_extraction_rules.xml` (`allowBackup="true"`) | — | исключить `spotik_credentials` (+ plain-fallback), `spotik_database*`, `files/spotik/` (staging/torrents/trash), при необходимости `spotik_prefs`; токен не сохранять при `isFallback=true` |
| `fastlane/`, `PRIVACY.md`, `README.md`, `docs/` | бренд PixelPlayer | обновить под форк; сохранить `LICENSE`, `THIRD_PARTY_NOTICES.md`, добавить NOTICE о форке |

## Карта изменений по файлам

Порядок патчей P0 → P9 (каждый — отдельный коммит, по-русски, без AI-трейлеров, с проверкой). **Статус на 2026-12-30:** P0–P7 — **ACCEPT** (включая ребрендинг Ponify; P7 — HTTP-докачка/верификатор/MediaStore writer/worker); P8 (YouTube/torrent/Soulseek-исполнители) и P9 (полный namespace) — не начаты. Серверная задача **T2 v2 / `import-album-completion`** — вне P0–P9, **ACCEPT в сервере 0.2.0** (деплой O9 open; см. `03-DATA-AND-SYNC.md` §16, O20 resolved).

| Патч | Файлы | Что меняется | Проверка |
|---|---|---|---|
| **P0. Форк, бренд Ponify, апдейтер, сеть** (ACCEPT) | `app/build.gradle.kts`, `res/values*/strings.xml`, `MainActivityIntentContract.kt`, `shortcuts.xml`, manifest actions/permissions, `AutomationCommand.kt`, `docs/automation.md`, `PixelPlayerApplication.kt`, `data/update/*`, `SettingsMainList.kt`/`SettingsRegistry.kt`/`AppNavigation.kt`/`MainActivity.kt`/`SettingsCategoryScreen.kt`, `res/xml/network_security_config.xml`, `backup_rules.xml`/`data_extraction_rules.xml`, `README.md`/`NOTICE` | **ребрендинг ACCEPT:** `applicationId=fun.r4r1ty.ponify` (namespace `com.pixel.player` оставлен), `.debug` убран, `app_name=Ponify`, действия `fun.r4r1ty.ponify.*`, библиотека `Music/Ponify`, fastlane Ponify, апдейтер полностью удалён (`data/update`, manifest permission/receiver/service, UI/настройки/тесты), domain-config для `player.r4r1ty.fun` (main+debug, system CA, no cleartext), иммунитет бэкапа к секретам, fastlane/иконки/строки, атрибуция PixelPlayer/GPL | `assembleDebug`, установка рядом с апстримом, `pm list packages`, `am start -n fun.r4r1ty.ponify/com.pixel.player.MainActivity`, `pidof`, тест «апдейтер не стартует/Updates недоступен/нет REQUEST_INSTALL_PACKAGES»; unit 4557 тестов, lint 0 errors, release unsigned, smoke Tinydroid OK |
| **P1. Каркас `data/spotik/`** (ACCEPT) | новые `data/spotik/SpotikHlc.kt`, `SpotikReducer.kt`, `api/SpotikModels.kt`, `SpotikDatabase.kt`, `SpotikEntities.kt`, `di/SpotikModule.kt`; `app/src/test/.../spotik/*` + `resources/spotik/protocol-test-vectors.json` (+ v2) | HLC strict/observe, модели (с `ignoreUnknownKeys`), редьюсер, Room `spotik_database.db` **v1 сразу с `album_completion_json`** (8 таблиц, без миграции 1→2 — PM решение), DI; тест-векторы v1 (8) и v2 (11) | `:app:testDebugUnitTest --tests "*Spotik*"` зелёный |
| **P2. API, аккаунт, v2-флаг** (ACCEPT) | `data/spotik/api/SpotikApiService.kt`, `SpotikAccountStore.kt`, `SpotikPreferences.kt`, `repository/SpotikRepository.kt`, `SpotikAlbumCompletion.kt` (v1-fallback + v2 за `protocol >= 2`) | строгий OkHttp HTTPS+Bearer, `/healthz` (`protocol`/`features`) с кэшем по URL, `/v1/time`, `/v1/ops`, `/v1/snapshot?include_deleted=1` + replay ops `since=0` (точные per-field клоки; fallback seeded с warn), ошибки 429/`Retry-After`/401/403/413/400, токен только в Keystore (не сохранять при `isFallback`), `device_id`, `SpotikLibraryMutex`, canonical JSON Go-совместимый, статус персистится/`downloading`; `album_completion` шлётся только v2 | MockWebServer-тесты: 429→Retry-After→успех, 401/403/413/400 без зацикливания, 429 раньше 401, отсутствие токена в логах/plain-fallback, v1-клиент читает v2-ответ с `album_completion` (`ignoreUnknownKeys`) |
| **P3. Скан, маппинг, M3U** (ACCEPT) | `data/spotik/SpotikLocalScanner.kt`, `SpotikTrackMatcher.kt`, `SpotikM3uWriter.kt`, `SpotikPaths.kt`; хук в `data/worker/SyncWorker.kt` (или `SyncManager.kt`) и `MediaStoreObserver`/coordinator | `local_tracks` (path/sha256/size/mtime/ISRC/ULID для без-ISRC), diff → outbox, CUE/пустой путь пропуск, известный tombstone не воскрешается, **High explicit restore** + medium исправления сканера/`song_map`/MediaStore первое событие/хук/ISRC-null fallback, sanitize путей, маппинг `track↔song`, M3U атомарно через `DocumentTreeM3uFolder` под `SpotikLibraryMutex` | unit-тесты diff/ISRC/sha256/matcher/CUE/sanitize/tombstone; тест «trash не сканируется», M3U с абсолютными путями |
| **P4. Воркер синка и статус** (ACCEPT) | `data/spotik/SpotikSyncWorker.kt`, `SpotikSyncCoordinator.kt`; `PixelPlayerApplication.kt` (start), manifest (foreground dataSync уже есть) | unique work, foreground, retry/backoff с учётом `Retry-After`, periodic, onStart/скан-триггер, `StateFlow` статуса; хуки `SyncWorker`/`MediaStoreObserver`/`Application` | WorkManager test (`work-testing` есть), ручной синк к локальному `ponify-syncd`, E2E tombstone |
| **P5. Настройки и экран синка** (ACCEPT) | `presentation/navigation/Screen.kt`, `AppNavigation.kt`, `presentation/screens/SettingsMainList.kt`, `presentation/settings/search/SettingsRegistry.kt`, новые `presentation/spotik/SpotikSyncScreen.kt`, `SpotikSyncViewModel.kt`, `SpotikOnboardingSheet.kt`, `strings*_spotik.xml` (+ `values-ru`) | маршрут `spotik_sync`, ввод URL/токена, проверка соединения (`/healthz` + `/v1/time` + авторизованный запрос), статус/очередь/недостающие, кнопки, SAF-пикер `Music/Ponify`, `LocalNetworkAccessCard` | ручной smoke + скриншоты; логи `Ponify` |
| **P6. «Любимые песни» и «Альбомы»** (ACCEPT) | новые `presentation/spotik/SpotikLikedSongsScreen.kt`, `SpotikAlbumsScreen.kt` (+ detail), `Screen.kt`/`AppNavigation.kt`, секция/пункты входа, строки ru/en | списки из `spotik_tracks`/`album_completion`, бейджи наличия, play all/shuffle через `PlayerViewModel` + `spotik_song_map`, «Докачать альбом» (рецепты/`needs_manual`/нет в манифесте) | UI-тесты/скриншоты; play локального трека; пустые состояния; v1/v2 fallback альбомов |
| **P7. Докачка: каркас, HTTP, верификатор, MediaStore writer/worker** (ACCEPT) | `data/spotik/download/SpotikDownloadWorker.kt`, `RecipeDto`/`SpotikDownloadExecutor.kt`, `HttpDownloadExecutor.kt`, `SpotikMediaStoreWriter.kt`, `SpotikAudioVerifier.kt`, изменения в `SpotikRepository`/`wanted`/UI | очередь `wanted`, foreground `dataSync`, staging, строгий OkHttp + Range/частичные файлы, policy lossy/lossless, sha256, запись MediaStore `Music/Ponify` + `IS_PENDING`, upsert, триггер скана, `trash/` | тест MediaStore insert/upsert на Tinydroid, отмена/retry, свободное место |
| **P8. Исполнители T10** (не начат) | `YoutubeDownloadExecutor.kt`, `TorrentDownloadExecutor.kt`, `SoulseekDownloadExecutor.kt`, зависимости в `libs.versions.toml`/`build.gradle.kts` (`NewPipeExtractor:v0.27.2`, `libtorrent4j` + `android-arm64`/`android-x86_64`, `androidx.media3:media3-muxer:1.10.1`, desugaring), `THIRD_PARTY_NOTICES.md`/`docs/DEPENDENCY_LICENSES.md` | выбор библиотек T10 ACCEPT (T10R5), проверка лицензий/ABI/16KB, OggMuxer remux, `needs_manual` для Soulseek | unit/интеграционные тесты исполнителей, APK size/ABI |
| **P9. Опционально: полный namespace/тема** (не начат) | 1812 `.kt`, `equalizer_neon.cpp`, `EqualizerNativeDsp.kt`, proguard, compose_stability, строки бренда, seed темы/шрифт ru | только если нужно; рекомендуется не делать | полный `assembleDebug` + `testDebugUnitTest` + smoke |

Точки интеграции в существующие файлы (детально — `docs/pixelplayer-integration.md` §2):

- `PixelPlayerApplication.kt` (`startDeferredCoordinators()`): добавить `spotikSyncCoordinator.start()` (или ленивый запуск), не блокируя первый кадр; **не** вызывать `updateCheckScheduler.start()`.
- `di/AppModule.kt` / `di/Qualifiers.kt`: добавить `di/SpotikModule.kt` (`SpotikDatabase` `spotik_database.db`, `@SpotikOkHttpClient`/`@SpotikRetrofit`, `SpotikAccountStore`, `SpotikRepository`; Hilt `@HiltWorker` подхватится).
- `data/worker/SyncWorker.kt`: в конце успешного скана (после коммита) вызвать `spotikRepository.onLocalLibraryScanned()` (debounce → enqueue `SpotikSyncWorker`); не вставлять Ponify-логику в середину скана.
- `data/worker/SyncManager.kt`, `data/observer/MediaStoreObserver.kt`: переиспользовать паттерн триггеров; Ponify-синк — свой unique work, не смешивать с индикатором локального скана.
- `data/preferences/CredentialPreferences.kt`: **обязательно переиспользовать** `openCredentialPreferences(context, "spotik_credentials")` (EncryptedSharedPreferences + MasterKey AES256_GCM, fallback в plain при сбое Keystore). При `isFallback=true` токен **не сохранять** (показать предупреждение).
- `presentation/model/SettingsCategory.kt` — не добавлять новую категорию; `SettingsMainList.kt` → `Destination.SPOTIK` → `SpotikSyncScreen`; `SettingsRegistry.kt` → `SettingSpec` (`spotik_sync`, `spotik_server`, `spotik_token`, `spotik_download_missing`, `spotik_folder`); `SettingsCategoryScreen.kt` (1500+ строк) не трогать; настройки — в отдельный `SpotikPreferences` (DataStore `spotik_prefs` или префикс `spotik_`), не в `SettingsViewModel` (~60 зависимостей).
- `presentation/navigation/Screen.kt`/`AppNavigation.kt`: `SpotikSync("spotik_sync")`, `SpotikLiked("spotik_liked")`, `SpotikAlbums("spotik_albums")`, опционально `SpotikAlbumDetail("spotik_album/{albumKey}")`; навигация через `navigateSafely`.
- `data/playlist/M3uManager.kt`/`M3uFolder.kt`/`FolderGrants.kt`: переиспользовать `DocumentTreeM3uFolder` и SAF-grant для `SpotikM3uWriter`; двусторонний `M3uSync` не смешивать; **не** `CloudDownloadExports` для M3U.
- `utils/AudioMetaUtils.kt`/`SongTagWriters.kt`/TagLib: чтение/запись тегов в staging до публикации; `utils/MediaStorePermissionHelper.kt`: consent для чужих файлов; `utils/MediaItemBuilder.kt`/`PlayerViewModel`: воспроизведение через `spotik_song_map`.
- `ui/theme/Theme.kt`, `ColorRoles.kt`, `Type.kt`, `Shape.kt`, `ShapeCache.kt`, `presentation/components/expressive/*`: использовать без изменений; для `ru` решить вопрос шрифта (Roboto Flex).

**Guardrails форка:** upstream remote, ветка `spotik` от тега; не менять `LICENSE`/`THIRD_PARTY_NOTICES.md` (дополнять); не использовать имя/иконки апстрима как свои; без Play Services/проприетарных SDK; `Authorization`/токен не логировать; `.env`/`local.properties`/`keystore.properties` не коммитить; схему `PixelPlayerDatabase` не менять (Ponify — отдельная БД); логи `Timber.tag("Spotik")` (внутреннее имя); не ломать guardrails/тесты апстрима.

## Модуль `data/spotik/`

Фактические пути при сохранении namespace — `app/src/main/java/com/pixel/player/data/spotik/...` и `com/pixel/player/presentation/spotik/...`.

```text
app/src/main/java/com/pixel/player/data/spotik/
  api/SpotikApiService.kt        # /healthz (protocol/features), /v1/time, POST/GET /v1/ops, /v1/snapshot?include_deleted=1, /v1/tracks
  api/SpotikModels.kt            # Track (включая album_completion v2), Alias, SetPayload (add/update/delete/restore), Op, OpsPage, Snapshot, ApiError
  SpotikHlc.kt                   # HLC 24 символа, max(now, last+1ms), offset от /v1/time, MaxFutureSkew 5m
  SpotikReducer.kt               # детерминированный редьюсер: LWW (ts, device_id, op_id), aliases, alt_sources, contexts, album_completion (v2), updated_at/by
  SpotikDatabase.kt              # Room DB spotik_database.db v1 (8 таблиц), сразу с album_completion_json; миграция 1→2 не требуется (PM решение)
  SpotikEntities.kt              # сущности таблиц
  SpotikAccountStore.kt          # server URL, device_id, token (EncryptedSharedPreferences; не сохранять при isFallback)
  SpotikPreferences.kt           # DataStore: autoSync, downloadMissing, libraryTreeUri, lastStatusSnapshot
  SpotikLocalScanner.kt          # скан локальной библиотеки → local_tracks (path/sha256/size/mtime/isrc), diff → outbox; CUE/пустой путь пропуск; tombstone-защита
  SpotikTrackMatcher.kt          # маппинг local_tracks ↔ canonical Track (ISRC → path → sha256 → title/artist/duration)
  SpotikAlbumCompletion.kt       # разбор поля v2 album_completion / контекста album_complete, группировка альбомов, план «Докачать альбом»
  SpotikPaths.kt                 # санитизация сегментов пути (NFC, ≤255 байт, fallback Unknown)
  SpotikLibraryMutex.kt          # single-writer мьютекс (sync/download/m3u/ручные действия)
  SpotikRepository.kt            # цикл синка, статус StateFlow, очередь wanted, hooks
  SpotikSyncWorker.kt            # @HiltWorker CoroutineWorker
  SpotikSyncCoordinator.kt       # periodic/foreground/MediaStore-триггеры
  SpotikM3uWriter.kt             # liked_newest/liked_oldest/top_2026 (SAF DocumentTreeM3uFolder, атомарно)
  download/
    RecipeDto.kt                 # 1:1 fetcher/internal/model/model.go (snake_case, normalize(), canonical(), PinnedRecipe runtime-only)
    SpotikDownloadExecutor.kt    # интерфейсы download(jobId,...)/cancel(jobId), DownloadResult, DownloadOutcome
    SpotikSourceResolver.kt      # source + alt_sources → RecipeDto, нормализация, лимиты/секреты
    HttpDownloadExecutor.kt      # строгий OkHttp + Range + sha256 + staging
    YoutubeDownloadExecutor.kt   # T10: NewPipeExtractor (осн.) / InnerTubeX (запас), OggMuxer remux
    TorrentDownloadExecutor.kt   # T10: libtorrent4j
    SoulseekDownloadExecutor.kt  # T10: needs_manual + Seeker
    SpotikDownloadWorker.kt
    SpotikMediaStoreWriter.kt
    SpotikAudioVerifier.kt
  ui/SpotikSyncViewModel.kt
app/src/main/java/com/pixel/player/presentation/spotik/
  SpotikLikedSongsScreen.kt, SpotikAlbumsScreen.kt, SpotikSyncScreen.kt, SpotikOnboardingSheet.kt, SpotikAlbumDetailScreen.kt (опц.)
app/src/main/res/values/strings_spotik.xml, values-ru/strings_spotik.xml
app/src/test/java/com/pixel/player/data/spotik/...   # HLC, редьюсер, canonical JSON, matcher, API-ошибки, album_completion v1/v2
app/src/test/resources/spotik/protocol-test-vectors.json
```

### `SpotikDatabase` (Room, отдельная от `PixelPlayerDatabase`)

Таблицы и ключевые поля — в `03-DATA-AND-SYNC.md` §12: `spotik_tracks` (включая tombstone из `snapshot?include_deleted=1` и `album_completion_json` nullable v2; **Room v1 сразу с полем — миграция 1→2 не нужна, БД новая, сервер v2 уже есть, PM решение**), `spotik_field_clocks` (точные победители из replay ops `since=0` после snapshot; fallback seeded с warn), `spotik_aliases`/`spotik_sources` (опц.), `spotik_local_tracks`, `spotik_song_map`, `spotik_outbox`, `spotik_sync_state`, `spotik_wanted`, `spotik_album_completion` (`expected_total`, `source`: `v2_field`/`context`/`local`). Транзакции: pull+курсор — одной, ack outbox — одной, скан-дифф → outbox — одной; все записи в `spotik_tracks`/`local_tracks`/`outbox`/`wanted`/M3U — под общим `SpotikLibraryMutex`. `SpotikDatabase` — 8 таблиц, `version = 1` (без миграции 1→2); `PixelPlayerDatabase` не трогать.

## Сеть, HLC, редьюсер и tombstone

- **Транспорт:** HTTPS + `Authorization: Bearer <token>`; base URL из `SpotikAccountStore` (normalize: strip trailing `/`, validate `https://`; `http://` — только по явному флагу «разрешить HTTP для отладки» и только для `localhost`/`127.0.0.1`/эмулятор/локальный стенд). Публичный сервер — `https://player.r4r1ty.fun`. Для Ponify-хоста `network_security_config` запрещает cleartext и user-CA; OkHttp-клиент Ponify использует `ConnectionSpec.MODERN_TLS`/проверку схемы. Для локальных/Tailscale-адресов (`100.64.0.0/10`, RFC1918) перед ручным действием проверять `LocalNetworkAccess` (`data/stream/LocalNetworkAccess.kt` + `LocalNetworkAccessCard`); фон — без запроса разрешения.
- **Клиент:** отдельный `OkHttpClient` (`baseOkHttpClient.newBuilder()`), таймауты connect 10 с / read 30 с / write 30 с, `retryOnConnectionFailure(false)` (ретраями управляет `SpotikRepository`/WorkManager с учётом `Retry-After`); `HttpLoggingInterceptor` только в debug с `redactHeader("Authorization")`; токен/тела с секретами не логировать. Не дёргать `/healthz` и `/v1/time` в цикле (неавторизованный bucket 60 req/min, burst 20 — общий).
- **Модели/сериализация:** `kotlinx.serialization`, **`Json { ignoreUnknownKeys = true; explicitNulls = false }` для ответов сервера** (v1-клиент обязан принять ответ v2 с `album_completion`; v2-клиент — ответ v1 без поля); `set` — sealed `SpotikSet.Add/Update/Delete/Restore` с точными именами полей (`add`, `update`, `deleted`, `deleted_at`, `restore`). Исходящие unknowns не отправлять; `album_completion` — только при `healthz protocol >= 2`. Валидация `op_id`, `track_id`, `ts` (24 символа), `path` (NFC, относительный POSIX, без `..`, сегменты ≤255 байт), запрет секретных ключей в `source`/`alt_sources` (`cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl`).
- **Методы:**
  - `GET /healthz` (без токена) — `status/version/max_seq`; v2 — ещё `protocol`/`features`; отсутствие `protocol` = `1` (режим v1-fallback: `album_completion` не отправлять, не-лайкнутые треки полного альбома не качать/не создавать `add`);
  - `GET /v1/time` (без токена) → `offset = serverUnixMs - System.currentTimeMillis()` (учитывать RTT/2), сохранить в `sync_state`;
  - `POST /v1/ops` — батч ≤500 оп и ≤1 MiB; ответ `{"accepted":[],"duplicates":[],"max_seq":N}`; `device_id` не слать или слать совпадающий; `400 invalid_op`/`413` — не ретраить бесконечно (op в failed/quarantine или уменьшить батч); `401`/`403` — статус «нужна авторизация» без retry; `429` — уважать `Retry-After` (+ jitter), обрабатывать раньше `401/403`, лимит попыток; `5xx`/сеть — backoff;
  - `GET /v1/ops?since=<cursor>&limit=500` — цикл до `has_more=false`, сохранять `next_seq` в одной транзакции с применением;
  - **первый синк — строго `GET /v1/snapshot?include_deleted=1`** (получить `seq` и все треки, **включая tombstone**, сохранить курсор `seq`), затем `GET /v1/ops?since=seq`; **плюс replay ops `GET /v1/ops?since=0`** (пагинация до `has_more=false`) для точных per-field клоков `(ts, device_id, op_id)` в `spotik_field_clocks` без изменения протокола (PM решение; fallback seeded с `warn`, если replay недоступен); курсор синка при replay не откатывается. Без `include_deleted=1` клиент с локальными файлами не увидит tombstone и при скане создаст локальный `add`, воскресив удалённый трек. `include_deleted=0` — только для отладочного просмотра, не для первичного синка/пересборки БД;
  - `GET /v1/tracks` — только отладка.
- **Время/HLC:** `SpotikHlc` хранит `last_ts` (UTC ms) и offset; `nextTs(nowMs) = format(max(nowMs + offset, lastTs + 1))`; `observe(remoteTs)` поднимает `lastTs = max(lastTs, parse(remoteTs))`; формат `YYYY-MM-DDTHH:MM:SS.mmmZ` (24 символа, UTC); `MaxFutureSkew = 5m`.
- **Редьюсер (`SpotikReducer`):** чистые функции над состоянием + `Op`; 8 кейсов `docs/protocol-test-vectors.json` и 11 кейсов `docs/protocol-test-vectors-v2.json` копируются в `app/src/test/resources/spotik/` и прогоняются JUnit: `applyOps(empty, case.ops) == case.expected_snapshot` (сравнение по значению JSON; порядок `tracks` по `id`, `aliases` по `spotify_uri`, `alt_sources` по каноническому JSON; дополнительно — независимость от порядка операций). v2-векторы (add/LWW/null clear, `album_artist: null`, сборник) — в Android P0–P7 включены (ACCEPT); `album_completion` — только при `healthz protocol >= 2`; `ignoreUnknownKeys` для v1/v2-совместимости.
- **Идемпотентность:** `op_id` генерируется один раз при создании операции (например `op-android-<device_id>-<uuid/ulid>`), хранится в outbox; повторная отправка безопасна (`duplicates`).
- **Токен:** `SpotikAccountStore` поверх `CredentialPreferences` (`EncryptedSharedPreferences`, `MasterKey` AES256_GCM) — ключ `spotik_credentials`; при `isFallback=true` не сохранять токен; маска в UI, очистка по кнопке; никогда не в логах/бэкапах plain.

## Скан, ISRC, sha256, маппинг, M3U

1. **Триггеры:** конец успешного `SyncWorker` (хук в `SyncWorker.doWork`/`SyncManager`), `MediaStoreObserver` (debounce), foreground-возврат, ручная кнопка «Синк».
2. **`SpotikLocalScanner`** читает `PixelPlayerDatabase` (`songs`: `source_type = LOCAL`, `file_path`, `content_uri_string`, `duration`, `mime_type`, `date_added`, `media_store_date_modified`) + файл (`File(filePath)`/`ContentResolver`): `size`, `mtime`; для новых/изменённых (изменились `size`/`mtime` или нет записи) — потоковый sha256 (буфер 64–256 КБ, `Dispatchers.IO`, прогресс в `setProgress`/уведомление; для 1745 FLAC — фоновая задача, не блокировать UI) и ISRC. **CUE:** `Song` с `cueStartMs`/`cueEndMs != null` и несколько `Song` на один `file_path` не попадают в Ponify-скан (или матчатся по `(file_path, cueStart, cueEnd)` без sha256); пустой `file_path` пропускается.
3. **ISRC:** TagLib `TagLib.getMetadata(fd, readPictures = false)?.propertyMap` (ключи `ISRC` для FLAC/Opus Vorbis comments; для MP3 — ID3 `TSRC`/`TXXX:ISRC`, нормализовать в верхний регистр, 12 символов); при отсутствии — fallback по каталогу: матчинг по `path`/`title+artist`/`duration`; если ISRC найден — `track_id = trk_<ISRC>`, иначе стабильный `trk_<ulid>` (сохранить в `local_tracks`). Не полагаться только на MediaStore (ISRC там нет).
4. **Дифф `local_tracks`:** новый файл → outbox `add` (обязателен непустой `title`; поля `isrc, title, artists, album, album_artist, release_date, duration_ms, track_no, disc_no, path, format, size_bytes, sha256`, `source`/`alt_sources` — по возможности; `source` минимум `{"type":"local"}` или рецепт из манифеста); переименование/изменение sha256/path → `update {"path","sha256","size_bytes","format","duration_ms"}`; исчезновение файла — после grace-периода (например 24 ч/несколько сканов, чтобы не ловить unmount SD) → `delete` (tombstone); возврат файла → `restore`. **Проверка tombstone:** если для найденного `track_id` в `spotik_tracks` уже есть `deleted=true` (получен из `snapshot?include_deleted=1` или ops), **автоматический `add`/`restore` запрещён** — файл остаётся в `trash/`/не индексируется, UI показывает «удалён на другом устройстве»; `restore` — только явное действие пользователя. Исключить `filesDir/spotik/trash/` из сканируемого корня. Все изменения — под `SpotikLibraryMutex` и в одной транзакции с outbox.
5. **Маппинг `Track` ↔ локальный `Song`:** приоритет ISRC → путь (относительный от `Music/Ponify`, NFC) → sha256 → нормализованные title/artist/duration ±2–3 с; результат в `spotik_song_map`. Изменение пути/переименование — обновлять `local_tracks.path` и `spotik_song_map`, не теряя `song_id` (`LocalSongStore.applyChanges`/`SongIdMoves`).
6. **Tombstone:** `deleted=true` → локальный файл в `filesDir/spotik/trash/<track_id>/<имя>` (имена через `SpotikPaths.sanitizePathSegment`; 30 дней, затем чистка); в MediaStore удалить свой файл (приложение-владелец) или запросить consent для чужого; на UI скрыть из «Любимых»/«Альбомов». `restore` → вернуть из `trash/` в `Music/Ponify` (MediaStore insert) + op `update`/`add`.
7. **M3U:** после pull/скана — `SpotikM3uWriter` генерирует `liked_newest.m3u8` (по `added_at` убыв.), `liked_oldest.m3u8` (возр.), `top_2026.m3u8` (по `top_rank` 1–99) в выбранной SAF-папке `Music/Ponify` через `DocumentTreeM3uFolder`/`FolderGrants` (атомарно temp→backup→rename; **не** `CloudDownloadExports`); строки — абсолютные пути `<volumeRoot>/Music/Ponify/<rel>`, без `content://`; `<volumeRoot>` из `StorageManager`/MediaStore volume, не хардкодить primary; перезапись только при изменении содержимого; под `SpotikLibraryMutex`.

## SpotikSyncWorker и координатор

- `@HiltWorker class SpotikSyncWorker @AssistedInject constructor(ctx, params, repository)`; `CoroutineWorker`.
- Unique work `spotik_sync` (`ExistingWorkPolicy.KEEP` для фоновых, `REPLACE` для ручного запроса), `NetworkType.CONNECTED`, backoff `LINEAR/EXPONENTIAL 30s`, `runAttemptCount < 5` для transient; `OutOfQuotaPolicy.RUN_AS_NON_EXPEDITED_WORK_REQUEST` для expedited.
- Foreground: `getForegroundInfo()` + `setForeground()` (тип `dataSync`, канал уведомлений, образец `NavidromeSyncNotification`/`CloudDownloadNotifications`), прогресс `setProgress`; ловить `IllegalStateException` при отказе foreground (как в `NavidromeSyncWorker`).
- `SpotikSyncCoordinator`: `start()` из `PixelPlayerApplication.startDeferredCoordinators()`; periodic 6–12 ч (`KEEP`/`UPDATE`); разовый воркер по debounce-триггерам (`MediaStoreObserver`, конец скана, onStart); ручной `requestSync()`.
- Цикл `SpotikRepository.sync()` (под `SpotikLibraryMutex`): аккаунт/сеть → `GET /v1/time` → `SpotikLocalScanner` → push outbox батчами ≤500/≤1 MiB → pull: если курсора нет — **`GET /v1/snapshot?include_deleted=1`** (сохранить треки+tombstone, курсор `seq`), **replay `GET /v1/ops?since=0`** для точных per-field клоков (fallback seeded с `warn`; протокол не меняется), затем `GET /v1/ops?since=cursor` до `has_more=false`, редьюсер + курсор одной транзакцией → обновить `wanted` → `SpotikM3uWriter` → статус в `sync_state` и `StateFlow<SpotikSyncStatus>` (`lastSyncAt`, `cursor`, `pendingOps`, `missingCount`, `downloading`, `phase`, `lastError`, `needsAuth`).
- Ретраи: сеть/5xx/429 — `Result.retry()` с backoff (учитывать `Retry-After`, не дёргать `/healthz`/`/v1/time` в цикле); 401/403 — не ретраить; 400 `invalid_op` — запись ошибки op, не блокировать остальные; 413 — уменьшить батч.
- После pull: если есть `wanted` и включена докачка — `SpotikDownloadWorker.enqueue(...)`; после успешной закачки — `SpotikLocalScanner`/`SyncManager.incrementalSync` + outbox `add/update`.

## UI: «Любимые песни», «Альбомы», синк, настройки

- **Тема/локализация:** `MaterialTheme`-токены, `MotionScheme.expressive()`, `ExperimentalMaterial3ExpressiveApi` (`LoadingIndicator`, expressive-кнопки/формы), `ShapeCache` (cookie/clover/soft-burst), `ExpressiveEmptyState`, `CollectionPlayActions`, `NowPlayingBars`; dynamic color уже работает на API 31+ (Pixel), fallback `#6C4FF5` (при желании seed бренда `Ponify`). Строки — `res/values/strings_spotik.xml` + `res/values-ru/strings_spotik.xml` (`spotik_*`), не хардкодить. Шрифт: Google Sans Flex без кириллицы → для `ru` переключить `RoundedSans`/`Type.kt` на Roboto Flex (`genre_variable.ttf`) или проверить системный fallback скриншотами.
- **«Любимые песни»** (`SpotikLikedSongsScreen`, `spotik_liked`): источник `spotik_tracks` где `deleted=false` и `"liked" in contexts` (**1743**); список с обложкой/названием/артистом/альбомом/длительностью; бейдж «на устройстве»/«нет файла» + кнопка докачки; play all/shuffle через `PlayerViewModel` (локальные `Song` по `spotik_song_map`; отсутствующие — disabled или в `wanted`); сортировки (дата добавления новые/старые, `top_rank`, название), поиск, пустое состояние.
- **«Альбомы»** (`SpotikAlbumsScreen`, `spotik_albums`): группировка активных `spotik_tracks`: при наличии `album_completion` (v2) — `(album_completion.album_artist ?: track.artists[0], album_completion.album)`, иначе `(track.album_artist ?: artists[0], album)`. В список входят все альбомы лайкнутых треков + альбомы с `album_completion.complete == true` (v2) / `contexts` содержит `album_complete` (v1). Карточка: обложка, название, артист, прогресс «N из M на устройстве» (M = `expected_total` v2; на v1 — число треков с контекстом, бейдж скрыт), «Докачать альбом», детальный экран.
  - **v1-fallback (старый сервер):** «Альбомы» только по уже импортированным 1745 трекам (`liked`/`top2026`); не-лайкнутые треки полных альбомов в манифесте отсутствуют — UI показывает «нет в манифесте»/`needs_manual`, клиент не создаёт `add`; сборник с разными `artists[0]` может разбиться на группы. **v2 (сервер 0.2.0, ACCEPT):** поле `album_completion` из `snapshot`/ops, полнота по `expected_track_ids`, `expected_total`; подробно — `03-DATA-AND-SYNC.md` §16, `docs/protocol.md` §10.
  - **«Докачать альбом»:** перебирает треки альбома из `spotik_tracks`: локальный файл есть → пропуск; есть рецепт поддерживаемого типа (`http`/`youtube`/`torrent`) → `wanted.state=pending` → `SpotikDownloadWorker`; рецептов нет/только `soulseek`/неизвестный → `wanted.state=needs_manual`, причина `no_source_recipe`; `expected_track_id` отсутствует в `spotik_tracks` → «нет в манифесте» (не качать, `add` не создавать).
- **Экран синка** (`SpotikSyncScreen`, `spotik_sync`): карточка аккаунта (URL, `device_id`, статус токена маской, «Проверить соединение» — `/healthz` + `/v1/time` + авторизованный запрос, `LocalNetworkAccessCard` для локального/Tailscale URL); статус (`lastSyncAt`, `cursor_seq`, `pendingOps`, `missingCount`, `wanted` по состояниям, `lastError`, прогресс, `protocol/features`); кнопки «Синк» и «Докачать недостающие (N)», список очереди/недостающих с retry/«ручной разбор»; настройки (URL, токен, SAF-папка `Music/Ponify`, тумблеры «Автосинк», «Автодокачка недостающих», «Писать M3U в папку»); логи `Timber.tag("Spotik")` (внутреннее имя) без токенов/тел.
- **Точки входа:** `SettingsMainList` → `Destination.SPOTIK` → `SpotikSyncScreen`; `SettingsRegistry` → поиск; опционально секция на Home / карточка в `AccountsScreen`; маршруты — в `AppNavigation` + `Screen.kt`; экраны открывать с `playerViewModel` и `navController`.

## Встроенная докачка в APK (без Termux)

> **Статус:** `docs/downloader-in-apk.md` — **редакция 2 + T10-fix4, ACCEPT (T10R5)**: финальные правки `format_mismatch`/`size_mismatch`, `cancel(jobId)`, strict-sha для `format==""`. **P7 (HTTP-исполнитель, `SpotikAudioVerifier`, `SpotikMediaStoreWriter`, `SpotikDownloadEngine`, `SpotikDownloadWorker`, `spotik_downloads` v2) — ACCEPT**; **P8 (YouTube/torrent/Soulseek-исполнители) не начат** (заглушки `manual_required`); интерфейсы ниже — канонический контракт P7/P8 (синхронизирован с `pixelplayer-integration.md` §3.6 и `downloader-in-apk.md` §8.2).

**Поток:** `wanted` (Room) → `SpotikDownloadWorker` (WorkManager foreground `dataSync`, unique work на очередь/трек, network CONNECTED, для торрентов `UNMETERED` опционально, storage not low, прогресс/«Стоп», отмена) → `SpotikSourceResolver` выбирает рецепт (`source`/`alt_sources`: `torrent`, `youtube`, `http`, `soulseek`→`manual`) → `SpotikDownloadExecutor` качает в `filesDir/spotik/staging/<track_id>/` → проверка (TagLib + MediaMetadataRetriever + полный декод Media3/FFmpeg, длительность ±3 с, формат/mime, sha256 по политике) → policy lossy/lossless **до** записи → `SpotikMediaStoreWriter` пишет в `Music/Ponify/...` → обновить `local_tracks`, `spotik_song_map`, outbox `add/update` (`source`, `path`, `sha256`, `size_bytes`), `wanted.state=done`, уведомить `SyncManager` и `MediaStoreObserver`, перегенерировать M3U через `SpotikM3uWriter`.

**Единый контракт (по `downloader-in-apk.md` §8.2):**

```kotlin
@Serializable
data class RecipeDto(
    val type: String,
    val infohash: String? = null,
    val magnet: String? = null,
    val url: String? = null,
    val files: List<String>? = null,
    val quality: String? = null,
    @SerialName("video_id") val videoId: String? = null,
    val query: String? = null,
    val peer: String? = null,
    @SerialName("remote_path") val remotePath: String? = null,
)

data class DownloadResult(
    val stagingFile: File, val format: String, val quality: String?,
    val sha256: String, val sizeBytes: Long, val durationMs: Long,
    val lossy: Boolean, val recipe: RecipeDto, // canonical(), без секретов
)
sealed interface DownloadOutcome {
    data class Done(val result: DownloadResult) : DownloadOutcome
    data class NeedsManual(val reason: String) : DownloadOutcome // ManualError: без ретраев, перебор продолжается
    data class Retry(val reason: String, val backoffMs: Long) : DownloadOutcome
    data class Failed(val reason: String) : DownloadOutcome
}
interface SpotikDownloadExecutor {
    val type: String // "http" | "youtube" | "torrent" | "soulseek"
    suspend fun download(
        jobId: String,
        recipe: RecipeDto,
        pinned: PinnedRecipe?, // runtime-only pinnedSha256/headers; не сериализуется
        targetDir: File,
        onProgress: (downloaded: Long, total: Long?) -> Unit,
    ): DownloadOutcome
    fun cancel(jobId: String) // отменяет только своё задание; чужой/неизвестный jobId — no-op
}
```

- **Рецепты:** `RecipeDto` 1:1 с `fetcher/internal/model/model.go`; JSON snake_case (`video_id`, `remote_path`, `infohash`, `files`, `alt_sources`, `size_bytes`, `duration_ms`, `album_artist`, `track_no`); нормализация `type` (lowercase+trim), `infohash`; `PinnedRecipe(recipe, pinnedSha256, headers)` — runtime-only, в `source`/`alt_sources`/outbox/Room/логи не пишется; лимиты рецепта ≤65536 байт, `alt_sources` ≤64 записей и суммарно ≤65536 байт JSON, вложенность ≤8; запрещённые ключи (`cookie/token/authorization/password/secret/session/arl`); `NeedsManual` не ретраится (`attempts=0`), `Failed` ретраится (`attempts++`, 3 попытки, затем следующий рецепт); отмена оставляет `pending` без изменения attempts.
- **Статусы очереди — только словарь:** `pending`, `searching`, `downloading`, `verifying`, `importing`, `done`, `needs_manual`, `failed` (никаких `queued`/`resolving`); причины (`error_code`) отдельным полем: `no_source_recipe`, `lossy_refused_lossless`, `sha_mismatch`, `storage_permission_required`, `unsupported_recipe`, `insecure_http_recipe`, `ambiguous_youtube_match`, `alt_sources_too_large`, `no_space`, `duration_mismatch`, `decode_failed`, `rate_limited`, `http_403`, …; секреты в причины не попадают.
- **`lossy`/`quality` в манифест не вводить:** верхнеуровневого `quality` в `Track` нет (только `source.quality`/`alt_sources[].quality`); `lossy` — локальная пометка (`wanted`/`local_tracks`/`DownloadOutcome`); в ops писать только поля Track (`format`, `size_bytes`, `sha256`, `path`, `source`, `alt_sources` и т.п.).
- **Политика lossy vs lossless (согласована с `ponify-fetcher`):**
  - lossless-контракт: `isLosslessFormat(track.format)` (`flac, alac, wav, wave, aiff, aif, ape, wv, wavpack`) **или** (`format == ""` и `source.quality` обещает lossless, `RecipePromisesLossless`);
  - YouTube всегда lossy; если lossless-контракт или рецепт обещает lossless — `NeedsManual` до загрузки/после проверки, staging удаляется, **не** импортировать/не публиковать/не писать `update`, `needs_manual`/локальная пометка `lossy_refused_lossless` (ноль вставок в MediaStore);
  - lossy-результат разрешён только если манифест не обещает lossless; при непустом lossy `track.format` — фактический формат должен совпасть; lossless-результат может заменить lossy-контракт (улучшение) с новым `format`/`sha256`/`source`.
- **`expectedSha256`/`size_bytes` (T10-fix4):** lossless `format` требует совпадения фактического формата результата (иначе `format_mismatch` до sha/публикации); строгий pin (`sha256`/`size_bytes`) — при lossless-контракте с совпавшим форматом, **или при `track.format == ""` + непустых `track.sha256`/`size_bytes`** (синхронно с `fetcher/verify.go`), или runtime `PinnedRecipe.pinnedSha256/pinnedSizeBytes`; при несовпадении — удалить staging, один раз перекачать с нуля, повторно `Failed`/`NeedsManual` (`sha_mismatch`/`size_mismatch`); для lossy-замены старые sha256/размер контрактом не являются — пишутся новые (осознанное отличие Android от фетчера); при lossless-результате поверх lossy старый свой lossy-файл/строка MediaStore удаляются после публикации нового.
- **Исполнители и библиотеки (T10 ACCEPT / T10R5, ред. 2 + T10-fix4):**

| Источник | Основной вариант | Запасной | Примечания |
|---|---|---|---|
| **HTTP** | Строгий OkHttp-клиент (OkHttp 5.5.1): HTTPS-only, без cleartext/user-CA, `ConnectionSpec.MODERN_TLS`, системные CA, запрет приватных IP/даунгрейда/редиректов, sanitize URL/заголовков/ошибок; `PartialDownload`/`Range`/`If-Range`/`416`, лимит размера/Content-Type/Length, sha256 | — | `DownloadManager` не подходит; при `http://` вне debug → `NeedsManual("insecure_http_recipe")`; headers allowlist (`User-Agent`, `Accept`), `Authorization`/`Cookie`/`X-API-Key`/`Token`/`Session`/`ARL` отклоняются/не логируются. |
| **YouTube** | **NewPipeExtractor v0.27.2** (GPL-3.0, Java, JitPack, ~2.7 МБ с Rhino/jsoup/nanojson, core library desugaring) | **InnerTubeX v0.14.0** (GPL-3.0, KMP, AAR 2.08 МБ; `:potoken`-процесс — изолировать Hilt/Application) | Только lossy: itag **251** (WebM/Opus ~160 kbps) → remux **WebM→Ogg/Opus через `androidx.media3:muxer:1.10.1` (`OggMuxer`)** (MatroskaExtractor → `OggMuxer.Builder`, теги после remux TagLib; проверить OpusHead/Format в spike) или fallback **140** (AAC `.m4a`); `AudioContainer` PixelPlayer не знает WebM; anonymous VISIONOS 0.1 tokenless; cookies для MVP не нужны; cooldown/backoff на 429/403; `youtubedl-android` отклонён (Python 3.8 vs yt-dlp ≥3.11, 59–139 МБ). |
| **Торренты** | **libtorrent4j 2.1.0-39** (обёртка MIT, libtorrent BSD-3; jar 0.83 МБ + arm64 jar 6.2 МБ → `.so` 15.9 МБ, x86_64 jar 6.03 МБ; 16 KB alignment проверен) | **librqbit 9.1.0** (Apache-2.0, Rust через JNI); или `needs_manual` | In-process `TorrentSession` singleton; магнет/`.torrent`/`infohash`; проверка `infoHash()` после метаданных; `handle.filePriority(i, Priority.IGNORE)` для лишних файлов; `pause()` + `sessionManager.remove(handle)` (без удаления staging) сразу после готовности — **без сидирования**; отдача во время загрузки ограничивается ненулевым upload-limit (полностью запретить нельзя); fastresume в `filesDir/spotik/torrents/`; проверка места (`DownloadStorage`, резерв 300 МБ); ABI splits + x86_64 для AVD; проверить в spike. |
| **Soulseek** | **`needs_manual`** + кнопка «Открыть Seeker»/копирование запроса | `soulseek-rs-lib` 22.0.0 (MIT, Rust) через JNI — фаза 2 | Готовой Android-библиотеки нет; `slskd`/`slskr` (AGPL-3.0) не смешивать с GPL-3.0 (политически не берём); Seeker — отдельное приложение C# (`com.companyname.andriodapp1`, проверить deep-link). |

- **Проверка аудио:** TagLib 1.0.6 (ISRC/теги/длительность/свойства) + `MediaMetadataRetriever` + полный декод Media3/`FfmpegAudioRenderer` (`org.jellyfin.media3:media3-ffmpeg-decoder:1.9.0+1`, GPL-3.0) + sha256; опционально libFLAC JNI (BSD-3, ~0.3–0.5 МБ/ABI) для `flac -t`/MD5; `ffmpeg-kit` архивирован/не использовать, `ffmpeg-kit-next` — только локальная сборка (не в MVP). Теги/ISRC пишутся в staging-файл через TagLib **до** публикации в MediaStore.
- **Отмена/параллелизм:** `cancel(jobId)` хранит `Map<String, Job/Handle>` внутри executor'а, отменяет только своё задание; допустим документированный вариант «1 активная загрузка на executor»; `SpotikDownloadWorker` на `onStopped`/отмене вызывает `cancel(myJobId)` в `NonCancellable`; single-writer `SpotikLibraryMutex` только на запись/обновление БД/MediaStore/outbox/`wanted`/M3U (сетевой staging — вне мьютекса).
- **Апдейтер и бэкапы:** апдейтер полностью отключён (см. §4): нет `REQUEST_INSTALL_PACKAGES`, `UpdateInstallReceiver`, `UpdateDownloadService`, `UpdateCheckWorker` не планируется, `Destination.UPDATES`/`Screen.Updates`/`ACTION_OPEN_UPDATES` недоступны/ведут в About, F-Droid-ветки нет; в `backup_rules`/`data_extraction_rules` исключены `spotik_credentials`, `spotik_database*`, `files/spotik/`.
- **Оценка T10:** полный объём **11–20 рабочих дней** (фаза 0: 1–2; фазы 1–7: 10–18; перекрывается с P0–P7/P9, не прибавляется целиком); P8 (исполнители) реалистично **5–7 дней**; рост APK (arm64) ~+18–21 МБ (в основном `libtorrent4j.so` ~15.9 МБ; NewPipeExtractor ~2.7 МБ; `media3-muxer` ~0.1 МБ; опционально libFLAC ~0.5 МБ). **Общая оценка PixelPlayer по `downloader-in-apk.md`:** 17–25 дней (P8 3–5 внутри) с заменой P8 на 5–7 → **19–27 рабочих дней**.

## Запись в `Music/Ponify`, MediaStore, права Android 14–16

- **Путь A — MediaStore (основной, без новых разрешений):**
  - `RELATIVE_PATH = "Music/Ponify/<album_artist>/<album>/"` (сегменты — через `SpotikPaths.sanitizePathSegment`: NFC, `/`→`_`, trim, ≤255 байт UTF-8, пустое → `Unknown`; заканчивается `/`, без `..`); `DISPLAY_NAME`, `MIME_TYPE` (`audio/flac`, `audio/ogg`/`audio/opus`, `audio/mp4`, `audio/mpeg`), `IS_PENDING = 1`, теги (TITLE/ARTIST/ALBUM/ALBUM_ARTIST/TRACK/YEAR/ISRC — если колонка доступна); **upsert по `(RELATIVE_PATH, DISPLAY_NAME)`** в том же volume: сначала искать существующую свою строку `Audio.Media` → обновить её (`IS_PENDING=1` → запись → `IS_PENDING=0`), а не плодить дубли; иначе `ContentResolver.insert(MediaStore.Audio.Media.getContentUri(volumeName), values)`;
  - `openOutputStream(uri)` → копировать staging → `flush/close` → `update(uri, {IS_PENDING=0})`; при краше/отмене — очистка/переоткрытие своих `IS_PENDING=1`-записей при старте воркера (учитывать возможное 7-дневное автоудаление pending);
  - свои строки (созданные приложением) обновляются/удаляются без consent; если файл с тем же путём создан **не** этим приложением — `MediaStore.createWriteRequest`/`createDeleteRequest` (consent только по действию пользователя; `MediaStorePermissionHelper`), иначе `needs_storage_permission`/альтернативное имя;
  - тома: не хардкодить `/storage/emulated/0`; `MediaStore.getExternalVolumeNames`/`VOLUME_NAME`/`StorageVolume`, запись в secondary volume — `MediaStore.Audio.Media.getContentUri(volumeName)`;
  - разрешения: `READ_MEDIA_AUDIO` уже есть; `WRITE_EXTERNAL_STORAGE` на API 29+ для своих файлов не нужен; `MANAGE_EXTERNAL_STORAGE` не добавлять;
  - медиаскан: после `IS_PENDING=0` отдельный `MediaScannerConnection.scanFile` не обязателен; PixelPlayer увидит через `MediaStoreObserver`/сравнение поколений в `SyncManager`; после импорта — пнуть локальный скан/`SyncWorker` под `SpotikLibraryMutex`.
- **Путь B — SAF-дерево (запасной; `.m3u8`, обложки, не-аудио):** **M3U — через `SpotikM3uWriter` + `DocumentTreeM3uFolder`/`FolderGrants`** (не `CloudDownloadExports`); `CloudDownloadExports` — только пример SAF/для обложек/не-аудио; `DocumentsContract.createDocument`/`openOutputStream("wt")`, атомарность temp→backup→rename, persistable READ|WRITE grant.
- **`trash/`:** `filesDir/spotik/trash/<track_id>/` — вне MediaStore и вне `Music/Ponify`, хранение 30 дней, очистка по расписанию; никогда не класть в `Music/Ponify`; имена — через `SpotikPaths.sanitizePathSegment`.
- **Свободное место:** `DownloadStorage` (резерв 300 МБ) или аналог; отменяемая очередь; статусы в `wanted` и на экране синка.
- **Android 14–16 (и 17):**
  - **Android 14 (API 34):** обязателен `foregroundServiceType` и разрешение типа (`FOREGROUND_SERVICE_DATA_SYNC` уже есть); запуск FGS из фона ограничен (`ForegroundServiceStartNotAllowedException`); WorkManager `setForeground`/экспедированные — стандартный путь; `ACCESS_LOCAL_NETWORK` не enforced.
  - **Android 15 (API 35):** `dataSync` FGS суммарно **не более 6 ч за 24 ч**; по истечении `Service.onTimeout(int,int)` — несколько секунд на `stopSelf()`, иначе `RemoteServiceException`; таймер общий для всех dataSync-FGS приложения, возврат на передний план сбрасывает лимит; запуск dataSync из `BOOT_COMPLETED` ограничен. Длинные загрузки — foreground `dataSync` (образец `UpdateDownloadService`, но апдейтер выключен) с обработкой `onTimeout` (сохранить fastresume/`.part`, остановиться, `Result.retry`/кнопка), ручная кнопка «Докачать» всегда доступна.
  - **Android 16 (API 36):** «MediaStore version lockdown» — `MediaStore.getVersion()` уникален для приложения (не полагаться на строку версии; в PixelPlayer сравнение поколений — проверить); изменения фоновой работы/JobScheduler проверить на устройстве.
  - **Android 17 (API 37):** `ACCESS_LOCAL_NETWORK` (runtime, NEARBY_DEVICES) для локальной сети, включая Tailscale `100.64.0.0/10` — в PixelPlayer разрешение и логика уже есть; downloader-запросы к YouTube/трекерам — интернет, не локальная сеть; к `SpotikSyncWorker` — по существующей схеме `LocalNetworkAccess` (запрос только по действию пользователя, фон без запроса).
  - `REQUEST_IGNORE_BATTERY_OPTIMIZATIONS` уже есть — только по желанию пользователя; Doze/энергосбережение — WorkManager + foreground + ручная кнопка; торренты — `NetworkType.UNMETERED` (опция) + `PARTIAL_WAKE_LOCK`.

## Тесты, logcat, Tinydroid, E2E

### Unit-тесты (`:app:testDebugUnitTest`, JUnit Jupiter)

- **HLC:** формат 24 символа; монотонность `max(now, last+1ms)`; offset `/v1/time`; `observe(remote)`; граница `MaxFutureSkew`; парсинг/сериализация.
- **Редьюсер:** все 8 кейсов `protocol-test-vectors.json` (v1) и 11 кейсов `protocol-test-vectors-v2.json` (v2) → точное совпадение `expected_snapshot`; свойства: порядок применения не влияет; LWW по каждому полю; tie-break; aliases; `alt_sources`; `updated_at/by`; `album_completion` (add/LWW/null clear, `album_artist: null`, сборник); паритет v1/v2 в Android P0–P7 (ACCEPT).
- **Канонизация/валидация:** `op_id`/`track_id`/`ts`/`path` (NFC, `..`, сегменты ≤255 байт), запрет секретных ключей, canonical JSON `alt_sources`, **паритет canonical JSON Go↔Kotlin** на общем корпусе (ops/snapshot/aliases/contexts/`album_completion` v2), `400 invalid_op` для v1-неизвестного поля.
- **API-клиент (MockWebServer):** Bearer-заголовок и отсутствие токена в логах; `POST /v1/ops` идемпотентность (`duplicates`); пагинация `GET /v1/ops`; **первый синк вызывает `/v1/snapshot?include_deleted=1` и сохраняет tombstone**; `/healthz` v1 (нет `protocol`) → v1-режим, `album_completion` не отправляется; v2 (`protocol=2`) → отправляется; `429` + `Retry-After` (ждёт + jitter, лимит попыток, `429` раньше `401/403`); `401/403` → `needsAuth` без ретрая; `400 invalid_op`/`invalid_json` → op в `failed`/quarantine без цикла; `413` → уменьшение батча/один повтор; `5xx`/таймаут → backoff; лимит запросов к `/healthz`/`/v1/time`; курсор в одной транзакции с применением; **v1-клиент читает snapshot/ops v2 с `album_completion` (`ignoreUnknownKeys`) и сохраняет известные поля**.
- **Скан/маппинг:** `local_tracks` diff (новый/изменённый/удалённый/возвращённый); ISRC (ID3 TSRC/Vorbis ISRC/нормализация/fallback `trk_<ulid>`); sha256; маппинг ISRC/path/sha256; `trash` не входит в скан; **CUE:** `Song` с `cueStartMs`/`cueEndMs != null` и несколько `Song` на один `file_path` не попадают в Ponify-скан (или матчятся по `(file_path, cueStart, cueEnd)` без sha256), пустой `file_path` пропускается; **tombstone:** известный `deleted=true` не даёт авто-`add`/`restore`.
- **M3U:** содержимое `liked_newest.m3u8`/`liked_oldest.m3u8`/`top_2026.m3u8` (абсолютные пути, `#EXTINF`, сортировки), атомарная запись (temp→rename, ошибки/откат), отсутствие `content://`.
- **Настройки/секреты:** `SpotikAccountStore` (Keystore/fallback: при `isFallback=true` токен не сохраняется, отсутствие токена в plain-логах), валидация URL; `SpotikPaths` (кириллица, эмодзи, >255 байт, `..`, NUL, пустое → `Unknown`; `relPath` по `protocol.md`); `checkNoSecretKeys`-mirror (cookie/token/authorization/password/secret/session/arl в любом регистре/подстроке); sanitize URL/magnet/заголовков; канонический `RecipeDto` snake_case, нормализация, лимиты `alt_sources`.
- **Загрузчик (P7–P8):** lossy/lossless-политика (lossless `format` + youtube → пропуск без сети; lossless `source.quality` + lossy fallback → `needs_manual`, staging удалён, ноль outbox/MediaStore); `expectedSha256` strict/lossy; HTTP 206/If-Range/416/200/обрыв/редирект на приватный IP/даунгрейд/cleartext; параллельные `jobId` + `cancel(job1)` не трогает job2; `NeedsManual` vs `Failed`; remux `OggMuxer` (длительность/декод/теги, fallback AAC 140); выбор файлов торрента; `SpotikAudioVerifier`.
- **album_completion (v1-fallback и v2):** v1-клиент не отправляет поле; парсинг/валидация v2-поля (включая `album_artist: null` и сборник) — реализованы в P1–P2 (ACCEPT); группировка v1 — только по уже импортированным трекам (`liked`/`top2026`), `album_complete`/локальная таблица; для отсутствующих не-лайкнутых — «нет в манифесте»/`needs_manual`; план «Докачать альбом»: рецепт → `pending`, нет/неподдерживаемый → `needs_manual` (`no_source_recipe`), отсутствующий `expected_track_id` → «нет в манифесте»; лайкнутые треки не теряются.
- **Апдейтер отключён:** тест/проверка, что `updateCheckScheduler.start()` не вызывается, `UpdateCheckWorker` не планируется, `Destination.UPDATES`/`Screen.Updates` недоступны (или ведут в About), `ACTION_OPEN_UPDATES` не открывает экран, в manifest нет `REQUEST_INSTALL_PACKAGES`/`UpdateInstallReceiver`/`UpdateDownloadService`, `AppReleaseSource` без `FDROID_REPO`/`parseFdroidPackage`.

### Инструментальные/интеграционные (`androidTest`)

- Room: `SpotikDatabase` in-memory (8 таблиц, **v1 сразу с `album_completion_json` — без миграции 1→2, PM решение**), транзакция pull+курсор, outbox ack, `wanted` transition, заполнение `spotik_field_clocks` (replay `since=0`/fallback seeded); `PixelPlayerDatabase` не менялся.
- WorkManager `work-testing`: retry/backoff, `KEEP`/`REPLACE`, отмена, foreground fallback, `onTimeout` (Android 15).
- MediaStore: на **Tinydroid** (AVD на хосте не стартует) запись тестового FLAC в `Music/Ponify` (`IS_PENDING`, upsert по `(RELATIVE_PATH, DISPLAY_NAME)`), повторная загрузка не плодит дубль, скан PixelPlayer видит трек → `spotik_local_tracks`/`spotik_song_map`; удаление своего файла; consent для чужого; NFD/кириллица/эмодзи; очистка pending при старте; `.opus`/`.m4a` индексируются и видны PixelPlayer.
- UI: Compose UI-тесты/скриншоты (или ручной smoke) — «Любимые песни», «Альбомы», экран синка, ввод сервера/токена, ru-локаль, dynamic color на API 31+ (Pixel/эмулятор); `am start` по явному компоненту.
- Релиз/сборка: `assembleRelease` (R8/minify) с desugaring (NewPipeExtractor при minSdk 30), JitPack-группы (`com.github.TeamNewPipe`/case, `com.github.MetrolistGroup...` — проверить резолв), `useLegacyPackaging=false`, `zipalign -c -P 16 -v 4 app-release.apk`, x86_64/arm64 `.so`, апдейтер отсутствует, `backup_rules` с исключениями, установка рядом с апстримом (`fun.r4r1ty.ponify` vs `com.pixel.player`), подпись своим ключом.

### E2E сценарии (локальный `ponify-syncd` + Android)

1. **Первый синк:** пустая БД → **`GET /v1/snapshot?include_deleted=1`** (1745 треков + tombstone, если есть; проверить, что tombstone реально пришёл) → курсор `seq`, «Любимые песни» = 1743, «Альбомы» — группы; `wanted` = отсутствующие.
2. **Tombstone-защита:** создать на сервере трек → `delete` (tombstone) → новый клиент/очищенная БД делает первый синк с `include_deleted=1` → локальный файл с тем же `track_id`/ISRC не создаёт авто-`add` и не воскрешает трек; файл уходит в `trash/`/не индексируется; явный `restore` пользователем — единственный способ вернуть. Повторить без `include_deleted=1` — тест должен воспроизводить баг (документирует, почему параметр обязателен).
3. **Локальный файл:** закинуть 10 FLAC в `Music/Ponify` → скан → outbox `add/update` → `POST /v1/ops` → сервер показывает ops; повторная отправка → `duplicates`. Проверять только `file_path LIKE '%/Music/Ponify/%'` (весь MediaStore устройства может содержать другие треки; `SyncWorker` сканирует весь MediaStore — считать только `Music/Ponify`).
4. **Второе устройство/сервер:** добавить трек на «ноутбуке» (или curl) → Android pull → трек в манифесте и `wanted` → докачка HTTP-исполнителем → файл в `Music/Ponify` → MediaStore/скан → M3U обновились.
5. **Удаление/restore:** tombstone на сервере → локальный файл в `trash/`, скрыт из UI; `restore` → возврат; `trash/` не сканируется как новый `add`.
6. **Ошибки:** неверный токен (401), отозванный (403), сервер недоступен (retry/backoff, статус в UI), офлайн-накопление outbox → успешная отправка, 429 + `Retry-After`.
7. **M3U:** SAF-папка `Music/Ponify`, файлы созданы атомарно, пути абсолютные, содержимое совпадает с манифестом.
8. **album_completion:** сервер 0.2.0 (v2, ACCEPT) — импорт `album-completion.jsonl` (`import-album-completion`, 42 альбома / 416 записей) и `protocol: 2`; Android Room v1 сразу с `album_completion_json`, UI показывает полноту/`expected_total`; кнопка «Докачать альбом» ставит в `wanted` только треки с рецептами, без рецептов → `needs_manual`; для старого сервера v1 — честный fallback: только импортированные 1745 треков, `album_completion` не отправляется, `import-catalog` отвергает расширенные поля, отсутствующие не-лайкнутые — «нет в манифесте». До деплоя O9 тесты идут на локальном сервере 0.2.0.
9. **Загрузчик (после T10/P8):** YouTube 251→`OggMuxer`/140 и торрент magnet с выбором файла → запись в `Music/Ponify` → PixelPlayer видит и играет; lossless-трек с только lossy-рецептами → `needs_manual`, манифест не перезаписан; замер APK/времени; 16 KB alignment.

### Запуск и сбор логов

```bash
export ANDROID_HOME="$HOME/Android/Sdk"; ADB="$ANDROID_HOME/platform-tools/adb"; PKG=fun.r4r1ty.ponify
# Tinydroid (localhost:5555) — рабочий раннер; AVD на этом хосте падает SIGSEGV 139
COMPONENT="$("$ADB" -s localhost:5555 shell cmd package resolve-activity --brief "$PKG" | tr -d '\r' | grep -E '^[^ ]+/[^ ]+$' | tail -n 1)"
# ожидается fun.r4r1ty.ponify/com.pixel.player.MainActivity
"$ADB" -s localhost:5555 install -r app/build/outputs/apk/debug/app-debug.apk
"$ADB" -s localhost:5555 shell pm grant "$PKG" android.permission.READ_MEDIA_AUDIO
"$ADB" -s localhost:5555 logcat -c
"$ADB" -s localhost:5555 shell am start -W -n "$COMPONENT"
"$ADB" -s localhost:5555 shell pidof "$PKG"     # am start может вернуть 0 при Error type 3 — проверять pid!
"$ADB" -s localhost:5555 logcat -d -s Ponify:V AndroidRuntime:E > artifacts/logcat.txt
"$ADB" -s localhost:5555 exec-out screencap -p > artifacts/screen.png
"$ADB" -s localhost:5555 shell uiautomator dump /sdcard/window.xml && "$ADB" -s localhost:5555 pull /sdcard/window.xml artifacts/dump.xml

# 10 FLAC в Music/Ponify (НЕ копировать рекурсивно весь pilot-10: в нём 6 Opus + 3 FLAC + 1 MP3):
"$ADB" -s localhost:5555 shell mkdir -p /sdcard/Music/Ponify
for f in /home/alex/dev/spotik/artifacts/pilot-10/music/*.flac; do "$ADB" -s localhost:5555 push "$f" /sdcard/Music/Ponify/; done
"$ADB" -s localhost:5555 shell content call --uri content://media --method scan_volume --arg external_primary
# критерий «ровно 10» — считать только file_path в Music/Ponify, а не весь MediaStore
```

- `scripts/android-test.sh --apk <apk> --package fun.r4r1ty.ponify [--activity com.pixel.player.MainActivity]` — обёртка: поднимает Tinydroid (serve 18080, adb 5555) или AVD, ставит APK, определяет компонент через `cmd package resolve-activity --brief "$PACKAGE"` (fallback `$PACKAGE/com.pixel.player.MainActivity`), `logcat -c`, `am start -W -n "$component"`, проверяет `Error type 3`/`pidof`/`foreground`, снимает `screen.png`, `uiautomator`, `logcat.txt`, `meta.txt` в `artifacts/android-<timestamp>/`; падает при `FATAL EXCEPTION`/`ANR in`/`Fatal signal`/`Process ... has died`. По умолчанию рассчитан на PixelPlayer (скачивает release `v1.0.0-alpha.40` в `artifacts/apk/`, ищет локальные debug-сборки). Текущая проверка: release APK апстрима запущен на Tinydroid (`artifacts/android-20261229-224537/`).
- Локальный HTTP-стенд: `adb reverse tcp:8787 tcp:8787` + URL `http://127.0.0.1:8787` только debug opt-in; для эмулятора — `10.0.2.2:<port>`; в release — только HTTPS.
- Гигиена логов: в `adb logcat` нет Bearer-токена/`Authorization`/полных URL с токеном; нет FATAL/ANR; артефакты в `artifacts/` (gitignored).

## Сборка и подпись

- Debug universal: `./gradlew :app:assembleDebug -Ppixelplayer.enableAbiSplits=false`; результат — `app/build/outputs/apk/debug/app-debug.apk` (проверить имя).
- Release unsigned для проверки R8: `./gradlew :app:assembleRelease -Ppixelplayer.enableAbiSplits=false -Ppixelplayer.disableReleaseSigning=true`.
- Release подпись: `keystore.properties` в корне форка (`storeFile` по умолчанию `vz-pixelplay.jks`, `storePassword`, `keyAlias`, `keyPassword`; не коммитить) или свой long-lived keystore; `versionName`/`versionCode` — свои; `applicationId = fun.r4r1ty.ponify` (namespace `com.pixel.player`) ставится рядом с апстримом; автообновление отключено → обновления APK вручную/через свой канал.
- Проверка: APK содержит `libpixelplayer_dsp.so` и `libffmpegJNI.so`; при добавлении T10 — `libtorrent4j.so`/`libtaglib.so`/`libffmpegJNI.so` с 16 KB alignment (`readelf -l`, `zipalign -c -P 16 -v 4`), `useLegacyPackaging=false`, размер APK/ABI.
- Выпуск: только sideload/F-Droid-подобный канал/личная сборка (не Google Play); при распространении — исходники форка под GPL-3.0, `LICENSE`, `THIRD_PARTY_NOTICES.md`, NOTICE об изменениях, не использовать имя/торговые марки апстрима.

## Чек-лист spike (Go/No-Go, T9)

Таймбокс **1 день**, ветка форка от `v1.0.0-alpha.40`, артефакты в `artifacts/`. Подробно — `docs/pixelplayer-integration.md` §7–8. **Предусловия выполнены:** bootstrap (JDK 21, platform 37.1, NDK 27.2.12479018, CMake 3.22.1, Gradle 9.9.4, Tinydroid v0.11.5); AVD `Joty_API34` на этом хосте не стартует (SIGSEGV 139) — фиксируется как ограничение хоста, не приложения.

**Go (обязательны все пункты):**
1. `:app:assembleDebug -Ppixelplayer.enableAbiSplits=false` завершается успешно на JDK 21 / Gradle 9.9.4 / AGP 9.5.3 с `applicationId = fun.r4r1ty.ponify`, `namespace = com.pixel.player`, `app_name = Ponify`, отключённым апдейтером; APK содержит `libpixelplayer_dsp.so` и `libffmpegJNI.so`.
2. APK устанавливается и запускается на **Tinydroid** (`localhost:5555`) через явный компонент `fun.r4r1ty.ponify/com.pixel.player.MainActivity` (или `cmd package resolve-activity --brief`), проверено `pidof`/`dumpsys activity activities` (не полагаться на код возврата `am start`); `adb logcat` без FATAL/ANR, скриншот получен. AVD `Joty_API34` — зафиксировать причину отказа на этом хосте (SIGSEGV 139 emulator) и не засчитывать как проверку приложения.
3. Скан 10 FLAC: в `/sdcard/Music/Ponify` ровно 10 заранее выбранных FLAC (не копировать весь `pilot-10`: там 6 Opus + 3 FLAC + 1 MP3), после скана в `songs` ровно 10 записей с `file_path` в `Music/Ponify` (учитывать, что SyncWorker сканирует весь MediaStore — считать только `Music/Ponify`), хотя бы один воспроизводится/открывается; время/память приемлемы для раннера.
4. Добавлен видимый экран-заглушка Ponify (`Screen.SpotikSync` + пункт в настройках), открывается, пишет лог `Spotik` (внутреннее имя), не ломает навигацию; базовые unit-тесты (`:app:testDebugUnitTest`, минимум новые `*Spotik*` + полный/выборочный прогон с фиксацией исходного состояния) зелёные; экран/воркер апдейтера недоступны.
5. Воспроизводимость: команды сборки/установки/логов/скриншотов задокументированы и работают без Android Studio; артефакты сохранены.

**No-Go:** сборка не проходит за таймбокс (AGP 9.5.3 / BOM 2026.12 / platform 37.1 / NDK 27.2) и не чинится точечным патчем ≤1 дня; APK не ставится/не запускается/падает/ANR на Tinydroid (и/или на исправном AVD), либо скан 10 FLAC не работает; заглушка Ponify требует переписывания навигации/настроек/тестов и ломает сборку; ресурсы раннера недостаточны (постоянные OOM/ANR).

**Fallback:** Rhythm, Auxio или иной Kotlin/Compose-плеер с M3E; при необходимости — возврат к вариантам ADR-0002 по решению Алексея.

**Текущий статус T9/T9R3 и форка (2026-12-30): ACCEPT (T9R3); форк P0–P7 + ребрендинг Ponify — ACCEPT; P8/P9 не начаты.** Bootstrap выполнен (T1/T1R2 ACCEPT); сборка апстрима из исходников проверена; release/debug APK апстрима запущены на Tinydroid. Форк `app/` (PixelPlayer `v1.0.0-alpha.40`, ветка `spotik`, коммиты `2dd6743a6`, `11b25aa0b`; репо `r4r1ty-tech/ponify-player`): P0 + ребрендинг — приложение **Ponify**, `fun.r4r1ty.ponify`/`com.pixel.player`/`Music/Ponify`, апдейтер полностью удалён, network config/backup, fastlane/иконки/строки; полный unit-прогон **602 test suites / 4557 тестов** (на этапе P3/P4), затем **617 suites / 4663 теста** (P7 rfix) и **617 suites / 4664 теста** (после ребрендинга, 0 failures/errors/skipped) — зелёный, lint 0 errors, release unsigned собирается, smoke Tinydroid `SMOKE OK`. P1–P2 — `data/spotik/` Room v1 (8 таблиц сразу с `album_completion_json`), HLC/редьюсер v1/v2, API/аккаунт/репозиторий, replay ops `since=0` — ACCEPT. P3–P4 — сканер/ISRC/sha256/ULID/trash/матчер/M3U, воркер/координатор/хуки — ACCEPT. P5–P6 — UI «Любимые»/«Альбомы»/«Синк»/онбординг — ACCEPT. P7 — докачка HTTP/верификатор/MediaStore writer/worker, Room v2 `spotik_downloads` — ACCEPT. T10 ACCEPT (T10R5); P8/P9 не начаты.

## Риски и меры

| Риск | Детали | Мера |
|---|---|---|
| Альфа-апстрим | `v1.0.0-alpha.40`; обновление может требовать очистки данных (Room v1) | Пин на тег; отдельная `SpotikDatabase`; бэкапы `.pxpl`; ребейз только осознанно |
| Объём/связность | 365 тыс. строк, 1812 файлов, 164 `SettingSpec` | Только новые файлы `data/spotik`/`presentation/spotik` + 5–8 точечных хуков; отдельные коммиты |
| AI-контрибьютор | `google-labs-jules[bot]` — 539 коммитов | Ревью изменений апстрима при ребейзе; свои тесты |
| Лицензия | GPL-3.0-or-later + GPL FFmpeg | Сохранить `LICENSE`/`THIRD_PARTY_NOTICES.md`; форк открыт; не выдавать за PixelPlayer |
| MediaStore-only | Скан через `DATA` (deprecated); чужие файлы — только consent | Свои загрузки через MediaStore insert/upsert (`IS_PENDING`, `RELATIVE_PATH=Music/Ponify/`); consent через `MediaStorePermissionHelper`; SAF для M3U |
| Нет ISRC/sha256/size | В `songs` их нет | Свой `local_tracks`: TagLib/ID3/Vorbis ISRC, sha256, size, mtime; fallback `trk_<ulid>`; CUE пропускать |
| `album_completion` и v2 | Старый сервер v1 отвергает неизвестное поле `400 invalid_op` (историческое); сервер v2 `0.2.0` — ACCEPT (деплой O9 open) | Контракт `protocol.md` §10: `album_completion` только при `healthz protocol >= 2`, v1-fallback по `contexts: ["album_complete"]`/локальной таблице; `ignoreUnknownKeys`; **Room v1 сразу с `album_completion_json` — миграция 1→2 не нужна (PM решение)**; первая запись/синк — точные клоки через replay ops `since=0` (fallback seeded с warn) |
| Tombstone при первом синке | `GET /v1/snapshot` по умолчанию скрывает tombstone → локальный скан воскресит удалённый трек через `add` | Первый синк — **`?include_deleted=1`**, сохранять tombstone; запрет авто-`add`/`restore` для известного tombstone; E2E-тест |
| 429/rate limit и штормы ретраев | Неавторизованный bucket 60/min общий на `/healthz`/`/v1/time`/неверный токен | `Retry-After` + jitter, лимит попыток, `429` раньше `401/403`, не дёргать `/healthz`/`/v1/time` в цикле, MockWebServer-тесты |
| Токен в plain-fallback | `CredentialPreferences` при сбое Keystore уходит в plain | `SpotikAccountStore` не сохраняет токен при `isFallback=true`; предупреждение; тест; исключения в backup rules |
| Бренд/пакет/апдейтер | `com.pixel.player`, JNI, automation, апдейтер на GitHub/F-Droid | P0 ACCEPT: апдейтер полностью удалён (`data/update`, manifest permission/receiver/service, UI/настройки/тесты), actions `fun.r4r1ty.ponify.*`, namespace оставлен; launch component `fun.r4r1ty.ponify/com.pixel.player.MainActivity`; тест установки рядом с апстримом; полный namespace — P9 (не начат) |
| Шрифт без кириллицы | Google Sans Flex не содержит `0400–04FF` | Roboto Flex для `ru` или системный fallback + скриншоты |
| Сеть/секреты | `usesCleartextTraffic=true`, user-CA; upstream `CloudStreamSecurity` | HTTPS (opt-in HTTP только localhost/debug); domain-config для `player.r4r1ty.fun`; строгий OkHttp для рецептов; `redactHeader("Authorization")`; sanitize URL/magnet/заголовков; `LocalNetworkAccess` для локальных/Tailscale URL |
| Докачка без Termux | YouTube-экстракторы хрупки; торрент-библиотеки — вес/ABI/лицензии; WebM не проигрывается | Интерфейсы исполнителей (`RecipeDto` 1:1 с fetcher), запасные InnerTubeX/librqbit, `OggMuxer`/AAC fallback, `needs_manual`, кнопка «Докачать» всегда доступна; T10 до кода P8 |
| Android 14–17 фон/права | FGS dataSync 6 ч/24 ч (15+), FGS из фона (12+), MediaStore lockdown (16), `ACCESS_LOCAL_NETWORK` (17) | Foreground `dataSync` + `onTimeout` + fastresume + ручная кнопка; проверка на API 34/37; unit-тест `LocalNetworkAccess`; запуск только из UI/по кнопке |
| AVD на хосте | `Joty_API34` падает SIGSEGV 139 (emulator 36.6.11) | Рабочий раннер — Tinydroid; AVD не трогать; проверка AVD — на другом хосте/после обновления emulator; `ACCESS_LOCAL_NETWORK` — unit-тест/API 37 позже |
| Размер APK | +~18–21 МБ (arm64) с libtorrent4j | ABI splits (кроме universal для эмулятора); принять цену или fallback librqbit/HTTP/manual |
| Безопасность | Малваре в раздачах, path traversal, подмена URL | Валидация путей/размеров/MIME; staging только в приватной папке; не запускать файлы; проверка длительности/декода; секреты не логировать; `SpotikLibraryMutex` |
