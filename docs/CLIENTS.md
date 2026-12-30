# Ponify Clients: Android и Linux

Краткое, но практичное описание того, как клиенты **Ponify Android** (форк PixelPlayer) и **Ponify для Linux** (форк Rustify) взаимодействуют с сервером `ponify-syncd` 0.3.0. Полный контракт API, лимиты, модель данных и коды ошибок — в `docs/API.md`; исходный протокол — в `docs/protocol.md`.

> **Состояние на 2026-12-30.** Android P0–P7 + ребрендинг Ponify — ACCEPT (P7 — HTTP-докачка/верификатор/MediaStore writer/worker; P8 YouTube/torrent/Soulseek-исполнители — не начаты; P9 namespace — опционально). Linux P0/L2/L3/HiDPI + ребрендинг Ponify — ACCEPT; **UI 1:1 PixelPlayer (L4) — ACCEPT** (ревьюер; фиксы rail 232 dp `f7bdd29f` и Shuffle/Repeat `c245f09a`; тесты 43 PASS; скриншоты 1472×868). E2E-тестеры 6/6 — PASS (логин/авторизация, сервер/протокол, масштаб, добавление треков, прослушивание/плеер, стиль/UI); `scripts/e2e.sh` PASS=51, `scripts/linux-e2e.sh` PASS=36.
>
> **Ребрендинг и внутренние имена.** Продукт — **Ponify**. Актуальные внешние имена: Linux app-id/desktop/MPRIS/keyring `fun.r4r1ty.ponify`, Android `applicationId = fun.r4r1ty.ponify`, библиотека `~/Music/Ponify` (Linux) и `Music/Ponify` (Android), systemd-юниты `ponify-sync.service`/`ponify-sync.timer`, CLI `Ponify --ponify-sync --config ...`. Внутренние имена кода (`spotik-core`, классы `Spotik*`, таблицы `spotik_*`, пакет `data/spotik`, namespace `com.pixel.player`, namespace `com.varuna.rustify.*`) — внутренняя реализация, не бренд; в документе они приведены, чтобы можно было ориентироваться в исходниках.

## 1. Что делает клиент и чего не делает

- **Сервер** (`ponify-syncd`) — единственный источник истины по метаданным: журнал операций `ops`, снимок треков, рецепты источников. Аудио, обложки и стриминг на сервере **не хранятся**.
- **Клиент** хранит локальную библиотеку аудиофайлов, применяет снимок/ops к локальной БД, сканирует файлы и отправляет изменения метаданных операциями (`add`/`update`/`delete`/`restore`) через outbox, а недостающие файлы докачивает сам (Android — встроенными исполнителями) или через внешний `ponify-fetcher` (Linux).
- Оба клиента следуют одному контракту: HLC-время, детерминированный редьюсер, LWW `(ts, device_id, op_id)` по каждому полю, `op_id`-идемпотентность, офлайн-outbox, tombstone-защита, первый синк `snapshot?include_deleted=1` + replay ops для точных клоков, v1-fallback по `/healthz`.

## 2. Таблица соответствия: этап цикла → метод API → что клиент делает и хранит

| Этап цикла | Метод API | Что клиент делает | Что хранит |
|---|---|---|---|
| Конфигурация/аккаунт | — | Задаёт `server_url`, `device_id`, токен; проверяет HTTPS (HTTP — только локально/debug) | Android: зашифрованные prefs (`spotik_credentials`) + DataStore (`spotik_prefs`); Linux: `~/.config/ponify/config.json` + keyring/token-file `0600` |
| Handshake и версия протокола | `GET /healthz` (без авторизации) | Читает `version`, `max_seq`, `protocol`, `features` (`album_completion`, `artwork`, `lyrics`); определяет v1/v2 и доступность расширенных полей; Android кэширует ответ по URL 5 минут | `spotik_sync_state`/`sync_state`: `protocol`, `features`, `server_max_seq`; в памяти `cachedHealthz` |
| Синхронизация времени/HLC | `GET /v1/time` (без авторизации) | Считает `offset = unix_ms - локальная середина запроса` (RTT/2), обновляет HLC; `next = max(now+offset, last+1ms)`, `observe(remote_ts)` | `offset` и `last_ts`: Android `spotik_sync_state`, Linux `sync_state.hlc_last`/`hlc_offset_ms`, в памяти `SpotikHlc`/`HlcClock` |
| Первичный синк (обязателен) | `GET /v1/snapshot?include_deleted=1` | Сохраняет **все** треки, включая tombstone (`deleted=true`), и курсор `seq` одной транзакцией. Linux делает это **до** сканирования; Android — в фазе pull (см. примечание ниже) | `spotik_tracks`/`tracks` (полный канонический `Track`, включая `album_completion`, `artwork_url`, `lyrics`), `cursor`/`cursor_seq`, `initialized`/`first_sync_completed` |
| Точные per-field клоки (replay) | `GET /v1/ops?since=0&limit=500` до `snapshot.seq` | Применяет ops редьюсером без записи в outbox, восстанавливает тройки `(ts, device_id, op_id)` по каждому полю; проверяет совпадение с снимком; при ошибке/лимите — seeded-клоки из `updated_at`/`updated_by` с предупреждением. Курсор синка не откатывается | `spotik_field_clocks` / `field_clocks` (PK `track_id+field` или `track_id+field`, `ts, device_id, op_id`) |
| Инкрементальный pull | `GET /v1/ops?since=<cursor>&limit=500` в цикле | Применяет ops редьюсером; сохраняет треки, клоки и `next_seq` **одной транзакцией** на страницу; повторяет до `has_more=false`; останавливается при `next_seq <= since` | Обновлённые `tracks`/`spotik_tracks`, `field_clocks`, курсор |
| Локальный скан/дифф | — (локально) | Сканирует библиотеку, читает теги/ISRC/длительность, считает sha256, сопоставляет с манифестом и `local_tracks`; формирует `add`/`update`/`delete`/`restore`; известный tombstone не воскрешает (файл → trash) | `local_tracks`/`spotik_local_tracks`, `spotik_song_map`, `spotik_outbox`/`outbox_ops` (state `pending`) |
| Push outbox | `POST /v1/ops` батчами ≤500 оп / ≤1 MiB | Отправляет pending-операции; `accepted + duplicates` помечает `acked` одной транзакцией; 413/`too_many_ops`/400 делит батч; невалидную одиночную op помечает `failed`/quarantine; 401/403 — без ретраев; 429 — ждёт `Retry-After`; 5xx/сеть — backoff | `spotik_outbox`/`outbox_ops`: `op_id`, `track_id`, `ts`, `set_json`/`payload`, `attempts`, `state`, `last_error` |
| Tombstone/trash/restore | ops из pull/snapshot | При `deleted=true` переносит локальный файл в `trash/` (не `rm`), скрывает трек, чистит `wanted`; при `restore` возвращает файл или ставит в `wanted`; авто-`add` для tombstone запрещён | `trash_index`/`SpotikTrashIndex` (30 дней), `local_tracks.state` (`present`/`missing`/`trashed`/`restoring`), `outbox` при явном restore |
| Wanted и докачка | — (локально; рецепты из манифеста) | Активные треки без локального файла → `wanted`: поддерживаемый рецепт → `pending`, иначе `needs_manual`; Android качает встроенно и публикует в `Music/Ponify`; Linux запускает `ponify-fetcher` и после появления файла сканирует его и пушит `update` | `spotik_wanted`/`wanted` (`state`, `recipe_json`, `attempts`, `next_retry_at`, `error`), `spotik_downloads` (Android), файлы в библиотеке |
| M3U и `wanted.json` | — (локально) | Генерирует `liked_newest.m3u8`, `liked_oldest.m3u8`, `top_2026.m3u8` только по активным локально существующим файлам; `missing.m3u8`/`wanted.json` — по отсутствующим активным | Android: SAF-папка `Music/Ponify`; Linux: `~/Music/Ponify/.ponify/playlists/*.m3u8` + `.../ponify/playlists/wanted.json`; файлы пишутся атомарно (tmp+rename) |
| Статус/UI/ошибки | — | Показывает фазу, курсор, pending, missing, downloading, `lastError`, `needsAuth`, `rateLimitedUntil`; офлайн сохраняет outbox и повторяет позже | Android `SpotikSyncStatus` (StateFlow + `lastStatusSnapshot` в DataStore); Linux `sync_state` (`last_sync_at`, `last_error`, `pending_ops`, `cursor`) и лог `app.log` |

