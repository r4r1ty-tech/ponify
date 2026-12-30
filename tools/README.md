# Ponify tools

Инструменты подготовки каталога, манифеста, v2 album completion, локальных M3U и проверки аудио.
Только стандартная библиотека Python 3.11+ (проверено на 3.15), без системных
пакетов. Тесты — `pytest`.

## Окружение и тесты

```bash
cd /home/alex/dev/spotik
python3 -m venv tools/.venv
tools/.venv/bin/python -m pip install pytest
tools/.venv/bin/python -m pytest tools/tests -q
```

Либо через uv (без ручного venv):

```bash
uv run --with pytest pytest tools/tests -q
```

`.venv/`, `__pycache__/`, `.pytest_cache/`, `artifacts/` добавлены в корневой
`.gitignore`. Бинарные аудиофикстуры в тестах не хранятся — `verify_audio`
генерирует их во временной папке через `ffmpeg`. `tests/test_protocol_compat.py`
дополнительно прогоняет все чанки `initial-ops-NNN.json` (лимиты ≤500 ops /
≤1 MiB, `ParseWireOp`/`ParseSet`, сверка полей каталога с `ParseCatalog`), а
также чанки с `--sources` (`source`/`alt_sources` через `ParseWireOp`/`ParseSet`/
`Reduce`, отклонение `source`/`alt_sources` в v1 `ParseCatalog`),
`album-completion.jsonl` (`ParseAlbumCompletionRecords` → canonical set →
`Reduce`, проверка `album_completion`/полей и отклонения строк v1
`ParseCatalog`) и тест-векторы v2 (`docs/protocol-test-vectors-v2.json`) через
реальный Go-редьюсер `server/internal/protocol` (через `go test -overlay`,
без изменения файлов `server/`; если `go` недоступен — тест пропускается).
`tests/test_build_album_completion.py` покрывает сборку v2-файла, флаги,
аномалии/синглы, ULID и реальные данные. `tests/test_fetch_artwork.py`
покрывает выбор обложек Deezer/iTunes, кеш, fallback iTunes, ошибки, dry-run,
атомарную запись и идемпотентность; `tests/test_fetch_lyrics.py` — поиск
текстов, матчинг, кеш, fallback и `--apply`.

## build_catalog.py

Строит `catalog.jsonl` из экспортов Spotify CSV (UTF-8 с BOM), исходные CSV не
изменяет. ISRC нормализуется в верхний регистр, `id = trk_<ISRC>`.

```bash
python3 tools/build_catalog.py \
  --liked "/home/alex/Загрузки/Liked_Songs.csv" \
  --top "/home/alex/Загрузки/Your_Top_Songs_2026.csv" \
  --out catalog.jsonl
```

Флаги: `--liked`, `--top`, `--out`, `--dry-run`, `--stats-json`, `-v`.
По умолчанию пути CSV — из `/home/alex/Загрузки/`, `--out` — корневой
`catalog.jsonl`. Запись атомарная (tmp + fsync + `os.replace`), UTF-8 без BOM,
LF, по одной JSON-записи в строке (`ensure_ascii=False`). Ошибки входных
данных (битая длительность, `nan`/`inf`/`1e999`, дробные значения вне
0..86400000 вроде `-0.5`/`86400000.9`, пустой ISRC, отсутствующие колонки,
ошибки чтения/записи) логируются и возвращают
код `1` без traceback; отсутствие файлов CSV — код `2`.

Правила объединения (совпадают с текущим `catalog.jsonl`):

- строки `Liked_Songs.csv` идут в порядке CSV; первая строка с данным ISRC
  становится основной записью (`contexts: ["liked"]`), последующие дубли
  добавляются в `aliases[]` с `"context": "liked"`;
- строки `Your_Top_Songs_2026.csv` нумеруются `top_rank` 1..99; для
  существующего ISRC добавляется алиас с `"context": "top2026"`, в `contexts`
  дописывается `"top2026"`; для нового ISRC создаётся запись с
  `contexts: ["top2026"]`, `added_at` из CSV (`1970-01-01T00:00:00Z`);
- схема алиаса: `track_uri`, `spotify_track_id`, `title`, `artists`, `album`,
  `duration_ms`, `context`. Поле `added_at` хранится на основной записи
  (в существующем `catalog.jsonl` у алиасов его нет).

Фактическая статистика на текущих CSV: 1814 строк лайков + 99 строк топа,
1745 уникальных треков, 168 алиасов (71 liked + 97 top2026), 70 групп дублей
ISRC в лайках (71 лишняя строка), 99 записей с `top_rank`, 2 новых трека из
топа (`FRX872152475`, `FR2X42655837`), 31 ISRC нормализован из нижнего
регистра. Сборка побайтово совпадает с текущим `catalog.jsonl`.

