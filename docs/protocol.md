# Ponify sync protocol (`ponify-syncd` v1/v2, 0.4.0)

Дата обновления: 2026-12-30. Источник истины по манифесту медиатеки, авторизации, Ponify Connect и статистике — сервер `ponify-syncd` (Go + SQLite). Аудио на сервере не хранится: только журнал операций (`ops`), материализованный снимок, сессии устройств, буфер Connect и опциональная статистика.

Версия сервера `0.4.0` реализует протокол **v2** (`ProtocolVersion = 2`, `ProtocolFeatures = ["album_completion","artwork","lyrics","synced_lyrics"]`; в `GET /healthz` сервер дописывает `"auth"`, `"connect"`, `"stats"`, `"auth_pair"` и при настроенном боте `"auth_telegram"`; отдельной feature `"genres"` нет); все v1-запросы и ответы совместимы. Детали v2 — §10 (`album_completion`), §11 (`artwork_url`, `lyrics`, `synced_lyrics`, `genres`), §12 (Auth 0.4.0), §13 (Ponify Connect и UnifiedPush), §14 (offline-first статистика).

Связанные документы: `ARCHITECTURE.md`, `docs/protocol-test-vectors.json` (тест-векторы v1), `docs/protocol-test-vectors-v2.json` (тест-векторы v2), `server/README.md`, `docs/API.md`, `docs/CLIENTS.md`.

## 1. Транспорт, адрес и безопасность

- Сервер слушает `127.0.0.1:8787` (по умолчанию); публикация — по HTTPS через reverse proxy (Caddy/nginx) либо через Tailscale. Публичный endpoint защищён Bearer-авторизацией и rate limiter'ом (раздел 6.6).
- Авторизация: заголовок `Authorization: Bearer <token>` для всех `/v1/*`, кроме `GET /healthz` и `GET /v1/time`.
- Токены выдаёт `ponify-syncd token add <device_id>` (32 случайных байта, base64url, печатается один раз). В БД хранится только `sha256(token)` в hex; сравнение — constant-time.
- `device_id` операции всегда берётся из токена. Если клиент прислал `device_id` в теле и он не совпал с токеном — `403 device_mismatch`.
- Отозванный токен — `403 token_revoked`, неизвестный/битый — `401 unauthorized`.
- Токены не логируются и не должны попадать в манифест. В `source`/`alt_sources` запрещены ключи, содержащие `cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl`.
- Лимиты: тело `POST /v1/ops` ≤ 1 MiB (1048576 байт), батч ≤ 500 операций; таймауты HTTP-сервера: ReadHeader 5s, Read/Write 15s, Idle 60s.

## 2. Время и HLC

- Формат `ts` и `deleted_at`: `YYYY-MM-DDTHH:MM:SS.mmmZ` — UTC, миллисекунды, ровно 24 символа (`2026-12-29T12:00:00.123Z`). Строки такого формата сравниваются лексикографически.
- `GET /v1/time` возвращает серверное время: `{"time":"2026-12-29T12:00:00.123Z","unix_ms":1798545600123}`. Авторизация не требуется.
- Клиент синхронизирует часы по `/v1/time` и ведёт HLC: `next_ts = max(now_utc, last_ts + 1 ms)`. Если `last_ts` пуст — просто `now_utc` с точностью до мс.
- Защита от «отравления будущим»: `ts` и `deleted_at` в `POST /v1/ops` не могут превышать серверное UTC-время более чем на **5 минут** (`protocol.MaxFutureSkew = 5m`). Проверка выполняется в HTTP-слое (`internal/api`) при приёме операции; редьюсер и импорт каталога её не применяют. Прошлые метки разрешены (офлайн-outbox может прийти позже); нарушение — `400 invalid_op`. Импорт каталога ставит всем операциям один общий `ts = max(now, max(ts прошлых catalog-операций) + 1ms)` без клампа: при legacy future catalog-операциях импорт сохраняет монотонность (предупреждение `catalog_last_ts_future` в лог), поэтому изменённая строка побеждает старую по `ts`; сама такая операция может лежать впереди окна `MaxFutureSkew`, но окно проверяется только в HTTP-слое.
- `GET /v1/time` не является частью op-log и не меняет `seq`.

## 3. Модель трека (канонический снимок)

Каждый трек в снимке содержит все поля (незаданные — `null`, пустые списки — `[]`, `ids` — `{}`):

| Поле | Тип | Примечание |
|---|---|---|
| `id` | string | `trk_<ISRC>` или `trk_<ulid>`; `^trk_[A-Za-z0-9_-]{1,64}$` |
| `isrc` | string\|null | 12 заглавных букв/цифр |
| `title` | string\|null | обязателен в `add` (непустой) |
| `artists` | string[] | |
| `album`, `album_artist`, `label` | string\|null | |
| `release_date` | string\|null | свободная строка ≤32 |
| `duration_ms` | int\|null | 0..86400000 |
| `track_no`, `disc_no` | int\|null | 0..10000 |
| `path` | string\|null | POSIX-относительный путь от корня библиотеки |
| `format` | string\|null | например `flac`, `opus` |
| `size_bytes` | int\|null | ≥0 |
| `sha256` | string\|null | 64 lowercase hex |
| `source` | object\|null | рецепт скачивания, обязательное `type: string` |
| `alt_sources` | object[] | альтернативные рецепты, у каждого `type: string` |
| `ids` | object | string → string\|null (например `spotify_track_id`, `deezer_id`, `musicbrainz_recording_id`; импорт каталога также пишет `spotify_uri`) |
| `contexts` | string[] | например `["liked","top2026"]`; сортируется/дедуплицируется |
| `top_rank` | int\|null | 1..1000000 |
| `added_at` | string\|null | RFC3339 (в каталоге без миллисекунд) |
| `aliases` | alias[] | см. ниже; слияние по `spotify_uri` |
| `album_completion` | object\|null | протокол v2 (§10): `{album, album_artist, complete, expected_total, expected_track_ids}`; `null` — не задано/очищено; всегда присутствует в снимке |
| `artwork_url` | string\|null | протокол v2/features `artwork` (§11): URL обложки (`http`/`https`, ≤2048 байт, без userinfo); `null` — не задано/очищено; всегда присутствует в снимке |
| `lyrics` | string\|null | протокол v2/features `lyrics` (§11): текст песни (UTF-8 ≤65536 байт, управляющие символы кроме `\n`/`\r`/`\t` запрещены); `null` — не задано/очищено; всегда присутствует в снимке |
| `synced_lyrics` | string\|null | протокол v2/features `synced_lyrics` (§11): синхронизированный текст в формате LRC с временными метками (валидация как у `lyrics`: UTF-8 ≤65536 байт, управляющие символы кроме `\n`/`\r`/`\t` запрещены; строгий LRC-синтаксис не требуется); `null` — не задано/очищено; всегда присутствует в снимке |
| `genres` | string[] (omitempty) | протокол v2 (`0.4.0`, §11.4): `json:"genres,omitempty"` — при пустом значении/`nil` опускается из JSON снимка; пустой `[]` отдельно от `null` не сохраняется. `maxItems=16`, `maxLen=64` байт UTF-8, `sort` + dedup без `TrimSpace`/NFC |
| `deleted` | bool | tombstone |
| `deleted_at` | string\|null | HLC-время удаления |
| `updated_at` | string | `ts` операции с максимальным `(ts, device_id, op_id)` по треку |
| `updated_by` | string | `device_id` той же операции |