> **Примечание о порядке первого синка на Android.** Контракт требует, чтобы первичный `snapshot?include_deleted=1` и replay выполнялись до любого локального скана/отправки `add`, иначе клиент может не знать tombstone. Linux-раннер это соблюдает (`ensureFirstSync` до скана). В текущей реализации Android `SpotikRepository.runSync()` вызывает локальный скан/outbox до `pullChanges()`, где и происходит первичный snapshot+replay: на пустой БД манифест ещё пуст, поэтому свежие `add` могут уйти на сервер до получения tombstone. При доработке Android первичный pull следует вынести до скана (или блокировать push до завершения первого синка); в остальном порядок фаз — как в таблице.

## 3. Ponify Android (форк PixelPlayer)

### 3.1. Код и роли (внутренние имена)

Исходники: `app/app/src/main/java/com/pixel/player/data/spotik/` (внутренний пакет `data/spotik`), UI — `presentation/spotik/`.

| Компонент (внутреннее имя) | Роль |
|---|---|
| `api/SpotikApiService.kt` | Строгий OkHttp-клиент: `GET /healthz`, `GET /v1/time`, `GET /v1/snapshot?include_deleted=1`, `GET /v1/tracks`, `GET/POST /v1/ops`; HTTPS-only (`ConnectionSpec.MODERN_TLS`; HTTP только для `localhost`/`127.0.0.1`/`10.0.2.2` в debug), таймауты connect 10 с / read 30 с / write 30 с, `retryOnConnectionFailure(false)`; маппинг ошибок (`RateLimited` с `Retry-After`, `Unauthorized`, `Forbidden`, `PayloadTooLarge`, `BadRequest`, `ServerError`, `Protocol`, `Network`, `InsecureHttp`, `InvalidBatch`). `Authorization` не логируется (debug-логгер редактирует заголовок). |
| `api/SpotikModels.kt` | `Track` (включая `album_completion`, `artwork_url`, `lyrics`), `Alias`, `AlbumCompletion`, `SetPayload` (`withoutAlbumCompletion()` для v1), `Op`, `Snapshot`, `OpsPage`, `OpsPushResponse`, `Healthz`, `TimeResponse`; `SpotikJson { ignoreUnknownKeys = true; explicitNulls = false }` для сети; `SpotikStorageJson` с явными `null` для БД; `SpotikCanonicalJson` (Go-совместимый канонический JSON). |
| `SpotikRepository.kt` | Цикл синка, `StateFlow<SpotikSyncStatus>`, политика ретраев, outbox push, pull snapshot/replay/ops, `wanted`, хуки сканера/M3U/загрузки; `SpotikValidation` — локальная валидация полей/секретов/лимитов. |
| `SpotikReducer.kt`, `SpotikHlc.kt` | Детерминированный редьюсер (LWW по каждому полю, aliases, alt_sources, `album_completion`, `artwork_url`, `lyrics` как скаляры, клоки) и HLC (формат 24 символа, offset, `MAX_FUTURE_SKEW_MS = 5 мин`). |
| `SpotikLocalScanner.kt` | Скан локальной библиотеки, ISRC/sha256/ULID, diff → outbox, tombstone→trash, grace-периоды, restore. |
| `SpotikSyncWorker.kt`, `SpotikSyncCoordinator.kt` | WorkManager-воркер (foreground `dataSync`, прогресс, retry/backoff) и триггеры (периодический 6 ч, изменение MediaStore с debounce 1.5 с, окончание скана с debounce 2 с, foreground с cooldown 60 с). |
| `SpotikAlbumCompletion.kt` | Группировка альбомов (v2 поле / v1 угол `contexts`), индекс `spotik_album_completion`, план «Докачать альбом» (`pending`/`needs_manual`/`missing in manifest`). |
| `SpotikDatabase.kt`, `SpotikEntities.kt`, `SpotikStore.kt` | Room v2 (`spotik_database.db`) и мапперы; DAO-транзакции. |
| `SpotikAccountStore.kt`, `SpotikPreferences.kt` | Аккаунт (URL/device_id/токен) в зашифрованных prefs; настройки в DataStore. |
| `SpotikM3uWriter.kt`, `SpotikTrash.kt` | M3U через SAF (`DocumentTreeM3uFolder`), trash-хранилище с индексом. |
| `download/*` | `RecipeDto`, `SpotikSourceResolver`, `SpotikDownloadPolicy`, `HttpDownloadExecutor`, встроенные исполнители YouTube/torrent, `SpotikDownloadWorker`/`Engine`, `SpotikMediaStoreWriter`, `SpotikAudioVerifier`, `SpotikTagWriter`. |
| `presentation/spotik/*` | `SpotikSyncScreen` (+ `SpotikSyncViewModel`, `SpotikOnboardingSheet`), `SpotikLikedSongsScreen`, `SpotikAlbumsScreen` (+ detail), настройки/строки. |