Формат строки:

```json
{"id":"trk_RUUM72100689","isrc":"RUUM72100689","title":"Но уже","artists":["LILDRUGHILL"],"album":"glow","release_date":"2021-08-13","duration_ms":125434,"label":"...","spotify_uri":"spotify:track:...","spotify_track_id":"...","added_at":"2026-12-29T05:08:19Z","contexts":["liked"],"aliases":[{"track_uri":"spotify:track:...","spotify_track_id":"...","title":"...","artists":["..."],"album":"...","duration_ms":125434,"context":"liked"}],"top_rank":null}
```

## build_manifest.py

Строит `manifest-snapshot.jsonl` (канонический снимок треков для сервера) и
`initial-ops.json` (детерминированный батч add-операций для `POST /v1/ops`).

```bash
python3 tools/build_manifest.py --out-dir .            # полный снимок 1745 треков
python3 tools/build_manifest.py --out-dir /tmp/out --limit 10 --dry-run
```

Флаги: `--catalog`, `--out-dir` (по умолчанию корень репозитория), `--limit N`
(после сортировки по `id`), `--dry-run`, `--ext` (расширение в плане пути,
по умолчанию `.flac`), `--chunk-size N` (1..500, по умолчанию 500; значения
больше 500 отклоняются с кодом `2`), `--stats-json`, `-v`, а также
опциональный `--sources PATH` (по умолчанию не используется — без флага
`manifest-snapshot.jsonl`, `initial-ops*.json` и статистика побайтно прежние).

### `--sources sources.jsonl` → `source` / `alt_sources`

Пример:

```bash
python3 tools/build_manifest.py --sources sources/sources.jsonl \
  --out-dir /tmp/ponify-manifest --stats-json
python3 tools/build_manifest.py --sources sources/sources.jsonl --dry-run --stats-json
```

Маппинг канонических рецептов (`Recipe`/`RecipeDto`) по строке `sources.jsonl`
(ключ — `id` трека; дубли `id` — ошибка, отсутствующий файл — код `2`):

- `source`: берётся из `best_candidate`, если его тип поддерживается:
  - `youtube` — только `verified=true`, `found=true`, `search_only != true`;
    `video_id` обязан совпадать с `^[A-Za-z0-9_-]{11}$`, `url` всегда
    собирается канонически `https://www.youtube.com/watch?v=<video_id>` (без
    userinfo/лишних query/fragment); `query` с URL, URL-параметрами или
    секретными подстроками опускается; поля `type`, `video_id`, `url`,
    `query`, `quality`;
  - `torrent` — только `found=true`, `search_only != true` и есть
    `infohash`/`magnet`; поля `type`, `infohash` (40 hex lowercase; base32-32
    из magnet конвертируется), `magnet` (канонизируется до
    `magnet:?xt=urn:btih:<infohash>`, без `dn`/`tr`/`xs`), `url` (если есть;
    http(s) без userinfo/query/fragment или magnet), `files[]`, `quality`;
  - `soulseek` — `query` + `quality: "flac"`; `http` — только `type`, `url`
    (http(s) без userinfo/query/fragment; некорректный порт/URL опускается);
  - `rutracker`/`losslessclub`/`nnmclub`/`deezer`/`manual`/`null` и прочие —
    `source` не ставится (`null` в снимке, поле отсутствует в `add`), но ищется
    fallback среди `candidates`: сначала verified `youtube`, затем `torrent`
    (кандидаты перебираются в порядке канонического JSON — результат не зависит
    от порядка строк в `candidates`).
  - Любой рецепт (source или alt) больше серверного лимита **65536 байт**
    канонического JSON не выбирается/не попадает в вывод (счётчик
    `recipes_too_large`); вместо слишком большого `source` выбирается
    следующий подходящий fallback-кандидат.
- `alt_sources`: остальные пригодные кандидаты: другие `torrent`
    (`found=true`, `search_only != true`, `infohash`/`magnet`), другие verified
    `youtube` (дедуп по `video_id`, `url` и каноническому JSON), плюс
    `soulseek`-рецепт `{"type":"soulseek","query":"<query из soulseek-кандидата,
    иначе \"<artists[0]> <title>\">","quality":"flac"}`. Выбранный `source` в
    `alt_sources` не дублируется; пустой список пишется как `[]` в снимке и
    `alt_sources: []` в `add` (как и в режиме без `--sources`); сортировка и
    дедупликация — по каноническому JSON (ключи отсортированы, без пробелов,
    `<`/`>`/`&` экранируются как в Go `json.Marshal`), лимиты протокола
    ≤64 записи и ≤65536 байт соблюдаются (лишнее детерминированно отбрасывается
    со счётчиком `alt_sources_truncated`). Совпадающие `best_candidate` и
    элементы `candidates` дедуплицируются по каноническому JSON до обработки,
    поэтому счётчик `forbidden_keys_dropped` не удваивается.
