# Единый клиент Ponify (Linux Desktop + Android)

Описание того, как **единый кроссплатформенный клиент Ponify** (`r4r1ty-tech/ponify-linux`, локально `app-linux/`, `fun.r4r1ty.ponify`) взаимодействует с сервером **`ponify-syncd 0.4.0`**. Полный контракт HTTP API — в [docs/API.md](API.md), протокол синхронизации — в [docs/protocol.md](protocol.md).

> **Важно (миграция с раздельных форков).**
> Старый раздельный Android-форк (`r4r1ty-tech/ponify-player`, `docs/ADR-0003-pixelplayer.md`) **заменён единым кроссплатформенным клиентом Ponify** (`r4r1ty-tech/ponify-linux`). Репозиторий `ponify-player` переведён в архив и сохраняется только для истории и GPL-3.0-or-later атрибуции. Обе платформы (Linux Desktop и Android) теперь используют **единый Compose Multiplatform Material 3 Expressive UI** и **единое KMP-ядро синхронизации** (`:spotik-core` — legacy internal имя модуля).

---

## 1. Архитектура единого клиента

| Слой | Общее / платформа | Ответственность |
|---|---|---|
| `:sharedUi` (Compose Multiplatform) | Общий | Адаптивный M3E UI: боковая панель (rail 232 dp) на ПК, мобильная навигация на телефоне; 6 тем + истинный `#000000` AMOLED + динамическая тема из обложки; Gem-Note; синхронные тексты `synced_lyrics` (LRC-автоскролл); экраны «Главная», «Поиск», «Медиатека», «Любимые», «Альбомы», «Синхронизация», «Ponify Connect», «Статистика», «Сейчас играет», «Настройки» |
| `:spotik-core` (KMP, legacy internal имя) | Общий | HTTP-клиент `ponify-syncd 0.4.0`, HLC/LWW-редьюсер (тест-векторы v1/v2), feature-gating по `/healthz`, офлайн-outbox, SQLite (WAL), Connect-клиент (SSE + pending fallback), offline-first буфер статистики, генератор M3U8 |
| `core_engine` (Rust) | Общий / нативный | Локальное декодирование аудио (FLAC, Ogg Opus с `pre-skip`/`end-trim`, MP3 и др.) |
| `:desktopApp` | Linux Desktop | `~/Music/Ponify`, адаптивный HiDPI-масштаб (в т.ч. niri IPC), MPRIS (`org.mpris.MediaPlayer2.fun.r4r1ty.ponify`), Secret Service keyring (fallback `~/.config/ponify/token` `0600`), CLI `--ponify-sync`, systemd-таймер, запуск `ponify-fetcher` |
| `:app` | Android | `Music/Ponify` через MediaStore, Android Keystore (`EncryptedSharedPreferences`), встроенная докачка аудио в APK (HTTP / YouTube / торренты), **UnifiedPush** (self-hosted `ntfy`) для пробуждения из сна |

---

## 2. Таблица соответствия: этап → эндпоинт API → действие клиента