### 3.2. Хранилища и секреты

- **Room БД:** файл `spotik_database.db` (внутреннее имя), `version = 2`; миграция `1→2` добавляет таблицу `spotik_downloads`. Таблицы (9): `spotik_tracks` (канонический `Track`, включая `album_completion_json`, `artwork_url`, `lyrics` и tombstone), `spotik_field_clocks`, `spotik_local_tracks`, `spotik_song_map`, `spotik_outbox`, `spotik_sync_state`, `spotik_wanted`, `spotik_downloads`, `spotik_album_completion`. Имена таблиц/файла — внутренние; бренд Ponify.
- **Аккаунт/секреты:** `SpotikAccountStore` хранит `server_url`, `device_id`, токен в `EncryptedSharedPreferences` + `MasterKey` (AES256_GCM) через существующий механизм `CredentialPreferences` (prefs `spotik_credentials`). При сбое Android Keystore (`isFallback=true`) токен **не пишется** в plain-fallback, а живёт только в памяти процесса; `saveToken` возвращает `saved=false, reason=keystore_fallback`, UI предупреждает. `clearToken` в fallback помечает stale-токен к удалению при следующем нормальном старте. `device_id` по умолчанию генерируется как `android-<16 hex>` и сохраняется в prefs; URL по умолчанию — `https://player.r4r1ty.fun`, нормализуется (без query/fragment/userinfo, `https`; `http` — только debug/localhost/LAN/Tailscale/mDNS).
- **Настройки (DataStore `spotik_prefs`):** `auto_sync` (по умолчанию `true`), `download_missing` (`true`), `write_m3u` (`true`), `library_tree_uri` (SAF-папка), `last_status_snapshot` (JSON статуса). Токен в DataStore не хранится.
- **Локальная библиотека:** `Music/Ponify`. Android пишет скачанные файлы в MediaStore (`RELATIVE_PATH = Music/Ponify/<artist>/<album>/`) и использует SAF-папку для M3U.
- **Trash:** внутренний каталог приложения (`filesDir/.../trash/<track_id>/<имя>`, в текущем коде `filesDir/spotik/trash/...`) вне MediaStore и библиотеки; JSON-индекс, срок хранения 30 дней.

### 3.3. Реальный цикл синхронизации Android

`SpotikRepository.sync()` выполняется под `SpotikLibraryMutex` (single-writer для sync/download/M3U/ручных действий):

1. **Проверка конфигурации.** Если нет `server_url` или токена → `phase=NOT_CONFIGURED`, `needsAuth=true`, `lastError=not_configured`, без сети.
2. **CHECKING / healthz.** `healthzCached(baseUrl)` с TTL 5 минут (кэш в памяти по URL); при ошибке — обработка как transient/rate-limit. `protocol = healthz.effectiveProtocol` (отсутствие поля = 1), `features` сохраняются в статус и `spotik_sync_state` (`protocol`, `features`, `server_max_seq`).
3. **Время.** `GET /v1/time` через `withTransientRetry`; `hlc.applyServerTime(time.time, time.unixMs, локальная середина)`; `last_time_offset_ms` сохраняется.
4. **Локальный скан (фаза `scanning`, progress 0.15).** `scanner.scanAndDiff()` обновляет `spotik_local_tracks`, `spotik_song_map` и добавляет операции в `spotik_outbox`. Подробности — §3.4.
5. **PUSHING (0.35).** `pendingOutbox()` режется на батчи ≤500 операций и ≤1 MiB по фактическому JSON; при `protocol < 2` из `set` вырезается `album_completion` (`withoutAlbumCompletion()`), а пустой после этого `update` помечается failed (`album_completion_requires_protocol_v2`). `pushBatch` вызывает `POST /v1/ops`; `accepted + duplicates` → `state=acked`, иначе `attempts++`/`not_acknowledged`. `400` на батче >1 — рекурсивный split пополам; одиночная `400` или `413` — `state=failed` с кодом/текстом ошибки (остальные операции не блокируются). `429`/`5xx`/сеть обрабатываются политикой ретраев (`Retry-After`, exponential backoff 1 с → 60 с, jitter 0..500 мс; `maxRateLimitAttempts=3`, `maxTransientAttempts=3`).
6. **PULLING (0.6). `pullChanges`:**
   - если `cursor_seq` отсутствует: `GET /v1/snapshot?include_deleted=1`; `observe` всех `updated_at`/`deleted_at`; сортировка треков по `id`;
   - **replay клоков:** `tryReplayOps` читает `GET /v1/ops?since=0&limit=500` до `snapshot.seq` (ограничения `MAX_REPLAY_PAGES=200`, `MAX_REPLAY_OPS=50_000`), применяет ops редьюсером и сравнивает треки со снимком; при совпадении `applySnapshot(tracks, clocks, snapshot.seq)` с точными клоками, иначе `seedClocksForSnapshot` (все поля = `updated_at`/`updated_by`, `op_id=""`) с предупреждением в Timber;
   - далее цикл `GET /v1/ops?since=<cursor>&limit=500`: `observe(ts)`, `reduceState(currentTracks, clocks, page.ops)`, `applyOpsAndCursor(tracks, clocks, page.nextSeq)` одной транзакцией; повтор до `has_more=false` (защита от `nextSeq <= since`);
   - ошибка 429/401/403/5xx/сеть обрабатывается тем же `handleSyncFailure`.
7. **APPLYING (0.85).** Перестраивается `spotik_album_completion`; `queueMissingDownloadsLocked` обновляет `spotik_wanted` (pending/needs_manual для активных без локального файла); `SpotikM3uWriter.writeAllLocked()` пишет M3U в выбранную SAF-папку.
8. **DONE.** Сохраняются `last_sync_ms`, `cursor_seq`, `last_status_snapshot`; статус `DONE`, `progress=1`, сбрасываются `lastError/needsAuth/rateLimitedUntil`; `SpotikSyncResult(success=true)`.