Alias:

```json
{
  "spotify_uri": "spotify:track:...",
  "spotify_track_id": "..." ,
  "title": "...",
  "artists": ["..."],
  "album": "...",
  "duration_ms": 180000,
  "contexts": ["liked", "top2026"],
  "top_rank": null
}
```

Канонический вид alias (в снимке и при сравнении): всегда присутствуют все 8 ключей; `spotify_uri` обязателен (`spotify:` префикс, непустой); `spotify_track_id`, `title`, `album`, `duration_ms`, `top_rank` — `null` если не заданы; `artists` и `contexts` — массивы (пустой `[]`, не `null`), `contexts` отсортированы и дедуплицированы.

Правило для одинакового `spotify_uri` внутри одной операции: записи `aliases[]` с одним `spotify_uri` **сливаются в порядке следования в массиве**: не-null скалярные поля (`spotify_track_id`, `title`, `album`, `duration_ms`, `top_rank`) и непустой массив `artists` из более поздней записи перезаписывают ранние; пустая строка — это обычное значение (не `null`) и перезаписывает предыдущее, а пустой `artists: []` — нет. `contexts` объединяются (union) и сортируются. После слияния массив сортируется по `spotify_uri` (лексикографически, байты UTF-8); дублей `spotify_uri` в результате нет. Максимум 100 записей в `aliases[]` одной операции.

