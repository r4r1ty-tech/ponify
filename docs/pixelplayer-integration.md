# PixelPlayer: аудит, карта кода и план интеграции Ponify

Дата: 2026-12-29. Дополняет `docs/ADR-0003-pixelplayer.md` (решение) и `docs/protocol.md` / `docs/protocol-test-vectors.json` (контракт синка). Аудит-клон: `/tmp/opencode/pixelplayer-audit` (shallow, тег `v1.0.0-alpha.40`, коммит `03439590036b101216ac356474f02332b2522dc4`). Все пути ниже — от корня клона PixelPlayer, если не указано иное.

> **Статус на 2026-12-30:** документ — план T9-fix; фактически **Android P0–P7 + ребрендинг Ponify — ACCEPT**, P8 (YouTube/торрент/Soulseek-исполнители) и P9 (namespace) не начаты; актуальные контракт/состояние — `docs/API.md`, `docs/CLIENTS.md`, `docs/spec/05-ANDROID-APP.md`, `app/PLAN.md`. Исходный план патчей сохранён.

## 1. Фиксация базы и факты аудита

### 1.1. Точка отсчёта

| Что | Значение |
|---|---|
| Репозиторий | `https://github.com/PixelPlayerHQ/PixelPlayer` |
| Коммит / тег | `03439590036b101216ac356474f02332b2522dc4` = `v1.0.0-alpha.40` (2026-12-28T22:39:02+03:00) |
| Релиз | prerelease `v1.0.0-alpha.40`, 2026-12-28T20:41:38Z; arm64-v8a APK 28 845 952 Б, armeabi-v7a 28 297 098 Б |
| Лицензия | GPL-3.0-or-later (`README.md`, `LICENSE`), FFmpeg-декодер — GPL-3.0, шрифты — OFL-1.1 |
| Метрики GitHub | 7187 ★, 613 форков, 4 открытых issue; `google-labs-jules[bot]` — 539 коммитов (AI-контрибьютор) |
| Объём | 1812 `.kt` (365 645 строк), 579 unit-тестов, 73 androidTest, 99 файлов `strings*.xml` (3418 ключей en / 3381 ru) |
| Модули | `:app`, `:baselineprofile` |

### 1.2. Версии и сборка

| Компонент | Версия / путь |
|---|---|
| JDK | **21** (`sourceCompatibility/targetCompatibility = VERSION_21`, `jvmTarget = JVM_21`); на ноуте `~/.jdks/temurin-21.0.13+2` (в PATH по умолчанию JBR 17 — переопределять `JAVA_HOME`) |
| Gradle | wrapper **9.9.4** (`gradle/wrapper/gradle-wrapper.properties`) |
| AGP | **9.5.3** (`gradle/libs.versions.toml`) |
| Kotlin | **2.5.0**; KSP **2.3.16** |
| Compose | BOM **2026.12.00**; Material3 — из BOM (отдельной версии в каталоге нет); Material Components `com.google.android.material` 1.14.0 |
| compileSdk / targetSdk / minSdk | **37.1** (`compileSdk { version = release(37) { minorApiLevel = 1 } }`), **37**, **30** (Android 11+) |
| NDK / CMake | **27.2.12479018** / **3.22.1** (`app/src/main/cpp/CMakeLists.txt`, цель `pixelplayer_dsp`, `equalizer_neon.cpp`) |
| Room / Hilt / WorkManager | 2.8.5 / 2.61 / 2.12.0 |
| Media3 | 1.10.1 (`media3-session`, `media3-exoplayer`, FFmpeg `org.jellyfin.media3:media3-ffmpeg-decoder:1.9.0+1`, MIDI, HLS) |
| Сеть | Retrofit 3.0.0, OkHttp 5.5.1, Gson 2.15.0, kotlinx.serialization 1.13.0 |
| Крипто/настройки | `security-crypto` 1.1.0 (`EncryptedSharedPreferences` + `MasterKey`), DataStore 1.3.0 |
| Прочее | Coil 2.7.0, Navigation 2.10.2, Paging 3.5.3, Glance 1.3.0-alpha02, `io.github.kyant0:taglib:1.0.6`, `jaudiotagger:3.0.1`, JUnit Jupiter 6.1.3, MockK, Turbine, Truth |

**Состояние окружения ноутбука (2026-12-29; проверить в спайке):**
- JDK 21 есть: `~/.jdks/temurin-21.0.13+2`; JBR 17 — в PATH.
- Android SDK (`~/Android/Sdk`): `build-tools;37.0.0`, `cmake;3.22.1`, `emulator 36.6.11`, `platform-tools 37.0.0`, `platforms;android-36.1`, `platforms;android-37.0` (в `sdkmanager --list_installed` не значится), `system-images;android-34;google_apis;x86_64`.
- **Не хватает для сборки PixelPlayer:** `platforms;android-37.1` (нужен для compileSdk 37.1) и `ndk;27.2.12479018` (стоит только `ndk/28.2.13676358`). Установка — после согласия (см. §5.1). Точные имена пакетов и доступность в `sdkmanager --list` проверить в спайке.
- AVD: `Joty_API34`, `Joty_API34_NEW`; adb сейчас видит `emulator-5554` и `localhost:5555` (Tinydroid). `scripts/android-test.sh` уже по умолчанию работает с **PixelPlayer** (скачивает `PixelPlayer-1.0.0-alpha.40-900040-arm64-v8a.apk`, пакет `com.pixel.player` для апстрима, локальные сборки из `app/`/`app/app/`), поддерживает `--apk`, `--package`, `--activity` и разрешает launch-component через `cmd package resolve-activity --brief`.

**Полный список `uses-permission` в `AndroidManifest.xml` апстрима:** `INTERNET`, `ACCESS_LOCAL_NETWORK`, `ACCESS_NETWORK_STATE`, `BLUETOOTH` (maxSdk 30), `BLUETOOTH_CONNECT`, `READ_MEDIA_AUDIO`, `READ_MEDIA_IMAGES`, `READ_MEDIA_VISUAL_USER_SELECTED`, `READ_EXTERNAL_STORAGE` (maxSdk 32), `WAKE_LOCK`, `MODIFY_AUDIO_SETTINGS`, `VIBRATE`, `FOREGROUND_SERVICE`, `FOREGROUND_SERVICE_DATA_SYNC`, `POST_NOTIFICATIONS`, `POST_PROMOTED_NOTIFICATIONS`, `FOREGROUND_SERVICE_MEDIA_PLAYBACK`, `WRITE_SETTINGS`, `SCHEDULE_EXACT_ALARM`, `REQUEST_INSTALL_PACKAGES`, `REQUEST_IGNORE_BATTERY_OPTIMIZATIONS`. Для Ponify-модуля новых разрешений не нужно (кроме `REQUEST_INSTALL_PACKAGES` — его в форке убираем вместе с апдейтером).

### 1.3. Ключевые возможности апстрима

- Плеер: Media3 ExoPlayer + FFmpeg/MIDI, gapless, crossfade, fade, skip silence, A-B repeat, loudness EBU R128, sleep timer, внешние файлы.
- DSP: мультибендовый/16-полосный параметрический эквалайзер, ~8800 AutoEq-профилей, crossfeed, night mode, NEON-C++ (`pixelplayer_dsp`), rhythm haptics.
- Библиотека: скан MediaStore MP3/FLAC/AAC/OGG/Opus/WAV/M4A/ALAC/AIFF, CUE-листы, альбомы/артисты/жанры/папки, избранное, плейлисты (M3U/Exportify CSV импорт), закладки, статистика/Recap, редактирование тегов и обложек.
- Онлайн: Navidrome/Subsonic (мультиаккаунты, двусторонние favorites/playlists, стриминг, offline-загрузки), Jellyfin, Radio Browser, MusicBrainz (по действию), ListenBrainz (очередь), LRCLIB/Deezer (опционально); Play Services не требуются.
- UI: Compose, M3E, dynamic color, AMOLED, альтернативные иконки, адаптивные раскладки, predictive back, Glance-виджеты; Android Auto (медиа-браузер); automation-intents (Tasker и др.); резервные копии `.pxpl` (шифрованные/обычные).
- Нет: универсального remote-sync с собственным API, ISRC/sha256 в БД, встроенной докачки из YouTube/торрентов (только загрузка с Navidrome/Jellyfin).

### 1.4. Риски

| Риск | Детали | Мера |
|---|---|---|
| Альфа | `v1.0.0-alpha.40`; README: альфа-обновление может требовать очистки данных; Room v1 до 1.0.0 меняется на месте | пин на тег; отдельная `SpotikDatabase`; бэкапы `.pxpl`; без миграций `PixelPlayerDatabase` без нужды |
| Объём и связность | 365 тыс. строк Kotlin, 1812 файлов, 164 `SettingSpec`, 99 файлов строк; `SettingsViewModel` ~60 зависимостей | новые файлы в `data/spotik/` и `presentation/spotik/`, точечные хуки в 5–8 местах |
| AI-контрибьюторы | `google-labs-jules[bot]` — 539 коммитов | ревью изменений апстрима при ребейзе; тесты на свои патчи |
| Лицензия | GPL-3.0-or-later + GPL FFmpeg | сохранить `LICENSE`, `THIRD_PARTY_NOTICES.md`; форк открыт; не выдавать за PixelPlayer |
| MediaStore-only | скан читает `MediaStore.Audio.Media` (`DATA` deprecated); общего SAF-сканера аудио нет; чужие файлы удаляются только consent-диалогом | свои загрузки вставлять в MediaStore (`RELATIVE_PATH = Music/Ponify`) — ими владеет приложение; для M3U — SAF tree; consent для чужих файлов переиспользовать из `MediaStorePermissionHelper` |
| Нет ISRC/sha256/size | `songs` не хранит ISRC, sha256, размер; `RawSongData` — тоже | собственный `local_tracks`: извлечение ISRC (TagLib/Vorbis/ID3 TSRC), sha256 + size + mtime, маппинг |
| Нет `album_completion` в протоколе v1 | модель `Track` v1 такого поля не имеет, неизвестные поля `set` отклоняются `400 invalid_op` | контракт зафиксирован: `contexts: ["album_complete"]` + проект v2-поля `album_completion` (§3.8, `docs/protocol.md` §10), авто-детект версии через `/healthz`, без отправки поля на v1 |
| Бренд/пакет | `com.pixel.player`, `PixelPlayer`, automation `com.pixel.player.*`, JNI `Java_com_pixel_player_*`, провайдеры `${applicationId}`, апдейтер на GitHub апстрима | план P0/P9 (§4), отключить апдейтер (все точки — §3.7/P0), сменить строки/действия/иконки; launch-component `fun.r4r1ty.ponify/com.pixel.player.MainActivity` |
| Шрифт | `gflex_variable.ttf` (Google Sans Flex) не содержит кириллицу (диапазон `400–4ff` отсутствует); Roboto Flex (`genre_variable.ttf`) — содержит | для `ru` переключить основной шрифт на Roboto Flex или проверить fallback на скриншотах |
| Сеть/токен | `usesCleartextTraffic=true`, user-CA в `network_security_config`; `CredentialPreferences` при сбое Keystore уходит в plain-fallback | Ponify: только HTTPS (`network_security_config` domain-config `player.r4r1ty.fun` без cleartext/user-CA + `ConnectionSpec.MODERN_TLS`/проверка схемы в OkHttp); `SpotikAccountStore` не сохраняет токен при `isFallback=true`; `Authorization` редактируется в логгере; `LocalNetworkAccess` для локальных/Tailscale URL (§3.9) |
| CUE и пустые пути | на один `file_path` может быть несколько `Song` (CUE-треки, `cueStartMs`/`cueEndMs`), встречается пустой `file_path` | исключать CUE-треки из Ponify-скана или матчить по `(file_path, cueStartMs, cueEndMs)` без sha256 файла; пустой `file_path` пропускать (§3.4) |
| 429 rate limit | неавторизованный bucket `60/min`, burst `20` (общий для `/healthz`, `/v1/time` и неверных токенов), авторизованный `300/min`, burst `60`; `429 rate_limited` + `Retry-After` | уважать `Retry-After` (+ jitter), без зацикливания; 429 приоритетнее 401/403; тесты 429/401/403/413/400 (§3.3, §6.1) |
| Tombstone при первом синке | `GET /v1/snapshot` по умолчанию скрывает tombstone → локальный скан может воскресить удалённый трек через `add` | первый синк — `GET /v1/snapshot?include_deleted=1`; запретить авто-`add` для известных tombstone; только явный `restore`; E2E-тест (§3.3, §3.4, §6.3) |
| Докачка без Termux | YouTube-экстракторы хрупки; торрент-библиотеки — нативные AAR и лицензии | интерфейсы исполнителей, выбор библиотек в T10; кнопка «Докачать» всегда доступна; статусы `needs_manual` |

---

## 2. Карта кода для интеграции

Все пути — в `app/src/main/java/com/pixel/player/`, если не указано иное.

### 2.1. Точка входа, DI, сборка

| Файл | Роль | Что делаем |
|---|---|---|
| `PixelPlayerApplication.kt` | `@HiltAndroidApp`, `Configuration.Provider` (`HiltWorkerFactory`), `startDeferredCoordinators()` после первого кадра: `SyncManager.start()`, `M3uSyncCoordinator.start()`, `updateCheckScheduler.start()`, loudness, restore; `DefaultLifecycleObserver` onStart/onStop | добавить `spotikSyncCoordinator.start()` (или ленивый запуск из `startDeferredCoordinators`), не блокируя первый кадр |
| `di/AppModule.kt` | Room `PixelPlayerDatabase` (`pixelplayer_database`, WAL, callback), DataStore, OkHttpClient (8 с таймауты, User-Agent `PixelPlayer/1.0`, логгер с `redactHeader("Authorization")`), `@FastOkHttpClient`, Retrofit для LRCLIB/Deezer, репозитории | добавить `di/SpotikModule.kt`: `SpotikDatabase` (`spotik_database.db`), `SpotikApi`/OkHttp (таймауты 15–30 с, отдельный base URL из настроек), `SpotikAccountStore`, `SpotikRepository`, `SpotikSyncWorker` (Hilt `@HiltWorker` подхватится автоматически) |
| `di/NetworkModule.kt` | Retrofit для ListenBrainz | не трогать |
| `di/Qualifiers.kt`, `di/DispatcherProvider.kt` | `@FastOkHttpClient`, `@DeezerRetrofit`, `@ListenBrainzRetrofit`, `@AppScope`, `@IoDispatcher` и т.п. | добавить `@SpotikOkHttpClient`/`@SpotikRetrofit` (по образцу) |
| `app/build.gradle.kts` | `namespace`/`applicationId` `com.pixel.player`, debug `applicationIdSuffix = ".debug"`, splits ABI (arm64-v8a/armeabi-v7a, universal off), R8 release, room.schemaLocation, compose stability | `applicationId = "fun.r4r1ty.ponify"`, убрать `.debug`-суффикс (или осознанно оставить), `versionName`; опционально новые зависимости (muxer/библиотеки T10) |
| `gradle/libs.versions.toml` | каталог версий | добавлять зависимости только при необходимости (Retrofit/OkHttp/Gson/kotlinx.serialization/Room/WorkManager/security-crypto уже есть) |
| `app/src/main/AndroidManifest.xml` | права, `MainActivity`, `MusicService` (MediaLibraryService), `SystemForegroundService` (`dataSync`), `AutomationReceiver`, `FileProvider` (`${applicationId}.provider`), `SharedArtworkContentProvider` (`${applicationId}.artwork`), виджеты, `UpdateDownloadService` | новые permission не нужны (INTERNET, READ_MEDIA_AUDIO, FOREGROUND_SERVICE_DATA_SYNC, POST_NOTIFICATIONS уже есть); при deep links добавить intent-filter; automation-действия переименовать |
| `app/proguard-rules.pro` | keep для `com.kyant.taglib`, `org.jaudiotagger`, Gson-моделей `com.pixel.player.data.*` | добавить keep для Gson-моделей Ponify (если Gson) или ничего (kotlinx.serialization); при смене namespace — обновить пути |
| `app/compose_stability.conf` | список stable-классов (`com.pixel.player.data.model.*` и др.) | добавить новые UI-модели Ponify (immutable) при необходимости |