Обработка ошибок (`handleSyncFailure`): `429` → `RATE_LIMITED`, `retryable=true`, `rateLimited=true`, `rateLimitedUntil = now + retryAfter*1000`; `401`/`403` → `NEEDS_AUTH`, `needsAuth=true`, без ретраев (код `unauthorized`/`token_revoked`/`device_mismatch`); `400`/`413` → `ERROR`, `retryable=false`; `5xx`/сеть → `ERROR`, `retryable=true`; `Protocol`/`InsecureHttp`/`InvalidBatch` → `ERROR`, без ретраев.

`SpotikSyncWorker`: foreground-уведомление `dataSync`, прогресс через `setProgress`; `SpotikWorkerDecider`: успех → `success`; `needsAuth` → `failure`; `retryable`/`rateLimited` и `runAttemptCount < 5` → `retry` (WorkManager backoff `EXPONENTIAL`, 30 с), иначе `failure`. После успешного синка при включённом `download_missing` ставится очередь докачки. Триггеры: `SpotikSyncCoordinator` запускает периодический unique work раз в 6 часов при `auto_sync`, реагирует на изменения MediaStore (`spotikMediaStoreChanges`, debounce 1.5 с), на окончание локального скана (debounce 2 с), на foreground (cooldown 60 с). Ручной синк `requestSync(manual=true)` использует `ExistingWorkPolicy.REPLACE` и expedited-запрос.

### 3.4. Скан, wanted, докачка, M3U и экраны Android

- **Сканер (`SpotikLocalScanner`):** читает локальную библиотеку (MediaStore/локальные песни PixelPlayer); пропускает CUE-треки, пустые пути, дубли пути, файлы вне библиотеки; ISRC нормализуется (`TagLib` Vorbis/ID3 `TSRC`/TXXX), `track_id = trk_<ISRC>`; без ISRC — детерминированный `trk_<26 Crockford>` от пути/sha256; при дублях по `track_id` побеждает lossless/больший/лексикографически первый; кэш sha256/mtime/size. Для существующего трека без локального файла — `update` только изменившихся `path/format/size_bytes/sha256/duration_ms`; для нового — `add` с `title` (fallback из имени файла), `artists`, `album`, `album_artist`, `release_date`, `duration_ms`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source` (из манифеста или `{"type":"local"}`). Если манифест уже знает трек, но локального файла не было — при появлении файла `update`, а не `add` (если трек не tombstone). Операции валидируются `SpotikValidation` до попадания в outbox; всё коммитится одной транзакцией (`commitLocalScanTransaction`).
- **Пропажа файлов:** сначала `state=missing`; `delete` отправляется только когда прошло `MISSING_GRACE_MS = 24 ч` или `MISSING_GRACE_SCANS = 2` скана. Появился снова — `restore` (если манифест знает трек) или `add`. Если файл исчез до принятия `add` — pending `add` отменяется.
- **Tombstone:** если в `spotik_tracks` уже есть `deleted=true`, сканер не создаёт `add`/`restore`, а переносит файл в trash (`SpotikTombstoneHandler`) и помечает `local_tracks.state=trashed`; исключение — явный пользовательский restore (`pendingRestoreIds`/`state=restoring`). Явный `restoreTrashedTrack(trackId, targetFile)` возвращает файл из trash, проверяет facts и ставит `restore` в outbox (с rollback при ошибке).
- **Trash:** `filesDir/.../trash/<track_id>/<name>` + `index.json`; хранение 30 дней (`RETENTION_MS`), `purgeExpired` вызывается сканером.
- **Wanted:** состояния `pending`, `searching`, `downloading`, `verifying`, `importing`, `done`, `needs_manual`, `failed`. `queueMissingDownloadsLocked` создаёт/обновляет строки для активных треков без локального файла; поддерживаемые типы рецептов Android — `http`, `youtube`, `torrent` (`SpotikAlbumCompletion.SUPPORTED_RECIPE_TYPES`), иначе `needs_manual` с `no_source_recipe`/`manual_required`. `retryWanted` сбрасывает failed/needs_manual и «DONE без файла» в pending.
- **Докачка (`SpotikDownloadWorker`/`SpotikDownloadEngine`):** `SpotikSourceResolver` разбирает `source`/`alt_sources` (лимиты/секреты как на сервере), `SpotikDownloadPolicy` проверяет quality/формат/sha256/size/lossless-политику; HTTP-исполнитель использует Range/частичные файлы, staging вне библиотеки; после скачивания — проверка (`SpotikAudioVerifier`), запись тегов, публикация в MediaStore `Music/Ponify/<artist>/<album>/`, `spotik_local_tracks.state=present`, `spotik_song_map`, `update` в outbox (`path`, `format`, `size_bytes`, `sha256`, `source`), `wanted.state=done`, `SpotikDownloadEntity`, перегенерация M3U. `429`/`5xx` — retry с backoff, неподходящие рецепты — `needs_manual`.
- **M3U (`SpotikM3uWriter`):** `liked_newest.m3u8`, `liked_oldest.m3u8`, `top_2026.m3u8`; только активные треки с существующими файлами; абсолютные пути; `#EXTM3U`, `#EXTINF:<сек>,<artist> - <title>`; пишутся атомарно через SAF-tree (`DocumentTreeM3uFolder`), только изменившиеся файлы; отключается настройкой `write_m3u`.
- **Экраны и настройки:** `SpotikSyncScreen` (`Screen.SpotikSync`, route `spotik_sync`) — онбординг (`SpotikOnboardingSheet`) при пустом URL/токене, карточка сервера (`server_url`, `device_id`, токен маской, «Проверить соединение»: `/healthz` + `/v1/time` + авторизованный `GET /v1/ops?since=0&limit=1`), статус/прогресс/фаза, `pendingOps`, `missingCount`, очередь `wanted`, кнопки «Синк» и «Докачать недостающие», SAF-пикер папки `Music/Ponify`, тумблеры «Автосинк», «Автодокачка недостающих», «Писать M3U». `SpotikLikedSongsScreen` — активные треки с контекстом `liked` (поиск/сортировки/бейдж «на устройстве»/кнопка докачки). `SpotikAlbumsScreen`/`SpotikAlbumDetailScreen` — группировка `(album_completion.album_artist ?: artists[0], album_completion.album)` для v2 или `(album_artist ?: artists[0], album)` для v1; прогресс «N из M» (`expected_total` только v2), «Докачать альбом» (`pending` для поддерживаемых рецептов, `needs_manual` при отсутствии рецепта/только soulseek, «нет в манифесте» для отсутствующего `expected_track_id` без создания `add`).

### 3.5. v1/v2 на Android