- **Только поля рецепта** (строгий allowlist, без `trust`/`confidence`/`note`/
  `seeders`/`leechers`/`provider`/`name`/`size_b` и т.п.):
  `torrent`: `type, infohash, magnet, url, files, quality`;
  `youtube`: `type, video_id, url, query, quality`;
  `soulseek`: `type, query, quality`; `http`: `type, url`. Пустые поля
  опускаются.
- **Секреты:** ключи, содержащие без учёта регистра `cookie`, `token`,
  `authorization`, `password`, `secret`, `session`, `arl`, рекурсивно
  отбрасываются на всех уровнях объекта/массива (как `checkNoSecretKeys`
  сервера); счётчик `forbidden_keys_dropped` пишется без имён/значений.
- **Quality-маппинг** (канонические короткие значения):
  - `youtube`: только lossy-кодеки `opus/mp3/aac/m4a/vorbis/ogg`; разбор как
    `parseQuality` в `fetcher/internal/executors/youtube.go` (разделители
    `_`/`-`/пробел, первый числовой битрейт 1..1024): `opus_128_160` → `opus_128`,
    `opus_128k` и `opus 128` → `opus_128`; `0` даёт кодек без битрейта,
    значение вне 1..1024 пропускается; одиночное числовое quality
    (`128` → `128K`, `192K` → `192K`, `0` → `0`, `>512` — как есть); lossless
    (`flac`, `flac_16_44100`, …), отрицательные и непонятные значения
    опускаются;
  - `torrent`: `mp3_320`, `mp3_vbr0`, `mp3_192`, `mp3_128`, `flac` (и
    `flac_16_44100` и т.п.) передаются как есть в lowercase-токене (исполнитель
    `torrent` quality не валидирует и не использует); `unknown ...` опускается;
  - `soulseek`: всегда `flac` (длинные пояснения вида
    `flac (искать FLAC; при отсутствии — mp3_320)` не переносятся);
  - `http`: quality не пишется.
- Применяется к обоим выходам: `manifest-snapshot.jsonl` и `initial-ops.json` /
  `initial-ops-NNN.json` (`add` payload; `source` отсутствует при `null`,
  `alt_sources` присутствует всегда). `initial-ops` с `source`/`alt_sources`
  проходят `ParseWireOp`/`ParseSet`/`Reduce` Go-сервера v2 (см.
  `tests/test_protocol_compat.py`), а v1 `ParseCatalog` (`import-catalog`)
  по-прежнему отклоняет такие поля.

Статистика `--stats-json` при `--sources` дополняется объектом `sources`:
`input_rows`, `matched_tracks`, `unmatched_tracks`, `source_types` (без ключа
`none`; число без source — `sources_without_source`), `source_from_best`,
`source_from_fallback`, `alt_sources_total`, `alt_sources_tracks`,
`alt_sources_types`, `sources_without_any_recipe`, `forbidden_keys_dropped`,
`recipes_too_large`, `alt_sources_truncated`; краткая сводка (без значений
секретов) пишется в stderr. При `--limit N` все счётчики (`input_rows`,
`matched_tracks`, `source_from_best`, `source_from_fallback` и типы) считаются
только по включённым в манифест трекам (выборка ограничивается до маппинга;
дубли `id` в файле источников всё равно проверяются). Фактические цифры на
`catalog.jsonl` + `sources/sources.jsonl`:

- 1745 треков; `source`: `youtube` **1484** (1411 `best_candidate=youtube` +
  **73** fallback `rutracker`→verified youtube), `torrent` **113**,
  без `source` **148** (142 unresolved + 6 `rutracker` без verified youtube;
  `source_from_best=1524`, `source_from_fallback=73`);
- `alt_sources`: **1919** записей у всех 1745 треков — `soulseek` 1745,
  `torrent` 62, `youtube` 112; `sources_without_any_recipe=0`;
  `forbidden_keys_dropped=0` (в исходных данных запрещённых ключей нет),
  `recipes_too_large=0`;
- 4 чанка `initial-ops-NNN.json` (500/500/500/245 ops, каждый ≤1 MiB;
  `initial-ops.json` с `--sources` ~2.42 МБ).

Выходные файлы:
- `manifest-snapshot.jsonl` — канонический снимок: треки отсортированы по
  `id`, `aliases` — по `spotify_uri`, `contexts` — отсортированы/дедуплицированы,
  `album_artist: null` (серверный импорт каталога его не задаёт);