### 2.2. Локальный скан и MediaStore (основа для `local_tracks`)

| Файл | Роль | Точки интеграции |
|---|---|---|
| `data/worker/SyncWorker.kt` | 78 КБ; `@HiltWorker CoroutineWorker`; режимы `INCREMENTAL/FULL/REBUILD`; читает `MediaStore.Audio.Media` (проекция: `_ID, TITLE, ARTIST, ARTIST_ID, ALBUM, ALBUM_ID, ALBUM_ARTIST, DURATION, DATA, MIME_TYPE, TRACK, YEAR, DATE_ADDED, DATE_MODIFIED`, жанры из `Audio.Genres`); обновлённые строки сверяет с Room (`isSongUnchanged`), читает встроенные теги (TagLib/AudioMetaUtils), CUE, сохраняет через `LocalScanIndexer`/`LocalSongStore`, в конце вызывает `cloudSyncCoordinator.syncUnifiedCloudLibraries()` | в конце успешного скана (после коммита) дёрнуть `spotikRepository.onLocalLibraryScanned()` (debounce → enqueue `SpotikSyncWorker`); не вставлять Ponify-логику в середину скана |
| `data/worker/SyncManager.kt` | планировщик: unique work `SyncWorker.WORK_NAME`, `sync()`, `incrementalSync()`, `fullSync()`, `rebuildDatabase()`, `syncProgress`, `isSyncing`, `syncFailed`; `MediaStoreObserver`, `LocalLibraryChangeTracker`; автозапуск по изменению MediaStore (debounce 1.5 с), foreground catch-up, periodic maintenance | переиспользовать паттерн; Ponify-синк — свой unique work, не смешивать с локальным скан-индикатором |
| `data/worker/LocalLibraryChangeTracker.kt` | версии изменений MediaStore, follow-up скана | не трогать; Ponify-сканер сам читает БД/MediaStore после скана |
| `data/observer/MediaStoreObserver.kt` | `ContentObserver` на `MediaStore.Audio.Media.EXTERNAL_CONTENT_URI`; `mediaStoreChanges`/`externalMediaStoreChanges` SharedFlow; регистрируется на START | переиспользовать как триггер Ponify-синка после появления новых файлов |
| `data/worker/LocalScanIndexer.kt`, `LocalSongStore.kt`, `LocalSongReconciliation.kt`, `LocalSongDao.kt`, `RawSongData.kt`, `ScannedSong.kt` | индексация `songs/albums/artists`, скрытые/удалённые/переименованные песни, MusicBrainz id | источник для маппинга; новые поля (ISRC/sha256/size) не в `songs`, а в `SpotikDatabase` |
| `data/database/PixelPlayerDatabase.kt`, `SongEntity.kt` | Room v1, 26 сущностей; `songs` (`file_path`, `content_uri_string`, `media_store_date_modified`, `duration`, `track_number`, `disc_number`, `year`, `mime_type`, `bitrate`, `sample_rate`, `is_favorite`, `mb_*`, `cue_*`); `favorites` (`FavoritesEntity`: `songId`, `isFavorite`, `timestamp`, `customPosition`) | не менять схему (или только на месте до 1.0.0, с очисткой данных); маппинг в `SpotikDatabase.spotik_song_map` |
| `utils/MediaStorePermissionHelper.kt` | `createWriteRequestIntentSender`, `createDeleteRequestIntentSender`, `holdWriteAccess`, поиск URI по пути | переиспользовать для удаления чужих файлов/consent; свои файлы из MediaStore insert удаляем напрямую |
| `utils/AudioMetaUtils.kt`, `data/media/SongTagWriters.kt`, `data/repository/LyricsRepositoryImpl.kt` | TagLib (`com.kyant.taglib.TagLib.getMetadata(...).propertyMap`), jaudiotagger, Ogg/FLAC-парсеры | переиспользовать чтение propertyMap для ISRC (`ISRC`, ID3 `TSRC`) |
| `utils/MediaItemBuilder.kt` | построение `MediaItem`, artwork URI | для воспроизведения из Ponify-экранов находить локальный `Song` по `spotik_song_map` и отдавать существующему `PlayerViewModel` |

### 2.3. Облачные аккаунты, загрузки, уведомления (образцы паттернов)

| Файл | Роль | Что взять |
|---|---|---|
| `data/worker/CloudSyncCoordinator.kt` | синк Navidrome/Jellyfin из `SyncWorker` | образец координатора |
| `data/worker/NavidromeSyncWorker.kt` | `@HiltWorker`, unique work на аккаунт, `NetworkType.CONNECTED`, `OutOfQuotaPolicy.RUN_AS_NON_EXPEDITED_WORK_REQUEST`, `Result.retry()` до 3 попыток, `getForegroundInfo()`/`setForeground` при долгом проходе, прогресс в `setProgress`, `WorkManager.enqueueUniqueWork(KEEP/REPLACE)` | **шаблон для `SpotikSyncWorker`** (foreground/retry/backoff/unique work/статус) |
| `data/worker/JellyfinSyncWorker.kt`, `JellyfinSyncState.kt` | аналог для Jellyfin | — |
| `data/worker/CloudTrackDownloadWorker.kt` | OkHttp-стриминг с Range/`PartialDownload`, `DownloadStorage` (резерв 300 МБ), `DownloadLocations` (приватная `filesDir/cloud_downloads` или `getExternalFilesDirs`), `CloudDownloadExports` (экспорт в SAF-папку), foreground-прогресс, retry/error-коды | **шаблон для `SpotikDownloadWorker`** (прогресс/Range/резерв места/уведомления) |
| `data/offline/*` (`CloudOfflineRepository`, `PartialDownload`, `DownloadStorage`, `DownloadLocations`, `CloudDownloadExports`, `CloudDownloadNotifications`, `OfflineDownloadError`) | очередь загрузок, частичные файлы, уведомления | переиспользовать `PartialDownload`/`DownloadStorage` или повторить паттерн для Ponify |
| `data/preferences/CredentialPreferences.kt` | `EncryptedSharedPreferences` + `MasterKey` AES256_GCM, fallback в plain при сбое Keystore | **обязательно переиспользовать** для токена Ponify (`openCredentialPreferences(context, "spotik_credentials")`) |
| `data/navidrome/NavidromeAccount*.kt`, `NavidromeAccounts.kt`, `NavidromeAccountStore.kt`, `NavidromeRepository.kt`, `model/NavidromeCredentials.kt` | мультиаккаунты, проверка `requiresLocalNetworkAccess`, probe сервера | образец `SpotikAccountStore` (один сервер/токен) |
| `data/update/AppReleaseSource.kt`, `AppUpdateManager.kt`, `UpdateCheckWorker.kt`, `UpdateDownloadService.kt`, `UpdateNotifications.kt` | встроенное обновление с GitHub `PixelPlayerHQ/PixelPlayer`, проверка `PUBLISHED_PACKAGE = "com.pixel.player"` | **отключить/перенаправить в форке** (иначе апдейтер может предложить/поставить апстрим-APK); в UI скрыть/заменить раздел «Обновления» |

### 2.4. M3U (переиспользуем для `liked_newest.m3u8`, `liked_oldest.m3u8`, `top_2026.m3u8`)

| Файл | Роль |
|---|---|
| `data/playlist/M3uManager.kt` | парсинг/генерация M3U: `#EXTM3U`, `#PIXELPLAYER-PLAYLIST-ID`, `#PIXELPLAYER-SONG-ID`, `#EXTINF`; `generateContent` пишет `song.path` (абсолютный путь) или `contentUriString` fallback |
| `data/playlist/M3uFolder.kt` | интерфейс `M3uFolder` + `DocumentTreeM3uFolder` (SAF): `list/read/write/setAside`; атомарная замена temp → backup → rename через `DocumentsContract.createDocument/renameDocument/deleteDocument` |
| `data/playlist/M3uSyncRepository.kt`, `M3uSyncPlanner.kt`, `M3uSyncPass.kt`, `M3uSyncConflict.kt`, `M3uSyncPreferences.kt` | двусторонний синк локальных плейлистов ↔ M3U-файлов в выбранной SAF-папке (чекпоинты, конфликты, hash, backup) |
| `data/playlist/M3uSyncWorker.kt` | `M3uSyncWorker` + `M3uSyncCoordinator` (periodic 6 ч, immediate unique work, debounce 1.5 с, onAppForeground, storage not low) |
| `presentation/viewmodel/M3uSyncViewModel.kt`, `presentation/screens/M3uConflictsSetting.kt` | UI выбора папки/статуса |
| `data/preferences/FolderGrants.kt`, `M3uSyncPreferences.kt` | persistable URI grants (READ|WRITE), освобождение неиспользуемых |

**Решение для Ponify:** не смешивать с двусторонним `M3uSync` (он про пользовательские плейлисты и конфликты). Сделать отдельный `SpotikM3uWriter`, который берёт `M3uFolder` (`DocumentTreeM3uFolder`) и пишет сгенерированные файлы атомарно в выбранную пользователем папку `Music/Ponify` (SAF-tree, тот же grant через `FolderGrants`); содержимое — `#EXTM3U` + `#EXTINF` + абсолютные пути `<volumeRoot>/Music/Ponify/<rel>` (без `content://`), без `#PIXELPLAYER-*` маркеров (или со своими `#SPOTIK-*`). Триггер — после pull/скан-диффа; перезапись только при изменении содержимого.

### 2.5. Настройки, аккаунты, навигация, тема