| Этап | API | Поведение клиента | Локальное хранилище |
|---|---|---|---|
| Авторизация (Telegram) | `POST /v1/auth/telegram/start` → `POST /v1/auth/poll` | Показывает deep-link `t.me/...`, опрашивает до `approved` и сохраняет выданный Bearer-токен | Android Keystore / Linux Secret Service (fallback файл `0600`) |
| Авторизация (QR-пейринг) | `POST /v1/auth/pair/start` → `/approve` → `POST /v1/auth/poll` | Новое устройство показывает `qr_uri` и `pair_code`; подтверждённое устройство одобряет запрос | То же защищённое хранилище |
| Управление устройствами | `GET /v1/auth/devices`, `POST /v1/auth/devices/{id}/revoke` | Список подключённых устройств, отметка `current`, отзыв доступа | Отображается в UI, локально не кэшируется |
| Handshake | `GET /healthz` | Читает `version`, `max_seq`, `protocol`, `features` (`album_completion`, `artwork`, `lyrics`, `synced_lyrics`, `auth`, `connect`, `stats`, `auth_pair` и опционально `auth_telegram`) | `sync_state` (`protocol`, `features`, `server_max_seq`) |
| Время / HLC | `GET /v1/time` | Считает RTT/2 offset, обновляет HLC (`MaxFutureSkew = 5m`) | `sync_state` (`hlc_last`, `hlc_offset_ms`) |
| Первый синк | `GET /v1/snapshot?include_deleted=1` + `GET /v1/ops?since=0` | **До локального скана** сохраняет снимок (вместе с tombstone) и делает replay `ops` для точных per-field клоков | `tracks`, `field_clocks`, `cursor`, `initialized=1` |
| Инкрементальный pull | `GET /v1/ops?since=<cursor>&limit=500` | Применяет ops редьюсером и обновляет курсор одной транзакцией | `tracks`, `field_clocks`, `cursor` |
| Push outbox | `POST /v1/ops` (≤500 оп / ≤1 MiB) | `accepted + duplicates` → `acked`; split на `413`/`too_many_ops`/`400`; quarantine одиночного `400 invalid_op`; `Retry-After` на `429`; без ретраев на `401`/`403` | `outbox_ops` (`pending` / `acked` / `failed`) |
| Ponify Connect (realtime) | `GET /v1/connect/stream` (SSE), fallback `GET /v1/connect/pending` | Держит SSE-поток, принимает команды/переносы, переподключается с backoff | В памяти + журнал pending на сервере |
| Ponify Connect (управление) | `GET /v1/connect/devices`, `POST /v1/connect/state`, `POST /v1/connect/command`, `POST /v1/connect/transfer` | Публикует текущее состояние, управляет соседним устройством, переносит трек/очередь/позицию | UI Ponify Connect |
| Ponify Connect (события) | `POST /v1/connect/event` | Сообщает об отсутствии трека при переносе, ошибке декодирования и т.д. | UI уведомления / предложение скачать |
| Пробуждение Android | `PUT /v1/connect/push`, `DELETE /v1/connect/push` | Регистрирует/удаляет endpoint self-hosted `ntfy` + UnifiedPush; после wake забирает команды через `GET /v1/connect/pending` | Настройки устройства |
| Offline-first статистика | `POST /v1/stats/events`, `GET /v1/stats/summary`, `DELETE /v1/stats/events` | При включённой опции пишет события в локальный SQLite, отправляет батчами при сети; сводка минут по трекам/артистам/альбомам/жанрам | Локальный буфер `stats_events` в SQLite |

---

## 3. Ключевые сценарии

### 3.1. Синхронизация метаданных и `synced_lyrics` / `genres`

- Все поля v2 (`album_completion`, `artwork_url`, `lyrics`, `synced_lyrics`, `genres`) — nullable LWW-скаляры/массивы.
- В исходящие операции `POST /v1/ops` клиент включает поле только если `/healthz` объявил соответствующую feature.
- Неизвестные поля в ответах сервера игнорируются (`ignoreUnknownKeys = true`).
- `synced_lyrics` отображается с парсингом LRC (`[mm:ss.xx]`, `[mm:ss.xxx]`, несколько меток в строке, `[offset:ms]`), подсветкой активной строки по `positionMs` и автоскроллом; при отсутствии — fallback на plain `lyrics`, `.lrc` рядом или встроенный тег.
- `genres` (`[]string` с `json:"genres,omitempty"` — при пустом значении/`nil` опускается в снимке; `maxItems=16`, `maxLen=64` байт) используется в фильтрации медиатеки и агрегации статистики по жанрам. Отдельного флага `"genres"` в `/healthz` нет.

### 3.2. Ponify Connect и отсутствующий трек