- `initial-ops.json` — полный читаемый батч всех операций (1745; ~1.6 МБ без
  `--sources`, ~2.4 МБ с `--sources`) для справки/валидации; одним `POST /v1/ops`
  его отправлять нельзя (лимит сервера
  ≤500 ops / ≤1 MiB) — для полного сидирования используйте
  `ponify-syncd import-catalog catalog.jsonl`;
- `initial-ops-000.json`, `initial-ops-001.json`, ... — компактные чанки
  ≤`--chunk-size` (по умолчанию 500) операций и ≤1 MiB каждый, готовые для
  последовательного `POST /v1/ops` (устаревшие `initial-ops-*.json` в
  `--out-dir` удаляются).

Поля записи `manifest-snapshot.jsonl`:
`id`, `isrc`, `title`, `artists`, `album`, `album_artist` (`null` — как у
серверного импорта каталога), `release_date`, `duration_ms`, `track_no`,
`disc_no` (`null`, если в каталоге нет), `label`, `path`,
`format`/`size_bytes`/`sha256`/`source` (`null`, если не скачано),
`alt_sources` (`[]`), `ids` (`spotify_track_id`, `spotify_uri`, `deezer_id`,
`musicbrainz_recording_id`), `aliases` (полная каноническая схема как в
`server/internal/protocol/catalog.go`: `spotify_uri`, `spotify_track_id`,
`title`, `artists`, `album`, `duration_ms`, `contexts`, `top_rank`; дубли
`spotify_uri` сливаются по правилам `docs/protocol.md` §3 — поздние не-null
скаляры и непустой `artists` побеждают, `contexts` объединяются; итог
сортируется по `spotify_uri`), `added_at`, `contexts`, `top_rank`,
`artwork_url` (из `catalog.jsonl` или `null`), `lyrics` (из `catalog.jsonl`
или `null`), `synced_lyrics` (LRC из `catalog.jsonl` или `null`), `deleted: false`,
`deleted_at: null`, `updated_at` (фиксированный
`2026-12-29T00:00:00.000Z`), `updated_by: "seed"`.

План пути: `Artist/Album/NN - Title.<ext>`, где `NN` — `track_no` (2 цифры,
`00` если номера нет), а `<ext>` берётся из поля `format` записи с
санитизацией (`[a-z0-9]`, ≤16 символов, маппинг `vorbis→ogg`, `mpeg→mp3`,
`mp4→m4a`; без `format` — `--ext`, по умолчанию `.flac`). Санитизация каждого
компонента:

- Unicode NFC;
- `/`, `\`, управляющие и форматные символы (категории Unicode Cc/Cf)
  заменяются на `_`;
- пробелы схлопываются, крайние пробелы и точки срезаются; `.` и `..`
  запрещены (fallback `_`);
- каждый компонент (включая имя файла с расширением) — не более 255 байт
  UTF-8, обрезка по границе символа (без бесконечных циклов: если
  `prefix + ext` не помещаются, они укорачиваются/отбрасываются, при
  `max_bytes < 1` — `ValueError`);
- дубли путей (без учёта регистра) получают суффикс ` (2)`, ` (3)` перед
  расширением с сохранением лимита 255 байт (длинный суффикс тоже
  обрезается).

`initial-ops.json`:

```json
{
  "ops": [
    {
      "op_id": "seed-add-RUUM72100689",
      "device_id": "seed",
      "track_id": "trk_RUUM72100689",
      "ts": "2026-12-29T00:00:00.000Z",
      "set": {
        "add": {
          "isrc": "RUUM72100689",
          "...": "поля модели без id/updated_at/updated_by/deleted/deleted_at и без null"
        }
      }
    }
  ]
}
```

`ts` — HLC-метка: базовая `2026-12-29T00:00:00.000Z` + индекс трека в
миллисекундах (детерминированно и монотонно). `op_id = seed-add-<ISRC>`.
Payload `add` совместим с серверным `ParseWireOp`/`ParseSet`
(`docs/protocol.md` §4): без `id`, `deleted`, `deleted_at`, `updated_at`,
`updated_by` и без `null`-полей (включая вложенные `null` в `ids`/`aliases`);
`deleted=false` сервер выставляет сам. `ids`, `aliases`, `contexts` и остальные
поля каталога синхронизированы с импортом каталога сервера. Каждый чанк
`initial-ops-NNN.json` укладывается в ≤500 операций и ≤1 MiB и проходит
кросс-тест `tests/test_protocol_compat.py` через `go test -overlay` против
`server/internal/protocol` (без изменения файлов `server/`).

## build_album_completion.py

Строит `album-completion.jsonl` (протокол v2, `album_completion`) из
`catalog.jsonl`, `sources/coverage.json` (`albums.over_50pct_list`),
`sources/sources.jsonl` (`album_download`) и опционально
`sources/work/deezer_albums_v2.json` (обогащение недостающих треков:
`deezer_id`, `track_no`/`disc_no`, длительность). Только stdlib Python 3.11+,
логи в stderr, атомарная запись tmp + fsync + `os.replace` (UTF-8, LF,
компактный JSON, строки отсортированы по `track_id`).

```bash
python3 tools/build_album_completion.py --stats-json
python3 tools/build_album_completion.py --dry-run --include-anomalies --stats-json
python3 tools/build_album_completion.py --album 'Kunteynir|Основа' --out /tmp/ac.jsonl
python3 tools/build_album_completion.py --strict --with-search-recipes \
  --missing-file missing.json --album-artist-overrides overrides.json