| Файл | Роль | Что делаем |
|---|---|---|
| `presentation/screens/AccountsScreen.kt` | экран аккаунтов (`CollapsibleTopBarScreen` + `LazyColumn`, карточки Navidrome/Jellyfin/ListenBrainz, `LocalNetworkAccessCard`, диалоги disconnect/connect; `AccountsViewModel`) | либо добавить карточку Ponify сюда (переход на `SpotikSyncScreen`), либо отдельный экран/строка в настройках (проще и изолированнее) |
| `presentation/viewmodel/AccountsViewModel.kt` | состояние аккаунтов | не раздувать; Ponify — свой `SpotikViewModel` |
| `presentation/model/SettingsCategory.kt` | enum категорий настроек (`LIBRARY`, `APPEARANCE`, `PLAYBACK`, `EQUALIZER`, `BEHAVIOR`, `BACKUP_RESTORE`, `DEVELOPER`, `DEVICE_CAPABILITIES`, `ABOUT`) | не добавлять новую категорию (потребует правок `SettingsCategoryScreen` с 1500+ строками); добавить `Destination.SPOTIK` в `SettingsMainList` |
| `presentation/screens/SettingsMainList.kt` | `MainSettingsEntry`, `Destination` (`LYRICS`, `DOWNLOADS`, `ACCOUNTS`, `UPDATES`), `mainSettingsEntries`, иконки/тона | добавить `Destination.SPOTIK` (иконка, `route = Screen.SpotikSync.route`) рядом с `DOWNLOADS`/`ACCOUNTS` |
| `presentation/settings/search/SettingsRegistry.kt` | 164 `SettingSpec` для поиска по настройкам (`SettingType.{SWITCH,NAVIGABLE_CARD,ACTION}`, `subscreenRoute`, `getValue/onToggle/onAction`) | добавить `SettingSpec` для Ponify (например `spotik_sync`, `spotik_server`, `spotik_token`, `spotik_download_missing`, `spotik_folder`) в категорию `LIBRARY` или `BEHAVIOR` |
| `presentation/screens/SettingsCategoryScreen.kt` | гигантский `when (category)` со всеми секциями | **не трогать** (или только если решим встроить карточку в LIBRARY) |
| `presentation/navigation/Screen.kt` | sealed class маршрутов (`Screen.Accounts`, `Screen.CloudDownloads`, `Screen.Updates` и т.д.) | добавить `object SpotikSync : Screen("spotik_sync")`, `SpotikLiked : Screen("spotik_liked")`, `SpotikAlbums : Screen("spotik_albums")`, опционально `SpotikAlbumDetail : Screen("spotik_album/{albumKey}")` (URL-encode) |
| `presentation/navigation/AppNavigation.kt` | `NavHost` со всеми `composable(...)`; навигация через `navigateSafely` | добавить композаблы новых экранов (передавать `playerViewModel`, `navController`) |
| `presentation/viewmodel/SettingsViewModel.kt` | ~60 зависимостей, `SettingsUiState` | Ponify-настройки — в отдельном `SpotikViewModel`/`SpotikPreferences`, не добавлять зависимостей сюда |
| `data/preferences/UserPreferencesRepository.kt`, `ThemePreferencesRepository.kt` | DataStore-ключи (сотни) | новые ключи Ponify — в отдельный `SpotikPreferences` (DataStore-файл `spotik_prefs` или тот же `dataStore` с префиксом `spotik_`); токен — только в `CredentialPreferences` |
| `ui/theme/Theme.kt` | `PixelPlayerTheme`: dynamic color API 31+ (`dynamicLightColorScheme`/`dynamicDarkColorScheme`), пресеты, AMOLED, `MotionScheme.expressive()`, `Typographies/Shapes` | использовать без изменений; при желании — свой seed/палитра `r4r1ty` в `Color.kt`/`ThemePreset` |
| `ui/theme/ColorRoles.kt`, `Color.kt`, `Type.kt`, `Shape.kt`, `ShapeCache.kt`, `ThemePresetColors.kt` | `SchemeExpressive` для обложек; fallback-палитра `#6C4FF5`; шрифты `gflex_variable.ttf` (Google Sans Flex, **без кириллицы**) и `genre_variable.ttf` (Roboto Flex, с кириллицей); M3E-формы cookie/clover/soft-burst | для ru: рассмотреть `RoundedSans` → Roboto Flex для кириллицы или оставить системный fallback; новые экраны — на `MaterialTheme`/`MotionScheme.expressive()` |
| `presentation/components/expressive/*` | `ExpressiveEmptyState`, `CollectionPlayActions`, `NowPlayingBars`, `LocateCurrentSongButton` | использовать в новых экранах |
| `presentation/screens/LibraryScreen.kt`, `LibraryMediaTabs.kt`, `LibrarySongsAndFavoritesTabs.kt`, `data/model/LibraryTabId.kt` | вкладки библиотеки: `SONGS, ALBUMS, ARTISTS, PLAYLISTS, FOLDERS, LIKED, GENRES`; `LIKED` — избранное PixelPlayer (`favorites`/`songs.is_favorite`), `ALBUMS` — локальные альбомы | «Любимые песни»/«Альбомы» Ponify — отдельные экраны (или новые вкладки позже); не ломать порядок вкладок в `UserPreferencesRepository` |
| `data/automation/AutomationCommand.kt`, `AutomationReceiver.kt`, `AutomationCommandRunner.kt`, `docs/automation.md` | broadcast-команды `com.pixel.player.automation.*` (opt-in), `PLAY/PAUSE/.../PLAY_PLAYLIST/PLAY_ALBUM/...` | обновить package-строки действий при ребрендинге (и `docs/automation.md`); можно добавить `PONIFY_SYNC`/`PONIFY_DOWNLOAD` action (тот же opt-in gate) |
| `MainActivity.kt`, `MainActivityIntentContract.kt`, `ExternalPlayerActivity.kt`, `app/src/main/shortcuts.xml`, `data/service/MusicService.kt` | `MainActivity` принимает `MUSIC_PLAYER`, `OPEN_PLAYER`, `MEDIA_PLAY_FROM_SEARCH`, `ACTION_SHUFFLE_ALL`, `OPEN_PLAYLIST`, `OPEN_UPDATES`, `OPEN_DOWNLOADS`, `ACTION_PLAY_SONG`; **`ACTION_VIEW` (audio/*, content) и `ACTION_SEND` (audio/*) обрабатывает `ExternalPlayerActivity`** (intent-filter в manifest, `playExternalUri`), а не `MainActivity`; `MediaLibraryService` (MediaSession — аналог MPRIS на Android); shortcuts генерируются из шаблона с `${applicationId}`. **Launch-component при namespace `com.pixel.player` и applicationId `fun.r4r1ty.ponify`: `fun.r4r1ty.ponify/com.pixel.player.MainActivity`** (не `$PKG/.MainActivity`) | новых deeplinks сейчас нет; при добавлении `fun.r4r1ty.ponify://...` — intent-filter + ветка в `handleIntent`; обновить action-строки `com.pixel.player.*` → `fun.r4r1ty.ponify.*`; `ExternalPlayerActivity`/`MainActivity` в manifest — относительные имена (`.MainActivity`) корректны, но ADB-запуск требует полный класс `com.pixel.player.MainActivity` |

---

## 3. Целевая архитектура модуля Ponify в PixelPlayer

### 3.1. Новые файлы (минимально инвазивно)

```
app/src/main/java/fun/r4r1ty/player/data/spotik/   # или com/pixel/player/data/spotik/ при сохранении namespace (рекомендуется на spike)
  api/SpotikApiService.kt        # HTTP-клиент: /healthz, /v1/time, POST/GET /v1/ops, /v1/snapshot?include_deleted=1
  api/SpotikModels.kt            # Track, Alias, SetPayload (add/update/delete/restore), Op, OpsPage, Snapshot, ApiError
  SpotikHlc.kt                   # HLC-часы (формат 24 символа, max(now, last+1ms), учёт server offset)
  SpotikReducer.kt               # детерминированный редьюсер: LWW по (ts, device_id, op_id), aliases, alt_sources, contexts, updated_at/by
  SpotikDatabase.kt              # Room DB (spotik_database.db) + DAO (единый файл или DAO-файлы рядом)
  SpotikEntities.kt              # сущности таблиц §3.2
  SpotikAccountStore.kt          # server URL, device_id, token (EncryptedSharedPreferences), настройки
  SpotikPreferences.kt           # DataStore: autoSync, downloadMissing, libraryTreeUri, lastStatusSnapshot
  SpotikLocalScanner.kt          # скан локальной библиотеки → local_tracks (path/sha256/size/mtime/isrc), diff → outbox ops; CUE/пустые пути пропускает
  SpotikTrackMatcher.kt          # маппинг local_tracks ↔ canonical Track (ISRC → path → sha256 → title/artist/duration)
  SpotikPaths.kt                 # sanitizePathSegment (NFC, '/'→'_', trim, ≤255 UTF-8 байт, fallback Unknown), относительные пути Music/Ponify
  SpotikLibraryMutex.kt          # single-writer Mutex для local_tracks/outbox/wanted/M3U (sync, downloader, M3U)
  SpotikAlbumCompletion.kt       # разбор поля v2 album_completion / контекста album_complete, группировка альбомов, план «Докачать альбом»
  SpotikRepository.kt            # цикл синка, статус StateFlow, очередь wanted, hooks
  SpotikSyncWorker.kt            # @HiltWorker CoroutineWorker (unique work, foreground, retry/backoff)
  SpotikSyncCoordinator.kt       # планирование periodic/foreground/MediaStore-триггеров
  SpotikM3uWriter.kt             # liked_newest.m3u8 / liked_oldest.m3u8 / top_2026.m3u8 (SAF, атомарно)
  download/
    SpotikDownloadWorker.kt      # @HiltWorker foreground dataSync, очередь wanted, прогресс/retry
    SpotikDownloadExecutor.kt    # interface + SpotikSourceResolver, RecipeDto/PinnedRecipe, DownloadResult/DownloadOutcome
    HttpDownloadExecutor.kt      # OkHttp + Range + sha256 + атомарный staging
    YoutubeDownloadExecutor.kt   # реализация T10 (NewPipeExtractor/аналог), без Termux
    TorrentDownloadExecutor.kt   # реализация T10 (jlibtorrent/libtorrent4j/аналог), выбор файлов
    SpotikMediaStoreWriter.kt    # запись в Music/Ponify через MediaStore (RELATIVE_PATH, IS_PENDING)
  ui/SpotikSyncViewModel.kt      # (или presentation/spotik/...)
app/src/main/java/fun/r4r1ty/player/presentation/spotik/
  SpotikLikedSongsScreen.kt      # «Любимые песни»
  SpotikAlbumsScreen.kt          # «Альбомы» (+ album_completion)
  SpotikSyncScreen.kt            # статус, сервер/токен, очередь, недостающие, кнопки
  SpotikOnboardingSheet.kt       # ввод URL/токена, проверка /healthz + авторизованного запроса
app/src/main/res/values/strings_spotik.xml
app/src/main/res/values-ru/strings_spotik.xml
app/src/test/java/fun/r4r1ty/player/data/spotik/…   # HLC, редьюсер (векторы), canonical JSON, matcher, API-ошибки
app/src/test/resources/spotik/protocol-test-vectors.json
```

> Пакет: при выбранной стратегии P0 namespace Kotlin остаётся `com.pixel.player`, поэтому фактические пути — `com/pixel/player/data/spotik/...` и `com/pixel/player/presentation/spotik/...`. Если позже делается полный перенос namespace (P9, §4) — пути станут `fun/r4r1ty/player/...` (в Kotlin `fun` — ключевое слово, потребует обратных кавычек в `package`/импортах или, что практичнее, оставить код в `com.pixel.player`).

### 3.2. `SpotikDatabase` (Room, отдельная от `PixelPlayerDatabase`)

| Таблица | Назначение | Ключевые поля |
|---|---|---|
| `spotik_tracks` | материализованный канонический `Track` (как в `/v1/snapshot`), включая tombstone из `snapshot?include_deleted=1` | `id PK`, `isrc`, `title`, `artists_json`, `album`, `album_artist`, `label`, `release_date`, `duration_ms`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source_json`, `alt_sources_json`, `ids_json`, `contexts_json`, `top_rank`, `added_at`, `aliases_json` (или отдельная таблица), `album_completion_json` (nullable, v2; миграция Room 1→2), `deleted`, `deleted_at`, `updated_at`, `updated_by` |
| `spotik_field_clocks` | тройки-победители LWW по каждому полю | `track_id`, `field`, `ts`, `device_id`, `op_id`, `PRIMARY KEY(track_id, field)`; для алиасов — `alias_clocks` (JSON per `spotify_uri`) или поля `spotik_aliases` с той же тройкой |
| `spotik_aliases` / `spotik_sources` *(опционально)* | нормализованные алиасы/источники, если не хранить JSON в `spotik_tracks` | `track_id`, `spotify_uri`, поля alias |
| `spotik_local_tracks` | локальные файлы, сопоставленные манифесту | `track_id PK`, `file_path`, `content_uri`, `volume_name`, `relative_path`, `size_bytes`, `mtime_ms`, `sha256`, `format`, `duration_ms`, `isrc`, `media_store_id`, `scan_generation`, `last_seen_at`, `state` (`present`/`missing`/`trashed`) |
| `spotik_song_map` | связь с библиотекой PixelPlayer (для UI/плеера) | `track_id PK`, `song_id` (PixelPlayer `Song.id`), `media_store_id`, `matched_by` (`isrc`/`path`/`sha256`/`meta`), `confidence` |
| `spotik_outbox` | исходящие операции (офлайн-очередь) | `op_id PK`, `track_id`, `ts`, `set_json`, `created_at`, `attempts`, `last_error`, `state` (`pending`/`sending`/`acked`/`failed`) |
| `spotik_sync_state` | курсор/статус | `key PK` (`cursor_seq`, `last_sync_ms`, `last_time_offset_ms`, `last_error`, `server_max_seq`, `device_id`? device_id — в account store) |
| `spotik_wanted` | очередь докачки недостающих | `track_id PK`, `state` (`pending`/`searching`/`downloading`/`verifying`/`importing`/`done`/`needs_manual`/`failed`), `recipe_json`, `attempts`, `next_retry_at`, `error`, `updated_at` |
| `spotik_album_completion` | производный индекс полных альбомов / `album_completion` (перестраивается из `spotik_tracks`; может заполняться локально на сервере v1) | `album_key PK` (нормализованные `album_artist` + `album`), `expected_track_ids_json`, `expected_total`, `complete`, `source` (`v2_field`/`context`/`local`), `updated_at` |

Транзакции: применение pull-а ops и обновление `cursor_seq` — в одной транзакции Room; ack outbox (`POST /v1/ops` accepted/duplicates) — удаление/пометка `acked` в одной транзакции; скан-дифф → outbox — в одной транзакции. Все записи в `spotik_tracks`/`local_tracks`/`outbox`/`wanted`/M3U — под общим `SpotikLibraryMutex` (single-writer между `SpotikSyncWorker`, `SpotikDownloadWorker` и `SpotikM3uWriter`). Схема `SpotikDatabase` версионируется собственными Room-миграциями (например 1→2 добавляет `album_completion_json`; тест миграции в `androidTest`); `PixelPlayerDatabase` не трогаем.

### 3.3. Сетевой слой (`SpotikApiService`)

- **Транспорт:** HTTPS + `Authorization: Bearer <token>`; base URL из `SpotikAccountStore` (normalize: strip trailing `/`, validate `https://`; `http://` разрешать только по явному флагу «разрешить HTTP для отладки» и только для `localhost`/`127.0.0.1`/эмулятор/локальный стенд). Публичный сервер — `https://player.r4r1ty.fun`; подробности безопасности (§3.9): для Ponify-хоста `network_security_config` запрещает cleartext и user-CA, OkHttp-клиент Ponify использует `ConnectionSpec.MODERN_TLS`/проверку схемы.
- **Клиент:** отдельный `OkHttpClient` из базового (`baseOkHttpClient.newBuilder()`), таймауты connect 10 с / read 30 с / write 30 с, `retryOnConnectionFailure(false)` (ретраями управляет `SpotikRepository`/WorkManager с учётом `Retry-After`), `HttpLoggingInterceptor` только в debug с `redactHeader("Authorization")` (никогда не логировать токен/тело с секретами). Для запросов к локальным/Tailscale-адресам (`100.64.0.0/10`, RFC1918) перед ручным действием проверять `LocalNetworkAccess` (существующий `data/stream/LocalNetworkAccess.kt` + `LocalNetworkAccessCard`); фон — без запроса разрешения. Не дёргать `/healthz` и `/v1/time` в цикле: неавторизованный bucket `60 req/min`, burst `20` — общий на IP для `/healthz`, `/v1/time` и запросов с неверным токеном.
- **Модели/сериализация:** использовать `kotlinx.serialization` (уже в зависимостях) для строгих моделей и канонизации (`contexts` sort+dedup, `aliases` merge, `alt_sources` dedup+sort по каноническому JSON); `set` — sealed `SpotikSet.Add/Update/Delete/Restore` с точными именами полей (`add`, `update`, `deleted`, `deleted_at`, `restore`), `explicitNulls = false` для отсутствующих nullable-полей. **`Json { ignoreUnknownKeys = true; explicitNulls = false }` для ответов сервера** — v1-клиент обязан принимать ответ v2 с неизвестным полем `album_completion` (и наоборот, v2-клиент не падает на v1-ответах без него); отдельный тест «v1-модель читает snapshot/ops v2 с `album_completion` и сохраняет все известные поля». Строгая валидация исходящих данных: `op_id` `^[A-Za-z0-9_.:-]{1,128}$`, `track_id` `^trk_[A-Za-z0-9_-]{1,64}$`, `ts` ровно 24 символа, `path` (NFC, относительный POSIX, без `..`, сегменты ≤255 байт), запрет секретных ключей в `source`/`alt_sources` (`cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl`); неизвестные поля в исходящих ops не отправлять (v1-сервер отвечает `400 invalid_op`) и `album_completion` слать только при `healthz protocol >= 2`.
- **Методы и обработка ответов:**
  - `GET /healthz` (без токена) — проверка доступности/версии/max_seq; в v2 также `"protocol": 2` (в v1 поля нет → считать `1`) и опц. `features`. Результат кэшировать (не чаще раза на цикл синка/ручную проверку), не опрашивать в цикле.
  - `GET /v1/time` (без токена) → `{"time","unix_ms"}`; вычислить `offset = serverUnixMs - System.currentTimeMillis()` (учитывать RTT/2), сохранить в `sync_state`, использовать в HLC. Один запрос на цикл синка (общий неавторизованный bucket 60/min burst 20).
  - `POST /v1/ops` — батч ≤500 оп и ≤1 MiB (1 048 576 байт); тело `{"ops":[...]}`; ответ `{"accepted":[...],"duplicates":[...],"max_seq":N}`; `device_id` не слать или слать совпадающий с токеном. Перед батчем оценивать размер JSON (≤1 MiB), при `413 payload_too_large` уменьшить батч/убрать лишние поля и повторить один раз; `400 invalid_op`/`invalid_json` — не ретраить вслепую: залогировать sanitized ошибку, пометить проблемную op `failed`/quarantine и исключить из следующих батчей (остальные ops не блокировать); `401 unauthorized`/`403 token_revoked`/`403 device_mismatch` — не ретраить, статус `needsAuth`/ошибка в UI; `429 rate_limited` — см. ниже; `5xx`/сеть — retry с backoff.
  - `GET /v1/ops?since=<cursor>&limit=500` — цикл до `has_more=false`, сохранять `next_seq` в одной транзакции с применением; **первый синк — `GET /v1/snapshot?include_deleted=1`** (получить `seq` и все треки, **включая tombstone**, сохранить курсор `seq`, затем `GET /v1/ops?since=seq`). Без `include_deleted=1` клиент с локальными файлами не увидит tombstone и при скане создаст локальный `add`, воскресив удалённый трек.
  - `GET /v1/tracks` — только отладка.
  - **`429 rate_limited` + `Retry-After`:** сервер отдаёт `{"error":{"code":"rate_limited",...}}` и заголовки `Retry-After` (целые секунды ≥1), `X-RateLimit-Limit`, `X-RateLimit-Remaining: 0`. Клиент читает `Retry-After` (fallback 5 с при отсутствии/мусоре), ждёт `max(Retry-After, 1s) + jitter` (например 0–500 мс), затем один повтор; в WorkManager — `Result.retry()` с `setBackoffCriteria`/`setInitialDelay`, в ручном синке — пауза с отменой; **без немедленного цикла и без бесконечных ретраев** (ограничение попыток/статус `rateLimited` в UI). `429` может прийти раньше `401`/`403` (на неавторизованном IP-бакете) — обрабатывать `429` первым. Неавторизованный bucket: `60 req/min`, burst `20`; авторизованный: `300 req/min`, burst `60` на `device_id` (`docs/protocol.md` §6.6).
  - Ошибки: `{"error":{"code","message"}}`; коды `unauthorized` (401), `token_revoked`/`device_mismatch` (403), `invalid_json`/`bad_request`/`empty_batch`/`too_many_ops`/`invalid_op`/`invalid_query` (400), `payload_too_large` (413), `rate_limited` (429), `method_not_allowed` (405), `not_found` (404), `internal_error` (500). Матрица: 429 → пауза по `Retry-After`; 401/403 → стоп, `needsAuth`; 400 → не ретраить (кроме исправления батча); 413 → уменьшить батч; 5xx/сеть/таймаут → backoff retry; 404/405 → ошибка конфигурации URL.
- **Версия протокола и `album_completion`:** клиент определяет возможности по `GET /healthz` (`protocol >= 2` или `features` содержит `album_completion`). Поле `album_completion` в `add`/`update` отправлять **только** серверу v2; сервер v1 отвергает неизвестное поле `400 invalid_op`. На v1 работать в режиме совместимости: треки полного альбома приходят обычными `add` с `contexts:["album_complete"]`, полнота — локальная/по контексту. Контракт и миграция — §3.8 и `docs/protocol.md` §10.
- **Время/HLC:** `SpotikHlc` хранит `last_ts` (UTC ms) и offset; `nextTs(nowMs) = format(max(nowMs + offset, lastTs + 1))`; `observe(remoteTs)` поднимает `lastTs = max(lastTs, parse(remoteTs))`; формат `YYYY-MM-DDTHH:MM:SS.mmmZ` (24 символа, UTC), лексикографическое сравнение. Учесть `MaxFutureSkew = 5m` на сервере: не генерировать `ts` в будущем >5 мин относительно сервера (после `/v1/time` это гарантировано); офлайн-outbox может прийти позже — это нормально.
- **Редьюсер (`SpotikReducer`):** чистые функции над состоянием + `Op`: для каждого поля — победитель по строгой тройке `(ts, device_id, op_id)`; `add` пишет переданные поля + `deleted=false, deleted_at=null`; `update` — только переданные поля, не трогает `deleted`; `delete` — `deleted=true`, `deleted_at = указанный или ts`; `restore` — `deleted=false, deleted_at=null`; `aliases` — слияние по `spotify_uri` (дубликаты в одной операции: поздние non-null скаляры и непустой `artists` побеждают, `contexts` union+sort, пустой `artists: []` не затирает; между операциями — по тройке, `null` не затирает; результат сортируется по `spotify_uri`); `alt_sources` — множество по каноническому JSON, dedup+sort; `contexts` — sort+dedup; `updated_at`/`updated_by` — по максимальной тройке среди всех полей трека. Тест-векторы: `docs/protocol-test-vectors.json` (8 кейсов: `add_creates_track`, `field_lww_by_ts`, `tie_break_device_then_op_id`, `delete_tombstone`, `restore_after_delete`, `merge_aliases_and_alt_sources`, `add_after_delete_resurrects`, `merge_duplicate_alias_in_one_op`) копируются в `app/src/test/resources/spotik/` и прогоняются JUnit-тестом: `applyOps(empty, case.ops) == case.expected_snapshot` (сравнение по значению JSON, порядок ключей не важен; порядок `tracks` по `id`, `aliases` по `spotify_uri`, `alt_sources` по каноническому JSON).
- **Идемпотентность:** `op_id` генерируется один раз при создании локальной операции (например `op-android-<device_id>-<uuid/ulid>`), хранится в outbox; повторная отправка после сбоя безопасна (сервер вернёт `duplicates`).
- **Канонический JSON:** `contexts` (sort+dedup), `aliases` (merge по `spotify_uri`, sort), `alt_sources` (dedup+sort по каноническому JSON с фиксированным порядком ключей), `album_completion` (v2, фиксированный порядок ключей, `expected_track_ids` sort+dedup). Канонизация должна байт-в-байт совпадать с Go-сервером (паритетный тест Go↔Kotlin на общем корпусе, §6.1).

### 3.4. Скан, ISRC, sha256, маппинг

1. Триггеры: конец успешного `SyncWorker` (хук в `SyncWorker.doWork`/`SyncManager`), `MediaStoreObserver` (debounce), foreground-возврат, ручная кнопка «Синк».
2. `SpotikLocalScanner` читает `PixelPlayerDatabase` (`songs` где `source_type = LOCAL`, `file_path`, `content_uri_string`, `duration`, `mime_type`, `date_added`, `media_store_date_modified`, `cue_start_ms`, `cue_end_ms`) + файл (`File(filePath)`/`ContentResolver`): `size`, `mtime`; для новых/изменённых (`size`/`mtime` изменились или нет записи) — sha256 потоково (буфер 64–256 КБ, на `Dispatchers.IO`, прогресс в `setProgress`/уведомление; для 1745 FLAC — фоновая задача, не блокировать UI) и ISRC.
   - **Пустой `file_path`** — пропускать (не создавать `local_tracks`/ops; лог debug).
   - **CUE-треки** (несколько `Song` на один `file_path`, `cueStartMs`/`cueEndMs != null`, id из CUE-диапазона): либо полностью исключить из Ponify-скана на MVP (рекомендуется: один файл-образ на альбом не является отдельным треком с ISRC), либо матчить по `(file_path, cueStartMs, cueEndMs)` и **не считать sha256 файла** для каждого CUE-сегмента (иначе разные `track_id` получат одинаковый sha256/размер и сломают дедуп/идентичность); при исключении — зафиксировать тестом, что `Song` с `cueStartMs/cueEndMs != null` не попадает в `spotik_local_tracks`.
3. ISRC: читать теги через TagLib `TagLib.getMetadata(fd, readPictures = false)?.propertyMap` (ключи `ISRC` для FLAC/Opus Vorbis comments; для MP3 — ID3 `TSRC`/`TXXX:ISRC`, нормализовать в верхний регистр, 12 символов); при отсутствии — fallback по каталогу: матчинг по `path`/`title+artist`/`duration`; если ISRC найден — `track_id = trk_<ISRC>`, иначе стабильный `trk_<ulid>` (сохранить в `local_tracks`, чтобы не менять при следующих сканах). Не полагаться только на метаданные MediaStore (ISRC там нет).
4. Дифф `local_tracks` ↔ предыдущее состояние: новый файл → outbox `add` (обязателен непустой `title`; поля `isrc, title, artists, album, album_artist, release_date, duration_ms, track_no, disc_no, path, format, size_bytes, sha256, source/alt_sources` — по возможности; `source` минимум `{"type":"local"}` или рецепт из манифеста); переименование/изменение sha256/path → `update {"path": ..., "sha256": ..., "size_bytes": ..., "format": ..., "duration_ms": ...}`; исчезновение файла: после grace-периода (например 24 ч/несколько сканов, чтобы не ловить unmount SD) → `delete` (tombstone); возврат файла → `restore`. **Проверка tombstone:** если для найденного `track_id` в `spotik_tracks` уже есть `deleted=true` (получен из `snapshot?include_deleted=1` или ops), **запрещён автоматический `add`/`restore`** — файл остаётся в `trash/`/не индексируется, UI показывает «удалён на другом устройстве»; `restore` создаёт только явное действие пользователя. Исключить `filesDir/spotik/trash/` из сканируемого корня (он и так вне MediaStore, но проверить, что сканер его не читает). Все изменения — под `SpotikLibraryMutex` и в одной транзакции с outbox.
5. **Санитайзинг путей/имён (`SpotikPaths.sanitizePathSegment`):** Unicode NFC; заменять `/` и `\` на `_`; убирать управляющие символы/NUL; `trim()`; не допускать `.`/`..`/пустых сегментов; ограничивать сегмент 255 **байтами UTF-8** (обрезать по границе символа, не по байту); пустой/невалидный результат → `Unknown`; полный относительный путь ≤1024 байт, POSIX-разделители; `sha256`/имя файла — `NN - <title>.<ext>` или канонический `path` из манифеста. Тесты: кириллица («Но уже»), эмодзи/многобайтовые, очень длинные имена, `..`, `a/b`, `\`, NUL, пустая строка, пробелы/точки. Относительный путь от корня `Music/Ponify`; при записи проверять, что итоговый `RELATIVE_PATH` начинается с `Music/Ponify/` и не содержит `..`.
6. Маппинг `Track` ↔ локальный `Song`: приоритет ISRC → путь (относительный от `Music/Ponify`, NFC) → sha256 → нормализованные title/artist/duration ±2–3 с; результат в `spotik_song_map`. Изменение пути/переименование — обновлять `local_tracks.path` и `spotik_song_map`, не теряя `song_id` (PixelPlayer `LocalSongStore.applyChanges`/`SongIdMoves` уже умеет переносить избранное/статистику по новым id — при необходимости подписаться).
7. Tombstone: канонический трек с `deleted=true` → локальный файл в `filesDir/spotik/trash/<track_id>/<санитизированное имя>` (на 30 дней, затем чистка), в MediaStore удалить свой файл (приложение-владелец) или запросить consent для чужого; на UI — скрыт из «Любимых»/«Альбомов». `restore` → вернуть из `trash/` в `Music/Ponify` (MediaStore insert) + op `update`/`add`.
8. M3U: после pull/скана — перегенерировать `liked_newest.m3u8` (сортировка по `added_at`/лайку убыв.), `liked_oldest.m3u8` (возр.), `top_2026.m3u8` (по `top_rank` 1–99) в выбранной SAF-папке `Music/Ponify` через `DocumentTreeM3uFolder` (атомарно temp→rename, под `SpotikLibraryMutex`); строки — абсолютные пути `<volumeRoot>/Music/Ponify/<rel>`, без `content://`; `<volumeRoot>` брать из `StorageManager`/MediaStore volume (`/storage/emulated/0/...`, secondary `/storage/XXXX-XXXX/...`), не хардкодить primary.

### 3.5. `SpotikSyncWorker` / `SpotikSyncCoordinator`

- `@HiltWorker class SpotikSyncWorker @AssistedInject constructor(ctx, params, repository)`; `CoroutineWorker`.
- Unique work: `spotik_sync` (`ExistingWorkPolicy.KEEP` для фоновых, `REPLACE` для ручного запроса как в `NavidromeSyncWorker.requestAllSync`), `NetworkType.CONNECTED`, `setBackoffCriteria(LINEAR/EXPONENTIAL, 30s)`, `runAttemptCount < 5` для transient; `OutOfQuotaPolicy.RUN_AS_NON_EXPEDITED_WORK_REQUEST` для expedited.
- Foreground: `getForegroundInfo()` + `setForeground()` (тип `dataSync`, канал уведомлений; образец `NavidromeSyncNotification`/`CloudDownloadNotifications`), прогресс через `setProgress`; ловить `IllegalStateException` при отказе foreground (как в `NavidromeSyncWorker`).
- `SpotikSyncCoordinator`: `start()` из `PixelPlayerApplication.startDeferredCoordinators()`; periodic 6–12 ч (`ExistingPeriodicWorkPolicy.KEEP/UPDATE`); один разовый воркер на debounce-триггеры (`MediaStoreObserver`, конец скана, onStart); ручной `requestSync()`.
- Цикл `SpotikRepository.sync()` (под общим `SpotikLibraryMutex` + `Mutex` синка): проверить аккаунт/сеть → `GET /healthz` (кэш; определить `protocol`/`features` и `max_seq`, не чаще раза на цикл) → `GET /v1/time` (offset/HLC, один запрос) → `SpotikLocalScanner` (CUE/пустые пути пропущены, известные tombstone не воскрешаются) → push outbox батчами ≤500/≤1 MiB (`POST /v1/ops`; `413` → уменьшить батч; `400` → quarantine проблемной op) → pull: если `cursor_seq` пуст → **`GET /v1/snapshot?include_deleted=1`** (сохранить треки + tombstone, `seq`), затем `GET /v1/ops?since=cursor` до `has_more=false` (батчами, применяя редьюсер и курсор в одной транзакции; при v2 — поле `album_completion`) → перестроить `spotik_album_completion` → обновить `wanted` (активные треки без локального файла/`missing` → pending; при исчерпании рецептов/неподходящем источнике → `needs_manual`) → `SpotikM3uWriter` → статус в `sync_state` и `StateFlow<SpotikSyncStatus>` (`lastSyncAt`, `cursor`, `pendingOps`, `missingCount`, `downloading`, `phase`, `lastError`, `needsAuth`, `rateLimitedUntil`).
- Ретраи/ошибки: сеть/5xx — `Result.retry()` с backoff; **`429 rate_limited` — ждать `Retry-After` (+ jitter), затем `Result.retry()`/`setInitialDelay`, без немедленного повтора; `429` проверять раньше 401/403**; `401/403` — не ретраить, статус «нужен токен/токен отозван»; `400 invalid_json/invalid_op` — не ретраить батч целиком: разобрать ошибку, пометить op `failed`/quarantine (лог sanitized), остальные ops отправить; `413` — уменьшить батч; `404/405` — ошибка URL. Максимум попыток/ограничение времени, чтобы не зацикливаться.
- После pull: если есть `wanted` и включена докачка — `SpotikDownloadWorker.enqueue(...)`; после успешной закачки — `SpotikLocalScanner`/`SyncManager.incrementalSync` + outbox `add/update` (под `SpotikLibraryMutex`).

### 3.6. Встроенная докачка в APK (без Termux)

**Поток:** `wanted` (Room) → `SpotikDownloadWorker` (WorkManager, foreground `dataSync`, unique work на очередь/трек, network CONNECTED/UNMETERED-опция, storage not low, прогресс, отмена) → `SpotikSourceResolver` выбирает рецепт (`source`/`alt_sources`: `torrent`, `youtube`, `http`, `soulseek`→`manual`) → `SpotikDownloadExecutor` качает в `filesDir/spotik/staging/<track_id>/` → проверка (длительность ±3 с, `ffprobe`-аналог средствами Media3/`MediaMetadataRetriever`/TagLib, sha256 если задан, формат/mime) → `SpotikMediaStoreWriter` пишет в `Music/Ponify/...` → обновить `local_tracks`, `song_map`, outbox `add/update` (`source` = использованный рецепт, `path`, `sha256`, `size_bytes`), `wanted.state=done`, уведомить `SyncManager` и `MediaStoreObserver`.

**Единый контракт докачки (синхронизирован с `docs/downloader-in-apk.md` §8.2, редакция T10; `RecipeDto`/`PinnedRecipe` — из T10, отдельного `DownloadRecipe` нет):**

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
    data class NeedsManual(val reason: String) : DownloadOutcome // перебор продолжается, без ретраев
    data class Retry(val reason: String, val backoffMs: Long) : DownloadOutcome // обычная ошибка, attempts++
    data class Failed(val reason: String) : DownloadOutcome // исчерпаны MaxAttempts по всем рецептам
}
interface SpotikSourceResolver { fun recipesFor(track: SpotikTrack): List<RecipeDto> } // source + alt_sources, приоритет lossless
interface SpotikDownloadExecutor {
    val type: String // "http" | "youtube" | "torrent" | "soulseek"
    suspend fun download(
        jobId: String,
        recipe: RecipeDto,
        pinned: PinnedRecipe?, // runtime-only pinnedSha256/headers; не сериализуется в source/outbox
        targetDir: File,
        onProgress: (downloaded: Long, total: Long?) -> Unit,
    ): DownloadOutcome
    fun cancel(jobId: String) // отменяет только своё задание; чужой/неизвестный jobId — no-op
}
```

Правила обработки `DownloadOutcome` (из `docs/downloader-in-apk.md` §8.2/§8.3): `Done(result)` → проверить длительность/формат/sha256; `lossy=true` и `quality` — только локальные (`wanted`/`local_tracks`), **поля `lossy` и верхнеуровневый `quality` в манифест/ops не писать** (сервер отвергнет неизвестное поле `400 invalid_op`; в ops допустимы `format`, `size_bytes`, `sha256`, `path`, `source`, `alt_sources`); для lossless-ожидания lossy-fallback запрещён (`NeedsManual`); `NeedsManual` → перебор следующего рецепта, при исчерпании — `wanted.needs_manual`; `Retry(backoffMs)` → `Result.retry()`/пауза; `Failed` → ошибка трека. Отмена воркера → `cancel(myJobId)` в `NonCancellable`; параллелизм — несколько jobId на executor (или документированный вариант «1 активная»).

- **HTTP:** `HttpDownloadExecutor` на OkHttp (переиспользовать `PartialDownload`/Range-докачку из `data/offline/PartialDownload.kt`: `.part` + метаданные, `Range`/`If-Range`, проверка `Content-Range`/`ETag`/`Last-Modified`, `416` → перезапуск с нуля, потоковая запись, проверка `Content-Type`/`Content-Length`, лимит редиректов, блокировка приватных IP/небезопасных редиректов как `CloudStreamSecurity`). После загрузки — **sha256**: если ожидаемый sha256 из рецепта/манифеста не совпал — удалить staging, один раз перекачать с нуля, при повторном несовпадении `wanted.state=failed`/`needs_manual` (`sha_mismatch`), не импортировать битый файл; при отсутствии ожидаемого sha256 — посчитать и записать.
- **YouTube (T10):** без Termux и без Python; выбор библиотек — по `docs/downloader-in-apk.md` (T10): рекомендуется **NewPipeExtractor v0.27.2** (или InnerTubeX как запасной; `youtubedl-android` отклонён), аудио-only Opus/AAC, при необходимости remux (Media3 muxer/или AAC `.m4a`; WebM контейнер PixelPlayer не проигрывает — проверять формат). Учитывать хрупкость к изменениям YouTube и ToS; при отказе — `needs_manual`.
- **Торренты (T10):** по `docs/downloader-in-apk.md` рекомендуется **libtorrent4j 2.1.0-39** (нативный `.so`, arm64/armeabi-v7a; проверить лицензию/16 KB/размер APK в спайке), выборочная загрузка (`Priority.IGNORE`), пауза/удаление после готовности (seeding off), проверка `infohash`/размера; альтернатива — HTTP/WebSeed-рецепт или ручной разбор `needs_manual`.
- **Soulseek:** в APK полноценный клиент не тянем на MVP — `needs_manual` (ручной Seeker/иное) либо отдельный исполнитель позже.
- **Запись в `Music/Ponify`:** имя/сегменты — через `SpotikPaths.sanitizePathSegment` (NFC, `/`→`_`, trim, ≤255 UTF-8 байт, fallback `Unknown`); `RELATIVE_PATH = "Music/Ponify/<album_artist>/<album>/"`. **Upsert по `(RELATIVE_PATH, DISPLAY_NAME)`:** перед вставкой искать существующую строку MediaStore `Audio.Media` с теми же `RELATIVE_PATH` и `DISPLAY_NAME` (и том же volume) → если есть, обновить её (`IS_PENDING=1` → запись → `IS_PENDING=0`), а не плодить дубли; если нет — `ContentResolver.insert(MediaStore.Audio.Media.getContentUri(volumeName), values)` с `DISPLAY_NAME`, `MIME_TYPE` (`audio/flac`, `audio/ogg`/`audio/opus`), `RELATIVE_PATH`, `IS_PENDING=1`; скопировать staging → `openOutputStream(uri)`; `IS_PENDING=0`; `update`. При краше/отмене посреди записи — очищать/переоткрывать `IS_PENDING=1`-записи (при старте воркера удалить свои незавершённые pending-строки/перезаписать); свои записи приложение может обновлять/удалять без consent (API 30+), для чужих файлов — `MediaStore.createDeleteRequest`/`createWriteRequest` (`MediaStorePermissionHelper`). После записи — `MediaScannerConnection.scanFile` при необходимости + `SyncManager.incrementalSync()`/`SpotikLocalScanner` (под `SpotikLibraryMutex`); MediaStoreObserver сам триггерит обновление.
- **Кнопка «Докачать альбом» без рецептов:** если у трека нет `source`/`alt_sources` или только неподдерживаемый тип (`soulseek`/неизвестный) — `wanted.state=needs_manual`, причина `no_source_recipe`, без бесконечных ретраев; UI показывает «нет рецепта — ручной разбор».
- **`trash/`:** `filesDir/spotik/trash/<track_id>/` (вне MediaStore и вне `Music/Ponify`), хранение 30 дней, очистка по расписанию; никогда не класть в `Music/Ponify`; имена — через `sanitizePathSegment`.
- **Свободное место:** `DownloadStorage` (резерв 300 МБ) или собственный аналог; отменяемая очередь; статусы в `wanted` и на экране синка.
- **Single-writer:** `SpotikDownloadWorker` берёт `SpotikLibraryMutex` на время записи в MediaStore/обновления `local_tracks`/`song_map`/outbox/`wanted` и перегенерации M3U, чтобы не гоняться с `SpotikSyncWorker` и `SpotikM3uWriter`; сам сетевой стейджинг может идти вне мьютекса.

### 3.7. UI/UX и бренд

**Новые экраны (Material 3 Expressive, dynamic color — через существующий `PixelPlayerTheme`):**

1. **«Любимые песни»** (`SpotikLikedSongsScreen`, маршрут `spotik_liked`):
   - источник — `spotik_tracks` где `deleted=false` и `"liked" in contexts` (1743 трека из `catalog.jsonl`; плюс локальные лайки, если решим связывать `favorites` PixelPlayer);
   - список с обложкой/названием/артистом/альбомом/длительностью; бейдж «на устройстве» / «нет файла» + кнопка докачки; play all/shuffle через `PlayerViewModel` (локальные `Song` по `spotik_song_map`; отсутствующие — disabled или ставят в `wanted`);
   - сортировки: по дате добавления/лайка (новые/старые), по `top_rank`, по названию; поиск; пустое состояние `ExpressiveEmptyState`.
   - доступ: кнопка/секция на Home или пункт в Settings/Accounts; позже можно добавить вкладку в Library (не в MVP).
2. **«Альбомы»** (`SpotikAlbumsScreen`, маршрут `spotik_albums`):
   - группировка `spotik_tracks` (активных): при наличии `album_completion` (v2) — `(album_completion.album_artist ?: track.artists[0], album_completion.album)`, иначе (v1/старые треки) — `(track.album_artist ?: artists[0], album)`; в список входят все альбомы лайкнутых треков + альбомы с `album_completion.complete == true` (v2) / `contexts` содержит `album_complete` (v1); карточка: обложка (из локального файла/заглушка), название, артист, прогресс «N из M на устройстве» (M = `expected_total` из `album_completion`, на сервере v1 — по числу треков с контекстом `album_complete`), кнопка «Докачать альбом», переход в детальный экран альбома (список треков, play all). На v1 показываются только уже импортированные треки (1745 каталога), не-лайкнутые треки полных альбомов — после серверной задачи T2 v2.
   - **Контракт `album_completion`** (подробно — §3.8 и `docs/protocol.md` §10): не-лайкнутые треки полного альбома — обычные `Track` из отдельного пайплайна сидирования с `contexts: ["album_complete"]`; полнота — поле `album_completion` протокола v2 (проект), на сервере v1 — только контекст/локальная таблица. Кнопка «Докачать альбом»: нет рецепта → `needs_manual` (`no_source_recipe`); трек из `expected_track_ids` отсутствует в манифесте → «нет в манифесте» (клиент не создаёт `add`).
3. **Экран синка** (`SpotikSyncScreen`, маршрут `spotik_sync`):
   - карточка аккаунта: URL сервера, device_id, статус токена (скрыт, маска), «Проверить соединение» (`GET /healthz` + `/v1/time` + авторизованный `GET /v1/snapshot?include_deleted=1` или `/v1/ops?since=...&limit=1`), `LocalNetworkAccessCard` если локальный/Tailscale URL;
   - статус: `lastSyncAt`, `cursor_seq`, `pendingOps`, `missingCount`, `wanted` по состояниям, `lastError`, индикатор `LoadingIndicator`/progress, кнопки «Синк» и «Докачать недостающие (N)», список очереди/недостающих с retry/«ручной разбор»;
   - настройки: сервер (URL), токен (ввод, сохранение в Keystore; если `CredentialPreferences.isFallback=true` — не сохранять, показать предупреждение; очистка), папка `Music/Ponify` (SAF-пикер, `takePersistableUriPermission` READ|WRITE), тумблеры «Автосинк», «Автодокачка недостающих», «Писать M3U в папку»;
   - лог: `Timber.tag("Ponify")`, без токенов/тел.
4. **Точки входа:** `SettingsMainList` → `Destination.SPOTIK` → `SpotikSyncScreen`; `SettingsRegistry` → поиск; опционально секция на Home («Ponify: Любимые / Альбомы / Синк») и карточка в `AccountsScreen`; маршруты — в `AppNavigation` + `Screen.kt`; экраны открывать с `playerViewModel` и `navController`.

**Тема/локализация:**
- Использовать `MaterialTheme` токены, `MotionScheme.expressive()`, `ExperimentalMaterial3ExpressiveApi` компоненты (`LoadingIndicator`, expressive-кнопки/формы), `ShapeCache` (cookie/clover/soft-burst), `ExpressiveEmptyState`; dynamic color уже работает на API 31+ (Pixel), fallback-палитра `#6C4FF5` (при желании заменить seed на бренд `Ponify`).
- Строки: `res/values/strings_spotik.xml` + `res/values-ru/strings_spotik.xml` (ключи `spotik_*`); не хардкодить строки в Compose.
- Шрифты: Google Sans Flex (`gflex_variable.ttf`) без кириллицы → для русского либо системный fallback (как сейчас), либо переключить `RoundedSans`/`Type.kt` на Roboto Flex (`genre_variable.ttf`) для `ru`; проверить скриншоты.

**Бренд/пакет (`fun.r4r1ty.ponify`, `Ponify`) — карта изменений:**

| Место | Сейчас | В форке |
|---|---|---|
| `app/build.gradle.kts` `defaultConfig.applicationId` | `com.pixel.player` | `fun.r4r1ty.ponify` |
| `app/build.gradle.kts` `namespace` | `com.pixel.player` | **оставить `com.pixel.player`** (рекомендация P0; full rename — P9) |
| `app/build.gradle.kts` `buildTypes.debug.applicationIdSuffix` | `.debug` | убрать (чтобы debug = `fun.r4r1ty.ponify`), либо оставить осознанно |
| `res/values/strings.xml` `app_name` (`translatable="false"`) | `PixelPlayer` | `Ponify` (проверить grep: `app_name` также есть в `values-pt-rBR/strings.xml` и др. локалях) |
| Бренд-строки (grep по `PixelPlayer`/`app_name` в `values*/strings*.xml`): `about_app_name` (`values/strings_screens.xml:203`), `share_card_brand` (`values/strings_share.xml:32`), `presentation_batch_g_app_name` (`values/strings_presentation_batch_g.xml:326`), `about_link_source_subtitle` (`values/strings_screens.xml:213`), `app_name_change_message`, `Music/PixelPlayer Exports`, `Pictures/PixelPlayer`, backup filename, updates strings | `PixelPlayer` | `Ponify` (точечно; в About/Licenses сохранить «Based on PixelPlayer, GPL-3.0» и ссылку на апстрим-лицензии) |
| `MainActivityIntentContract.kt` actions | `com.pixel.player.ACTION_*` | `fun.r4r1ty.ponify.ACTION_*` (синхронно `shortcuts.xml`, `AppShortcutManager`, tiles, notifications) |
| `AndroidManifest.xml` custom action | `com.pixel.player.action.OPEN_PLAYER` | `fun.r4r1ty.ponify.action.OPEN_PLAYER` (+ обработка в `MainActivity.handleIntent`) |
| `AndroidManifest.xml` `AutomationReceiver` actions + `AutomationCommand.kt` + `docs/automation.md` | `com.pixel.player.automation.*` | `fun.r4r1ty.ponify.automation.*` (при желании — старые действия как deprecated alias только для Tasker) |
| `app/src/main/shortcuts.xml` | `com.pixel.player.ACTION_SHUFFLE_ALL`, `targetClass="com.pixel.player.MainActivity"` | шаблон генерируется с `${applicationId}` для targetClass; action обновить вручную |
| ADB launch-component | `com.pixel.player/com.pixel.player.MainActivity` (или `com.pixel.player/.MainActivity`) | `fun.r4r1ty.ponify/com.pixel.player.MainActivity` (namespace остаётся `com.pixel.player`; `$PKG/.MainActivity` **не работает** — `Error type 3`) |
| Провайдеры | `${applicationId}.provider` (FileProvider), `${applicationId}.artwork` (SharedArtworkContentProvider), `SharedCloudArtworkStringMapper(context.packageName)` | автоматически подхватят новый `applicationId`; проверить тесты, завязанные на `com.pixel.player` |
| `AppReleaseSource.kt` / `AppUpdateManager.kt` / `UpdateCheckWorker.kt` / `UpdateInstallReceiver.kt` / `UpdateDownloadService.kt` / `UpdateNotifications.kt` / `UpdateCheckScheduler` | GitHub `PixelPlayerHQ/PixelPlayer`, `PUBLISHED_PACKAGE = "com.pixel.player"`, `FDROID_REPO` + `parseFdroidPackage`, `UpdateCheckWorker` periodic 1 день, `UpdateDownloadService` foreground, manifest `REQUEST_INSTALL_PACKAGES` + receiver/service; `PixelPlayerApplication.startDeferredCoordinators()` вызывает `updateCheckScheduler.get().start()`; `MainActivity.kt:619` обрабатывает `ACTION_OPEN_UPDATES` → `Screen.Updates`; `MainActivity.kt:913` и `SettingsCategoryScreen.kt:1512` ведут на `Screen.Updates`; `SettingsMainList.kt` `Destination.UPDATES`, `SettingsRegistry.kt:1903`, `AppNavigation.kt:715` | **отключить апдейтер полностью:** убрать `updateCheckScheduler.start()` из `PixelPlayerApplication`, не планировать `UpdateCheckWorker`, убрать/обезвредить `UpdateInstallReceiver` и `UpdateDownloadService` из manifest, удалить `REQUEST_INSTALL_PACKAGES`, скрыть `Destination.UPDATES`/`Screen.Updates`/`ACTION_OPEN_UPDATES` (или вести на About), удалить F-Droid-ветку `FDROID_REPO`/`parseFdroidPackage` (и тест `AppReleaseSourceTest`), обновить `SettingsMainListTest`/`LaunchIntentsTest` |
| JNI | `equalizer_neon.cpp`: `Java_com_pixel_player_data_equalizer_EqualizerNativeDsp_nativeRunFiltersStereo`, `...nativeProcessPcm16StereoSteady`; Kotlin `data/equalizer/EqualizerNativeDsp.kt` | при сохранении namespace не менять; при полном rename — переименовать символы в `.cpp` и пакет в `.kt`, пересобрать CMake/NDK |
| `proguard-rules.pro`, `compose_stability.conf` | keep/stable-классы `com.pixel.player.*` | при сохранении namespace не менять; при rename — массово заменить |
| MediaSession (аналог MPRIS) | `data/service/MusicService.kt` (`MediaLibraryService`, `MediaSession`), уведомления/`app_name` | бренд отображается через `app_name`/уведомления; отдельных MPRIS-имён на Android нет |
| Deeplinks | сейчас только explicit intents/actions; custom scheme нет | при необходимости `fun.r4r1ty.ponify://spotik/sync|loved|albums` — intent-filter + `handleIntent`; необязательно для MVP |
| `fastlane/`, `PRIVACY.md`, `README.md`, `docs/` | бренд PixelPlayer | обновить README/PRIVACY под форк; сохранить `LICENSE`, `THIRD_PARTY_NOTICES.md`, добавить NOTICE о форке |
| `values-*/strings*.xml` | переводы бренда PixelPlayer | допустимо оставить упоминания PixelPlayer в переводах на первом этапе или заменить `app_name`-производные; `app_name` — `translatable=false` |

**Полный перенос namespace `com.pixel.player` → `fun.r4r1ty.ponify` (опционально, P9):**
- `app/build.gradle.kts` `namespace`; каталоги `app/src/main/java/com/pixel/player` → `app/src/main/java/fun/r4r1ty/player` (и `test`/`androidTest`), заменить `package`/`import` во всех 1812 `.kt` (учесть, что `fun` — ключевое слово Kotlin: `package fun.r4r1ty...` потребует `` `fun` `` или отказа от переноса; поэтому **рекомендуется оставить код в `com.pixel.player`, меняя только `applicationId`**);
- JNI-символы `equalizer_neon.cpp` + `EqualizerNativeDsp.kt`; `proguard-rules.pro`; `compose_stability.conf`; `MainActivity`/`AndroidManifest` `.MainActivity` (относительное имя не зависит); automation actions; тесты; `docs/automation.md`; `AppReleaseSource`.

### 3.8. Контракт `album_completion` и полные альбомы (v1-fallback и серверная задача T2 v2)

Согласовано с `docs/protocol.md` §10 (проект v2; сервер v1 поле не знает и отвечает `400 invalid_op`).

- **Что умеет текущий сервер v1 (факт):** `server/internal/protocol/catalog.go` (`ParseCatalog`, `DecodeStrict`/`DisallowUnknownFields`) принимает только `id, isrc, title, artists, album, release_date, duration_ms, label, spotify_uri, spotify_track_id, added_at, contexts, aliases, top_rank`; **не принимает** `album_artist/track_no/disc_no/path/format/size_bytes/sha256/source/alt_sources/album_completion`; требует валидный непустой ISRC и `id == trk_<isrc>`; команды `import-album-completion` нет; `trk_<ulid>` через v1 `import-catalog` невозможен.
- **v1-fallback (что реально можно показать):** «Альбомы» на сервере v1 — только группировка **уже импортированных** треков каталога (1745 `liked`/`top2026`) по `(track.album_artist ?: artists[0], album)`; полнота — эвристика по `contexts`/локальной `spotik_album_completion`, бейдж `expected_total` скрыт. Сборник с разными `artists[0]` и `album_artist = null` на v1 может разбиться на несколько групп — известное ограничение fallback. **Не-лайкнутые треки полного альбома до T2 v2 не импортируются**; для отсутствующих треков UI показывает «нет в манифесте»/`needs_manual`, кнопка «Докачать альбом» их не качает.
- **Откуда не-лайкнутые треки полного альбома (план, задача T2 v2 / `import-album-completion`):** нужна серверная задача **T2 v2 / `import-album-completion`**: новый/расширенный импортёр (принимает `album_artist`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source`, `alt_sources`, `contexts: ["album_complete"]`, `album_completion` и `trk_<ulid>` для треков без ISRC с валидацией) + валидатор/редьюсер/снимок v2 + `"protocol": 2` в `/healthz`. `tools/build_album_completion.py` — **план** (файла нет; в `tools/` только `build_catalog.py`, `build_manifest.py`, `m3u.py`, `verify_audio.py`); он формирует список полных альбомов/недостающих треков с метаданными и рецептами T10. До T2 v2 клиент не шлёт `album_completion` и не создаёт `add` для отсутствующих треков.
- **Поле `album_completion` (v2):** nullable-объект `{album, album_artist, complete, expected_total, expected_track_ids}`. **`album_artist` — строка или `null`** (канонический artist альбома из списка полных альбомов; **не обязан совпадать с `track.album_artist`**: у лайкнутых треков из `catalog.jsonl` `album_artist = null`; у сборников — «Various Artists», а не `artists[0]`). Канонизация: фиксированный порядок ключей, `expected_track_ids` sort/unique, `album_artist: null` — валидное значение. В v2 импортёр может дополнительно отправить `update {"album_artist": "<canonical>"}` на все треки альбома (отдельные LWW-ops); клиент не требует совпадения поля трека. Группировка: при наличии `album_completion` — `(album_completion.album_artist ?: track.artists[0], album_completion.album)`, иначе `(track.album_artist ?: artists[0], track.album)`.
- **Как попадают в `spotik_tracks`:** как любые треки — через `GET /v1/snapshot?include_deleted=1` и `GET /v1/ops`; v1-клиент против v2-сервера обязан игнорировать неизвестное поле `album_completion` (`ignoreUnknownKeys = true`, §3.3), v2-клиент читает его только при `healthz protocol >= 2`. Миграция v1→v2: сервер — без переписывания БД (JSON payload), бэкап перед обновлением, откат только без операций с новым полем; клиент — Room-миграция `SpotikDatabase` 1→2 (`album_completion_json` + перестроение `spotik_album_completion`), тест миграции; v1-векторы `docs/protocol-test-vectors.json` не меняются; **`docs/protocol-test-vectors-v2.json` создаётся в T2 v2, в P1/P2 Android-плана не входит** (до появления файла тесты v2 не пишутся/помечены как ожидающие T2).
- **Кнопка «Докачать альбом»:** перебирает активные треки альбома из `spotik_tracks`; есть файл → пропуск; есть рецепт поддерживаемого типа → `wanted.pending` → `SpotikDownloadWorker`; рецептов нет/только `soulseek`/неизвестный тип → `needs_manual` (`no_source_recipe`), без бесконечных ретраев; трек из `expected_track_ids` отсутствует в манифесте → «нет в манифесте» (клиент не создаёт `add`; до T2 v2 такие треки не качаются).
- **«Любимые песни»:** без изменений — `spotik_tracks` с `contexts` содержит `liked` и `deleted=false` (1743 из каталога).

### 3.9. Безопасность транспорта и токена

- **`network_security_config.xml`:** добавить `domain-config` для `player.r4r1ty.fun` с `cleartextTrafficPermitted="false"` и `<trust-anchors><certificates src="system"/></trust-anchors>` (без user-CA); для отладочного локального стенда (`localhost`/`127.0.0.1`/`10.0.2.2`) — отдельный `domain-config`/debug-overrides, не расширять на публичный хост. Апстримный `base-config` с cleartext/user-CA оставляем для существующих функций (Navidrome/радио), но клиент Ponify дополнительно проверяет: схема `https` (кроме явного debug-флага для localhost), `ConnectionSpec.MODERN_TLS`, редиректы только https, нет `Authorization` при redirect на другой хост (интерцептор снимает заголовок при смене host/scheme), `Authorization` редактируется в `HttpLoggingInterceptor` (`redactHeader`), тела/токены не логируются.
- **`SpotikAccountStore` и `CredentialPreferences.isFallback`:** `openCredentialPreferences` при сбое Keystore возвращает `isFallback=true` и plain-файл. **Токен в plain-fallback не сохранять**: при `isFallback` запись токена запрещена (вернуть ошибку/показать предупреждение «Keystore недоступен, токен не сохранён, повторите после разблокировки/перезапуска»), токен может жить только в памяти текущей сессии; не логировать его. Также не сохранять токен, если Keystore-файл оказался нечитаемым и заменён. Тесты: fallback → `saveToken` отклонён/не пишет в plain; обычный путь → шифрованный файл; очистка токена; отсутствие токена в логах.
- **Сервер:** HTTPS-терминация Caddy на `glebprod` (`player.r4r1ty.fun` → `127.0.0.1:18080`), HSTS, доступ-лог без credentials; Bearer-токены хранятся только как sha256; rate limiter 429 (см. §3.3).

### 3.10. CUE, санитайзинг, single-writer — сводка

- CUE-треки (`cue_start_ms`/`cue_end_ms` != null или несколько `Song` на `file_path`) исключаются из Ponify-скана на MVP (либо матчатся по `(file_path, cueStartMs, cueEndMs)` без sha256 файла); пустой `file_path` пропускается. Тесты: CUE-файл не порождает ops; пустой путь игнорируется.
- `SpotikPaths.sanitizePathSegment`: NFC, `/` и `\` → `_`, без управляющих/NUL, trim, не `.`/`..`, ≤255 UTF-8 байт (обрезка по границе кодовой точки), fallback `Unknown`; полный путь ≤1024 байт; тесты на кириллицу, длинные имена, `..`, слэши, эмодзи.
- `SpotikLibraryMutex` (single-writer): один мьютекс на запись в `spotik_tracks`/`local_tracks`/`song_map`/`outbox`/`wanted`/M3U; `SpotikSyncWorker`, `SpotikDownloadWorker`, `SpotikM3uWriter` и ручные действия берут его; MediaStore-операции и перегенерация M3U — внутри.

---

## 4. План патчей по файлам (изолированные изменения)

Порядок применения: P0 → P1 → …; каждый патч — отдельный коммит (сообщения по-русски, без AI-трейлеров), с тестами/проверкой.

| Патч | Файлы | Что меняется | Проверка |
|---|---|---|---|
| **P0. Форк, бренд, апдейтер, сеть** | `app/build.gradle.kts`, `res/values*/strings.xml` (`app_name`, бренд), `MainActivityIntentContract.kt`, `shortcuts.xml`, manifest actions/permissions, `AutomationCommand.kt`, `docs/automation.md`, `PixelPlayerApplication.kt` (не стартовать `updateCheckScheduler`), `data/update/*` (`UpdateCheckWorker.kt` с `UpdateCheckScheduler`, `UpdateInstallReceiver.kt`, `UpdateDownloadService.kt`, `UpdateNotifications.kt`, `AppReleaseSource.kt` — убрать `FDROID_REPO`/`parseFdroidPackage` и `PUBLISHED_PACKAGE`), `SettingsMainList.kt`/`SettingsRegistry.kt`/`AppNavigation.kt`/`MainActivity.kt`/`SettingsCategoryScreen.kt` (скрыть/обезвредить `Updates`, `ACTION_OPEN_UPDATES`), `AndroidManifest.xml` (убрать `REQUEST_INSTALL_PACKAGES`, receiver/service апдейтера), `res/xml/network_security_config.xml`, `README.md`/`NOTICE` | `applicationId=fun.r4r1ty.ponify` (namespace `com.pixel.player`), убрать `.debug` (или нет), `app_name=Ponify`, действия `fun.r4r1ty.ponify.*`, апдейтер полностью off, domain-config для `player.r4r1ty.fun` (cleartext=false, system CA), атрибуция PixelPlayer/GPL | `assembleDebug`, установка, `pm list packages`, `am start -n fun.r4r1ty.ponify/com.pixel.player.MainActivity`, `pidof`, тест «апдейтер не стартует/экран Updates недоступен/нет REQUEST_INSTALL_PACKAGES» |
| **P1. Каркас Ponify** | новые `data/spotik/SpotikHlc.kt`, `SpotikReducer.kt`, `SpotikPaths.kt`, `SpotikLibraryMutex.kt`, `api/SpotikModels.kt`, `SpotikDatabase.kt`, `SpotikEntities.kt`, `di/SpotikModule.kt`; `app/src/test/.../spotik/*` + `resources/spotik/protocol-test-vectors.json` (v1; `protocol-test-vectors-v2.json` — **не здесь, создаётся в серверной задаче T2 v2**) | HLC, модели (`ignoreUnknownKeys = true`), редьюсер, Room (с версией/миграциями), DI, канонический JSON; тест-векторы v1 (8 кейсов) + паритет Go↔Kotlin; v2-поле — за флагом `protocol >= 2` | `:app:testDebugUnitTest --tests "*Spotik*"` зелёный |
| **P2. API и аккаунт** | `data/spotik/api/SpotikApiService.kt`, `SpotikAccountStore.kt`, `SpotikPreferences.kt`, `repository/SpotikRepository.kt` (sync-цикл), `SpotikTrackMatcher.kt`/`SpotikAlbumCompletion.kt` (v1-fallback + v2-логика за `protocol >= 2`, зависит от T2 v2) | HTTPS+Bearer, `/healthz` (protocol/features), `/v1/time`, `/v1/ops`, `/v1/snapshot?include_deleted=1`, ошибки 429/`Retry-After`/401/403/413/400, токен только в Keystore (не сохранять при `isFallback`), `device_id`, `SpotikLibraryMutex`; `album_completion` v2 только при `protocol >= 2`, на v1 — fallback без не-лайкнутых треков | unit-тесты MockWebServer: 429→Retry-After→успех, 401/403/413/400 без зацикливания, 429 раньше 401, отсутствие токена в логах/plain-fallback, v1-клиент читает ответ v2 с `album_completion` (ignoreUnknownKeys) |
| **P3. Скан и маппинг** | `data/spotik/SpotikLocalScanner.kt`, `SpotikTrackMatcher.kt`, `SpotikM3uWriter.kt`, `SpotikPaths.kt`; хук в `data/worker/SyncWorker.kt` (или `SyncManager.kt`) и `MediaStoreObserver`/coordinator | `local_tracks` (path/sha256/size/mtime/ISRC), diff → outbox, CUE/пустой путь пропуск, известный tombstone не воскрешается, sanitize путей, маппинг `track↔song`, M3U атомарно через `M3uFolder` под `SpotikLibraryMutex` | unit-тесты diff/ISRC/sha256/matcher/CUE/sanitize/tombstone; тест «trash не сканируется», M3U-контент с абсолютными путями |
| **P4. Воркер синка и статус** | `data/spotik/SpotikSyncWorker.kt`, `SpotikSyncCoordinator.kt`; `PixelPlayerApplication.kt` (start), manifest (foreground dataSync уже есть) | unique work, foreground, retry/backoff с учётом `Retry-After`, periodic, onStart/скан-триггер, `StateFlow` статуса | WorkManager test (`work-testing` уже есть в androidTest), ручной синк к локальному `ponify-syncd`, E2E tombstone |
| **P5. Настройки и экран синка** | `presentation/navigation/Screen.kt`, `AppNavigation.kt`, `presentation/screens/SettingsMainList.kt`, `presentation/settings/search/SettingsRegistry.kt`, новые `presentation/spotik/SpotikSyncScreen.kt`, `SpotikSyncViewModel.kt`, `SpotikOnboardingSheet.kt`, `strings*_spotik.xml` (+ `values-ru`) | маршрут `spotik_sync`, ввод URL/токена, проверка соединения, статус/очередь/недостающие/rate-limit, кнопки, SAF-пикер `Music/Ponify`, `LocalNetworkAccessCard` | ручной smoke + скриншоты; логи `Ponify` |
| **P6. Разделы «Любимые песни» и «Альбомы»** | новые `presentation/spotik/SpotikLikedSongsScreen.kt`, `SpotikAlbumsScreen.kt` (+ detail), `Screen.kt`/`AppNavigation.kt`, секция/пункты входа, строки ru/en | списки из `spotik_tracks`/`album_completion`, бейджи наличия, play all/shuffle через `PlayerViewModel` + `spotik_song_map`, «Докачать альбом» (рецепты/`needs_manual`/нет в манифесте) | UI-тесты/скриншоты; play локального трека; пустые состояния; v1/v2 fallback альбомов |
| **P7. Докачка: каркас и HTTP** | `data/spotik/download/SpotikDownloadWorker.kt`, `SpotikDownloadExecutor.kt`, `HttpDownloadExecutor.kt`, `SpotikMediaStoreWriter.kt`, изменения в `SpotikRepository`/`wanted`/UI | очередь `wanted`, foreground dataSync, staging, Range/частичные файлы, sha256 mismatch/416, sanitize путей, MediaStore upsert по `(RELATIVE_PATH, DISPLAY_NAME)` + `IS_PENDING`, очистка pending, триггер скана, `trash/`, single-writer | тесты HTTP Range/sha mismatch; MediaStore upsert/IS_PENDING на AVD/Tinydroid (10 FLAC только в `Music/Ponify`), отмена/retry, свободное место |
| **P8. Исполнители T10** | `YoutubeDownloadExecutor.kt`, `TorrentDownloadExecutor.kt`, зависимости в `libs.versions.toml`/`build.gradle.kts`, `settings.gradle.kts` (JitPack includeGroup для NewPipeExtractor/InnerTubeX), лицензии `THIRD_PARTY_NOTICES.md`/`docs/DEPENDENCY_LICENSES.md` | выбор библиотек T10 по `docs/downloader-in-apk.md` (NewPipeExtractor, libtorrent4j; youtubedl-android отклонён), проверка лицензий/ABI/16KB, `needs_manual` для Soulseek | unit/интеграционные тесты исполнителей на фиксированных рецептах; проверка APK size/ABI |
| **P9. Опционально: полный namespace/тема** | 1812 `.kt`, `equalizer_neon.cpp`, `EqualizerNativeDsp.kt`, proguard, compose_stability, строки бренда, seed темы/шрифт ru | только если нужно; рекомендуется не делать (код остаётся `com.pixel.player`) | полный `assembleDebug` + `testDebugUnitTest` + smoke |
| **T2 v2 / `import-album-completion` (серверная задача, не Android-патч; вне P0–P9)** | `server/internal/protocol/{types,catalog,reduce}.go`, `server/cmd/ponify-syncd/main.go`, новый `docs/protocol-test-vectors-v2.json`, план `tools/build_album_completion.py` (+ `sources.jsonl`) | расширенный импортёр (`album_artist/track_no/disc_no/path/format/size_bytes/sha256/source/alt_sources`, `trk_<ulid>`, `album_completion`), v2-валидатор/редьюсер/снимок, `protocol: 2` в `/healthz`, v2-векторы, клиентская Room-миграция 1→2; до неё клиент работает в v1-fallback (только импортированные каталогом треки, не-лайкнутые — `needs_manual`/«нет в манифесте») | `go test ./...`, v2-векторы Go↔Kotlin, тест v1-сервер отвергает `album_completion` `400 invalid_op`, E2E импорта полного альбома |

**Guardrails/политика форка:**
- upstream remote `upstream https://github.com/PixelPlayerHQ/PixelPlayer.git`; ветка `spotik` от тега `v1.0.0-alpha.40`; свои правки — небольшими коммитами поверх; ребейз на новый тег — отдельным PR с прогоном тестов.
- Не менять `LICENSE`, `THIRD_PARTY_NOTICES.md` (дополнять при новых зависимостях); в About/Licenses оставить атрибуцию PixelPlayer; не использовать имя/иконки апстрима как свои.
- Не включать Play Services/проприетарные SDK; не добавлять секреты в код/логи; `Authorization`/токен не логировать; `.env`/`local.properties` не коммитить.
- Схему `PixelPlayerDatabase` не менять (Ponify — отдельная БД); если всё же нужно — по `CONTRIBUTING.md` (Room v1, на месте, очистка данных в debug, перегенерировать `app/schemas`).
- Логи: `Timber.tag("Ponify")`; в release `ReleaseTree` пропускает WARN/ERROR.
- Не ломать существующие guardrails/тесты апстрима; новые строки — только в `strings*.xml` с русским переводом.

---

## 5. Сборка и зависимости

### 5.1. Окружение (после согласия Алексея)

```bash
# Android SDK: platform 37.1 и NDK из PixelPlayer (сейчас отсутствуют)
export ANDROID_HOME="$HOME/Android/Sdk"
"$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager" --list | grep -E 'platforms;android-37|ndk;27\.2'
"$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager" "platforms;android-37.1" "ndk;27.2.12479018"

# JDK 21
export JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2"
export PATH="$JAVA_HOME/bin:$PATH"
java -version   # 21
```

### 5.2. Клонирование и сборка

```bash
# аудит/спайк (shallow на теге)
git clone --depth 1 --branch v1.0.0-alpha.40 https://github.com/PixelPlayerHQ/PixelPlayer.git /tmp/opencode/pixelplayer-spike
cd /tmp/opencode/pixelplayer-spike

# debug universal APK (ABI-сплиты выключены, один APK)
JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2" ./gradlew :app:assembleDebug -Ppixelplayer.enableAbiSplits=false
# результат: app/build/outputs/apk/debug/app-debug.apk (проверить фактическое имя)

# release unsigned для проверки R8 (после патчей)
JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2" ./gradlew :app:assembleRelease \
  -Ppixelplayer.enableAbiSplits=false -Ppixelplayer.disableReleaseSigning=true
```

Примечания:
- Gradle wrapper 9.9.4 скачается при первом запуске; нужен доступ к google/mavenCentral/jitpack (`settings.gradle.kts`).
- Первый запуск KSP/Hilt/Room/Compose-компилятора долгий; `org.gradle.jvmargs=-Xmx4096m`, `workers.max=6`.
- Сплиты по умолчанию включены (`arm64-v8a`, `armeabi-v7a`); для эмулятора x86_64 — только universal (`-Ppixelplayer.enableAbiSplits=false`). Tinydroid/AVD обычно x86_64 → собирать universal.
- Подпись release: `keystore.properties` в корне (не коммитить), либо `-Ppixelplayer.disableReleaseSigning=true`.

### 5.3. Тесты

```bash
# unit-тесты (JUnit Jupiter, ~579 файлов; можно фильтровать)
JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2" ./gradlew :app:testDebugUnitTest
JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2" ./gradlew :app:testDebugUnitTest --tests "*Spotik*"

# lint/compile
JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2" ./gradlew :app:compileDebugKotlin
JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2" ./gradlew :app:lintDebug
```

### 5.4. Установка и автономный smoke (Tinydroid / AVD)

```bash
export ANDROID_HOME="$HOME/Android/Sdk"; ADB="$ANDROID_HOME/platform-tools/adb"
PKG=fun.r4r1ty.ponify   # debug тоже fun.r4r1ty.ponify, если убрали applicationIdSuffix

# Tinydroid уже слушает localhost:5555 (или поднять scripts/android-test.sh)
"$ADB" -s localhost:5555 install -r app/build/outputs/apk/debug/app-debug.apk
"$ADB" -s localhost:5555 shell pm grant "$PKG" android.permission.READ_MEDIA_AUDIO
"$ADB" -s localhost:5555 logcat -c

# ВАЖНО: namespace остаётся com.pixel.player, applicationId = fun.r4r1ty.ponify.
# Компонент запуска — fun.r4r1ty.ponify/com.pixel.player.MainActivity (НЕ $PKG/.MainActivity!).
# Надёжнее разрешить launcher-компонент самому Android (-a MAIN -c LAUNCHER):
# у PixelPlayer это activity-alias (например .AppIconDefault → IconLauncherActivity);
# fallback без action/category и явный com.pixel.player.MainActivity — см. scripts/android-test.sh.
COMPONENT="$("$ADB" -s localhost:5555 shell cmd package resolve-activity --brief \
  -a android.intent.action.MAIN -c android.intent.category.LAUNCHER "$PKG" | tr -d '\r' \
  | grep -E '^[^ ]+/[^ ]+$' | tail -n 1)"
[ -n "$COMPONENT" ] || COMPONENT="$PKG/com.pixel.player.MainActivity"
echo "resolved: $COMPONENT"   # alias/launcher или fun.r4r1ty.ponify/com.pixel.player.MainActivity
"$ADB" -s localhost:5555 shell am start -W -n "$COMPONENT" | tee /tmp/am_start.txt
# am start может вернуть код 0 даже при 'Error type 3' / 'does not exist' — проверять вывод и pid!
grep -qE 'Error type 3|Error:|does not exist' /tmp/am_start.txt && echo "am start FAILED"
"$ADB" -s localhost:5555 shell pidof "$PKG"                     # должен быть непустой PID
"$ADB" -s localhost:5555 shell dumpsys activity activities | grep -E 'ResumedActivity|topResumedActivity' | head -5
# fallback-запуск через launcher, если компонент не поднялся:
# "$ADB" -s localhost:5555 shell monkey -p "$PKG" -c android.intent.category.LAUNCHER 1
"$ADB" -s localhost:5555 logcat -d -s Ponify:V AndroidRuntime:E > artifacts/logcat.txt
"$ADB" -s localhost:5555 exec-out screencap -p > artifacts/screen.png

# 10 FLAC в Music/Ponify и скан. НЕ копировать рекурсивно весь pilot-10:
# в artifacts/pilot-10/music ровно 10 файлов: 3 FLAC, 6 Opus, 1 MP3; в torrents/ может быть ~27+ файлов.
# Bash без globstar не раскрывает **; берём явный список из 10 тестовых треков (T10) или find | head -10:
"$ADB" -s localhost:5555 shell mkdir -p /sdcard/Music/Ponify
find /home/alex/dev/spotik/artifacts/pilot-10 -type f -name '*.flac' | head -n 10 > /tmp/spotik-10-flac.txt
[ "$(wc -l < /tmp/spotik-10-flac.txt)" -eq 10 ] || echo "WARN: FLAC меньше 10 — добить из списка 10 тестовых треков T10"
while IFS= read -r f; do "$ADB" -s localhost:5555 push "$f" "/sdcard/Music/Ponify/$(basename "$f")"; done < /tmp/spotik-10-flac.txt
"$ADB" -s localhost:5555 shell content call --uri content://media --method scan_volume --arg external_primary
# либо перезапуск приложения/ручной pull-to-refresh в библиотеке PixelPlayer

# Критерий «ровно 10»: SyncWorker сканирует ВЕСЬ MediaStore устройства, поэтому проверяем
# только файлы под Music/Ponify (file_path/RELATIVE_PATH), а не общее число songs:
# adb shell run-as fun.r4r1ty.ponify sh -c 'sqlite3 databases/pixelplayer_database "SELECT COUNT(*) FROM songs WHERE file_path LIKE \"%/Music/Ponify/%\""'
# (на чистом эмуляторе/после очистки Music/Ponify — 10; иначе считать только file_path в Music/Ponify)

# Официальный AVD headless (эталон)
"$ANDROID_HOME/emulator/emulator" -avd Joty_API34 -no-window -no-audio -no-snapshot -no-boot-anim \
  -memory 2048 -gpu off -netdelay none -netspeed full &
"$ADB" wait-for-device; "$ADB" shell 'while [ "$(getprop sys.boot_completed)" != 1 ]; do sleep 1; done'
"$ADB" install -r app/build/outputs/apk/debug/app-debug.apk
```

> `scripts/android-test.sh` теперь по умолчанию рассчитан на PixelPlayer APK (не Linthra), принимает `--apk`, `--package`, `--activity`, сам разрешает launcher-компонент через `cmd package resolve-activity --brief -a android.intent.action.MAIN -c android.intent.category.LAUNCHER "$PACKAGE"` (учитывает `activity-alias` вроде `.AppIconDefault`, fallback — resolve без action/category и `com.pixel.player.MainActivity`), проверяет `am start` на `Error type 3`, пробует fallback-компонент/`monkey` и падает, если `pidof "$PACKAGE"` пуст. Пример: `scripts/android-test.sh --apk <app-debug.apk> --package fun.r4r1ty.ponify`.

### 5.5. Локальный E2E стенд синка

```bash
# сервер из /home/alex/dev/spotik/server (Go + SQLite): см. server/README.md
# выдать токен: ponify-syncd token add android-pixel
# проверить: GET /healthz, GET /v1/time, GET /v1/snapshot?include_deleted=1 с Bearer
# первый синк клиента обязан брать /v1/snapshot?include_deleted=1 (tombstone!), затем /v1/ops?since=seq
# в приложении указать URL (для эмулятора — 10.0.2.2:<port> или LAN IP; для Tinydroid — адрес хоста)
# либо пробросить порт: adb reverse tcp:8787 tcp:8787 и URL http://127.0.0.1:8787 (только debug opt-in)
```
(Для локального HTTP-стенда нужен явный debug-флаг разрешения cleartext только для localhost; в release/публичный сервер — HTTPS `https://player.r4r1ty.fun`.)

---

## 6. Тест-план

### 6.1. Unit-тесты JVM (JUnit Jupiter, `:app:testDebugUnitTest`, `app/src/test/java/.../data/spotik/`)

- **HLC:** формат 24 символа; монотонность `max(now, last+1ms)`; учёт offset `/v1/time`; `observe(remote)`; граница `MaxFutureSkew`; парсинг/сериализация; часы не «уезжают» в будущее.
- **Редьюсер и векторы:** все 8 кейсов `docs/protocol-test-vectors.json` (копия в `app/src/test/resources/spotik/`) → точное совпадение `expected_snapshot` по значению; свойства: порядок применения ops не влияет; LWW по каждому полю; tie-break `device_id` → `op_id`; aliases (слияние дублей в одной op, `null` не затирает, `contexts` union+sort, сортировка `spotify_uri`); `alt_sources` dedup+sort; `updated_at/by`. **v2-векторы `protocol-test-vectors-v2.json` и тесты `album_completion` (add/LWW/null clear, `album_artist: null`, сборник) — в серверной задаче T2 v2; в P1/P2 не входят** (до появления файла — только проверка `ignoreUnknownKeys` и флага `protocol >= 2`).
- **Паритет canonical JSON Go↔Kotlin:** общий корпус (ops, snapshot, aliases, `alt_sources`, `contexts`, `album_completion` v2) прогоняется в Go-тесте (`server/internal/protocol`) и JVM-тесте Kotlin: канонические JSON совпадают байт-в-байт/по значению, включая порядок ключей/сортировки; отдельный тест валидации (`400 invalid_op` для неизвестного поля `album_completion` на v1, для `..`/не-NFC/секретных ключей/превышения лимитов).
- **Канонизация/валидация:** `op_id`/`track_id`/`ts`/`path` (NFC, `..`, сегменты ≤255 байт), запрет секретных ключей, canonical JSON `alt_sources`, `album_completion` (когда T2 v2 появится: `album_artist: null` и сборник в векторах); **`ignoreUnknownKeys = true`: v1-клиент читает snapshot/ops v2 с `album_completion` без ошибки и сохраняет известные поля; v2-клиент читает v1-ответы без поля**; неизвестные поля в исходящих ops не отправляются.
- **API-клиент (MockWebServer):** Bearer-заголовок и его отсутствие в логах; `POST /v1/ops` идемпотентность (`duplicates`); пагинация `GET /v1/ops` (`has_more`/`next_seq`); **первый синк вызывает `/v1/snapshot?include_deleted=1` и сохраняет tombstone**; `GET /healthz` v1 (нет `protocol`) → режим v1, `album_completion` не отправляется; v2 (`protocol=2`) → поле отправляется; **ошибки без зацикливания:** `429 rate_limited` + `Retry-After` (ждёт указанное время + jitter, один повтор, ограниченное число попыток), `429` обрабатывается раньше `401/403`, `401 unauthorized`/`403 token_revoked`/`403 device_mismatch` → `needsAuth` без ретрая, `400 invalid_op`/`invalid_json` → op в `failed`/quarantine без бесконечного повтора, `413 payload_too_large` → уменьшение батча/один повтор, `5xx`/таймаут → backoff retry; лимит запросов к `/healthz` и `/v1/time` (не в цикле); курсор в одной транзакции с применением.
- **Скан/маппинг:** `local_tracks` diff (новый/изменённый/удалённый/возвращённый); ISRC (ID3 TSRC/Vorbis ISRC/нормализация/fallback `trk_<ulid>`); sha256; маппинг ISRC/path/sha256; `trash` не входит в скан; **CUE:** `Song` с `cueStartMs`/`cueEndMs` != null и несколько `Song` на один `file_path` не попадают в Ponify-скан (или матчатся по `(file_path, cueStart, cueEnd)` без sha256), пустой `file_path` пропускается; **tombstone:** известный `deleted=true` не даёт авто-`add`/`restore`.
- **Санитайзинг путей:** `sanitizePathSegment` — кириллица («Но уже»), эмодзи/многобайтовые, имя >255 байт UTF-8 (обрезка по границе символа), `..`, `.`, `/`, `\`, NUL/управляющие, пробелы/точки, пустая строка → `Unknown`; полный `RELATIVE_PATH` начинается с `Music/Ponify/`, без `..`.
- **HTTP Range/sha mismatch:** `206` с `Range`/`If-Range`, проверка `Content-Range`/`ETag`, `416` → перезапуск с нуля, обрыв соединения → resume, `Content-Type` не аудио → ошибка; несовпадение sha256 → staging удаляется, одна перекачка, повторное несовпадение → `failed`/`needs_manual` (`sha_mismatch`), файл не импортируется; совпадение → ok.
- **M3U:** содержимое `liked_newest.m3u8`/`liked_oldest.m3u8`/`top_2026.m3u8` (абсолютные пути, `#EXTINF`, сортировки), атомарная запись (temp→rename, ошибки/откат), отсутствие `content://`, отсутствие дублей при повторном запуске.
- **Настройки/безопасность:** `SpotikAccountStore` в Keystore; **`CredentialPreferences.isFallback=true` → сохранение токена запрещено** (не пишется в plain-файл, возвращается ошибка/предупреждение), обычный путь → шифрованный; очистка; валидация URL (HTTPS, нормализация, отказ от HTTP кроме debug-localhost); отсутствие токена/`Authorization` в логах.
- **album_completion (v1-fallback и задел под T2 v2):** v1-клиент не отправляет поле; парсинг/валидация v2-поля (включая `album_artist: null` и сборник) — после T2 v2; группировка v1 — только по уже импортированным трекам (`liked`/`top2026`), `album_complete`/локальная таблица; для отсутствующих не-лайкнутых треков — «нет в манифесте»/`needs_manual`; план «Докачать альбом»: есть рецепт → `pending`, нет/неподдерживаемый → `needs_manual` (`no_source_recipe`), отсутствующий в манифесте `expected_track_id` → «нет в манифесте»; понятие «полный альбом» не теряет лайкнутые треки.
- **Апдейтер отключён:** тест/проверка, что `updateCheckScheduler.start()` не вызывается из `PixelPlayerApplication`, `UpdateCheckWorker` не планируется, `Destination.UPDATES`/`Screen.Updates` недоступны (или ведут в About), `ACTION_OPEN_UPDATES` не открывает экран, в manifest нет `REQUEST_INSTALL_PACKAGES`/`UpdateInstallReceiver`/`UpdateDownloadService`, `AppReleaseSource` без `FDROID_REPO`/`parseFdroidPackage`. Обновить/удалить `SettingsMainListTest`, `AppReleaseSourceTest`, `LaunchIntentsTest`.

### 6.2. Инструментальные/интеграционные (`androidTest`)

- Room/миграции: `SpotikDatabase` in-memory + **тест миграции схемы 1→2** (`album_completion_json`, `spotik_album_completion`), транзакция pull+курсор, outbox ack, `wanted` transition; `PixelPlayerDatabase` не менялся.
- WorkManager (`work-testing`): `429` → `Result.retry()`/initial delay по `Retry-After` без немедленного цикла; `401/403/400` → без retry-цикла; `KEEP`/`REPLACE`, отмена, foreground fallback.
- MediaStore: на AVD/Tinydroid запись FLAC в `Music/Ponify` (`IS_PENDING`) → скан PixelPlayer видит трек → `spotik_local_tracks`/`spotik_song_map`; **upsert по `(RELATIVE_PATH, DISPLAY_NAME)`** — повторная загрузка того же трека обновляет существующую строку (нет дубля в `MediaStore.Audio.Media`); краш/отмена с `IS_PENDING=1` → pending-строка очищается/перезаписывается, не остаётся «битого» трека; удаление своего файла; consent-сценарий для чужого.
- UI: Compose UI-тесты/скриншоты (или ручной smoke) — «Любимые песни», «Альбомы» (v1/v2), экран синка, ввод сервера/токена, plain-fallback предупреждение, ru-локаль, dynamic color на API 31+ (Pixel/эмулятор).

### 6.3. E2E сценарии (локальный `ponify-syncd`/`server` + Android)

1. **Первый синк:** пустая БД → **`GET /v1/snapshot?include_deleted=1`** (1745 треков + tombstone, если есть; проверить, что tombstone реально пришёл) → курсор `seq`, UI «Любимые песни» = 1743, «Альбомы» — группы; `wanted` = отсутствующие.
2. **Tombstone-защита:** создать на сервере трек → `delete` (tombstone) → новый клиент/очищенная БД делает первый синк с `include_deleted=1` → локальный файл с тем же `track_id`/ISRC не создаёт авто-`add` и не воскрешает трек; файл уходит в `trash/`/не индексируется; явный `restore` пользователем — единственный способ вернуть. Повторить без `include_deleted=1` — тест должен воспроизводить баг (документирует, почему параметр обязателен).
3. **Локальный файл:** закинуть 10 FLAC в `Music/Ponify` → скан → outbox `add/update` → `POST /v1/ops` → сервер показывает ops; повторная отправка → `duplicates` (идемпотентность). Проверять только `file_path LIKE '%/Music/Ponify/%'` (весь MediaStore устройства может содержать другие треки).
4. **Второе устройство/сервер:** добавить трек на «ноутбуке» (или curl) → Android pull → трек в манифесте, в `wanted` → докачка HTTP-исполнителем → файл в `Music/Ponify` → MediaStore/скан → M3U обновились; повторная закачка того же файла не плодит дубли MediaStore.
5. **Удаление/restore:** tombstone на сервере → локальный файл в `trash/`, скрыт из UI; `restore` → возврат; `trash/` не сканируется как новый `add`.
6. **Ошибки и лимиты:** неверный токен (`401`), отозванный токен (`403`), превышение rate limit (`429` + `Retry-After`, проверить паузу и отсутствие штормов запросов; в т.ч. `429` на неавторизованном bucket `/healthz`), `413` (большой батч → уменьшение), `400 invalid_op` (операция в quarantine, остальные идут), сервер недоступен (retry/backoff, статус в UI), офлайн-накопление outbox, затем успешная отправка.
7. **M3U:** выбор SAF-папки `Music/Ponify`, файлы созданы атомарно, пути абсолютные, содержимое совпадает с манифестом.
8. **album_completion:** на текущем сервере v1 проверить честный fallback — «Альбомы» показывают только импортированные 1745 треков, попытка импортировать не-лайкнутый трек с расширенными полями через `import-catalog` отвергается (`DecodeStrict`), `album_completion` не отправляется; после серверной задачи T2 v2 (`import-album-completion` + `protocol: 2`) — импорт треков с `album_artist/track_no/source/album_completion`, UI показывает полноту/`expected_total`; кнопка «Докачать альбом» ставит в `wanted` только треки с рецептами, без рецептов → `needs_manual`, до T2 v2 отсутствующие не-лайкнутые — «нет в манифесте».
9. **Апдейтер:** на устройстве нет уведомлений/воркера апдейтера, экран Updates недоступен.

### 6.4. Ручной smoke и гигиена логов

- `adb logcat -s Ponify:V AndroidRuntime:E` — нет FATAL/ANR; в логах нет Bearer-токена/`Authorization`/полных URL с токеном (токен только в заголовке; `redactHeader`).
- Скриншоты ключевых экранов (ru/en, light/dark, dynamic color на Pixel-эмуляторе API 31+ при наличии); артефакты в `artifacts/` (gitignored).
- Проверка установки рядом с апстримом (разные `applicationId`), обновления `.pxpl`-бэкапа, отключённого апдейтера.

---

## 7. Оценка трудозатрат, риски, Go/No-Go

### 7.1. Оценка (экспертно, при зелёном spike)

| Этап | Дни |
|---|---|
| Spike PixelPlayer (сборка, установка, скан 10 FLAC, заглушка, ADR) | 1 |
| P0 бренд/пакет/отключение апдейтера/network_security_config | 0.5–1 |
| P1–P2 HLC/редьюсер/векторы/API/Room/аккаунт/429/паритет JSON/безопасность токена | 3–4 |
| P3 скан/ISRC/sha256/маппинг/CUE/sanitize/M3U | 2–3 |
| P4 воркер синка/координатор/статусы | 1–2 |
| P5–P6 экраны синка/настроек, «Любимые», «Альбомы» (v1/v2) | 3–4 |
| P7 докачка: каркас/HTTP/MediaStore upsert/trash | 2–3 |
| P8 YouTube/торрент исполнители (после выбора библиотек в T10) | 3–5 |
| Тесты/E2E/миграции/полировка/документация | 2–3 |
| **Итого** | **~18–26 рабочих дней** (без T10-исследования источников/10 треков и без серверной реализации v2/`album_completion`) |

### 7.2. Go/No-Go критерии spike (таймбокс 1 день)

**Подготовка:** установить `platforms;android-37.1` и `ndk;27.2.12479018` (с согласия); JDK 21; собрать universal debug.

**Go (обязательны все пункты):**
1. `:app:assembleDebug -Ppixelplayer.enableAbiSplits=false` завершается успешно на JDK 21 / Gradle 9.9.4 / AGP 9.5.3 с `applicationId = fun.r4r1ty.ponify`, `namespace = com.pixel.player`, `app_name = Ponify`, отключённым апдейтером; APK содержит `libpixelplayer_dsp.so` и `libffmpegJNI.so`.
2. APK устанавливается и запускается на **Tinydroid** (`localhost:5555`) и на **AVD `Joty_API34`** (headless) через явный компонент `fun.r4r1ty.ponify/com.pixel.player.MainActivity` (или `cmd package resolve-activity --brief`), проверено `pidof`/`dumpsys activity activities` (не полагаться на код возврата `am start`); `adb logcat` без FATAL/ANR, скриншот получен.
3. Скан 10 FLAC: в `/sdcard/Music/Ponify` ровно 10 заранее выбранных FLAC (не копировать весь `pilot-10`), после скана в `songs` ровно 10 записей с `file_path` в `Music/Ponify` (учитывать, что SyncWorker сканирует весь MediaStore — считать только `Music/Ponify`), хотя бы один воспроизводится/открывается; время/память приемлемы для раннера.
4. Добавлен видимый экран-заглушка Ponify (`Screen.SpotikSync` + пункт в настройках), открывается, пишет лог `Spotik` (внутреннее имя), не ломает навигацию; базовые unit-тесты (`:app:testDebugUnitTest`, минимум новые `*Spotik*` + полный/выборочный прогон с фиксацией исходного состояния) зелёные; экран/воркер апдейтера недоступны.
5. Воспроизводимость: команды сборки/установки/логов/скриншотов задокументированы и работают без Android Studio; артефакты сохранены.

**No-Go:**
- сборка не проходит за таймбокс (AGP 9.5.3/BOM 2026.12/platform 37.1/NDK 27.2) и не чинится точечным патчем ≤1 дня;
- APK не ставится/не запускается/падает/ANR на обоих раннерах, либо скан 10 FLAC не работает;
- заглушка Ponify требует переписывания навигации/настроек/тестов и ломает сборку;
- ресурсы раннера (Tinydroid/AVD) недостаточны для Compose-приложения (постоянные OOM/ANR).

**Fallback:** Rhythm, Auxio или иной Kotlin/Compose-плеер с M3E; при необходимости — возврат к Linthra (ADR-0002, история) по решению Алексея; Linux-часть — по ADR-0004 (Rustify pending T11R → Looper).

### 7.3. Риски и меры (сводно)

| Риск | Вероятность | Влияние | Мера |
|---|---|---|---|
| Нет platform 37.1 / NDK 27.2, внутрисетевые ограничения сборки | средняя | блокер spike | установить пакеты; если версии недоступны — проверить альтернативу (`sdkmanager --list`), эскалация |
| Альфа-апстрим ломает сборку/данные | средняя | среднее | пин на тег; отдельная `SpotikDatabase`; бэкапы `.pxpl`; ребейз только по необходимости |
| Огромный кодбейс, конфликты при ребейзе | высокая | среднее | только новые файлы + 5–8 точечных хуков; отдельные коммиты |
| MediaStore-only и права на удаление/запись | средняя | среднее | свои файлы через MediaStore insert/upsert по `(RELATIVE_PATH, DISPLAY_NAME)`; чужие — consent через `MediaStorePermissionHelper`; SAF для M3U/папки; очистка `IS_PENDING` |
| Нет ISRC/sha256, качество матчинга | высокая | среднее | TagLib/ID3/Vorbis извлечение, fallback `trk_<ulid>`, матчинг по ISRC→path→sha256→мета; CUE/пустые пути пропускать; ручной разбор `needs_manual` |
| `album_completion` и v2 | средняя | среднее | контракт §3.8/`protocol.md` §10: v2 поле за флагом `healthz protocol>=2`, v1 fallback по `contexts:["album_complete"]`, миграция Room/бэкап; сервер v1 отвергает поле `400 invalid_op` — не слать |
| Tombstone при первом синке | высокая (без фикса) | высокое | `snapshot?include_deleted=1`, запрет авто-`add` для известного tombstone, E2E-тест |
| 429/rate limit и штормы ретраев | средняя | среднее | `Retry-After` + jitter, лимит попыток, `429` раньше `401/403`, не дёргать `/healthz`/`/v1/time` в цикле, MockWebServer-тесты |
| Токен в plain-fallback | средняя | высокое | `SpotikAccountStore` проверяет `CredentialPreferences.isFallback` и не сохраняет токен; предупреждение; тест |
| Ответы `am start` с кодом 0 при `Error type 3` | высокая | среднее | явный компонент `fun.r4r1ty.ponify/com.pixel.player.MainActivity`, `cmd package resolve-activity --brief`, проверка вывода + `pidof`; исправлено в `scripts/android-test.sh` |
| YouTube-экстрактор нестабилен/юридически спорен | высокая | среднее | NewPipeExtractor/InnerTubeX по T10, HTTP/торрент как основные, `needs_manual`, замена библиотеки |
| Торрент-библиотека: размер/ABI/лицензия | средняя | среднее | libtorrent4j (T10), проверить `.so` под 2 ABI, 16KB, лицензия, лимит APK; fallback HTTP/manual |
| Шрифт без кириллицы | высокая | низкое | Roboto Flex для ru или системный fallback; скриншоты |
| Апдейтер апстрима | высокая (если забыть) | высокое | P0: отключить все точки (`updateCheckScheduler`, worker, receiver, service, permission, Updates UI/deeplink, F-Droid), тест |
| GPL-нарушение при раздаче | низкая | высокое | открытый форк, `LICENSE`/`THIRD_PARTY_NOTICES`, NOTICE |
| Фон/Doze на Android 16–17 | средняя | среднее | WorkManager + foreground `dataSync`, ручные кнопки, батарейные настройки в подсказке |