- `album_completion` отправляется только если `healthz.protocol >= 2`; `artwork_url`/`lyrics` — по наличию соответствующих features `artwork`/`lyrics` (старый gating: на v1 все расширенные поля вырезаются из outbox-операций, пустой `update` не отправляется; `artwork_url`/`lyrics` — обычные скалярные nullable LWW-поля, `null` очищает).
- На v2 «Альбомы» используют `album_completion.expected_track_ids`/`expected_total`; на v1 — эвристика по `contexts`/локальному индексу, `expected_total` скрыт. Треки, отсутствующие в манифесте, Android сам не добавляет (`add` не создаётся) — они приходят только из `import-album-completion`.
- Ответы сервера разбираются с `ignoreUnknownKeys=true`: v1-клиент переживёт `album_completion`/`artwork_url`/`lyrics` в снимке/ops; v2-клиент переживёт их отсутствие. `artwork_url` — URL обложки (http/https ≤2048 байт, без userinfo), `lyrics` — текст (≤65536 байт); сервер хранит только метаданные (обложки/аудио на сервере нет).

## 4. Ponify для Linux (форк Rustify)

### 4.1. Код и роли (внутренние имена)

Исходники: `app-linux/spotik-core/` (KMP-модуль, внутреннее имя `spotik-core`; `commonMain` — API/HLC/редьюсер, `desktopMain` — SQLite/сканер/раннер/CLI), `app-linux/desktopApp/` (точка входа GUI/CLI, `Main.kt` обрабатывает `--ponify-sync`).

| Компонент (внутреннее имя) | Роль |
|---|---|
| `commonMain/.../Api.kt` (`SpotikApi`) | Ktor/OkHttp-клиент: `/healthz` (отсутствие `protocol` = v1), `/v1/time`, `/v1/snapshot?include_deleted=1`, `/v1/ops` GET/POST; проверка base URL (HTTPS или localhost/`--allow-insecure-http`), таймауты connect 10 с / read 30 с / write 30 с; `429` обрабатывается раньше 401/403, `Retry-After` — секунды или HTTP-date; retry `maxAttempts=4` для 429/5xx/сети с backoff и jitter. |
| `commonMain/.../Sync.kt` (`SpotikSyncEngine`, `OutboxPusher`, `SyncStateStore`) | Handshake (`healthz`+`time`, RTT/2), строгий first sync (`snapshot?include_deleted=1` + replay `ops?since=0` до snapshot.seq, сверка снимка, seeded fallback), инкрементальный pull, `OutboxPusher` (батчи ≤500/≤1 MiB, split на 413/`too_many_ops`/400, quarantine одиночной невалидной op, без ретраев 401/403), вырезание v2-полей при `protocol < 2`. |
| `commonMain/.../Hlc.kt`, `Reducer.kt`, `Models.kt`, `Validation.kt` | HLC 24 символа, offset, `MaxFutureSkew=5m`; редьюсер v1/v2; модели; валидация путей/секретов/полей. |
| `desktopMain/.../SqliteSpotikStore.kt` | SQLite `ponify.sqlite` (WAL, `busy_timeout=5000`, `synchronous=NORMAL`, `foreign_keys=ON`), таблицы `local_tracks`, `outbox_ops`, `tracks`, `field_clocks`, `sync_state`, `wanted`, `trash_index`; идемпотентные миграции, транзакции. |
| `desktopMain/.../SpotikScanner.kt`, `AudioMetadata.kt` | Скан `~/Music/Ponify`, чтение тегов (FLAC/Opus/MP3 и др.), потоковый sha256 (128 KiB), ISRC → `trk_<ISRC>` или `trk_<26 Crockford>`; diff → outbox; grace 24 ч / 2 скана; tombstone→trash; отмена/coalesce pending-ops. |
| `desktopMain/.../SpotikTrash.kt` | Trash `AppDirs.data/ponify/trash/<track_id>/<basename>` вне библиотеки; `trash_index`; TTL 30 дней; restore/cleanup. |
| `desktopMain/.../SpotikPlaylists.kt` | `liked_newest.m3u8`, `liked_oldest.m3u8`, `top_2026.m3u8`, `wanted.json`, строки `wanted`; атомарная запись tmp+fsync+rename. |
| `desktopMain/.../SpotikRuntime.kt` (`SpotikSyncRunner`), `SpotikConfig.kt`, `SpotikPaths.kt`, `TokenStore.kt`, `SyncLock.kt` | Полный раннер цикла, конфиг/пути, токен-файл `0600`, `flock` на `sync.lock`, запуск `ponify-fetcher`. |
| `desktopMain/.../SpotikSyncCli.kt`; `desktopApp/.../Main.kt` | Headless CLI `--ponify-sync` (выход без окна; запуск из app-image launcher `Ponify --ponify-sync ...`, в systemd-пакете `/usr/bin/ponify-linux --ponify-sync --config %h/.config/ponify/config.json`). |
| `app-linux/packaging/systemd/ponify-sync.service/.timer`, `packaging/config.example.json` | User systemd units (`Type=oneshot`, `Restart=no`, таймер `OnCalendar=*:0/5`, `Persistent=true`) и пример конфига. |

### 4.2. Пути, конфиг, токен, CLI и systemd

- **Идентификаторы:** app-id/desktop/MPRIS/keyring `fun.r4r1ty.ponify`; имя приложения `Ponify`; Kotlin namespace остаётся `com.varuna.rustify.*` (внутреннее).
- **Пути (целевые имена Ponify):**
  - конфиг: `~/.config/ponify/config.json` (`0644`, без токена);
  - токен (fallback/CLI): `~/.config/ponify/token` строго `0600` (`rw-------`), атомарная запись; в GUI — Secret Service `service=fun.r4r1ty.ponify`, `username=<device_id>`;
  - данные: `~/.local/share/ponify/ponify/ponify.sqlite` (WAL), там же `trash/` и `playlists/wanted.json`, `fetcher-snapshot.json`/`fetcher-state.json` в state;
  - состояние: `~/.local/state/ponify/sync.lock`, `app.log` (ротация при >5 МБ в `app.log.1`);
  - библиотека: `~/Music/Ponify`;
  - плейлисты: `~/Music/Ponify/.ponify/playlists/{liked_newest,liked_oldest,top_2026}.m3u8` (dot-каталог `.ponify` сканером Rustify пропускается);
  - лог: строки `[Ponify] ...` с редакцией секретов (`SpotikLog.redact`, `registerSecret`), в логах только fingerprint токена `len=N sha256=<8 hex>`.