Валидация `path`: непустой UTF-8 ≤1024 байт в Unicode NFC; относительный POSIX-путь без ведущего `/`, без `\`, без NUL, без управляющих символов (`< 0x20`) и `DEL` (`0x7f`); сегменты не пустые, не `.` и не `..`, каждый ≤255 байт. Не-NFC пути отклоняются `400 invalid_op`.

## 4. Операции и `set`

Операция:

```json
{
  "op_id": "op-uuid-or-monotonic-id",
  "device_id": "linux-laptop",
  "track_id": "trk_RUUM72100689",
  "ts": "2026-12-29T12:00:00.123Z",
  "set": {"add": {"title": "Но уже", "artists": ["LILDRUGHILL"]}}
}
```

- `op_id`: `^[A-Za-z0-9_.:-]{1,128}$`, глобально уникален (идемпотентность по `op_id`).
- `device_id` в запросе опционален; если указан — обязан совпадать с токеном.
- `track_id`: `^trk_[A-Za-z0-9_-]{1,64}$`.
- `ts`: строгий HLC-формат из раздела 2.
- `set` — ровно одна из четырёх форм:

| Форма | Пример | Семантика |
|---|---|---|
| `add` | `{"add":{"title":"...", "artists":[...], ...}}` | Создаёт/обновляет переданные поля; ставит `deleted=false`, `deleted_at=null`. Обязателен непустой `title`. |
| `update` | `{"update":{"path":"...","sha256":"..."}}` | Обновляет только переданные поля; не трогает `deleted`. Непустой объект. |
| `delete` | `{"deleted":true}` или `{"deleted":true,"deleted_at":"...Z"}` | Tombstone: `deleted=true`, `deleted_at` = указанный или `ts` операции. `deleted` обязан быть `true`. |
| `restore` | `{"restore":true}` | Снимает tombstone: `deleted=false`, `deleted_at=null`. |

Допустимые поля `add`/`update`: все поля модели трека, кроме `id`, `deleted`, `deleted_at`, `updated_at`, `updated_by`. Неизвестные поля и ключи в `set`/алиасах/операции отклоняются `400 invalid_op`/`invalid_json`. Значения `null` допускаются для `top_rank`, nullable-полей alias и (протокол v2) для полей `album_completion`, `artwork_url`, `lyrics`, `synced_lyrics` (очистка по LWW); остальные типы проверяются строго.

Канонизация при сохранении: `contexts` сортируются и дедуплицируются; `aliases` — дубли по `spotify_uri` сливаются по правилу из §3 (поздние не-null скаляры и непустые `artists` побеждают, `contexts` — union+sort), итоговый массив сортируется по `spotify_uri`; `alt_sources` дедуплицируются и сортируются по каноническому JSON; `album_completion.expected_track_ids` (v2) сортируются и дедуплицируются, ключи объекта идут в фиксированном порядке `album`, `album_artist`, `complete`, `expected_total`, `expected_track_ids`; `artwork_url`, `lyrics` и `synced_lyrics` сохраняются как есть (без переписывания URL/текста и временных меток). `set` в ответах `GET /v1/ops` — в каноническом виде.

## 5. Редьюсер и разрешение конфликтов

Редьюсер детерминирован и **не зависит от порядка применения операций** (важен только `seq` для доставки).

- Для каждого скалярного поля трека хранится тройка-победитель; новое значение применяется, если `(ts, device_id, op_id)` строго больше текущей (лексикографическое сравнение `ts`, затем `device_id`, затем `op_id`). Конфликт разрешается **по каждому полю отдельно**: более старая операция может выиграть по полю, которое более новые не меняли.
- `add` пишет переданные поля, а также `deleted=false` и `deleted_at=null` со своей тройкой. `restore` пишет `deleted=false`, `deleted_at=null`. `delete` пишет `deleted=true` и `deleted_at` (указанный или `ts`).
- `aliases` сливаются: ключ — `spotify_uri`. Дубликаты внутри одной операции сначала сливаются по правилу из раздела 3; между операциями скалярные поля алиаса (`spotify_track_id`, `title`, `artists`, `album`, `duration_ms`, `top_rank`) обновляются по той же тройке; отсутствующее/`null` значение не затирает существующее; `contexts` объединяются (union) и сортируются. Итоговый список алиасов сортируется по `spotify_uri`.
- `alt_sources` объединяются как множество по каноническому JSON и сортируются по нему; дубликаты схлопываются.
- `artwork_url`, `lyrics` и `synced_lyrics` — обычные скалярные LWW-поля по тройке `(ts, device_id, op_id)`: новое значение (строка или `null`) перекрывает старое, `null` очищает поле; `delete`/`restore` их не трогают. Поля независимы друг от друга (`lyrics` и `synced_lyrics` обновляются раздельно).
- `updated_at` = `ts` максимальной тройки среди всех операций трека, `updated_by` = `device_id` этой тройки.
- Снимок: `tracks` отсортированы по `id`; `seq` — максимальный `seq` операций (0, если журнал пуст). Снимок включает все состояния (включая tombstone) на уровне редьюсера; HTTP `GET /v1/snapshot` по умолчанию отфильтровывает `deleted=true` (см. `include_deleted`).

Машиночитаемая спецификация: `docs/protocol-test-vectors.json` (v1, 8 кейсов, не меняется) и `docs/protocol-test-vectors-v2.json` (v2, `version: 2`, `album_completion`; ожидаемый снимок — полный Track, включая `"album_completion": null`).

```json
{
  "version": 1,
  "cases": [
    {
      "name": "restore_after_delete",
      "ops": [{"seq":1,"op_id":"...","device_id":"...","track_id":"...","ts":"...","set":{...}}],
      "expected_snapshot": {"seq": 3, "tracks": [ /* полный канонический Track */ ]}
    }
  ]
}
```

Тест-векторы обязательны для **Go-сервера** (`go test ./...`) и **Kotlin/JVM-клиента** (Android PixelPlayer + Linux-форк: JVM-тесты и Android-таргет); оба обязаны для каждого кейса получить ровно `expected_snapshot` (сравнение по значению JSON, порядок ключей не важен) и совпадать по каноническому JSON (`contexts`, `aliases`, `alt_sources`). Rust-редьюсер (отдельный Rust-модуль Linux-форка, например в его `core_engine`, если Linux-форк выберет Rust-путь) остаётся резервным и тоже обязан проходить те же векторы (`cargo test --locked`); привязки к `native/linthra_core` нет. В основном (Kotlin) плане Dart-редьюсера нет — Dart-слой только UI/тонкий контроллер; если выбран Looper (Dart-форк), его Dart-редьюсер обязан проходить те же векторы. Кейсы: `add_creates_track`, `field_lww_by_ts`, `tie_break_device_then_op_id`, `delete_tombstone`, `restore_after_delete`, `merge_aliases_and_alt_sources`, `add_after_delete_resurrects`, `merge_duplicate_alias_in_one_op`.

## 6. HTTP API

Все ответы — `application/json; charset=utf-8`. Bearer-токен требуется для всех `/v1/*`, кроме `GET /v1/time`; `GET /healthz` вне `/v1` и тоже без авторизации. Ошибки:

```json
{"error":{"code":"invalid_op","message":"ops[0]: add requires non-empty title"}}
```

| Код | HTTP | Когда |
|---|---|---|
| `unauthorized` | 401 | нет/неверный заголовок или неизвестный токен |
| `token_revoked` | 403 | токен устройства отозван |
| `device_mismatch` | 403 | `device_id` в теле не совпал с токеном |
| `invalid_json` | 400 | битый JSON, лишние/неизвестные поля батча |
| `bad_request` | 400 | ошибка чтения тела |
| `empty_batch` | 400 | `ops` пуст/отсутствует |
| `too_many_ops` | 400 | >500 операций |
| `invalid_op` | 400 | невалидная операция/`set`/поле/путь/секретный ключ |
| `invalid_query` | 400 | неверные `since`, `limit`, `include_deleted` |
| `payload_too_large` | 413 | тело >1 MiB |
| `rate_limited` | 429 | превышен rate limit (см. 6.6); есть `Retry-After` |
| `method_not_allowed` | 405 | неподдерживаемый метод |
| `not_found` | 404 | неизвестный путь |
| `internal_error` | 500 | ошибка БД/внутренняя |

### 6.1. `GET /healthz` (без авторизации)

```json
{"status":"ok","version":"0.4.0","max_seq":1745,"protocol":2,"features":["album_completion","artwork","lyrics","synced_lyrics","auth","connect","stats","auth_telegram","auth_pair"]}
```

`protocol` — целая версия протокола (у v1 поля нет; клиент трактует отсутствие как `1`). Константа `ProtocolFeatures` содержит `["album_completion","artwork","lyrics","synced_lyrics"]` (без `"genres"`); `handleHealth` дописывает `"auth"`, `"connect"`, `"stats"`, `"auth_pair"` и, если Telegram-бот настроен, `"auth_telegram"`. Клиент обязан проверять `protocol >= 2` и/или наличие соответствующей feature до обращения к новым эндпоинтам.

### 6.2. `GET /v1/time` (без авторизации)

`{"time":"2026-12-29T12:00:00.123Z","unix_ms":1798545600123}`

### 6.3. `POST /v1/ops`

Запрос: `{"ops":[ <op>, ... ]}` (1..500 оп, тело ≤1 MiB). Ответ 200:

```json
{"accepted":["op-1","op-2"],"duplicates":["op-old"],"max_seq":12}
```

- Операции с уже существующим `op_id` попадают в `duplicates` и не меняют журнал (идемпотентно; содержимое существующей операции не перезаписывается).
- Батч валидируется целиком до записи; при ошибке валидации не записывается ничего.
- Запись батча атомарна (одна SQLite-транзакция).

### 6.4. `GET /v1/ops?since=<seq>&limit=<n>`

- `since` ≥ 0, по умолчанию 0; возвращаются операции с `seq > since`, по возрастанию `seq`.
- `limit` 1..500, по умолчанию 500.
- Ответ:

```json
{
  "ops": [
    {"seq":1,"op_id":"op-1","device_id":"laptop","track_id":"trk_...","ts":"...","set":{"add":{...}},"received_at":"..."}
  ],
  "next_seq": 1,
  "has_more": false
}
```

`next_seq` — `seq` последней возвращённой операции (или `since`, если операций нет). Клиент сохраняет `next_seq` как курсор в одной транзакции с применением операций.

### 6.5. `GET /v1/snapshot` и `GET /v1/tracks`

Параметр `include_deleted=0|1` (по умолчанию 0; синонимы `false`/`true`). Ответ:

```json
{"seq": 1745, "tracks": [ /* канонические Track, отсортированы по id */ ]}
```

`seq` — максимальный `seq` журнала на момент чтения (консистентно в одной read-транзакции). Материализованный снимок кэшируется в памяти сервера по `max_seq` и пересчитывается только при появлении новых операций; семантика ответа от этого не меняется. `GET /v1/tracks` — синоним для отладки. **Первый синк: `GET /v1/snapshot?include_deleted=1` → курсор `seq` (вместе с tombstone-записями), далее `GET /v1/ops?since=<seq>`.** Без `include_deleted=1` новый клиент с локальными файлами не увидит tombstone удалённого трека и при скане сгенерирует локальный `add`, воскресив удалённый трек; клиент обязан хранить tombstone из снимка и **не создавать автоматический `add` для известного tombstone** (только явный пользовательский `restore`). Tombstone в снимок по умолчанию (`include_deleted=0`) не входит — это удобно для отладки, но не для первичного синка клиента.

### 6.6. Rate limiting и доверенные прокси

In-memory token bucket (без внешних зависимостей), два независимых лимитера:

| Поток | Ключ | Дефолт | Что учитывается |
|---|---|---|---|
| Неавторизованный | IP клиента | 60 req/min, burst 20 | `GET /healthz`, `GET /v1/time`, запросы без/с неверным/отозванным токеном, неизвестные пути и 405 |
| Авторизованный | `device_id` (из токена) | 300 req/min, burst 60 | успешно авторизованные `/v1/ops`, `/v1/snapshot`, `/v1/tracks` |

Каждый bucket пополняется непрерывно со скоростью `per_min / 60` токенов/с, максимум `burst`. При превышении — `429`:

```json
{"error":{"code":"rate_limited","message":"too many requests, retry later"}}
```

Заголовки: `Retry-After` (целые секунды до следующего токена, ≥1), `X-RateLimit-Limit` (лимит req/min), `X-RateLimit-Remaining: 0`. При превышении IP-лимита на запросе с неверным токеном ответ `429 rate_limited` важнее `401`/`403` (защита от перебора). Успешный ответ не обязан содержать `X-RateLimit-*` (опционально). Событие пишется в лог как `{"msg":"rate_limited","scope":"ip|device","client_ip":...,"device_id":...,"retry_after_s":...}` без токенов.

**Поведение клиента при `429`:** клиент обязан уважать `Retry-After` (ждать не меньше указанного числа секунд + небольшой jitter, без немедленного повторного цикла), не ретраить бесконечно и показывать статус в UI; `429` обрабатывается раньше `401`/`403` (на неавторизованном bucket он может прийти даже с неверным токеном). Неавторизованный bucket (`60 req/min`, burst `20`) общий для `GET /healthz`, `GET /v1/time` и запросов с неверным/отозванным токеном — не дёргать `/healthz` и `/v1/time` в цикле. Авторизованный bucket — `300 req/min`, burst `60` на `device_id`.

**Определение IP и `X-Forwarded-For`:**

- `X-Forwarded-For` учитывается **только** если непосредственный peer (`RemoteAddr`) входит в список доверенных прокси; иначе заголовок полностью игнорируется и используется `RemoteAddr` (спуфинг XFF с недоверенного адреса не работает).
- При доверенном peer цепочка `X-Forwarded-For` (включая несколько заголовков) разбирается **справа налево**: доверенные прокси пропускаются, первый валидный недоверенный IP — клиент. Так спуфинг слева (`1.2.3.4, real_client`, где `real_client` дописал наш прокси) не создаёт новый bucket. Невалидные элементы пропускаются; если недоверенных hop'ов нет — fallback на `RemoteAddr`.
- По умолчанию доверенные прокси: loopback `127.0.0.1/32,::1/128` (Caddy/nginx на том же хосте). Если reverse proxy на другом адресе — добавить его IP/CIDR в `--trusted-proxies`; `none` — не доверять никому. IPv4-mapped CIDR (`::ffff:10.0.0.0/104`) нормализуются к IPv4 (`10.0.0.0/8`).
- **Предупреждения по XFF:** никогда не включайте в `trusted-proxies` клиентские сети/публичные диапазоны — иначе клиент сможет подставить себе любой IP; при доверии loopback любой локальный процесс на сервере может подставить `X-Forwarded-For` (поэтому сервис слушает только loopback и порт наружу не открыт); если reverse proxy не передаёт `X-Forwarded-For`, все клиенты схлопнутся в один bucket `127.0.0.1` (общий лимит 60 req/min на всех).

**Конфигурация (флаги CLI / env):**

| Флаг | Env | Дефолт |
|---|---|---|
| `--rate-limit-unauth-per-min` | `PONIFY_RATE_LIMIT_UNAUTH_PER_MIN` | `60` |
| `--rate-limit-device-per-min` | `PONIFY_RATE_LIMIT_DEVICE_PER_MIN` | `300` |
| `--rate-limit-unauth-burst` | `PONIFY_RATE_LIMIT_UNAUTH_BURST` | `20` |
| `--rate-limit-device-burst` | `PONIFY_RATE_LIMIT_DEVICE_BURST` | `60` |
| `--rate-limit-burst` | `PONIFY_RATE_LIMIT_BURST` | задаёт burst для обоих потоков (переопределяется отдельными флагами) |
| `--trusted-proxies` (алиас `--trust-proxy`) | `PONIFY_TRUSTED_PROXIES` | `127.0.0.1/32,::1/128` (`none` — пусто) |

`0` в `*-per-min` полностью отключает соответствующий лимитер (удобно для тестов). Отрицательные значения `per-min`/burst отклоняются CLI-валидацией (`serve` не стартует с ошибкой). `burst = 0` трактуется как `1` (в `api.Options` любое `burst ≤ 0` → `1`).

**Память и eviction:** не более 10 000 bucket'ов на каждый лимитер. Лениво (при обращении) раз в минуту удаляются bucket'ы, неактивные >10 минут; при достижении жёсткого лимита вытесняются самые старые по `touched` (LRU; при равенстве — по ключу), ~10% записей за вызов (амортизированно, предсказуемо). Это ограничивает память немногими мегабайтами и укладывается в `MemoryMax=128M`.

## 7. Импорт каталога (`import-catalog`)

`ponify-syncd import-catalog catalog.jsonl [--db PATH]` читает JSONL (1745 строк), валидирует каждую строку тем же валидатором и создаёт по одной `add`-операции на трек:

- `ISRC` нормализуется: `strings.TrimSpace` + верхний регистр; после нормализации `id` обязан быть `trk_<ISRC>`, иначе ошибка с номером строки и полем `id`; пустые `artists`/`contexts`/`aliases` инициализируются как `[]`;
- `device_id = "catalog"`, `track_id = row.id`;
- `op_id = "catalog:<track_id>:<sha256(canonical set)[:16]>"` — детерминированный; повторный импорт неизменённого каталога даёт `duplicates: 1745, accepted: 0`;
- `ts` — единый для всего импорта `max(now_utc, max(ts прошлых catalog-операций) + 1 ms)` без клампа; монотонен относительно прошлых `catalog`-операций, поэтому при изменённой строке новый `op_id` и этот `ts` больше прошлой catalog-операции по `ts`. Если прошлые catalog-операции были в будущем (legacy), импорт логирует `catalog_last_ts_future` и сохраняет `last+1ms`; окно `MaxFutureSkew` к импорту не применяется (только к HTTP `POST /v1/ops`);
- маппинг: `isrc,title,artists,album,release_date,duration_ms,label,added_at,contexts,top_rank` → одноимённые поля; `spotify_track_id` и `spotify_uri` → `ids`; `aliases[]` (элементы `track_uri/spotify_track_id/title/artists/album/duration_ms/context`) → канонические `aliases[]` с `spotify_uri` и `contexts:[context]`; необязательные `artwork_url` (null или валидный http(s) URL), `lyrics` (строка ≤65536 байт или null) и `synced_lyrics` (LRC-строка ≤65536 байт или null) валидируются; в `add` попадает только non-null значение (null/отсутствие опускаются);
- ошибки валидации содержат номер строки, `track_id` и имя поля (`line N (trk_...): field ...`); строка с двумя JSON-объектами отклоняется (`trailing data`).

Фактическое покрытие `catalog.jsonl` (проверено импортом): 1745 треков, 1745 уникальных ISRC, 168 записей `aliases` у 151 трека, 99 `top_rank`, контексты `liked` 1743 и `top2026` 99. Исходный CSV: 1913 строк (1814 строк Liked + 99 Top), 1745 уникальных ISRC, 70 CSV-групп дублей (71 лишняя строка в лайках); в готовом `catalog.jsonl` дубли уже свёрнуты в `aliases` и `contexts` — 168 записей `aliases` у 151 трека.

`import-catalog` остаётся строго v1, но с 0.3.0 принимает необязательные `artwork_url` и `lyrics`, а с 0.3.1 — также `synced_lyrics` (см. §11): поля `album_artist`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source`, `alt_sources`, `album_completion` и `trk_<ULID>` по-прежнему отклоняются (ошибка с номером строки). Для v2-данных — команда `import-album-completion`.