```

Флаги: `--catalog` (дефолт `catalog.jsonl`), `--sources`
(`sources/sources.jsonl`), `--coverage` (`sources/coverage.json`), `--out`
(дефолт `tools/../album-completion.jsonl` = корневой `album-completion.jsonl`),
`--albums-file FILE` и `--album SELECTOR` (можно несколько; фильтр по
выбранным полным альбомам), `--include-anomalies`, `--strict`,
`--album-artist-overrides FILE.json`, `--missing-file FILE.json`,
`--with-search-recipes`, `--dry-run`, `--stats-json`, `-v`; дополнительно
`--deezer-albums PATH` (дефолт `sources/work/deezer_albums_v2.json`, если файла
нет — обогащение пропускается). Коды выхода: `0` — успех, `1` — ошибка
данных/валидации (включая `--strict` при предупреждениях), `2` — нет
обязательного входного файла/флага.

Правила отбора и формирования:

- Включаются только многотрековые альбомы с `album_completion=true`
  (`single_track_album=false`): 444 сингла 1/1 исключаются. 8 аномалий Deezer
  (`total_tracks=1`) по умолчанию исключаются; с `--include-anomalies`
  включаются как `complete=true` с `expected_total = len(expected_track_ids)` =
  числу каталожных треков и `missing=[]`.
- Для каждого альбома: канонический `album_artist =`
  `album_download.album_artist` (либо из `--album-artist-overrides`, допускается
  `null`); `expected_track_ids` = каталожные `trk_<ISRC>` + недостающие
  (`trk_<ISRC>`, если ISRC известен из `--missing-file`, иначе детерминированный
  `trk_<ULID 26 Crockford>` = `sha256("spotik-album-missing\0"+album_artist+"\0"+
  album+"\0"+title_nfc_lower+"\0"+duration_s+"\0"+occurrence_index)` (историческая
  соль из эпохи Spotik сохранена, чтобы уже сгенерированные ID не менялись); при
  `album_artist=null` в хэш идёт пустая строка; `occurrence_index` — номер
  повторения пары `(title, duration_s)` внутри альбома, начиная с 0);
  `expected_total = len(unique sorted expected_track_ids)` всегда. Расхождение
  с `total_tracks` Deezer попадает в `warnings` статистики и в лог (не
  пропускать; `--strict` превращает в ошибку кодом 1).
- Существующие каталожные треки альбома получают строку
  `{"track_id":"...","set":{"update":{"album_completion":{...},"album_artist":"..."}}}`
  (только эти два поля; `contexts`, `path`, `sha256` и локальные поля не
  трогаются; при `album_artist: null` поле `album_artist` не патчится).
- Новые недостающие треки — строка `{"track_id":"...","set":{"add":{...}}}`:
  `title` (непустой), `artists` (`[album_artist]` или из `--missing-file`),
  `album`, `album_artist` (если не `null`), `duration_ms` (`duration_s*1000`),
  `track_no`/`disc_no` из enrichment, `contexts:["album_complete"]`, `ids`
  (`deezer_id` из enrichment/`--missing-file`), `album_completion` (тот же
  объект, что у всех треков альбома), `source`/`alt_sources` только если их дал
  `--missing-file`; с `--with-search-recipes` добавляются
  `alt_sources` `[{"type":"youtube","query":"<artist> <title>","quality":"opus_128"},
  {"type":"soulseek","query":"<artist> <title>","quality":"flac"}]`. Поля `null`
  в `add` не пишутся (кроме обязательного `album_artist: null` внутри
  `album_completion`); если `--missing-file` дал ISRC — в `add` пишется
  `isrc` и `track_id = trk_<ISRC>`. Секретные ключи в рецептах запрещены
  (проверка рекурсивная, как на сервере).
- Порядок ключей `album_completion`: `album`, `album_artist`, `complete`,
  `expected_total`, `expected_track_ids`; `expected_track_ids` отсортированы и
  дедуплицированы; `alt_sources` детерминированно отсортированы по каноническому
  JSON. Дубли `track_id` в результате — ошибка.

Формат `--album-artist-overrides FILE.json` (JSON-объект `overrides` или
массив; также принимается объект с ключами `album_artist\x1falbum`):

```json
{"overrides": [
  {"album_artist": "Original Artist", "album": "Album", "canonical_album_artist": "Various Artists"},
  {"album_artist": "Artist 2", "album": "Album 2", "canonical_album_artist": null}
]}
```

Формат `--missing-file FILE.json` (`{"tracks": [...]}` или массив; ключ
сопоставления — `album_artist`+`album`+`title` (+ опциональный
`occurrence_index`, по умолчанию 0); допускаются поля `isrc`, `artists`,
`duration_s`/`duration_ms`, `track_no`, `disc_no`, `ids`, `source`,
`alt_sources`, `title`):

```json
{"tracks": [
  {"album_artist": "Playboi Carti", "album": "MUSIC", "title": "CRUSH",
   "isrc": "USUM72502200", "duration_s": 173,
   "source": {"type": "youtube", "query": "Playboi Carti CRUSH", "quality": "opus_128"}}
]}
```

Формат `--albums-file` — JSON-массив объектов `{"album_artist","album"}` (или
строк с разделителем `|`/`\t`/`\x1f`), объект `{"albums": [...]}` либо JSONL
таких же элементов. `--album` принимает `'Artist|Album'`
(`'Artist\tAlbum'`, `'Artist\x1fAlbum'`) или точное имя альбома.

Фактическая статистика на реальных данных (по умолчанию, без аномалий):
выбрано **42** альбома, исключено **444** сингла и **8** аномалий Deezer;
**416** записей = **292** `update` + **124** `add`; 2 предупреждения
`expected_total_mismatch` (`Playboi Carti / MUSIC`: 35 vs 30;
`The Breeders / Title Tk`: 4 vs 3). С `--include-anomalies`: 50 альбомов,
316 `update` + 124 `add` = 440 записей. Сгенерированный файл лежит в корне
репозитория: `album-completion.jsonl`, импортируется командой
`ponify-syncd import-album-completion album-completion.jsonl --db ...`.

## m3u.py

Генерирует локальные плейлисты из снимка манифеста и скана папки библиотеки.

```bash
python3 tools/m3u.py \
  --snapshot manifest-snapshot.jsonl \
  --library ~/Music/Ponify \
  --out-dir ~/Music/Ponify