- **`config.json`** (поля `SpotikConfigFile`): `server_url` (или `base_url`), `device_id` (`^[A-Za-z0-9_.-]{1,64}$`), `library_root` (по умолчанию `~/Music/Ponify`), `token_file` (по умолчанию `~/.config/ponify/token`), `auto_download`, `fetcher_path`, `state`, `interval_seconds`, `ui_scale`. Токен в конфиге запрещён. Пример — `app-linux/packaging/config.example.json`.
- **CLI:** `Ponify --ponify-sync --config ~/.config/ponify/config.json [--server URL] [--device-id ID] [--library PATH] [--token-file PATH] [--once|--watch] [--dry-run] [--only TRACK_ID|ISRC] [--fetcher PATH] [--run-fetcher] [--restore TRACK] [--delete TRACK] [--allow-insecure-http]`. Коды выхода: `0` — успех, `1` — ошибка синка/HTTP, `2` — ошибка конфига/токена/аргументов, `3` — офлайн (сеть недоступна). `--dry-run` только сканирует библиотеку (без сети), требует конфиг/токен. `--watch` повторяет цикл с интервалом `interval_seconds` / `PONIFY_SYNC_INTERVAL_SECONDS` / 300 с. `--restore`/`--delete` ставят явную операцию в outbox до push.
- **Systemd user units:** `ponify-sync.service` (`Type=oneshot`, `ExecStart=/usr/bin/ponify-linux --ponify-sync --config %h/.config/ponify/config.json`, `Restart=no`, `TimeoutStartSec=5min`, `NoNewPrivileges=yes`) и `ponify-sync.timer` (`OnCalendar=*:0/5`, `Persistent=true`, `WantedBy=timers.target`). Установка: `systemctl --user enable --now ponify-sync.timer`. Логи — в `app.log` и stdout/journald.

### 4.3. Реальный цикл синхронизации Linux

`SpotikSyncRunner.run()` (производственный CLI/GUI):

0. **Dry-run:** если `--dry-run` — открывает SQLite, восстанавливает HLC, сканирует библиотеку в dry-run (без записи outbox/файлов), логирует `dry_run files=... adds=...` и выходит с `0`.
1. **Lock:** `SyncLock.acquire(sync.lock)` (`flock`); если занят — лог `locked ...`, exit `1`. Второй параллельный синк не стартует.
2. **SQLite + HLC:** `SqliteSpotikStore(ponify.sqlite)` (WAL, `busy_timeout=5000`), `restoreClock` из `sync_state` (`hlc_last`, `hlc_offset_ms`).
3. **Handshake:** `healthz()` + `time()` с RTT/2; `saveClock` (meta `hlc_last`, `hlc_offset_ms`, `device_id`, `library_root`). Если сеть недоступна (`status=0`,`code=network`): при уже инициализированной БД — локальный скан, cleanup trash, плейлисты, `sync_offline`, exit `3`; если первый синк ещё не был — `first_sync_deferred`, exit `3`. `401/403`/иные HTTP — запись `last_error`, exit `1` (без ретраев на auth).
4. **Строгий first sync (до скана/outbox):** если `!store.initialized` — `ensureFirstSync(protocol)`:
   - `GET /v1/snapshot?include_deleted=1`; `observe` всех `updated_at`/`deleted_at`;
   - **replay:** `GET /v1/ops?since=0&limit=500` до `snapshot.seq` (лимиты `maxReplayPages=200`, `maxReplayOps=50_000`), применяет ops редьюсером, проверяет равенство восстановленного снимка серверному (`snapshotsEqual`), собирает точные клоки;
   - при ошибке/лимите/несовпадении (кроме 401/403) — `clock_replay_fallback: ...`, seeded-клоки из `updated_at`/`updated_by`;
   - `store.saveSnapshot(tracks, clocks, seq)` одной транзакцией (`initialized=true`), сохраняет HLC; лог `first_sync snapshot_tracks=... tombstones=... clocks=replayed|seeded replay_ops=...`.
5. **Явные мутации:** `--restore`/`--delete` по `track_id` или ISRC находят трек (в т.ч. в trash), ставят `restore`/`delete` в outbox с HLC и сохраняют клок.
6. **Скан (`scanPhase`):** `SpotikScanner.scanAndApply` одной транзакцией:
   - обход `library_root` (dot-каталоги/trash вне корня игнорируются), чтение тегов (ISRC, title, artists, album, album_artist, release_date, track_no, disc_no, duration_ms, format), sha256; кэш по `rel_path/size/mtime`;
   - `track_id`: известный по ISRC/пути/`local_tracks`/`sha256` или новый `trk_<ISRC>` / детерминированный `trk_<26 Crockford>`; дубли `track_id` — побеждает lossless/больший/лексикографически первый, остальные пропускаются с warning;
   - новый файл → `add` (`title` обязателен; пустой title не даёт `add`, файл пропускается; `source` — из манифеста или `{"type":"local"}`); существующий без локального файла → `update` только изменившихся `path/format/size_bytes/sha256/duration_ms`; непустой title; `path` валидируется;
   - известный tombstone (`known.deleted`) → файл переносится в trash (`TombstoneFile`), pending `add` отменяется, `add`/`restore` не создаётся;
   - пропавший локальный файл: первый скан → `local_tracks.state=missing`, `missing_scans=1`; удаление (`delete` в outbox) только при `missing_scans >= 2` или `>= 24 ч`; вернулся раньше — pending `delete` отменяется;
   - pending-операции coalesce: одинаковый payload не дублируется, неприятые (`attempts=0`) `add`/`update` переиспользуются, устаревший неприятый `update` отменяется;
   - в outbox пишутся `WireOp` с `op_id = "op-<device_id>-<ts>"` (монотонный HLC).