### 7.1. Импорт album completion (`import-album-completion`)

`ponify-syncd import-album-completion album-completion.jsonl [--db PATH]` читает JSONL операций (стройный `DecodeStrict`, неизвестные поля и trailing data запрещены). Каждая строка:

```json
{"track_id":"trk_...","set":{"add":{...}}}
{"track_id":"trk_...","set":{"update":{"album_completion":{...},"album_artist":"..."}}}
```

- Разрешены только `add` и `update`; `delete`/`restore` — ошибка с номером строки и `track_id`.
- `add` с `isrc`: `isrc` нормализуется `TrimSpace` + верхний регистр и валидируется (12 заглавных букв/цифр), `track_id` обязан быть `trk_<isrc>`; явный `"isrc": null` в `add` запрещён (поле опускается). `add` без `isrc` требует `track_id` вида `^trk_[0-9A-HJKMNP-TV-Z]{26}$` (ULID-подобный Crockford base32, 26 заглавных символов).
- `update` требует валидный `trk_*` и непустой набор полей; допустимы все поля модели, включая `album_completion` (в т.ч. `null` для очистки) и `album_artist`.
- Дубли `track_id` в одном файле — ошибка с номером строки. Весь файл валидируется до записи; ошибки формата `line N (track_id): field ...`.
- `device_id = "catalog"`, `ts` — общий для импорта `max(now, max(ts прошлых catalog-операций) + 1ms)` без клампа (та же монотонная цепочка, что у `import-catalog`; при legacy-future `catalog`-операциях пишется предупреждение `catalog_last_ts_future`).
- `op_id = "album-completion:<track_id>:<sha256(canonical set)[:16]>"` — детерминированный; повторный импорт неизменённого файла даёт `duplicates`, `accepted: 0`.
- Запись чанками ≤500 операций (транзакция на чанк). В stdout — JSON: `{"coverage":{lines,records,adds,updates},"records":N,"adds":N,"updates":N,"accepted":N,"duplicates":N,"max_seq":N}`; в лог пишется событие `album_completion_imported`.