1. Источник (например, ПК) запрашивает `GET /v1/connect/devices` и отправляет `POST /v1/connect/transfer` с `target_device_id`, `track_id`, `position_ms`, `is_playing`, `queue_track_ids`, `queue_index`, `shuffle`, `repeat_mode`.
2. Если целевой клиент (например, Android) подключён по SSE (`GET /v1/connect/stream`), событие `transfer` приходит сразу.
3. Если Android спит, сервер ставит команду в `pending` и отправляет wake-сигнал через **self-hosted `ntfy` + UnifiedPush** (`{"type":"ponify_connect_wake","cmd_id","from_device_id","command_type"}`). Приложение просыпается и вызывает `GET /v1/connect/pending`.
4. Целевой клиент проверяет наличие `track_id` локально:
   - если файл есть — начинает воспроизведение с `position_ms`;
   - если файла **нет** — **пропускает его на следующий доступный трек** в очереди, отправляет `POST /v1/connect/event` (`type: "track_missing"`, `track_id`, `skipped_to_track_id`) и показывает предложение скачать отсутствующий трек (встроенным загрузчиком на Android или через `ponify-fetcher` на Linux).

### 3.3. Опциональная offline-first статистика

- Пользователь может **выключить сбор статистики** одной настройкой — при этом события не пишутся ни локально, ни на сервер.
- При включённой настройке завершённые/длительные сегменты прослушивания сохраняются в локальную таблицу SQLite (работает полностью офлайн).
- При появлении сети фоновый воркер отправляет накопленный буфер батчами на `POST /v1/stats/events` и удаляет подтверждённые записи по `event_id`.
- Экран «Статистика» запрашивает `GET /v1/stats/summary` (периоды, минуты и число прослушиваний по трекам, артистам, альбомам и жанрам `genres`).
- Кнопка «Очистить статистику» вызывает `DELETE /v1/stats/events` и чистит локальный буфер.

### 3.4. Отличия платформ в едином клиенте

| Аспект | Linux Desktop (`:desktopApp`) | Android (`:app`) |
|---|---|---|
| Библиотека | `~/Music/Ponify` | `Music/Ponify` (MediaStore) |
| Секреты | Secret Service (`fun.r4r1ty.ponify`) / `~/.config/ponify/token` `0600` | Android Keystore (`EncryptedSharedPreferences`) |
| Фоновый синк | Headless CLI `--ponify-sync` + user-systemd таймер | WorkManager |
| Пробуждение Connect | Постоянный SSE в запущенном окне / pending при старте | SSE в foreground + **self-hosted `ntfy` + UnifiedPush** |
| Докачка аудио | Внешний `ponify-fetcher` (qBittorrent / yt-dlp / HTTP / Soulseek) | Встроенный загрузчик в APK (HTTP / YouTube / торренты; Soulseek — `needs_manual`) |
| M3U8 | `~/Music/Ponify/.ponify/playlists/*.m3u8` | Выбранная через SAF папка |
| Системная интеграция | MPRIS, HiDPI / niri IPC, `matugen` | Media3, уведомления плеера, динамическая палитра |

---

## 4. Общие правила безопасности и надёжности

- Аудиофайлы, обложки и токены никогда не отправляются на `ponify-syncd`.
- `op_id` генерируется один раз и сохраняется в outbox; повтор безопасен (`duplicates`).
- Первый синк строго `GET /v1/snapshot?include_deleted=1` + replay `GET /v1/ops?since=0` **до** локального сканирования.
- `trash/` всегда вне корня сканируемой библиотеки (30 дней); tombstone не воскрешается автоматически.
- В push-уведомлениях `ntfy`/UnifiedPush не передаются Bearer-токены и приватные метаданные.
- URL сервера валидируется: незашифрованный `http` разрешён только для loopback (`localhost`, `127.0.0.1`, `[::1]`) или явного debug-флага.

---

## 5. Архивный legacy Android-клиент (`r4r1ty-tech/ponify-player`)

Отдельный репозиторий `r4r1ty-tech/ponify-player` (локально `app/`) больше не получает новых функций и **не участвует в Ponify Connect, UnifiedPush, Telegram/QR-авторизации и статистике `0.4.0`**. Он сохранён исключительно как исторический архив этапа до объединения платформ (GPL-3.0-or-later).