7. **Push (`pushPhase`):** pending ops, у которых `ts` в пределах future skew относительно серверного времени (`hlc.serverNowMs()`), иначе `outbox_future_skew_deferred` (операция остаётся в outbox). `OutboxPusher.push`: батчи ≤500 и ≤1 MiB, при `protocol < 2` поля v2 вырезаются (`stripV2Fields`); на `accepted + duplicates` вызывается `onAcked` → `markOutboxAcked`; `onQuarantined` → `markOutboxFailure(..., "failed")` + лог `op_quarantined`. `OutboxPusher` рекурсивно делит батч пополам на `413`, `400 too_many_ops`, `invalid_op`/`invalid_json`/`bad_request` и любой `400` на батче >1 (но не `invalid_query`), одиночную невалидную op отправляет в quarantine; `401/403` пробрасываются без ретраев; `429` обрабатывает `SpotikApi` (ожидание `Retry-After` + jitter, до 4 попыток), `5xx`/сеть — backoff. Офлайн на push → `outbox_preserved`, exit `3`, outbox остаётся.
8. **Pull + reconcile (`pullReconcilePhase`):** `SpotikSyncEngine.pull()`: `GET /v1/ops?since=cursor&limit=500` в цикле, `hlc.observe(op.ts)`, редьюсер поверх текущих треков/клоков, `store.saveOps(tracks, clocks, nextCursor)` **на каждую страницу** одной транзакцией, до `has_more=false` (или пустой страницы/отсутствия прогресса). Затем `TrashManager`: `applyRestores` (снятые tombstone → файл из trash обратно в библиотеку, `local_tracks` present), `cleanupExpired` (trash >30 дней), `applyTombstones` (новые `deleted=true` → файл в trash, `trash_index`, удаление из `local_tracks`). Лог `pull_done ops=... pages=... cursor=... trashed=... restored=... cleaned=...`.
9. **Wanted + M3U (`playlistsPhase`):** `SpotikPlaylistWriter.generate` по активным трекам: существующие локальные файлы → `liked_newest.m3u8`/`liked_oldest.m3u8` (по `added_at`, tie-break `id`), `top_2026.m3u8` (`top_rank` 1..99); отсутствующие → `missing` с причиной `missing_file`/`missing_path`/`invalid_path`; `wanted.json` (`{"version":1,"count":N,"tracks":[{id,isrc,title,artists,album,path,reason,added_at,contexts,top_rank}]}`) пишется в `state/playlists` (data `ponify/playlists`), строки `wanted` — в БД (`state=pending` для поддерживаемых `http`/`youtube`/`torrent`/`soundcloud`, иначе `needs_manual`). Плейлисты пишутся в `~/Music/Ponify/.ponify/playlists/` атомарно (tmp+fsync+rename; неизменившиеся файлы не трогаются).
10. **Опциональный fetcher:** если `auto_download` в конфиге или `--run-fetcher`: пишется `state/fetcher-snapshot.json` (`{"seq":N,"tracks":[...]}`), запускается `<fetcher> sync --snapshot <state>/fetcher-snapshot.json --library <library_root> --state <state>/fetcher-state.json [--only ...]` (таймаут 300 с; stdout/stderr построчно в лог с обрезкой строк; токены в env не пробрасываются — удаляется переменная токена). При успешном exit code выполняется второй проход: скан → push → pull/reconcile → плейлисты (`scan_after_fetch`), чтобы `update {path,format,size_bytes,sha256}` ушёл на сервер. Фетчер сам op-log не пишет.
11. **Финал:** в `sync_state` пишутся `last_sync_at`, `last_sync_duration_ms`, `cursor`, `pending_ops`, `last_error=""`; лог `sync_done cursor=... tracks=... local=... outbox=... accepted=... duplicates=... quarantined=... playlists=... duration_ms=...`. При `--watch` цикл повторяется через `interval_seconds`/`PONIFY_SYNC_INTERVAL_SECONDS`/300 с.

### 4.4. Схема SQLite Linux (`ponify.sqlite`)

- `sync_state(key PRIMARY KEY, value TEXT)` — `schema_version=2`, `cursor`, `first_sync_completed`, `hlc_last`, `hlc_offset_ms`, `device_id`, `library_root`, `last_sync_at`, `last_sync_duration_ms`, `pending_ops`, `last_error`.
- `local_tracks(rel_path PK, track_id, abs_path, size_bytes, mtime_ms, sha256, format, duration_ms, isrc, updated_at, state [present|missing], missing_scans, missing_since)`.
- `outbox_ops(op_id PK, track_id, ts_hlc, payload, created_at, sent_at, attempts, last_error, state [pending|acked|failed])`.
- `tracks(track_id PK, path, deleted, updated_ts, updated_by, isrc, title, artists_json, album, duration_ms, size_bytes, sha256, format, source_json, payload)` — `payload` хранит полный канонический `Track` (включая `album_completion`, `artwork_url`, `lyrics`).
- `field_clocks(track_id, field, ts, device_id, op_id, PK(track_id, field))` — точные/seed клоки.
- `wanted(track_id PK, rel_path, state, recipe_json, attempts, next_at, last_error)`.
- `trash_index(rel_path PK, track_id, trash_path, state, trashed_at, expires_at, restored_at)`.
- Токенов в SQLite нет.

### 4.5. Ограничения и особенности Linux

- Headless CLI не требует окна; запускается из app-image launcher (встроенная JVM), `--ponify-sync`; systemd-юнит вызывает `/usr/bin/ponify-linux` из пакета.
- Секреты: GUI — Secret Service `service=fun.r4r1ty.ponify`, `username=<device_id>`; при недоступном keyring — ошибка + fallback token-file `0600`/память. Токен не хранится в `config.json`, `ponify.sqlite`, логах или argv.
- `ponify-fetcher` — внешний Go-бинарник; Linux-клиент не качает аудио сам, а формирует `fetcher-snapshot.json`/`wanted` и запускает fetcher; после импорта файла повторный скан/ push обновляет манифест.
- v1/v2: `HealthResponse.protocolVersion` отсутствие `protocol` трактует как `1`; `OutboxPusher` вырезает поля v2 при `protocol < 2`; UI «Альбомы» на v1 без `expected_total`.
- M3U пишутся только для существующих активных локальных файлов; dot-каталог `.ponify` не сканируется как библиотека; trash строго вне корня библиотеки.

## 5. Отличия Android и Linux