## 8. Примеры curl

```bash
# без авторизации
curl -s http://127.0.0.1:8787/healthz
curl -s http://127.0.0.1:8787/v1/time

TOKEN='...'  # из ponify-syncd token add linux-laptop
BASE=http://127.0.0.1:8787

# добавить операцию
curl -s -X POST "$BASE/v1/ops" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"ops":[{
    "op_id":"op-20261229-0001",
    "track_id":"trk_TEST00000001",
    "ts":"2026-12-29T12:00:00.123Z",
    "set":{"add":{
      "isrc":"TEST00000001","title":"Track One","artists":["Artist A"],
      "album":"Album","duration_ms":180000,
      "path":"Artist A/Album/01 - Track One.flac","format":"flac",
      "sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "size_bytes":12345678
    }}
  }]}'

# удалить (tombstone) и восстановить
curl -s -X POST "$BASE/v1/ops" -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"ops":[{"op_id":"op-del-1","track_id":"trk_TEST00000001","ts":"2026-12-29T12:00:01.000Z","set":{"deleted":true}}]}'
curl -s -X POST "$BASE/v1/ops" -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"ops":[{"op_id":"op-res-1","track_id":"trk_TEST00000001","ts":"2026-12-29T12:00:02.000Z","set":{"restore":true}}]}'

# забрать изменения и снимок
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/v1/ops?since=0&limit=500"
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/v1/snapshot" | jq '.seq, (.tracks|length)'
```

Пример ответа на ошибку:

```bash
curl -s -X POST "$BASE/v1/ops" -H "Authorization: Bearer $TOKEN" \
  -d '{"ops":[{"op_id":"op-bad","track_id":"trk_A","ts":"2026-12-29T12:00:00.123Z","set":{"update":{"path":"../evil"}}}]}'
# {"error":{"code":"invalid_op","message":"ops[0]: path: traversal or empty segment"}}
```

## 9. Логи и наблюдаемость

Структурные JSON-строки в `stderr` (journald). На каждый HTTP-запрос: `msg:"http_request"`, `method`, `path`, `status`, `duration_ms`, `device_id`, `client_ip`, `req_bytes`, `resp_bytes`; без заголовков авторизации, токенов и тел запросов. Rate limit: `msg:"rate_limited"` (`scope`, `client_ip`, `device_id`, `retry_after_s`). События жизненного цикла: `server_started`, `server_stopping`, `server_stopped`, `token_issued`, `token_revoked`, `catalog_imported`, `album_completion_imported`, `backup_created`, `catalog_last_ts_future`.

## 10. Протокол v2: `album_completion` (реализовано в `ponify-syncd` 0.2.0; ACCEPT; в 0.3.0 сохранено)

Статус: **реализовано на сервере (T2 v2 / `import-album-completion`, версия 0.2.0) — ACCEPT**. Клиентская часть (Android/Linux: `data/spotik/` и prod `spotik-core`) реализована; контракт совместимости ниже сохраняется.