```

Флаги: `--snapshot` (по умолчанию `manifest-snapshot.jsonl` в корне),
`--library` (обязателен), `--out-dir` (по умолчанию равен `--library`),
`--dry-run`, `--stats-json`, `-v`.

Результаты в `--out-dir`:

- `liked_newest.m3u8` — активные треки с контекстом `liked`, `added_at` по
  убыванию (при равенстве — по `id`);
- `liked_oldest.m3u8` — то же, `added_at` по возрастанию;
- `top_2026.m3u8` — треки с `top_rank`, по возрастанию `top_rank`;
- `missing.m3u8` — ожидаемые пути отсутствующих активных треков;
- `wanted.json` — `{"version":1,"count":N,"tracks":[...]}` для fetcher.

В плейлисты попадают только `deleted=false` и реально существующие в
`--library` файлы (сравнение по NFC-нормализованному относительному
POSIX-пути). Проверка `deleted` идёт до валидации `path`: tombstone с
`path: null` не ломает скрипт; активные треки без `path` или с некорректным
путём попадают в `wanted.json` с `path: null` и `reason`
(`missing_path`/`invalid_path`) и в счётчик `unresolved`, с предупреждением в
лог. `missing.m3u8`/`wanted.json` содержат активные отсутствующие треки
(`reason: missing_file`). Дубли путей в плейлистах и `missing.m3u8`
схлопываются (первый по порядку), дубли `id` в `wanted.json` — тоже.
Валидация пути синхронизирована с серверным `ValidPath` (относительный POSIX,
≤1024 байт, сегменты непустые/не `.`/`..`/≤255 байт, без `\`, NUL и
управляющих `ord<0x20`/`0x7f`, без ведущего `/` и хвостового `/`) плюс запрет
ведущего `#`; на выводе путь, начинающийся с `#`, дополнительно префиксуется
`./`. Ошибки `os.walk` логируются через `onerror` и не прерывают скан.
Формат M3U8: `#EXTM3U`, затем для каждого трека
`#EXTINF:<сек>,<artist> - <title>` и относительный POSIX-путь от каталога
`--out-dir`; артисты через `, `, секунды — округление
`(duration_ms + 500) // 1000`. Сопоставление с файлами идёт по NFC-ключу
манифеста, но в m3u пишется фактический путь файла на диске (если имя на
диске в NFD — строка m3u будет в NFD и укажет на реально существующий файл,
без NFC-перекодирования). Кодировка UTF-8 без BOM, LF. Запись атомарная
(tmp + fsync + `os.replace`), временные файлы при ошибке удаляются.