| Аспект | Ponify Android | Ponify Linux |
|---|---|---|
| База | форк PixelPlayer (Kotlin/Compose, Hilt, Room, WorkManager, OkHttp) | форк Rustify (Compose Desktop + Rust core, KMP `spotik-core` JVM) |
| Локальная БД | Room `spotik_database.db` v2 (9 таблиц `spotik_*`) | SQLite `~/.local/share/ponify/ponify/ponify.sqlite` (WAL) |
| Токен | `EncryptedSharedPreferences` + Android Keystore; при Keystore-fallback — только память | Secret Service `fun.r4r1ty.ponify`; fallback/CLI token-file `~/.config/ponify/token` `0600` |
| Запуск синка | WorkManager unique work (ручной/периодический 6 ч/MediaStore/скан/foreground), единственный `SpotikLibraryMutex` | CLI `Ponify --ponify-sync` по systemd-таймеру каждые 5 мин / `--watch`, `flock` на `sync.lock` |
| Первый синк | `pullChanges`: snapshot `include_deleted=1` + replay в фазе pull; текущая реализация сканирует локальную библиотеку до pull (см. примечание в §2) | `ensureFirstSync` строго до скана и outbox |
| Replay/клоки | до 200 страниц / 50 000 ops; сверка со снимком; seeded fallback | до 200 страниц / 50 000 ops; сверка `snapshotsEqual`; seeded fallback |
| Скан библиотеки | MediaStore/локальные песни PixelPlayer, `Music/Ponify`, SAF для M3U | обход `~/Music/Ponify`, теги + sha256, `.ponify/playlists` |
| Докачка | Встроенные исполнители в APK: HTTP, YouTube, torrent; Soulseek/неизвестные → `needs_manual`; MediaStore publish | Внешний `ponify-fetcher` (qBittorrent, yt-dlp, slskd, HTTP); после импорта — рескан/push |
| M3U | SAF-папка `Music/Ponify`, `DocumentTreeM3uFolder`, абсолютные `content://`/пути | `~/Music/Ponify/.ponify/playlists/*.m3u8`, абсолютные POSIX-пути, tmp+rename |
| Статус/ошибки | `SpotikSyncStatus` (`IDLE/CHECKING/PUSHING/PULLING/APPLYING/DONE/ERROR/NEEDS_AUTH/RATE_LIMITED/NOT_CONFIGURED`), WorkManager retry ≤5 | `sync_state` (`cursor`, `last_sync_at`, `pending_ops`, `last_error`), коды выхода `0/1/2/3`, логи `[Ponify]` |
| v1/v2 | `protocol >= 2` → `album_completion` в outbox; иначе вырезается; `ignoreUnknownKeys` | `stripV2Fields` при `protocol < 2`; `album_completion` в `tracks.payload`; v1-fallback UI |
| Внешние имена | app «Ponify», `applicationId fun.r4r1ty.ponify` | app «Ponify», app-id `fun.r4r1ty.ponify`, юниты `ponify-sync.service/.timer` |

## 6. Общие ограничения и правила для обоих клиентов

- **Аудио только локально.** Сервер не принимает файлы и не отдаёт аудио; обмен — только метаданными/рецептами. Не отправляйте локальные пути вне относительного POSIX-пути библиотеки и не кладите секреты в `source`/`alt_sources`.
- **Лимиты сервера:** батч ≤500 ops и ≤1 MiB; тело >1 MiB → `413 payload_too_large`; `ts`/`deleted_at` не дальше +5 минут от серверного времени; `429` с `Retry-After` — ждать и не ретраить бесконечно; `401`/`403` — не ретраить, показывать статус авторизации.
- **Идемпотентность:** `op_id` генерируется один раз и сохраняется в outbox; повтор после обрыва безопасен (`duplicates`). Никогда не переиспользуйте `op_id` для другой операции.
- **Транзакции:** применение pull-страницы + курсор, скан-дифф + outbox, ack outbox — атомарно; иначе после сбоя возможны дубли/рассинхрон клоков.
- **Tombstone:** первый синк строго с `include_deleted=1`; известный tombstone не воскрешается автоматическим `add`/`restore`; файл переносится в `trash/` (30 дней); `restore` — только явное действие.
- **v1-fallback:** проверять `protocol`/`features` в `/healthz` до отправки `album_completion`/`artwork_url`/`lyrics`; v1-клиент обязан игнорировать неизвестные поля в ответах; отсутствующие в манифесте треки полного альбома не создавать локальным `add` — их должен импортировать сервер (`import-album-completion`).
- **Секреты:** токен — только в защищённом хранилище (Keystore / Secret Service / token-file `0600`); не логировать `Authorization`, токены, тела с секретами; в `source`/`alt_sources` запрещены ключи с `cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl`.

## 7. Ссылки на исходники

- Сервер: `server/cmd/ponify-syncd/main.go`, `server/internal/api/{server.go,ratelimit.go}`, `server/internal/protocol/{types.go,reduce.go,catalog.go,album_completion.go}`, `server/internal/store/store.go`, `server/README.md`, `server/Dockerfile`, `server/docker-compose.yml`, `server/deploy/*`.
- Контракт и векторы: `docs/API.md`, `docs/CLIENTS.md`, `docs/protocol.md`, `docs/protocol-test-vectors.json`, `docs/protocol-test-vectors-v2.json`, `docs/spec/03-DATA-AND-SYNC.md`.
- Android (внутренние пути): `app/app/src/main/java/com/pixel/player/data/spotik/api/SpotikApiService.kt`, `SpotikRepository.kt`, `SpotikReducer.kt`, `SpotikHlc.kt`, `SpotikLocalScanner.kt`, `SpotikSyncWorker.kt`, `SpotikSyncCoordinator.kt`, `SpotikAlbumCompletion.kt`, `SpotikDatabase.kt`, `SpotikEntities.kt`, `SpotikStore.kt`, `SpotikAccountStore.kt`, `SpotikPreferences.kt`, `SpotikM3uWriter.kt`, `SpotikTrash.kt`, `download/SpotikDownloadEngine.kt`, `download/SpotikDownloadWorker.kt`; UI — `presentation/spotik/*`; тесты — `app/src/test/java/com/pixel/player/data/spotik/*`, `app/src/androidTest/java/com/pixel/player/data/spotik/*`.
- Linux (внутренние пути): `app-linux/spotik-core/src/commonMain/kotlin/com/varuna/rustify/spotik/core/{Api.kt,Sync.kt,Hlc.kt,Reducer.kt,Models.kt,Validation.kt}`, `app-linux/spotik-core/src/desktopMain/kotlin/com/varuna/rustify/spotik/core/{SqliteSpotikStore.kt,SpotikScanner.kt,SpotikTrash.kt,SpotikPlaylists.kt,SpotikRuntime.kt,SpotikSyncCli.kt,SpotikConfig.kt,SpotikPaths.kt,TokenStore.kt,SyncLock.kt}`; точка входа — `app-linux/desktopApp/src/jvmMain/kotlin/com/varuna/rustify/desktop/Main.kt`; упаковка — `app-linux/packaging/systemd/ponify-sync.{service,timer}`, `app-linux/packaging/config.example.json`; тесты — `app-linux/spotik-core/src/desktopTest/kotlin/com/varuna/rustify/spotik/core/*`.
- Тесты/E2E: `scripts/e2e.sh` (`scripts/e2e_client.py`, `scripts/e2e_probe.py`, `scripts/e2e_fixtures.py`), `scripts/linux-e2e.sh`, `tools/tests/*`.