**Реализованные решения сервера v2.**
- Константы протокола: `ProtocolVersion = 2`, `ProtocolFeatures = ["album_completion","artwork","lyrics","synced_lyrics"]` (`server/internal/protocol/types.go`; `handleHealth` в `GET /healthz` дописывает `"auth"`, `"connect"`, `"stats"`, `"auth_pair"` и при настроенном боте `"auth_telegram"`, отдельного флага `"genres"` нет — см. §6.1).
- Модель: `Track.AlbumCompletion *AlbumCompletion` с тегом `json:"album_completion"` — поле **всегда присутствует** в снимке (`null`, если не задано). Структура `AlbumCompletion` имеет фиксированный порядок JSON-ключей `album`, `album_artist`, `complete`, `expected_total`, `expected_track_ids`.
- Валидация объекта `album_completion` (в `add`/`update` HTTP `POST /v1/ops` и при импорте): объект содержит **ровно 5 обязательных ключей**; неизвестные/отсутствующие ключи и неверные типы → `invalid_op`. `album` — непустая строка ≤1024 байт UTF-8 без NUL в NFC; `album_artist` — `null` или непустая строка ≤1024 байт UTF-8 без NUL в NFC (пустая строка отвергается); `complete` — строго bool; `expected_total` — целое 1..500; `expected_track_ids` — массив валидных `track_id` (не более 500 элементов), при парсинге сортируется и дедуплицируется, после чего `len == expected_total`, иначе `invalid_op`. На уровне поля `album_completion` допустим `null` (очистка).
- LWW: `album_completion` участвует в редьюсере как единый скаляр через существующий per-field механизм `(ts, device_id, op_id)`; новый объект заменяет старый целиком, `null` перекрывает объект по LWW (старый `null` не затирает новый объект). `delete`/`restore` поле не трогают; `add`/`update` с `album_completion` валидны в v2-сервере. `updated_at`/`updated_by` — как обычно.
- `import-catalog` (`server/internal/protocol/catalog.go`) остаётся строго v1 (`DecodeStrict`/`DisallowUnknownFields`): поля `album_artist`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source`, `alt_sources`, `album_completion` и `trk_<ulid>` отклоняются. Для v2-данных — команда `import-album-completion` (§7.1).
- Тест-векторы: `docs/protocol-test-vectors-v2.json` (`version: 2`, 11 кейсов: add с расширенными полями и `album_completion`, дефолт `null`, LWW-скаляр, tie-break, очистка `null` и старый `null`, `album_artist: null`, сборник, update/delete/restore, `trk_<ULID>` без ISRC, канонизация `expected_track_ids`); `docs/protocol-test-vectors.json` (v1) не изменён. Отклонение v2-полей v1-сервером покрыто Go/Python-тестами (`ParseCatalog`/`import-catalog`), отдельной секции в JSON нет.
- Пайплайн сидирования: `tools/build_album_completion.py` формирует `album-completion.jsonl` (42 альбома по умолчанию: 292 update существующих каталожных треков + 124 add недостающих; 8 аномалий Deezer `total_tracks=1` исключены по умолчанию, 444 сингла 1/1 исключены; флаги `--include-anomalies`, `--strict`, `--missing-file`, `--album-artist-overrides`, `--with-search-recipes` — см. `tools/README.md`). В репозитории лежит сгенерированный `album-completion.jsonl`.
- Миграция/откат: схема БД сервера **не меняется** (payload — JSON), у старых треков `album_completion: null`; перед обновлением — бэкап. **Откат на v1 допустим только если в журнале нет операций с `album_completion`** (v1-редьюсер отвергает неизвестное поле в сохранённых ops); для отката v1 должен работать на БД без v2-операций. Клиентская часть: Android Room `spotik_tracks.album_completion_json` (таблица `spotik_album_completion`) — сразу в схеме v1, без миграции 1→2 под поле (PM решение; в P7 добавлена таблица `spotik_downloads` → схема v2 и `MIGRATION_1_2`); Linux `spotik-core` SQLite v2 — `album_completion` в `tracks`.

Совместимость и fallback:
- Сервер v2 принимает все v1-запросы без изменений (поле `album_completion` необязательно, его отсутствие = `null`) и отдаёт v1-клиентам совместимые ответы; v1-клиенты обязаны игнорировать неизвестные поля в ответах (`album_completion` в `snapshot`/`ops`, `ignoreUnknownKeys = true` в парсере Kotlin).
- **v1-fallback (честно):** клиент v2 при старом сервере v1 (нет `protocol`/`features` в `/healthz`) **не отправляет** `album_completion` (иначе `400 invalid_op`) и не создаёт `add` для не-лайкнутых треков полного альбома; «Альбомы» строятся только по уже импортированным 1745 трекам каталога (`liked`/`top2026`), группировка `(album_artist ?: artists[0], album)`, полнота — эвристика по `contexts`/локальной `spotik_album_completion`, бейдж `expected_total` скрыт; для отсутствующих треков — «нет в манифесте»/`needs_manual`.

**Поле модели Track (v2).** Необязательное nullable-поле `album_completion` (объект; `null` допустим — очистка; в v1 `null` для прочих полей не разрешён):
```json
"album_completion": {
  "album": "glow",
  "album_artist": "LILDRUGHILL",
  "complete": true,
  "expected_total": 10,
  "expected_track_ids": ["trk_000000000001", "trk_RUUM72100689"]
}
```
Правила: `album` — непустая строка ≤1024 байт (NFC); **`album_artist` — непустая строка ≤1024 байт (NFC) или `null`** (канонический artist альбома из списка полных альбомов; **не обязан совпадать с полем трека `album_artist`**, т.к. у лайкнутых треков из `catalog.jsonl` `album_artist = null`; для сборников это канонический «Various Artists»/организатор альбома, а не `artists[0]`); `complete` — bool; `expected_total` — целое 1..500; `expected_track_ids` — массив валидных `track_id` (`^trk_[A-Za-z0-9_-]{1,64}$`), при парсинге сортируется и дедуплицируется, `len == expected_total`; канонический JSON — фиксированный порядок ключей (`album`, `album_artist`, `complete`, `expected_total`, `expected_track_ids`), `album_artist: null` — допустимое каноническое значение. Поле участвует в LWW как единый скаляр (тройка `(ts, device_id, op_id)`); одинаковый объект пишется на каждый трек альбома (включая лайкнутые и не-лайкнутые). Импортёр v2 дополнительно отправляет `update {"album_artist": "<canonical>"}` на все каталожные треки альбома (отдельные ops/поля, LWW; при `album_artist: null` поле не патчится), чтобы выровнять поле трека и группировку; клиент не должен требовать совпадения `track.album_artist` с `album_completion.album_artist`. Отдельное поле (а не только контекст) нужно, чтобы отличить реально добираемый полный альбом и знать `expected_track_ids`/`expected_total`.

**Откуда берутся не-лайкнутые треки полного альбома.** Пайплайн сидирования (`tools/build_album_completion.py` + `sources/coverage.json`/`sources/sources.jsonl`/опционально `deezer_albums_v2.json`) для выбранных полных альбомов формирует `album-completion.jsonl`: для существующих каталожных треков — `update {album_completion, album_artist}` (не трогая `contexts`/`path`/`sha256` и локальные поля), для недостающих — `add` с каноническими метаданными (`title`, `artists`, `album`, `album_artist`, `duration_ms`, `track_no`/`disc_no` из enrichment, `contexts: ["album_complete"]`, `ids` с `deezer_id`, `album_completion`; `source`/`alt_sources` — из `--missing-file` или `--with-search-recipes`, по умолчанию не выдумываются). `track_id` — `trk_<ISRC>`, если ISRC известен, иначе стабильный `trk_<ULID 26 Crockford>` из `sha256("spotik-album-missing\0"+album_artist+"\0"+album+"\0"+title_nfc_lower+"\0"+duration_s+"\0"+occurrence_index)` (только через `import-album-completion`, не через v1 `import-catalog`). `expected_total = len(unique sorted expected_track_ids)`; расхождение с `total_tracks` Deezer — предупреждение в статистике (`--strict` — ошибка). Импорт `import-album-completion` создаёт операции `add`/`update` (`device_id = "catalog"`, детерминированный `op_id`, общий монотонный `ts` с каталогом); клиент получает треки через `GET /v1/snapshot?include_deleted=1` и `GET /v1/ops` и складывает в `spotik_tracks`. На старом сервере v1 этот импорт невозможен — только уже импортированные каталогом треки.

**Клиентский UI «Альбомы» и кнопка «Докачать альбом».**
- **Группировка:** если у трека есть `album_completion` (v2) — ключ `(album_completion.album_artist ?: track.artists[0], album_completion.album)` (сборники не ломаются из-за разных `artists[0]`); иначе (v1/старые треки) — `(track.album_artist ?: track.artists[0], track.album)`; на v1 это приблизительно (сборник с разными `artists[0]` может разбиться на несколько групп — ограничение fallback). В список входят альбомы с `contexts` = `liked` и альбомы с `album_completion.complete == true` / `contexts` = `album_complete`.
- В v2 полнота = `expected_track_ids` из `album_completion`; на сервере v1 — только эвристика по уже импортированным трекам (`contexts` = `album_complete`/локальная таблица), бейдж `expected_total` не показывается; не-лайкнутые треки полных альбомов на v1 отсутствуют в манифесте.
- «Докачать альбом» перебирает все треки альбома из `spotik_tracks`: уже есть локальный файл → пропуск; есть `source`/`alt_sources` поддерживаемого типа (`http`/`youtube`/`torrent`) → `wanted.state=pending` → `SpotikDownloadWorker`; рецептов нет или тип только `soulseek`/неизвестный → `wanted.state=needs_manual` с причиной `no_source_recipe` (кнопка не уходит в бесконечный retry, показывает «нет рецепта / ручной разбор»); трек из `expected_track_ids` отсутствует в `spotik_tracks` → показать «нет в манифесте» (клиент не создаёт `add` сам — трек должен быть импортирован пайплайном сидирования `import-album-completion`); на старом сервере v1 такие треки не качаются (`needs_manual`/«нет в манифесте»).


## 11. Протокол v2: `artwork_url`, `lyrics` и `synced_lyrics` (сохранены в `ponify-syncd 0.4.0`)

Статус: **реализовано на сервере (`ponify-syncd 0.4.0`)**. `protocol` остаётся `2`; базовые `ProtocolFeatures`: `["album_completion","artwork","lyrics","synced_lyrics"]` (в `/healthz` также добавляются `"auth"`, `"connect"`, `"stats"`, `"auth_pair"` и опционально `"auth_telegram"`):
`{"status":"ok","version":"0.4.0","max_seq":N,"protocol":2,"features":["album_completion","artwork","lyrics","synced_lyrics","auth","connect","stats","auth_pair"]}`.
Старый gating сохранён: `album_completion` требует `protocol >= 2`; `artwork_url`, `lyrics` и `synced_lyrics` — соответствующих features (`artwork`, `lyrics`, `synced_lyrics`). Клиенты обязаны игнорировать неизвестные поля в ответах; v1-клиенты совместимы.

### 11.1. `artwork_url`

- Тип: `string | null`, JSON-имя `artwork_url`, nullable, в снимке присутствует всегда (`"artwork_url": null`, если не задано/очищено).
- Валидация (`validateField`): допустим `null` (очистка) или строка ≤2048 байт валидного UTF-8; запрещены NUL и управляющие символы, пробелы по краям и внутри URL; URL абсолютный, схема только `http` или `https` (регистр схемы — строчный), непустой host, **userinfo (логин/пароль) запрещён**; относительные URL и `ftp://` отклоняются `400 invalid_op` (в импорте — ошибка строки с полем `artwork_url`).
- Канонизация: сохраняется **как есть** (URL не переписывается и не нормализуется).
- LWW: обычное скалярное поле, участвует в per-field LWW по тройке `(ts, device_id, op_id)`; `null` очищает поле по LWW (более поздний `null` перекрывает старую строку, старый `null` не затирает новую строку); `delete`/`restore` поле не трогают; допустимо в `add` и `update`.
- `import-catalog`: необязательное поле `artwork_url` (null или валидный URL); в `add` включается только non-null значение; `null` и отсутствие поля опускаются (состояние `add` не меняется). Прочие ограничения v1 не ослаблены.
- `import-album-completion`: валидируется тем же `validateField` (как обычное поле модели). `tools/fetch_artwork.py` обогащает `catalog.jsonl` полем `artwork_url` (Deezer `cover_big` 500×500 с fallback `cover_xl/medium/small`, иначе iTunes Search `artworkUrl100`→`600x600bb`; кеш `sources/work/artwork_cache.json`; существующие non-null значения не перезаписываются). `tools/build_manifest.py` переносит non-null `artwork_url` в `manifest-snapshot.jsonl` и `add` payload `initial-ops`.