## verify_audio.py

Проверяет скачанный файл: `ffprobe` (кодек, sample_rate, channels, bits,
duration, bitrate), `flac -t` для FLAC, полное декодирование
`ffmpeg -v error -nostdin -i FILE -f null -`, длительность ±допуск,
`sha256`/размер, опционально ISRC из тегов.

```bash
python3 tools/verify_audio.py track.flac --expected-duration-ms 200 \
  --isrc RUUM72100689 --json
```

Флаги: `--expected-duration-ms N`, `--tolerance-ms N` (по умолчанию 3000),
`--isrc`, `--json`, `-v`. Без `--json` печатается краткий отчёт, с `--json` —
JSON в stdout (логи только в stderr).

Коды возврата: `0` — проверка пройдена, `1` — проверка не пройдена
(несовпадение длительности/ISRC, битый файл, ошибка `flac -t`/декодирования),
`2` — ошибка входных данных (нет файла, отрицательные `--expected-duration-ms`
или `--tolerance-ms`, нет `ffprobe`/`ffmpeg`/`flac`).

Если `ffprobe` упал (файл битый/неподдерживаемый), но сам инструмент есть,
отчёт не обрывается: ошибка пишется в `checks.ffprobe`, `audio_stream` и
`duration` помечаются `ok=false`, при этом всё равно выполняются `flac -t`
(для `.flac`/FLAC), полное декодирование `ffmpeg` и `sha256`; заполняются все
ключи `checks`. Ранний возврат `2` — только если не найден сам `ffprobe`.
Пути передаются абсолютными; для `ffprobe` и `flac` перед путём стоит `--`,
для `ffmpeg` — `--` перед выходным `-` (ffmpeg не принимает `--` перед `-i`,
поэтому путь защищён `resolve()`).

Поля JSON-отчёта: `ok`, `status` (`ok`/`failed`/`error`), `file`,
`expectations`, `probe`, `duration_delta_ms`, `sha256`, `size_bytes`,
`checks` (`file`, `sha256`, `ffprobe`, `audio_stream`, `duration`, `isrc`,
`flac_test`, `decode`), `errors`.

## fetch_artwork.py

Обогащает `catalog.jsonl` обложками: поле `artwork_url` (абсолютный
`http`/`https` URL ≤2048 байт, без userinfo) или `null`. Для каждого
уникального `album_id` из `sources/work/deezer_meta.jsonl` запрашивает
`https://api.deezer.com/album/<id>` и берёт `cover_big` (500×500), при
отсутствии — `cover_xl`/`cover_medium`/`cover_small`. Результат кешируется в
`sources/work/artwork_cache.json`. Для треков без Deezer-альбома/обложки
(или при ошибке API) — fallback iTunes Search API
`https://itunes.apple.com/search?term=<artist> <title>&entity=song&limit=1`
(`artworkUrl100` → замена `100x100bb` на `600x600bb`), результат также
кешируется. Существующие non-null `artwork_url` не перезаписываются; повторный
запуск идемпотентен и берёт значения из кеша. Только stdlib Python 3.11+,
логи в stderr, пауза между сетевыми запросами (по умолчанию 0.3 с), ошибки
отдельных запросов считаются и не прерывают прогон.

```bash
# полный прогон (обновляет catalog.jsonl атомарно)
nice -n 19 python3 tools/fetch_artwork.py --stats-json
# проверка без записи файлов
python3 tools/fetch_artwork.py --dry-run --limit 10 --stats-json
# отдельный выход/кеш
python3 tools/fetch_artwork.py --out /tmp/catalog.jsonl --cache /tmp/cache.json
```

Флаги: `--catalog` (по умолчанию `catalog.jsonl`), `--deezer-meta` (по
умолчанию `sources/work/deezer_meta.jsonl`), `--out` (по умолчанию равен
`--catalog`), `--cache` (по умолчанию `sources/work/artwork_cache.json`),
`--sleep SEC` (0.3), `--limit N`, `--dry-run`, `--stats-json`/`--json`, `-v`.
Запись `catalog.jsonl` и кеша атомарная (tmp + fsync + `os.replace`), UTF-8,
LF, `ensure_ascii=False`. Коды выхода: `0` — успех, `1` — ошибка
данных/записи/кеша, `2` — нет входного файла или неверные флаги. Статистика
`--stats-json`: `total_rows`, `processed_rows`, `preserved_existing`,
`assigned_deezer`, `assigned_itunes`, `no_artwork`, `deezer_requests`,
`deezer_cache_hits`/`misses`, `deezer_no_cover`, `deezer_errors`,
`itunes_requests`, `itunes_cache_hits`/`misses`, `itunes_errors`, `itunes_no_result`,
`errors`, `domains`, `schemes`, `unique_albums_in_meta`,
`cache_deezer_entries`, `cache_itunes_entries` (без списков URL).

