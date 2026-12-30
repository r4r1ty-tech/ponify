# 03. Данные и синхронизация (протокол v1/v2, сервер 0.4.0)

> **Дополнение 0.4.0 (2026-12-30):**
> В модель трека добавлено опциональное поле **`genres`** (`[]string`, `json:"genres,omitempty"`, `maxItems=16`, `maxLen=64` байт UTF-8). Сервер `ponify-syncd 0.4.0` публикует в `/healthz` `features`: `["album_completion","artwork","lyrics","synced_lyrics","auth","connect","stats","auth_pair"]` (и `"auth_telegram"` при настроенном боте; отдельного флага `"genres"` нет), добавляет эндпоинты авторизации (`/v1/auth/*`), **Ponify Connect** (`/v1/connect/stream`, `/devices`, `/state`, `/command`, `/transfer`, `/event`, `/pending`, `PUT|DELETE /v1/connect/push` для self-hosted `ntfy` + UnifiedPush) и опциональной offline-first **статистики** (`/v1/stats/events`, `/v1/stats/summary`, `DELETE /v1/stats/events`). Полные контракты — в `docs/API.md` §8.8–§8.10 и `docs/protocol.md` §11.4–§14. Единый KMP-клиент — `r4r1ty-tech/ponify-linux`.

> **Статус:** контракт **v1** зафиксирован (`docs/protocol.md` + `docs/protocol-test-vectors.json`; сервер T2 их проходит); **v2 (`album_completion`, сервер 0.2.0; `artwork_url`/`lyrics`, сервер 0.3.0) реализовано и ACCEPT** (`docs/protocol.md` §10–§11, `docs/protocol-test-vectors-v2.json`; T2 v2/O20 и O22 — ACCEPT; **задеплоено на `glebprod` 2026-12-30, O9 resolved**). Фикс 413 — ACCEPT (bounded drain/chunked). Клиенты: **Android P0–P7 + ребрендинг + artwork/lyrics ACCEPT** (Room `spotik_database.db`: v1 сразу с `album_completion_json`, v2 + `spotik_downloads` / `MIGRATION_1_2`, **v3 + `artwork_url`/`lyrics` / `MIGRATION_2_3`**; 35 suites/228 Spotik-тестов, полный прогон 619 suites/4686 tests, androidTest 8 tests; feature-gating исходящих ops по `/healthz features`; точные per-field клоки через replay ops `since=0` после `snapshot?include_deleted=1`); **Linux L3 + artwork/lyrics ACCEPT** (`spotik-core`, SQLite **schema 3**, outbox/сканер/tagwriter/lyrics/trash/M3U/CLI/systemd; `scripts/linux-e2e.sh` PASS=36 на сервере 0.3.0); E2E-тестеры 6/6 PASS. Связанные справочники: `docs/API.md`, `docs/CLIENTS.md`.
> **Дата:** 2026-12-30
> **Основано на:** `docs/protocol.md` (§10 v2 `album_completion`, §11 `artwork_url`/`lyrics`), `docs/protocol-test-vectors.json`, `docs/protocol-test-vectors-v2.json`, `server/README.md` (0.3.0), `docs/API.md` (§7.2/§7.3), `tools/README.md`, `docs/pixelplayer-integration.md` §3/§3.8, `docs/linux-player-integration.md` §4–5.

## Оглавление