Пример:
```json
"artwork_url": "https://cdn-images.dzcdn.net/images/cover/9db8108d0e7477ed2861d79c24736076/500x500-000000-80-0-0.jpg"
```

### 11.2. `lyrics`

- Тип: `string | null`, JSON-имя `lyrics`, nullable, в снимке присутствует всегда (`"lyrics": null`, если не задано/очищено).
- Валидация: допустим `null` (очистка) или строка валидного UTF-8 ≤ **65536 байт** (64 KiB); запрещены NUL (`\u0000`) и управляющие символы, **кроме** `\n`, `\r`, `\t`; нестроковые значения отклоняются `400 invalid_op`. Пустая строка `""` допустима и сохраняется как пустая строка (отличается от `null` в LWW; для очистки используйте `null`).
- Канонизация: сохраняется **как есть** (без trim/нормализации окончаний строк; переводы строк не меняются).
- LWW: обычное скалярное поле по тройке `(ts, device_id, op_id)`; `null` очищает по LWW; `delete`/`restore` поле не трогают; допустимо в `add`/`update`.
- `import-catalog`: необязательное поле `lyrics` (строка или null), валидируется; в `add` включается только non-null значение (при `null` или отсутствии поле опускается). `import-album-completion`: валидируется тем же `validateField`. `tools/fetch_lyrics.py` (LRCLIB) обогащает `catalog.jsonl` полем `lyrics`; `tools/build_manifest.py` переносит non-null `lyrics` в `manifest-snapshot.jsonl` и `add` payload `initial-ops`.

Пример:
```json
"lyrics": "[Куплет]\nНе полночь, но уже голая\n..."
```

### 11.3. `synced_lyrics`