## fetch_lyrics.py

Ищет тексты песен для всех треков `catalog.jsonl` в публичных источниках:
LRCLIB (`/api/search`, при пустом ответе — `/api/get`) как основной и
`api.lyrics.ovh/v1/<artist>/<title>` как fallback. Только stdlib Python 3.11+.
Тексты песен в логи не пишутся — только статусы, длины и счётчики.

```bash
# полный прогон (resume через кеш, пауза между сетевыми запросами)
nice -n 19 python3 tools/fetch_lyrics.py --stats-json

# быстрый повторный прогон по кешу / проверка без сети
python3 tools/fetch_lyrics.py --dry-run --json

# один трек или первые N
python3 tools/fetch_lyrics.py --only trk_RUUM72100689 --json
python3 tools/fetch_lyrics.py --limit 10 --sleep 0.5

# применить найденные тексты к catalog.jsonl (атомарно)
python3 tools/fetch_lyrics.py --apply
```

Флаги: `--catalog` (по умолчанию `catalog.jsonl`), `--out` (по умолчанию
`sources/work/lyrics.jsonl`), `--cache` (по умолчанию
`sources/work/lyrics_cache.json`), `--dry-run`, `--limit N`, `--sleep SEC`
(по умолчанию 1.0), `--stats-json [PATH]` (`-`/без аргумента — в stdout,
иначе в файл), `--json`, `--apply`, `--only TRACK_ID` (можно повторять),
`--lrclib-base URL`, `--lyricsovh-base URL` (или env `PONIFY_LRCLIB_BASE` /
`PONIFY_LYRICSOVH_BASE`), `--timeout SEC`, `--max-attempts N`,
`--retry-backoff SEC`, `--workers N` (параллельные потоки с общим
троттлингом `--sleep`; по умолчанию 1), `-v`.

Матчинг: нормализуются название (casefold, NFKC, ё→е, убираются
`feat.`/`Remastered`/`Deluxe`-суффиксы и пунктуация), исполнитель (сравнение
с любым из `artists[]`, в т.ч. разбиение по `,`/`&`/`feat.`) и альбом.
Длительность кандидата сравнивается с `duration_ms/1000`: `≤3 с` → `high`,
`≤5 с` → `medium`, `≤10 с` или без длительности → `low`, `>10 с` — кандидат
отклоняется. Нечёткое название и текст только в `syncedLyrics` (простой текст
выводится из LRC) понижают уверенность. Instrumental-кандидат без текста даёт
статус `instrumental_missing`. HTTP 429/5xx и сетевые ошибки ретраятся с
backoff (до `--max-attempts`), ошибки не кешируются; найденные/пустые/
instrumental-результаты кешируются по `track_id` и не запрашиваются повторно.

`lyrics.jsonl` — по строке на найденный трек:

```json
{"id": "trk_...", "isrc": "...", "title": "...", "artists": ["..."],
 "album": "...", "duration_ms": 125434, "source": "lrclib",
 "source_id": 123, "source_url": "https://lrclib.net/api/get/123",
 "lyrics": "plain text", "synced_lyrics": "[00:01.00] ... | null",
 "confidence": "high", "matched_duration_s": 125.0,
 "match_notes": ["duration_delta=0.4s"]}
```

`--stats-json` / `--json` печатает статистику: `total`, `found`, `by_source`,
`confidence` (`high`/`medium`/`low`, также плоские `high`/`medium`/`low`),
`missing`, `instrumental_missing`, `errors`, `cached`, `fetched`, `pending`,
`dry_run`. `--apply` читает `lyrics.jsonl` и атомарно (tmp + fsync +
`os.replace` в том же каталоге) добавляет/обновляет строковые поля `lyrics`
и `synced_lyrics` (LRC, если non-null непустая строка; `null`/отсутствие не
добавляет поле) в соответствующих строках `catalog.jsonl`, сохраняя
остальные поля, порядок строк и неизменённые строки байт-в-байт; повторный
`--apply` идемпотентен. Статистика `--apply`: `updated`, `updated_lyrics`,
`updated_synced`, `unchanged`, `lyrics_total`, `synced_total`. Коды возврата: `0` — успех,
`2` — ошибка входных данных/отсутствует файл, `130` — прерывание.