1. [Зачем этот документ](#зачем-этот-документ)
2. [Каталог и цифры](#каталог-и-цифры)
3. [Модель данных](#модель-данных)
4. [Канонизация и валидация](#канонизация-и-валидация)
5. [Операции и `set`](#операции-и-set)
6. [Время и HLC](#время-и-hlc)
7. [Редьюсер, конфликты, tombstone, restore](#редьюсер-конфликты-tombstone-restore)
8. [HTTP API и лимиты](#http-api-и-лимиты)
9. [Rate limiting (кратко)](#rate-limiting-кратко)
10. [Импорт каталога](#импорт-каталога)
11. [Клиентский цикл синхронизации](#клиентский-цикл-синхронизации)
12. [Локальное хранилище клиентов](#локальное-хранилище-клиентов)
13. [M3U-плейлисты](#m3u-плейлисты)
14. [Тест-векторы](#тест-векторы)
15. [Ошибки и их обработка на клиенте](#ошибки-и-их-обработка-на-клиенте)
16. [Расширение протокола v2: `album_completion` (реализовано в сервере 0.2.0)](#расширение-протокола-v2-album_completion-реализовано-в-сервере-020)
17. [Протокол 0.3.0: `artwork_url` и `lyrics`](#протокол-030-artwork_url-и-lyrics)

## Зачем этот документ

Единый контракт между `ponify-syncd`, Android-приложением Ponify и Linux-плеером Ponify. Сервер — единственный источник истины по метаданным; аудио на сервере нет. Любое расхождение клиента с этим документом — баг клиента (или повод менять протокол через ADR + тест-векторы).

## Каталог и цифры

Источники: `catalog.jsonl` (1745 строк), `tools/README.md`, `docs/protocol.md` §7, проверено скриптом на 2026-12-29.

| Показатель | Значение |
|---|---|
| Уникальных треков | **1745** (`trk_<ISRC>`, 1745 уникальных ISRC, `id` уникальны) |
| Исходные CSV | **1814** строк `Liked_Songs.csv` + **99** строк `Your_Top_Songs_2026.csv` = **1913** строк |
| CSV-группы дублей ISRC в лайках | **70** групп (71 лишняя строка) — свёрнуты в основную запись + `aliases[]` |
| Алиасы | **168** записей у **151** трека (71 liked + 97 top2026) |
| Контексты | `liked` — **1743**, `top2026` — **99**; только `top2026` — **2** трека (`FRX872152475`, `FR2X42655837`), оба контекста — **97** |
| `top_rank` | **99** записей, 1..99 по порядку строк Top CSV |
| Нормализация ISRC | 31 ISRC из нижнего регистра (Valentin Strykalo) приведены к верхнему |
| Мультиартисты | 470 строк с `;` (разбиты на `artists[]`) |
| Длительность | ~**75,749 ч** суммарно |
| `album`/`artists` пустые | 0 (все 1745 имеют альбом и хотя бы одного артиста) |
| Лицензия/лейбл | `label` присутствует у всех **1745** |
| `artwork_url` (обогащение 2026-12-30) | **1663** non-null (1636 Deezer `cdn-images.dzcdn.net` + 27 iTunes `is1-ssl.mzstatic.com`; https), null **82**; `tools/fetch_artwork.py` |
| `lyrics` (обогащение 2026-12-30) | **1223** из 1745 (70.1%): LRCLIB 1212, lyrics.ovh 11; confidence high 1206/medium 5/low 12; не найдено 520, instrumental 2, ошибок 0; `tools/fetch_lyrics.py` |
| Карта источников (2026-12-30) | lossless **638** (FLAC 579, ALAC 55, WAV 4), lossy **1039** (youtube_verified 1022, lossy_torrent 17), needs_account **8** (Kunteynir, все с YouTube-fallback), unresolved **60**; манифест: torrent 640, youtube 1030, http 15, без source 60; `sources/coverage.json` (`generated_at 2026-12-30T14:03:59Z`) |
| `album_artist` в каталоге | нет; при импорте сервера `null`; `build_manifest.py` пишет `album_artist: null` |

Формат строки `catalog.jsonl`:

```json
{"id":"trk_RUUM72100689","isrc":"RUUM72100689","title":"Но уже","artists":["LILDRUGHILL"],"album":"glow","release_date":"2021-08-13","duration_ms":125434,"label":"...","spotify_uri":"spotify:track:...","spotify_track_id":"...","added_at":"2026-12-29T05:08:19Z","contexts":["liked"],"aliases":[],"top_rank":null,"artwork_url":"https://cdn-images.dzcdn.net/...","lyrics":"..."}
```

Алиас в каталоге (исходная схема `build_catalog.py`): `track_uri`, `spotify_track_id`, `title`, `artists`, `album`, `duration_ms`, `context`; при импорте сервера/`build_manifest.py` приводится к каноническому алиасу (см. §3).

## Модель данных

### Track (канонический снимок)

Каждый трек в снимке содержит **все поля** (незаданные — `null`, пустые списки — `[]`, `ids` — `{}`):

| Поле | Тип | Примечание |
|---|---|---|
| `id` | string | `trk_<ISRC>` или `trk_<ulid>`; `^trk_[A-Za-z0-9_-]{1,64}$` |
| `isrc` | string\|null | 12 заглавных букв/цифр |
| `title` | string\|null | обязателен в `add` (непустой) |
| `artists` | string[] | |
| `album`, `album_artist`, `label` | string\|null | |
| `artwork_url` | string\|null | **протокол 0.3.0 (`docs/protocol.md` §11)**: http/https URL, ≤2048 байт UTF-8, host непустой, userinfo запрещён; `null` — очистка; LWW по полю; в снимке всегда |
| `lyrics` | string\|null | **протокол 0.3.0 (`docs/protocol.md` §11)**: UTF-8 ≤65536 байт, control-символы запрещены кроме `\n`/`\r`/`\t`, `""` допустима и отлична от `null`; `null` — очистка; LWW по полю; в снимке всегда |
| `release_date` | string\|null | свободная строка ≤32 |
| `duration_ms` | int\|null | 0..86400000 |
| `track_no`, `disc_no` | int\|null | 0..10000 |
| `path` | string\|null | POSIX-относительный путь от корня библиотеки |
| `format` | string\|null | например `flac`, `opus`, `mp3` |
| `size_bytes` | int\|null | ≥0 |
| `sha256` | string\|null | 64 lowercase hex |
| `source` | object\|null | рецепт скачивания, обязательное `type: string` |
| `alt_sources` | object[] | альтернативные рецепты, у каждого `type: string` |
| `ids` | object | string → string\|null (`spotify_track_id`, `spotify_uri`, `deezer_id`, `musicbrainz_recording_id`) |
| `contexts` | string[] | например `["liked","top2026"]`; сортируется/дедуплицируется |
| `top_rank` | int\|null | 1..1000000 |
| `added_at` | string\|null | RFC3339 (в каталоге без миллисекунд) |
| `aliases` | alias[] | см. ниже; слияние по `spotify_uri` |
| `album_completion` | object\|null | **протокол v2 (реализовано в сервере 0.2.0, `docs/protocol.md` §10)**; в v1 поля нет (историческое: сервер до 0.2.0 отвергал его в `add`/`update` с `400 invalid_op`). Формат и правила — §16 |
| `deleted` | bool | tombstone |
| `deleted_at` | string\|null | HLC-время удаления |
| `updated_at` | string | `ts` операции с максимальным `(ts, device_id, op_id)` по треку |
| `updated_by` | string | `device_id` той же операции |

### Alias (канонический вид)

```json
{
  "spotify_uri": "spotify:track:...",
  "spotify_track_id": "...",
  "title": "...",
  "artists": ["..."],
  "album": "...",
  "duration_ms": 180000,
  "contexts": ["liked", "top2026"],
  "top_rank": null
}
```

- Всегда присутствуют все 8 ключей; `spotify_uri` обязателен (`spotify:` префикс, непустой).
- `spotify_track_id`, `title`, `album`, `duration_ms`, `top_rank` — `null`, если не заданы.
- `artists` и `contexts` — массивы (`[]`, не `null`), `contexts` отсортированы и дедуплицированы.

### Op (операция)

```json
{
  "op_id": "op-uuid-or-monotonic-id",
  "device_id": "linux-laptop",
  "track_id": "trk_RUUM72100689",
  "ts": "2026-12-29T12:00:00.123Z",
  "set": {"add": {"title": "Но уже", "artists": ["LILDRUGHILL"]}}
}
```

| Поле | Правило |
|---|---|
| `op_id` | `^[A-Za-z0-9_.:-]{1,128}$`, глобально уникален (идемпотентность) |
| `device_id` | в запросе опционален; если указан — обязан совпадать с токеном |
| `track_id` | `^trk_[A-Za-z0-9_-]{1,64}$` |
| `ts` | строгий HLC-формат (24 символа UTC-мс) |
| `set` | ровно одна из четырёх форм: `add`, `update`, `delete` (`{"deleted":true}`), `restore` |

### SourceRecipe (рецепт источника)

`source` — объект с обязательным `type: string`; `alt_sources[]` — массив таких же объектов. Типы и поля (по `fetcher/README.md` и `docs/downloader-in-apk.md`):

| `type` | Поля рецепта | Кто исполняет |
|---|---|---|
| `torrent` | `infohash`, `magnet`, `url` (magnet/`.torrent`), `files[]`, `quality` | Linux: `ponify-fetcher` → qBittorrent Web API v2; Android: libtorrent4j (T10) |
| `youtube` | `video_id` или `url` (`http(s)://`/`ytsearch…`) или `query`, `quality` только lossy (`opus_128`, `mp3_320`, …) | Linux: yt-dlp; Android: NewPipeExtractor/InnerTubeX (T10) |
| `soulseek` | `query`, опционально `peer`, `remote_path`, `quality` | Linux: slskd REST (или `manual`); Android: `needs_manual` (Seeker) |
| `http` | `url` | Linux: `ponify-fetcher` net/http (Range); Android: OkHttp+Range |
| `manual` / неизвестный | — | ручной разбор (`needs_manual`) |

**Запрещено в `source`/`alt_sources`:** ключи, содержащие (без учёта регистра) `cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl` → `400 invalid_op`. Сами рецепты пробуются по порядку: `source`, затем `alt_sources`.

### Команды `set` (точные формы)

| Форма | Пример | Семантика |
|---|---|---|
| `add` | `{"add":{"title":"...","artists":[...], ...}}` | Создаёт/обновляет переданные поля; ставит `deleted=false`, `deleted_at=null`. Обязателен непустой `title`. |
| `update` | `{"update":{"path":"...","sha256":"..."}}` | Обновляет только переданные поля; не трогает `deleted`. Непустой объект. |
| `delete` | `{"deleted":true}` или `{"deleted":true,"deleted_at":"...Z"}` | Tombstone: `deleted=true`, `deleted_at` = указанный или `ts` операции. `deleted` обязан быть `true`. |
| `restore` | `{"restore":true}` | Снимает tombstone: `deleted=false`, `deleted_at=null`. |

Допустимые поля `add`/`update`: все поля модели трека, **кроме** `id`, `deleted`, `deleted_at`, `updated_at`, `updated_by`. Неизвестные поля и ключи в `set`/алиасах/операции отклоняются `400 invalid_op`/`invalid_json`. Значения `null` допускаются для `top_rank`, nullable-полей alias, (v2, сервер 0.2.0) поля `album_completion` и (0.3.0) полей `artwork_url`/`lyrics` (очистка); остальные типы проверяются строго. Максимум **100** записей в `aliases[]` одной операции.

## Канонизация и валидация

- **`contexts`:** сортируются и дедуплицируются.
- **`aliases` при сохранении:** дубли по `spotify_uri` **внутри одной операции** сливаются в порядке следования: не-null скалярные поля (`spotify_track_id`, `title`, `album`, `duration_ms`, `top_rank`) и непустой массив `artists` из более поздней записи перезаписывают ранние; пустая строка — обычное значение (не `null`) и перезаписывает предыдущее; пустой `artists: []` — **не** перезаписывает. `contexts` объединяются (union) и сортируются. После слияния массив сортируется по `spotify_uri` (лексикографически, байты UTF-8); дублей `spotify_uri` нет.
- **`alt_sources`:** дедуплицируются и сортируются по каноническому JSON.
- **`album_completion` (v2, реализовано в 0.2.0, §16):** `expected_track_ids` сортируются/дедуплицируются, канонический JSON — фиксированный порядок ключей (`album`, `album_artist`, `complete`, `expected_total`, `expected_track_ids`), `album_artist: null` — допустимое значение.
- **`artwork_url`/`lyrics` (0.3.0, §17):** `artwork_url` — только `http`/`https` URL с непустым host, без userinfo, ≤2048 байт UTF-8; `lyrics` — строка UTF-8 ≤65536 байт, control-символы запрещены кроме `\n`/`\r`/`\t`, `""` — валидное значение и отлична от `null`.
- **`set` в ответах `GET /v1/ops`** — в каноническом виде.
- **Валидация `path`:** непустой UTF-8 ≤1024 байт в Unicode **NFC**; относительный POSIX-путь без ведущего `/`, без `\`, без NUL, без управляющих символов (`< 0x20`) и `DEL` (`0x7f`); сегменты не пустые, не `.` и не `..`, каждый ≤255 байт. Не-NFC пути отклоняются `400 invalid_op`.
- **`op_id`/`track_id`/`ts`** — по регуляркам/формату выше; `ts` и `deleted_at` — строго 24 символа UTC-мс.

## Операции и `set`

См. таблицы §3 («Op», «Команды set»). Дополнительно:

- `add` пишет переданные поля, а также `deleted=false` и `deleted_at=null` со своей тройкой `(ts, device_id, op_id)`.
- `restore` пишет `deleted=false`, `deleted_at=null`.
- `delete` пишет `deleted=true` и `deleted_at` (указанный или `ts`).
- `update` не меняет `deleted`/`deleted_at`.
- В одном `POST /v1/ops` — от 1 до 500 операций; пустой батч → `400 empty_batch`; батч валидируется целиком до записи (при ошибке не пишется ничего), запись атомарна (одна SQLite-транзакция).

## Время и HLC

- `ts` и `deleted_at`: `YYYY-MM-DDTHH:MM:SS.mmmZ` — UTC, миллисекунды, **ровно 24 символа** (`2026-12-29T12:00:00.123Z`). Такие строки сравниваются лексикографически.
- `GET /v1/time` (без авторизации) → `{"time":"2026-12-29T12:00:00.123Z","unix_ms":1798545600123}`. Клиент вычисляет `offset = serverUnixMs - System.currentTimeMillis()` (с учётом RTT/2), сохраняет в `sync_state`.
- HLC клиента: `next_ts = max(now_utc + offset, last_ts + 1 ms)`; если `last_ts` пуст — просто `now_utc` с точностью до мс. `observe(remote_ts)` поднимает `last_ts = max(last_ts, parse(remote_ts))`.
- **Защита от «отравления будущим»:** `ts` и `deleted_at` в `POST /v1/ops` не могут превышать серверное UTC-время более чем на **5 минут** (`protocol.MaxFutureSkew = 5m`); нарушение — `400 invalid_op`. Проверка только в HTTP-слое (`internal/api`), редьюсер и импорт каталога её не применяют. Прошлые метки разрешены (офлайн-outbox может прийти позже).
- **Импорт каталога:** всем операциям один общий `ts = max(now, max(ts прошлых catalog-операций) + 1ms)` **без клампа**; если прошлые catalog-операции были в будущем (legacy) — предупреждение `catalog_last_ts_future` в лог; окно `MaxFutureSkew` к импорту не применяется. Так изменённая строка побеждает старую по `ts`; такая операция может лежать впереди окна, но это допустимо только для импорта.
- `GET /v1/time` не является частью op-log и не меняет `seq`.

## Редьюсер, конфликты, tombstone, restore

Редьюсер детерминирован и **не зависит от порядка применения операций** (важен только `seq` для доставки).

- Для каждого скалярного поля трека хранится тройка-победитель; новое значение применяется, если `(ts, device_id, op_id)` **строго больше** текущей (лексикографическое сравнение `ts`, затем `device_id`, затем `op_id`).
- Конфликт разрешается **по каждому полю отдельно**: более старая операция может выиграть по полю, которое более новые не меняли.
- `add` пишет переданные поля + `deleted=false`/`deleted_at=null` со своей тройкой; `restore` пишет `deleted=false`/`deleted_at=null`; `delete` пишет `deleted=true`/`deleted_at`.
- `aliases` сливаются по `spotify_uri`: дубли внутри одной операции — по правилу §4; между операциями скалярные поля алиаса (`spotify_track_id`, `title`, `artists`, `album`, `duration_ms`, `top_rank`) обновляются по той же тройке; отсутствующее/`null` значение **не затирает** существующее; `contexts` объединяются (union) и сортируются; итоговый список сортируется по `spotify_uri`.
- `alt_sources` — множество по каноническому JSON, дедупликация + сортировка.
- `updated_at` = `ts` максимальной тройки среди всех операций трека; `updated_by` = `device_id` этой тройки.
- Снимок: `tracks` отсортированы по `id`; `seq` — максимальный `seq` операций (0, если журнал пуст). Снимок включает tombstone на уровне редьюсера; HTTP `GET /v1/snapshot` по умолчанию (`include_deleted=0`) отфильтровывает `deleted=true`. **Первый синк клиента обязан запрашивать `GET /v1/snapshot?include_deleted=1`** и сохранять tombstone-записи в локальном состоянии (см. §8, §11).
- **Tombstone на клиентах:** трек с `deleted=true` скрывается из «Любимых»/«Альбомов»; локальный файл **перемещается** в `trash/` (не `rm`) на 30 дней, запись в `trash_index`/`local_tracks.state=trashed`; исходный путь удаляется из `local_tracks`. `restore` возвращает файл из `trash/` (или ставит в `wanted`, если файла нет). Чистка старше 30 дней — по расписанию/в синке.
- **Защита от воскрешения tombstone:** если для найденного локального файла/`track_id` в локальном состоянии уже есть известный tombstone (`deleted=true`, полученный из `snapshot?include_deleted=1` или `ops`), **автоматический `add`/`restore` запрещён** — файл не индексируется (остаётся в `trash/`/скрыт), UI показывает «удалён на другом устройстве»; вернуть трек может только явное действие пользователя (`restore`). Без `include_deleted=1` при первом синке клиент с локальными файлами не увидит tombstone и при скане создаст локальный `add`, воскресив удалённый трек.
- **`trash/` строго вне корня библиотеки:** Android — `filesDir/spotik/trash/<track_id>/<имя>` (вне MediaStore и `Music/Ponify`); Linux — `AppDirs.data/ponify/trash/<track_id>/<basename>`. `scanner_diff` игнорирует всё вне `library_root`; тест «trash не порождает `add`» обязателен.
- **Файл пропал локально, трек активен:** если трек ранее был локально — `wanted(pending)` (докачать); если трек никогда не был скачан — это обычная очередь на скачивание (`wanted`).

## HTTP API и лимиты

Все ответы — `application/json; charset=utf-8`. Авторизация: `Authorization: Bearer <token>` для всех `/v1/*`, **кроме** `GET /v1/time`; `GET /healthz` вне `/v1` — без авторизации. `device_id` операции всегда берётся из токена; несовпадение с телом — `403 device_mismatch`. Отозванный токен — `403 token_revoked`, неизвестный/битый — `401 unauthorized`.

| Метод | Путь | Авторизация | Назначение / ответ |
|---|---|---|---|
| GET | `/healthz` | нет | v1 (историческое, до 0.2.0): `{"status":"ok","version":"0.1.0","max_seq":1745}` без `protocol`/`features`; **сервер 0.3.0 (v2, §10–§11 protocol.md):** `{"status":"ok","version":"0.3.0","max_seq":...}` + `"protocol": 2` и `"features": ["album_completion","artwork","lyrics"]` — клиент определяет возможности сервера по этим полям (отсутствие `protocol` трактуется как `1`); фактически на проде `player.r4r1ty.fun`: `max_seq` 5754, 1869 треков |
| GET | `/v1/time` | нет | `{"time":"...Z","unix_ms":...}` для HLC |
| POST | `/v1/ops` | Bearer | Тело `{"ops":[...]}` (1..500 оп, ≤1 MiB). Ответ `{"accepted":[...],"duplicates":[...],"max_seq":N}`. Идемпотентно по `op_id`; существующая операция не перезаписывается; батч атомарен. |
| GET | `/v1/ops?since=<seq>&limit=<n>` | Bearer | `since ≥ 0` (по умолчанию 0), `limit` 1..500 (по умолчанию 500); операции с `seq > since` по возрастанию `seq`. Ответ `{"ops":[{seq,op_id,device_id,track_id,ts,set,received_at}],"next_seq":N,"has_more":bool}`. `next_seq` — `seq` последней возвращённой (или `since`, если пусто); клиент сохраняет курсор в одной транзакции с применением операций. |
| GET | `/v1/snapshot?include_deleted=0\|1` | Bearer | `{"seq":N,"tracks":[...]}` — материализованный снимок, `tracks` по `id`; `seq` — максимальный `seq` журнала, консистентно в одной read-транзакции. `include_deleted` по умолчанию `0` (`false`); tombstone по умолчанию не входит. **Первый синк клиента — строго `GET /v1/snapshot?include_deleted=1`**: клиент сохраняет все треки, включая tombstone (`deleted=true`), и курсор `seq`, затем `GET /v1/ops?since=seq`. `include_deleted=1` нужен не только для отладки — без него ломается tombstone-семантика (см. §7). Кэш снимка в памяти сервера по `max_seq`. |
| GET | `/v1/tracks?include_deleted=0\|1` | Bearer | Синоним `/v1/snapshot` для отладки (не для первичного синка клиента). |

**Лимиты и таймауты:** тело `POST /v1/ops` ≤ **1 MiB** (1 048 576 байт) → иначе `413 payload_too_large`; батч ≤ **500** операций → иначе `400 too_many_ops`; HTTP-сервер: `ReadHeader 5s`, `Read/Write 15s`, `Idle 60s`. `limit` в `GET /v1/ops` — 1..500. **Oversize/413 (ACCEPT):** при `Content-Length > 1 MiB` сервер делает ограниченный drain (до `4 * MaxBodyBytes`, read deadline 1s) и/или отвечает с `Connection: close`; chunked-тело также drain-ится; `413 payload_too_large` доставляется стабильно, без RST; покрыто тестами на реальном HTTP-сервере и e2e (Content-Length + chunked, по 3 повтора).

**Ошибки** — `{"error":{"code","message"}}`:

| Код | HTTP | Когда |
|---|---|---|
| `unauthorized` | 401 | нет/неверный заголовок или неизвестный токен |
| `token_revoked` | 403 | токен устройства отозван |
| `device_mismatch` | 403 | `device_id` в теле не совпал с токеном |
| `invalid_json` | 400 | битый JSON, лишние/неизвестные поля батча |
| `bad_request` | 400 | ошибка чтения тела |
| `empty_batch` | 400 | `ops` пуст/отсутствует |
| `too_many_ops` | 400 | >500 операций |
| `invalid_op` | 400 | невалидная операция/`set`/поле/путь/секретный ключ; будущий `ts`/`deleted_at` >5 мин |
| `invalid_query` | 400 | неверные `since`, `limit`, `include_deleted` |
| `payload_too_large` | 413 | тело >1 MiB (в т.ч. chunked) |
| `rate_limited` | 429 | превышен rate limit; есть `Retry-After` |
| `method_not_allowed` | 405 | неподдерживаемый метод |
| `not_found` | 404 | неизвестный путь |
| `internal_error` | 500 | ошибка БД/внутренняя |

## Rate limiting (кратко)

Подробно — `04-SERVER-AND-DEPLOY.md` §4 и `docs/protocol.md` §6.6. Клиенту важно:

- `429` содержит `Retry-After` (целые секунды ≥1), `X-RateLimit-Limit`, `X-RateLimit-Remaining: 0`; клиент делает retry с backoff (не долбит сразу).
- При превышении IP-лимита даже с неверным токеном ответ — `429`, а не `401/403`.
- `GET /healthz` и `GET /v1/time` тоже входят в неавторизованный IP-лимитер (60/min, burst 20 по умолчанию); авторизованный поток — 300/min, burst 60 на `device_id`.

## Импорт каталога

`ponify-syncd import-catalog catalog.jsonl [--db PATH]` читает JSONL (1745 строк), валидирует каждую строку тем же валидатором и создаёт по одной `add`-операции на трек:

- `ISRC` нормализуется: `strings.TrimSpace` + верхний регистр; после нормализации `id` обязан быть `trk_<ISRC>`, иначе ошибка с номером строки и полем `id`; пустые `artists`/`contexts`/`aliases` → `[]`.
- `device_id = "catalog"`, `track_id = row.id`.
- `op_id = "catalog:<track_id>:<sha256(canonical set)[:16]>"` — детерминированный; повторный импорт неизменённого каталога → `duplicates: 1745, accepted: 0`.
- `ts` — единый для всего импорта `max(now_utc, max(ts прошлых catalog-операций) + 1 ms)` без клампа (см. §6).
- Маппинг: `isrc,title,artists,album,release_date,duration_ms,label,added_at,contexts,top_rank` → одноимённые поля; `spotify_track_id` и `spotify_uri` → `ids`; `aliases[]` (`track_uri/spotify_track_id/title/artists/album/duration_ms/context`) → канонические `aliases[]` с `spotify_uri` и `contexts:[context]`.
- Ошибки валидации содержат номер строки, `track_id` и поле (`line N (trk_...): field ...`); строка с двумя JSON-объектами отклоняется (`trailing data`).
- Покрытие после импорта (проверено): 1745 треков, 1745 ISRC, 168 алиасов у 151 трека, 99 `top_rank`, `liked` 1743, `top2026` 99.

Альтернатива для сидирования через HTTP: `tools/build_manifest.py` делает `manifest-snapshot.jsonl`, `initial-ops.json` и чанки `initial-ops-NNN.json` (≤500 оп и ≤1 MiB), совместимые с `POST /v1/ops`. Одним запросом 1745 операций отправлять нельзя.

## Клиентский цикл синхронизации

Инварианты: один цикл под `flock` (Linux, `~/.local/state/ponify/sync.lock`) или `Mutex` (Android); офлайн-outbox; `op_id` генерируется один раз при создании операции; курсор и применение ops — в одной SQLite-транзакции.

1. Взять lock; проверить сеть/токен. При `401/403` — статус `unauthorized`/`token_revoked`, без бесконечных ретраев.
2. `GET /v1/time` → `offset`, синхронизировать HLC (`last_ts`).
3. Локальный diff библиотеки (`scanner_diff`): сравнить файлы с `local_tracks` (path/sha256/size/mtime/ISRC/track_id); новые файлы → `add`; переименование/изменение sha256/path/size/format/duration → `update`; исчезновение после grace-периода → `delete`; возврат файла → `restore`. Проверять `path`/`aliases`/`alt_sources`/секретные ключи до постановки в outbox; не отправлять ops с будущим `ts` >5 мин.
4. `POST /v1/ops` батчами ≤500 оп / ≤1 MiB: удалить/пометить `acked` отправленные (`accepted` + `duplicates`) в одной транзакции с outbox; `413` → уменьшить батч; `400 invalid_op` → записать ошибку op, не блокировать остальные.
5. Pull: если `cursor_seq` пуст — **строго `GET /v1/snapshot?include_deleted=1`** (сохранить все треки, **включая tombstone**, и курсор `seq` в одной транзакции), затем `GET /v1/ops?since=cursor&limit=500` в цикле до `has_more=false`; применять редьюсером и сохранять `next_seq` в одной транзакции. Если пришли новые ops — повторить pull. `include_deleted=1` обязателен только для первичного синка (и при пересборке локальной БД); `include_deleted=0` — для отладочного просмотра.
   - **Точные per-field клоки (PM решение, протокол не меняется):** после первого синка (snapshot + курсор) клиент может выполнить **replay ops `GET /v1/ops?since=0&limit=500`** в цикле до `has_more=false` и восстановить `spotik_field_clocks` точно по тройке `(ts, device_id, op_id)` для каждого поля (ops применяются редьюсером без записи в outbox; курсор синка не откатывается). Это дороже по трафику (полный журнал), но даёт точные клоки без изменения протокола; при недоступности/ошибке replay — **fallback seeded** (клоки из снимка/локального состояния) с `warn` в лог. Android P0–P7 реализован именно так (ACCEPT).
6. Обновить `wanted`: активные (`deleted=false`) треки без локального файла/со `state=missing` → `pending`; исчерпаны рецепты/неподходящий источник → `needs_manual`; `deleted=true` → файл в `trash/` (30 дней), `wanted` очистить; `restore` → вернуть из `trash/` или в `wanted`. **Известный tombstone не воскрешается автоматическим `add`** при скане (см. §7).
7. Перегенерировать M3U (tmp+rename) и уведомить UI/медиаскан: Android — MediaStore insert/`MediaStoreObserver`/`SyncManager.incrementalSync`; Linux — обновить `LocalLibrary`/кэш `local_music_cache.json`, `notify-send` при желании.
8. Запустить докачку: Android — `SpotikDownloadWorker`; Linux — `ponify-fetcher sync`/systemd timer. Записать статус в `sync_state`/UI (`lastSyncAt`, `cursor`, `pendingOps`, `missingCount`, `downloading`, `phase`, `lastError`, `needsAuth`).
9. Офлайн: outbox копится, повтор при появлении сети; `op_id` защищает от дублей.

## Локальное хранилище клиентов

### Android (`SpotikDatabase`, Room, отдельная от `PixelPlayerDatabase`)

Файл `spotik_database.db` (внутреннее legacy-имя); **Room v1 сразу с `album_completion_json`** (8 таблиц; БД новая и сервер v2 уже есть → миграция 1→2 под поле не нужна, PM решение). **P7** добавил таблицу `spotik_downloads` → схема **v2** + `MIGRATION_1_2` (это единственная миграция 1→2, для загрузок). **Artwork/lyrics (ACCEPT)** добавил в `spotik_tracks` поля `artwork_url`/`lyrics` → схема **v3** + `MIGRATION_2_3` (schema `3.json`; `androidTest` на Tinydroid: миграция 1→2→3). Таблицы (по `docs/pixelplayer-integration.md` §3.2, `05-ANDROID-APP.md`, `docs/CLIENTS.md`):

| Таблица | Назначение | Ключевые поля |
|---|---|---|
| `spotik_tracks` | материализованный канонический `Track` (включая tombstone из `snapshot?include_deleted=1`) | `id PK`, `isrc`, `title`, `artists_json`, `album`, `album_artist`, `label`, `release_date`, `duration_ms`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source_json`, `alt_sources_json`, `ids_json`, `contexts_json`, `top_rank`, `added_at`, `aliases_json`, `album_completion_json` (nullable, v2; поле есть в Room v1 — миграция 1→2 не требуется), `artwork_url` (nullable, v3), `lyrics` (nullable, v3), `deleted`, `deleted_at`, `updated_at`, `updated_by` |
| `spotik_field_clocks` | тройки-победители LWW по каждому полю; при первом синке заполняются точно через replay ops `since=0`, fallback seeded с warn | `track_id`, `field`, `ts`, `device_id`, `op_id`, `PK(track_id, field)` |
| `spotik_aliases` / `spotik_sources` (опц.) | нормализованные алиасы/источники | `track_id`, `spotify_uri`, поля alias |
| `spotik_local_tracks` | локальные файлы, сопоставленные манифесту | `track_id PK`, `file_path`, `content_uri`, `volume_name`, `relative_path`, `size_bytes`, `mtime_ms`, `sha256`, `format`, `duration_ms`, `isrc`, `media_store_id`, `scan_generation`, `last_seen_at`, `state` (`present`/`missing`/`trashed`) |
| `spotik_song_map` | связь с библиотекой PixelPlayer (UI/плеер) | `track_id PK`, `song_id`, `media_store_id`, `matched_by` (`isrc`/`path`/`sha256`/`meta`), `confidence` |
| `spotik_outbox` | исходящие операции | `op_id PK`, `track_id`, `ts`, `set_json`, `created_at`, `attempts`, `last_error`, `state` (`pending`/`sending`/`acked`/`failed`) |
| `spotik_sync_state` | курсор/статус | `key PK` (`cursor_seq`, `last_sync_ms`, `last_time_offset_ms`, `last_error`, `server_max_seq`, `device_id`? — device_id в account store) |
| `spotik_wanted` | очередь докачки | `track_id PK`, `state`, `recipe_json`, `attempts`, `next_retry_at`, `error`, `updated_at` |
| `spotik_album_completion` | производный индекс полных альбомов / `album_completion` (перестраивается из `spotik_tracks`; может заполняться локально на сервере v1) | `album_key PK` (нормализованные `album_artist` + `album`), `expected_track_ids_json`, `expected_total`, `complete`, `source` (`v2_field`/`context`/`local`), `updated_at` |
| `spotik_downloads` | очередь/история встроенной докачки (P7, схема v2) | `track_id`, `state`, `job_id`, `error_code`, `attempts`, `updated_at` |

Транзакции: применение pull-ops + `cursor_seq` — одной транзакцией; ack outbox — одной; скан-дифф → outbox — одной. Полные имена/классы — в `05-ANDROID-APP.md`.

**Feature-gating исходящих ops (Android, 0.3.0):** `album_completion` отправляется только при `healthz.protocol >= 2`; `artwork_url`/`lyrics` — только при наличии соответствующих `features` (`"artwork"`/`"lyrics"`) в `/healthz`; при старом сервере поля не отправляются (входящие неизвестные поля игнорируются `ignoreUnknownKeys`).

### Linux (`ponify.sqlite`)

Файл `~/.local/share/ponify/ponify/ponify.sqlite` (`$XDG_DATA_HOME/ponify/ponify/ponify.sqlite`; WAL, `busy_timeout=5000`, **`schema_version=3`** после artwork/lyrics — миграция 2→3; schema 2 была принята в L3), lock `~/.local/state/ponify/sync.lock`. Схема (по `linux-player-integration.md` §4.1, prod `spotik-core` L3 + artwork/lyrics):

```sql
CREATE TABLE local_tracks (
  rel_path TEXT PRIMARY KEY, track_id TEXT, abs_path TEXT NOT NULL,
  size_bytes INTEGER NOT NULL, mtime_ms INTEGER NOT NULL, sha256 TEXT,
  format TEXT, duration_ms INTEGER, updated_at TEXT NOT NULL
);
-- schema 3: tracks/сканер/UI получают artwork_url и lyrics (payload JSON; AudioMetadata читает LYRICS/LABEL/TPUB/USLT/TXXX)
CREATE TABLE outbox_ops (
  op_id TEXT PRIMARY KEY, track_id TEXT NOT NULL, ts_hlc TEXT NOT NULL,
  payload TEXT NOT NULL, created_at TEXT NOT NULL, sent_at TEXT
);
CREATE TABLE sync_state (key TEXT PRIMARY KEY, value TEXT NOT NULL);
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

`sync_state`: `cursor`, `last_sync_at`, `last_error`, `hlc_max`, `last_ts`, `library_root`. Маппинг: `rel_path` из манифеста — первичный ключ; ISRC из `lofty` → `trk_<ISRC>`; резерв — `size_bytes` + `duration_ms` ±2–3 с + title/artist/album; `sha256` — лениво.

## M3U-плейлисты

| Плейлист | Содержимое | Сортировка |
|---|---|---|
| `liked_newest.m3u8` | активные треки с контекстом `liked`, реально существующие локально | `added_at` по убыванию (при равенстве — по `id`) |
| `liked_oldest.m3u8` | то же | `added_at` по возрастанию |
| `top_2026.m3u8` | треки с `top_rank` (локальные) | `top_rank` 1–99 |
| `missing.m3u8` | активные отсутствующие треки (ожидаемые пути) | — |
| `wanted.json` | `{"version":1,"count":N,"tracks":[...]}` для фетчера (пути/причины `missing_file`/`missing_path`/`invalid_path`) | — |

Правила (синхронизированы с `tools/m3u.py` и `docs/pixelplayer-integration.md` §2.4/§3.4):

- В плейлисты попадают только `deleted=false` и реально существующие файлы (сравнение по NFC-нормализованному относительному POSIX-пути).
- Формат: `#EXTM3U`, затем `#EXTINF:<сек>,<artist> - <title>` и **абсолютный** путь; артисты через `, `; секунды `(duration_ms + 500) // 1000`; UTF-8 без BOM, LF; без `content://` и без `#PIXELPLAYER-*` маркеров (допустимы свои `#SPOTIK-*`, но не обязательны).
- Android: абсолютный путь `<volumeRoot>/Music/Ponify/<rel>` (primary `/storage/emulated/0/...`, secondary `/storage/XXXX-XXXX/...` из `StorageVolume`/`MediaStore`, не хардкодить primary); запись атомарно через SAF (`DocumentTreeM3uFolder`: temp → backup → rename; `DocumentsContract.createDocument/renameDocument/deleteDocument`), в выбранную пользователем папку `Music/Ponify` (persistable READ|WRITE grant).
- Linux: `~/Music/Ponify/<rel>` (реальный `$HOME`, NFC) или `~/Music/Ponify/.ponify/playlists/` (dot-каталог пропускается сканером Rustify) / `~/.local/share/ponify/ponify/playlists/`; атомарная запись tmp+rename; писать после каждого sync/скана/загрузки.
- `tools/m3u.py`: `--snapshot manifest-snapshot.jsonl --library ~/Music/Ponify --out-dir ~/Music/Ponify`; пишет относительные POSIX-пути от `--out-dir` ( для CLI-сценария; мобильные/десктопные клиенты генерируют абсолютные по своим правилам); проверка `deleted` — до валидации `path`, tombstone с `path: null` не ломает скрипт; дубли путей/`id` схлопываются.
- Двусторонний `M3uSync` PixelPlayer **не смешивать** с Ponify-синком: отдельный `SpotikM3uWriter`/`spotik/m3u.kt`.

## Тест-векторы

Файл `docs/protocol-test-vectors.json`, `version: 1`, **8 кейсов**; каждый содержит `ops` (полная форма хранимой операции с `seq`) и `expected_snapshot` (полный канонический снимок). Требование: клиентский редьюсер (Kotlin `SpotikReducer`, Linux `reducer.kt`/Rust) для каждого кейса получает **ровно** `expected_snapshot` (сравнение по значению JSON, порядок ключей не важен).

| Кейс | Что проверяет |
|---|---|
| `add_creates_track` | `add` создаёт канонический трек со всеми полями, `deleted=false`, `deleted_at=null`, `updated_at`/`updated_by`. |
| `field_lww_by_ts` | Конфликт по каждому полю: более новый `title` побеждает, а более старая операция с `album` всё равно применяется (поле не менялось новыми). |
| `tie_break_device_then_op_id` | Равный `ts` → побеждает больший `device_id`; равны `ts` и `device_id` → больший `op_id`. |
| `delete_tombstone` | `delete` создаёт tombstone, `deleted_at` по умолчанию = `ts`; более поздний `update{title}` не воскрешает. |
| `restore_after_delete` | `restore` снимает `deleted` и `deleted_at`. |
| `merge_aliases_and_alt_sources` | Алиасы сливаются по `spotify_uri` с union `contexts`; `alt_sources` — union+dedup+sort. |
| `add_after_delete_resurrects` | Более поздний `add` ставит `deleted=false` и перезаписывает переданные поля. |
| `merge_duplicate_alias_in_one_op` | Дубли `spotify_uri` внутри одной операции: поздние non-null поля побеждают, непустой `artists` сохраняется, `contexts` union+sort, алиасы отсортированы по `spotify_uri`. |

Где прогоняются: Go-сервер (`server/internal/protocol`, `go test ./...`), Python-кросс-тест (`tools/tests/test_protocol_compat.py`), Android JUnit (`app/src/test/resources/spotik/protocol-test-vectors.json`), Linux `commonTest`/`desktopTest`. Редьюсер обязан быть независим от порядка операций (тест дополнительно проверяет перестановки). Для v2 добавлен `docs/protocol-test-vectors-v2.json` (`version: 2`, 11 кейсов, ожидаемый снимок — полный Track, включая `"album_completion": null`, а с 0.3.0 — и `"artwork_url": null`/`"lyrics": null`; реализовано и ACCEPT в сервере 0.2.0/0.3.0); v1-файл не изменяется, отклонение v2-полей v1-сервером покрыто тестами, а не отдельной секцией JSON; в Android P0–P7 и artwork/lyrics включены векторы v1 и v2 (ACCEPT); Linux L3 — `commonTest`/`desktopTest` (ACCEPT).

## Ошибки и их обработка на клиенте

| Ситуация | Поведение клиента |
|---|---|
| `401 unauthorized` / `403 token_revoked` | Не ретраить; статус «нужен токен»/«токен отозван», подсказка в UI. |
| `403 device_mismatch` | Баг конфигурации: не отправлять `device_id` в теле или синхронизировать с токеном; показать ошибку. |
| `400 invalid_op` / `invalid_json` | Не ретраить бесконечно; записать ошибку на op, пометить `failed`, остальные ops не блокировать (батч можно уменьшить). |
| `413 payload_too_large` / `400 too_many_ops` | Уменьшить батч (по числу и байтам) и повторить. |
| `429 rate_limited` | Retry с backoff, учитывать `Retry-After` (секунды). |
| `5xx`/сеть/таймаут | Retry с экспоненциальным backoff; outbox сохраняется. |
| `200` с `duplicates` | Считать операции доставленными (идемпотентность), удалить/пометить `acked`. |
| `include_deleted` | **Первый синк/пересборка БД — только `include_deleted=1`** (сохранить tombstone, запретить авто-`add` для известного tombstone). `include_deleted=0` — для отладочного снимка/UI, не для первичного синка. |
| Сервер v1 без `protocol` в `/healthz` | Клиент работает в v1-fallback: **не отправляет `album_completion`** (иначе `400 invalid_op`), не создаёт `add` для не-лайкнутых треков полного альбома; читает ответы с `ignoreUnknownKeys = true`. |
| Старый сервер без features `artwork`/`lyrics` | Клиент (0.3.0) не отправляет `artwork_url`/`lyrics` в ops (feature-gating по `/healthz.features`); локальные поля сохраняются/используются; входящие поля от 0.3.0-сервера парсятся с `ignoreUnknownKeys = true`. |

## Расширение протокола v2: `album_completion` (реализовано в сервере 0.2.0)

Полный текст — `docs/protocol.md` §10; план Android — `docs/pixelplayer-integration.md` §3.8. Статус: **v2 (`album_completion`) реализовано и ACCEPT на сервере `ponify-syncd` 0.2.0 (в 0.3.0 сохранено и задеплоено)** — `protocol: 2`, `features: ["album_completion","artwork","lyrics"]`, поле `album_completion` в `add`/`update`/снимке, команда `import-album-completion`, `docs/protocol-test-vectors-v2.json`, `tools/build_album_completion.py` (+ `album-completion.jsonl`: 42 альбома: 292 update + 124 add = 416; 8 аномалий Deezer по `--include-anomalies`; 444 сингла исключены; 2 warning MUSIC 35/30, Title Tk 4/3; флаги `--strict`/`--dry-run`/`--stats-json`/`--missing-file`/`--album-artist-overrides`/`--with-search-recipes`); клиент Android — Room v1 сразу с `album_completion_json` (миграция 1→2 под поле не нужна; в P7 добавлена `spotik_downloads` → схема v2 + `MIGRATION_1_2`; artwork/lyrics — v3 + `MIGRATION_2_3`), **P0–P7 ACCEPT**; Linux L3 — `album_completion` в `tracks` (ACCEPT, schema 3); **деплой сервера на `glebprod` выполнен 2026-12-30 (0.3.0, O9 resolved; `album_completion` 416)**.

### Что не умел сервер v1 (историческое, до 0.2.0)

- На неизвестное поле `album_completion` в `add`/`update` отвечал **`400 invalid_op`** (см. §3/§4).
- `import-catalog` (`server/internal/protocol/catalog.go`, `DecodeStrict`/`DisallowUnknownFields`) принимал только `id, isrc, title, artists, album, release_date, duration_ms, label, spotify_uri, spotify_track_id, added_at, contexts, aliases, top_rank`. Поля `album_artist`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source`, `alt_sources`, `album_completion` **не принимались**; требовался непустой валидный ISRC и `id == trk_<isrc>` (дубли id/isrc отклоняются); команды `import-album-completion` не было; **`trk_<ulid>` через v1 `import-catalog` невозможен** (и в 0.2.0 `import-catalog` остаётся строго v1).
- `tools/build_album_completion.py` и команды импорта до 0.2.0 не было (в `tools/` были только `build_catalog.py`, `build_manifest.py`, `m3u.py`, `verify_audio.py`); в 0.2.0 добавлены `tools/build_album_completion.py`, `album-completion.jsonl` и команда `import-album-completion`.

### Версионирование и совместимость

- Сервер 0.3.0 (v2) отдаёт в `GET /healthz` поле `"protocol": 2` (целое; у v1 поля нет — клиент трактует отсутствие как `1`) и `"features": ["album_completion","artwork","lyrics"]` (в 0.2.0 было только `["album_completion"]`). Клиент проверяет `protocol >= 2` и/или соответствующий feature **до отправки v2/0.3.0-полей**.
- Сервер v2 обязан принимать все v1-запросы без изменений (`album_completion` необязательно, отсутствие = `null`) и отдавать v1-клиентам совместимые ответы; v1-клиенты обязаны игнорировать неизвестные поля в ответах (`ignoreUnknownKeys = true` в Kotlin-парсере).
- **v1-fallback (честно):** клиент v2 при сервере v1 **не отправляет** `album_completion`. Раздел «Альбомы» на v1 строится **только по уже импортированным трекам** каталога (1745 `liked`/`top2026`), сгруппированным по `(track.album_artist ?: artists[0], track.album)`; полнота — эвристика по `contexts`/локальной `spotik_album_completion`, бейдж `expected_total` скрыт; сборник с разными `artists[0]` и `album_artist = null` может разбиться на несколько групп — известное ограничение fallback. **Не-лайкнутые треки полных альбомов через v1 `import-catalog` импортировать нельзя**; в UI для отсутствующих треков — «нет в манифесте»/`needs_manual`, клиент **не создаёт `add` сам**.

### Поле модели Track (v2)

Необязательное nullable-поле `album_completion` (объект; `null` допустим — очистка):

```json
"album_completion": {
  "album": "glow",
  "album_artist": "LILDRUGHILL",
  "complete": true,
  "expected_total": 10,
  "expected_track_ids": ["trk_000000000001", "trk_RUUM72100689"]
}
```

- `album` — непустая строка ≤1024 байт (NFC); **`album_artist` — непустая строка ≤1024 байт (NFC) или `null`** (канонический артист альбома из списка полных альбомов; **не обязан совпадать с полем трека `album_artist`** — у лайкнутых треков из `catalog.jsonl` `album_artist = null`; для сборников это канонический «Various Artists»/организатор, а не `artists[0]`); `complete` — строго bool; `expected_total` — целое 1..500; `expected_track_ids` — массив валидных `track_id` (`^trk_[A-Za-z0-9_-]{1,64}$`), при парсинге сортируется и дедуплицируется, `len == expected_total`; канонический JSON — фиксированный порядок ключей (`album`, `album_artist`, `complete`, `expected_total`, `expected_track_ids`).
- Поле участвует в LWW как **единый скаляр** (тройка `(ts, device_id, op_id)`); одинаковый объект пишется на каждый трек альбома (включая лайкнутые и не-лайкнутые). В v2 импортёр **может дополнительно** отправить `update {"album_artist": "<canonical>"}` на все треки альбома (отдельные ops), чтобы выровнять поле трека и группировку; клиент не должен требовать совпадения `track.album_artist` с `album_completion.album_artist`.

### Откуда берутся не-лайкнутые треки полного альбома (v2, сервер 0.2.0)

Отдельный пайплайн сидирования (`tools/build_album_completion.py` + `sources/coverage.json`/`sources.jsonl`/список полных альбомов; реализовано в 0.2.0) для выбранных полных альбомов формирует недостающие треки как обычные записи манифеста: канонические метаданные (`isrc`/`title`/`artists`/`album`/`album_artist`/`track_no`/`disc_no`/`duration_ms`…), `source`/`alt_sources` (из `--missing-file` или `--with-search-recipes`), `contexts: ["album_complete"]` (+ `liked`/`top2026`, если применимо). `track_id` — `trk_<ISRC>`, иначе стабильный `trk_<ulid>` (только через `import-album-completion`, не через v1 `import-catalog`). Команда `import-album-completion` создаёт операции `add`/`update` (`device_id = "catalog"`, детерминированный `op_id`, общий монотонный `ts` с каталогом) с расширенными полями и `album_completion`; клиент получает треки через `GET /v1/snapshot?include_deleted=1` и `GET /v1/ops`.

### UI «Альбомы» и кнопка «Докачать альбом» (v1/v2)

- **Группировка:** если у трека есть `album_completion` (v2) — ключ `(album_completion.album_artist ?: track.artists[0], album_completion.album)`; иначе (v1/старые треки) — `(track.album_artist ?: artists[0], album)`. В список входят альбомы с `liked` и альбомы с `album_completion.complete == true` / `contexts` = `album_complete`.
- В v2 полнота = `expected_track_ids` из `album_completion`; на сервере v1 — эвристика по уже импортированным трекам, `expected_total` не показывается; не-лайкнутые треки полных альбомов отсутствуют в манифесте.
- «Докачать альбом» перебирает все треки альбома из `spotik_tracks`: есть локальный файл → пропуск; есть `source`/`alt_sources` поддерживаемого типа (`http`/`youtube`/`torrent`) → `wanted.state=pending` → `SpotikDownloadWorker`; рецептов нет или только `soulseek`/неизвестный → `wanted.state=needs_manual` с причиной `no_source_recipe`; трек из `expected_track_ids` отсутствует в `spotik_tracks` → показать «нет в манифесте» (клиент не создаёт `add` сам; до 0.2.0 такие треки не качались; в 0.2.0 они приходят через `import-album-completion`).

### Серверная задача T2 v2 / `import-album-completion` (реализовано в 0.2.0)

1. Команда `import-album-completion` реализована: JSONL `add`/`update` с расширенными полями (`album_artist`, `track_no`, `disc_no`, `path`, `format`, `size_bytes`, `sha256`, `source`, `alt_sources`, `contexts: ["album_complete"]`), `album_completion`, нормализацией ISRC и `trk_<ulid>` (ULID 26 Crockford) для треков без ISRC; детерминированный `op_id="album-completion:<track_id>:<sha16>"`; `import-catalog` остаётся строго v1.
2. Валидатор/редьюсер/снимок v2 с полем `album_completion` (LWW-скаляр, `null`-очистка, `album_artist: null`, сборники, канонизация `expected_track_ids`) реализованы.
3. `"protocol": 2` и `"features": ["album_completion"]` в `/healthz` реализованы (версия сервера `0.2.0`).
4. `docs/protocol-test-vectors-v2.json` создан (`version: 2`, 11 кейсов: добавление, LWW, очистка `null`, `album_artist: null`, сборники, `trk_<ULID>`, канонизация); v1-векторы (`docs/protocol-test-vectors.json`, 8 кейсов) не меняются; отклонение v2-полей v1-сервером покрыто Go/Python-тестами, отдельной секции «отклонение» в JSON нет.
5. Миграция v1→v2: схема БД сервера не меняется (payload — JSON), у старых треков `album_completion: null`; перед обновлением — бэкап; откат на v1 допустим только если в журнале нет операций с новым полем. **Клиентская БД Android — Room v1 сразу с `album_completion_json` (8 таблиц `spotik_database.db`), миграция 1→2 под поле не требуется (БД новая, сервер v2 уже есть; PM решение); в P7 добавлена `spotik_downloads` (схема v2, `MIGRATION_1_2`).** Точные per-field клоки: replay ops `since=0` после snapshot (см. §11/§12; PM решение). **Linux L3:** SQLite schema 2 (`tracks`, `field_clocks`, `local_tracks`, `outbox_ops`, `sync_state`, `wanted`, `trash_index`), первый синк + replay, outbox/split/quarantine, сканер/trash/restore/wanted/M3U, CLI и systemd (`ponify-sync.service/.timer`), live E2E PASS=36.

Открытый вопрос `O20` в `10-OPEN-QUESTIONS.md`: **resolved (ACCEPT сервера 0.2.0)**; деплой на `glebprod` — **выполнен 2026-12-30 (O9 resolved, сервер 0.3.0)**.

## Протокол 0.3.0: `artwork_url` и `lyrics`

Полный текст — `docs/protocol.md` §11, справочник API — `docs/API.md` §7.2/§7.3. Статус: **реализовано в `ponify-syncd` 0.3.0, ACCEPT, задеплоено на `glebprod` 2026-12-30** (`features: ["album_completion","artwork","lyrics"]`, `protocol` остаётся `2`; `max_seq` 5754).

- **Поля Track:** `artwork_url` (string\|null; `http`/`https` URL ≤2048 байт UTF-8, host непустой, userinfo запрещён) и `lyrics` (string\|null; UTF-8 ≤65536 байт, control-символы запрещены кроме `\n`/`\r`/`\t`, `""` допустима и отлична от `null`). Оба nullable, участвуют в LWW **по полю** (скаляры), `null` — очистка, `delete`/`restore` их не трогают, в снимке присутствуют всегда (`null`, если не задано). `label` уже был и сохранён (1745).
- **Импорт:** `import-catalog` с 0.3.0 принимает оба поля (валидирует; в `add` попадают только non-null, `null`/отсутствие опускаются), `import-album-completion` — тоже; `tools/build_manifest.py` переносит поля из `catalog.jsonl` в `manifest-snapshot.jsonl` и `initial-ops` (non-null).
- **Обогащение каталога:** `tools/fetch_artwork.py` — `artwork_url` у **1663** треков (1636 Deezer `cdn-images.dzcdn.net` + 27 iTunes `is1-ssl.mzstatic.com`), null 82; `tools/fetch_lyrics.py` — `lyrics` у **1223** из 1745 (70.1%: LRCLIB 1212, lyrics.ovh 11; high 1206/medium 5/low 12; не найдено 520, instrumental 2, ошибок 0). `catalog.jsonl` = 1745 строк (artwork 1663, lyrics 1223).
- **Клиенты:** Android — `Track.artworkUrl`/`Track.lyrics`, Room v3 (`MIGRATION_2_3`), feature-gating исходящих ops по `features` (`artwork`/`lyrics`), `SpotikCoverDownloader` (строгий отдельный OkHttp system-CA only, HTTPS-only, `image/jpeg|png|webp`, ≤5 MiB, кеш staging, ошибки не валят трек), теги `TITLE/ARTIST/ALBUM/ALBUMARTIST/ISRC/TRACKNUMBER/DISCNUMBER/DATE/LYRICS` + Front Cover, обложки в «Любимых»/«Альбомах» через Coil (ACCEPT; 35 suites/228 Spotik-тестов; полный прогон 619 suites/4686 tests; androidTest 8 tests на Tinydroid). Linux — `ponify-fetcher` `internal/tagwriter` (ffmetadata через ffmpeg: title/artist/album/album_artist/track/disc/date/label/ISRC (Vorbis ISRC; MP3 TSRC+TXXX:ISRC), lyrics (LYRICS/USLT), обложка (attached_pic; Opus METADATA_BLOCK_PICTURE), атомарно, настройки `tagging.*`, ошибки не валят импорт, state `manifest_sha256`/`manifest_size_bytes`, раздельная проверка SHA/size); `spotik-core`: `Track.artworkUrl`/`lyrics`, `AudioMetadata` читает `LYRICS`/`LABEL`/`TPUB`/`USLT`/`TXXX`, сканер, SQLite schema v3 (миграция 2→3), `lyricsForPath`, `ponifyLyricsText`, UI «Текст»; UI показывает обложки из манифеста (fallback `artworkUrl`; фикс подбора по артисту; ACCEPT); `scripts/linux-e2e.sh` PASS=36 (сервер 0.3.0, schema 3); RPM пересобран.
- **Прод:** на `glebprod` 1700 update-операций (`artwork_url` 1663, `lyrics` 1223, `source` 573, `alt_sources` 566); снимок: 1869 треков, `source` non-null 1685 (http 15, torrent 640, youtube 1030), `artwork_url` 1663, `lyrics` 1223, `label` 1745, `album_completion` 416, `max_seq` 5754 (`artifacts/deploy-0.3.0-20261230T142913Z/REPORT.md`).