- Тип: `string | null`, JSON-имя `synced_lyrics`, nullable, в снимке присутствует всегда (`"synced_lyrics": null`, если не задано/очищено).
- Назначение: синхронизированный текст песни в формате LRC с временными метками строк (например `"[00:00.04] Не полночь, но уже голая\n[00:01.22] Что будет потом..."`), чтобы клиенты подсвечивали текущую строку по позиции воспроизведения (как в Apple Music/Spotify).
- Валидация: та же, что у `lyrics` — допустим `null` (очистка) или строка валидного UTF-8 ≤ **65536 байт** (64 KiB); запрещены NUL (`\u0000`) и управляющие символы, **кроме** `\n`, `\r`, `\t`; нестроковые значения отклоняются `400 invalid_op`. Пустая строка `""` допустима и хранится как `""` (отличается от `null`). Строгий LRC-синтаксис (теги `[mm:ss.xx]`, метаданные `[ar:...]`) **не требуется** — свободный текст допустим (клиент сам решает, как его отображать).
- Канонизация: сохраняется **как есть** (без trim/нормализации временных меток и переводов строк).
- LWW: обычное скалярное поле по тройке `(ts, device_id, op_id)`; `null` очищает по LWW (старый `null` не затирает новую строку); `delete`/`restore` поле не трогают; допустимо в `add`/`update`. Поле независимо от `lyrics`: обновление одного не меняет другое.
- `import-catalog`: необязательное поле `synced_lyrics` (строка или null), валидируется; в `add` включается только non-null значение (при `null` или отсутствии поле опускается). `import-album-completion`: валидируется тем же `validateField`. `tools/fetch_lyrics.py` (LRCLIB) сохраняет `synced_lyrics` из `sources/work/lyrics.jsonl` в `catalog.jsonl` вместе с `lyrics`; `tools/build_manifest.py` переносит non-null `synced_lyrics` в `manifest-snapshot.jsonl` и `add` payload `initial-ops`.

Пример:
```json
"synced_lyrics": "[00:00.04] Не полночь, но уже голая\n[00:01.22] Что будет потом не должно волновать"
```

Очистка: `{"update":{"synced_lyrics":null}}`.

### 11.4. `genres` (0.4.0)

- Тип: `[]string` с тегом **`json:"genres,omitempty"`** — при пустом значении/`nil` поле **опускается** из JSON снимка; пустой массив `[]` не сохраняется отдельно от `null`.
- Валидация (`parseStringList`): `maxItems = 16`, `maxLen = 64` байт UTF-8, непустые строки без NUL; при сохранении выполняется `sort.Strings` + дедупликация **без** `TrimSpace` и NFC-нормализации.
- Назначение: жанры трека для фильтрации в медиатеке и агрегации минут прослушивания по жанрам в `GET /v1/stats/summary`.
- LWW: участвует в per-field LWW как единый скаляр.
- Отдельная feature `"genres"` в `ProtocolFeatures` и `/healthz` **не** публикуется.

Пример: `"genres": ["hip-hop", "russian rap"]`.

## 12. Авторизация 0.4.0 (Telegram + QR-пейринг + устройства)

- `POST /v1/auth/telegram/start` — создаёт challenge (TTL 10 мин), возвращает `{challenge_id, poll_token, bot_username, deep_link, expires_at}`; при ненастроенном Telegram-боте возвращает **`503 telegram_auth_disabled`**.
- `POST /v1/auth/telegram/webhook` — webhook от Telegram-бота; при ненастроенном Telegram-боте возвращает **`503 telegram_auth_disabled`**.
- `POST /v1/auth/pair/start` — создаёт QR-пейринг challenge для нового устройства, возвращает `{challenge_id, poll_token, pair_code, qr_uri, expires_at}`, где `qr_uri` имеет формат `ponify://pair?c=...&code=...`.
- `POST /v1/auth/pair/approve` — Bearer-защищённый эндпоинт: уже подключённое устройство подтверждает `{challenge_id, pair_code}`.
- `POST /v1/auth/poll` — опрос `{challenge_id, poll_token}` → при одобрении выдаёт `{status: "approved", device_token, device_id, user_id}` (однократно).
- `GET /v1/auth/devices` — список устройств текущего пользователя (Bearer).
- `POST /v1/auth/devices/{id}/revoke` — отзыв устройства (Bearer).

## 13. Ponify Connect и UnifiedPush (0.4.0)

- `GET /v1/connect/stream` (Bearer, `text/event-stream`, heartbeat `: ping` каждые 25 с) — SSE-поток событий `devices_updated`, `state_updated`, `command`, `transfer` (плюс пользовательские `type` из `/v1/connect/event`).
- `GET /v1/connect/devices` (Bearer) — список устройств пользователя: `{device_id, device_name, platform, status ("online"|"sleeping"|"offline"), is_active, current, last_seen_at, playback_state}`.
- `POST /v1/connect/state` (Bearer) — публикация состояния воспроизведения: `track_id`, `title`, `artists`, `album`, `artwork_url`, `position_ms`, `duration_ms`, `is_playing`, `volume`, `shuffle`, `repeat_mode`, `queue_track_ids`, `queue_index` → `{"status":"ok","is_active"}`.
- `POST /v1/connect/command` (Bearer) — `{"target_device_id","type","payload?"}`, допустимые `type`: `play`, `pause`, `toggle`, `seek`, `next`, `prev`, `volume`, `shuffle`, `repeat`, `download_track`, `play_track` → `{"status":"delivered"|"queued_wake","cmd_id","woke_via_push"}`.
- `POST /v1/connect/transfer` (Bearer) — `{"target_device_id","track_id","position_ms","is_playing","queue_track_ids?","queue_index","shuffle","repeat_mode?"}` → `{"status":"delivered"|"queued_wake","cmd_id","woke_via_push"}`.
- `POST /v1/connect/event` (Bearer) — `{"type","track_id?","title?","skipped_to_track_id?","payload?"}` → `{"status":"ok"}` (например, `type: "track_missing"` при пропуске отсутствующего трека на следующий доступный + предложении скачать).
- `GET /v1/connect/pending` (Bearer) — `{"commands":[...]}` (TTL команд 90 с; выборка после пробуждения или при fallback без SSE).
- `PUT /v1/connect/push` (Bearer) — `{"endpoint":"https://..."}` (без `provider`, SSRF-фильтр, ≤1024 байт) → `{"status":"ok"}`.
- `DELETE /v1/connect/push` (Bearer) — `{"status":"ok"}`.

Wake-push через self-hosted `ntfy` отправляет только `{"type":"ponify_connect_wake","cmd_id","from_device_id","command_type"}` без Bearer-токена и приватных метаданных.

## 14. Опциональная offline-first статистика (0.4.0)

- `POST /v1/stats/events` (Bearer; ≤`512 KiB`, ≤`200` событий, `listened_ms` `0..86400000`) — `{"events":[{"event_id","track_id","title?","artists?","album?","genres?","started_at","listened_ms","duration_ms?","completed?","source_context?"}]}` → `{"accepted","duplicates"}`.
- `GET /v1/stats/summary` (Bearer) — query `period` (`7d` | `30d` | `365d` | `all`, default `30d`); ответ: `{"period","total_listened_ms","total_plays","top_tracks","top_artists","top_albums","top_genres","by_device"}`.
- `DELETE /v1/stats/events` (Bearer) — `{"status":"deleted","deleted":N}`.

Сбор статистики полностью опционален и отключается на клиенте одной настройкой.
